//go:build windows

package desktop

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	errSharingViolation     = syscall.Errno(32)
	errLockViolation        = syscall.Errno(33)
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
