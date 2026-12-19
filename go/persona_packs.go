// Nisoo Core — Author: ohlao

package main

import (
	"encoding/json"
	"erdai-agent-core/internal/voice"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxPrivatePersonaPackBytes = 4 * 1024 * 1024

type privatePersonaVoiceProfile struct {
	FishVoice       string `json:"fishVoice,omitempty"`
	EdgeVoice       string `json:"edgeVoice,omitempty"`
	EdgeRate        string `json:"edgeRate,omitempty"`
	EdgePitch       string `json:"edgePitch,omitempty"`
	GrokVoice       string `json:"grokVoice,omitempty"`
	GrokLeadTag     string `json:"grokLeadTag,omitempty"`
	GrokPauseStyle  string `json:"grokPauseStyle,omitempty"`
	GeminiVoice     string `json:"geminiVoice,omitempty"`
	GeminiStyleHint string `json:"geminiStyleHint,omitempty"`
}

type privatePersonaPresetVideo struct {
	ID          string   `json:"id,omitempty"`
	Title       string   `json:"title,omitempty"`
	Scene       string   `json:"scene,omitempty"`
	Triggers    []string `json:"triggers,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	StorageName string   `json:"storageName"`
	MimeType    string   `json:"mimeType,omitempty"`
	Caption     string   `json:"caption,omitempty"`
	Enabled     *bool    `json:"enabled,omitempty"`
}

// privatePersonaPack describes an out-of-repo override loaded at runtime from
// ERDAI_PERSONA_PACKS_DIR (or <dirname(mediaDir)>/persona-packs), keeping
// deployment-specific private personas (such as branded assistants) decoupled
// from the public repository.
type privatePersonaPack struct {
	PersonaID               string                      `json:"personaId"`
	Name                    string                      `json:"name,omitempty"`
	Description             string                      `json:"description,omitempty"`
	Personality             string                      `json:"personality,omitempty"`
	Scenario                string                      `json:"scenario,omitempty"`
	FirstMessage            string                      `json:"firstMessage,omitempty"`
	SystemPrompt            string                      `json:"systemPrompt,omitempty"`
	PostHistoryInstructions string                      `json:"postHistoryInstructions,omitempty"`
	MessageExample          string                      `json:"messageExample,omitempty"`
	VisualDescription       string                      `json:"visualDescription,omitempty"`
	AppearanceName          string                      `json:"appearanceName,omitempty"`
	Tags                    []string                    `json:"tags,omitempty"`
	Aliases                 []string                    `json:"aliases,omitempty"`
	FacialAnchor            string                      `json:"facialAnchor,omitempty"`
	AccessoryBrandTokens    []string                    `json:"accessoryBrandTokens,omitempty"`
	Backgrounds             []privatePersonaBackground  `json:"backgrounds,omitempty"`
	SyncSisterBackground    string                      `json:"syncSisterBackground,omitempty"`
	RuntimeProfile          map[string]any              `json:"runtimeProfile,omitempty"`
	Traits                  []privatePersonaTrait       `json:"traits,omitempty"`
	Samples                 []privatePersonaSample      `json:"samples,omitempty"`
	RoleSwitchGreeting      string                      `json:"roleSwitchGreeting,omitempty"`
	VideoMotionAnchor       string                      `json:"videoMotionAnchor,omitempty"`
	DailyCosAnchor          string                      `json:"dailyCosAnchor,omitempty"`
	FullCosAnchor           string                      `json:"fullCosAnchor,omitempty"`
	FirstPersonIdentity     string                      `json:"firstPersonIdentity,omitempty"`
	WorkModeVoice           string                      `json:"workModeVoice,omitempty"`
	PromptProfile           string                      `json:"promptProfile,omitempty"`
	LiveFewShots            []PersonaDialoguePair       `json:"liveFewShots,omitempty"`
	LiveSchedule            []PersonaScheduleSlot       `json:"liveSchedule,omitempty"`
	VoiceProfile            *privatePersonaVoiceProfile `json:"voiceProfile,omitempty"`
	Catchphrases            []string                    `json:"catchphrases,omitempty"`
	PresetVideos            []privatePersonaPresetVideo `json:"presetVideos,omitempty"`
}

type privatePersonaBackground struct {
	ID             string   `json:"id"`
	Comment        string   `json:"comment"`
	Keys           []string `json:"keys"`
	SecondaryKeys  []string `json:"secondaryKeys,omitempty"`
	Content        string   `json:"content"`
	Constant       bool     `json:"constant"`
	Selective      bool     `json:"selective"`
	Priority       int      `json:"priority"`
	Position       string   `json:"position"`
	InsertionOrder int      `json:"insertionOrder,omitempty"`
	TokenBudget    int      `json:"tokenBudget,omitempty"`
}

type privatePersonaTrait struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Triggers    []string `json:"triggers"`
	Weight      int      `json:"weight,omitempty"`
}

type privatePersonaSample struct {
	ID        string   `json:"id"`
	Tags      []string `json:"tags"`
	Stage     string   `json:"stage,omitempty"`
	Emotion   string   `json:"emotion,omitempty"`
	Context   string   `json:"context"`
	Replies   []string `json:"replies"`
	Forbidden []string `json:"forbidden,omitempty"`
	Weight    int      `json:"weight,omitempty"`
}

var (
	privatePersonaRegistryMu     sync.RWMutex
	privatePersonaAliasKeywords  = map[string][]string{}
	privatePersonaAliasFallback  = map[string]string{}
	privatePersonaFacialAnchors  = map[string]string{}
	privatePersonaAccessoryWords = []string{}
	privatePersonaSwitchGreeting = map[string]string{}
	privatePersonaVideoMotions   = map[string]string{}
	privatePersonaDailyCosAnchors = map[string]string{}
)

func effectivePersonaPacksDir(mediaDir string) string {
	if explicit := strings.TrimSpace(os.Getenv("ERDAI_PERSONA_PACKS_DIR")); explicit != "" {
		return explicit
	}
	trimmed := strings.TrimSpace(mediaDir)
	if trimmed == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(filepath.Clean(trimmed)), "persona-packs")
}

func registerPrivatePersonaRuntimeMetadata(pack privatePersonaPack) {
	pid := strings.ToLower(strings.TrimSpace(pack.PersonaID))
	if pid == "" {
		return
	}
	privatePersonaRegistryMu.Lock()
	defer privatePersonaRegistryMu.Unlock()

	if len(pack.Aliases) > 0 {
		clean := make([]string, 0, len(pack.Aliases))
		seen := map[string]bool{}
		for _, raw := range pack.Aliases {
			kw := strings.ToLower(strings.TrimSpace(raw))
			if kw != "" && !seen[kw] {
				seen[kw] = true
				clean = append(clean, kw)
			}
		}
		if len(clean) > 0 {
			privatePersonaAliasKeywords[pid] = clean
			if strings.TrimSpace(pack.Name) != "" {
				privatePersonaAliasFallback[pid] = strings.TrimSpace(pack.Name)
			}
		}
	}
	if anchor := strings.TrimSpace(pack.FacialAnchor); anchor != "" {
		privatePersonaFacialAnchors[pid] = anchor
	}
	if greeting := strings.TrimSpace(pack.RoleSwitchGreeting); greeting != "" {
		privatePersonaSwitchGreeting[pid] = greeting
	}
	if motion := strings.TrimSpace(pack.VideoMotionAnchor); motion != "" {
		privatePersonaVideoMotions[pid] = motion
	}
	if cosAnchor := strings.TrimSpace(pack.DailyCosAnchor); cosAnchor != "" {
		privatePersonaDailyCosAnchors[pid] = cosAnchor
	}
	registerPrivatePersonaCardV4Overlay(pack)
	if pack.VoiceProfile != nil {
		voice.RegisterPersonaVoiceProfileOverride(pid, voice.PersonaVoiceProfile{
			PersonaID:       pid,
			FishVoice:       strings.TrimSpace(pack.VoiceProfile.FishVoice),
			EdgeVoice:       strings.TrimSpace(pack.VoiceProfile.EdgeVoice),
			EdgeRate:        strings.TrimSpace(pack.VoiceProfile.EdgeRate),
			EdgePitch:       strings.TrimSpace(pack.VoiceProfile.EdgePitch),
			GrokVoice:       strings.TrimSpace(pack.VoiceProfile.GrokVoice),
			GrokLeadTag:     strings.TrimSpace(pack.VoiceProfile.GrokLeadTag),
			GrokPauseStyle:  strings.TrimSpace(pack.VoiceProfile.GrokPauseStyle),
			GeminiVoice:     strings.TrimSpace(pack.VoiceProfile.GeminiVoice),
			GeminiStyleHint: strings.TrimSpace(pack.VoiceProfile.GeminiStyleHint),
		})
	}
	if len(pack.AccessoryBrandTokens) > 0 {
		seen := map[string]bool{}
		for _, tok := range privatePersonaAccessoryWords {
			seen[tok] = true
		}
		for _, raw := range pack.AccessoryBrandTokens {
			tok := strings.ToLower(strings.TrimSpace(raw))
			if tok != "" && !seen[tok] {
				seen[tok] = true
				privatePersonaAccessoryWords = append(privatePersonaAccessoryWords, tok)
			}
		}
	}
}

func privatePersonaExtraAliases(personaID string) ([]string, string) {
	privatePersonaRegistryMu.RLock()
	defer privatePersonaRegistryMu.RUnlock()
	pid := strings.ToLower(strings.TrimSpace(personaID))
	kws := append([]string(nil), privatePersonaAliasKeywords[pid]...)
	return kws, privatePersonaAliasFallback[pid]
}

func privatePersonaFacialAnchor(personaID string) string {
	privatePersonaRegistryMu.RLock()
	defer privatePersonaRegistryMu.RUnlock()
	return privatePersonaFacialAnchors[strings.ToLower(strings.TrimSpace(personaID))]
}

func privatePersonaRoleSwitchGreeting(personaID string) string {
	privatePersonaRegistryMu.RLock()
	defer privatePersonaRegistryMu.RUnlock()
	return privatePersonaSwitchGreeting[strings.ToLower(strings.TrimSpace(personaID))]
}

func privatePersonaVideoMotionAnchor(personaID string) string {
	privatePersonaRegistryMu.RLock()
	defer privatePersonaRegistryMu.RUnlock()
	return privatePersonaVideoMotions[strings.ToLower(strings.TrimSpace(personaID))]
}

func privatePersonaDailyCosAnchor(personaID string) string {
	privatePersonaRegistryMu.RLock()
	defer privatePersonaRegistryMu.RUnlock()
	return privatePersonaDailyCosAnchors[strings.ToLower(strings.TrimSpace(personaID))]
}

func resolvePrivatePersonaAliasID(name string) string {
	needle := strings.ToLower(strings.TrimSpace(name))
	if needle == "" {
		return ""
	}
	privatePersonaRegistryMu.RLock()
	defer privatePersonaRegistryMu.RUnlock()
	for pid, aliases := range privatePersonaAliasKeywords {
		for _, alias := range aliases {
			if alias == needle {
				return pid
			}
		}
	}
	return ""
}

func stripPrivateAccessoryTokens(lower string) string {
	privatePersonaRegistryMu.RLock()
	tokens := append([]string(nil), privatePersonaAccessoryWords...)
	privatePersonaRegistryMu.RUnlock()
	for _, tok := range tokens {
		if tok != "" {
			lower = strings.ReplaceAll(lower, tok, "")
		}
	}
	return lower
}

func resetPrivatePersonaRegistryForTest() {
	privatePersonaRegistryMu.Lock()
	privatePersonaAliasKeywords = map[string][]string{}
	privatePersonaAliasFallback = map[string]string{}
	privatePersonaFacialAnchors = map[string]string{}
	privatePersonaAccessoryWords = nil
	privatePersonaSwitchGreeting = map[string]string{}
	privatePersonaVideoMotions = map[string]string{}
	privatePersonaDailyCosAnchors = map[string]string{}
	privatePersonaRegistryMu.Unlock()

	privatePersonaCardV4Mu.Lock()
	privatePersonaFirstPersonIdentity = map[string]string{}
	privatePersonaWorkModeVoice = map[string]string{}
	privatePersonaPromptProfile = map[string]string{}
	privatePersonaLiveFewShots = map[string][]PersonaDialoguePair{}
	privatePersonaLiveSchedule = map[string][]PersonaScheduleSlot{}
	privatePersonaFullCosAnchors = map[string]string{}
	privatePersonaCardV4Mu.Unlock()
}

func (a *AgentRuntime) loadPrivatePersonaPacks() {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return
	}
	dir := effectivePersonaPacksDir(a.mediaDir)
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("persona_packs: failed to read %s: %v", dir, err)
		}
		return
	}
	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	sort.Strings(files)
	for _, filePath := range files {
		if applyErr := a.applyPrivatePersonaPackFile(filePath); applyErr != nil {
			log.Printf("persona_packs: failed to apply %s: %v", filePath, applyErr)
		}
	}
}

func (a *AgentRuntime) applyPrivatePersonaPackFile(filePath string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxPrivatePersonaPackBytes+1))
	_ = f.Close()
	if err != nil {
		return err
	}
	if len(raw) > maxPrivatePersonaPackBytes {
		return fmt.Errorf("persona pack %s exceeds %d byte limit", filePath, maxPrivatePersonaPackBytes)
	}
	var pack privatePersonaPack
	if err := json.Unmarshal(raw, &pack); err != nil {
		return err
	}
	pid := strings.TrimSpace(pack.PersonaID)
	if pid == "" {
		return fmt.Errorf("missing personaId in %s", filePath)
	}
	if pack.VoiceProfile != nil {
		if err := ensureCompanionSchema(a.configStore.db); err != nil {
			return err
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := a.configStore.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT count(*) FROM personas WHERE id = ? AND namespace = 'default'`, pid).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		tagsJSON := "[]"
		if len(pack.Tags) > 0 {
			if b, mErr := json.Marshal(pack.Tags); mErr == nil {
				tagsJSON = string(b)
			}
		}
		if _, err := tx.Exec(
			`INSERT INTO personas (
				id, namespace, name, description, personality, scenario, first_message,
				system_prompt, post_history_instructions, message_example, visual_description,
				tags_json, created_at, updated_at
			) VALUES (?, 'default', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			pid, firstNonEmpty(strings.TrimSpace(pack.Name), pid), pack.Description, pack.Personality,
			pack.Scenario, pack.FirstMessage, pack.SystemPrompt, pack.PostHistoryInstructions,
			pack.MessageExample, pack.VisualDescription, tagsJSON, now, now,
		); err != nil {
			return err
		}
	} else {
		setters := []string{}
		args := []any{}
		addText := func(col, val string) {
			if trimmed := strings.TrimSpace(val); trimmed != "" {
				setters = append(setters, col+" = ?")
				args = append(args, trimmed)
			}
		}
		addText("name", pack.Name)
		addText("description", pack.Description)
		addText("personality", pack.Personality)
		addText("scenario", pack.Scenario)
		addText("first_message", pack.FirstMessage)
		addText("system_prompt", pack.SystemPrompt)
		addText("post_history_instructions", pack.PostHistoryInstructions)
		addText("message_example", pack.MessageExample)
		addText("visual_description", pack.VisualDescription)
		if len(pack.Tags) > 0 {
			if b, mErr := json.Marshal(pack.Tags); mErr == nil {
				setters = append(setters, "tags_json = ?")
				args = append(args, string(b))
			}
		}
		if len(setters) > 0 {
			setters = append(setters, "updated_at = ?")
			args = append(args, now, pid)
			if _, err := tx.Exec(`UPDATE personas SET `+strings.Join(setters, ", ")+` WHERE id = ? AND namespace = 'default'`, args...); err != nil {
				return err
			}
		}
	}

	if vis := strings.TrimSpace(pack.VisualDescription); vis != "" || strings.TrimSpace(pack.AppearanceName) != "" {
		var libID string
		if qErr := tx.QueryRow(`SELECT library_id FROM persona_appearance_libraries WHERE persona_id = ? LIMIT 1`, pid).Scan(&libID); qErr == nil && strings.TrimSpace(libID) != "" {
			if vis != "" && strings.TrimSpace(pack.AppearanceName) != "" {
				_, _ = tx.Exec(`UPDATE appearance_libraries SET name = ?, visual_description = ?, updated_at = ? WHERE id = ?`, strings.TrimSpace(pack.AppearanceName), vis, now, libID)
			} else if vis != "" {
				_, _ = tx.Exec(`UPDATE appearance_libraries SET visual_description = ?, updated_at = ? WHERE id = ?`, vis, now, libID)
			} else {
				_, _ = tx.Exec(`UPDATE appearance_libraries SET name = ?, updated_at = ? WHERE id = ?`, strings.TrimSpace(pack.AppearanceName), now, libID)
			}
		}
	}

	for _, bg := range pack.Backgrounds {
		bgID := strings.TrimSpace(bg.ID)
		if bgID == "" || strings.TrimSpace(bg.Content) == "" {
			continue
		}
		keysJSON, _ := json.Marshal(nonNilStrings(bg.Keys))
		secJSON, _ := json.Marshal(nonNilStrings(bg.SecondaryKeys))
		pos := firstNonEmpty(strings.TrimSpace(bg.Position), "after_char")
		prio := bg.Priority
		if prio == 0 {
			prio = 90
		}
		budget := bg.TokenBudget
		if budget <= 0 {
			budget = 350
		}
		if _, err := tx.Exec(
			`INSERT INTO worldbook_entries (
				id, persona_id, keys_json, secondary_keys_json, comment, content,
				enabled, constant, selective, priority, position, insertion_order, token_budget,
				created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				persona_id = excluded.persona_id,
				keys_json = excluded.keys_json,
				secondary_keys_json = excluded.secondary_keys_json,
				comment = excluded.comment,
				content = excluded.content,
				enabled = excluded.enabled,
				constant = excluded.constant,
				selective = excluded.selective,
				priority = excluded.priority,
				position = excluded.position,
				insertion_order = excluded.insertion_order,
				token_budget = excluded.token_budget,
				updated_at = excluded.updated_at`,
			bgID, pid, string(keysJSON), string(secJSON), bg.Comment, bg.Content,
			boolToInt(bg.Constant), boolToInt(bg.Selective), prio, pos, bg.InsertionOrder, budget,
			now, now,
		); err != nil {
			return err
		}
	}

	if syncWB := strings.TrimSpace(pack.SyncSisterBackground); syncWB != "" {
		if _, err := tx.Exec(`UPDATE worldbook_entries SET content = ?, updated_at = ? WHERE id LIKE 'wb-sisters-%'`, syncWB, now); err != nil {
			return err
		}
	}

	for _, tr := range pack.Traits {
		if strings.TrimSpace(tr.ID) == "" || strings.TrimSpace(tr.Name) == "" {
			continue
		}
		triggersJSON, _ := json.Marshal(nonNilStrings(tr.Triggers))
		weight := tr.Weight
		if weight <= 0 {
			weight = 14
		}
		if _, err := tx.Exec(
			`INSERT INTO persona_traits (
				id, persona_id, name, description, triggers_json, supports_json, conflicts_json,
				source, weight, enabled, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, '[]', '[]', 'private-persona-pack', ?, 1, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				persona_id = excluded.persona_id,
				name = excluded.name,
				description = excluded.description,
				triggers_json = excluded.triggers_json,
				source = excluded.source,
				weight = excluded.weight,
				enabled = excluded.enabled,
				updated_at = excluded.updated_at`,
			tr.ID, pid, tr.Name, tr.Description, string(triggersJSON), weight, now, now,
		); err != nil {
			return err
		}
	}

	for _, s := range pack.Samples {
		if strings.TrimSpace(s.ID) == "" || len(s.Replies) == 0 {
			continue
		}
		tagsJSON, _ := json.Marshal(nonNilStrings(s.Tags))
		repliesJSON, _ := json.Marshal(s.Replies)
		forbJSON, _ := json.Marshal(nonNilStrings(s.Forbidden))
		weight := s.Weight
		if weight <= 0 {
			weight = 48
		}
		if _, err := tx.Exec(
			`INSERT INTO persona_samples (
				id, persona_id, scene_tags_json, relationship_stage, emotion, context,
				candidate_replies_json, forbidden_expressions_json, source, weight, enabled,
				created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'private-persona-pack', ?, 1, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				persona_id = excluded.persona_id,
				scene_tags_json = excluded.scene_tags_json,
				relationship_stage = excluded.relationship_stage,
				emotion = excluded.emotion,
				context = excluded.context,
				candidate_replies_json = excluded.candidate_replies_json,
				forbidden_expressions_json = excluded.forbidden_expressions_json,
				source = excluded.source,
				weight = excluded.weight,
				enabled = excluded.enabled,
				updated_at = excluded.updated_at`,
			s.ID, pid, string(tagsJSON), firstNonEmpty(strings.TrimSpace(s.Stage), "*"),
			firstNonEmpty(strings.TrimSpace(s.Emotion), "自然"), s.Context,
			string(repliesJSON), string(forbJSON), weight, now, now,
		); err != nil {
			return err
		}
	}

	if len(pack.RuntimeProfile) > 0 || len(pack.Catchphrases) > 0 {
		existingProfile := map[string]any{"personaId": pid}
		var currentRaw string
		if qErr := tx.QueryRow(`SELECT profile_json FROM persona_runtime_profiles WHERE persona_id = ?`, pid).Scan(&currentRaw); qErr == nil && strings.TrimSpace(currentRaw) != "" {
			_ = json.Unmarshal([]byte(currentRaw), &existingProfile)
		}
		for k, v := range pack.RuntimeProfile {
			existingProfile[k] = v
		}
		if cleanPhrases := normalizeStringSlice(pack.Catchphrases, 10, 20); len(cleanPhrases) > 0 {
			existingProfile["catchphrases"] = cleanPhrases
		}
		existingProfile["updatedAt"] = now
		if mergedBytes, mErr := json.Marshal(existingProfile); mErr == nil {
			if _, err := tx.Exec(
				`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES (?, ?, ?)`,
				pid, string(mergedBytes), now,
			); err != nil {
				return err
			}
		}
	}

	if pack.VoiceProfile != nil {
		baseProf := voice.DefaultPersonaVoiceProfile(pid)
		edgeVoice := firstNonEmpty(strings.TrimSpace(pack.VoiceProfile.EdgeVoice), baseProf.EdgeVoice)
		edgeRate := firstNonEmpty(strings.TrimSpace(pack.VoiceProfile.EdgeRate), baseProf.EdgeRate)
		edgePitch := firstNonEmpty(strings.TrimSpace(pack.VoiceProfile.EdgePitch), baseProf.EdgePitch)
		styleHint := firstNonEmpty(strings.TrimSpace(pack.VoiceProfile.GeminiStyleHint), baseProf.GeminiStyleHint)
		geminiVoice := firstNonEmpty(strings.TrimSpace(pack.VoiceProfile.GeminiVoice), baseProf.GeminiVoice)
		fishVoice := firstNonEmpty(strings.TrimSpace(pack.VoiceProfile.FishVoice), baseProf.FishVoice)
		grokVoice := firstNonEmpty(strings.TrimSpace(pack.VoiceProfile.GrokVoice), baseProf.GrokVoice)
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO companion_persona_voices (
				persona_id, engine, voice_id, gemini_voice, fish_voice, grok_voice, rate, pitch, style_prompt, updated_at
			) VALUES (?, 'edge', ?, ?, ?, ?, ?, ?, ?, ?)
		`, pid, edgeVoice, geminiVoice, fishVoice, grokVoice, edgeRate, edgePitch, styleHint, now); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	registerPrivatePersonaRuntimeMetadata(pack)
	if len(pack.PresetVideos) > 0 {
		if err := a.registerPrivatePresetVideos(pid, pack.PresetVideos); err != nil {
			return err
		}
	}
	return nil
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
