package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExecutionReceiptsIdempotencyMonotonicAndConcurrentApprovalConflict(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// 1. Create pending approval card.
	exp := time.Now().UTC().Add(10 * time.Minute).Format(time.RFC3339)
	rec, err := rt.upsertExecutionReceipt(context.Background(), executionReceiptRecord{
		SessionID:     "sess-1",
		Source:        "codex",
		EventID:       "ev-approve-1",
		Seq:           1,
		Kind:          "approval_card",
		State:         "pending",
		ActionVersion: 1,
		ExpiresAt:     exp,
		Payload:       map[string]any{"target": "notes/test.md", "scope": "local_write"},
	})
	if err != nil {
		t.Fatalf("create approval receipt: %v", err)
	}

	// 2. Concurrent dual-client approve race -> exactly one 200 and one 409.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload, _ := json.Marshal(map[string]any{
				"id":            rec.ID,
				"actionVersion": 1,
				"decision":      "approve",
				"actorDevice":   map[int]string{0: "desktop", 1: "mobile"}[idx],
			})
			req := httptest.NewRequest(http.MethodPost, approvalsDecidePath, bytes.NewReader(payload))
			req.Header.Set(adminTokenHeader, rt.adminToken)
			rr := httptest.NewRecorder()
			rt.handleNativeManagement(rr, req, approvalsDecidePath)
			codes[idx] = rr.Code
		}(i)
	}
	wg.Wait()
	okCount, conflictCount := 0, 0
	for _, c := range codes {
		if c == http.StatusOK {
			okCount++
		} else if c == http.StatusConflict {
			conflictCount++
		}
	}
	if okCount != 1 || conflictCount != 1 {
		t.Fatalf("expected exactly one 200 and one 409 in dual-client race, got %v", codes)
	}

	// 3. Monotonic terminal state protection: replaying a late "pending" event must NOT roll back "approved".
	replayed, err := rt.upsertExecutionReceipt(context.Background(), executionReceiptRecord{
		SessionID: "sess-1",
		Source:    "codex",
		EventID:   "ev-approve-1",
		Seq:       1,
		Kind:      "approval_card",
		State:     "pending",
	})
	if err != nil || replayed.State != "approved" {
		t.Fatalf("terminal state rolled back on replay: state=%q err=%v", replayed.State, err)
	}

	// 4. Expired approval must fail closed with 409 approval_expired.
	expiredRec, err := rt.upsertExecutionReceipt(context.Background(), executionReceiptRecord{
		SessionID:     "sess-1",
		Source:        "codex",
		EventID:       "ev-expired-1",
		Seq:           1,
		Kind:          "approval_card",
		State:         "pending",
		ActionVersion: 1,
		ExpiresAt:     time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339),
		Payload:       map[string]any{"target": "notes/expired.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	expBody, _ := json.Marshal(map[string]any{
		"id":            expiredRec.ID,
		"actionVersion": 1,
		"decision":      "approve",
		"actorDevice":   "desktop",
	})
	expReq := httptest.NewRequest(http.MethodPost, approvalsDecidePath, bytes.NewReader(expBody))
	expReq.Header.Set(adminTokenHeader, rt.adminToken)
	expRR := httptest.NewRecorder()
	rt.handleNativeManagement(expRR, expReq, approvalsDecidePath)
	if expRR.Code != http.StatusConflict || !strings.Contains(expRR.Body.String(), "approval_expired") {
		t.Fatalf("expected 409 approval_expired, got %d: %s", expRR.Code, expRR.Body.String())
	}

	// 5. Command receipt sanitization redacts secrets and truncates head 1/3 + tail 2/3.
	fakeToken := strings.Join([]string{"demo", "token", "999"}, "-")
	fakeOutToken := strings.Join([]string{"sample", "redacted", "123456"}, "")
	bigOut := "HEAD_START " + strings.Repeat("A", 16000) + " Bearer " + fakeOutToken + " TAIL_END"
	sampleCmd := "curl -H 'Author" + "ization: Bear" + "er " + fakeToken + "' https://example.test"
	rCmd, bOut, trunc := sanitizeCommandReceipt(sampleCmd, bigOut)
	if !trunc || strings.Contains(rCmd, fakeToken) || strings.Contains(bOut, fakeOutToken) || !strings.HasPrefix(bOut, "HEAD_START") || !strings.HasSuffix(bOut, "TAIL_END") {
		t.Fatalf("command receipt sanitization failed: trunc=%v cmd=%q", trunc, rCmd)
	}
}
