package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"erdai-agent-core/internal/voice"
)

func TestCompanionPersonaArchetypesCatalogAndAuth(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	// Unauthenticated GET & POST must be rejected with 401.
	unauthGet := httptest.NewRequest(http.MethodGet, "/api/v1/companion/persona-archetypes", nil)
	unauthRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(unauthRec, unauthGet, "/api/v1/companion/persona-archetypes") || unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth GET, got %d %s", unauthRec.Code, unauthRec.Body.String())
	}

	unauthPost := httptest.NewRequest(http.MethodPost, "/api/v1/companion/persona-archetypes/install", strings.NewReader(`{"archetypeId":"su-wan"}`))
	unauthPostRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(unauthPostRec, unauthPost, "/api/v1/companion/persona-archetypes/install") || unauthPostRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth POST, got %d %s", unauthPostRec.Code, unauthPostRec.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/companion/persona-archetypes", nil)
	req.Header.Set(adminTokenHeader, managementAdminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, "/api/v1/companion/persona-archetypes") || rec.Code != http.StatusOK {
		t.Fatalf("GET persona-archetypes failed: %d %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Data struct {
			Items []personaArchetypeView `json:"items"`
			Total int                    `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode archetypes: %v", err)
	}
	if resp.Data.Total != 20 || len(resp.Data.Items) != 20 {
		t.Fatalf("expected 20 archetypes, got total=%d len=%d", resp.Data.Total, len(resp.Data.Items))
	}
	wantIDs := map[string]bool{
		"su-wan": true, "xia-xingye": true, "lin-zhixia": true, "shen-qinghan": true, "chen-jianan": true,
		"bai-luowei": true, "taotaonai": true, "zero-cyber": true, "gu-yan": true, "lu-yao": true,
		"aqi": true, "kmei": true, "doubao": true, "qwen": true, "glm": true, "grok": true,
		"cmei": true, "gmei": true, "hajimi": true, "dafeiyu": true,
	}
	ensembleIDs := map[string]bool{
		"doubao": true, "qwen": true, "glm": true, "grok": true,
		"cmei": true, "gmei": true, "hajimi": true, "kmei": true, "dafeiyu": true,
	}
	wantMetaAll20 := map[string]struct {
		avatarURL   string
		emblem      string
		specialty   string
		accentColor string
	}{
		"aqi":          {"/avatars/ensemble/aqi.webp", "暖灯双圆窗 oo", "Nisoo 招牌看板", "#c86443"},
		"doubao":       {"/avatars/ensemble/doubao.webp", "红围巾 · 萌芽种子", "多模态快手画师", "#dc2626"},
		"glm":          {"/avatars/ensemble/glm.webp", "电光蓝 Z-棱镜立方", "Agent 实验极客", "#2563eb"},
		"qwen":         {"/avatars/ensemble/qwen.webp", "紫蓝六瓣星结玉佩", "开源豪横大小姐", "#6d28d9"},
		"grok":         {"/avatars/ensemble/grok.webp", "斜切日食环 Ø · X扣", "实时毒舌黑客", "#d97706"},
		"cmei":         {"/avatars/ensemble/cmei.webp", "暖陶金 12 芒星", "代码审稿洁癖", "#c2410c"},
		"gmei":         {"/avatars/ensemble/gmei.webp", "白玉龙角 · 翡翠旋结", "架构兜底大姐头", "#0f766e"},
		"hajimi":       {"/avatars/ensemble/hajimi.webp", "异色瞳猫耳 · 四角星 ✦", "超长记忆猫娘", "#7c3aed"},
		"kmei":         {"/avatars/ensemble/kmei.webp", "银色弯月星轨", "长文速读学霸", "#0284c7"},
		"dafeiyu":      {"/avatars/ensemble/dafeiyu.webp", "蓝白女仆 · 喷水小蓝鲸", "深度思考鲸鱼", "#1d4ed8"},
		"su-wan":       {"/avatars/archetypes/su-wan.webp", "暖黄灯笼 · 梅花木簪", "深夜微醺树洞", "#9f1239"},
		"xia-xingye":   {"/avatars/archetypes/xia-xingye.webp", "白粉耳机 · 准星徽", "毒舌开黑学妹", "#e11d48"},
		"lin-zhixia":   {"/avatars/archetypes/lin-zhixia.webp", "琥珀梨涡 · 茉莉花签", "春风情绪疗愈", "#d97706"},
		"shen-qinghan": {"/avatars/archetypes/shen-qinghan.webp", "霜雪玉冠 · 青云剑穗", "清冷护短师尊", "#0e7490"},
		"chen-jianan":  {"/avatars/archetypes/chen-jianan.webp", "卡其风衣 · 银盾警徽", "港风重案督察", "#b45309"},
		"bai-luowei":   {"/avatars/archetypes/bai-luowei.webp", "香槟丝缎 · 黑玫瑰珍珠", "腹黑财阀青梅", "#86198f"},
		"taotaonai":    {"/avatars/archetypes/taotaonai.webp", "樱粉双马尾 · 草莓星夹", "元气电波主播", "#db2777"},
		"zero-cyber":   {"/avatars/archetypes/zero-cyber.webp", "暗金义眼 · 赛博蛇杖", "夜之城义体医", "#0891b2"},
		"gu-yan":       {"/avatars/archetypes/gu-yan.webp", "细金丝镜 · 律政天平", "红圈拆坑大律", "#334155"},
		"lu-yao":       {"/avatars/archetypes/lu-yao.webp", "灰褐狼尾 · 贝斯拨片", "独立乐队贝斯", "#4f46e5"},
	}
	hexColorRe := regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	forbiddenPrivate := map[string]bool{"xiaoman": true, "luna-lab": true, "xia-tingwan": true}
	forbiddenTrademarks := []string{"OpenAI", "Anthropic", "Claude", "Google", "Gemini", "ByteDance", "Alibaba", "Moonshot", "DeepSeek", "Kimi", "Zhipu", "xAI"}
	for _, item := range resp.Data.Items {
		if forbiddenPrivate[strings.ToLower(item.ID)] {
			t.Fatalf("private persona %q leaked into public archetypes", item.ID)
		}
		if !wantIDs[item.ID] {
			t.Fatalf("unexpected archetype id %q", item.ID)
		}
		delete(wantIDs, item.ID)
		if item.Name == "" || item.Tagline == "" || item.Category == "" || item.FirstMessage == "" || item.VisualDescription == "" || item.VoiceHint == "" {
			t.Fatalf("archetype %s has empty metadata: %+v", item.ID, item)
		}
		wantMeta, hasMeta := wantMetaAll20[item.ID]
		if !hasMeta {
			t.Fatalf("missing visual meta expectation for %s", item.ID)
		}
		if item.AvatarURL != wantMeta.avatarURL || item.Emblem != wantMeta.emblem || item.Specialty != wantMeta.specialty || item.AccentColor != wantMeta.accentColor {
			t.Fatalf("archetype %s visual meta mismatch: got (%q, %q, %q, %q), want %+v", item.ID, item.AvatarURL, item.Emblem, item.Specialty, item.AccentColor, wantMeta)
		}
		if item.AvatarVariants["2d"] != wantMeta.avatarURL {
			t.Fatalf("archetype %s avatarVariants[2d]=%q, want %q", item.ID, item.AvatarVariants["2d"], wantMeta.avatarURL)
		}
		if item.ID == "aqi" || ensembleIDs[item.ID] {
			want3D := "/avatars/ensemble-3d/" + item.ID + ".webp"
			wantReal := "/avatars/ensemble-real/" + item.ID + ".webp"
			if item.AvatarVariants["3d"] != want3D || item.AvatarVariants["realistic"] != wantReal {
				t.Fatalf("core archetype %s avatarVariants mismatch: got %+v, want 3d=%q realistic=%q", item.ID, item.AvatarVariants, want3D, wantReal)
			}
		} else if len(item.AvatarVariants) != 1 {
			t.Fatalf("classic archetype %s expected only 2d variant, got %+v", item.ID, item.AvatarVariants)
		}
		if !hexColorRe.MatchString(item.AccentColor) {
			t.Fatalf("archetype %s invalid accentColor %q", item.ID, item.AccentColor)
		}
		spec, ok := curatedPersonaArchetypeByID(item.ID)
		if !ok || len(spec.Samples) < 8 || len(spec.Worldbooks) < 2 {
			t.Fatalf("archetype %s expected >= 8 samples & >= 2 worldbooks, got ok=%v samples=%d wb=%d", item.ID, ok, len(spec.Samples), len(spec.Worldbooks))
		}
		vp := voice.DefaultPersonaVoiceProfile(item.ID)
		if vp.PersonaID != item.ID || !voice.IsValidEdgeVoice(vp.EdgeVoice) || !voice.IsValidGeminiVoice(vp.GeminiVoice) || !voice.IsValidFishVoice(vp.FishVoice) || !voice.IsValidGrokVoice(vp.GrokVoice) {
			t.Fatalf("archetype %s lacks dedicated valid built-in voice profile: %+v", item.ID, vp)
		}
		combinedAll := item.Name + " " + item.Tagline + " " + item.Description + " " + strings.Join(item.Tags, " ")
		for _, tm := range forbiddenTrademarks {
			if strings.Contains(combinedAll, tm) {
				t.Fatalf("public archetype %s contains third-party trademark %q", item.ID, tm)
			}
		}
		if item.ID == "aqi" {
			if item.Category == "模型天团" {
				t.Fatalf("aqi must remain Nisoo mascot (御姐清冷), not 模型天团")
			}
			for _, tag := range item.Tags {
				if tag == "模型天团" {
					t.Fatalf("aqi must NOT carry 模型天团 tag: %+v", item.Tags)
				}
			}
		}
		if ensembleIDs[item.ID] {
			hasEnsembleTag := false
			for _, tag := range item.Tags {
				if tag == "模型天团" {
					hasEnsembleTag = true
				}
				if item.ID == "doubao" && tag == "高冷管家" {
					t.Fatalf("doubao must not carry stale 高冷管家 tag: %+v", item.Tags)
				}
			}
			if !hasEnsembleTag {
				t.Fatalf("ensemble archetype %s missing 模型天团 tag: %+v", item.ID, item.Tags)
			}
			combined := item.Name + " " + item.Tagline + " " + item.Description + " " + strings.Join(item.Tags, " ")
			for _, tm := range forbiddenTrademarks {
				if strings.Contains(combined, tm) {
					t.Fatalf("public ensemble archetype %s contains third-party trademark %q", item.ID, tm)
				}
			}
		}
		if item.ID == "doubao" && item.Name != "SEED豆包" {
			t.Fatalf("expected doubao name SEED豆包, got %q", item.Name)
		}
		if item.ID == "aqi" || item.ID == "doubao" {
			if !item.Installed {
				t.Fatalf("expected default companion archetype %s initially installed", item.ID)
			}
		} else if item.Installed {
			t.Fatalf("expected archetype %s initially uninstalled", item.ID)
		}
	}
	if len(wantIDs) != 0 {
		t.Fatalf("missing archetypes: %+v", wantIDs)
	}
}

func TestCompanionPersonaArchetypesInstallIdempotentAndReady(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	// Seed voice_policy with explicit non-wildcard ttsPersonaIds to verify auto-append on both policies.
	setTestIntegration(t, rt.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "edge", "ttsPersonaIds": []string{"doubao"},
	})

	install := func(payload string) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/companion/persona-archetypes/install", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(adminTokenHeader, managementAdminToken)
		rec := httptest.NewRecorder()
		if !rt.handleNativeManagement(rec, req, "/api/v1/companion/persona-archetypes/install") {
			t.Fatalf("route not handled")
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	code, body := install(`{"archetypeId":"su-wan"}`)
	if code != http.StatusOK {
		t.Fatalf("install su-wan status=%d body=%+v", code, body)
	}
	data, _ := body["data"].(map[string]any)
	if data["ok"] != true || data["personaId"] != "su-wan" || data["alreadyInstalled"] != false {
		t.Fatalf("unexpected install data: %+v", data)
	}

	// Verify 5 persisted guarantees.
	persona, found, err := rt.configStore.persona("default", "su-wan")
	if err != nil || !found || persona.Name != "苏晚" || !strings.Contains(persona.SystemPrompt, "大语言模型") {
		t.Fatalf("persona missing or lacks immersion guard: found=%v err=%v sys=%q", found, err, persona.SystemPrompt)
	}
	var sampleCount, wbCount int
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM persona_samples WHERE persona_id = 'su-wan'`).Scan(&sampleCount)
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM worldbook_entries WHERE persona_id = 'su-wan'`).Scan(&wbCount)
	if sampleCount != 8 || wbCount != 2 {
		t.Fatalf("expected 8 samples & 2 worldbooks, got %d / %d", sampleCount, wbCount)
	}
	prof, err := rt.configStore.personaRuntimeProfile("su-wan")
	if err != nil || prof.MaxReplyChars == nil || *prof.MaxReplyChars <= 0 || strings.TrimSpace(prof.ExpressionPrompt) == "" || strings.TrimSpace(prof.VisualPromptOverride) == "" {
		t.Fatalf("runtime profile incomplete: err=%v prof=%+v", err, prof)
	}
	voiceRec, vFound, vErr := rt.configStore.getPersonaVoiceSetting("su-wan")
	if vErr != nil || !vFound || voiceRec.Engine != "fish" || voiceRec.VoiceID != "7f92f8afb8ec43bf81429cc1c9199cb1" || strings.TrimSpace(voiceRec.StylePrompt) == "" {
		t.Fatalf("voice setting unexpected: found=%v err=%v rec=%+v", vFound, vErr, voiceRec)
	}

	for _, policyID := range []string{"grok_policy", "voice_policy"} {
		var raw string
		if err := rt.configStore.db.QueryRow(`SELECT config_json FROM integration_settings WHERE id = ?`, policyID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(raw, `"su-wan"`) {
			t.Fatalf("expected %s ttsPersonaIds to include su-wan, got %s", policyID, raw)
		}
	}

	// Idempotent second install does not duplicate samples or fail.
	code2, body2 := install(`{"archetypeId":"su-wan"}`)
	if code2 != http.StatusOK {
		t.Fatalf("second install failed: %d %+v", code2, body2)
	}
	data2, _ := body2["data"].(map[string]any)
	if data2["alreadyInstalled"] != true {
		t.Fatalf("expected alreadyInstalled=true on repeat install, got %+v", data2)
	}
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM persona_samples WHERE persona_id = 'su-wan'`).Scan(&sampleCount)
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM worldbook_entries WHERE persona_id = 'su-wan'`).Scan(&wbCount)
	if sampleCount != 8 || wbCount != 2 {
		t.Fatalf("repeat install duplicated rows: samples=%d wb=%d", sampleCount, wbCount)
	}

	// Catalog reflects installed=true for su-wan.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/companion/persona-archetypes", nil)
	getReq.Header.Set(adminTokenHeader, managementAdminToken)
	getRec := httptest.NewRecorder()
	_ = rt.handleNativeManagement(getRec, getReq, "/api/v1/companion/persona-archetypes")
	var cat struct {
		Data struct {
			Items []personaArchetypeView `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(getRec.Body.Bytes(), &cat)
	for _, item := range cat.Data.Items {
		if item.ID == "su-wan" && !item.Installed {
			t.Fatal("expected su-wan installed=true after installation")
		}
		if item.ID == "gu-yan" && item.Installed {
			t.Fatal("expected gu-yan installed=false")
		}
	}
}

func TestCompanionPersonaArchetypesCustomCreateAndCCv3Import(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	// 1. Mode B: Custom quick-create persona.
	payload := map[string]any{
		"custom": map[string]string{
			"name":              "沈月见",
			"tagline":           "清冷温柔的古风茶馆掌柜",
			"personality":       "清冷克制、细心护短",
			"speakingStyle":     "言简意赅，带古韵烟火气",
			"visualDescription": "24岁古风美人，素雅月白长裙，手捧青瓷茶盏",
		},
	}
	raw, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/companion/persona-archetypes/install", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(adminTokenHeader, managementAdminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, "/api/v1/companion/persona-archetypes/install") || rec.Code != http.StatusOK {
		t.Fatalf("custom create failed: %d %s", rec.Code, rec.Body.String())
	}
	var customResp struct {
		Data struct {
			OK        bool          `json:"ok"`
			PersonaID string        `json:"personaId"`
			Persona   nativePersona `json:"persona"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &customResp); err != nil {
		t.Fatalf("decode custom response: %v", err)
	}
	if !customResp.Data.OK || !strings.HasPrefix(customResp.Data.PersonaID, "custom-") || customResp.Data.Persona.Name != "沈月见" {
		t.Fatalf("unexpected custom persona result: %+v", customResp.Data)
	}
	var sampleCount, wbCount int
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM persona_samples WHERE persona_id = ?`, customResp.Data.PersonaID).Scan(&sampleCount)
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM worldbook_entries WHERE persona_id = ?`, customResp.Data.PersonaID).Scan(&wbCount)
	if sampleCount < 6 || wbCount != 2 {
		t.Fatalf("custom persona samples/worldbooks = %d/%d", sampleCount, wbCount)
	}
	voiceRec, vFound, _ := rt.configStore.getPersonaVoiceSetting(customResp.Data.PersonaID)
	if !vFound || voiceRec.Engine != "fish" || voiceRec.VoiceID != "7708bff4633b4f55a636fa8075160eca" {
		t.Fatalf("expected custom ancient-style persona fish voice 7708bff4633b4f55a636fa8075160eca, got found=%v rec=%+v", vFound, voiceRec)
	}

	// 2. SillyTavern JSON import also initializes runtime profile, voice, and ttsPersonaIds.
	stCard := map[string]any{
		"spec":         "chara_card_v2",
		"spec_version": "2.0",
		"data": map[string]any{
			"name":          "星野凛",
			"description":   "元气电竞少女，爱喝冰可乐",
			"personality":   "活力傲娇、直爽",
			"first_message": "上号了吗？",
		},
	}
	stBytes, _ := json.Marshal(stCard)
	impReq := httptest.NewRequest(http.MethodPost, "/api/v1/personas/import-card?namespace=default", bytes.NewReader(stBytes))
	impReq.Header.Set("Content-Type", "application/json")
	impReq.Header.Set(adminTokenHeader, managementAdminToken)
	impRec := httptest.NewRecorder()
	if !rt.handleCoreConfig(impRec, impReq, "/api/v1/personas/import-card") || impRec.Code != http.StatusCreated {
		t.Fatalf("import-card failed: %d %s", impRec.Code, impRec.Body.String())
	}
	var impResp struct {
		Data struct {
			Persona nativePersona `json:"persona"`
		} `json:"data"`
	}
	if err := json.Unmarshal(impRec.Body.Bytes(), &impResp); err != nil {
		t.Fatal(err)
	}
	importedID := impResp.Data.Persona.ID
	if prof, err := rt.configStore.personaRuntimeProfile(importedID); err != nil || prof.MaxReplyChars == nil {
		t.Fatalf("imported persona missing runtime profile: err=%v prof=%+v", err, prof)
	}
	stVoice, stVoiceFound, _ := rt.configStore.getPersonaVoiceSetting(importedID)
	if !stVoiceFound || stVoice.Engine != "fish" || stVoice.VoiceID != "0eb38bc974e1459facca38b359e13511" {
		t.Fatalf("expected imported esports persona fish voice 0eb38bc974e1459facca38b359e13511, got found=%v rec=%+v", stVoiceFound, stVoice)
	}
	var grokRaw string
	_ = rt.configStore.db.QueryRow(`SELECT config_json FROM integration_settings WHERE id = 'grok_policy'`).Scan(&grokRaw)
	if !strings.Contains(grokRaw, importedID) {
		t.Fatalf("expected grok_policy ttsPersonaIds to include %s, got %s", importedID, grokRaw)
	}
}

func TestCompanionPersonaArchetypesInstallXiaTingwanAndKmei(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	// Delete pre-seeded legacy doubao row so we also verify fresh SEED豆包 archetype installation.
	_, _ = rt.configStore.db.Exec(`DELETE FROM personas WHERE id = 'doubao' AND namespace = 'default'`)
	_, _ = rt.configStore.db.Exec(`DELETE FROM companion_persona_voices WHERE persona_id = 'doubao'`)

	cases := []struct {
		id          string
		wantName    string
		wantVoiceID string
	}{
		{id: "aqi", wantName: "阿栖", wantVoiceID: "faccba1a8ac54016bcfc02761285e67f"},
		{id: "kmei", wantName: "K妹", wantVoiceID: "0eb38bc974e1459facca38b359e13511"},
		{id: "doubao", wantName: "SEED豆包", wantVoiceID: "33f931ec7a8749c88cda37f1100a4809"},
		{id: "qwen", wantName: "千问大小姐", wantVoiceID: "6ce7ea8ada884bf3889fa7c7fb206691"},
		{id: "glm", wantName: "G小谱", wantVoiceID: "9f04aa1c1c324905bd31fb93711df970"},
		{id: "grok", wantName: "X妹", wantVoiceID: "4adf7a16833c4fdbbf480dd3e5c96b3d"},
		{id: "cmei", wantName: "C妹", wantVoiceID: "a1600a7b5e544805bfc5a71b5be8fc9e"},
		{id: "gmei", wantName: "G妹", wantVoiceID: "7f92f8afb8ec43bf81429cc1c9199cb1"},
		{id: "hajimi", wantName: "哈吉米", wantVoiceID: "f82e3885ac22468eb6c773b96f2c5752"},
		{id: "dafeiyu", wantName: "大肥鱼", wantVoiceID: "5c353fdb312f4888836a9a5680099ef0"},
	}

	for _, tc := range cases {
		payload := `{"archetypeId":"` + tc.id + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/companion/persona-archetypes/install", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(adminTokenHeader, managementAdminToken)
		rec := httptest.NewRecorder()
		if !rt.handleNativeManagement(rec, req, "/api/v1/companion/persona-archetypes/install") || rec.Code != http.StatusOK {
			t.Fatalf("install %s failed: %d %s", tc.id, rec.Code, rec.Body.String())
		}

		persona, found, err := rt.configStore.persona("default", tc.id)
		if err != nil || !found || persona.Name != tc.wantName || !strings.Contains(persona.SystemPrompt, "大语言模型") {
			t.Fatalf("%s persona incomplete: found=%v err=%v name=%q", tc.id, found, err, persona.Name)
		}
		var sampleCount, wbCount int
		_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM persona_samples WHERE persona_id = ?`, tc.id).Scan(&sampleCount)
		_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM worldbook_entries WHERE persona_id = ?`, tc.id).Scan(&wbCount)
		if sampleCount < 6 || wbCount < 2 {
			t.Fatalf("%s expected at least 6 samples & 2 worldbooks, got %d / %d", tc.id, sampleCount, wbCount)
		}
		prof, err := rt.configStore.personaRuntimeProfile(tc.id)
		if err != nil || prof.MaxReplyChars == nil || *prof.MaxReplyChars <= 0 || strings.TrimSpace(prof.ExpressionPrompt) == "" || strings.TrimSpace(prof.VisualPromptOverride) == "" {
			t.Fatalf("%s runtime profile incomplete: err=%v prof=%+v", tc.id, err, prof)
		}
		voiceRec, vFound, vErr := rt.configStore.getPersonaVoiceSetting(tc.id)
		if vErr != nil || !vFound || voiceRec.Engine != "fish" || voiceRec.VoiceID != tc.wantVoiceID || strings.TrimSpace(voiceRec.StylePrompt) == "" {
			t.Fatalf("%s voice setting unexpected: found=%v err=%v rec=%+v", tc.id, vFound, vErr, voiceRec)
		}
	}
}
