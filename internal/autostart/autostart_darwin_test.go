//go:build darwin

package autostart

import (
	"strings"
	"testing"
)

func TestAutostartFormatting(t *testing.T) {
	got := buildLaunchAgentPlist(`/Applications/Database & Backups.app/Contents/MacOS/database-backups`)
	if !strings.Contains(got, "com.manverupl.databasebackups") {
		t.Fatalf("expected launch agent label in %q", got)
	}
	if !strings.Contains(got, `/Applications/Database &amp; Backups.app/Contents/MacOS/database-backups`) {
		t.Fatalf("expected XML-escaped executable path in %q", got)
	}
	if !strings.Contains(got, "<string>--minimized</string>") {
		t.Fatalf("expected --minimized argument in %q", got)
	}
	if !strings.Contains(got, "<true/>") {
		t.Fatalf("expected RunAtLoad true in %q", got)
	}
}
