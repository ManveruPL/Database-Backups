//go:build !windows && !darwin

package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func desktopEntryPath() (string, error) {
	cfg, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("autostart: resolve config dir: %w", err)
	}
	return filepath.Join(cfg, "autostart", "database-backups.desktop"), nil
}

func buildDesktopEntry(exePath string) string {
	escaped := strings.ReplaceAll(exePath, `"`, `\"`)
	return fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Database Backups
Exec="%s" --minimized
Terminal=false
X-GNOME-Autostart-enabled=true
`, escaped)
}

// IsEnabled reports whether the XDG autostart .desktop entry exists.
func IsEnabled() (bool, error) {
	p, err := desktopEntryPath()
	if err != nil {
		return false, err
	}
	_, err = os.Stat(p)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// SetEnabled creates or removes the XDG autostart .desktop entry.
func SetEnabled(enabled bool) error {
	p, err := desktopEntryPath()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("autostart: remove desktop entry: %w", err)
		}
		return nil
	}
	exe, err := executablePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("autostart: create autostart dir: %w", err)
	}
	if err := os.WriteFile(p, []byte(buildDesktopEntry(exe)), 0o644); err != nil {
		return fmt.Errorf("autostart: write desktop entry: %w", err)
	}
	return nil
}
