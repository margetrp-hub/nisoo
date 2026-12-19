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
	"testing"
)

func TestHumanizeSearchReplyRemovesReportOpeners(t *testing.T) {
	t.Parallel()
	for _, input := range []string{
		"目前能确认的是：OpenAI 在本周发布了更新。",
		"资料显示：这个项目由社区维护。",
		"根据搜索结果，价格已经调整。",
	} {
		got := humanizeSearchReply(input)
		if strings.Contains(got, "资料显示") || strings.Contains(got, "搜索结果") || strings.Contains(got, "目前能确认") {
			t.Fatalf("search report opener remained: %q -> %q", input, got)
		}
	}
}

func TestCleanSearchTextStripsScriptAndStyle(t *testing.T) {
	t.Parallel()
	raw := `<html><head><style>body{color:red}</style><script>var x = 1; alert("hi");</script></head><body><p>OpenAI &amp; Anthropic 更新</p></body></html>`
	got := cleanSearchText(raw)
	if strings.Contains(got, "color:red") || strings.Contains(got, "alert") {
		t.Fatalf("script/style leaked: %q", got)
	}
	if got != "OpenAI & Anthropic 更新" {
		t.Fatalf("cleanSearchText = %q", got)
	}
}

func TestSearchSummaryEndpointUsesEndpointModelAndReturnsSources(t *testing.T) {
	var seenModel string
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><item><title>OpenAI GPT-6.2 usage limit news</title><link>https://news.google.com/rss/articles/1</link><description>OpenAI adjusted GPT-6.2 usage accounting in Nov 2026.</description><pubDate>Thu, 26 Nov 2026 08:00:00 GMT</pubDate></item></channel></rss>`))
		case "/summary/chat/completions":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			seenModel, _ = body["model"].(string)
			writeJSON(w, http.StatusOK, map[string]any{
				"choices": []any{map[string]any{"message": map[string]string{
					"content": "11月26日OpenAI调整了GPT-6.2用量计费统计，触发部分付费用户额度消耗加快。",
				}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer service.Close()

	configPath, db := newTestCoreConfig(t)
	insertTestEndpoint(t, db, "summary-gpt61", "gpt-6.1-sol", []string{"chat"}, "llm", "openai_chat_completion")
	bindTestModelConnection(t, db, "summary-gpt61", service.URL+"/summary")
	setTestIntegration(t, db, "grok_policy", map[string]any{
		"enabled":                 true,
		"searchModel":             "grok-4.6",
		"searchSummaryEndpointId": "summary-gpt61",
		"searchSummaryMaxChars":   450,
	})
	_ = db.Close()
	t.Setenv("ERDAI_MODEL_API_KEY", "model-test-key")

	runtime, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       filepath.Join(t.TempDir(), "runtime.sqlite3"),
		ConfigDatabasePath: configPath,
		AdminToken:         "admin-test-token",
		RuntimeToken:       testRuntimeToken,
		ModelAPIKey:        "model-test-key",
		EncryptionKey:      base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)),
		SearchBaseURL:      service.URL + "/search?format=rss",
		HTTPClient:         service.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	run := seedSearchRun(t, runtime, "run-summary-test")
	res, err := runtime.grokSearchForRun(context.Background(), run, "OpenAI GPT-6.2 news")
	if err != nil {
		t.Fatalf("grokSearchForRun failed: %v", err)
	}
	if seenModel != "gpt-6.1-sol" {
		t.Fatalf("summary model = %q, want gpt-6.1-sol", seenModel)
	}
	var payload struct {
		OK      bool                `json:"ok"`
		Result  string              `json:"result"`
		Sources []map[string]string `json:"sources"`
	}
	if err := json.Unmarshal([]byte(res.Content), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.OK || !strings.Contains(payload.Result, "OpenAI") || len(payload.Sources) != 1 || payload.Sources[0]["published"] == "" {
		t.Fatalf("unexpected tool payload: %+v", payload)
	}
}

func TestGrokSearchForRunAllowsEphemeralMobileRun(t *testing.T) {
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><item><title>OpenAI Anthropic Gemini update</title><link>https://news.google.com/rss/articles/2</link><description>Latest November update.</description><pubDate>Mon, 30 Nov 2026 04:00:00 GMT</pubDate></item></channel></rss>`))
		case "/summary/chat/completions":
			writeJSON(w, http.StatusOK, map[string]any{
				"choices": []any{map[string]any{"message": map[string]string{
					"content": "11月底OpenAI、Anthropic与Gemini均有新动作。",
				}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer service.Close()

	configPath, db := newTestCoreConfig(t)
	insertTestEndpoint(t, db, "summary-gpt61", "gpt-6.1-sol", []string{"chat"}, "llm", "openai_chat_completion")
	bindTestModelConnection(t, db, "summary-gpt61", service.URL+"/summary")
	setTestIntegration(t, db, "grok_policy", map[string]any{
		"enabled":                 true,
		"searchModel":             "gpt-6.1-sol",
		"searchSummaryEndpointId": "summary-gpt61",
		"searchSummaryMaxChars":   450,
	})
	_ = db.Close()
	t.Setenv("ERDAI_MODEL_API_KEY", "model-test-key")

	runtime, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       filepath.Join(t.TempDir(), "runtime.sqlite3"),
		ConfigDatabasePath: configPath,
		AdminToken:         "admin-test-token",
		RuntimeToken:       testRuntimeToken,
		ModelAPIKey:        "model-test-key",
		EncryptionKey:      base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{6}, 32)),
		SearchBaseURL:      service.URL + "/search?format=rss",
		HTTPClient:         service.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	// mob_* mobile gateway runs do not pre-insert agent_runs; search must still succeed without FK error.
	res, err := runtime.grokSearchForRun(context.Background(), runRecord{ID: "mob_ephemeral_test"}, "OpenAI Anthropic Gemini")
	if err != nil {
		t.Fatalf("grokSearchForRun ephemeral run failed: %v", err)
	}
	var payload struct {
		OK      bool                `json:"ok"`
		Result  string              `json:"result"`
		Sources []map[string]string `json:"sources"`
	}
	if err := json.Unmarshal([]byte(res.Content), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.OK || !strings.Contains(payload.Result, "OpenAI") || len(payload.Sources) != 1 {
		t.Fatalf("unexpected ephemeral payload: %+v", payload)
	}
}

func TestFetchSearchContentBlocksPrivateRedirectAndCredentialBlacklist(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer srv.Close()

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.client = srv.Client()
	rt.webFetchAllowLoopbackForTest = true

	if _, err := rt.fetchSearchContent(context.Background(), srv.URL+"/news"); err == nil {
		t.Fatal("expected redirect to link-local metadata endpoint to be blocked")
	}

	t.Setenv("ERDAI_RUN_ENCRYPTION_KEY", "secret-enc-key")
	t.Setenv("ERDAI_ADMIN_TOKEN", "secret-admin-tok")
	if got := rt.providerCredential("ERDAI_RUN_ENCRYPTION_KEY"); got != "" {
		t.Fatalf("expected blocked credential to be rejected, got %q", got)
	}
	if got := rt.grokCredential("ERDAI_ADMIN_TOKEN"); got != "" {
		t.Fatalf("expected blocked grok credential to be rejected, got %q", got)
	}
}
