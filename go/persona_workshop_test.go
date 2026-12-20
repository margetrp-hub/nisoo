package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"erdai-agent-core/internal/voice"
)

func TestPersonaWorkshopCatalogAndAuth(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	// 1. Unauthenticated GET & POST must return 401.
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/companion/persona-workshop/catalog", ""},
		{http.MethodPost, "/api/v1/companion/persona-workshop/preview", `{}`},
		{http.MethodPost, "/api/v1/companion/persona-workshop/create", `{}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		if !rt.handleNativeManagement(rec, req, tc.path) || rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unauth %s %s, got %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 2. Wrong HTTP methods must return 405.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/companion/persona-workshop/catalog"},
		{http.MethodGet, "/api/v1/companion/persona-workshop/preview"},
		{http.MethodGet, "/api/v1/companion/persona-workshop/create"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set(adminTokenHeader, managementAdminToken)
		rec := httptest.NewRecorder()
		if !rt.handleNativeManagement(rec, req, tc.path) || rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405 for %s %s, got %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 3. Valid GET catalog check.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/companion/persona-workshop/catalog", nil)
	req.Header.Set(adminTokenHeader, managementAdminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, "/api/v1/companion/persona-workshop/catalog") || rec.Code != http.StatusOK {
		t.Fatalf("GET catalog failed: %d %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Data PersonaWorkshopCatalog `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	cat := resp.Data
	if cat.Version != "workshop-v1" {
		t.Fatalf("unexpected catalog version: %q", cat.Version)
	}
	if len(cat.Dimensions) != 6 {
		t.Fatalf("expected 6 dimensions, got %d", len(cat.Dimensions))
	}

	wantDims := []struct {
		key      string
		mode     string
		minItems int
	}{
		{"personality", "single_plus_contrast", 8},
		{"speechStyle", "single", 6},
		{"relationship", "single", 6},
		{"traits", "multi_1_3", 10},
		{"voicePreset", "single", 6},
		{"visualPreset", "single", 6},
	}
	for i, want := range wantDims {
		dim := cat.Dimensions[i]
		if dim.Key != want.key || dim.SelectionMode != want.mode {
			t.Fatalf("dim[%d] mismatch: got (%s, %s), want (%s, %s)", i, dim.Key, dim.SelectionMode, want.key, want.mode)
		}
		if len(dim.Items) < want.minItems {
			t.Fatalf("dim %s expected >= %d items, got %d", dim.Key, want.minItems, len(dim.Items))
		}
		for _, item := range dim.Items {
			if item.ID == "" || item.Label == "" || item.PromptFragment == "" {
				t.Fatalf("dim %s item missing required metadata: %+v", dim.Key, item)
			}
		}
	}

	// Verify speechStyle extras, trait extras, visual uniqueness, and voice validity.
	for _, item := range cat.Dimensions[1].Items {
		if item.Extra["maxReplyChars"] == nil || item.Extra["maxReplySentences"] == nil || item.Extra["antiAiRule"] == nil {
			t.Fatalf("speechStyle %s missing extra metadata: %+v", item.ID, item.Extra)
		}
	}
	for _, item := range cat.Dimensions[3].Items {
		if item.Extra["triggers"] == nil || item.Extra["supports"] == nil || item.Extra["conflicts"] == nil {
			t.Fatalf("trait %s missing triggers/supports/conflicts: %+v", item.ID, item.Extra)
		}
	}
	seenLoras := map[string]bool{}
	for _, item := range cat.Dimensions[5].Items {
		loraID, _ := item.Extra["loraId"].(string)
		if strings.TrimSpace(loraID) == "" || item.Extra["triggerWords"] == nil {
			t.Fatalf("visualPreset %s missing loraId/triggerWords: %+v", item.ID, item.Extra)
		}
		if seenLoras[loraID] {
			t.Fatalf("duplicate visual loraId %q", loraID)
		}
		seenLoras[loraID] = true
	}

	for _, vp := range voice.WorkshopVoicePresets() {
		p := vp.Profile
		if !voice.IsValidFishVoice(p.FishVoice) || !voice.IsValidGrokVoice(p.GrokVoice) ||
			!voice.IsValidGeminiVoice(p.GeminiVoice) || !voice.IsValidEdgeVoice(p.EdgeVoice) {
			t.Fatalf("workshop voice preset %s has invalid engine id: %+v", vp.ID, p)
		}
	}

	if len(cat.PresetsFromArchetypes) == 0 {
		t.Fatal("expected non-empty presetsFromArchetypes")
	}
	presetIDs := map[string]bool{}
	for _, preset := range cat.PresetsFromArchetypes {
		presetIDs[preset.ArchetypeID] = true
		res, err := compilePersonaWorkshopBlueprint(preset.Blueprint, true)
		if err != nil {
			t.Fatalf("archetype preset %s blueprint invalid: %v", preset.ArchetypeID, err)
		}
		for _, c := range res.Conflicts {
			if c.Level == "error" {
				t.Fatalf("archetype preset %s has error conflict: %+v", preset.ArchetypeID, c)
			}
			if c.Level == "warn" && !strings.HasPrefix(preset.ArchetypeID, "starter-") {
				t.Fatalf("curated archetype preset %s has warn conflict: %+v", preset.ArchetypeID, c)
			}
		}
	}
	for _, archID := range []string{
		"aqi", "doubao", "qwen", "glm", "grok", "cmei", "gmei", "hajimi", "kmei", "dafeiyu",
		"su-wan", "xia-xingye", "lin-zhixia", "shen-qinghan", "chen-jianan", "bai-luowei", "taotaonai", "zero-cyber", "gu-yan", "lu-yao",
	} {
		if !presetIDs[archID] {
			t.Fatalf("expected presetsFromArchetypes to include public archetype %q", archID)
		}
	}
	wantExtVisual := map[string]string{
		"cmei":         "vis-diamond-glasses",
		"gmei":         "vis-oblong-model",
		"kmei":         "vis-forest-healing",
		"glm":          "vis-diamond-glasses",
		"qwen":         "vis-ancient-jade",
		"grok":         "vis-cyber-neon",
		"su-wan":       "vis-dom-queen",
		"xia-xingye":   "vis-spicy-gyaru",
		"lin-zhixia":   "vis-forest-healing",
		"shen-qinghan": "vis-ancient-jade",
		"chen-jianan":  "vis-office-noir",
		"bai-luowei":   "vis-dom-queen",
		"taotaonai":    "vis-sweet-loli",
		"zero-cyber":   "vis-cyber-neon",
		"gu-yan":       "vis-diamond-glasses",
		"lu-yao":       "vis-wolfcut-band",
	}
	for pid, wantVis := range wantExtVisual {
		bp := inferWorkshopBlueprintForPersona(nativePersona{ID: pid, Name: pid}, personaVoiceRecord{}, nil)
		if bp.VisualPresetID != wantVis {
			t.Fatalf("inferWorkshopBlueprintForPersona(%q) visual=%q, want %q", pid, bp.VisualPresetID, wantVis)
		}
	}
}

func TestPersonaWorkshopPreviewConflictsAndBlocks(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	postPreview := func(bp PersonaWorkshopBlueprint) (int, map[string]any) {
		raw, _ := json.Marshal(bp)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/companion/persona-workshop/preview", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(adminTokenHeader, managementAdminToken)
		rec := httptest.NewRecorder()
		if !rt.handleNativeManagement(rec, req, "/api/v1/companion/persona-workshop/preview") {
			t.Fatal("preview route not handled")
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// 1. Conflicting personality + conflicting traits produce warn conflicts + valid <persona_blocks_v1>.
	code, resp := postPreview(PersonaWorkshopBlueprint{
		Name:                   "江晚吟",
		Tagline:                "高冷外壳下的社牛反差学姐",
		PersonalityPrimaryID:   "cool-aloof",
		PersonalitySecondaryID: "extrovert-bubbly",
		SpeechStyleID:          "wechat-short",
		RelationshipID:         "senior-junior",
		TraitIDs:               []string{"trait-grudge-ledger", "trait-forgive-fast"},
		VoicePresetID:          "voice-cool-queen",
		VisualPresetID:         "vis-teardrop-mole",
		VisualLoraID:           "custom-lora-jiang-v2",
		CustomTraitsNote:       "加班时会一边吐槽一边偷偷点热奶茶",
		CustomVisualNote:       "银边细框眼镜",
		CustomCatchphrases:     []string{"别硬撑了", "小账本记下了"},
	})
	if code != http.StatusOK {
		t.Fatalf("preview status=%d body=%+v", code, resp)
	}
	data := resp["data"].(map[string]any)
	if data["ok"] != true {
		t.Fatalf("expected ok=true, got %+v", data)
	}

	conflictsRaw, _ := json.Marshal(data["conflicts"])
	var conflicts []PersonaWorkshopConflict
	_ = json.Unmarshal(conflictsRaw, &conflicts)
	hasPersonalityWarn := false
	hasTraitWarn := false
	for _, c := range conflicts {
		if c.Level == "warn" && ((c.BlockA == "cool-aloof" && c.BlockB == "extrovert-bubbly") || (c.BlockB == "cool-aloof" && c.BlockA == "extrovert-bubbly")) {
			hasPersonalityWarn = true
		}
		if c.Level == "warn" && ((c.BlockA == "trait-grudge-ledger" && c.BlockB == "trait-forgive-fast") || (c.BlockB == "trait-grudge-ledger" && c.BlockA == "trait-forgive-fast")) {
			hasTraitWarn = true
		}
	}
	if !hasPersonalityWarn || !hasTraitWarn {
		t.Fatalf("expected personality and trait warn conflicts, got %+v", conflicts)
	}

	compiledRaw, _ := json.Marshal(data["compiled"])
	var compiled PersonaWorkshopCompiled
	_ = json.Unmarshal(compiledRaw, &compiled)
	for _, token := range []string{
		"<persona_blocks_v1>",
		"[1.personality]",
		"[2.speech_style]",
		"[3.relationship]",
		"[4.traits]",
		"[5.voice_preset]",
		"[6.visual_preset]",
		"</persona_blocks_v1>",
	} {
		if !strings.Contains(compiled.StructuredBlockPrompt, token) {
			t.Fatalf("structuredBlockPrompt missing %q: %s", token, compiled.StructuredBlockPrompt)
		}
	}
	if strings.Contains(compiled.SystemPrompt, "<persona_blocks_v1>") || strings.Contains(compiled.SystemPrompt, "lora_id=") {
		t.Fatalf("chat systemPrompt should stay clean of internal block/lora metadata: %s", compiled.SystemPrompt)
	}
	if !strings.Contains(compiled.LoraManifestRef, "custom-lora-jiang-v2") {
		t.Fatalf("expected custom visualLoraId in loraManifestRef, got %q", compiled.LoraManifestRef)
	}
	if compiled.SamplesCount < 6 || compiled.WorldbooksCount < 3 || compiled.TraitsCount != 3 {
		t.Fatalf("unexpected compiled counts: samples=%d wb=%d traits=%d", compiled.SamplesCount, compiled.WorldbooksCount, compiled.TraitsCount)
	}

	// 2. >3 traits & unknown block ID produce error-level conflicts in preview.
	code2, resp2 := postPreview(PersonaWorkshopBlueprint{
		Name:                 "测试异常",
		PersonalityPrimaryID: "unknown-personality",
		SpeechStyleID:        "wechat-short",
		RelationshipID:       "roommate-buddy",
		TraitIDs:             []string{"trait-fierce-protect", "trait-night-owl", "trait-food-bribe", "trait-logic-blade"},
		VoicePresetID:        "voice-warm-neighbor",
		VisualPresetID:       "vis-oval-scarf",
	})
	if code2 != http.StatusOK {
		t.Fatalf("preview with errors should still return 200 with error conflicts, got %d", code2)
	}
	data2 := resp2["data"].(map[string]any)
	conflictsRaw2, _ := json.Marshal(data2["conflicts"])
	var conflicts2 []PersonaWorkshopConflict
	_ = json.Unmarshal(conflictsRaw2, &conflicts2)
	errorCount := 0
	for _, c := range conflicts2 {
		if c.Level == "error" {
			errorCount++
		}
	}
	if errorCount < 2 {
		t.Fatalf("expected at least 2 error conflicts (unknown ID + >3 traits), got %+v", conflicts2)
	}
}

func TestPersonaWorkshopCreatePersistenceAndVoiceRegistration(t *testing.T) {
	voice.ResetRuntimePersonaVoiceProfilesForTest()
	defer voice.ResetRuntimePersonaVoiceProfilesForTest()

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	setTestIntegration(t, rt.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "edge", "ttsPersonaIds": []string{"doubao"},
	})
	setTestIntegration(t, rt.configStore.db, "grok_policy", map[string]any{
		"ttsPersonaIds": []string{"doubao"},
	})

	postCreate := func(bp PersonaWorkshopBlueprint) (int, map[string]any) {
		raw, _ := json.Marshal(bp)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/companion/persona-workshop/create", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(adminTokenHeader, managementAdminToken)
		rec := httptest.NewRecorder()
		if !rt.handleNativeManagement(rec, req, "/api/v1/companion/persona-workshop/create") {
			t.Fatal("create route not handled")
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// 1. Validation failures return 400.
	badCode, _ := postCreate(PersonaWorkshopBlueprint{
		Name:                 "",
		PersonalityPrimaryID: "cool-aloof",
		SpeechStyleID:        "crisp-cold",
		RelationshipID:       "cold-boss",
		TraitIDs:             []string{"trait-logic-blade"},
		VoicePresetID:        "voice-cool-queen",
		VisualPresetID:       "vis-oblong-model",
	})
	if badCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty name, got %d", badCode)
	}

	tooManyTraitsCode, _ := postCreate(PersonaWorkshopBlueprint{
		Name:                 "过多特质",
		PersonalityPrimaryID: "cool-aloof",
		SpeechStyleID:        "crisp-cold",
		RelationshipID:       "cold-boss",
		TraitIDs:             []string{"trait-logic-blade", "trait-night-owl", "trait-food-bribe", "trait-fierce-protect"},
		VoicePresetID:        "voice-cool-queen",
		VisualPresetID:       "vis-oblong-model",
	})
	if tooManyTraitsCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for >3 traits, got %d", tooManyTraitsCode)
	}

	// 2. Successful creation with contrast warn allowed.
	code, resp := postCreate(PersonaWorkshopBlueprint{
		Name:                   "沈星眠",
		Tagline:                "熬夜写代码的高冷毒舌搭档",
		PersonalityPrimaryID:   "cool-aloof",
		PersonalitySecondaryID: "tsundere-soft",
		SpeechStyleID:          "crisp-cold",
		RelationshipID:         "midnight-tech-partner",
		TraitIDs:               []string{"trait-logic-blade", "trait-fierce-protect", "trait-night-owl"},
		VoicePresetID:          "voice-ethereal-ancient",
		VisualPresetID:         "vis-wolfcut-band",
		VisualLoraID:           "lora-xingmian-v1",
		CustomTraitsNote:       "凌晨两点会强行把你踢去睡觉",
		CustomVisualNote:       "右耳戴一枚极细银色耳骨夹",
		CustomCatchphrases:     []string{"日志发来", "再熬拔你网线"},
	})
	if code != http.StatusOK {
		t.Fatalf("create failed: %d %+v", code, resp)
	}
	data := resp["data"].(map[string]any)
	pid, _ := data["personaId"].(string)
	if data["ok"] != true || !strings.HasPrefix(pid, "workshop-") {
		t.Fatalf("unexpected create response: %+v", data)
	}

	// Verify personas table fields.
	persona, found, err := rt.configStore.persona("default", pid)
	if err != nil || !found {
		t.Fatalf("persona %s not persisted: found=%v err=%v", pid, found, err)
	}
	if persona.SourceFormat != "workshop" || persona.SourceVersion != "workshop-v1" {
		t.Fatalf("unexpected source metadata: format=%q ver=%q", persona.SourceFormat, persona.SourceVersion)
	}
	if strings.Contains(persona.SystemPrompt, "<persona_blocks_v1>") || !strings.Contains(persona.SystemPrompt, "大语言模型") {
		t.Fatalf("persona systemPrompt unexpected blocks or missing immersion guard: %s", persona.SystemPrompt)
	}

	// Verify persona_traits, persona_samples (>=6), worldbook_entries (>=3).
	var traitCount, sampleCount, wbCount int
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM persona_traits WHERE persona_id = ?`, pid).Scan(&traitCount)
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM persona_samples WHERE persona_id = ?`, pid).Scan(&sampleCount)
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM worldbook_entries WHERE persona_id = ?`, pid).Scan(&wbCount)
	if traitCount != 4 || sampleCount < 6 || wbCount < 3 {
		t.Fatalf("unexpected seeded counts: traits=%d samples=%d wb=%d", traitCount, sampleCount, wbCount)
	}

	var wbBlocksContent, wbVisualContent string
	_ = rt.configStore.db.QueryRow(`SELECT content FROM worldbook_entries WHERE id = ?`, pid+"-wb-ws-blocks-protocol").Scan(&wbBlocksContent)
	_ = rt.configStore.db.QueryRow(`SELECT content FROM worldbook_entries WHERE id = ?`, pid+"-wb-ws-visual-lora").Scan(&wbVisualContent)
	if !strings.Contains(wbBlocksContent, "<persona_blocks_v1>") || !strings.Contains(wbVisualContent, "lora-xingmian-v1") {
		t.Fatalf("worldbooks missing protocol or visual lora anchor: blocks=%q visual=%q", wbBlocksContent, wbVisualContent)
	}

	// Verify runtime profile + voice setting + TTS allowlists + memory voice profile registration.
	prof, err := rt.configStore.personaRuntimeProfile(pid)
	if err != nil || prof.MaxReplyChars == nil || *prof.MaxReplyChars != 80 || prof.MaxReplySentences == nil || *prof.MaxReplySentences != 2 {
		t.Fatalf("runtime profile mismatch: err=%v prof=%+v", err, prof)
	}
	voiceRec, vFound, vErr := rt.configStore.getPersonaVoiceSetting(pid)
	if vErr != nil || !vFound || voiceRec.Engine != "fish" || voiceRec.VoiceID != "7708bff4633b4f55a636fa8075160eca" {
		t.Fatalf("companion_persona_voices mismatch: found=%v err=%v rec=%+v", vFound, vErr, voiceRec)
	}
	runtimeVoice := voice.DefaultPersonaVoiceProfile(pid)
	if runtimeVoice.GeminiVoice != "Vindemiatrix" || runtimeVoice.FishVoice != "7708bff4633b4f55a636fa8075160eca" || runtimeVoice.GrokVoice != "una" {
		t.Fatalf("runtime voice registration mismatch: %+v", runtimeVoice)
	}
	for _, policyID := range []string{"voice_policy", "grok_policy"} {
		var rawCfg string
		if err := rt.configStore.db.QueryRow(`SELECT config_json FROM integration_settings WHERE id = ?`, policyID).Scan(&rawCfg); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(rawCfg, pid) {
			t.Fatalf("expected %s ttsPersonaIds to include %s, got %s", policyID, pid, rawCfg)
		}
	}

	// Verify built-in canonical personas remain intact & RegisterPersonaVoiceProfile is concurrency-safe.
	doubaoBefore := voice.DefaultPersonaVoiceProfile("doubao")
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("workshop-conc-%d", idx)
			voice.RegisterPersonaVoiceProfile(voice.PersonaVoiceProfile{
				PersonaID:   id,
				FishVoice:   "33f931ec7a8749c88cda37f1100a4809",
				GrokVoice:   "ara",
				GeminiVoice: "Callirrhoe",
				EdgeVoice:   "zh-CN-XiaoyiNeural",
			})
			voice.RegisterPersonaVoiceProfile(voice.PersonaVoiceProfile{
				PersonaID: "doubao",
				EdgeVoice: "zh-CN-YunxiNeural",
			})
			_ = voice.DefaultPersonaVoiceProfile(id)
		}(i)
	}
	wg.Wait()
	doubaoAfter := voice.DefaultPersonaVoiceProfile("doubao")
	if doubaoBefore.EdgeVoice != doubaoAfter.EdgeVoice || doubaoBefore.FishVoice != doubaoAfter.FishVoice {
		t.Fatalf("built-in doubao voice mutated: before=%+v after=%+v", doubaoBefore, doubaoAfter)
	}
}
