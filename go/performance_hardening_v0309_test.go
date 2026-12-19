package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestDeliveryWakeSignaledOnProgressAndImmediateTerminal(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	drain := func() {
		for {
			select {
			case <-rt.deliveryWake:
			default:
				return
			}
		}
	}

	now := time.Now().UTC()
	run := insertHonestyTestRun(t, rt, "run-wake-test", "conv-wake", "sender-w", "group", "running", now)

	drain()
	if err := rt.enqueueDelivery(run, agentReply{Text: "接单啦，马上去拍！"}, "progress", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-rt.deliveryWake:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected immediate deliveryWake after progress enqueue")
	}

	drain()
	if err := rt.enqueueDelivery(run, agentReply{Text: "图好了。"}, "terminal", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-rt.deliveryWake:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected immediate deliveryWake after zero-delay terminal enqueue")
	}
}

func TestMCPToolDiscoveryUsesTTLCacheAndInvalidatesOnUpdate(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	cfgJSON, _ := json.Marshal(map[string]any{
		"allowedTools":       []string{"search_docs"},
		"allowedAuthorities": []string{"member", "admin"},
		"approvalMode":       "auto",
		"timeoutSeconds":     3,
	})
	if _, err := rt.configStore.db.Exec(
		`INSERT INTO mcp_servers (id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json, created_at, updated_at)
		 VALUES ('srv-cache', 'Cache Docs', 'http', 'https://127.0.0.1:1/mcp', '', '[]', 'docs_', 1, ?, ?, ?)`,
		string(cfgJSON), now, now,
	); err != nil {
		t.Fatal(err)
	}

	policy := runtimeMCPServer{
		ID:             "srv-cache",
		Name:           "Cache Docs",
		Transport:      "http",
		ApprovalMode:   "auto",
		AllowedTools:   []string{"search_docs"},
		TimeoutSeconds: 3,
	}
	cacheKey := "srv-cache|" + now + "|admin|search_docs"
	rt.mcpDiscoverMu.Lock()
	rt.mcpDiscoverCache[cacheKey] = mcpDiscoverCacheEntry{
		expiresAt: time.Now().Add(time.Minute),
		tools: []nativeMCPTool{{
			Name:        "search_docs",
			Description: "cached search docs",
			InputSchema: map[string]any{"type": "object"},
		}},
	}
	rt.mcpDiscoverMu.Unlock()

	got, err := rt.discoverNativeMCPTools(context.Background(), policy, "admin", true)
	if err != nil {
		t.Fatalf("expected cached MCP discovery without dialing blocked endpoint, got err=%v", err)
	}
	if len(got) != 1 || got[0].Name != "search_docs" {
		t.Fatalf("unexpected cached MCP tools: %+v", got)
	}
	// Mutating returned schema must not corrupt cached copy.
	got[0].InputSchema["mutated"] = true
	gotAgain, err := rt.discoverNativeMCPTools(context.Background(), policy, "admin", true)
	if err != nil || gotAgain[0].InputSchema["mutated"] != nil {
		t.Fatalf("expected deep-cloned cached MCP schema, err=%v got=%+v", err, gotAgain)
	}

	// Bumping mcp_servers.updated_at invalidates cache key and falls through to transport dial.
	later := time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`UPDATE mcp_servers SET updated_at = ? WHERE id = 'srv-cache'`, later); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.discoverNativeMCPTools(context.Background(), policy, "admin", true); err == nil {
		t.Fatalf("expected cache miss after updated_at bump to hit blocked loopback check")
	}
}

func TestAllReadOnlyToolCallsRecognizesReadOnlyMCPTools(t *testing.T) {
	makeCalls := func(names ...string) []chatToolCall {
		calls := make([]chatToolCall, len(names))
		for i, name := range names {
			calls[i].Function.Name = name
		}
		return calls
	}
	if !allReadOnlyToolCalls(makeCalls("cloudflare_search_docs", "docs_get_library_docs", "watch_query_status")) {
		t.Fatalf("expected read-only MCP query tools to allow parallel execution")
	}
	if allReadOnlyToolCalls(makeCalls("cloudflare_search_docs", "github_create_issue")) {
		t.Fatalf("expected mutating MCP tool to disable read-only parallel batch")
	}
	if allReadOnlyToolCalls(makeCalls("local_run_command")) {
		t.Fatalf("expected run_ tool to be treated as non-read-only")
	}
}
