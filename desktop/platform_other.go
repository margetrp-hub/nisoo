//go:build !windows

package main

import (
	"os/exec"
	"runtime"
	"runtime/debug"
)

func configureKernelCmd(_ *exec.Cmd) {}

func openFolderNative(path string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", path).Start()
	}
	return exec.Command("xdg-open", path).Start()
}

func trimDesktopWorkingSet(_ int) {
	runtime.GC()
	debug.FreeOSMemory()
}

func focusAppMainWindow() {}

func setPetWindowFrame(_ string) {}

func showStartupError() {}

func isShiftKeyPressedAtBoot() bool { return false }
