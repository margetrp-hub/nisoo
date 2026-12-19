//go:build windows

package main

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const cfDIB = 8

var (
	clipUser32           = windows.NewLazySystemDLL("user32.dll")
	clipKernel32         = windows.NewLazySystemDLL("kernel32.dll")
	procOpenClipboard    = clipUser32.NewProc("OpenClipboard")
	procCloseClipboard   = clipUser32.NewProc("CloseClipboard")
	procIsClipboardAvail = clipUser32.NewProc("IsClipboardFormatAvailable")
	procGetClipboardData = clipUser32.NewProc("GetClipboardData")
	procGlobalLock       = clipKernel32.NewProc("GlobalLock")
	procGlobalUnlock     = clipKernel32.NewProc("GlobalUnlock")
	procGlobalSize       = clipKernel32.NewProc("GlobalSize")
	procRtlMoveMemory    = clipKernel32.NewProc("RtlMoveMemory")
)

func readClipboardImageNative() (string, error) {
	avail, _, _ := procIsClipboardAvail.Call(cfDIB)
	if avail == 0 {
		return "", nil
	}
	var opened uintptr
	var openErr error
	for attempt := 0; attempt < 3; attempt++ {
		opened, _, openErr = procOpenClipboard.Call(0)
		if opened != 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if opened == 0 {
		return "", openErr
	}
	defer procCloseClipboard.Call()

	handle, _, _ := procGetClipboardData.Call(cfDIB)
	if handle == 0 {
		return "", nil
	}
	size, _, _ := procGlobalSize.Call(handle)
	if size < dibHeaderMinSize || size > 32*1024*1024 {
		return "", nil
	}
	ptr, _, _ := procGlobalLock.Call(handle)
	if ptr == 0 {
		return "", nil
	}

	copied := make([]byte, int(size))
	_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&copied[0])), ptr, uintptr(len(copied)))
	_, _, _ = procGlobalUnlock.Call(handle)
	return dibToPNGDataURI(copied)
}
