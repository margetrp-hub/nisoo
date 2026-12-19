//go:build !windows

package runner

import "os/exec"

func configureWindow(cmd *exec.Cmd) {}
