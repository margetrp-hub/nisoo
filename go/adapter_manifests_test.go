package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAdapterManifestValidationRejectsUnsafeAndMisclassifiedMCP(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// Builtins must all validate cleanly.
	for _, m := range builtinAdapterManifests() {
		if errs := validateAdapterManifest(m); len(errs) > 0 {
			t.Fatalf("builtin manifest %s invalid: %v", m.ID, errs)
		}
	}

	// MCP misclassified as chat assistant must be rejected.
	bad := declarativeAdapterManifest{
		ID:              "docs-mcp",
		DisplayName:     "Docs MCP",
		Kind:            "mcp",
		Category:        "assistant",
		Protocol:        "streamable_http",
		Capabilities:    []string{"docs_search;rm -rf /"},
		PermissionLevel: "read_only",
	}
	raw, _ := json.Marshal(bad)
	req := httptest.NewRequest(http.MethodPost, adapterManifestsValidatePath, bytes.NewReader(raw))
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, adapterManifestsValidatePath) {
		t.Fatalf("expected validate route to be handled")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid adapter manifest, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCustomACPAdapterManifestRegistrationAndA34ResumeGuard(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// 1. Register a custom declarative ACP assistant WITHOUT thread_resume capability (A34).
	custom := declarativeAdapterManifest{
		ID:              "acme-acp",
		DisplayName:     "Acme ACP 助手",
		Kind:            "cli",
		Category:        "assistant",
		Protocol:        "acp_stdio",
		Binary:          "acme-cli",
		Args:            []string{"--acp"},
		Capabilities:    []string{"text_turn"},
		PermissionLevel: "local_scoped",
		VersionRange:    ">=1.0.0",
	}
	raw, _ := json.Marshal(custom)
	regReq := httptest.NewRequest(http.MethodPost, adapterManifestsPath, bytes.NewReader(raw))
	regReq.Header.Set(adminTokenHeader, rt.adminToken)
	regRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(regRec, regReq, adapterManifestsPath) || regRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 registering custom ACP manifest, got %d: %s", regRec.Code, regRec.Body.String())
	}

	// 2. Listing manifests includes built-in ACP adapters (antigravity/workbuddy/claude/gemini) + custom manifest.
	listReq := httptest.NewRequest(http.MethodGet, adapterManifestsPath, nil)
	listReq.Header.Set(adminTokenHeader, rt.adminToken)
	listRec := httptest.NewRecorder()
	rt.handleNativeManagement(listRec, listReq, adapterManifestsPath)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list manifests failed: %d", listRec.Code)
	}
	body := listRec.Body.String()
	for _, wantID := range []string{"antigravity", "workbuddy", "claude", "gemini", "acme-acp"} {
		if !bytes.Contains([]byte(body), []byte(`"`+wantID+`"`)) {
			t.Fatalf("expected manifest %s in listing: %s", wantID, body)
		}
	}

	// 3. A34: resuming an existing thread on an adapter without thread_resume returns 409 resume_unsupported.
	turnRaw, _ := json.Marshal(map[string]any{
		"agent":    "acme-acp",
		"question": "continue previous run",
		"threadId": "prev-thread-1",
	})
	turnReq := httptest.NewRequest(http.MethodPost, chatNativeTurnPath, bytes.NewReader(turnRaw))
	turnReq.RemoteAddr = "127.0.0.1:50123"
	turnReq.Header.Set(adminTokenHeader, rt.adminToken)
	turnRec := httptest.NewRecorder()
	rt.handleNativeManagement(turnRec, turnReq, chatNativeTurnPath)
	if turnRec.Code != http.StatusConflict || !bytes.Contains(turnRec.Body.Bytes(), []byte("resume_unsupported")) {
		t.Fatalf("expected 409 resume_unsupported for non-resume ACP adapter, got %d: %s", turnRec.Code, turnRec.Body.String())
	}
}
