package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

func TestExtractChromaKeyTransparentPNGAndAutoAnchorCalibration(t *testing.T) {
	// Synthesize a 100x120 chroma-key green (#00FF00) image with a purple circle in the middle
	// and a green-tinted anti-aliased fringe ring.
	w, h := 100, 120
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := float64(x-50), float64(y-40)
			dist := math.Hypot(dx, dy)
			switch {
			case dist <= 18:
				src.SetNRGBA(x, y, color.NRGBA{R: 120, G: 85, B: 195, A: 255})
			case dist <= 20:
				// Anti-aliased green spill edge
				src.SetNRGBA(x, y, color.NRGBA{R: 70, G: 160, B: 110, A: 255})
			default:
				src.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatalf("encode src: %v", err)
	}

	outPNG, bounds, outW, outH, err := extractChromaKeyTransparentPNG(buf.Bytes())
	if err != nil {
		t.Fatalf("extractChromaKeyTransparentPNG error: %v", err)
	}
	if outW != w || outH != h {
		t.Fatalf("unexpected dimensions %dx%d", outW, outH)
	}
	decoded, err := png.Decode(bytes.NewReader(outPNG))
	if err != nil {
		t.Fatalf("decode output png: %v", err)
	}
	nrgba := decoded.(*image.NRGBA)
	if a := nrgba.NRGBAAt(2, 2).A; a != 0 {
		t.Fatalf("corner pixel should be transparent, got alpha=%d", a)
	}
	if a := nrgba.NRGBAAt(50, 40).A; a != 255 {
		t.Fatalf("center purple pixel should stay opaque, got alpha=%d", a)
	}
	// Despill check: edge pixel should not have huge green excess.
	edgeC := nrgba.NRGBAAt(50, 59)
	if edgeC.A > 0 && int(edgeC.G)-int(max(edgeC.R, edgeC.B)) > 15 {
		t.Fatalf("expected green spill suppression on edge pixel, got %+v", edgeC)
	}
	if bounds.Empty() || bounds.Min.X < 25 || bounds.Max.X > 75 {
		t.Fatalf("unexpected opaque bounds: %+v", bounds)
	}

	// Verify auto-anchor calibration updates pivots, eyes, and mouth cleanly.
	manifest := buildSuggestedPuppetManifest(puppetRigModeLayered, "master.png", map[string]string{
		"face_base":  "rig/face_base.png",
		"body":       "rig/body.png",
		"eye_whites": "rig/eye_whites.png",
		"mouth_X":    "rig/mouth_X.png",
	})
	calibratePuppetManifestFromLayerBounds(manifest, 720, 1080, map[string]image.Rectangle{
		"face_base":  image.Rect(240, 200, 480, 460),
		"body":       image.Rect(180, 480, 540, 1060),
		"eye_whites": image.Rect(280, 310, 440, 360),
		"mouth_X":    image.Rect(335, 410, 385, 430),
	})
	pivots := manifest["pivots"].(map[string]any)
	head := pivots["head"].([]float64)
	if math.Abs(head[0]-0.5) > 0.01 || math.Abs(head[1]-0.3056) > 0.02 {
		t.Fatalf("unexpected calibrated head pivot: %+v", head)
	}
	mouth := manifest["mouth"].(map[string]any)
	if math.Abs(mouth["x"].(float64)-0.5) > 0.01 {
		t.Fatalf("unexpected calibrated mouth anchor: %+v", mouth)
	}
}
