package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestZCodeAuthStatusDoesNotClaimLiveEntitlement(t *testing.T) {
	home := t.TempDir()
	getenv := func(string) string { return "" }
	probe := func() AuthStatus { return probeAuthStatusWithEnv(ProviderZCode, home, getenv) }
	write := func(rel string) {
		p := filepath.Join(home, ".zcode", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{\"config\":{\"placeholder\":true}}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("cli/config.json")
	if got := probe(); got.State == AuthStateAuthenticated || got.State == AuthStateConfigured {
		t.Fatalf("unrelated CLI settings must not imply login or credentials: %+v", got)
	}
	write("v2/provider_config.json")
	if got := probe(); got.State != AuthStateConfigured || got.Source != "provider_config.json" {
		t.Fatalf("stored provider configuration is unverified: %+v", got)
	}
	if got := probeAuthStatusWithEnv(ProviderZCode, home, func(key string) string {
		if key == "ZHIPU_API_KEY" {
			return "synthetic-key"
		}
		return ""
	}); got.State != AuthStateConfigured {
		t.Fatalf("API-key presence does not prove account entitlement: %+v", got)
	}
}

func TestZCodeBigModelLoginUsesNativeCommand(t *testing.T) {
	bin := os.Args[0]
	cmd, err := newZCodeBigModelLogin(bin)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cmd.Args[1:], []string{"login", "bigmodel"}) {
		t.Fatalf("unexpected login arguments: %v", cmd.Args)
	}
	var reuse string
	for _, item := range cmd.Env {
		if strings.HasPrefix(item, "ZCODE_CLI_BIGMODEL_REUSE_SESSION=") {
			reuse = item
		}
	}
	if reuse != "ZCODE_CLI_BIGMODEL_REUSE_SESSION=0" {
		t.Fatalf("browser reauthorization must not silently reuse a desktop session: %q", reuse)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := RunZCodeBigModelLogin(ctx, bin); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled login must not launch: %v", err)
	}
}

func TestZCodeBigModelLoginExitStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("synthetic POSIX launcher")
	}
	bin := filepath.Join(t.TempDir(), "fake-zcode")
	write := func(exit string) {
		body := "#!/bin/sh\n[ \"$1\" = login ] && [ \"$2\" = bigmodel ] && [ \"$ZCODE_CLI_BIGMODEL_REUSE_SESSION\" = 0 ] || exit 88\nexit " + exit + "\n"
		if err := os.WriteFile(bin, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write("0")
	if err := RunZCodeBigModelLogin(t.Context(), bin); err != nil {
		t.Fatalf("synthetic native login success: %v", err)
	}
	write("1")
	if err := RunZCodeBigModelLogin(t.Context(), bin); err == nil {
		t.Fatal("failed CLI login must not be treated as success")
	}
}
