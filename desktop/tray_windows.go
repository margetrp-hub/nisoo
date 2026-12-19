//go:build windows

package main

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmAppTray   = 0x8000 + 1
	wmShowMenu  = 0x8000 + 2
	wmClose     = 0x0010
	wmDestroy   = 0x0002
	wmCommand   = 0x0111
	wmHotkey    = 0x0312
	wmLButtonUp = 0x0202
	wmRButtonUp = 0x0205
	wmNull      = 0x0000

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifInfo       = 0x00000001
	idiApplication = 32512

	imageIcon     = 1
	lrDefaultSize = 0x00000040

	modAlt      = 0x0001
	modShift    = 0x0004
	modNoRepeat = 0x4000
	vkSpace     = 0x20
	vkS         = 0x53

	mfString     = 0x00000000
	mfSeparator  = 0x00000800
	tpmReturnCmd = 0x0100
	tpmRightBtn  = 0x0002

	menuShowMain     = 1001
	menuQuickChat    = 1002
	menuOpenData     = 1003
	menuQuitApp      = 1004
	menuScreenshot   = 1005
	menuCheckUpdate  = 1006
	menuPetMode      = 1007
	menuPetHead      = 1008
	menuHide         = 1009
	menuAlwaysHide   = 1010
	menuAlwaysQuit   = 1011
	hotkeyToggle     = 1
	hotkeyScreenshot = 2
)

var (
	trayUser32                   = windows.NewLazySystemDLL("user32.dll")
	trayShell32                  = windows.NewLazySystemDLL("shell32.dll")
	trayKernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassExW         = trayUser32.NewProc("RegisterClassExW")
	procCreateWindowExW          = trayUser32.NewProc("CreateWindowExW")
	procDefWindowProcW           = trayUser32.NewProc("DefWindowProcW")
	procDestroyWindow            = trayUser32.NewProc("DestroyWindow")
	procGetMessageW              = trayUser32.NewProc("GetMessageW")
	procTranslateMessage         = trayUser32.NewProc("TranslateMessage")
	procDispatchMessageW         = trayUser32.NewProc("DispatchMessageW")
	procPostQuitMessage          = trayUser32.NewProc("PostQuitMessage")
	procPostMessageW             = trayUser32.NewProc("PostMessageW")
	procLoadIconW                = trayUser32.NewProc("LoadIconW")
	procLoadImageW               = trayUser32.NewProc("LoadImageW")
	procCreateIconFromResourceEx = trayUser32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon              = trayUser32.NewProc("DestroyIcon")
	procCreatePopupMenu          = trayUser32.NewProc("CreatePopupMenu")
	procAppendMenuW              = trayUser32.NewProc("AppendMenuW")
	procDestroyMenu              = trayUser32.NewProc("DestroyMenu")
	procTrackPopupMenu           = trayUser32.NewProc("TrackPopupMenu")
	procGetCursorPos             = trayUser32.NewProc("GetCursorPos")
	procSetForegroundWindow      = trayUser32.NewProc("SetForegroundWindow")
	procRegisterHotKey           = trayUser32.NewProc("RegisterHotKey")
	procUnregisterHotKey         = trayUser32.NewProc("UnregisterHotKey")
	procShellNotifyIconW         = trayShell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW         = trayKernel32.NewProc("GetModuleHandleW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x int32
	y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         guid
	hBalloonIcon     uintptr
}

func copyUTF16Fixed(dst []uint16, text string) {
	if len(dst) == 0 {
		return
	}
	for i := range dst {
		dst[i] = 0
	}
	u16, err := windows.UTF16FromString(text)
	if err != nil {
		return
	}
	limit := len(dst) - 1
	if len(u16)-1 < limit {
		limit = len(u16) - 1
	}
	if limit > 0 {
		copy(dst[:limit], u16[:limit])
	}
}

type trayHost struct {
	mu             sync.Mutex
	hwnd           uintptr
	hIcon          uintptr
	ready          bool
	cleanedUp      bool
	hotkeyOK       bool
	hotkeyScreenOK bool
	lastTip        string
	stopOnce       sync.Once
	cb             trayCallbacks
}

func (h *trayHost) cleanupWindowResources(hwnd uintptr) {
	if h == nil || hwnd == 0 {
		return
	}
	h.mu.Lock()
	if h.cleanedUp {
		h.mu.Unlock()
		return
	}
	h.cleanedUp = true
	h.hwnd, h.hIcon, h.ready = 0, 0, false
	h.mu.Unlock()

	_, _, _ = procUnregisterHotKey.Call(hwnd, hotkeyToggle)
	_, _, _ = procUnregisterHotKey.Call(hwnd, hotkeyScreenshot)
	del := notifyIconDataW{
		cbSize: uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:   hwnd,
		uID:    1,
	}
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&del)))
}

var (
	taskbarCreated = registerTaskbarCreated()
	activeTrayMu   sync.Mutex
	activeTray     *trayHost
)

func registerTaskbarCreated() uintptr {
	name, _ := windows.UTF16PtrFromString("TaskbarCreated")
	id, _, _ := trayUser32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(name)))
	return id
}

func startDesktopTrayHost(cb trayCallbacks) *trayHost {
	host := &trayHost{cb: cb}
	activeTrayMu.Lock()
	activeTray = host
	activeTrayMu.Unlock()

	readyCh := make(chan struct{})
	go host.runMessageLoop(readyCh)
	<-readyCh
	return host
}

func trayWndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	activeTrayMu.Lock()
	host := activeTray
	activeTrayMu.Unlock()

	if taskbarCreated != 0 && message == taskbarCreated && host != nil {
		go func() {
			if !host.EnsureIcon() && host.cb.OnLost != nil {
				host.cb.OnLost()
			}
		}()
		return 0
	}
	switch message {
	case wmShowMenu:
		if host != nil {
			host.showContextMenu(hwnd, wParam != 0)
		}
		return 0
	case wmAppTray:
		switch lParam {
		case wmLButtonUp:
			if host != nil && host.cb.OnShow != nil {
				go host.cb.OnShow()
			}
		case wmRButtonUp:
			if host != nil {
				host.showContextMenu(hwnd, false)
			}
		}
		return 0
	case wmHotkey:
		if host != nil {
			switch wParam {
			case hotkeyToggle:
				if host.cb.OnQuick != nil {
					go host.cb.OnQuick()
				}
			case hotkeyScreenshot:
				if host.cb.OnScreenshot != nil {
					go host.cb.OnScreenshot()
				}
			}
		}
		return 0
	case wmCommand:
		if host != nil {
			host.runCommand(wParam)
		}
		return 0
	case wmClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		if host != nil {
			host.cleanupWindowResources(hwnd)
		}
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return ret
}

func loadTrayIcon(hInstance uintptr) (uintptr, bool) {
	if frame, err := extractBestICOFrame(embeddedTrayIcon); err == nil && len(frame) > 0 {
		icon, _, _ := procCreateIconFromResourceEx.Call(
			uintptr(unsafe.Pointer(&frame[0])), uintptr(len(frame)), 1, 0x00030000, 32, 32, 0,
		)
		if icon != 0 {
			return icon, true
		}
	}
	if hInstance != 0 {
		if icon, _, _ := procLoadImageW.Call(hInstance, 1, imageIcon, 32, 32, lrDefaultSize); icon != 0 {
			return icon, true
		}
	}
	if icon, _, _ := procLoadIconW.Call(0, idiApplication); icon != 0 {
		return icon, false
	}
	return 0, false
}

func (h *trayHost) runMessageLoop(readyCh chan<- struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	signaled := false
	signalReady := func() {
		if !signaled {
			signaled = true
			close(readyCh)
		}
	}

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	className, _ := windows.UTF16PtrFromString("ErDaiDesktopTrayClass")
	winTitle, _ := windows.UTF16PtrFromString("ErDaiTrayHost")
	cb := syscall.NewCallback(trayWndProc)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   cb,
		hInstance:     hInstance,
		lpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(winTitle)),
		0, 0, 0, 0, 0,
		0, 0, hInstance, 0,
	)
	if hwnd == 0 {
		signalReady()
		return
	}

	hIcon, customIcon := loadTrayIcon(hInstance)
	hkOK, _, _ := procRegisterHotKey.Call(hwnd, hotkeyToggle, modAlt|modNoRepeat, vkSpace)
	hkScreenOK, _, _ := procRegisterHotKey.Call(hwnd, hotkeyScreenshot, modAlt|modShift|modNoRepeat, vkS)

	h.mu.Lock()
	h.hwnd = hwnd
	h.hIcon = hIcon
	h.hotkeyOK = hkOK != 0
	h.hotkeyScreenOK = hkScreenOK != 0
	h.lastTip = "Nisoo · Alt+Space 呼出 · Alt+Shift+S 截屏"
	h.mu.Unlock()
	if !h.EnsureIcon() && customIcon {
		// Keep the tray usable even if the shell rejects a branded icon.
		if hIcon != 0 {
			_, _, _ = procDestroyIcon.Call(hIcon)
		}
		fallback, _, _ := procLoadIconW.Call(0, idiApplication)
		h.mu.Lock()
		h.hIcon = fallback
		h.mu.Unlock()
		customIcon = false
		h.EnsureIcon()
	}
	signalReady()

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	h.cleanupWindowResources(hwnd)
	if customIcon && hIcon != 0 {
		_, _, _ = procDestroyIcon.Call(hIcon)
	}
}

// Popup menus must run on the thread that owns the hidden tray window.
func (h *trayHost) showMenu(closeChoice bool) bool {
	hwnd := h.HWND()
	if hwnd == 0 {
		return false
	}
	var kind uintptr
	if closeChoice {
		kind = 1
	}
	ok, _, _ := procPostMessageW.Call(hwnd, wmShowMenu, kind, 0)
	return ok != 0
}

func (h *trayHost) showContextMenu(hwnd uintptr, closeChoice bool) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	addItem := func(flags, id uintptr, label string) {
		var ptr uintptr
		if label != "" {
			u16, _ := windows.UTF16PtrFromString(label)
			ptr = uintptr(unsafe.Pointer(u16))
		}
		_, _, _ = procAppendMenuW.Call(menu, flags, id, ptr)
	}
	if closeChoice {
		addItem(mfString, menuHide, "隐藏到托盘（后台运行）")
		addItem(mfString, menuQuitApp, "退出程序")
		addItem(mfSeparator, 0, "")
		addItem(mfString, menuAlwaysHide, "记住选择：以后都隐藏到托盘")
		addItem(mfString, menuAlwaysQuit, "记住选择：以后都退出程序")
		addItem(mfSeparator, 0, "")
		addItem(mfString, 1, "取消")
	} else {
		addItem(mfString, menuShowMain, "打开 Nisoo")
		addItem(mfString, menuQuickChat, "切换迷你快聊窗 (Alt+Space)")
		addItem(mfString, menuPetMode, "桌宠圆章")
		addItem(mfString, menuPetHead, "极简小头悬浮球")
		addItem(mfString, menuScreenshot, "全局截屏直问 (Alt+Shift+S)")
		addItem(mfString, menuCheckUpdate, "检查版本更新")
		addItem(mfString, menuOpenData, "打开本地数据目录")
		addItem(mfSeparator, 0, "")
		addItem(mfString, menuHide, "隐藏到托盘")
		addItem(mfString, menuQuitApp, "退出 Nisoo")
	}

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightBtn, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
	_, _, _ = procPostMessageW.Call(hwnd, wmNull, 0, 0)

	h.runCommand(cmd)
}

func (h *trayHost) runCommand(cmd uintptr) {
	var action func()
	switch cmd {
	case menuShowMain:
		action = h.cb.OnShow
	case menuQuickChat:
		action = h.cb.OnQuick
	case menuPetMode:
		action = h.cb.OnPetMode
	case menuPetHead:
		action = h.cb.OnPetHead
	case menuScreenshot:
		action = h.cb.OnScreenshot
	case menuCheckUpdate:
		action = h.cb.OnCheckUpdate
	case menuOpenData:
		action = h.cb.OnOpen
	case menuHide, menuAlwaysHide:
		action = h.cb.OnHide
	case menuQuitApp, menuAlwaysQuit:
		action = h.cb.OnQuit
	}
	if action == nil {
		return
	}
	go func() {
		if h.cb.OnRememberClose != nil {
			switch cmd {
			case menuAlwaysHide:
				h.cb.OnRememberClose("tray")
			case menuAlwaysQuit:
				h.cb.OnRememberClose("quit")
			}
		}
		action()
	}()
}

func (h *trayHost) IsReady() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ready
}

func (h *trayHost) HasHotkey() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hotkeyOK
}

func (h *trayHost) HasScreenshotHotkey() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hotkeyScreenOK
}

func (h *trayHost) HWND() uintptr {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hwnd
}

// Explorer can forget a registration even while our hidden window is alive.
func (h *trayHost) EnsureIcon() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.syncIconLocked()
}

func (h *trayHost) syncIconLocked() bool {
	if h.hwnd == 0 || h.hIcon == 0 {
		return false
	}
	nid := notifyIconDataW{
		cbSize: uint32(unsafe.Sizeof(notifyIconDataW{})), hWnd: h.hwnd, uID: 1,
		uFlags: nifMessage | nifIcon | nifTip, uCallbackMessage: wmAppTray, hIcon: h.hIcon,
	}
	copyUTF16Fixed(nid.szTip[:], h.lastTip)
	ok, _, _ := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	if ok == 0 {
		ok, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	}
	h.ready = ok != 0
	return h.ready
}

func (h *trayHost) UpdateTooltip(tip string) {
	if h == nil || tip == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ready && h.lastTip == tip {
		return
	}
	h.lastTip = tip
	if !h.syncIconLocked() && h.cb.OnLost != nil {
		go h.cb.OnLost()
	}
}

func (h *trayHost) ShowBalloon(title, body string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	hwnd := h.hwnd
	hIcon := h.hIcon
	ready := h.ready
	h.mu.Unlock()
	if !ready || hwnd == 0 {
		return
	}
	nid := notifyIconDataW{
		cbSize:      uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:        hwnd,
		uID:         1,
		uFlags:      nifInfo,
		hIcon:       hIcon,
		dwInfoFlags: niifInfo,
	}
	copyUTF16Fixed(nid.szInfoTitle[:], title)
	copyUTF16Fixed(nid.szInfo[:], body)
	ok, _, _ := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	if ok == 0 && !h.EnsureIcon() && h.cb.OnLost != nil {
		go h.cb.OnLost()
	}
}

func (h *trayHost) Stop() {
	if h == nil {
		return
	}
	h.stopOnce.Do(func() {
		h.mu.Lock()
		hwnd := h.hwnd
		h.mu.Unlock()
		if hwnd != 0 {
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		}
		activeTrayMu.Lock()
		if activeTray == h {
			activeTray = nil
		}
		activeTrayMu.Unlock()
	})
}
