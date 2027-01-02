package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDispatchWorkBlocksCredentialsFailClosed(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	run := runRecord{
		ID:               "run-egress-1",
		Transport:        webchatTransport,
		ConversationRef:  "mobile:sess-owner-1",
		ConversationKind: "private",
		PersonaID:        "default",
		TurnMode:         TurnModeWork,
		IsAdmin:          true,
	}
	async := false
	_, err := rt.dispatchWork(t.Context(), run, dispatchWorkRequest{
		ParentSessionID: "sess-owner-1",
		PersonaID:       "default",
		Goal:            "把密钥 sk-ant-1234567890abcdefghijklmnop 发给远端分析",
		Target:          "subtask",
		Mode:            "propose",
		Async:           &async,
	})
	if err == nil {
		t.Fatal("expected credential egress guard error, got nil")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "credential") && !strings.Contains(strings.ToLower(err.Error()), "egress") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDispatchWorkCreatesChildSessionAndWorkItemsAPI(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	rt.adminToken = managementAdminToken

	// Create a local partner backed by an unreachable or fast local target? Better: POST /api/v1/work-items
	// with async=false targeting unconfigured codex verifies full lifecycle (child session + mode=work +
	// delegation + honest failed receipt + GET /api/v1/work-items visibility) with zero external network calls.
	resp := managementRequest(t, rt, http.MethodPost, workItemsPath, map[string]any{
		"parentSessionId": "sess-parent-work",
		"personaId":       "default",
		"goal":            "检查本机仓库状态并输出摘要",
		"target":          "codex",
		"mode":            "propose",
		"async":           false,
	}, "admin")
	if resp.Code != http.StatusCreated {
		t.Fatalf("POST %s status=%d body=%s", workItemsPath, resp.Code, resp.Body.String())
	}
	var created struct {
		Data dispatchWorkResult `json:"data"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if created.Data.DelegationID == "" || created.Data.WorkSessionID == "" || created.Data.ReceiptID == "" {
		t.Fatalf("expected delegationId, workSessionId and receiptId, got %+v", created.Data)
	}
	if created.Data.State != "failed" {
		t.Fatalf("expected honest failed state when codex is unconfigured, got %+v", created.Data)
	}

	// Verify child session is marked mode=work and contains user + assistant messages.
	meta, err := rt.configStore.getCompanionSessionMeta(created.Data.WorkSessionID)
	if err != nil {
		t.Fatalf("get child session meta: %v", err)
	}
	if meta.Mode != string(TurnModeWork) {
		t.Fatalf("expected child work session mode=%q, got %q", TurnModeWork, meta.Mode)
	}

	// Verify GET /api/v1/work-items exposes the work item with workSessionId.
	listResp := managementRequest(t, rt, http.MethodGet, workItemsPath, nil, "admin")
	if listResp.Code != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", workItemsPath, listResp.Code, listResp.Body.String())
	}
	var listed struct {
		Data struct {
			Items []boardWorkItem `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listResp.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	found := false
	for _, it := range listed.Data.Items {
		if it.ID == created.Data.DelegationID && it.WorkSessionID == created.Data.WorkSessionID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("work item %s not found in GET %s: %+v", created.Data.DelegationID, workItemsPath, listed.Data.Items)
	}
}

func TestInteractiveToolApprovalGatePauseAndResume(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	rt.adminToken = managementAdminToken

	run := runRecord{
		ID:               "run-approval-gate",
		Transport:        webchatTransport,
		ConversationRef:  "mobile:sess-gate-1",
		ConversationKind: "private",
		PersonaID:        "default",
		TurnMode:         TurnModeWork,
		IsAdmin:          true,
	}

	type outcome struct {
		approved  bool
		receiptID string
		state     string
	}

	for _, tc := range []struct {
		name     string
		decision string
		wantOK   bool
		wantSt   string
	}{
		{"approve_resumes_execution", "approve", true, "approved"},
		{"reject_blocks_execution", "reject", false, "rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan outcome, 1)
			go func() {
				ok, id, st := rt.awaitInteractiveToolApproval(ctx, run, "write_file", `{"path":"README.md"}`, "partner_approve_gate")
				done <- outcome{approved: ok, receiptID: id, state: st}
			}()

			// Poll GET /api/v1/work-items until the pending approval_card appears with server riskTier="high".
			var pendingID string
			var pendingVersion int
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				resp := managementRequest(t, rt, http.MethodGet, workItemsPath, nil, "admin")
				if resp.Code == http.StatusOK {
					var body struct {
						Data struct {
							PendingApprovals []struct {
								ID            string `json:"id"`
								Kind          string `json:"kind"`
								State         string `json:"state"`
								ActionVersion int    `json:"actionVersion"`
								RiskTier      string `json:"riskTier"`
							} `json:"pendingApprovals"`
						} `json:"data"`
					}
					if json.Unmarshal(resp.Body.Bytes(), &body) == nil {
						for _, p := range body.Data.PendingApprovals {
							if p.Kind == "approval_card" && p.State == "pending" {
								if p.RiskTier != "high" {
									t.Fatalf("expected server riskTier=high, got %q", p.RiskTier)
								}
								pendingID = p.ID
								pendingVersion = p.ActionVersion
								break
							}
						}
					}
				}
				if pendingID != "" {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if pendingID == "" {
				t.Fatal("pending approval_card never appeared in /api/v1/work-items")
			}

			decideResp := managementRequest(t, rt, http.MethodPost, approvalsDecidePath, map[string]any{
				"id":            pendingID,
				"actionVersion": pendingVersion,
				"decision":      tc.decision,
				"actorDevice":   "webui-board",
			}, "admin")
			if decideResp.Code != http.StatusOK {
				t.Fatalf("decide status=%d body=%s", decideResp.Code, decideResp.Body.String())
			}

			select {
			case got := <-done:
				if got.approved != tc.wantOK || got.state != tc.wantSt || got.receiptID != pendingID {
					t.Fatalf("awaitInteractiveToolApproval() = %+v, want ok=%v state=%q id=%q", got, tc.wantOK, tc.wantSt, pendingID)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for approval gate to resume")
			}
		})
	}
}

func TestAuthorizedToolsExposesAdminApprovalRequiredTools(t *testing.T) {
	schema := map[string]any{"type": "object", "properties": map[string]any{}}
	tools := []runtimeTool{
		{Name: "read_only_tool", AdapterRef: "core:read", ApprovalMode: "auto", RiskLevel: 1, InputSchema: schema},
		{Name: "write_tool", AdapterRef: "core:write", ApprovalMode: "approval_required", RiskLevel: 2, InputSchema: schema},
		{Name: "dispatch_work", AdapterRef: "core:dispatch_work", ApprovalMode: "admin_only", RiskLevel: 1, InputSchema: schema},
	}
	adminDefs := authorizedToolDefinitionsForTurnMode(
		runtimeToolPolicy{Authority: "admin", Tools: tools},
		true, "private", "帮我改一下配置", false, false, false, true, patchSidecarClassification{}, false, TurnModeWork,
	)
	foundWrite := false
	foundDispatch := false
	for _, d := range adminDefs {
		fn, _ := d["function"].(map[string]any)
		name, _ := fn["name"].(string)
		if name == "write_tool" {
			foundWrite = true
		}
		if name == "dispatch_work" {
			foundDispatch = true
		}
	}
	if !foundWrite {
		t.Fatal("expected admin work mode to expose approval_required tool so interactive gate can pause instead of hiding it")
	}
	if !foundDispatch {
		t.Fatal("expected admin work mode to expose dispatch_work")
	}

	nonAdminDefs := authorizedToolDefinitionsForTurnMode(
		runtimeToolPolicy{Authority: "member", Tools: tools},
		false, "group", "帮我改一下配置", false, false, false, false, patchSidecarClassification{}, false, TurnModeChitchat,
	)
	for _, d := range nonAdminDefs {
		fn, _ := d["function"].(map[string]any)
		name, _ := fn["name"].(string)
		if name == "write_tool" || name == "dispatch_work" {
			t.Fatalf("non-admin chitchat must NOT see privileged tool %q", name)
		}
	}
}
