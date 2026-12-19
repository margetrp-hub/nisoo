package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSystemLocalEnginesStatusEndpoint(t *testing.T) {
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":                  true,
			"router_model":        "router-v5",
			"router_multi_task":   true,
			"router_heads":        []string{"emotion", "memory_worth", "social"},
			"guard_model":         "guard-v3",
			"guard_context_aware": true,
			"reranker_model":      "reranker-v2",
		})
	}))
	defer sidecar.Close()

	t.Setenv("ERDAI_PATCH_SIDECAR_URL", sidecar.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")
	t.Setenv("ERDAI_MEDIA_CHECK_URL", "")

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken
	rec := managementRequest(t, rt, http.MethodGet, "/api/v1/system/local-engines", nil, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/system/local-engines = %d: %s", rec.Code, rec.Body.String())
	}

	var envelope struct {
		Data struct {
			Engines []localEngineProbeResult `json:"engines"`
			Summary struct {
				Total      int `json:"total"`
				Configured int `json:"configured"`
				Healthy    int `json:"healthy"`
			} `json:"summary"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode local-engines response: %v", err)
	}
	if envelope.Data.Summary.Total != 3 || envelope.Data.Summary.Healthy < 1 {
		t.Fatalf("unexpected summary: %+v", envelope.Data.Summary)
	}
	var patch *localEngineProbeResult
	for i := range envelope.Data.Engines {
		if envelope.Data.Engines[i].ID == "patch-sidecar" {
			patch = &envelope.Data.Engines[i]
			break
		}
	}
	if patch == nil || !patch.Healthy || patch.Details["router_model"] != "router-v5" || patch.Details["guard_context_aware"] != true {
		t.Fatalf("unexpected patch-sidecar probe result: %+v", patch)
	}
}

func TestSystemLocalEnginesResolvesEmbeddingViaBindingTable(t *testing.T) {
	embedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":    true,
			"model": "bge-base-erdai",
			"dim":   768,
		})
	}))
	defer embedServer.Close()

	t.Setenv("ERDAI_PATCH_SIDECAR_URL", "")
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")
	t.Setenv("ERDAI_MEDIA_CHECK_URL", "")

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	if _, err := rt.configStore.db.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('local-embed-conn', 'local-embed', 'openai_embeddings', ?, 'ERDAI_LOCAL_SEMANTIC_KEY', '', 30, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')
	`, embedServer.URL+"/v1"); err != nil {
		t.Fatalf("insert provider_connection: %v", err)
	}
	insertTestEndpoint(t, rt.configStore.db, "local-embed-ep", "bge-base-erdai", []string{"embedding"}, "chat", "")
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at) VALUES ('local-embed-ep', 'local-embed-conn', '2026-01-01T00:00:00Z')
	`); err != nil {
		t.Fatalf("insert binding: %v", err)
	}

	rec := managementRequest(t, rt, http.MethodGet, "/api/v1/system/local-engines?refresh=1", nil, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/system/local-engines = %d: %s", rec.Code, rec.Body.String())
	}
	var envelope struct {
		Data struct {
			Engines []localEngineProbeResult `json:"engines"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	var embed *localEngineProbeResult
	for i := range envelope.Data.Engines {
		if envelope.Data.Engines[i].ID == "embedding" {
			embed = &envelope.Data.Engines[i]
			break
		}
	}
	if embed == nil || !embed.Healthy || embed.Details["model"] != "bge-base-erdai" {
		t.Fatalf("expected healthy local embedding engine joined via model_endpoint_connections, got %+v", embed)
	}
}
