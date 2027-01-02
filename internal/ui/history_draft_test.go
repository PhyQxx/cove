package coveui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestHistoryDraftEditableUntilExplicitSend(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	a.PrepareLiveWorkspace()
	originalDir, targetDir := t.TempDir(), t.TempDir()
	a.registerRealRepo(historyDirectory(originalDir))
	original := a.activeTab()
	original.NewPrompt = "未发送的原草稿"
	original.NewSessionMode = NewSessionMainRepo
	tester := ui.NewTester(a.View, 1320, 840)
	tester.SetLocale("zh-Hans")
	draft := "接续《中文项目》\n【用户】改进界面\n【助手】已完成第一步\n--- Request ---\n"
	info := historyDirectory(targetDir)
	a.runOnUI(func() { a.openHistoryDraft(info, draft) })
	tester.Frame()
	tester.Frame()
	tab := a.activeTab()
	if tab == original || tab.ThreadID != "" || len(a.Threads) != 0 || tab.NewPrompt != draft ||
		tab.NewSessionMode != NewSessionMainRepo || a.Repos[tab.NewRepoIdx].Path != targetDir {
		t.Fatalf("expected a new unsent draft in the original directory: %+v", tab)
	}
	if original.NewPrompt != "未发送的原草稿" || a.Repos[original.NewRepoIdx].Path != originalDir {
		t.Fatal("unrelated tab changed")
	}
	tester.Type("继续第二步")
	if tab.NewPrompt != draft+"继续第二步" || len(a.Threads) != 0 {
		t.Fatalf("caret or draft was lost: %q", tab.NewPrompt)
	}
	tester.Key(0, ui.KeyEnter)
	if len(a.Threads) != 1 || a.Threads[0].WorktreePath != targetDir || a.Threads[0].Messages[0].Text != draft+"继续第二步" {
		t.Fatal("manual send did not start exactly one independent session in the right folder")
	}
}

func TestHistoryDraftResolvesWorkspaces(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	a.PrepareLiveWorkspace()
	root, worktree := t.TempDir(), t.TempDir()
	a.Repos = []Repo{{ID: "original", Path: root, Worktrees: []RepoWorktree{{Path: worktree, Branch: "feature"}}}}
	a.openHistoryDraft(historyDirectory(filepath.ToSlash(root)), "main")
	if tab := a.activeTab(); tab.NewSessionMode != NewSessionMainRepo || len(a.Repos) != 1 {
		t.Fatal("case or slash differences duplicated an existing folder")
	}
	a.openHistoryDraft(historyDirectory(worktree), "worktree")
	if tab := a.activeTab(); tab.NewSessionMode != NewSessionExistingWorktree || tab.TargetWorktreePath != worktree || tab.TargetBranch != "feature" || tab.TargetRepoID != "original" {
		t.Fatalf("wrong worktree: %+v", tab)
	}
	for _, dir := range []string{"", "默认安装目录", filepath.Join(root, "missing")} {
		a.openHistoryDraft(historyDirectory(dir), "editable")
		if tab := a.activeTab(); tab.NewSessionMode != NewSessionQuick || tab.TargetWorktreePath != "" || tab.NewPrompt != "editable" || len(a.Repos) != 1 || a.pendingToast == "" {
			t.Fatalf("missing folder must not fall through to current project: %+v", tab)
		}
	}
}

func TestHistoryDraftAfterAddingFolder(t *testing.T) {
	for _, action := range []string{"send", "reordered", "removed", "missing", "worktree", "replaced"} {
		t.Run(action, func(t *testing.T) {
			a := NewApp()
			a.DisableLiveTerminal()
			a.PrepareLiveWorkspace()
			defer a.Close()
			first, second := t.TempDir(), t.TempDir()
			if action == "worktree" {
				a.Repos = []Repo{{ID: "git", Path: t.TempDir(), Worktrees: []RepoWorktree{{Path: first, Branch: "feature"}, {Path: t.TempDir(), Branch: "other"}}}}
			}
			tt := ui.NewTester(a.View, 1320, 840)
			tt.SetLocale("en")
			a.runOnUI(func() { a.openHistoryDraft(historyDirectory(first), "continue in A") })
			tt.Frame()
			tt.Frame()
			draft := a.activeTab()
			repoID := a.Repos[draft.NewRepoIdx].ID
			a.runOnUI(func() { a.handlePickedDirectory(historyDirectory(second)) })
			tt.Frame()
			tt.Frame()
			if a.activeTab() == draft || len(a.Repos) != 2 {
				t.Fatal("expected a new tab for B")
			}
			a.runOnUI(func() {
				p := a.focusedPane()
				a.closeTab(p, p.ActiveTab)
				switch action {
				case "reordered":
					a.Repos[0], a.Repos[1] = a.Repos[1], a.Repos[0]
				case "replaced":
					a.repoByID(repoID).Path = second
				case "removed":
					a.removeRepo(repoID)
				case "missing":
					if err := os.Remove(first); err != nil {
						t.Fatal(err)
					}
				case "worktree":
					r := a.repoByID(repoID)
					r.Worktrees = r.Worktrees[1:]
				}
			})
			tt.Frame()
			tt.Frame()
			if a.activeTab() != draft {
				t.Fatal("did not return to the original draft")
			}
			if err := tt.Focus(a.t("blank.placeholder")); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if action == "send" || action == "reordered" {
				if len(a.Threads) != 1 {
					t.Fatalf("got %d sessions", len(a.Threads))
				}
				if th := a.Threads[0]; th.RepoID != repoID || th.WorktreePath != first {
					t.Fatalf("wrong folder %q, want %q", th.WorktreePath, first)
				}
			} else if len(a.Threads) != 0 || draft.NewPrompt != "continue in A" || draft.ThreadID != "" {
				t.Fatal("invalid target must leave the draft unsent")
			}
			if action == "removed" {
				summaryClick(t, tt, a.t("sidebar.addRepoTitle")+" ▾")
				summaryClick(t, tt, a.Repos[0].Name)
				if err := tt.Focus(a.t("blank.placeholder")); err != nil {
					t.Fatal(err)
				}
				tt.Key(0, ui.KeyEnter)
				if len(a.Threads) != 1 || a.Threads[0].WorktreePath != second {
					t.Fatal("explicitly selecting B must allow sending the preserved draft there")
				}
			}
		})
	}
}

func TestBlankDraftAfterRemovingRepo(t *testing.T) {
	for _, removeTarget := range []bool{false, true} {
		a := NewApp()
		a.DisableLiveTerminal()
		a.PrepareLiveWorkspace()
		defer a.Close()
		a.registerRealRepo(historyDirectory(t.TempDir()))
		original := a.registerRealRepo(historyDirectory(t.TempDir()))
		tab := a.activeTab()
		tab.NewSessionMode = NewSessionMainRepo
		tab.NewRepoIdx = 0
		tab.NewPrompt = "change in A"
		tt := ui.NewTester(a.View, 1320, 840)
		tt.SetLocale("en")
		tt.Frame()
		extra := historyDirectory(t.TempDir())
		a.runOnUI(func() { a.handlePickedDirectory(extra) })
		tt.Frame()
		a.runOnUI(func() {
			p := a.focusedPane()
			a.closeTab(p, p.ActiveTab)
			a.removeRepo(a.Repos[0].ID)
			if removeTarget {
				a.removeRepo(original.ID)
			}
		})
		tt.Frame()
		if a.activeTab() != tab {
			t.Fatal("wrong tab")
		}
		if err := tt.Focus(a.t("blank.placeholder")); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if removeTarget {
			if len(a.Threads) != 0 || tab.NewPrompt != "change in A" {
				t.Error("removed target redirected draft")
			}
		} else if len(a.Threads) != 1 || a.Threads[0].WorktreePath != original.Path {
			t.Error("draft did not launch in A")
		}
	}
}

func TestHistoryDraftRequiresExplicitAgentChange(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	a.PrepareLiveWorkspace()
	defer a.Close()
	a.EnabledAgents = map[Provider]bool{ProviderOpenCode: true, ProviderCodex: true}
	a.LastProvider = ProviderCodex
	tt := ui.NewTester(a.View, 1320, 840)
	tt.SetLocale("en")
	target := historyDirectory(t.TempDir())
	a.runOnUI(func() {
		a.openHistoryRequest(target, historyDraft{Draft: "sample excerpt", SourceID: "fake", Provider: ProviderOpenCode})
	})
	tt.Frame()
	tab := a.activeTab()
	if tab.NewProvider != ProviderOpenCode {
		t.Fatal("wrong initial agent")
	}
	a.runOnUI(func() { a.EnabledAgents[ProviderOpenCode] = false; a.markChat() })
	tt.Frame()
	if err := tt.Focus(a.t("blank.placeholder")); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(a.Threads) != 0 || tab.NewPrompt != "sample excerpt" || tab.NewProvider != ProviderOpenCode {
		t.Fatal("disabled agent redirected history draft")
	}
	a.openModelPicker(a.focusedPane(), tab, true, tab.NewProvider, target.Root, ui.Rect{})
	tt.Frame()
	if a.ModelPicker.Provider != ProviderCodex {
		t.Fatal("available agent missing from picker")
	}
	a.applyPickedModel(ProviderCodex, "sample-model", "")
	a.createThreadInTab(a.focusedPane(), tab)
	if len(a.Threads) != 1 || a.Threads[0].Provider != ProviderCodex {
		t.Fatal("explicit switch failed")
	}
}
