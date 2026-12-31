package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"cove/internal/config"
)

// CodexAuthInfo summarizes offline credential and identity metadata for a
// Codex CLI home directory ($CODEX_HOME or ~/.codex).
type CodexAuthInfo struct {
	Home      string
	State     AuthState
	Source    string
	AuthMode  string
	Email     string
	PlanType  string
	AccountID string
	HasTokens bool
}

// ExpandCodexHome expands a leading ~ in raw and cleans the resulting path.
// Empty or whitespace-only inputs return "".
func ExpandCodexHome(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if raw == "~" {
				raw = home
			} else {
				raw = filepath.Join(home, raw[2:])
			}
		}
	}
	return filepath.Clean(raw)
}

// DefaultCodexHome returns the default Codex CLI home directory ($CODEX_HOME
// when set, otherwise ~/.codex).
func DefaultCodexHome() string {
	if env := ExpandCodexHome(os.Getenv("CODEX_HOME")); env != "" {
		return env
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".codex")
	}
	return ""
}

// ResolveCodexHome returns the expanded codexHome when non-empty, or falls
// back to DefaultCodexHome.
func ResolveCodexHome(codexHome string) string {
	if dir := ExpandCodexHome(codexHome); dir != "" {
		return dir
	}
	return DefaultCodexHome()
}

// CodexHomeForAccount resolves a Codex account ID against saved preferences,
// returning the expanded CODEX_HOME directory for that account ("" = default
// home). An empty accountID follows prefs.DefaultCodexAccount. Callers that
// hold live UI state should prefer their own resolution; this helper is for
// background executors that only have a prefs file path (engine, serve hub).
func CodexHomeForAccount(prefs *config.Preferences, accountID string) string {
	if prefs == nil {
		return ""
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		accountID = strings.TrimSpace(prefs.DefaultCodexAccount)
	}
	for _, acc := range prefs.CodexAccounts {
		if acc.ID == accountID {
			return ExpandCodexHome(acc.CodexHome)
		}
	}
	return ""
}

// ProbeCodexAuth inspects auth.json inside codexHome (or DefaultCodexHome when
// empty) without invoking network calls or subprocesses.
func ProbeCodexAuth(codexHome string) CodexAuthInfo {
	home, _ := os.UserHomeDir()
	return probeCodexAuthWithEnv(codexHome, home, os.Getenv)
}

func probeCodexAuthWithEnv(codexHome, home string, getenv func(string) string) CodexAuthInfo {
	env := func(key string) string {
		if getenv == nil {
			return ""
		}
		return strings.TrimSpace(getenv(key))
	}
	dir := ExpandCodexHome(codexHome)
	if dir == "" {
		dir = ExpandCodexHome(env("CODEX_HOME"))
	}
	if dir == "" && home != "" {
		dir = filepath.Join(home, ".codex")
	}

	info := CodexAuthInfo{
		Home:  dir,
		State: AuthStateUnauthenticated,
	}

	if dir != "" {
		if raw, err := os.ReadFile(filepath.Join(dir, "auth.json")); err == nil {
			var doc struct {
				AuthMode string `json:"auth_mode"`
				APIKey   string `json:"OPENAI_API_KEY"`
				Tokens   struct {
					IDToken      string `json:"id_token"`
					AccessToken  string `json:"access_token"`
					RefreshToken string `json:"refresh_token"`
					AccountID    string `json:"account_id"`
				} `json:"tokens"`
			}
			if json.Unmarshal(raw, &doc) == nil {
				info.AuthMode = strings.TrimSpace(doc.AuthMode)
				info.AccountID = strings.TrimSpace(doc.Tokens.AccountID)
				if doc.Tokens.IDToken != "" {
					email, plan := parseCodexIDTokenClaims(doc.Tokens.IDToken)
					info.Email = email
					info.PlanType = plan
				}
				if strings.TrimSpace(doc.Tokens.AccessToken) != "" ||
					strings.TrimSpace(doc.Tokens.RefreshToken) != "" ||
					strings.TrimSpace(doc.Tokens.IDToken) != "" {
					info.HasTokens = true
					info.State = AuthStateAuthenticated
					info.Source = "auth.json"
					return info
				}
				if strings.TrimSpace(doc.APIKey) != "" {
					info.State = AuthStateAuthenticated
					info.Source = "auth.json"
					return info
				}
			}
		}
	}

	if strings.TrimSpace(codexHome) == "" && env("OPENAI_API_KEY") != "" {
		info.AuthMode = "apikey"
		info.State = AuthStateAuthenticated
		info.Source = "OPENAI_API_KEY"
	}
	return info
}

func parseCodexIDTokenClaims(jwt string) (email, planType string) {
	parts := strings.Split(strings.TrimSpace(jwt), ".")
	if len(parts) < 2 {
		return "", ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", ""
	}
	var claims struct {
		Email string `json:"email"`
		Auth  struct {
			ChatGPTPlanType string `json:"chatgpt_plan_type"`
		} `json:"https://api.openai.com/auth"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return "", ""
	}
	return strings.TrimSpace(claims.Email), strings.TrimSpace(claims.Auth.ChatGPTPlanType)
}

// RunCodexLogin launches `codex login` scoped to codexHome (creating the
// directory if needed) and waits for completion or context cancellation.
func RunCodexLogin(ctx context.Context, bin, codexHome string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := ResolveCodexHome(codexHome)
	var extraEnv []string
	if dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		extraEnv = []string{"CODEX_HOME=" + dir}
	}
	home, _ := os.UserHomeDir()
	req := RunRequest{Provider: ProviderCodex, WorktreePath: home}
	cmd, err := newCLIProcess(req, bin, []string{"login"}, extraEnv)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = cmd.kill()
		<-done
		return ctx.Err()
	}
}

// RunCodexLogout launches `codex logout` scoped to codexHome.
func RunCodexLogout(ctx context.Context, bin, codexHome string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := ResolveCodexHome(codexHome)
	var extraEnv []string
	if dir != "" {
		extraEnv = []string{"CODEX_HOME=" + dir}
	}
	home, _ := os.UserHomeDir()
	req := RunRequest{Provider: ProviderCodex, WorktreePath: home}
	cmd, err := newCLIProcess(req, bin, []string{"logout"}, extraEnv)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = cmd.kill()
		<-done
		return ctx.Err()
	}
}
