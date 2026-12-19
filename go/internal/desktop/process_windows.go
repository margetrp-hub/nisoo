//go:build windows

package desktop

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const (
	winProcessQueryLimitedInfo = 0x1000
	winStillActive             = 259
	lockfileFailImmediately    = 0x00000001
	lockfileExclusiveLock      = 0x00000002
	errSharingViolation        = syscall.Errno(32)
	errLockViolation           = syscall.Errno(33)
)

var (
	modKernel32Desktop = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx     = modKernel32Desktop.NewProc("LockFileEx")
	procUnlockFileEx   = modKernel32Desktop.NewProc("UnlockFileEx")
)

func tryLockFile(f *os.File) (bool, error) {
	var ol syscall.Overlapped
	r1, _, err := procLockFileEx.Call(
		f.Fd(),
		uintptr(lockfileExclusiveLock|lockfileFailImmediately),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
	if r1 != 0 {
		return true, nil
	}
	if errors.Is(err, errLockViolation) || errors.Is(err, errSharingViolation) {
		return false, nil
	}
	return false, err
}

func unlockFile(f *os.File) {
	if f == nil {
		return
	}
	var ol syscall.Overlapped
	_, _, _ = procUnlockFileEx.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&ol)))
}

func probeProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := syscall.OpenProcess(winProcessQueryLimitedInfo, false, uint32(pid))
	if err != nil || handle == 0 {
		return false
	}
	defer func() { _ = syscall.CloseHandle(handle) }()
	var exitCode uint32
	if err := syscall.GetExitCodeProcess(handle, &exitCode); err != nil {
		return false
	}
	return exitCode == winStillActive
}
