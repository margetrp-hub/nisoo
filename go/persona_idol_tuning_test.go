package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPersonaIdolTuningSkipsWhenNoIdolsAndAppliesIdempotently(t *testing.T) {
	// 1. Default seeded store (without 5 idol personas) must skip tuning and leave no marker.
	rtDefault := newIdleRuntime(t)
	defer rtDefault.Close()

	var markerCount int
	if err := rtDefault.configStore.db.QueryRow(
		`SELECT count(*) FROM integration_settings WHERE id IN (?, ?, ?, ?, ?, ?, ?, ?)`,
		idolPersonaTuningMarkerID, idolPersonaTuningV2MarkerID, idolPersonaTuningV3MarkerID,
		idolPersonaTuningV4MarkerID, idolPersonaTuningV5MarkerID, idolPersonaTuningV6MarkerID,
		idolPersonaTuningV7MarkerID, idolPersonaTuningV8MarkerID,
	).Scan(&markerCount); err != nil {
		t.Fatal(err)
	}
	if markerCount != 0 {
		t.Fatalf("expected no tuning marker without idol personas, got %d", markerCount)
	}

	// 2. Insert the 5 idol personas + rename doubao -> 小助理 with tight cap (50), then re-run seedCoreConfig twice.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	idols := []struct{ id, name string }{
		{"doubao-ai", "豆包"},
		{"dafeiyu", "大肥鱼"},
		{"hajimi", "哈吉米"},
		{"cmei", "C妹"},
		{"gmei", "G妹"},
	}
	for _, idol := range idols {
		if _, err := rtDefault.configStore.db.Exec(
			`INSERT INTO personas (id, namespace, name, description, personality, post_history_instructions, created_at, updated_at)
			 VALUES (?, 'default', ?, ?, 'idol', 'template', ?, ?)`,
			idol.id, idol.name, idol.name+"设定", now, now,
		); err != nil {
			t.Fatal(err)
		}
		if _, err := rtDefault.configStore.db.Exec(
			`INSERT INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES (?, ?, ?)`,
			idol.id, `{"maxReplyChars":64,"maxReplySentences":2,"expressionPrompt":"10~26字"}`, now,
		); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rtDefault.configStore.db.Exec(
		`UPDATE personas SET name = '小助理', description = '豆包是一位明确成年的伙伴', system_prompt = '当前角色卡“豆包”' || zeroblob(1000), scenario = '豆包生活在真实群聊', updated_at = ? WHERE id = 'doubao'`,
		now,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rtDefault.configStore.db.Exec(
		`INSERT OR REPLACE INTO personas (id, namespace, name, description, personality, system_prompt, post_history_instructions, created_at, updated_at)
		 VALUES ('xiaoman', 'default', '小满', '成年熟人甜妹', '直率热情', '冗长旧版提示词', '冗长旧版后置', ?, ?)`,
		now, now,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rtDefault.configStore.db.Exec(
		`INSERT OR REPLACE INTO worldbook_entries (id, persona_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective, priority, position, insertion_order, token_budget, created_at, updated_at)
		 VALUES
		 ('wb-sisters-doubao-ai', 'doubao-ai', '[]', '[]', '姐妹互认', '旧姐妹互认内容', 1, 1, 0, 90, 'after_char', 0, 200, ?, ?),
		 ('doubao-task-delivery', 'doubao', '[]', '[]', '任务交付', '只说符合豆包语气的话', 1, 1, 0, 90, 'after_char', 0, 200, ?, ?)`,
		now, now, now, now,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rtDefault.configStore.db.Exec(`UPDATE runtime_config SET max_reply_chars = 50, max_reply_sentences = 2 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}

	for round := 0; round < 2; round++ {
		tx, err := rtDefault.configStore.db.Begin()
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

	if err := rtDefault.configStore.db.QueryRow(
		`SELECT count(*) FROM integration_settings WHERE id IN (?, ?, ?, ?, ?, ?, ?, ?)`,
		idolPersonaTuningMarkerID, idolPersonaTuningV2MarkerID, idolPersonaTuningV3MarkerID,
		idolPersonaTuningV4MarkerID, idolPersonaTuningV5MarkerID, idolPersonaTuningV6MarkerID,
		idolPersonaTuningV7MarkerID, idolPersonaTuningV8MarkerID,
	).Scan(&markerCount); err != nil || markerCount != 8 {
		t.Fatalf("expected tuning markers v1..v8 = 8, got %d err=%v", markerCount, err)
	}

	// Verify V7 merged doubao-ai -> doubao (豆包) and removed doubao-ai.
	var legacyDoubaoAICount int
	if err := rtDefault.configStore.db.QueryRow(`SELECT count(*) FROM personas WHERE id = 'doubao-ai'`).Scan(&legacyDoubaoAICount); err != nil || legacyDoubaoAICount != 0 {
		t.Fatalf("expected doubao-ai deleted after V7 merge, got %d err=%v", legacyDoubaoAICount, err)
	}

	// Verify runtime replies + scene samples exist for all canonical personas after V7 merge.
	canonicalIdols := []struct{ id, name string }{
		{"doubao", "豆包"},
		{"dafeiyu", "大肥鱼"},
		{"hajimi", "哈吉米"},
		{"cmei", "C妹"},
		{"gmei", "G妹"},
	}
	for _, idol := range canonicalIdols {
		var sampleCount int
		if err := rtDefault.configStore.db.QueryRow(`SELECT count(*) FROM persona_samples WHERE persona_id = ?`, idol.id).Scan(&sampleCount); err != nil {
			t.Fatal(err)
		}
		if sampleCount < 16 {
			t.Fatalf("persona %s expected >=16 samples after tuning, got %d", idol.id, sampleCount)
		}
		for _, scene := range []string{"photo-progress", "image-completion", "image-quota"} {
			got := rtDefault.personaFixedReply(context.Background(), runRecord{PersonaID: idol.id}, scene, []string{"FALLBACK_SENTINEL"})
			if got == "" || got == "FALLBACK_SENTINEL" || strings.Contains(got, "我去试个好看的版本") || strings.Contains(got, "喏，给你做出来了") {
				t.Fatalf("persona %s scene %s returned unexpected reply %q", idol.id, scene, got)
			}
		}
	}

	var maxChars, maxSent int
	if err := rtDefault.configStore.db.QueryRow(`SELECT max_reply_chars, max_reply_sentences FROM runtime_config WHERE id = 1`).Scan(&maxChars, &maxSent); err != nil {
		t.Fatal(err)
	}
	if maxChars != 110 || maxSent != 3 {
		t.Fatalf("runtime_config cap = (%d, %d), want (110, 3)", maxChars, maxSent)
	}

	// Verify V7 consolidated doubao as 豆包 & V11 upgraded dafeiyu to innocent-silly chatty rambler.
	var dbName, dbDesc, dbPers, dbPost string
	if err := rtDefault.configStore.db.QueryRow(
		`SELECT name, description, personality, post_history_instructions FROM personas WHERE id = 'doubao'`,
	).Scan(&dbName, &dbDesc, &dbPers, &dbPost); err != nil {
		t.Fatal(err)
	}
	if dbName != "豆包" {
		t.Fatalf("expected doubao name = 豆包 after V7, got %q", dbName)
	}
	for _, needle := range []string{"红色针织大围巾", "迷糊算偏", "开心果"} {
		if !strings.Contains(dbDesc, needle) {
			t.Fatalf("doubao description missing %q: %q", needle, dbDesc)
		}
	}
	if !strings.Contains(dbPers, "元气呆萌") || !strings.Contains(dbPost, "甜暖元气傻白甜") {
		t.Fatalf("doubao personality/postHistory mismatch: pers=%q post=%q", dbPers, dbPost)
	}

	var fyDesc, fyPers, fySys string
	if err := rtDefault.configStore.db.QueryRow(
		`SELECT description, personality, system_prompt FROM personas WHERE id = 'dafeiyu'`,
	).Scan(&fyDesc, &fyPers, &fySys); err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"眼神清澈愚蠢", "小蓝鲸蕾丝发带", "白米饭"} {
		if !strings.Contains(fyDesc, needle) {
			t.Fatalf("dafeiyu description missing %q: %q", needle, fyDesc)
		}
	}
	if !strings.Contains(fyPers, "眼神清澈的愚蠢") || !strings.Contains(fySys, "白米饭") {
		t.Fatalf("dafeiyu v11 personality/system mismatch: pers=%q sys=%q", fyPers, fySys)
	}

	var v2TraitCount int
	if err := rtDefault.configStore.db.QueryRow(
		`SELECT count(*) FROM persona_traits WHERE persona_id IN ('doubao','dafeiyu') AND source = 'ohlao/erdai-agent | idol-tuning-v2'`,
	).Scan(&v2TraitCount); err != nil || v2TraitCount != 8 {
		t.Fatalf("expected 8 v2 traits across doubao & dafeiyu, got %d err=%v", v2TraitCount, err)
	}
	for _, pid := range []string{"doubao", "dafeiyu"} {
		var naiveSampleCount int
		if err := rtDefault.configStore.db.QueryRow(
			`SELECT count(*) FROM persona_samples WHERE persona_id = ?`, pid,
		).Scan(&naiveSampleCount); err != nil || naiveSampleCount < 17 {
			t.Fatalf("expected >=17 samples (incl. v2 naive) for %s, got %d err=%v", pid, naiveSampleCount, err)
		}
	}

	// Verify V7 merged 小满 + 小助理 into xiaoman (小助理（阿栖）) with public defaults free of private branding.
	var xmName, xmDesc, xmVis, xmSys string
	if err := rtDefault.configStore.db.QueryRow(
		`SELECT name, description, visual_description, system_prompt FROM personas WHERE id = 'xiaoman'`,
	).Scan(&xmName, &xmDesc, &xmVis, &xmSys); err != nil {
		t.Fatal(err)
	}
	if xmName != "小助理（阿栖）" || strings.Contains(strings.ToLower(xmDesc+xmVis+xmSys), "ohlao") {
		t.Fatalf("unexpected xiaoman V7 state: name=%q desc=%q vis=%q sys=%q", xmName, xmDesc, xmVis, xmSys)
	}
	if len([]rune(xmSys)) > 480 {
		t.Fatalf("expected compact xiaoman system_prompt <=480 runes, got %d", len([]rune(xmSys)))
	}

	var wbSisters string
	if err := rtDefault.configStore.db.QueryRow(`SELECT content FROM worldbook_entries WHERE id = 'wb-sisters-doubao'`).Scan(&wbSisters); err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"亮红大围巾", "晕碳", "顺毛秒乖", "高冷洁癖风控大小姐", "小助理"} {
		if !strings.Contains(wbSisters, needle) {
			t.Fatalf("wb-sisters-doubao missing %q: %q", needle, wbSisters)
		}
	}
	if strings.Contains(strings.ToLower(wbSisters), "ohlao") {
		t.Fatalf("public wb-sisters-doubao must not hardcode private ohlao branding: %q", wbSisters)
	}
	var v3TraitCount int
	if err := rtDefault.configStore.db.QueryRow(
		`SELECT count(*) FROM persona_traits WHERE persona_id IN ('hajimi','cmei','gmei') AND source = 'ohlao/erdai-agent | idol-tuning-v3'`,
	).Scan(&v3TraitCount); err != nil || v3TraitCount != 12 {
		t.Fatalf("expected 12 v3 traits across hajimi/cmei/gmei, got %d err=%v", v3TraitCount, err)
	}

	for _, check := range []struct{ pid, cue string }{
		{"doubao", "亮红色软糯针织大围巾"},
		{"dafeiyu", "笨蛋美人娃娃脸"},
		{"hajimi", "异色瞳"},
		{"cmei", "小V瓜子御姐骨相"},
		{"gmei", "年轻女王系大美人御姐"},
		{"xiaoman", "心形脸"},
	} {
		var vis string
		if err := rtDefault.configStore.db.QueryRow(`SELECT visual_description FROM personas WHERE id = ?`, check.pid).Scan(&vis); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(vis, check.cue) {
			t.Fatalf("%s visual_description missing %q: %q", check.pid, check.cue, vis)
		}
	}

	var v11MarkerCount, v12MarkerCount, v13MarkerCount int
	if err := rtDefault.configStore.db.QueryRow(
		`SELECT count(*) FROM integration_settings WHERE id = ?`,
		idolPersonaTuningV11MarkerID,
	).Scan(&v11MarkerCount); err != nil || v11MarkerCount != 1 {
		t.Fatalf("expected v11 marker after idol personas seeded, got %d err=%v", v11MarkerCount, err)
	}
	if err := rtDefault.configStore.db.QueryRow(
		`SELECT count(*) FROM integration_settings WHERE id = ?`,
		idolPersonaTuningV12MarkerID,
	).Scan(&v12MarkerCount); err != nil || v12MarkerCount != 1 {
		t.Fatalf("expected v12 marker after idol personas seeded, got %d err=%v", v12MarkerCount, err)
	}
	if err := rtDefault.configStore.db.QueryRow(
		`SELECT count(*) FROM integration_settings WHERE id = ?`,
		idolPersonaTuningV13MarkerID,
	).Scan(&v13MarkerCount); err != nil || v13MarkerCount != 1 {
		t.Fatalf("expected v13 marker after idol personas seeded, got %d err=%v", v13MarkerCount, err)
	}
	var gmeiVis string
	if err := rtDefault.configStore.db.QueryRow(`SELECT visual_description FROM personas WHERE id = 'gmei'`).Scan(&gmeiVis); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gmeiVis, "6-loop") || !strings.Contains(gmeiVis, "六角涡轮") || strings.Contains(gmeiVis, "银色G") || strings.Contains(gmeiVis, "花结") {
		t.Fatalf("expected gmei visual_description to use OpenAI 6-loop hexagonal logo without silver G or 花结, got %q", gmeiVis)
	}

	// Verify v13 also rewrites stale appearance_library_references.prompt_notes.
	if _, err := rtDefault.configStore.db.Exec(
		`INSERT OR IGNORE INTO appearance_libraries (id, name, visual_description, enabled, created_at, updated_at)
		 VALUES ('persona-appearance-gmei', 'G妹', '', 1, '2026-12-05T00:00:00Z', '2026-12-05T00:00:00Z')`,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rtDefault.configStore.db.Exec(
		`INSERT OR REPLACE INTO appearance_library_references
		 (id, library_id, media_type, mime_type, original_name, storage_name, byte_size, category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at)
		 VALUES ('ref-gmei-test', 'persona-appearance-gmei', 'image', 'image/jpeg', 'gmei_identity_v36.jpg', 'gmei_identity_v36.jpg', 123, 'identity', 'test', '旧备注含银色G字胸针', 1, 1, 0, '2026-12-05T00:00:00Z', '2026-12-05T00:00:00Z')`,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rtDefault.configStore.db.Exec(`DELETE FROM integration_settings WHERE id = ?`, idolPersonaTuningV13MarkerID); err != nil {
		t.Fatal(err)
	}
	tx, err := rtDefault.configStore.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := seedIdolPersonaTuningV13(tx, "2026-12-06T02:00:00Z"); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var updatedNotes string
	if err := rtDefault.configStore.db.QueryRow(
		`SELECT prompt_notes FROM appearance_library_references WHERE id = 'ref-gmei-test'`,
	).Scan(&updatedNotes); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(updatedNotes, "6-loop") || strings.Contains(updatedNotes, "银色G") || strings.Contains(updatedNotes, "花结") {
		t.Fatalf("expected v13 to update appearance_library_references.prompt_notes cleanly, got %q", updatedNotes)
	}
}

func TestPersonaSwitchGreetingRefusalAndPromptDedup(t *testing.T) {
	seenSwitch := map[string]bool{}
	seenRefuse := map[string]bool{}
	for _, p := range []struct{ id, name string }{
		{"doubao", "豆包"},
		{"xiaoman", "小助理（阿栖）"},
		{"dafeiyu", "大肥鱼"},
		{"hajimi", "哈吉米"},
		{"cmei", "C妹"},
		{"gmei", "G妹"},
	} {
		g := roleSwitchPersonaGreeting(p.id, p.name)
		if !strings.Contains(g, "已切换到「"+p.name+"」") || seenSwitch[g] {
			t.Fatalf("unexpected switch greeting for %s: %q", p.id, g)
		}
		seenSwitch[g] = true

		r := personaNonAdminImageRefusal(p.id, false)
		if r == "" || seenRefuse[r] {
			t.Fatalf("expected unique refusal for %s, got %q", p.id, r)
		}
		seenRefuse[r] = true
	}

	if !strings.Contains(roleSwitchPersonaGreeting("doubao", "豆包"), "手指头") {
		t.Fatalf("expected doubao v7 switch greeting")
	}
	if !strings.Contains(roleSwitchPersonaGreeting("dafeiyu", "大肥鱼"), "胖鱼") {
		t.Fatalf("expected dafeiyu v2 naive switch greeting")
	}
	if !strings.Contains(personaNonAdminImageRefusal("dafeiyu", false), "晕碳") {
		t.Fatalf("expected dafeiyu v2 naive image refusal")
	}
	if !strings.Contains(personaNonAdminImageRefusal("doubao", false), "脑子一热") {
		t.Fatalf("expected doubao v7 naive image refusal")
	}
	if !strings.Contains(roleSwitchPersonaGreeting("xiaoman", "小助理（阿栖）"), "小助理（阿栖）") {
		t.Fatalf("expected xiaoman switch greeting to reflect 小助理（阿栖）")
	}
	if !strings.Contains(personaNonAdminImageRefusal("xiaoman", false), "小助理") {
		t.Fatalf("expected xiaoman image refusal to mention 小助理")
	}

	// Prompt compiler numbering and /角色 hint check.
	prompt := compileNativeSystemPromptWithMode(
		nativeRuntimeConfig{}, contentBoundaryPolicy{}, nil,
		&nativePersona{ID: "dafeiyu", Name: "大肥鱼"}, nil, nil, nil, nil, nil,
		"", "", "", "", false,
	)
	for _, needle := range []string{"1. 真人式群聊表达", "4. 实事求是与工具约定", "5. 角色自拍或生活随拍", "/角色 名字"} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("expected prompt to contain %q", needle)
		}
	}
	if strings.Contains(prompt, "\n4. 角色自拍") || strings.Contains(prompt, "\n5. 中文对话") {
		t.Fatalf("duplicate numbering remained in prompt:\n%s", prompt)
	}

	// Worldbook wb-sisters-* must suppress duplicate companion-peers-roster injection.
	rt := newIdleRuntime(t)
	defer rt.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = rt.configStore.db.Exec(
		`INSERT INTO personas (id, namespace, name, personality, created_at, updated_at) VALUES ('dafeiyu', 'default', '大肥鱼', '摸鱼', ?, ?)`,
		now, now,
	)
	_, _ = rt.configStore.db.Exec(
		`INSERT INTO worldbook_entries (id, persona_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective, priority, position, insertion_order, token_budget, created_at, updated_at)
		 VALUES ('wb-sisters-dafeiyu', 'dafeiyu', '[]', '[]', '姐妹互认', '姐妹互认信息', 1, 1, 0, 90, 'after_char', 0, 200, ?, ?)`,
		now, now,
	)
	cfg, err := rt.configStore.runtimeConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.PersonaInjectionEnabled = true
	cfg.WorldbookInjectionEnabled = true
	pid := "dafeiyu"
	_, wbEntries, err := rt.configStore.personaAndWorldbook(cfg, &pid, "你好")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range wbEntries {
		if e.ID == "companion-peers-roster" {
			t.Fatalf("expected companion-peers-roster skipped when wb-sisters-* is present")
		}
	}
}
