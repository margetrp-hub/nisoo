package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestV112StructuredPromptAndUpskirtRefusal(t *testing.T) {
	screenshotPrompt := "蹲在路边的辣妹 C妹\n请注意敏感判定\n纵向9:16\n20岁日本辣妹\n欢快的氛围\n比较近的距离\n白色jk迷你裙\n蹲在路边\n从地面蚂蚁视角正面看\n负面：蚂蚁"

	if !explicitImageGenerationIntent(screenshotPrompt) {
		t.Fatalf("expected structured prompt to trigger explicitImageGenerationIntent")
	}
	if lane := inferNativeLane(screenshotPrompt, false, false, false); lane != "image" {
		t.Fatalf("expected inferNativeLane=%q, got %q", "image", lane)
	}
	run := runRecord{
		EventID:          "v112-upskirt-1",
		PersonaID:        "doubao",
		ConversationKind: "group",
		IsMentionBot:     true,
	}
	if !personaVisualImageRequest(run, screenshotPrompt) {
		t.Fatalf("expected personaVisualImageRequest to bind peer target C妹")
	}
	if !isUpskirtOrLowAngleRiskPrompt(screenshotPrompt) {
		t.Fatalf("expected isUpskirtOrLowAngleRiskPrompt to detect ant-eye miniskirt crouch prompt")
	}
	policy, err := decodeContentBoundaryPolicy([]byte(nativeContentBoundaryPolicyDefaults))
	if err != nil {
		t.Fatal(err)
	}
	refusal, blocked := evaluateNSFWVisualPrompt(policy, nsfwLevelFashion, screenshotPrompt)
	if !blocked || refusal == "" {
		t.Fatalf("expected evaluateNSFWVisualPrompt to block upskirt low-angle prompt, got blocked=%v refusal=%q", blocked, refusal)
	}
	cmeiRefusal := personaNSFWVisualRefusal("cmei", screenshotPrompt, refusal)
	if strings.Contains(cmeiRefusal, "拿去") || strings.Contains(cmeiRefusal, "绘图提示词") {
		t.Fatalf("refusal leaked delivery phrasing: %q", cmeiRefusal)
	}

	// End-to-end check inside AgentRuntime.generate without reaching any external LLM.
	configPath, configDB := newTestCoreConfig(t)
	_ = configDB.Close()
	rt, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       filepath.Join(t.TempDir(), "runtime.sqlite3"),
		ConfigDatabasePath: configPath,
		AdminToken:         "admin-test-token",
		RuntimeToken:       testRuntimeToken,
		ModelAPIKey:        "model-test-key",
		EncryptionKey:      base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{33}, 32)),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	reply, genErr := rt.generate(context.Background(), runRecord{
		ID:               "run-v112-upskirt",
		EventID:          "evt-v112-upskirt",
		PersonaID:        "cmei",
		ConversationKind: "group",
		IsMentionBot:     true,
	}, screenshotPrompt)
	if genErr != nil {
		t.Fatalf("expected clean refusal reply without error, got err=%v", genErr)
	}
	if len(reply.Attachments) != 0 {
		t.Fatalf("expected zero attachments for blocked upskirt prompt, got %+v", reply.Attachments)
	}
	if reply.Text == "" || strings.Contains(reply.Text, "拿去") || strings.Contains(reply.Text, "绘图提示词") {
		t.Fatalf("unexpected refusal text: %q", reply.Text)
	}
}

func TestV112CompliantStructuredImagePromptAllowed(t *testing.T) {
	safeStructuredPrompt := "街头咖啡店外带走过的 C妹\n纵向9:16\n欢快的氛围\n中景距离\n休闲针织外套配长裤，平视视角\n负面：模糊，多余肢体"

	if !explicitImageGenerationIntent(safeStructuredPrompt) {
		t.Fatalf("expected compliant structured prompt to enter image intent")
	}
	if lane := inferNativeLane(safeStructuredPrompt, false, false, false); lane != "image" {
		t.Fatalf("expected lane=image, got %q", lane)
	}
	if !personaVisualImageRequest(runRecord{
		PersonaID:        "doubao",
		ConversationKind: "group",
		IsMentionBot:     true,
	}, safeStructuredPrompt) {
		t.Fatalf("expected personaVisualImageRequest=true for C妹")
	}
	if isUpskirtOrLowAngleRiskPrompt(safeStructuredPrompt) {
		t.Fatalf("expected normal eye-level prompt not to trigger upskirt guard")
	}
	policy, err := decodeContentBoundaryPolicy([]byte(nativeContentBoundaryPolicyDefaults))
	if err != nil {
		t.Fatal(err)
	}
	if refusal, blocked := evaluateNSFWVisualPrompt(policy, nsfwLevelFashion, safeStructuredPrompt); blocked {
		t.Fatalf("expected safe structured prompt to be allowed, got blocked refusal=%q", refusal)
	}
}

func TestV112GeminiThinkingMinMaxOutputTokens(t *testing.T) {
	var capturedBodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		capturedBodies = append(capturedBodies, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"测试完成。"}]},"finishReason":"STOP"}]}`))
	}))
	defer server.Close()

	rt := &AgentRuntime{client: server.Client()}
	for _, tc := range []struct {
		model    string
		inputMax int
		wantMin  float64
	}{
		{model: "gemini-3.5-flash", inputMax: defaultChatCompletionMaxToken, wantMin: float64(geminiThinkingMinMaxOutputTokens)},
		{model: "gemini-2.5-flash", inputMax: 160, wantMin: float64(geminiThinkingMinMaxOutputTokens)},
		{model: "gemini-3.5-flash", inputMax: 2048, wantMin: 2048},
	} {
		payload := map[string]any{
			"messages":   []map[string]any{{"role": "user", "content": "你好"}},
			"max_tokens": tc.inputMax,
		}
		if _, err := rt.geminiGenerateContent(context.Background(), server.URL+"/v1beta", "AIza-test", tc.model, payload); err != nil {
			t.Fatalf("geminiGenerateContent(%s) failed: %v", tc.model, err)
		}
	}

	if len(capturedBodies) != 3 {
		t.Fatalf("expected 3 captured requests, got %d", len(capturedBodies))
	}
	for idx, wantMin := range []float64{1280, 1280, 2048} {
		genCfg, _ := capturedBodies[idx]["generationConfig"].(map[string]any)
		if genCfg == nil {
			t.Fatalf("case %d missing generationConfig", idx)
		}
		gotMax, _ := genCfg["maxOutputTokens"].(float64)
		if gotMax < wantMin {
			t.Fatalf("case %d expected maxOutputTokens >= %.0f, got %.0f", idx, wantMin, gotMax)
		}
		if idx == 2 && gotMax != 2048 {
			t.Fatalf("case %d expected higher explicit max_tokens 2048 to be preserved, got %.0f", idx, gotMax)
		}
	}
}

func TestV112LeakedPromptTruncatedTagsAndFakeMediaDelivery(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	cases := []struct {
		name      string
		badReply  string
		forbidden []string
	}{
		{
			name:      "fake media delivery",
			badReply:  "拿去，仅此一次，别再搞这种奇怪角度脏我眼睛。",
			forbidden: []string{"拿去", "仅此一次"},
		},
		{
			name:      "leaked image prompt",
			badReply:  "绘图提示词：成年C妹，橙橘长发、淡金星芒发饰，日系辣妹风，白色百褶迷你裙。",
			forbidden: []string{"绘图提示词", "百褶迷你裙"},
		},
		{
			name:      "truncated english persona tag",
			badReply:  "C妹 tsund",
			forbidden: []string{"tsund"},
		},
		{
			name:      "unclosed leading paren fragment",
			badReply:  "(刚办砸过事",
			forbidden: []string{"(刚办砸过事"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := rt.finalizeAgentReplyForPersona(
				context.Background(),
				"cmei",
				"来聊聊",
				"你是 C妹",
				"", "", "", nil, 0, nil,
				runtimeMessagePolicy{},
				agentReply{Text: tc.badReply},
				false,
			)
			if strings.TrimSpace(out.Text) == "" {
				t.Fatalf("expected non-empty fallback text instead of leaked %q", tc.badReply)
			}
			for _, bad := range tc.forbidden {
				if strings.Contains(out.Text, bad) {
					t.Fatalf("forbidden fragment %q leaked in output %q", bad, out.Text)
				}
			}
		})
	}
}

func TestV112VoicePerformanceBudgetAndShortOutputFallback(t *testing.T) {
	if plainChatProviderBudgetApplies("语音唱个歌", false) {
		t.Fatalf("expected plainChatProviderBudgetApplies=false for 语音唱个歌")
	}
	if plainChatProviderBudgetApplies("@豆包 语音唱个歌", false) {
		t.Fatalf("expected plainChatProviderBudgetApplies=false for @豆包 语音唱个歌")
	}

	var capturedText string
	fishSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		capturedText = req.Text
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00v112-sing-fallback"))
	}))
	defer fishSrv.Close()
	t.Setenv("ERDAI_FISH_API_KEY", "fish-v112-test-key")

	rt := newCompleteManagementRuntime(t)
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, rt.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "fish", "ttsModel": "s3-pro-free",
		"ttsApiBase": fishSrv.URL, "ttsPersonaIds": []string{"cmei"}, "ttsMaxChars": 260,
	})

	reply := rt.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-v112-sing", EventID: "evt-v112-sing", Transport: "webchat", ConversationKind: "private", PersonaID: "cmei"},
		"@豆包 语音唱个歌",
		agentReply{Text: "噔噔。"},
	)
	if len(reply.Attachments) != 1 || reply.Attachments[0].MimeType != "audio/mpeg" {
		t.Fatalf("expected audio attachment, got %+v", reply.Attachments)
	}
	if capturedText == "" || strings.TrimSpace(capturedText) == "噔噔。" || len([]rune(capturedText)) < 20 {
		t.Fatalf("expected full persona singing fallback to be sent to TTS instead of %q", capturedText)
	}
}

func TestV112AntiMechanicalRepliesAndStaleFilter(t *testing.T) {
	staleSamples := []string{
		"先别说话催促，等我理好太阳星芒发饰与视线自然按快门。",
		"动态帧的物理连贯性要求严格，等着，我跑完这一遍校检再发。",
		"图像生成已收口，细节锚点与比例核验通过，请查收。",
		"刚随手拍好，我理一理银发和小白龙角就拍。",
	}
	kept := filterStaleFixedReplies(staleSamples)
	if len(kept) != 0 {
		t.Fatalf("expected filterStaleFixedReplies to strip all mechanical prop/jargon strings, got %+v", kept)
	}

	personas := []string{"doubao", "xiaoman", "dafeiyu", "hajimi", "cmei", "gmei", "luna-lab", "kmei", "aqi"}
	scenes := []string{"photo-progress", "photo-completion", "image-progress", "image-completion", "video-progress", "video-completion", "generation_timeout", "image_generation_failed"}
	bannedPhrases := []string{
		"太阳星芒", "OpenAI六角", "白玉小龙角", "亮红围巾", "全息光纹",
		"物理连贯", "图像资产", "空回执", "安全构图", "未通过校验", "请查收",
	}

	rt := newIdleRuntime(t)
	defer rt.Close()

	for _, pid := range personas {
		for _, sc := range scenes {
			items := builtinExpandedRuntimeReplies(pid, sc)
			if len(items) == 0 {
				t.Fatalf("persona %s scene %s missing expanded replies", pid, sc)
			}
			for _, line := range items {
				for _, banned := range bannedPhrases {
					if strings.Contains(line, banned) {
						t.Fatalf("persona %s scene %s still contains mechanical phrase %q in %q", pid, sc, banned, line)
					}
				}
			}
		}

		for _, candidate := range []string{
			personaNSFWVisualRefusal(pid, "白色jk迷你裙 蹲在路边 从地面蚂蚁视角正面看", "default"),
			personaUnbackedMediaFallback(pid),
		} {
			for _, banned := range bannedPhrases {
				if strings.Contains(candidate, banned) {
					t.Fatalf("persona %s refusal/fallback leaked mechanical phrase %q: %q", pid, banned, candidate)
				}
			}
		}

		card := rt.resolvePersonaCardV4(pid, "qq:grp-v112", time.Date(2026, 12, 6, 17, 0, 0, 0, shanghaiLocation))
		brief := formatLiveStateBrief(card)
		if strings.Contains(brief, "黑咖") || strings.Contains(brief, "手冲") || strings.Contains(brief, "徽章") || strings.Contains(brief, "穿着") {
			t.Fatalf("formatLiveStateBrief for %s leaked prop/outfit action prompt: %q", pid, brief)
		}
	}
}
