package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestE5UnifiedApprovalConvergence(t *testing.T) {
	a := newDormantRuntime(t)
	defer a.Close()
	a.adminToken = managementAdminToken

	// 1. Durable job requiring approval automatically mirrors a pending approval_card in execution_receipts,
	//    and approving via /api/v1/approvals/decide settles both the receipt and durable_jobs atomically.
	job, _, err := a.createDurableJob(context.Background(), durableJobCreatePayload{
		Title:            "高危部署巡检",
		Goal:             "请执行生产重启并检查日志",
		RequiresApproval: true,
	})
	if err != nil {
		t.Fatalf("createDurableJob failed: %v", err)
	}
	if job.Status != durableJobWaitingApproval {
		t.Fatalf("expected waiting_approval, got %s", job.Status)
	}
	var rcptID string
	var rcptVer int
	err = a.configStore.db.QueryRow(
		`SELECT id, action_version FROM execution_receipts WHERE source='durable_job' AND event_id=? AND state='pending'`,
		"job:"+job.ID,
	).Scan(&rcptID, &rcptVer)
	if err != nil {
		t.Fatalf("expected mirrored durable_job approval_card in execution_receipts: %v", err)
	}

	rec := managementRequest(t, a, http.MethodPost, approvalsDecidePath, map[string]any{
		"id":            rcptID,
		"actionVersion": rcptVer,
		"decision":      "approve",
		"actorDevice":   "test-suite",
	}, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("approvals/decide on durable_job failed: %d %s", rec.Code, rec.Body.String())
	}
	updatedJob, err := a.durableJobRecord(context.Background(), job.ID)
	if err != nil || updatedJob.Status != durableJobQueued {
		t.Fatalf("expected durable_job queued after unified approval, got status=%q err=%v", updatedJob.Status, err)
	}

	// 2. Partner dispatch approval_card settled via /api/v1/approvals/decide enforces resultHash
	//    and updates linked swarm_delegations atomically.
	del, err := a.upsertSwarmDelegation(context.Background(), swarmDelegationRecord{
		FromAgent:     "hajimi",
		ToAgent:       "muse-a",
		Goal:          "整理调研报告",
		State:         "waiting_human",
		ResultSummary: `{"resultHash":"sha256-expected-123"}`,
	})
	if err != nil {
		t.Fatalf("upsertSwarmDelegation failed: %v", err)
	}
	pRcpt, err := a.upsertExecutionReceipt(context.Background(), executionReceiptRecord{
		WorkID:  del.DelegationID,
		Source:  "partner_dispatch",
		EventID: "partner:" + del.DelegationID,
		Seq:     1,
		Kind:    "approval_card",
		State:   "pending",
		Payload: map[string]any{
			"delegationId": del.DelegationID,
			"resultHash":   "sha256-expected-123",
		},
	})
	if err != nil {
		t.Fatalf("upsert partner approval_card failed: %v", err)
	}

	badRec := managementRequest(t, a, http.MethodPost, approvalsDecidePath, map[string]any{
		"id":            pRcpt.ID,
		"actionVersion": pRcpt.ActionVersion,
		"decision":      "approve",
		"resultHash":    "sha256-wrong",
	}, "admin")
	if badRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 result_hash_mismatch, got %d %s", badRec.Code, badRec.Body.String())
	}

	okRec := managementRequest(t, a, http.MethodPost, approvalsDecidePath, map[string]any{
		"id":            pRcpt.ID,
		"actionVersion": pRcpt.ActionVersion,
		"decision":      "approve",
		"resultHash":    "sha256-expected-123",
	}, "admin")
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 partner approval, got %d %s", okRec.Code, okRec.Body.String())
	}
	var delState string
	if err := a.configStore.db.QueryRow(`SELECT state FROM swarm_delegations WHERE delegation_id=?`, del.DelegationID).Scan(&delState); err != nil || delState != "completed" {
		t.Fatalf("expected swarm_delegation completed, got %q err=%v", delState, err)
	}
}

func TestE6UnifiedGovernancePolicy(t *testing.T) {
	// 1. Vocabulary normalization & restrictiveness intersection
	if got := normalizeGovernancePermissionLevel("read_only", "approve"); got != "readonly" {
		t.Fatalf("read_only -> %q", got)
	}
	if got := normalizeGovernancePermissionLevel("confirm_write", "readonly"); got != "approve" {
		t.Fatalf("confirm_write -> %q", got)
	}
	if got := normalizeGovernancePermissionLevel("local_scoped", "readonly"); got != "project_write" {
		t.Fatalf("local_scoped -> %q", got)
	}
	if got := intersectGovernancePermission("project_write", "readonly"); got != "readonly" {
		t.Fatalf("intersect(project_write, readonly) -> %q", got)
	}

	// 2. Knowledge namespace filtering for "all" | "project" | "isolated"
	allNS := []string{"default", "personal", "project:proj_alpha", "project:proj_beta"}
	projGov := partnerGovernancePolicy{
		ProjectID:            "proj_alpha",
		MemoryScope:          "project",
		AllowKnowledgeSearch: true,
		ProjectKnowledgeOnly: true,
	}
	gotProjNS := filterKnowledgeNamespacesForPolicy(allNS, projGov)
	if len(gotProjNS) != 1 || gotProjNS[0] != "project:proj_alpha" {
		t.Fatalf("project scope leaked global/other namespaces: %v", gotProjNS)
	}
	if gotNoProj := filterKnowledgeNamespacesForPolicy(allNS, partnerGovernancePolicy{MemoryScope: "project", ProjectKnowledgeOnly: true}); len(gotNoProj) != 0 {
		t.Fatalf("project scope without projectId should return empty, got %v", gotNoProj)
	}
	if gotIso := filterKnowledgeNamespacesForPolicy(allNS, partnerGovernancePolicy{MemoryScope: "isolated", AllowKnowledgeSearch: false}); len(gotIso) != 0 {
		t.Fatalf("isolated scope should return empty, got %v", gotIso)
	}

	// 3. project_write boundary enforcement on write_file
	a := newDormantRuntime(t)
	defer a.Close()

	projRoot := filepath.Join(t.TempDir(), "proj-alpha")
	outsideDir := t.TempDir()
	if err := os.MkdirAll(projRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if isPathWithinProjectRoot(filepath.Join(outsideDir, "escape.txt"), projRoot) {
		t.Fatalf("outside path falsely considered inside project root")
	}
	if !isPathWithinProjectRoot(filepath.Join(projRoot, "src", "ok.txt"), projRoot) {
		t.Fatalf("nested file inside project root falsely rejected")
	}

	now := mgmtNow()
	if _, err := a.configStore.db.Exec(
		`INSERT INTO workspace_projects(id, name, root_path, rules_markdown, created_at, updated_at) VALUES(?, ?, ?, '', ?, ?)`,
		"proj_alpha", "Alpha", projRoot, now, now,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := a.configStore.db.Exec(
		`INSERT INTO personas(id, namespace, name, description, system_prompt, memory_scope, permission_level, created_at, updated_at)
		 VALUES('p_proj', 'default', 'ProjBot', '', '', 'project', 'project_write', ?, ?)`,
		now, now,
	); err != nil {
		t.Fatal(err)
	}

	ctx := withAutonomyMode(withProjectIDContext(context.Background(), "proj_alpha"), AutonomySolo)
	run := runRecord{IsAdmin: true, PersonaID: "p_proj", ConversationKind: "private"}

	// Writing outside projRoot MUST be blocked even in silent mode.
	outsideRes, err := a.executeWriteLocalFileTool(ctx, run, map[string]any{
		"path":    filepath.Join(outsideDir, "blocked.txt"),
		"content": "should not write",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var outsidePayload map[string]any
	_ = json.Unmarshal([]byte(outsideRes.Content), &outsidePayload)
	if outsidePayload["error"] != "project_write_boundary_violation" {
		t.Fatalf("expected project_write_boundary_violation, got %s", outsideRes.Content)
	}
	if _, statErr := os.Stat(filepath.Join(outsideDir, "blocked.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("blocked file was written outside project root")
	}

	// Writing inside projRoot succeeds cleanly.
	insidePath := filepath.Join(projRoot, "allowed.txt")
	insideRes, err := a.executeWriteLocalFileTool(ctx, run, map[string]any{
		"path":    insidePath,
		"content": "ok",
	})
	if err != nil {
		t.Fatalf("inside write error: %v", err)
	}
	var insidePayload map[string]any
	_ = json.Unmarshal([]byte(insideRes.Content), &insidePayload)
	if insidePayload["ok"] != true {
		t.Fatalf("expected inside project write ok=true, got %s", insideRes.Content)
	}
}
