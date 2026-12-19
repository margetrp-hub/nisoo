package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBudgetGuardBlocksCallsWhenHardLimitExceeded(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	body, _ := json.Marshal(map[string]any{
		"hardLimitUsd":  1.50,
		"warnRatio":     0.8,
		"maxTurnTokens": 8000,
		"enabled":       true,
	})
	req := httptest.NewRequest(http.MethodPut, usageBudgetPath, bytes.NewReader(body))
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, usageBudgetPath) || rec.Code != http.StatusOK {
		t.Fatalf("save budget policy failed: %d %s", rec.Code, rec.Body.String())
	}

	if err := rt.checkBudgetAllowance(context.Background(), ""); err != nil {
		t.Fatalf("expected under-budget check to pass, got %v", err)
	}

	// Record usage exceeding $1.50 this month.
	_, err := rt.configStore.db.Exec(`INSERT INTO model_usage_events(
		id, run_id, endpoint_id, provider, model, prompt_tokens, completion_tokens, total_tokens,
		input_cost_per_million, output_cost_per_million, estimated_cost, source, usage_source, created_at
	) VALUES('u-over-1', 'run-over-1', 'ep-1', 'openai', 'gpt-5', 1000, 1000, 2000, 10, 30, 1.85, 'runtime_observed', 'observed', ?)`,
		time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatalf("insert usage event: %v", err)
	}

	err = rt.checkBudgetAllowance(context.Background(), "")
	if err == nil {
		t.Fatalf("expected hard budget limit to block call")
	}
	apiErr, ok := err.(*coreAPIError)
	if !ok || apiErr.status != http.StatusTooManyRequests || apiErr.code != "budget_exceeded" {
		t.Fatalf("expected 429 budget_exceeded, got %#v", err)
	}
}
