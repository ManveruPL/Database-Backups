package autostart

import (
	"fmt"
	"os"
)

// AppName is the OS login-item identifier for Database Backups.
const AppName = "DatabaseBackups"

// executablePath returns the absolute path to the currently running executable.
func executablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("autostart: resolve executable path: %w", err)
	}
	return exe, nil
}
