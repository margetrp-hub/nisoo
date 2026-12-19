package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUnifiedCredentialBlocksSensitiveKeysAcrossAllPaths(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	blocked := []string{
		"ERDAI_ADMIN_TOKEN",
		"ERDAI_RUN_ENCRYPTION_KEY",
		"ERDAI_MCP_SERVER_TOKEN",
		"ERDAI_OPS_NOTIFY_TOKEN",
		"ERDAI_CENTRAL_POINTS_TOKEN",
		"ERDAI_MANAGED_CREDENTIALS_FILE",
		"ERDAI_DATABASE_PATH",
	}
	for _, key := range blocked {
		t.Setenv(key, "secret-value-"+key)
		if managedCredentialNameAllowed(key) {
			t.Fatalf("managedCredentialNameAllowed unexpectedly accepted %s", key)
		}
		if validRuntimeCredentialReference(key) {
			t.Fatalf("validRuntimeCredentialReference unexpectedly accepted %s", key)
		}
		if validNativeMCPEnvironmentReference(key) {
			t.Fatalf("validNativeMCPEnvironmentReference unexpectedly accepted %s", key)
		}
		if got := rt.providerCredential(key); got != "" {
			t.Fatalf("providerCredential leaked blocked key %s", key)
		}
		if got := rt.grokCredential(key); got != "" {
			t.Fatalf("grokCredential leaked blocked key %s", key)
		}
		if got := resolvePlatformCredential(mgmtPlatform{CredentialRefs: map[string]any{"bot_token": key}}, "bot_token"); got != "" {
			t.Fatalf("resolvePlatformCredential leaked blocked key %s", key)
		}
	}

	if !validRuntimeCredentialReference("OPENAI_API_KEY") {
		t.Fatal("expected OPENAI_API_KEY to be accepted by unified validRuntimeCredentialReference")
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO mcp_servers (id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json, created_at, updated_at)
		VALUES ('mcp-scan-test', 'Scan Test', 'streamable_http', 'https://mcp.example/mcp', '', '[]', 'scan', 1, '{"secretRef":"ERDAI_MCP_TEST_SECRET","envHeaderRefs":{"X-Key":"ERDAI_MCP_HEADER_KEY"}}', ?, ?)
	`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT OR REPLACE INTO integration_settings (id, config_json, updated_at)
		VALUES ('grok_policy', '{"enabled":true,"ttsCredentialRef":"ERDAI_TTS_CUSTOM_KEY"}', ?)
	`, now); err != nil {
		t.Fatal(err)
	}

	names := rt.managedCredentialNames()
	for _, expected := range []string{"ERDAI_MCP_TEST_SECRET", "ERDAI_MCP_HEADER_KEY", "ERDAI_TTS_CUSTOM_KEY", "ERDAI_GROK_PAID_API_KEY", "ERDAI_VOICE_API_KEY"} {
		if !slices.Contains(names, expected) {
			t.Fatalf("managedCredentialNames missing %s in %v", expected, names)
		}
	}
}

func TestNeutralToolAliasesAndCitationStrip(t *testing.T) {
	pairs := [][2]string{
		{"core:grok_web_search", "web_search"},
		{"web_search", "web_search"},
		{"core:grok_generate_image", "generate_image"},
		{"generate_image", "generate_image"},
		{"core:grok_generate_video", "generate_video"},
		{"generate_video", "generate_video"},
	}
	for _, pair := range pairs {
		if got := canonicalToolAdapter(pair[0]); got != pair[1] {
			t.Fatalf("canonicalToolAdapter(%q) = %q, want %q", pair[0], got, pair[1])
		}
	}

	cleaned := stripModelPrivateCiteTokens("今天有两条AI新闻。\ue200cite\ue202turn0search0\ue201")
	if cleaned != "今天有两条AI新闻。" {
		t.Fatalf("stripModelPrivateCiteTokens = %q", cleaned)
	}

	rt := newIdleRuntime(t)
	defer rt.Close()
	searchSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"OpenAI 今日发布统一工具测试新闻。\"}\n\n"))
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"OpenAI 今日发布统一工具测试新闻。\"}]}]}}\n\n"))
	}))
	defer searchSrv.Close()
	rt.client = searchSrv.Client()
	t.Setenv("ERDAI_NEUTRAL_SEARCH_KEY", "sk-neutral-test")

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`DELETE FROM provider_connections WHERE protocol = 'xai_responses'`); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-neutral-search', 'xai', 'xai_responses', ?, 'ERDAI_NEUTRAL_SEARCH_KEY', 10, 1, ?, ?)
	`, searchSrv.URL, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT OR REPLACE INTO integration_settings (id, config_json, updated_at)
		VALUES ('grok_policy', '{"enabled":true,"searchConnectionId":"conn-neutral-search"}', ?)
	`, now); err != nil {
		t.Fatal(err)
	}

	policy := runtimeToolPolicy{
		Authority: "admin",
		Tools: []runtimeTool{{
			ID:             "grok-web-search",
			Name:           "grok_web_search",
			AdapterRef:     "core:grok_web_search",
			ApprovalMode:   "auto",
			TimeoutSeconds: 10,
			InputSchema:    map[string]any{"type": "object"},
		}},
	}
	call := chatToolCall{}
	call.ID = "call_neutral_1"
	call.Function.Name = "web_search"
	call.Function.Arguments = `{"query":"OpenAI 最新测试新闻"}`

	res := rt.executeToolCall(context.Background(), runRecord{ID: "run-neutral", IsAdmin: true}, "帮我搜索 OpenAI", policy, nil, call)
	if !strings.Contains(res.Content, `"ok":true`) || !strings.Contains(res.Content, "统一工具测试新闻") {
		t.Fatalf("expected neutral web_search alias to execute grok_web_search cleanly, got: %s", res.Content)
	}
}

func TestUnifiedPolicyFallbackAndOverride(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`
		INSERT OR REPLACE INTO integration_settings (id, config_json, updated_at)
		VALUES ('grok_policy', '{"enabled":true,"searchModel":"grok-4.5","searchSummaryMaxChars":400,"ttsEnabled":true,"ttsEngine":"edge","ttsVoiceId":"eve"}', ?)
	`, now); err != nil {
		t.Fatal(err)
	}

	sp, err := rt.loadSearchPolicy(context.Background())
	if err != nil || !sp.Enabled || sp.SearchModel != "grok-4.5" || sp.SearchSummaryMaxChars != 400 {
		t.Fatalf("unexpected fallback search policy: %+v err=%v", sp, err)
	}
	vp, err := rt.loadVoicePolicy(context.Background())
	if err != nil || !vp.Enabled || vp.Engine != "edge" || vp.VoiceID != "eve" {
		t.Fatalf("unexpected fallback voice policy: %+v err=%v", vp, err)
	}

	if _, err := rt.configStore.db.Exec(`
		INSERT OR REPLACE INTO integration_settings (id, config_json, updated_at)
		VALUES
		('search_policy', '{"searchModel":"gpt-6.1-sol","searchSummaryMaxChars":600}', ?),
		('voice_policy', '{"ttsEngine":"gemini","ttsVoiceId":"Aoede"}', ?)
	`, now, now); err != nil {
		t.Fatal(err)
	}

	sp, err = rt.loadSearchPolicy(context.Background())
	if err != nil || !sp.Enabled || sp.SearchModel != "gpt-6.1-sol" || sp.SearchSummaryMaxChars != 600 {
		t.Fatalf("unexpected overridden search policy: %+v err=%v", sp, err)
	}
	vp, err = rt.loadVoicePolicy(context.Background())
	if err != nil || !vp.Enabled || vp.Engine != "gemini" || vp.VoiceID != "Aoede" {
		t.Fatalf("unexpected overridden voice policy: %+v err=%v", vp, err)
	}
}

func TestNotificationRouterWebhookAndSSRFGuard(t *testing.T) {
	var received map[string]any
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&received)
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	rt := newIdleRuntime(t)
	defer rt.Close()
	t.Setenv("ERDAI_OPS_NOTIFY_TOKEN", "ops-notify-secret-token-123456")

	// 1. SSRF protection blocks loopback / metadata when loopback test override is off.
	for _, blockedURL := range []string{"http://127.0.0.1:8080/hook", "http://169.254.169.254/latest"} {
		body, _ := json.Marshal(map[string]any{
			"channel": "webhook",
			"target":  blockedURL,
			"title":   "SSRF Test",
			"body":    "should fail",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ops/notify", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer ops-notify-secret-token-123456")
		rec := httptest.NewRecorder()
		rt.handleOpsNotify(rec, req)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "blocked_webhook_url") {
			t.Fatalf("expected 400 blocked_webhook_url for %s, got %d: %s", blockedURL, rec.Code, rec.Body.String())
		}
	}

	// 2. When loopback override is enabled for test server, /api/v1/ops/notify delivers JSON cleanly.
	rt.webFetchAllowLoopbackForTest = true
	body, _ := json.Marshal(map[string]any{
		"channel":  "webhook",
		"target":   hookSrv.URL,
		"severity": "critical",
		"title":    "磁盘预警",
		"body":     "使用率 92%",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ops/notify", bytes.NewReader(body))
	req.Header.Set("X-Ops-Notify-Token", "ops-notify-secret-token-123456")
	rec := httptest.NewRecorder()
	rt.handleOpsNotify(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"channel":"webhook"`) {
		t.Fatalf("expected 200 webhook notify, got %d: %s", rec.Code, rec.Body.String())
	}
	if received["title"] != "磁盘预警" || received["severity"] != "critical" {
		t.Fatalf("unexpected webhook payload: %+v", received)
	}
}

func TestSingleDatabasePathEnvFallback(t *testing.T) {
	t.Setenv("ERDAI_DATABASE_PATH", "/custom/unified.sqlite3")
	t.Setenv("ERDAI_RUNTIME_DATABASE", "")
	t.Setenv("ERDAI_CONFIG_DATABASE", "")
	rtDB, cfgDB := resolveDatabasePaths()
	if rtDB != "/custom/unified.sqlite3" || cfgDB != "/custom/unified.sqlite3" {
		t.Fatalf("unexpected unified db paths: runtime=%q config=%q", rtDB, cfgDB)
	}

	t.Setenv("ERDAI_CONFIG_DATABASE", "/custom/cfg.sqlite3")
	rtDB, cfgDB = resolveDatabasePaths()
	if rtDB != "/custom/unified.sqlite3" || cfgDB != "/custom/cfg.sqlite3" {
		t.Fatalf("unexpected overridden db paths: runtime=%q config=%q", rtDB, cfgDB)
	}
}
