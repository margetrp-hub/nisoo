package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func onboardingCall(t *testing.T, rt *AgentRuntime, method, path string, payload any, admin bool) (int, map[string]any, string) {
	t.Helper()
	var body strings.Reader
	if payload != nil {
		raw, _ := json.Marshal(payload)
		body = *strings.NewReader(string(raw))
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, &body)
	if admin {
		req.Header.Set(adminTokenHeader, rt.adminToken)
	}
	if !rt.handleNativeManagement(rec, req, path) {
		t.Fatalf("%s %s not handled by management router", method, path)
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	return rec.Code, env.Data, rec.Body.String()
}

func onboardingTestRuntime(t *testing.T) *AgentRuntime {
	t.Helper()
	for _, key := range []string{
		"ERDAI_MODEL_API_KEY", "ERDAI_GROK_API_KEY", "ERDAI_IMAGE_API_KEY",
		"ERDAI_OPENAI_API_KEY", "ERDAI_DEEPSEEK_API_KEY", "ERDAI_GEMINI_API_KEY",
		"NISOO_PARTNERS_JSON", "NISOO_PARTNERS_FILE", "NISOO_BOT2API_BASE_URL",
		"ERDAI_LOCAL_SEMANTIC_KEY", "ERDAI_PATCH_SIDECAR_URL",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("NISOO_MANAGED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "managed-credentials.env"))
	store, err := openCoreConfigStore(filepath.Join(t.TempDir(), "core.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &AgentRuntime{configStore: store, adminToken: "test-admin-token-0123456789abcdef0123"}
}

const chatGPTExportSample = `[
  {"title":"自我介绍","mapping":{
    "n1":{"message":{"author":{"role":"user"},"create_time":100,"content":{"content_type":"text","parts":["我是做自媒体的，我住在上海。记住我的猫叫年糕。"]}}},
    "n2":{"message":{"author":{"role":"assistant"},"create_time":101,"content":{"content_type":"text","parts":["好的，我喜欢吃辣，我是AI助手。"]}}},
    "n3":{"message":{"author":{"role":"user"},"create_time":102,"content":{"content_type":"text","parts":["我不喜欢熬夜，我通常十一点睡觉。帮我写一首诗。我的 key 是 sk-1234567890abcdefghij"]}}}
  }}
]`

func TestMemoryImportChatGPTParsesDedupesAndGreets(t *testing.T) {
	rt := onboardingTestRuntime(t)

	// Admin only.
	if code, _, _ := onboardingCall(t, rt, http.MethodPost, memoryImportPath,
		map[string]any{"format": "chatgpt", "content": chatGPTExportSample}, false); code != http.StatusUnauthorized {
		t.Fatalf("unauth import code=%d, want 401", code)
	}

	code, data, raw := onboardingCall(t, rt, http.MethodPost, memoryImportPath,
		map[string]any{"format": "chatgpt", "content": chatGPTExportSample, "personaId": "xiaoman"}, true)
	if code != http.StatusOK {
		t.Fatalf("import code=%d body=%s", code, raw)
	}
	if data["method"] != "rules" || data["source"] != "ChatGPT" {
		t.Fatalf("method/source: %v", data)
	}
	imported, _ := data["imported"].(float64)
	memories, _ := data["memories"].([]any)
	if imported < 3 || len(memories) != int(imported) {
		t.Fatalf("imported=%v memories=%v raw=%s", imported, memories, raw)
	}
	joined := raw
	for _, want := range []string{"导入自 ChatGPT", "年糕", "上海"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("import response missing %q: %s", want, raw)
		}
	}
	// Assistant self-statements and credential sentences never import.
	for _, banned := range []string{"喜欢吃辣", "sk-1234"} {
		if strings.Contains(joined, banned) {
			t.Fatalf("import leaked %q: %s", banned, raw)
		}
	}
	greeting, _ := data["greeting"].(string)
	if !strings.Contains(greeting, "记得你说过") {
		t.Fatalf("greeting does not quote imported memory: %q", greeting)
	}
	stored, err := rt.configStore.listRelationshipMemories("xiaoman", "", 50)
	if err != nil || len(stored) != int(imported) {
		t.Fatalf("stored memories=%d err=%v", len(stored), err)
	}

	// Re-import: everything dedupes, nothing new lands.
	code, data, raw = onboardingCall(t, rt, http.MethodPost, memoryImportPath,
		map[string]any{"format": "chatgpt", "content": chatGPTExportSample, "personaId": "xiaoman"}, true)
	if code != http.StatusOK || data["imported"].(float64) != 0 || data["skipped"].(float64) == 0 {
		t.Fatalf("reimport dedupe: code=%d data=%v raw=%s", code, data, raw)
	}
	stored, _ = rt.configStore.listRelationshipMemories("xiaoman", "", 50)
	if len(stored) != int(imported) {
		t.Fatalf("stored after reimport=%d, want %d", len(stored), int(imported))
	}
}

func TestMemoryImportClaudeGeminiAndText(t *testing.T) {
	rt := onboardingTestRuntime(t)

	claude := `[{"name":"chat","chat_messages":[
		{"sender":"human","text":"我叫阿强，我喜欢喝手冲咖啡。"},
		{"sender":"assistant","text":"我喜欢喝茶，我住在北京。"},
		{"sender":"human","text":"我的生日是三月五号","content":[{"type":"text","text":"我的生日是三月五号"}]}
	]}]`
	code, data, raw := onboardingCall(t, rt, http.MethodPost, memoryImportPath,
		map[string]any{"format": "claude", "content": claude, "personaId": "xiaoman"}, true)
	if code != http.StatusOK || data["imported"].(float64) < 2 || !strings.Contains(raw, "导入自 Claude") {
		t.Fatalf("claude import: code=%d raw=%s", code, raw)
	}
	if strings.Contains(raw, "住在北京") {
		t.Fatalf("claude assistant text imported: %s", raw)
	}

	gemini := `[
		{"header":"Gemini Apps","title":"Prompted 我养了一只兔子，我每天早上跑步","time":"2026-01-01T00:00:00Z"},
		{"role":"user","parts":[{"text":"I live in Shenzhen and I prefer tea"}]},
		{"role":"model","parts":[{"text":"I like coffee"}]}
	]`
	code, data, raw = onboardingCall(t, rt, http.MethodPost, memoryImportPath,
		map[string]any{"format": "gemini", "content": gemini, "personaId": "xiaoman"}, true)
	if code != http.StatusOK || data["imported"].(float64) < 2 || !strings.Contains(raw, "容错解析") {
		t.Fatalf("gemini import: code=%d raw=%s", code, raw)
	}
	if strings.Contains(raw, "like coffee") {
		t.Fatalf("gemini model text imported: %s", raw)
	}

	code, data, raw = onboardingCall(t, rt, http.MethodPost, memoryImportPath,
		map[string]any{"format": "text", "content": "记住以后叫我老王。我不喜欢香菜。", "personaId": "xiaoman"}, true)
	if code != http.StatusOK || data["imported"].(float64) < 2 || !strings.Contains(raw, "老王") {
		t.Fatalf("text import: code=%d raw=%s", code, raw)
	}

	if code, _, _ := onboardingCall(t, rt, http.MethodPost, memoryImportPath,
		map[string]any{"format": "chatgpt", "content": "not json"}, true); code != http.StatusBadRequest {
		t.Fatalf("bad chatgpt export code=%d, want 400", code)
	}
	if code, _, _ := onboardingCall(t, rt, http.MethodPost, memoryImportPath,
		map[string]any{"format": "yolo", "content": "x"}, true); code != http.StatusBadRequest {
		t.Fatalf("bad format code=%d, want 400", code)
	}
}

func TestOnboardingStatusAndChooseThreeWays(t *testing.T) {
	rt := onboardingTestRuntime(t)

	if code, _, _ := onboardingCall(t, rt, http.MethodGet, onboardingStatusPath, nil, false); code != http.StatusUnauthorized {
		t.Fatalf("unauth status code=%d, want 401", code)
	}
	code, data, raw := onboardingCall(t, rt, http.MethodGet, onboardingStatusPath, nil, true)
	if code != http.StatusOK || data["hasLocalBrain"] != false || data["hasKey"] != false ||
		data["hasPartners"] != false || data["readyToChat"] != false || data["readyForRoom"] != false ||
		data["defaultLeadId"] != "persona" {
		t.Fatalf("empty status: code=%d raw=%s", code, raw)
	}
	if steps, _ := data["steps"].([]any); len(steps) != 3 {
		t.Fatalf("steps: %v", data["steps"])
	}

	// partner mode without a registry is an honest 400.
	if code, _, _ := onboardingCall(t, rt, http.MethodPost, onboardingChoosePath,
		map[string]any{"mode": "partner", "partnerId": "muse-a"}, true); code != http.StatusBadRequest {
		t.Fatalf("choose partner without registry code=%d, want 400", code)
	}
	// local mode refuses a remote base (would break the local promise).
	if code, _, _ := onboardingCall(t, rt, http.MethodPost, onboardingChoosePath,
		map[string]any{"mode": "local", "apiBase": "https://api.example.com/v1"}, true); code != http.StatusBadRequest {
		t.Fatalf("choose local remote base code=%d, want 400", code)
	}

	// key mode: stored via quick-setup credentials, never echoed.
	code, data, raw = onboardingCall(t, rt, http.MethodPost, onboardingChoosePath,
		map[string]any{"mode": "key", "providerPreset": "deepseek", "apiKey": "test-key-do-not-echo-123"}, true)
	if code != http.StatusOK || strings.Contains(raw, "test-key-do-not-echo") {
		t.Fatalf("choose key: code=%d raw=%s", code, raw)
	}
	status, _ := data["status"].(map[string]any)
	if status["hasKey"] != true || status["readyToChat"] != true {
		t.Fatalf("status after key: %v", status)
	}

	// local mode: loopback ollama endpoint counts as a local brain.
	code, data, raw = onboardingCall(t, rt, http.MethodPost, onboardingChoosePath,
		map[string]any{"mode": "local", "model": "qwen2.5:7b"}, true)
	if code != http.StatusOK {
		t.Fatalf("choose local: code=%d raw=%s", code, raw)
	}
	status, _ = data["status"].(map[string]any)
	if status["hasLocalBrain"] != true {
		t.Fatalf("status after local: %v", status)
	}
}

func TestOnboardingPartnerModeAndPrivacyStatus(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a)
	t.Setenv("NISOO_MANAGED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "managed-credentials.env"))

	code, data, raw := onboardingCall(t, rt, http.MethodGet, onboardingStatusPath, nil, true)
	if code != http.StatusOK || data["hasPartners"] != true || data["readyForRoom"] != true ||
		data["partnerCount"].(float64) != 1 {
		t.Fatalf("partner status: code=%d raw=%s", code, raw)
	}
	code, data, raw = onboardingCall(t, rt, http.MethodPost, onboardingChoosePath,
		map[string]any{"mode": "partner"}, true)
	if code != http.StatusOK || data["partnerId"] != "muse-a" {
		t.Fatalf("choose partner: code=%d raw=%s", code, raw)
	}
	if code, _, _ := onboardingCall(t, rt, http.MethodPost, onboardingChoosePath,
		map[string]any{"mode": "partner", "partnerId": "nobody"}, true); code != http.StatusBadRequest {
		t.Fatalf("choose unknown partner code=%d, want 400", code)
	}

	if code, _, _ := onboardingCall(t, rt, http.MethodGet, privacyStatusPath, nil, false); code != http.StatusUnauthorized {
		t.Fatalf("unauth privacy code=%d, want 401", code)
	}
	code, data, raw = onboardingCall(t, rt, http.MethodGet, privacyStatusPath, nil, true)
	if code != http.StatusOK || data["memoryLocal"] != true {
		t.Fatalf("privacy: code=%d raw=%s", code, raw)
	}
	folders, _ := data["localFolders"].([]any)
	if len(folders) < 3 {
		t.Fatalf("privacy folders: %v", folders)
	}
	for _, want := range []string{"partner-rooms", "relationship_memories", `"upload":"never"`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("privacy missing %q: %s", want, raw)
		}
	}
	if rules, _ := data["rules"].([]any); len(rules) < 4 {
		t.Fatalf("privacy rules: %v", rules)
	}
}

func TestPartnerLedgerUsageAndCostTransparency(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a)

	// Direct round: mock reports usage 10/5/15; sediment must carry it.
	_, env := chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"direct","partnerId":"muse-a"}`, true)
	chatID := env.Data.Chat.ID
	if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"记账这一轮"}`, true); code != http.StatusOK {
		t.Fatalf("direct send code=%d", code)
	}

	code, data, raw := onboardingCall(t, rt, http.MethodGet, partnersLedgerPath, nil, true)
	if code != http.StatusOK {
		t.Fatalf("ledger code=%d raw=%s", code, raw)
	}
	items, _ := data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("ledger items: %s", raw)
	}
	item, _ := items[0].(map[string]any)
	usage, _ := item["usage"].(map[string]any)
	if usage == nil || usage["totalTokens"].(float64) != 15 || usage["promptTokens"].(float64) != 10 {
		t.Fatalf("ledger usage: %v raw=%s", usage, raw)
	}
	// No price table for muse-spark: cost must be null, not invented.
	if item["costEstimate"] != nil || !strings.Contains(item["costNote"].(string), "不编造") {
		t.Fatalf("ledger cost without price table: %v", item)
	}

	// With a real price row for the exact model, estimate appears:
	// 10 prompt * $2/M + 5 completion * $4/M = $0.00004.
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoints
		(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million,
		 quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('ep-priced', 'test', 'muse-spark', 1, '["chat"]', 2, 4, 0.9, 10, 128000, 'llm', '', '2026-12-28T00:00:00Z', '2026-12-28T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	_, data, raw = onboardingCall(t, rt, http.MethodGet, partnersLedgerPath, nil, true)
	items, _ = data["items"].([]any)
	item, _ = items[0].(map[string]any)
	cost, _ := item["costEstimate"].(float64)
	if cost < 0.000039 || cost > 0.000041 || item["costCurrency"] != "USD" {
		t.Fatalf("ledger priced cost: %v raw=%s", item, raw)
	}
	totals, _ := data["totals"].(map[string]any)
	if totals["totalTokens"].(float64) != 15 || totals["pricedItems"].(float64) != 1 {
		t.Fatalf("ledger totals: %v", totals)
	}
}
