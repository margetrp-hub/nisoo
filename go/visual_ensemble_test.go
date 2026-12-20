package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func encodeSolidPNG(t *testing.T, width, height int, clr color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.SetNRGBA(x, y, clr)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestVisualEnsembleIntentMatching(t *testing.T) {
	shouldMatch := []string{
		"给个你们ai女团团照",
		"给张大肥鱼和哈吉米的合照",
		"来个全员团照",
		"你们女团拍张合照",
		"给我们女团拍个合照",
		"拍张豆包和Ohlao小助理合照",
	}
	run := runRecord{ConversationKind: "group", IsMentionBot: true}
	for _, msg := range shouldMatch {
		if lane := inferNativeLane(msg, false, false, false); lane != "image" {
			t.Fatalf("inferNativeLane(%q) = %q, want image", msg, lane)
		}
		if !groupPhotoRequestMatch(msg) {
			t.Fatalf("expected groupPhotoRequestMatch(%q) = true", msg)
		}
		if !personaVisualImageRequest(run, msg) {
			t.Fatalf("expected personaVisualImageRequest(%q) = true", msg)
		}
	}

	targets := detectEnsembleTargets("doubao", "拍张豆包和小助理合照")
	foundXiaoman := false
	for _, tgt := range targets {
		if tgt.id == "xiaoman" {
			foundXiaoman = true
		}
	}
	if !foundXiaoman {
		t.Fatalf("expected detectEnsembleTargets to recognize 小助理 as xiaoman, got %+v", targets)
	}

	if lane := inferNativeLane("说说你们ai女团是谁", false, false, false); lane == "image" {
		t.Fatalf("non-image query unexpectedly routed to image lane")
	}
}

type ensembleTestMember struct {
	id, name, desc string
	clr            color.NRGBA
}

func seedEnsembleTestRoster(t *testing.T, rt *AgentRuntime, mediaDir string) []ensembleTestMember {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	roster := []ensembleTestMember{
		{"doubao", "豆包", "豆包造型：乌黑中长发轻薄空气刘海与休闲甜妹穿搭。", color.NRGBA{230, 120, 120, 255}},
		{"dafeiyu", "大肥鱼", "DeepSeek鲸鱼娘真人化造型：深蓝挑染长发与鲸鱼发饰女仆领口。", color.NRGBA{80, 140, 220, 255}},
		{"hajimi", "哈吉米", "Gemini娘真人化造型：紫蓝渐变柔顺长发与猫耳四色星发夹。", color.NRGBA{160, 110, 230, 255}},
		{"cmei", "C妹", "Claude娘真人化造型：温暖橙橘长发与米白英伦书卷穿搭。", color.NRGBA{240, 160, 70, 255}},
		{"gmei", "G妹", "OpenAI娘真人化造型：飘逸银白长发、白玉龙角与白色薄纱长裙。", color.NRGBA{210, 220, 235, 255}},
	}

	for _, member := range roster {
		libID := "persona-appearance-" + member.id
		storage := "appearance-ref-" + member.id + ".png"
		pngBytes := encodeSolidPNG(t, 120, 180, member.clr)
		if err := os.WriteFile(filepath.Join(mediaDir, storage), pngBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(
			`INSERT INTO personas (id, namespace, name, personality, created_at, updated_at)
			 VALUES (?, 'default', ?, 'ensemble test', ?, ?)
			 ON CONFLICT(id) DO UPDATE SET name = excluded.name, personality = excluded.personality, updated_at = excluded.updated_at`,
			member.id, member.name, now, now,
		); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(
			`INSERT INTO appearance_libraries (id, name, visual_description, enabled, created_at, updated_at)
			 VALUES (?, ?, ?, 1, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET name = excluded.name, visual_description = excluded.visual_description, enabled = 1, updated_at = excluded.updated_at`,
			libID, member.name, member.desc, now, now,
		); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO persona_appearance_libraries (persona_id, library_id, updated_at) VALUES (?, ?, ?)`,
			member.id, libID, now,
		); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO appearance_library_references
			 (id, library_id, media_type, mime_type, original_name, storage_name, byte_size, category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at)
			 VALUES (?, ?, 'image', 'image/png', ?, ?, ?, 'identity', ?, '', 1, 1, 0, ?, ?)`,
			"ref-"+member.id, libID, storage, storage, len(pngBytes), member.name, now, now,
		); err != nil {
			t.Fatal(err)
		}
	}
	return roster
}

func TestVisualEnsembleMultiReferenceCompositionAndGracefulFallback(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir

	roster := seedEnsembleTestRoster(t, rt, mediaDir)

	plan, err := rt.prepareVisualGeneration(
		context.Background(),
		runRecord{PersonaID: "doubao", IsMentionBot: true, ConversationKind: "group"},
		"给个你们ai女团团照",
		"image",
		0,
	)
	if err != nil {
		t.Fatalf("prepareVisualGeneration ensemble failed: %v", err)
	}
	if plan.AppearanceID != "persona-appearance-doubao" {
		t.Fatalf("AppearanceID = %q, want persona-appearance-doubao", plan.AppearanceID)
	}
	wantNames := []string{"豆包", "大肥鱼", "哈吉米", "C妹", "G妹"}
	if strings.Join(plan.EnsembleMembers, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("EnsembleMembers = %v, want %v", plan.EnsembleMembers, wantNames)
	}
	if !strings.HasPrefix(plan.Reference, "data:image/jpeg;base64,") {
		t.Fatalf("expected JPEG composite reference sheet, got prefix %q", plan.Reference[:min(32, len(plan.Reference))])
	}
	rawB64 := strings.TrimPrefix(plan.Reference, "data:image/jpeg;base64,")
	decodedBytes, err := base64.StdEncoding.DecodeString(rawB64)
	if err != nil {
		t.Fatal(err)
	}
	sheetImg, err := jpeg.Decode(bytes.NewReader(decodedBytes))
	if err != nil {
		t.Fatal(err)
	}
	wantWidth := 3*ensembleSheetCellWidth + 2*ensembleSheetGap
	wantHeight := 2*ensembleSheetCellHeight + ensembleSheetGap
	if sheetImg.Bounds().Dx() != wantWidth || sheetImg.Bounds().Dy() != wantHeight {
		t.Fatalf("composite sheet size = %dx%d, want %dx%d", sheetImg.Bounds().Dx(), sheetImg.Bounds().Dy(), wantWidth, wantHeight)
	}
	for _, needle := range []string{
		"本次合影构图与实拍分镜", "多角色外貌特征参考表",
		"豆包、大肥鱼、哈吉米、C妹、G妹", "参考图1=豆包", "短圆小脸", "纯紫罗兰色大猫眼", "窄鹅蛋菱形脸", "本次照片比例",
	} {
		if !strings.Contains(plan.Prompt, needle) {
			t.Fatalf("expected ensemble prompt to contain %q; prompt=%s", needle, plan.Prompt)
		}
	}
	for _, banned := range []string{"上排从左到右", "下排居中从左到右", "严禁集体朝左侧固定歪头", "严禁上下排大头贴对齐"} {
		if strings.Contains(plan.Prompt, banned) {
			t.Fatalf("ensemble prompt retained reverse-activation/grid bias phrase %q; prompt=%s", banned, plan.Prompt)
		}
	}
	if strings.Contains(plan.Prompt, "不锁定衣服") {
		t.Fatalf("ensemble prompt should not emit single-selfie outfit unlock clause")
	}

	// Verify 6-member ensemble (小助理（阿栖） initiating full girl group photo) includes G妹 without truncation.
	assistantTargets := detectEnsembleTargets("xiaoman", "给个你们ai女团团照")
	if len(assistantTargets) != 5 || assistantTargets[len(assistantTargets)-1].id != "gmei" {
		t.Fatalf("expected assistant full-group targets len=5 ending with gmei, got %+v", assistantTargets)
	}
	pngSix := encodeSolidPNG(t, 120, 180, color.NRGBA{180, 140, 160, 255})
	_ = os.WriteFile(filepath.Join(mediaDir, "appearance-ref-xiaoman.png"), pngSix, 0o600)
	nowSix := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = rt.configStore.db.Exec(`UPDATE personas SET name = '小助理（阿栖）', updated_at = ? WHERE id = 'xiaoman'`, nowSix)
	_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO appearance_libraries (id, name, visual_description, enabled, created_at, updated_at) VALUES ('persona-appearance-xiaoman', '小助理（阿栖）', '心形脸长直发佩戴简约徽章', 1, ?, ?)`, nowSix, nowSix)
	_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO persona_appearance_libraries (persona_id, library_id, updated_at) VALUES ('xiaoman', 'persona-appearance-xiaoman', ?)`, nowSix)
	_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO appearance_library_references (id, library_id, media_type, mime_type, original_name, storage_name, byte_size, category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at) VALUES ('ref-xiaoman-6', 'persona-appearance-xiaoman', 'image', 'image/png', 'appearance-ref-xiaoman.png', 'appearance-ref-xiaoman.png', ?, 'identity', '小助理（阿栖）', '', 1, 1, 0, ?, ?)`, len(pngSix), nowSix, nowSix)
	planSix, err := rt.prepareVisualGeneration(context.Background(), runRecord{PersonaID: "xiaoman", IsMentionBot: true, ConversationKind: "group"}, "给个你们ai女团团照", "image", 0)
	if err != nil {
		t.Fatalf("prepareVisualGeneration 6-member failed: %v", err)
	}
	if len(planSix.EnsembleMembers) != 6 || planSix.EnsembleMembers[5] != "G妹" {
		t.Fatalf("expected 6 ensemble members including G妹, got %v", planSix.EnsembleMembers)
	}

	// Missing peer files on disk must gracefully fall back to single reference + text peer cues.
	for _, member := range roster[1:] {
		_ = os.Remove(filepath.Join(mediaDir, "appearance-ref-"+member.id+".png"))
	}
	fallbackPlan, err := rt.prepareVisualGeneration(
		context.Background(),
		runRecord{PersonaID: "doubao", IsMentionBot: true, ConversationKind: "group"},
		"给个你们ai女团团照",
		"image",
		0,
	)
	if err != nil {
		t.Fatalf("expected graceful fallback when peer reference files missing: %v", err)
	}
	if len(fallbackPlan.EnsembleMembers) != 0 {
		t.Fatalf("expected empty EnsembleMembers on missing peer files fallback, got %v", fallbackPlan.EnsembleMembers)
	}
	if fallbackPlan.Reference == "" || !strings.Contains(fallbackPlan.Identity, "大肥鱼") {
		t.Fatalf("expected self reference + text peer cues preserved on fallback")
	}
}

func TestVisualEnsembleFullProdRichDescriptionsStayUnderPromptLimit(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir

	now := time.Now().UTC().Format(time.RFC3339Nano)
	richTail := strings.Repeat("高清实拍自然肤质细节与日常私服质感描述，保留真实镜头景深与发丝高光。", 12)
	roster := []ensembleTestMember{
		{"dafeiyu", "大肥鱼", "DeepSeek鲸鱼娘真人化造型：浅银蓝渐变长发与双鲸鱼发箍。" + richTail, color.NRGBA{80, 140, 220, 255}},
		{"doubao", "豆包", "豆包造型：齐肩深棕短发配红色细发夹与甜暖日常穿搭。" + richTail, color.NRGBA{230, 120, 120, 255}},
		{"hajimi", "哈吉米", "Gemini娘真人化造型：紫蓝渐变长发配毛绒猫耳发箍与纯紫罗兰大瞳。" + richTail, color.NRGBA{160, 110, 230, 255}},
		{"cmei", "C妹", "Claude娘真人化造型：焦糖暖棕橘微卷长发配极简淡金太阳发饰。" + richTail, color.NRGBA{240, 160, 70, 255}},
		{"gmei", "G妹", "OpenAI娘真人化造型：丝滑银白长发配白玉小龙角与OpenAI六角涡轮胸针。" + richTail, color.NRGBA{210, 220, 235, 255}},
		{"kmei", "K妹", "Kimi娘真人化造型：暖栗茶棕低双马尾与银色小弯月发夹。" + richTail, color.NRGBA{200, 170, 150, 255}},
	}
	for _, member := range roster {
		libID := "persona-appearance-" + member.id
		storage := "appearance-rich-" + member.id + ".png"
		pngBytes := encodeSolidPNG(t, 120, 180, member.clr)
		if err := os.WriteFile(filepath.Join(mediaDir, storage), pngBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := rt.configStore.db.Exec(
			`INSERT INTO personas (id, namespace, name, personality, created_at, updated_at)
			 VALUES (?, 'default', ?, 'rich ensemble test', ?, ?)
			 ON CONFLICT(id) DO UPDATE SET name = excluded.name, updated_at = excluded.updated_at`,
			member.id, member.name, now, now,
		)
		if err != nil {
			t.Fatal(err)
		}
		_, err = rt.configStore.db.Exec(
			`INSERT INTO appearance_libraries (id, name, visual_description, enabled, created_at, updated_at)
			 VALUES (?, ?, ?, 1, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET name = excluded.name, visual_description = excluded.visual_description, enabled = 1, updated_at = excluded.updated_at`,
			libID, member.name, member.desc, now, now,
		)
		if err != nil {
			t.Fatal(err)
		}
		_, err = rt.configStore.db.Exec(
			`DELETE FROM persona_appearance_libraries WHERE persona_id = ?`,
			member.id,
		)
		if err != nil {
			t.Fatal(err)
		}
		_, err = rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO persona_appearance_libraries (persona_id, library_id, updated_at) VALUES (?, ?, ?)`,
			member.id, libID, now,
		)
		if err != nil {
			t.Fatal(err)
		}
		_, err = rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO appearance_library_references
			 (id, library_id, media_type, mime_type, original_name, storage_name, byte_size, category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at)
			 VALUES (?, ?, 'image', 'image/png', ?, ?, ?, 'identity', ?, ?, 1, 1, 0, ?, ?)`,
			"ref-rich-"+member.id, libID, storage, storage, len(pngBytes), member.name,
			strings.Repeat("主身份参考图备注：严格保持真人五官与标志性饰品辨识度。", 6), now, now,
		)
		if err != nil {
			t.Fatal(err)
		}
		extraStorage := "appearance-extra-" + member.id + ".png"
		if err := os.WriteFile(filepath.Join(mediaDir, extraStorage), pngBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO appearance_library_references
			 (id, library_id, media_type, mime_type, original_name, storage_name, byte_size, category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at)
			 VALUES (?, ?, 'image', 'image/png', ?, ?, ?, 'reference', ?, ?, 0, 1, 1, ?, ?)`,
			"ref-extra-"+member.id, libID, extraStorage, extraStorage, len(pngBytes), member.name+"穿搭",
			strings.Repeat("形象一致性补充备注：保持发色光泽和饰品位置不变。", 8), now, now,
		)
		if err != nil {
			t.Fatal(err)
		}
	}

	plan, err := rt.prepareVisualGeneration(
		context.Background(),
		runRecord{PersonaID: "dafeiyu", ConversationKind: "private", IsAdmin: true},
		"来个你们团照",
		"image",
		0,
	)
	if err != nil {
		t.Fatalf("expected 6-member rich-description ensemble photo to succeed without exceeding prompt limit, got: %v", err)
	}
	if len(plan.Prompt) > maxImagePromptBytes {
		t.Fatalf("compiled ensemble prompt bytes = %d, want <= %d", len(plan.Prompt), maxImagePromptBytes)
	}
	if len(plan.EnsembleMembers) != 6 {
		t.Fatalf("expected 6 ensemble members, got %v", plan.EnsembleMembers)
	}
	for _, wantName := range []string{"大肥鱼", "豆包", "哈吉米", "C妹", "G妹", "K妹"} {
		if !strings.Contains(plan.Prompt, wantName) {
			t.Fatalf("expected compiled prompt to include member %q", wantName)
		}
	}
}

func TestVisualEnsembleDeliveryValidationPreservesPrivateAndMentionRuns(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir

	seedEnsembleTestRoster(t, rt, mediaDir)

	var ensembleToolCall chatToolCall
	ensembleToolCall.Function.Name = "grok_generate_image"
	scene, _ := progressMessageOptions(runtimeMessagePolicy{}, []chatToolCall{ensembleToolCall}, "给个你们ai女团团照")
	if scene != "photo-progress" {
		t.Fatalf("progressMessageOptions ensemble scene = %q, want photo-progress", scene)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	cases := []struct {
		id               string
		conversationKind string
		isMentionBot     bool
	}{
		{id: "run-ensemble-private", conversationKind: "private", isMentionBot: false},
		{id: "run-ensemble-group-mention", conversationKind: "group", isMentionBot: true},
	}

	for _, tc := range cases {
		mentionInt := 0
		if tc.isMentionBot {
			mentionInt = 1
		}
		if _, err := rt.db.Exec(
			`INSERT INTO agent_runs (id, event_id, reply_handle, conversation_ref, conversation_kind, sender_ref, persona_id, is_mention_bot, state, created_at, updated_at)
			 VALUES (?, ?, 'reply-handle', 'conv-1', ?, 'user-1', 'doubao', ?, 'running', ?, ?)`,
			tc.id, "evt-"+tc.id, tc.conversationKind, mentionInt, now, now,
		); err != nil {
			t.Fatal(err)
		}

		run := runRecord{
			ID:               tc.id,
			ConversationRef:  "conv-1",
			ConversationKind: tc.conversationKind,
			SenderRef:        "user-1",
			PersonaID:        "doubao",
			IsMentionBot:     tc.isMentionBot,
			CreatedAt:        now,
		}
		if _, err := rt.prepareVisualGeneration(context.Background(), run, "给个你们ai女团团照", "image", 0); err != nil {
			t.Fatalf("%s prepareVisualGeneration failed: %v", tc.id, err)
		}
		if err := rt.ensureRunVisualAppearanceCurrent(context.Background(), run.ID); err != nil {
			t.Fatalf("%s ensureRunVisualAppearanceCurrent failed: %v", tc.id, err)
		}
		err := rt.enqueueAgentReply(run, agentReply{
			Text:        "合照来啦",
			Attachments: []agentAttachment{{Kind: "image", Name: "ensemble.png", LocalPath: filepath.Join(mediaDir, "ensemble.png")}},
		}, "")
		if err != nil {
			t.Fatalf("%s enqueueAgentReply failed: %v", tc.id, err)
		}
		var deliveredCount int
		if err := rt.db.QueryRow(
			`SELECT count(*) FROM agent_deliveries WHERE run_id = ? AND phase = 'terminal'`, run.ID,
		).Scan(&deliveredCount); err != nil || deliveredCount != 1 {
			t.Fatalf("%s expected 1 terminal delivery, got %d err=%v", tc.id, deliveredCount, err)
		}
	}
}

func TestVisualEnsembleSceneDiversityAndExplicitLocationOverride(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir
	seedEnsembleTestRoster(t, rt, mediaDir)

	baseTime := time.Now().UTC()
	seenScenes := make([]string, 0, 4)
	seenActions := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		rid := "run-diverse-" + string(rune('a'+i))
		ts := baseTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		if _, err := rt.db.Exec(
			`INSERT INTO agent_runs (id, event_id, reply_handle, conversation_ref, conversation_kind, sender_ref, persona_id, agent_instance_id, transport, transport_instance, memory_namespace, thread_key, is_mention_bot, state, created_at, updated_at)
			 VALUES (?, ?, 'rh', 'conv-div', 'group', 'user-div', 'doubao', 'inst-1', 'qq_official', '', 'ns', '', 1, 'delivered', ?, ?)`,
			rid, "evt-"+rid, ts, ts,
		); err != nil {
			t.Fatal(err)
		}
		run := runRecord{
			ID:               rid,
			ConversationRef:  "conv-div",
			ConversationKind: "group",
			SenderRef:        "user-div",
			PersonaID:        "doubao",
			AgentInstanceID:  "inst-1",
			Transport:        "qq_official",
			MemoryNamespace:  "ns",
			IsMentionBot:     true,
			CreatedAt:        ts,
		}
		plan, err := rt.prepareVisualGeneration(context.Background(), run, "给个你们ai女团团照", "image", 0)
		if err != nil {
			t.Fatalf("round %d prepareVisualGeneration failed: %v", i, err)
		}
		scene := plan.Variables["scene"]
		action := plan.Variables["action"]
		if scene == "" || action == "" {
			t.Fatalf("round %d expected non-empty scene/action, got %+v", i, plan.Variables)
		}
		for _, prev := range seenScenes {
			if prev == scene {
				t.Fatalf("round %d repeated scene %q across consecutive ensemble generations (%v)", i, scene, seenScenes)
			}
		}
		for _, prev := range seenActions {
			if prev == action {
				t.Fatalf("round %d repeated action %q across consecutive ensemble generations (%v)", i, action, seenActions)
			}
		}
		if !strings.Contains(plan.Prompt, "本次合影构图与实拍分镜") || strings.Contains(plan.Prompt, "上排从左到右") {
			t.Fatalf("round %d expected front-loaded storyboard without grid coordinate priming: %s", i, plan.Prompt)
		}
		seenScenes = append(seenScenes, scene)
		seenActions = append(seenActions, action)
	}

	explicitRun := runRecord{
		ID:               "run-explicit-beach",
		ConversationRef:  "conv-div",
		ConversationKind: "group",
		SenderRef:        "user-div",
		PersonaID:        "doubao",
		AgentInstanceID:  "inst-1",
		Transport:        "qq_official",
		MemoryNamespace:  "ns",
		IsMentionBot:     true,
		CreatedAt:        baseTime.Add(10 * time.Second).Format(time.RFC3339Nano),
	}
	explicitPlan, err := rt.prepareVisualGeneration(context.Background(), explicitRun, "来张海边女团团照", "image", 0)
	if err != nil {
		t.Fatalf("explicit location prepareVisualGeneration failed: %v", err)
	}
	if explicitPlan.Variables["scene"] != "" {
		t.Fatalf("expected empty scene variable when user explicitly specified beach, got %q", explicitPlan.Variables["scene"])
	}
	if explicitPlan.Variables["action"] == "" {
		t.Fatalf("expected action formation still assigned for explicit beach request")
	}
}

func TestVisualEnsembleTaskIntentRecoveryAndDailyCosMotifs(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir
	seedEnsembleTestRoster(t, rt, mediaDir)

	// Persist canonical user intent "来个团照", then pass a rewritten LLM tool prompt omitting "团照".
	run := intentTestRun("intent-group")
	run.ConversationRef = "conv-intent-group"
	run.ConversationKind = "group"
	run.PersonaID = "doubao"
	run.IsMentionBot = true
	if admitTestTaskIntent(t, rt, run, "来个团照") == nil {
		t.Fatal("failed to persist canonical intent for group ensemble test")
	}

	ensemblePlan, err := rt.prepareVisualGeneration(context.Background(), run, "拍张温馨客厅聚会姐妹合影", "image", 0)
	if err != nil {
		t.Fatalf("prepareVisualGeneration with recovered intent failed: %v", err)
	}
	if len(ensemblePlan.EnsembleMembers) != 5 {
		t.Fatalf("expected full 5-member ensemble from intent recovery, got %d (%v)", len(ensemblePlan.EnsembleMembers), ensemblePlan.EnsembleMembers)
	}
	if !strings.Contains(ensemblePlan.Prompt, "必须完整画齐所列全部 5 位成员") ||
		!strings.Contains(ensemblePlan.Prompt, "专属COS标识") ||
		!strings.Contains(ensemblePlan.Prompt, "太阳放射星芒") {
		t.Fatalf("ensemble prompt missing member-count/COS anchor guard: %s", ensemblePlan.Prompt)
	}

	// Single daily selfie for cmei injects daily COS anchor unless user explicitly opts out.
	dailyPlan, err := rt.prepareVisualGeneration(
		context.Background(),
		runRecord{ID: "run-cmei-daily", PersonaID: "cmei", ConversationKind: "private", IsMentionBot: true},
		"在书房窗边拍一张自拍",
		"image",
		0,
	)
	if err != nil {
		t.Fatalf("cmei daily photo plan failed: %v", err)
	}
	if !strings.Contains(dailyPlan.Prompt, "日常造型细节指引") || !strings.Contains(dailyPlan.Prompt, "太阳放射星芒") {
		t.Fatalf("expected cmei daily photo prompt to retain COS motif anchor, got: %s", dailyPlan.Prompt)
	}

	noAccessoryPlan, err := rt.prepareVisualGeneration(
		context.Background(),
		runRecord{ID: "run-cmei-plain", PersonaID: "cmei", ConversationKind: "private", IsMentionBot: true},
		"在书房窗边拍一张自拍，摘掉饰品不要发夹",
		"image",
		0,
	)
	if err != nil {
		t.Fatalf("cmei plain no-accessory plan failed: %v", err)
	}
	if strings.Contains(noAccessoryPlan.Prompt, "日常造型细节指引") {
		t.Fatalf("expected no COS accessory guidance when user asked to remove accessories: %s", noAccessoryPlan.Prompt)
	}
}

func TestVisualPlanRetainsEnsembleRefsOnAttempt1Retry(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir
	seedEnsembleTestRoster(t, rt, mediaDir)

	run := runRecord{
		ID:               "run-ensemble-retry-refs",
		ConversationRef:  "conv-ensemble-retry-refs",
		ConversationKind: "group",
		SenderRef:        "user-retry",
		PersonaID:        "doubao",
		AgentInstanceID:  "inst-1",
		Transport:        "qq_official",
		MemoryNamespace:  "ns",
		IsMentionBot:     true,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339Nano),
	}

	plan0, err := rt.prepareVisualGeneration(context.Background(), run, "拍一张女团五人合影", "image", 0)
	if err != nil {
		t.Fatalf("attempt 0 prepareVisualGeneration failed: %v", err)
	}
	if len(plan0.EnsembleReferences) != 5 || len(plan0.EnsembleMembers) != 5 || plan0.Reference == "" {
		t.Fatalf("attempt 0 expected 5 ensemble refs + collage URI, got refs=%d members=%d hasURI=%v",
			len(plan0.EnsembleReferences), len(plan0.EnsembleMembers), plan0.Reference != "")
	}

	// Attempt 1 reloads the persisted visual_plan stage from DB and MUST re-hydrate all 5 individual EnsembleReferences.
	plan1, err := rt.prepareVisualGeneration(context.Background(), run, "拍一张女团五人合影", "image", 1)
	if err != nil {
		t.Fatalf("attempt 1 prepareVisualGeneration failed: %v", err)
	}
	if len(plan1.EnsembleReferences) != 5 {
		t.Fatalf("attempt 1 lost EnsembleReferences on reload: got %d, want 5", len(plan1.EnsembleReferences))
	}
	if len(plan1.EnsembleMembers) != 5 || plan1.Reference == "" {
		t.Fatalf("attempt 1 lost ensemble metadata: members=%d hasURI=%v", len(plan1.EnsembleMembers), plan1.Reference != "")
	}
	for i, ref := range plan1.EnsembleReferences {
		if !strings.HasPrefix(ref, "data:image/") {
			t.Fatalf("attempt 1 EnsembleReferences[%d] not hydrated data URI: %q", i, ref[:min(32, len(ref))])
		}
	}
}

func TestVisualEnsembleAllModelTroupeAliasesAnchorsAndNoTrademarks(t *testing.T) {
	// Explicit peer detection (excluding selfPersonaID) for newly added model-troupe sisters + SEED豆包 + aqi.
	targets := detectEnsembleTargets("aqi", "拍张G小谱、千问大小姐、X妹和SEED豆包的合照")
	found := map[string]bool{}
	for _, tgt := range targets {
		found[tgt.id] = true
	}
	for _, want := range []string{"glm", "qwen", "grok", "doubao"} {
		if !found[want] {
			t.Fatalf("expected detectEnsembleTargets(aqi, ...) to include %q, got %+v", want, targets)
		}
	}
	targetsWithAqi := detectEnsembleTargets("doubao", "拍张阿栖、G小谱、千问大小姐和X妹的合照")
	foundWithAqi := map[string]bool{}
	for _, tgt := range targetsWithAqi {
		foundWithAqi[tgt.id] = true
	}
	for _, want := range []string{"aqi", "glm", "qwen", "grok"} {
		if !foundWithAqi[want] {
			t.Fatalf("expected detectEnsembleTargets(doubao, ...) to include %q, got %+v", want, targetsWithAqi)
		}
	}

	// All 9 model-troupe sisters + flagship aqi + 2 private personas must have full visual anchors.
	anchorIDs := []string{
		"aqi", "doubao", "glm", "qwen", "grok", "cmei", "gmei", "hajimi", "kmei", "dafeiyu", "xiaoman", "luna-lab",
	}
	for _, pid := range anchorIDs {
		facial := ensembleMemberFacialAnchor(pid)
		motif := personaDailyCosMotifAnchor(pid)
		motion := personaVideoMotionAnchor(pid)
		if strings.TrimSpace(facial) == "" || strings.TrimSpace(motif) == "" || strings.TrimSpace(motion) == "" {
			t.Fatalf("persona %s missing visual anchor(s): facial=%q motif=%q motion=%q", pid, facial, motif, motion)
		}
		combined := strings.ToLower(facial + " " + motif + " " + motion)
		for _, brand := range []string{"openai", "chatgpt", "anthropic", "deepseek", "google"} {
			if strings.Contains(combined, brand) {
				t.Fatalf("persona %s visual anchor leaked third-party trademark %q: %s", pid, brand, combined)
			}
		}
	}

	// gmei daily COS motif retains 6-loop hexagonal geometry without third-party brand labels.
	gmeiMotif := personaDailyCosMotifAnchor("gmei")
	if !strings.Contains(gmeiMotif, "6-loop") || !strings.Contains(gmeiMotif, "六角涡轮") {
		t.Fatalf("expected gmei motif to retain 6-loop hexagonal geometry, got %q", gmeiMotif)
	}
}
