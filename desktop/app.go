package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func desktopShellVersion() string {
	return desktopClientVersion
}

type DesktopInfo struct {
	Desktop                bool     `json:"desktop"`
	MiniMode               bool     `json:"miniMode"`
	AlwaysOnTop            bool     `json:"alwaysOnTop"`
	HiddenToTray           bool     `json:"hiddenToTray"`
	DataDir                string   `json:"dataDir"`
	Version                string   `json:"version"`
	Mode                   string   `json:"mode"`
	DeploymentMode         string   `json:"deploymentMode"`
	RemoteURL              string   `json:"remoteUrl,omitempty"`
	RemoteConnected        bool     `json:"remoteConnected"`
	RemoteEdition          string   `json:"remoteEdition,omitempty"`
	RemoteVersion          string   `json:"remoteVersion,omitempty"`
	ProSyncContract        string   `json:"proSyncContract,omitempty"`
	RemoteCapabilities     []string `json:"remoteCapabilities,omitempty"`
	RemoteLatencyMs        int64    `json:"remoteLatencyMs,omitempty"`
	RemoteLastError        string   `json:"remoteLastError,omitempty"`
	RemoteLastChecked      string   `json:"remoteLastChecked,omitempty"`
	HasRemoteToken         bool     `json:"hasRemoteToken"`
	AuthRequired           bool     `json:"authRequired,omitempty"`
	AuthVerified           bool     `json:"authVerified,omitempty"`
	Hotkey                 string   `json:"hotkey,omitempty"`
	TrayReady              bool     `json:"trayReady"`
	QuietHoursEnabled      bool     `json:"quietHoursEnabled"`
	QuietStart             string   `json:"quietStart"`
	QuietEnd               string   `json:"quietEnd"`
	AutostartSupported     bool     `json:"autostartSupported"`
	AutostartEnabled       bool     `json:"autostartEnabled"`
	PetMode                bool     `json:"petMode"`
	PetDisplayMode         string   `json:"petDisplayMode,omitempty"`
	StartInPetMode         bool     `json:"startInPetMode"`
	ForegroundSenseEnabled bool     `json:"foregroundSenseEnabled"`
	ForegroundPausedUntil  string   `json:"foregroundPausedUntil,omitempty"`
	AssistMode             string   `json:"assistMode,omitempty"`
}

type trayCallbacks struct {
	OnLost          func()
	OnShow          func()
	OnQuick         func()
	OnPetMode       func()
	OnHide          func()
	OnRememberClose func(string)
	OnPetHead       func()
	OnScreenshot    func()
	OnCheckUpdate   func()
	OnOpen          func()
	OnQuit          func()
}

// App bridges Wails v2 native desktop controls to the embedded ErDai WebUI.
type App struct {
	ctx                    context.Context
	kernel                 *kernelManager
	tray                   *trayHost
	mu                     sync.Mutex
	miniMode               bool
	petMode                bool
	petDisplayMode         string
	startInPetMode         bool
	alwaysOnTop            bool
	hiddenToTray           bool
	quitting               bool
	powerSuspended         bool
	firstHideTip           bool
	normalWidth            int
	normalHeight           int
	quietEnabled           bool
	quietStart             string
	quietEnd               string
	foregroundSenseEnabled bool
	foregroundPausedUntil  time.Time
	lastLateNightNudgeDate string
	lastMemTrimAt          time.Time
	senseWakeCh            chan struct{}
	stopSense              chan struct{}
	fgCacheMu              sync.Mutex
	fgCacheSnap            ForegroundSnapshot
	fgCacheAt              time.Time
	assistMode             DesktopAssistMode
	guideAnnotations       []GuideAnnotation
	guideUpdatedAt         string
}

func NewApp(kernel *kernelManager) *App {
	cfg := loadDesktopModeConfig(kernel.dataDir)
	return &App{
		kernel:                 kernel,
		normalWidth:            1240,
		normalHeight:           800,
		quietEnabled:           cfg.QuietHoursEnabled,
		quietStart:             cfg.QuietStart,
		quietEnd:               cfg.QuietEnd,
		startInPetMode:         cfg.StartInPetMode,
		foregroundSenseEnabled: cfg.ForegroundSenseEnabled,
		senseWakeCh:            make(chan struct{}, 1),
		stopSense:              make(chan struct{}),
	}
}

func (a *App) wakeSenseLoop() {
	if a == nil || a.senseWakeCh == nil {
		return
	}
	select {
	case a.senseWakeCh <- struct{}{}:
	default:
	}
}

func (a *App) invalidateForegroundCache() {
	a.fgCacheMu.Lock()
	a.fgCacheAt = time.Time{}
	a.fgCacheMu.Unlock()
}

func (a *App) onPowerSuspend() {
	a.mu.Lock()
	a.powerSuspended = true
	a.mu.Unlock()
	a.wakeSenseLoop()
	if a.kernel != nil {
		a.kernel.setPowerSuspended(true)
	}
}

func (a *App) onPowerResume() {
	a.mu.Lock()
	a.powerSuspended = false
	a.mu.Unlock()
	a.invalidateForegroundCache()
	a.wakeSenseLoop()
	if a.kernel != nil {
		a.kernel.setPowerSuspended(false)
	}
}

func (a *App) refreshTrayTooltip() {
	a.mu.Lock()
	tray := a.tray
	a.mu.Unlock()
	if tray == nil || a.kernel == nil {
		return
	}
	snap := a.kernel.statusSnapshot()
	if snap.Mode == "remote" {
		if snap.RemoteConnected {
			tray.UpdateTooltip("Nisoo · 云端模式 · Alt+Space 呼出 · Alt+Shift+S 截屏")
		} else {
			tray.UpdateTooltip("Nisoo · 云端未连接 · Alt+Space 呼出")
		}
		return
	}
	tray.UpdateTooltip("Nisoo · 本机模式 · Alt+Space 呼出 · Alt+Shift+S 截屏")
}

func (a *App) emitWindowVisibility(ctx context.Context, visible bool, hiddenToTray bool) {
	if ctx == nil {
		return
	}
	wailsruntime.EventsEmit(ctx, "erdai:window-visibility", map[string]any{
		"visible":      visible,
		"hiddenToTray": hiddenToTray,
	})
	js := "try{document.documentElement.classList.remove('erdai-tray-hidden');window.dispatchEvent(new CustomEvent('erdai:desktop-visibility',{detail:{visible:true,hiddenToTray:false}}));}catch(e){}"
	if !visible {
		js = "try{document.documentElement.classList.add('erdai-tray-hidden');window.dispatchEvent(new CustomEvent('erdai:desktop-visibility',{detail:{visible:false,hiddenToTray:true}}));}catch(e){}"
	}
	wailsruntime.WindowExecJS(ctx, js)
}

func (a *App) startup(ctx context.Context) {
	a.mu.Lock()
	a.ctx = ctx
	a.mu.Unlock()
	tray := startDesktopTrayHost(trayCallbacks{
		OnLost: func() {
			a.mu.Lock()
			hidden := a.hiddenToTray
			a.mu.Unlock()
			if hidden {
				a.ShowMainWindow()
			}
		},
		OnShow: a.openWorkspace,
		OnHide: a.HideToTray,
		OnRememberClose: func(action string) {
			if err := a.SetCloseAction(action); err != nil {
				a.ShowNotification("未能保存关闭偏好", err.Error())
			}
		},
		OnQuick:       func() { a.ToggleQuickChat() },
		OnPetMode:     func() { a.SetPetDisplayMode("medallion") },
		OnPetHead:     func() { a.SetPetDisplayMode("head") },
		OnScreenshot:  func() { _ = a.TriggerQuickScreenshot() },
		OnCheckUpdate: func() { _ = a.CheckDesktopUpdate() },
		OnOpen:        func() { _ = a.OpenDataDir() },
		OnQuit:        func() { a.QuitApp() },
	})
	a.mu.Lock()
	a.tray = tray
	a.mu.Unlock()
	a.kernel.setStatusCallback(func(snap remoteStatusSnapshot) {
		a.refreshTrayTooltip()
		wailsruntime.EventsEmit(ctx, "erdai:connection-status", snap)
	})
	a.refreshTrayTooltip()

	a.mu.Lock()
	stopCh := a.stopSense
	a.mu.Unlock()

	go func() {
		if err := a.kernel.start(30 * time.Second); err == nil {
			wailsruntime.EventsEmit(ctx, "erdai:kernel-ready", map[string]any{"ready": true})
			a.mu.Lock()
			autoPet := a.startInPetMode
			a.mu.Unlock()
			if autoPet {
				a.SetPetMode(true)
			}
		}
		a.refreshTrayTooltip()
	}()
	go a.runForegroundSenseLoop()
	if stopCh != nil {
		go a.kernel.runRemoteHealthLoop(stopCh)
	}
}

func (a *App) shutdown(_ context.Context) {
	a.mu.Lock()
	stopCh := a.stopSense
	a.stopSense = nil
	a.mu.Unlock()
	if stopCh != nil {
		close(stopCh)
	}
	if a.tray != nil {
		a.tray.Stop()
	}
	if a.kernel != nil {
		a.kernel.stop()
	}
}

func (a *App) proxyHandler() http.Handler {
	return a.kernel.handler()
}

func (a *App) GetDesktopInfo() DesktopInfo {
	a.mu.Lock()
	mini := a.miniMode
	pet := a.petMode
	petDisplay := a.petDisplayMode
	if pet && petDisplay == "" {
		petDisplay = "medallion"
	}
	startPet := a.startInPetMode
	top := a.alwaysOnTop
	hidden := a.hiddenToTray
	tray := a.tray
	qEnabled := a.quietEnabled
	qStart := a.quietStart
	qEnd := a.quietEnd
	fgEnabled := a.foregroundSenseEnabled
	fgPaused := a.foregroundPausedUntil
	a.mu.Unlock()

	pausedUntil := ""
	if !fgPaused.IsZero() && time.Now().Before(fgPaused) {
		pausedUntil = fgPaused.Format(time.RFC3339)
	}

	info, _ := a.kernel.info()
	conn := a.kernel.statusSnapshot()
	ver := strings.TrimSpace(info.Version)
	if ver == "" || ver == "remote" {
		ver = desktopShellVersion()
	}
	hotkey := ""
	trayReady := false
	if tray != nil {
		trayReady = tray.IsReady()
		if tray.HasHotkey() && tray.HasScreenshotHotkey() {
			hotkey = "Alt+Space / Alt+Shift+S"
		} else if tray.HasHotkey() {
			hotkey = "Alt+Space"
		}
	}
	return DesktopInfo{
		Desktop:                true,
		MiniMode:               mini,
		AlwaysOnTop:            top,
		HiddenToTray:           hidden,
		DataDir:                info.DataDir,
		Version:                ver,
		Mode:                   conn.Mode,
		DeploymentMode:         conn.DeploymentMode,
		RemoteURL:              conn.RemoteURL,
		RemoteConnected:        conn.RemoteConnected,
		RemoteEdition:          conn.RemoteEdition,
		RemoteVersion:          conn.RemoteVersion,
		ProSyncContract:        conn.ProSyncContract,
		RemoteCapabilities:     conn.RemoteCapabilities,
		RemoteLatencyMs:        conn.RemoteLatencyMs,
		RemoteLastError:        conn.RemoteLastError,
		RemoteLastChecked:      conn.RemoteLastChecked,
		HasRemoteToken:         conn.HasRemoteToken,
		AuthRequired:           conn.AuthRequired,
		AuthVerified:           conn.AuthVerified,
		Hotkey:                 hotkey,
		TrayReady:              trayReady,
		QuietHoursEnabled:      qEnabled,
		QuietStart:             qStart,
		QuietEnd:               qEnd,
		AutostartSupported:     isAutostartSupported(),
		AutostartEnabled:       isAutostartEnabled(),
		PetMode:                pet,
		PetDisplayMode:         petDisplay,
		StartInPetMode:         startPet,
		ForegroundSenseEnabled: fgEnabled,
		ForegroundPausedUntil:  pausedUntil,
	}
}

func (a *App) openWorkspace() {
	a.mu.Lock()
	compact := a.petMode || a.miniMode
	a.mu.Unlock()
	if compact {
		a.SetMiniMode(false)
	}
	a.ShowMainWindow()
}

func (a *App) ShowMainWindow() {
	a.mu.Lock()
	wasHidden := a.hiddenToTray
	a.hiddenToTray = false
	ctx := a.ctx
	a.mu.Unlock()

	if a.kernel != nil {
		a.kernel.setBackgroundPaused(false)
	}
	if wasHidden {
		a.wakeSenseLoop()
	}
	if ctx != nil {
		wailsruntime.WindowUnminimise(ctx)
		wailsruntime.WindowShow(ctx)
		focusAppMainWindow()
		a.emitWindowVisibility(ctx, true, false)
	}
}

func (a *App) ToggleQuickChat() {
	a.mu.Lock()
	ctx := a.ctx
	hidden := a.hiddenToTray
	mini := a.miniMode
	a.mu.Unlock()

	if ctx == nil {
		return
	}
	if hidden {
		a.SetMiniMode(true)
		a.ShowMainWindow()
		wailsruntime.EventsEmit(ctx, "erdai:quick-focus", map[string]any{"mini": true})
		return
	}
	if mini {
		a.HideToTray()
		return
	}
	a.SetMiniMode(true)
	a.ShowMainWindow()
	wailsruntime.EventsEmit(ctx, "erdai:quick-focus", map[string]any{"mini": true})
}

func (a *App) snapshotNormalWindowSizeLocked(ctx context.Context) {
	if ctx == nil || a.miniMode || a.petMode || a.hiddenToTray {
		return
	}
	if wailsruntime.WindowIsMaximised(ctx) || wailsruntime.WindowIsFullscreen(ctx) {
		return
	}
	w, h := wailsruntime.WindowGetSize(ctx)
	if w >= 680 && h >= 520 {
		a.normalWidth = w
		a.normalHeight = h
	}
}

func (a *App) restoredNormalSizeLocked() (int, int) {
	w, h := a.normalWidth, a.normalHeight
	if w < 680 || h < 520 {
		return 1240, 800
	}
	return w, h
}

func (a *App) SetMiniMode(mini bool) bool {
	a.mu.Lock()
	ctx := a.ctx
	wasPet := a.petMode
	wasMini := a.miniMode
	wasHidden := a.hiddenToTray
	if mini {
		a.snapshotNormalWindowSizeLocked(ctx)
	}
	restoreW, restoreH := a.restoredNormalSizeLocked()
	a.miniMode = mini
	a.petMode = false
	a.alwaysOnTop = mini
	a.hiddenToTray = false
	a.mu.Unlock()

	if a.kernel != nil {
		a.kernel.setBackgroundPaused(false)
	}
	if ctx != nil {
		if wasPet {
			setPetWindowFrame("off")
			wailsruntime.EventsEmit(ctx, "erdai:pet-mode", map[string]any{"pet": false})
		}
		if mini {
			if !wasMini || wasPet {
				wailsruntime.WindowSetMinSize(ctx, 360, 540)
				wailsruntime.WindowSetSize(ctx, 430, 660)
			}
			wailsruntime.WindowSetAlwaysOnTop(ctx, true)
		} else {
			wailsruntime.WindowSetAlwaysOnTop(ctx, false)
			if wasMini || wasPet {
				wailsruntime.WindowSetMinSize(ctx, 360, 540)
				wailsruntime.WindowSetSize(ctx, restoreW, restoreH)
				wailsruntime.WindowCenter(ctx)
			}
		}
		if wasHidden {
			wailsruntime.WindowUnminimise(ctx)
			wailsruntime.WindowShow(ctx)
			a.emitWindowVisibility(ctx, true, false)
		}
	}
	return mini
}

func (a *App) TogglePetMode() bool {
	a.mu.Lock()
	next := !a.petMode
	a.mu.Unlock()
	return a.SetPetMode(next)
}

func normalizePetDisplayMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "medallion", "pet", "compact":
		return "medallion"
	case "head", "orb", "mini_head":
		return "head"
	case "expanded", "chat":
		return "expanded"
	default:
		return "off"
	}
}

func petWindowDimensions(mode string) (int, int) {
	switch mode {
	case "head":
		return 88, 88
	case "expanded":
		return 248, 316
	default:
		return 156, 156
	}
}

func (a *App) SetPetDisplayMode(mode string) string {
	normalized := normalizePetDisplayMode(mode)
	pet := normalized != "off"

	a.mu.Lock()
	ctx := a.ctx
	wasPet := a.petMode
	prevDisplay := a.petDisplayMode
	wasMini := a.miniMode
	wasHidden := a.hiddenToTray
	if pet && !wasPet {
		a.snapshotNormalWindowSizeLocked(ctx)
	}
	restoreW, restoreH := a.restoredNormalSizeLocked()
	a.petMode = pet
	if pet {
		a.petDisplayMode = normalized
	} else {
		a.petDisplayMode = "off"
	}
	a.miniMode = false
	a.alwaysOnTop = pet
	a.hiddenToTray = false
	a.mu.Unlock()

	if a.kernel != nil {
		a.kernel.setBackgroundPaused(false)
	}
	if ctx != nil {
		if pet && !wasPet && wailsruntime.WindowIsMaximised(ctx) {
			wailsruntime.WindowUnmaximise(ctx)
		}
		if wasPet && !pet {
			setPetWindowFrame("off")
		}
		if pet {
			petW, petH := petWindowDimensions(normalized)
			wailsruntime.WindowSetMinSize(ctx, 72, 72)
			wailsruntime.WindowSetAlwaysOnTop(ctx, true)
			if wasPet && prevDisplay != "" && prevDisplay != "off" && prevDisplay != normalized {
				oldW, oldH := petWindowDimensions(prevDisplay)
				curX, curY := wailsruntime.WindowGetPosition(ctx)
				wailsruntime.WindowSetSize(ctx, petW, petH)
				nextX := curX + (oldW - petW)
				nextY := curY + (oldH - petH)
				if nextX < 0 {
					nextX = 0
				}
				if nextY < 0 {
					nextY = 0
				}
				wailsruntime.WindowSetPosition(ctx, nextX, nextY)
			} else {
				wailsruntime.WindowSetSize(ctx, petW, petH)
				if x, y, ok := desktopBottomRightWorkAreaCorner(petW, petH); ok {
					wailsruntime.WindowSetPosition(ctx, x, y)
				}
			}
		} else {
			wailsruntime.WindowSetAlwaysOnTop(ctx, false)
			wailsruntime.WindowSetMinSize(ctx, 360, 540)
			wailsruntime.WindowSetSize(ctx, restoreW, restoreH)
			wailsruntime.WindowCenter(ctx)
		}
		if wasHidden || wasPet != pet || wasMini {
			wailsruntime.WindowUnminimise(ctx)
			wailsruntime.WindowShow(ctx)
			a.emitWindowVisibility(ctx, true, false)
		}
		if pet {
			setPetWindowFrame(normalized)
		}
		if wasPet != pet || prevDisplay != normalized {
			wailsruntime.EventsEmit(ctx, "erdai:pet-mode", map[string]any{
				"pet":         pet,
				"displayMode": normalized,
			})
		}
	}
	return normalized
}

func (a *App) SetPetMode(pet bool) bool {
	if pet {
		return a.SetPetDisplayMode("medallion") != "off"
	}
	return a.SetPetDisplayMode("off") != "off"
}

func (a *App) SetStartInPetMode(enabled bool) DesktopInfo {
	a.mu.Lock()
	a.startInPetMode = enabled
	a.mu.Unlock()
	if a.kernel != nil && strings.TrimSpace(a.kernel.dataDir) != "" {
		cfg := loadDesktopModeConfig(a.kernel.dataDir)
		cfg.StartInPetMode = enabled
		_ = saveDesktopModeConfig(a.kernel.dataDir, cfg)
	}
	return a.GetDesktopInfo()
}

func (a *App) SetForegroundSense(enabled bool) DesktopInfo {
	a.mu.Lock()
	a.foregroundSenseEnabled = enabled
	if !enabled {
		a.foregroundPausedUntil = time.Time{}
	}
	a.mu.Unlock()
	a.invalidateForegroundCache()
	a.wakeSenseLoop()
	if a.kernel != nil && strings.TrimSpace(a.kernel.dataDir) != "" {
		cfg := loadDesktopModeConfig(a.kernel.dataDir)
		cfg.ForegroundSenseEnabled = enabled
		_ = saveDesktopModeConfig(a.kernel.dataDir, cfg)
	}
	return a.GetDesktopInfo()
}

func (a *App) PauseForegroundSense(minutes int) DesktopInfo {
	a.mu.Lock()
	if minutes <= 0 {
		a.foregroundPausedUntil = time.Time{}
	} else {
		if minutes > 480 {
			minutes = 480
		}
		a.foregroundPausedUntil = time.Now().Add(time.Duration(minutes) * time.Minute)
	}
	a.mu.Unlock()
	a.invalidateForegroundCache()
	a.wakeSenseLoop()
	return a.GetDesktopInfo()
}

func (a *App) GetForegroundSnapshot() ForegroundSnapshot {
	a.mu.Lock()
	enabled := a.foregroundSenseEnabled
	pausedUntil := a.foregroundPausedUntil
	hidden := a.hiddenToTray
	suspended := a.powerSuspended
	a.mu.Unlock()

	now := time.Now()
	if !enabled {
		return ForegroundSnapshot{Enabled: false, Category: "disabled", UpdatedAt: now.Format(time.RFC3339)}
	}
	if !pausedUntil.IsZero() && now.Before(pausedUntil) {
		return ForegroundSnapshot{
			Enabled:     true,
			PausedUntil: pausedUntil.Format(time.RFC3339),
			Category:    "idle",
			SafeTitle:   "已暂停感知",
			UpdatedAt:   now.Format(time.RFC3339),
		}
	}
	if hidden || suspended {
		return ForegroundSnapshot{
			Enabled:   true,
			Category:  "idle",
			SafeTitle: "后台静默中",
			UpdatedAt: now.Format(time.RFC3339),
		}
	}

	a.fgCacheMu.Lock()
	if !a.fgCacheAt.IsZero() && now.Sub(a.fgCacheAt) < 2*time.Second {
		cached := a.fgCacheSnap
		a.fgCacheMu.Unlock()
		return cached
	}
	a.fgCacheMu.Unlock()

	title, procPath := readForegroundWindowNative()
	snap := SanitizeForegroundWindow(title, procPath)

	a.fgCacheMu.Lock()
	a.fgCacheSnap = snap
	a.fgCacheAt = now
	a.fgCacheMu.Unlock()
	return snap
}

func isLateNightWindow(now time.Time) bool {
	minOfDay := now.Hour()*60 + now.Minute()
	return minOfDay >= 23*60+30 || minOfDay < 4*60+30
}

func nextLateNightWindow(now time.Time) time.Time {
	if isLateNightWindow(now) {
		return now
	}
	target := time.Date(now.Year(), now.Month(), now.Day(), 23, 30, 0, 0, now.Location())
	if !target.After(now) {
		target = target.Add(24 * time.Hour)
	}
	return target
}

func (a *App) runForegroundSenseLoop() {
	var timer *time.Timer
	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
		}
	}
	defer stopTimer()

	for {
		a.mu.Lock()
		stopCh := a.stopSense
		enabled := a.foregroundSenseEnabled
		pausedUntil := a.foregroundPausedUntil
		suspended := a.powerSuspended
		lastKey := a.lastLateNightNudgeDate
		ctx := a.ctx
		a.mu.Unlock()
		if stopCh == nil {
			return
		}

		now := time.Now()
		// Sleep with zero periodic wake-ups when disabled or power-suspended.
		if !enabled || suspended {
			stopTimer()
			select {
			case <-stopCh:
				return
			case <-a.senseWakeCh:
				continue
			}
		}

		var waitDur time.Duration
		if !pausedUntil.IsZero() && now.Before(pausedUntil) {
			waitDur = pausedUntil.Sub(now) + time.Second
		} else if !isLateNightWindow(now) {
			// Zero daytime wakeups: sleep directly until the 23:30 late-night care window.
			waitDur = nextLateNightWindow(now).Sub(now) + time.Second
		} else {
			waitDur = 45 * time.Second
		}

		stopTimer()
		timer = time.NewTimer(waitDur)
		select {
		case <-stopCh:
			return
		case <-a.senseWakeCh:
			continue
		case <-timer.C:
			if !isLateNightWindow(time.Now()) {
				continue
			}
			title, procPath := readForegroundWindowNative()
			snap := SanitizeForegroundWindow(title, procPath)
			should, nextKey := ShouldCareNudgeLateNight(time.Now(), lastKey, snap)
			if should && ctx != nil {
				a.mu.Lock()
				a.lastLateNightNudgeDate = nextKey
				a.mu.Unlock()
				msg := "已经深夜啦，今天辛苦了～喝口温水活动一下肩膀，早点休息哦。"
				a.ShowNotification("Nisoo 休息提醒", msg)
				wailsruntime.EventsEmit(ctx, "erdai:care-nudge", map[string]string{
					"title": "Nisoo 休息提醒",
					"body":  msg,
				})
			}
		}
	}
}

func (a *App) ToggleAlwaysOnTop() bool {
	a.mu.Lock()
	a.alwaysOnTop = !a.alwaysOnTop
	next := a.alwaysOnTop
	ctx := a.ctx
	a.mu.Unlock()

	if ctx != nil {
		wailsruntime.WindowSetAlwaysOnTop(ctx, next)
	}
	return next
}

func (a *App) ReadClipboardText() (string, error) {
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx == nil {
		return "", nil
	}
	return wailsruntime.ClipboardGetText(ctx)
}

func (a *App) ReadClipboardImage() (string, error) {
	return readClipboardImageNative()
}

func (a *App) CaptureScreenImage() (string, error) {
	return captureScreenNative()
}

func (a *App) TriggerQuickScreenshot() string {
	a.mu.Lock()
	ctx := a.ctx
	wasHidden := a.hiddenToTray
	tray := a.tray
	a.mu.Unlock()

	if ctx != nil && !wasHidden {
		wailsruntime.WindowHide(ctx)
		time.Sleep(160 * time.Millisecond)
	}
	img, err := captureScreenNative()
	a.SetMiniMode(true)
	a.ShowMainWindow()
	if err != nil || strings.TrimSpace(img) == "" {
		if tray != nil && tray.IsReady() {
			msg := "未能截取屏幕画面"
			if err != nil {
				msg = err.Error()
			}
			tray.ShowBalloon("截屏直问失败", msg)
		}
		return ""
	}
	if ctx != nil {
		wailsruntime.EventsEmit(ctx, "erdai:quick-screenshot", map[string]any{"image": img})
	}
	return img
}

type desktopUpdateStatus struct {
	OK             bool   `json:"ok"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	Message        string `json:"message"`
	ReleaseURL     string `json:"releaseUrl,omitempty"`
}

func checkReleaseUpdateFromEndpoint(client *http.Client, url, currentVersion string) desktopUpdateStatus {
	return fetchReleaseUpdate(client, url, currentVersion, false)
}

func fetchReleaseUpdate(client *http.Client, url, currentVersion string, allowPrivate404 bool) desktopUpdateStatus {
	cur := strings.TrimPrefix(strings.TrimSpace(currentVersion), "v")
	out := desktopUpdateStatus{CurrentVersion: cur}
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		out.Message = err.Error()
		return out
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "nisoo-desktop/"+desktopShellVersion())
	resp, err := client.Do(req)
	if err != nil {
		out.Message = "检查更新失败：" + err.Error()
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound && allowPrivate404 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return desktopUpdateStatus{
			OK:             true,
			CurrentVersion: cur,
			LatestVersion:  cur,
			HasUpdate:      false,
			Message:        fmt.Sprintf("当前为私有构建版 v%s（云端 API 模式运行正常）。", cur),
		}
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		out.Message = fmt.Sprintf("检查更新返回 HTTP %d", resp.StatusCode)
		return out
	}
	var gh struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&gh); err != nil {
		out.Message = "解析发布信息失败"
		return out
	}
	latest := strings.TrimPrefix(strings.TrimSpace(gh.TagName), "v")
	out.OK = true
	out.LatestVersion = latest
	out.ReleaseURL = gh.HTMLURL
	out.HasUpdate = latest != "" && cur != "" && desktopSemverLessThan(cur, latest)
	if out.HasUpdate {
		out.Message = fmt.Sprintf("发现新版本 v%s（当前 v%s），可前往 GitHub Releases 下载更新。", latest, cur)
	} else {
		out.Message = fmt.Sprintf("当前已是最新版本 v%s。", cur)
	}
	return out
}

const defaultDesktopReleaseEndpoint = "https://api.github.com/repos/margetrp-hub/nisoo/releases/latest"

func resolveDesktopUpdateStatus(client *http.Client, customEndpoint, shellVer, mode, remoteVer string, remoteConnected bool) desktopUpdateStatus {
	cur := strings.TrimPrefix(strings.TrimSpace(shellVer), "v")
	if cur == "" || cur == "remote" {
		cur = desktopShellVersion()
	}
	custom := strings.TrimSpace(customEndpoint)
	if custom != "" {
		return fetchReleaseUpdate(client, custom, cur, false)
	}
	if normalizeDesktopMode(mode) == "remote" && remoteConnected && strings.TrimSpace(remoteVer) != "" {
		rv := strings.TrimPrefix(strings.TrimSpace(remoteVer), "v")
		out := desktopUpdateStatus{
			OK:             true,
			CurrentVersion: cur,
			LatestVersion:  rv,
			HasUpdate:      rv != "" && cur != "" && desktopSemverLessThan(cur, rv),
		}
		if out.HasUpdate {
			out.Message = fmt.Sprintf("云端服务版本为 v%s（当前桌面壳 v%s）。", rv, cur)
		} else {
			out.Message = fmt.Sprintf("已与云端服务保持同步（v%s）。", cur)
		}
		return out
	}
	return fetchReleaseUpdate(client, defaultDesktopReleaseEndpoint, cur, true)
}

func (a *App) CheckDesktopUpdate() desktopUpdateStatus {
	info, _ := a.kernel.info()
	conn := a.kernel.statusSnapshot()
	shellVer := firstNonEmpty(info.Version, desktopShellVersion())
	status := resolveDesktopUpdateStatus(
		&http.Client{Timeout: 8 * time.Second},
		os.Getenv("ERDAI_UPDATE_API_URL"),
		shellVer,
		conn.Mode,
		conn.RemoteVersion,
		conn.RemoteConnected,
	)
	a.ShowNotification("Nisoo 版本检查", status.Message)
	return status
}

func (a *App) OpenDataDir() error {
	info, _ := a.kernel.info()
	if info.DataDir == "" {
		return nil
	}
	return openFolderNative(info.DataDir)
}

func (a *App) HideToTray() {
	a.mu.Lock()
	tray := a.tray
	a.mu.Unlock()
	// Never pause the UI or hide the taskbar button without a working tray icon.
	if tray == nil || !tray.EnsureIcon() {
		a.ShowNotification("托盘暂不可用", "Nisoo 已最小化到任务栏。")
		a.MinimiseWindow()
		return
	}
	a.mu.Lock()
	a.hiddenToTray = true
	firstTip := !a.firstHideTip
	if firstTip {
		a.firstHideTip = true
	}
	shouldTrim := time.Since(a.lastMemTrimAt) >= 30*time.Second
	if shouldTrim {
		a.lastMemTrimAt = time.Now()
	}
	ctx := a.ctx
	a.mu.Unlock()

	if a.kernel != nil {
		a.kernel.setBackgroundPaused(true)
	}
	a.wakeSenseLoop()

	if ctx != nil {
		a.emitWindowVisibility(ctx, false, true)
		wailsruntime.WindowHide(ctx)
		if firstTip {
			tray.ShowBalloon("Nisoo 已收进托盘", "单击通知区的 Nisoo 图标，或再次双击桌面程序即可打开。图标可能在 ∧ 里。")
		}
	}
	if shouldTrim {
		var kernelPID int
		if a.kernel != nil {
			kernelPID = a.kernel.localPID()
		}
		go func(pid int) {
			time.Sleep(250 * time.Millisecond)
			a.mu.Lock()
			stillHidden := a.hiddenToTray
			a.mu.Unlock()
			if stillHidden {
				trimDesktopWorkingSet(pid)
			}
		}(kernelPID)
	}
}

func (a *App) MinimiseWindow() {
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx != nil {
		wailsruntime.WindowMinimise(ctx)
	}
}

func (a *App) ToggleMaximiseWindow() bool {
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx == nil {
		return false
	}
	wailsruntime.WindowToggleMaximise(ctx)
	return wailsruntime.WindowIsMaximised(ctx)
}

func normalizeCloseAction(action string) string {
	switch action {
	case "tray", "quit":
		return action
	default:
		return "ask"
	}
}

func (a *App) GetCloseAction() string {
	return normalizeCloseAction(loadDesktopModeConfig(a.kernel.dataDir).CloseAction)
}

func (a *App) SetCloseAction(action string) error {
	cfg := loadDesktopModeConfig(a.kernel.dataDir)
	cfg.CloseAction = normalizeCloseAction(action)
	return saveDesktopModeConfig(a.kernel.dataDir, cfg)
}

func (a *App) ShowPetMenu() {
	a.mu.Lock()
	tray, pet := a.tray, a.petMode
	a.mu.Unlock()
	if pet && tray != nil {
		tray.showMenu(false)
	}
}

func (a *App) beforeClose(_ context.Context) bool {
	a.mu.Lock()
	quitting := a.quitting
	a.mu.Unlock()
	if !quitting {
		go a.CloseWindow()
	}
	return !quitting
}

func (a *App) CloseWindow() {
	switch a.GetCloseAction() {
	case "tray":
		a.HideToTray()
	case "quit":
		a.QuitApp()
	default:
		a.mu.Lock()
		tray, ctx := a.tray, a.ctx
		a.mu.Unlock()
		if tray != nil && tray.showMenu(true) {
			return
		}
		if ctx != nil {
			choice, err := wailsruntime.MessageDialog(ctx, wailsruntime.MessageDialogOptions{Type: wailsruntime.QuestionDialog, Title: "Nisoo", Message: "托盘暂不可用。要退出 Nisoo吗？", Buttons: []string{"Yes", "No"}, DefaultButton: "No"})
			if err == nil && choice == "Yes" {
				a.QuitApp()
			}
		}
	}
}

func isQuietTimeNow(now time.Time, startHHMM, endHHMM string) bool {
	parseClock := func(raw string) (int, bool) {
		parts := strings.Split(strings.TrimSpace(raw), ":")
		if len(parts) != 2 {
			return 0, false
		}
		hh, errH := strconv.Atoi(strings.TrimSpace(parts[0]))
		mm, errM := strconv.Atoi(strings.TrimSpace(parts[1]))
		if errH != nil || errM != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
			return 0, false
		}
		return hh*60 + mm, true
	}
	startMin, ok1 := parseClock(startHHMM)
	endMin, ok2 := parseClock(endHHMM)
	if !ok1 || !ok2 {
		return false
	}
	curMin := now.Hour()*60 + now.Minute()
	if startMin == endMin {
		return true
	}
	if startMin < endMin {
		return curMin >= startMin && curMin < endMin
	}
	return curMin >= startMin || curMin < endMin
}

func (a *App) SetQuietHours(enabled bool, startHHMM, endHHMM string) bool {
	a.mu.Lock()
	a.quietEnabled = enabled
	if strings.TrimSpace(startHHMM) != "" {
		a.quietStart = strings.TrimSpace(startHHMM)
	}
	if strings.TrimSpace(endHHMM) != "" {
		a.quietEnd = strings.TrimSpace(endHHMM)
	}
	qStart := a.quietStart
	qEnd := a.quietEnd
	a.mu.Unlock()

	if a.kernel != nil && strings.TrimSpace(a.kernel.dataDir) != "" {
		cfg := loadDesktopModeConfig(a.kernel.dataDir)
		cfg.QuietHoursEnabled = enabled
		cfg.QuietStart = qStart
		cfg.QuietEnd = qEnd
		_ = saveDesktopModeConfig(a.kernel.dataDir, cfg)
	}
	return enabled
}

func (a *App) SetAutostart(enabled bool) (bool, error) {
	if err := setAutostartEnabled(enabled); err != nil {
		return isAutostartEnabled(), err
	}
	return isAutostartEnabled(), nil
}

func (a *App) TestRemoteServer(remoteURL string) map[string]any {
	return a.TestRemoteServerWithToken(remoteURL, "")
}

func (a *App) TestRemoteServerWithToken(remoteURL, remoteToken string) map[string]any {
	effectiveToken := strings.TrimSpace(remoteToken)
	if effectiveToken == "" && a.kernel != nil {
		effectiveToken = loadDesktopRemoteToken(a.kernel.dataDir)
	}
	res := probeRemoteServerWithToken(remoteURL, effectiveToken)
	return map[string]any{
		"ok":              res.OK,
		"version":         res.Version,
		"schemaVersion":   res.SchemaVersion,
		"edition":         res.Edition,
		"deploymentMode":  res.DeploymentMode,
		"proSyncContract": res.ProSyncContract,
		"capabilities":    res.Capabilities,
		"latencyMs":       res.LatencyMs,
		"hasRemoteToken":  res.HasRemoteToken,
		"authRequired":    res.AuthRequired,
		"authVerified":    res.AuthVerified,
		"message":         res.Message,
	}
}

func (a *App) ReconnectRemoteServer() (DesktopInfo, error) {
	if a.kernel == nil {
		return a.GetDesktopInfo(), nil
	}
	_, err := a.kernel.reconnectRemote()
	a.refreshTrayTooltip()
	return a.GetDesktopInfo(), err
}

func (a *App) SaveConnectionMode(mode, remoteURL string) (DesktopInfo, error) {
	return a.SaveRemoteConnection(mode, remoteURL, "", false)
}

func (a *App) SaveRemoteConnection(mode, remoteURL, remoteToken string, clearToken bool) (DesktopInfo, error) {
	if a.kernel == nil {
		return a.GetDesktopInfo(), nil
	}
	err := a.kernel.applyConnectionMode(mode, remoteURL, remoteToken, clearToken)
	a.refreshTrayTooltip()
	if err != nil {
		return a.GetDesktopInfo(), err
	}
	return a.GetDesktopInfo(), nil
}

func (a *App) ShowNotification(title, body string) {
	a.mu.Lock()
	qEnabled := a.quietEnabled
	qStart := a.quietStart
	qEnd := a.quietEnd
	ctx := a.ctx
	tray := a.tray
	a.mu.Unlock()

	if qEnabled && isQuietTimeNow(time.Now(), qStart, qEnd) {
		return
	}
	if tray != nil && tray.IsReady() {
		tray.ShowBalloon(title, body)
	}
	if ctx != nil {
		wailsruntime.EventsEmit(ctx, "erdai:desktop-notification", map[string]string{
			"title": title,
			"body":  body,
		})
	}
}

func (a *App) QuitApp() {
	a.mu.Lock()
	a.quitting = true
	ctx := a.ctx
	tray := a.tray
	a.mu.Unlock()

	if tray != nil {
		tray.Stop()
	}
	if ctx != nil {
		wailsruntime.Quit(ctx)
	}
}
