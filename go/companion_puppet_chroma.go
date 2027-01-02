// Nisoo Core — Pure-Go Chroma-Key Alpha Extraction, Auto Anchor Calibration,
// and Gemini Native Pixel-Locked 2.5D Puppet Decomposition.

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"strings"
)

// extractChromaKeyTransparentPNG converts a solid chroma-key green (#00FF00) or uniform flat
// background image into an anti-aliased RGBA PNG with green-spill suppression.
// If the input already has real transparency (transparent corner pixels), it preserves alpha as-is.
func extractChromaKeyTransparentPNG(raw []byte) ([]byte, image.Rectangle, int, int, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, image.Rectangle{}, 0, 0, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, image.Rectangle{}, 0, 0, errors.New("empty decoded image")
	}

	rgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	transparentCount := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			rgba.SetNRGBA(x, y, c)
			if c.A < 20 {
				transparentCount++
			}
		}
	}

	// Preserve images that already contain real alpha transparency.
	cornerTransparent := 0
	for _, pt := range [][2]int{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
		if rgba.NRGBAAt(pt[0], pt[1]).A < 20 {
			cornerTransparent++
		}
	}
	if cornerTransparent >= 3 && float64(transparentCount)/float64(w*h) >= 0.05 {
		bounds := computeOpaqueBounds(rgba, 24)
		var out bytes.Buffer
		if err := png.Encode(&out, rgba); err != nil {
			return nil, image.Rectangle{}, w, h, err
		}
		return out.Bytes(), bounds, w, h, nil
	}

	// Sample 4 corner 6x6 patches to detect solid chroma-key green or uniform flat backdrop.
	patch := min(6, min(w, h))
	sampleCorner := func(x0, y0 int) (float64, float64, float64) {
		var sr, sg, sb float64
		n := 0.0
		for dy := 0; dy < patch; dy++ {
			for dx := 0; dx < patch; dx++ {
				c := rgba.NRGBAAt(x0+dx, y0+dy)
				sr += float64(c.R)
				sg += float64(c.G)
				sb += float64(c.B)
				n++
			}
		}
		return sr / n, sg / n, sb / n
	}
	corners := [][3]float64{}
	for _, pt := range [][2]int{{0, 0}, {w - patch, 0}, {0, h - patch}, {w - patch, h - patch}} {
		r, g, bl := sampleCorner(pt[0], pt[1])
		corners = append(corners, [3]float64{r, g, bl})
	}
	var bgR, bgG, bgB float64
	for _, c := range corners {
		bgR += c[0] / 4
		bgG += c[1] / 4
		bgB += c[2] / 4
	}
	maxCornerDelta := 0.0
	for _, c := range corners {
		d := math.Abs(c[0]-bgR) + math.Abs(c[1]-bgG) + math.Abs(c[2]-bgB)
		if d > maxCornerDelta {
			maxCornerDelta = d
		}
	}

	isChromaGreen := bgG >= 140 && (bgG-math.Max(bgR, bgB)) >= 45 && maxCornerDelta <= 90
	isUniformFlat := maxCornerDelta <= 48

	if isChromaGreen {
		// Step 1: Flood-fill connected background + strong interior chroma green holes.
		isBg := make([]bool, w*h)
		queue := make([]int, 0, (w+h)*2)
		isStrongGreen := func(c color.NRGBA) bool {
			mx := max(c.R, c.B)
			spill := int(c.G) - int(mx)
			return int(c.G) >= 135 && spill >= 46
		}
		enqueue := func(x, y int) {
			idx := y*w + x
			if isBg[idx] {
				return
			}
			c := rgba.NRGBAAt(x, y)
			mx := max(c.R, c.B)
			spill := int(c.G) - int(mx)
			if int(c.G) >= 115 && spill >= 30 {
				isBg[idx] = true
				queue = append(queue, idx)
			}
		}
		for x := 0; x < w; x++ {
			enqueue(x, 0)
			enqueue(x, h-1)
		}
		for y := 0; y < h; y++ {
			enqueue(0, y)
			enqueue(w-1, y)
		}
		for head := 0; head < len(queue); head++ {
			idx := queue[head]
			x, y := idx%w, idx/w
			if x > 0 {
				enqueue(x-1, y)
			}
			if x+1 < w {
				enqueue(x+1, y)
			}
			if y > 0 {
				enqueue(x, y-1)
			}
			if y+1 < h {
				enqueue(x, y+1)
			}
		}
		// Interior green openings (e.g. between hair curls or neck gaps).
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if !isBg[idx] && isStrongGreen(rgba.NRGBAAt(x, y)) {
					isBg[idx] = true
				}
			}
		}

		// Step 2: Apply smooth anti-aliased alpha & green-spill suppression on fringe pixels.
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				c := rgba.NRGBAAt(x, y)
				if isBg[idx] {
					rgba.SetNRGBA(x, y, color.NRGBA{R: c.R, G: min(c.G, max(c.R, c.B)), B: c.B, A: 0})
					continue
				}
				mx := max(c.R, c.B)
				spill := int(c.G) - int(mx)
				if spill <= 14 {
					continue
				}
				nearBg := false
				for dy := -2; dy <= 2 && !nearBg; dy++ {
					ny := y + dy
					if ny < 0 || ny >= h {
						continue
					}
					for dx := -2; dx <= 2; dx++ {
						nx := x + dx
						if nx >= 0 && nx < w && isBg[ny*w+nx] {
							nearBg = true
							break
						}
					}
				}
				if nearBg {
					newR, newG, newB := c.R, uint8(min(int(c.G), int(mx)+4)), c.B
					newA := c.A
					if spill >= 26 {
						frac := float64(54-spill) / 28.0
						if frac < 0 {
							frac = 0
						} else if frac > 1 {
							frac = 1
						}
						newA = uint8(math.Round(float64(c.A) * frac))
					}
					if newA > 0 && newA < 220 {
						// Edge color decontamination: inherit RGB from opaque interior neighbors to remove pale fringe.
						var sr, sg, sb, scnt int
						for dy := -1; dy <= 1; dy++ {
							ny := y + dy
							if ny < 0 || ny >= h {
								continue
							}
							for dx := -1; dx <= 1; dx++ {
								nx := x + dx
								if nx >= 0 && nx < w && !isBg[ny*w+nx] {
									nc := rgba.NRGBAAt(nx, ny)
									nmx := max(nc.R, nc.B)
									if nc.A >= 220 && int(nc.G)-int(nmx) <= 14 {
										sr += int(nc.R)
										sg += int(nc.G)
										sb += int(nc.B)
										scnt++
									}
								}
							}
						}
						if scnt > 0 {
							newR = uint8(sr / scnt)
							newG = uint8(sg / scnt)
							newB = uint8(sb / scnt)
						}
					}
					rgba.SetNRGBA(x, y, color.NRGBA{R: newR, G: newG, B: newB, A: newA})
				}
			}
		}
	} else if isUniformFlat {
		// Edge-connected flood fill against uniform flat corner color.
		isBg := make([]bool, w*h)
		queue := make([]int, 0, (w+h)*2)
		enqueue := func(x, y int) {
			idx := y*w + x
			if isBg[idx] {
				return
			}
			c := rgba.NRGBAAt(x, y)
			dist := math.Abs(float64(c.R)-bgR) + math.Abs(float64(c.G)-bgG) + math.Abs(float64(c.B)-bgB)
			if dist <= 34 {
				isBg[idx] = true
				queue = append(queue, idx)
			}
		}
		for x := 0; x < w; x++ {
			enqueue(x, 0)
			enqueue(x, h-1)
		}
		for y := 0; y < h; y++ {
			enqueue(0, y)
			enqueue(w-1, y)
		}
		for head := 0; head < len(queue); head++ {
			idx := queue[head]
			x, y := idx%w, idx/w
			if x > 0 {
				enqueue(x-1, y)
			}
			if x+1 < w {
				enqueue(x+1, y)
			}
			if y > 0 {
				enqueue(x, y-1)
			}
			if y+1 < h {
				enqueue(x, y+1)
			}
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if isBg[y*w+x] {
					c := rgba.NRGBAAt(x, y)
					rgba.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: 0})
				}
			}
		}
	}

	bounds := computeOpaqueBounds(rgba, 24)
	var out bytes.Buffer
	if err := png.Encode(&out, rgba); err != nil {
		return nil, image.Rectangle{}, w, h, err
	}
	return out.Bytes(), bounds, w, h, nil
}

func computeOpaqueBounds(img *image.NRGBA, minAlpha uint8) image.Rectangle {
	b := img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X, b.Min.Y
	found := false
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.NRGBAAt(x, y).A >= minAlpha {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y+1 > maxY {
					maxY = y + 1
				}
				found = true
			}
		}
	}
	if !found {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX, maxY)
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func clamp01Range(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// calibratePuppetManifestFromLayerBounds updates pivots, eye centers, and mouth anchors in a
// suggested puppet manifest using actual normalized alpha bounding boxes from extracted layers.
func calibratePuppetManifestFromLayerBounds(manifest map[string]any, w, h int, bounds map[string]image.Rectangle) {
	if manifest == nil || w <= 0 || h <= 0 || len(bounds) == 0 {
		return
	}
	manifest["width"] = w
	manifest["height"] = h
	fw, fh := float64(w), float64(h)

	pivots, _ := manifest["pivots"].(map[string]any)
	if pivots == nil {
		pivots = map[string]any{}
		manifest["pivots"] = pivots
	}
	headCX := 0.5
	if fb, ok := bounds["face_base"]; ok && !fb.Empty() {
		headCX = clamp01Range((float64(fb.Min.X+fb.Max.X)*0.5)/fw, 0.25, 0.75)
		headCY := clamp01Range((float64(fb.Min.Y+fb.Max.Y)*0.5)/fh, 0.12, 0.65)
		radius := clamp01Range((float64(fb.Dx())*0.5)/fw, 0.10, 0.28)
		pivots["head"] = []float64{round4(headCX), round4(headCY)}
		pivots["faceRadius"] = round4(radius)
	}
	if bd, ok := bounds["body"]; ok && !bd.Empty() {
		bodyCX := clamp01Range((float64(bd.Min.X+bd.Max.X)*0.5)/fw, 0.25, 0.75)
		neckY := clamp01Range((float64(bd.Min.Y)+float64(bd.Dy())*0.06)/fh, 0.25, 0.75)
		waistY := clamp01Range((float64(bd.Max.Y)-float64(bd.Dy())*0.14)/fh, 0.55, 0.96)
		pivots["neck"] = []float64{round4(bodyCX), round4(neckY)}
		pivots["waist"] = []float64{round4(bodyCX), round4(waistY)}
	}

	var eyeRect image.Rectangle
	for _, k := range []string{"eye_whites", "irises", "lashes"} {
		if r, ok := bounds[k]; ok && !r.Empty() {
			eyeRect = r
			break
		}
	}
	if !eyeRect.Empty() {
		eyeY := clamp01Range((float64(eyeRect.Min.Y+eyeRect.Max.Y)*0.5)/fh, 0.12, 0.65)
		span := float64(eyeRect.Dx()) / fw
		leftX := clamp01Range((float64(eyeRect.Min.X)/fw)+span*0.18, 0.20, headCX-0.03)
		rightX := clamp01Range((float64(eyeRect.Max.X)/fw)-span*0.18, headCX+0.03, 0.80)
		eyeSize := clamp01Range((float64(eyeRect.Dy())/fh)*0.85, 0.035, 0.095)
		manifest["eyes"] = map[string]any{
			"l":    []float64{round4(leftX), round4(eyeY)},
			"r":    []float64{round4(rightX), round4(eyeY)},
			"size": round4(eyeSize),
		}
	}

	var mouthRect image.Rectangle
	for _, k := range []string{"mouth_X", "mouth_A", "mouth_O"} {
		if r, ok := bounds[k]; ok && !r.Empty() {
			mouthRect = r
			break
		}
	}
	if !mouthRect.Empty() {
		mx := clamp01Range((float64(mouthRect.Min.X+mouthRect.Max.X)*0.5)/fw, 0.25, 0.75)
		my := clamp01Range((float64(mouthRect.Min.Y+mouthRect.Max.Y)*0.5)/fh, 0.20, 0.75)
		mw := clamp01Range(float64(mouthRect.Dx())/fw, 0.04, 0.18)
		manifest["mouth"] = map[string]any{
			"x": round4(mx),
			"y": round4(my),
			"w": round4(mw),
		}
	}
}

type geminiPuppetImageTarget struct {
	APIBase string
	APIKey  string
	Model   string
}

func (a *AgentRuntime) resolveGeminiPuppetImageTarget() (geminiPuppetImageTarget, bool) {
	if a == nil || a.configStore == nil {
		return geminiPuppetImageTarget{}, false
	}
	conns, err := a.configStore.listProviderConnections()
	if err != nil {
		return geminiPuppetImageTarget{}, false
	}
	for _, conn := range conns {
		if !conn.Enabled {
			continue
		}
		lowerProv := strings.ToLower(strings.TrimSpace(conn.Provider))
		lowerBase := strings.ToLower(strings.TrimSpace(conn.APIBase))
		if !strings.Contains(lowerProv, "gemini") && !strings.Contains(lowerBase, "generativelanguage.googleapis.com") {
			continue
		}
		key := strings.TrimSpace(a.resolveCredential(conn.CredentialRef, ""))
		if key == "" {
			continue
		}
		base := strings.TrimRight(strings.TrimSpace(conn.APIBase), "/")
		if base == "" {
			base = "https://generativelanguage.googleapis.com/v1beta"
		}
		if !strings.HasSuffix(base, "/v1beta") && !strings.HasSuffix(base, "/v1") && strings.Contains(lowerBase, "generativelanguage.googleapis.com") {
			base += "/v1beta"
		}
		return geminiPuppetImageTarget{
			APIBase: base,
			APIKey:  key,
			Model:   "gemini-2.5-flash-image",
		}, true
	}
	return geminiPuppetImageTarget{}, false
}

// callGeminiNativeImageEdit invokes Google Gemini native generateContent with IMAGE output
// modality (Nano Banana / gemini-2.5-flash-image) to perform pixel-locked layer extraction.
func (a *AgentRuntime) callGeminiNativeImageEdit(
	ctx context.Context,
	target geminiPuppetImageTarget,
	prompt string,
	refMime string,
	refBytes []byte,
) ([]byte, string, error) {
	endpoint := fmt.Sprintf("%s/models/%s:generateContent", strings.TrimRight(target.APIBase, "/"), target.Model)
	payload := map[string]any{
		"contents": []map[string]any{
			{
				"role": "user",
				"parts": []map[string]any{
					{
						"inlineData": map[string]string{
							"mimeType": refMime,
							"data":     base64.StdEncoding.EncodeToString(refBytes),
						},
					},
					{"text": prompt},
				},
			},
		},
		"generationConfig": map[string]any{
			"responseModalities": []string{"IMAGE", "TEXT"},
		},
	}
	rawReq, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", target.APIKey)

	client := a.httpClient()
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 24<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("gemini image edit HTTP %d: %s", resp.StatusCode, truncateRunes(string(bodyBytes), 240))
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData *struct {
						MimeType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
					InlineDataSnake *struct {
						MimeType string `json:"mime_type"`
						Data     string `json:"data"`
					} `json:"inline_data"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return nil, "", err
	}
	for _, cand := range parsed.Candidates {
		for _, part := range cand.Content.Parts {
			if part.InlineData != nil && strings.TrimSpace(part.InlineData.Data) != "" {
				decoded, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(part.InlineData.Data))
				if dErr == nil && len(decoded) > 0 {
					return decoded, firstNonEmpty(part.InlineData.MimeType, "image/png"), nil
				}
			}
			if part.InlineDataSnake != nil && strings.TrimSpace(part.InlineDataSnake.Data) != "" {
				decoded, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(part.InlineDataSnake.Data))
				if dErr == nil && len(decoded) > 0 {
					return decoded, firstNonEmpty(part.InlineDataSnake.MimeType, "image/png"), nil
				}
			}
		}
	}
	return nil, "", errors.New("gemini response contained no inline image payload")
}
