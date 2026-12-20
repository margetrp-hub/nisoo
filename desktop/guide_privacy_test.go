package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"
)

func TestDesktopGuideModeHardRefusesDriveAndDirectInput(t *testing.T) {
	app := &App{}

	// 1. Drive mode must be rejected unconditionally.
	if _, err := app.SetAssistMode("drive"); !errors.Is(err, ErrUnsupportedAssistMode) {
		t.Fatalf("expected ErrUnsupportedAssistMode for drive, got %v", err)
	}

	// 2. Guide mode accepts read-only annotations but refuses all mouse/keyboard actions.
	snap, err := app.SetAssistMode("guide")
	if err != nil || snap.Mode != AssistModeGuide {
		t.Fatalf("SetAssistMode(guide) failed: snap=%+v err=%v", snap, err)
	}
	for _, forbidden := range []string{"click", "double_click", "type", "press", "drag", "scroll", "hotkey"} {
		if err := app.EvaluateDesktopAction(forbidden); !errors.Is(err, ErrGuideModeActionRefused) {
			t.Fatalf("expected Guide mode to hard-refuse %q, got %v", forbidden, err)
		}
	}
	for _, allowed := range []string{"highlight", "circle", "arrow", "label", "say"} {
		if err := app.EvaluateDesktopAction(allowed); err != nil {
			t.Fatalf("expected Guide mode to allow read-only %q, got %v", allowed, err)
		}
	}

	// 3. Push valid annotations, reject out-of-bounds, and clear cleanly.
	updated, err := app.PushGuideAnnotations([]GuideAnnotation{
		{ID: "step-1", Kind: "highlight", X: 0.1, Y: 0.2, W: 0.3, H: 0.1, Text: "点击这里查看设置", StepIndex: 1},
	})
	if err != nil || len(updated.Annotations) != 1 {
		t.Fatalf("PushGuideAnnotations failed: %+v err=%v", updated, err)
	}
	if _, err := app.PushGuideAnnotations([]GuideAnnotation{
		{Kind: "circle", X: 1.5, Y: 0.2, W: 0.1, H: 0.1},
	}); err == nil {
		t.Fatal("expected out-of-bounds annotation rejected")
	}
	cleared := app.ClearGuideAnnotations()
	if len(cleared.Annotations) != 0 {
		t.Fatalf("expected empty annotations after ClearGuideAnnotations, got %d", len(cleared.Annotations))
	}
}

func TestSingleAppBlackPrivacyMaskAndBlockedWindow(t *testing.T) {
	const w, h = 8, 6
	// Fill entire BGRA buffer with vivid non-black pixels (B=40, G=120, R=220, A=255).
	bgra := make([]byte, w*h*4)
	for i := 0; i < len(bgra); i += 4 {
		bgra[i] = 40
		bgra[i+1] = 120
		bgra[i+2] = 220
		bgra[i+3] = 255
	}

	// 1. Sensitive foreground window (password manager / checkout) fails closed with 0 pixels encoded.
	focus := image.Rect(2, 1, 6, 4)
	if uri, snap, err := CapturePrivacyGuardedPNGDataURI(bgra, w, h, 1600, "1Password Vault", "1password.exe", &focus); !errors.Is(err, ErrPrivacyWindowBlocked) || uri != "" || !snap.Blocked {
		t.Fatalf("expected ErrPrivacyWindowBlocked for 1Password, got uriLen=%d snap=%+v err=%v", len(uri), snap, err)
	}

	// 2. Allowed coding window with focusRect masks all pixels outside [2..6, 1..4) to solid black (0,0,0,255).
	uri, snap, err := CapturePrivacyGuardedPNGDataURI(bgra, w, h, 1600, "main.go - Visual Studio Code", "Code.exe", &focus)
	if err != nil || snap.Blocked || !strings.HasPrefix(uri, "data:image/png;base64,") {
		t.Fatalf("CapturePrivacyGuardedPNGDataURI failed: snap=%+v err=%v", snap, err)
	}
	rawPNG, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, "data:image/png;base64,"))
	if err != nil {
		t.Fatalf("decode PNG base64: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(rawPNG))
	if err != nil {
		t.Fatalf("decode PNG image: %v", err)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			r8, g8, b8, a8 := uint8(r>>8), uint8(g>>8), uint8(b>>8), uint8(a>>8)
			inside := x >= focus.Min.X && x < focus.Max.X && y >= focus.Min.Y && y < focus.Max.Y
			if inside {
				if r8 != 220 || g8 != 120 || b8 != 40 || a8 != 255 {
					t.Fatalf("inside pixel (%d,%d) corrupted: got (%d,%d,%d,%d)", x, y, r8, g8, b8, a8)
				}
			} else {
				if r8 != 0 || g8 != 0 || b8 != 0 || a8 != 255 {
					t.Fatalf("outside pixel (%d,%d) leaked non-black color: got (%d,%d,%d,%d)", x, y, r8, g8, b8, a8)
				}
			}
		}
	}
}
