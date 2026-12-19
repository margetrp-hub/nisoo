package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPersonaImpactEndpointReportsBindingsAndStewardship(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	_, err := rt.configStore.db.Exec(`UPDATE workspace_projects SET default_steward_persona_id='doubao' WHERE id='default'`)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/personas/doubao/impact?namespace=default", nil)
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleCoreConfig(rec, req, "/api/v1/personas/doubao/impact") || rec.Code != http.StatusOK {
		t.Fatalf("persona impact failed: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data personaRemovalImpact `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Data.RequiresMigration || len(out.Data.DefaultStewardProjIDs) != 1 || out.Data.DefaultStewardProjIDs[0] != "default" {
		t.Fatalf("unexpected persona impact: %+v", out.Data)
	}
}
