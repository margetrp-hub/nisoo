package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkspaceProjectGrantsReadSubmitAndImmediateRevocation(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// 1. Update default project rules -> rulesRevision increments to 2.
	updBody, _ := json.Marshal(map[string]any{
		"rulesMarkdown": "必须先跑单测再提交代码",
		"sop":           []string{"npm run build", "go test ./..."},
	})
	req := httptest.NewRequest(http.MethodPut, workspaceProjectsPath+"/default", bytes.NewReader(updBody))
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, req.URL.Path) || rec.Code != http.StatusOK {
		t.Fatalf("update project failed: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Unauthorized client rejected immediately.
	if _, err := mcpProjectContextRead(context.Background(), rt.configStore.db, map[string]any{"projectId": "default", "clientId": "codex-ext"}); err == nil {
		t.Fatalf("expected unauthorized client to be rejected")
	}

	// 3. Grant readonly to codex-ext -> read succeeds & records lastReadRulesRev=2, submit denied.
	grantRO, _ := json.Marshal(map[string]any{"clientId": "codex-ext", "clientName": "Codex CLI", "accessMode": "readonly"})
	gReq := httptest.NewRequest(http.MethodPost, workspaceProjectsPath+"/default/grants", bytes.NewReader(grantRO))
	gReq.Header.Set(adminTokenHeader, rt.adminToken)
	gRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(gRec, gReq, gReq.URL.Path) || gRec.Code != http.StatusOK {
		t.Fatalf("grant readonly failed: %d %s", gRec.Code, gRec.Body.String())
	}

	readOut, err := mcpProjectContextRead(context.Background(), rt.configStore.db, map[string]any{"projectId": "default", "clientId": "codex-ext"})
	if err != nil {
		t.Fatalf("authorized readonly read failed: %v", err)
	}
	readMap := readOut.(map[string]any)
	if readMap["rulesRevision"].(int) != 2 || !strings.Contains(readMap["rulesMarkdown"].(string), "先跑单测") {
		t.Fatalf("unexpected project read output: %#v", readMap)
	}
	if _, err := mcpProjectCandidateSubmit(context.Background(), rt.configStore.db, map[string]any{
		"projectId": "default", "clientId": "codex-ext", "kind": "artifact", "title": "构建报告", "content": "全部通过",
	}); err == nil {
		t.Fatalf("expected readonly client submit to be rejected")
	}

	// 4. Upgrade to candidate_write -> submit writes pending candidate & updates lastAppliedAt.
	grantCW, _ := json.Marshal(map[string]any{"clientId": "codex-ext", "clientName": "Codex CLI", "accessMode": "candidate_write"})
	cwReq := httptest.NewRequest(http.MethodPost, workspaceProjectsPath+"/default/grants", bytes.NewReader(grantCW))
	cwReq.Header.Set(adminTokenHeader, rt.adminToken)
	cwRec := httptest.NewRecorder()
	rt.handleNativeManagement(cwRec, cwReq, cwReq.URL.Path)
	if cwRec.Code != http.StatusOK {
		t.Fatalf("upgrade grant failed: %d", cwRec.Code)
	}
	subOut, err := mcpProjectCandidateSubmit(context.Background(), rt.configStore.db, map[string]any{
		"projectId": "default", "clientId": "codex-ext", "kind": "artifact", "title": "构建报告", "content": "全部通过",
	})
	if err != nil || subOut.(map[string]any)["status"] != "pending" {
		t.Fatalf("candidate submit failed: out=%#v err=%v", subOut, err)
	}

	// Verify 3 distinct timestamps recorded (connectedAt, lastReadAt, lastAppliedAt).
	grants, _ := rt.listProjectGrants(context.Background(), "default")
	if len(grants) != 1 || grants[0].ConnectedAt == "" || grants[0].LastReadAt == "" || grants[0].LastAppliedAt == "" || grants[0].LastReadRulesRev != 2 {
		t.Fatalf("expected 3 separate evidence timestamps + rev 2, got %+v", grants)
	}

	// 5. Revoke client -> next read is immediately denied (A30).
	revokeBody, _ := json.Marshal(map[string]any{"clientId": "codex-ext", "clientName": "Codex CLI", "accessMode": "revoked"})
	rvReq := httptest.NewRequest(http.MethodPost, workspaceProjectsPath+"/default/grants", bytes.NewReader(revokeBody))
	rvReq.Header.Set(adminTokenHeader, rt.adminToken)
	rvRec := httptest.NewRecorder()
	rt.handleNativeManagement(rvRec, rvReq, rvReq.URL.Path)
	if rvRec.Code != http.StatusOK {
		t.Fatalf("revoke failed: %d", rvRec.Code)
	}
	if _, err := mcpProjectContextRead(context.Background(), rt.configStore.db, map[string]any{"projectId": "default", "clientId": "codex-ext"}); err == nil {
		t.Fatalf("revoked client was still able to read project context")
	}

	// 6. Invalid RootPath (filesystem root / blocked system dir) rejected on POST & PUT.
	badRootBody, _ := json.Marshal(map[string]any{
		"name":     "Unsafe Root",
		"rootPath": "/",
	})
	brReq := httptest.NewRequest(http.MethodPost, workspaceProjectsPath, bytes.NewReader(badRootBody))
	brReq.Header.Set(adminTokenHeader, rt.adminToken)
	brRec := httptest.NewRecorder()
	rt.handleNativeManagement(brRec, brReq, workspaceProjectsPath)
	if brRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting filesystem rootPath, got %d: %s", brRec.Code, brRec.Body.String())
	}

	// 7. Mixed-case clientId normalized to lowercase on grant upsert & MCP read.
	mixedGrant, _ := json.Marshal(map[string]any{"clientId": "Codex-Mixed", "clientName": "Codex Mixed", "accessMode": "candidate_write"})
	mReq := httptest.NewRequest(http.MethodPost, workspaceProjectsPath+"/default/grants", bytes.NewReader(mixedGrant))
	mReq.Header.Set(adminTokenHeader, rt.adminToken)
	mRec := httptest.NewRecorder()
	rt.handleNativeManagement(mRec, mReq, mReq.URL.Path)
	if mRec.Code != http.StatusOK {
		t.Fatalf("mixed-case grant failed: %d %s", mRec.Code, mRec.Body.String())
	}
	if _, err := mcpProjectContextRead(context.Background(), rt.configStore.db, map[string]any{"projectId": "default", "clientId": "CODEX-MIXED"}); err != nil {
		t.Fatalf("case-normalized MCP read failed: %v", err)
	}

	// 8. Candidate content exceeding 32000 runes is rejected on MCP & HTTP.
	oversized := strings.Repeat("甲", 32001)
	if _, err := mcpProjectCandidateSubmit(context.Background(), rt.configStore.db, map[string]any{
		"projectId": "default", "clientId": "codex-mixed", "kind": "artifact", "title": "超大候选", "content": oversized,
	}); err == nil {
		t.Fatalf("expected oversized MCP candidate content to be rejected")
	}
	candBody, _ := json.Marshal(map[string]any{
		"action": "create", "kind": "artifact", "title": "超大候选", "content": oversized,
	})
	cReq := httptest.NewRequest(http.MethodPost, workspaceProjectsPath+"/default/candidates", bytes.NewReader(candBody))
	cReq.Header.Set(adminTokenHeader, rt.adminToken)
	cRec := httptest.NewRecorder()
	rt.handleNativeManagement(cRec, cReq, cReq.URL.Path)
	if cRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting >32000-rune candidate content, got %d: %s", cRec.Code, cRec.Body.String())
	}
}
