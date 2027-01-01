package coveui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/config"

	"github.com/egoist/mygo/ui"
)

// quotaBotRunner streams a session ID and then either a usage-limit failure or
// a plain reply, so headless bot turns can exercise the quota resume flow.
type quotaBotRunner struct {
	failText  string
	sessionID string
	reqs      []agent.RunRequest
}

func (r *quotaBotRunner) Start(_ context.Context, req agent.RunRequest, onEvent func(agent.Event)) (*agent.RunHandle, error) {
	r.reqs = append(r.reqs, req)
	done := make(chan struct{})
	go func() {
		defer close(done)
		onEvent(agent.Event{Kind: agent.EventSession, SessionID: r.sessionID})
		if r.failText != "" {
			onEvent(agent.Event{Kind: agent.EventError, Err: r.failText, Outcome: agent.TurnFailed})
			onEvent(agent.Event{Kind: agent.EventDone, Outcome: agent.TurnFailed})
			return
		}
		onEvent(agent.Event{Kind: agent.EventText, Text: "Back on track."})
		onEvent(agent.Event{Kind: agent.EventDone})
	}()
	return agent.NewRunHandle(func() {}, done), nil
}

func newBotQuotaTestApp(t *testing.T) (*App, *ui.Tester, *bots.Manager, *quotaBotRunner) {
	t.Helper()
	a := NewApp()
	a.DisableLiveTerminal()
	t.Cleanup(a.Close)
	a.ApplyPreferences(filepath.Join(t.TempDir(), "preferences.json"), config.DefaultPreferences())
	a.ShowOnboarding = false
	tester := ui.NewTester(a.View, 1320, 840)
	tester.SetLocale("en")
	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	a.InitBotsManager(mgr)
	runner := &quotaBotRunner{sessionID: "sess_synth_01"}
	a.Runner = runner
	a.CLIStatus = agentQuotaTestCLIs()
	return a, tester, mgr, runner
}

func createQuotaTestBot(t *testing.T, mgr *bots.Manager, name string) (*bots.Bot, string) {
	t.Helper()
	bot, err := mgr.CreateBot(bots.CreateBotInput{Name: name, Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	return bot, bot.Chats[0].ID
}

func lastBotChatAssistant(t *testing.T, mgr *bots.Manager, botID, chatID string) bots.BotMessage {
	t.Helper()
	bot := mgr.BotByID(botID)
	if bot == nil {
		t.Fatal("bot disappeared")
	}
	for i := len(bot.Chats) - 1; i >= 0; i-- {
		if bot.Chats[i].ID != chatID {
			continue
		}
		for j := len(bot.Chats[i].Messages) - 1; j >= 0; j-- {
			if bot.Chats[i].Messages[j].Kind == "assistant" {
				return bot.Chats[i].Messages[j]
			}
		}
	}
	t.Fatal("no assistant message in the bot chat")
	return bots.BotMessage{}
}

func availableQuotaReading() agent.Quota {
	return agent.Quota{Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 15}}}
}

func TestBotQuotaLimitedTurnOffersResume(t *testing.T) {
	a, tt, mgr, runner := newBotQuotaTestApp(t)
	bot, chatID := createQuotaTestBot(t, mgr, "QuotaBot")
	runner.failText = "您的 Coding Plan 额度已用尽，请等待额度重置"
	a.openBotChat(bot.ID, chatID)
	a.bots.composerDraft.Set("Ship the feature")
	a.sendBotChatPrompt(bot.ID, chatID)

	var msgID string
	frameUntil(t, tt, "quota-limited bot turn", func() bool {
		if a.isBotRunActive(a.botRunKey(botViewChat, bot.ID+":"+chatID)) {
			return false
		}
		msgID = lastBotChatAssistant(t, mgr, bot.ID, chatID).ID
		return msgID != "" && len(a.bots.quotaResumes) == 1
	})
	tt.Advance(300 * time.Millisecond)

	failed := lastBotChatAssistant(t, mgr, bot.ID, chatID)
	if !failed.Failed || !strings.Contains(failed.Text, "额度已用尽") {
		t.Fatalf("the failure did not surface on the bubble: %+v", failed)
	}
	e := a.bots.quotaResumes[msgID]
	if e == nil || e.armed || e.sessionID != "sess_synth_01" || e.provider != agent.ProviderClaude || e.targetID != chatID {
		t.Fatalf("the failed turn did not offer a resume: %+v", e)
	}
	shot := func(state string) {
		t.Helper()
		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			savePNG(t, filepath.Join(dir, "cove-bot-quota-"+state+".png"), tt.Image())
		}
	}
	if _, ok := tt.Find("Resume once when quota resets"); !ok || !tt.HasText("Usage limit reached") {
		t.Fatal("the usage limit failure did not offer a resume")
	}
	if len(runner.reqs) != 1 {
		t.Fatalf("offered a resume before arming: %d turns", len(runner.reqs))
	}
	shot("limited")

	if err := tt.Click("Resume once when quota resets"); err != nil {
		t.Fatal(err)
	}
	if !e.armed || !a.quota.tracked[ProviderClaude] {
		t.Fatal("the request did not arm a resume together with usage tracking")
	}
	tt.Advance(300 * time.Millisecond)
	if _, ok := tt.Find("Cancel automatic resume"); !ok || !tt.HasText("Waiting for usage to reset") {
		t.Fatal("the armed request is not shown as waiting")
	}
	shot("waiting")
	if err := tt.Click("Cancel automatic resume"); err != nil {
		t.Fatal(err)
	}
	if e.armed {
		t.Fatal("the request was not cancelled")
	}
	saved, err := config.Load(a.PrefsPath)
	if err != nil || len(saved.QuotaAgents) != 1 || saved.QuotaAgents[0] != string(ProviderClaude) {
		t.Fatalf("usage tracking turned on by the request did not persist: %v, %v", saved.QuotaAgents, err)
	}
}

func TestBotQuotaAutoResumeArmsAndContinues(t *testing.T) {
	a, tt, mgr, runner := newBotQuotaTestApp(t)
	a.quota.autoResume = map[Provider]bool{ProviderClaude: true}
	bot, chatID := createQuotaTestBot(t, mgr, "AutoBot")
	runner.failText = "您的 Coding Plan 额度已用尽，请等待额度重置"
	a.openBotChat(bot.ID, chatID)
	a.bots.composerDraft.Set("Ship the feature")
	a.sendBotChatPrompt(bot.ID, chatID)

	frameUntil(t, tt, "auto-armed bot turn", func() bool {
		if a.isBotRunActive(a.botRunKey(botViewChat, bot.ID+":"+chatID)) {
			return false
		}
		e := a.bots.quotaResumes[lastBotChatAssistant(t, mgr, bot.ID, chatID).ID]
		return e != nil && e.armed
	})
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("Waiting for usage to reset") {
		t.Fatal("the auto-armed request is not shown as waiting")
	}
	if !a.quota.tracked[ProviderClaude] {
		t.Fatal("the auto-armed request did not turn on usage tracking")
	}
	if len(runner.reqs) != 1 {
		t.Fatalf("resumed before a usage reading: %d turns", len(runner.reqs))
	}

	// The recovered turn succeeds; a failing resumed turn would arm again by design.
	runner.failText = ""
	a.resumeQuotaLimited(ProviderClaude, availableQuotaReading())
	frameUntil(t, tt, "resumed bot turn", func() bool {
		return !a.isBotRunActive(a.botRunKey(botViewChat, bot.ID+":"+chatID))
	})
	if len(runner.reqs) != 2 || runner.reqs[1].SessionID != "sess_synth_01" || !strings.Contains(runner.reqs[1].Prompt, "Continue where you left off.") {
		t.Fatalf("resume = %+v, want the continue prompt in the same session", runner.reqs[1:])
	}
	if len(a.ensureBotsState().quotaResumes) != 0 {
		t.Fatal("the auto-armed request was not consumed")
	}
}

func TestOtherBotTurnFailuresDoNotOfferResume(t *testing.T) {
	a, tt, mgr, runner := newBotQuotaTestApp(t)
	bot, chatID := createQuotaTestBot(t, mgr, "FlakyBot")
	runner.failText = "dial tcp 127.0.0.1:8080: connection refused"
	a.openBotChat(bot.ID, chatID)
	a.bots.composerDraft.Set("Ship the feature")
	a.sendBotChatPrompt(bot.ID, chatID)

	frameUntil(t, tt, "failed bot turn", func() bool {
		return !a.isBotRunActive(a.botRunKey(botViewChat, bot.ID+":"+chatID)) &&
			lastBotChatAssistant(t, mgr, bot.ID, chatID).Failed
	})
	tt.Frame()
	if len(a.bots.quotaResumes) != 0 {
		t.Fatal("an unrelated failure offered a resume")
	}
	if _, ok := tt.Find("Resume once when quota resets"); ok {
		t.Fatal("an unrelated failure offered a resume row")
	}
}

func armBotChatQuotaResume(a *App, botID, chatID, msgID string) *botQuotaResume {
	e := &botQuotaResume{
		kind: botViewChat, botID: botID, targetID: chatID, msgID: msgID,
		provider: agent.ProviderClaude, sessionID: "sess_synth_01", armed: true,
	}
	a.ensureBotsState().quotaResumes[msgID] = e
	return e
}

func TestBotQuotaResumeContinuesChatTurnOnce(t *testing.T) {
	a, tt, mgr, runner := newBotQuotaTestApp(t)
	bot, chatID := createQuotaTestBot(t, mgr, "ResumeBot")
	if err := mgr.SetChatSessionID(bot.ID, chatID, "sess_synth_01"); err != nil {
		t.Fatalf("SetChatSessionID: %v", err)
	}
	msgID := lastBotChatAssistant(t, mgr, bot.ID, chatID).ID
	armBotChatQuotaResume(a, bot.ID, chatID, msgID)
	a.quota.tracked = map[Provider]bool{ProviderClaude: true}

	a.resumeQuotaLimited(ProviderClaude, availableQuotaReading())
	frameUntil(t, tt, "resumed bot turn", func() bool {
		return !a.isBotRunActive(a.botRunKey(botViewChat, bot.ID+":"+chatID))
	})

	if len(runner.reqs) != 1 {
		t.Fatalf("got %d turns, want the resumed one", len(runner.reqs))
	}
	if req := runner.reqs[0]; req.SessionID != "sess_synth_01" || !strings.Contains(req.Prompt, "Continue where you left off.") {
		t.Fatalf("resume = %q in session %q, want the continue prompt in the same session", req.Prompt, req.SessionID)
	}
	if len(a.ensureBotsState().quotaResumes) != 0 {
		t.Fatal("the armed request was not consumed")
	}
	chat := mgr.BotByID(bot.ID).Chats[0].Messages
	if len(chat) < 3 || chat[len(chat)-2].Kind != "user" || chat[len(chat)-2].Text != "Continue where you left off." {
		t.Fatalf("the resume did not post a continue prompt into the chat: %+v", chat)
	}

	// A later reading must not resume the consumed request again.
	a.resumeQuotaLimited(ProviderClaude, availableQuotaReading())
	if len(runner.reqs) != 1 {
		t.Fatal("a later reading resumed the bot a second time")
	}
}

func TestBotQuotaResumeDropsStaleArms(t *testing.T) {
	a, tt, mgr, runner := newBotQuotaTestApp(t)
	bot, chatID := createQuotaTestBot(t, mgr, "StaleBot")
	if err := mgr.SetChatSessionID(bot.ID, chatID, "sess_synth_01"); err != nil {
		t.Fatalf("SetChatSessionID: %v", err)
	}
	msgID := lastBotChatAssistant(t, mgr, bot.ID, chatID).ID
	st := a.ensureBotsState()
	a.quota.tracked = map[Provider]bool{ProviderClaude: true}

	// A newer turn on the same chat supersedes the failed turn's offer.
	armBotChatQuotaResume(a, bot.ID, chatID, msgID)
	a.startBotChatTurn(mgr.BotByID(bot.ID), chatID, "fresh message")
	frameUntil(t, tt, "fresh bot turn", func() bool {
		return !a.isBotRunActive(a.botRunKey(botViewChat, bot.ID+":"+chatID))
	})
	if len(st.quotaResumes) != 0 || len(runner.reqs) != 1 {
		t.Fatalf("a newer turn kept the stale offer: resumes=%d reqs=%d", len(st.quotaResumes), len(runner.reqs))
	}

	// A session switch leaves the failed session unreachable.
	armBotChatQuotaResume(a, bot.ID, chatID, msgID)
	if err := mgr.SetChatSessionID(bot.ID, chatID, "sess-new"); err != nil {
		t.Fatalf("SetChatSessionID: %v", err)
	}
	a.resumeQuotaLimited(ProviderClaude, availableQuotaReading())
	if len(st.quotaResumes) != 0 || len(runner.reqs) != 1 {
		t.Fatalf("resumed a stale session: resumes=%d reqs=%d", len(st.quotaResumes), len(runner.reqs))
	}

	// A paused bot must not start turns on its own.
	armBotChatQuotaResume(a, bot.ID, chatID, msgID)
	mgr.SetChatSessionID(bot.ID, chatID, "sess_synth_01")
	if _, err := mgr.TogglePause(bot.ID); err != nil {
		t.Fatalf("TogglePause: %v", err)
	}
	a.resumeQuotaLimited(ProviderClaude, availableQuotaReading())
	if len(st.quotaResumes) != 0 || len(runner.reqs) != 1 {
		t.Fatalf("resumed a paused bot: resumes=%d reqs=%d", len(st.quotaResumes), len(runner.reqs))
	}
	if _, err := mgr.TogglePause(bot.ID); err != nil {
		t.Fatalf("TogglePause: %v", err)
	}

	// Clearing the agent's usage keeps the offer but stops waiting.
	armBotChatQuotaResume(a, bot.ID, chatID, msgID)
	a.clearAgentQuota(ProviderClaude)
	if e := st.quotaResumes[msgID]; e == nil || e.armed {
		t.Fatal("clearing the agent's usage kept the armed request")
	}
}

func TestBotQuotaResumeContinuesWorkerTurn(t *testing.T) {
	a, tt, mgr, runner := newBotQuotaTestApp(t)
	bot, _ := createQuotaTestBot(t, mgr, "WorkerBot")
	wk, err := mgr.DispatchWorker(bot.ID, "", "demo-repo", "Fix the flaky test")
	if err != nil {
		t.Fatalf("DispatchWorker: %v", err)
	}
	if err := mgr.SetWorkerSessionID(bot.ID, wk.ID, "sess_synth_01"); err != nil {
		t.Fatalf("SetWorkerSessionID: %v", err)
	}
	st := a.ensureBotsState()
	st.quotaResumes["wk-failed"] = &botQuotaResume{
		kind: botViewWorker, botID: bot.ID, targetID: wk.ID, msgID: "wk-failed",
		provider: agent.ProviderClaude, sessionID: "sess_synth_01", armed: true,
	}
	a.quota.tracked = map[Provider]bool{ProviderClaude: true}

	a.resumeQuotaLimited(ProviderClaude, availableQuotaReading())
	frameUntil(t, tt, "resumed worker turn", func() bool {
		return !a.isBotRunActive(a.botRunKey(botViewWorker, wk.ID))
	})

	if len(runner.reqs) != 1 {
		t.Fatalf("got %d turns, want the resumed one", len(runner.reqs))
	}
	if req := runner.reqs[0]; req.SessionID != "sess_synth_01" || req.Prompt != "Continue where you left off." {
		t.Fatalf("resume = %q in session %q, want the continue prompt in the worker session", req.Prompt, req.SessionID)
	}
	if len(st.quotaResumes) != 0 {
		t.Fatal("the armed request was not consumed")
	}
}
