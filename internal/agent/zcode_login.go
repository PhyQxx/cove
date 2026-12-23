package agent

import (
	"context"
	"os"
)

// newZCodeBigModelLogin uses the same CLI resolution and process isolation as
// a ZCode turn. The explicit BigModel login must open its browser flow rather
// than silently reuse a desktop session whose CLI entitlement may be stale.
func newZCodeBigModelLogin(bin string) (*agentProcess, error) {
	home, _ := os.UserHomeDir()
	req := RunRequest{Provider: ProviderZCode, WorktreePath: home}
	return newCLIProcess(req, bin, []string{"login", "bigmodel"}, []string{"ZCODE_CLI_BIGMODEL_REUSE_SESSION=0"})
}

// RunZCodeBigModelLogin launches the CLI's native OAuth flow. The CLI owns
// browser interaction, credential storage and account selection; Cove neither
// reads the returned credentials nor sends a model request.
func RunZCodeBigModelLogin(ctx context.Context, bin string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd, err := newZCodeBigModelLogin(bin)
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
