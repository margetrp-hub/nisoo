package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBot2APIGatewayConfigProbeAttachAndPinnedTarget(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// Mock bot2api server supporting /readyz, /v1/models, and /admin/status
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/readyz":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ready","accounts":221,"browser_running":false}`))
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer b2a-mock-fixture-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"muse-spark"},{"id":"grokbot"},{"id":"hark"},{"id":"cue"}]}`))
		case "/admin/status":
			// Simulate scoped client key (401 on /admin/*)
			http.Error(w, "admin only", http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set(adminTokenHeader, rt.adminToken)
		rec := httptest.NewRecorder()
		if !rt.handleNativeManagement(rec, req, path) {
			t.Fatalf("route not handled: %s %s", method, path)
		}
		return rec
	}

	// 1. Save gateway config (stripping trailing /v1 cleanly)
	putRec := doReq(http.MethodPut, bot2apiConfigPath, map[string]any{
		"baseUrl":           mock.URL + "/v1",
		"apiKey":            "b2a-mock-fixture-token",
		"enabled":           true,
		"syncMuseNativeBot": true,
	})
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT bot2api config failed: %d %s", putRec.Code, putRec.Body.String())
	}
	var cfgEnv struct {
		Data bot2apiGatewayConfig `json:"data"`
	}
	_ = json.Unmarshal(putRec.Body.Bytes(), &cfgEnv)
	if !cfgEnv.Data.Enabled || !cfgEnv.Data.CredentialReady || cfgEnv.Data.BaseURL != mock.URL || len(cfgEnv.Data.Platforms) != len(canonicalBot2APIPlatforms) {
		t.Fatalf("unexpected bot2api config: %+v", cfgEnv.Data)
	}

	// 2. Probe gateway using saved credentials
	probeRec := doReq(http.MethodPost, bot2apiProbePath, map[string]any{})
	if probeRec.Code != http.StatusOK {
		t.Fatalf("POST bot2api probe failed: %d %s", probeRec.Code, probeRec.Body.String())
	}
	var probeEnv struct {
		Data struct {
			OK            bool     `json:"ok"`
			KeyScope      string   `json:"keyScope"`
			TotalAccounts int      `json:"totalAccounts"`
			Models        []string `json:"models"`
		} `json:"data"`
	}
	_ = json.Unmarshal(probeRec.Body.Bytes(), &probeEnv)
	if !probeEnv.Data.OK || probeEnv.Data.KeyScope != "client_key" || probeEnv.Data.TotalAccounts != 221 || len(probeEnv.Data.Models) != 4 {
		t.Fatalf("unexpected probe response: %+v", probeEnv.Data)
	}

	// 3. Attach Meta Muse & Grok Bot platforms via bot2api
	attMuse := doReq(http.MethodPost, bot2apiAttachPath, map[string]any{
		"platform": "muse",
	})
	if attMuse.Code != http.StatusCreated {
		t.Fatalf("attach muse failed: %d %s", attMuse.Code, attMuse.Body.String())
	}
	attGrok := doReq(http.MethodPost, bot2apiAttachPath, map[string]any{
		"platform": "grokbot",
	})
	if attGrok.Code != http.StatusCreated {
		t.Fatalf("attach grokbot failed: %d %s", attGrok.Code, attGrok.Body.String())
	}
	// Idempotent re-attach returns 200
	attMuseAgain := doReq(http.MethodPost, bot2apiAttachPath, map[string]any{
		"platform": "muse",
	})
	if attMuseAgain.Code != http.StatusOK {
		t.Fatalf("expected idempotent 200 on repeat attach, got %d %s", attMuseAgain.Code, attMuseAgain.Body.String())
	}

	// 4. Verify runtime target stays strictly pinned to bot2api (never falls back to primary pool)
	targets := rt.resolveRuntimeTargetsForPreferredEngine(
		context.Background(),
		"model:bot2api|muse-spark",
		providerPolicyConfig{ProviderRetries: 1},
		[]runtimeProviderTarget{{Provider: "fallback-primary", Model: "gpt-fallback"}},
	)
	if len(targets) != 1 || targets[0].Provider != "bot2api" || targets[0].Model != "muse-spark" || targets[0].APIBase != mock.URL+"/v1" {
		t.Fatalf("expected strictly pinned single bot2api target, got %+v", targets)
	}

	// 5. Verify native_bot_connections 'muse' was synced to bot2api
	museCfg, err := rt.loadMuseNativeBotConfig(context.Background())
	if err != nil || !museCfg.Enabled || museCfg.APIBase != mock.URL+"/v1" || museCfg.Model != "muse-spark" {
		t.Fatalf("expected native muse bot synced to bot2api, got %+v (err=%v)", museCfg, err)
	}

	// 6. Verify Tailscale CGNAT HTTP URL is accepted while cloud metadata is rejected
	if got, err := normalizeBot2APIBaseURL("http://100.64.41.43:18610/v1/"); err != nil || got != "http://100.64.41.43:18610" {
		t.Fatalf("expected Tailscale HTTP bot2api URL allowed, got %q err=%v", got, err)
	}
	if _, err := normalizeBot2APIBaseURL("http://169.254.169.254/latest"); err == nil || !strings.Contains(err.Error(), "元数据") {
		t.Fatalf("expected metadata URL rejected, got err=%v", err)
	}

	// 7. Verify agent loop accepts Tailscale/loopback HTTP provider targets while rejecting public HTTP & metadata
	_, loopErr := rt.runAgentLoopWithTargetsAndHistory(
		context.Background(),
		runRecord{ID: "run-http-pub", PersonaID: "hajimi"},
		"hi", "sys", nil,
		[]runtimeProviderTarget{{Provider: "pub", Model: "m", APIBase: "http://example.com/v1"}},
		runtimeToolPolicy{}, runtimeMessagePolicy{},
	)
	if loopErr == nil || !strings.Contains(loopErr.Error(), "provider API base is invalid") {
		t.Fatalf("expected public HTTP rejected by agent loop, got %v", loopErr)
	}
	_, metaErr := rt.runAgentLoopWithTargetsAndHistory(
		context.Background(),
		runRecord{ID: "run-http-meta", PersonaID: "hajimi"},
		"hi", "sys", nil,
		[]runtimeProviderTarget{{Provider: "meta", Model: "m", APIBase: "http://169.254.169.254/v1"}},
		runtimeToolPolicy{}, runtimeMessagePolicy{},
	)
	if metaErr == nil || !strings.Contains(metaErr.Error(), "provider API base is invalid") {
		t.Fatalf("expected metadata HTTP rejected by agent loop, got %v", metaErr)
	}
}
