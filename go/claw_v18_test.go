package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchWebpageExtractsReadableContentAndBlocksSSRF(t *testing.T) {
	// 1. Validate strict SSRF blocking when loopback test override is off
	for _, blocked := range []string{
		"http://127.0.0.1/secret",
		"http://localhost:8080/admin",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/internal",
		"http://192.168.1.1/",
		"file:///etc/passwd",
	} {
		if _, err := validateSafePublicURL(context.Background(), blocked, false); err == nil {
			t.Fatalf("expected SSRF block for %q", blocked)
		}
	}

	// 2. Test HTML noise stripping + redirect SSRF guard using loopback test server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/article":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>ErDai &amp; Claw Guide</title>
<style>body { color: red; }</style><script>alert("secret_js")</script></head>
<body><!-- hidden comment --><h1>今日重点</h1><p>阿栖支持直接深读网页正文。</p><div>第二段要点</div></body></html>`))
		case "/redirect-ssrf":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	runtime := newIdleRuntime(t)
	runtime.webFetchAllowLoopbackForTest = true

	res, err := runtime.executeFetchWebpageTool(context.Background(), map[string]any{
		"url": server.URL + "/article",
	})
	if err != nil {
		t.Fatalf("executeFetchWebpageTool failed: %v", err)
	}
	if strings.Contains(res.Content, "secret_js") || strings.Contains(res.Content, "hidden comment") || strings.Contains(res.Content, "color: red") {
		t.Fatalf("script/style/comment leaked into webpage excerpt: %s", res.Content)
	}
	var parsedFetch struct {
		OK      bool   `json:"ok"`
		Title   string `json:"title"`
		Excerpt string `json:"excerpt"`
	}
	if err := json.Unmarshal([]byte(res.Content), &parsedFetch); err != nil {
		t.Fatalf("unmarshal webpage output failed: %v content=%s", err, res.Content)
	}
	if !parsedFetch.OK || parsedFetch.Title != "ErDai & Claw Guide" || !strings.Contains(parsedFetch.Excerpt, "阿栖支持直接深读网页正文。") {
		t.Fatalf("expected clean title & body in output: %+v raw=%s", parsedFetch, res.Content)
	}

	if _, redirErr := runtime.executeFetchWebpageTool(context.Background(), map[string]any{
		"url": server.URL + "/redirect-ssrf",
	}); redirErr == nil {
		t.Fatalf("expected redirect to link-local metadata IP to be blocked")
	}
}

func TestFetchRSSAndAtomFeedParsing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>AI Weekly</title>
<item><title>Go Agent Update</title><link>https://example.test/post-1</link><pubDate>Sat, 28 Nov 2026 10:00:00 GMT</pubDate><description>&lt;p&gt;Pure Go &lt;b&gt;fast&lt;/b&gt; core.&lt;/p&gt;</description></item>
</channel></rss>`))
		case "/releases.atom":
			w.Header().Set("Content-Type", "application/atom+xml")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom"><title>Release notes from erdai-agent</title>
<entry><title>v0.18.0</title><link rel="alternate" type="text/html" href="https://github.com/margetrp-hub/erdai-agent/releases/tag/v0.18.0"/><updated>2026-11-28T15:00:00Z</updated><content type="html">&lt;p&gt;Added web reader and subagent.&lt;/p&gt;</content></entry>
</feed>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	runtime := newIdleRuntime(t)
	runtime.webFetchAllowLoopbackForTest = true

	rssRes, err := runtime.executeFetchRSSFeedTool(context.Background(), map[string]any{"url": server.URL + "/rss.xml", "limit": 5})
	if err != nil {
		t.Fatalf("RSS fetch failed: %v", err)
	}
	if !strings.Contains(rssRes.Content, `"format":"rss"`) || !strings.Contains(rssRes.Content, "Pure Go fast core.") {
		t.Fatalf("unexpected RSS output: %s", rssRes.Content)
	}

	atomRes, err := runtime.executeFetchRSSFeedTool(context.Background(), map[string]any{"url": server.URL + "/releases.atom", "limit": 5})
	if err != nil {
		t.Fatalf("Atom fetch failed: %v", err)
	}
	if !strings.Contains(atomRes.Content, `"format":"atom"`) || !strings.Contains(atomRes.Content, "releases/tag/v0.18.0") || !strings.Contains(atomRes.Content, "Added web reader and subagent.") {
		t.Fatalf("unexpected Atom output: %s", atomRes.Content)
	}
}

func TestWorkspaceNoteAndSelfSkillHotLoad(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("ERDAI_WORKSPACE_DIR", filepath.Join(tmpRoot, "workspace"))
	t.Setenv("ERDAI_SKILLS_DIR", filepath.Join(tmpRoot, "skills"))

	runtime := newIdleRuntime(t)
	adminRun := runRecord{IsAdmin: true, SenderRef: "owner-1"}
	memberRun := runRecord{IsAdmin: false, SenderRef: "member-1"}

	// Members cannot mutate workspace notes or save skills
	if _, err := runtime.executeWorkspaceNoteTool(context.Background(), memberRun, map[string]any{
		"action": "write", "filename": "todo.md", "content": "x",
	}); err == nil {
		t.Fatal("expected member workspace_note write to fail")
	}
	if _, err := runtime.executeSaveSkillFileTool(memberRun, map[string]any{
		"slug": "hack", "name": "hack", "description": "d", "instructions": "i",
	}); err == nil {
		t.Fatal("expected member save_skill_file to fail")
	}

	// Reject path traversal & dangerous extensions
	for _, badName := range []string{"../escape.md", "sub/file.md", "script.sh"} {
		if _, err := runtime.executeWorkspaceNoteTool(context.Background(), adminRun, map[string]any{
			"action": "write", "filename": badName, "content": "nope",
		}); err == nil {
			t.Fatalf("expected invalid filename %q to be rejected", badName)
		}
	}

	// Admin note lifecycle: write -> append -> list -> read -> delete
	if _, err := runtime.executeWorkspaceNoteTool(context.Background(), adminRun, map[string]any{
		"action": "write", "filename": "主人待办", "content": "- 1. 接入 Ultra Key",
	}); err != nil {
		t.Fatalf("write note failed: %v", err)
	}
	if _, err := runtime.executeWorkspaceNoteTool(context.Background(), adminRun, map[string]any{
		"action": "append", "filename": "主人待办.md", "content": "- 2. 上线 v0.18.0",
	}); err != nil {
		t.Fatalf("append note failed: %v", err)
	}
	listRes, err := runtime.executeWorkspaceNoteTool(context.Background(), adminRun, map[string]any{"action": "list"})
	if err != nil || !strings.Contains(listRes.Content, "主人待办.md") {
		t.Fatalf("list notes unexpected: %s err=%v", listRes.Content, err)
	}
	readRes, err := runtime.executeWorkspaceNoteTool(context.Background(), adminRun, map[string]any{
		"action": "read", "filename": "主人待办.md",
	})
	if err != nil || !strings.Contains(readRes.Content, "上线 v0.18.0") {
		t.Fatalf("read note unexpected: %s err=%v", readRes.Content, err)
	}
	if _, err = runtime.executeWorkspaceNoteTool(context.Background(), adminRun, map[string]any{
		"action": "delete", "filename": "主人待办.md",
	}); err != nil {
		t.Fatalf("delete note failed: %v", err)
	}

	// Self-skill authoring hot-loads immediately into prepareRuntime and /api/v1/skills
	saveRes, err := runtime.executeSaveSkillFileTool(adminRun, map[string]any{
		"slug":          "my-release-radar",
		"name":          "我的发版雷达",
		"description":   "帮主人盯项目发版变化并汇报重点",
		"triggers":      []string{"发版雷达", "版本更新"},
		"instructions":  "DYNAMIC_HOT_LOADED_RELEASE_RADAR_BODY",
		"requiredTools": []string{"fetch_rss_feed"},
		"adminOnly":     true,
	})
	if err != nil {
		t.Fatalf("save_skill_file failed: %v", err)
	}
	if !strings.Contains(saveRes.Content, `"id":"file:my-release-radar"`) {
		t.Fatalf("unexpected save_skill_file result: %s", saveRes.Content)
	}

	prep, err := runtime.configStore.prepareRuntime(corePreparePayload{
		Transport: "qq_official", ConversationKind: "private", IsAdmin: true, Message: "帮我看下今天的发版雷达",
	})
	if err != nil {
		t.Fatalf("prepareRuntime after save_skill_file failed: %v", err)
	}
	if !strings.Contains(prep.CompiledSystemPrompt, "DYNAMIC_HOT_LOADED_RELEASE_RADAR_BODY") {
		t.Fatalf("expected newly saved SKILL.md to hot-load immediately into prompt: %s", prep.CompiledSystemPrompt)
	}
}

func TestDelegateSubtaskIsolatedExecutionAndRecursionGuard(t *testing.T) {
	var seenToolNames []string
	llmTurn := 0
	contentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><title>Subagent Target</title><body><p>核心数据：延迟降低 40%</p></body></html>`))
	}))
	defer contentServer.Close()

	llmServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmTurn++
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode subagent LLM request: %v", err)
		}
		if llmTurn == 1 {
			if rawTools, ok := req["tools"].([]any); ok {
				for _, item := range rawTools {
					m, _ := item.(map[string]any)
					fn, _ := m["function"].(map[string]any)
					if name, _ := fn["name"].(string); name != "" {
						seenToolNames = append(seenToolNames, name)
					}
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"choices": []any{map[string]any{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []any{map[string]any{
							"id":   "call_web_1",
							"type": "function",
							"function": map[string]any{
								"name":      "fetch_webpage",
								"arguments": `{"url":"` + contentServer.URL + `"}`,
							},
						}},
					},
				}},
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{
					"role":    "assistant",
					"content": "调研结论：核心数据延迟降低 40%。",
				},
			}},
		})
	}))
	defer llmServer.Close()

	runtime := newIdleRuntime(t)
	runtime.client = llmServer.Client()
	runtime.webFetchAllowLoopbackForTest = true
	t.Setenv("ERDAI_SUBAGENT_TEST_KEY", "sk-subagent-test-key")

	if _, err := runtime.configStore.db.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('sub-conn', 'openai', 'openai_chat_completion', ?, 'ERDAI_SUBAGENT_TEST_KEY', 10, 1, '2026-11-28T00:00:00Z', '2026-11-28T00:00:00Z')
	`, llmServer.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.configStore.db.Exec(`
		INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('sub-chat', 'openai', 'gpt-test', 1, '["chat","reasoning","tools"]', 1, 2, 0.9, 100, 128000, 'llm', '', '2026-11-28T00:00:00Z', '2026-11-28T00:00:00Z')
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.configStore.db.Exec(`
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES ('sub-chat', 'sub-conn', '2026-11-28T00:00:00Z')
	`); err != nil {
		t.Fatal(err)
	}
	nowRFC3339 := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := runtime.configStore.db.Exec(`
		INSERT OR REPLACE INTO model_health (endpoint_id, healthy, latency_ms, error_rate, consecutive_failures, status_message, checked_at)
		VALUES ('sub-chat', 1, 100, 0, 0, 'ok', ?)
	`, nowRFC3339); err != nil {
		t.Fatal(err)
	}

	adminRun := runRecord{IsAdmin: true, SenderRef: "owner-1"}
	res, err := runtime.executeDelegateSubtaskTool(context.Background(), adminRun, map[string]any{
		"goal":     "读取页面核心数据并总结",
		"maxSteps": 3,
	})
	if err != nil {
		t.Fatalf("executeDelegateSubtaskTool failed: %v", err)
	}
	if !strings.Contains(res.Content, `"stepsUsed":2`) || !strings.Contains(res.Content, "延迟降低 40%") {
		t.Fatalf("unexpected subagent output: %s", res.Content)
	}
	for _, name := range seenToolNames {
		if name == "delegate_subtask" || name == "save_skill_file" || name == "manage_scheduled_job" {
			t.Fatalf("write/recursive tool %q must not be exposed to subagent: %v", name, seenToolNames)
		}
	}

	// Recursion guard & read-only guard inside subagent context
	if _, recErr := runtime.executeDelegateSubtaskTool(withSubagentContext(context.Background()), adminRun, map[string]any{"goal": "nested"}); recErr == nil || !strings.Contains(recErr.Error(), "nested_subagent_blocked") {
		t.Fatalf("expected nested subagent call to be blocked, got %v", recErr)
	}
	if _, writeErr := runtime.executeWorkspaceNoteTool(withSubagentContext(context.Background()), adminRun, map[string]any{
		"action": "write", "filename": "x.md", "content": "nope",
	}); writeErr == nil {
		t.Fatal("expected workspace_note write inside subagent to be rejected")
	}
}

func TestRunMemoryDreamToolPermissionsAndExecution(t *testing.T) {
	runtime := newIdleRuntime(t)
	if _, err := runtime.executeRunMemoryDreamTool(context.Background(), runRecord{IsAdmin: false}, map[string]any{}); err == nil {
		t.Fatal("expected member call to run_memory_dream to fail")
	}
	res, err := runtime.executeRunMemoryDreamTool(context.Background(), runRecord{IsAdmin: true}, map[string]any{"dryRun": true})
	if err != nil || !strings.Contains(res.Content, `"dryRun":true`) {
		t.Fatalf("unexpected run_memory_dream output: %s err=%v", res.Content, err)
	}
}

func TestCronScheduleParsingWithRobfigCron(t *testing.T) {
	// 2026-11-27 10:00 Asia/Shanghai is Friday (2026-11-27T02:00:00Z).
	// Weekday cron "0 9 * * 1-5" should jump to Monday 2026-11-30 09:00 Asia/Shanghai (2026-11-30T01:00:00Z).
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	friMorning := time.Date(2026, 11, 27, 10, 0, 0, 0, loc).UTC()
	plan, nextRun, recurring := buildSchedulePlan("0 9 * * 1-5", "工作日早报", friMorning)
	if !recurring || plan["interval"] != "cron" || plan["cron"] != "0 9 * * 1-5" {
		t.Fatalf("unexpected cron plan: recurring=%v plan=%+v", recurring, plan)
	}
	want := time.Date(2026, 11, 30, 9, 0, 0, 0, loc).UTC()
	if !nextRun.Equal(want) {
		t.Fatalf("expected next weekday cron run %v, got %v", want, nextRun)
	}

	// Descriptor "@daily" should advance cleanly to next midnight Asia/Shanghai.
	_, dailyNext, ok := buildSchedulePlan("@daily", "每日汇总", friMorning)
	if !ok || !dailyNext.After(friMorning) {
		t.Fatalf("expected valid @daily next run, got ok=%v next=%v", ok, dailyNext)
	}

	// Scheduled job creation tool persists cron plan fields.
	runtime := newIdleRuntime(t)
	res, err := runtime.executeManageScheduledJobTool(context.Background(), runRecord{
		IsAdmin:         true,
		SenderRef:       "owner-1",
		Transport:       "qq_official",
		ConversationRef: "owner-1",
	}, map[string]any{
		"action":   "create",
		"title":    "Cron 早报",
		"goal":     "汇总今日 AI 动态",
		"schedule": "15 8 * * *",
	})
	if err != nil {
		t.Fatalf("create cron job failed: %v", err)
	}
	if !strings.Contains(res.Content, `"interval":"cron"`) || !strings.Contains(res.Content, `"cron":"15 8 * * *"`) {
		t.Fatalf("expected cron metadata in tool output: %s", res.Content)
	}
}

func TestYAMLFrontmatterFileSkillAndURLImport(t *testing.T) {
	// 1. Standard YAML v3 parsing including nested/community fields & URL helper
	parsed := parseSkillMarkdown("demo-skill", `---
name: "社区技能: Demo"
version: 1.2.0
author: ohlao
description: |
  多行说明，验证 YAML v3 标准解析
keywords:
  - 周报
  - "AI: 摘要"
allowed_authorities: [member, admin]
priority: 88
---

1. 按规范输出摘要。`, "2026-11-28T00:00:00Z")
	if parsed.Name != "社区技能: Demo" || parsed.Priority != 88 || len(parsed.Triggers) != 2 {
		t.Fatalf("unexpected parsed YAML v3 skill: %+v", parsed)
	}
	rawGH, slugGH, err := resolveRemoteSkillURL("https://github.com/octocat/skills/blob/main/news-digest/SKILL.md", "")
	if err != nil || rawGH != "https://raw.githubusercontent.com/octocat/skills/main/news-digest/SKILL.md" || slugGH != "news-digest" {
		t.Fatalf("unexpected github blob conversion: url=%q slug=%q err=%v", rawGH, slugGH, err)
	}

	// 2. HTTP import + SSRF guard + permission hardening + hot load
	skillServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/remote/SKILL.md":
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			_, _ = w.Write([]byte(`---
name: 远程情报官
description: 导入即生效的远端技能
allowed_authorities: [member, admin]
triggers:
  - 远端情报
priority: 90
---

REMOTE_IMPORTED_SKILL_MARKER: 先给核心结论再给依据。`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer skillServer.Close()

	tmpRoot := t.TempDir()
	t.Setenv("ERDAI_SKILLS_DIR", filepath.Join(tmpRoot, "skills"))
	runtime := newIdleRuntime(t)

	// Member and subagent must be blocked
	if _, err := runtime.executeInstallSkillFromURLTool(context.Background(), runRecord{IsAdmin: false}, map[string]any{"url": skillServer.URL + "/remote/SKILL.md"}); err == nil {
		t.Fatal("expected member install_skill_from_url to fail")
	}
	if _, err := runtime.executeInstallSkillFromURLTool(withSubagentContext(context.Background()), runRecord{IsAdmin: true}, map[string]any{"url": skillServer.URL + "/remote/SKILL.md"}); err == nil {
		t.Fatal("expected subagent install_skill_from_url to fail")
	}

	// SSRF guard must block loopback unless test flag is enabled
	if _, _, ssrfErr := runtime.importSkillFromURL(context.Background(), skillServer.URL+"/remote/SKILL.md", "remote-intel", true); ssrfErr == nil {
		t.Fatal("expected loopback import to fail when webFetchAllowLoopbackForTest is false")
	}

	runtime.webFetchAllowLoopbackForTest = true
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/v1/skills/import", strings.NewReader(`{"url":"`+skillServer.URL+`/remote/SKILL.md"}`))
	unauthRec := httptest.NewRecorder()
	runtime.handleNativeManagement(unauthRec, unauthReq, unauthReq.URL.Path)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin token, got %d", unauthRec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/skills/import", strings.NewReader(`{"url":"`+skillServer.URL+`/remote/SKILL.md","slug":"remote-intel","adminOnly":true}`))
	req.Header.Set(adminTokenHeader, runtime.adminToken)
	rec := httptest.NewRecorder()
	runtime.handleNativeManagement(rec, req, req.URL.Path)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/skills/import = %d: %s", rec.Code, rec.Body.String())
	}

	// Verify adminOnly enforced & hot-loaded into admin runtime only
	adminPrep, err := runtime.configStore.prepareRuntime(corePreparePayload{
		Transport: "qq_official", ConversationKind: "private", IsAdmin: true, Message: "帮我看下远端情报",
	})
	if err != nil || !strings.Contains(adminPrep.CompiledSystemPrompt, "REMOTE_IMPORTED_SKILL_MARKER") {
		t.Fatalf("expected imported skill hot-loaded for admin, err=%v", err)
	}
	memberPrep, err := runtime.configStore.prepareRuntime(corePreparePayload{
		Transport: "qq_official", ConversationKind: "group", IsAdmin: false, Message: "远端情报",
	})
	if err != nil || strings.Contains(memberPrep.CompiledSystemPrompt, "REMOTE_IMPORTED_SKILL_MARKER") {
		t.Fatalf("adminOnly imported skill leaked to member prompt: err=%v", err)
	}
}

func TestMCPEcosystemPresetsInstallAndRegistrySearch(t *testing.T) {
	// Mock Official MCP Registry + Mock Remote HTTP MCP Server
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0.1/servers":
			writeJSON(w, http.StatusOK, map[string]any{
				"servers": []any{
					map[string]any{
						"server": map[string]any{
							"name":        "io.github.example/weather-radar",
							"description": "Live global weather radar MCP server",
							"version":     "1.0.0",
							"remotes": []any{
								map[string]any{"type": "streamable-http", "url": "https://example.test/weather/mcp"},
							},
						},
					},
				},
			})
		case "/mcp":
			var rpc struct {
				JSONRPC string `json:"jsonrpc"`
				ID      any    `json:"id"`
				Method  string `json:"method"`
			}
			_ = json.NewDecoder(r.Body).Decode(&rpc)
			switch rpc.Method {
			case "initialize":
				writeJSON(w, http.StatusOK, map[string]any{
					"jsonrpc": "2.0",
					"id":      rpc.ID,
					"result": map[string]any{
						"protocolVersion": "2025-06-18",
						"serverInfo":      map[string]any{"name": "mock-mcp", "version": "0.1.0"},
						"capabilities":    map[string]any{},
					},
				})
			case "notifications/initialized":
				w.WriteHeader(http.StatusNoContent)
			case "tools/list":
				writeJSON(w, http.StatusOK, map[string]any{
					"jsonrpc": "2.0",
					"id":      rpc.ID,
					"result": map[string]any{
						"tools": []any{
							map[string]any{
								"name":        "ping_mock",
								"description": "Ping test tool",
								"inputSchema": map[string]any{"type": "object"},
							},
						},
					},
				})
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	runtime := newIdleRuntime(t)
	runtime.webFetchAllowLoopbackForTest = true
	runtime.mcpRegistryBaseURL = mockServer.URL + "/v0.1/servers"

	// 1. List presets API
	presetsReq := httptest.NewRequest(http.MethodGet, "/api/v1/mcp/presets", nil)
	presetsRec := httptest.NewRecorder()
	runtime.handleNativeManagement(presetsRec, presetsReq, presetsReq.URL.Path)
	if presetsRec.Code != http.StatusOK || !strings.Contains(presetsRec.Body.String(), "preset-jina-reader") {
		t.Fatalf("GET /api/v1/mcp/presets unexpected: %d %s", presetsRec.Code, presetsRec.Body.String())
	}

	// 2. Registry search requires admin token
	unauthSearch := httptest.NewRequest(http.MethodGet, "/api/v1/mcp/registry/search?q=weather", nil)
	unauthRec := httptest.NewRecorder()
	runtime.handleNativeManagement(unauthRec, unauthSearch, unauthSearch.URL.Path)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated registry search, got %d", unauthRec.Code)
	}
	authSearch := httptest.NewRequest(http.MethodGet, "/api/v1/mcp/registry/search?q=weather", nil)
	authSearch.Header.Set(adminTokenHeader, runtime.adminToken)
	authRec := httptest.NewRecorder()
	runtime.handleNativeManagement(authRec, authSearch, authSearch.URL.Path)
	if authRec.Code != http.StatusOK || !strings.Contains(authRec.Body.String(), "weather-radar") {
		t.Fatalf("GET /api/v1/mcp/registry/search unexpected: %d %s", authRec.Code, authRec.Body.String())
	}

	// 3. Tool permissions & subagent guard
	adminRun := runRecord{IsAdmin: true, SenderRef: "owner-1"}
	if _, err := runtime.executeManageMCPEcosystemTool(context.Background(), runRecord{IsAdmin: false}, map[string]any{"action": "list_presets"}); err == nil {
		t.Fatal("expected member call to manage_mcp_ecosystem to fail")
	}
	if _, err := runtime.executeManageMCPEcosystemTool(withSubagentContext(context.Background()), adminRun, map[string]any{"action": "search_registry", "query": "weather"}); err != nil {
		t.Fatalf("expected read-only search_registry inside subagent to succeed, got %v", err)
	}
	if _, err := runtime.executeManageMCPEcosystemTool(withSubagentContext(context.Background()), adminRun, map[string]any{"action": "install_preset", "presetId": "preset-jina-reader"}); err == nil {
		t.Fatal("expected write install_preset inside subagent to fail")
	}

	// 4. Install stdio preset cleanly degrades to draft (pendingHostAllowlist=true)
	draftRes, err := runtime.executeManageMCPEcosystemTool(context.Background(), adminRun, map[string]any{
		"action":   "install_preset",
		"presetId": "preset-official-fetch",
		"enabled":  true,
	})
	if err != nil || !strings.Contains(draftRes.Content, `"pendingHostAllowlist":true`) || !strings.Contains(draftRes.Content, `"enabled":false`) {
		t.Fatalf("expected stdio preset to install safely as disabled draft: %s err=%v", draftRes.Content, err)
	}

	// 5. Register mock remote HTTP server & autoDiscover (use localhost as allowed by nativeMCPClient SSRF policy)
	mcpEndpoint := strings.Replace(mockServer.URL, "127.0.0.1", "localhost", 1) + "/mcp"
	regRes, err := runtime.executeManageMCPEcosystemTool(context.Background(), adminRun, map[string]any{
		"action":       "register_server",
		"name":         "mock-radar",
		"transport":    "http",
		"endpoint":     mcpEndpoint,
		"toolPrefix":   "radar",
		"enabled":      true,
		"autoDiscover": true,
	})
	if err != nil {
		t.Fatalf("register_server with autoDiscover failed: %v", err)
	}
	if !strings.Contains(regRes.Content, "ping_mock") {
		t.Fatalf("expected discovered tool ping_mock in output: %s", regRes.Content)
	}
}

func TestReplyStylePresetsAndAgentStyleSwitch(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("ERDAI_SKILLS_DIR", filepath.Join(tmpRoot, "skills"))
	runtime := newIdleRuntime(t)

	// 1. Management GET / POST permissions & style switching
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/style-presets", nil)
	listRec := httptest.NewRecorder()
	runtime.handleNativeManagement(listRec, listReq, listReq.URL.Path)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "lively-natural") {
		t.Fatalf("GET /api/v1/runtime/style-presets unexpected: %d %s", listRec.Code, listRec.Body.String())
	}

	unauthApply := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/style-presets/apply", strings.NewReader(`{"presetId":"lively-natural"}`))
	unauthRec := httptest.NewRecorder()
	runtime.handleNativeManagement(unauthRec, unauthApply, unauthApply.URL.Path)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin token, got %d", unauthRec.Code)
	}

	// 2. Agent tool permission & apply + export SKILL.md
	adminRun := runRecord{IsAdmin: true, SenderRef: "owner-1"}
	if _, err := runtime.executeManageReplyStyleTool(context.Background(), runRecord{IsAdmin: false}, map[string]any{"action": "apply", "presetId": "lively-natural"}); err == nil {
		t.Fatal("expected member call to manage_reply_style to fail")
	}
	if _, err := runtime.executeManageReplyStyleTool(withSubagentContext(context.Background()), adminRun, map[string]any{"action": "apply", "presetId": "lively-natural"}); err == nil {
		t.Fatal("expected subagent apply call to manage_reply_style to fail")
	}

	res, err := runtime.executeManageReplyStyleTool(context.Background(), adminRun, map[string]any{
		"action":         "apply",
		"presetId":       "lively-natural",
		"installAsSkill": true,
	})
	if err != nil || !strings.Contains(res.Content, `"activePresetId":"lively-natural"`) || !strings.Contains(res.Content, `"id":"file:style-lively-natural"`) {
		t.Fatalf("unexpected manage_reply_style output: %s err=%v", res.Content, err)
	}

	prep, err := runtime.configStore.prepareRuntime(corePreparePayload{
		Transport: "qq_official", ConversationKind: "private", IsAdmin: true, Message: "今天技术方案怎么选",
	})
	if err != nil || !strings.Contains(prep.CompiledSystemPrompt, "灵动活人感说话规范") {
		t.Fatalf("expected lively-natural style in compiled prompt: err=%v", err)
	}

	// 3. Verify all 6 bundled persona voice style-* example SKILL.md files parse cleanly
	for _, slug := range []string{
		"style-lively-natural",
		"style-gentle-healing",
		"style-playful-tsundere",
		"style-witty-bestie",
		"style-cool-senpai",
		"style-sweet-energetic",
	} {
		rawBytes, readErr := os.ReadFile(filepath.Join("..", "examples", "skills", slug, "SKILL.md"))
		if readErr != nil {
			t.Fatalf("missing example style skill %s: %v", slug, readErr)
		}
		skill := parseSkillMarkdown(slug, string(rawBytes), "2026-11-28T00:00:00Z")
		if skill.Name == "" || len(skill.Triggers) == 0 || skill.Instructions == "" {
			t.Fatalf("invalid example style skill %s: %+v", slug, skill)
		}
	}
}

func TestDelegateSubtaskRunsReadOnlyToolsConcurrentlyAndPreservesPartialResults(t *testing.T) {
	var pageCalls atomic.Int32
	var inFlight atomic.Int32
	var maxConcurrent atomic.Int32
	contentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageCalls.Add(1)
		cur := inFlight.Add(1)
		for {
			prev := maxConcurrent.Load()
			if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)
		time.Sleep(120 * time.Millisecond)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/p1" {
			_, _ = w.Write([]byte(`<html><head><title>Page One</title></head><body><article><p>核心结论 Alpha 延迟降低 40%，主链路并发稳定运行。</p></article></body></html>`))
			return
		}
		_, _ = w.Write([]byte(`<html><head><title>Page Two</title></head><body><article><p>核心结论 Beta 吞吐提升翻倍，支持断流保底输出。</p></article></body></html>`))
	}))
	defer contentServer.Close()

	var llmTurn atomic.Int32
	var toolBatchStarted atomic.Int64
	var toolBatchElapsedMs atomic.Int64
	llmServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn := llmTurn.Add(1)
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode subagent request: %v", err)
		}
		if turn == 1 {
			toolBatchStarted.Store(time.Now().UnixNano())
			writeJSON(w, http.StatusOK, map[string]any{
				"choices": []any{map[string]any{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []any{
							map[string]any{
								"id":   "call_web_1",
								"type": "function",
								"function": map[string]any{
									"name":      "fetch_webpage",
									"arguments": `{"url":"` + contentServer.URL + `/p1"}`,
								},
							},
							map[string]any{
								"id":   "call_web_2",
								"type": "function",
								"function": map[string]any{
									"name":      "fetch_webpage",
									"arguments": `{"url":"` + contentServer.URL + `/p2"}`,
								},
							},
						},
					},
				}},
			})
			return
		}
		if started := toolBatchStarted.Load(); started > 0 {
			toolBatchElapsedMs.CompareAndSwap(0, (time.Now().UnixNano()-started)/int64(time.Millisecond))
		}
		if req["tool_choice"] != "none" {
			t.Fatalf("expected tool_choice=none on final/fallback step, got %v", req["tool_choice"])
		}
		http.Error(w, "upstream summary failure", http.StatusInternalServerError)
	}))
	defer llmServer.Close()

	runtime := newIdleRuntime(t)
	runtime.client = llmServer.Client()
	runtime.webFetchAllowLoopbackForTest = true
	t.Setenv("ERDAI_SUBAGENT_CONC_KEY", "sk-subagent-conc-test")

	if _, err := runtime.configStore.db.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('sub-conc-conn', 'openai', 'openai_chat_completion', ?, 'ERDAI_SUBAGENT_CONC_KEY', 10, 1, '2026-11-28T00:00:00Z', '2026-11-28T00:00:00Z')
	`, llmServer.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.configStore.db.Exec(`
		INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('sub-conc-chat', 'openai', 'gpt-test', 1, '["chat","reasoning","tools"]', 1, 2, 0.9, 100, 128000, 'llm', '', '2026-11-28T00:00:00Z', '2026-11-28T00:00:00Z')
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.configStore.db.Exec(`
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES ('sub-conc-chat', 'sub-conc-conn', '2026-11-28T00:00:00Z')
	`); err != nil {
		t.Fatal(err)
	}
	nowRFC3339 := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := runtime.configStore.db.Exec(`
		INSERT OR REPLACE INTO model_health (endpoint_id, healthy, latency_ms, error_rate, consecutive_failures, status_message, checked_at)
		VALUES ('sub-conc-chat', 1, 100, 0, 0, 'ok', ?)
	`, nowRFC3339); err != nil {
		t.Fatal(err)
	}

	adminRun := runRecord{IsAdmin: true, SenderRef: "owner-1"}
	res, err := runtime.executeDelegateSubtaskTool(context.Background(), adminRun, map[string]any{
		"goal":     "并发抓取两个页面并验证保底返回",
		"maxSteps": 2,
	})
	if err != nil {
		t.Fatalf("expected partial result instead of error, got: %v", err)
	}
	if pageCalls.Load() != 2 {
		t.Fatalf("expected 2 fetch_webpage calls, got %d", pageCalls.Load())
	}
	if maxConcurrent.Load() < 2 {
		t.Fatalf("expected >=2 concurrent fetch_webpage calls in flight simultaneously, got maxConcurrent=%d", maxConcurrent.Load())
	}
	if elapsed := toolBatchElapsedMs.Load(); elapsed >= 1500 {
		t.Fatalf("expected concurrent fetch_webpage batch <1500ms, got %dms", elapsed)
	}
	var decoded map[string]any
	if jsonErr := json.Unmarshal([]byte(res.Content), &decoded); jsonErr != nil {
		t.Fatalf("invalid json response: %v (%s)", jsonErr, res.Content)
	}
	if decoded["ok"] != true || decoded["partial"] != true {
		t.Fatalf("expected ok=true and partial=true, got %s", res.Content)
	}
	summary, _ := decoded["summary"].(string)
	if !strings.Contains(summary, "Alpha") || !strings.Contains(summary, "Beta") {
		t.Fatalf("expected partial summary to keep both tool results, got %q", summary)
	}
}
