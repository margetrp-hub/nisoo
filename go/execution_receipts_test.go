package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestApprovalsDecideSettlesWorkFileAndBlocksTerminalOverwrite(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	rt.aead = durableJobTestAEAD(t)

	spaceDir := t.TempDir()
	putCfg := managementRequest(t, rt, http.MethodPut, "/api/v1/workbench/config", map[string]any{"workspaceDir": spaceDir}, "admin")
	if putCfg.Code != http.StatusOK {
		t.Fatalf("configure workbench dir failed: %d %s", putCfg.Code, putCfg.Body.String())
	}

	// Create work record -> save -> plan (Plan.State == "proposed", DB status == "checkpointed").
	postWork := func(edit workEdit) workRecord {
		t.Helper()
		rec := managementRequest(t, rt, http.MethodPost, workURL, edit, "admin")
		if rec.Code != http.StatusOK {
			t.Fatalf("work %s failed: %d %s", edit.Action, rec.Code, rec.Body.String())
		}
		var env struct {
			Data workRecord `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		return env.Data
	}
	w := postWork(workEdit{ID: "wk-approve-settle", Action: "create", Project: "proj-a", Goal: "验收审批落盘"})
	w = postWork(workEdit{ID: w.ID, Revision: w.Revision, Action: "save", Result: "中文正文内容" + strings.Repeat("甲", 100)})
	w = postWork(workEdit{ID: w.ID, Revision: w.Revision, Action: "plan"})
	if w.Plan == nil || w.Plan.State != "proposed" {
		t.Fatalf("expected proposed plan, got %+v", w.Plan)
	}

	ctx := context.Background()
	appr, err := rt.upsertExecutionReceipt(ctx, executionReceiptRecord{
		SessionID:     "sess-approve-work",
		WorkID:        w.ID,
		Source:        "work_file",
		EventID:       "ev-work-approve-1",
		Seq:           1,
		Kind:          "approval_card",
		State:         "pending",
		ActionVersion: 1,
		ExpiresAt:     time.Now().UTC().Add(10 * time.Minute).Format(time.RFC3339),
		Payload:       map[string]any{"target": w.Plan.Path},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Decide approve -> two-phase transition commits work file, persists verified checkpoint, and emits diff_card.
	decideBody, _ := json.Marshal(map[string]any{
		"id":            appr.ID,
		"actionVersion": 1,
		"decision":      "approve",
		"actorDevice":   "desktop",
	})
	decideReq := httptest.NewRequest(http.MethodPost, approvalsDecidePath, bytes.NewReader(decideBody))
	decideReq.Header.Set(adminTokenHeader, rt.adminToken)
	decideRR := httptest.NewRecorder()
	rt.handleNativeManagement(decideRR, decideReq, approvalsDecidePath)
	if decideRR.Code != http.StatusOK {
		t.Fatalf("approve decide failed: %d %s", decideRR.Code, decideRR.Body.String())
	}

	// Verify file written on disk and work checkpoint updated to verified (not stuck in proposed!).
	targetFile := filepath.Join(spaceDir, filepath.FromSlash(w.Plan.Path))
	if _, statErr := os.Stat(targetFile); statErr != nil {
		t.Fatalf("expected settled work file on disk at %s: %v", targetFile, statErr)
	}
	reloaded, err := rt.readWork(ctx, w.ID)
	if err != nil || len(reloaded) != 1 || reloaded[0].Plan == nil || reloaded[0].Plan.State != "verified" || reloaded[0].Status != durableJobCheckpointed {
		t.Fatalf("work record was not persisted as verified: %+v err=%v", reloaded, err)
	}

	// Verify diff_card receipt was emitted.
	receipts, err := rt.listExecutionReceipts(ctx, "", w.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	foundDiff := false
	for _, item := range receipts {
		if item.Kind == "diff_card" && item.State == "verified" && item.Source == "work_file" {
			foundDiff = true
			break
		}
	}
	if !foundDiff {
		t.Fatalf("expected verified diff_card receipt for work %s, got %+v", w.ID, receipts)
	}

	// 2. Terminal-to-terminal overwrite via upsertExecutionReceipt ("approved" -> "rejected" / "expired") must be blocked!
	for _, attemptState := range []string{"rejected", "expired", "pending"} {
		overwritten, uErr := rt.upsertExecutionReceipt(ctx, executionReceiptRecord{
			SessionID: "sess-approve-work",
			WorkID:    w.ID,
			Source:    "work_file",
			EventID:   "ev-work-approve-1",
			Seq:       1,
			Kind:      "approval_card",
			State:     attemptState,
		})
		if uErr != nil || overwritten.State != "approved" {
			t.Fatalf("terminal state overwritten by %q: got state=%q err=%v", attemptState, overwritten.State, uErr)
		}
	}

	// 3. Already-approved receipt whose ExpiresAt is now in the past must return 409 approval_conflict, NOT approval_expired.
	past := time.Now().UTC().Add(-5 * time.Minute).Format(time.RFC3339)
	if _, err := rt.configStore.db.ExecContext(ctx, `UPDATE execution_receipts SET expires_at=? WHERE id=?`, past, appr.ID); err != nil {
		t.Fatal(err)
	}
	replayReq := httptest.NewRequest(http.MethodPost, approvalsDecidePath, bytes.NewReader(decideBody))
	replayReq.Header.Set(adminTokenHeader, rt.adminToken)
	replayRR := httptest.NewRecorder()
	rt.handleNativeManagement(replayRR, replayReq, approvalsDecidePath)
	if replayRR.Code != http.StatusConflict || !strings.Contains(replayRR.Body.String(), "approval_conflict") {
		t.Fatalf("expected 409 approval_conflict on already-approved expired receipt, got %d: %s", replayRR.Code, replayRR.Body.String())
	}

	// 4. Malformed non-empty ExpiresAt must fail closed with 409 approval_expired.
	badExp, err := rt.upsertExecutionReceipt(ctx, executionReceiptRecord{
		SessionID:     "sess-approve-work",
		Source:        "codex",
		EventID:       "ev-bad-exp-1",
		Seq:           1,
		Kind:          "approval_card",
		State:         "pending",
		ActionVersion: 1,
		ExpiresAt:     "not-a-valid-timestamp",
	})
	if err != nil {
		t.Fatal(err)
	}
	badBody, _ := json.Marshal(map[string]any{
		"id": badExp.ID, "actionVersion": 1, "decision": "approve", "actorDevice": "desktop",
	})
	badReq := httptest.NewRequest(http.MethodPost, approvalsDecidePath, bytes.NewReader(badBody))
	badReq.Header.Set(adminTokenHeader, rt.adminToken)
	badRR := httptest.NewRecorder()
	rt.handleNativeManagement(badRR, badReq, approvalsDecidePath)
	if badRR.Code != http.StatusConflict || !strings.Contains(badRR.Body.String(), "approval_expired") {
		t.Fatalf("expected malformed ExpiresAt to fail closed with 409 approval_expired, got %d: %s", badRR.Code, badRR.Body.String())
	}
}
