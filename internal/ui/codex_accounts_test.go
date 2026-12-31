package coveui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/config"
)

func TestCodexAccountsPersistenceAndEnvInjection(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "preferences.json")
	app, _ := newHeadlessApp(false, "en")
	defer app.Close()
	app.PrefsPath = prefsPath

	workDir := filepath.Join(t.TempDir(), "codex-work")
	persDir := filepath.Join(t.TempDir(), "codex-personal")

	work, err := app.AddCodexAccount("Work", workDir)
	if err != nil {
		t.Fatalf("AddCodexAccount Work: %v", err)
	}
	personal, err := app.AddCodexAccount("Personal", persDir)
	if err != nil {
		t.Fatalf("AddCodexAccount Personal: %v", err)
	}

	app.SetDefaultCodexAccount(work.ID)
	if app.DefaultCodexAccount != work.ID {
		t.Fatalf("DefaultCodexAccount = %q, want %q", app.DefaultCodexAccount, work.ID)
	}

	th := &Thread{
		ID:             "thread-codex-1",
		Title:          "Test Codex",
		Provider:       ProviderCodex,
		CodexAccountID: personal.ID,
	}
	app.Threads = append(app.Threads, th)
	app.savePreferences()

	prefs, err := config.Load(prefsPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	reloaded := NewApp()
	reloaded.DisableLiveTerminal()
	reloaded.ApplyPreferences(prefsPath, prefs)
	defer reloaded.Close()
	if len(reloaded.CodexAccounts) != 2 || reloaded.DefaultCodexAccount != work.ID {
		t.Fatalf("reloaded accounts=%+v default=%q", reloaded.CodexAccounts, reloaded.DefaultCodexAccount)
	}
	reloadedTh := reloaded.threadByID(th.ID)
	if reloadedTh == nil || reloadedTh.CodexAccountID != personal.ID {
		t.Fatalf("reloaded thread CodexAccountID = %v, want %q", reloadedTh, personal.ID)
	}

	// Effective account on thread overrides default; fallback thread uses default.
	req := agent.RunRequest{Provider: agent.ProviderCodex}
	reloaded.applyCodexAccount(&req, reloaded.effectiveCodexAccountID(reloadedTh))
	if got := envValue(req.Environment, "CODEX_HOME"); got != persDir {
		t.Fatalf("thread CODEX_HOME = %q, want %q", got, persDir)
	}

	reqDefault := agent.RunRequest{Provider: agent.ProviderCodex}
	reloaded.applyCodexAccount(&reqDefault, reloaded.effectiveCodexAccountID(&Thread{Provider: ProviderCodex}))
	if got := envValue(reqDefault.Environment, "CODEX_HOME"); got != workDir {
		t.Fatalf("default CODEX_HOME = %q, want %q", got, workDir)
	}

	// Non-Codex provider must never receive CODEX_HOME.
	reqClaude := agent.RunRequest{Provider: agent.ProviderClaude}
	reloaded.applyCodexAccount(&reqClaude, personal.ID)
	if reqClaude.Environment != nil {
		t.Fatalf("claude Environment = %v, want nil", reqClaude.Environment)
	}

	// Removing Personal clears thread override back to default.
	reloaded.RemoveCodexAccount(personal.ID)
	if reloadedTh.CodexAccountID != "" {
		t.Fatalf("thread CodexAccountID after remove = %q, want empty", reloadedTh.CodexAccountID)
	}
	if len(reloaded.CodexAccounts) != 1 {
		t.Fatalf("remaining accounts = %d, want 1", len(reloaded.CodexAccounts))
	}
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

func TestCodexAccountBotsBindingResolutionAndRemoval(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "preferences.json")
	app, _ := newHeadlessApp(false, "en")
	defer app.Close()
	app.PrefsPath = prefsPath
	app.ShowOnboarding = false

	workHome := filepath.Join(t.TempDir(), "codex-ws")
	personalHome := filepath.Join(t.TempDir(), "codex-personal")
	app.CodexAccounts = []config.CodexAccount{
		{ID: "codex-ws", Name: "ws", CodexHome: workHome},
		{ID: "codex-personal", Name: "Personal", CodexHome: personalHome},
	}
	app.DefaultCodexAccount = "codex-ws"

	mgr := app.ensureBotsManager()
	if mgr == nil {
		t.Fatal("ensureBotsManager returned nil")
	}
	bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "StarBot", Provider: "codex", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	// Unbound bot follows the app default account.
	if got := app.effectiveBotCodexAccountID(bot); got != "codex-ws" {
		t.Fatalf("unbound bot account = %q, want codex-ws", got)
	}
	req := agent.RunRequest{Provider: agent.ProviderCodex}
	app.applyCodexAccount(&req, app.effectiveBotCodexAccountID(bot))
	if got := envValue(req.Environment, "CODEX_HOME"); got != workHome {
		t.Fatalf("unbound bot CODEX_HOME = %q, want %q", got, workHome)
	}

	// Explicit binding wins; unknown IDs fall back to the default account.
	if err := mgr.SetCodexAccount(bot.ID, "codex-personal"); err != nil {
		t.Fatalf("SetCodexAccount: %v", err)
	}
	if got := app.effectiveBotCodexAccountID(bot); got != "codex-personal" {
		t.Fatalf("bound bot account = %q, want codex-personal", got)
	}
	if err := mgr.SetCodexAccount(bot.ID, "codex-gone"); err != nil {
		t.Fatalf("SetCodexAccount(stale): %v", err)
	}
	if got := app.effectiveBotCodexAccountID(bot); got != "codex-ws" {
		t.Fatalf("stale-bound bot account = %q, want default codex-ws", got)
	}

	// Removing an account clears bot bindings that reference it.
	if err := mgr.SetCodexAccount(bot.ID, "codex-personal"); err != nil {
		t.Fatalf("SetCodexAccount(rebind): %v", err)
	}
	app.RemoveCodexAccount("codex-personal")
	if got := mgr.BotByID(bot.ID).CodexAccountID; got != "" {
		t.Fatalf("bot CodexAccountID after RemoveCodexAccount = %q, want empty", got)
	}
	if len(app.CodexAccounts) != 1 {
		t.Fatalf("remaining accounts = %d, want 1", len(app.CodexAccounts))
	}
}

func TestCodexAccountBotChatPickerUI(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, "en")
			defer app.Close()
			app.PrefsPath = filepath.Join(t.TempDir(), "preferences.json")
			app.ShowOnboarding = false
			app.CLIStatus = map[agent.Provider]agent.CLIStatus{
				agent.ProviderCodex: {Provider: agent.ProviderCodex, Installed: true, Path: "/usr/local/bin/codex"},
			}
			app.EnabledAgents[ProviderCodex] = true

			workHome := filepath.Join(t.TempDir(), "codex-ws")
			if err := os.MkdirAll(workHome, 0o700); err != nil {
				t.Fatal(err)
			}
			app.CodexAccounts = []config.CodexAccount{
				{ID: "codex-ws", Name: "ws", CodexHome: workHome},
			}

			mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatal(err)
			}
			bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "StarBot", Provider: "codex", OwnerName: "Owner"})
			if err != nil {
				t.Fatal(err)
			}
			app.InitBotsManager(mgr)
			app.openBotChat(bot.ID, bot.Chats[0].ID)
			app.setActivePage("bots")
			tester.Frame()

			// The composer chip shows the effective account (default label when unbound).
			if err := tester.Click(app.t("settings.agents.codexAccountDefaultShort") + " ▾"); err != nil {
				t.Fatalf("click codex account chip: %v", err)
			}
			tester.Frame()
			st := app.ensureBotsState()
			if !st.acctPickerOpen || st.acctPickerBotID != bot.ID {
				t.Fatalf("expected account picker open for bot, got %+v", st.acctPickerOpen)
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" && !tc.dark {
				savePNG(t, filepath.Join(dir, "codex-accounts-bot-picker-light.png"), tester.Image())
			}

			if err := tester.Click("ws"); err != nil {
				t.Fatalf("click account row ws: %v", err)
			}
			tester.Frame()
			if got := mgr.BotByID(bot.ID).CodexAccountID; got != "codex-ws" {
				t.Fatalf("bot CodexAccountID after pick = %q, want codex-ws", got)
			}
			if st.acctPickerOpen {
				t.Fatal("expected account picker closed after pick")
			}
		})
	}
}

func TestCodexAccountsSettingsAndChatSwitcherUI(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, "en")
			defer app.Close()
			app.PrefsPath = filepath.Join(t.TempDir(), "preferences.json")
			app.ShowOnboarding = false
			app.CLIStatus = map[agent.Provider]agent.CLIStatus{
				agent.ProviderCodex: {Provider: agent.ProviderCodex, Installed: true, Path: "/usr/local/bin/codex"},
			}
			app.EnabledAgents[ProviderCodex] = true

			workHome := filepath.Join(t.TempDir(), "codex-work")
			if err := os.MkdirAll(workHome, 0o700); err != nil {
				t.Fatal(err)
			}
			app.CodexAccounts = []config.CodexAccount{
				{ID: "codex-work", Name: "Work", CodexHome: workHome},
			}

			// Open Settings -> Agents and render.
			app.SettingsSection = settingsSecAgents
			app.OpenSettings()
			tester.Frame()

			click := func(label string) {
				t.Helper()
				if err := tester.Click(label); err != nil {
					t.Fatal(err)
				}
			}

			// Open Add account form and cancel to verify interactive rendering.
			click(app.t("settings.agents.codexAccountAdd"))
			tester.Frame()
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" && !tc.dark {
				savePNG(t, filepath.Join(dir, "codex-accounts-settings-light.png"), tester.Image())
			}
			if !app.codexAddingAccount {
				t.Fatalf("expected codexAddingAccount=true")
			}
			click(app.t("common.cancel"))
			tester.Frame()
			if app.codexAddingAccount {
				t.Fatalf("expected codexAddingAccount=false after cancel")
			}

			// Close Settings, bind a Codex thread, and open the chat account switcher.
			app.closeSettings()
			th := &Thread{
				ID:       "th-codex-ui",
				Title:    "Codex Thread",
				Provider: ProviderCodex,
				ModelID:  "gpt-5.4",
			}
			app.Threads = append(app.Threads, th)
			tab := app.activeTab()
			tab.bindThread(th)
			app.ActiveThreadID = th.ID
			app.markChat()
			tester.Frame()

			click(app.t("settings.agents.codexAccountDefaultShort") + " ▾")
			tester.Frame()
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" && !tc.dark {
				savePNG(t, filepath.Join(dir, "codex-accounts-switcher-light.png"), tester.Image())
			}
			if !app.SimplePicker.Open || app.SimplePicker.Kind != "codex-account" {
				t.Fatalf("expected codex-account SimplePicker open, got %+v", app.SimplePicker)
			}
			click("Work")
			tester.Frame()
			if th.CodexAccountID != "codex-work" {
				t.Fatalf("thread CodexAccountID = %q, want codex-work", th.CodexAccountID)
			}
		})
	}
}
