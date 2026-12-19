package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSharedWorldbooksSeedCRUDAndPersonaLinks(t *testing.T) {
	rt := newIdleRuntime(t)
	rt.adminToken = testAdminToken

	// 1. 验证默认初始化 AI 女团共享世界书
	listResp := nativeConfigRequest(t, rt, http.MethodGet, "/api/v1/worldbooks", nil, "admin")
	if listResp.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/worldbooks status = %d, body = %s", listResp.Code, listResp.Body.String())
	}
	var listEnvelope struct {
		Data struct {
			Items []sharedWorldbookRecord `json:"items"`
			Total int                     `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listResp.Body.Bytes(), &listEnvelope); err != nil {
		t.Fatalf("unmarshal worldbooks list: %v", err)
	}
	var girlGroupBook *sharedWorldbookRecord
	for i := range listEnvelope.Data.Items {
		if listEnvelope.Data.Items[i].ID == "wb-book-ai-girlgroup" {
			girlGroupBook = &listEnvelope.Data.Items[i]
			break
		}
	}
	if girlGroupBook == nil {
		t.Fatalf("expected seeded shared worldbook wb-book-ai-girlgroup, got %+v", listEnvelope.Data.Items)
	}
	if girlGroupBook.EntryCount < 1 || len(girlGroupBook.PersonaIDs) == 0 {
		t.Fatalf("expected seeded girlgroup worldbook to have entries and linked personas, got %+v", *girlGroupBook)
	}

	// 2. 创建共享世界书与共享词条
	createResp := nativeConfigRequest(t, rt, http.MethodPost, "/api/v1/worldbooks", map[string]any{
		"name":        "赛博咖啡屋共享世界书",
		"description": "共同打工咖啡屋的共享设定",
		"enabled":     true,
		"priority":    75,
		"personaIds":  []string{"xiaoman"},
	}, "admin")
	if createResp.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/worldbooks status = %d, body = %s", createResp.Code, createResp.Body.String())
	}
	var bookEnvelope struct {
		Data sharedWorldbookRecord `json:"data"`
	}
	if err := json.Unmarshal(createResp.Body.Bytes(), &bookEnvelope); err != nil {
		t.Fatalf("unmarshal created worldbook: %v", err)
	}
	bookID := bookEnvelope.Data.ID
	if bookID == "" || bookEnvelope.Data.Name != "赛博咖啡屋共享世界书" {
		t.Fatalf("unexpected created worldbook: %+v", bookEnvelope.Data)
	}

	// 添加词条
	entryResp := nativeConfigRequest(t, rt, http.MethodPost, "/api/v1/worldbooks/"+bookID+"/entries", map[string]any{
		"comment":  "店长规矩",
		"content":  "所有店员值班时严禁偷喝限量冰美式。",
		"constant": true,
		"enabled":  true,
		"priority": 88,
		"position": "after_char",
	}, "admin")
	if entryResp.Code != http.StatusCreated {
		t.Fatalf("POST entry status = %d, body = %s", entryResp.Code, entryResp.Body.String())
	}
	var entryEnvelope struct {
		Data nativeWorldbookEntry `json:"data"`
	}
	if err := json.Unmarshal(entryResp.Body.Bytes(), &entryEnvelope); err != nil {
		t.Fatalf("unmarshal created entry: %v", err)
	}

	// 更新共享世界书
	updateResp := nativeConfigRequest(t, rt, http.MethodPut, "/api/v1/worldbooks/"+bookID, map[string]any{
		"description": "更新后的咖啡屋设定",
		"priority":    82,
	}, "admin")
	if updateResp.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/worldbooks/%s status = %d, body = %s", bookID, updateResp.Code, updateResp.Body.String())
	}

	// 通过角色维度接口修改勾选绑定
	linkResp := nativeConfigRequest(t, rt, http.MethodPut, "/api/v1/personas/xiaoman/worldbooks", map[string]any{
		"worldbookIds": []string{"wb-book-ai-girlgroup", bookID},
	}, "admin")
	if linkResp.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/personas/xiaoman/worldbooks status = %d, body = %s", linkResp.Code, linkResp.Body.String())
	}
	getLinkResp := nativeConfigRequest(t, rt, http.MethodGet, "/api/v1/personas/xiaoman/worldbooks", nil, "admin")
	if getLinkResp.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/personas/xiaoman/worldbooks status = %d", getLinkResp.Code)
	}
	if !strings.Contains(getLinkResp.Body.String(), bookID) {
		t.Fatalf("expected persona links to include %s, got %s", bookID, getLinkResp.Body.String())
	}

	// 删除词条与删除共享世界书
	delEntryResp := nativeConfigRequest(t, rt, http.MethodDelete, "/api/v1/worldbooks/"+bookID+"/entries/"+entryEnvelope.Data.ID, nil, "admin")
	if delEntryResp.Code != http.StatusOK {
		t.Fatalf("DELETE entry status = %d, body = %s", delEntryResp.Code, delEntryResp.Body.String())
	}
	delBookResp := nativeConfigRequest(t, rt, http.MethodDelete, "/api/v1/worldbooks/"+bookID, nil, "admin")
	if delBookResp.Code != http.StatusOK {
		t.Fatalf("DELETE worldbook status = %d, body = %s", delBookResp.Code, delBookResp.Body.String())
	}
}

func TestSharedWorldbooksIsolateUnlinkedPersonasAndShareLinkedPeers(t *testing.T) {
	rt := newIdleRuntime(t)
	now := time.Now().UTC().Format(time.RFC3339Nano)

	for _, p := range []struct {
		id, name, personality string
	}{
		{"solo-guest", "独立旅人甲", "自由摄影师，独行侠性格"},
		{"solo-other", "独立旅人乙", "深夜民谣吉他手"},
	} {
		if _, err := rt.configStore.db.Exec(`
			INSERT INTO personas (
				id, namespace, name, description, personality, scenario,
				first_message, system_prompt, post_history_instructions, message_example,
				alternate_greetings_json, tags_json, creator, character_version,
				source_format, source_version, created_at, updated_at
			) VALUES (?, 'default', ?, ?, ?, '', '', '', '', '', '[]', '[]', 'test', '1', 'native', '1', ?, ?)
		`, p.id, p.name, p.personality, p.personality, now, now); err != nil {
			t.Fatalf("insert persona %s: %v", p.id, err)
		}
	}

	// 写入一条该角色专属词条 + 一条遗留风格 wb-sisters-* 词条，检验未勾选共享世界书时遗留副本被屏蔽
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO worldbook_entries (
			id, persona_id, keys_json, secondary_keys_json, comment, content,
			enabled, constant, selective, selective_logic, priority, position,
			insertion_order, scan_depth, token_budget, created_at, updated_at
		) VALUES
			('wb-solo-own', 'solo-guest', '[]', '[]', '独立背景', '孤狼角色自己的背景设定。', 1, 1, 0, 'and_any', 60, 'after_char', 0, 0, 200, ?, ?),
			('wb-sisters-solo-guest', 'solo-guest', '[]', '[]', '遗留女团互认', '旧姐妹团遗留副本不应再泄露给独立角色。', 1, 1, 0, 'and_any', 90, 'after_char', 1, 0, 200, ?, ?)
	`, now, now, now, now); err != nil {
		t.Fatalf("insert persona worldbook entries: %v", err)
	}

	cfg, err := rt.configStore.runtimeConfig()
	if err != nil {
		t.Fatalf("getRuntimeConfig: %v", err)
	}
	soloID := "solo-guest"

	// 未勾选任何共享世界书时：完全独立，不注入女团共享世界书或遗留 wb-sisters-* 词条，也不加载女团同伴
	_, entries, err := rt.configStore.personaAndWorldbookWithHistory(cfg, &soloID, "聊聊姐妹团", nil)
	if err != nil {
		t.Fatalf("personaAndWorldbookWithHistory unlinked: %v", err)
	}
	hasOwn := false
	for _, e := range entries {
		if e.ID == "wb-solo-own" {
			hasOwn = true
		}
		if e.ID == "wb-sisters-solo-guest" || e.ID == "wbe-ai-girlgroup-sisters" {
			t.Fatalf("unlinked solo persona must not receive shared/legacy sisters entry %s", e.ID)
		}
	}
	if !hasOwn {
		t.Fatalf("expected unlinked solo persona to keep its own entry wb-solo-own")
	}
	if peers, inGroup := rt.configStore.listSharedWorldbookPeerIDs("default", "solo-guest"); inGroup || len(peers) != 0 {
		t.Fatalf("expected solo-guest not in any shared group, got inGroup=%v peers=%v", inGroup, peers)
	}
	if peerPrompt := rt.configStore.companionPeersPromptSection("default", "solo-guest"); peerPrompt != "" {
		t.Fatalf("expected empty companionPeersPromptSection for solo-guest, got %q", peerPrompt)
	}

	// 新建独立圈子共享世界书，仅勾选 solo-guest 与 solo-other
	name := "夜店驻唱圈子"
	customBook, err := rt.configStore.createSharedWorldbook("default", sharedWorldbookPayload{
		Name:       &name,
		PersonaIDs: &[]string{"solo-guest", "solo-other"},
	})
	if err != nil {
		t.Fatalf("createSharedWorldbook: %v", err)
	}
	comment := "驻唱共享世界观"
	content := "夜店驻唱共享世界观：两人每周末在同一间 Livehouse 轮流登台。"
	enabled := true
	constant := true
	if _, err := rt.configStore.createSharedWorldbookEntry("default", customBook.ID, coreWorldbookPayload{
		Comment:  &comment,
		Content:  &content,
		Enabled:  &enabled,
		Constant: &constant,
	}, map[string]json.RawMessage{
		"comment":  json.RawMessage(`"驻唱共享世界观"`),
		"content":  json.RawMessage(`"x"`),
		"enabled":  json.RawMessage(`true`),
		"constant": json.RawMessage(`true`),
	}); err != nil {
		t.Fatalf("createSharedWorldbookEntry: %v", err)
	}

	_, linkedEntries, err := rt.configStore.personaAndWorldbookWithHistory(cfg, &soloID, "今晚演出", nil)
	if err != nil {
		t.Fatalf("personaAndWorldbookWithHistory linked: %v", err)
	}
	foundShared := false
	for _, e := range linkedEntries {
		if strings.Contains(e.Content, "夜店驻唱共享世界观") {
			foundShared = true
		}
		if e.ID == "wbe-ai-girlgroup-sisters" {
			t.Fatalf("solo-guest linked only to customBook should not receive ai-girlgroup entry")
		}
	}
	if !foundShared {
		t.Fatalf("expected linked solo-guest to receive shared worldbook entry, got %+v", linkedEntries)
	}
	peers, inGroup := rt.configStore.listSharedWorldbookPeerIDs("default", "solo-guest")
	if !inGroup || len(peers) != 1 || peers[0] != "solo-other" {
		t.Fatalf("expected only solo-other as shared peer, got inGroup=%v peers=%v", inGroup, peers)
	}
	peerPrompt := rt.configStore.companionPeersPromptSection("default", "solo-guest")
	if !strings.Contains(peerPrompt, "独立旅人乙") || strings.Contains(peerPrompt, "小助理") || strings.Contains(peerPrompt, "豆包") {
		t.Fatalf("expected peer prompt restricted to custom worldbook peers only, got %q", peerPrompt)
	}

	// 取消勾选后恢复完全独立
	if _, err := rt.configStore.setPersonaWorldbookLinks("default", "solo-guest", []string{}); err != nil {
		t.Fatalf("unlink solo-guest: %v", err)
	}
	if peerPromptAfter := rt.configStore.companionPeersPromptSection("default", "solo-guest"); peerPromptAfter != "" {
		t.Fatalf("expected empty peer prompt after unlinking, got %q", peerPromptAfter)
	}
}
