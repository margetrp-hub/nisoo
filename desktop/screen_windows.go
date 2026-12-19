//go:build windows

package main

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	smCXScreen = 0
	smCYScreen = 1
	srcCopy    = 0x00CC0020
	dibRGB     = 0
	biRGB      = 0
)

var (
	scrUser32              = windows.NewLazySystemDLL("user32.dll")
	scrGdi32               = windows.NewLazySystemDLL("gdi32.dll")
	procGetDesktopWindow   = scrUser32.NewProc("GetDesktopWindow")
	procGetWindowDC        = scrUser32.NewProc("GetWindowDC")
	procReleaseDC          = scrUser32.NewProc("ReleaseDC")
	procGetSystemMetrics   = scrUser32.NewProc("GetSystemMetrics")
	procCreateCompatibleDC = scrGdi32.NewProc("CreateCompatibleDC")
	procCreateCompatBitmap = scrGdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject       = scrGdi32.NewProc("SelectObject")
	procBitBlt             = scrGdi32.NewProc("BitBlt")
	procGetDIBits          = scrGdi32.NewProc("GetDIBits")
	procDeleteObject       = scrGdi32.NewProc("DeleteObject")
	procDeleteDC           = scrGdi32.NewProc("DeleteDC")
)

type screenBitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

func captureScreenNative() (string, error) {
	w, _, _ := procGetSystemMetrics.Call(smCXScreen)
	h, _, _ := procGetSystemMetrics.Call(smCYScreen)
	width := int(w)
	height := int(h)
	if width <= 0 || height <= 0 {
		return "", errors.New("screen dimensions unavailable")
	}

	hwnd, _, _ := procGetDesktopWindow.Call()
	hdcScreen, _, _ := procGetWindowDC.Call(hwnd)
	if hdcScreen == 0 {
		return "", errors.New("desktop device context unavailable")
	}
	defer procReleaseDC.Call(hwnd, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return "", errors.New("compatible memory DC unavailable")
	}
	defer procDeleteDC.Call(hdcMem)

	hBitmap, _, _ := procCreateCompatBitmap.Call(hdcScreen, uintptr(width), uintptr(height))
	if hBitmap == 0 {
		return "", errors.New("compatible bitmap creation failed")
	}
	defer procDeleteObject.Call(hBitmap)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBitmap)
	ok, _, err := procBitBlt.Call(hdcMem, 0, 0, uintptr(width), uintptr(height), hdcScreen, 0, 0, srcCopy)
	// MSDN requires the bitmap not be selected into any DC during GetDIBits.
	_, _, _ = procSelectObject.Call(hdcMem, oldObj)
	if ok == 0 {
		return "", err
	}

	var bi screenBitmapInfoHeader
	bi.biSize = uint32(unsafe.Sizeof(bi))
	bi.biWidth = int32(width)
	bi.biHeight = -int32(height) // negative height requests top-down scanlines
	bi.biPlanes = 1
	bi.biBitCount = 32
	bi.biCompression = biRGB

	buf := make([]byte, width*height*4)
	lines, _, err := procGetDIBits.Call(
		hdcMem, hBitmap, 0, uintptr(height),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bi)),
		dibRGB,
	)
	if lines == 0 {
		return "", err
	}
	return bgraBufferToPNGDataURI(buf, width, height, defaultDesktopScreenMaxDimension)
}
