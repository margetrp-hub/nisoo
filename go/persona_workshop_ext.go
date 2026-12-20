// Nisoo Core — Persona Workshop Hot-Update, Blueprint Inference, & CCv3 Export

package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"erdai-agent-core/internal/voice"
)

func (s *coreConfigStore) savePersonaWorkshopBlueprintMeta(personaID string, bp PersonaWorkshopBlueprint) error {
	if s == nil || s.db == nil {
		return errors.New("configuration store is unavailable")
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		return errors.New("persona id is required")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	profileObj := map[string]any{"personaId": pid}
	var existingRaw string
	if err := s.db.QueryRow(`SELECT profile_json FROM persona_runtime_profiles WHERE persona_id = ?`, pid).Scan(&existingRaw); err == nil && strings.TrimSpace(existingRaw) != "" {
		_ = json.Unmarshal([]byte(existingRaw), &profileObj)
	}
	profileObj["personaId"] = pid
	profileObj["workshopBlueprint"] = bp
	profileObj["updatedAt"] = now
	encoded, err := json.Marshal(profileObj)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES (?, ?, ?)`,
		pid, string(encoded), now,
	)
	return err
}

func (s *coreConfigStore) loadPersonaWorkshopBlueprintMeta(personaID string) (PersonaWorkshopBlueprint, bool) {
	if s == nil || s.db == nil {
		return PersonaWorkshopBlueprint{}, false
	}
	var raw string
	if err := s.db.QueryRow(`SELECT profile_json FROM persona_runtime_profiles WHERE persona_id = ?`, strings.TrimSpace(personaID)).Scan(&raw); err != nil || strings.TrimSpace(raw) == "" {
		return PersonaWorkshopBlueprint{}, false
	}
	var wrapper struct {
		WorkshopBlueprint *PersonaWorkshopBlueprint `json:"workshopBlueprint"`
	}
	if err := json.Unmarshal([]byte(raw), &wrapper); err != nil || wrapper.WorkshopBlueprint == nil {
		return PersonaWorkshopBlueprint{}, false
	}
	if strings.TrimSpace(wrapper.WorkshopBlueprint.Name) == "" {
		return PersonaWorkshopBlueprint{}, false
	}
	return *wrapper.WorkshopBlueprint, true
}

func findWorkshopArchetypeBlueprint(archetypeID string) (PersonaWorkshopBlueprint, bool) {
	target := strings.TrimSpace(archetypeID)
	if target == "" {
		return PersonaWorkshopBlueprint{}, false
	}
	for _, p := range buildWorkshopArchetypePresets() {
		if strings.EqualFold(strings.TrimSpace(p.ArchetypeID), target) {
			return p.Blueprint, true
		}
	}
	return PersonaWorkshopBlueprint{}, false
}

func inferWorkshopBlueprintForPersona(persona nativePersona, existingVoice personaVoiceRecord, traits []nativePersonaTrait) PersonaWorkshopBlueprint {
	if bp, ok := findWorkshopArchetypeBlueprint(persona.ID); ok {
		bp.Name = persona.Name
		return bp
	}
	blob := strings.ToLower(strings.Join([]string{
		persona.Name, persona.Description, persona.Personality, persona.Scenario, persona.SystemPrompt, persona.VisualDescription,
		strings.Join(persona.Tags, " "),
	}, " "))

	primary := "saintly-gentle"
	switch {
	case strings.Contains(blob, "高冷") || strings.Contains(blob, "清冷") || strings.Contains(blob, "克制"):
		primary = "cool-aloof"
	case strings.Contains(blob, "腹黑") || strings.Contains(blob, "记仇") || strings.Contains(blob, "偏执"):
		primary = "scheming-possessive"
	case strings.Contains(blob, "毒舌") || strings.Contains(blob, "犀利"):
		primary = "sharp-toxic"
	case strings.Contains(blob, "傲娇") || strings.Contains(blob, "嘴硬"):
		primary = "tsundere-soft"
	case strings.Contains(blob, "微醺") || strings.Contains(blob, "通透"):
		primary = "tipsy-mature"
	case strings.Contains(blob, "社牛") || strings.Contains(blob, "自来熟"):
		primary = "extrovert-bubbly"
	case strings.Contains(blob, "电波") || strings.Contains(blob, "元气"):
		primary = "hyper-chuuni"
	case strings.Contains(blob, "摸鱼") || strings.Contains(blob, "躺平"):
		primary = "lazy-slacker"
	}

	speech := "wechat-short"
	switch {
	case strings.Contains(blob, "惜字如金") || strings.Contains(blob, "冷短句") || strings.Contains(blob, "极简"):
		speech = "crisp-cold"
	case strings.Contains(blob, "古风") || strings.Contains(blob, "古韵") || strings.Contains(blob, "师尊"):
		speech = "ancient-vernacular"
	case strings.Contains(blob, "港风") || strings.Contains(blob, "飒爽"):
		speech = "hk-breezy"
	case strings.Contains(blob, "慵懒") || strings.Contains(blob, "慢半拍"):
		speech = "lazy-drawl"
	case strings.Contains(blob, "网感") || strings.Contains(blob, "接梗"):
		speech = "meme-energetic"
	case strings.Contains(blob, "温柔") || strings.Contains(blob, "陪伴"):
		speech = "warm-companion"
	}

	rel := "roommate-buddy"
	switch {
	case strings.Contains(blob, "青梅"):
		rel = "childhood-frenemy"
	case strings.Contains(blob, "学姐") || strings.Contains(blob, "学妹") || strings.Contains(blob, "校园"):
		rel = "senior-junior"
	case strings.Contains(blob, "老板") || strings.Contains(blob, "上司") || strings.Contains(blob, "总监"):
		rel = "cold-boss"
	case strings.Contains(blob, "白月光") || strings.Contains(blob, "校花") || strings.Contains(blob, "暗恋"):
		rel = "crush-campus"
	case strings.Contains(blob, "黑客") || strings.Contains(blob, "搭档") || strings.Contains(blob, "代码"):
		rel = "midnight-tech-partner"
	case strings.Contains(blob, "居酒屋") || strings.Contains(blob, "树洞"):
		rel = "tavern-confidant"
	}

	voicePresetID := ""
	voicePresets := voice.WorkshopVoicePresets()
	if strings.TrimSpace(existingVoice.VoiceID) != "" {
		for _, vp := range voicePresets {
			if vp.Profile.EdgeVoice == existingVoice.VoiceID || vp.Profile.FishVoice == existingVoice.VoiceID || vp.Profile.GrokVoice == existingVoice.VoiceID {
				voicePresetID = vp.ID
				break
			}
		}
	}
	if voicePresetID == "" {
		inferredVoice := voice.DefaultPersonaVoiceProfile(persona.ID)
		for _, vp := range voicePresets {
			if vp.Profile.FishVoice == inferredVoice.FishVoice || vp.Profile.EdgeVoice == inferredVoice.EdgeVoice {
				voicePresetID = vp.ID
				break
			}
		}
	}
	if voicePresetID == "" && len(voicePresets) > 0 {
		voicePresetID = voicePresets[0].ID
	}

	visID := "vis-oval-scarf"
	switch strings.ToLower(strings.TrimSpace(persona.ID)) {
	case "dafeiyu":
		visID = "vis-round-whale"
	case "hajimi":
		visID = "vis-cat-sharp"
	case "cmei", "glm", "gu-yan":
		visID = "vis-diamond-glasses"
	case "gmei":
		visID = "vis-oblong-model"
	case "kmei", "lin-zhixia":
		visID = "vis-forest-healing"
	case "aqi":
		visID = "vis-teardrop-mole"
	case "doubao":
		visID = "vis-oval-scarf"
	case "qwen", "shen-qinghan":
		visID = "vis-ancient-jade"
	case "grok", "zero-cyber":
		visID = "vis-cyber-neon"
	case "su-wan", "bai-luowei":
		visID = "vis-dom-queen"
	case "xia-xingye":
		visID = "vis-spicy-gyaru"
	case "chen-jianan":
		visID = "vis-office-noir"
	case "taotaonai":
		visID = "vis-sweet-loli"
	case "lu-yao":
		visID = "vis-wolfcut-band"
	}

	traitIDs := make([]string, 0, 3)
	for _, tr := range traits {
		if strings.HasPrefix(tr.Source, personaWorkshopVersion+":") {
			tid := strings.TrimPrefix(tr.Source, personaWorkshopVersion+":")
			if tid != "custom" && len(traitIDs) < 3 {
				if _, valid := findTraitBlock(tid); valid {
					traitIDs = append(traitIDs, tid)
				}
			}
		}
	}
	if len(traitIDs) == 0 {
		traitIDs = []string{"trait-fierce-protect", "trait-blush-when-praised"}
	}

	tagline := firstNonEmpty(truncateRunes(strings.TrimSpace(persona.Personality), 42), "可热编辑的专属伙伴")
	return PersonaWorkshopBlueprint{
		Name:                 persona.Name,
		Tagline:              tagline,
		PersonalityPrimaryID: primary,
		SpeechStyleID:        speech,
		RelationshipID:       rel,
		TraitIDs:             traitIDs,
		VoicePresetID:        voicePresetID,
		VisualPresetID:       visID,
		CustomVisualNote:     truncateRunes(strings.TrimSpace(persona.VisualDescription), 120),
	}
}

func (s *coreConfigStore) getPersonaWorkshopBlueprint(personaID string) (PersonaWorkshopBlueprint, PersonaWorkshopCompiled, []PersonaWorkshopConflict, bool, error) {
	if s == nil || s.db == nil {
		return PersonaWorkshopBlueprint{}, PersonaWorkshopCompiled{}, nil, false, errors.New("configuration store is unavailable")
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		return PersonaWorkshopBlueprint{}, PersonaWorkshopCompiled{}, nil, false, coreInvalid("personaId 不能为空")
	}
	ns := "default"
	persona, found, err := s.persona(ns, pid)
	if err != nil {
		return PersonaWorkshopBlueprint{}, PersonaWorkshopCompiled{}, nil, false, err
	}
	if !found {
		return PersonaWorkshopBlueprint{}, PersonaWorkshopCompiled{}, nil, false, &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "角色不存在：" + pid}
	}

	inferred := false
	bp, ok := s.loadPersonaWorkshopBlueprintMeta(pid)
	if !ok {
		inferred = true
		existingVoice, _, _ := s.getPersonaVoiceSetting(pid)
		traitsPage, _ := s.listPersonaTraits(ns, pid, 20, 0)
		bp = inferWorkshopBlueprintForPersona(persona, existingVoice, traitsPage.Items)
	}

	res, err := compilePersonaWorkshopBlueprint(bp, false)
	if err != nil {
		return bp, PersonaWorkshopCompiled{}, nil, inferred, err
	}
	if linkedIDs, lErr := s.listPersonaLinkedWorldbookIDs(pid); lErr == nil {
		res.Blueprint.SharedWorldbookIDs = &linkedIDs
	}
	return res.Blueprint, res.Compiled, res.Conflicts, inferred, nil
}

// hotUpdatePersonaFromWorkshopBlueprint recompiles 6-dimension blocks in place for an existing persona
// without deleting conversation sessions, messages, or relationship memories.
func (s *coreConfigStore) hotUpdatePersonaFromWorkshopBlueprint(personaID string, raw PersonaWorkshopBlueprint) (nativePersona, workshopCompileResult, error) {
	if s == nil || s.db == nil {
		return nativePersona{}, workshopCompileResult{}, errors.New("configuration store is unavailable")
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		return nativePersona{}, workshopCompileResult{}, coreInvalid("personaId 不能为空")
	}
	ns := "default"
	currentPersona, found, err := s.persona(ns, pid)
	if err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}
	if !found {
		return nativePersona{}, workshopCompileResult{}, &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "角色不存在：" + pid}
	}

	compiledRes, err := compilePersonaWorkshopBlueprint(raw, true)
	if err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}
	comp := compiledRes.Compiled
	tags := append([]string(nil), comp.Tags...)
	msgExample := fmt.Sprintf("<START>\n{{user}}: %s，在忙吗\n{{char}}: %s\n{{user}}: 今天有点累了\n{{char}}: 过来歇会儿吧，有事慢慢讲，我一直在。", comp.Name, comp.FirstMessage)

	nextPersona, err := personaPayloadValues(corePersonaPayload{
		Name:                    &comp.Name,
		Description:             &comp.Description,
		Personality:             &comp.Personality,
		Scenario:                &comp.Scenario,
		FirstMessage:            &comp.FirstMessage,
		SystemPrompt:            &comp.SystemPrompt,
		PostHistoryInstructions: &comp.PostHistory,
		MessageExample:          &msgExample,
		Tags:                    &tags,
		VisualDescription:       &comp.VisualDescription,
	}, currentPersona)
	if err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	altJSON, _ := json.Marshal(nonNilStrings(nextPersona.AlternateGreetings))
	tagsJSON, _ := json.Marshal(nonNilStrings(nextPersona.Tags))

	tx, err := s.db.Begin()
	if err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`
		UPDATE personas SET name = ?, description = ?, personality = ?, scenario = ?, first_message = ?,
			system_prompt = ?, post_history_instructions = ?, message_example = ?,
			alternate_greetings_json = ?, tags_json = ?, creator = ?, character_version = ?,
			source_format = ?, source_version = ?, avatar_data_uri = ?, visual_description = ?, updated_at = ?
		WHERE namespace = ? AND id = ?
	`, nextPersona.Name, nextPersona.Description, nextPersona.Personality, nextPersona.Scenario, nextPersona.FirstMessage,
		nextPersona.SystemPrompt, nextPersona.PostHistoryInstructions, nextPersona.MessageExample,
		string(altJSON), string(tagsJSON), nextPersona.Creator, nextPersona.CharacterVersion,
		nextPersona.SourceFormat, nextPersona.SourceVersion, nextPersona.AvatarDataURI, nextPersona.VisualDescription,
		now, ns, pid); err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}

	// Replace only workshop-managed traits, samples & worldbooks atomically inside tx, preserving user memories/conversations.
	if _, err := tx.Exec(`DELETE FROM persona_traits WHERE persona_id = ? AND source LIKE ?`, pid, personaWorkshopVersion+":%"); err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}
	if _, err := tx.Exec(`DELETE FROM persona_samples WHERE persona_id = ? AND id LIKE ?`, pid, pid+"-arch-ws-%"); err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}
	if _, err := tx.Exec(`DELETE FROM worldbook_entries WHERE persona_id = ? AND id LIKE ?`, pid, pid+"-wb-ws-%"); err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}
	if err := insertWorkshopTraitsSamplesWorldbooksTx(tx, pid, "erdai-workshop | "+pid, compiledRes, now); err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}

	// Force-refresh runtime profile fields + persisted workshopBlueprint inside the same transaction.
	profileObj := map[string]any{"personaId": pid}
	var existingRaw string
	if qErr := tx.QueryRow(`SELECT profile_json FROM persona_runtime_profiles WHERE persona_id = ?`, pid).Scan(&existingRaw); qErr == nil && strings.TrimSpace(existingRaw) != "" {
		_ = json.Unmarshal([]byte(existingRaw), &profileObj)
	}
	profileObj["personaId"] = pid
	profileObj["maxReplyChars"] = comp.MaxReplyChars
	profileObj["maxReplySentences"] = comp.MaxReplySentences
	profileObj["expressionPrompt"] = comp.ExpressionPrompt
	profileObj["visualPromptOverride"] = comp.VisualOverride
	profileObj["catchphrases"] = comp.Catchphrases
	profileObj["workshopBlueprint"] = compiledRes.Blueprint
	profileObj["updatedAt"] = now
	if encodedProfile, mErr := json.Marshal(profileObj); mErr == nil {
		if _, execErr := tx.Exec(
			`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES (?, ?, ?)`,
			pid, string(encodedProfile), now,
		); execErr != nil {
			return nativePersona{}, workshopCompileResult{}, fmt.Errorf("hot-update runtime profile %s: %w", pid, execErr)
		}
	}
	if err := tx.Commit(); err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}

	// Refresh voice binding in both memory & SQLite (Override ensures built-in archetypes can also hot-swap voice).
	vp := compiledRes.Voice.Profile
	vp.PersonaID = pid
	voice.RegisterPersonaVoiceProfile(vp)
	voice.RegisterPersonaVoiceProfileOverride(pid, vp)
	if _, vErr := s.upsertPersonaVoiceSetting(s.preferredDefaultVoiceRecord(pid, vp)); vErr != nil {
		return nativePersona{}, workshopCompileResult{}, fmt.Errorf("hot-update workshop voice %s: %w", pid, vErr)
	}
	if err := s.appendPersonaToTTSPolicyAllowlists(pid, now); err != nil {
		return nativePersona{}, workshopCompileResult{}, err
	}
	ensurePersonaWorkshopLinkSync(s, ns, pid, compiledRes.Blueprint.SharedWorldbookIDs)

	updated, _, _ := s.persona(ns, pid)
	return updated, compiledRes, nil
}

func (a *AgentRuntime) handlePersonaWorkshopBlueprintItem(w http.ResponseWriter, r *http.Request, path string) error {
	pid := strings.TrimSpace(strings.TrimPrefix(path, "/api/v1/companion/persona-workshop/blueprint/"))
	if pid == "" || strings.Contains(pid, "/") {
		return coreInvalid("无效的角色 ID")
	}
	switch r.Method {
	case http.MethodGet:
		bp, compiled, conflicts, inferred, err := a.configStore.getPersonaWorkshopBlueprint(pid)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":        true,
			"personaId": pid,
			"inferred":  inferred,
			"blueprint": bp,
			"compiled":  compiled,
			"conflicts": conflicts,
		})
		return nil

	case http.MethodPut:
		var bp PersonaWorkshopBlueprint
		if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&bp); err != nil {
			return coreInvalid("请求体 JSON 格式有误")
		}
		persona, res, err := a.configStore.hotUpdatePersonaFromWorkshopBlueprint(pid, bp)
		if err != nil {
			return err
		}
		_ = a.configStore.mgmtAudit("persona_workshop_hot_update", "persona", persona.ID, []string{"workshop", personaWorkshopVersion, res.Blueprint.VisualPresetID})
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":        true,
			"personaId": persona.ID,
			"persona":   persona,
			"conflicts": res.Conflicts,
			"compiled":  res.Compiled,
			"blueprint": res.Blueprint,
		})
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) handlePersonaWorkshopExport(w http.ResponseWriter, r *http.Request, path string) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	pid := strings.TrimSpace(strings.TrimPrefix(path, "/api/v1/companion/persona-workshop/export/"))
	if pid == "" || strings.Contains(pid, "/") {
		return coreInvalid("无效的角色 ID")
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "ccv3_png"
	}

	bp, _, _, _, err := a.configStore.getPersonaWorkshopBlueprint(pid)
	if err != nil {
		return err
	}

	safeName := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, pid)
	if safeName == "" {
		safeName = "persona"
	}

	if format == "blueprint" {
		rawBP, mErr := json.MarshalIndent(bp, "", "  ")
		if mErr != nil {
			return mErr
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-blueprint.json"`, safeName))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rawBP)
		return nil
	}

	persona, found, err := a.configStore.persona("default", pid)
	if err != nil {
		return err
	}
	if !found {
		return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "角色不存在：" + pid}
	}
	wbPage, err := a.configStore.listWorldbook("default", pid, 200, 0)
	if err != nil {
		return err
	}
	ccv3JSON, charaJSON, err := encodePersonaCardWithBlueprint(persona, wbPage.Items, &bp)
	if err != nil {
		return err
	}

	switch format {
	case "ccv3_json", "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-ccv3.json"`, safeName))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(ccv3JSON)
		return nil

	case "ccv3_png", "png":
		var basePNG []byte
		if strings.HasPrefix(persona.AvatarDataURI, "data:image/png;base64,") {
			if decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimPrefix(persona.AvatarDataURI, "data:image/png;base64,")); decErr == nil {
				basePNG = decoded
			}
		}
		pngBytes, pErr := embedCardJSONIntoPNG(basePNG, ccv3JSON, charaJSON)
		if pErr != nil {
			return pErr
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-ccv3.png"`, safeName))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Export-Timestamp", time.Now().UTC().Format(time.RFC3339))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pngBytes)
		return nil

	default:
		return coreInvalid("不支持的导出格式：" + format)
	}
}
