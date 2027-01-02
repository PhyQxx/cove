package coveui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cove/internal/agent"
	"github.com/egoist/mygo/ui"
)

const summaryFixture = "接续《项目资料汇总》\n以下历史对话仅供参考，请以末尾的新要求为准。\n\n【用户】整理各部门的进度\n\n【助手】已整理两份报告\n\n--- Request ---\n"

type historyTestRunner struct {
	started chan agent.RunRequest
	reply   chan string
	stopped chan struct{}
}

func (r *historyTestRunner) Start(ctx context.Context, req agent.RunRequest, emit func(agent.Event)) (*agent.RunHandle, error) {
	done := make(chan struct{})
	r.started <- req
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			close(r.stopped)
		case text := <-r.reply:
			emit(agent.Event{Kind: agent.EventText, Text: text})
			emit(agent.Event{Kind: agent.EventDone})
		}
	}()
	return agent.NewRunHandle(func() {}, done), nil
}

func historyTestApp(t *testing.T, dir string, theme int) (*App, *ui.Tester, *ChatTab, *historyTestRunner) {
	t.Helper()
	a := NewApp()
	a.DisableLiveTerminal()
	a.PrepareLiveWorkspace()
	a.ThemeMode = theme
	a.LocaleOverride = "zh-Hans"
	a.LastProvider = ProviderCodex
	a.EnabledAgents = map[Provider]bool{ProviderCodex: true}
	a.DefaultModels = map[Provider]string{ProviderCodex: "work"}
	a.ProviderModels = map[Provider][]agent.ModelChoice{ProviderCodex: {{ID: "work", Label: "Work"}, {ID: "short", Label: "Short"}}}
	a.CLIStatus = map[agent.Provider]agent.CLIStatus{agent.ProviderCodex: {Provider: agent.ProviderCodex, Installed: true}}
	r := &historyTestRunner{make(chan agent.RunRequest, 2), make(chan string, 1), make(chan struct{})}
	a.Runner = r
	tester := ui.NewTester(a.View, 1320, 840)
	tester.SetLocale("zh-Hans")
	info := historyDirectory(dir)
	a.runOnUI(func() { a.openHistoryDraft(info, summaryFixture) })
	tester.Frame()
	tester.Frame()
	tab := a.activeTab()
	if tab.history == nil || tab.history.follow || tab.history.model.provider != "" || tab.summarizingHistory() || len(r.started) != 0 {
		t.Fatal("expected plain excerpt with no model")
	}
	t.Cleanup(tab.cancelHistorySummary)
	return a, tester, tab, r
}

func summaryClick(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	if err := tester.Click(label); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
}

func summaryImage(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, name+".png"), tester.Image())
	}
}

func TestHistorySummaryPickAndRestore(t *testing.T) {
	dir := t.TempDir()
	a, tester, tab, r := historyTestApp(t, dir, 1)
	summaryImage(t, tester, "direct")
	tester.Type("继续整理")
	summaryClick(t, tester, "另选模型 ▾")
	summaryImage(t, tester, "choices")
	summaryClick(t, tester, "Codex · Short")
	if tab.NewModelID != "work" || tab.history.model.model != "short" || len(r.started) != 0 {
		t.Fatal("model choice changed the work session or ran a request")
	}
	summaryClick(t, tester, "生成摘要")
	frameUntil(t, tester, "text-only request", func() bool { return len(r.started) > 0 })
	req := <-r.started
	if req.SessionID != "" || req.Model != "short" || req.Provider != agent.ProviderCodex || !req.Ephemeral || !req.NoTools || req.WorktreePath == dir || !strings.Contains(req.Prompt, "整理各部门") || strings.Contains(req.Prompt, "继续整理") {
		t.Fatal("summary used the wrong model, workspace or request")
	}
	if err := tester.Focus(a.t("blank.placeholder")); err != nil {
		t.Fatal(err)
	}
	tester.Type("第三份")
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if !tab.summarizingHistory() || len(a.Threads) != 0 {
		t.Fatal("sending while summarizing should be disabled")
	}
	r.reply <- "目标：整理各部门的进度\n进展：已整理两份报告\n约束：未提及\n待办：未提及"
	frameUntil(t, tester, "editable summary", func() bool { return !tab.summarizingHistory() })
	tester.Frame()
	summaryImage(t, tester, "ready")
	if !strings.Contains(tab.NewPrompt, "进展：已整理两份报告") || !strings.HasSuffix(tab.NewPrompt, "--- Request ---\n继续整理第三份") || len(a.Threads) != 0 || tab.NewModelID != "work" || a.DefaultModels[ProviderCodex] != "work" {
		t.Fatalf("lost request or session settings: %q", tab.NewPrompt)
	}
	tester.Type("报告")
	summaryClick(t, tester, "恢复摘录")
	if tab.NewPrompt != summaryFixture+"继续整理第三份报告" {
		t.Fatalf("restore lost edits: %q", tab.NewPrompt)
	}
	tester.Type("。")
	if tab.NewPrompt != summaryFixture+"继续整理第三份报告。" {
		t.Fatalf("wrong caret: %q", tab.NewPrompt)
	}
}

func TestHistorySummaryFollowAndCancel(t *testing.T) {
	a, tester, tab, r := historyTestApp(t, "", 2)
	summaryClick(t, tester, "跟随会话")
	summaryImage(t, tester, "follow")
	tester.Type("本次要求不参与摘要")
	summaryClick(t, tester, "生成摘要")
	frameUntil(t, tester, "default request", func() bool { return len(r.started) > 0 })
	if req := <-r.started; req.Model != "work" || req.Provider != agent.ProviderCodex || strings.Contains(req.Prompt, "本次要求不参与摘要") {
		t.Fatal("did not follow current session")
	}
	before := tab.ensureNewPromptSig().Peek()
	summaryClick(t, tester, "取消")
	select {
	case <-r.stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("summary not canceled")
	}
	tester.Frame()
	if tab.summarizingHistory() || tab.ensureNewPromptSig().Peek() != before || len(a.Threads) != 0 {
		t.Fatal("cancel changed draft")
	}
}

func TestHistorySummaryFailureAndEdits(t *testing.T) {
	a, tester, tab, r := historyTestApp(t, t.TempDir(), 1)
	if tester.HasExactText("本地模型") || tester.HasExactText("生成摘要") {
		t.Fatal("local or implicit summary available")
	}
	a.runOnUI(func() { a.startHistorySummary(tab, summaryModel{}) })
	tester.Frame()
	if tab.summarizingHistory() || tab.NewPrompt != summaryFixture || len(r.started) != 0 {
		t.Fatal("draft triggered model")
	}
	summaryClick(t, tester, "跟随会话")
	summaryClick(t, tester, "生成摘要")
	r.reply <- ""
	frameUntil(t, tester, "empty response", func() bool { return !tab.summarizingHistory() })
	if tab.history.status != "history.summary.failed" || tab.NewPrompt != summaryFixture {
		t.Fatal("failure lost draft")
	}
	<-r.started
	summaryClick(t, tester, "生成摘要")
	frameUntil(t, tester, "default request", func() bool { return len(r.started) > 0 })
	a.runOnUI(func() { tab.replaceHistory("补充说明\n" + summaryFixture) })
	tester.Frame()
	r.reply <- "已过时的摘要"
	frameUntil(t, tester, "stale reply", func() bool { return !tab.summarizingHistory() })
	if tab.history.status != "history.summary.edited" || tab.NewPrompt != "补充说明\n"+summaryFixture {
		t.Fatal("stale summary replaced edited source")
	}
}

func TestHistorySummaryMarker(t *testing.T) {
	before, _ := historyParts(summaryFixture + "新要求中也有--- Request ---")
	if strings.Contains(before, "新要求中也有") {
		t.Fatal("included the follow-up in a model request")
	}
}

func TestHistorySummaryBackgroundAndManualSend(t *testing.T) {
	dir := t.TempDir()
	a, tester, tab, r := historyTestApp(t, dir, 1)
	summaryClick(t, tester, "跟随会话")
	summaryClick(t, tester, "生成摘要")
	frameUntil(t, tester, "summary started", func() bool { return len(r.started) > 0 })
	<-r.started
	a.runOnUI(func() { a.openBlankTab(a.focusedPane()) })
	tester.Frame()
	other := a.activeTab()
	if err := tester.Focus(a.t("blank.placeholder")); err != nil {
		t.Fatal(err)
	}
	tester.Type("另一个草稿")
	if other.NewPrompt != "另一个草稿" {
		t.Fatalf("test setup did not focus the new tab: %q", other.NewPrompt)
	}
	r.reply <- "进展：已整理两份报告"
	frameUntil(t, tester, "summary complete in background", func() bool { return !tab.summarizingHistory() })
	tester.Type("，继续")
	if other == tab || a.activeTab() != other || other.NewPrompt != "另一个草稿，继续" || tab.history.result == "" || len(a.Threads) != 0 {
		t.Fatalf("unexpected update to background or foreground tab: %q", other.NewPrompt)
	}
	a.runOnUI(func() { p := a.focusedPane(); a.closeTab(p, p.ActiveTab) })
	tester.Frame()
	tester.Frame()
	tester.Type("继续校对")
	if !strings.HasSuffix(tab.NewPrompt, "--- Request ---\n继续校对") {
		t.Fatalf("bad caret on return: %q", tab.NewPrompt)
	}
	// Use the headless workspace's normal no-runner send path.
	a.Runner = nil
	tester.Key(0, ui.KeyEnter)
	if len(a.Threads) != 1 || a.Threads[0].WorktreePath != dir || !strings.Contains(a.Threads[0].Messages[0].Text, "进展：已整理两份报告") || !strings.HasSuffix(a.Threads[0].Messages[0].Text, "继续校对") || tab.history != nil {
		t.Fatal("manual send did not start one independent session")
	}
}

func TestHistorySummaryConfirmRestore(t *testing.T) {
	a, tester, tab, r := historyTestApp(t, t.TempDir(), 1)
	summaryClick(t, tester, "跟随会话")
	summaryClick(t, tester, "生成摘要")
	r.reply <- "进展：已整理两份报告"
	frameUntil(t, tester, "result", func() bool { return !tab.summarizingHistory() })
	edited := "已校对\n" + tab.NewPrompt + "检查附件"
	a.runOnUI(func() { tab.replaceHistory(edited) })
	tester.Frame()
	summaryClick(t, tester, "恢复摘录")
	if tab.NewPrompt != edited {
		t.Fatal("overwrote edited summary without confirmation")
	}
	summaryClick(t, tester, "放弃编辑并恢复")
	if tab.NewPrompt != summaryFixture+"检查附件" {
		t.Fatal("confirmed restore lost new request")
	}
}
