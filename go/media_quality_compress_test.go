package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func TestCompressQualityImageDownscalesAndShrinksLargePNG(t *testing.T) {
	t.Parallel()
	const srcW, srcH = 1600, 1200
	img := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
	state := uint32(0x9e3779b9)
	for y := range srcH {
		for x := range srcW {
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			// Smooth natural-like gradient mixed with subtle texture prevents PNG deflate from collapsing.
			baseR := uint8((x * 255) / srcW)
			baseG := uint8((y * 255) / srcH)
			baseB := uint8(((x + y) * 127) / (srcW + srcH))
			jitter := int(state&0x0f) - 8
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(min(255, max(0, int(baseR)+jitter))),
				G: uint8(min(255, max(0, int(baseG)+jitter))),
				B: uint8(min(255, max(0, int(baseB)-jitter))),
				A: 255,
			})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	rawPNG := pngBuf.Bytes()
	if len(rawPNG) < 200*1024 {
		t.Fatalf("expected large noisy PNG > 200KB, got %d bytes", len(rawPNG))
	}

	uri, ok := compressQualityImageBytes(rawPNG, "image/png", 768, 82)
	if !ok || !strings.HasPrefix(uri, "data:image/jpeg;base64,") {
		t.Fatalf("expected compressed jpeg data URI, ok=%v prefix=%q", ok, uri[:min(32, len(uri))])
	}
	decodedBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, "data:image/jpeg;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	if len(decodedBytes) >= len(rawPNG)/4 {
		t.Fatalf("expected substantial shrink: png=%d jpeg=%d", len(rawPNG), len(decodedBytes))
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(decodedBytes))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 768 || cfg.Height != 576 {
		t.Fatalf("unexpected dimensions %dx%d, want 768x576", cfg.Width, cfg.Height)
	}

	srcDataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(rawPNG)
	compressedURI := compressQualityImageDataURI(srcDataURI, 768, 82)
	if compressedURI != uri {
		t.Fatal("compressQualityImageDataURI mismatch")
	}
}

func TestCompressQualityImageFallsBackSafelyOnInvalidOrTinyInput(t *testing.T) {
	t.Parallel()
	if uri, ok := compressQualityImageBytes([]byte("not-an-image"), "image/png", 768, 82); ok || uri != "" {
		t.Fatalf("expected invalid bytes to fail cleanly, got ok=%v", ok)
	}
	tinyPNG, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if _, ok := compressQualityImageBytes(tinyPNG, "image/png", 768, 82); ok {
		t.Fatal("expected tiny 1x1 PNG not to be replaced by larger JPEG")
	}
	const invalidURI = "data:image/png;base64,not-valid"
	if got := compressQualityImageDataURI(invalidURI, 768, 82); got != invalidURI {
		t.Fatalf("expected original URI fallback, got %q", got)
	}
}

func BenchmarkResizeBilinearNRGBA(b *testing.B) {
	const srcW, srcH = 2048, 2048
	src := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
	for y := range srcH {
		row := src.Pix[y*src.Stride : y*src.Stride+srcW*4]
		for x := range srcW {
			i := x * 4
			row[i] = uint8(x & 0xff)
			row[i+1] = uint8(y & 0xff)
			row[i+2] = uint8((x + y) & 0xff)
			row[i+3] = 255
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	var dst *image.NRGBA
	for b.Loop() {
		dst = resizeBilinearNRGBA(src, 1024, 1024)
	}
	if dst == nil || dst.Bounds().Dx() != 1024 || dst.Bounds().Dy() != 1024 {
		b.Fatalf("unexpected resized bounds: %v", dst)
	}
}
