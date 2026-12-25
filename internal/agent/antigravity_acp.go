package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// AuthModeGeminiAPIKey selects Antigravity's native Gemini Developer API key
// ACP authentication method (`authenticate` with `methodId: "gemini-api-key"`).
const AuthModeGeminiAPIKey = "gemini-api-key"

func antigravityAuthMethod(raw json.RawMessage, authMode, apiKey string) (string, error) {
	if !strings.EqualFold(strings.TrimSpace(authMode), AuthModeGeminiAPIKey) {
		return "", nil
	}
	if strings.TrimSpace(apiKey) == "" {
		return "", errors.New("Gemini API key mode is enabled for Antigravity, but no API key is configured")
	}
	type authMethod struct {
		ID string `json:"id"`
	}
	var init struct {
		AuthMethods []authMethod `json:"authMethods"`
	}
	_ = json.Unmarshal(raw, &init)
	if len(init.AuthMethods) > 0 && !slices.Contains(init.AuthMethods, authMethod{ID: AuthModeGeminiAPIKey}) {
		return "", errors.New("Antigravity CLI does not advertise gemini-api-key authentication")
	}
	return AuthModeGeminiAPIKey, nil
}

func buildAntigravityACPArgs(req RunRequest) []string {
	args := []string{"acp"}
	if NormalizePermissionMode(ProviderAntigravity, req.Mode) == ModeAgyBypass {
		args = append(args, "--dangerously-skip-permissions")
	}
	for _, dir := range req.AddDirs {
		if d := strings.TrimSpace(dir); d != "" {
			args = append(args, "--add-dir", d)
		}
	}
	return args
}

func antigravityACPModeID(req RunRequest) string {
	normMode := NormalizePermissionMode(ProviderAntigravity, req.Mode)
	if normMode == ModeAgyBypass {
		return ""
	}
	switch normMode {
	case ModeAgyPlan:
		return "plan"
	case ModeAgyAcceptEdits:
		return "accept-edits"
	default:
		return "auto"
	}
}

// startAntigravityACP runs Antigravity over its official Agent Client Protocol
// (`agy acp`) JSON-RPC 2.0 stdio transport instead of one-way headless `-p`.
// Using ACP gives Cove a live bidirectional channel for `session/request_permission`
// so commands like `gh pr create` or `git push` surface Cove's native ApprovalCard
// rather than stalling until the backend times out.
func startAntigravityACP(ctx context.Context, binPath string, req RunRequest, onEvent func(Event)) (*RunHandle, error) {
	return startAntigravityACPWithPool(ctx, nil, binPath, req, onEvent)
}

func startAntigravityACPWithPool(ctx context.Context, pool *acpSessionPool, binPath string, req RunRequest, onEvent func(Event)) (*RunHandle, error) {
	return startAntigravityACPWithArgsAndPool(ctx, pool, binPath, buildAntigravityACPArgs(req), req, onEvent)
}

func startAntigravityACPWithArgs(
	ctx context.Context,
	binPath string,
	args []string,
	req RunRequest,
	onEvent func(Event),
) (*RunHandle, error) {
	return startAntigravityACPWithArgsAndPool(ctx, nil, binPath, args, req, onEvent)
}

func startAntigravityACPWithArgsAndPool(
	ctx context.Context,
	pool *acpSessionPool,
	binPath string,
	args []string,
	req RunRequest,
	onEvent func(Event),
) (*RunHandle, error) {
	mode := antigravityACPModeID(req)
	return startACPWithPool(ctx, pool, binPath, acpConfig{
		Label:        "agy acp",
		ProviderName: "Antigravity",
		Args:         args,
		ModeID:       mode,
		ModePerTurn:  mode == "plan",
		AuthMethod: func(raw json.RawMessage) (string, error) {
			return antigravityAuthMethod(raw, req.AuthMode, req.getenv("GEMINI_API_KEY"))
		},
		ResolveMode:    resolveACPMode("agy acp", req, onEvent),
		FormatToolCall: formatAgyToolCall,
		PreTurnHook: func(sessionID string) any {
			return maxAgyTranscriptStep(sessionID)
		},
		FallbackThinking: func(sessionID string, preState any) []string {
			if preStep, ok := preState.(int); ok {
				return readAgyThinkingSince(sessionID, preStep)
			}
			return nil
		},
	}, req, onEvent)
}
