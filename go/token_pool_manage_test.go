package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestTokenPoolDeleteCleanupDisabledAndEnabledSync(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := context.Background()
	now := mgmtNow()

	// Seed 1 enabled + 2 disabled legacy API connections and endpoints (distinct provider names as enforced by schema)
	seedConn := func(id, provider, base string, en int, model string) {
		_, err := rt.configStore.db.ExecContext(ctx, `
			INSERT OR REPLACE INTO provider_connections(id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
			VALUES(?, ?, 'openai_chat_completion', ?, '', '', 60, ?, ?, ?)`,
			id, provider, base, en, now, now)
		if err != nil {
			t.Fatalf("seed conn %s: %v", id, err)
		}
		_, err = rt.configStore.db.ExecContext(ctx, `
			INSERT OR REPLACE INTO model_endpoints(id, provider, model, priority, enabled, created_at, updated_at)
			VALUES(?, ?, ?, 10, ?, ?, ?)`,
			"ep-"+id, provider, model, en, now, now)
		if err != nil {
			t.Fatalf("seed ep %s: %v", id, err)
		}
		_, err = rt.configStore.db.ExecContext(ctx, `
			INSERT OR REPLACE INTO model_endpoint_connections(endpoint_id, connection_id, updated_at)
			VALUES(?, ?, ?)`,
			"ep-"+id, id, now)
		if err != nil {
			t.Fatalf("seed binding %s: %v", id, err)
		}
	}
	seedConn("conn-active-grok", "doubao-grok46", "https://fast.example.com/v1", 1, "grok-4.6")
	seedConn("colab-v64", "colab-v64", "https://dead.trycloudflare.com/v1", 0, "erdai-14b-v64")
	seedConn("google-k1", "google-k1", "https://generativelanguage.googleapis.com/v1beta", 0, "gemini-3.5-flash")

	// 1. GET token pool surfaces model names & connection bindings
	rec := managementRequest(t, rt, http.MethodGet, tokenPoolPath, nil, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET token-pool = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "grok-4.6") || !strings.Contains(rec.Body.String(), "colab-v64") || !strings.Contains(rec.Body.String(), "doubao-grok46") {
		t.Fatalf("expected seeded models in token pool, got: %s", rec.Body.String())
	}

	// 2. DELETE single disabled API channel (api:colab-v64)
	delPath := tokenPoolItemsPrefix + url.PathEscape("api:colab-v64")
	delRec := managementRequest(t, rt, http.MethodDelete, delPath, nil, "admin")
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE single item = %d: %s", delRec.Code, delRec.Body.String())
	}
	if strings.Contains(delRec.Body.String(), "colab-v64") {
		t.Fatalf("expected colab-v64 removed after DELETE, got: %s", delRec.Body.String())
	}

	// 3. Reject deleting built-in CLI item
	badDel := managementRequest(t, rt, http.MethodDelete, tokenPoolItemsPrefix+url.PathEscape("sub:codex"), nil, "admin")
	if badDel.Code == http.StatusOK {
		t.Fatalf("expected built-in CLI delete to be rejected")
	}

	// 4. POST cleanup-disabled removes remaining disabled api_key (google-k1) while keeping doubao-grok46
	cleanRec := managementRequest(t, rt, http.MethodPost, tokenPoolCleanupDisabledPath, map[string]any{}, "admin")
	if cleanRec.Code != http.StatusOK {
		t.Fatalf("POST cleanup-disabled = %d: %s", cleanRec.Code, cleanRec.Body.String())
	}
	var cleanEnv struct {
		Data struct {
			RemovedCount int             `json:"removedCount"`
			Items        []tokenPoolItem `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(cleanRec.Body.Bytes(), &cleanEnv); err != nil {
		t.Fatalf("decode cleanup response: %v", err)
	}
	if cleanEnv.Data.RemovedCount < 1 {
		t.Fatalf("expected removedCount >= 1, got %+v", cleanEnv.Data)
	}
	if strings.Contains(cleanRec.Body.String(), "google-k1") {
		t.Fatalf("expected google-k1 cleaned up, got: %s", cleanRec.Body.String())
	}
	if !strings.Contains(cleanRec.Body.String(), "doubao-grok46") {
		t.Fatalf("expected doubao-grok46 preserved, got: %s", cleanRec.Body.String())
	}

	// 5. PUT /api/v1/token-pool/order disabling doubao-grok46 syncs to provider_connections & model_endpoints
	falseVal := false
	ordRec := managementRequest(t, rt, http.MethodPut, tokenPoolOrderPath, map[string]any{
		"items": []map[string]any{
			{"id": "api:conn-active-grok", "kind": "api_key", "refId": "conn-active-grok", "label": "doubao-grok46", "provider": "doubao-grok46", "model": "grok-4.6", "enabled": falseVal},
		},
	}, "admin")
	if ordRec.Code != http.StatusOK {
		t.Fatalf("PUT order disable = %d: %s", ordRec.Code, ordRec.Body.String())
	}
	var connEn, epEn int
	_ = rt.configStore.db.QueryRowContext(ctx, `SELECT enabled FROM provider_connections WHERE id='conn-active-grok'`).Scan(&connEn)
	_ = rt.configStore.db.QueryRowContext(ctx, `SELECT enabled FROM model_endpoints WHERE id='ep-conn-active-grok'`).Scan(&epEn)
	if connEn != 0 || epEn != 0 {
		t.Fatalf("expected enabled sync to 0, got conn=%d ep=%d", connEn, epEn)
	}

	// 6. PUT /api/v1/native-bots/muse accepts direct apiKey (stored in managed credential store, never SQLite) and enables bot:muse in token pool
	trueVal := true
	museRec := managementRequest(t, rt, http.MethodPut, nativeBotMusePath, map[string]any{
		"mode":          "responses_api",
		"apiBase":       "https://api.meta.ai/v1",
		"model":         "muse-wonder-1.0",
		"credentialRef": "NISOO_MUSE_API_KEY",
		"apiKey":        "muse-live-test-key",
		"enabled":       trueVal,
	}, "admin")
	if museRec.Code != http.StatusOK {
		t.Fatalf("PUT muse native bot with apiKey = %d: %s", museRec.Code, museRec.Body.String())
	}
	if !strings.Contains(museRec.Body.String(), `"credentialReady":true`) {
		t.Fatalf("expected credentialReady=true after direct apiKey save, got: %s", museRec.Body.String())
	}
	afterMuse := managementRequest(t, rt, http.MethodGet, tokenPoolPath+"?refresh=1", nil, "admin")
	if afterMuse.Code != http.StatusOK || !strings.Contains(afterMuse.Body.String(), `"id":"bot:muse"`) {
		t.Fatalf("expected bot:muse in refreshed token pool, got: %s", afterMuse.Body.String())
	}

	// 7. Magpie-style Routing Pools: 3 built-in pools + strategy update + multi-model under single provider
	if !strings.Contains(afterMuse.Body.String(), `"id":"primary"`) || !strings.Contains(afterMuse.Body.String(), `"id":"worker"`) || !strings.Contains(afterMuse.Body.String(), `"id":"lightweight"`) {
		t.Fatalf("expected 3 builtin routing pools in token pool snapshot, got: %s", afterMuse.Body.String())
	}
	addModelRec := managementRequest(t, rt, http.MethodPost, tokenPoolProvidersPrefix+"conn-active-grok/models", map[string]any{
		"models": []string{"grok-4-mini", "gpt-5.4"},
	}, "admin")
	if addModelRec.Code != http.StatusOK || !strings.Contains(addModelRec.Body.String(), "grok-4-mini") || !strings.Contains(addModelRec.Body.String(), "gpt-5.4") {
		t.Fatalf("POST add provider models = %d: %s", addModelRec.Code, addModelRec.Body.String())
	}
	delModelRec := managementRequest(t, rt, http.MethodDelete, tokenPoolProvidersPrefix+"conn-active-grok/models/grok-4-mini", nil, "admin")
	if delModelRec.Code != http.StatusOK || strings.Contains(delModelRec.Body.String(), "grok-4-mini") {
		t.Fatalf("DELETE provider model = %d: %s", delModelRec.Code, delModelRec.Body.String())
	}
	poolUpdateRec := managementRequest(t, rt, http.MethodPut, tokenPoolPoolsPrefix+"primary", map[string]any{
		"strategy":        "rotate",
		"memberIds":       []string{"api:conn-active-grok", "bot:muse"},
		"autoFailover":    true,
		"cooldownSeconds": 90,
		"enabled":         true,
	}, "admin")
	if poolUpdateRec.Code != http.StatusOK || !strings.Contains(poolUpdateRec.Body.String(), `"strategy":"rotate"`) {
		t.Fatalf("PUT routing pool = %d: %s", poolUpdateRec.Code, poolUpdateRec.Body.String())
	}
	// Verify resolveRoutingPool honors strategy & skips disabled/cooling members
	resolved, err := rt.resolveRoutingPool(ctx, "primary")
	if err != nil || len(resolved) != 1 || resolved[0].ID != "bot:muse" {
		t.Fatalf("expected only enabled bot:muse resolved (conn-active-grok was disabled in step 5), got %+v err=%v", resolved, err)
	}
}
