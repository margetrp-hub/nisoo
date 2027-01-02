package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestToolboxGuardrailsHistoryDistillAndAdopt(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// 1. Default guardrails GET
	rec := managementRequest(t, rt, http.MethodGet, toolboxGuardrailsPath, nil, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET guardrails = %d: %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data guardrailsConfig `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode guardrails: %v", err)
	}
	if !env.Data.ChallengerReviewEnabled || env.Data.StopLossZeroGainRounds != 2 || !env.Data.HighRiskApprovalGate {
		t.Fatalf("unexpected default guardrails: %+v", env.Data)
	}

	// 2. PUT guardrails updates persistence and runtime Challenger hint
	putRec := managementRequest(t, rt, http.MethodPut, toolboxGuardrailsPath, map[string]any{
		"challengerReviewEnabled": true,
		"stopLossZeroGainRounds":  3,
		"measureBeforePropose":    true,
		"highRiskApprovalGate":    true,
	}, "admin")
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT guardrails = %d: %s", putRec.Code, putRec.Body.String())
	}
	hint := rt.formatTheoGuardrailHint(context.Background(), "reviewer")
	if !strings.Contains(hint, "独立复核模式") || !strings.Contains(hint, "连续 3 轮") {
		t.Fatalf("expected independent reviewer + 3-round stop-loss hint, got: %s", hint)
	}

	// 3. GET presets reflects stopLossZeroGainRounds = 3
	preRec := managementRequest(t, rt, http.MethodGet, toolboxPresetsPath, nil, "admin")
	if preRec.Code != http.StatusOK {
		t.Fatalf("GET presets = %d: %s", preRec.Code, preRec.Body.String())
	}
	if !strings.Contains(preRec.Body.String(), "3 轮止损") {
		t.Fatalf("expected presets to reflect 3-round stop-loss, got: %s", preRec.Body.String())
	}

	// 4. GET history-audit returns 4 tools including Nisoo SQLite runtime
	histRec := managementRequest(t, rt, http.MethodGet, toolboxHistoryAuditPath, nil, "admin")
	if histRec.Code != http.StatusOK {
		t.Fatalf("GET history-audit = %d: %s", histRec.Code, histRec.Body.String())
	}
	if !strings.Contains(histRec.Body.String(), `"toolId":"nisoo"`) {
		t.Fatalf("expected nisoo tool in history audit, got: %s", histRec.Body.String())
	}

	// 5. Seed repeated failures in execution_receipts -> POST distill-rules -> POST adopt into project rules
	now := mgmtNow()
	for i, evID := range []string{"ev_f1", "ev_f2"} {
		_, err := rt.configStore.db.ExecContext(context.Background(), `
			INSERT INTO execution_receipts(id, workspace_id, session_id, source, event_id, seq, kind, state, action_version, payload_json, created_at, updated_at)
			VALUES(?, 'default', 's1', 'codex', ?, ?, 'command_receipt', 'failed', 1, ?, ?, ?)`,
			"rc_"+evID, evID, i+1, `{"target":"npm run build","error":"missing module"}`, now, now)
		if err != nil {
			t.Fatalf("seed failed receipt: %v", err)
		}
	}

	distRec := managementRequest(t, rt, http.MethodPost, toolboxDistillRulesPath, map[string]any{}, "admin")
	if distRec.Code != http.StatusOK {
		t.Fatalf("POST distill-rules = %d: %s", distRec.Code, distRec.Body.String())
	}
	var distEnv struct {
		Data struct {
			Count int                      `json:"count"`
			Items []distilledRuleCandidate `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(distRec.Body.Bytes(), &distEnv); err != nil {
		t.Fatalf("decode distill response: %v", err)
	}
	if distEnv.Data.Count == 0 || distEnv.Data.Items[0].Occurrences < 2 {
		t.Fatalf("expected repeated failure candidate with occurrences >= 2, got %+v", distEnv.Data)
	}

	adoptRec := managementRequest(t, rt, http.MethodPost, toolboxAdoptRulePath, map[string]any{
		"projectId":    "default",
		"title":        distEnv.Data.Items[0].Title,
		"proposedRule": distEnv.Data.Items[0].ProposedRule,
	}, "admin")
	if adoptRec.Code != http.StatusOK {
		t.Fatalf("POST adopt rule = %d: %s", adoptRec.Code, adoptRec.Body.String())
	}
	var rulesMD string
	if err := rt.configStore.db.QueryRow(`SELECT rules_markdown FROM workspace_projects WHERE id='default'`).Scan(&rulesMD); err != nil {
		t.Fatalf("read adopted project rules: %v", err)
	}
	if !strings.Contains(rulesMD, "npm run build") {
		t.Fatalf("expected adopted rule inside workspace_projects.rules_markdown, got: %s", rulesMD)
	}
}
