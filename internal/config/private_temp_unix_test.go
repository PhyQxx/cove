//go:build !windows

package config

import (
	"os"
	"testing"
)

func assertPrivateKeyFile(t *testing.T, path string) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected private permissions on key file, got %04o", perm)
	}
}
