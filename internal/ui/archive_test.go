package coveui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"cove/internal/agent"
	"cove/internal/config"

	"github.com/egoist/mygo/ui"
)

func TestArchiveSearchAndOrder(t *testing.T) {
	older, newer := time.Unix(10, 0), time.Unix(20, 0)
	dir := filepath.Join("sample", "docs")
	imported := &Thread{ID: "imported", StartedAt: time.Unix(90, 0), ImportedDir: &dir, Title: "Review", Provider: ProviderCodex, PreviousSessions: []config.AgentSession{{Provider: "claude", SessionID: "previous"}}, Messages: []*Message{{IsUser: true, Text: "Plan release", CreatedAt: older}, {Text: "İstanbul 报告.pdf", CreatedAt: newer}}}
	other := &Thread{ID: "two", ImportedDir: &dir, Provider: ProviderClaude, Title: "Other", lastActivity: older}
	third := &Thread{ID: "three", ImportedDir: &dir, Provider: ProviderCodex, Title: "Other", lastActivity: older}
	recent := &Thread{ID: "local", Provider: ProviderCodex, Title: "release", HistoryPinned: true}
	threads := []*Thread{other, recent, third, imported}
	items := archiveSnapshot(threads, archiveImported, "", false, true)
	if selected := archiveSnapshot(threads, archiveImported, "Codex", false, false); len(selected) != 2 || !selected[1].activity.Equal(newer) {
		t.Fatal("source filter or import time")
	}
	rows := archiveResults(t.Context(), items, archiveImported, "", nil)
	if len(rows) != 6 || rows[0].label != "Codex" || rows[1].label != "docs" || rows[2].id != imported.ID {
		t.Fatalf("activity order: %+v", rows)
	}
	folded := map[string]bool{rows[0].key: true}
	if got := archiveResults(t.Context(), items, archiveImported, "", folded); len(got) != 3 {
		t.Fatalf("folded: %+v", got)
	}
	for _, q := range []string{"report", "release 报告", "previous", "docs imported", "报告 RELEASE", "报告 review"} {
		rows := archiveResults(t.Context(), items, archiveImported, q, folded)
		if q == "report" {
			if len(rows) != 0 {
				t.Fatal("spurious hit")
			}
			continue
		}
		if len(rows) != 1 || rows[0].id != imported.ID {
			t.Fatalf("%q: %+v", q, rows)
		}
		if q == "报告 review" && (rows[0].page != 1 || !strings.Contains(rows[0].detail, "报告")) {
			t.Fatalf("lost anchor: %+v", rows)
		}
	}
	if got := archiveSnapshot(threads, archiveRecent, "", true, false); len(got) != 1 || got[0].id != recent.ID || got[0].messages != nil {
		t.Fatalf("pinned results: %+v", got)
	}
	all := archiveSnapshot(threads, archiveBrief, "", false, true)
	if got := archiveResults(t.Context(), all, archiveBrief, "release", nil); len(got) != 2 || got[0].id != recent.ID {
		t.Fatal("exact title should come first")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if archiveResults(ctx, all, archiveBrief, "docs", nil) != nil {
		t.Fatal("cancelled search returned rows")
	}
}

func TestArchiveExportAndExcerpt(t *testing.T) {
	th := &Thread{ID: "session", Provider: ProviderClaude, SessionID: "cli-id", Messages: []*Message{{IsUser: true, Text: "first goal", Attachments: []Attachment{{Path: "demo.txt"}}}, {Text: "skip this", autoHandoff: true}}}
	for i := range 72 {
		th.Messages = append(th.Messages, &Message{Text: fmt.Sprint(i) + strings.Repeat("文", 1800)})
	}
	th.Messages = append(th.Messages, &Message{IsUser: true, Text: "new question"}, &Message{Text: "final reply"})
	s := archiveExcerpt(th.Messages, "You", "Claude")
	if utf8.RuneCountInString(s) > 16000 || !strings.Contains(s, "first goal") || !strings.Contains(s, "new question") || !strings.HasSuffix(s, "final reply") || strings.Contains(s, "skip this") {
		t.Fatal("unexpected excerpt")
	}
	snapshot := exportSnapshot(th)
	dir := t.TempDir()
	prefs := filepath.Join(dir, "preferences.json")
	if err := snapshot.save(filepath.Join(dir, "index.json"), prefs, true); err == nil {
		t.Fatal("saved inside app data")
	}
	p := filepath.Join(t.TempDir(), "output.json")
	if err := snapshot.save(p, prefs, true); err != nil {
		t.Fatal(err)
	}
	if err := snapshot.save(p, prefs, false); err == nil {
		t.Fatal("overwrote existing file")
	}
	data, err := os.ReadFile(p)
	var decoded transcriptExport
	if err != nil || json.Unmarshal(data, &decoded) != nil || len(decoded.Messages) != len(th.Messages) || decoded.Session != th.SessionID || decoded.ID != th.ID {
		t.Fatal("export lost messages or IDs")
	}
	md, _ := snapshot.render(false)
	if !strings.Contains(string(md), "demo.txt") || !strings.Contains(string(md), "first goal") {
		t.Fatal("missing attachment or early turns")
	}
}

func TestArchiveBrowser(t *testing.T) {
	for _, theme := range []int{1, 2} {
		a := NewApp()
		a.DisableLiveTerminal()
		a.PrepareLiveWorkspace()
		defer a.Close()
		a.LocaleOverride = "en"
		a.ThemeMode = theme
		a.LastProvider = ProviderCodex
		a.EnabledAgents = map[Provider]bool{ProviderCodex: true}
		dir := t.TempDir()
		th := &Thread{ID: "sample", Title: "Release checklist", Provider: ProviderCodex, SessionID: "demo", ImportedDir: &dir, Workspace: WorkspaceQuick, Status: StatusReady, Messages: []*Message{{ID: "q", IsUser: true, Text: "Prepare notes"}, {ID: "r", Text: "**Verified** the Linux package."}}}
		other := &Thread{ID: "another", Title: "Release Linux", Provider: ProviderClaude, ImportedDir: &dir, Workspace: WorkspaceQuick, Status: StatusReady}
		a.Threads = []*Thread{th, other}
		original := a.activeTab()
		original.NewPrompt = "keep this"
		tester := ui.NewTester(a.View, 1200, 800)
		tester.SetLocale("en")
		summaryClick(t, tester, "Session history")
		summaryClick(t, tester, "All sources ▾")
		summaryClick(t, tester, "Codex")
		if a.archive.source.Peek() != "Codex" || a.archive.choosing.Peek() {
			t.Fatal("expected source choice to be applied")
		}
		summaryImage(t, tester, fmt.Sprintf("archive-%d", theme))
		if err := tester.Focus("Search messages, folders or IDs"); err != nil {
			t.Fatal(err)
		}
		tester.Type("Release Linux")
		frameUntil(t, tester, "search result", func() bool { return a.archive.cancel == nil && len(a.archive.rows) == 1 })
		summaryClick(t, tester, "Release checklist")
		if a.archive.page.Peek() != 1 || a.activeTab() != original {
			t.Fatal("expected to inspect the matching message without opening it")
		}
		summaryImage(t, tester, fmt.Sprintf("reader-%d", theme))
		summaryClick(t, tester, "Pin Release checklist")
		if !th.HistoryPinned || th.Pinned {
			t.Fatal("history pin must be independent of the session list")
		}
		summaryClick(t, tester, "Source")
		if !tester.HasExactText(th.Messages[1].Text) {
			t.Fatal("missing raw text")
		}
		a.continueArchive(th, ProviderCodex)
		frameUntil(t, tester, "new draft", func() bool { return a.activeTab() != original })
		tab := a.activeTab()
		if tab.ThreadID != "" || tab.history == nil || tab.history.sourceID != th.ID || original.NewPrompt != "keep this" || !strings.Contains(tab.NewPrompt, "Linux") || len(a.Threads) != 2 {
			t.Fatal("lost draft or submitted automatically")
		}
	}
}

func TestArchivePinnedOrder(t *testing.T) {
	for _, mode := range []int{archiveRecent, archiveBrief} {
		items := []archiveItem{
			{id: "old", title: "topic old", activity: time.Unix(1, 0), pinned: true},
			{id: "new", title: "topic", activity: time.Unix(4, 0)},
			{id: "middle", title: "topic middle", activity: time.Unix(3, 0), pinned: true},
			{id: "other", title: "topic other", activity: time.Unix(2, 0)},
		}
		check := func(query, want string) {
			t.Helper()
			var ids []string
			for _, row := range archiveResults(t.Context(), items, mode, query, nil) {
				ids = append(ids, row.id)
			}
			if got := strings.Join(ids, ","); got != want {
				t.Errorf("mode %d, query %q: got %s, want %s", mode, query, got, want)
			}
		}
		check("  ", "middle,old,new,other")
		check("topic", "new,middle,other,old")
		items[0].pinned, items[2].pinned = false, false
		check("", "new,middle,other,old")
	}
}

func TestArchiveLiveReader(t *testing.T) {
	for _, raw := range []bool{true, false} {
		for _, theme := range []int{1, 2} {
			t.Run(fmt.Sprintf("raw=%t/theme=%d", raw, theme), func(t *testing.T) {
				a := NewApp()
				a.DisableLiveTerminal()
				a.PrepareLiveWorkspace()
				defer a.Close()
				a.ThemeMode = theme
				a.LocaleOverride = "en"
				msg := &Message{ID: "reply", Text: "First", ThinkingLive: true}
				th := &Thread{ID: "live", Title: "Streaming reply", Provider: ProviderCodex, Workspace: WorkspaceQuick, Status: StatusRunning, Messages: []*Message{msg}}
				a.Threads = []*Thread{th}
				tt := ui.NewTester(a.View, 1200, 800)
				tt.SetLocale("en")
				a.runOnUI(func() { a.archive.open.Set(true); a.archive.selected.Set(th.ID); a.archive.raw.Set(raw) })
				tt.Frame()
				tt.Frame()
				if !tt.HasExactText("First") {
					t.Fatalf("initial message missing %v", tt.Texts())
				}
				a.postOnUI(func() { a.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventText, Text: " second"}, nil, false) })
				tt.Frame()
				tt.Advance(100 * time.Millisecond)
				tt.Frame()
				if !tt.HasExactText("First second") {
					t.Errorf("streaming text stale, message=%q", msg.Text)
				}
				a.postOnUI(func() {
					a.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventText, Text: " third"}, nil, false)
					a.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventDone}, nil, false)
				})
				tt.Frame()
				tt.Frame()
				if msg.ThinkingLive || !tt.HasExactText("First second third") {
					t.Errorf("completed text stale, message=%q", msg.Text)
				}
			})
		}
	}
}
