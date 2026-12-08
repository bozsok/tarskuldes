//go:build windows

package autostart

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	valueName  = "Tarskuldes"
)

// IsEnabled ellenőrzi, hogy a Társküldés be van-e állítva automatikus Windows indításra.
func IsEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()

	val, _, err := k.GetStringValue(valueName)
	return err == nil && val != ""
}

// SetEnabled be- vagy kikapcsolja a Windows-zal való automatikus indítást (--silent módban).
func SetEnabled(enabled bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("a Windows indítási kulcs nem nyitható meg: %w", err)
	}
	defer k.Close()

	if !enabled {
		err := k.DeleteValue(valueName)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}

	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("a program útvonala nem kérdezhető le: %w", err)
	}
	if abs, err := filepath.Abs(exePath); err == nil {
		exePath = abs
	}

	cmd := fmt.Sprintf(`"%s" --silent`, exePath)
	return k.SetStringValue(valueName, cmd)
}
