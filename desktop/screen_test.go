package main

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"
)

func TestBGRABufferToPNGDataURIScalesDownOversizedFrame(t *testing.T) {
	const width, height = 2400, 1200
	buf := make([]byte, width*height*4)
	for i := 0; i < len(buf); i += 4 {
		buf[i] = 200   // B
		buf[i+1] = 120 // G
		buf[i+2] = 40  // R
		buf[i+3] = 255
	}
	uri, err := bgraBufferToPNGDataURI(buf, width, height, defaultDesktopScreenMaxDimension)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(uri, "data:image/png;base64,") {
		t.Fatalf("unexpected URI prefix: %q", uri[:min(32, len(uri))])
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 1600 || cfg.Height != 800 {
		t.Fatalf("expected 1600x800 scaled screenshot, got %dx%d", cfg.Width, cfg.Height)
	}
}
