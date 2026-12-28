package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"erdai-agent-core/internal/voice"
)

type personaVoiceRecord struct {
	PersonaID   string `json:"personaId"`
	Engine      string `json:"engine"`
	VoiceID     string `json:"voiceId"`
	GeminiVoice string `json:"geminiVoice,omitempty"`
	FishVoice   string `json:"fishVoice,omitempty"`
	GrokVoice   string `json:"grokVoice,omitempty"`
	Rate        string `json:"rate"`
	Pitch       string `json:"pitch"`
	StylePrompt string `json:"stylePrompt,omitempty"`
	UpdatedAt   string `json:"updatedAt"`
}

func (s *coreConfigStore) getPersonaVoiceSetting(personaID string) (personaVoiceRecord, bool, error) {
	if s == nil || s.db == nil {
		return personaVoiceRecord{}, false, errors.New("configuration store is unavailable")
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		return personaVoiceRecord{}, false, nil
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return personaVoiceRecord{}, false, err
	}
	var rec personaVoiceRecord
	err := s.readOrPrimaryDB().QueryRow(`
		SELECT persona_id, engine, voice_id, COALESCE(gemini_voice, ''), COALESCE(fish_voice, ''), COALESCE(grok_voice, ''),
		       rate, pitch, COALESCE(style_prompt, ''), updated_at
		FROM companion_persona_voices WHERE persona_id = ?
	`, pid).Scan(&rec.PersonaID, &rec.Engine, &rec.VoiceID, &rec.GeminiVoice, &rec.FishVoice, &rec.GrokVoice, &rec.Rate, &rec.Pitch, &rec.StylePrompt, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return personaVoiceRecord{}, false, nil
	}
	if err == nil {
		prof := voice.DefaultPersonaVoiceProfile(pid)
		rec.GeminiVoice = firstNonEmpty(strings.TrimSpace(rec.GeminiVoice), prof.GeminiVoice)
		rec.FishVoice = firstNonEmpty(strings.TrimSpace(rec.FishVoice), prof.FishVoice)
		rec.GrokVoice = firstNonEmpty(strings.TrimSpace(rec.GrokVoice), prof.GrokVoice)
	}
	return rec, err == nil, err
}

func (s *coreConfigStore) listPersonaVoiceSettings() (map[string]personaVoiceRecord, error) {
	if s == nil || s.db == nil {
		return map[string]personaVoiceRecord{}, nil
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT persona_id, engine, voice_id, COALESCE(gemini_voice, ''), COALESCE(fish_voice, ''), COALESCE(grok_voice, ''),
		       rate, pitch, COALESCE(style_prompt, ''), updated_at
		FROM companion_persona_voices ORDER BY persona_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]personaVoiceRecord{}
	for rows.Next() {
		var rec personaVoiceRecord
		if rows.Scan(&rec.PersonaID, &rec.Engine, &rec.VoiceID, &rec.GeminiVoice, &rec.FishVoice, &rec.GrokVoice, &rec.Rate, &rec.Pitch, &rec.StylePrompt, &rec.UpdatedAt) == nil {
			prof := voice.DefaultPersonaVoiceProfile(rec.PersonaID)
			rec.GeminiVoice = firstNonEmpty(strings.TrimSpace(rec.GeminiVoice), prof.GeminiVoice)
			rec.FishVoice = firstNonEmpty(strings.TrimSpace(rec.FishVoice), prof.FishVoice)
			rec.GrokVoice = firstNonEmpty(strings.TrimSpace(rec.GrokVoice), prof.GrokVoice)
			out[rec.PersonaID] = rec
		}
	}
	return out, rows.Err()
}

func (s *coreConfigStore) upsertPersonaVoiceSetting(rec personaVoiceRecord) (personaVoiceRecord, error) {
	if s == nil || s.db == nil {
		return personaVoiceRecord{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return personaVoiceRecord{}, err
	}
	pid := strings.TrimSpace(rec.PersonaID)
	if pid == "" {
		return personaVoiceRecord{}, errors.New("personaId is required")
	}
	existing, existingFound, _ := s.getPersonaVoiceSetting(pid)
	prof := voice.DefaultPersonaVoiceProfile(pid)

	engine := strings.ToLower(strings.TrimSpace(rec.Engine))
	if engine == "" {
		engine = "edge"
	}
	voiceID := strings.TrimSpace(rec.VoiceID)
	geminiVoice := strings.TrimSpace(rec.GeminiVoice)
	fishVoice := strings.TrimSpace(rec.FishVoice)
	grokVoice := strings.TrimSpace(rec.GrokVoice)

	if existingFound {
		if geminiVoice == "" {
			geminiVoice = strings.TrimSpace(existing.GeminiVoice)
		}
		if fishVoice == "" {
			fishVoice = strings.TrimSpace(existing.FishVoice)
		}
		if grokVoice == "" {
			grokVoice = strings.TrimSpace(existing.GrokVoice)
		}
	}
	switch engine {
	case "gemini":
		if voice.IsValidGeminiVoice(voiceID) {
			geminiVoice = voiceID
		} else if voiceID == "" && geminiVoice != "" {
			voiceID = geminiVoice
		}
	case "fish":
		if voice.IsValidFishVoice(voiceID) {
			fishVoice = voiceID
		} else if voiceID == "" && fishVoice != "" {
			voiceID = fishVoice
		}
	case "grok":
		if voice.IsValidGrokVoice(voiceID) {
			grokVoice = voiceID
		} else if voiceID == "" && grokVoice != "" {
			voiceID = grokVoice
		}
	}
	geminiVoice = firstNonEmpty(geminiVoice, prof.GeminiVoice)
	fishVoice = firstNonEmpty(fishVoice, prof.FishVoice)
	grokVoice = firstNonEmpty(grokVoice, prof.GrokVoice)

	rate := strings.TrimSpace(rec.Rate)
	if rate == "" {
		rate = firstNonEmpty(strings.TrimSpace(prof.EdgeRate), "+0%")
	}
	pitch := strings.TrimSpace(rec.Pitch)
	if pitch == "" {
		pitch = firstNonEmpty(strings.TrimSpace(prof.EdgePitch), "+0Hz")
	}
	stylePrompt := strings.TrimSpace(rec.StylePrompt)
	now := companionNowISO()
	_, err := s.db.Exec(`
		INSERT INTO companion_persona_voices (persona_id, engine, voice_id, gemini_voice, fish_voice, grok_voice, rate, pitch, style_prompt, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(persona_id) DO UPDATE SET
			engine = excluded.engine,
			voice_id = excluded.voice_id,
			gemini_voice = excluded.gemini_voice,
			fish_voice = excluded.fish_voice,
			grok_voice = excluded.grok_voice,
			rate = excluded.rate,
			pitch = excluded.pitch,
			style_prompt = excluded.style_prompt,
			updated_at = excluded.updated_at
	`, pid, engine, voiceID, geminiVoice, fishVoice, grokVoice, rate, pitch, stylePrompt, now)
	if err != nil {
		return personaVoiceRecord{}, err
	}
	rec.PersonaID = pid
	rec.Engine = engine
	rec.VoiceID = voiceID
	rec.GeminiVoice = geminiVoice
	rec.FishVoice = fishVoice
	rec.GrokVoice = grokVoice
	rec.Rate = rate
	rec.Pitch = pitch
	rec.StylePrompt = stylePrompt
	rec.UpdatedAt = now

	override := voice.PersonaVoiceProfile{
		PersonaID:       pid,
		GeminiVoice:     geminiVoice,
		FishVoice:       fishVoice,
		GrokVoice:       grokVoice,
		GeminiStyleHint: stylePrompt,
		EdgeRate:        rate,
		EdgePitch:       pitch,
	}
	if engine == "edge" && voice.IsValidEdgeVoice(voiceID) {
		override.EdgeVoice = voiceID
	}
	voice.RegisterPersonaVoiceProfileOverride(pid, override)
	return rec, nil
}

func (s *coreConfigStore) preferredDefaultVoiceRecord(personaID string, prof voice.PersonaVoiceProfile) personaVoiceRecord {
	globalEngine := ""
	if s != nil && s.db != nil {
		var rawCfg string
		if s.readOrPrimaryDB().QueryRow(`SELECT config_json FROM integration_settings WHERE id = 'voice_policy'`).Scan(&rawCfg) == nil && strings.TrimSpace(rawCfg) != "" {
			var doc map[string]any
			if json.Unmarshal([]byte(rawCfg), &doc) == nil && doc != nil {
				for _, key := range []string{"ttsEngine", "engine"} {
					if v, ok := doc[key].(string); ok && strings.TrimSpace(v) != "" {
						globalEngine = strings.ToLower(strings.TrimSpace(v))
						break
					}
				}
			}
		}
	}
	rec := personaVoiceRecord{
		PersonaID:   strings.TrimSpace(personaID),
		Engine:      "edge",
		VoiceID:     prof.EdgeVoice,
		GeminiVoice: prof.GeminiVoice,
		FishVoice:   prof.FishVoice,
		GrokVoice:   prof.GrokVoice,
		Rate:        prof.EdgeRate,
		Pitch:       prof.EdgePitch,
		StylePrompt: prof.GeminiStyleHint,
	}
	switch globalEngine {
	case "gemini":
		rec.Engine = "gemini"
		rec.VoiceID = prof.GeminiVoice
	case "fish":
		rec.Engine = "fish"
		rec.VoiceID = prof.FishVoice
	case "grok":
		rec.Engine = "grok"
		rec.VoiceID = prof.GrokVoice
	default:
		if strings.TrimSpace(prof.FishVoice) != "" {
			rec.Engine = "fish"
			rec.VoiceID = prof.FishVoice
		}
	}
	return rec
}

func (s *coreConfigStore) hydrateDynamicPersonaVoices() {
	if s == nil || s.db == nil {
		return
	}
	var hasProfiles int
	if s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='persona_runtime_profiles'`).Scan(&hasProfiles) == nil && hasProfiles > 0 {
		if rows, err := s.readOrPrimaryDB().Query(`SELECT persona_id, profile_json FROM persona_runtime_profiles`); err == nil {
			for rows.Next() {
				var pid, raw string
				if rows.Scan(&pid, &raw) != nil || strings.TrimSpace(raw) == "" {
					continue
				}
				var wrapper struct {
					WorkshopBlueprint *PersonaWorkshopBlueprint `json:"workshopBlueprint"`
				}
				if json.Unmarshal([]byte(raw), &wrapper) == nil && wrapper.WorkshopBlueprint != nil {
					if res, cErr := compilePersonaWorkshopBlueprint(*wrapper.WorkshopBlueprint, false); cErr == nil {
						vp := res.Voice.Profile
						vp.PersonaID = strings.TrimSpace(pid)
						if vp.PersonaID != "" {
							voice.RegisterPersonaVoiceProfile(vp)
							voice.RegisterPersonaVoiceProfileOverride(vp.PersonaID, vp)
						}
					}
				}
			}
			_ = rows.Close()
		}
	}
	var hasVoices int
	if s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='companion_persona_voices'`).Scan(&hasVoices) == nil && hasVoices > 0 {
		if rows, err := s.readOrPrimaryDB().Query(`
			SELECT persona_id, engine, voice_id, COALESCE(gemini_voice, ''), COALESCE(fish_voice, ''), COALESCE(grok_voice, ''),
			       rate, pitch, COALESCE(style_prompt, '')
			FROM companion_persona_voices
		`); err == nil {
			for rows.Next() {
				var pid, engine, voiceID, geminiV, fishV, grokV, rate, pitch, stylePrompt string
				if rows.Scan(&pid, &engine, &voiceID, &geminiV, &fishV, &grokV, &rate, &pitch, &stylePrompt) != nil {
					continue
				}
				pid = strings.TrimSpace(pid)
				if pid == "" {
					continue
				}
				engine = strings.ToLower(strings.TrimSpace(engine))
				voiceID = strings.TrimSpace(voiceID)
				if engine == "gemini" && voice.IsValidGeminiVoice(voiceID) && strings.TrimSpace(geminiV) == "" {
					geminiV = voiceID
				}
				if engine == "fish" && voice.IsValidFishVoice(voiceID) && strings.TrimSpace(fishV) == "" {
					fishV = voiceID
				}
				if engine == "grok" && voice.IsValidGrokVoice(voiceID) && strings.TrimSpace(grokV) == "" {
					grokV = voiceID
				}
				ov := voice.PersonaVoiceProfile{
					PersonaID:       pid,
					GeminiVoice:     strings.TrimSpace(geminiV),
					FishVoice:       strings.TrimSpace(fishV),
					GrokVoice:       strings.TrimSpace(grokV),
					GeminiStyleHint: strings.TrimSpace(stylePrompt),
					EdgeRate:        strings.TrimSpace(rate),
					EdgePitch:       strings.TrimSpace(pitch),
				}
				if engine == "edge" && voice.IsValidEdgeVoice(voiceID) {
					ov.EdgeVoice = voiceID
				}
				voice.RegisterPersonaVoiceProfileOverride(pid, ov)
			}
			_ = rows.Close()
		}
	}
}

const (
	companionBackupVersion = "erdai-companion-backup-v1"
	maxBackupSessions      = 500
	maxBackupMessages      = 20000
	maxBackupStyles        = 200
	maxBackupMemories      = 2000
	maxBackupVoiceSettings = 100
)

type partyRoundBackup struct {
	Room      string           `json:"room"`
	User      string           `json:"user"`
	Images    []string         `json:"images,omitempty"`
	Reply     string           `json:"reply"`
	Turns     []partyTurnReply `json:"turns"`
	CreatedAt string           `json:"createdAt"`
}

type companionSessionExport struct {
	PartyRounds []partyRoundBackup       `json:"partyRounds,omitempty"`
	Session     companionSessionRecord   `json:"session"`
	Messages    []companionMessageRecord `json:"messages"`
}

type companionBackupBundle struct {
	Version    string `json:"version"`
	ExportedAt string `json:"exportedAt"`
	// Truncated lists bundle sections that hit an export cap, so a
	// partial backup is never mistaken for a complete one. Empty (and
	// omitted) when everything fit.
	Truncated            []string                      `json:"truncated,omitempty"`
	CustomReplyStyles    []customReplyStyleRecord      `json:"customReplyStyles"`
	RelationshipMemories []relationshipMemoryRecord    `json:"relationshipMemories"`
	CoreBlocks           []companionCoreBlock          `json:"coreBlocks,omitempty"`
	PersonaVoices        map[string]personaVoiceRecord `json:"personaVoices"`
	Sessions             []companionSessionExport      `json:"sessions"`
}

// exportCompanionBackup serializes non-secret companion assets (styles, memories,
// voice bindings, and chat sessions/messages) for local/cloud backup & migration.
func (s *coreConfigStore) exportCompanionBackup() (companionBackupBundle, error) {
	if s == nil || s.db == nil {
		return companionBackupBundle{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return companionBackupBundle{}, err
	}
	styles, err := s.listCustomReplyStyles()
	if err != nil {
		return companionBackupBundle{}, err
	}
	memories, err := s.listRelationshipMemoriesForBackup(maxBackupMemories)
	if err != nil {
		return companionBackupBundle{}, err
	}
	coreBlocks, err := s.listAllCoreMemoryBlocks()
	if err != nil {
		return companionBackupBundle{}, err
	}
	voices, err := s.listPersonaVoiceSettings()
	if err != nil {
		return companionBackupBundle{}, err
	}
	sessions, err := s.listCompanionSessionsForBackup(maxBackupSessions)
	if err != nil {
		return companionBackupBundle{}, err
	}
	messagesBySession := make(map[string][]companionMessageRecord, len(sessions))
	if len(sessions) > 0 {
		placeholders := make([]string, len(sessions))
		args := make([]any, 0, len(sessions)+1)
		for i, sess := range sessions {
			placeholders[i] = "?"
			args = append(args, sess.ID)
		}
		args = append(args, maxBackupMessages)
		msgRows, mErr := s.readOrPrimaryDB().Query(`
			SELECT id, session_id, role, content, mood, COALESCE(inner_thought, ''), segments_json, images_json, attachments_json, audio_url, created_at
			FROM companion_messages
			WHERE session_id IN (`+strings.Join(placeholders, ",")+`)
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		`, args...)
		if mErr != nil {
			return companionBackupBundle{}, mErr
		}
		defer msgRows.Close()
		for msgRows.Next() {
			var msg companionMessageRecord
			var segRaw, imgRaw, attRaw string
			if err := msgRows.Scan(
				&msg.ID, &msg.SessionID, &msg.Role, &msg.Content, &msg.Mood, &msg.InnerThought,
				&segRaw, &imgRaw, &attRaw, &msg.AudioURL, &msg.CreatedAt,
			); err != nil {
				return companionBackupBundle{}, err
			}
			if segRaw != "" && segRaw != "[]" {
				_ = json.Unmarshal([]byte(segRaw), &msg.Segments)
			}
			if imgRaw != "" && imgRaw != "[]" {
				_ = json.Unmarshal([]byte(imgRaw), &msg.Images)
			}
			if attRaw != "" && attRaw != "[]" {
				_ = json.Unmarshal([]byte(attRaw), &msg.Attachments)
			}
			messagesBySession[msg.SessionID] = append(messagesBySession[msg.SessionID], msg)
		}
		if err := msgRows.Err(); err != nil {
			return companionBackupBundle{}, err
		}
	}
	rounds := make(map[string][]partyRoundBackup)
	partyRows, err := s.readOrPrimaryDB().Query(`SELECT session_id,room,user_text,images,reply,turns,created_at FROM companion_party_rounds ORDER BY id`)
	if err != nil {
		return companionBackupBundle{}, err
	}
	defer partyRows.Close()
	for partyRows.Next() {
		var sid, images, turns string
		var round partyRoundBackup
		if err = partyRows.Scan(&sid, &round.Room, &round.User, &images, &round.Reply, &turns, &round.CreatedAt); err != nil {
			return companionBackupBundle{}, err
		}
		if err = json.Unmarshal([]byte(images), &round.Images); err != nil {
			return companionBackupBundle{}, err
		}
		if err = json.Unmarshal([]byte(turns), &round.Turns); err != nil {
			return companionBackupBundle{}, err
		}
		rounds[sid] = append(rounds[sid], round)
	}
	if err = partyRows.Err(); err != nil {
		return companionBackupBundle{}, err
	}
	// Messages were fetched newest-first so the cap drops the oldest,
	// not the latest conversation; restore chronological order per session.
	for _, msgs := range messagesBySession {
		for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
			msgs[i], msgs[j] = msgs[j], msgs[i]
		}
	}
	sessionExports := make([]companionSessionExport, 0, len(sessions))
	for _, sess := range sessions {
		msgs := messagesBySession[sess.ID]
		if msgs == nil {
			msgs = []companionMessageRecord{}
		}
		sessionExports = append(sessionExports, companionSessionExport{
			Session:     sess,
			PartyRounds: rounds[sess.ID],
			Messages:    msgs,
		})
	}
	truncated := []string{}
	countOf := func(query string) int {
		var n int
		if err := s.readOrPrimaryDB().QueryRow(query).Scan(&n); err != nil {
			return -1
		}
		return n
	}
	if total := countOf(`SELECT count(*) FROM companion_sessions`); total > len(sessions) {
		truncated = append(truncated, "sessions")
	}
	exportedMessages := 0
	for _, msgs := range messagesBySession {
		exportedMessages += len(msgs)
	}
	if total := countOf(`SELECT count(*) FROM companion_messages`); total > exportedMessages {
		truncated = append(truncated, "messages")
	}
	if total := countOf(`SELECT count(*) FROM relationship_memories`); total > len(memories) {
		truncated = append(truncated, "relationshipMemories")
	}
	return companionBackupBundle{
		Version:              companionBackupVersion,
		ExportedAt:           companionNowISO(),
		Truncated:            truncated,
		CustomReplyStyles:    styles,
		RelationshipMemories: memories,
		CoreBlocks:           coreBlocks,
		PersonaVoices:        voices,
		Sessions:             sessionExports,
	}, nil
}

func (s *coreConfigStore) importCompanionBackup(bundle companionBackupBundle) (map[string]int, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	if strings.TrimSpace(bundle.Version) != "" && bundle.Version != companionBackupVersion {
		return nil, fmt.Errorf("unsupported backup version %q", bundle.Version)
	}
	if len(bundle.CustomReplyStyles) > maxBackupStyles {
		return nil, fmt.Errorf("too many custom styles (max %d)", maxBackupStyles)
	}
	if len(bundle.RelationshipMemories) > maxBackupMemories {
		return nil, fmt.Errorf("too many relationship memories (max %d)", maxBackupMemories)
	}
	if len(bundle.PersonaVoices) > maxBackupVoiceSettings {
		return nil, fmt.Errorf("too many voice bindings (max %d)", maxBackupVoiceSettings)
	}
	if len(bundle.Sessions) > maxBackupSessions {
		return nil, fmt.Errorf("too many sessions (max %d)", maxBackupSessions)
	}
	totalMessages := 0
	for _, entry := range bundle.Sessions {
		totalMessages += len(entry.Messages) + 2*len(entry.PartyRounds)
	}
	if totalMessages > maxBackupMessages {
		return nil, fmt.Errorf("too many messages (max %d)", maxBackupMessages)
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := companionNowISO()
	counts := map[string]int{
		"styles":     0,
		"memories":   0,
		"coreBlocks": 0,
		"voices":     0,
		"sessions":   0,
		"messages":   0,
	}

	for _, st := range bundle.CustomReplyStyles {
		id := strings.TrimSpace(st.ID)
		name := truncateRunes(strings.TrimSpace(st.Name), 40)
		prompt := truncateRunes(strings.TrimSpace(st.Prompt), 1500)
		if id == "" || name == "" || prompt == "" {
			continue
		}
		warmth := clampIntRange(st.Warmth, 0, 100, 70)
		brevity := clampIntRange(st.Brevity, 0, 100, 65)
		catchphrasesJSON, _ := json.Marshal(normalizeStringSlice(st.Catchphrases, 12, 32))
		createdAt := firstNonEmpty(strings.TrimSpace(st.CreatedAt), now)
		updatedAt := firstNonEmpty(strings.TrimSpace(st.UpdatedAt), now)
		if _, err = tx.Exec(`
			INSERT INTO custom_reply_styles (
				id, name, tagline, best_for, prompt, example_reply, warmth, brevity, catchphrases_json, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				name = excluded.name,
				tagline = excluded.tagline,
				best_for = excluded.best_for,
				prompt = excluded.prompt,
				example_reply = excluded.example_reply,
				warmth = excluded.warmth,
				brevity = excluded.brevity,
				catchphrases_json = excluded.catchphrases_json,
				updated_at = excluded.updated_at
		`, id, name, truncateRunes(st.Tagline, 120), truncateRunes(st.BestFor, 120), prompt, truncateRunes(st.ExampleReply, 400), warmth, brevity, string(catchphrasesJSON), createdAt, updatedAt); err != nil {
			return nil, err
		}
		counts["styles"]++
	}

	for _, mem := range bundle.RelationshipMemories {
		id := strings.TrimSpace(mem.ID)
		title := truncateRunes(strings.TrimSpace(mem.Title), 60)
		content := truncateRunes(strings.TrimSpace(mem.Content), 600)
		if id == "" || title == "" || content == "" {
			continue
		}
		imp := clampIntRange(mem.Importance, 1, 5, 3)
		createdAt := firstNonEmpty(strings.TrimSpace(mem.CreatedAt), now)
		updatedAt := firstNonEmpty(strings.TrimSpace(mem.UpdatedAt), now)
		storedTitle, titleCipher, sealErr := s.sealRelationshipText(title)
		if sealErr != nil {
			return nil, sealErr
		}
		storedContent, contentCipher, sealErr := s.sealRelationshipText(content)
		if sealErr != nil {
			return nil, sealErr
		}
		entitiesRaw, _ := json.Marshal(mem.Entities)
		validFrom := firstNonEmpty(strings.TrimSpace(mem.ValidFrom), createdAt)
		salience := mem.SalienceScore
		if salience <= 0 {
			salience = 1.0
		}
		if _, err = tx.Exec(`
			INSERT INTO relationship_memories (
				id, persona_id, category, title, content, title_cipher, content_cipher, importance, pinned,
				valid_from, valid_until, superseded_by, entities_json, salience_score, last_recalled_at,
				created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				persona_id = excluded.persona_id,
				category = excluded.category,
				title = excluded.title,
				content = excluded.content,
				title_cipher = excluded.title_cipher,
				content_cipher = excluded.content_cipher,
				importance = excluded.importance,
				pinned = excluded.pinned,
				valid_from = excluded.valid_from,
				valid_until = excluded.valid_until,
				superseded_by = excluded.superseded_by,
				entities_json = excluded.entities_json,
				salience_score = excluded.salience_score,
				last_recalled_at = excluded.last_recalled_at,
				updated_at = excluded.updated_at
		`, id, strings.TrimSpace(mem.PersonaID), normalizeRelationshipCategory(mem.Category), storedTitle, storedContent, titleCipher, contentCipher, imp, boolInt(mem.Pinned), validFrom, strings.TrimSpace(mem.ValidUntil), strings.TrimSpace(mem.SupersededBy), string(entitiesRaw), salience, strings.TrimSpace(mem.LastRecalledAt), createdAt, updatedAt); err != nil {
			return nil, err
		}
		counts["memories"]++
	}

	for _, blk := range bundle.CoreBlocks {
		normKey, ok := normalizeCoreBlockKey(blk.BlockKey)
		if !ok {
			continue
		}
		content := truncateRunes(strings.TrimSpace(blk.Content), maxCoreBlockRunes)
		stored, cipherBytes, sealErr := s.sealRelationshipText(content)
		if sealErr != nil {
			return nil, sealErr
		}
		ver := blk.Version
		if ver < 1 {
			ver = 1
		}
		updatedAt := firstNonEmpty(strings.TrimSpace(blk.UpdatedAt), now)
		if _, err = tx.Exec(`
			INSERT INTO companion_core_blocks (persona_id, block_key, content, content_cipher, version, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(persona_id, block_key) DO UPDATE SET
				content = excluded.content,
				content_cipher = excluded.content_cipher,
				version = excluded.version,
				updated_at = excluded.updated_at
		`, strings.TrimSpace(blk.PersonaID), normKey, stored, cipherBytes, ver, updatedAt); err != nil {
			return nil, err
		}
		counts["coreBlocks"]++
	}

	for pidKey, v := range bundle.PersonaVoices {
		pid := strings.TrimSpace(v.PersonaID)
		if pid == "" {
			pid = strings.TrimSpace(pidKey)
		}
		if pid == "" {
			continue
		}
		engine := strings.ToLower(strings.TrimSpace(v.Engine))
		if engine == "" {
			engine = "edge"
		}
		rate := firstNonEmpty(strings.TrimSpace(v.Rate), "+0%")
		pitch := firstNonEmpty(strings.TrimSpace(v.Pitch), "+0Hz")
		updatedAt := firstNonEmpty(strings.TrimSpace(v.UpdatedAt), now)
		prof := voice.DefaultPersonaVoiceProfile(pid)
		geminiVoice := firstNonEmpty(strings.TrimSpace(v.GeminiVoice), prof.GeminiVoice)
		fishVoice := firstNonEmpty(strings.TrimSpace(v.FishVoice), prof.FishVoice)
		grokVoice := firstNonEmpty(strings.TrimSpace(v.GrokVoice), prof.GrokVoice)
		if _, err = tx.Exec(`
			INSERT INTO companion_persona_voices (persona_id, engine, voice_id, gemini_voice, fish_voice, grok_voice, rate, pitch, style_prompt, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(persona_id) DO UPDATE SET
				engine = excluded.engine,
				voice_id = excluded.voice_id,
				gemini_voice = excluded.gemini_voice,
				fish_voice = excluded.fish_voice,
				grok_voice = excluded.grok_voice,
				rate = excluded.rate,
				pitch = excluded.pitch,
				style_prompt = excluded.style_prompt,
				updated_at = excluded.updated_at
		`, pid, engine, strings.TrimSpace(v.VoiceID), geminiVoice, fishVoice, grokVoice, rate, pitch, strings.TrimSpace(v.StylePrompt), updatedAt); err != nil {
			return nil, err
		}
		counts["voices"]++
	}

	for _, entry := range bundle.Sessions {
		sid := strings.TrimSpace(entry.Session.ID)
		if sid == "" {
			continue
		}
		personaID := firstNonEmpty(strings.TrimSpace(entry.Session.PersonaID), "erdai")
		title := firstNonEmpty(truncateRunes(strings.TrimSpace(entry.Session.Title), 60), "新对话")
		createdAt := firstNonEmpty(strings.TrimSpace(entry.Session.CreatedAt), now)
		updatedAt := firstNonEmpty(strings.TrimSpace(entry.Session.UpdatedAt), now)
		if _, err = tx.Exec(`
			INSERT INTO companion_sessions (
				id, persona_id, title, style_id, pinned, bubble_mode, auto_tts,
				message_count, last_message_preview, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				persona_id = excluded.persona_id,
				title = excluded.title,
				style_id = excluded.style_id,
				pinned = excluded.pinned,
				bubble_mode = excluded.bubble_mode,
				auto_tts = excluded.auto_tts,
				message_count = excluded.message_count,
				last_message_preview = excluded.last_message_preview,
				updated_at = excluded.updated_at
		`, sid, personaID, title, strings.TrimSpace(entry.Session.StyleID), boolInt(entry.Session.Pinned), boolInt(entry.Session.BubbleMode), boolInt(entry.Session.AutoTTS), entry.Session.MessageCount, truncateRunes(entry.Session.LastMessagePreview, 120), createdAt, updatedAt); err != nil {
			return nil, err
		}
		counts["sessions"]++
		for _, round := range entry.PartyRounds {
			if len(round.Room) != len("party_")+64 || !strings.HasPrefix(round.Room, "party_") || round.CreatedAt == "" {
				return nil, coreInvalid("invalid party round")
			}
			images, _ := json.Marshal(round.Images)
			turns, _ := json.Marshal(round.Turns)
			res, err := tx.Exec(`INSERT INTO companion_party_rounds(session_id,room,user_text,images,reply,turns,created_at)
 SELECT ?,?,?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM companion_party_rounds WHERE session_id=? AND room=? AND created_at=?)`, sid, round.Room, round.User, string(images), round.Reply, string(turns), round.CreatedAt, sid, round.Room, round.CreatedAt)
			if err != nil {
				return nil, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return nil, err
			}
			counts["partyRounds"] += int(n)
		}

		if len(entry.Messages) > 0 {
			msgStmt, pErr := tx.Prepare(`
				INSERT INTO companion_messages (
					id, session_id, role, content, mood, inner_thought, segments_json, images_json, attachments_json, audio_url, created_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					content = excluded.content,
					mood = excluded.mood,
					inner_thought = excluded.inner_thought,
					segments_json = excluded.segments_json,
					images_json = excluded.images_json,
					attachments_json = excluded.attachments_json,
					audio_url = excluded.audio_url
			`)
			if pErr != nil {
				return nil, pErr
			}
			for _, msg := range entry.Messages {
				mid := strings.TrimSpace(msg.ID)
				role := strings.ToLower(strings.TrimSpace(msg.Role))
				if mid == "" || (role != "user" && role != "assistant") {
					continue
				}
				segsJSON, _ := json.Marshal(msg.Segments)
				imgsJSON, _ := json.Marshal(msg.Images)
				attsJSON, _ := json.Marshal(msg.Attachments)
				msgCreated := firstNonEmpty(strings.TrimSpace(msg.CreatedAt), now)
				cleanThought := truncateRunes(strings.TrimSpace(msg.InnerThought), 80)
				if _, err = msgStmt.Exec(mid, sid, role, msg.Content, msg.Mood, cleanThought, string(segsJSON), string(imgsJSON), string(attsJSON), msg.AudioURL, msgCreated); err != nil {
					_ = msgStmt.Close()
					return nil, err
				}
				counts["messages"]++
			}
			_ = msgStmt.Close()
		}
	}

	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.hydrateDynamicPersonaVoices()
	return counts, nil
}
