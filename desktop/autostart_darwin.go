//go:build darwin

package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func darwinLaunchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", "com.nisoo.desktop.plist"), nil
}

func isAutostartSupported() bool {
	return true
}

func isAutostartEnabled() bool {
	p, err := darwinLaunchAgentPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

func setAutostartEnabled(enabled bool) error {
	p, err := darwinLaunchAgentPath()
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
	content := formatDarwinLaunchAgentPlist(exe)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write launch agent: %w", err)
	}
	return os.Rename(tmp, p)
}
