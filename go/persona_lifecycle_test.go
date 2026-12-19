package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"erdai-agent-core/internal/voice"
)

func testSolidPNGBase64(t *testing.T, w, h int, clr color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, clr)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestPersonaLifecycleCreateReadyAvatarRefReadinessAndDeleteCleanup(t *testing.T) {
	rt := newIdleRuntime(t)
	rt.adminToken = testAdminToken
	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir

	// Configure global voice_policy to gemini with an explicit allowlist.
	voicePolicyJSON := `{"ttsEnabled":true,"ttsEngine":"gemini","ttsModel":"gemini-3.8-flash-tts","ttsPersonaIds":["doubao","xiaoman"]}`
	if _, err := rt.configStore.db.Exec(
		`INSERT INTO integration_settings (id, config_json, updated_at) VALUES ('voice_policy', ?, '2026-12-06T00:00:00Z')
		 ON CONFLICT(id) DO UPDATE SET config_json = excluded.config_json, updated_at = excluded.updated_at`,
		voicePolicyJSON,
	); err != nil {
		t.Fatal(err)
	}

	avatarURI := testSolidPNGBase64(t, 64, 64, color.NRGBA{190, 140, 210, 255})
	createResp := nativeConfigRequest(t, rt, http.MethodPost, "/api/v1/personas", map[string]any{
		"id":                "suwan",
		"namespace":         "default",
		"name":              "苏晚",
		"description":       "清冷独立女摄影师",
		"personality":       "慢热内敛但认真护短",
		"visualDescription": "黑色长卷发、极简米色风衣",
		"avatarDataUri":     avatarURI,
	}, "admin")
	if createResp.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/personas status = %d body = %s", createResp.Code, createResp.Body.String())
	}

	// Verify runtime profile + cross-engine voice + allowlist + avatar primary identity ref.
	prof, err := rt.configStore.personaRuntimeProfile("suwan")
	if err != nil || strings.TrimSpace(prof.ExpressionPrompt) == "" {
		t.Fatalf("expected auto-created runtime profile with expressionPrompt, got %+v err=%v", prof, err)
	}
	voiceRec, foundVoice, err := rt.configStore.getPersonaVoiceSetting("suwan")
	if err != nil || !foundVoice || voiceRec.Engine != "gemini" || voiceRec.GeminiVoice == "" || voiceRec.FishVoice == "" {
		t.Fatalf("expected gemini+fish persisted voice record for suwan, got found=%v rec=%+v err=%v", foundVoice, voiceRec, err)
	}
	allowSet, wildcard := rt.configStore.ttsAllowlistStatus()
	if wildcard || !allowSet["suwan"] {
		t.Fatalf("expected suwan auto-appended to ttsPersonaIds allowlist, got allowSet=%v wildcard=%v", allowSet, wildcard)
	}

	// Readiness report must reflect full voice + primary reference + prompt readiness.
	readinessResp := nativeConfigRequest(t, rt, http.MethodGet, "/api/v1/personas/readiness?namespace=default", nil, "admin")
	if readinessResp.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/personas/readiness status = %d body = %s", readinessResp.Code, readinessResp.Body.String())
	}
	var readyEnv struct {
		Data struct {
			ByID map[string]personaReadinessItem `json:"byId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(readinessResp.Body.Bytes(), &readyEnv); err != nil {
		t.Fatalf("unmarshal readiness: %v", err)
	}
	suwanReady, ok := readyEnv.Data.ByID["suwan"]
	if !ok {
		t.Fatalf("expected suwan in readiness map, got keys=%v", len(readyEnv.Data.ByID))
	}
	if !suwanReady.HasPrompt || !suwanReady.HasRuntimeProfile || !suwanReady.HasPrimaryReference || !suwanReady.VoiceReady || !suwanReady.InTTSAllowlist || suwanReady.ReadyScore < 4 {
		t.Fatalf("unexpected suwan readiness report: %+v", suwanReady)
	}

	// Verify deleting persona cleans up voices, runtime profiles, and voice_policy allowlist.
	delResp := nativeConfigRequest(t, rt, http.MethodDelete, "/api/v1/personas/suwan?namespace=default", nil, "admin")
	if delResp.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/personas/suwan status = %d body = %s", delResp.Code, delResp.Body.String())
	}
	if _, stillFound, _ := rt.configStore.getPersonaVoiceSetting("suwan"); stillFound {
		t.Fatalf("expected companion_persona_voices row removed on persona deletion")
	}
	allowAfter, _ := rt.configStore.ttsAllowlistStatus()
	if allowAfter["suwan"] {
		t.Fatalf("expected suwan removed from ttsPersonaIds after deletion, got %v", allowAfter)
	}
}

func TestPersonaLifecycleWorkshopRestartHydrationCustomAnchorsAndLegacySceneBypass(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "core.sqlite3")
	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}

	store, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatalf("openCoreConfigStore initial: %v", err)
	}
	store.mediaDir = mediaDir

	// Global voice_policy = gemini
	_, _ = store.db.Exec(
		`INSERT INTO integration_settings (id, config_json, updated_at) VALUES ('voice_policy', ?, '2026-12-06T00:00:00Z')
		 ON CONFLICT(id) DO UPDATE SET config_json = excluded.config_json, updated_at = excluded.updated_at`,
		`{"ttsEnabled":true,"ttsEngine":"gemini","ttsModel":"gemini-3.8-flash-tts"}`,
	)

	bookName := "独立乐队共享世界书"
	wb, err := store.createSharedWorldbook("default", sharedWorldbookPayload{
		Name:       &bookName,
		PersonaIDs: &[]string{"xiaoman"},
	})
	if err != nil {
		t.Fatalf("createSharedWorldbook: %v", err)
	}

	cat := buildPersonaWorkshopCatalog()
	if len(cat.PresetsFromArchetypes) == 0 {
		t.Fatalf("expected archetype presets in workshop catalog")
	}
	bp := cat.PresetsFromArchetypes[0].Blueprint
	bp.Name = "林星野"
	wbIDs := []string{wb.ID}
	bp.SharedWorldbookIDs = &wbIDs

	created, _, err := store.createPersonaFromWorkshopBlueprint(bp)
	if err != nil {
		t.Fatalf("createPersonaFromWorkshopBlueprint: %v", err)
	}
	linkedIDs, err := store.listPersonaLinkedWorldbookIDs(created.ID)
	if err != nil || len(linkedIDs) != 1 || linkedIDs[0] != wb.ID {
		t.Fatalf("expected workshop shared worldbook link %s, got %v err=%v", wb.ID, linkedIDs, err)
	}

	// Custom cross-engine voice save.
	if _, err := store.upsertPersonaVoiceSetting(personaVoiceRecord{
		PersonaID:   created.ID,
		Engine:      "gemini",
		VoiceID:     "Erinome",
		GeminiVoice: "Erinome",
		FishVoice:   "7708bff4633b4f55a636fa8075160eca",
		GrokVoice:   "una",
		StylePrompt: "清澈冷静的夜晚电台口吻",
	}); err != nil {
		t.Fatalf("upsertPersonaVoiceSetting: %v", err)
	}

	// Set custom appearance anchors on the bound library.
	var libID string
	if err := store.db.QueryRow(`SELECT library_id FROM persona_appearance_libraries WHERE persona_id = ? LIMIT 1`, created.ID).Scan(&libID); err != nil || libID == "" {
		t.Fatalf("expected bound appearance library for %s, got %q err=%v", created.ID, libID, err)
	}
	facial := "22岁右眼下方月牙泪痣与深青波浪发"
	motif := "左耳三颗星芒银耳钉"
	motion := "轻撩发丝展现银耳钉并微微点头"
	if _, foundLib, err := store.updateAppearanceLibrary("default", libID, appearanceLibraryPayload{
		FacialAnchor:      &facial,
		DailyMotifAnchor:  &motif,
		VideoMotionAnchor: &motion,
	}, nil); err != nil || !foundLib {
		t.Fatalf("updateAppearanceLibrary anchors failed: found=%v err=%v", foundLib, err)
	}

	// Update runtime profile addressKeywords and confirm workshopBlueprint is preserved!
	rtHelper := &AgentRuntime{configStore: store, adminToken: testAdminToken}
	rpPut := nativeConfigRequest(t, rtHelper, http.MethodPut, "/api/v1/personas/runtime-profiles/"+created.ID, map[string]any{
		"addressKeywords": []string{"星星", "星野"},
	}, "admin")
	if rpPut.Code != http.StatusOK {
		t.Fatalf("PUT runtime-profile status = %d body = %s", rpPut.Code, rpPut.Body.String())
	}
	if _, hasBP := store.loadPersonaWorkshopBlueprintMeta(created.ID); !hasBP {
		t.Fatalf("expected workshopBlueprint preserved after runtime-profile PUT update")
	}

	// Simulate full service restart: clear in-memory voice caches, close DB, and reopen.
	_ = store.Close()
	voice.ResetPersonaVoiceProfileOverridesForTest()
	voice.ResetRuntimePersonaVoiceProfilesForTest()

	reopened, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer reopened.Close()

	hydratedProfile := voice.DefaultPersonaVoiceProfile(created.ID)
	if hydratedProfile.GeminiVoice != "Erinome" || hydratedProfile.FishVoice != "7708bff4633b4f55a636fa8075160eca" || hydratedProfile.GeminiStyleHint != "清澈冷静的夜晚电台口吻" {
		t.Fatalf("expected hydrated dynamic voice across restart, got %+v", hydratedProfile)
	}

	// Dynamic alias peer candid detection + DB visual anchors without hardcoded persona IDs.
	targetID, targetName, ok := detectSinglePeerPhotoTargetWithStore(reopened, "xiaoman", "去偷拍一下星星发张照片")
	if !ok || targetID != created.ID || targetName != "林星野" {
		t.Fatalf("expected custom peer alias match for 星星 -> %s (林星野), got ok=%v id=%q name=%q", created.ID, ok, targetID, targetName)
	}
	if gotFacial := ensembleMemberFacialAnchorWithStore(reopened, created.ID); gotFacial != facial {
		t.Fatalf("facial anchor mismatch: got %q want %q", gotFacial, facial)
	}
	if gotMotif := personaDailyCosMotifAnchorWithStore(reopened, created.ID); gotMotif != motif {
		t.Fatalf("motif anchor mismatch: got %q want %q", gotMotif, motif)
	}
	if gotMotion := personaVideoMotionAnchorWithStore(reopened, created.ID); gotMotion != motion {
		t.Fatalf("motion anchor mismatch: got %q want %q", gotMotion, motion)
	}

	// Legacy 12-scene pool detection must flag legacy pool while preserving user custom scenes.
	if !isLegacyBuiltinStyleScenePool([]string{"有杯碟的咖啡店外摆", "便利店门口的路边", "河畔散步道", "公园长椅旁"}) {
		t.Fatalf("expected legacy 12-scene subset to be detected as legacy pool")
	}
	if isLegacyBuiltinStyleScenePool([]string{"雨夜街角", "傍晚河边"}) {
		t.Fatalf("expected user custom scenes NOT to be flagged as legacy pool")
	}
}
