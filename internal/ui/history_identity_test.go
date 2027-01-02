package coveui

import (
	"path/filepath"
	"testing"
	"time"

	"cove/internal/config"

	"github.com/egoist/mygo/ui"
)

func TestHistoryIdentityTarget(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	a.PrepareLiveWorkspace()
	defer a.Close()
	a.EnabledAgents = map[Provider]bool{ProviderCodex: true, ProviderOpenCode: true}
	a.LastProvider = ProviderCodex
	a.DefaultModels[ProviderOpenCode] = "local/example"
	tester := ui.NewTester(a.View, 1320, 840)
	prev := a.activeTab()
	info := historyDirectory(t.TempDir())
	req := historyDraft{Provider: ProviderOpenCode, SourceID: "hist-abc", Draft: summaryFixture}
	a.runOnUI(func() { a.openHistoryRequest(info, req) })
	tester.Frame()
	tester.Frame()
	tab := a.activeTab()
	if tab == prev || tab.NewProvider != ProviderOpenCode || tab.NewModelID != "local/example" || len(a.Threads) != 0 || a.LastProvider != ProviderCodex || tab.history.sourceID != req.SourceID {
		t.Fatal("target or source lost, switched default, or sent draft")
	}
	tester.Type("先复核")
	tester.Key(0, ui.KeyEnter)
	if len(a.Threads) != 1 || a.Threads[0].HandoffSource != req.SourceID || a.Threads[0].Provider != req.Provider || a.Threads[0].SessionID != "" || a.Threads[0].ID == req.SourceID {
		t.Fatal("expected separate target thread on explicit send")
	}
	req.Provider = ProviderClaude
	a.runOnUI(func() { a.openHistoryRequest(info, req) })
	tester.Frame()
	if tab != a.activeTab() || len(a.Threads) != 1 {
		t.Fatal("unavailable provider must not fall back")
	}
}

func TestHistoryIdentitySwitch(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	a.PrepareLiveWorkspace()
	defer a.Close()
	src := &Thread{ID: "th-101", Provider: ProviderCodex, SessionID: "native1", Workspace: WorkspaceQuick, Title: "Example"}
	a.Threads = []*Thread{src}
	a.switchAgent(src, &handoffInput{target: ProviderOpenCode})
	if src.SessionID != "" || len(src.PreviousSessions) != 1 || src.PreviousSessions[0].SessionID != "native1" {
		t.Fatal("old ID lost or reused")
	}
	src.SessionID = "native2"
	a.switchAgent(src, &handoffInput{target: ProviderCodex})
	src.SessionID = "native3"
	a.PrefsPath = filepath.Join(t.TempDir(), "preferences.json")
	done := make(chan error, 1)
	a.savePreferencesAfter(func(err error) { done <- err })
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("save timeout")
	}
	p, err := config.Load(a.PrefsPath)
	if err != nil || len(p.Threads) != 1 {
		t.Fatalf("load: %v", err)
	}
	saved := p.Threads[0]
	if saved.ID != src.ID || saved.SessionID != "native3" || len(saved.PreviousSessions) != 2 || saved.PreviousSessions[1].Provider != "opencode" || saved.PreviousSessions[1].SessionID != "native2" {
		t.Fatal("native session chain not saved")
	}
}
