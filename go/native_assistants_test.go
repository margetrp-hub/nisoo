package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNativeAssistants(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken
	for _, auth := range []string{"", "runtime"} {
		for _, method := range []string{"GET", "POST", "PUT"} {
			if r := managementRequest(t, rt, method, nativeAssistantsPath, nil, auth); r.Code != 401 {
				t.Fatal(r.Code)
			}
		}
	}
	local := func(method, forward string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, nativeAssistantsPath, nil)
		req.RemoteAddr = "127.0.0.1:4567"
		req.Header.Set(adminTokenHeader, managementAdminToken)
		req.Header.Set("X-Forwarded-For", forward)
		rec := httptest.NewRecorder()
		rt.handleNativeManagement(rec, req, nativeAssistantsPath)
		return rec
	}
	for _, r := range []*httptest.ResponseRecorder{managementRequest(t, rt, "POST", nativeAssistantsPath, nil, "admin"), local("POST", "192.0.2.1")} {
		if r.Code != 200 || !strings.Contains(r.Body.String(), `"device":"remote"`) || strings.Contains(r.Body.String(), "codex") {
			t.Fatal(r.Body.String())
		}
	}
	rt.nativeAssistants.probe.Lock()
	r := local("POST", "")
	rt.nativeAssistants.probe.Unlock()
	if r.Code != http.StatusConflict {
		t.Fatal(r.Code)
	}
	if r := local("PATCH", ""); r.Code != 405 {
		t.Fatal(r.Code)
	}
	for i := 1; i <= 2; i++ {
		rec := local("GET", "")
		var body struct{ Data assistantManifest }
		if json.Unmarshal(rec.Body.Bytes(), &body) != nil {
			t.Fatal("bad response")
		}
		m := body.Data
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || m.SchemaVersion != 1 || m.Revision != uint64(i) || m.Device != "core" || m.ExecutionEnabled || len(m.Items) != 6 || m.ExpiresAt.Sub(m.CheckedAt) != 5*time.Minute {
			t.Fatal(rec.Body.String())
		}
		for _, a := range m.Items {
			if a.Status != "detected" && a.Status != "missing" || a.Version != "" {
				t.Fatal(a)
			}
		}
		if strings.Contains(rec.Body.String(), managementAdminToken) || strings.Contains(rec.Body.String(), `\\`) {
			t.Fatal("private fields exposed")
		}
	}
}

func TestNativeApprovalWaiterNotifiedBySingleAuthorityDecide(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	rec, err := rt.upsertExecutionReceipt(t.Context(), executionReceiptRecord{
		SessionID: "sess-stream-1",
		Source:    "antigravity",
		EventID:   "ev-perm-live",
		Seq:       1,
		Kind:      "approval_card",
		State:     "pending",
		ExpiresAt: time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339),
		Payload:   map[string]any{"target": "README.md", "scope": "edit"},
	})
	if err != nil {
		t.Fatalf("create pending approval receipt: %v", err)
	}
	ch := rt.registerApprovalWaiter(rec.ID)
	defer rt.unregisterApprovalWaiter(rec.ID)

	resp := managementRequest(t, rt, http.MethodPost, approvalsDecidePath, map[string]any{
		"id":            rec.ID,
		"actionVersion": rec.ActionVersion,
		"decision":      "approve",
		"actorDevice":   "desktop-win",
	}, "admin")
	if resp.Code != http.StatusOK {
		t.Fatalf("decide status=%d body=%s", resp.Code, resp.Body.String())
	}
	select {
	case state := <-ch:
		if state != "approved" {
			t.Fatalf("expected waiter state approved, got %q", state)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for approval notification")
	}
}
