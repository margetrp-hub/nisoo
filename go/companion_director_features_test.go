package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nisoo-core/internal/voice"
)

func newDirectorTestRuntime(t *testing.T) *AgentRuntime {
	t.Helper()
	rt := newIdleRuntime(t)
	rt.adminToken = managementAdminToken
	rt.runtimeToken = managementRuntimeToken
	rt.mediaDir = t.TempDir()
	return rt
}

func TestOOCDirectorParsingAndPersistence(t *testing.T) {
	// Reserved tags and markdown links must NOT be captured as OOC directives.
	keep := parseOOCDirectorDirectives("看下 [文档](https://example.com) 和 [muse:boyfriend-pov] 还有 [laugh]")
	if keep.HasDirectives {
		t.Fatalf("expected no OOC directives for markdown link/muse/laugh, got %#v", keep.Directives)
	}

	// Hybrid message should extract directives and leave clean natural text.
	hybrid := parseOOCDirectorDirectives("[这轮不出图] [换装：米白针织开衫配百褶裙] 今天下班路上风好大呀")
	if !hybrid.HasDirectives || len(hybrid.Directives) != 2 {
		t.Fatalf("expected 2 OOC directives, got %#v", hybrid)
	}
	if hybrid.RemainingText != "今天下班路上风好大呀" {
		t.Fatalf("unexpected remaining text: %q", hybrid.RemainingText)
	}

	rt := newDirectorTestRuntime(t)
	applied, err := rt.applyOOCDirectorDirectives("sess-ooc-1", "aqi", []string{
		"切换文字",
		"跳到新场景：傍晚书房/20:15/泡好手冲咖啡",
		"换装：暖灰针织马甲配白衬衫",
		"约定：九点一起看电影",
		"分场景：日常走API，二次元走ComfyUI",
		"启用技能：mystery-script",
		"查看当前设定",
		"查看当前场景",
	})
	if err != nil {
		t.Fatalf("applyOOCDirectorDirectives failed: %v", err)
	}
	if applied.State.VoiceMode != "text" ||
		applied.State.Location != "傍晚书房" ||
		applied.State.TimeOfDay != "20:15" ||
		applied.State.CurrentOutfit != "暖灰针织马甲配白衬衫" ||
		applied.State.PendingPromise != "九点一起看电影" ||
		applied.State.ImageChannel != imageChannelByScene ||
		applied.State.SceneChannelMap["二次元"] != "comfyui" ||
		applied.State.SceneChannelMap["日常"] != "api" {
		t.Fatalf("unexpected persisted director state: %#v", applied.State)
	}
	if !isSkillExplicitlyActivated("file:mystery-script", applied.State.ActiveIsolatedSkills) {
		t.Fatalf("expected mystery-script activated, got %#v", applied.State.ActiveIsolatedSkills)
	}
	if !strings.Contains(applied.ReadOnlyReport, "傍晚书房") || !strings.Contains(applied.ReadOnlyReport, "纯文字") {
		t.Fatalf("expected read-only report to contain scene and voice mode, got: %s", applied.ReadOnlyReport)
	}

	// Reload from SQLite and verify round-trip + HTTP GET/PUT.
	reloaded, err := rt.configStore.loadCompanionDirectorState("sess-ooc-1", "aqi")
	if err != nil || reloaded.Location != "傍晚书房" || reloaded.CurrentOutfit != "暖灰针织马甲配白衬衫" {
		t.Fatalf("SQLite reload mismatch: err=%v state=%#v", err, reloaded)
	}

	// Verify scene continuity prompt formatting.
	sysPrompt := formatSceneContinuityPrompt(reloaded)
	if !strings.Contains(sysPrompt, "傍晚书房") || !strings.Contains(sysPrompt, "暖灰针织马甲配白衬衫") {
		t.Fatalf("unexpected scene continuity system prompt: %s", sysPrompt)
	}
	visPrompt := formatSceneVisualContinuityPrompt(reloaded, "拍一张窗边生活照")
	if !strings.Contains(visPrompt, "暖灰针织马甲配白衬衫") {
		t.Fatalf("expected outfit anchor in visual prompt, got: %s", visPrompt)
	}
	visOverride := formatSceneVisualContinuityPrompt(reloaded, "换装穿浅蓝连衣裙拍一张")
	if strings.Contains(visOverride, "暖灰针织马甲配白衬衫") {
		t.Fatalf("explicit outfit change should not lock old outfit: %s", visOverride)
	}

	// Pure OOC message via /api/v1/mobile/chat/stream should return ooc=true without calling LLM.
	rec := managementRequest(t, rt, http.MethodPost, "/api/v1/mobile/chat/stream", map[string]any{
		"personaId": "aqi",
		"sessionId": "sess-ooc-1",
		"message":   "[查看当前场景]",
	}, "admin")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ooc":true`) || !strings.Contains(rec.Body.String(), "傍晚书房") {
		t.Fatalf("expected instant OOC SSE response, code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestProactiveOutreachGuardAndSceneContinuation(t *testing.T) {
	cfg := defaultProactiveCadenceConfig()
	// Quiet hours (23:00 CST) -> blocked.
	quietTime := time.Date(2026, 12, 21, 23, 0, 0, 0, shanghaiLocation)
	if v := evaluateProactiveOutreachGuard(quietTime, cfg, time.Time{}, time.Time{}, 0.1); v.Allowed || v.Reason != "quiet_hours" {
		t.Fatalf("expected quiet_hours skip, got %#v", v)
	}
	// Active midday, but user chatted 10 min ago -> blocked.
	midday := time.Date(2026, 12, 21, 14, 0, 0, 0, shanghaiLocation)
	if v := evaluateProactiveOutreachGuard(midday, cfg, midday.Add(-10*time.Minute), time.Time{}, 0.1); v.Allowed || v.Reason != "recent_active_chat" {
		t.Fatalf("expected recent_active_chat skip, got %#v", v)
	}
	// Last proactive was 60 min ago (< 120 min) -> blocked.
	if v := evaluateProactiveOutreachGuard(midday, cfg, midday.Add(-90*time.Minute), midday.Add(-60*time.Minute), 0.1); v.Allowed || v.Reason != "proactive_cooldown" {
		t.Fatalf("expected proactive_cooldown skip, got %#v", v)
	}
	// Random roll > 0.25 -> probabilistic skip.
	if v := evaluateProactiveOutreachGuard(midday, cfg, midday.Add(-90*time.Minute), midday.Add(-180*time.Minute), 0.65); v.Allowed || v.Reason != "probabilistic_skip" {
		t.Fatalf("expected probabilistic_skip, got %#v", v)
	}
	// All gates clear -> allowed.
	if v := evaluateProactiveOutreachGuard(midday, cfg, midday.Add(-90*time.Minute), midday.Add(-180*time.Minute), 0.15); !v.Allowed {
		t.Fatalf("expected allowed, got %#v", v)
	}

	// Verify proactive care naturally continues pending promise & location from scene card.
	rt := newDirectorTestRuntime(t)
	sess, err := rt.configStore.createCompanionSession("aqi", "测试场景会话", "", true, false)
	if err != nil {
		t.Fatalf("createCompanionSession failed: %v", err)
	}
	_, _ = rt.configStore.saveCompanionDirectorState(companionDirectorState{
		SessionKey:     sess.ID,
		PersonaID:      "aqi",
		Location:       "海边咖啡馆",
		PendingPromise: "一起整理旅行相册",
	})
	res, err := rt.triggerCompanionProactiveCare(t.Context(), "aqi", sess.ID, "", midday, true)
	if err != nil {
		t.Fatalf("triggerCompanionProactiveCare failed: %v", err)
	}
	text, _ := res["text"].(string)
	if !strings.Contains(text, "海边咖啡馆") || !strings.Contains(text, "一起整理旅行相册") {
		t.Fatalf("expected proactive care to continue scene card, got: %s", text)
	}
}

func TestComfyUIWorkflowDriverAndChannelRouting(t *testing.T) {
	// Generate a real valid 2x2 PNG via stdlib image/png so storeImage verification passes cleanly.
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatalf("png.Encode failed: %v", err)
	}
	samplePNG := pngBuf.Bytes()

	var receivedPromptText string
	var sawSystemStats bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/system_stats":
			sawSystemStats = true
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"system":{"os":"windows"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/prompt":
			var body struct {
				Prompt map[string]map[string]any `json:"prompt"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if node6, ok := body.Prompt["6"]; ok {
				if inputs, ok := node6["inputs"].(map[string]any); ok {
					receivedPromptText, _ = inputs["text"].(string)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"prompt_id":"pid-comfy-123"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/history/pid-comfy-123":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"pid-comfy-123":{"outputs":{"9":{"images":[{"filename":"out.png","subfolder":"","type":"output"}]}}}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/view":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(samplePNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rt := newDirectorTestRuntime(t)
	rt.client = srv.Client()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	// Register comfyui_workflow connection WITHOUT credential (local ComfyUI mode).
	rec := managementRequest(t, rt, http.MethodPut, "/api/v1/provider-connections/conn-comfy-local", map[string]any{
		"provider":       "comfyui",
		"protocol":       providerProtocolComfyUI,
		"apiBase":        srv.URL,
		"credentialRef":  "",
		"timeoutSeconds": 30,
		"enabled":        true,
	}, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT comfyui connection failed: %d %s", rec.Code, rec.Body.String())
	}
	_, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoints
		(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, pricing_source, pricing_checked_at, pricing_currency, quality_score, max_context_tokens, execution_kind, adapter_ref, priority, created_at, updated_at)
		VALUES ('ep-comfy-img', 'comfyui', 'sdxl-local', 1, '["image_generation"]', 0, 0, '', '', 'USD', 0.9, 0, 'media', '', 50, ?, ?)`, now, now)
	if err != nil {
		t.Fatalf("insert comfy endpoint failed: %v", err)
	}
	_, err = rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoint_connections (endpoint_id, connection_id, updated_at) VALUES ('ep-comfy-img', 'conn-comfy-local', ?)`, now)
	if err != nil {
		t.Fatalf("bind comfy endpoint failed: %v", err)
	}
	if err := rt.checkOneProvider(t.Context(), "ep-comfy-img", "comfyui", "sdxl-local", "media", `["image_generation"]`); err != nil {
		t.Fatalf("checkOneProvider comfyui failed: %v", err)
	}
	if !sawSystemStats {
		t.Fatalf("expected /system_stats probe for comfyui_workflow")
	}

	// Enable image & media policies and route via unified_comfyui.
	_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO integration_settings (id, config_json, updated_at) VALUES ('image_policy', '{"enabled":true,"model":"sdxl-local"}', ?)`, now)
	_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO integration_settings (id, config_json, updated_at) VALUES ('media_policy', '{"enabled":true,"mediaConnectionIds":["conn-comfy-local"]}', ?)`, now)

	ctx := withDirectorTurnContext(t.Context(), directorTurnContext{
		State: companionDirectorState{ImageChannel: imageChannelUnifiedComfyUI},
	})
	res, err := rt.generateImageOnce(ctx, "暖阳下的复古书房插画", true, "")
	if err != nil {
		t.Fatalf("generateImageOnce via ComfyUI failed: %v", err)
	}
	if len(res.Attachments) != 1 || res.Attachments[0].Prompt != "暖阳下的复古书房插画" {
		t.Fatalf("expected 1 image attachment with prompt preserved, got %#v", res.Attachments)
	}
	if receivedPromptText != "暖阳下的复古书房插画" {
		t.Fatalf("ComfyUI node 6 did not receive prompt: got %q", receivedPromptText)
	}

	// Verify suppressImage blocks generation cleanly.
	suppressedCtx := withDirectorTurnContext(t.Context(), directorTurnContext{
		State:         companionDirectorState{ImageMode: "paused"},
		SuppressImage: true,
	})
	if _, err := rt.generateImageOnce(suppressedCtx, "test", true, ""); err == nil || !strings.Contains(err.Error(), "暂停出图") {
		t.Fatalf("expected paused image error, got: %v", err)
	}

	// Verify by_scene routing decision.
	sceneState := companionDirectorState{
		ImageChannel:    imageChannelByScene,
		SceneChannelMap: map[string]string{"动漫": "comfyui", "日常": "api"},
	}
	if got := resolvePreferredImageChannel(sceneState, "画一张动漫风格星空"); got != "comfyui" {
		t.Fatalf("expected comfyui for anime scene, got %s", got)
	}
	if got := resolvePreferredImageChannel(sceneState, "画一张日常咖啡厅"); got != "api" {
		t.Fatalf("expected api for daily scene, got %s", got)
	}
}

func TestSkillSessionIsolationWithSkillYAML(t *testing.T) {
	skillsDir := t.TempDir()
	isoDir := filepath.Join(skillsDir, "mystery-rp")
	if err := os.MkdirAll(isoDir, 0o755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(isoDir, "SKILL.md"), []byte("---\nname: 剧本杀主持人\ntriggers: [开局, 推理]\nactivation_mode: always\n---\n只在用户主动开启的剧本杀会话内生效。"), 0o644); err != nil {
		t.Fatalf("write SKILL.md failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(isoDir, "skill.yaml"), []byte("name: mystery-rp\ninclude_in_prompt: false\nisolate_memory: true\n"), 0o644); err != nil {
		t.Fatalf("write skill.yaml failed: %v", err)
	}
	t.Setenv("ERDAI_SKILLS_DIR", skillsDir)
	invalidateFileSkillCache()
	t.Cleanup(invalidateFileSkillCache)

	rt := newDirectorTestRuntime(t)
	// Without explicit activation, isolated skill must NOT appear in matched or summaries!
	matched, summaries, _, err := rt.configStore.prepareRuntimeSkillCatalog("admin", "aqi", "我们开局推理吧", nil, nil)
	if err != nil {
		t.Fatalf("prepareRuntimeSkillCatalog failed: %v", err)
	}
	for _, m := range append(matched, summaries...) {
		if m.ID == "file:mystery-rp" {
			t.Fatalf("isolated skill leaked into default session: %#v", m)
		}
	}
	// With explicit activation in this session, it MUST match!
	matchedOn, _, _, err := rt.configStore.prepareRuntimeSkillCatalog("admin", "aqi", "继续", nil, []string{"mystery-rp"})
	if err != nil {
		t.Fatalf("prepareRuntimeSkillCatalog active failed: %v", err)
	}
	found := false
	for _, m := range matchedOn {
		if m.ID == "file:mystery-rp" {
			found = true
			if !m.SessionIsolated || !m.IsolateMemory || m.IncludeInPrompt {
				t.Fatalf("expected isolated flags true, got %#v", m)
			}
		}
	}
	if !found {
		t.Fatalf("expected explicitly activated isolated skill to match, got %#v", matchedOn)
	}
}

func TestFishAudioS3ExpressiveTagsAndFallbackStripping(t *testing.T) {
	// S3 preserves <whisper>/<soft> and [laugh]/[sigh]; S2.1/plain strips them cleanly!
	s3 := convertVocalCuesForFishModel("（轻笑）（轻声）晚安啦，明天见。（轻叹）", "s3-pro-free")
	if !strings.Contains(s3, "[laugh]") || !strings.Contains(s3, "<whisper>晚安啦，明天见</whisper>") || !strings.Contains(s3, "[sigh]") {
		t.Fatalf("unexpected S3 expressive conversion: %q", s3)
	}
	plain := stripAllVocalStageCuesForPlainTTS(s3)
	if strings.Contains(plain, "<whisper>") || strings.Contains(plain, "[laugh]") || !strings.Contains(plain, "晚安啦，明天见") {
		t.Fatalf("plain TTS failed to strip Fish S3 tags cleanly: %q", plain)
	}

	// Verify live HTTP fallback inside SynthesizeFish sends tags to s3-pro and stripped plain text to s2.1-pro-free!
	voice.ResetFishEntitlementCacheForTest()
	var seenModels []string
	var seenTexts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelHdr := r.Header.Get("model")
		var body struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		seenModels = append(seenModels, modelHdr)
		seenTexts = append(seenTexts, body.Text)
		if modelHdr != "s2.1-pro-free" {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":"quota"}`))
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3fakeaudio"))
	}))
	defer srv.Close()

	audio, _, err := voice.SynthesizeFish(t.Context(), srv.Client(), voice.FishTTSConfig{
		APIBase:                   srv.URL,
		APIKey:                    "test-key",
		Model:                     "s3-pro",
		PreferProWithFreeFallback: true,
	}, "[laugh] <whisper>偷偷告诉你</whisper>")
	if err != nil || !bytes.Equal(audio, []byte("ID3fakeaudio")) {
		t.Fatalf("SynthesizeFish fallback failed: err=%v len=%d", err, len(audio))
	}
	if len(seenModels) < 2 || seenModels[len(seenModels)-1] != "s2.1-pro-free" {
		t.Fatalf("expected fallback sequence ending in s2.1-pro-free, got %v", seenModels)
	}
	if !strings.Contains(seenTexts[0], "<whisper>") {
		t.Fatalf("expected s3-pro attempt to keep <whisper>, got %q", seenTexts[0])
	}
	lastText := seenTexts[len(seenTexts)-1]
	if strings.Contains(lastText, "<whisper>") || strings.Contains(lastText, "[laugh]") || !strings.Contains(lastText, "偷偷告诉你") {
		t.Fatalf("expected s2.1-pro-free fallback to strip tags and keep spoken text, got %q", lastText)
	}
}

func TestPersonaLookbookCRUDAndSceneSync(t *testing.T) {
	rt := newDirectorTestRuntime(t)
	// Reject unsafe external URLs.
	if rec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/lookbook", map[string]any{
		"personaId": "aqi",
		"title":     "非法外链",
		"imageUrl":  "https://evil.example/a.png",
	}, "admin"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for external imageUrl, got %d", rec.Code)
	}

	// Create 2 entries; marking second as current wearing clears first and syncs director scene outfit!
	rec1 := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/lookbook", map[string]any{
		"personaId":        "aqi",
		"sessionId":        "sess-lbk-1",
		"title":            "秋日针织马甲",
		"category":         "日常",
		"outfitSummary":    "雾灰针织马甲配白衬衫",
		"imageUrl":         "/avatars/ensemble/aqi.webp",
		"isCurrentWearing": true,
	}, "admin")
	if rec1.Code != http.StatusCreated {
		t.Fatalf("create lookbook 1 failed: %d %s", rec1.Code, rec1.Body.String())
	}

	rec2 := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/lookbook", map[string]any{
		"personaId":        "aqi",
		"sessionId":        "sess-lbk-1",
		"title":            "冬夜软糯居家服",
		"category":         "居家",
		"outfitSummary":    "奶杏绒面居家睡衣套装",
		"imageUrl":         "/api/v1/companion/media/sample.png",
		"isCurrentWearing": true,
	}, "admin")
	if rec2.Code != http.StatusCreated {
		t.Fatalf("create lookbook 2 failed: %d %s", rec2.Code, rec2.Body.String())
	}

	listRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/lookbook?personaId=aqi&limit=20", nil, "admin")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list lookbook failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Data struct {
			Items []personaLookbookEntry `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Data.Items) != 2 {
		t.Fatalf("expected 2 lookbook entries, got %d", len(listResp.Data.Items))
	}
	currentCount := 0
	for _, it := range listResp.Data.Items {
		if it.IsCurrentWearing {
			currentCount++
			if it.Title != "冬夜软糯居家服" {
				t.Fatalf("expected latest entry as current wearing, got %q", it.Title)
			}
		}
	}
	if currentCount != 1 {
		t.Fatalf("expected exactly 1 current wearing entry, got %d", currentCount)
	}
	st, _ := rt.configStore.loadCompanionDirectorState("sess-lbk-1", "aqi")
	if st.CurrentOutfit != "奶杏绒面居家睡衣套装" {
		t.Fatalf("expected director state CurrentOutfit synced, got %q", st.CurrentOutfit)
	}
}
