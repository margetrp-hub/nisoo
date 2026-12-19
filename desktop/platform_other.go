//go:build !windows

package main

import (
	"os/exec"
	"runtime"
	"runtime/debug"
)

func configureKernelCmd(_ *exec.Cmd) {}

func openFolderNative(path string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("open", path)
	} else {
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func trimDesktopWorkingSet(_ int) {
	runtime.GC()
	debug.FreeOSMemory()
}

func focusAppMainWindow() {}

func setPetWindowFrame(_ string) {}

func showStartupError() {}

func isShiftKeyPressedAtBoot() bool { return false }
