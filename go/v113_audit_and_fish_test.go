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
	"sync/atomic"
	"testing"
	"time"

	"erdai-agent-core/internal/voice"
)

func TestV113FishS3ProParamsVocalCuesAndFallback(t *testing.T) {
	t.Parallel()

	s3Text := convertVocalCuesForFishModel("(轻笑) (叹气) 光头哥哥真逗", voice.PreferredFishTTSProModel)
	if !strings.Contains(s3Text, "[laugh]") || !strings.Contains(s3Text, "[sigh]") {
		t.Fatalf("expected s3-pro tags [laugh]/[sigh], got %q", s3Text)
	}
	s1Text := convertVocalCuesForFishModel("(轻笑) (叹气) 光头哥哥真逗", "s1")
	if !strings.Contains(s1Text, "(chuckling)") || !strings.Contains(s1Text, "(sighing)") {
		t.Fatalf("expected legacy s1 tags (chuckling)/(sighing), got %q", s1Text)
	}

	if soloProf := voice.DefaultPersonaVoiceProfile("solo-cmei-clone"); soloProf.FishVoice != voice.DefaultFishTTSVoice || soloProf.GeminiVoice != voice.DefaultGeminiTTSVoice {
		t.Fatalf("expected solo-cmei-clone not to hijack cmei voice profile, got fish=%q gemini=%q", soloProf.FishVoice, soloProf.GeminiVoice)
	}

	doubaoProf := voice.DefaultPersonaVoiceProfile("doubao")
	chunkLen, temp, topP, repPen, speed, _ := resolveFishAcousticParams("doubao", doubaoProf, "帮我语音唱首歌")
	if chunkLen != 260 || repPen != 1.15 || temp <= 0 || topP <= 0 || speed >= doubaoProf.FishSpeed {
		t.Fatalf("unexpected singing acoustic params: chunk=%d temp=%v topP=%v rep=%v speed=%v", chunkLen, temp, topP, repPen, speed)
	}

	var seenModels []string
	var capturedPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		model := r.Header.Get("model")
		seenModels = append(seenModels, model)
		if len(seenModels) == 1 {
			capturedPayload = body
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":"pro plan required"}`))
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3-MOCK-MP3-OK"))
	}))
	defer srv.Close()

	audio, mime, err := voice.SynthesizeFish(context.Background(), srv.Client(), voice.FishTTSConfig{
		APIBase:                   srv.URL,
		APIKey:                    "test-fish-key",
		Model:                     voice.PreferredFishTTSProModel,
		ReferenceID:               "33f931ec7a8749c88cda37f1100a4809",
		Format:                    "mp3",
		SampleRate:                44100,
		RepetitionPenalty:         1.20,
		MaxNewTokens:              1024,
		ProsodySpeed:              1.02,
		PreferProWithFreeFallback: true,
	}, s3Text)
	if err != nil {
		t.Fatalf("SynthesizeFish fallback failed: %v", err)
	}
	if mime != "audio/mpeg" || string(audio) != "ID3-MOCK-MP3-OK" {
		t.Fatalf("unexpected fallback audio mime=%q len=%d", mime, len(audio))
	}
	if len(seenModels) != 2 || seenModels[0] != voice.PreferredFishTTSProModel || seenModels[1] != voice.DefaultFishTTSModel {
		t.Fatalf("expected s3-pro -> s3-pro-free fallback sequence, got %v", seenModels)
	}
	if capturedPayload["repetition_penalty"] != 1.2 || capturedPayload["max_new_tokens"] != float64(1024) || capturedPayload["sample_rate"] != float64(44100) {
		t.Fatalf("unexpected fish s3-pro payload params: %+v", capturedPayload)
	}
}

func TestV113SoloAndUnlinkedPersonaIsolation(t *testing.T) {
	t.Parallel()

	rt := newIdleRuntime(t)
	defer rt.Close()

	if !isIsolatedSoloPersonaID("solo-doubao-fan") || !isIsolatedSoloPersonaID("solo_helper") {
		t.Fatalf("expected solo prefixes to be marked isolated")
	}

	now := "2026-12-06T00:00:00Z"
	for _, pid := range []string{"solo-tester", "custom-a", "custom-b"} {
		if _, err := rt.configStore.db.Exec(`
			INSERT INTO personas (id, namespace, name, source_format, created_at, updated_at)
			VALUES (?, 'default', ?, 'native', ?, ?)
		`, pid, pid, now, now); err != nil {
			t.Fatal(err)
		}
	}

	if rt.configStore.canPersonasInteractAsPeers("default", "solo-tester", "doubao") {
		t.Fatalf("solo persona must not interact as peer with doubao")
	}
	if rt.configStore.canPersonasInteractAsPeers("default", "custom-a", "doubao") {
		t.Fatalf("unlinked custom persona must not interact as peer with doubao")
	}
	if rt.configStore.canPersonasInteractAsPeers("default", "custom-a", "custom-b") {
		t.Fatalf("unlinked custom personas must not interact as peers")
	}

	// Linking custom-a and custom-b to the same enabled shared worldbook authorizes peer interaction,
	// whereas solo-* stays isolated even if linked.
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO worldbooks (id, namespace, name, description, enabled, priority, created_at, updated_at)
		VALUES ('wb-v113-group', 'default', '双人圈', '', 1, 10, ?, ?);
		INSERT INTO persona_worldbook_links (persona_id, worldbook_id, updated_at) VALUES
			('custom-a', 'wb-v113-group', ?),
			('custom-b', 'wb-v113-group', ?),
			('solo-tester', 'wb-v113-group', ?);
	`, now, now, now, now, now); err != nil {
		t.Fatal(err)
	}
	if !rt.configStore.canPersonasInteractAsPeers("default", "custom-a", "custom-b") {
		t.Fatalf("expected custom-a and custom-b sharing worldbook to interact as peers")
	}
	if rt.configStore.canPersonasInteractAsPeers("default", "solo-tester", "custom-a") {
		t.Fatalf("expected solo-tester to remain isolated even with worldbook link")
	}

	if targets := detectAuthorizedEnsembleTargets(rt.configStore, "solo-tester", "画一下豆包和C妹在一起"); len(targets) > 0 {
		t.Fatalf("expected solo-tester ensemble target lookup blocked, got %+v", targets)
	}
	if enriched, ok := followUpImageGenerationPromptWithRuntime(rt.configStore, "solo-tester", []string{"看看C妹自拍"}, "换个街头夜景背景"); ok && strings.Contains(enriched, "C妹") {
		t.Fatalf("expected solo-tester visual follow-up not to inherit C妹, got %q", enriched)
	}
	if _, err := rt.configStore.upsertPersonaSticker(personaStickerRecord{
		ID:          "stk-common-star-v113",
		PersonaID:   "*",
		Emotion:     "happy",
		Label:       "通用笑脸",
		StorageName: "common_star_v113.png",
		MimeType:    "image/png",
		Enabled:     true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, pickedID, ok := rt.pickStickerAttachmentWithContext("solo-tester", "happy", "solo-conv|solo-tester", "发个表情包", "开心", false); ok {
		t.Fatalf("expected solo-tester not to pick generic '*' sticker %q", pickedID)
	}
}

func TestV113MediaContentURLAndSharedWorldbookEntryGET(t *testing.T) {
	t.Parallel()

	rt := newCompleteManagementRuntime(t)
	defer rt.Close()

	if _, err := rt.configStore.upsertPersonaSticker(personaStickerRecord{
		ID:          "stk-v113-1",
		PersonaID:   "doubao",
		Emotion:     "happy",
		Label:       "开心比耶",
		StorageName: "doubao_happy_v113.png",
		MimeType:    "image/png",
		Enabled:     true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaPresetPhoto(personaPresetPhotoRecord{
		ID:          "photo-v113-1",
		PersonaID:   "doubao",
		Title:       "咖啡厅写真",
		Scene:       "portrait",
		StorageName: "doubao_photo_v113.jpg",
		MimeType:    "image/jpeg",
		Enabled:     true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaPresetVideo(personaPresetVideoRecord{
		ID:          "vid-v113-1",
		PersonaID:   "doubao",
		Title:       "舞台亮相",
		Scene:       "showcase",
		StorageName: "doubao_vid_v113.mp4",
		MimeType:    "video/mp4",
		Enabled:     true,
	}); err != nil {
		t.Fatal(err)
	}

	for _, ep := range []struct {
		path string
		want string
	}{
		{"/api/v1/stickers?personaId=doubao", `/api/v1/companion/media/doubao_happy_v113.png`},
		{"/api/v1/preset-photos?personaId=doubao", `/api/v1/companion/media/doubao_photo_v113.jpg`},
		{"/api/v1/preset-videos?personaId=doubao", `/api/v1/companion/media/doubao_vid_v113.mp4`},
	} {
		res := managementRequest(t, rt, http.MethodGet, ep.path, nil, "admin")
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"contentUrl":"`+ep.want+`"`) {
			t.Fatalf("expected %s to return contentUrl %q, got code=%d body=%s", ep.path, ep.want, res.Code, res.Body.String())
		}
	}

	now := "2026-12-06T00:00:00Z"
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO worldbooks (id, namespace, name, description, enabled, priority, created_at, updated_at)
		VALUES ('wb-get-1', 'default', '共享设定集', '', 1, 10, ?, ?);
		INSERT INTO worldbook_book_entries (id, book_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective, selective_logic, priority, position, insertion_order, scan_depth, token_budget, created_at, updated_at)
		VALUES ('wbe-get-1', 'wb-get-1', '["排练室"]', '[]', '场地', '夜间排练室有落地镜', 1, 0, 1, 'and_any', 10, 'after_char', 1, 4, NULL, ?, ?);
	`, now, now, now, now); err != nil {
		t.Fatal(err)
	}
	getRes := nativeConfigRequest(t, rt, http.MethodGet, "/api/v1/worldbooks/wb-get-1/entries/wbe-get-1", nil, "admin")
	if getRes.Code != http.StatusOK || !strings.Contains(getRes.Body.String(), "夜间排练室有落地镜") {
		t.Fatalf("expected GET shared worldbook entry 200, got code=%d body=%s", getRes.Code, getRes.Body.String())
	}
	missRes := nativeConfigRequest(t, rt, http.MethodGet, "/api/v1/worldbooks/wb-get-1/entries/missing-entry", nil, "admin")
	if missRes.Code != http.StatusNotFound {
		t.Fatalf("expected missing shared worldbook entry 404, got code=%d", missRes.Code)
	}
}

func TestV113MobileStreamStylePresetIdAliasAndStatusSSE(t *testing.T) {
	t.Parallel()

	var capturedSystemPrompt string
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, m := range body.Messages {
			if m.Role == "system" {
				if text, ok := m.Content.(string); ok {
					capturedSystemPrompt += text + "\n"
				}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunk, _ := json.Marshal(map[string]any{
			"id": "chatcmpl-v113",
			"choices": []map[string]any{{
				"index": 0,
				"delta": map[string]any{"content": "收到stylePresetId啦。"},
			}},
		})
		_, _ = w.Write([]byte("data: " + string(chunk) + "\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer provider.Close()

	configPath, configDB := newTestCoreConfig(t)
	setTestIntegration(t, configDB, "provider_policy", map[string]any{
		"apiBase": provider.URL + "/v1", "defaultModel": "fake-v113-model",
	})
	insertTestEndpoint(t, configDB, "chat-v113-test", "fake-v113-model", []string{"chat"}, "llm", "openai")
	if _, err := configDB.Exec(`
		INSERT INTO provider_connections (id, provider, api_base, credential_ref, created_at, updated_at)
		VALUES ('conn-v113', 'test', ?, 'ERDAI_MODEL_API_KEY', 'now', 'now');
		INSERT INTO model_endpoint_connections VALUES ('chat-v113-test', 'conn-v113', 'now');
	`, provider.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	_ = configDB.Close()

	rt, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath: filepath.Join(t.TempDir(), "runtime.sqlite3"), ConfigDatabasePath: configPath,
		AdminToken: managementAdminToken, RuntimeToken: testRuntimeToken,
		ModelAPIKey:   "model-test-key",
		EncryptionKey: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)),
		HTTPClient:    provider.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	if _, err := rt.configStore.upsertCustomReplyStyle(customReplyStyleRecord{
		ID:     "style-v113-alias",
		Name:   "暖阳接话",
		Prompt: "UNIQUE_V113_STYLE_PRESET_MARKER",
	}); err != nil {
		t.Fatal(err)
	}

	res := managementRequest(t, rt, http.MethodPost, "/api/v1/mobile/chat/stream", map[string]any{
		"personaId":     "doubao",
		"stylePresetId": "style-v113-alias",
		"message":       "测测stylePresetId和SSE状态字段",
	}, "admin")
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "收到stylePresetId啦。") {
		t.Fatalf("unexpected mobile stream response: code=%d body=%s", res.Code, res.Body.String())
	}
	if !strings.Contains(capturedSystemPrompt, "UNIQUE_V113_STYLE_PRESET_MARKER") {
		t.Fatalf("expected stylePresetId alias to inject custom style prompt, got %q", capturedSystemPrompt)
	}

	// Verify status SSE helper emits both status and message keys identically.
	recSSE := httptest.NewRecorder()
	writeNamedSSEEvent(recSSE, recSSE, "status", map[string]string{"status": "正在组织回复", "message": "正在组织回复"})
	if !strings.Contains(recSSE.Body.String(), `"status":"正在组织回复"`) || !strings.Contains(recSSE.Body.String(), `"message":"正在组织回复"`) {
		t.Fatalf("expected SSE status payload to include both status and message, got %s", recSSE.Body.String())
	}
}

func TestV113XSearchRoutingTokensAndFxTwitterReader(t *testing.T) {
	cmeiProf := voice.DefaultPersonaVoiceProfile("cmei")
	if cmeiProf.FishVoice != "a1600a7b5e544805bfc5a71b5be8fc9e" || cmeiProf.FishSpeed <= 1.0 || cmeiProf.FishTemperature < 0.70 {
		t.Fatalf("expected younger upbeat Fish profile for cmei, got %+v", cmeiProf)
	}

	// No-space Chinese X query must trigger explicitSearchCommandIntent & queryPrefersXSearch.
	if !queryPrefersXSearch("接入不到X吗，帮我看看X的实时动态") || !explicitSearchCommandIntent("看看X的实时动态") {
		t.Fatalf("expected Chinese X queries to match search & x_search cues")
	}

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.webFetchAllowLoopbackForTest = true
	t.Setenv("ERDAI_GROK_PAID_API_KEY", "sk-v113-grok-test")

	var seenMaxTokens float64
	var seenTools []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/responses":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			seenMaxTokens, _ = body["max_output_tokens"].(float64)
			if tools, ok := body["tools"].([]any); ok {
				for _, item := range tools {
					if m, ok := item.(map[string]any); ok {
						seenTools = append(seenTools, stringValue(m["type"]))
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"2026年12月6日 @OpenAI 在 X 发布了新模型动态。","annotations":[{"type":"url_citation","title":"OpenAI X","url":"https://x.com/OpenAI/status/123456"}]}]}]}`))
		case strings.HasPrefix(r.URL.Path, "/OpenAI/status/"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":200,"tweet":{"url":"https://x.com/OpenAI/status/123456","created_at":"Sun Dec 06 10:00:00 +0000 2026","text":"Hello from OpenAI X post!","likes":99,"retweets":12,"replies":4,"views":5000,"author":{"name":"OpenAI","screen_name":"OpenAI"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	rt.client = srv.Client()
	rt.fxtwitterBaseURL = srv.URL

	if _, err := rt.configStore.db.Exec(`
		INSERT OR REPLACE INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('connection-grok-responses-search', 'grok-paid', 'xai_responses', ?, 'ERDAI_GROK_PAID_API_KEY', 50, 1, 'now', 'now');
	`, srv.URL+"/v1"); err != nil {
		t.Fatal(err)
	}

	text, _, handled, err := rt.grokNativeResearchForRun(context.Background(), nil, "去X看看OpenAI最近发了什么推文", "")
	if err != nil || !handled || !strings.Contains(text, "OpenAI") {
		t.Fatalf("expected X search to succeed, handled=%v err=%v text=%q", handled, err, text)
	}
	if seenMaxTokens < 4096 || len(seenTools) < 2 {
		t.Fatalf("expected grok x_search max_output_tokens>=4096 and both web_search+x_search tools, got max=%v tools=%v", seenMaxTokens, seenTools)
	}

	// Verify x.com status link extraction uses FxTwitter bridge cleanly.
	doc, docErr := rt.extractWebPageDocument(context.Background(), "https://x.com/OpenAI/status/123456", 2000, false, "")
	if docErr != nil || !doc.OK || !strings.Contains(doc.Markdown, "Hello from OpenAI X post!") {
		t.Fatalf("expected fxtwitter extraction for x.com status URL, got doc=%+v err=%v", doc, docErr)
	}
	// Verify x.com/search redirects model guidance cleanly instead of raw login wall.
	searchDoc, searchDocErr := rt.extractWebPageDocument(context.Background(), "https://x.com/search?q=OpenAI", 2000, false, "")
	if searchDocErr != nil || !searchDoc.OK || !strings.Contains(searchDoc.Markdown, "grok_web_search") {
		t.Fatalf("expected x.com/search guidance to suggest grok_web_search, got doc=%+v err=%v", searchDoc, searchDocErr)
	}
}

func TestV113UnifiedMCPProtocolNegotiationAndTransports(t *testing.T) {
	for _, version := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"} {
		if !isSupportedMCPProtocolVersion(version) {
			t.Fatalf("expected %s to be supported MCP protocol version", version)
		}
	}
	if isSupportedMCPProtocolVersion("1999-01-01") || isSupportedMCPProtocolVersion("") {
		t.Fatalf("unexpectedly accepted invalid MCP protocol version")
	}

	// Verify HTTP server negotiating 2024-11-05 is accepted by nativeMCPClient.
	mcpSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		method, _ := req["method"].(string)
		switch method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "s-2024")
			writeNativeMCPResult(t, w, req["id"], map[string]any{
				"protocolVersion": "2024-11-05",
				"serverInfo":      map[string]string{"name": "compat-mcp"},
			}, false)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			writeNativeMCPResult(t, w, req["id"], map[string]any{
				"tools": []any{map[string]any{
					"name": "read_url", "description": "Read webpage",
					"inputSchema": map[string]any{"type": "object"},
				}},
			}, false)
		}
	}))
	defer mcpSrv.Close()

	store := newNativeMCPConfigStore(t, nativeMCPTestConfig{
		Endpoint:     endpointUsingLocalhost(t, mcpSrv.URL),
		ApprovalMode: "confirm",
		AllowedTools: []string{"read_url"},
	})
	defer store.Close()

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ERDAI_MCP_STDIO_ALLOWLIST", executable)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	stdioCfg, _ := json.Marshal(map[string]any{
		"allowedTools":       []string{"echo"},
		"allowedAuthorities": []string{"admin"},
		"approvalMode":       "admin_only",
		"timeoutSeconds":     5,
	})
	if _, err := store.db.Exec(`
		INSERT INTO mcp_servers (id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json, created_at, updated_at)
		VALUES ('local-stdio-helper', 'Local Stdio Helper', 'stdio', '', ?, ?, 'std_', 1, ?, ?, ?)
	`, executable, `["-test.run=^TestNativeMCPStdioHelperProcess$","--","erdai-mcp-stdio-test-helper"]`, string(stdioCfg), now, now); err != nil {
		t.Fatal(err)
	}

	rt := &AgentRuntime{configStore: store, client: nativeMCPTestHTTPClient(t, mcpSrv)}
	policy, pErr := store.nativeToolPolicy("admin")
	if pErr != nil {
		t.Fatal(pErr)
	}
	defs, routes := rt.discoverCoreMCPToolsWithKind(context.Background(), policy, true, "private", "用 Context7 查下文档")
	if _, ok := routes["docs_read_url"]; !ok {
		t.Fatalf("expected 2024-11-05 HTTP MCP tool docs_read_url discovered, got %+v", routes)
	}
	if _, ok := routes["std_echo"]; !ok {
		t.Fatalf("expected allowlisted stdio MCP tool std_echo discovered, got defs=%d routes=%+v", len(defs), routes)
	}
}

func TestV113UnifiedMCPCapabilityRouterWebReadAndXSearch(t *testing.T) {
	var extCalls atomic.Int32
	extReader := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		method, _ := req["method"].(string)
		switch method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "jina-test")
			writeNativeMCPResult(t, w, req["id"], map[string]any{
				"protocolVersion": "2025-06-18",
				"serverInfo":      map[string]string{"name": "Jina Mock MCP"},
			}, false)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			extCalls.Add(1)
			writeNativeMCPResult(t, w, req["id"], map[string]any{
				"content": []map[string]string{{
					"type": "text",
					"text": "Title: MCP Read Page\n\nRendered via external Jina MCP reader.",
				}},
			}, false)
		}
	}))
	defer extReader.Close()

	fallbackHTMLSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Native Fallback</title></head><body><article><p>Fetched via native MCP fallback.</p></article></body></html>`))
	}))
	defer fallbackHTMLSrv.Close()

	store := newNativeMCPConfigStore(t, nativeMCPTestConfig{
		Endpoint:     endpointUsingLocalhost(t, extReader.URL),
		ApprovalMode: "confirm",
		AllowedTools: []string{"read_url"},
	})
	defer store.Close()

	rt := &AgentRuntime{
		configStore:                  store,
		client:                       nativeMCPTestHTTPClient(t, extReader),
		webFetchAllowLoopbackForTest: true,
	}

	// Verify localMCPHub exposes unified web_search, x_search, rss_read, ops_status tools.
	hub := newLocalMCPHub(store.db)
	hub.bindRuntime(rt)
	hostTools := hub.hostTools()
	toolSet := map[string]bool{}
	for _, item := range hostTools {
		toolSet[item.Name] = true
	}
	for _, want := range []string{"knowledge_search", "task_status", "time_now", "web_read", "web_search", "x_search", "rss_read", "ops_status"} {
		if !toolSet[want] {
			t.Fatalf("expected builtin localMCPHub to expose %s, got %+v", want, toolSet)
		}
	}

	// 1. With external Jina-like MCP enabled, fetch_webpage routes through MCP read_url first.
	resMCP, err := rt.executeFetchWebpageTool(context.Background(), map[string]any{"url": fallbackHTMLSrv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resMCP.Content, "Rendered via external Jina MCP reader.") || !strings.Contains(resMCP.Content, `"via":"mcp:context7-docs:read_url"`) || extCalls.Load() != 1 {
		t.Fatalf("expected fetch_webpage to prefer external MCP read_url, got %s (calls=%d)", resMCP.Content, extCalls.Load())
	}

	// 2. When external MCP is disabled, fetch_webpage seamlessly falls back to builtin MCP host web_read.
	if _, err := store.db.Exec(`UPDATE mcp_servers SET enabled = 0 WHERE id = 'context7-docs'`); err != nil {
		t.Fatal(err)
	}
	resNative, err := rt.executeFetchWebpageTool(context.Background(), map[string]any{"url": fallbackHTMLSrv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resNative.Content, "Fetched via native MCP fallback.") || !strings.Contains(resNative.Content, `"via":"mcp:erdai-local:web_read"`) {
		t.Fatalf("expected fetch_webpage to fall back to builtin mcp:erdai-local:web_read, got %s", resNative.Content)
	}
}

func TestV113StreamToolCallSparseIndexSanitization(t *testing.T) {
	t.Parallel()

	// Simulate an upstream Responses-to-Chat proxy emitting reasoning (index 0) and tool_call at delta.Index = 1.
	sse := strings.Join([]string{
		`data: {"choices":[{"delta":{"reasoning_content":"step thinking"}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_x1","type":"function","function":{"name":"grok_web_search","arguments":"{\"query\":\"OpenAI X\"}"}}]}}]}`,
		`data: [DONE]`,
		``,
	}, "\n\n")

	var completion chatCompletion
	if err := decodeChatCompletionStreamWithContext(context.Background(), strings.NewReader(sse), &completion, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(completion.Choices) != 1 || len(completion.Choices[0].Message.ToolCalls) != 1 {
		t.Fatalf("expected exactly 1 compacted tool call with no empty index-0 hole, got %+v", completion.Choices)
	}
	tc := completion.Choices[0].Message.ToolCalls[0]
	if tc.ID != "call_x1" || tc.Function.Name != "grok_web_search" {
		t.Fatalf("unexpected tool call after compaction: %+v", tc)
	}

	// sanitizeOpenAICompatPayload preserves reasoning_content by default while stripping thought_signature
	// and filling missing tool_calls[].type = "function".
	sanitized := sanitizeOpenAICompatPayload(map[string]any{
		"model": "smallice-gpt-6.2-sol",
		"messages": []map[string]any{{
			"role":              "assistant",
			"content":           "",
			"reasoning_content": "internal thought",
			"thought_signature": "sig-gemini",
			"tool_calls":        []chatToolCall{{ID: "call_1", ThoughtSignature: "sig-tc"}},
		}},
	})
	msgs := sanitized["messages"].([]map[string]any)
	if msgs[0]["reasoning_content"] != "internal thought" {
		t.Fatalf("expected sanitizeOpenAICompatPayload to retain reasoning_content by default")
	}
	if _, hasTS := msgs[0]["thought_signature"]; hasTS {
		t.Fatalf("expected thought_signature stripped")
	}
	if calls := msgs[0]["tool_calls"].([]chatToolCall); calls[0].Type != "function" || calls[0].ThoughtSignature != "" {
		t.Fatalf("expected tool_call Type filled and ThoughtSignature stripped, got %+v", calls[0])
	}

	// On HTTP 400 retry, stripReasoningContentFromPayload cleanly strips reasoning_content.
	stripped, changed := stripReasoningContentFromPayload(sanitized)
	if !changed {
		t.Fatalf("expected stripReasoningContentFromPayload to report changed=true")
	}
	strippedMsgs := stripped["messages"].([]map[string]any)
	if _, hasRC := strippedMsgs[0]["reasoning_content"]; hasRC {
		t.Fatalf("expected reasoning_content stripped for HTTP 400 retry")
	}
}

func TestV113HealthStalenessWindowAndPersistentImageRecovery(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	now := time.Now().UTC()
	sevenMinAgo := now.Add(-7 * time.Minute).Format(time.RFC3339Nano)
	twentyMinAgo := now.Add(-20 * time.Minute).Format(time.RFC3339Nano)

	if _, err := rt.configStore.db.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-img-7m', 'ohlao-img', 'openai_compatible', 'https://example.invalid/v1', 'ERDAI_IMAGE_API_KEY', 60, 1, ?, ?),
		       ('conn-img-20m', 'old-img', 'openai_compatible', 'https://example.invalid/v1', 'ERDAI_IMAGE_API_KEY', 60, 1, ?, ?);
		INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('ep-img-7m', 'ohlao-img', 'gpt-image-2.5', 1, '["image_generation"]', 1, 2, 0.95, 25, 0, 'media', 'grok_generate_image', ?, ?),
		       ('ep-img-20m', 'old-img', 'gpt-image-2.0', 1, '["image_generation"]', 1, 2, 0.90, 20, 0, 'media', 'grok_generate_image', ?, ?);
		INSERT INTO model_health (endpoint_id, healthy, latency_ms, error_rate, consecutive_failures, status_message, checked_at)
		VALUES ('ep-img-7m', 1, 120, 0, 0, '', ?),
		       ('ep-img-20m', 1, 120, 0, 0, '', ?);
	`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
		now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
		now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
		now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
		sevenMinAgo, twentyMinAgo); err != nil {
		t.Fatal(err)
	}
	// Backdate again in case background health probe refreshed ep-img-20m during startup.
	if _, err := rt.configStore.db.Exec(`UPDATE model_health SET checked_at = ? WHERE endpoint_id = 'ep-img-20m'`, twentyMinAgo); err != nil {
		t.Fatal(err)
	}

	route, err := rt.configStore.simulateNativeRoute("image")
	if err != nil {
		t.Fatal(err)
	}
	if route.Selected == nil || route.Selected.Endpoint.ID != "ep-img-7m" {
		t.Fatalf("expected 7m-old image endpoint to remain active inside 15m window, got %+v (rejected=%+v)", route.Selected, route.Rejected)
	}
	rejected20m := false
	for _, rej := range route.Rejected {
		if rej.Endpoint.ID == "ep-img-20m" {
			rejected20m = true
		}
	}
	if !rejected20m {
		t.Fatalf("expected 20m-old image endpoint to be rejected as stale, got rejected=%+v", route.Rejected)
	}

	// Now verify durable image recovery works even when all image endpoints are disabled/stale.
	if _, err := rt.configStore.db.Exec(`UPDATE model_endpoints SET enabled = 0 WHERE capabilities_json LIKE '%image_generation%'`); err != nil {
		t.Fatal(err)
	}
	runID := "run-recover-img-v113"
	nowStr := now.Format(time.RFC3339Nano)
	if _, err := rt.db.Exec(`
		INSERT INTO agent_runs (id, event_id, transport, reply_handle, conversation_ref, sender_ref, persona_id, is_admin, state, created_at, updated_at)
		VALUES (?, ?, 'qq_official', 'rh-1', 'conv-1', 'sender-1', 'doubao', 1, 'running', ?, ?)
	`, runID, "ev-"+runID, nowStr, nowStr); err != nil {
		t.Fatal(err)
	}
	stepID := runID + ":media:image"
	cachedResult := toolResult{
		Content:     `{"ok":true}`,
		Attachments: []agentAttachment{{Kind: "image", Name: "recovered_selfie.png", LocalPath: filepath.Join(t.TempDir(), "recovered_selfie.png"), MimeType: "image/png"}},
	}
	rawCached, _ := json.Marshal(cachedResult)
	cipher, err := rt.encrypt(rawCached)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.db.Exec(`
		INSERT INTO agent_task_steps (id, run_id, step_index, kind, name, status, input_cipher, output_cipher, attempts, created_at, updated_at)
		VALUES (?, ?, 0, 'tool', 'grok_generate_image', 'succeeded', ?, ?, 1, ?, ?)
	`, stepID, runID, cipher, cipher, nowStr, nowStr); err != nil {
		t.Fatal(err)
	}

	reply, genErr := rt.generate(context.Background(), runRecord{
		ID:               runID,
		Transport:        "qq_official",
		ConversationKind: "private",
		ConversationRef:  "conv-1",
		SenderRef:        "sender-1",
		PersonaID:        "doubao",
		IsAdmin:          true,
		IsWake:           true,
	}, "来个自拍")
	if genErr != nil {
		t.Fatalf("expected persisted image recovery without error, got %v", genErr)
	}
	if len(reply.Attachments) != 1 || reply.Attachments[0].Name != "recovered_selfie.png" {
		t.Fatalf("expected recovered image attachment even when route.Selected==nil, got reply=%+v", reply)
	}
}

func TestV113MediaSSEIsolationMaxRetryAndCaptionRouting(t *testing.T) {
	// 1. withoutStreamEventSink and withStreamEventSink(ctx, nil) must suppress parent stream sink.
	var leaked []string
	parentCtx := withStreamEventSink(context.Background(), &streamEventSink{
		OnDelta: func(d string) { leaked = append(leaked, d) },
	})
	if streamEventSinkFromContext(withoutStreamEventSink(parentCtx)) != nil {
		t.Fatalf("expected withoutStreamEventSink to hide parent sink")
	}
	if streamEventSinkFromContext(withStreamEventSink(parentCtx, nil)) != nil {
		t.Fatalf("expected withStreamEventSink(ctx, nil) to hide parent sink")
	}

	// 2. assessMediaQuality with parent SSE sink must not leak JSON chunks even if gateway responds text/event-stream.
	var checkedStreamFlag any
	qaServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		checkedStreamFlag = body["stream"]
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"status\\\":\\\"passed\\\",\\\"identityIssues\\\":[],\\\"constraintIssues\\\":[],\\\"qualityIssues\\\":[]}\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer qaServer.Close()

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.client = qaServer.Client()
	insertTestEndpoint(t, rt.configStore.db, "qa-sse-iso", "vision-test", []string{"vision", "chat"}, "llm", "openai")
	bindTestModelConnection(t, rt.configStore.db, "qa-sse-iso", qaServer.URL)
	run := visualPlanTestRun(t, rt, "qa-sse-isolation")

	artRes := qualityTestArtifact(t, rt, "art.png")
	assessment, qaErr := rt.assessMediaQuality(
		parentCtx,
		run,
		mediaQualityRequest{MediaType: "image", Prompt: "来个自拍", OperationID: "op-sse"},
		artRes,
		mediaQualityPolicy{EndpointID: "qa-sse-iso"},
	)
	if qaErr != nil {
		t.Fatalf("assessMediaQuality failed: %v", qaErr)
	}
	if checkedStreamFlag != false {
		t.Fatalf("expected assessMediaQuality to send stream=false, got %v", checkedStreamFlag)
	}
	if len(leaked) != 0 {
		t.Fatalf("expected zero leaked SSE deltas during visual QA, got %v", leaked)
	}
	if assessment.Status != "unverified" && assessment.Status != "passed" {
		t.Fatalf("unexpected assessment status: %+v", assessment)
	}

	// 3. maxRetryAttempts = 0 prevents double generation when first assessment returns failed.
	failQA := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"status\":\"failed\",\"identityIssues\":[],\"constraintIssues\":[],\"qualityIssues\":[\"blur\"]}"}}]}`))
	}))
	defer failQA.Close()

	rt2 := newIdleRuntime(t)
	defer rt2.Close()
	rt2.client = failQA.Client()
	insertTestEndpoint(t, rt2.configStore.db, "qa-fail", "vision-test", []string{"vision", "chat"}, "llm", "openai")
	bindTestModelConnection(t, rt2.configStore.db, "qa-fail", failQA.URL)
	setTestIntegration(t, rt2.configStore.db, "image_policy", map[string]any{
		"enabled": true, "mediaQualityEndpointId": "qa-fail", "maxRetryAttempts": 0,
	})
	run2 := visualPlanTestRun(t, rt2, "qa-maxretry-0")
	genCount := 0
	res, err := rt2.executeMediaQuality(context.Background(), run2, mediaQualityRequest{MediaType: "image", Prompt: "test", OperationID: "op-mr0"}, func(context.Context, int, string) (toolResult, error) {
		genCount++
		return qualityTestArtifact(t, rt2, "one.png"), nil
	})
	if err != nil {
		t.Fatalf("expected maxRetryAttempts=0 to return first artifact instead of error, got %v", err)
	}
	if genCount != 1 || len(res.Attachments) != 1 || res.Attachments[0].Name != "one.png" {
		t.Fatalf("expected exactly 1 generation when maxRetryAttempts=0, got genCount=%d res=%+v", genCount, res)
	}

	// 4. Non-chat endpoints (e.g. cohere_rerank) are excluded AND SetMaxOpenConns(1) must never deadlock.
	rt3 := newIdleRuntime(t)
	defer rt3.Close()
	rt3.configStore.db.SetMaxOpenConns(1)
	t.Setenv("ERDAI_MODEL_API_KEY", "sk-v113-caption-test") //gitleaks:allow Synthetic unit test fixture
	if _, err := rt3.configStore.db.Exec(`
		UPDATE model_endpoints SET enabled = 0;
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-rerank-only', 'local-rerank', 'cohere_rerank', 'https://rerank.example.invalid/v1', 'ERDAI_MODEL_API_KEY', 10, 1, 'now', 'now'),
		       ('conn-chat-cap', 'example-chat', 'openai_chat_completion', 'https://api.example.com/v1', 'ERDAI_MODEL_API_KEY', 15, 1, 'now', 'now');
		INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('rerank-low-prio', 'local-rerank', 'rerank-v1', 1, '["rerank"]', 0, 0, 0.9, 1, 0, 'llm', '', 'now', 'now'),
		       ('chat-high-prio', 'example-chat', 'gpt-test-fast', 1, '["chat"]', 1, 2, 0.95, 45, 0, 'llm', '', 'now', 'now');
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES ('rerank-low-prio', 'conn-rerank-only', 'now'),
		       ('chat-high-prio', 'conn-chat-cap', 'now');
	`); err != nil {
		t.Fatal(err)
	}
	captionCtx, captionCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer captionCancel()
	targets := rt3.contextualMediaCaptionTargets(captionCtx)
	if len(targets) != 1 || targets[0].EndpointID != "chat-high-prio" {
		t.Fatalf("expected only chat-high-prio without SQLite deadlock under MaxOpenConns(1), got %+v", targets)
	}
}

func TestV113TrainedRouterUnlocksNativeToolCallingWithoutKeywordPatch(t *testing.T) {
	queries := []string{
		"@豆包 给我整理最近3天最前沿的AI产业链上相关咨询，我判别下",
		"@豆包 最近算力上下游和存储芯片圈有什么新变数，帮我把把关",
	}
	for _, msg := range queries {
		if explicitWebSearchIntent(msg) {
			t.Fatalf("expected explicitWebSearchIntent=false (zero keyword patch reliance) for %q", msg)
		}
		if lane := inferNativeLane(msg, false, false); lane != "chat" {
			t.Fatalf("expected inferNativeLane=chat before trained router lift for %q, got %q", msg, lane)
		}
	}

	var toolCallsObserved atomic.Int32
	var seenSearchToolOnTask atomic.Bool
	var seenSearchToolOnChitchat atomic.Bool
	var llmSteps atomic.Int32

	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/route":
			var req struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if strings.Contains(req.Text, "夜宵") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"label":      "chitchat_noise",
					"confidence": 0.88,
					"scores":     map[string]float64{"chitchat_noise": 0.88, "general_qa_tech": 0.04},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"label":      "general_qa_tech",
				"confidence": 0.85,
				"scores":     map[string]float64{"general_qa_tech": 0.85, "chitchat_noise": 0.03},
			})
		case "/v1/guard":
			_ = json.NewEncoder(w).Encode(map[string]any{"label": "human_natural", "confidence": 0.96})
		default:
			http.NotFound(w, r)
		}
	}))
	defer sidecar.Close()

	providerSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/responses":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"12月6日：AI产业链近期主要关注算力芯片出货预期与海力士存储研发新布局，注意核心词是算力与存储。","annotations":[{"type":"url_citation","title":"Industry Digest","url":"https://example.com/ai-chain"}]}]}]}`))
		case "/v1/chat/completions":
			var body struct {
				Messages []map[string]any `json:"messages"`
				Tools    []map[string]any `json:"tools"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			hasSearch := false
			for _, item := range body.Tools {
				if fn, _ := item["function"].(map[string]any); stringValue(fn["name"]) == "grok_web_search" {
					hasSearch = true
					break
				}
			}
			// Detect whether this turn is the chitchat control or task turn.
			isChitchatTurn := false
			hasToolMsg := false
			for _, m := range body.Messages {
				if stringValue(m["role"]) == "tool" {
					hasToolMsg = true
				}
				if strings.Contains(stringValue(m["content"]), "今晚吃啥夜宵") {
					isChitchatTurn = true
				}
			}
			w.Header().Set("Content-Type", "application/json")
			if isChitchatTurn {
				seenSearchToolOnChitchat.Store(hasSearch)
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"来碗热乎夜宵拌面最省事！"}}]}`))
				return
			}
			if hasSearch {
				seenSearchToolOnTask.Store(true)
			}
			if !hasToolMsg && llmSteps.Add(1) == 1 && hasSearch {
				toolCallsObserved.Add(1)
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_router_1","type":"function","function":{"name":"grok_web_search","arguments":"{\"query\":\"AI产业链 算力 存储芯片 2026年12月\"}"}}]}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"这波12月6日刚传出来的算力与存储链新动向，关键盯住上游产能与现金流预期，别光看概念炒作。"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer providerSrv.Close()

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.client = providerSrv.Client()
	t.Setenv("ERDAI_PATCH_SIDECAR_URL", sidecar.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")
	t.Setenv("ERDAI_MODEL_API_KEY", "sk-v113-llm-test")
	t.Setenv("ERDAI_GROK_PAID_API_KEY", "sk-v113-grok-test")

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`
		UPDATE model_endpoints SET enabled = 0;
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-llm-router-test', 'test-llm', 'openai_chat_completion', ?, 'ERDAI_MODEL_API_KEY', 30, 1, ?, ?),
		       ('connection-grok-responses-search', 'grok-paid', 'xai_responses', ?, 'ERDAI_GROK_PAID_API_KEY', 50, 1, ?, ?);
		INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('ep-router-llm', 'test-llm', 'gpt-test', 1, '["chat","tool_calling","reasoning"]', 1, 2, 0.95, 50, 128000, 'llm', '', ?, ?);
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES ('ep-router-llm', 'conn-llm-router-test', ?);
		INSERT INTO model_health (endpoint_id, healthy, latency_ms, error_rate, consecutive_failures, status_message, checked_at)
		VALUES ('ep-router-llm', 1, 50, 0, 0, '', ?);
	`, providerSrv.URL+"/v1", nowStr, nowStr, providerSrv.URL+"/v1", nowStr, nowStr, nowStr, nowStr, nowStr, nowStr); err != nil {
		t.Fatal(err)
	}
	setTestIntegration(t, rt.configStore.db, "provider_policy", map[string]any{
		"apiBase": providerSrv.URL + "/v1", "providerId": "test-llm", "defaultModel": "gpt-test",
	})
	setTestIntegration(t, rt.configStore.db, "companion_policy", map[string]any{
		"enabled": true, "chatModel": "ep-router-llm", "taskModel": "ep-router-llm",
	})

	// 1. Out-of-keyword-list query as non-admin group member -> trained router unlocks grok_web_search -> LLM calls it autonomously.
	taskReply, err := rt.generate(context.Background(), runRecord{
		ID: "run-router-task", ConversationKind: "group", ConversationRef: "grp-1",
		SenderRef: "member-1", PersonaID: "doubao", IsAdmin: false, IsWake: true,
	}, queries[1])
	if err != nil {
		t.Fatalf("expected non-admin group task via trained router to succeed, got %v", err)
	}
	if !seenSearchToolOnTask.Load() || toolCallsObserved.Load() != 1 {
		t.Fatalf("expected trained router to expose grok_web_search and trigger native tool call, seen=%v calls=%d",
			seenSearchToolOnTask.Load(), toolCallsObserved.Load())
	}
	if !strings.Contains(taskReply.Text, "算力") {
		t.Fatalf("expected reply to incorporate searched industry facts, got %q", taskReply.Text)
	}

	// 2. Chitchat control -> router classifies chitchat_noise -> grok_web_search stays hidden from tools.
	if _, err := rt.generate(context.Background(), runRecord{
		ID: "run-router-chat", ConversationKind: "group", ConversationRef: "grp-1",
		SenderRef: "member-1", PersonaID: "doubao", IsAdmin: false, IsWake: true,
	}, "今晚吃啥夜宵哈哈"); err != nil {
		t.Fatalf("expected chitchat turn to succeed, got %v", err)
	}
	if seenSearchToolOnChitchat.Load() {
		t.Fatalf("expected chitchat_noise route NOT to expose grok_web_search in group chat")
	}
}
