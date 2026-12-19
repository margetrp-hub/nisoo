//go:build !windows

package main

type trayHost struct{}

func (h *trayHost) showMenu(bool) bool { return false }

func (h *trayHost) EnsureIcon() bool { return false }

func startDesktopTrayHost(_ trayCallbacks) *trayHost {
	return &trayHost{}
}

func (h *trayHost) IsReady() bool             { return false }
func (h *trayHost) HasHotkey() bool           { return false }
func (h *trayHost) HasScreenshotHotkey() bool { return false }
func (h *trayHost) HWND() uintptr             { return 0 }
func (h *trayHost) UpdateTooltip(_ string)    {}
func (h *trayHost) ShowBalloon(_, _ string)   {}
func (h *trayHost) Stop()                     {}
