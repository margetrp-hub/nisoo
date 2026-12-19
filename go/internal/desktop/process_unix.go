//go:build !windows

package desktop

import (
	"os"
	"syscall"
)

func probeProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = proc.Signal(syscall.Signal(0))
	if err == nil {
		return true
	}
	return os.IsPermission(err)
}
