// ErDai Desktop — Author: ohlao

package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

// Relocate only WebView2 storage, keeping the database and cloud settings.
func desktopWebviewDir(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	dir := loadDesktopModeConfig(dataDir).WebviewProfileDir
	if filepath.IsAbs(dir) && !strings.HasPrefix(filepath.ToSlash(dir), "//") {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return filepath.Clean(dir)
		}
	}
	return filepath.Join(dataDir, "webview2")
}

const desktopClassName = "NisooDesktopWindow"

func main() {
	kernel := newKernelManager()
	app := NewApp(kernel)
	title, instanceID := "Nisoo", "com.erdai.agent.desktop.v1"
	if desktopChannel == "preview" {
		title, instanceID = "Nisoo 预览版", "com.nisoo.desktop.preview"
	}

	err := wails.Run(&options.App{
		Title:     title,
		Width:     1240,
		Height:    800,
		MinWidth:  360,
		MinHeight: 540,
		Frameless: true,
		AssetServer: &assetserver.Options{
			Handler: app.proxyHandler(),
		},
		BackgroundColour: &options.RGBA{R: 0, G: 0, B: 0, A: 0},
		Windows: &windows.Options{
			WindowClassName:      desktopClassName,
			Theme:                windows.Light,
			WebviewIsTransparent: true,
			// Let DWM round restored windows and square maximised ones. The pet
			// shares this WebView and needs alpha without a system backdrop.
			WindowIsTranslucent: true,
			BackdropType:        windows.None,
			CustomTheme: &windows.ThemeSettings{
				LightModeBorder:         windows.RGB(154, 157, 164),
				LightModeBorderInactive: windows.RGB(178, 180, 186),
			},
			WebviewUserDataPath:  desktopWebviewDir(kernel.dataDir),
			ResizeDebounceMS:     32,
			IsZoomControlEnabled: false,
			DisablePinchZoom:     true,
			OnSuspend:            app.onPowerSuspend,
			OnResume:             app.onPowerResume,
		},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: instanceID,
			OnSecondInstanceLaunch: func(_ options.SecondInstanceData) {
				app.openWorkspace()
			},
		},
		OnBeforeClose: app.beforeClose,
		OnStartup:     app.startup,
		OnShutdown:    app.shutdown,
		Bind: []any{
			app,
		},
	})
	if err != nil {
		showStartupError()
		log.Fatal(err)
	}
}
