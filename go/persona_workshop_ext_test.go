package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"erdai-agent-core/internal/voice"
)

func TestPersonaWorkshopBlueprintGetAndHotUpdatePreservesHistory(t *testing.T) {
	voice.ResetRuntimePersonaVoiceProfilesForTest()
	voice.ResetPersonaVoiceProfileOverridesForTest()
	t.Cleanup(func() {
		voice.ResetRuntimePersonaVoiceProfilesForTest()
		voice.ResetPersonaVoiceProfileOverridesForTest()
	})

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	// 1. Create a workshop persona using real catalog IDs.
	createBody, _ := json.Marshal(PersonaWorkshopBlueprint{
		Name:                 "林晚晴",
		Tagline:              "温柔学姐初始版",
		PersonalityPrimaryID: "saintly-gentle",
		SpeechStyleID:        "wechat-short",
		RelationshipID:       "senior-junior",
		TraitIDs:             []string{"trait-food-bribe"},
		VoicePresetID:        "voice-gentle-heal",
		VisualPresetID:       "vis-oval-scarf",
		CustomVisualNote:     "浅色开衫",
	})
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/v1/companion/persona-workshop/create", bytes.NewReader(createBody))
	reqCreate.Header.Set("Content-Type", "application/json")
	reqCreate.Header.Set(adminTokenHeader, managementAdminToken)
	recCreate := httptest.NewRecorder()
	if !rt.handleNativeManagement(recCreate, reqCreate, "/api/v1/companion/persona-workshop/create") || recCreate.Code != http.StatusOK {
		t.Fatalf("create failed: %d %s", recCreate.Code, recCreate.Body.String())
	}
	var createdResp struct {
		Data struct {
			PersonaID string `json:"personaId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recCreate.Body.Bytes(), &createdResp); err != nil || createdResp.Data.PersonaID == "" {
		t.Fatalf("decode create response: %v %s", err, recCreate.Body.String())
	}
	pid := createdResp.Data.PersonaID

	// 2. Seed existing relationship memory that MUST survive hot-update.
	if _, err := rt.configStore.db.Exec(
		`INSERT INTO relationship_memories (id, persona_id, category, title, content, importance, pinned, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"mem-keep-1", pid, "preference", "茶饮偏好", "用户喜欢半糖乌龙茶", 5, 1, "2026-12-05T10:00:00Z", "2026-12-05T10:00:00Z",
	); err != nil {
		t.Fatalf("insert test memory: %v", err)
	}

	// 3. GET blueprint back and verify exact lossless recovery (inferred=false).
	reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/companion/persona-workshop/blueprint/"+pid, nil)
	reqGet.Header.Set(adminTokenHeader, managementAdminToken)
	recGet := httptest.NewRecorder()
	if !rt.handleNativeManagement(recGet, reqGet, "/api/v1/companion/persona-workshop/blueprint/"+pid) || recGet.Code != http.StatusOK {
		t.Fatalf("get blueprint failed: %d %s", recGet.Code, recGet.Body.String())
	}
	var getResp struct {
		Data struct {
			OK        bool                     `json:"ok"`
			Inferred  bool                     `json:"inferred"`
			Blueprint PersonaWorkshopBlueprint `json:"blueprint"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recGet.Body.Bytes(), &getResp); err != nil || !getResp.Data.OK || getResp.Data.Inferred {
		t.Fatalf("unexpected get blueprint resp: %v %+v %s", err, getResp.Data, recGet.Body.String())
	}
	if getResp.Data.Blueprint.PersonalityPrimaryID != "saintly-gentle" || getResp.Data.Blueprint.VoicePresetID != "voice-gentle-heal" {
		t.Fatalf("blueprint mismatch on get: %+v", getResp.Data.Blueprint)
	}

	// 4. PUT hot-update to cool-aloof + scheming-possessive + cool-queen voice + new LoRA ID.
	putBody, _ := json.Marshal(PersonaWorkshopBlueprint{
		Name:                   "林晚晴",
		Tagline:                "腹黑学姐热改版",
		PersonalityPrimaryID:   "cool-aloof",
		PersonalitySecondaryID: "scheming-possessive",
		SpeechStyleID:          "crisp-cold",
		RelationshipID:         "senior-junior",
		TraitIDs:               []string{"trait-grudge-ledger", "trait-fierce-protect"},
		VoicePresetID:          "voice-cool-queen",
		VisualPresetID:         "vis-teardrop-mole",
		VisualLoraID:           "erdai_lin_v9",
		CustomCatchphrases:     []string{"这笔账记下了"},
	})
	reqPut := httptest.NewRequest(http.MethodPut, "/api/v1/companion/persona-workshop/blueprint/"+pid, bytes.NewReader(putBody))
	reqPut.Header.Set("Content-Type", "application/json")
	reqPut.Header.Set(adminTokenHeader, managementAdminToken)
	recPut := httptest.NewRecorder()
	if !rt.handleNativeManagement(recPut, reqPut, "/api/v1/companion/persona-workshop/blueprint/"+pid) || recPut.Code != http.StatusOK {
		t.Fatalf("put hot-update failed: %d %s", recPut.Code, recPut.Body.String())
	}

	// Verify updated persona systemPrompt, runtime profile, voice, and preserved memory.
	pUpdated, found, err := rt.configStore.persona("default", pid)
	if err != nil || !found {
		t.Fatalf("persona missing after hot-update: %v", err)
	}
	if strings.Contains(pUpdated.SystemPrompt, "erdai_lin_v9") || strings.Contains(pUpdated.SystemPrompt, "<persona_blocks_v1>") || !strings.Contains(pUpdated.SystemPrompt, "林晚晴") {
		t.Fatalf("hot-updated systemPrompt should exclude raw lora/block tags and keep persona identity: %s", pUpdated.SystemPrompt)
	}
	voiceRec, vFound, err := rt.configStore.getPersonaVoiceSetting(pid)
	if err != nil || !vFound || voiceRec.Engine != "fish" || voiceRec.VoiceID != "6ce7ea8ada884bf3889fa7c7fb206691" {
		t.Fatalf("expected hot-updated cool queen fish voice, got %+v (found=%v, err=%v)", voiceRec, vFound, err)
	}
	var memContent string
	if err := rt.configStore.db.QueryRow(`SELECT content FROM relationship_memories WHERE id = 'mem-keep-1'`).Scan(&memContent); err != nil || memContent != "用户喜欢半糖乌龙茶" {
		t.Fatalf("relationship memory should be preserved across hot-update, got %q err=%v", memContent, err)
	}
}

func TestPersonaWorkshopExportAndCCv3RoundTrip(t *testing.T) {
	voice.ResetRuntimePersonaVoiceProfilesForTest()
	t.Cleanup(voice.ResetRuntimePersonaVoiceProfilesForTest)

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	bpInput := PersonaWorkshopBlueprint{
		Name:                 "苏月见",
		Tagline:              "月夜书店店主",
		PersonalityPrimaryID: "scheming-possessive",
		SpeechStyleID:        "warm-companion",
		RelationshipID:       "crush-campus",
		TraitIDs:             []string{"trait-grudge-ledger"},
		VoicePresetID:        "voice-sweet-playful",
		VisualPresetID:       "vis-diamond-glasses",
		VisualLoraID:         "erdai_kmei_v3",
	}
	rawCreate, _ := json.Marshal(bpInput)
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/v1/companion/persona-workshop/create", bytes.NewReader(rawCreate))
	reqCreate.Header.Set("Content-Type", "application/json")
	reqCreate.Header.Set(adminTokenHeader, managementAdminToken)
	recCreate := httptest.NewRecorder()
	if !rt.handleNativeManagement(recCreate, reqCreate, "/api/v1/companion/persona-workshop/create") || recCreate.Code != http.StatusOK {
		t.Fatalf("create failed: %d %s", recCreate.Code, recCreate.Body.String())
	}
	var cResp struct {
		Data struct {
			PersonaID string `json:"personaId"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recCreate.Body.Bytes(), &cResp)
	pid := cResp.Data.PersonaID

	// 1. Export as CCv3 JSON and re-decode.
	expJSONPath := "/api/v1/companion/persona-workshop/export/" + pid + "?format=ccv3_json"
	reqJSON := httptest.NewRequest(http.MethodGet, expJSONPath, nil)
	reqJSON.Header.Set(adminTokenHeader, managementAdminToken)
	recJSON := httptest.NewRecorder()
	if !rt.handleNativeManagement(recJSON, reqJSON, "/api/v1/companion/persona-workshop/export/"+pid) || recJSON.Code != http.StatusOK {
		t.Fatalf("export ccv3_json failed: %d %s", recJSON.Code, recJSON.Body.String())
	}
	decJSON, err := decodePersonaCardBytes(recJSON.Body.Bytes(), "card.json")
	if err != nil || decJSON.WorkshopBlueprint == nil || decJSON.WorkshopBlueprint.VisualLoraID != "erdai_kmei_v3" {
		t.Fatalf("ccv3_json roundtrip failed: err=%v bp=%+v", err, decJSON.WorkshopBlueprint)
	}

	// 2. Export as CCv3 PNG and re-decode.
	reqPNG := httptest.NewRequest(http.MethodGet, "/api/v1/companion/persona-workshop/export/"+pid+"?format=ccv3_png", nil)
	reqPNG.Header.Set(adminTokenHeader, managementAdminToken)
	recPNG := httptest.NewRecorder()
	if !rt.handleNativeManagement(recPNG, reqPNG, "/api/v1/companion/persona-workshop/export/"+pid) || recPNG.Code != http.StatusOK {
		t.Fatalf("export ccv3_png failed: %d %s", recPNG.Code, recPNG.Body.String())
	}
	if ct := recPNG.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("expected image/png content type, got %q", ct)
	}
	decPNG, err := decodePersonaCardBytes(recPNG.Body.Bytes(), "card.png")
	if err != nil || decPNG.WorkshopBlueprint == nil || decPNG.WorkshopBlueprint.VoicePresetID != "voice-sweet-playful" || decPNG.WorldbookCount < 3 {
		t.Fatalf("ccv3_png roundtrip failed: err=%v bp=%+v wb=%d", err, decPNG.WorkshopBlueprint, decPNG.WorldbookCount)
	}
}

func TestCompanionTTSWithVoicePresetID(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken
	rt.mediaDir = "" // trigger browser_speech cleanly without network call

	body, _ := json.Marshal(map[string]any{
		"text":          "晚上好，今天这杯乌龙茶给你留了三分糖。",
		"voicePresetId": "voice-sweet-playful",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/voice/tts", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(adminTokenHeader, managementAdminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, "/api/v1/voice/tts") || rec.Code != http.StatusOK {
		t.Fatalf("tts voicePresetId failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			Fallback      string `json:"fallback"`
			VoicePresetID string `json:"voicePresetId"`
			Voice         string `json:"voice"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Data.VoicePresetID != "voice-sweet-playful" || resp.Data.Voice == "" {
		t.Fatalf("unexpected tts preset response: %v %s", err, rec.Body.String())
	}

	// Reject unknown voicePresetId.
	badBody, _ := json.Marshal(map[string]any{"text": "hi", "voicePresetId": "voice-not-exists"})
	reqBad := httptest.NewRequest(http.MethodPost, "/api/v1/voice/tts", bytes.NewReader(badBody))
	reqBad.Header.Set("Content-Type", "application/json")
	reqBad.Header.Set(adminTokenHeader, managementAdminToken)
	recBad := httptest.NewRecorder()
	if !rt.handleNativeManagement(recBad, reqBad, "/api/v1/voice/tts") || recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid voicePresetId, got %d %s", recBad.Code, recBad.Body.String())
	}
}

func TestPersonaWorkshopStandardOriginalStarterPresetsCompileCleanly(t *testing.T) {
	cat := buildPersonaWorkshopCatalog()

	var visualDim *PersonaWorkshopDimension
	for i := range cat.Dimensions {
		if cat.Dimensions[i].Key == "visualPreset" {
			visualDim = &cat.Dimensions[i]
			break
		}
	}
	if visualDim == nil || len(visualDim.Items) < 12 {
		t.Fatalf("expected >= 12 visualPreset items, got %v", visualDim)
	}
	wantVisuals := map[string]bool{
		"vis-cyber-neon":        false,
		"vis-office-noir":       false,
		"vis-forest-healing":    false,
		"vis-warm-sunshine-boy": false,
	}
	for _, item := range visualDim.Items {
		if _, exists := wantVisuals[item.ID]; exists {
			wantVisuals[item.ID] = true
		}
	}
	for id, found := range wantVisuals {
		if !found {
			t.Fatalf("missing new standard visualPreset %s", id)
		}
	}

	wantStarters := map[string]bool{
		"starter-midnight-ramen":     false,
		"starter-cyber-hacker":       false,
		"starter-campus-senior-boy":  false,
		"starter-detective-noir":     false,
		"starter-alchemy-apprentice": false,
		"starter-archivist-ancient":  false,
		"starter-midnight-radio":     false,
		"starter-office-rival":       false,
	}
	for _, preset := range cat.PresetsFromArchetypes {
		res, err := compilePersonaWorkshopBlueprint(preset.Blueprint, true)
		if err != nil {
			t.Fatalf("preset %s failed strict compile: %v", preset.ArchetypeID, err)
		}
		for _, c := range res.Conflicts {
			if c.Level == "error" {
				t.Fatalf("preset %s produced error conflict: %+v", preset.ArchetypeID, c)
			}
		}
		if strings.TrimSpace(res.Compiled.StructuredBlockPrompt) == "" ||
			strings.TrimSpace(res.Compiled.FirstMessage) == "" ||
			strings.TrimSpace(res.Compiled.VoicePresetID) == "" {
			t.Fatalf("preset %s missing compiled outputs: %+v", preset.ArchetypeID, res.Compiled)
		}
		if _, isStarter := wantStarters[preset.ArchetypeID]; isStarter {
			wantStarters[preset.ArchetypeID] = true
		}
	}
	for id, found := range wantStarters {
		if !found {
			t.Fatalf("missing original starter preset %s", id)
		}
	}
}

func TestPersonaWorkshopRichStandardTagCatalogCoverage(t *testing.T) {
	cat := buildPersonaWorkshopCatalog()
	minByKey := map[string]int{
		"personality":  20,
		"speechStyle":  12,
		"relationship": 12,
		"traits":       20,
		"voicePreset":  12,
		"visualPreset": 16,
	}
	gotByKey := map[string]int{}
	for _, dim := range cat.Dimensions {
		gotByKey[dim.Key] = len(dim.Items)
		if want, ok := minByKey[dim.Key]; ok && len(dim.Items) < want {
			t.Fatalf("dimension %s expected >= %d standard tag items, got %d", dim.Key, want, len(dim.Items))
		}
	}
	for k, want := range minByKey {
		if gotByKey[k] < want {
			t.Fatalf("missing or underpopulated dimension %s: got %d < %d", k, gotByKey[k], want)
		}
	}

	combos := []PersonaWorkshopBlueprint{
		{
			Name:                   "御姐示范卡",
			PersonalityPrimaryID:   "dom-queen",
			PersonalitySecondaryID: "elegant-bigsis",
			SpeechStyleID:          "sultry-tease",
			RelationshipID:         "doting-older-sis",
			TraitIDs:               []string{"trait-ice-melts-only-for-you", "trait-double-standard"},
			VoicePresetID:          "voice-dom-queen",
			VisualPresetID:         "vis-dom-queen",
		},
		{
			Name:                   "萝莉示范卡",
			PersonalityPrimaryID:   "sweet-loli",
			PersonalitySecondaryID: "xiao-emo",
			SpeechStyleID:          "cute-coquette",
			RelationshipID:         "clingy-junior",
			TraitIDs:               []string{"trait-headpat-seeker", "trait-clingy-affection"},
			VoicePresetID:          "voice-sweet-loli",
			VisualPresetID:         "vis-sweet-loli",
		},
		{
			Name:                   "社恐宅女示范卡",
			PersonalityPrimaryID:   "shy-introvert",
			PersonalitySecondaryID: "dark-innocent",
			SpeechStyleID:          "acg-danmaku",
			RelationshipID:         "sweetheart-childhood",
			TraitIDs:               []string{"trait-gap-moe", "trait-tsun-warm"},
			VoicePresetID:          "voice-lazy-cozy",
			VisualPresetID:         "vis-shy-hoodie",
		},
		{
			Name:                   "忠犬少年示范卡",
			PersonalityPrimaryID:   "loyal-puppy",
			PersonalitySecondaryID: "milk-fierce",
			SpeechStyleID:          "youth-direct",
			RelationshipID:         "devoted-guardian",
			TraitIDs:               []string{"trait-double-standard", "trait-competitive-pride"},
			VoicePresetID:          "voice-youth-boy",
			VisualPresetID:         "vis-warm-sunshine-boy",
		},
	}
	for _, bp := range combos {
		res, err := compilePersonaWorkshopBlueprint(bp, true)
		if err != nil {
			t.Fatalf("rich tag combo %s failed compile: %v", bp.Name, err)
		}
		for _, c := range res.Conflicts {
			if c.Level == "error" {
				t.Fatalf("rich tag combo %s hit error conflict: %+v", bp.Name, c)
			}
		}
	}
}
