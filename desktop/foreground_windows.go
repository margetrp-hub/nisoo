//go:build windows

package main

import (
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	fgUser32               = windows.NewLazySystemDLL("user32.dll")
	fgProcGetForeground    = fgUser32.NewProc("GetForegroundWindow")
	fgProcGetWindowTextW   = fgUser32.NewProc("GetWindowTextW")
	fgProcGetWindowThread  = fgUser32.NewProc("GetWindowThreadProcessId")
	fgProcGetWorkAreaParam = fgUser32.NewProc("SystemParametersInfoW")
)

const (
	spiGetWorkArea              = 0x0030
	processQueryLimitedInfoFlag = 0x1000
)

type fgRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

const fgProcCacheTTL = 5 * time.Second

var fgProcCache struct {
	mu       sync.Mutex
	lastPID  uint32
	procPath string
	cachedAt time.Time
}

func readForegroundWindowNative() (string, string) {
	hwnd, _, _ := fgProcGetForeground.Call()
	if hwnd == 0 {
		return "", ""
	}
	var buf [256]uint16
	length, _, _ := fgProcGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	title := ""
	if length > 0 {
		title = syscall.UTF16ToString(buf[:length])
	}

	var pid uint32
	_, _, _ = fgProcGetWindowThread.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return title, ""
	}

	now := time.Now()
	fgProcCache.mu.Lock()
	if fgProcCache.lastPID == pid && fgProcCache.procPath != "" && now.Sub(fgProcCache.cachedAt) < fgProcCacheTTL {
		cached := fgProcCache.procPath
		fgProcCache.mu.Unlock()
		return title, cached
	}
	fgProcCache.mu.Unlock()

	procPath := ""
	handle, err := windows.OpenProcess(processQueryLimitedInfoFlag, false, pid)
	if err == nil && handle != 0 {
		defer windows.CloseHandle(handle)
		var pbuf [512]uint16
		size := uint32(len(pbuf))
		if windows.QueryFullProcessImageName(handle, 0, &pbuf[0], &size) == nil && size > 0 {
			procPath = syscall.UTF16ToString(pbuf[:size])
		}
	}

	fgProcCache.mu.Lock()
	fgProcCache.lastPID = pid
	fgProcCache.procPath = procPath
	fgProcCache.cachedAt = now
	fgProcCache.mu.Unlock()

	return title, procPath
}

func desktopBottomRightWorkAreaCorner(winWidth, winHeight int) (int, int, bool) {
	var rc fgRect
	ok, _, _ := fgProcGetWorkAreaParam.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&rc)), 0)
	if ok == 0 || rc.Right <= rc.Left || rc.Bottom <= rc.Top {
		return 0, 0, false
	}
	x := int(rc.Right) - winWidth - 24
	y := int(rc.Bottom) - winHeight - 24
	if x < int(rc.Left) {
		x = int(rc.Left)
	}
	if y < int(rc.Top) {
		y = int(rc.Top)
	}
	return x, y, true
}
