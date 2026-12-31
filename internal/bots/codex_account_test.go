package bots

import (
	"context"
	"strings"
	"testing"

	"cove/internal/agent"
)

func TestSetCodexAccountPersistsAndClearsSessions(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{
		Name:      "AcctBot",
		Provider:  "codex",
		Model:     "gpt-6.2",
		OwnerName: "Owner",
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	chatID := b.Chats[0].ID
	if err := mgr.SetChatSessionID(b.ID, chatID, "sess-home"); err != nil {
		t.Fatalf("SetChatSessionID: %v", err)
	}

	if err := mgr.SetCodexAccount(b.ID, "codex-acc-1"); err != nil {
		t.Fatalf("SetCodexAccount: %v", err)
	}
	bot := mgr.BotByID(b.ID)
	if bot == nil || bot.CodexAccountID != "codex-acc-1" {
		t.Fatalf("CodexAccountID = %+v, want codex-acc-1", bot)
	}
	if got := bot.Chats[0].SessionID; got != "" {
		t.Fatalf("chat SessionID after account switch = %q, want cleared", got)
	}
	disk, err := mgr.Store().LoadBot(b.Slug)
	if err != nil {
		t.Fatalf("LoadBot: %v", err)
	}
	if disk.CodexAccountID != "codex-acc-1" {
		t.Fatalf("codex_account_id not persisted in bot.json: %+v", disk)
	}

	// Rebinding again re-clears sessions; setting the same value is a no-op that
	// must not resurrect session IDs.
	if err := mgr.SetChatSessionID(b.ID, chatID, "sess-next"); err != nil {
		t.Fatalf("SetChatSessionID(2): %v", err)
	}
	if err := mgr.SetCodexAccount(b.ID, "codex-acc-1"); err != nil {
		t.Fatalf("SetCodexAccount(same): %v", err)
	}
	if got := mgr.BotByID(b.ID).Chats[0].SessionID; got != "sess-next" {
		t.Fatalf("same-account SetCodexAccount cleared SessionID = %q", got)
	}

	if err := mgr.SetCodexAccount(b.ID, ""); err != nil {
		t.Fatalf("SetCodexAccount(clear): %v", err)
	}
	bot = mgr.BotByID(b.ID)
	if bot.CodexAccountID != "" {
		t.Fatalf("CodexAccountID after clear = %q, want empty", bot.CodexAccountID)
	}
	if got := bot.Chats[0].SessionID; got != "" {
		t.Fatalf("chat SessionID after clear = %q, want cleared", got)
	}
}

func TestClearCodexAccountRefsOnlyTouchesMatchingBots(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	make := func(name string) *Bot {
		b, err := mgr.CreateBot(CreateBotInput{Name: name, Provider: "codex", OwnerName: "Owner"})
		if err != nil {
			t.Fatalf("CreateBot(%s): %v", name, err)
		}
		return b
	}
	keep := make("KeepAcc")
	drop := make("DropAcc")
	if err := mgr.SetCodexAccount(keep.ID, "acc-x"); err != nil {
		t.Fatalf("SetCodexAccount(keep): %v", err)
	}
	if err := mgr.SetCodexAccount(drop.ID, "acc-y"); err != nil {
		t.Fatalf("SetCodexAccount(drop): %v", err)
	}

	mgr.ClearCodexAccountRefs("acc-x")
	if got := mgr.BotByID(drop.ID).CodexAccountID; got != "acc-y" {
		t.Fatalf("unrelated bot binding changed to %q", got)
	}
	if got := mgr.BotByID(keep.ID).CodexAccountID; got != "" {
		t.Fatalf("matching bot binding = %q, want cleared", got)
	}

	// Empty accountID must be a safe no-op across all bots.
	mgr.ClearCodexAccountRefs("")
	if got := mgr.BotByID(drop.ID).CodexAccountID; got != "acc-y" {
		t.Fatalf("empty ClearCodexAccountRefs wiped binding: %q", got)
	}
}

func TestGoalExecutorInjectsBotCodexHome(t *testing.T) {
	fake := &codexHomeCaptureRunner{}
	exec := NewGoalExecutor(fake, func(b *Bot) string {
		if strings.Contains(b.Purpose, "isolated") {
			return "/tmp/codex-goal-home"
		}
		return ""
	})
	b := &Bot{ID: "g1", Name: "GoalBot", Provider: "codex", Purpose: "isolated research"}
	if _, err := exec(t.Context(), b, "check goal", ""); err != nil {
		t.Fatalf("goal executor run: %v", err)
	}
	if got := envValue(fake.seenReq.Environment, "CODEX_HOME"); got != "/tmp/codex-goal-home" {
		t.Fatalf("goal CODEX_HOME = %q, want /tmp/codex-goal-home", got)
	}

	b2 := &Bot{ID: "g2", Name: "GoalBot", Provider: "codex"}
	if _, err := exec(t.Context(), b2, "check goal", ""); err != nil {
		t.Fatalf("goal executor run(2): %v", err)
	}
	if got := envValue(fake.seenReq.Environment, "CODEX_HOME"); got != "" {
		t.Fatalf("goal CODEX_HOME without resolver hit = %q, want empty", got)
	}
}

type codexHomeCaptureRunner struct {
	seenReq agent.RunRequest
}

func (r *codexHomeCaptureRunner) Start(_ context.Context, req agent.RunRequest, _ func(agent.Event)) (*agent.RunHandle, error) {
	r.seenReq = req
	done := make(chan struct{})
	close(done)
	return agent.NewRunHandle(func() {}, done), nil
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return strings.TrimPrefix(env[i], prefix)
		}
	}
	return ""
}
