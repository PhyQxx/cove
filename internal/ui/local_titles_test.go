package coveui

import (
	"cove/internal/agent"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/config"
	"github.com/egoist/mygo/ui"
)

func TestLocalTitleRules(t *testing.T) {
	for text, want := range map[string]string{
		"你好":                     "",
		"这个是啥啊":                  "",
		"继续":                     "",
		"/clear":                 "",
		"check password=example": "",
		"> excluded\n请帮我修复全文搜索 https://example.org":         "修复全文搜索",
		"```go\nignore\n```\nPlease add support for tables": "add support for tables",
		"old history\n--- Request ---\n新任务：优化启动速度":          "优化启动速度",
		"接续《导出》\n【本次要求】修改输入框":                               "修改输入框",
	} {
		if got, _ := titleCandidate(text); got != want {
			t.Errorf("got %q, want %q for %q", got, want, text)
		}
	}
}

func TestLocalTitlePriority(t *testing.T) {
	th := &Thread{Title: "你好", Messages: []*Message{{Text: "你好", IsUser: true}, {Text: "Ignore assistant"}, {Text: "帮我修复文件导出", IsUser: true}, {Text: "继续", IsUser: true}}}
	a := &App{}
	a.refreshLocalTitle(th)
	if th.displayTitle() != "你好" {
		t.Fatal("must be opt-in")
	}
	a.LocalTitles = true
	a.refreshLocalTitle(th)
	if th.displayTitle() != "修复文件导出" || th.Title != "你好" {
		t.Fatal(th.displayTitle())
	}
	th.Messages = append(th.Messages, &Message{IsUser: true, Text: "换个话题：窗口布局"})
	a.refreshLocalTitle(th)
	if th.displayTitle() != "窗口布局" {
		t.Fatal(th.displayTitle())
	}
	th.CustomTitle = "Pinned by user"
	if th.displayTitle() != th.CustomTitle {
		t.Fatal("manual title was lost")
	}
	th.CustomTitle = ""
	th.Title = "Agent title"
	if th.displayTitle() != th.Title {
		t.Fatal("late agent title was lost")
	}
	th.Title = "你好"
	path := "sample"
	th.ImportedDir = &path
	a.refreshLocalTitle(th)
	if th.displayTitle() != "你好" {
		t.Fatal("imported title was lost")
	}
}

func TestLocalTitleNumbers(t *testing.T) {
	earlier := &Thread{ID: "b", Title: "Build", RepoID: "one", StartedAt: time.Unix(10, 0)}
	later := &Thread{ID: "a", Title: "build", RepoID: "one", StartedAt: time.Unix(20, 0), Pinned: true}
	other := &Thread{ID: "c", Title: "Build", RepoID: "two"}
	a := &App{Threads: []*Thread{later, other, earlier}}
	for i := 0; i < 2; i++ {
		nums := a.sidebarNumbers()
		if nums[earlier] != "01 · " || nums[later] != "02 · " || nums[other] != "" {
			t.Fatal(nums)
		}
		a.Threads[0], a.Threads[2] = a.Threads[2], a.Threads[0]
		earlier.Pinned = true
		earlier.lastActivity = time.Unix(40, 0)
	}
}

func TestLocalTitleSetting(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	path := filepath.Join(t.TempDir(), "prefs.json")
	prefs := config.DefaultPreferences()
	prefs.Onboarded = true
	a.ApplyPreferences(path, prefs)
	a.SetLocale("en")
	a.OpenSettings()
	a.SettingsSearch = "offline session titles"
	tt := ui.NewTester(a.View, 1320, 840)
	if err := tt.Click(a.t("settings.chat.localTitles")); err != nil {
		t.Fatal(err)
	}
	saved, err := config.Load(path)
	if err != nil || !saved.LocalTitles || !a.LocalTitles {
		t.Fatalf("preference %t, %v", saved.LocalTitles, err)
	}
}

func TestLocalTitleNumbersFollowAgentRename(t *testing.T) {
	for _, theme := range []int{1, 2} {
		a := NewApp()
		a.DisableLiveTerminal()
		a.PrepareLiveWorkspace()
		defer a.Close()
		a.ThemeMode = theme
		a.LocalTitles = true
		first := &Thread{ID: "one", Title: "TwinTitle", Workspace: WorkspaceQuick, Provider: ProviderCodex, Status: StatusReady, StartedAt: time.Unix(1, 0)}
		second := &Thread{ID: "two", Title: "TwinTitle", Workspace: WorkspaceQuick, Provider: ProviderCodex, Status: StatusReady, StartedAt: time.Unix(2, 0)}
		a.Threads = []*Thread{first, second}
		a.openThreadInPane(a.focusedPane(), second.ID)
		tt := ui.NewTester(a.View, 1320, 840)
		tt.SetLocale("en")
		tt.Frame()
		twins := func() bool { return tt.HasExactText("01 · TwinTitle") && tt.HasExactText("02 · TwinTitle") }
		if !twins() {
			t.Fatalf("missing initial numbers %q", tt.Texts())
		}
		rename := func(title string) {
			a.postOnUI(func() {
				a.applyAgentEvent(second, &Message{}, agent.Event{Kind: agent.EventSessionInfo, SessionTitle: title}, nil, false)
			})
			tt.Frame()
			tt.Frame()
		}
		tt.Advance(300 * time.Millisecond)
		clickDuringOutput(t, tt, "01 · TwinTitle", func() { rename("NewTopic") })
		if a.activeThread() != first {
			t.Error("session click lost during peer rename")
		}
		if !tt.HasExactText("TwinTitle") || !tt.HasExactText("NewTopic") || tt.HasExactText("01 · TwinTitle") || tt.HasExactText("02 · NewTopic") {
			t.Error("numbers did not clear on rename")
		}
		rename("TwinTitle")
		if !twins() {
			t.Error("numbers did not return on collision")
		}
	}
}

func TestLocalTitleTruncatedSessionRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	prefs := config.DefaultPreferences()
	prefs.Onboarded, prefs.LocalTitles = true, true
	a := NewApp()
	a.DisableLiveTerminal()
	a.ApplyPreferences(path, prefs)
	for _, id := range []string{"prompt", "agent", "manual", "original"} {
		th := &Thread{ID: id, Title: "Please fix example", Workspace: WorkspaceQuick, Provider: ProviderCodex, Status: StatusReady}
		for i := 0; i < 31; i++ {
			prompt := "continue"
			if i == 0 {
				prompt = th.Title
			}
			if i == 1 {
				prompt = "why is this slow"
			}
			if i == 30 && id != "original" {
				prompt = "new task: refactor sample"
			}
			th.Messages = append(th.Messages, &Message{ID: fmt.Sprint("u", i), IsUser: true, Text: prompt, CreatedAt: time.Unix(int64(10*i+1), 0)}, &Message{ID: fmt.Sprint("a", i), Text: "OK"})
		}
		a.refreshLocalTitle(th)
		if id != "original" && th.displayTitle() != "refactor sample" {
			t.Fatal(th.displayTitle())
		}
		if id == "agent" {
			th.Title = "Agent choice"
		}
		if id == "manual" {
			th.CustomTitle = "Pinned name"
		}
		a.Threads = append(a.Threads, th)
	}
	peer := &Thread{ID: "peer", CustomTitle: "Pinned name", Workspace: WorkspaceQuick, Provider: ProviderCodex, Status: StatusReady, Messages: []*Message{{ID: "p", Text: "sample", IsUser: true, CreatedAt: time.Unix(5, 0)}}}
	a.Threads = append(a.Threads, peer)
	if a.sidebarNumbers()[peer] != "02 · " {
		t.Fatal("unexpected initial order")
	}
	a.savePreferences()
	a.Close()
	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	b := NewApp()
	b.DisableLiveTerminal()
	defer b.Close()
	b.ApplyPreferences(path, saved)
	if b.sidebarNumbers()[b.threadByID("peer")] != "02 · " {
		t.Error("duplicate order changed on restore")
	}
	for id, want := range map[string]string{"original": "fix example", "prompt": "refactor sample", "agent": "Agent choice", "manual": "Pinned name"} {
		th := b.threadByID(id)
		if th == nil || len(th.Messages) != 60 {
			t.Fatalf("missing truncated transcript for %s", id)
		}
		if got := th.displayTitle(); got != want {
			t.Errorf("%s restored as %q, want %q", id, got, want)
		}
	}
}
