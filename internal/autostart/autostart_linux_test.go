//go:build !windows && !darwin

package autostart

import (
	"strings"
	"testing"
)

func TestAutostartFormatting(t *testing.T) {
	got := buildDesktopEntry(`/usr/bin/database-backups`)
	if !strings.Contains(got, `Exec="/usr/bin/database-backups" --minimized`) {
		t.Fatalf("unexpected desktop entry Exec line: %q", got)
	}
	if !strings.Contains(got, "X-GNOME-Autostart-enabled=true") {
		t.Fatalf("expected X-GNOME-Autostart-enabled=true in %q", got)
	}
}
