//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const autostartRunKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`

func autostartValueName() string {
	if desktopChannel == "preview" {
		return "NisooPreview"
	}
	return "Nisoo"
}

func isAutostartSupported() bool {
	return true
}

func isAutostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, autostartRunKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	for _, name := range []string{autostartValueName(), "ErDaiAgent"} {
		if name == "ErDaiAgent" && desktopChannel == "preview" {
			continue
		}
		if val, _, err := k.GetStringValue(name); err == nil && strings.TrimSpace(val) != "" {
			return true
		}
	}
	return false
}

func setAutostartEnabled(enable bool) error {
	if !enable {
		k, err := registry.OpenKey(registry.CURRENT_USER, autostartRunKeyPath, registry.SET_VALUE)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				return nil
			}
			return err
		}
		defer k.Close()
		var firstErr error
		for _, name := range []string{autostartValueName(), "ErDaiAgent"} {
			if name == "ErDaiAgent" && desktopChannel == "preview" {
				continue
			}
			if err := k.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	}

	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	exePath = filepath.Clean(exePath)
	k, _, err := registry.CreateKey(registry.CURRENT_USER, autostartRunKeyPath, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if desktopChannel != "preview" {
		_ = k.DeleteValue("ErDaiAgent")
	}
	return k.SetStringValue(autostartValueName(), `"`+exePath+`"`)
}
