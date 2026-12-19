package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"erdai-agent-core/internal/voice"
)

type personaReadinessItem struct {
	PersonaID           string   `json:"personaId"`
	Name                string   `json:"name"`
	Namespace           string   `json:"namespace"`
	ReadyScore          int      `json:"readyScore"`
	MaxScore            int      `json:"maxScore"`
	HasPrompt           bool     `json:"hasPrompt"`
	HasRuntimeProfile   bool     `json:"hasRuntimeProfile"`
	HasPrimaryReference bool     `json:"hasPrimaryReference"`
	ReferenceCount      int      `json:"referenceCount"`
	VoiceReady          bool     `json:"voiceReady"`
	VoiceEngine         string   `json:"voiceEngine"`
	VoiceID             string   `json:"voiceId"`
	GeminiVoice         string   `json:"geminiVoice"`
	FishVoice           string   `json:"fishVoice"`
	GrokVoice           string   `json:"grokVoice"`
	StylePrompt         string   `json:"stylePrompt"`
	InTTSAllowlist      bool     `json:"inTtsAllowlist"`
	WorldbookMode       string   `json:"worldbookMode"` // shared | independent
	SharedWorldbookIDs  []string `json:"sharedWorldbookIds"`
	OwnWorldbookCount   int      `json:"ownWorldbookCount"`
	StickerCount        int      `json:"stickerCount"`
	PresetPhotoCount    int      `json:"presetPhotoCount"`
	PresetVideoCount    int      `json:"presetVideoCount"`
	PresetSongCount     int      `json:"presetSongCount"`
	AvatarStateCount    int      `json:"avatarStateCount"`
	SampleCount         int      `json:"sampleCount"`
	TraitCount          int      `json:"traitCount"`
	MissingHints        []string `json:"missingHints"`
}

func (s *coreConfigStore) tableExists(name string) bool {
	if s == nil || s.db == nil {
		return false
	}
	var cnt int
	return s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&cnt) == nil && cnt > 0
}

func decodeAvatarDataURI(raw string) ([]byte, string, string, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(trimmed), "data:image/") {
		return nil, "", "", false
	}
	comma := strings.IndexByte(trimmed, ',')
	if comma < 0 {
		return nil, "", "", false
	}
	header := strings.ToLower(trimmed[:comma])
	if !strings.Contains(header, ";base64") {
		return nil, "", "", false
	}
	var mimeType, ext string
	switch {
	case strings.Contains(header, "image/png"):
		mimeType, ext = "image/png", ".png"
	case strings.Contains(header, "image/jpeg"), strings.Contains(header, "image/jpg"):
		mimeType, ext = "image/jpeg", ".jpg"
	case strings.Contains(header, "image/webp"):
		mimeType, ext = "image/webp", ".webp"
	default:
		return nil, "", "", false
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(trimmed[comma+1:]))
	if err != nil || len(data) == 0 || len(data) > maxPersonaReferenceImageBytes {
		return nil, "", "", false
	}
	return data, mimeType, ext, true
}

// ensureAvatarBackedPrimaryReference auto-populates the bound appearance library's
// first primary identity reference image from the persona's avatarDataUri when the
// library currently has zero enabled identity images and media storage is ready.
func (s *coreConfigStore) ensureAvatarBackedPrimaryReference(namespace, personaID, personaName, avatarDataURI string) error {
	if s == nil || s.db == nil || strings.TrimSpace(s.mediaDir) == "" {
		return nil
	}
	ns := strings.TrimSpace(namespace)
	if ns != "" && ns != "default" {
		return nil
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		return nil
	}
	imgBytes, mimeType, ext, ok := decodeAvatarDataURI(avatarDataURI)
	if !ok {
		return nil
	}
	var libraryID string
	if err := s.db.QueryRow(`SELECT library_id FROM persona_appearance_libraries WHERE persona_id = ? LIMIT 1`, pid).Scan(&libraryID); err != nil || strings.TrimSpace(libraryID) == "" {
		return nil
	}
	var existingIDCount int
	if err := s.db.QueryRow(`
		SELECT count(*) FROM appearance_library_references
		WHERE library_id = ? AND enabled = 1 AND media_type = 'image' AND category = 'identity'
	`, libraryID).Scan(&existingIDCount); err != nil || existingIDCount > 0 {
		return nil
	}
	id, err := randomID("appearance-ref")
	if err != nil {
		return err
	}
	storageName := id + ext
	if err = os.MkdirAll(s.mediaDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.mediaDir, ".appearance-avatar-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err = tmp.Write(imgBytes); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	dest := filepath.Join(s.mediaDir, storageName)
	if err = os.Rename(tmpName, dest); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	label := strings.TrimSpace(firstNonEmpty(personaName, pid)) + " 头像初始主图"
	_, err = s.db.Exec(`
		INSERT INTO appearance_library_references (
			id, library_id, media_type, mime_type, original_name, storage_name, byte_size,
			category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at
		) VALUES (?, ?, 'image', ?, ?, ?, ?, 'identity', ?, '由角色头像自动初始化的身份参考主图', 1, 1, 0, ?, ?)
	`, id, libraryID, mimeType, "avatar"+ext, storageName, len(imgBytes), label, now, now)
	if err != nil {
		_ = os.Remove(dest)
		return err
	}
	return nil
}

func (s *coreConfigStore) removePersonaFromTTSAllowlist(personaID, nowValue string) {
	pid := strings.TrimSpace(personaID)
	if s == nil || s.db == nil || pid == "" {
		return
	}
	for _, settingID := range []string{"grok_policy", "voice_policy"} {
		var rawCfg string
		if s.db.QueryRow(`SELECT config_json FROM integration_settings WHERE id = ?`, settingID).Scan(&rawCfg) != nil || strings.TrimSpace(rawCfg) == "" {
			continue
		}
		var doc map[string]any
		if json.Unmarshal([]byte(rawCfg), &doc) != nil || doc == nil {
			continue
		}
		changed := false
		for _, field := range []string{"ttsPersonaIds", "personaIds"} {
			rawVal, exists := doc[field]
			if !exists {
				continue
			}
			arr, isArr := rawVal.([]any)
			if !isArr || len(arr) == 0 {
				continue
			}
			filtered := make([]string, 0, len(arr))
			for _, item := range arr {
				val, _ := item.(string)
				val = strings.TrimSpace(val)
				if val == "" || strings.EqualFold(val, pid) {
					if strings.EqualFold(val, pid) {
						changed = true
					}
					continue
				}
				filtered = append(filtered, val)
			}
			if changed {
				doc[field] = filtered
			}
		}
		if changed {
			if encoded, err := json.Marshal(doc); err == nil {
				_, _ = s.db.Exec(`UPDATE integration_settings SET config_json = ?, updated_at = ? WHERE id = ?`, string(encoded), nowValue, settingID)
			}
		}
	}
}

func (s *coreConfigStore) cleanupDeletedPersonaAssets(personaID string) {
	pid := strings.TrimSpace(personaID)
	if s == nil || s.db == nil || pid == "" {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if s.tableExists("companion_persona_voices") {
		_, _ = s.db.Exec(`DELETE FROM companion_persona_voices WHERE persona_id = ?`, pid)
	}
	if s.tableExists("persona_runtime_profiles") {
		_, _ = s.db.Exec(`DELETE FROM persona_runtime_profiles WHERE persona_id = ?`, pid)
	}
	if s.tableExists("persona_stickers") {
		_, _ = s.db.Exec(`DELETE FROM persona_stickers WHERE persona_id = ?`, pid)
	}
	s.removePersonaFromTTSAllowlist(pid, now)

	// Reassign any agent_instances pointing to the deleted persona to a fallback persona.
	var fallbackPID string
	_ = s.db.QueryRow(`SELECT id FROM personas WHERE namespace = 'default' ORDER BY CASE WHEN id = 'xiaoman' THEN 0 ELSE 1 END, created_at ASC LIMIT 1`).Scan(&fallbackPID)
	if strings.TrimSpace(fallbackPID) != "" {
		_, _ = s.db.Exec(`UPDATE agent_instances SET persona_id = ?, updated_at = ? WHERE persona_id = ?`, fallbackPID, now, pid)
	}
}

func (s *coreConfigStore) ttsAllowlistStatus() (map[string]bool, bool) {
	allowed := map[string]bool{}
	if s == nil || s.db == nil {
		return allowed, true
	}
	var pool []string
	var foundPool bool
	for _, settingID := range []string{"grok_policy", "voice_policy"} {
		var rawCfg string
		if s.readOrPrimaryDB().QueryRow(`SELECT config_json FROM integration_settings WHERE id = ?`, settingID).Scan(&rawCfg) != nil || strings.TrimSpace(rawCfg) == "" {
			continue
		}
		var doc struct {
			TTSPersonaIDs []string `json:"ttsPersonaIds"`
			PersonaIDs    []string `json:"personaIds"`
		}
		if json.Unmarshal([]byte(rawCfg), &doc) != nil {
			continue
		}
		cand := doc.TTSPersonaIDs
		if len(cand) == 0 {
			cand = doc.PersonaIDs
		}
		if len(cand) > 0 {
			pool = cand
			foundPool = true
		}
	}
	if !foundPool || len(pool) == 0 {
		return allowed, true
	}
	wildcard := false
	for _, raw := range pool {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "*" {
			wildcard = true
			continue
		}
		if id != "" {
			allowed[id] = true
		}
	}
	return allowed, wildcard
}

func (s *coreConfigStore) listPersonaReadiness(namespace string) ([]personaReadinessItem, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return nil, err
	}
	page, err := s.listPersonas(ns, 200, 0)
	if err != nil {
		return nil, err
	}
	savedVoices, _ := s.listPersonaVoiceSettings()
	allowSet, wildcardTTS := s.ttsAllowlistStatus()
	hasStickers := s.tableExists("persona_stickers")
	hasPresetPhotos := s.tableExists("persona_preset_photos")
	hasPresetVideos := s.tableExists("persona_preset_videos")
	hasPresetSongs := s.tableExists("persona_preset_songs")
	hasWorldbookLinks := s.tableExists("persona_worldbook_links")

	items := make([]personaReadinessItem, 0, len(page.Items))
	for _, p := range page.Items {
		pid := strings.TrimSpace(p.ID)
		hasPrompt := strings.TrimSpace(p.Description) != "" ||
			strings.TrimSpace(p.Personality) != "" ||
			strings.TrimSpace(p.SystemPrompt) != ""

		var rpCount int
		_ = s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM persona_runtime_profiles WHERE persona_id = ?`, pid).Scan(&rpCount)
		hasRuntimeProfile := rpCount > 0

		var idRefCount, totalRefCount int
		_ = s.readOrPrimaryDB().QueryRow(`
			SELECT COALESCE(SUM(CASE WHEN r.enabled = 1 AND r.media_type = 'image' AND r.category = 'identity' THEN 1 ELSE 0 END), 0),
			       COALESCE(SUM(CASE WHEN r.enabled = 1 THEN 1 ELSE 0 END), 0)
			FROM persona_appearance_libraries pal
			JOIN appearance_libraries l ON l.id = pal.library_id AND l.enabled = 1
			LEFT JOIN appearance_library_references r ON r.library_id = l.id
			WHERE pal.persona_id = ?
		`, pid).Scan(&idRefCount, &totalRefCount)
		hasPrimaryRef := idRefCount > 0

		prof := voice.DefaultPersonaVoiceProfile(pid)
		voiceEngine := ""
		voiceID := ""
		gemVoice := prof.GeminiVoice
		fishVoice := prof.FishVoice
		grokVoice := prof.GrokVoice
		stylePrompt := prof.GeminiStyleHint
		if saved, ok := savedVoices[pid]; ok {
			voiceEngine = saved.Engine
			voiceID = saved.VoiceID
			gemVoice = firstNonEmpty(strings.TrimSpace(saved.GeminiVoice), gemVoice)
			fishVoice = firstNonEmpty(strings.TrimSpace(saved.FishVoice), fishVoice)
			grokVoice = firstNonEmpty(strings.TrimSpace(saved.GrokVoice), grokVoice)
			stylePrompt = firstNonEmpty(strings.TrimSpace(saved.StylePrompt), stylePrompt)
		}
		inAllowlist := wildcardTTS || allowSet[strings.ToLower(pid)]
		voiceReady := voiceEngine != "" && gemVoice != "" && fishVoice != "" && inAllowlist

		var sharedIDs []string
		if hasWorldbookLinks {
			sharedIDs, _ = s.listPersonaLinkedWorldbookIDs(pid)
		}
		if sharedIDs == nil {
			sharedIDs = []string{}
		}
		wbMode := "independent"
		if len(sharedIDs) > 0 {
			wbMode = "shared"
		}

		var ownWBCount, sampleCount, traitCount, stickerCount, presetPhotoCount, presetVideoCount, presetSongCount, avatarStateCount int
		_ = s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM worldbook_entries WHERE persona_id = ? AND enabled = 1`, pid).Scan(&ownWBCount)
		_ = s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM persona_samples WHERE persona_id = ? AND enabled = 1`, pid).Scan(&sampleCount)
		_ = s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM persona_traits WHERE persona_id = ? AND enabled = 1`, pid).Scan(&traitCount)
		if hasStickers {
			_ = s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM persona_stickers WHERE persona_id = ? AND enabled = 1`, pid).Scan(&stickerCount)
		}
		if hasPresetPhotos {
			_ = s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM persona_preset_photos WHERE persona_id = ? AND enabled = 1`, pid).Scan(&presetPhotoCount)
		}
		if hasPresetVideos {
			_ = s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM persona_preset_videos WHERE persona_id = ? AND enabled = 1`, pid).Scan(&presetVideoCount)
		}
		if hasPresetSongs {
			_ = s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM persona_preset_songs WHERE persona_id = ? AND enabled = 1`, pid).Scan(&presetSongCount)
		}
		if strings.TrimSpace(s.mediaDir) != "" {
			if entries, err := os.ReadDir(filepath.Join(s.mediaDir, "avatars", pid, "states")); err == nil {
				seenSlots := map[string]bool{}
				for _, entry := range entries {
					if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
						continue
					}
					ext := strings.ToLower(filepath.Ext(entry.Name()))
					if validStateMediaExts[ext] == "" {
						continue
					}
					slot, _ := inferAvatarSlotFromFilename(entry.Name())
					if slot == "" {
						slot = strings.TrimSuffix(strings.ToLower(entry.Name()), ext)
					}
					seenSlots[slot] = true
				}
				avatarStateCount = len(seenSlots)
			}
		}

		hasRichAssets := ownWBCount > 0 || len(sharedIDs) > 0 || sampleCount > 0 || traitCount > 0

		score := 0
		missing := []string{}
		if hasPrompt {
			score++
		} else {
			missing = append(missing, "缺少人设或系统提示词")
		}
		if hasRuntimeProfile {
			score++
		} else {
			missing = append(missing, "未初始化运行档案")
		}
		if hasPrimaryRef {
			score++
		} else {
			missing = append(missing, "缺身份主参考图（无法生图/合影，可上传或用头像初始化）")
		}
		if voiceReady {
			score++
		} else if !inAllowlist {
			missing = append(missing, "未加入语音白名单（群聊可能静音）")
		} else {
			missing = append(missing, "音色未完成跨引擎绑定")
		}
		if hasRichAssets {
			score++
		} else {
			missing = append(missing, "缺背景词条、人格特质或对话样本")
		}
		if stickerCount == 0 {
			missing = append(missing, "暂无专属表情包（0张）")
		}

		items = append(items, personaReadinessItem{
			PersonaID:           pid,
			Name:                p.Name,
			Namespace:           p.Namespace,
			ReadyScore:          score,
			MaxScore:            5,
			HasPrompt:           hasPrompt,
			HasRuntimeProfile:   hasRuntimeProfile,
			HasPrimaryReference: hasPrimaryRef,
			ReferenceCount:      totalRefCount,
			VoiceReady:          voiceReady,
			VoiceEngine:         firstNonEmpty(voiceEngine, "fish"),
			VoiceID:             firstNonEmpty(voiceID, fishVoice, gemVoice),
			GeminiVoice:         gemVoice,
			FishVoice:           fishVoice,
			GrokVoice:           grokVoice,
			StylePrompt:         stylePrompt,
			InTTSAllowlist:      inAllowlist,
			WorldbookMode:       wbMode,
			SharedWorldbookIDs:  sharedIDs,
			OwnWorldbookCount:   ownWBCount,
			StickerCount:        stickerCount,
			PresetPhotoCount:    presetPhotoCount,
			PresetVideoCount:    presetVideoCount,
			PresetSongCount:     presetSongCount,
			AvatarStateCount:    avatarStateCount,
			SampleCount:         sampleCount,
			TraitCount:          traitCount,
			MissingHints:        missing,
		})
	}
	return items, nil
}

func (s *coreConfigStore) handlePersonaReadinessRequest(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
	}
	namespace, err := normalizeCoreNamespace(r.URL.Query().Get("namespace"))
	if err != nil {
		return err
	}
	items, err := s.listPersonaReadiness(namespace)
	if err != nil {
		return err
	}
	byID := make(map[string]personaReadinessItem, len(items))
	for _, it := range items {
		byID[it.PersonaID] = it
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"items": items,
		"total": len(items),
		"byId":  byID,
	}})
	return nil
}

func ensurePersonaWorkshopLinkSync(s *coreConfigStore, ns, pid string, ids *[]string) {
	if s == nil || ids == nil {
		return
	}
	if _, err := s.setPersonaWorldbookLinks(ns, pid, *ids); err != nil {
		_ = fmt.Errorf("sync workshop shared worldbooks for %s: %w", pid, err)
	}
}
