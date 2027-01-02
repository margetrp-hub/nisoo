package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestCheckProviderHealthCancelsCleanlyWhenSemaphoreFull guards against the
// select-break semaphore theft deadlock where canceling ctx while >=4 probes
// are in-flight caused <-sem to drain an active worker's slot and hang Close().
func TestCheckProviderHealthCancelsCleanlyWhenSemaphoreFull(t *testing.T) {
	var entered atomic.Int32
	allFourBusy := make(chan struct{})
	releaseHandlers := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if entered.Add(1) == 4 {
			close(allFourBusy)
		}
		select {
		case <-r.Context().Done():
		case <-releaseHandlers:
		}
		http.Error(w, "canceled", http.StatusRequestTimeout)
	}))
	defer srv.Close()
	defer close(releaseHandlers)

	rt := newDormantRuntime(t)
	defer rt.Close()
	rt.client = srv.Client()
	t.Setenv("NISOO_HEALTH_CANCEL_KEY", "sk-health-cancel-test-key")

	// Disable seeded endpoints so only our 6 controlled blocking endpoints are probed.
	if _, err := rt.configStore.db.Exec(`UPDATE model_endpoints SET enabled = 0`); err != nil {
		t.Fatalf("disable seeded endpoints: %v", err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-cancel-test', 'openai-cancel', 'openai_chat_completion', ?, 'NISOO_HEALTH_CANCEL_KEY', 10, 1, '2026-12-20T00:00:00Z', '2026-12-20T00:00:00Z')
	`, srv.URL); err != nil {
		t.Fatalf("insert connection: %v", err)
	}
	for i := 1; i <= 6; i++ {
		epID := fmt.Sprintf("ep-cancel-%d", i)
		if _, err := rt.configStore.db.Exec(`
			INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
			VALUES (?, 'openai-cancel', 'gpt-test', 1, '["chat"]', 1, 2, 0.9, 100, 128000, 'llm', '', '2026-12-20T00:00:00Z', '2026-12-20T00:00:00Z')
		`, epID); err != nil {
			t.Fatalf("insert endpoint %d: %v", i, err)
		}
		if _, err := rt.configStore.db.Exec(`
			INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
			VALUES (?, 'conn-cancel-test', '2026-12-20T00:00:00Z')
		`, epID); err != nil {
			t.Fatalf("bind endpoint %d: %v", i, err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.checkProviderHealth(ctx)
	}()

	select {
	case <-allFourBusy:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("timed out waiting for 4 concurrent health probes to occupy semaphore")
	}
	// Give the main loop a brief moment to block on the 5th endpoint's select before canceling.
	time.Sleep(25 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("checkProviderHealth deadlocked after context cancellation with full semaphore")
	}
}

func TestStartProviderHealthWorkerOnlyPrunesAndNeverActivelyProbes(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	origDelay := providerHealthPruneInitialDelay
	origInterval := providerHealthPruneInterval
	providerHealthPruneInitialDelay = 15 * time.Millisecond
	providerHealthPruneInterval = 25 * time.Millisecond
	t.Cleanup(func() {
		providerHealthPruneInitialDelay = origDelay
		providerHealthPruneInterval = origInterval
	})

	rt := newDormantRuntime(t)
	defer rt.Close()
	rt.client = srv.Client()
	t.Setenv("NISOO_NO_BG_PROBE_KEY", "sk-no-bg-probe-test")

	now := time.Now().UTC().Format(time.RFC3339Nano)
	expired := time.Now().UTC().Add(-72 * time.Hour).Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`UPDATE model_endpoints SET enabled = 0`); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-no-bg', 'openai-no-bg', 'openai_chat_completion', ?, 'NISOO_NO_BG_PROBE_KEY', 5, 1, ?, ?)
	`, srv.URL+"/v1", now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('ep-no-bg', 'openai-no-bg', 'grok-4.6', 1, '["chat"]', 1, 2, 0.9, 100, 128000, 'llm', '', ?, ?)
	`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at) VALUES ('ep-no-bg', 'conn-no-bg', ?)
	`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_health_samples (endpoint_id, healthy, latency_ms, error_rate, status_message, checked_at)
		VALUES ('ep-no-bg', 1, 50, 0, '', ?)
	`, expired); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	rt.startProviderHealthWorker(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var remaining int
		if err := rt.configStore.db.QueryRow(`SELECT count(*) FROM model_health_samples WHERE endpoint_id = 'ep-no-bg'`).Scan(&remaining); err == nil && remaining == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	rt.workers.Wait()

	if got := hits.Load(); got != 0 {
		t.Fatalf("background provider health worker sent %d active HTTP probe(s); want 0", got)
	}
	var remaining int
	if err := rt.configStore.db.QueryRow(`SELECT count(*) FROM model_health_samples WHERE endpoint_id = 'ep-no-bg'`).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("expected expired model_health_samples to be pruned, remaining=%d", remaining)
	}
}

func TestManualProviderConnectionTestUsesZeroCostModelsEndpoint(t *testing.T) {
	var seenMethod, seenPath string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod = r.Method
		seenPath = r.URL.Path
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			http.Error(w, "billable endpoint forbidden", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]string{{"id": "grok-4.6"}}})
	}))
	defer srv.Close()

	rt := newDormantRuntime(t)
	defer rt.Close()
	rt.client = srv.Client()
	t.Setenv("NISOO_ZERO_COST_TEST_KEY", "sk-zero-cost-test")

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-zero-cost', 'zero-cost', 'openai_chat_completion', ?, 'NISOO_ZERO_COST_TEST_KEY', 5, 1, ?, ?)
	`, srv.URL+"/v1", now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('ep-zero-cost', 'zero-cost', 'grok-4.6', 1, '["chat"]', 2, 10, 0.9, 100, 128000, 'llm', '', ?, ?)
	`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at) VALUES ('ep-zero-cost', 'conn-zero-cost', ?)
	`, now); err != nil {
		t.Fatal(err)
	}
	// Seed recent traffic to ensure explicit manual test still runs a live zero-cost /models check.
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_usage_events (id, run_id, endpoint_id, provider, model, prompt_tokens, completion_tokens, total_tokens, created_at)
		VALUES ('u-manual-1', 'run-manual-1', 'ep-zero-cost', 'zero-cost', 'grok-4.6', 10, 5, 15, ?)
	`, now); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/provider-connections/conn-zero-cost/test", nil)
	rec := httptest.NewRecorder()
	if err := rt.handleProviderConnectionTest(rec, req, req.URL.Path); err != nil {
		t.Fatalf("handleProviderConnectionTest failed: %v", err)
	}
	if rec.Code != http.StatusOK || seenMethod != http.MethodGet || seenPath != "/v1/models" {
		t.Fatalf("manual test got status=%d method=%q path=%q body=%s", rec.Code, seenMethod, seenPath, rec.Body.String())
	}
}
