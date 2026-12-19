package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChatNativeTurnValidationAndUnconfiguredGuard(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// 1. Sensitive prompt rejected before invoking any CLI.
	fakeKey := strings.Join([]string{"api", "_key=sk", "-test", "-fixture-1234567890"}, "")
	badBody, _ := json.Marshal(map[string]any{
		"agent":    "codex",
		"question": "use " + fakeKey,
	})
	req := httptest.NewRequest(http.MethodPost, chatNativeTurnPath, bytes.NewReader(badBody))
	req.RemoteAddr = "127.0.0.1:50001"
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, chatNativeTurnPath) {
		t.Fatalf("expected chat native turn route handled")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for sensitive prompt, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Non-loopback remote request rejected with 403 local_only.
	goodBody, _ := json.Marshal(map[string]any{
		"agent":    "codex",
		"question": "check build",
	})
	remoteReq := httptest.NewRequest(http.MethodPost, chatNativeTurnPath, bytes.NewReader(goodBody))
	remoteReq.RemoteAddr = "198.51.100.10:50001"
	remoteReq.Header.Set(adminTokenHeader, rt.adminToken)
	remoteRec := httptest.NewRecorder()
	rt.handleNativeManagement(remoteRec, remoteReq, chatNativeTurnPath)
	if remoteRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback native turn, got %d: %s", remoteRec.Code, remoteRec.Body.String())
	}

	// 3. Unconfigured local codex provider returns 412 with actionable hint.
	localReq := httptest.NewRequest(http.MethodPost, chatNativeTurnPath, bytes.NewReader(goodBody))
	localReq.RemoteAddr = "127.0.0.1:50002"
	localReq.Header.Set(adminTokenHeader, rt.adminToken)
	localRec := httptest.NewRecorder()
	rt.handleNativeManagement(localRec, localReq, chatNativeTurnPath)
	if localRec.Code != http.StatusPreconditionFailed || !strings.Contains(localRec.Body.String(), "native_assistant_unconfigured") {
		t.Fatalf("expected 412 native_assistant_unconfigured, got %d: %s", localRec.Code, localRec.Body.String())
	}

	// 4. Revoked project grant fails closed with 403 project_access_revoked BEFORE loading rules/assets or spawning CLI.
	grantBody, _ := json.Marshal(map[string]any{
		"clientId":   "Antigravity",
		"clientName": "Antigravity CLI",
		"accessMode": "revoked",
	})
	gReq := httptest.NewRequest(http.MethodPost, workspaceProjectsPath+"/default/grants", bytes.NewReader(grantBody))
	gReq.Header.Set(adminTokenHeader, rt.adminToken)
	gRec := httptest.NewRecorder()
	rt.handleNativeManagement(gRec, gReq, gReq.URL.Path)
	if gRec.Code != http.StatusOK {
		t.Fatalf("create revoked grant failed: %d %s", gRec.Code, gRec.Body.String())
	}

	revokedTurnBody, _ := json.Marshal(map[string]any{
		"agent":               "antigravity",
		"question":            "read project rules",
		"projectId":           "default",
		"includeProjectRules": true,
	})
	revReq := httptest.NewRequest(http.MethodPost, chatNativeTurnPath, bytes.NewReader(revokedTurnBody))
	revReq.RemoteAddr = "127.0.0.1:50003"
	revReq.Header.Set(adminTokenHeader, rt.adminToken)
	revRec := httptest.NewRecorder()
	rt.handleNativeManagement(revRec, revReq, chatNativeTurnPath)
	if revRec.Code != http.StatusForbidden || !strings.Contains(revRec.Body.String(), "project_access_revoked") {
		t.Fatalf("expected 403 project_access_revoked for revoked grant, got %d: %s", revRec.Code, revRec.Body.String())
	}
}
