package main

import (
	"context"
	"encoding/json"
	"erdai-agent-core/internal/voice"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestV0311IdolTuningV8MigrationAndLunaCompletion(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	idols := []struct{ id, name string }{
		{"doubao-ai", "豆包"},
		{"dafeiyu", "大肥鱼"},
		{"hajimi", "哈吉米"},
		{"cmei", "C妹"},
		{"gmei", "G妹"},
		{"xiaoman", "小满"},
	}
	for _, idol := range idols {
		if _, err := rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO personas (id, namespace, name, description, personality, post_history_instructions, created_at, updated_at)
			 VALUES (?, 'default', ?, ?, 'idol', 'template', ?, ?)`,
			idol.id, idol.name, idol.name+"设定", now, now,
		); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES (?, ?, ?)`,
			idol.id, `{"maxReplyChars":64,"maxReplySentences":2,"expressionPrompt":"10~26字","visualPromptOverride":"深黑微卷中长发、空气刘海与银色星月发夹"}`, now,
		); err != nil {
			t.Fatal(err)
		}
	}
	// Legacy luna-lab row pointing to removed grok-4.5-chat endpoint.
	_, _ = rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO personas (id, namespace, name, description, created_at, updated_at) VALUES ('luna-lab', 'default', 'Luna', '', ?, ?)`,
		now, now,
	)
	_, _ = rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES ('luna-lab', '{"personaId":"luna-lab","endpointId":"grok-4.5-chat","maxReplyChars":80}', ?)`,
		now,
	)
	// Conflicting legacy doubao worldbooks & stale doubao-ai voice row & polluted policies.
	_, _ = rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO worldbook_entries (id, persona_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective, priority, position, insertion_order, token_budget, created_at, updated_at)
		 VALUES
		 ('doubao-chinese-internet-voice', 'doubao', '[]', '[]', '冲突旧口癖', '老旧语气', 1, 1, 0, 90, 'after_char', 0, 200, ?, ?),
		 ('doubao-fewshot-old', 'doubao', '[]', '[]', '旧fewshot', '旧示例', 1, 1, 0, 90, 'after_char', 0, 200, ?, ?)`,
		now, now, now, now,
	)
	_, _ = rt.configStore.db.Exec(`
		CREATE TABLE IF NOT EXISTS companion_persona_voices (
			persona_id TEXT PRIMARY KEY,
			engine TEXT NOT NULL DEFAULT 'edge',
			voice_id TEXT NOT NULL DEFAULT '',
			rate TEXT NOT NULL DEFAULT '+0%',
			pitch TEXT NOT NULL DEFAULT '+0Hz',
			style_prompt TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL
		)`)
	_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO companion_persona_voices (persona_id, engine, voice_id, rate, pitch, style_prompt, updated_at) VALUES ('doubao-ai', 'edge', 'zh-CN-XiaoyiNeural', '+0%', '+0Hz', '', ?)`, now)
	setTestIntegration(t, rt.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsPersonaIds": []string{"doubao-ai", "doubao", "dafeiyu"},
	})
	setTestIntegration(t, rt.configStore.db, "grok_policy", map[string]any{
		"ttsPersonaIds": []string{"doubao-ai", "xiaoman"},
	})

	for round := 0; round < 2; round++ {
		tx, err := rt.configStore.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := seedCoreConfig(tx, nativeCoreSchemaVersion); err != nil {
			_ = tx.Rollback()
			t.Fatalf("seedCoreConfig round %d: %v", round, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}

	// Verify V8 marker exists.
	var v8Count int
	if err := rt.configStore.db.QueryRow(`SELECT count(*) FROM integration_settings WHERE id = ?`, idolPersonaTuningV8MarkerID).Scan(&v8Count); err != nil || v8Count != 1 {
		t.Fatalf("expected v8 marker, got %d err=%v", v8Count, err)
	}

	// Verify V17 cleared stale visualPromptOverride on xiaoman while keeping expressionPrompt intact.
	var xmProfile string
	if err := rt.configStore.db.QueryRow(`SELECT profile_json FROM persona_runtime_profiles WHERE persona_id = 'xiaoman'`).Scan(&xmProfile); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(xmProfile, "visualPromptOverride") || strings.Contains(xmProfile, "银色星月发夹") || !strings.Contains(xmProfile, "小助理") {
		t.Fatalf("unexpected xiaoman profile after V17 override cleanup: %s", xmProfile)
	}

	// Verify luna-lab completed & grok-4.5-chat migrated to ohlao-gpt-6.1-sol.
	var lunaFirst, lunaSys, lunaEx, lunaProfile string
	if err := rt.configStore.db.QueryRow(`SELECT first_message, system_prompt, message_example FROM personas WHERE id = 'luna-lab'`).Scan(&lunaFirst, &lunaSys, &lunaEx); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(lunaFirst) == "" || strings.TrimSpace(lunaSys) == "" || strings.Count(lunaEx, "{{user}}:") < 3 {
		t.Fatalf("incomplete luna-lab card: first=%q sys=%q ex=%q", lunaFirst, lunaSys, lunaEx)
	}
	if err := rt.configStore.db.QueryRow(`SELECT profile_json FROM persona_runtime_profiles WHERE persona_id = 'luna-lab'`).Scan(&lunaProfile); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(lunaProfile, "grok-4.5-chat") || !strings.Contains(lunaProfile, "ohlao-gpt-6.1-sol") {
		t.Fatalf("luna-lab endpoint migration failed: %s", lunaProfile)
	}

	// Verify all 7 personas have 3-turn examples & video fixed replies.
	sevenIDs := []string{"doubao", "xiaoman", "dafeiyu", "hajimi", "cmei", "gmei", "luna-lab"}
	for _, pid := range sevenIDs {
		var ex string
		if err := rt.configStore.db.QueryRow(`SELECT message_example FROM personas WHERE id = ?`, pid).Scan(&ex); err != nil {
			t.Fatal(err)
		}
		if strings.Count(ex, "{{user}}:") < 3 || strings.Count(ex, "{{char}}:") < 3 {
			t.Fatalf("persona %s expected 3-turn message_example, got %q", pid, ex)
		}
		for _, scene := range []string{"video-progress", "video-completion", "video-async-handoff"} {
			got := rt.personaFixedReply(context.Background(), runRecord{PersonaID: pid}, scene, []string{"FALLBACK_SENTINEL"})
			if got == "" || got == "FALLBACK_SENTINEL" {
				t.Fatalf("persona %s scene %s did not resolve V8 reply: %q", pid, scene, got)
			}
		}
	}

	// Verify doubao conflicting worldbooks cleaned & 14 keyword-triggered wb-lore-* entries created.
	var staleWBCount, loreCount int
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM worldbook_entries WHERE persona_id = 'doubao' AND (id = 'doubao-chinese-internet-voice' OR id LIKE 'doubao-fewshot-%')`).Scan(&staleWBCount)
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM worldbook_entries WHERE id LIKE 'wb-lore-%' AND constant = 0 AND selective = 0 AND enabled = 1`).Scan(&loreCount)
	if staleWBCount != 0 || loreCount != 14 {
		t.Fatalf("unexpected worldbook state: staleWB=%d lore=%d", staleWBCount, loreCount)
	}

	// Verify selective wb-lore-* triggers only on keyword match.
	cfg, _ := rt.configStore.runtimeConfig()
	cfg.PersonaInjectionEnabled = true
	cfg.WorldbookInjectionEnabled = true
	lunaPID := "luna-lab"
	_, matchedEntries, err := rt.configStore.personaAndWorldbook(cfg, &lunaPID, "今晚台灯配冰美式改下方案")
	if err != nil {
		t.Fatal(err)
	}
	foundLore := false
	for _, e := range matchedEntries {
		if e.ID == "wb-lore-luna-1" {
			foundLore = true
		}
	}
	if !foundLore {
		t.Fatalf("expected wb-lore-luna-1 triggered on keyword, got %+v", matchedEntries)
	}

	// Verify companion_persona_voices aligned to 7 rows without doubao-ai.
	var orphanVoices, totalVoices int
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM companion_persona_voices WHERE persona_id = 'doubao-ai'`).Scan(&orphanVoices)
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM companion_persona_voices`).Scan(&totalVoices)
	if orphanVoices != 0 || totalVoices != 7 {
		t.Fatalf("companion_persona_voices mismatch: orphan=%d total=%d", orphanVoices, totalVoices)
	}
	gmeiVoice, ok, err := rt.configStore.getPersonaVoiceSetting("gmei")
	if err != nil || !ok || gmeiVoice.VoiceID != "zh-CN-XiaoxiaoNeural" {
		t.Fatalf("gmei voice mismatch: ok=%v rec=%+v err=%v", ok, gmeiVoice, err)
	}

	// Verify voice_policy & grok_policy drop doubao-ai and contain all 7 IDs.
	for _, settingID := range []string{"voice_policy", "grok_policy"} {
		var raw string
		if err := rt.configStore.db.QueryRow(`SELECT config_json FROM integration_settings WHERE id = ?`, settingID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		_ = json.Unmarshal([]byte(raw), &doc)
		rawList, _ := doc["ttsPersonaIds"].([]any)
		if len(rawList) != 7 {
			t.Fatalf("%s expected 7 ttsPersonaIds, got %v", settingID, rawList)
		}
		for _, item := range rawList {
			if item == "doubao-ai" {
				t.Fatalf("%s still contained doubao-ai: %v", settingID, rawList)
			}
		}
	}

	if !strings.Contains(roleSwitchPersonaGreeting("luna-lab", "Luna"), "穹顶") {
		t.Fatalf("unexpected luna-lab switch greeting")
	}
}

func TestV0311VideoDirectorCandidEnsembleDurationAndGuards(t *testing.T) {
	resetPrivatePersonaRegistryForTest()
	defer resetPrivatePersonaRegistryForTest()

	// 1. Duration & aspect ratio parsing.
	for _, tc := range []struct {
		prompt string
		dur    int
		ratio  string
	}{
		{"拍个4秒的自拍视频", 4, "9:16"},
		{"来一段8s女团跳舞视频", 8, "16:9"},
		{"给我录一条十秒生活视频", 10, "9:16"},
		{"去偷拍一下g妹发个视频", 6, "9:16"},
		{"给我横屏自拍视频，480p", 6, "16:9"},
	} {
		opts := videoGenerationOptionsForPrompt(tc.prompt)
		if opts.Duration != tc.dur || opts.AspectRatio != tc.ratio {
			t.Fatalf("videoGenerationOptionsForPrompt(%q) = %+v, want dur=%d ratio=%s", tc.prompt, opts, tc.dur, tc.ratio)
		}
	}

	// 2. All 7 personaVideoMotionAnchor distinct + private pack override.
	seenAnchor := map[string]bool{}
	for _, pid := range []string{"doubao", "xiaoman", "dafeiyu", "hajimi", "cmei", "gmei", "luna-lab"} {
		anchor := personaVideoMotionAnchor(pid)
		if anchor == "" || seenAnchor[anchor] {
			t.Fatalf("expected unique non-empty video motion anchor for %s, got %q", pid, anchor)
		}
		seenAnchor[anchor] = true
	}
	registerPrivatePersonaRuntimeMetadata(privatePersonaPack{
		PersonaID:         "xiaoman",
		VideoMotionAnchor: "私有包定制微动作：轻按左胸银蓝徽章眨眼浅笑。",
	})
	if got := personaVideoMotionAnchor("xiaoman"); !strings.Contains(got, "私有包定制微动作") {
		t.Fatalf("expected private VideoMotionAnchor override, got %q", got)
	}

	// 3. Candid peer video & ensemble video planning + compile.
	rt := newIdleRuntime(t)
	defer rt.Close()
	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir
	now := time.Now().UTC().Format(time.RFC3339Nano)
	roster := []struct {
		id, name, desc string
		clr            color.NRGBA
	}{
		{"xiaoman", "小助理（阿栖）", "23岁心形脸深栗棕长直发", color.NRGBA{210, 170, 170, 255}},
		{"doubao", "豆包", "22岁鹅蛋脸红围巾", color.NRGBA{220, 120, 120, 255}},
		{"dafeiyu", "大肥鱼", "19岁娃娃脸深蓝长发", color.NRGBA{110, 150, 220, 255}},
		{"hajimi", "哈吉米", "20岁尖V猫脸异色瞳", color.NRGBA{160, 130, 220, 255}},
		{"cmei", "C妹", "25岁修长瓜子脸橙橘长发", color.NRGBA{230, 160, 100, 255}},
		{"gmei", "G妹", "28岁高颧骨微方颌御姐银白长发", color.NRGBA{200, 210, 220, 255}},
	}
	for _, m := range roster {
		imgBytes := encodeSolidPNG(t, 120, 160, m.clr)
		fname := "ref-" + m.id + ".png"
		if err := os.WriteFile(filepath.Join(mediaDir, fname), imgBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		libID := "lib-" + m.id
		_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO personas (id, namespace, name, visual_description, created_at, updated_at) VALUES (?, 'default', ?, ?, ?, ?)`, m.id, m.name, m.desc, now, now)
		_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO appearance_libraries (id, name, visual_description, enabled, created_at, updated_at) VALUES (?, ?, ?, 1, ?, ?)`, libID, m.name, m.desc, now, now)
		_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO persona_appearance_libraries (persona_id, library_id, updated_at) VALUES (?, ?, ?)`, m.id, libID, now)
		_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO appearance_library_references (id, library_id, media_type, mime_type, original_name, storage_name, byte_size, category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at) VALUES (?, ?, 'image', 'image/png', ?, ?, ?, 'identity', ?, '', 1, 1, 0, ?, ?)`, "ref-"+m.id, libID, fname, fname, len(imgBytes), m.name, now, now)
	}

	candidRun := runRecord{PersonaID: "xiaoman", IsMentionBot: true, ConversationKind: "group"}
	candidPlan, err := rt.prepareVisualGeneration(context.Background(), candidRun, "去偷拍一下g妹发个视频", "video", 0)
	if err != nil {
		t.Fatalf("prepareVisualGeneration candid video failed: %v", err)
	}
	if candidPlan.SubjectPersonaID != "gmei" || !strings.Contains(candidPlan.Prompt, "跨角色日常抓拍单人视频（画面仅出现【G妹】本人 1 人）") || !strings.Contains(candidPlan.Prompt, "银灰凤眼") {
		t.Fatalf("unexpected candid video plan: subject=%q prompt=%s", candidPlan.SubjectPersonaID, candidPlan.Prompt)
	}

	ensemblePlan, err := rt.prepareVisualGeneration(context.Background(), candidRun, "给我们拍段女团跳舞视频", "video", 0)
	if err != nil {
		t.Fatalf("prepareVisualGeneration ensemble video failed: %v", err)
	}
	if len(ensemblePlan.EnsembleMembers) != 6 || !strings.Contains(ensemblePlan.Prompt, "多角色同框动态视频方案") {
		t.Fatalf("unexpected ensemble video plan: members=%v prompt=%s", ensemblePlan.EnsembleMembers, ensemblePlan.Prompt)
	}

	// 4. Non-admin video refusal & NSFW video prompt guard.
	setTestIntegration(t, rt.configStore.db, "image_policy", map[string]any{"enabled": true, "nonAdminPersonaOnly": true})
	var boundaryDoc map[string]any
	if err := json.Unmarshal([]byte(nativeContentBoundaryPolicyDefaults), &boundaryDoc); err != nil {
		t.Fatal(err)
	}
	boundaryDoc["nsfwEnabled"] = false
	setTestIntegration(t, rt.configStore.db, "content_boundary_policy", boundaryDoc)
	nonAdmin := runRecord{PersonaID: "gmei", IsAdmin: false, ConversationKind: "group", IsMentionBot: true}
	if !rt.nonAdminVideoBlocked(nonAdmin, "生成一段宇宙战舰飞跃黑洞视频", "生成一段宇宙战舰飞跃黑洞视频") {
		t.Fatalf("expected nonAdminVideoBlocked to reject unrelated generic video prompt")
	}
	if rt.nonAdminVideoBlocked(nonAdmin, "去偷拍一下豆包发个视频", "去偷拍一下豆包发个视频") {
		t.Fatalf("expected nonAdminVideoBlocked to allow peer candid video")
	}
	resNSFW, err := rt.executeBuiltIn(context.Background(), runRecord{PersonaID: "gmei", IsAdmin: true}, runtimeTool{AdapterRef: "grok_generate_video"}, map[string]any{
		"prompt": "拍摄全裸露点色情挑逗视频",
	})
	if err != nil || !strings.Contains(resNSFW.Content, "blocked by nsfw visual policy") || resNSFW.UserMessage == "" {
		t.Fatalf("expected NSFW video gate block, got res=%+v err=%v", resNSFW, err)
	}

	// 5. Async handoff reply should resolve persona-specific sample.
	if _, err := rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO persona_samples (id, persona_id, scene_tags_json, relationship_stage, emotion, context, candidate_replies_json, forbidden_expressions_json, source, weight, enabled, created_at, updated_at)
		 VALUES ('v0311-handoff-gmei', 'gmei', '["runtime:video-async-handoff"]', '*', '从容', '异步转后台', '["这种有分量的成片别催，我让后台稳稳接着跑完。"]', '[]', 'test', 95, 1, ?, ?)`,
		now, now,
	); err != nil {
		t.Fatal(err)
	}
	handoffRes, handoffErr := rt.executeMediaQuality(context.Background(), runRecord{ID: "run-v0311-q", PersonaID: "gmei"}, mediaQualityRequest{MediaType: "video", Prompt: "test"}, func(context.Context, int, string) (toolResult, error) {
		return toolResult{}, errVideoAsyncHandedOff
	})
	if handoffErr != nil || !handoffRes.PreserveUserMessage || !strings.Contains(handoffRes.UserMessage, "后台稳稳接着跑完") {
		t.Fatalf("unexpected persona async handoff reply: res=%+v err=%v", handoffRes, handoffErr)
	}
}

func TestV0311VoiceProfilesAndTTSSanitization(t *testing.T) {
	edgeVoices := voice.EdgeChineseVoices()
	hasAva, hasEmma := false, false
	for _, spec := range edgeVoices {
		if spec.ID == "en-US-AvaMultilingualNeural" {
			hasAva = true
		}
		if spec.ID == "en-US-EmmaMultilingualNeural" {
			hasEmma = true
		}
	}
	if !hasAva || !hasEmma {
		t.Fatalf("expected multilingual voices Ava & Emma in curated list, got ava=%v emma=%v", hasAva, hasEmma)
	}

	seenEdgeTuple := map[string]string{}
	for _, pid := range []string{"doubao", "xiaoman", "dafeiyu", "hajimi", "cmei", "gmei", "luna-lab"} {
		prof := voice.DefaultPersonaVoiceProfile(pid)
		tuple := prof.EdgeVoice + "|" + prof.EdgeRate + "|" + prof.EdgePitch
		if prev, dup := seenEdgeTuple[tuple]; dup {
			t.Fatalf("duplicate Edge voice tuple %q between %s and %s", tuple, prev, pid)
		}
		seenEdgeTuple[tuple] = pid
		if prof.GrokVoice == "" || prof.GeminiVoice == "" || prof.GeminiStyleHint == "" {
			t.Fatalf("incomplete voice profile for %s: %+v", pid, prof)
		}
	}
	if voice.DefaultPersonaVoiceProfile("gmei").EdgeVoice != "zh-CN-XiaoxiaoNeural" {
		t.Fatalf("expected gmei to use zh-CN-XiaoxiaoNeural, got %+v", voice.DefaultPersonaVoiceProfile("gmei"))
	}
	if voice.DefaultPersonaVoiceProfile("luna-lab").EdgeVoice != "zh-TW-HsiaoYuNeural" {
		t.Fatalf("expected luna-lab to use zh-TW-HsiaoYuNeural, got %+v", voice.DefaultPersonaVoiceProfile("luna-lab"))
	}

	cleaned := cleanTextForTTS("嘿嘿～(歪头)(偷笑) 我用 /角色 豆包 切过去啦 (￣▽￣)", 180)
	if strings.Contains(cleaned, "～") || strings.Contains(cleaned, "/角色") || strings.Contains(cleaned, "￣") || strings.Contains(cleaned, "歪头") {
		t.Fatalf("cleanTextForTTS did not sanitize properly: %q", cleaned)
	}
	if !strings.Contains(cleaned, "切换角色") {
		t.Fatalf("expected /角色 spoken normalization in %q", cleaned)
	}
	grokText := voice.FormatGrokExpressiveText("doubao", cleaned)
	if !strings.Contains(grokText, "[giggle]") {
		t.Fatalf("expected Grok expressive giggle tag in %q", grokText)
	}
	plain := stripAllVocalStageCuesForPlainTTS("(sigh) 真拿你没办法(偷笑)（笑）")
	if strings.Contains(plain, "sigh") || strings.Contains(plain, "笑") || plain != "真拿你没办法" {
		t.Fatalf("stripAllVocalStageCuesForPlainTTS unexpected output: %q", plain)
	}
}
