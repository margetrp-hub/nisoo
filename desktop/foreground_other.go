//go:build !windows

package main

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func readForegroundWindowNative() (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	switch runtime.GOOS {
	case "darwin":
		out, err := exec.CommandContext(ctx, "osascript", "-e",
			`tell application "System Events" to get name of first application process whose frontmost is true`).Output()
		if err == nil {
			name := strings.TrimSpace(string(out))
			return name, name
		}
	case "linux":
		if _, err := exec.LookPath("xdotool"); err == nil {
			out, cmdErr := exec.CommandContext(ctx, "xdotool", "getwindowfocus", "getwindowname").Output()
			if cmdErr == nil {
				title := strings.TrimSpace(string(out))
				return "", title
			}
		}
	}
	return "", ""
}

func desktopBottomRightWorkAreaCorner(_, _ int) (int, int, bool) {
	return 0, 0, false
}
