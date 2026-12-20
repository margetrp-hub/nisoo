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

	rt := newIdleRuntime(t)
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
