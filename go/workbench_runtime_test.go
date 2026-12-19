package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkbenchPrivacyAndHTTPGuards(t *testing.T) {
	rt := newManagementRuntime(t)

	spaceDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(spaceDir, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spaceDir, ".env"), []byte("TOKEN=topsecret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spaceDir, "notes", "public-note.md"), []byte("---\ntitle: 开源设计笔记\n---\n\n- [ ] 做移动端适配\n\n正文内容。"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spaceDir, "notes", "secret-local.md"), []byte("---\ntitle: 个人私钥\nprivacy: local_only\n---\n\n私有内容。"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Unauthorized HTTP request to /api/v1/workbench/overview must be rejected (401).
	unauthRec := managementRequest(t, rt, http.MethodGet, "/api/v1/workbench/overview", nil, "")
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated workbench GET, got %d", unauthRec.Code)
	}

	// 2. Authorized admin can bind workspaceDir and fetch overview & notes.
	putRes := managementRequest(t, rt, http.MethodPut, "/api/v1/workbench/config", map[string]any{
		"experienceMode":         "geek",
		"workspaceDir":           spaceDir,
		"foregroundSenseEnabled": false,
	}, "admin")
	if putRes.Code != http.StatusOK {
		t.Fatalf("PUT workbench config failed: %d %s", putRes.Code, putRes.Body.String())
	}

	ovRes := managementRequest(t, rt, http.MethodGet, "/api/v1/workbench/overview?refresh=1", nil, "admin")
	if ovRes.Code != http.StatusOK || !strings.Contains(ovRes.Body.String(), "开源设计笔记") {
		t.Fatalf("unexpected overview response: %d %s", ovRes.Code, ovRes.Body.String())
	}

	// 3. Tool permission hard lock: group chat (even admin) MUST NOT see or execute personal_space.
	policy := runtimeToolPolicy{
		Authority: "admin",
		Tools:     []runtimeTool{personalSpaceRuntimeTool()},
	}
	groupDefs := authorizedToolDefinitionsInConversation(policy, true, "group", "查一下我的笔记", false)
	if len(groupDefs) != 0 {
		t.Fatalf("personal_space must not be exposed in group conversations: %+v", groupDefs)
	}
	groupExec := rt.executeToolCall(
		context.Background(),
		runRecord{ID: "r-grp", IsAdmin: true, ConversationKind: "group"},
		"查一下我的笔记",
		policy,
		nil,
		chatToolCall{Function: struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}{Name: "personal_space", Arguments: `{"action":"search","query":""}`}},
	)
	if !strings.Contains(groupExec.Content, "approval_required") {
		t.Fatalf("expected group execution of personal_space to be blocked, got %s", groupExec.Content)
	}

	// 4. Admin in private chat CAN execute personal_space, but NEVER receives local_only note or .env.
	privDefs := authorizedToolDefinitionsInConversation(policy, true, "private", "查一下我的笔记", false)
	if len(privDefs) != 1 {
		t.Fatalf("expected personal_space exposed to admin in private chat, got %d", len(privDefs))
	}
	privSearch := rt.executeToolCall(
		context.Background(),
		runRecord{ID: "r-priv", IsAdmin: true, ConversationKind: "private"},
		"查一下我的笔记",
		policy,
		nil,
		chatToolCall{Function: struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}{Name: "personal_space", Arguments: `{"action":"search","query":""}`}},
	)
	if strings.Contains(privSearch.Content, "secret-local") || strings.Contains(privSearch.Content, "个人私钥") {
		t.Fatalf("local_only note leaked through AI tool search: %s", privSearch.Content)
	}
	if !strings.Contains(privSearch.Content, "开源设计笔记") {
		t.Fatalf("expected public note in AI tool search, got %s", privSearch.Content)
	}

	// 5. .erdai-assets.json must NEVER be readable via AI personal_space tool, and overview hides local_only counts.
	if err := os.WriteFile(filepath.Join(spaceDir, ".erdai-assets.json"), []byte(`[{"host":"secret-vps"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spaceDir, "notes", "private-diary.md"), []byte("---\ntitle: 私密日记\nprivacy: local_only\n---\n\n- [ ] 私密待办\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt.workbenchMu.Lock()
	if rt.workbenchEng != nil {
		rt.workbenchEng.Invalidate()
	}
	rt.workbenchMu.Unlock()
	assetsRead := rt.executeToolCall(
		context.Background(),
		runRecord{ID: "r-priv-assets", IsAdmin: true, ConversationKind: "private"},
		"读取资产文件",
		policy,
		nil,
		chatToolCall{Function: struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}{Name: "personal_space", Arguments: `{"action":"read","path":".erdai-assets.json"}`}},
	)
	if strings.Contains(assetsRead.Content, "secret-vps") {
		t.Fatalf(".erdai-assets.json leaked through AI personal_space read: %s", assetsRead.Content)
	}
	ovTool := rt.executeToolCall(
		context.Background(),
		runRecord{ID: "r-priv-ov", IsAdmin: true, ConversationKind: "private"},
		"查看空间概览",
		policy,
		nil,
		chatToolCall{Function: struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}{Name: "personal_space", Arguments: `{"action":"overview"}`}},
	)
	if !strings.Contains(ovTool.Content, `"totalNotes":1`) || !strings.Contains(ovTool.Content, `"openGoals":1`) {
		t.Fatalf("AI overview leaked local_only note or goal counts: %s", ovTool.Content)
	}
}
