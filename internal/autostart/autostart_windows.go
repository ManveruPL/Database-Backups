//go:build windows

package autostart

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows/registry"
)

const runRegistryKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func buildRunValue(exePath string) string {
	return fmt.Sprintf(`"%s" --minimized`, exePath)
}

// IsEnabled reports whether the Windows HKCU Run entry for AppName exists.
func IsEnabled() (bool, error) {
	return isEnabledAt(runRegistryKey, AppName)
}

// SetEnabled creates or removes the Windows HKCU Run entry for AppName.
func SetEnabled(enabled bool) error {
	exe, err := executablePath()
	if err != nil {
		return err
	}
	return setEnabledAt(runRegistryKey, AppName, exe, enabled)
}

func isEnabledAt(subkey, name string) (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, subkey, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("autostart: open registry key: %w", err)
	}
	defer k.Close()
	_, _, err = k.GetStringValue(name)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("autostart: read registry value: %w", err)
	}
	return true, nil
}

func setEnabledAt(subkey, name, exePath string, enabled bool) error {
	if !enabled {
		k, err := registry.OpenKey(registry.CURRENT_USER, subkey, registry.SET_VALUE)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("autostart: open registry key: %w", err)
		}
		defer k.Close()
		if err := k.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("autostart: delete registry value: %w", err)
		}
		return nil
	}

	k, _, err := registry.CreateKey(registry.CURRENT_USER, subkey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("autostart: create registry key: %w", err)
	}
	defer k.Close()
	if err := k.SetStringValue(name, buildRunValue(exePath)); err != nil {
		return fmt.Errorf("autostart: set registry value: %w", err)
	}
	return nil
}
