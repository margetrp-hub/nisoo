package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPersonaCardV4CatalogAndLiveStateSyncsWithCompanionAPI(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	for _, pid := range []string{"doubao", "xiaoman", "dafeiyu", "hajimi", "cmei", "gmei", "luna-lab"} {
		card := rt.resolvePersonaCardV4(pid, "mobile:owner", time.Date(2026, 12, 5, 21, 0, 0, 0, shanghaiLocation))
		if strings.TrimSpace(card.Soul.FirstPersonIdentity) == "" || strings.TrimSpace(card.Soul.WorkModeVoice) == "" {
			t.Fatalf("persona %s missing soul/workModeVoice: %+v", pid, card.Soul)
		}
		if len(card.Soul.LiveFewShots) < 3 {
			t.Fatalf("persona %s expected at least 3 live fewshots, got %d", pid, len(card.Soul.LiveFewShots))
		}
		if len(card.LiveSchedule) < 6 {
			t.Fatalf("persona %s expected 6 time-of-day schedule slots, got %d", pid, len(card.LiveSchedule))
		}
		for _, slot := range card.LiveSchedule {
			if !validAvatarSlots[slot.ChibiState] {
				t.Fatalf("persona %s slot %s has non-canonical chibiState %q", pid, slot.TimeSlot, slot.ChibiState)
			}
		}
		if !validAvatarSlots[card.LiveState.ChibiState] || card.LiveState.Activity == "" || card.LiveState.Scene == "" {
			t.Fatalf("persona %s liveState incomplete: %+v", pid, card.LiveState)
		}
	}

	// Verify HTTP companion/state and persona-card-v4 expose liveState cleanly.
	stateRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/state?personaId=gmei&sessionId=owner", nil, "admin")
	if stateRec.Code != http.StatusOK {
		t.Fatalf("companion state failed: %d (%s)", stateRec.Code, stateRec.Body.String())
	}
	var stateEnvelope struct {
		OK   bool `json:"ok"`
		Data struct {
			LiveState PersonaLiveState `json:"liveState"`
		} `json:"data"`
	}
	if err := json.Unmarshal(stateRec.Body.Bytes(), &stateEnvelope); err != nil {
		t.Fatalf("decode companion state: %v", err)
	}
	if stateEnvelope.Data.LiveState.PersonaID != "gmei" || stateEnvelope.Data.LiveState.Activity == "" {
		t.Fatalf("unexpected companion state liveState: %+v", stateEnvelope.Data.LiveState)
	}

	cardRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/persona-card-v4?personaId=cmei", nil, "admin")
	if cardRec.Code != http.StatusOK || !strings.Contains(cardRec.Body.String(), "太阳放射星芒") {
		t.Fatalf("expected persona-card-v4 endpoint to return cmei COS card, got %d (%s)", cardRec.Code, cardRec.Body.String())
	}
}

func TestDualPromptCompilerSlimLoRAVsFewShotAndGuardPassthrough(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	card := rt.resolvePersonaCardV4("doubao", "qq:grp-1", time.Date(2026, 12, 5, 22, 0, 0, 0, shanghaiLocation))
	if !shouldUseSlimLoRAPrompt("erdai-14b-v61-dpo", nil, card) {
		t.Fatalf("expected v61 dpo model to enable slim LoRA prompt")
	}
	if shouldUseSlimLoRAPrompt("grok-4-fast", nil, card) {
		t.Fatalf("expected generic model not to force slim LoRA prompt")
	}

	slim := compilePersonaFineTunedSystemPrompt(
		card,
		contentBoundaryPolicy{},
		[]string{"群里少打官腔"},
		"",
		"熟人",
		"隔了一两天再来冒泡",
		"心情不错",
		"[群内姐妹·C妹]: 刚调完照片。",
		true,
		nil,
	)
	if strings.Contains(slim, "严禁突然切换成标准客服") || strings.Contains(slim, "## 群聊说话习惯") {
		t.Fatalf("slim LoRA prompt must strip rigid rule checklists, got:\n%s", slim)
	}
	for _, needle := range []string{"## 核心角色设定", "## 安全与权限底线", "## 当下心境与现场", "办正事口吻", "群内姐妹·C妹", "隔了一两天再来冒泡"} {
		if !strings.Contains(slim, needle) {
			t.Fatalf("slim LoRA prompt missing %q:\n%s", needle, slim)
		}
	}

	// Verify guard passthrough for slimLoRAMode when no hard violation occurs.
	rewriteCalled := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rewriteCalled++
		http.Error(w, "unexpected rewrite", http.StatusInternalServerError)
	}))
	defer srv.Close()

	longNatural := "哈哈今天真是太巧了，刚才我们刚好也在聊这个梗，等晚上忙完这阵儿再慢慢细说，先偷闲喘口气再说吧！哈哈哈哈"
	slimCtx := withSlimLoRAMode(context.Background(), true)
	out := rt.ensureNaturalChatReplyForPersonaWithGuard(
		slimCtx, "doubao", "今天好巧", slim, longNatural, srv.URL, "k", "", []string{"erdai-v61"}, 0,
		[]string{longNatural}, nil, 40, 2,
	)
	if out != longNatural || rewriteCalled != 0 {
		t.Fatalf("expected slim LoRA natural output to bypass rewrite, calls=%d out=%q", rewriteCalled, out)
	}

	// Recording a bad phrase must trigger rewrite even in slim mode.
	rt.recordRecentBadPhrase("doubao", "图出了，细节比我平时验收的标准稍微糙了一点点")
	if !rt.matchesRecentBadPhrase("doubao", "图出了，细节比我平时验收的标准稍微糙了一点点。") {
		t.Fatalf("expected recorded bad phrase to be matched")
	}
}

func TestGroupSisterVisibilityAndInteractionGapHintWithoutMemoryLeak(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	ctx := context.Background()
	now := time.Now().UTC()

	// Member spoke 20 hours ago -> should yield 14h~72h interaction gap hint.
	if _, _, err := rt.memory.ObserveGroupEvent(ctx, GroupEventInput{
		ID: "evt-user-old", Conversation: "grp-sisters", Sender: "user-1",
		PersonaID: "doubao", Role: "user", Text: "昨天聊一半先睡了", OccurredAt: now.Add(-20 * time.Hour),
	}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	// Sister C妹 spoke in the same group 2 minutes ago.
	if _, _, err := rt.memory.ObserveGroupEvent(ctx, GroupEventInput{
		ID: "evt-cmei-recent", Conversation: "grp-sisters", Sender: "assistant",
		PersonaID: "cmei", Role: "assistant", Text: "本小姐刚刚拍了张冷色调定妆。", OccurredAt: now.Add(-2 * time.Minute),
	}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}

	// Check memory isolation for doubao remains intact.
	doubaoEvents, err := rt.memory.RecentPersonaGroupEvents(ctx, "grp-sisters", "doubao", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range doubaoEvents {
		if ev.PersonaID == "cmei" {
			t.Fatalf("RecentPersonaGroupEvents leaked sibling cmei event: %+v", ev)
		}
	}

	// Verify personaContext exposes sibling context & interaction gap without contaminating assistant turns.
	pCtx := rt.personaContext(ctx, runRecord{
		ID:               "run-gap",
		EventID:          "evt-now",
		PersonaID:        "doubao",
		ConversationRef:  "grp-sisters",
		ConversationKind: "group",
		SenderRef:        "user-1",
	}, "我回来冒泡啦")
	if !strings.Contains(pCtx.SisterGroupContext, "[群内姐妹·C妹]") || !strings.Contains(pCtx.SisterGroupContext, "冷色调定妆") {
		t.Fatalf("expected sibling context visible to doubao, got: %q", pCtx.SisterGroupContext)
	}
	for _, turn := range pCtx.ConversationTurns {
		if turn.Role == "assistant" && strings.Contains(turn.Content, "冷色调定妆") {
			t.Fatalf("sibling reply must not enter doubao assistant turns: %+v", turn)
		}
	}
	if !strings.Contains(pCtx.InteractionGapHint, "隔了一两天") {
		t.Fatalf("expected ~20h interaction gap hint, got: %q", pCtx.InteractionGapHint)
	}
}

func TestRecentPhotoAnchorFollowUpAntiTeleportAndAliveCaptions(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	rt.configStore.mediaDir = rt.mediaDir
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	seedEnsembleTestRoster(t, rt, rt.mediaDir)

	photoBytes := makeLargeTestPhotoJPEG(480, 640)
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "cmei_bamboo_tea.jpg"), photoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaPresetPhoto(personaPresetPhotoRecord{
		ID:          "cmei-bamboo",
		PersonaID:   "cmei",
		Title:       "浅杏高定茶室风",
		Scene:       "竹林茶室",
		Triggers:    []string{"写真", "cos"},
		Tags:        []string{"cos"},
		StorageName: "cmei_bamboo_tea.jpg",
		MimeType:    "image/jpeg",
		Caption:     "固定原句配文",
		Enabled:     true,
	}); err != nil {
		t.Fatal(err)
	}

	run := runRecord{ID: "run-anchor-1", PersonaID: "cmei", ConversationRef: "qq:anchor-grp", ConversationKind: "group", IsMentionBot: true}
	first, matched1 := rt.tryServePresetPhoto(context.Background(), run, "发一张cos写真", false)
	if !matched1 || first.Text != "固定原句配文" {
		t.Fatalf("expected first preset match with original caption, got matched=%v reply=%+v", matched1, first)
	}
	second, matched2 := rt.tryServePresetPhoto(context.Background(), run, "再来一张cos写真", false)
	if !matched2 || second.Text == first.Text || second.Text == "" {
		t.Fatalf("expected second preset serve within 15m to vary caption instead of repeating %q, got %q", first.Text, second.Text)
	}

	// Follow-up pose request must inherit scene from the recorded photo anchor without teleporting.
	followPlan, err := rt.prepareVisualGeneration(context.Background(), run, "换个姿势再来一张自拍", "image", 0)
	if err != nil {
		t.Fatalf("follow-up selfie plan failed: %v", err)
	}
	if followPlan.Variables["scene"] != "竹林茶室" {
		t.Fatalf("expected follow-up selfie to retain anchor scene 竹林茶室, got %q", followPlan.Variables["scene"])
	}
}

func TestSpokenTTSHumanizerAndReadTheRoomQuiet(t *testing.T) {
	spoken := humanizeTextForSpokenTTS("doubao", "哈哈哈哈 2333 （笑） 综上所述，这个嘛走着？？？", 120)
	if strings.Contains(spoken, "（笑）") || strings.Contains(spoken, "2333") || strings.Contains(spoken, "综上所述") {
		t.Fatalf("spoken TTS output retained typing artifacts: %q", spoken)
	}
	if !strings.Contains(spoken, "哈哈") || !strings.Contains(spoken, "说白了就是") {
		t.Fatalf("expected natural spoken conversion, got: %q", spoken)
	}

	if !shouldReadTheRoomAndStayQuiet("我快抑郁崩溃了真的受不了了", nil) {
		t.Fatal("expected quiet mode on severe distress message")
	}
	if !shouldReadTheRoomAndStayQuiet("Traceback (most recent call last):\nline1\nline2\nline3\nline4", nil) {
		t.Fatal("expected quiet mode on stacktrace dump")
	}
	if shouldReadTheRoomAndStayQuiet("晚上吃火锅还是烧烤啊姐妹们", nil) {
		t.Fatal("casual food banter should not trigger quiet mode")
	}
}

func TestPersonaFeedbackFlywheelCommandsAndDPOExport(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken
	ctx := context.Background()
	now := time.Now().UTC()

	// Non-admin must be silently suppressed.
	if _, handled, err := rt.roleCommandReply(runRecord{IsAdmin: false, SenderRef: "member-x"}, "/好句"); !handled || !errors.Is(err, errAdminCommandSuppressed) {
		t.Fatalf("expected non-admin /好句 suppressed, handled=%v err=%v", handled, err)
	}

	// Seed a real turn in conversation_events.
	if _, _, err := rt.memory.ObserveGroupEvent(ctx, GroupEventInput{
		ID: "fb-u1", Conversation: "qq:fb-room", Sender: "owner-1", PersonaID: "doubao",
		Role: "user", Text: "豆包发呆呢？", OccurredAt: now.Add(-2 * time.Minute),
	}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rt.memory.ObserveGroupEvent(ctx, GroupEventInput{
		ID: "fb-a1", Conversation: "qq:fb-room", Sender: "assistant", PersonaID: "doubao",
		Role: "assistant", Text: "才没有发呆，刚才在偷啃饼干呢！", OccurredAt: now.Add(-time.Minute),
	}, time.Hour); err != nil {
		t.Fatal(err)
	}

	adminRun := runRecord{IsAdmin: true, SenderRef: "owner-1", PersonaID: "doubao", ConversationRef: "qq:fb-room", ConversationKind: "group"}
	goodReply, handledGood, errGood := rt.roleCommandReply(adminRun, "/好句 够鲜活")
	if errGood != nil || !handledGood || !strings.Contains(goodReply.Text, "好句样本") {
		t.Fatalf("/好句 failed: handled=%v err=%v reply=%+v", handledGood, errGood, goodReply)
	}
	goodPairs := rt.recentGoodDialoguePairsForPersona("doubao", 5)
	if len(goodPairs) != 1 || goodPairs[0].Assistant != "才没有发呆，刚才在偷啃饼干呢！" {
		t.Fatalf("unexpected recent good pairs: %+v", goodPairs)
	}

	// Simulate another robotic reply and reject via /太假.
	if _, _, err := rt.memory.ObserveGroupEvent(ctx, GroupEventInput{
		ID: "fb-a2", Conversation: "qq:fb-room", Sender: "assistant", PersonaID: "doubao",
		Role: "assistant", Text: "请问您还有什么其他问题我可以协助您的吗？", OccurredAt: now,
	}, time.Hour); err != nil {
		t.Fatal(err)
	}
	badReply, handledBad, errBad := rt.roleCommandReply(adminRun, "/太假 客服味")
	if errBad != nil || !handledBad || !strings.Contains(badReply.Text, "负样本池") {
		t.Fatalf("/太假 failed: handled=%v err=%v reply=%+v", handledBad, errBad, badReply)
	}
	if !rt.matchesRecentBadPhrase("doubao", "请问您还有什么其他问题我可以协助您的吗？") {
		t.Fatal("expected /太假 phrase to enter active suppression set")
	}

	expRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/persona-feedback/export?personaId=doubao&format=jsonl", nil, "admin")
	if expRec.Code != http.StatusOK || !strings.Contains(expRec.Body.String(), `"chosen"`) || !strings.Contains(expRec.Body.String(), `"rejected"`) {
		t.Fatalf("expected valid DPO JSONL export, got %d (%s)", expRec.Code, expRec.Body.String())
	}
}

func TestOrthogonalStyleLoRAPromptPreservesBlocksAndSemanticFewShot(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	card := rt.resolvePersonaCardV4("doubao", "qq:grp-style", time.Date(2026, 12, 6, 10, 0, 0, 0, shanghaiLocation))
	if got := resolveLoRAPromptProfile("erdai-14b-v62-style", nil, card); got != "style_lora" {
		t.Fatalf("expected v62-style model to resolve style_lora, got %q", got)
	}
	if got := resolveLoRAPromptProfile("erdai-14b-v64-universal", nil, card); got != "style_lora" {
		t.Fatalf("expected v64-universal model to resolve style_lora, got %q", got)
	}
	if shouldUseSlimLoRAPrompt("erdai-14b-v62-style", nil, card) {
		t.Fatalf("style_lora model must not collapse into lora_slim")
	}
	if !shouldUseOrthogonalStyleLoRAPrompt("erdai-14b-v62-style", nil, card) {
		t.Fatalf("expected shouldUseOrthogonalStyleLoRAPrompt=true for erdai-14b-v62-style")
	}
	if !shouldUseSlimLoRAPrompt("erdai-14b-v61-dpo", nil, card) {
		t.Fatalf("expected legacy v61 model to retain lora_slim compatibility")
	}

	wsRes, err := compilePersonaWorkshopBlueprint(PersonaWorkshopBlueprint{
		Name:                   "陆沉舟",
		Tagline:                "熬夜画图的嘴硬男学长",
		PersonalityPrimaryID:   "tsundere-soft",
		PersonalitySecondaryID: "cool-aloof",
		SpeechStyleID:          "wechat-short",
		RelationshipID:         "senior-junior",
		TraitIDs:               []string{"trait-fierce-protect"},
		VoicePresetID:          "voice-youth-boy",
		VisualPresetID:         "vis-warm-sunshine-boy",
		CustomCatchphrases:     []string{"别念了"},
	}, true)
	if err != nil {
		t.Fatalf("compile workshop blueprint failed: %v", err)
	}
	persona := &nativePersona{
		ID:           "ws-style-test",
		Name:         wsRes.Compiled.Name,
		Description:  wsRes.Compiled.Description,
		Personality:  wsRes.Compiled.Personality,
		Scenario:     wsRes.Compiled.Scenario,
		SystemPrompt: wsRes.Compiled.SystemPrompt,
	}
	wb := make([]nativeWorldbookEntry, 0, len(wsRes.Worldbook))
	for _, spec := range wsRes.Worldbook {
		wb = append(wb, nativeWorldbookEntry{
			ID:       spec.Slug,
			Comment:  spec.Comment,
			Content:  spec.Content,
			Enabled:  true,
			Constant: spec.Constant,
			Priority: spec.Priority,
			Position: "after_char",
		})
	}
	samples := make([]nativePersonaSample, 0, len(wsRes.Samples))
	for _, spec := range wsRes.Samples {
		samples = append(samples, nativePersonaSample{
			ID:               spec.Slug,
			Context:          spec.Context,
			CandidateReplies: spec.Replies,
			Enabled:          true,
		})
	}
	compiled := compileNativeSystemPromptForMode(
		nativeRuntimeConfig{}, contentBoundaryPolicy{}, nil, persona, wb, nil, samples, nil, nil,
		"熟人", "", "", "状态不错", false, "", false,
	)
	out := compactHabitsForStyleLoRA(compiled, false, false)
	out += formatCardV4FewShotDynamicAppendix(card, false, false, []PersonaDialoguePair{
		{User: "还没睡呀", Assistant: "刚收完最后一笔线稿，别啰嗦快去喝水。"},
	}, "")

	for _, want := range []string{"<persona_blocks_v1>", "当前命中设定", "平时说话口吻参考", "真人对话体感参考", "绝不承认"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orthogonal style_lora prompt missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "严禁突然切换成标准客服或运维教科书") {
		t.Fatalf("expected compactHabitsForStyleLoRA to strip verbose anti-CS checklist, got:\n%s", out)
	}
}
