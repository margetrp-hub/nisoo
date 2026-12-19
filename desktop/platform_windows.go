//go:build windows

package main

import (
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	processSetQuotaFlag  = 0x0100
	processQueryInfoFlag = 0x0400
	swShow               = 5
	swRestore            = 9
	gwlExStyle           = -20
	wsExToolWindow       = 0x00000080
)

var (
	platKernel32             = windows.NewLazySystemDLL("kernel32.dll")
	platUser32               = windows.NewLazySystemDLL("user32.dll")
	procSetProcessWorkingSet = platKernel32.NewProc("SetProcessWorkingSetSize")
	procGetCurrentProcess    = platKernel32.NewProc("GetCurrentProcess")
	procGetWindowThreadPID   = platUser32.NewProc("GetWindowThreadProcessId")
	procIsIconic             = platUser32.NewProc("IsIconic")
	procShowWindow           = platUser32.NewProc("ShowWindow")
	procBringWindowToTop     = platUser32.NewProc("BringWindowToTop")
	procSetForegroundWin     = platUser32.NewProc("SetForegroundWindow")
	procGetForegroundWin     = platUser32.NewProc("GetForegroundWindow")
	procGetAsyncKeyState     = platUser32.NewProc("GetAsyncKeyState")
	procAttachThreadInput    = platUser32.NewProc("AttachThreadInput")
	procGetCurrentThreadID   = platKernel32.NewProc("GetCurrentThreadId")
)

func configureKernelCmd(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	// Hide console window for the embedded local runtime child process.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

func openFolderNative(path string) error {
	cmd := exec.Command("explorer.exe", path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// trimDesktopWorkingSet releases idle Go heap pages and trims working sets
// for the desktop host, its embedded kernel process, and owned WebView2 children.
func trimDesktopWorkingSet(kernelPID int) {
	runtime.GC()
	debug.FreeOSMemory()

	empty := ^uintptr(0)
	if selfHandle, _, _ := procGetCurrentProcess.Call(); selfHandle != 0 {
		_, _, _ = procSetProcessWorkingSet.Call(selfHandle, empty, empty)
	}
	if kernelPID > 0 {
		trimPIDWorkingSet(kernelPID)
	}
	for _, pid := range collectOwnedWebViewPIDs(os.Getpid()) {
		trimPIDWorkingSet(pid)
	}
}

func trimPIDWorkingSet(pid int) {
	if pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(processSetQuotaFlag|processQueryInfoFlag, false, uint32(pid))
	if err != nil || h == 0 {
		return
	}
	defer windows.CloseHandle(h)
	empty := ^uintptr(0)
	_, _, _ = procSetProcessWorkingSet.Call(uintptr(h), empty, empty)
}

// collectOwnedWebViewPIDs finds msedgewebview2.exe processes spawned under selfPID
// (up to 2 levels deep so only this app's WebView2 process tree is touched).
func collectOwnedWebViewPIDs(selfPID int) []int {
	if selfPID <= 0 {
		return nil
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil || snap == windows.InvalidHandle {
		return nil
	}
	defer windows.CloseHandle(snap)

	type procNode struct {
		pid  uint32
		ppid uint32
		exe  string
	}
	var all []procNode
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil
	}
	for {
		all = append(all, procNode{
			pid:  entry.ProcessID,
			ppid: entry.ParentProcessID,
			exe:  strings.ToLower(windows.UTF16ToString(entry.ExeFile[:])),
		})
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}

	root := uint32(selfPID)
	browserPIDs := make(map[uint32]bool)
	var result []int
	for _, p := range all {
		if p.ppid == root && strings.Contains(p.exe, "msedgewebview2") {
			browserPIDs[p.pid] = true
			result = append(result, int(p.pid))
		}
	}
	if len(browserPIDs) == 0 {
		return result
	}
	for _, p := range all {
		if browserPIDs[p.ppid] && strings.Contains(p.exe, "msedgewebview2") {
			result = append(result, int(p.pid))
		}
	}
	return result
}

// A hidden pet must also be found so its region is cleared on tray restore.
var findAppWindow = platUser32.NewProc("FindWindowExW")

func appMainWindow() uintptr {
	class, _ := windows.UTF16PtrFromString(desktopClassName)
	var hwnd uintptr
	for {
		hwnd, _, _ = findAppWindow.Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			return 0
		}
		var pid uint32
		procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == uint32(os.Getpid()) {
			return hwnd
		}
	}
}

var (
	extendFrame   = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmExtendFrameIntoClientArea")
	getPetRect    = platUser32.NewProc("GetClientRect")
	setPetRegion  = platUser32.NewProc("SetWindowRgn")
	ellipseRegion = scrGdi32.NewProc("CreateEllipticRgn")
	roundedRegion = scrGdi32.NewProc("CreateRoundRectRgn")
)

// Clip the HWND itself so transparent WebView corners cannot intercept clicks
// or show a rectangular backdrop. Use physical client pixels at the current DPI.
func setPetWindowFrame(mode string) {
	hwnd := appMainWindow()
	if hwnd == 0 {
		return
	}
	margins := [4]int32{}
	if mode == "off" {
		setPetRegion.Call(hwnd, 0, 1)
		margins = [4]int32{1, 1, 1, 1}
	}
	extendFrame.Call(hwnd, uintptr(unsafe.Pointer(&margins)))
	if mode == "off" {
		return
	}
	var rect fgRect
	if ok, _, _ := getPetRect.Call(hwnd, uintptr(unsafe.Pointer(&rect))); ok == 0 || rect.Right <= 0 || rect.Bottom <= 0 {
		return
	}
	w, h := uintptr(rect.Right), uintptr(rect.Bottom)
	var region uintptr
	if mode == "expanded" {
		region, _, _ = roundedRegion.Call(0, 0, w+1, h+1, w/6, w/6)
	} else {
		diameter := min(w, h)
		x, y := (w-diameter)/2, (h-diameter)/2
		region, _, _ = ellipseRegion.Call(x, y, x+diameter, y+diameter)
	}
	if region != 0 {
		// SetWindowRgn transfers ownership to Windows only on success.
		if ok, _, _ := setPetRegion.Call(hwnd, region, 1); ok == 0 {
			procDeleteObject.Call(region)
		}
	}
}

// focusAppMainWindow attempts to bring the current process's primary GUI window
// into keyboard focus after a global hotkey or tray wake-up.
func focusAppMainWindow() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	targetHWND := appMainWindow()
	if targetHWND == 0 {
		return
	}

	iconic, _, _ := procIsIconic.Call(targetHWND)
	if iconic != 0 {
		_, _, _ = procShowWindow.Call(targetHWND, swRestore)
	} else {
		_, _, _ = procShowWindow.Call(targetHWND, swShow)
	}

	fgHWND, _, _ := procGetForegroundWin.Call()
	var fgThread uintptr
	if fgHWND != 0 {
		fgThread, _, _ = procGetWindowThreadPID.Call(fgHWND, 0)
	}
	curThread, _, _ := procGetCurrentThreadID.Call()
	attached := false
	if fgThread != 0 && curThread != 0 && fgThread != curThread {
		ok, _, _ := procAttachThreadInput.Call(curThread, fgThread, 1)
		attached = ok != 0
	}
	_, _, _ = procBringWindowToTop.Call(targetHWND)
	_, _, _ = procSetForegroundWin.Call(targetHWND)
	if attached {
		_, _, _ = procAttachThreadInput.Call(curThread, fgThread, 0)
	}
}

func showStartupError() {
	title, _ := windows.UTF16PtrFromString("Nisoo")
	body, _ := windows.UTF16PtrFromString("无法启动桌面窗口。请确认 WebView2 已安装，且本地数据目录可写。")
	_, _ = windows.MessageBox(0, body, title, windows.MB_ICONERROR)
}

func isShiftKeyPressedAtBoot() bool {
	const vkShift = 0x10
	state, _, _ := procGetAsyncKeyState.Call(uintptr(vkShift))
	return (state & 0x8000) != 0
}
