package main

import (
	"strings"
	"testing"
)

func TestCrossPlatformAutostartTemplatesAndPNGValidation(t *testing.T) {
	plist := formatDarwinLaunchAgentPlist("/Applications/Nisoo.app/Contents/MacOS/Nisoo")
	if !strings.Contains(plist, "com.nisoo.desktop") || !strings.Contains(plist, "--autostart") {
		t.Fatalf("unexpected plist: %s", plist)
	}
	entry := formatLinuxAutostartDesktopEntry("/usr/local/bin/nisoo-desktop")
	if !strings.Contains(entry, "Name=Nisoo") || !strings.Contains(entry, `--autostart`) {
		t.Fatalf("unexpected desktop entry: %s", entry)
	}
	validPNG := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	if got := encodeClipboardPNGDataURI(validPNG); !strings.HasPrefix(got, "data:image/png;base64,") {
		t.Fatalf("expected valid PNG data URI, got %q", got)
	}
	if got := encodeClipboardPNGDataURI([]byte("not-a-png")); got != "" {
		t.Fatalf("expected non-PNG rejected, got %q", got)
	}
}
