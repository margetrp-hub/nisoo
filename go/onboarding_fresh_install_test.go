package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
)

func TestFreshInstallHasNoPlaceholderBotOrUnconfiguredAlerts(t *testing.T) {
	// Ensure clean environment with zero model API keys.
	for _, key := range []string{
		"ERDAI_MODEL_API_KEY", "ERDAI_GROK_API_KEY", "ERDAI_IMAGE_API_KEY",
		"ERDAI_OPENAI_API_KEY", "ERDAI_DEEPSEEK_API_KEY", "ERDAI_GEMINI_API_KEY",
	} {
		t.Setenv(key, "")
	}

	dbPath := filepath.Join(t.TempDir(), "fresh.sqlite3")
	store, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatalf("open fresh config store: %v", err)
	}
	defer store.Close()

	var botCount, endpointCount, connCount int
	_ = store.db.QueryRow("SELECT count(*) FROM agent_instances").Scan(&botCount)
	_ = store.db.QueryRow("SELECT count(*) FROM model_endpoints").Scan(&endpointCount)
	_ = store.db.QueryRow("SELECT count(*) FROM provider_connections").Scan(&connCount)
	if botCount != 0 {
		t.Fatalf("expected 0 default agent_instances on fresh install, got %d", botCount)
	}
	if endpointCount != 0 {
		t.Fatalf("expected 0 unconfigured model_endpoints on fresh install, got %d", endpointCount)
	}
	if connCount != 0 {
		t.Fatalf("expected 0 unconfigured provider_connections on fresh install, got %d", connCount)
	}

	var activePersona string
	if err := store.db.QueryRow("SELECT COALESCE(active_persona_id, '') FROM runtime_config WHERE id = 1").Scan(&activePersona); err != nil {
		t.Fatal(err)
	}
	if activePersona != "" {
		t.Fatalf("expected empty active persona on fresh install (aqi retired), got %q", activePersona)
	}

	// Verify overview & trends report 0 configured models and 0 alerts (even if
	// an unconfigured endpoint + failed health row were manually inserted).
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.modelAPIKey = ""
	rt.grokAPIKey = ""
	rt.imageAPIKey = ""
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-unconf', 'unconf', 'openai_chat_completion', 'https://api.example.invalid/v1', 'MISSING_TEST_KEY_XYZ', '', 60, 1, '2026-12-17T00:00:00Z', '2026-12-17T00:00:00Z')`); err != nil {
		t.Fatalf("insert conn-unconf: %v", err)
	}
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('ep-unconf', 'unconf', 'demo-model', 1, '["chat"]', 0, 0, 0.8, 10, 128000, 'llm', '', '2026-12-17T00:00:00Z', '2026-12-17T00:00:00Z')`); err != nil {
		t.Fatalf("insert ep-unconf: %v", err)
	}
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoint_connections (endpoint_id, connection_id, updated_at) VALUES ('ep-unconf', 'conn-unconf', '2026-12-17T00:00:00Z')`); err != nil {
		t.Fatalf("insert endpoint conn: %v", err)
	}
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_health (endpoint_id, healthy, error_rate, consecutive_failures, status_message, checked_at) VALUES ('ep-unconf', 0, 1.0, 1, 'missing api key', '2026-12-17T00:00:00Z')`); err != nil {
		t.Fatalf("insert health: %v", err)
	}

	ovRec := managementRequest(t, rt, http.MethodGet, "/api/v1/overview", nil, "admin")
	if ovRec.Code != http.StatusOK {
		t.Fatalf("overview status = %d: %s", ovRec.Code, ovRec.Body.String())
	}
	var ov struct {
		Data struct {
			Models struct {
				Configured   int64 `json:"configured"`
				Healthy      int64 `json:"healthy"`
				Unconfigured int64 `json:"unconfigured"`
			} `json:"models"`
		} `json:"data"`
	}
	if err := json.Unmarshal(ovRec.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	if ov.Data.Models.Configured != 0 || ov.Data.Models.Healthy != 0 || ov.Data.Models.Unconfigured < 1 {
		t.Fatalf("unconfigured endpoint miscounted in overview: %+v", ov.Data.Models)
	}

	trRec := managementRequest(t, rt, http.MethodGet, "/api/v1/observability/trends", nil, "admin")
	if trRec.Code != http.StatusOK {
		t.Fatalf("trends status = %d: %s", trRec.Code, trRec.Body.String())
	}
	var tr struct {
		Data struct {
			Alerts []observabilityUpstreamAlert `json:"alerts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(trRec.Body.Bytes(), &tr); err != nil {
		t.Fatal(err)
	}
	for _, al := range tr.Data.Alerts {
		if al.EndpointID == "ep-unconf" {
			t.Fatalf("unconfigured endpoint leaked into upstream alerts: %+v", al)
		}
	}
}
