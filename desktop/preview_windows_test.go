package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPreviewProfileIsolation(t *testing.T) {
	previous := desktopChannel
	t.Cleanup(func() { desktopChannel = previous })
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("NISOO_DATA_DIR", "")
	t.Setenv("ERDAI_DATA_DIR", "")
	desktopChannel = "stable"
	if resolveDesktopDataDir() != filepath.Join(root, "Nisoo") || autostartValueName() != "Nisoo" {
		t.Fatalf("fresh stable install should default to Nisoo, got dir=%q autostart=%q", resolveDesktopDataDir(), autostartValueName())
	}
	legacyRoot := t.TempDir()
	t.Setenv("LOCALAPPDATA", legacyRoot)
	if err := os.MkdirAll(filepath.Join(legacyRoot, "ErDai"), 0o700); err != nil {
		t.Fatal(err)
	}
	if resolveDesktopDataDir() != filepath.Join(legacyRoot, "ErDai") {
		t.Fatalf("existing legacy ErDai directory must remain compatible, got %q", resolveDesktopDataDir())
	}
	t.Setenv("LOCALAPPDATA", root)
	desktopChannel = "preview"
	if resolveDesktopDataDir() != filepath.Join(root, "Nisoo", "Preview") || autostartValueName() != "NisooPreview" {
		t.Fatal("preview must use separate defaults")
	}
	t.Setenv("ERDAI_DATA_DIR", root)
	if resolveDesktopDataDir() != root {
		t.Fatal("explicit data dir ignored")
	}
}

func TestClosePreferences(t *testing.T) {
	dir := t.TempDir()
	a := &App{kernel: &kernelManager{dataDir: dir}}
	if a.GetCloseAction() != "ask" {
		t.Fatal("fresh installs must ask")
	}
	if err := saveDesktopModeConfig(dir, desktopModeConfig{StartInPetMode: true, QuietHoursEnabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, choice := range []string{"tray", "quit", "ask", "invalid"} {
		if err := a.SetCloseAction(choice); err != nil {
			t.Fatal(err)
		}
		cfg := loadDesktopModeConfig(dir)
		want := choice
		if choice == "invalid" {
			want = "ask"
		}
		if a.GetCloseAction() != want || !cfg.StartInPetMode || !cfg.QuietHoursEnabled {
			t.Fatalf("close action %s changed unrelated settings or failed to persist", choice)
		}
	}
}

func TestCloseChoiceDispatch(t *testing.T) {
	for _, tc := range []struct {
		id   uintptr
		want string
	}{{menuHide, "hide"}, {menuQuitApp, "exit"}, {menuAlwaysHide, "tray:hide"}, {menuAlwaysQuit, "quit:exit"}, {menuShowMain, "open"}, {menuPetMode, "pet"}, {menuPetHead, "head"}} {
		result := make(chan string, 1)
		saved := ""
		h := &trayHost{cb: trayCallbacks{OnRememberClose: func(a string) { saved = a + ":" }, OnHide: func() { result <- saved + "hide" }, OnQuit: func() { result <- saved + "exit" }, OnShow: func() { result <- "open" }, OnPetMode: func() { result <- "pet" }, OnPetHead: func() { result <- "head" }}}
		h.runCommand(tc.id)
		select {
		case got := <-result:
			if got != tc.want {
				t.Fatalf("%d: got %q, want %q", tc.id, got, tc.want)
			}
		case <-time.After(time.Second):
			t.Fatal("missed menu command")
		}
	}
}
