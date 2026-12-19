package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"erdai-agent-core/internal/voice"
)

func TestTrainedRouteToolGatingAndSecurityBoundaries(t *testing.T) {
	t.Parallel()

	rememberTool := runtimeTool{Name: "memory_remember", AdapterRef: "memory_remember", ApprovalMode: "confirm", RiskLevel: 1, InputSchema: map[string]any{"type": "object"}}
	officeTool := runtimeTool{Name: "create_office_document", AdapterRef: "create_office_document", ApprovalMode: "confirm", RiskLevel: 1, InputSchema: map[string]any{"type": "object"}}
	imageTool := runtimeTool{Name: "generate_image", AdapterRef: "generate_image", ApprovalMode: "confirm", RiskLevel: 1, InputSchema: map[string]any{"type": "object"}}
	videoTool := runtimeTool{Name: "grok_generate_video", AdapterRef: "grok_generate_video", ApprovalMode: "confirm", RiskLevel: 1, InputSchema: map[string]any{"type": "object"}}
	jobTool := runtimeTool{Name: "manage_scheduled_job", AdapterRef: "manage_scheduled_job", ApprovalMode: "admin_only", RiskLevel: 2, InputSchema: map[string]any{"type": "object"}}
	noteTool := runtimeTool{Name: "workspace_note", AdapterRef: "workspace_note", ApprovalMode: "admin_only", RiskLevel: 1, InputSchema: map[string]any{"type": "object"}}
	skillInstallTool := runtimeTool{Name: "install_skill_from_url", AdapterRef: "install_skill_from_url", ApprovalMode: "admin_only", RiskLevel: 2, InputSchema: map[string]any{"type": "object"}}
	privateOnlyTool := runtimeTool{Name: "admin_secret_op", AdapterRef: "admin_secret_op", ApprovalMode: "admin_private_only", RiskLevel: 3, InputSchema: map[string]any{"type": "object"}}

	personaRoute := patchSidecarClassification{Label: "persona_memory", Confidence: 0.86}
	writingRoute := patchSidecarClassification{Label: "writing_task", Confidence: 0.91}
	visualRoute := patchSidecarClassification{Label: "visual_create_media", Confidence: 0.88}
	chitchatRoute := patchSidecarClassification{Label: "chitchat_noise", Confidence: 0.94}

	// Natural preference without literal "记住" keyword opens memory_remember under persona_memory route.
	if !toolPermittedForRoute(rememberTool, false, "group", "其实我喝不了牛奶，乳糖不耐受", false, personaRoute, true) {
		t.Fatalf("expected persona_memory route to permit memory_remember without literal keyword")
	}
	// Natural document request without literal docx/ppt keyword opens create_office_document under writing_task route.
	if !toolPermittedForRoute(officeTool, false, "group", "把刚才那几条观点整理成一份汇报材料发我", false, writingRoute, true) {
		t.Fatalf("expected writing_task route to permit create_office_document without literal keyword")
	}
	// Admin gets scheduled job & workspace note under task route without keyword matching, while non-admin stays blocked.
	if !toolPermittedForRoute(jobTool, true, "group", "明早八点半拉我同步一下进度", false, writingRoute, true) {
		t.Fatalf("expected admin manage_scheduled_job permitted under task route")
	}
	if toolPermittedForRoute(jobTool, false, "group", "明早八点半拉我同步一下进度", false, writingRoute, true) {
		t.Fatalf("non-admin must never receive admin_only manage_scheduled_job")
	}
	if !toolPermittedForRoute(noteTool, true, "private", "这段想法挺有启发，先留档", false, personaRoute, true) {
		t.Fatalf("expected admin workspace_note permitted under persona_memory route")
	}
	// High-impact skill install stays private-only for admin under task route, never exposed in group.
	if toolPermittedForRoute(skillInstallTool, true, "group", "帮我梳理下架构方案", false, writingRoute, true) {
		t.Fatalf("install_skill_from_url must not auto-open in group chat")
	}
	if !toolPermittedForRoute(skillInstallTool, true, "private", "帮我把这套研究流程整理成可用能力", false, writingRoute, true) {
		t.Fatalf("expected install_skill_from_url permitted for admin in private task route")
	}
	// Hard boundary: admin_private_only stays strictly blocked in group even for admin under task route.
	if toolPermittedForRoute(privateOnlyTool, true, "group", "执行内部任务", false, writingRoute, true) {
		t.Fatalf("admin_private_only must stay blocked in group")
	}
	// Visual 6-class route opens image/video tools unless explicitly negated.
	if !toolPermittedForRoute(imageTool, false, "group", "看看你今天出门穿的啥", false, visualRoute, true) {
		t.Fatalf("expected visual_create_media route to open generate_image")
	}
	if !toolPermittedForRoute(videoTool, false, "group", "想看你转圈挥手那一段", false, visualRoute, true) {
		t.Fatalf("expected visual_create_media route to open generate_video")
	}
	if toolPermittedForRoute(imageTool, false, "group", "今天先别发照片了，直接聊", false, visualRoute, true) {
		t.Fatalf("explicit visual negation must block generate_image even under visual_create_media route")
	}
	// Pure chitchat stays locked down.
	if toolPermittedForRoute(rememberTool, true, "private", "哈哈笑死我了", false, chitchatRoute, true) {
		t.Fatalf("chitchat_noise must not open confirm tools")
	}
	if toolPermittedForRoute(jobTool, true, "private", "哈哈笑死我了", false, chitchatRoute, true) {
		t.Fatalf("chitchat_noise must not open admin_only tools")
	}

	// Group casual pruning must NOT strip authorized document/task tools when trained router classifies task/QA.
	policy := runtimeToolPolicy{
		Authority: "admin",
		Tools:     []runtimeTool{officeTool, jobTool, noteTool},
	}
	defs := authorizedToolDefinitionsForPatchRoute(policy, true, "group", "把这轮讨论整合成汇报材料并明早同步", false, false, false, true, writingRoute, true)
	kept := filterCasualChatToolsForRoute("group", "把这轮讨论整合成汇报材料并明早同步", false, false, true, false, false, true, defs)
	if len(kept) != 3 {
		t.Fatalf("expected semantic task group turn to preserve all 3 authorized tools, got %d", len(kept))
	}
}

func TestVoicePerformanceSixClassRouteAndNegationBoundary(t *testing.T) {
	t.Parallel()

	voiceRoute := patchSidecarClassification{Label: "voice_performance", Confidence: 0.91}
	ctx := withPatchRouteClassification(context.Background(), voiceRoute, true)
	if !isVoicePerformanceForContext(ctx, "run-voice-1", "哄我睡吧，听听你轻声念一段") {
		t.Fatalf("expected voice_performance route to enable voice performance mode")
	}
	// Hard boundary: explicit negation always overrides voice_performance classification.
	if isVoicePerformanceForContext(ctx, "run-voice-1", "别发语音，打字念给我看就行") {
		t.Fatalf("explicit tts negation must override voice_performance route")
	}

	cacheRunPatchRoute("run-voice-cached", voiceRoute)
	if !isVoicePerformanceForContext(context.Background(), "run-voice-cached", "今晚睡不着，你轻声陪我念两句") {
		t.Fatalf("expected cached run route to propagate voice_performance to post-reply TTS stage")
	}
}

func TestHumanGuardOnlineOverridesSoftMechanicalWhitelist(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	var llmRewriteCalls int
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmRewriteCalls++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "重写后的短句"}},
			},
		})
	}))
	defer llmSrv.Close()

	guardSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/guard" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"label":      "human_natural",
				"confidence": 0.94,
				"scores":     map[string]float64{"human_natural": 0.94, "robotic_service_slop": 0.04, "ai_identity_leak": 0.02},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer guardSrv.Close()

	t.Setenv("ERDAI_PATCH_SIDECAR_URL", guardSrv.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")

	// Reply contains previously soft-blocked phrases ("综合来看", "官方目前"), yet trained guard marks it human_natural.
	naturalProReply := "综合来看这波存储涨价还没到顶，官方目前也没松口扩产，短期先观望稳一点。"
	out := rt.ensureNaturalChatReplyForPersonaWithGuard(
		context.Background(), "doubao", "存储芯片这波行情怎么看", "sys", naturalProReply,
		llmSrv.URL, "", "openai_compatible", []string{"test-model"}, 0, nil, nil, 0, 0,
	)
	if llmRewriteCalls != 0 || out != naturalProReply {
		t.Fatalf("expected online human_natural guard to preserve normal reply without soft-keyword rewrite, calls=%d out=%q", llmRewriteCalls, out)
	}

	// Hard protocol leak must STILL trigger rewrite even if guard returns human_natural.
	leakedReply := "绘图提示词: portrait of a girl, soft sunlight"
	outLeak := rt.ensureNaturalChatReplyForPersonaWithGuard(
		context.Background(), "doubao", "发张自拍", "sys", leakedReply,
		llmSrv.URL, "", "openai_compatible", []string{"test-model"}, 0, nil, nil, 0, 0,
	)
	if llmRewriteCalls != 1 || outLeak == leakedReply {
		t.Fatalf("expected hard protocol leak to trigger rewrite regardless of guard, calls=%d out=%q", llmRewriteCalls, outLeak)
	}
}

func TestSemanticSkillRecallAndDynamicToolUnlock(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken
	ctx := context.Background()

	// Mock embedding server mapping semiconductor/supply-chain concepts close to our custom skill.
	embedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input any `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var texts []string
		switch v := req.Input.(type) {
		case string:
			texts = []string{v}
		case []any:
			for _, item := range v {
				if s, ok := item.(string); ok {
					texts = append(texts, s)
				}
			}
		}
		data := make([]map[string]any, len(texts))
		for i, text := range texts {
			vec := []float64{0.0, 1.0, 0.0}
			if strings.Contains(text, "芯片") || strings.Contains(text, "算力") || strings.Contains(text, "产业链") || strings.Contains(text, "行业研报") {
				vec = []float64{0.98, 0.15, 0.0}
			}
			data[i] = map[string]any{"index": i, "embedding": vec}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer embedSrv.Close()

	t.Setenv("ERDAI_TEST_SEM_EMBED_KEY", "test-embed-secret")
	// Seed embedding provider connection & endpoint + retrieval policy.
	_, err := rt.configStore.db.Exec(`INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-sem-skill', 'local_embed_skill', 'openai_embeddings', ?, 'ERDAI_TEST_SEM_EMBED_KEY', 10, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, embedSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.configStore.db.Exec(`INSERT INTO model_endpoints
		(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('ep-embed-skill', 'local_embed_skill', 'bge-test', 1, '["embedding"]', 0, 0, 1, 100, 1000, 'llm', '', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.configStore.db.Exec(`INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES ('ep-embed-skill', 'conn-sem-skill', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	setTestIntegration(t, rt.configStore.db, "retrieval_policy", map[string]any{
		"enabled": true, "mode": "hybrid", "vectorAlgorithm": "remote_embedding",
		"embeddingEndpointId": "ep-embed-skill", "personaSemanticEnabled": true, "personaSemanticMinSimilarity": 0.55,
	})

	// Register a custom skill with literal trigger "研报模板" that does NOT appear in the user query,
	// requiring the built-in office document tool.
	_, err = rt.configStore.db.Exec(`INSERT INTO skills (id, name, description, instructions, enabled, activation_mode, triggers_json, attachment_kinds_json, required_tools_json, required_mcp_servers_json, allowed_authorities_json, persona_ids_json, priority, created_at, updated_at)
		VALUES ('skill-chip-research', '行业研报分析', '分析芯片与算力产业链格局并输出结构化结论', '先拆解上下游产能瓶颈再给核心判断。', 1, 'any', '["研报模板"]', '[]', '["create_office_document"]', '[]', '["member","admin"]', '[]', 90, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}

	prepared := preparedRuntimeData{
		SenderAuthority:      "member",
		CompiledSystemPrompt: "base prompt",
		ToolPolicy:           runtimeToolPolicy{Authority: "member", Tools: []runtimeTool{}},
		Skills:               []runtimeSkill{},
	}
	qVec := rt.enrichPreparedSkillsWithSemantics(ctx, "run-skill-sem", "member", "doubao", "", "这阵子算力上下游和芯片环节有什么新变数", nil, nil, &prepared)
	if len(qVec) == 0 {
		t.Fatalf("expected query vector to be computed and returned")
	}
	foundSkill := false
	for _, s := range prepared.Skills {
		if s.ID == "skill-chip-research" {
			foundSkill = true
		}
	}
	if !foundSkill {
		t.Fatalf("expected semantic skill recall to activate skill-chip-research, got %+v", prepared.Skills)
	}
	if !strings.Contains(prepared.CompiledSystemPrompt, "先拆解上下游产能瓶颈再给核心判断") {
		t.Fatalf("expected semantic skill instructions appended to CompiledSystemPrompt")
	}
	foundTool := false
	for _, tool := range prepared.ToolPolicy.Tools {
		if canonicalToolAdapter(tool.AdapterRef) == "create_office_document" {
			foundTool = true
		}
	}
	if !foundTool {
		t.Fatalf("expected semantic skill recall to dynamically unlock create_office_document, got %+v", prepared.ToolPolicy.Tools)
	}
}

func TestSemanticStickerMatchingWithoutLiteralEmotionKeyword(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}

	embedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input any `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var texts []string
		switch v := req.Input.(type) {
		case string:
			texts = []string{v}
		case []any:
			for _, item := range v {
				if s, ok := item.(string); ok {
					texts = append(texts, s)
				}
			}
		}
		data := make([]map[string]any, len(texts))
		for i, text := range texts {
			vec := []float64{0.0, 1.0, 0.0}
			if strings.Contains(text, "熬夜") || strings.Contains(text, "通宵") || strings.Contains(text, "困") || strings.Contains(text, "黑眼圈") {
				vec = []float64{0.99, 0.05, 0.0}
			} else if strings.Contains(text, "合同") || strings.Contains(text, "条款") {
				vec = []float64{0.0, 0.0, 1.0}
			}
			data[i] = map[string]any{"index": i, "embedding": vec}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer embedSrv.Close()

	t.Setenv("ERDAI_TEST_SEM_STK_KEY", "test-stk-secret")
	_, err := rt.configStore.db.Exec(`INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-sem-stk', 'local_embed_stk', 'openai_embeddings', ?, 'ERDAI_TEST_SEM_STK_KEY', 10, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, embedSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.configStore.db.Exec(`INSERT INTO model_endpoints
		(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('ep-embed-stk', 'local_embed_stk', 'bge-test', 1, '["embedding"]', 0, 0, 1, 100, 1000, 'llm', '', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.configStore.db.Exec(`INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES ('ep-embed-stk', 'conn-sem-stk', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	setTestIntegration(t, rt.configStore.db, "retrieval_policy", map[string]any{
		"enabled": true, "mode": "hybrid", "vectorAlgorithm": "remote_embedding",
		"embeddingEndpointId": "ep-embed-stk", "personaSemanticEnabled": true, "personaSemanticMinSimilarity": 0.55,
	})

	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyValidPNG)
	for _, item := range []map[string]any{
		{"id": "stk-sleepy", "personaId": "doubao", "emotion": "sleepy", "label": "通宵顶着黑眼圈", "tags": []string{"熬夜", "困"}, "dataUri": dataURI},
		{"id": "stk-eat", "personaId": "doubao", "emotion": "happy", "label": "端着大碗干饭", "tags": []string{"吃饭", "开心"}, "dataUri": dataURI},
	} {
		res := managementRequest(t, rt, http.MethodPost, "/api/v1/stickers", item, "admin")
		if res.Code != http.StatusCreated {
			t.Fatalf("create sticker %v failed: %d %s", item["id"], res.Code, res.Body.String())
		}
	}

	att, pickedID, ok := rt.pickStickerAttachmentSemantic(
		context.Background(), "doubao", "", "conv-sem-stk",
		"昨晚改代码改到凌晨四点，整个人都在飘", "快去补个觉别熬夜啦", false, 0.62,
	)
	if !ok || pickedID != "stk-sleepy" || !att.IsSticker {
		t.Fatalf("expected semantic sticker match to select stk-sleepy, got ok=%v id=%q", ok, pickedID)
	}

	// Unrelated message must be rejected when minSemanticOnlyScore is enforced.
	if _, pickedID2, ok2 := rt.pickStickerAttachmentSemantic(
		context.Background(), "doubao", "", "conv-sem-stk-2",
		"帮我看下这份合同条款", "条款第三段需要注意违约责任", false, 0.999,
	); ok2 {
		t.Fatalf("expected unrelated query below semantic threshold to skip sticker, got %q", pickedID2)
	}
}

func TestFlywheelExportScrubsPIIAndMultiTaskHelpers(t *testing.T) {
	t.Parallel()

	if scrubbed, ok := scrubPIIForTraining("联系我 13812345678 或者 user@example.com 以及 https://a.com/x?token=abc 群号 123456789"); !ok ||
		strings.Contains(scrubbed, "13812345678") ||
		strings.Contains(scrubbed, "user@example.com") ||
		strings.Contains(scrubbed, "token=abc") ||
		strings.Contains(scrubbed, "123456789") {
		t.Fatalf("expected scrubPIIForTraining to remove PII, got ok=%v text=%q", ok, scrubbed)
	}
	if _, ok := scrubPIIForTraining("这是我的密钥 sk-1234567890abcdef123456"); ok {
		t.Fatalf("expected secrets to be rejected completely by scrubPIIForTraining")
	}

	mt := patchSidecarClassification{
		Label:             "general_qa_tech",
		Confidence:        0.91,
		Emotion:           "annoyed_anxious",
		EmotionConfidence: 0.84,
		Social:            "correction",
		SocialConfidence:  0.78,
	}
	if got := patchRouteDetectedEmotion(mt); got != "annoyed_anxious" {
		t.Fatalf("expected emotion annoyed_anxious, got %q", got)
	}
	if !isPatchRouteCorrection(mt) {
		t.Fatalf("expected correction head to trigger")
	}
	guardV2 := patchSidecarClassification{Label: "unbacked_or_ooc", Confidence: 0.85}
	if !isHumanGuardUnbackedOrOOC(guardV2) {
		t.Fatalf("expected unbacked_or_ooc guard label to trigger")
	}
}

func TestMultiTurnRouteContextTransmissionAndFlywheelEndpoint(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	var seenContext string
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/route" {
			var req struct {
				Text    string `json:"text"`
				Context string `json:"context"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			seenContext = req.Context
			_ = json.NewEncoder(w).Encode(map[string]any{
				"label":              "general_qa_tech",
				"confidence":         0.93,
				"emotion":            "neutral",
				"emotion_confidence": 0.90,
				"social":             "group_engage",
				"social_confidence":  0.82,
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer sidecar.Close()
	t.Setenv("ERDAI_PATCH_SIDECAR_URL", sidecar.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")

	res, ok := rt.classifyMessageRouteWithContext(context.Background(), "上次问了算力芯片供应", "那存储那边呢")
	if !ok || seenContext != "上次问了算力芯片供应" || !isPatchRouteGroupEngage(res) {
		t.Fatalf("multi-turn context route failed: ok=%v ctx=%q res=%+v", ok, seenContext, res)
	}

	expRes := managementRequest(t, rt, http.MethodGet, "/api/v1/flywheel/training-export?limit=50", nil, "admin")
	if expRes.Code != http.StatusOK || !strings.Contains(expRes.Body.String(), `"turnsCount"`) || !strings.Contains(expRes.Body.String(), `"catalogCount"`) {
		t.Fatalf("flywheel export endpoint failed: %d %s", expRes.Code, expRes.Body.String())
	}
	// Defense-in-depth: unauthenticated GET must be rejected with 401.
	unauthRes := managementRequest(t, rt, http.MethodGet, "/api/v1/flywheel/training-export?limit=10", nil, "")
	if unauthRes.Code != http.StatusUnauthorized {
		t.Fatalf("expected unauthenticated flywheel export to return 401, got %d", unauthRes.Code)
	}
}

func TestPatchRouteMicroCacheAndVoiceEmotionTuning(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	calls := 0
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"label":              "voice_performance",
			"confidence":         0.94,
			"emotion":            "sad_tired",
			"emotion_confidence": 0.88,
			"social":             "normal",
			"social_confidence":  0.95,
		})
	}))
	defer sidecar.Close()
	t.Setenv("ERDAI_PATCH_SIDECAR_URL", sidecar.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")

	res1, ok1 := rt.classifyMessageRouteWithContext(context.Background(), "唱两句晴天", "再来一段更轻柔的哄睡吧")
	res2, ok2 := rt.classifyMessageRouteWithContext(context.Background(), "唱两句晴天", "再来一段更轻柔的哄睡吧")
	if !ok1 || !ok2 || res1.Label != "voice_performance" || res2.Emotion != "sad_tired" {
		t.Fatalf("expected cached route result, got ok1=%v ok2=%v res1=%+v", ok1, ok2, res1)
	}
	if calls != 1 {
		t.Fatalf("expected micro-cache to deduplicate identical route calls, got %d HTTP calls", calls)
	}

	ctx := withPatchRouteClassification(context.Background(), res1, true)
	prof := voice.DefaultPersonaVoiceProfile("doubao")
	chunkLen, _, _, repPen, speed, _ := resolveFishAcousticParamsForContext(ctx, "run-voice-emo", "doubao", prof, "再来一段更轻柔的")
	if chunkLen != 260 || repPen != 1.15 || speed >= prof.FishSpeed {
		t.Fatalf("expected voice_performance route to tune Fish params without literal keyword, got chunk=%d rep=%.2f speed=%.3f base=%.3f", chunkLen, repPen, speed, prof.FishSpeed)
	}
	hint := buildGeminiDynamicStyleHintForContext(ctx, "run-voice-emo", "轻快自然", "再来一段更轻柔的", "闭上眼睛安心睡吧")
	if !strings.Contains(hint, "轻柔清唱哼歌") || !strings.Contains(hint, "轻柔温暖") {
		t.Fatalf("expected Gemini style hint to incorporate voice_performance + sad_tired emotion, got %q", hint)
	}
}

