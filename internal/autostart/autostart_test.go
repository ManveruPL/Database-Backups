package autostart

import (
	"runtime"
	"strings"
	"testing"
)

func TestAutostartFormatting(t *testing.T) {
	if runtime.GOOS == "windows" {
		got := buildRunValue(`C:\Program Files\Netivo\netivo-db-backup.exe`)
		want := `"C:\Program Files\Netivo\netivo-db-backup.exe" --minimized`
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if !strings.Contains(got, "--minimized") {
			t.Fatal("expected --minimized flag")
		}
	}
}
