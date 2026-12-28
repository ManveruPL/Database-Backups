package storage

import (
	"path/filepath"
	"testing"

	"github.com/ManveruPL/Database-Backups/internal/crypto"
)

func TestDefaultDBPathEnvOverride(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom.db")
	t.Setenv(EnvDBPath, custom)

	got, err := DefaultDBPath()
	if err != nil {
		t.Fatalf("DefaultDBPath: %v", err)
	}
	if got != custom {
		t.Fatalf("got %q, want %q", got, custom)
	}
}

func TestDefaultKeyPath(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "backups.db")
	want := filepath.Join(filepath.Dir(dbPath), crypto.KeyFileName)
	if got := DefaultKeyPath(dbPath); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSystemDataDirNonEmpty(t *testing.T) {
	if got := SystemDataDir(); got == "" {
		t.Fatal("expected non-empty SystemDataDir()")
	}
}
