package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	companionExpressionsPath         = "/api/v1/companion/expressions"
	companionExpressionsGeneratePath = "/api/v1/companion/expressions/generate"
	companionExpressionsUploadPath   = "/api/v1/companion/expressions/upload"
	companionExpressionsFilePrefix   = "/api/v1/companion/expressions/file/"
	expressionIconSize               = 512
	maxExpressionUploadBytes         = 12 << 20
)

type expressionSpec struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
}

var canonicalExpressionSpecs = []expressionSpec{
	{
		ID:     "neutral",
		Label:  "平静",
		Prompt: "front-facing bust shot from the chest up, head centered horizontally, looking straight at the viewer with a calm neutral expression and a soft closed-mouth smile, plain clean single-color studio background, no text, no watermark, no border",
	},
	{
		ID:     "happy",
		Label:  "开心",
		Prompt: "a happy, bright smile with the mouth slightly open and eyes gently curved, cheeks softly blushed",
	},
	{
		ID:     "laugh",
		Label:  "大笑",
		Prompt: "laughing happily, eyes closed in upward crescent arcs, mouth open in a cheerful laugh, warm blushed cheeks",
	},
	{
		ID:     "shy",
		Label:  "害羞",
		Prompt: "shy and embarrassed, cheeks noticeably blushed, eyes glancing slightly aside, small bashful closed-mouth smile",
	},
	{
		ID:     "surprised",
		Label:  "惊讶",
		Prompt: "surprised, eyes wide open, eyebrows raised high, mouth forming a small round 'o' shape",
	},
	{
		ID:     "sad",
		Label:  "难过",
		Prompt: "sad, eyebrows drawn up in the center, eyes slightly lowered and glistening without falling tears, small downturned mouth",
	},
	{
		ID:     "angry",
		Label:  "气鼓鼓",
		Prompt: "pouting and playfully annoyed in a cute way, eyebrows angled down toward the center, cheeks slightly puffed, small frown",
	},
	{
		ID:     "thinking",
		Label:  "思考",
		Prompt: "thinking thoughtfully, eyes looking slightly upward and aside, one eyebrow gently raised, small neutral mouth",
	},
	{
		ID:     "troubled",
		Label:  "困扰",
		Prompt: "troubled and worried, eyebrows raised and drawn together, slight uneasy smile, eyes softly lowered",
	},
	{
		ID:     "sleepy",
		Label:  "犯困",
		Prompt: "sleepy, eyelids half closed and drooping, relaxed eyebrows, mouth slightly open in a small soft yawn",
	},
}

func lookupExpressionSpec(emotion string) (expressionSpec, bool) {
	key := strings.ToLower(strings.TrimSpace(emotion))
	for _, spec := range canonicalExpressionSpecs {
		if spec.ID == key {
			return spec, true
		}
	}
	return expressionSpec{}, false
}

type expressionCropBox struct {
	X    int `json:"x"`
	Y    int `json:"y"`
	Size int `json:"size"`
}

func (a *AgentRuntime) personaExpressionsDir(personaID string) string {
	return filepath.Join(a.resolveAvatarRootDir(), personaID, "expressions")
}

func (a *AgentRuntime) listPersonaExpressionURLs(personaID string) map[string]string {
	out := map[string]string{}
	dir := a.personaExpressionsDir(personaID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".png" && ext != ".webp" && ext != ".jpg" && ext != ".jpeg" {
			continue
		}
		stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		if _, ok := lookupExpressionSpec(stem); !ok {
			continue
		}
		ver := ""
		if info, err := entry.Info(); err == nil {
			ver = fmt.Sprintf("?v=%d", info.ModTime().Unix())
		}
		out[stem] = companionExpressionsFilePrefix + personaID + "/" + name + ver
	}
	return out
}

func detectExpressionImageExt(raw []byte) (string, bool) {
	if len(raw) >= 8 && bytes.Equal(raw[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		return ".png", true
	}
	if len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff {
		return ".jpg", true
	}
	if len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		return ".webp", true
	}
	return "", false
}

// cropAndResizeSquarePNG crops an image to (x,y,size) and scales it to 512x512 PNG using pure Go bilinear sampling.
func cropAndResizeSquarePNG(raw []byte, box *expressionCropBox) ([]byte, int, int, error) {
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, 0, 0, err
	}
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return nil, 0, 0, fmt.Errorf("empty image dimensions")
	}
	cx, cy, csize := 0, 0, min(sw, sh)
	if box != nil && box.Size > 0 {
		cx = box.X
		cy = box.Y
		csize = box.Size
	} else {
		cx = (sw - csize) / 2
		cy = (sh - csize) / 2
	}
	if cx < 0 {
		cx = 0
	}
	if cy < 0 {
		cy = 0
	}
	if csize > sw-cx {
		csize = max(1, sw-cx)
	}
	if csize > sh-cy {
		csize = max(1, sh-cy)
	}

	dst := image.NewNRGBA(image.Rect(0, 0, expressionIconSize, expressionIconSize))
	scale := float64(csize) / float64(expressionIconSize)
	for dy := 0; dy < expressionIconSize; dy++ {
		sy := float64(b.Min.Y+cy) + (float64(dy)+0.5)*scale - 0.5
		y0 := int(sy)
		if y0 < b.Min.Y {
			y0 = b.Min.Y
		}
		if y0 >= b.Max.Y {
			y0 = b.Max.Y - 1
		}
		y1 := y0 + 1
		if y1 >= b.Max.Y {
			y1 = b.Max.Y - 1
		}
		fy := sy - float64(y0)
		if fy < 0 {
			fy = 0
		}
		for dx := 0; dx < expressionIconSize; dx++ {
			sx := float64(b.Min.X+cx) + (float64(dx)+0.5)*scale - 0.5
			x0 := int(sx)
			if x0 < b.Min.X {
				x0 = b.Min.X
			}
			if x0 >= b.Max.X {
				x0 = b.Max.X - 1
			}
			x1 := x0 + 1
			if x1 >= b.Max.X {
				x1 = b.Max.X - 1
			}
			fx := sx - float64(x0)
			if fx < 0 {
				fx = 0
			}
			c00 := color.NRGBAModel.Convert(src.At(x0, y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(x1, y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(x0, y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(x1, y1)).(color.NRGBA)
			lerp := func(v00, v10, v01, v11 uint8) uint8 {
				top := float64(v00)*(1-fx) + float64(v10)*fx
				bot := float64(v01)*(1-fx) + float64(v11)*fx
				v := top*(1-fy) + bot*fy
				if v < 0 {
					return 0
				}
				if v > 255 {
					return 255
				}
				return uint8(v + 0.5)
			}
			dst.SetNRGBA(dx, dy, color.NRGBA{
				R: lerp(c00.R, c10.R, c01.R, c11.R),
				G: lerp(c00.G, c10.G, c01.G, c11.G),
				B: lerp(c00.B, c10.B, c01.B, c11.B),
				A: lerp(c00.A, c10.A, c01.A, c11.A),
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), expressionIconSize, expressionIconSize, nil
}

func (a *AgentRuntime) savePersonaExpressionBytes(personaID, emotion string, raw []byte, ext string) (string, error) {
	dir := a.personaExpressionsDir(personaID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	// Remove any older extension variant for this emotion so listing stays unambiguous.
	for _, oldExt := range []string{".png", ".webp", ".jpg", ".jpeg"} {
		if oldExt != ext {
			_ = os.Remove(filepath.Join(dir, emotion+oldExt))
		}
	}
	target := filepath.Join(dir, emotion+ext)
	tmp := filepath.Join(dir, fmt.Sprintf(".%s.%d.tmp", emotion, time.Now().UnixNano()))
	if err := os.WriteFile(tmp, raw, 0o640); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return companionExpressionsFilePrefix + personaID + "/" + emotion + ext + fmt.Sprintf("?v=%d", time.Now().Unix()), nil
}

func buildExpressionGenerationPrompt(spec expressionSpec, personaName, visualDesc string, hasLockedBase bool) string {
	desc := strings.TrimSpace(visualDesc)
	if spec.ID == "neutral" || !hasLockedBase {
		parts := []string{"Use the reference image as the character identity anchor."}
		if personaName != "" {
			parts = append(parts, "Character name: "+personaName+".")
		}
		if desc != "" {
			parts = append(parts, "Visual features: "+desc+".")
		}
		parts = append(parts, "New image: "+spec.Prompt+".")
		return strings.Join(parts, " ")
	}
	keepDesc := ""
	if desc != "" {
		keepDesc = " (" + desc + ")"
	}
	return fmt.Sprintf(
		"Edit the attached neutral base portrait. Change ONLY the facial expression to: %s. Keep everything else strictly identical: the same character%s, exact same camera framing and distance, exact same head position and size in frame, same hair, hair accessories, outfit, plain studio background, and art style. Do not add any text, symbols, sweat drops, borders, or extra props.",
		spec.Prompt, keepDesc,
	)
}

func (a *AgentRuntime) handleCompanionExpressions(w http.ResponseWriter, r *http.Request, path string) error {
	if strings.HasPrefix(path, companionExpressionsFilePrefix) {
		return a.handleCompanionExpressionFileServe(w, r, path)
	}
	w.Header().Set("Cache-Control", "no-store")
	switch path {
	case companionExpressionsPath:
		pid, ok := sanitizeAvatarPersonaID(r.URL.Query().Get("personaId"))
		if !ok {
			return coreInvalid("invalid personaId")
		}
		if r.Method == http.MethodGet {
			items := a.listPersonaExpressionURLs(pid)
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"personaId": pid,
				"emotions":  canonicalExpressionSpecs,
				"items":     items,
				"count":     len(items),
				"total":     len(canonicalExpressionSpecs),
			})
			return nil
		}
		if r.Method == http.MethodDelete {
			emotion := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("emotion")))
			dir := a.personaExpressionsDir(pid)
			if emotion != "" {
				if _, ok := lookupExpressionSpec(emotion); !ok {
					return coreInvalid("unknown emotion: " + emotion)
				}
				for _, ext := range []string{".png", ".webp", ".jpg", ".jpeg"} {
					_ = os.Remove(filepath.Join(dir, emotion+ext))
				}
			} else {
				_ = os.RemoveAll(dir)
			}
			items := a.listPersonaExpressionURLs(pid)
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"personaId": pid,
				"items":     items,
				"count":     len(items),
				"total":     len(canonicalExpressionSpecs),
			})
			return nil
		}
		return mgmtMethodNotAllowed()

	case companionExpressionsUploadPath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var input struct {
			PersonaID string             `json:"personaId"`
			Emotion   string             `json:"emotion"`
			DataURI   string             `json:"dataUri"`
			Box       *expressionCropBox `json:"box"`
		}
		if err := decodeJSONBody(r, &input); err != nil {
			return coreInvalid("invalid expression upload JSON")
		}
		pid, ok := sanitizeAvatarPersonaID(input.PersonaID)
		if !ok {
			return coreInvalid("invalid personaId")
		}
		spec, ok := lookupExpressionSpec(input.Emotion)
		if !ok {
			return coreInvalid("invalid emotion: " + input.Emotion)
		}
		rawB64 := strings.TrimSpace(input.DataURI)
		if idx := strings.Index(rawB64, ","); idx >= 0 && strings.HasPrefix(strings.ToLower(rawB64[:idx]), "data:") {
			rawB64 = rawB64[idx+1:]
		}
		if rawB64 == "" {
			return coreInvalid("image dataUri is required")
		}
		decoded, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			return coreInvalid("invalid base64 image payload")
		}
		if len(decoded) > maxExpressionUploadBytes {
			return coreInvalid("expression image exceeds 12MB limit")
		}
		ext, validImg := detectExpressionImageExt(decoded)
		if !validImg {
			return coreInvalid("仅支持 PNG、JPEG 或 WebP 格式图片")
		}
		finalBytes := decoded
		finalExt := ext
		width, height := expressionIconSize, expressionIconSize
		if ext == ".png" || ext == ".jpg" {
			if cropped, cw, ch, cErr := cropAndResizeSquarePNG(decoded, input.Box); cErr == nil {
				finalBytes = cropped
				finalExt = ".png"
				width, height = cw, ch
			}
		}
		servedURL, err := a.savePersonaExpressionBytes(pid, spec.ID, finalBytes, finalExt)
		if err != nil {
			return err
		}
		items := a.listPersonaExpressionURLs(pid)
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"personaId": pid,
			"emotion":   spec.ID,
			"url":       servedURL,
			"width":     width,
			"height":    height,
			"items":     items,
			"count":     len(items),
			"total":     len(canonicalExpressionSpecs),
		})
		return nil

	case companionExpressionsGeneratePath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var input struct {
			PersonaID         string             `json:"personaId"`
			Emotion           string             `json:"emotion"`
			VisualDescription string             `json:"visualDescription"`
			BaseDataURI       string             `json:"baseDataUri"`
			Box               *expressionCropBox `json:"box"`
		}
		if err := decodeJSONBody(r, &input); err != nil {
			return coreInvalid("invalid expression generate JSON")
		}
		pid, ok := sanitizeAvatarPersonaID(input.PersonaID)
		if !ok {
			return coreInvalid("invalid personaId")
		}
		spec, ok := lookupExpressionSpec(input.Emotion)
		if !ok {
			return coreInvalid("invalid emotion: " + input.Emotion)
		}
		personaName := pid
		visualDesc := strings.TrimSpace(input.VisualDescription)
		if a.configStore != nil {
			var dbName, dbVisual string
			if err := a.configStore.readOrPrimaryDB().QueryRowContext(r.Context(),
				`SELECT name, visual_description FROM personas WHERE id=? LIMIT 1`, pid).Scan(&dbName, &dbVisual); err == nil {
				if strings.TrimSpace(dbName) != "" {
					personaName = strings.TrimSpace(dbName)
				}
				if visualDesc == "" {
					visualDesc = strings.TrimSpace(dbVisual)
				}
			}
		}

		// Lock neutral base expression as the reference for the other 9 emotions for 100% consistency.
		reference := strings.TrimSpace(input.BaseDataURI)
		hasLockedBase := false
		if spec.ID != "neutral" && reference == "" {
			for _, ext := range []string{".png", ".webp", ".jpg"} {
				basePath := filepath.Join(a.personaExpressionsDir(pid), "neutral"+ext)
				if raw, rErr := os.ReadFile(basePath); rErr == nil && len(raw) > 0 {
					mimeType := "image/png"
					switch ext {
					case ".webp":
						mimeType = "image/webp"
					case ".jpg":
						mimeType = "image/jpeg"
					}
					reference = "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(raw)
					hasLockedBase = true
					break
				}
			}
		} else if reference != "" {
			hasLockedBase = true
		}
		if reference == "" {
			if snap, err := a.resolveVisualAppearance(r.Context(), runRecord{PersonaID: pid}, visualDesc, "image"); err == nil && snap.Reference != "" {
				reference = snap.Reference
			}
		}
		prompt := buildExpressionGenerationPrompt(spec, personaName, visualDesc, hasLockedBase)
		result, err := a.generateImageOnce(r.Context(), prompt, true, reference)
		if err != nil {
			return err
		}
		if len(result.Attachments) == 0 {
			return coreInvalid("表情生成未返回有效图片")
		}
		att := result.Attachments[0]
		rawImg, err := os.ReadFile(att.LocalPath)
		if err != nil {
			return err
		}
		ext, validImg := detectExpressionImageExt(rawImg)
		if !validImg {
			return coreInvalid("生成的图片格式无效")
		}
		finalBytes := rawImg
		finalExt := ext
		if ext == ".png" || ext == ".jpg" {
			if cropped, _, _, cErr := cropAndResizeSquarePNG(rawImg, input.Box); cErr == nil {
				finalBytes = cropped
				finalExt = ".png"
			}
		}
		servedURL, err := a.savePersonaExpressionBytes(pid, spec.ID, finalBytes, finalExt)
		if err != nil {
			return err
		}
		items := a.listPersonaExpressionURLs(pid)
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"personaId": pid,
			"emotion":   spec.ID,
			"url":       servedURL,
			"prompt":    prompt,
			"items":     items,
			"count":     len(items),
			"total":     len(canonicalExpressionSpecs),
		})
		return nil
	default:
		return mgmtNotFound("route")
	}
}

func (a *AgentRuntime) handleCompanionExpressionFileServe(w http.ResponseWriter, r *http.Request, path string) error {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return mgmtMethodNotAllowed()
	}
	rest := strings.TrimPrefix(path, companionExpressionsFilePrefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		return mgmtNotFound("expression file")
	}
	pid, ok := sanitizeAvatarPersonaID(parts[0])
	if !ok {
		return mgmtNotFound("expression file")
	}
	filename := strings.TrimSpace(parts[1])
	if filename == "" || strings.Contains(filename, "..") || strings.ContainsAny(filename, `/\`) {
		return mgmtNotFound("expression file")
	}
	ext := strings.ToLower(filepath.Ext(filename))
	mimeType := ""
	switch ext {
	case ".png":
		mimeType = "image/png"
	case ".webp":
		mimeType = "image/webp"
	case ".jpg", ".jpeg":
		mimeType = "image/jpeg"
	default:
		return mgmtNotFound("expression file")
	}
	dir := a.personaExpressionsDir(pid)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return mgmtNotFound("expression file")
	}
	defer root.Close()
	f, err := root.Open(filename)
	if err != nil {
		return mgmtNotFound("expression file")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxExpressionUploadBytes))
	if err != nil {
		return mgmtNotFound("expression file")
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(raw)
	}
	return nil
}
