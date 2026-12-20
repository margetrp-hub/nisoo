package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"erdai-agent-core/internal/swarmguard"
)

func TestSchemaMigrationV89ToV90PreservesReceiptsAndAllowsDecisionCard(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v89-upgrade.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	// Seed a legacy v89 execution_receipts table (CHECK without 'decision_card').
	_, err = db.Exec(`
		CREATE TABLE execution_receipts (
			id TEXT PRIMARY KEY,
			workspace_id TEXT NOT NULL DEFAULT 'default',
			session_id TEXT NOT NULL DEFAULT '',
			work_id TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL,
			event_id TEXT NOT NULL,
			seq INTEGER NOT NULL DEFAULT 0,
			kind TEXT NOT NULL CHECK (kind IN ('approval_card','diff_card','command_receipt')),
			state TEXT NOT NULL,
			action_version INTEGER NOT NULL DEFAULT 1,
			expires_at TEXT NOT NULL DEFAULT '',
			payload_json TEXT NOT NULL,
			decided_by TEXT NOT NULL DEFAULT '',
			decided_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(workspace_id, source, event_id, seq)
		);
		INSERT INTO execution_receipts(id, source, event_id, seq, kind, state, payload_json, created_at, updated_at)
		VALUES('rcpt-legacy', 'codex', 'ev-1', 1, 'command_receipt', 'completed', '{}', '2026-12-19T00:00:00Z', '2026-12-19T00:00:00Z');
		PRAGMA user_version = 89;
	`)
	if err != nil {
		t.Fatalf("seed v89 table: %v", err)
	}

	if err := migrateCoreConfig(db); err != nil {
		t.Fatalf("migrateCoreConfig v89->v90 failed: %v", err)
	}

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM execution_receipts WHERE id='rcpt-legacy'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected legacy receipt preserved, count=%d err=%v", count, err)
	}
	if _, err := db.Exec(`
		INSERT INTO execution_receipts(id, source, event_id, seq, kind, state, payload_json, created_at, updated_at)
		VALUES('rcpt-dec', 'steward', 'ev-dec', 1, 'decision_card', 'waiting_human', '{}', '2026-12-20T00:00:00Z', '2026-12-20T00:00:00Z')
	`); err != nil {
		t.Fatalf("expected decision_card insert allowed after v90 migration: %v", err)
	}
}

func TestNativeWriteIntentCrashRecoveryAndReconcile(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := context.Background()

	// 1. Prepare Write-Intent before dispatch; duplicate intentId is rejected without side effects.
	intent, dup, err := rt.prepareNativeDispatchIntent(ctx, nativeDispatchIntent{
		IntentID:     "intent-crash-1",
		SessionID:    "sess-1",
		WorkID:       "work-1",
		AgentID:      "codex",
		PromptDigest: digestPromptText("apply migration"),
	})
	if err != nil || dup {
		t.Fatalf("prepare intent failed: dup=%v err=%v", dup, err)
	}
	if err := rt.updateNativeDispatchIntentState(ctx, intent.IntentID, "running", "thr-1", "", ""); err != nil {
		t.Fatalf("mark running failed: %v", err)
	}
	_, dup2, err := rt.prepareNativeDispatchIntent(ctx, nativeDispatchIntent{
		IntentID:  "intent-crash-1",
		SessionID: "sess-1",
		AgentID:   "codex",
	})
	if err != nil || !dup2 {
		t.Fatalf("expected duplicate intent detected, dup=%v err=%v", dup2, err)
	}

	// 2. Simulate startup crash reconciliation: stale running intent -> unknown_after_crash + receipt.
	recovered, err := rt.reconcileCrashedNativeIntents(ctx)
	if err != nil || recovered != 1 {
		t.Fatalf("expected 1 crashed intent recovered, got %d err=%v", recovered, err)
	}
	afterCrash, err := rt.getNativeDispatchIntent(ctx, "intent-crash-1")
	if err != nil || afterCrash.State != "unknown_after_crash" {
		t.Fatalf("expected unknown_after_crash, got %+v err=%v", afterCrash, err)
	}
	receipts, err := rt.listExecutionReceipts(ctx, "sess-1", "", 10)
	if err != nil || len(receipts) == 0 || receipts[0].State != "unknown_after_crash" {
		t.Fatalf("expected unknown_after_crash command receipt emitted, got %+v err=%v", receipts, err)
	}

	// 3. Explicit manual reconciliation via API moves it to completed and blocks second reconcile.
	recBody, _ := json.Marshal(map[string]any{
		"intentId":   "intent-crash-1",
		"resolution": "verified_completed",
		"note":       "checked git status, patch already applied",
	})
	req := httptest.NewRequest(http.MethodPost, nativeIntentsReconcilePath, bytes.NewReader(recBody))
	req.Header.Set(adminTokenHeader, rt.adminToken)
	w := httptest.NewRecorder()
	rt.handleNativeManagement(w, req, nativeIntentsReconcilePath)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"state":"completed"`) {
		t.Fatalf("expected 200 completed after reconcile, got %d: %s", w.Code, w.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodPost, nativeIntentsReconcilePath, bytes.NewReader(recBody))
	req2.Header.Set(adminTokenHeader, rt.adminToken)
	w2 := httptest.NewRecorder()
	rt.handleNativeManagement(w2, req2, nativeIntentsReconcilePath)
	if w2.Code != http.StatusConflict {
		t.Fatalf("expected 409 on double reconcile, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestNativeContextDeltaThrottling(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := context.Background()
	baseTime := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	rulesV1 := "【项目规则】禁止绕过 F14.2 证据轨"

	// Turn 1: full.
	full1, mode1 := rt.evaluateNativeContextDelta(ctx, "s1|codex|p1", rulesV1, false, baseTime)
	if !full1 || mode1 != "full" {
		t.Fatalf("turn 1 want full, got (%v, %s)", full1, mode1)
	}
	// Turns 2..8: turns 2..8 -> turns 2..8 has turnCount 1 -> nextTurn 2..8; at nextTurn=9 (diff=8) full!
	for turn := 2; turn <= 8; turn++ {
		f, m := rt.evaluateNativeContextDelta(ctx, "s1|codex|p1", rulesV1, false, baseTime.Add(time.Duration(turn)*time.Minute))
		if f || m != "delta" {
			t.Fatalf("turn %d want delta, got (%v, %s)", turn, f, m)
		}
	}
	// Turn 9 (8 turns since last full turn 1): full again.
	full9, mode9 := rt.evaluateNativeContextDelta(ctx, "s1|codex|p1", rulesV1, false, baseTime.Add(10*time.Minute))
	if !full9 || mode9 != "full" {
		t.Fatalf("turn 9 want periodic full, got (%v, %s)", full9, mode9)
	}
	// Next turn with unchanged rules within 30 min -> delta.
	f10, m10 := rt.evaluateNativeContextDelta(ctx, "s1|codex|p1", rulesV1, false, baseTime.Add(15*time.Minute))
	if f10 || m10 != "delta" {
		t.Fatalf("turn 10 want delta, got (%v, %s)", f10, m10)
	}
	// Digest change -> immediate full.
	f11, m11 := rt.evaluateNativeContextDelta(ctx, "s1|codex|p1", rulesV1+"\n新增规则2", false, baseTime.Add(16*time.Minute))
	if !f11 || m11 != "full" {
		t.Fatalf("digest change want full, got (%v, %s)", f11, m11)
	}
	// >= 30 minutes elapsed -> full.
	f12, m12 := rt.evaluateNativeContextDelta(ctx, "s1|codex|p1", rulesV1+"\n新增规则2", false, baseTime.Add(50*time.Minute))
	if !f12 || m12 != "full" {
		t.Fatalf("30m elapsed want full, got (%v, %s)", f12, m12)
	}
}

func TestDecisionCardLifecyclePauseResumeAndConflict(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := context.Background()

	intent, _, err := rt.prepareNativeDispatchIntent(ctx, nativeDispatchIntent{
		IntentID:  "intent-dec-1",
		SessionID: "sess-dec",
		AgentID:   "codex",
	})
	if err != nil {
		t.Fatalf("prepare intent: %v", err)
	}
	_ = rt.updateNativeDispatchIntentState(ctx, intent.IntentID, "running", "", "", "")

	// 1. Create decision card via API -> pauses intent in waiting_human.
	askBody, _ := json.Marshal(map[string]any{
		"sessionId":       "sess-dec",
		"source":          "codex",
		"intentId":        intent.IntentID,
		"question":        "数据库迁移采用哪种策略？",
		"scope":           "schema_v90",
		"multiSelect":     false,
		"allowCustomText": true,
		"options": []map[string]any{
			{"id": "A", "label": "无损表重建迁徙", "recommended": true},
			{"id": "B", "label": "新建独立附表"},
		},
	})
	askReq := httptest.NewRequest(http.MethodPost, decisionsAskPath, bytes.NewReader(askBody))
	askReq.Header.Set(adminTokenHeader, rt.adminToken)
	askW := httptest.NewRecorder()
	rt.handleNativeManagement(askW, askReq, decisionsAskPath)
	if askW.Code != http.StatusCreated {
		t.Fatalf("expected 201 decision card, got %d: %s", askW.Code, askW.Body.String())
	}
	var askEnvelope struct {
		Data executionReceiptRecord `json:"data"`
	}
	if err := json.Unmarshal(askW.Body.Bytes(), &askEnvelope); err != nil {
		t.Fatalf("decode decision card: %v", err)
	}
	card := askEnvelope.Data
	if card.Kind != "decision_card" || card.State != "waiting_human" {
		t.Fatalf("unexpected card: %+v", card)
	}

	pausedIntent, err := rt.getNativeDispatchIntent(ctx, intent.IntentID)
	if err != nil || pausedIntent.State != "waiting_human" {
		t.Fatalf("expected linked intent paused in waiting_human, got %+v err=%v", pausedIntent, err)
	}

	// Register waiter before answering.
	waiter := rt.registerDecisionWaiter(card.ID)
	defer rt.unregisterDecisionWaiter(card.ID)

	// 2. Reject multi-select on single-select card.
	badAns, _ := json.Marshal(map[string]any{
		"id":              card.ID,
		"actionVersion":   card.ActionVersion,
		"selectedOptions": []string{"A", "B"},
	})
	badReq := httptest.NewRequest(http.MethodPost, decisionsAnswerPath, bytes.NewReader(badAns))
	badReq.Header.Set(adminTokenHeader, rt.adminToken)
	badW := httptest.NewRecorder()
	rt.handleNativeManagement(badW, badReq, decisionsAnswerPath)
	if badW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for multi-select on single-select card, got %d", badW.Code)
	}

	// 3. Valid answer transitions card to answered, wakes waiter, resumes intent, rejects loser with 409.
	goodAns, _ := json.Marshal(map[string]any{
		"id":              card.ID,
		"actionVersion":   card.ActionVersion,
		"selectedOptions": []string{"A"},
		"actorDevice":     "android-mobile",
	})
	ansReq := httptest.NewRequest(http.MethodPost, decisionsAnswerPath, bytes.NewReader(goodAns))
	ansReq.Header.Set(adminTokenHeader, rt.adminToken)
	ansW := httptest.NewRecorder()
	rt.handleNativeManagement(ansW, ansReq, decisionsAnswerPath)
	if ansW.Code != http.StatusOK || !strings.Contains(ansW.Body.String(), `"state":"answered"`) {
		t.Fatalf("expected 200 answered, got %d: %s", ansW.Code, ansW.Body.String())
	}

	select {
	case gotAns := <-waiter:
		if len(gotAns.SelectedOptions) != 1 || gotAns.SelectedOptions[0] != "A" {
			t.Fatalf("unexpected waiter payload: %+v", gotAns)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for decision waiter wakeup")
	}

	resumedIntent, _ := rt.getNativeDispatchIntent(ctx, intent.IntentID)
	if resumedIntent.State != "running" {
		t.Fatalf("expected linked intent resumed to running, got %s", resumedIntent.State)
	}

	dupReq := httptest.NewRequest(http.MethodPost, decisionsAnswerPath, bytes.NewReader(goodAns))
	dupReq.Header.Set(adminTokenHeader, rt.adminToken)
	dupW := httptest.NewRecorder()
	rt.handleNativeManagement(dupW, dupReq, decisionsAnswerPath)
	if dupW.Code != http.StatusConflict {
		t.Fatalf("expected 409 decision_conflict on second answer, got %d: %s", dupW.Code, dupW.Body.String())
	}
}

func TestSwarmBudgetExtendAndSixClockReplayEndpoints(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	now := time.Now().UTC()

	// Trigger ping-pong block on scope-x, then unlock via HTTP endpoint.
	g := rt.swarmGuardInstance()
	for i := 0; i < 4; i++ {
		from, to := "codex", "dsh"
		if i%2 == 1 {
			from, to = "dsh", "codex"
		}
		g.CheckAndRecord(swarmguard.CheckRequest{ScopeKey: "scope-x", FromAgent: from, ToAgent: to, Now: now})
	}
	extBody, _ := json.Marshal(map[string]any{
		"scopeKey":        "scope-x",
		"extraTurns":      6,
		"extraDailyQuota": 15,
		"reason":          "human verified safe progress",
	})
	extReq := httptest.NewRequest(http.MethodPost, swarmBudgetExtendPath, bytes.NewReader(extBody))
	extReq.Header.Set(adminTokenHeader, rt.adminToken)
	extW := httptest.NewRecorder()
	rt.handleNativeManagement(extW, extReq, swarmBudgetExtendPath)
	if extW.Code != http.StatusOK || !strings.Contains(extW.Body.String(), `"blocked":false`) {
		t.Fatalf("expected scope unblocked, got %d: %s", extW.Code, extW.Body.String())
	}

	// Append six-clock records and query replay API.
	logPath := rt.sixClockLogPath()
	for i, ms := range []int64{10, 20, 40, 80, 160} {
		if err := appendSixClockRecord(logPath, sixClockRecord{
			Agent:         "codex",
			IntentID:      "i-" + string(rune('0'+i)),
			ContextMode:   "delta",
			Outcome:       "completed",
			ObservationMs: ms,
			TransportMs:   2,
			InferenceMs:   ms * 3,
			DispatchMs:    5,
			AppResponseMs: ms * 2,
			FeedbackMs:    3,
		}); err != nil {
			t.Fatalf("appendSixClockRecord: %v", err)
		}
	}
	scReq := httptest.NewRequest(http.MethodGet, sixClockObservabilityPath, nil)
	scReq.Header.Set(adminTokenHeader, rt.adminToken)
	scW := httptest.NewRecorder()
	rt.handleNativeManagement(scW, scReq, sixClockObservabilityPath)
	if scW.Code != http.StatusOK || !strings.Contains(scW.Body.String(), `"count":5`) || !strings.Contains(scW.Body.String(), `"p50Ms":40`) {
		t.Fatalf("unexpected six-clock summary: %d %s", scW.Code, scW.Body.String())
	}
}
