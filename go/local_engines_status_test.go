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
