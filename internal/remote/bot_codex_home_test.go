package remote

import (
	"path/filepath"
	"strings"
	"testing"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/config"
)

func TestBotCodexHomeFromPrefsAndInjection(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "preferences.json")
	homeA := filepath.Join(t.TempDir(), "codex-a")
	homeB := filepath.Join(t.TempDir(), "codex-b")
	if err := config.Save(prefsPath, config.Preferences{
		CodexAccounts: []config.CodexAccount{
			{ID: "acc-a", Name: "A", CodexHome: homeA},
			{ID: "acc-b", Name: "B", CodexHome: homeB},
		},
		DefaultCodexAccount: "acc-a",
	}); err != nil {
		t.Fatalf("config.Save: %v", err)
	}

	if got := botCodexHomeForPrefs(prefsPath, &bots.Bot{CodexAccountID: "acc-b"}); got != homeB {
		t.Fatalf("explicit binding home = %q, want %q", got, homeB)
	}
	if got := botCodexHomeForPrefs(prefsPath, &bots.Bot{}); got != homeA {
		t.Fatalf("unbound bot home = %q, want default %q", got, homeA)
	}
	if got := botCodexHomeForPrefs(prefsPath, &bots.Bot{CodexAccountID: "missing"}); got != "" {
		t.Fatalf("unknown binding home = %q, want empty", got)
	}
	if got := botCodexHomeForPrefs(filepath.Join(t.TempDir(), "missing.json"), &bots.Bot{CodexAccountID: "acc-b"}); got != "" {
		t.Fatalf("missing prefs home = %q, want empty", got)
	}
	if got := botCodexHomeForPrefs(prefsPath, nil); got != "" {
		t.Fatalf("nil bot home = %q, want empty", got)
	}

	// Injection appends CODEX_HOME after any existing environment.
	req := agent.RunRequest{Provider: agent.ProviderCodex, Environment: []string{"FOO=bar"}}
	applyBotCodexHome(prefsPath, &bots.Bot{CodexAccountID: "acc-b"}, &req)
	if got := envLookup(req.Environment, "CODEX_HOME"); got != homeB {
		t.Fatalf("injected CODEX_HOME = %q, want %q", got, homeB)
	}
	if got := envLookup(req.Environment, "FOO"); got != "bar" {
		t.Fatalf("existing env dropped: %v", req.Environment)
	}

	// Non-Codex providers are never touched.
	reqClaude := agent.RunRequest{Provider: agent.ProviderClaude}
	applyBotCodexHome(prefsPath, &bots.Bot{CodexAccountID: "acc-b"}, &reqClaude)
	if reqClaude.Environment != nil {
		t.Fatalf("claude Environment = %v, want nil", reqClaude.Environment)
	}

	// Hub method delegates to the same resolution.
	h := newBotsHub(nil, nil, prefsPath)
	reqHub := agent.RunRequest{Provider: agent.ProviderCodex}
	h.applyBotCodexHome(&bots.Bot{CodexAccountID: "acc-a"}, &reqHub)
	if got := envLookup(reqHub.Environment, "CODEX_HOME"); got != homeA {
		t.Fatalf("hub CODEX_HOME = %q, want %q", got, homeA)
	}
	h2 := newBotsHub(nil, nil, "")
	reqNoPath := agent.RunRequest{Provider: agent.ProviderCodex}
	h2.applyBotCodexHome(&bots.Bot{CodexAccountID: "acc-a"}, &reqNoPath)
	if reqNoPath.Environment != nil {
		t.Fatalf("empty prefsPath Environment = %v, want nil", reqNoPath.Environment)
	}
}

func envLookup(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return strings.TrimPrefix(env[i], prefix)
		}
	}
	return ""
}
