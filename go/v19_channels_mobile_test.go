package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestFeishuMessageNormalizationAndRegion(t *testing.T) {
	if got := feishuBaseURLForRegion("lark"); !strings.Contains(got, "larksuite.com") {
		t.Fatalf("lark base url = %q", got)
	}
	if got := feishuBaseURLForRegion("feishu"); !strings.Contains(got, "feishu.cn") {
		t.Fatalf("feishu base url = %q", got)
	}

	strPtr := func(v string) *string { return &v }

	groupEvent := &larkim.P2MessageReceiveV1{
		Event: &larkim.P2MessageReceiveV1Data{
			Sender: &larkim.EventSender{
				SenderType: strPtr("user"),
				SenderId:   &larkim.UserId{OpenId: strPtr("ou_owner1")},
			},
			Message: &larkim.EventMessage{
				MessageId:   strPtr("om_001"),
				ChatId:      strPtr("oc_grp1"),
				ChatType:    strPtr("group"),
				MessageType: strPtr("text"),
				Content:     strPtr(`{"text":"@_user_1 帮我看下今天的日程"}`),
				Mentions: []*larkim.MentionEvent{
					{MentionedType: strPtr("bot")},
				},
			},
		},
	}

	if _, ok := parseFeishuMessageEvent(groupEvent, false); ok {
		t.Fatal("expected group feishu message to be rejected when enableGroup=false")
	}

	parsed, ok := parseFeishuMessageEvent(groupEvent, true)
	if !ok {
		t.Fatal("expected valid feishu group message")
	}
	if !parsed.IsMentionBot || !parsed.IsWake || parsed.RouteKind != "group" || parsed.SenderID != "ou_owner1" {
		t.Fatalf("unexpected feishu parsed flags: %+v", parsed)
	}
	if parsed.Text != "帮我看下今天的日程" {
		t.Fatalf("expected mention placeholder stripped, got %q", parsed.Text)
	}

	// Post rich-text extraction + Bot self-message filtering
	postEvent := &larkim.P2MessageReceiveV1{
		Event: &larkim.P2MessageReceiveV1Data{
			Sender: &larkim.EventSender{
				SenderType: strPtr("user"),
				SenderId:   &larkim.UserId{OpenId: strPtr("ou_owner2")},
			},
			Message: &larkim.EventMessage{
				MessageId:   strPtr("om_002"),
				ChatId:      strPtr("oc_p2p1"),
				ChatType:    strPtr("p2p"),
				MessageType: strPtr("post"),
				Content:     strPtr(`{"title":"标题","content":[[{"tag":"text","text":"第一行"},{"tag":"at","user_name":"阿栖"}]]}`),
			},
		},
	}
	postParsed, ok := parseFeishuMessageEvent(postEvent, true)
	if !ok || !postParsed.IsWake || postParsed.RouteKind != "private" || !strings.Contains(postParsed.Text, "标题") || !strings.Contains(postParsed.Text, "第一行") {
		t.Fatalf("unexpected feishu post parse: ok=%v parsed=%+v", ok, postParsed)
	}

	botEvent := &larkim.P2MessageReceiveV1{
		Event: &larkim.P2MessageReceiveV1Data{
			Sender: &larkim.EventSender{SenderType: strPtr("bot"), SenderId: &larkim.UserId{OpenId: strPtr("ou_bot")}},
			Message: &larkim.EventMessage{
				MessageId: strPtr("om_003"), ChatId: strPtr("oc_p2p1"), ChatType: strPtr("p2p"), MessageType: strPtr("text"), Content: strPtr(`{"text":"echo"}`),
			},
		},
	}
	if _, ok := parseFeishuMessageEvent(botEvent, true); ok {
		t.Fatal("expected bot self-message to be ignored")
	}
}

func TestTelegramUpdateNormalizationAndSplitting(t *testing.T) {
	privateUpdate := &models.Update{
		ID: 101,
		Message: &models.Message{
			ID:   55,
			Date: 1730000000,
			From: &models.User{ID: 8888, Username: "kingboss", FirstName: "King"},
			Chat: models.Chat{ID: 8888, Type: models.ChatTypePrivate},
			Text: "  你好呀阿栖  ",
		},
	}
	priv, ok := normalizeTelegramUpdate(privateUpdate, "erdai_bot", false)
	if !ok || !priv.IsWake || priv.RouteKind != "private" || priv.Text != "你好呀阿栖" || priv.SenderID != "8888" {
		t.Fatalf("unexpected telegram private parse: ok=%v parsed=%+v", ok, priv)
	}

	groupUpdate := &models.Update{
		ID: 102,
		Message: &models.Message{
			ID:   56,
			Date: 1730000001,
			From: &models.User{ID: 8888, Username: "kingboss", FirstName: "King"},
			Chat: models.Chat{ID: -10012345, Type: models.ChatTypeSupergroup},
			Text: "@ErDai_Bot 总结下今天的重点",
		},
	}
	if _, ok := normalizeTelegramUpdate(groupUpdate, "erdai_bot", false); ok {
		t.Fatal("expected telegram group update rejected when enableGroup=false")
	}
	grp, ok := normalizeTelegramUpdate(groupUpdate, "erdai_bot", true)
	if !ok || !grp.IsMentionBot || !grp.IsWake || grp.RouteKind != "group" || grp.Text != "总结下今天的重点" {
		t.Fatalf("unexpected telegram group parse: ok=%v parsed=%+v", ok, grp)
	}

	botMsg := &models.Update{
		ID: 103,
		Message: &models.Message{
			ID:   57,
			From: &models.User{ID: 999, IsBot: true},
			Chat: models.Chat{ID: 999, Type: models.ChatTypePrivate},
			Text: "ignored",
		},
	}
	if _, ok := normalizeTelegramUpdate(botMsg, "erdai_bot", true); ok {
		t.Fatal("expected telegram bot message ignored")
	}

	chunks := splitLongPlatformText(strings.Repeat("甲乙丙丁", 300), 500)
	if len(chunks) != 3 {
		t.Fatalf("expected 3 chunks for 1200 runes @ 500, got %d", len(chunks))
	}
}

func TestOpenAICompatGatewayAndMobileChatE2E(t *testing.T) {
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("unexpected provider path: %s", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]string{
					"content": "收到啦，今天过得怎么样？我在呢。",
				},
			}},
		})
	}))
	defer provider.Close()

	configPath, configDB := newTestCoreConfig(t)
	setTestIntegration(t, configDB, "provider_policy", map[string]any{
		"apiBase": provider.URL + "/v1", "defaultModel": "fake-model",
	})
	insertTestEndpoint(t, configDB, "chat-test", "fake-model", []string{"chat", "vision"}, "llm", "openai")
	if _, err := configDB.Exec(`INSERT INTO provider_connections (id, provider, api_base, credential_ref, created_at, updated_at)
		VALUES ('test-mobile-conn', 'test', ?, 'ERDAI_MODEL_API_KEY', 'now', 'now');
		INSERT INTO model_endpoint_connections VALUES ('chat-test', 'test-mobile-conn', 'now')`, provider.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	_ = configDB.Close()

	runtime, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath: filepath.Join(t.TempDir(), "runtime.sqlite3"), ConfigDatabasePath: configPath,
		AdminToken: managementAdminToken, RuntimeToken: testRuntimeToken,
		ModelAPIKey:   "model-test-key",
		EncryptionKey: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)),
		HTTPClient:    provider.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	gw := NewGateway(managementAdminToken)
	gw.runtime = runtime

	// 1. Default disabled when ERDAI_MOBILE_API_TOKEN is empty or too short
	t.Setenv("ERDAI_MOBILE_API_TOKEN", "short")
	req503 := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	rec503 := httptest.NewRecorder()
	gw.ServeHTTP(rec503, req503)
	if rec503.Code != http.StatusServiceUnavailable || !strings.Contains(rec503.Body.String(), "mobile_gateway_disabled") {
		t.Fatalf("expected 503 when mobile token unset/short, got %d: %s", rec503.Code, rec503.Body.String())
	}

	// 2. Enable gateway with >=16 char token
	const mobileToken = "erdai-mobile-secret-token-2026"
	t.Setenv("ERDAI_MOBILE_API_TOKEN", mobileToken)

	// CORS preflight: default closed (no wildcard ACAO) unless explicitly configured
	reqOpt := httptest.NewRequest(http.MethodOptions, "/v1/chat/completions", nil)
	reqOpt.Header.Set("Origin", "https://evil.example")
	recOpt := httptest.NewRecorder()
	gw.ServeHTTP(recOpt, reqOpt)
	if recOpt.Code != http.StatusNoContent || recOpt.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("expected closed default CORS, got %d headers=%v", recOpt.Code, recOpt.Header())
	}

	// Allowed Origin via ERDAI_OPENAI_CORS_ORIGINS
	t.Setenv("ERDAI_OPENAI_CORS_ORIGINS", "https://app.example")
	reqOptAllow := httptest.NewRequest(http.MethodOptions, "/v1/chat/completions", nil)
	reqOptAllow.Header.Set("Origin", "https://app.example")
	recOptAllow := httptest.NewRecorder()
	gw.ServeHTTP(recOptAllow, reqOptAllow)
	if recOptAllow.Code != http.StatusNoContent || recOptAllow.Header().Get("Access-Control-Allow-Origin") != "https://app.example" {
		t.Fatalf("expected allowlisted CORS origin echo, got %d headers=%v", recOptAllow.Code, recOptAllow.Header())
	}

	// Unauthorized bearer
	req401 := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req401.Header.Set("Authorization", "Bearer wrong-token")
	rec401 := httptest.NewRecorder()
	gw.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad bearer, got %d", rec401.Code)
	}

	// Valid /v1/models
	reqModels := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	reqModels.Header.Set("Authorization", "Bearer "+mobileToken)
	recModels := httptest.NewRecorder()
	gw.ServeHTTP(recModels, reqModels)
	if recModels.Code != http.StatusOK || !strings.Contains(recModels.Body.String(), `"id":"nisoo"`) {
		t.Fatalf("GET /v1/models failed: %d %s", recModels.Code, recModels.Body.String())
	}

	// Non-streaming POST /v1/chat/completions (primary nisoo model ID)
	chatPayload := `{"model":"nisoo","stream":false,"messages":[{"role":"user","content":"在吗"}]}`
	reqJSON := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(chatPayload))
	reqJSON.Header.Set("Authorization", "Bearer "+mobileToken)
	reqJSON.Header.Set("Content-Type", "application/json")
	recJSON := httptest.NewRecorder()
	gw.ServeHTTP(recJSON, reqJSON)
	if recJSON.Code != http.StatusOK || !strings.Contains(recJSON.Body.String(), `"object":"chat.completion"`) || !strings.Contains(recJSON.Body.String(), "我在呢") {
		t.Fatalf("POST /v1/chat/completions JSON failed: %d %s", recJSON.Code, recJSON.Body.String())
	}

	// Streaming SSE POST /v1/chat/completions
	streamPayload := `{"model":"erdai","stream":true,"messages":[{"role":"user","content":"流式试试"}]}`
	reqSSE := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(streamPayload))
	reqSSE.Header.Set("Authorization", "Bearer "+mobileToken)
	reqSSE.Header.Set("Content-Type", "application/json")
	recSSE := httptest.NewRecorder()
	gw.ServeHTTP(recSSE, reqSSE)
	sseBody := recSSE.Body.String()
	if recSSE.Code != http.StatusOK || !strings.Contains(recSSE.Header().Get("Content-Type"), "text/event-stream") ||
		!strings.Contains(sseBody, `"object":"chat.completion.chunk"`) || !strings.Contains(sseBody, "data: [DONE]") || !strings.Contains(sseBody, "我在呢") {
		t.Fatalf("POST /v1/chat/completions SSE failed: %d body=%s", recSSE.Code, sseBody)
	}

	// 3. Same-origin WebUI /api/v1/mobile/chat
	mobileChatRec := managementRequest(t, runtime, http.MethodPost, "/api/v1/mobile/chat", map[string]any{
		"message": "手机页面发来的消息",
	}, "admin")
	if mobileChatRec.Code != http.StatusOK || !strings.Contains(mobileChatRec.Body.String(), "我在呢") {
		t.Fatalf("POST /api/v1/mobile/chat failed: %d %s", mobileChatRec.Code, mobileChatRec.Body.String())
	}

	// 4. Management static /chat SPA rewrite & manifest.webmanifest (embedded webui/dist)
	reqChatPage := httptest.NewRequest(http.MethodGet, "/chat", nil)
	recChatPage := httptest.NewRecorder()
	gw.ServeHTTP(recChatPage, reqChatPage)
	if recChatPage.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for /chat SPA fallback, got: %d %s", recChatPage.Code, recChatPage.Body.String())
	}
	if !strings.Contains(recChatPage.Body.String(), "<div id=\"root\">") {
		t.Fatalf("expected SPA index.html for /chat, got: %s", recChatPage.Body.String())
	}
	reqManifest := httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil)
	recManifest := httptest.NewRecorder()
	gw.ServeHTTP(recManifest, reqManifest)
	if recManifest.Code != http.StatusOK || !strings.Contains(recManifest.Body.String(), `"start_url": "/chat"`) {
		t.Fatalf("manifest.webmanifest invalid: %d %s", recManifest.Code, recManifest.Body.String())
	}
}

func TestMCPEcosystemSyncToolsAndFinderSkill(t *testing.T) {
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "initialize":
			resp["result"] = map[string]any{
				"protocolVersion": nativeMCPProtocolVersion,
				"serverInfo":      map[string]any{"name": "sync-fixture", "version": "1"},
			}
		case "tools/list":
			resp["result"] = map[string]any{
				"tools": []map[string]any{
					{"name": "fetch_page", "description": "Fetch web", "inputSchema": map[string]any{"type": "object"}},
					{"name": "search_docs", "description": "Search docs", "inputSchema": map[string]any{"type": "object"}},
				},
			}
		default:
			t.Fatalf("unexpected MCP method %q", req.Method)
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer mcp.Close()

	endpoint := strings.Replace(mcp.URL, "127.0.0.1", "localhost", 1) + "/mcp"
	runtime := newCompleteManagementRuntime(t)

	created := managementRequest(t, runtime, http.MethodPost, "/api/v1/mcp/servers", map[string]any{
		"id": "sync-mcp", "name": "Sync MCP", "transport": "http",
		"endpoint": endpoint, "toolPrefix": "syncfix", "enabled": true,
		"allowedAuthorities": []string{"admin"}, "approvalMode": "admin_only", "timeoutSeconds": 5,
	}, "admin")
	if created.Code != http.StatusCreated {
		t.Fatalf("create mcp = %d: %s", created.Code, created.Body.String())
	}

	// HTTP one-click sync-tools (auto discover + persist allowedTools)
	synced := managementRequest(t, runtime, http.MethodPost, "/api/v1/mcp/servers/sync-mcp/sync-tools", map[string]any{}, "admin")
	if synced.Code != http.StatusOK || !strings.Contains(synced.Body.String(), `"fetch_page"`) || !strings.Contains(synced.Body.String(), `"search_docs"`) {
		t.Fatalf("POST sync-tools failed: %d %s", synced.Code, synced.Body.String())
	}

	// Verify persisted via GET
	got := managementRequest(t, runtime, http.MethodGet, "/api/v1/mcp/servers/sync-mcp", nil, "admin")
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"fetch_page"`) {
		t.Fatalf("GET after sync-tools missing allowedTools: %d %s", got.Code, got.Body.String())
	}

	// Tool action sync_tools manual override by admin
	toolRes, err := runtime.executeManageMCPEcosystemTool(context.Background(), runRecord{IsAdmin: true}, map[string]any{
		"action":       "sync_tools",
		"serverId":     "sync-mcp",
		"allowedTools": []string{"search_docs"},
	})
	if err != nil || !strings.Contains(toolRes.Content, `"count":1`) || !strings.Contains(toolRes.Content, `"search_docs"`) {
		t.Fatalf("manage_mcp_ecosystem sync_tools failed: err=%v content=%s", err, toolRes.Content)
	}

	// Subagent must be blocked from mutating allowlists
	subCtx := withSubagentContext(context.Background())
	if _, subErr := runtime.executeManageMCPEcosystemTool(subCtx, runRecord{IsAdmin: true}, map[string]any{
		"action": "sync_tools", "serverId": "sync-mcp",
	}); subErr == nil {
		t.Fatal("expected subagent to be blocked from sync_tools")
	}

	// Validate examples/skills/mcp-finder/SKILL.md parses cleanly with YAML v3 loader
	skillPath := filepath.Join("..", "examples", "skills", "mcp-finder", "SKILL.md")
	raw, readErr := os.ReadFile(skillPath)
	if readErr != nil {
		t.Fatalf("failed reading %s: %v", skillPath, readErr)
	}
	parsedSkill := parseSkillMarkdown("mcp-finder", string(raw), "2026-11-29T00:00:00Z")
	if parsedSkill.Name != "mcp-finder" || !strings.Contains(parsedSkill.Instructions, "sync_tools") || len(parsedSkill.AllowedAuthorities) != 1 || parsedSkill.AllowedAuthorities[0] != "admin" {
		t.Fatalf("unexpected mcp-finder SKILL.md parse: %+v", parsedSkill)
	}
}

func TestOpenAIGatewayTrueStreamingAndThinkFiltering(t *testing.T) {
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if streamFlag, _ := req["stream"].(bool); !streamFlag {
			t.Fatalf("expected upstream stream=true when streamEventSink active, got %+v", req["stream"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{"<thi", "nk>内部推理秘密</thi", "nk>真流", "式正文。"}
		for _, c := range chunks {
			payload, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{
					"delta": map[string]any{"content": c},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(payload) + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer provider.Close()

	configPath, configDB := newTestCoreConfig(t)
	setTestIntegration(t, configDB, "provider_policy", map[string]any{
		"apiBase": provider.URL + "/v1", "defaultModel": "fake-stream-model",
	})
	insertTestEndpoint(t, configDB, "chat-stream-test", "fake-stream-model", []string{"chat"}, "llm", "openai")
	if _, err := configDB.Exec(`INSERT INTO provider_connections (id, provider, api_base, credential_ref, created_at, updated_at)
		VALUES ('test-stream-conn', 'test', ?, 'ERDAI_MODEL_API_KEY', 'now', 'now');
		INSERT INTO model_endpoint_connections VALUES ('chat-stream-test', 'test-stream-conn', 'now')`, provider.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	_ = configDB.Close()

	rt, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath: filepath.Join(t.TempDir(), "runtime.sqlite3"), ConfigDatabasePath: configPath,
		AdminToken: managementAdminToken, RuntimeToken: testRuntimeToken,
		ModelAPIKey:   "model-test-key",
		EncryptionKey: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)),
		HTTPClient:    provider.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	const mobileToken = "erdai-mobile-secret-token-2026"
	t.Setenv("ERDAI_MOBILE_API_TOKEN", mobileToken)

	gw := NewGateway(managementAdminToken)
	gw.runtime = rt

	// 1. /v1/chat/completions true SSE stream & think filter
	reqSSE := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"erdai","stream":true,"messages":[{"role":"user","content":"试试流式"}]}`))
	reqSSE.Header.Set("Authorization", "Bearer "+mobileToken)
	reqSSE.Header.Set("Content-Type", "application/json")
	recSSE := httptest.NewRecorder()
	gw.ServeHTTP(recSSE, reqSSE)
	body := recSSE.Body.String()
	if recSSE.Code != http.StatusOK || !strings.Contains(body, `"真流"`) || !strings.Contains(body, `"式正文。"`) || !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("unexpected OpenAI true SSE stream: %d %s", recSSE.Code, body)
	}
	if strings.Contains(body, "内部推理秘密") || strings.Contains(body, "<think") {
		t.Fatalf("thinking block leaked into OpenAI SSE stream: %s", body)
	}

	// 2. Same-origin /api/v1/mobile/chat/stream named SSE events
	recMobile := managementRequest(t, rt, http.MethodPost, "/api/v1/mobile/chat/stream", map[string]any{
		"message": "再来一条流式",
	}, "admin")
	mBody := recMobile.Body.String()
	if recMobile.Code != http.StatusOK || !strings.Contains(mBody, "event: delta") || !strings.Contains(mBody, "event: done") || !strings.Contains(mBody, "真流式正文。") {
		t.Fatalf("unexpected /api/v1/mobile/chat/stream output: %d %s", recMobile.Code, mBody)
	}
	if strings.Contains(mBody, "内部推理秘密") || strings.Contains(mBody, "<think") {
		t.Fatalf("thinking block leaked into /api/v1/mobile/chat/stream: %s", mBody)
	}
}

func TestEphemeralMobileRunProgressDeliverySkipsMissingRun(t *testing.T) {
	t.Parallel()
	rt := newIdleRuntime(t)
	defer rt.Close()

	run := runRecord{ID: "mob_ephemeral_selfie"}
	if err := rt.enqueueDelivery(run, agentReply{Text: "等我拍一张"}, "progress", ""); err != nil {
		t.Fatalf("expected progress delivery for ephemeral run to succeed, got %v", err)
	}
	var count int
	if err := rt.db.QueryRow(`SELECT count(*) FROM agent_deliveries WHERE run_id = ?`, run.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("expected no persisted delivery row for ephemeral progress, got %d", count)
	}
	if err := rt.enqueueDelivery(run, agentReply{Text: "终态"}, "terminal", ""); err == nil {
		t.Fatal("expected terminal delivery without agent_runs row to fail")
	}
}
