package coveui

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cove/internal/agent"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceLabels(t *testing.T) {
	app, _ := newHeadlessApp(true, "en")
	defer app.Close()
	const uuidA = "00000000-0000-4000-8000-000000000001"
	const uuidB = "00000000-0000-4000-8000-000000000002"
	repo := func(id, name, base string) Repo {
		return Repo{ID: id, Name: name, Path: filepath.Join("example", base), NonGit: true}
	}
	app.Repos = []Repo{repo("b", uuidB, uuidB), repo("a", uuidA, uuidA),
		repo("project", "acme", "acme"), repo("manual", "custom", uuidA), repo("other", uuidB, "src")}
	first := &Thread{ID: "one", RepoID: "a", Title: "Export", Provider: ProviderCodex}
	second := &Thread{ID: "two", RepoID: "b", Title: "Export", Provider: ProviderCodex}
	app.Threads = []*Thread{second, first}
	labels := app.workspaceLabels()
	if len(labels) != 2 || labels["a"] != "01 · Export" || labels["b"] != "02 · Export" {
		t.Fatalf("aliases: %v", labels)
	}
	slices.Reverse(app.Repos)
	slices.Reverse(app.Threads)
	second.Pinned = true
	if app.workspaceName(app.Repos[3]) != "01 · Export" {
		t.Fatal("reordering changed the label")
	}
	second.CustomTitle = "Refactor"
	if labels = app.workspaceLabels(); labels["b"] != "Refactor" || labels["a"] != "Export" {
		t.Fatalf("renaming should resolve a collision: %v", labels)
	}
	first.Title = "修复导出"
	rows, snap := app.buildSidebarRows(app.workspaceLabels())
	if !slices.ContainsFunc(rows, func(row sidebarRow) bool {
		return row.kind == sidebarRowRepo && row.repoID == "a" && row.repoName == uuidA
	}) || snap.reposByID["a"].Name != first.Title {
		t.Fatal("only the display name should follow the session title")
	}
	if app.Repos[3].Name != uuidA || first.CustomTitle != "" || second.Title != "Export" {
		t.Fatal("the display pass changed stored data")
	}
}

func TestWorkspaceLabelsFallback(t *testing.T) {
	app, _ := newHeadlessApp(true, "zh-Hans")
	defer app.Close()
	const id = "00000000-0000-4000-8000-000000000001"
	r := Repo{ID: "test", Path: filepath.Join("example", id), Name: id}
	app.Repos = []Repo{r}
	app.Threads = nil
	fallback := app.t("app.menu.workspace")
	if got := app.workspaceName(r); got != fallback {
		t.Fatalf("empty folder: %q", got)
	}
	app.Threads = []*Thread{{RepoID: r.ID, Title: "One", Provider: ProviderCodex}, {RepoID: r.ID, Title: "Two", Provider: ProviderCodex}}
	if got := app.workspaceName(r); got != providerDisplayName(ProviderCodex)+" "+fallback {
		t.Fatalf("multiple topics: %q", got)
	}
	app.Threads[0].Provider = ProviderClaude
	if got := app.workspaceName(r); got != fallback {
		t.Fatalf("mixed providers: %q", got)
	}
	app.Threads = app.Threads[:1]
	app.Threads[0].Title = id
	if got := app.workspaceName(r); strings.Contains(got, id) {
		t.Fatal("session repeats UUID")
	}
	app.Threads[0].Title = strings.Repeat("界", 26)
	if got := app.workspaceName(r); got != strings.Repeat("界", 24)+"…" {
		t.Fatalf("Unicode: %q", got)
	}
}

func TestWorkspaceLabelsFollowAgentRename(t *testing.T) {
	for _, theme := range []int{1, 2} {
		a := NewApp()
		a.DisableLiveTerminal()
		a.PrepareLiveWorkspace()
		defer a.Close()
		a.ThemeMode = theme
		const id = "00000000-0000-4000-8000-000000000001"
		r := Repo{ID: "project", Path: filepath.Join(t.TempDir(), id), Name: id, NonGit: true}
		a.Repos = []Repo{r}
		th := &Thread{ID: "session", Title: "OldTopic", Provider: ProviderCodex, RepoID: r.ID, WorktreePath: r.Path, Workspace: WorkspaceMainRepo, Status: StatusReady}
		a.Threads = []*Thread{th}
		a.openThreadInPane(a.focusedPane(), th.ID)
		tt := ui.NewTester(a.View, 1320, 840)
		tt.SetLocale("en")
		tt.Frame()
		if !tt.HasExactText("OldTopic") {
			t.Fatal("missing initial workspace")
		}
		tt.Advance(300 * time.Millisecond)
		clickDuringOutput(t, tt, "OldTopic", func() {
			a.applyAgentEvent(th, &Message{}, agent.Event{Kind: agent.EventSessionInfo, SessionTitle: "NewTopic"}, nil, false)
			tt.Frame()
		})
		if !a.RepoCollapsed[r.ID] {
			t.Error("workspace click lost during rename")
		}
		tt.Frame()
		tt.Frame()
		for _, text := range tt.Texts() {
			if strings.Contains(text, "OldTopic") {
				t.Errorf("stale workspace label %q", text)
			}
		}
		if !tt.HasExactText("NewTopic") || a.workspaceName(r) != "NewTopic" {
			t.Fatal("missing new workspace title")
		}
	}
}
