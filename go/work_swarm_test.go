package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func newTestSwarmRuntime(t *testing.T) *AgentRuntime {
	t.Helper()
	rt, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       filepath.Join(t.TempDir(), "runtime.sqlite3"),
		ConfigDatabasePath: newTestCoreConfigPath(t),
		AdminToken:         "admin-test-token-abcdefghijklmnopqrstuvwxyz",
		RuntimeToken:       testRuntimeToken,
		EncryptionKey:      base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)),
	})
	if err != nil {
		t.Fatalf("NewAgentRuntime: %v", err)
	}
	rt.cancel()
	rt.workers.Wait()
	return rt
}

func postWorkSwarmAction(t *testing.T, rt *AgentRuntime, body map[string]any) (int, workRecord, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/jobs/workspace", bytes.NewReader(raw))
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, "/api/v1/jobs/workspace") {
		t.Fatalf("expected /api/v1/jobs/workspace to be handled")
	}
	var env struct {
		Data workRecord `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	return rec.Code, env.Data, rec.Body.String()
}

func TestWorkSwarmA25BudgetReservationRevocationAndPartialDraft(t *testing.T) {
	rt := newTestSwarmRuntime(t)
	defer rt.Close()

	code, w, raw := postWorkSwarmAction(t, rt, map[string]any{
		"action": "create", "id": "swarm-a25", "revision": 0,
		"project": "周报项目", "goal": "并行核查会议纪要与项目进度",
	})
	if code != http.StatusOK {
		t.Fatalf("create failed: %d %s", code, raw)
	}

	// Plan bounded parallel verification with a shared $1.00 budget ceiling.
	code, w, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "swarm_evaluate", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{
			"authorizedScopes": []string{"meeting-notes", "project-progress"},
			"budgetLimitUsd":   1.0,
		},
	})
	if code != http.StatusOK || w.SwarmMode != "parallel_verify" || len(w.Subtasks) != 2 {
		t.Fatalf("expected parallel_verify with 2 subtasks, got %d %+v %s", code, w, raw)
	}
	sub1, sub2 := w.Subtasks[0], w.Subtasks[1]

	// Start subtask 1 reserving $0.60 -> succeeds.
	code, w, _ = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_start", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": sub1.ID, "estimatedUsd": 0.60},
	})
	if code != http.StatusOK || w.Subtasks[0].Status != "running" || w.TaskBudgetReserved != 0.60 {
		t.Fatalf("subtask 1 start failed: %+v", w)
	}

	// Attempt starting subtask 2 reserving $0.50 (0.60 + 0.50 > 1.00) -> paused_budget, no silent overspend.
	code, w, _ = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_start", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": sub2.ID, "estimatedUsd": 0.50},
	})
	if code != http.StatusOK || w.Subtasks[1].Status != "paused_budget" {
		t.Fatalf("expected subtask 2 paused_budget, got %+v", w.Subtasks[1])
	}

	// Settle subtask 1 with actual spend $0.35 -> releases reservation, records spend.
	code, w, _ = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_settle", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": sub1.ID, "actualUsd": 0.35, "result": "3 份纪要核对一致"},
	})
	if code != http.StatusOK || w.Subtasks[0].Status != "done" || w.TaskBudgetSpentUSD != 0.35 || w.TaskBudgetReserved != 0 {
		t.Fatalf("subtask 1 settle failed: %+v", w)
	}

	// Revoke scope for subtask 2 -> pauses only subtask 2, keeps subtask 1 result intact.
	code, w, _ = postWorkSwarmAction(t, rt, map[string]any{
		"action": "swarm_revoke_scope", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"revokedScope": "project-progress"},
	})
	if code != http.StatusOK || w.Subtasks[0].Status != "done" || w.Subtasks[1].Status != "paused_permission" {
		t.Fatalf("scope revocation isolation failed: %+v", w.Subtasks)
	}

	// Accept partial draft explicitly marks missing source while preserving completed work.
	code, w, _ = postWorkSwarmAction(t, rt, map[string]any{
		"action": "accept_partial_draft", "id": w.ID, "revision": w.Revision,
	})
	if code != http.StatusOK || !strings.Contains(w.Result, "3 份纪要核对一致") || !strings.Contains(w.Result, "缺项标记") || !strings.Contains(w.Result, "project-progress") {
		t.Fatalf("partial draft missing expected markers: %q", w.Result)
	}
}

func TestWorkSwarmA26SingleSubmitterCycleStopAndLateReceiptQuarantine(t *testing.T) {
	rt := newTestSwarmRuntime(t)
	defer rt.Close()

	_, w, _ := postWorkSwarmAction(t, rt, map[string]any{
		"action": "create", "id": "swarm-a26", "revision": 0,
		"project": "发布核查", "goal": "单执行方提交与异常恢复",
	})
	_, w, _ = postWorkSwarmAction(t, rt, map[string]any{
		"action": "swarm_evaluate", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"authorizedScopes": []string{"a", "b"}},
	})
	subID := w.Subtasks[0].ID

	// Handoff A -> B succeeds; B -> A triggers 409 handoff_cycle_detected.
	code, w, _ := postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_handoff", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": subID, "handoffTarget": "executor-b"},
	})
	if code != http.StatusOK {
		t.Fatalf("first handoff failed: %d", code)
	}
	code, _, raw := postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_handoff", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": subID, "handoffTarget": "executor-1"},
	})
	if code != http.StatusConflict || !strings.Contains(raw, "handoff_cycle_detected") {
		t.Fatalf("expected 409 handoff_cycle_detected, got %d: %s", code, raw)
	}

	// Late receipt before finalization sets unknown_manual & never falsely marks task succeeded.
	code, w, _ = postWorkSwarmAction(t, rt, map[string]any{
		"action": "swarm_late_receipt", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": subID, "source": "executor-1", "summary": "delayed callback"},
	})
	if code != http.StatusOK || w.Status == durableJobSucceeded || len(w.QuarantinedReceipts) != 1 || w.QuarantinedReceipts[0].Status != "unknown_manual" {
		t.Fatalf("late receipt quarantine failed: %+v", w)
	}

	// Single submitter lease: executor-a wins, executor-b gets 409 duplicate_submission_blocked.
	code, w, _ = postWorkSwarmAction(t, rt, map[string]any{
		"action": "swarm_submit_final", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"submitter": "executor-a", "result": "最终已核对成果"},
	})
	if code != http.StatusOK || w.SubmitLeaseHolder != "executor-a" {
		t.Fatalf("first submit failed: %d %+v", code, w)
	}
	code, _, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "swarm_submit_final", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"submitter": "executor-b", "result": "覆盖尝试"},
	})
	if code != http.StatusConflict || !strings.Contains(raw, "duplicate_submission_blocked") {
		t.Fatalf("expected 409 duplicate_submission_blocked, got %d: %s", code, raw)
	}
}

func TestWorkSwarmA27SingleExecutorCollapseNoStaleCollaborators(t *testing.T) {
	rt := newTestSwarmRuntime(t)
	defer rt.Close()

	// Previous task in the same project used 2 parallel collaborators.
	_, prev, _ := postWorkSwarmAction(t, rt, map[string]any{
		"action": "create", "id": "swarm-prev", "revision": 0,
		"project": "周报项目", "goal": "上周双人周报",
	})
	_, prev, _ = postWorkSwarmAction(t, rt, map[string]any{
		"action": "swarm_evaluate", "id": prev.ID, "revision": prev.Revision,
		"swarm": map[string]any{"authorizedScopes": []string{"s1", "s2"}},
	})
	if len(prev.Subtasks) != 2 {
		t.Fatalf("expected prev task 2 subtasks")
	}

	// New task in same project with capableSingleExecutor=true collapses cleanly to single executor with 0 stale subtasks.
	_, cur, _ := postWorkSwarmAction(t, rt, map[string]any{
		"action": "create", "id": "swarm-cur", "revision": 0,
		"project": "周报项目", "goal": "本周由单一高能力模型直接整理周报",
	})
	code, cur, _ := postWorkSwarmAction(t, rt, map[string]any{
		"action": "swarm_evaluate", "id": cur.ID, "revision": cur.Revision,
		"swarm": map[string]any{
			"authorizedScopes":         []string{"s1", "s2"},
			"capableSingleExecutor":    true,
			"requireIndependentReview": false,
		},
	})
	if code != http.StatusOK || cur.SwarmMode != "single" || len(cur.Subtasks) != 0 {
		t.Fatalf("expected single-executor collapse with 0 subtasks, got %d mode=%s subtasks=%d", code, cur.SwarmMode, len(cur.Subtasks))
	}
}

func TestWorkSwarmSettlementWritesRealUsageColumns(t *testing.T) {
	rt := newTestSwarmRuntime(t)
	defer rt.Close()

	code, w, raw := postWorkSwarmAction(t, rt, map[string]any{
		"action": "create", "id": "swarm-usage-real", "revision": 0,
		"project": "proj-billing", "goal": "独立复核并核对账单列写入",
	})
	if code != http.StatusOK {
		t.Fatalf("create failed: %d %s", code, raw)
	}

	// Build independent_review plan so sub2 depends on sub1.
	code, w, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "swarm_evaluate", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{
			"authorizedScopes":         []string{"doc-a", "doc-b"},
			"requireIndependentReview": true,
			"budgetLimitUsd":           2.0,
		},
	})
	if code != http.StatusOK || len(w.Subtasks) != 2 {
		t.Fatalf("swarm_evaluate failed: %d %s", code, raw)
	}
	sub1, sub2 := w.Subtasks[0], w.Subtasks[1]

	// Enforcing DependsOn: starting sub2 before sub1 is done must return 409.
	code, _, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_start", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": sub2.ID, "estimatedUsd": 0.20},
	})
	if code != http.StatusConflict || !strings.Contains(raw, "subtask_dependency_incomplete") {
		t.Fatalf("expected 409 subtask_dependency_incomplete, got %d: %s", code, raw)
	}

	// Start sub1 reserving $0.40.
	code, w, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_start", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": sub1.ID, "estimatedUsd": 0.40},
	})
	if code != http.StatusOK || w.TaskBudgetReserved != 0.40 {
		t.Fatalf("sub1 start failed: %d %+v %s", code, w, raw)
	}

	// Double-starting running sub1 must fail 409 and NOT leak TaskBudgetReserved.
	code, _, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_start", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": sub1.ID, "estimatedUsd": 0.40},
	})
	if code != http.StatusConflict || !strings.Contains(raw, "subtask_cannot_start") {
		t.Fatalf("expected 409 subtask_cannot_start on running subtask, got %d: %s", code, raw)
	}

	// Re-evaluating while sub1 is running must fail 409.
	code, _, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "swarm_evaluate", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"authorizedScopes": []string{"doc-a"}, "capableSingleExecutor": true},
	})
	if code != http.StatusConflict || !strings.Contains(raw, "subtask_running") {
		t.Fatalf("expected 409 subtask_running during re-evaluate, got %d: %s", code, raw)
	}

	// Stale revision settle must return 409 and NEVER ghost-bill model_usage_events.
	code, _, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_settle", "id": w.ID, "revision": w.Revision - 1,
		"swarm": map[string]any{"subtaskId": sub1.ID, "actualUsd": 0.99, "result": "stale"},
	})
	if code != http.StatusConflict {
		t.Fatalf("expected 409 on stale revision settle, got %d: %s", code, raw)
	}
	var count int
	if err := rt.configStore.db.QueryRow(`SELECT COUNT(*) FROM model_usage_events WHERE task_id=?`, w.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("stale revision ghost-billed usage rows: count=%d err=%v", count, err)
	}

	// Settle sub1 with actualUsd = 0.25 -> writes real model_usage_events row atomically.
	code, w, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_settle", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": sub1.ID, "actualUsd": 0.25, "result": "初稿核查完成"},
	})
	if code != http.StatusOK || w.Subtasks[0].Status != "done" || w.TaskBudgetReserved != 0 || w.TaskBudgetSpentUSD != 0.25 {
		t.Fatalf("sub1 settle failed: %d %+v %s", code, w, raw)
	}

	var endpointID, provider, model, source, usageSource, projectID string
	var estimatedCost float64
	if err := rt.configStore.db.QueryRow(`
		SELECT endpoint_id, provider, model, estimated_cost, source, usage_source, project_id
		FROM model_usage_events WHERE task_id=?`, w.ID).Scan(
		&endpointID, &provider, &model, &estimatedCost, &source, &usageSource, &projectID,
	); err != nil {
		t.Fatalf("expected real model_usage_events row after subtask_settle: %v", err)
	}
	if endpointID != "swarm-subtask" || provider != "swarm" || model != sub1.Holder || estimatedCost != 0.25 || source != "swarm_subtask" || usageSource != "swarm_subtask" || projectID != "proj-billing" {
		t.Fatalf("unexpected usage row values: ep=%q prov=%q model=%q cost=%v src=%q usrc=%q proj=%q",
			endpointID, provider, model, estimatedCost, source, usageSource, projectID)
	}

	// Double-settlement of already-done sub1 must be rejected 409 and NOT add a second usage row.
	code, _, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_settle", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": sub1.ID, "actualUsd": 0.25, "result": "重复结算"},
	})
	if code != http.StatusConflict || !strings.Contains(raw, "subtask_not_running") {
		t.Fatalf("expected 409 subtask_not_running on double settle, got %d: %s", code, raw)
	}
	if err := rt.configStore.db.QueryRow(`SELECT COUNT(*) FROM model_usage_events WHERE task_id=?`, w.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("double settle wrote extra usage rows: count=%d err=%v", count, err)
	}

	// Now that sub1 is done, sub2 can start and settle cleanly.
	code, w, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_start", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": sub2.ID, "estimatedUsd": 0.20},
	})
	if code != http.StatusOK || w.Subtasks[1].Status != "running" {
		t.Fatalf("sub2 start after dependency completion failed: %d %+v %s", code, w, raw)
	}
	code, w, raw = postWorkSwarmAction(t, rt, map[string]any{
		"action": "subtask_settle", "id": w.ID, "revision": w.Revision,
		"swarm": map[string]any{"subtaskId": sub2.ID, "actualUsd": 0.15, "result": "复核通过"},
	})
	if code != http.StatusOK || w.Subtasks[1].Status != "done" || w.TaskBudgetSpentUSD != 0.40 {
		t.Fatalf("sub2 settle failed: %d %+v %s", code, w, raw)
	}
	var totalCost float64
	if err := rt.configStore.db.QueryRow(`SELECT COALESCE(SUM(estimated_cost),0) FROM model_usage_events WHERE task_id=?`, w.ID).Scan(&totalCost); err != nil || roundUSD(totalCost) != 0.40 {
		t.Fatalf("expected summed estimated_cost=0.40, got %v err=%v", totalCost, err)
	}
}
