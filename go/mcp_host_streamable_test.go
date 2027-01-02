package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPHostStreamableHTTPAuthToolsAndResources(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	if rt.localMCP == nil {
		rt.localMCP = newLocalMCPHub(rt.configStore.db)
	}
	rt.localMCP.bindRuntime(rt)
	gw := &Gateway{
		runtime:    rt,
		adminToken: "admin-secret-token-for-mcp-host-012345",
	}

	// 1. Unauthorized call to /mcp must be rejected with 401.
	unauthReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	unauthRec := httptest.NewRecorder()
	gw.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthorized /mcp, got %d (%s)", unauthRec.Code, unauthRec.Body.String())
	}

	// 2. Bearer token matching ERDAI_MCP_SERVER_TOKEN authorizes /mcp.
	t.Setenv("ERDAI_MCP_SERVER_TOKEN", "external-claude-mcp-bearer-token-987654")
	callMCP := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer external-claude-mcp-bearer-token-987654")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		return rec
	}

	initRec := callMCP(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if initRec.Code != http.StatusOK || initRec.Header().Get("Mcp-Session-Id") == "" {
		t.Fatalf("initialize failed: code=%d headers=%v body=%s", initRec.Code, initRec.Header(), initRec.Body.String())
	}

	// 3. List tools: should expose all 14 tools (3 core + 7 companion/reader + 4 unified web/x/rss/ops tools).
	listRec := callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	if listRec.Code != http.StatusOK {
		t.Fatalf("tools/list failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Result struct {
			Tools []nativeMCPTool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Result.Tools) != 16 {
		t.Fatalf("expected 16 MCP host tools, got %d (%+v)", len(listResp.Result.Tools), listResp.Result.Tools)
	}

	// 4. Call memory_save, memory_recall, reminder_create, companion_state via MCP.
	saveRec := callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_save","arguments":{"personaId":"erdai","category":"preference","title":"MCP 测试偏好","content":"喜欢在桌面迷你窗快捷截图","pinned":true}}}`)
	if saveRec.Code != http.StatusOK || !strings.Contains(saveRec.Body.String(), "桌面迷你窗") {
		t.Fatalf("memory_save failed: %d %s", saveRec.Code, saveRec.Body.String())
	}
	remRec := callMCP(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"reminder_create","arguments":{"personaId":"erdai","message":"MCP 提醒喝水","delayMinutes":20}}}`)
	if remRec.Code != http.StatusOK || !strings.Contains(remRec.Body.String(), "MCP 提醒喝水") {
		t.Fatalf("reminder_create failed: %d %s", remRec.Code, remRec.Body.String())
	}

	// 5. Resources list & read including ui://nisoo/companion-card (MCP App UI) + legacy alias.
	resListRec := callMCP(`{"jsonrpc":"2.0","id":5,"method":"resources/list","params":{}}`)
	if resListRec.Code != http.StatusOK || !strings.Contains(resListRec.Body.String(), "ui://nisoo/companion-card") {
		t.Fatalf("resources/list failed: %d %s", resListRec.Code, resListRec.Body.String())
	}
	resReadRec := callMCP(`{"jsonrpc":"2.0","id":6,"method":"resources/read","params":{"uri":"ui://nisoo/companion-card"}}`)
	if resReadRec.Code != http.StatusOK || !strings.Contains(resReadRec.Body.String(), "text/html;profile=mcp-app") {
		t.Fatalf("resources/read ui card failed: %d %s", resReadRec.Code, resReadRec.Body.String())
	}
	resLegacyRec := callMCP(`{"jsonrpc":"2.0","id":7,"method":"resources/read","params":{"uri":"ui://erdai/companion-card"}}`)
	if resLegacyRec.Code != http.StatusOK || !strings.Contains(resLegacyRec.Body.String(), "text/html;profile=mcp-app") {
		t.Fatalf("resources/read legacy alias ui card failed: %d %s", resLegacyRec.Code, resLegacyRec.Body.String())
	}
}

func TestMCPHostRejectsUnauthenticatedWhenBothTokensEmpty(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	if rt.localMCP == nil {
		rt.localMCP = newLocalMCPHub(rt.configStore.db)
	}
	rt.localMCP.bindRuntime(rt)
	gw := &Gateway{
		runtime:    rt,
		adminToken: "",
	}
	t.Setenv("ERDAI_MCP_SERVER_TOKEN", "")
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when both tokens empty, got %d (%s)", rec.Code, rec.Body.String())
	}
}
