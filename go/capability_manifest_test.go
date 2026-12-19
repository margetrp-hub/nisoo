package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSystemCapabilitiesManifestFormsAndNoSecretLeak(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	t.Setenv("ERDAI_MODEL_API_KEY", "sk-super-secret-value-never-leak")
	t.Setenv("NISOO_MODEL_API_KEY", "sk-different-secret-conflict")
	t.Setenv("ERDAI_HEADLESS_CLOUD", "1")

	req := httptest.NewRequest(http.MethodGet, systemCapabilitiesPath, nil)
	req.RemoteAddr = "127.0.0.1:43210"
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, systemCapabilitiesPath) {
		t.Fatalf("expected system capabilities path to be handled")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "sk-super-secret") || strings.Contains(body, "sk-different-secret") {
		t.Fatalf("secret leaked in capability manifest response")
	}

	var envelope struct {
		Data runtimeCapabilityManifest `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if envelope.Data.DeploymentForm != "docker_headless" {
		t.Fatalf("expected docker_headless, got %q", envelope.Data.DeploymentForm)
	}
	if len(envelope.Data.EnvConflicts) == 0 {
		t.Fatalf("expected env conflict to be reported in manifest")
	}
	foundPetUnsupported := false
	for _, item := range envelope.Data.Items {
		if item.ID == "desktop_pet_window" && item.Status == "unsupported" {
			foundPetUnsupported = true
		}
	}
	if !foundPetUnsupported {
		t.Fatalf("expected desktop_pet_window unsupported in docker_headless mode")
	}
}
