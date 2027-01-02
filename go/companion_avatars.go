package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	avatarModeBuiltin  = "builtin"
	avatarModeStates   = "states"
	avatarModeLive2D   = "live2d"
	avatarModePuppet   = "puppet"
	avatarMode3D       = "3d"
	maxCubismCoreBytes = 4 << 20
)

var (
	avatarPackLockMu      sync.Mutex
	avatarPackLocks       = map[string]*sync.RWMutex{}
	avatarPersonaIDRegexp = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	avatarAccentHexRegexp = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	validAvatarSlots      = map[string]bool{
		"idle":      true,
		"listening": true,
		"thinking":  true,
		"talking":   true,
		"working":   true,
		"approval":  true,
		"happy":     true,
		"sleeping":  true,
		"startup":   true,
		"wallpaper": true,
	}
	validStateMediaExts = map[string]string{
		".png":  "image/png",
		".webp": "image/webp",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".gif":  "image/gif",
		".apng": "image/apng",
		".webm": "video/webm",
		".mp4":  "video/mp4",
		".mov":  "video/quicktime",
	}
	validLive2DFileExts = map[string]string{
		".json": "application/json; charset=utf-8",
		".moc3": "application/octet-stream",
		".png":  "image/png",
		".webp": "image/webp",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".wav":  "audio/wav",
		".mp3":  "audio/mpeg",
		".ogg":  "audio/ogg",
	}
	valid3DModelExts = map[string]string{
		".glb": "model/gltf-binary",
		".vrm": "model/gltf-binary",
	}
)

type avatarSkinConfig struct {
	PresetID         string  `json:"presetId,omitempty"`
	AccentColor      string  `json:"accentColor,omitempty"`
	BackdropKind     string  `json:"backdropKind,omitempty"`
	WallpaperOpacity float64 `json:"wallpaperOpacity,omitempty"`
	WallpaperBlur    int     `json:"wallpaperBlur,omitempty"`
	StartupEnabled   *bool   `json:"startupEnabled,omitempty"`
	StartupMuted     *bool   `json:"startupMuted,omitempty"`
	StartupMaxSec    int     `json:"startupMaxSec,omitempty"`
}

type avatarManifest struct {
	Mode          string           `json:"mode"`
	Live2DModel   string           `json:"live2dModel,omitempty"`
	Model3D       string           `json:"model3d,omitempty"`
	Skin          avatarSkinConfig `json:"skin,omitempty"`
	UpdatedAtUnix int64            `json:"updatedAtUnix,omitempty"`
}

type avatarLive2DInfo struct {
	ModelJSONURL  string `json:"modelJsonUrl,omitempty"`
	HasCubismCore bool   `json:"hasCubismCore"`
	CubismCoreURL string `json:"cubismCoreUrl,omitempty"`
	FileCount     int    `json:"fileCount"`
}

type avatarPuppetInfo struct {
	ManifestURL     string `json:"manifestUrl,omitempty"`
	MasterURL       string `json:"masterUrl,omitempty"`
	PartCount       int    `json:"partCount"`
	HasLayeredParts bool   `json:"hasLayeredParts"`
	RigMode         string `json:"rigMode,omitempty"`
	FileCount       int    `json:"fileCount"`
}

type avatar3DInfo struct {
	ModelURL string `json:"modelUrl,omitempty"`
	Format   string `json:"format,omitempty"` // "glb" | "vrm" | "builtin-3d"
	FileName string `json:"fileName,omitempty"`
	FileSize int64  `json:"fileSize,omitempty"`
}

type avatarPackResponse struct {
	PersonaID                string            `json:"personaId"`
	Mode                     string            `json:"mode"`
	States                   map[string]string `json:"states"`
	AvailableCharacterStates int               `json:"availableCharacterStates"`
	AssetSource              string            `json:"assetSource,omitempty"`
	Live2D                   avatarLive2DInfo  `json:"live2d"`
	Puppet                   *avatarPuppetInfo `json:"puppet,omitempty"`
	Model3D                  *avatar3DInfo     `json:"model3d,omitempty"`
	Skin                     avatarSkinConfig  `json:"skin"`
}

var avatarLegacyFolderMigrateOnce sync.Once

func migrateLegacyAvatarFolderToAqi(avatarsRoot string) {
	if strings.TrimSpace(avatarsRoot) == "" {
		return
	}
	legacyDir := filepath.Join(avatarsRoot, "xia-"+"tingwan")
	aqiDir := filepath.Join(avatarsRoot, "aqi")
	if st, err := os.Stat(legacyDir); err != nil || !st.IsDir() {
		return
	}
	if _, err := os.Stat(aqiDir); os.IsNotExist(err) {
		if err := os.Rename(legacyDir, aqiDir); err != nil {
			return
		}
	}
	manifestPath := filepath.Join(aqiDir, "manifest.json")
	if raw, err := os.ReadFile(manifestPath); err == nil {
		updated := strings.ReplaceAll(string(raw), "xia-"+"tingwan", "aqi")
		if updated != string(raw) {
			_ = os.WriteFile(manifestPath, []byte(updated), 0o644)
		}
	}
}

func (a *AgentRuntime) resolveAvatarRootDir() string {
	dir := filepath.Join(os.TempDir(), "erdai-avatars")
	if a != nil {
		if base := strings.TrimSpace(a.mediaDir); base != "" {
			dir = filepath.Join(base, "avatars")
		} else if a.configStore != nil {
			if p := strings.TrimSpace(a.configStore.dbPath); p != "" && p != ":memory:" && !strings.HasPrefix(p, "file:") {
				dir = filepath.Join(filepath.Dir(p), "avatars")
			} else if m := strings.TrimSpace(a.configStore.mediaDir); m != "" {
				dir = filepath.Join(m, "avatars")
			}
		}
	}
	avatarLegacyFolderMigrateOnce.Do(func() {
		migrateLegacyAvatarFolderToAqi(dir)
	})
	return dir
}

func sanitizeAvatarPersonaID(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "default", true
	}
	if !avatarPersonaIDRegexp.MatchString(trimmed) {
		return "", false
	}
	return trimmed, true
}

func sanitizeAvatarRelPath(raw string) (string, bool) {
	norm := strings.ReplaceAll(strings.TrimSpace(raw), `\`, `/`)
	norm = strings.TrimPrefix(norm, "./")
	if norm == "" || strings.HasPrefix(norm, "/") {
		return "", false
	}
	cleaned := pathpkg.Clean(norm)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "\x00") {
		return "", false
	}
	return cleaned, true
}

func stripCommonTopFolder(paths []string) []string {
	if len(paths) == 0 {
		return paths
	}
	var firstTop string
	allHaveSlash := true
	for _, p := range paths {
		idx := strings.IndexByte(p, '/')
		if idx <= 0 {
			allHaveSlash = false
			break
		}
		top := p[:idx]
		if firstTop == "" {
			firstTop = top
		} else if firstTop != top {
			allHaveSlash = false
			break
		}
	}
	if !allHaveSlash || firstTop == "" {
		return paths
	}
	prefix := firstTop + "/"
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = strings.TrimPrefix(p, prefix)
	}
	return out
}

func loadAvatarManifestWithPresence(personaDir string) (avatarManifest, bool) {
	m := avatarManifest{Mode: avatarModeBuiltin}
	raw, err := os.ReadFile(filepath.Join(personaDir, "manifest.json"))
	if err != nil {
		return m, false
	}
	var parsed avatarManifest
	if json.Unmarshal(raw, &parsed) == nil {
		switch parsed.Mode {
		case avatarModeBuiltin, avatarModeStates, avatarModeLive2D, avatarModePuppet, avatarMode3D:
			m.Mode = parsed.Mode
		}
		m.Live2DModel = parsed.Live2DModel
		m.Model3D = parsed.Model3D
		m.Skin = clampAvatarSkinConfig(parsed.Skin)
		m.UpdatedAtUnix = parsed.UpdatedAtUnix
	}
	return m, true
}

func loadAvatarManifest(personaDir string) avatarManifest {
	m, _ := loadAvatarManifestWithPresence(personaDir)
	return m
}

func clampAvatarSkinConfig(in avatarSkinConfig) avatarSkinConfig {
	out := in
	out.PresetID = strings.TrimSpace(out.PresetID)
	if len(out.PresetID) > 64 {
		out.PresetID = out.PresetID[:64]
	}
	out.AccentColor = strings.TrimSpace(out.AccentColor)
	if !avatarAccentHexRegexp.MatchString(out.AccentColor) {
		out.AccentColor = ""
	}
	switch strings.TrimSpace(out.BackdropKind) {
	case "", "auto", "none", "fluid", "fluted-glass", "rays", "nebula", "particles", "grid":
		out.BackdropKind = strings.TrimSpace(out.BackdropKind)
	default:
		out.BackdropKind = ""
	}
	if math.IsNaN(out.WallpaperOpacity) || math.IsInf(out.WallpaperOpacity, 0) || out.WallpaperOpacity < 0 {
		out.WallpaperOpacity = 0
	} else if out.WallpaperOpacity > 1 {
		out.WallpaperOpacity = 1
	}
	if out.WallpaperBlur < 0 {
		out.WallpaperBlur = 0
	} else if out.WallpaperBlur > 32 {
		out.WallpaperBlur = 32
	}
	if out.StartupMaxSec < 0 {
		out.StartupMaxSec = 0
	} else if out.StartupMaxSec > 15 {
		out.StartupMaxSec = 15
	}
	return out
}

func saveAvatarManifest(personaDir string, m avatarManifest) error {
	if err := os.MkdirAll(personaDir, 0o700); err != nil {
		return err
	}
	switch m.Mode {
	case avatarModeBuiltin, avatarModeStates, avatarModeLive2D, avatarModePuppet, avatarMode3D:
	default:
		m.Mode = avatarModeBuiltin
	}
	m.Skin = clampAvatarSkinConfig(m.Skin)
	m.UpdatedAtUnix = time.Now().Unix()
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(personaDir, "manifest-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	destPath := filepath.Join(personaDir, "manifest.json")
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func validateStateMediaHeader(ext string, head []byte) bool {
	if len(head) == 0 {
		return false
	}
	switch ext {
	case ".png", ".apng":
		return len(head) >= 8 && bytes.Equal(head[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	case ".jpg", ".jpeg":
		return len(head) >= 3 && head[0] == 0xff && head[1] == 0xd8 && head[2] == 0xff
	case ".gif":
		return bytes.HasPrefix(head, []byte("GIF87a")) || bytes.HasPrefix(head, []byte("GIF89a"))
	case ".webp":
		return len(head) >= 12 && bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WEBP"))
	case ".webm":
		return len(head) >= 4 && head[0] == 0x1a && head[1] == 0x45 && head[2] == 0xdf && head[3] == 0xa3
	case ".mp4":
		return len(head) >= 12 && bytes.Equal(head[4:8], []byte("ftyp"))
	case ".mov":
		if len(head) < 8 {
			return false
		}
		atom := string(head[4:8])
		return atom == "ftyp" || atom == "moov" || atom == "mdat" || atom == "wide" || atom == "free" || atom == "skip"
	default:
		return false
	}
}

func avatarMediaPriority(ext string) int {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".webm":
		return 90
	case ".mp4":
		return 80
	case ".mov":
		return 70
	case ".apng":
		return 60
	case ".gif":
		return 50
	case ".webp":
		return 40
	case ".png":
		return 30
	case ".jpg", ".jpeg":
		return 20
	default:
		return 0
	}
}

func isAnimatedStateMediaExt(ext string) bool {
	return avatarMediaPriority(ext) >= 50
}

func tokenizeAvatarFilename(base string) []string {
	rawTokens := strings.FieldsFunc(base, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == ' ' || r == '/' || r == '\\'
	})
	tokens := make([]string, 0, len(rawTokens)*2)
	for _, tok := range rawTokens {
		if tok == "" {
			continue
		}
		tokens = append(tokens, tok)
		trimmed := strings.TrimRight(tok, "0123456789")
		if trimmed != "" && trimmed != tok {
			tokens = append(tokens, trimmed)
		}
	}
	return tokens
}

func matchesAvatarSlotKeywords(base string, tokens []string, keywords []string) bool {
	for _, kw := range keywords {
		isASCII := true
		for i := 0; i < len(kw); i++ {
			if kw[i] >= 0x80 {
				isASCII = false
				break
			}
		}
		if !isASCII || strings.Contains(kw, "-") {
			if strings.Contains(base, kw) {
				return true
			}
			continue
		}
		for _, tok := range tokens {
			if tok == kw {
				return true
			}
			if len(kw) >= 4 && strings.HasPrefix(tok, kw) {
				return true
			}
		}
		if len(kw) >= 5 && strings.Contains(base, kw) {
			return true
		}
	}
	return false
}

// inferAvatarSlotFromFilename maps a media filename to a canonical avatar slot
// and match tier (3 = exact slot name, 2 = explicit scene/action keyword, 1 = fallback q-version, 0 = unmatched).
func inferAvatarSlotFromFilename(filename string) (string, int) {
	base := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(filename, filepath.Ext(filename))))
	if base == "" {
		return "", 0
	}
	if validAvatarSlots[base] {
		return base, 3
	}
	tokens := tokenizeAvatarFilename(base)
	rules := []struct {
		slot     string
		keywords []string
	}{
		{"startup", []string{"startup", "splash", "intro", "boot", "waking", "wake", "开机", "启动", "开场"}},
		{"wallpaper", []string{"wallpaper", "backdrop", "bg", "wall", "壁纸", "背景"}},
		{"idle", []string{"idle", "breath", "stand", "home", "cat", "tail", "tea", "待机", "休闲", "呼吸", "默认"}},
		{"talking", []string{"talk", "speak", "voice", "say", "wave", "singing", "making", "挥手", "说话", "开口", "讲话"}},
		{"listening", []string{"listen", "hear", "mic", "phone", "lookback", "waiting", "倾听", "聆听"}},
		{"thinking", []string{"think", "reason", "ponder", "patrol", "sorry", "mistake", "library", "datastream", "connecting", "思考", "推理"}},
		{"working", []string{"work", "tool", "code", "busy", "desk", "pounce", "notes", "guide", "monitors", "办公", "工作", "干活", "工具", "执行"}},
		{"approval", []string{"approv", "confirm", "ask", "alert", "smug", "glasses", "shield", "确认", "批准"}},
		{"happy", []string{"happy", "smile", "cheer", "joy", "coffee", "morning", "snacks", "eating", "fish", "smirk", "levelup", "开心", "点赞", "微笑", "愉快"}},
		{"sleeping", []string{"sleep", "nap", "night", "tired", "late-night", "睡觉", "晚安", "休眠", "困"}},
	}
	for _, r := range rules {
		if matchesAvatarSlotKeywords(base, tokens, r.keywords) {
			return r.slot, 2
		}
	}
	if matchesAvatarSlotKeywords(base, tokens, []string{"q-version", "qversion", "anime"}) {
		return "idle", 1
	}
	return "", 0
}

func hasRemainingCharacterStateAssets(statesDir string) bool {
	entries, err := os.ReadDir(statesDir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if _, ok := validStateMediaExts[ext]; !ok {
			continue
		}
		slot := strings.TrimSuffix(name, filepath.Ext(name))
		if !validAvatarSlots[slot] || slot == "startup" || slot == "wallpaper" {
			continue
		}
		return true
	}
	return false
}

func encodeAvatarFileURL(relPath string, version int64) string {
	parts := strings.Split(relPath, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	u := "/api/v1/companion/avatar-files/" + strings.Join(parts, "/")
	if version > 0 {
		u += fmt.Sprintf("?v=%d", version)
	}
	return u
}

func (a *AgentRuntime) buildAvatarPackResponse(personaID string) avatarPackResponse {
	rootDir := a.resolveAvatarRootDir()
	personaDir := filepath.Join(rootDir, personaID)
	manifest, manifestExists := loadAvatarManifestWithPresence(personaDir)

	type stateCandidate struct {
		url        string
		source     string
		sourceRank int
		matchTier  int
		isAnimated bool
		mediaRank  int
	}
	isBetterCandidate := func(cand, prev stateCandidate) bool {
		// Animation extensions (.webm > .mp4 > .mov > .apng > .gif) always beat static images (.webp > .png > .jpg).
		if cand.isAnimated != prev.isAnimated {
			return cand.isAnimated
		}
		if cand.sourceRank != prev.sourceRank {
			return cand.sourceRank > prev.sourceRank
		}
		candNonFallback := cand.matchTier >= 2
		prevNonFallback := prev.matchTier >= 2
		if candNonFallback != prevNonFallback {
			return candNonFallback
		}
		if cand.mediaRank != prev.mediaRank {
			return cand.mediaRank > prev.mediaRank
		}
		return cand.matchTier > prev.matchTier
	}
	bestBySlot := make(map[string]stateCandidate)
	type scanSource struct {
		dir       string
		urlPrefix string
		source    string
		rank      int
	}
	scanSources := []scanSource{
		{dir: filepath.Join(personaDir, "states"), urlPrefix: pathpkg.Join(personaID, "states"), source: "states", rank: 40},
		{dir: filepath.Join(personaDir, "chibi"), urlPrefix: pathpkg.Join(personaID, "chibi"), source: "chibi", rank: 30},
		{dir: filepath.Join(rootDir, "_chibi", personaID), urlPrefix: pathpkg.Join("_chibi", personaID), source: "preset_chibi", rank: 20},
	}
	if a != nil && strings.TrimSpace(a.mediaDir) != "" {
		scanSources = append(scanSources, scanSource{
			dir:       filepath.Join(a.mediaDir, "chibi", personaID),
			urlPrefix: pathpkg.Join("_media_chibi", personaID),
			source:    "media_chibi",
			rank:      10,
		})
	}

	if studioNames[personaID] != "" && a.configStore != nil && a.configStore.db != nil {
		var rev string
		if a.configStore.db.QueryRow(`SELECT revision FROM companion_studio_installs WHERE persona_id=?`, personaID).Scan(&rev) == nil && studioDigest.MatchString(rev) {
			scanSources = append(scanSources, scanSource{dir: filepath.Join(a.studioDir(), rev), urlPrefix: "_studio/" + personaID + "/" + rev, source: "studio", rank: 5})
		}
	}
	for _, src := range scanSources {
		entries, err := os.ReadDir(src.dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if _, ok := validStateMediaExts[ext]; !ok {
				continue
			}
			slot, matchTier := inferAvatarSlotFromFilename(name)
			if !validAvatarSlots[slot] || matchTier == 0 {
				continue
			}
			info, statErr := entry.Info()
			if statErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
				continue
			}
			cand := stateCandidate{
				url:        encodeAvatarFileURL(pathpkg.Join(src.urlPrefix, name), info.ModTime().Unix()),
				source:     src.source,
				sourceRank: src.rank,
				matchTier:  matchTier,
				isAnimated: isAnimatedStateMediaExt(ext),
				mediaRank:  avatarMediaPriority(ext),
			}
			prev, exists := bestBySlot[slot]
			if !exists || (src.source != "studio" && isBetterCandidate(cand, prev)) {
				bestBySlot[slot] = cand
			}
		}
	}

	statesMap := make(map[string]string, len(bestBySlot))
	charStateCount := 0
	assetSource := ""
	bestSourceRank := -1
	for slot, cand := range bestBySlot {
		statesMap[slot] = cand.url
		if slot != "startup" && slot != "wallpaper" {
			charStateCount++
			if cand.sourceRank > bestSourceRank {
				bestSourceRank = cand.sourceRank
				assetSource = cand.source
			}
		}
	}

	effectiveMode := manifest.Mode
	if !manifestExists && charStateCount > 0 && effectiveMode == avatarModeBuiltin {
		effectiveMode = avatarModeStates
	}
	if effectiveMode == avatarModeBuiltin && assetSource == "" {
		assetSource = avatarModeBuiltin
	}

	var live2dInfo avatarLive2DInfo
	corePath := filepath.Join(rootDir, "_runtime", "live2dcubismcore.min.js")
	if coreStat, err := os.Stat(corePath); err == nil && coreStat.Mode().IsRegular() {
		live2dInfo.HasCubismCore = true
		live2dInfo.CubismCoreURL = encodeAvatarFileURL("_runtime/live2dcubismcore.min.js", coreStat.ModTime().Unix())
	}

	live2dDir := filepath.Join(personaDir, "live2d")
	var detectedModel string
	var modelModTime int64
	_ = filepath.WalkDir(live2dDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		live2dInfo.FileCount++
		relOS, relErr := filepath.Rel(live2dDir, p)
		if relErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(relOS)
		if strings.HasSuffix(strings.ToLower(relSlash), ".model3.json") {
			if manifest.Live2DModel == relSlash || detectedModel == "" {
				detectedModel = relSlash
				if info, infoErr := d.Info(); infoErr == nil {
					modelModTime = info.ModTime().Unix()
				}
			}
		}
		return nil
	})
	if detectedModel != "" {
		live2dInfo.ModelJSONURL = encodeAvatarFileURL(pathpkg.Join(personaID, "live2d", detectedModel), modelModTime)
	}

	puppetInfo := inspectAvatarPuppetInfo(personaID, personaDir)
	if effectiveMode == avatarModePuppet && assetSource == "" {
		assetSource = avatarModePuppet
	}
	model3dInfo := inspectAvatar3DInfo(personaID, personaDir, manifest.Model3D)
	if effectiveMode == avatarMode3D && assetSource == "" {
		assetSource = avatarMode3D
	}

	return avatarPackResponse{
		PersonaID:                personaID,
		Mode:                     effectiveMode,
		States:                   statesMap,
		AvailableCharacterStates: charStateCount,
		AssetSource:              assetSource,
		Live2D:                   live2dInfo,
		Puppet:                   puppetInfo,
		Model3D:                  model3dInfo,
		Skin:                     manifest.Skin,
	}
}

func avatarPackLock(personaID string) *sync.RWMutex {
	avatarPackLockMu.Lock()
	mu := avatarPackLocks[personaID]
	if mu == nil {
		mu = &sync.RWMutex{}
		avatarPackLocks[personaID] = mu
	}
	avatarPackLockMu.Unlock()
	return mu
}

func writeAvatarFileAtomic(destPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".avatar-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func (a *AgentRuntime) handleCompanionAvatarPackGet(w http.ResponseWriter, r *http.Request) error {
	pid, ok := sanitizeAvatarPersonaID(r.URL.Query().Get("personaId"))
	if !ok {
		return coreInvalid("invalid personaId")
	}
	mu := avatarPackLock(pid)
	mu.RLock()
	resp := a.buildAvatarPackResponse(pid)
	mu.RUnlock()
	mgmtWriteData(w, http.StatusOK, resp)
	return nil
}

func (a *AgentRuntime) handleCompanionAvatarModePost(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		PersonaID string `json:"personaId"`
		Mode      string `json:"mode"`
		Reset     bool   `json:"reset"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&body); err != nil {
		return coreInvalid("invalid request body")
	}
	pid, ok := sanitizeAvatarPersonaID(body.PersonaID)
	if !ok {
		return coreInvalid("invalid personaId")
	}
	mu := avatarPackLock(pid)
	mu.Lock()
	defer mu.Unlock()

	personaDir := filepath.Join(a.resolveAvatarRootDir(), pid)
	manifest := loadAvatarManifest(personaDir)
	if body.Reset {
		_ = os.RemoveAll(filepath.Join(personaDir, "states"))
		_ = os.RemoveAll(filepath.Join(personaDir, "live2d"))
		_ = os.RemoveAll(filepath.Join(personaDir, "puppet"))
		_ = os.RemoveAll(filepath.Join(personaDir, "3d"))
		manifest.Mode = avatarModeBuiltin
		manifest.Live2DModel = ""
		manifest.Model3D = ""
		manifest.Skin = avatarSkinConfig{}
	} else {
		switch strings.TrimSpace(body.Mode) {
		case avatarModeBuiltin, avatarModeStates, avatarModeLive2D, avatarModePuppet, avatarMode3D:
			manifest.Mode = strings.TrimSpace(body.Mode)
		default:
			return coreInvalid("invalid avatar mode")
		}
	}
	if err := saveAvatarManifest(personaDir, manifest); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, a.buildAvatarPackResponse(pid))
	return nil
}

func (a *AgentRuntime) handleCompanionAvatarStateUpload(w http.ResponseWriter, r *http.Request) error {
	const maxUploadBytes = 64 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		return coreInvalid("failed to parse multipart state upload: " + err.Error())
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	pid, ok := sanitizeAvatarPersonaID(r.FormValue("personaId"))
	if !ok {
		return coreInvalid("invalid personaId")
	}
	slot := strings.ToLower(strings.TrimSpace(r.FormValue("slot")))
	if !validAvatarSlots[slot] {
		return coreInvalid("invalid state slot")
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		return coreInvalid("file is required")
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	if _, allowed := validStateMediaExts[ext]; !allowed {
		return coreInvalid("unsupported state media file extension: " + ext)
	}
	headBuf := make([]byte, 512)
	headN, readErr := io.ReadFull(file, headBuf)
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		return coreInvalid("failed to inspect uploaded media header")
	}
	head := headBuf[:headN]
	if !validateStateMediaHeader(ext, head) {
		return coreInvalid("uploaded media header does not match extension: " + ext)
	}

	personaDir := filepath.Join(a.resolveAvatarRootDir(), pid)
	statesDir := filepath.Join(personaDir, "states")
	if err := os.MkdirAll(statesDir, 0o700); err != nil {
		return err
	}
	// Stage uploaded media to a temp file BEFORE acquiring the persona write lock.
	tmpFile, err := os.CreateTemp(statesDir, ".state-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	_, copyErr := io.Copy(tmpFile, io.MultiReader(bytes.NewReader(head), file))
	chmodErr := tmpFile.Chmod(0o600)
	closeErr := tmpFile.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return copyErr
	}
	if chmodErr != nil {
		_ = os.Remove(tmpPath)
		return chmodErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}

	mu := avatarPackLock(pid)
	mu.Lock()
	defer mu.Unlock()

	// Remove previous extensions for the same slot so only one active media asset exists per slot.
	if entries, readErr := os.ReadDir(statesDir); readErr == nil {
		for _, entry := range entries {
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".state-") {
				continue
			}
			base := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
			if base == slot {
				_ = os.Remove(filepath.Join(statesDir, entry.Name()))
			}
		}
	}

	destPath := filepath.Join(statesDir, slot+ext)
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	manifest := loadAvatarManifest(personaDir)
	if slot != "startup" && slot != "wallpaper" {
		manifest.Mode = avatarModeStates
	}
	if err := saveAvatarManifest(personaDir, manifest); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, a.buildAvatarPackResponse(pid))
	return nil
}

func (a *AgentRuntime) handleCompanionAvatarStateDelete(w http.ResponseWriter, r *http.Request) error {
	pid, ok := sanitizeAvatarPersonaID(r.URL.Query().Get("personaId"))
	if !ok {
		return coreInvalid("invalid personaId")
	}
	slot := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("slot")))
	if !validAvatarSlots[slot] {
		return coreInvalid("invalid state slot")
	}
	mu := avatarPackLock(pid)
	mu.Lock()
	defer mu.Unlock()

	personaDir := filepath.Join(a.resolveAvatarRootDir(), pid)
	statesDir := filepath.Join(personaDir, "states")
	if entries, err := os.ReadDir(statesDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			base := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
			if base == slot {
				_ = os.Remove(filepath.Join(statesDir, entry.Name()))
			}
		}
	}
	if slot != "startup" && slot != "wallpaper" {
		manifest := loadAvatarManifest(personaDir)
		if manifest.Mode == avatarModeStates && !hasRemainingCharacterStateAssets(statesDir) {
			manifest.Mode = avatarModeBuiltin
			if err := saveAvatarManifest(personaDir, manifest); err != nil {
				return err
			}
		}
	}
	mgmtWriteData(w, http.StatusOK, a.buildAvatarPackResponse(pid))
	return nil
}

func (a *AgentRuntime) handleCompanionAvatarSkinPost(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		PersonaID string           `json:"personaId"`
		Skin      avatarSkinConfig `json:"skin"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&body); err != nil {
		return coreInvalid("invalid request body")
	}
	pid, ok := sanitizeAvatarPersonaID(body.PersonaID)
	if !ok {
		return coreInvalid("invalid personaId")
	}
	mu := avatarPackLock(pid)
	mu.Lock()
	defer mu.Unlock()

	personaDir := filepath.Join(a.resolveAvatarRootDir(), pid)
	manifest, exists := loadAvatarManifestWithPresence(personaDir)
	if !exists {
		manifest.Mode = a.buildAvatarPackResponse(pid).Mode
	}
	manifest.Skin = clampAvatarSkinConfig(body.Skin)
	if err := saveAvatarManifest(personaDir, manifest); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, a.buildAvatarPackResponse(pid))
	return nil
}

func (a *AgentRuntime) handleCompanionAvatarLive2DUpload(w http.ResponseWriter, r *http.Request) error {
	const maxLive2DBytes = 128 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxLive2DBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return coreInvalid("failed to parse live2d upload: " + err.Error())
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	pid, ok := sanitizeAvatarPersonaID(r.FormValue("personaId"))
	if !ok {
		return coreInvalid("invalid personaId")
	}
	if r.MultipartForm == nil || len(r.MultipartForm.File["files"]) == 0 {
		return coreInvalid("no live2d files uploaded")
	}

	fileHeaders := r.MultipartForm.File["files"]
	relInputs := r.MultipartForm.Value["paths"]

	type pendingAsset struct {
		relPath   string
		headerIdx int
	}
	var pendingAssets []pendingAsset
	var coreHeaderIdx = -1

	rawRelPaths := make([]string, len(fileHeaders))
	for i, fh := range fileHeaders {
		rawRel := fh.Filename
		if i < len(relInputs) && strings.TrimSpace(relInputs[i]) != "" {
			rawRel = relInputs[i]
		}
		cleaned, valid := sanitizeAvatarRelPath(rawRel)
		if !valid {
			return coreInvalid("unsafe relative file path: " + rawRel)
		}
		if strings.EqualFold(pathpkg.Base(cleaned), "live2dcubismcore.min.js") {
			coreHeaderIdx = i
			continue
		}
		ext := strings.ToLower(pathpkg.Ext(cleaned))
		if _, allowed := validLive2DFileExts[ext]; !allowed {
			return coreInvalid("unsupported live2d file extension: " + cleaned)
		}
		rawRelPaths[i] = cleaned
		pendingAssets = append(pendingAssets, pendingAsset{relPath: cleaned, headerIdx: i})
	}

	rootDir := a.resolveAvatarRootDir()
	var coreBytes []byte
	if coreHeaderIdx >= 0 {
		fh := fileHeaders[coreHeaderIdx]
		if fh.Size > maxCubismCoreBytes {
			return coreInvalid("live2dcubismcore.min.js exceeds 4MB limit")
		}
		src, err := fh.Open()
		if err != nil {
			return err
		}
		var readErr error
		coreBytes, readErr = io.ReadAll(io.LimitReader(src, maxCubismCoreBytes+1))
		_ = src.Close()
		if readErr != nil {
			return readErr
		}
		if len(coreBytes) == 0 || len(coreBytes) > maxCubismCoreBytes {
			return coreInvalid("invalid live2dcubismcore.min.js size")
		}
		trimmedHead := strings.ToLower(strings.TrimSpace(string(coreBytes[:min(len(coreBytes), 256)])))
		if strings.HasPrefix(trimmedHead, "<!doctype") || strings.HasPrefix(trimmedHead, "<html") || strings.Contains(trimmedHead, "<script") {
			return coreInvalid("live2dcubismcore.min.js must be a JavaScript bundle, not HTML")
		}
		dest := filepath.Join(rootDir, "_runtime", "live2dcubismcore.min.js")
		if err := writeAvatarFileAtomic(dest, coreBytes, 0o600); err != nil {
			return err
		}
	}

	if len(pendingAssets) == 0 {
		if coreHeaderIdx >= 0 {
			mu := avatarPackLock(pid)
			mu.RLock()
			resp := a.buildAvatarPackResponse(pid)
			mu.RUnlock()
			mgmtWriteData(w, http.StatusOK, resp)
			return nil
		}
		return coreInvalid("no valid live2d files uploaded")
	}

	assetPaths := make([]string, len(pendingAssets))
	for i, item := range pendingAssets {
		assetPaths[i] = item.relPath
	}
	stripped := stripCommonTopFolder(assetPaths)

	var modelRelPath string
	for _, p := range stripped {
		if strings.HasSuffix(strings.ToLower(p), ".model3.json") {
			if modelRelPath == "" {
				modelRelPath = p
			}
		}
	}

	personaDir := filepath.Join(rootDir, pid)
	if err := os.MkdirAll(personaDir, 0o700); err != nil {
		return err
	}
	live2dDir := filepath.Join(personaDir, "live2d")

	if modelRelPath != "" {
		// Stage complete Live2D upload into a sibling dir before acquiring write lock and swapping atomically.
		stageDir, err := os.MkdirTemp(personaDir, ".live2d-stage-*")
		if err != nil {
			return err
		}
		cleanupStage := true
		defer func() {
			if cleanupStage {
				_ = os.RemoveAll(stageDir)
			}
		}()
		for i, item := range pendingAssets {
			relSlash := stripped[i]
			if _, safe := sanitizeAvatarRelPath(relSlash); !safe {
				return coreInvalid("unsafe live2d asset path: " + relSlash)
			}
			destPath := filepath.Join(stageDir, filepath.FromSlash(relSlash))
			if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
				return err
			}
			src, err := fileHeaders[item.headerIdx].Open()
			if err != nil {
				return err
			}
			out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				_ = src.Close()
				return err
			}
			_, copyErr := io.Copy(out, src)
			_ = src.Close()
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
		mu := avatarPackLock(pid)
		mu.Lock()
		defer mu.Unlock()

		backupDir := filepath.Join(personaDir, fmt.Sprintf(".live2d-old-%d", time.Now().UnixNano()))
		hadOld := false
		if _, err := os.Stat(live2dDir); err == nil {
			if err := os.Rename(live2dDir, backupDir); err != nil {
				return err
			}
			hadOld = true
		}
		if err := os.Rename(stageDir, live2dDir); err != nil {
			if hadOld {
				_ = os.Rename(backupDir, live2dDir)
			}
			return err
		}
		cleanupStage = false
		if hadOld {
			_ = os.RemoveAll(backupDir)
		}
		manifest := loadAvatarManifest(personaDir)
		manifest.Live2DModel = modelRelPath
		manifest.Mode = avatarModeLive2D
		if err := saveAvatarManifest(personaDir, manifest); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, a.buildAvatarPackResponse(pid))
		return nil
	}

	mu := avatarPackLock(pid)
	mu.Lock()
	defer mu.Unlock()
	if err := os.MkdirAll(live2dDir, 0o700); err != nil {
		return err
	}
	for i, item := range pendingAssets {
		relSlash := stripped[i]
		if _, safe := sanitizeAvatarRelPath(relSlash); !safe {
			return coreInvalid("unsafe live2d asset path: " + relSlash)
		}
		destPath := filepath.Join(live2dDir, filepath.FromSlash(relSlash))
		if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
			return err
		}
		src, err := fileHeaders[item.headerIdx].Open()
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(destPath), ".l2d-*.tmp")
		if err != nil {
			_ = src.Close()
			return err
		}
		tmpPath := tmp.Name()
		_, copyErr := io.Copy(tmp, src)
		_ = src.Close()
		chmodErr := tmp.Chmod(0o600)
		closeErr := tmp.Close()
		if copyErr != nil {
			_ = os.Remove(tmpPath)
			return copyErr
		}
		if chmodErr != nil {
			_ = os.Remove(tmpPath)
			return chmodErr
		}
		if closeErr != nil {
			_ = os.Remove(tmpPath)
			return closeErr
		}
		if err := os.Rename(tmpPath, destPath); err != nil {
			_ = os.Remove(tmpPath)
			return err
		}
	}

	manifest := loadAvatarManifest(personaDir)
	if err := saveAvatarManifest(personaDir, manifest); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, a.buildAvatarPackResponse(pid))
	return nil
}

func (a *AgentRuntime) handleCompanionAvatarFileServe(w http.ResponseWriter, r *http.Request, reqPath string) error {
	rawSub := strings.TrimPrefix(reqPath, "/api/v1/companion/avatar-files/")
	cleaned, ok := sanitizeAvatarRelPath(rawSub)
	if !ok {
		return mgmtNotFound("avatar file")
	}

	var mimeType string
	if cleaned == "_runtime/live2dcubismcore.min.js" {
		mimeType = "application/javascript; charset=utf-8"
	} else {
		ext := strings.ToLower(pathpkg.Ext(cleaned))
		if ext == ".json" && !strings.Contains(cleaned, "/live2d/") && !strings.Contains(cleaned, "/puppet/") {
			return mgmtNotFound("avatar file")
		}
		if mt, ok := validStateMediaExts[ext]; ok {
			mimeType = mt
		} else if mt, ok := validLive2DFileExts[ext]; ok {
			mimeType = mt
		} else if mt, ok := valid3DModelExts[ext]; ok && strings.Contains(cleaned, "/3d/") {
			mimeType = mt
		} else if mt := mime.TypeByExtension(ext); mt != "" && (strings.HasPrefix(mt, "image/") || strings.HasPrefix(mt, "audio/") || strings.HasPrefix(mt, "video/")) {
			mimeType = mt
		} else {
			return mgmtNotFound("avatar file")
		}
	}

	rootDir := a.resolveAvatarRootDir()
	relOnDisk := cleaned
	if strings.HasPrefix(cleaned, "_studio/") {
		relOnDisk, ok = a.studioMediaPath(cleaned)
		if !ok {
			return mgmtNotFound("avatar file")
		}
		rootDir = a.studioDir()
	}
	if strings.HasPrefix(cleaned, "_media_chibi/") {
		if a == nil || strings.TrimSpace(a.mediaDir) == "" {
			return mgmtNotFound("avatar file")
		}
		sub := strings.TrimPrefix(cleaned, "_media_chibi/")
		if sub == "" {
			return mgmtNotFound("avatar file")
		}
		rootDir = filepath.Join(a.mediaDir, "chibi")
		relOnDisk = sub
	}

	openAvatarFile := func() (*os.Root, *os.File, error) {
		root, rErr := os.OpenRoot(rootDir)
		if rErr != nil {
			return nil, nil, rErr
		}
		f, fErr := root.Open(filepath.FromSlash(relOnDisk))
		if fErr != nil {
			_ = root.Close()
			return nil, nil, fErr
		}
		return root, f, nil
	}
	root, file, err := openAvatarFile()
	if err != nil && errors.Is(err, os.ErrNotExist) {
		if a.fetchMissingMediaFromPeers(r.Context(), r.URL.RequestURI(), filepath.Join(rootDir, filepath.FromSlash(relOnDisk)), r.Header.Get(brainSyncPeerFetchHeader) == "1") {
			root, file, err = openAvatarFile()
		}
	}
	if err != nil {
		return mgmtNotFound("avatar file")
	}
	defer root.Close()
	defer file.Close()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return mgmtNotFound("avatar file")
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("ETag", fmt.Sprintf("\"%x-%x\"", info.Size(), info.ModTime().UnixNano()))
	if strings.HasPrefix(cleaned, "_studio/") || strings.TrimSpace(r.URL.Query().Get("v")) != "" {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, pathpkg.Base(cleaned), info.ModTime(), file)
	return nil
}
