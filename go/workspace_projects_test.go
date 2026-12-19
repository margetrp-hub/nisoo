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
}
