package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCreateCompanionPersonaToolAndUndo(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := context.Background()
	adminRun := runRecord{ID: "run-role-1", IsAdmin: true, ConversationRef: "mobile:sess-role-1"}

	// Create secondary persona via conversation
	res, err := rt.executeCreateCompanionPersonaTool(ctx, adminRun, map[string]any{
		"name":        "林审 · 论文评审",
		"description": "挑剔严谨的学术逻辑评审搭子",
		"personality": "直给、抓漏洞、不客套",
		"tags":        []string{"论文", "评审"},
	})
	if err != nil {
		t.Fatalf("create_companion_persona failed: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatal(err)
	}
	pid, _ := out["personaId"].(string)
	if pid == "" || out["primaryUnchanged"] != true {
		t.Fatalf("unexpected create result: %+v", out)
	}

	// Primary default companion MUST remain unchanged (still aqi)
	primaryID, _ := rt.primaryPersonaSummary(ctx)
	if primaryID == pid {
		t.Fatalf("secondary persona creation must never hijack primary persona")
	}

	// Undo removes the newly created persona cleanly
	undoRes, err := rt.executeCreateCompanionPersonaTool(ctx, adminRun, map[string]any{
		"action":    "undo",
		"personaId": pid,
	})
	if err != nil || !strings.Contains(undoRes.Content, `"undone":true`) {
		t.Fatalf("undo failed: res=%s err=%v", undoRes.Content, err)
	}
}

func TestManageWorkspaceProjectDocsSnapshotDiffAndRollback(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := context.Background()
	adminRun := runRecord{ID: "run-proj-1", IsAdmin: true, ConversationRef: "mobile:sess-proj-1"}

	// 1. Create a brand new user-named project ("论文项目")
	cRes, err := rt.executeManageWorkspaceProjectTool(ctx, adminRun, map[string]any{
		"action":        "create_project",
		"name":          "论文项目",
		"rulesMarkdown": "# 论文规范\n保持引用可核验",
	})
	if err != nil {
		t.Fatalf("create_project failed: %v", err)
	}
	var created struct {
		Project workspaceProject `json:"project"`
	}
	if err := json.Unmarshal([]byte(cRes.Content), &created); err != nil || created.Project.ID == "" {
		t.Fatalf("unexpected create_project output: %s", cRes.Content)
	}
	projID := created.Project.ID

	// 2. Write initial v1 doc
	w1, err := rt.executeManageWorkspaceProjectTool(ctx, adminRun, map[string]any{
		"action":    "write_doc",
		"projectId": projID,
		"docPath":   "01-大纲.md",
		"content":   "# 论文大纲\n\n第一版研究思路。",
	})
	if err != nil || !strings.Contains(w1.Content, `"created":true`) {
		t.Fatalf("write_doc v1 failed: %s err=%v", w1.Content, err)
	}

	// 3. Update to v2 -> creates automatic snapshot + unified diff
	w2, err := rt.executeManageWorkspaceProjectTool(ctx, adminRun, map[string]any{
		"action":    "write_doc",
		"projectId": projID,
		"docPath":   "01-大纲.md",
		"content":   "# 论文大纲\n\n第二版精修：补齐实验对照与消融设计。",
	})
	if err != nil {
		t.Fatalf("write_doc v2 failed: %v", err)
	}
	var w2Out projectDocWriteResult
	if err := json.Unmarshal([]byte(w2.Content), &w2Out); err != nil {
		t.Fatal(err)
	}
	if w2Out.SnapshotID == "" || !strings.Contains(w2Out.Diff, "+ 第二版精修") {
		t.Fatalf("expected snapshot + diff, got %+v", w2Out)
	}

	// 4. Reject path traversal
	if _, err := rt.executeManageWorkspaceProjectTool(ctx, adminRun, map[string]any{
		"action":    "read_doc",
		"projectId": projID,
		"docPath":   "../../secret.md",
	}); err == nil {
		t.Fatal("expected path traversal rejection")
	}

	// 5. Rollback restores exact v1 content via HTTP route
	rbReq := httptest.NewRequest(http.MethodPost, workspaceProjectsPath+"/"+projID+"/docs/rollback",
		bytes.NewBufferString(`{"path":"01-大纲.md","snapshotId":"`+w2Out.SnapshotID+`"}`))
	rbReq.Header.Set(adminTokenHeader, rt.adminToken)
	rbRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rbRec, rbReq, workspaceProjectsPath+"/"+projID+"/docs/rollback") || rbRec.Code != http.StatusOK {
		t.Fatalf("rollback HTTP failed: %d %s", rbRec.Code, rbRec.Body.String())
	}
	rRes, err := rt.executeManageWorkspaceProjectTool(ctx, adminRun, map[string]any{
		"action":    "read_doc",
		"projectId": projID,
		"docPath":   "01-大纲.md",
	})
	if err != nil || !strings.Contains(rRes.Content, "第一版研究思路") {
		t.Fatalf("expected rolled-back v1 text, got %s err=%v", rRes.Content, err)
	}
}

func TestEmptySessionPruningAndProjectAssignment(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// Empty untouched ghost session
	ghost, err := rt.configStore.createCompanionSessionWithProject("aqi", "", "新对话", "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	// Pinned empty session (must survive!)
	pinned, err := rt.configStore.createCompanionSessionWithProject("aqi", "", "新对话", "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	pinTrue := true
	if _, err := rt.configStore.updateCompanionSession(pinned.ID, companionSessionPatch{Pinned: &pinTrue}); err != nil {
		t.Fatal(err)
	}
	// Session bound to a project with a message (must survive!)
	realSess, err := rt.configStore.createCompanionSessionWithProject("aqi", "proj-paper", "论文第三章", "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.appendCompanionMessage(realSess.ID, "user", "帮我改第三章", "", nil, nil, nil, ""); err != nil {
		t.Fatal(err)
	}

	deleted, err := rt.configStore.pruneEmptyCompanionSessions(0)
	if err != nil || deleted < 1 {
		t.Fatalf("expected ghost session pruned, deleted=%d err=%v", deleted, err)
	}
	if rt.configStore.companionSessionExists(ghost.ID) {
		t.Fatalf("ghost empty session %s should have been pruned", ghost.ID)
	}
	if !rt.configStore.companionSessionExists(pinned.ID) || !rt.configStore.companionSessionExists(realSess.ID) {
		t.Fatal("pinned or non-empty session must not be pruned")
	}

	// Verify GET /api/v1/chat/sessions?excludeEmpty=1 hides brand-new empty sessions too
	freshEmpty, _ := rt.configStore.createCompanionSessionWithProject("aqi", "", "新对话", "", true, false)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/sessions?excludeEmpty=1", nil)
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, "/api/v1/chat/sessions") || rec.Code != http.StatusOK {
		t.Fatalf("GET sessions failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), freshEmpty.ID) {
		t.Fatalf("excludeEmpty=1 should omit untouched empty session %s", freshEmpty.ID)
	}
	if !strings.Contains(rec.Body.String(), `"projectId":"proj-paper"`) {
		t.Fatalf("expected projectId persisted in session list: %s", rec.Body.String())
	}
	_ = time.Second
}
