// Nisoo Core — 2D Puppet Avatar Pack API & AI Part Decomposition
// Original Apache-2.0 implementation inspired by the MIT vibe-puppet 13-part 2D rig architecture.

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	maxPuppetUploadBytes        = 64 << 20
	maxPuppetManifestBytes      = 2 << 20
	maxPuppetDecomposeBodyBytes = 16 << 20
	puppetRigModeLayered        = "layered"
	puppetRigModePortraitMesh   = "portrait-mesh"
)

var validPuppetImageExts = map[string]string{
	".png":  "image/png",
	".webp": "image/webp",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
}

// puppetPartPromptSpec describes one 2D puppet rig layer and its pixel-locked chroma-key AI prompt.
type puppetPartPromptSpec struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Role   string  `json:"role"`
	Z      int     `json:"z"`
	Depth  float64 `json:"depth"`
	Spring float64 `json:"spring,omitempty"`
	ClipTo string  `json:"clipTo,omitempty"`
	Group  string  `json:"group"`
	Prompt string  `json:"prompt"`
}

const puppetMasterPromptTemplate = "Front-facing anime/stylized 2D character bust-to-waist portrait strictly centered on the vertical axis, clear symmetrical eyes looking straight forward, relaxed gentle closed smile, arms slightly away from torso, crisp dark line art, soft flat studio lighting with zero cast shadows, on a 100% flat uniform solid chroma-key green (#00FF00) background with generous headroom above hair/ears (no text, no watermark, no checkerboard, no green clothing)."

var curatedPuppetPartPrompts = []puppetPartPromptSpec{
	{
		ID:     "back_hair",
		Label:  "后发层",
		Role:   "back_hair",
		Z:      10,
		Depth:  -0.35,
		Spring: 0.85,
		Group:  "hair",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: keep ONLY the character's back hair layer behind the head, neck, and shoulders (cleanly inpainting continuous hair behind where the neck and shoulders sat). Remove face, body, outfit, cat ears, and front bangs completely onto a 100% flat uniform solid chroma-key green (#00FF00) background (zero checkerboard, zero shadows, zero camera shift).",
	},
	{
		ID:     "body",
		Label:  "身体与服饰",
		Role:   "body",
		Z:      20,
		Depth:  0.0,
		Spring: 0.08,
		Group:  "body",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: keep ONLY the character's neck, shoulders, torso, arms, and outfit below the chin (smoothly completing the upper neck stump and shoulder collar where hair overlapped). Remove the entire head, face, ears, and all hair onto a 100% flat uniform solid chroma-key green (#00FF00) background (zero checkerboard, zero shadows, zero camera shift).",
	},
	{
		ID:     "face_base",
		Label:  "基础脸型",
		Role:   "face_base",
		Z:      30,
		Depth:  0.35,
		Group:  "head",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: keep ONLY the character's bare head contour and smooth face skin (blush, tiny nose, freckles). Erase ALL eyes, eyebrows, mouth, front bangs, side hair, back hair, ears, neck, and outfit, smoothly inpainting the bare forehead skin onto a 100% flat uniform solid chroma-key green (#00FF00) background (zero checkerboard, zero shadows, zero camera shift).",
	},
	{
		ID:     "eye_whites",
		Label:  "眼白底盘",
		Role:   "eye_white",
		Z:      40,
		Depth:  0.52,
		Group:  "eyes",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: isolate ONLY the left and right eye whites (sclera shapes) in exact pixel alignment onto a 100% flat uniform solid chroma-key green (#00FF00) background; remove irises, lashes, hair, skin, and clothes completely.",
	},
	{
		ID:     "irises",
		Label:  "瞳孔与虹膜",
		Role:   "iris",
		Z:      45,
		Depth:  0.62,
		ClipTo: "eye_whites",
		Group:  "eyes",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: isolate ONLY the detailed colored irises, pupils, and specular highlights in exact pixel alignment onto a 100% flat uniform solid chroma-key green (#00FF00) background; remove sclera, lashes, hair, skin, and clothes completely.",
	},
	{
		ID:     "lashes",
		Label:  "睫毛与眼框",
		Role:   "lash",
		Z:      50,
		Depth:  0.58,
		Group:  "eyes",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: isolate ONLY the upper and lower eyelashes and eyelid crease strokes in exact pixel alignment onto a 100% flat uniform solid chroma-key green (#00FF00) background; leave the center eye opening pure #00FF00 green.",
	},
	{
		ID:     "eyes_closed",
		Label:  "闭眼表情",
		Role:   "eyes_closed",
		Z:      52,
		Depth:  0.58,
		Group:  "eyes",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: keep ONLY gently closed curved sleeping/blinking eyelashes aligned to the exact eye coordinates onto a 100% flat uniform solid chroma-key green (#00FF00) background; remove everything else.",
	},
	{
		ID:     "eyes_happy",
		Label:  "笑眼表情",
		Role:   "eyes_happy",
		Z:      53,
		Depth:  0.58,
		Group:  "eyes",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: keep ONLY cheerful upward-curving crescent smiling eyes (^ ^) aligned to the exact eye coordinates onto a 100% flat uniform solid chroma-key green (#00FF00) background; remove everything else.",
	},
	{
		ID:     "brows",
		Label:  "眉毛层",
		Role:   "brow",
		Z:      56,
		Depth:  0.62,
		Group:  "eyes",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: isolate ONLY both eyebrows in exact pixel alignment onto a 100% flat uniform solid chroma-key green (#00FF00) background; remove everything else.",
	},
	{
		ID:     "mouth_X",
		Label:  "闭口 / 静默 (X)",
		Role:   "mouth",
		Z:      60,
		Depth:  0.64,
		Group:  "mouth",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: isolate ONLY the character's relaxed closed neutral mouth line in exact pixel alignment onto a 100% flat uniform solid chroma-key green (#00FF00) background; remove everything else.",
	},
	{
		ID:     "mouth_A",
		Label:  "开口发声 (A)",
		Role:   "mouth",
		Z:      61,
		Depth:  0.64,
		Group:  "mouth",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: isolate ONLY a natural medium-wide open talking mouth ('A' viseme with subtle interior shading) aligned to the exact mouth position onto a 100% flat uniform solid chroma-key green (#00FF00) background; remove everything else.",
	},
	{
		ID:     "mouth_O",
		Label:  "圆唇发声 (O)",
		Role:   "mouth",
		Z:      62,
		Depth:  0.64,
		Group:  "mouth",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: isolate ONLY a cute rounded open talking mouth ('O' viseme) aligned to the exact mouth position onto a 100% flat uniform solid chroma-key green (#00FF00) background; remove everything else.",
	},
	{
		ID:     "front_hair",
		Label:  "前刘海与侧发",
		Role:   "front_hair",
		Z:      75,
		Depth:  0.90,
		Spring: 0.95,
		Group:  "hair",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: isolate ONLY the character's front bangs, top scalp dome, and face-framing side hair locks in exact pixel alignment onto a 100% flat uniform solid chroma-key green (#00FF00) background; remove face, eyes, ears, hairpins, back hair, and clothes completely.",
	},
	{
		ID:     "accessory",
		Label:  "猫耳与头饰",
		Role:   "accessory",
		Z:      85,
		Depth:  1.0,
		Spring: 0.45,
		Group:  "accessory",
		Prompt: "STRICT 1:1 PIXEL-LOCKED EDIT of the reference portrait: isolate ONLY the character's head accessories (cat ears, hairpins, ribbons, or glasses) in exact pixel alignment onto a 100% flat uniform solid chroma-key green (#00FF00) background; remove all hair, face, and clothes completely.",
	},
}

func puppetPartPromptsCopy() []puppetPartPromptSpec {
	out := make([]puppetPartPromptSpec, len(curatedPuppetPartPrompts))
	copy(out, curatedPuppetPartPrompts)
	return out
}

func buildSuggestedPuppetManifest(rigMode, masterFile string, partFiles map[string]string) map[string]any {
	mode := strings.TrimSpace(rigMode)
	if mode != puppetRigModeLayered {
		mode = puppetRigModePortraitMesh
	}
	parts := make([]map[string]any, 0, len(curatedPuppetPartPrompts))
	for _, spec := range curatedPuppetPartPrompts {
		item := map[string]any{
			"id":      spec.ID,
			"label":   spec.Label,
			"role":    spec.Role,
			"z":       spec.Z,
			"depth":   spec.Depth,
			"spring":  spec.Spring,
			"group":   spec.Group,
			"visible": true,
		}
		if spec.ClipTo != "" {
			item["clipTo"] = spec.ClipTo
		}
		if strings.HasPrefix(spec.ID, "mouth_") {
			item["viseme"] = strings.TrimPrefix(spec.ID, "mouth_")
		}
		if rel, ok := partFiles[spec.ID]; ok && rel != "" {
			item["src"] = rel
		} else if mode == puppetRigModeLayered {
			item["src"] = "rig/" + spec.ID + ".png"
		}
		parts = append(parts, item)
	}
	out := map[string]any{
		"version": 1,
		"name":    "Nisoo 2.5D Puppet",
		"rigMode": mode,
		"width":   720,
		"height":  1080,
		"pivots": map[string]any{
			"head":       []float64{0.5, 0.29},
			"neck":       []float64{0.5, 0.47},
			"waist":      []float64{0.5, 0.80},
			"faceRadius": 0.17,
		},
		"eyes": map[string]any{
			"l":    []float64{0.42, 0.30},
			"r":    []float64{0.58, 0.30},
			"size": 0.055,
		},
		"mouth": map[string]any{
			"x": 0.5,
			"y": 0.39,
			"w": 0.08,
		},
		"physics": map[string]any{
			"hairStiffness": 180,
			"hairDamping":   14,
			"breathAmp":     0.012,
			"breathHz":      0.28,
			"windAmp":       0.18,
		},
		"parts": parts,
	}
	if strings.TrimSpace(masterFile) != "" {
		out["master"] = strings.TrimSpace(masterFile)
	}
	return out
}

// inspectAvatarPuppetInfo reads `<personaDir>/puppet` and summarizes its manifest, master image, and layered parts.
func inspectAvatarPuppetInfo(personaID, personaDir string) *avatarPuppetInfo {
	puppetDir := filepath.Join(personaDir, "puppet")
	st, err := os.Stat(puppetDir)
	if err != nil || !st.IsDir() {
		return nil
	}
	var (
		fileCount     int
		manifestRel   string
		manifestMTime int64
		masterRel     string
		masterMTime   int64
		rigPartCount  int
		manifestDoc   struct {
			RigMode string `json:"rigMode"`
			Mode    string `json:"mode"`
			Master  string `json:"master"`
			Parts   []any  `json:"parts"`
		}
	)

	_ = filepath.WalkDir(puppetDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			return nil
		}
		relOS, relErr := filepath.Rel(puppetDir, p)
		if relErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(relOS)
		if strings.HasPrefix(pathpkg.Base(relSlash), ".") {
			return nil
		}
		fileCount++
		lower := strings.ToLower(relSlash)
		ext := strings.ToLower(pathpkg.Ext(lower))
		if lower == "puppet.json" {
			manifestRel = relSlash
			manifestMTime = info.ModTime().Unix()
			if raw, rErr := os.ReadFile(p); rErr == nil && len(raw) <= maxPuppetManifestBytes {
				_ = json.Unmarshal(raw, &manifestDoc)
			}
			return nil
		}
		if _, isImg := validPuppetImageExts[ext]; !isImg {
			return nil
		}
		if strings.HasPrefix(lower, "rig/") {
			rigPartCount++
			return nil
		}
		if strings.HasPrefix(lower, "master.") && masterRel == "" {
			masterRel = relSlash
			masterMTime = info.ModTime().Unix()
		}
		return nil
	})

	if fileCount == 0 {
		return nil
	}
	// If manifest explicitly names a master file inside puppetDir, honor it when present.
	if cleanedMaster, ok := sanitizeAvatarRelPath(manifestDoc.Master); ok {
		if info, statErr := os.Stat(filepath.Join(puppetDir, filepath.FromSlash(cleanedMaster))); statErr == nil && info.Mode().IsRegular() {
			masterRel = cleanedMaster
			masterMTime = info.ModTime().Unix()
		}
	}

	hasLayered := rigPartCount > 0
	partCount := rigPartCount
	if partCount == 0 && len(manifestDoc.Parts) > 0 {
		partCount = len(manifestDoc.Parts)
	}
	rigMode := strings.TrimSpace(firstNonEmpty(manifestDoc.RigMode, manifestDoc.Mode))
	if rigMode != puppetRigModeLayered && rigMode != puppetRigModePortraitMesh {
		if hasLayered {
			rigMode = puppetRigModeLayered
		} else {
			rigMode = puppetRigModePortraitMesh
		}
	}

	out := &avatarPuppetInfo{
		PartCount:       partCount,
		HasLayeredParts: hasLayered,
		RigMode:         rigMode,
		FileCount:       fileCount,
	}
	if manifestRel != "" {
		out.ManifestURL = encodeAvatarFileURL(pathpkg.Join(personaID, "puppet", manifestRel), manifestMTime)
	}
	if masterRel != "" {
		out.MasterURL = encodeAvatarFileURL(pathpkg.Join(personaID, "puppet", masterRel), masterMTime)
	}
	return out
}

func readAndValidatePuppetImage(src io.Reader, ext string, maxRemaining int64) ([]byte, error) {
	if _, ok := validPuppetImageExts[ext]; !ok {
		return nil, coreInvalid("unsupported puppet image extension: " + ext)
	}
	if maxRemaining <= 0 {
		return nil, coreInvalid("puppet upload exceeds 64MB limit")
	}
	data, err := io.ReadAll(io.LimitReader(src, maxRemaining+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, coreInvalid("empty puppet image file")
	}
	if int64(len(data)) > maxRemaining {
		return nil, coreInvalid("puppet upload exceeds 64MB limit")
	}
	headLen := min(len(data), 512)
	if !validateStateMediaHeader(ext, data[:headLen]) {
		return nil, coreInvalid("puppet image header does not match extension: " + ext)
	}
	return data, nil
}

func validatePuppetManifestJSON(raw []byte) (map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || len(trimmed) > maxPuppetManifestBytes {
		return nil, coreInvalid("puppet manifest must be valid JSON under 2MB")
	}
	var doc map[string]any
	if err := json.Unmarshal(trimmed, &doc); err != nil || doc == nil {
		return nil, coreInvalid("puppet manifest must be a valid JSON object")
	}
	return doc, nil
}

func hasHiddenPathSegment(relSlash string) bool {
	for _, seg := range strings.Split(relSlash, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

// handleCompanionAvatarPuppetUpload handles POST /api/v1/companion/avatar-pack/puppet.
func (a *AgentRuntime) handleCompanionAvatarPuppetUpload(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxPuppetUploadBytes)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		return coreInvalid("failed to parse puppet upload: " + err.Error())
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	pid, ok := sanitizeAvatarPersonaID(r.FormValue("personaId"))
	if !ok {
		return coreInvalid("invalid personaId")
	}

	stagedFiles := map[string][]byte{}
	var totalBytes int64
	var manifestBytes []byte
	var masterRel string
	partFiles := map[string]string{}

	// 1. Optional `manifest` form value (JSON string) or uploaded file part named `manifest`.
	if rawManifestText := strings.TrimSpace(r.FormValue("manifest")); rawManifestText != "" {
		if _, err := validatePuppetManifestJSON([]byte(rawManifestText)); err != nil {
			return err
		}
		manifestBytes = []byte(rawManifestText)
		totalBytes += int64(len(manifestBytes))
	} else if r.MultipartForm != nil && len(r.MultipartForm.File["manifest"]) > 0 {
		fh := r.MultipartForm.File["manifest"][0]
		src, err := fh.Open()
		if err != nil {
			return err
		}
		raw, readErr := io.ReadAll(io.LimitReader(src, maxPuppetManifestBytes+1))
		_ = src.Close()
		if readErr != nil {
			return readErr
		}
		if _, err := validatePuppetManifestJSON(raw); err != nil {
			return err
		}
		manifestBytes = raw
		totalBytes += int64(len(manifestBytes))
	}

	// 2. Optional `master` portrait file part.
	if r.MultipartForm != nil && len(r.MultipartForm.File["master"]) > 0 {
		fh := r.MultipartForm.File["master"][0]
		ext := strings.ToLower(filepath.Ext(fh.Filename))
		if _, allowed := validPuppetImageExts[ext]; !allowed {
			return coreInvalid("unsupported puppet master extension: " + ext)
		}
		src, err := fh.Open()
		if err != nil {
			return err
		}
		imgBytes, imgErr := readAndValidatePuppetImage(src, ext, maxPuppetUploadBytes-totalBytes)
		_ = src.Close()
		if imgErr != nil {
			return imgErr
		}
		masterRel = "master" + ext
		stagedFiles[masterRel] = imgBytes
		totalBytes += int64(len(imgBytes))
	}

	// 3. Optional `files` + `paths` multipart array for layered `rig/*.{png,webp,jpg}`, `master.*`, or `puppet.json`.
	if r.MultipartForm != nil && len(r.MultipartForm.File["files"]) > 0 {
		fileHeaders := r.MultipartForm.File["files"]
		relInputs := r.MultipartForm.Value["paths"]
		rawPaths := make([]string, len(fileHeaders))
		for i, fh := range fileHeaders {
			rawRel := fh.Filename
			if i < len(relInputs) && strings.TrimSpace(relInputs[i]) != "" {
				rawRel = relInputs[i]
			}
			cleaned, valid := sanitizeAvatarRelPath(rawRel)
			if !valid || hasHiddenPathSegment(cleaned) {
				return coreInvalid("unsafe puppet relative file path: " + rawRel)
			}
			rawPaths[i] = cleaned
		}
		stripped := stripCommonTopFolder(rawPaths)
		for i, fh := range fileHeaders {
			relSlash, valid := sanitizeAvatarRelPath(stripped[i])
			if !valid || hasHiddenPathSegment(relSlash) {
				return coreInvalid("unsafe puppet asset path: " + stripped[i])
			}
			lower := strings.ToLower(relSlash)
			ext := strings.ToLower(pathpkg.Ext(lower))

			if lower == "puppet.json" {
				src, err := fh.Open()
				if err != nil {
					return err
				}
				raw, readErr := io.ReadAll(io.LimitReader(src, maxPuppetManifestBytes+1))
				_ = src.Close()
				if readErr != nil {
					return readErr
				}
				if _, err := validatePuppetManifestJSON(raw); err != nil {
					return err
				}
				if len(manifestBytes) == 0 {
					manifestBytes = raw
					totalBytes += int64(len(raw))
				}
				continue
			}

			if _, allowed := validPuppetImageExts[ext]; !allowed {
				return coreInvalid("unsupported puppet asset extension: " + relSlash)
			}
			// Only allow top-level master.* or rig/<name>.<imgExt> (no arbitrary nested folders).
			var destRel string
			if strings.HasPrefix(lower, "master.") && !strings.Contains(lower, "/") {
				destRel = "master" + ext
			} else if strings.HasPrefix(lower, "rig/") {
				rest := strings.TrimPrefix(relSlash, relSlash[:4])
				if rest == "" || strings.Contains(rest, "/") {
					return coreInvalid("rig assets must be placed directly under rig/: " + relSlash)
				}
				destRel = "rig/" + rest
			} else if !strings.Contains(lower, "/") {
				// Flat part images like face_base.png are automatically placed under rig/.
				destRel = "rig/" + relSlash
			} else {
				return coreInvalid("unsupported puppet asset directory: " + relSlash)
			}

			src, err := fh.Open()
			if err != nil {
				return err
			}
			imgBytes, imgErr := readAndValidatePuppetImage(src, ext, maxPuppetUploadBytes-totalBytes)
			_ = src.Close()
			if imgErr != nil {
				return imgErr
			}
			stagedFiles[destRel] = imgBytes
			totalBytes += int64(len(imgBytes))
			if strings.HasPrefix(destRel, "master.") && masterRel == "" {
				masterRel = destRel
			} else if strings.HasPrefix(destRel, "rig/") {
				partID := strings.TrimSuffix(pathpkg.Base(destRel), pathpkg.Ext(destRel))
				partFiles[partID] = destRel
			}
		}
	}

	if len(stagedFiles) == 0 && len(manifestBytes) == 0 {
		return coreInvalid("puppet upload requires at least a master portrait, rig layers, or puppet.json manifest")
	}
	if len(manifestBytes) == 0 {
		rigMode := puppetRigModePortraitMesh
		if len(partFiles) > 0 {
			rigMode = puppetRigModeLayered
		}
		encoded, err := json.MarshalIndent(buildSuggestedPuppetManifest(rigMode, masterRel, partFiles), "", "  ")
		if err != nil {
			return err
		}
		manifestBytes = encoded
	} else if masterRel != "" {
		if doc, err := validatePuppetManifestJSON(manifestBytes); err == nil {
			doc["master"] = masterRel
			if encoded, mErr := json.MarshalIndent(doc, "", "  "); mErr == nil {
				manifestBytes = encoded
			}
		}
	}
	stagedFiles["puppet.json"] = manifestBytes

	// Stage files into a sibling temporary directory BEFORE acquiring the write lock.
	personaDir := filepath.Join(a.resolveAvatarRootDir(), pid)
	if err := os.MkdirAll(personaDir, 0o700); err != nil {
		return err
	}
	stageDir, err := os.MkdirTemp(personaDir, ".puppet-stage-*")
	if err != nil {
		return err
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	for relSlash, data := range stagedFiles {
		destPath := filepath.Join(stageDir, filepath.FromSlash(relSlash))
		if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(destPath, data, 0o600); err != nil {
			return err
		}
	}

	mu := avatarPackLock(pid)
	mu.Lock()
	defer mu.Unlock()

	puppetDir := filepath.Join(personaDir, "puppet")
	backupDir := filepath.Join(personaDir, fmt.Sprintf(".puppet-old-%d", time.Now().UnixNano()))
	hadOld := false
	if _, statErr := os.Stat(puppetDir); statErr == nil {
		if err := os.Rename(puppetDir, backupDir); err != nil {
			return err
		}
		hadOld = true
	}
	if err := os.Rename(stageDir, puppetDir); err != nil {
		if hadOld {
			_ = os.Rename(backupDir, puppetDir)
		}
		return err
	}
	cleanupStage = false
	if hadOld {
		_ = os.RemoveAll(backupDir)
	}

	manifest := loadAvatarManifest(personaDir)
	manifest.Mode = avatarModePuppet
	if err := saveAvatarManifest(personaDir, manifest); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, a.buildAvatarPackResponse(pid))
	return nil
}

// handleCompanionAvatarPuppetDelete handles DELETE /api/v1/companion/avatar-pack/puppet?personaId=...
func (a *AgentRuntime) handleCompanionAvatarPuppetDelete(w http.ResponseWriter, r *http.Request) error {
	pid, ok := sanitizeAvatarPersonaID(r.URL.Query().Get("personaId"))
	if !ok {
		return coreInvalid("invalid personaId")
	}
	mu := avatarPackLock(pid)
	mu.Lock()
	defer mu.Unlock()

	personaDir := filepath.Join(a.resolveAvatarRootDir(), pid)
	_ = os.RemoveAll(filepath.Join(personaDir, "puppet"))

	manifest := loadAvatarManifest(personaDir)
	if manifest.Mode == avatarModePuppet {
		if hasRemainingCharacterStateAssets(filepath.Join(personaDir, "states")) {
			manifest.Mode = avatarModeStates
		} else {
			manifest.Mode = avatarModeBuiltin
		}
		if err := saveAvatarManifest(personaDir, manifest); err != nil {
			return err
		}
	}
	mgmtWriteData(w, http.StatusOK, a.buildAvatarPackResponse(pid))
	return nil
}

// handleCompanionPuppetPrompts handles GET /api/v1/companion/puppet-prompts.
func (a *AgentRuntime) handleCompanionPuppetPrompts(w http.ResponseWriter, _ *http.Request) error {
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"masterPromptTemplate": puppetMasterPromptTemplate,
		"parts":                puppetPartPromptsCopy(),
	})
	return nil
}

func validateImageDataURI(uri string) (string, []byte, error) {
	trimmed := strings.TrimSpace(uri)
	if !strings.HasPrefix(trimmed, "data:image/") {
		return "", nil, coreInvalid("imageDataUri must be a valid data:image/* base64 URI")
	}
	commaIdx := strings.IndexByte(trimmed, ',')
	if commaIdx <= 0 {
		return "", nil, coreInvalid("malformed imageDataUri")
	}
	header := strings.ToLower(trimmed[:commaIdx])
	if !strings.Contains(header, ";base64") {
		return "", nil, coreInvalid("imageDataUri must be base64-encoded")
	}
	mimeType := strings.TrimPrefix(strings.Split(header, ";")[0], "data:")
	var ext string
	switch mimeType {
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	case "image/jpeg", "image/jpg":
		ext = ".jpg"
	default:
		return "", nil, coreInvalid("unsupported imageDataUri mime type: " + mimeType)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(trimmed[commaIdx+1:]))
	if err != nil || len(raw) == 0 {
		return "", nil, coreInvalid("invalid base64 imageDataUri payload")
	}
	if !validateStateMediaHeader(ext, raw[:min(len(raw), 512)]) {
		return "", nil, coreInvalid("imageDataUri bytes do not match declared image mime type")
	}
	return mimeType, raw, nil
}

// handleCompanionPuppetDecompose handles POST /api/v1/companion/avatar-pack/puppet/decompose.
// If Nisoo has a configured image-edit endpoint, it attempts AI part-cut decomposition using the
// curated 13-part prompts; otherwise it degrades gracefully with HTTP 200 to zero-cost portrait-mesh mode.
func (a *AgentRuntime) handleCompanionPuppetDecompose(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		PersonaID    string   `json:"personaId"`
		ImageDataURI string   `json:"imageDataUri"`
		Parts        []string `json:"parts"`
		Preset       string   `json:"preset"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxPuppetDecomposeBodyBytes)).Decode(&body); err != nil {
		return coreInvalid("invalid decompose request body")
	}
	if _, ok := sanitizeAvatarPersonaID(body.PersonaID); !ok {
		return coreInvalid("invalid personaId")
	}
	refMime, refBytes, err := validateImageDataURI(body.ImageDataURI)
	if err != nil {
		return err
	}

	allPrompts := puppetPartPromptsCopy()
	selectedPrompts := allPrompts
	if len(body.Parts) > 0 {
		want := map[string]bool{}
		for _, id := range body.Parts {
			if clean := strings.TrimSpace(id); clean != "" {
				want[clean] = true
			}
		}
		filtered := make([]puppetPartPromptSpec, 0, len(want))
		for _, spec := range allPrompts {
			if want[spec.ID] {
				filtered = append(filtered, spec)
			}
		}
		if len(filtered) > 0 {
			selectedPrompts = filtered
		}
	}

	suggested := buildSuggestedPuppetManifest(puppetRigModePortraitMesh, "master.png", nil)

	// Probe Gemini native image-edit first (Nano Banana / gemini-2.5-flash-image), then configured image_policy.
	geminiTarget, hasGemini := a.resolveGeminiPuppetImageTarget()
	var imagePolicy struct {
		Enabled bool `json:"enabled"`
	}
	imageEnabled := false
	if a != nil && a.configStore != nil {
		if err := a.integrationConfig(r.Context(), "image_policy", &imagePolicy); err == nil && imagePolicy.Enabled {
			imageEnabled = true
		}
	}
	if !hasGemini && !imageEnabled {
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":                     true,
			"mode":                   puppetRigModePortraitMesh,
			"fallbackToPortraitMesh": true,
			"notice":                 "当前未检测到 Gemini API Key 或支持参考图拆层的生图通道，已自动降级为零成本 2.5D 单图人像网格模式（Portrait-Mesh）；填入 Gemini Key 后即可一键绿幕像素锁定拆层，或复制下方 14 部件 Prompt 手动出图后打包上传。",
			"suggestedManifest":      suggested,
			"prompts":                selectedPrompts,
		})
		return nil
	}

	generatedParts := map[string]string{}
	partRelMap := map[string]string{}
	partBounds := map[string]image.Rectangle{}
	canvasW, canvasH := 0, 0
	var failedParts []string
	presetNote := strings.TrimSpace(body.Preset)
	for _, spec := range selectedPrompts {
		prompt := spec.Prompt
		if presetNote != "" {
			prompt += " Character style anchor: " + presetNote + "."
		}
		var rawBytes []byte
		var mimeType string
		var genErr error
		partCtx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
		if hasGemini {
			rawBytes, mimeType, genErr = a.callGeminiNativeImageEdit(partCtx, geminiTarget, prompt, refMime, refBytes)
		}
		if (genErr != nil || len(rawBytes) == 0) && imageEnabled {
			res, fallbackErr := a.generateImageOnce(partCtx, prompt, true, body.ImageDataURI)
			if fallbackErr == nil && len(res.Attachments) > 0 {
				rawBytes, mimeType, genErr = readNativeMedia(res.Attachments[0])
			} else if genErr == nil {
				genErr = fallbackErr
			}
		}
		cancel()
		if genErr != nil || len(rawBytes) == 0 {
			failedParts = append(failedParts, spec.ID)
			continue
		}
		if cleanPNG, rect, wPx, hPx, cErr := extractChromaKeyTransparentPNG(rawBytes); cErr == nil && len(cleanPNG) > 0 {
			rawBytes = cleanPNG
			mimeType = "image/png"
			if !rect.Empty() {
				partBounds[spec.ID] = rect
			}
			if canvasW == 0 && wPx > 0 && hPx > 0 {
				canvasW, canvasH = wPx, hPx
			}
		}
		if strings.TrimSpace(mimeType) == "" {
			_, detected := imageFormat(rawBytes)
			mimeType = firstNonEmpty(detected, "image/png")
		}
		generatedParts[spec.ID] = "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(rawBytes)
		partRelMap[spec.ID] = "rig/" + spec.ID + ".png"
	}

	if len(generatedParts) == 0 {
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":                     true,
			"mode":                   puppetRigModePortraitMesh,
			"fallbackToPortraitMesh": true,
			"notice":                 "当前已配置的生图端点不支持参考图分部件编辑或调用失败，已平滑回退到 2.5D 单图人像网格模式（Portrait-Mesh）；可直接使用单图网格动画或复制下方 Prompt 手动分件。",
			"suggestedManifest":      suggested,
			"prompts":                selectedPrompts,
			"failedParts":            failedParts,
		})
		return nil
	}

	slices.Sort(failedParts)
	layeredManifest := buildSuggestedPuppetManifest(puppetRigModeLayered, "master.png", partRelMap)
	calibratePuppetManifestFromLayerBounds(layeredManifest, canvasW, canvasH, partBounds)
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"ok":                     true,
		"mode":                   puppetRigModeLayered,
		"fallbackToPortraitMesh": false,
		"generatedParts":         generatedParts,
		"failedParts":            failedParts,
		"suggestedManifest":      layeredManifest,
		"prompts":                selectedPrompts,
	})
	return nil
}
