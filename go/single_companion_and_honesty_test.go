package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSingleCompanionForegroundDefaultPreservesAllRowsAndRetiresLegacySeeds(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// 1. Default GET /api/v1/personas remains backwards-compatible (historical rows preserved, never deleted)
	allReq := httptest.NewRequest(http.MethodGet, "/api/v1/personas?namespace=default", nil)
	allRec := httptest.NewRecorder()
	if !rt.handleCoreConfig(allRec, allReq, "/api/v1/personas") || allRec.Code != http.StatusOK {
		t.Fatalf("GET all personas failed: %d %s", allRec.Code, allRec.Body.String())
	}
	var allEnv struct {
		Data struct {
			Items []nativePersona `json:"items"`
			Total int             `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(allRec.Body.Bytes(), &allEnv); err != nil {
		t.Fatalf("decode all personas: %v", err)
	}
	if allEnv.Data.Total < 3 {
		t.Fatalf("expected seeded personas preserved, got total=%d", allEnv.Data.Total)
	}

	// 2. Foreground scope retires built-in aqi as well — fresh install has 0 forced built-in personas
	fgReq := httptest.NewRequest(http.MethodGet, "/api/v1/personas?namespace=default&scope=foreground", nil)
	fgRec := httptest.NewRecorder()
	if !rt.handleCoreConfig(fgRec, fgReq, "/api/v1/personas") || fgRec.Code != http.StatusOK {
		t.Fatalf("GET foreground personas failed: %d %s", fgRec.Code, fgRec.Body.String())
	}
	var fgEnv struct {
		Data struct {
			Items []nativePersona `json:"items"`
			Total int             `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(fgRec.Body.Bytes(), &fgEnv); err != nil {
		t.Fatalf("decode foreground personas: %v", err)
	}
	if fgEnv.Data.Total != 0 {
		t.Fatalf("expected 0 forced built-in foreground personas after retiring aqi, got %+v", fgEnv.Data.Items)
	}

	// 3. Explicitly importing/creating user's local partner (e.g. 哈吉米) keeps it foregroundActive = true
	id := "hajimi"
	name := "哈吉米"
	created, err := rt.configStore.createPersona(corePersonaPayload{ID: &id, Name: &name})
	if err != nil {
		t.Fatalf("create custom persona: %v", err)
	}
	if !created.ForegroundActive {
		t.Fatalf("expected custom user persona to be foregroundActive=true")
	}

	// 4. Re-running migration is idempotent and keeps user's imported partner active
	migrateRetireAqiKeepUserPartners(rt.configStore.db)
	fgPage, err := rt.configStore.listForegroundPersonas("default", 50, 0)
	if err != nil {
		t.Fatalf("listForegroundPersonas: %v", err)
	}
	if fgPage.Total != 1 || fgPage.Items[0].ID != "hajimi" {
		t.Fatalf("expected hajimi preserved in foreground, got %+v", fgPage.Items)
	}
}

func TestExecutionReceiptHonestyLatticeAndStaleReaper(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := context.Background()

	// 1. Default command_receipt without explicit state becomes "unknown" (high bar for verified)
	rec, err := rt.upsertExecutionReceipt(ctx, executionReceiptRecord{
		SessionID: "sess-honesty",
		Source:    "codex",
		EventID:   "ev-default-unknown",
		Seq:       1,
		Kind:      "command_receipt",
		State:     "unknown",
		Payload:   map[string]any{"waypoints": []string{"turn", "mcp__custom", "secret_internal_tool"}},
	})
	if err != nil {
		t.Fatalf("upsert unknown receipt: %v", err)
	}
	if rec.HonestyMark != "unknown" {
		t.Fatalf("expected honestyMark=unknown, got %s", rec.HonestyMark)
	}
	// Closed vocabulary collapses mcp__* to "mcp" and drops unknown tool names
	if len(rec.Waypoints) != 2 || rec.Waypoints[0] != "turn" || rec.Waypoints[1] != "mcp" {
		t.Fatalf("expected closed-vocab waypoints [turn mcp], got %+v", rec.Waypoints)
	}

	// 2. Downgrade-only lattice: settled "unknown" cannot be silently upgraded to "verified" on same event
	retrySame, err := rt.upsertExecutionReceipt(ctx, executionReceiptRecord{
		SessionID: "sess-honesty",
		Source:    "codex",
		EventID:   "ev-default-unknown",
		Seq:       1,
		Kind:      "command_receipt",
		State:     "verified",
	})
	if err != nil {
		t.Fatalf("upsert retry: %v", err)
	}
	if retrySame.State != "unknown" || retrySame.HonestyMark != "unknown" {
		t.Fatalf("expected unknown receipt NOT silently washed to verified, got state=%s mark=%s", retrySame.State, retrySame.HonestyMark)
	}

	// 3. Stale in-flight command_receipt older than 1h transitions honestly to "unknown"
	stale, err := rt.upsertExecutionReceipt(ctx, executionReceiptRecord{
		SessionID: "sess-honesty",
		Source:    "codex",
		EventID:   "ev-stale",
		Seq:       1,
		Kind:      "command_receipt",
		State:     "running",
		Payload:   map[string]any{"summary": "长时间未收尾任务"},
	})
	if err != nil {
		t.Fatalf("upsert running receipt: %v", err)
	}
	twoHoursAgo := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`UPDATE execution_receipts SET updated_at = ? WHERE id = ?`, twoHoursAgo, stale.ID); err != nil {
		t.Fatalf("backdate stale receipt: %v", err)
	}

	items, err := rt.listExecutionReceipts(ctx, "sess-honesty", "", 20)
	if err != nil {
		t.Fatalf("listExecutionReceipts: %v", err)
	}
	foundStaleUnknown := false
	for _, it := range items {
		if it.ID == stale.ID {
			if it.State != "unknown" || it.HonestyMark != "unknown" {
				t.Fatalf("expected stale running receipt reaped to unknown, got state=%s mark=%s", it.State, it.HonestyMark)
			}
			if it.Payload["staleReason"] != "stale_timeout" {
				t.Fatalf("expected staleReason=stale_timeout, got %+v", it.Payload)
			}
			foundStaleUnknown = true
		}
	}
	if !foundStaleUnknown {
		t.Fatalf("stale receipt not found in list")
	}
}
