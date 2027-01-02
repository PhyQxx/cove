package coveui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"cove/internal/git"
)

type historyDraft struct {
	Draft, SourceID string
	Provider        Provider
}

// Keep the exact original directory, including a subdirectory of a checkout.
// A missing path or a descriptive archive label must never select another repo.
func historyDirectory(dir string) git.RepoInfo {
	dir = cleanWorktreePath(dir)
	if !filepath.IsAbs(dir) {
		return git.RepoInfo{}
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return git.RepoInfo{}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		if info, err := git.InspectRepo(context.Background(), dir); err == nil {
			info.Root = dir
			return info
		}
	}
	return git.RepoInfo{Root: dir, Name: filepath.Base(dir)}
}

func (a *App) openHistoryDraft(info git.RepoInfo, draft string) {
	a.openHistoryRequest(info, historyDraft{Draft: draft})
}

func (a *App) openHistoryRequest(info git.RepoInfo, req historyDraft) {
	if a.remoteWorkspace() != nil || a.ShowOnboarding || a.ShowSettings {
		a.toast(a.t("toast.historyLocalOnly"))
		return
	}
	if req.Provider != "" && !a.canSelectAgent(req.Provider) {
		a.toast(a.agentUnavailableLabel(req.Provider))
		return
	}
	tab := a.openBlankTabInMode(a.focusedPane(), NewSessionQuick)
	if p := req.Provider; p != "" {
		tab.NewProvider = p
		tab.NewModelID = a.defaultModelIDFor(p)
		tab.NewEffort = a.defaultEffortFor(p)
		tab.NewMode = a.defaultModeFor(p)
		tab.NewServiceTier = ""
	}
	draft := req.Draft
	// An earlier continuation can itself appear inside the imported history.
	if i := strings.LastIndex(draft, historyRequest); i > 0 {
		draft = strings.ReplaceAll(draft[:i], historyRequest, a.t("archive.quoted")) + draft[i:]
	}
	tab.NewPrompt = draft
	tab.history = &historySummary{sourceID: req.SourceID}
	tab.NewPromptCaret = utf8.RuneCountInString(draft)
	if info.Root == "" {
		a.toast(a.t("toast.historyMissingDir"))
		return
	}
	for i, repo := range a.Repos {
		if repo.IsDemo {
			continue
		}
		if sameWorktreePath(repo.Path, info.Root) {
			tab.NewRepoIdx, tab.NewSessionMode = i, NewSessionMainRepo
			tab.bindHistoryRepo(repo)
			return
		}
		for _, wt := range a.existingWorktreesForRepo(repo.ID) {
			if sameWorktreePath(wt.WorktreePath, info.Root) {
				tab.NewRepoIdx, tab.NewSessionMode = i, NewSessionExistingWorktree
				tab.TargetRepoID, tab.TargetWorktreePath = repo.ID, wt.WorktreePath
				tab.TargetBranch, tab.TargetBaseBranch = wt.Branch, wt.BaseBranch
				tab.bindHistoryRepo(repo)
				return
			}
		}
	}
	repo := a.registerRealRepo(info)
	tab.NewSessionMode = NewSessionMainRepo
	tab.NewRepoIdx = a.repoIndexByID(repo.ID)
	tab.bindHistoryRepo(repo)
	a.savePreferences()
}

// NewRepoIdx is a picker position, not a stable launch target. Only opening
// a draft or explicitly selecting a repository changes this binding.
type historyTarget struct {
	repoID, root string
}

func (tab *ChatTab) bindHistoryRepo(repo Repo) {
	if h := tab.history; h != nil {
		h.target = historyTarget{repo.ID, repo.Path}
	}
}

func (a *App) resolveHistoryRepo(tab *ChatTab) bool {
	if tab.history == nil {
		return tab.NewRepoIdx >= 0
	}
	target := tab.history.target
	for i, r := range a.Repos {
		if !r.IsDemo && r.ID == target.repoID && sameWorktreePath(r.Path, target.root) {
			tab.NewRepoIdx = i
			return true
		}
	}
	return false
}

func (a *App) historyLaunchDir(tab *ChatTab) string {
	if !a.resolveHistoryRepo(tab) {
		return ""
	}
	repo := a.Repos[tab.NewRepoIdx]
	if tab.NewSessionMode == NewSessionMainRepo {
		return expandHome(repo.Path)
	}
	if !repo.supportsWorktrees() {
		return ""
	}
	if tab.NewSessionMode == NewSessionWorktree && tab.TargetWorktreePath == "" {
		return expandHome(repo.Path)
	}
	if tab.TargetRepoID == repo.ID {
		for _, wt := range a.existingWorktreesForRepo(repo.ID) {
			if sameWorktreePath(wt.WorktreePath, tab.TargetWorktreePath) {
				return expandHome(wt.WorktreePath)
			}
		}
	}
	return ""
}

// Network folders can take time to stat. Recheck the binding on the UI
// thread after the lookup, and never send a draft edited in the meantime.
func (a *App) sendHistoryDraft(pane *ChatPane, tab *ChatTab) {
	h := tab.history
	if h.checking {
		return
	}
	dir := a.historyLaunchDir(tab)
	if dir == "" {
		a.toast(a.t("history.directory"))
		return
	}
	target, prompt, mode := h.target, tab.NewPrompt, tab.NewSessionMode
	provider, model, branch := tab.NewProvider, tab.NewModelID, tab.NewBranchIdx
	effort, tier, permission := tab.NewEffort, tab.NewServiceTier, tab.NewMode
	atts := cloneAttachments(tab.Attachments)
	h.checking = true
	finish := func(ok bool) {
		h.checking = false
		if tab.history != h || tab.ThreadID != "" || pane.currentTab() != tab || !slices.Contains(a.Panes, pane) ||
			tab.summarizingHistory() || tab.NewPrompt != prompt || tab.NewSessionMode != mode || h.target != target ||
			tab.NewProvider != provider || tab.NewModelID != model || tab.NewBranchIdx != branch ||
			tab.NewEffort != effort || tab.NewServiceTier != tier || tab.NewMode != permission ||
			!slices.EqualFunc(atts, tab.Attachments, func(x, y Attachment) bool { return x.ID == y.ID && x.Path == y.Path }) {
			return
		}
		if !ok || a.historyLaunchDir(tab) != dir {
			a.toast(a.t("history.directory"))
			return
		}
		a.startThreadInTab(pane, tab)
	}
	exists := func() bool {
		st, err := os.Stat(dir)
		return err == nil && st.IsDir()
	}
	if a.Win == nil {
		finish(exists())
		return
	}
	go func() {
		ok := exists()
		a.runOnUI(func() { finish(ok) })
	}()
}
