package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestMCPCapabilityRouterURLPredicates(t *testing.T) {
	t.Parallel()

	msTrue := []string{
		"https://learn.microsoft.com/en-us/dotnet/core/",
		"https://sub.learn.microsoft.com/zh-cn/azure/",
		"https://docs.microsoft.com/en-us/windows/",
		"https://api.docs.microsoft.com/v1/ref",
	}
	for _, raw := range msTrue {
		if !isMicrosoftDocsURL(raw) {
			t.Fatalf("expected isMicrosoftDocsURL(%q)=true", raw)
		}
		tools := preferredExternalMCPReaderTools(raw)
		if len(tools) == 0 || tools[0] != "microsoft_docs_fetch" {
			t.Fatalf("expected microsoft_docs_fetch first for %q, got %v", raw, tools)
		}
	}

	msFalse := []string{
		"https://notlearn.microsoft.com.evil.com/phish",
		"https://microsoft.com/zh-cn",
		"https://github.com/margetrp-hub/erdai-agent",
		"http://127.0.0.1:8080/article",
	}
	for _, raw := range msFalse {
		if isMicrosoftDocsURL(raw) {
			t.Fatalf("expected isMicrosoftDocsURL(%q)=false", raw)
		}
		tools := preferredExternalMCPReaderTools(raw)
		if slices.Contains(tools, "microsoft_docs_fetch") {
			t.Fatalf("unexpected microsoft_docs_fetch for non-Microsoft URL %q: %v", raw, tools)
		}
	}

	loopbackTrue := []string{
		"http://127.0.0.1:44143/article",
		"http://localhost:6282/healthz",
		"http://app.localhost/test",
		"http://[::1]:8080/rss.xml",
	}
	for _, raw := range loopbackTrue {
		if !isLoopbackURL(raw) {
			t.Fatalf("expected isLoopbackURL(%q)=true", raw)
		}
	}

	loopbackFalse := []string{
		"https://learn.microsoft.com/zh-cn/",
		"https://example.com/article",
		"not a url",
	}
	for _, raw := range loopbackFalse {
		if isLoopbackURL(raw) {
			t.Fatalf("expected isLoopbackURL(%q)=false", raw)
		}
	}

	if canExternalMCPServerReachURL(nativeMCPServerConfig{Transport: "http", Endpoint: "https://mcp.jina.ai"}, "http://127.0.0.1:8080/a") {
		t.Fatal("expected public remote HTTP MCP endpoint to be skipped for loopback target URL")
	}
	if !canExternalMCPServerReachURL(nativeMCPServerConfig{Transport: "http", Endpoint: "http://localhost:9999/mcp"}, "http://127.0.0.1:8080/a") {
		t.Fatal("expected local loopback HTTP MCP endpoint to remain reachable for loopback target URL")
	}
	if !canExternalMCPServerReachURL(nativeMCPServerConfig{Transport: "stdio"}, "http://127.0.0.1:8080/a") {
		t.Fatal("expected stdio MCP server to remain reachable for loopback target URL")
	}
	if !canExternalMCPServerReachURL(nativeMCPServerConfig{Transport: "http", Endpoint: "https://mcp.jina.ai"}, "https://example.com/a") {
		t.Fatal("expected public remote HTTP MCP endpoint to remain reachable for public target URL")
	}
}

func TestUnifiedMCPWebReadDoesNotRouteNonMicrosoftURLToMicrosoftLearn(t *testing.T) {
	articleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>ErDai Local Article</title></head><body><main><h1>本地阅读</h1><p>确保回环地址和非微软网页不被 microsoft-learn 截胡。</p></main></body></html>`))
	}))
	defer articleSrv.Close()

	rt := newIdleRuntime(t)
	rt.webFetchAllowLoopbackForTest = true

	// Point seeded microsoft-learn server at a local mock MCP endpoint to prove it is never selected for non-Microsoft or loopback URLs.
	mockMCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected call to microsoft-learn MCP endpoint: %s %s", r.Method, r.URL.Path)
	}))
	defer mockMCP.Close()

	if _, err := rt.configStore.db.Exec(
		`UPDATE mcp_servers SET endpoint = ?, enabled = 1 WHERE id = 'microsoft-learn'`,
		mockMCP.URL,
	); err != nil {
		t.Fatal(err)
	}

	res, via, err := rt.executeUnifiedMCPWebRead(context.Background(), articleSrv.URL+"/article", 4000, false, "default")
	if err != nil {
		t.Fatalf("executeUnifiedMCPWebRead failed: %v", err)
	}
	if via != "mcp:erdai-local:web_read" {
		t.Fatalf("expected mcp:erdai-local:web_read, got %q", via)
	}
	if !res.OK || res.Title != "ErDai Local Article" || !strings.Contains(res.Markdown, "不被 microsoft-learn 截胡") {
		t.Fatalf("unexpected webReadResult: %+v", res)
	}

	// Also verify candidate selection explicitly excludes microsoft_docs_fetch for arbitrary public URLs.
	if _, ok := rt.findPreferredExternalMCPTool(context.Background(), preferredExternalMCPReaderTools("https://example.com/blog"), nil); ok {
		t.Fatal("expected microsoft-learn not to match candidate tools for https://example.com/blog")
	}
	cand, ok := rt.findPreferredExternalMCPTool(context.Background(), preferredExternalMCPReaderTools("https://learn.microsoft.com/en-us/azure/"), nil)
	if !ok || cand.Server.ID != "microsoft-learn" || cand.ToolName != "microsoft_docs_fetch" {
		t.Fatalf("expected microsoft-learn microsoft_docs_fetch for Microsoft Docs URL, got ok=%v cand=%+v", ok, cand)
	}

	// Sanity check JSON encoding stability.
	if _, err := json.Marshal(res); err != nil {
		t.Fatal(err)
	}
}
