// Nisoo Core — Author: ohlao

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxPresetVideoBytes          = 64 * 1024 * 1024
	defaultPresetVideoRecentSpan = 30 * time.Minute
)

type personaPresetVideoRecord struct {
	ID          string   `json:"id"`
	PersonaID   string   `json:"personaId"`
	Title       string   `json:"title"`
	Scene       string   `json:"scene"`
	Triggers    []string `json:"triggers"`
	Tags        []string `json:"tags"`
	StorageName string   `json:"storageName"`
	ContentURL  string   `json:"contentUrl"`
	MimeType    string   `json:"mimeType"`
	Caption     string   `json:"caption"`
	Source      string   `json:"source"`
	UsageCount  int      `json:"usageCount"`
	Enabled     bool     `json:"enabled"`
	CreatedAt   string   `json:"createdAt"`
}

var (
	presetVideoSafeIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,79}$`)
	presetVideoFilePattern   = regexp.MustCompile(`(?i)^[A-Za-z0-9][A-Za-z0-9_.-]{0,95}\.(?:mp4|mov|webm)$`)
	presetVideoBrowseRe      = regexp.MustCompile(`(?i)(?:常用|招牌|经典|代表作|库存|备好|预存|展示|变装|出场).{0,8}(?:视频|短片|大片)|(?:视频|短片|大片).{0,6}(?:片库|合集|存货|看看)`)
	presetVideoRequestCueRe  = regexp.MustCompile(`(?i)(?:发|来|看|放|播|给|丢|整|点|要|看看).{0,14}(?:视频|短片|大片)|(?:视频|短片|大片)`)
)

func presetVideoMimeFromExt(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	default:
		return "video/mp4"
	}
}

func validatePresetVideoStorageName(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" || strings.ContainsAny(clean, `/\`) || strings.Contains(clean, "..") || !presetVideoFilePattern.MatchString(clean) {
		return "", coreInvalid("invalid preset video storageName")
	}
	return clean, nil
}

func verifyPresetVideoFileInRoot(root *os.Root, storageName string) (string, string, bool) {
	if root == nil {
		return "", "", false
	}
	cleanName, err := validatePresetVideoStorageName(storageName)
	if err != nil {
		return "", "", false
	}
	info, err := root.Stat(cleanName)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxPresetVideoBytes {
		return "", "", false
	}
	return cleanName, presetVideoMimeFromExt(filepath.Ext(cleanName)), true
}

func (a *AgentRuntime) verifyPresetVideoFile(storageName string) (string, string, bool) {
	if a == nil || strings.TrimSpace(a.mediaDir) == "" {
		return "", "", false
	}
	root, err := os.OpenRoot(a.mediaDir)
	if err != nil {
		return "", "", false
	}
	defer root.Close()
	return verifyPresetVideoFileInRoot(root, storageName)
}

func (s *coreConfigStore) listPersonaPresetVideos(personaID string) ([]personaPresetVideoRecord, error) {
	return s.listPersonaPresetVideosFilter(personaID, false)
}

func (s *coreConfigStore) listEnabledPersonaPresetVideos(personaID string) ([]personaPresetVideoRecord, error) {
	return s.listPersonaPresetVideosFilter(personaID, true)
}

func (s *coreConfigStore) listPersonaPresetVideosFilter(personaID string, enabledOnly bool) ([]personaPresetVideoRecord, error) {
	if s == nil || s.db == nil {
		return []personaPresetVideoRecord{}, nil
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	query := `SELECT id, persona_id, title, scene, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at
		FROM persona_preset_videos WHERE 1=1`
	var args []any
	if enabledOnly {
		query += ` AND enabled = 1`
	}
	if pid := strings.TrimSpace(personaID); pid != "" {
		query += ` AND (persona_id = ? OR persona_id = '*')`
		args = append(args, pid)
	}
	query += ` ORDER BY usage_count ASC, created_at DESC LIMIT 200`
	rows, err := s.readOrPrimaryDB().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []personaPresetVideoRecord{}
	for rows.Next() {
		var rec personaPresetVideoRecord
		var triggersRaw, tagsRaw string
		var enabledInt int
		if rows.Scan(
			&rec.ID, &rec.PersonaID, &rec.Title, &rec.Scene, &triggersRaw, &tagsRaw,
			&rec.StorageName, &rec.MimeType, &rec.Caption, &rec.Source, &rec.UsageCount, &enabledInt, &rec.CreatedAt,
		) == nil {
			rec.Triggers = decodeJSONStringList(triggersRaw)
			rec.Tags = decodeJSONStringList(tagsRaw)
			rec.ContentURL = companionMediaContentURL(rec.StorageName)
			rec.Enabled = enabledInt == 1
			out = append(out, rec)
		}
	}
	return out, rows.Err()
}

func (s *coreConfigStore) upsertPersonaPresetVideo(rec personaPresetVideoRecord) (personaPresetVideoRecord, error) {
	if s == nil || s.db == nil {
		return personaPresetVideoRecord{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return personaPresetVideoRecord{}, err
	}
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		var err error
		id, err = randomID("pvid")
		if err != nil {
			return personaPresetVideoRecord{}, err
		}
	} else if !presetVideoSafeIDPattern.MatchString(id) {
		return personaPresetVideoRecord{}, coreInvalid("invalid preset video id format")
	}
	pid := strings.TrimSpace(rec.PersonaID)
	if pid == "" {
		pid = "*"
	}
	storageName, err := validatePresetVideoStorageName(rec.StorageName)
	if err != nil {
		return personaPresetVideoRecord{}, err
	}
	mimeType := strings.TrimSpace(rec.MimeType)
	if mimeType == "" {
		mimeType = presetVideoMimeFromExt(filepath.Ext(storageName))
	}
	scene := strings.TrimSpace(rec.Scene)
	if scene == "" {
		scene = "showcase"
	}
	source := strings.TrimSpace(rec.Source)
	if source == "" {
		source = "curated"
	}
	triggers := normalizeStringSlice(rec.Triggers, 24, 32)
	tags := normalizeStringSlice(rec.Tags, 24, 32)
	triggersJSON, _ := json.Marshal(triggers)
	tagsJSON, _ := json.Marshal(tags)
	now := firstNonEmpty(strings.TrimSpace(rec.CreatedAt), companionNowISO())
	enabled := 1
	if !rec.Enabled && rec.ID != "" && rec.CreatedAt != "" {
		enabled = 0
	}
	if _, err := s.db.Exec(`
		INSERT INTO persona_preset_videos (
			id, persona_id, title, scene, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			persona_id = excluded.persona_id,
			title = excluded.title,
			scene = excluded.scene,
			triggers_json = excluded.triggers_json,
			tags_json = excluded.tags_json,
			storage_name = excluded.storage_name,
			mime_type = excluded.mime_type,
			caption = excluded.caption,
			source = excluded.source,
			enabled = excluded.enabled
	`, id, pid, truncateRunes(strings.TrimSpace(rec.Title), 100), truncateRunes(scene, 40),
		string(triggersJSON), string(tagsJSON), storageName, mimeType,
		truncateRunes(strings.TrimSpace(rec.Caption), 300), source, rec.UsageCount, enabled, now); err != nil {
		return personaPresetVideoRecord{}, err
	}
	return personaPresetVideoRecord{
		ID:          id,
		PersonaID:   pid,
		Title:       truncateRunes(strings.TrimSpace(rec.Title), 100),
		Scene:       truncateRunes(scene, 40),
		Triggers:    triggers,
		Tags:        tags,
		StorageName: storageName,
		ContentURL:  companionMediaContentURL(storageName),
		MimeType:    mimeType,
		Caption:     truncateRunes(strings.TrimSpace(rec.Caption), 300),
		Source:      source,
		UsageCount:  rec.UsageCount,
		Enabled:     enabled == 1,
		CreatedAt:   now,
	}, nil
}

func (s *coreConfigStore) incrementPresetVideoUsage(id string) {
	if s == nil || s.db == nil || strings.TrimSpace(id) == "" {
		return
	}
	_, _ = s.db.Exec(`UPDATE persona_preset_videos SET usage_count = usage_count + 1 WHERE id = ?`, strings.TrimSpace(id))
}

func (a *AgentRuntime) recordRecentPresetVideoUse(conversationRef, videoID string, now time.Time) {
	if a == nil || strings.TrimSpace(videoID) == "" {
		return
	}
	key := firstNonEmpty(strings.TrimSpace(conversationRef), "_default_preset_video")
	cutoff := now.Add(-defaultPresetVideoRecentSpan)
	a.presetVideoMu.Lock()
	defer a.presetVideoMu.Unlock()
	if a.presetVideoRecent == nil {
		a.presetVideoRecent = map[string][]recentStickerUse{}
	}
	kept := make([]recentStickerUse, 0, 8)
	for _, item := range a.presetVideoRecent[key] {
		if !item.At.Before(cutoff) && item.ID != videoID {
			kept = append(kept, item)
		}
	}
	kept = append(kept, recentStickerUse{ID: videoID, At: now})
	if len(kept) > 16 {
		kept = kept[len(kept)-16:]
	}
	a.presetVideoRecent[key] = kept
}

func (a *AgentRuntime) recentlyUsedPresetVideoSet(conversationRef string, now time.Time) map[string]bool {
	out := map[string]bool{}
	if a == nil {
		return out
	}
	key := firstNonEmpty(strings.TrimSpace(conversationRef), "_default_preset_video")
	cutoff := now.Add(-defaultPresetVideoRecentSpan)
	a.presetVideoMu.Lock()
	defer a.presetVideoMu.Unlock()
	for _, item := range a.presetVideoRecent[key] {
		if !item.At.Before(cutoff) {
			out[item.ID] = true
		}
	}
	return out
}

func targetPersonaForPresetVideo(message, fallbackPersonaID string) string {
	return (&AgentRuntime{}).resolveAuthorizedPeerTargetPersona("", message, fallbackPersonaID)
}

func (a *AgentRuntime) tryServePresetVideo(
	ctx context.Context,
	run runRecord,
	message string,
	fallbackOnly bool,
) (agentReply, bool) {
	if a == nil || a.configStore == nil || strings.TrimSpace(a.mediaDir) == "" {
		return agentReply{}, false
	}
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return agentReply{}, false
	}
	lowerMsg := strings.ToLower(trimmed)
	for _, marker := range videoExplanationMarkers {
		if strings.Contains(lowerMsg, marker) {
			return agentReply{}, false
		}
	}

	browseRequested := presetVideoBrowseRe.MatchString(trimmed)
	hasVideoCue := browseRequested || presetVideoRequestCueRe.MatchString(trimmed)
	if !fallbackOnly && !hasVideoCue {
		return agentReply{}, false
	}

	targetPersona := a.resolveAuthorizedPeerTargetPersona(run.PersonaID, trimmed, run.PersonaID)
	if targetPersona == "" {
		if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
			targetPersona = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}

	items, err := a.configStore.listEnabledPersonaPresetVideos(targetPersona)
	if err != nil || len(items) == 0 {
		return agentReply{}, false
	}

	now := time.Now().UTC()
	recentScopeKey := scopedMediaKey(run, targetPersona, "_default_preset_video")
	recentUsed := a.recentlyUsedPresetVideoSet(recentScopeKey, now)

	semInputs := make([]semanticCatalogScoreInput, 0, len(items))
	for _, item := range items {
		if !item.Enabled {
			continue
		}
		semText := strings.TrimSpace(item.Title + " " + item.Scene + " " + strings.Join(item.Tags, " ") + " " + strings.Join(item.Triggers, " "))
		if semText != "" {
			semInputs = append(semInputs, semanticCatalogScoreInput{ID: item.ID, Text: semText})
		}
	}
	semanticScores, semOK := a.scoreCatalogItemsWithEmbeddings(ctx, "preset_video", trimmed, semInputs)

	type candidateMatch struct {
		rec      personaPresetVideoRecord
		fileName string
		mimeType string
		score    int
		matched  bool
	}
	mediaRoot, rootErr := os.OpenRoot(a.mediaDir)
	if rootErr != nil {
		return agentReply{}, false
	}
	defer mediaRoot.Close()

	var best *candidateMatch
	chibiRequested := presetPhotoChibiCueRe.MatchString(trimmed)
	for _, item := range items {
		if !item.Enabled {
			continue
		}
		if chibiRequested {
			itemDescription := item.Title + " " + item.Scene + " " + strings.Join(item.Tags, " ") + " " + strings.Join(item.Triggers, " ")
			if !presetPhotoChibiCueRe.MatchString(itemDescription) {
				continue
			}
		}
		if isIsolatedSoloPersonaID(targetPersona) && item.PersonaID == "*" {
			continue
		}
		cleanName, mimeType, ok := verifyPresetVideoFileInRoot(mediaRoot, item.StorageName)
		if !ok {
			continue
		}
		score := 0
		matched := false
		if targetPersona != "" && strings.EqualFold(item.PersonaID, targetPersona) {
			score += 200
		}
		for _, trig := range item.Triggers {
			t := strings.ToLower(strings.TrimSpace(trig))
			if t != "" && strings.Contains(lowerMsg, t) {
				score += 100 + len([]rune(t))
				matched = true
			}
		}
		for _, tag := range item.Tags {
			t := strings.ToLower(strings.TrimSpace(tag))
			if t != "" && strings.Contains(lowerMsg, t) {
				score += 35
				matched = true
			}
		}
		if title := strings.ToLower(strings.TrimSpace(item.Title)); title != "" && strings.Contains(lowerMsg, title) {
			score += 60
			matched = true
		}
		if semOK {
			if sim, ok := semanticScores[item.ID]; ok {
				if sim >= 0.45 {
					score += int((sim - 0.45) * 180)
				}
				if sim >= 0.72 {
					matched = true
				}
			}
		}
		if browseRequested {
			score += 15
			matched = true
		}
		if !fallbackOnly && !matched {
			continue
		}
		if recentUsed[item.ID] {
			score -= 120
		}
		score -= min(item.UsageCount, 20)
		if best == nil || score > best.score {
			best = &candidateMatch{
				rec:      item,
				fileName: cleanName,
				mimeType: mimeType,
				score:    score,
				matched:  matched,
			}
		}
	}
	if best == nil {
		return agentReply{}, false
	}

	a.recordRecentPresetVideoUse(recentScopeKey, best.rec.ID, now)
	a.configStore.incrementPresetVideoUsage(best.rec.ID)

	replyText := strings.TrimSpace(best.rec.Caption)
	if replyText == "" {
		replyText = a.personaFixedReply(ctx, run, "video-completion", []string{"成片到了，看看这段。"})
	}
	if fallbackOnly && strings.TrimSpace(best.rec.Caption) == "" {
		replyText = "这会儿实时视频线路没空档，先发你一段我备好的成品：" + replyText
	}
	return agentReply{
		Text: replyText,
		Attachments: []agentAttachment{{
			Kind:      "video",
			LocalPath: mediaMountRoot + "/" + best.fileName,
			Name:      best.fileName,
			MimeType:  best.mimeType,
		}},
	}, true
}

func (a *AgentRuntime) handlePresetVideosAPI(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil {
		return errors.New("configuration store is unavailable")
	}
	if path == "/api/v1/preset-videos" {
		switch r.Method {
		case http.MethodGet:
			items, err := a.configStore.listPersonaPresetVideos(r.URL.Query().Get("personaId"))
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
			return nil
		case http.MethodPost:
			if strings.TrimSpace(a.mediaDir) == "" {
				return coreInvalid("media directory is not configured")
			}
			ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
			if strings.HasPrefix(ct, "multipart/form-data") {
				r.Body = http.MaxBytesReader(w, r.Body, maxPresetVideoBytes+1024*1024)
				if err := r.ParseMultipartForm(8 * 1024 * 1024); err != nil {
					return coreInvalid("failed to parse preset video upload: " + err.Error())
				}
				if r.MultipartForm != nil {
					defer r.MultipartForm.RemoveAll()
				}
				file, header, err := r.FormFile("file")
				if err != nil {
					return coreInvalid("file field is required")
				}
				defer file.Close()
				ext := strings.ToLower(filepath.Ext(strings.TrimSpace(header.Filename)))
				if ext != ".mp4" && ext != ".mov" && ext != ".webm" {
					return coreInvalid("only .mp4, .mov, or .webm files are supported")
				}
				rawID := strings.TrimSpace(r.FormValue("id"))
				baseID := rawID
				if baseID == "" {
					baseID, err = randomID("pvid")
					if err != nil {
						return err
					}
				} else if !presetVideoSafeIDPattern.MatchString(baseID) {
					return coreInvalid("invalid preset video id format")
				}
				storageName := baseID + ext
				// Stream video upload to a temp file and atomically rename instead of buffering 64 MiB in RAM.
				if err := os.MkdirAll(a.mediaDir, 0o700); err != nil {
					return err
				}
				tmpFile, err := os.CreateTemp(a.mediaDir, ".pvid-*.tmp")
				if err != nil {
					return err
				}
				tmpPath := tmpFile.Name()
				written, copyErr := io.Copy(tmpFile, io.LimitReader(file, maxPresetVideoBytes+1))
				chmodErr := tmpFile.Chmod(0o600)
				closeErr := tmpFile.Close()
				if copyErr != nil || written == 0 || written > maxPresetVideoBytes {
					_ = os.Remove(tmpPath)
					return coreInvalid("preset video file is empty or exceeds 64MB limit")
				}
				if chmodErr != nil {
					_ = os.Remove(tmpPath)
					return chmodErr
				}
				if closeErr != nil {
					_ = os.Remove(tmpPath)
					return closeErr
				}
				if err := os.Rename(tmpPath, filepath.Join(a.mediaDir, storageName)); err != nil {
					_ = os.Remove(tmpPath)
					return err
				}
				triggers := splitCommaOrLineTokens(r.FormValue("triggers"))
				tags := splitCommaOrLineTokens(r.FormValue("tags"))
				rec, err := a.configStore.upsertPersonaPresetVideo(personaPresetVideoRecord{
					ID:          baseID,
					PersonaID:   r.FormValue("personaId"),
					Title:       firstNonEmpty(strings.TrimSpace(r.FormValue("title")), strings.TrimSuffix(filepath.Base(header.Filename), ext)),
					Scene:       r.FormValue("scene"),
					Triggers:    triggers,
					Tags:        tags,
					StorageName: storageName,
					MimeType:    presetVideoMimeFromExt(ext),
					Caption:     r.FormValue("caption"),
					Source:      firstNonEmpty(strings.TrimSpace(r.FormValue("source")), "upload"),
					Enabled:     true,
				})
				if err != nil {
					return err
				}
				mgmtWriteData(w, http.StatusCreated, rec)
				return nil
			}

			var payload struct {
				ID          string   `json:"id"`
				PersonaID   string   `json:"personaId"`
				Title       string   `json:"title"`
				Scene       string   `json:"scene"`
				Triggers    []string `json:"triggers"`
				Tags        []string `json:"tags"`
				StorageName string   `json:"storageName"`
				Caption     string   `json:"caption"`
				Source      string   `json:"source"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("id", "personaId", "title", "scene", "triggers", "tags", "storageName", "caption", "source"), "preset video", &payload); err != nil {
				return err
			}
			cleanName, mimeType, ok := a.verifyPresetVideoFile(payload.StorageName)
			if !ok {
				return coreInvalid("referenced preset video file is missing or invalid in media directory")
			}
			rec, err := a.configStore.upsertPersonaPresetVideo(personaPresetVideoRecord{
				ID:          payload.ID,
				PersonaID:   payload.PersonaID,
				Title:       payload.Title,
				Scene:       payload.Scene,
				Triggers:    payload.Triggers,
				Tags:        payload.Tags,
				StorageName: cleanName,
				MimeType:    mimeType,
				Caption:     payload.Caption,
				Source:      firstNonEmpty(strings.TrimSpace(payload.Source), "api"),
				Enabled:     true,
			})
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusCreated, rec)
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}

	id, err := mgmtPathID(path, "/api/v1/preset-videos/")
	if err != nil {
		return err
	}
	if r.Method != http.MethodDelete {
		return mgmtMethodNotAllowed()
	}
	if err := ensureCompanionSchema(a.configStore.db); err != nil {
		return err
	}
	var storageName string
	err = a.configStore.db.QueryRow(`SELECT storage_name FROM persona_preset_videos WHERE id = ?`, id).Scan(&storageName)
	if errors.Is(err, sql.ErrNoRows) {
		return mgmtNotFound("preset video")
	}
	if err != nil {
		return err
	}
	if _, err := a.configStore.db.Exec(`DELETE FROM persona_preset_videos WHERE id = ?`, id); err != nil {
		return err
	}
	cleanName := strings.TrimSpace(storageName)
	if (strings.HasPrefix(cleanName, "pvid_") || strings.HasPrefix(cleanName, "pvid-")) && presetVideoFilePattern.MatchString(cleanName) && strings.TrimSpace(a.mediaDir) != "" {
		var refs int
		if a.configStore.db.QueryRow(`SELECT COUNT(*) FROM persona_preset_videos WHERE storage_name = ?`, cleanName).Scan(&refs) == nil && refs == 0 {
			if root, rootErr := os.OpenRoot(a.mediaDir); rootErr == nil {
				_ = root.Remove(cleanName)
				_ = root.Close()
			}
		}
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	return nil
}

var splitCommaOrLineReplacer = strings.NewReplacer("，", ",", "\n", ",", "\r", ",", ";", ",", "；", ",")

func splitCommaOrLineTokens(raw string) []string {
	raw = splitCommaOrLineReplacer.Replace(raw)
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (a *AgentRuntime) registerPrivatePresetVideos(pid string, videos []privatePersonaPresetVideo) error {
	if a == nil || a.configStore == nil || len(videos) == 0 {
		return nil
	}
	for _, item := range videos {
		if strings.TrimSpace(item.StorageName) == "" {
			continue
		}
		enabled := true
		if item.Enabled != nil {
			enabled = *item.Enabled
		}
		if _, err := a.configStore.upsertPersonaPresetVideo(personaPresetVideoRecord{
			ID:          strings.TrimSpace(item.ID),
			PersonaID:   pid,
			Title:       item.Title,
			Scene:       item.Scene,
			Triggers:    item.Triggers,
			Tags:        item.Tags,
			StorageName: item.StorageName,
			MimeType:    item.MimeType,
			Caption:     item.Caption,
			Source:      "private-persona-pack",
			Enabled:     enabled,
		}); err != nil {
			return fmt.Errorf("register private preset video %s: %w", item.StorageName, err)
		}
	}
	return nil
}
