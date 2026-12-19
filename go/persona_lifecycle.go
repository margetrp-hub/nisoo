package main

import (
	"encoding/base64"
	"encoding/json"
	"log"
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
	encoded := strings.TrimSpace(trimmed[comma+1:])
	if encoded == "" || base64.StdEncoding.DecodedLen(len(encoded)) > maxPersonaReferenceImageBytes+3 {
		return nil, "", "", false
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data) > maxPersonaReferenceImageBytes {
		return nil, "", "", false
	}
	detected := http.DetectContentType(data)
	switch detected {
	case "image/png":
		mimeType, ext = "image/png", ".png"
	case "image/jpeg":
		mimeType, ext = "image/jpeg", ".jpg"
	case "image/webp":
		mimeType, ext = "image/webp", ".webp"
	default:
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
			fieldChanged := false
			filtered := make([]string, 0, len(arr))
			for _, item := range arr {
				val, _ := item.(string)
				val = strings.TrimSpace(val)
				if val == "" || strings.EqualFold(val, pid) {
					if strings.EqualFold(val, pid) {
						fieldChanged = true
					}
					continue
				}
				filtered = append(filtered, val)
			}
			if fieldChanged {
				doc[field] = filtered
				changed = true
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
	hasVoices := s.tableExists("companion_persona_voices")
	hasProfiles := s.tableExists("persona_runtime_profiles")
	hasStickers := s.tableExists("persona_stickers")
	hasPhotos := s.tableExists("persona_preset_photos")
	hasVideos := s.tableExists("persona_preset_videos")
	hasSongs := s.tableExists("persona_preset_songs")

	type mediaRef struct {
		table string
		name  string
	}
	var candidateFiles []mediaRef
	collectStorage := func(table string) {
		rows, err := s.readOrPrimaryDB().Query(`SELECT storage_name FROM `+table+` WHERE persona_id = ?`, pid)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if rows.Scan(&name) == nil && strings.TrimSpace(name) != "" {
				candidateFiles = append(candidateFiles, mediaRef{table: table, name: filepath.Base(strings.TrimSpace(name))})
			}
		}
	}
	if hasStickers {
		collectStorage("persona_stickers")
	}
	if hasPhotos {
		collectStorage("persona_preset_photos")
	}
	if hasVideos {
		collectStorage("persona_preset_videos")
	}
	if hasSongs {
		collectStorage("persona_preset_songs")
	}

	if tx, err := s.db.Begin(); err == nil {
		if hasVoices {
			_, _ = tx.Exec(`DELETE FROM companion_persona_voices WHERE persona_id = ?`, pid)
		}
		if hasProfiles {
			_, _ = tx.Exec(`DELETE FROM persona_runtime_profiles WHERE persona_id = ?`, pid)
		}
		if hasStickers {
			_, _ = tx.Exec(`DELETE FROM persona_stickers WHERE persona_id = ?`, pid)
		}
		if hasPhotos {
			_, _ = tx.Exec(`DELETE FROM persona_preset_photos WHERE persona_id = ?`, pid)
		}
		if hasVideos {
			_, _ = tx.Exec(`DELETE FROM persona_preset_videos WHERE persona_id = ?`, pid)
		}
		if hasSongs {
			_, _ = tx.Exec(`DELETE FROM persona_preset_songs WHERE persona_id = ?`, pid)
		}
		var fallbackPID string
		_ = tx.QueryRow(`SELECT id FROM personas WHERE namespace = 'default' ORDER BY CASE WHEN id = 'xiaoman' THEN 0 ELSE 1 END, created_at ASC LIMIT 1`).Scan(&fallbackPID)
		if strings.TrimSpace(fallbackPID) != "" {
			_, _ = tx.Exec(`UPDATE agent_instances SET persona_id = ?, updated_at = ? WHERE persona_id = ?`, fallbackPID, now, pid)
		}
		_ = tx.Commit()
	}
	s.removePersonaFromTTSAllowlist(pid, now)

	// Remove now-unreferenced media files & persona avatar directory on disk.
	if strings.TrimSpace(s.mediaDir) != "" {
		seen := make(map[string]struct{}, len(candidateFiles))
		for _, item := range candidateFiles {
			if item.name == "" || item.name == "." || item.name == ".." {
				continue
			}
			key := item.table + "\x00" + item.name
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			var refs int
			if s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM `+item.table+` WHERE storage_name = ?`, item.name).Scan(&refs) == nil && refs == 0 {
				_ = os.Remove(filepath.Join(s.mediaDir, item.name))
			}
		}
		if safePID, ok := sanitizeAvatarPersonaID(pid); ok {
			_ = os.RemoveAll(filepath.Join(s.mediaDir, "avatars", safePID))
		}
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
			TTSPersonaIDs *[]string `json:"ttsPersonaIds"`
			PersonaIDs    *[]string `json:"personaIds"`
		}
		if json.Unmarshal([]byte(rawCfg), &doc) != nil {
			continue
		}
		if doc.TTSPersonaIDs != nil {
			pool = *doc.TTSPersonaIDs
			foundPool = true
		} else if doc.PersonaIDs != nil {
			pool = *doc.PersonaIDs
			foundPool = true
		}
	}
	if !foundPool {
		return allowed, true
	}
	if len(pool) == 0 {
		return allowed, false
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
	db := s.readOrPrimaryDB()
	type personaMeta struct {
		id, name, namespace, desc, personality, systemPrompt string
	}
	rows, err := db.Query(`
		SELECT id, name, namespace, description, personality, system_prompt
		FROM personas
		WHERE namespace = ?
		ORDER BY name, id
		LIMIT 200
	`, ns)
	if err != nil {
		return nil, err
	}
	personas := make([]personaMeta, 0, 16)
	for rows.Next() {
		var p personaMeta
		if scanErr := rows.Scan(&p.id, &p.name, &p.namespace, &p.desc, &p.personality, &p.systemPrompt); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		personas = append(personas, p)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	savedVoices, _ := s.listPersonaVoiceSettings()
	allowSet, wildcardTTS := s.ttsAllowlistStatus()
	hasStickers := s.tableExists("persona_stickers")
	hasPresetPhotos := s.tableExists("persona_preset_photos")
	hasPresetVideos := s.tableExists("persona_preset_videos")
	hasPresetSongs := s.tableExists("persona_preset_songs")
	hasWorldbookLinks := s.tableExists("persona_worldbook_links")

	queryCountMap := func(query string) map[string]int {
		out := map[string]int{}
		r, qErr := db.Query(query)
		if qErr != nil {
			return out
		}
		defer r.Close()
		for r.Next() {
			var id string
			var cnt int
			if r.Scan(&id, &cnt) == nil {
				out[strings.TrimSpace(id)] = cnt
			}
		}
		return out
	}

	runtimeProfileCounts := queryCountMap(`SELECT persona_id, count(*) FROM persona_runtime_profiles GROUP BY persona_id`)
	ownWBCounts := queryCountMap(`SELECT persona_id, count(*) FROM worldbook_entries WHERE enabled = 1 GROUP BY persona_id`)
	sampleCounts := queryCountMap(`SELECT persona_id, count(*) FROM persona_samples WHERE enabled = 1 GROUP BY persona_id`)
	traitCounts := queryCountMap(`SELECT persona_id, count(*) FROM persona_traits WHERE enabled = 1 GROUP BY persona_id`)
	var stickerCounts, presetPhotoCounts, presetVideoCounts, presetSongCounts map[string]int
	if hasStickers {
		stickerCounts = queryCountMap(`SELECT persona_id, count(*) FROM persona_stickers WHERE enabled = 1 GROUP BY persona_id`)
	}
	if hasPresetPhotos {
		presetPhotoCounts = queryCountMap(`SELECT persona_id, count(*) FROM persona_preset_photos WHERE enabled = 1 GROUP BY persona_id`)
	}
	if hasPresetVideos {
		presetVideoCounts = queryCountMap(`SELECT persona_id, count(*) FROM persona_preset_videos WHERE enabled = 1 GROUP BY persona_id`)
	}
	if hasPresetSongs {
		presetSongCounts = queryCountMap(`SELECT persona_id, count(*) FROM persona_preset_songs WHERE enabled = 1 GROUP BY persona_id`)
	}

	type refCounts struct{ identity, total int }
	refCountByPersona := map[string]refCounts{}
	if r, qErr := db.Query(`
		SELECT pal.persona_id,
		       COALESCE(SUM(CASE WHEN r.enabled = 1 AND r.media_type = 'image' AND r.category = 'identity' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN r.enabled = 1 THEN 1 ELSE 0 END), 0)
		FROM persona_appearance_libraries pal
		JOIN appearance_libraries l ON l.id = pal.library_id AND l.enabled = 1
		LEFT JOIN appearance_library_references r ON r.library_id = l.id
		GROUP BY pal.persona_id
	`); qErr == nil {
		for r.Next() {
			var id string
			var rc refCounts
			if r.Scan(&id, &rc.identity, &rc.total) == nil {
				refCountByPersona[strings.TrimSpace(id)] = rc
			}
		}
		_ = r.Close()
	}

	sharedWBByPersona := map[string][]string{}
	if hasWorldbookLinks {
		if r, qErr := db.Query(`SELECT persona_id, worldbook_id FROM persona_worldbook_links ORDER BY persona_id, worldbook_id`); qErr == nil {
			for r.Next() {
				var pid, wid string
				if r.Scan(&pid, &wid) == nil && strings.TrimSpace(wid) != "" {
					pid = strings.TrimSpace(pid)
					sharedWBByPersona[pid] = append(sharedWBByPersona[pid], strings.TrimSpace(wid))
				}
			}
			_ = r.Close()
		}
	}

	items := make([]personaReadinessItem, 0, len(personas))
	for _, p := range personas {
		pid := strings.TrimSpace(p.id)
		hasPrompt := strings.TrimSpace(p.desc) != "" ||
			strings.TrimSpace(p.personality) != "" ||
			strings.TrimSpace(p.systemPrompt) != ""

		hasRuntimeProfile := runtimeProfileCounts[pid] > 0
		rc := refCountByPersona[pid]
		hasPrimaryRef := rc.identity > 0
		totalRefCount := rc.total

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

		sharedIDs := sharedWBByPersona[pid]
		if sharedIDs == nil {
			sharedIDs = []string{}
		}
		wbMode := "independent"
		if len(sharedIDs) > 0 {
			wbMode = "shared"
		}

		ownWBCount := ownWBCounts[pid]
		sampleCount := sampleCounts[pid]
		traitCount := traitCounts[pid]
		stickerCount := stickerCounts[pid]
		presetPhotoCount := presetPhotoCounts[pid]
		presetVideoCount := presetVideoCounts[pid]
		presetSongCount := presetSongCounts[pid]
		avatarStateCount := 0
		if safePID, ok := sanitizeAvatarPersonaID(pid); strings.TrimSpace(s.mediaDir) != "" && ok {
			if entries, err := os.ReadDir(filepath.Join(s.mediaDir, "avatars", safePID, "states")); err == nil {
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
			Name:                p.name,
			Namespace:           p.namespace,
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
		log.Printf("sync workshop shared worldbooks for %s: %v", pid, err)
	}
}
