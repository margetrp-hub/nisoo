package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeSearchAttemptTimeoutReservesFallbackBudget(t *testing.T) {
	local := xaiSearchConnection{providerConnectionConfig: providerConnectionConfig{
		ID: "connection-local", APIBase: "http://erdai-embedding:8000/v1",
	}}
	paid := xaiSearchConnection{providerConnectionConfig: providerConnectionConfig{
		ID: "connection-paid", APIBase: "https://fast.example/v1",
	}}
	paidCustom := xaiSearchConnection{providerConnectionConfig: providerConnectionConfig{
		ID: "connection-paid-custom", APIBase: "https://fast.example/v1", TimeoutSeconds: 50,
	}}
	paidCapped := xaiSearchConnection{providerConnectionConfig: providerConnectionConfig{
		ID: "connection-paid-capped", APIBase: "https://fast.example/v1", TimeoutSeconds: 120,
	}}
	if got := nativeSearchAttemptTimeout(local, 30*time.Second); got != 4*time.Second {
		t.Fatalf("local attempt = %s", got)
	}
	if got := nativeSearchAttemptTimeout(paid, 30*time.Second); got != 10*time.Second {
		t.Fatalf("paid attempt = %s", got)
	}
	if got := nativeSearchAttemptTimeout(paid, 4*time.Second); got != 4*time.Second {
		t.Fatalf("remaining budget = %s", got)
	}
	if got := nativeSearchAttemptTimeout(paidCustom, 60*time.Second); got != 50*time.Second {
		t.Fatalf("paid custom attempt = %s", got)
	}
	if got := nativeSearchAttemptTimeout(paidCapped, 70*time.Second); got != 60*time.Second {
		t.Fatalf("paid capped attempt = %s", got)
	}
}

func TestNativeSearchFailsOverAcrossEnabledConnections(t *testing.T) {
	var firstCalls, secondCalls atomic.Int32
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/first/responses":
			firstCalls.Add(1)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		case "/second/responses":
			secondCalls.Add(1)
			var request map[string]any
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			if stream, ok := request["stream"].(bool); !ok || !stream {
				t.Fatalf("native search stream = %v", request["stream"])
			}
			if gotModel, _ := request["model"].(string); gotModel != "grok-4.6-custom" {
				t.Fatalf("native search model = %q, want grok-4.6-custom", gotModel)
			}
			writeJSON(w, http.StatusOK, map[string]any{"output": []any{map[string]any{
				"type": "message", "content": []any{map[string]any{"type": "output_text", "text": "北京天气今天晴朗。"}},
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer service.Close()

	configPath, db := newTestCoreConfig(t)
	setTestIntegration(t, db, "grok_policy", map[string]any{
		"enabled": true, "searchConnectionIds": []string{"search-first", "search-second"},
		"searchConnectionModels": map[string]string{"search-second": "grok-4.6-custom"},
		"searchModel":            "grok-4.5", "searchSummaryMaxChars": 120,
	})
	for _, row := range []struct{ id, base, key string }{
		{"search-first", service.URL + "/first", "ERDAI_TEST_SEARCH_FIRST"},
		{"search-second", service.URL + "/second", "ERDAI_TEST_SEARCH_SECOND"},
	} {
		if _, err := db.Exec(`INSERT INTO provider_connections
			(id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
			VALUES (?, ?, 'xai_responses', ?, ?, 2, 1, '2026-08-09T00:00:00Z', '2026-08-09T00:00:00Z')`, row.id, row.id, row.base, row.key); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	t.Setenv("ERDAI_TEST_SEARCH_FIRST", "first-key")
	t.Setenv("ERDAI_TEST_SEARCH_SECOND", "second-key")

	runtime, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath: filepath.Join(t.TempDir(), "runtime.sqlite3"), ConfigDatabasePath: configPath,
		AdminToken: "admin-test-token", RuntimeToken: testRuntimeToken,
		ModelAPIKey: "model-test-key", GrokAPIKey: "grok-test-key",
		EncryptionKey: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)),
		HTTPClient:    service.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	text, _, handled, err := runtime.grokNativeResearchForRun(context.Background(), nil, "北京天气", "保持简短。")
	if err != nil || !handled || text != "北京天气今天晴朗。" {
		t.Fatalf("search failover = %q handled=%v err=%v", text, handled, err)
	}
	if firstCalls.Load() != 1 || secondCalls.Load() != 1 {
		t.Fatalf("search calls first=%d second=%d", firstCalls.Load(), secondCalls.Load())
	}
}

func TestNativeSearchPrefersGrokWithXSearchFallbackAndSkipsUnverifiedSummary(t *testing.T) {
	var order []string
	var grokCalls atomic.Int32
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		switch r.URL.Path {
		case "/grok/responses":
			attempt := grokCalls.Add(1)
			order = append(order, "grok")
			rawTools, _ := json.Marshal(req["tools"])
			if attempt == 1 {
				if !bytes.Contains(rawTools, []byte(`"x_search"`)) {
					t.Fatalf("expected x_search tool on first grok attempt, got %s", rawTools)
				}
				http.Error(w, `{"error":"unsupported tool x_search"}`, http.StatusBadRequest)
				return
			}
			if bytes.Contains(rawTools, []byte(`"x_search"`)) {
				t.Fatalf("expected fallback without x_search on retry, got %s", rawTools)
			}
			writeJSON(w, http.StatusOK, map[string]any{"output": []any{map[string]any{
				"type": "message", "content": []any{map[string]any{"type": "output_text", "text": "这周姐没找到能核实还可领的 AI 羊毛帖。"}},
			}}})
		case "/backup/responses":
			order = append(order, "backup")
			writeJSON(w, http.StatusOK, map[string]any{"output": []any{map[string]any{
				"type": "message", "content": []any{map[string]any{"type": "output_text", "text": "X 上最新 AI 羊毛：OpenRouter 开放新免费模型额度，硅基流动送体验金。"}},
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer service.Close()

	configPath, db := newTestCoreConfig(t)
	setTestIntegration(t, db, "grok_policy", map[string]any{
		"enabled":                true,
		"searchConnectionIds":    []string{"connection-ohlao-responses-search", "connection-grok-responses-search"},
		"searchConnectionModels": map[string]string{"connection-grok-responses-search": "grok-4.6", "connection-ohlao-responses-search": "gpt-6.1-sol"},
		"searchModel":            "gpt-6.1-sol",
		"searchSummaryMaxChars":  180,
	})
	for _, row := range []struct{ id, provider, base, key string }{
		{"connection-ohlao-responses-search", "ohlao-responses", service.URL + "/backup", "ERDAI_TEST_BACKUP_SEARCH"},
		{"connection-grok-responses-search", "grok-responses", service.URL + "/grok", "ERDAI_TEST_GROK_SEARCH"},
	} {
		if _, err := db.Exec(`INSERT OR REPLACE INTO provider_connections
			(id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
			VALUES (?, ?, 'xai_responses', ?, ?, 5, 1, '2026-08-09T00:00:00Z', '2026-08-09T00:00:00Z')`, row.id, row.provider, row.base, row.key); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	t.Setenv("ERDAI_TEST_BACKUP_SEARCH", "backup-key")
	t.Setenv("ERDAI_TEST_GROK_SEARCH", "grok-key")

	runtime, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       filepath.Join(t.TempDir(), "runtime.sqlite3"),
		ConfigDatabasePath: configPath,
		AdminToken:         "admin-test-token",
		RuntimeToken:       testRuntimeToken,
		ModelAPIKey:        "model-test-key",
		GrokAPIKey:         "grok-test-key",
		EncryptionKey:      base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)),
		HTTPClient:         service.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	text, _, handled, err := runtime.grokNativeResearchForRun(context.Background(), nil, "帮我找一下x上最新的ai羊毛分享出来", "")
	if err != nil || !handled {
		t.Fatalf("expected X search failover to succeed, handled=%v err=%v", handled, err)
	}
	if !bytes.Contains([]byte(text), []byte("OpenRouter")) {
		t.Fatalf("expected backup verified result after unverified summary, got %q", text)
	}
	if len(order) != 3 || order[0] != "grok" || order[1] != "grok" || order[2] != "backup" {
		t.Fatalf("expected grok x_search -> grok web_search -> backup order, got %v", order)
	}
}

func TestSearchSummaryUsesNativeGoogleGeminiAndFailsOverOn429(t *testing.T) {
	t.Setenv("ERDAI_GEMINI_SEARCH_K1", "gem-search-key-1")
	t.Setenv("ERDAI_GEMINI_SEARCH_K2", "gem-search-key-2")
	t.Setenv("ERDAI_GEMINI_SEARCH_K3", "gem-search-key-3")

	var mu sync.Mutex
	var geminiPaths []string
	var geminiKeys []string
	var sawOpenAICompat bool

	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
<item><title>Golang 1.24 新特性发布</title><link>https://news.google.com/articles/go124</link><description>Golang 1.24 带来了泛型类型别名与性能改进。</description><pubDate>Tue, 11 Feb 2025 09:00:00 GMT</pubDate></item>
</channel></rss>`))
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			mu.Lock()
			sawOpenAICompat = true
			mu.Unlock()
			http.Error(w, `{"error":"must not hit /chat/completions"}`, http.StatusNotFound)
		default:
			mu.Lock()
			geminiPaths = append(geminiPaths, r.URL.Path)
			geminiKeys = append(geminiKeys, r.Header.Get("x-goog-api-key"))
			attempt := len(geminiKeys)
			mu.Unlock()
			if attempt <= 2 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"code":429,"message":"quota exceeded"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"Golang 1.24 新特性包括泛型类型别名、运行期性能优化与标准库增强，已于 2025 年 2 月正式发布。"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":25,"candidatesTokenCount":18,"totalTokenCount":43}}`))
		}
	}))
	defer service.Close()

	configPath, db := newTestCoreConfig(t)
	now := "2026-12-04T00:00:00Z"
	for i := 1; i <= 3; i++ {
		connID := "conn-gemini-search-k" + string(rune('0'+i))
		provID := "google-search-k" + string(rune('0'+i))
		credRef := "ERDAI_GEMINI_SEARCH_K" + string(rune('0'+i))
		if _, err := db.Exec(`INSERT INTO provider_connections
			(id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
			VALUES (?, ?, 'google_gemini', ?, ?, 10, 1, ?, ?)`,
			connID, provID, service.URL+"/v1beta", credRef, now, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO model_endpoints
		(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million,
		 quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('gemini-3.5-flash-k1', 'google-search-k1', 'gemini-3.5-flash', 1, '["chat","vision"]', 0, 0, 0.9, 10, 1000000, 'llm', '', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES ('gemini-3.5-flash-k1', 'conn-gemini-search-k1', ?)`, now); err != nil {
		t.Fatal(err)
	}
	setTestIntegration(t, db, "search_policy", map[string]any{
		"enabled":                 true,
		"searchSummaryEndpointId": "gemini-3.5-flash-k1",
		"searchSummaryMaxChars":   300,
	})
	_ = db.Close()

	runtime, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath: filepath.Join(t.TempDir(), "runtime.sqlite3"), ConfigDatabasePath: configPath,
		AdminToken: "admin-test-token", RuntimeToken: testRuntimeToken,
		ModelAPIKey: "model-test-key", GrokAPIKey: "",
		EncryptionKey: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)),
		SearchBaseURL: service.URL + "/search?format=rss",
		HTTPClient:    service.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	text, sources, err := runtime.grokResearchForRunWithPrompt(context.Background(), nil, "Golang 1.24 新特性", "")
	if err != nil {
		t.Fatalf("grokResearchForRunWithPrompt failed: %v", err)
	}
	if sawOpenAICompat {
		t.Fatal("google_gemini summary unexpectedly called /chat/completions")
	}
	if !strings.Contains(text, "Golang 1.24") || len(sources) == 0 {
		t.Fatalf("unexpected search summary result: text=%q sources=%+v", text, sources)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(geminiKeys) != 3 {
		t.Fatalf("expected 3 gemini summary attempts (2 x 429 + 1 success), got %v", geminiKeys)
	}
	for _, p := range geminiPaths {
		if p != "/v1beta/models/gemini-3.5-flash:generateContent" {
			t.Fatalf("unexpected gemini summary path %q", p)
		}
	}
	unique := map[string]bool{}
	for _, k := range geminiKeys {
		unique[k] = true
	}
	if len(unique) != 3 {
		t.Fatalf("expected 3 unique gemini keys tried on 429 failover, got %v", geminiKeys)
	}
}
