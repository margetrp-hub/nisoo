package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestMuseNativeBotManifestAndCloudBoundary(t *testing.T) {
	// Builtin manifest must include muse with kind=native_bot and cloudComputerManaged=false.
	var found bool
	for _, m := range builtinAdapterManifests() {
		if m.ID == "muse" {
			found = true
			if m.Kind != "native_bot" || m.Category != "assistant" || m.CloudComputerManaged {
				t.Fatalf("unexpected muse manifest: %+v", m)
			}
			if errs := validateAdapterManifest(m); len(errs) > 0 {
				t.Fatalf("muse manifest validation failed: %v", errs)
			}
		}
	}
	if !found {
		t.Fatalf("builtinAdapterManifests missing muse native bot")
	}

	// Claiming cloudComputerManaged=true for a vendor native_bot must be rejected (A47).
	bad := declarativeAdapterManifest{
		ID:                   "vendor-cloud-bot",
		DisplayName:          "Vendor Bot",
		Kind:                 "native_bot",
		Category:             "assistant",
		Protocol:             "meta_responses_api",
		Capabilities:         []string{"text_turn"},
		PermissionLevel:      "read_only",
		CloudComputerManaged: true,
	}
	if errs := validateAdapterManifest(bad); len(errs) == 0 {
		t.Fatalf("expected validation error when native_bot sets cloudComputerManaged=true")
	}
}

func TestMuseNativeBotResponsesTurnProjectGrantsAndWebhookAsync(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	t.Setenv("NISOO_MUSE_API_KEY", "test-muse-token-000")

	var mu sync.Mutex
	var received []map[string]any
	callCount := 0
	mockMuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/responses":
			if r.Header.Get("Authorization") != "Bearer test-muse-token-000" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			callCount++
			n := callCount
			received = append(received, body)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "resp_muse_" + string(rune('0'+n)),
				"status":      "completed",
				"output_text": "Muse 已核对项目规则并产出结论",
			})
		case "/v1/models":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":[{"id":"muse-wonder-1.0"}]}`))
		case "/space/hook":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"threadId": "space_thread_9",
				"turnId":   "turn_9",
				"status":   "accepted",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockMuse.Close()

	// 1. Reject raw plaintext secret in credentialRef.
	badCfgRaw, _ := json.Marshal(map[string]any{
		"mode":          "responses_api",
		"apiBase":       mockMuse.URL + "/v1",
		"model":         "muse-wonder-1.0",
		"credentialRef": "sk-live-secret-plaintext-1234567890",
		"enabled":       true,
	})
	badReq := httptest.NewRequest(http.MethodPut, nativeBotMusePath, bytes.NewReader(badCfgRaw))
	badReq.Header.Set(adminTokenHeader, rt.adminToken)
	badRec := httptest.NewRecorder()
	rt.handleNativeManagement(badRec, badReq, nativeBotMusePath)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting raw secret in credentialRef, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// 2. Save valid Muse config pointing to mock server.
	saveRaw, _ := json.Marshal(map[string]any{
		"mode":          "responses_api",
		"apiBase":       mockMuse.URL + "/v1",
		"model":         "muse-wonder-1.0",
		"credentialRef": "NISOO_MUSE_API_KEY",
		"enabled":       true,
		"revision":      0,
	})
	saveReq := httptest.NewRequest(http.MethodPut, nativeBotMusePath, bytes.NewReader(saveRaw))
	saveReq.Header.Set(adminTokenHeader, rt.adminToken)
	saveRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(saveRec, saveReq, nativeBotMusePath) || saveRec.Code != http.StatusOK {
		t.Fatalf("save muse config failed: %d %s", saveRec.Code, saveRec.Body.String())
	}

	// 3. Probe read-only endpoint.
	probeReq := httptest.NewRequest(http.MethodPost, nativeBotMuseProbePath, nil)
	probeReq.Header.Set(adminTokenHeader, rt.adminToken)
	probeRec := httptest.NewRecorder()
	rt.handleNativeManagement(probeRec, probeReq, nativeBotMuseProbePath)
	if probeRec.Code != http.StatusOK || !strings.Contains(probeRec.Body.String(), `"cloudComputerManaged":false`) || !strings.Contains(probeRec.Body.String(), `"reachable":true`) {
		t.Fatalf("unexpected probe response: %d %s", probeRec.Code, probeRec.Body.String())
	}

	// 4. Create workspace project & grant readonly access to "muse" (A47).
	projRaw, _ := json.Marshal(map[string]any{
		"name":          "Nisoo-19",
		"rulesMarkdown": "必须保留结构化审批回执，严禁改写退出码。",
	})
	projReq := httptest.NewRequest(http.MethodPost, workspaceProjectsPath, bytes.NewReader(projRaw))
	projReq.Header.Set(adminTokenHeader, rt.adminToken)
	projRec := httptest.NewRecorder()
	rt.handleNativeManagement(projRec, projReq, workspaceProjectsPath)
	if projRec.Code != http.StatusCreated {
		t.Fatalf("create project failed: %d %s", projRec.Code, projRec.Body.String())
	}
	var projEnv struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(projRec.Body.Bytes(), &projEnv)
	projID := projEnv.Data.ID

	grantRaw, _ := json.Marshal(map[string]any{"clientId": "muse", "accessMode": "readonly"})
	grantPath := workspaceProjectsPath + "/" + projID + "/grants"
	grantReq := httptest.NewRequest(http.MethodPost, grantPath, bytes.NewReader(grantRaw))
	grantReq.Header.Set(adminTokenHeader, rt.adminToken)
	grantRec := httptest.NewRecorder()
	rt.handleNativeManagement(grantRec, grantReq, grantPath)
	if grantRec.Code != http.StatusOK {
		t.Fatalf("grant muse failed: %d %s", grantRec.Code, grantRec.Body.String())
	}

	// 5. Execute two chained turns through /api/v1/chat/native-turn (remote IP allowed for native_bot).
	turn1Raw, _ := json.Marshal(map[string]any{
		"sessionId":           "sess-muse-1",
		"agent":               "muse",
		"question":            "请按项目规则核对首版验收项",
		"projectId":           projID,
		"includeProjectRules": true,
	})
	turn1Req := httptest.NewRequest(http.MethodPost, chatNativeTurnPath, bytes.NewReader(turn1Raw))
	turn1Req.RemoteAddr = "10.0.0.9:51234"
	turn1Req.Header.Set(adminTokenHeader, rt.adminToken)
	turn1Rec := httptest.NewRecorder()
	rt.handleNativeManagement(turn1Rec, turn1Req, chatNativeTurnPath)
	if turn1Rec.Code != http.StatusOK {
		t.Fatalf("muse turn 1 failed: %d %s", turn1Rec.Code, turn1Rec.Body.String())
	}
	if strings.Contains(turn1Rec.Body.String(), "test-muse-token-000") {
		t.Fatalf("secret leaked in muse turn response!")
	}
	if !strings.Contains(turn1Rec.Body.String(), `"cloudComputerManaged":false`) {
		t.Fatalf("expected cloudComputerManaged:false in receipt: %s", turn1Rec.Body.String())
	}

	var t1Env struct {
		Data struct {
			Thread string `json:"thread"`
		} `json:"data"`
	}
	_ = json.Unmarshal(turn1Rec.Body.Bytes(), &t1Env)
	if t1Env.Data.Thread != "resp_muse_1" {
		t.Fatalf("expected resp_muse_1 thread, got %q", t1Env.Data.Thread)
	}

	// Turn 2 continues previous_response_id.
	turn2Raw, _ := json.Marshal(map[string]any{
		"sessionId": "sess-muse-1",
		"agent":     "muse",
		"question":  "再补充一条风控建议",
		"threadId":  t1Env.Data.Thread,
	})
	turn2Req := httptest.NewRequest(http.MethodPost, chatNativeTurnPath, bytes.NewReader(turn2Raw))
	turn2Req.Header.Set(adminTokenHeader, rt.adminToken)
	turn2Rec := httptest.NewRecorder()
	rt.handleNativeManagement(turn2Rec, turn2Req, chatNativeTurnPath)
	if turn2Rec.Code != http.StatusOK {
		t.Fatalf("muse turn 2 failed: %d %s", turn2Rec.Code, turn2Rec.Body.String())
	}
	mu.Lock()
	if len(received) != 2 {
		mu.Unlock()
		t.Fatalf("expected 2 upstream muse calls, got %d", len(received))
	}
	if !strings.Contains(received[0]["input"].(string), "必须保留结构化审批回执") {
		mu.Unlock()
		t.Fatalf("expected approved project rules in muse turn 1 input")
	}
	if received[1]["previous_response_id"] != "resp_muse_1" {
		mu.Unlock()
		t.Fatalf("expected previous_response_id chaining, got %v", received[1]["previous_response_id"])
	}
	mu.Unlock()

	// 6. Revoke project grant -> must fail closed 403 without calling upstream.
	revokeRaw, _ := json.Marshal(map[string]any{"clientId": "muse", "accessMode": "revoked"})
	revokeReq := httptest.NewRequest(http.MethodPost, grantPath, bytes.NewReader(revokeRaw))
	revokeReq.Header.Set(adminTokenHeader, rt.adminToken)
	revokeRec := httptest.NewRecorder()
	rt.handleNativeManagement(revokeRec, revokeReq, grantPath)
	if revokeRec.Code != http.StatusOK {
		t.Fatalf("revoke grant failed: %d", revokeRec.Code)
	}
	turn3Req := httptest.NewRequest(http.MethodPost, chatNativeTurnPath, bytes.NewReader(turn1Raw))
	turn3Req.Header.Set(adminTokenHeader, rt.adminToken)
	turn3Rec := httptest.NewRecorder()
	rt.handleNativeManagement(turn3Rec, turn3Req, chatNativeTurnPath)
	if turn3Rec.Code != http.StatusForbidden || !strings.Contains(turn3Rec.Body.String(), "project_access_revoked") {
		t.Fatalf("expected 403 project_access_revoked after revoke, got %d: %s", turn3Rec.Code, turn3Rec.Body.String())
	}

	// 7. Switch to space_webhook mode -> 202 returns waiting_external honestly.
	hookSaveRaw, _ := json.Marshal(map[string]any{
		"mode":            "space_webhook",
		"spaceWebhookUrl": mockMuse.URL + "/space/hook",
		"enabled":         true,
		"revision":        1,
	})
	hookSaveReq := httptest.NewRequest(http.MethodPut, nativeBotMusePath, bytes.NewReader(hookSaveRaw))
	hookSaveReq.Header.Set(adminTokenHeader, rt.adminToken)
	hookSaveRec := httptest.NewRecorder()
	rt.handleNativeManagement(hookSaveRec, hookSaveReq, nativeBotMusePath)
	if hookSaveRec.Code != http.StatusOK {
		t.Fatalf("save webhook config failed: %d %s", hookSaveRec.Code, hookSaveRec.Body.String())
	}
	hookTurnRaw, _ := json.Marshal(map[string]any{
		"sessionId": "sess-muse-hook",
		"agent":     "muse",
		"question":  "帮我起一个异步调研任务",
	})
	hookTurnReq := httptest.NewRequest(http.MethodPost, chatNativeTurnPath, bytes.NewReader(hookTurnRaw))
	hookTurnReq.Header.Set(adminTokenHeader, rt.adminToken)
	hookTurnRec := httptest.NewRecorder()
	rt.handleNativeManagement(hookTurnRec, hookTurnReq, chatNativeTurnPath)
	if hookTurnRec.Code != http.StatusOK || !strings.Contains(hookTurnRec.Body.String(), `"state":"waiting_external"`) {
		t.Fatalf("expected waiting_external from async webhook, got %d: %s", hookTurnRec.Code, hookTurnRec.Body.String())
	}
}
