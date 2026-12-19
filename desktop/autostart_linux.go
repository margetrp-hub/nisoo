//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func linuxAutostartEntryPath() (string, error) {
	cfgDir := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if cfgDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		cfgDir = filepath.Join(home, ".config")
	}
	return filepath.Join(cfgDir, "autostart", "nisoo-desktop.desktop"), nil
}

func isAutostartSupported() bool {
	return true
}

func isAutostartEnabled() bool {
	p, err := linuxAutostartEntryPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

func setAutostartEnabled(enabled bool) error {
	p, err := linuxAutostartEntryPath()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	content := formatLinuxAutostartDesktopEntry(exe)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write autostart entry: %w", err)
	}
	return os.Rename(tmp, p)
}
