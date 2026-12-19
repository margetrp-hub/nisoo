package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	managementAdminToken   = "management-admin-token-at-least-32-bytes"
	managementRuntimeToken = "management-runtime-token-at-least-32-bytes"
)

func newManagementRuntime(t *testing.T) *AgentRuntime {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`
		PRAGMA foreign_keys = ON;
		PRAGMA user_version = 13;
		CREATE TABLE model_endpoints (
			id TEXT PRIMARY KEY, provider TEXT NOT NULL, model TEXT NOT NULL,
			enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)), capabilities_json TEXT NOT NULL,
			input_cost_per_million REAL NOT NULL CHECK (input_cost_per_million >= 0),
			output_cost_per_million REAL NOT NULL CHECK (output_cost_per_million >= 0),
			pricing_source TEXT NOT NULL DEFAULT '', pricing_checked_at TEXT NOT NULL DEFAULT '',
			pricing_currency TEXT NOT NULL DEFAULT 'USD',
			quality_score REAL NOT NULL CHECK (quality_score BETWEEN 0 AND 1), priority REAL NOT NULL,
			max_context_tokens INTEGER NOT NULL CHECK (max_context_tokens >= 0),
			execution_kind TEXT NOT NULL, adapter_ref TEXT NOT NULL,
			created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
			UNIQUE(provider, model)
		);
		CREATE TABLE model_health (
			endpoint_id TEXT PRIMARY KEY REFERENCES model_endpoints(id) ON DELETE CASCADE,
			healthy INTEGER NOT NULL, latency_ms INTEGER, error_rate REAL NOT NULL,
			consecutive_failures INTEGER NOT NULL, status_message TEXT NOT NULL DEFAULT '',
			checked_at TEXT NOT NULL
		);
		CREATE TABLE model_health_samples (
			id INTEGER PRIMARY KEY AUTOINCREMENT, endpoint_id TEXT NOT NULL,
			healthy INTEGER NOT NULL, latency_ms INTEGER, error_rate REAL NOT NULL,
			status_message TEXT NOT NULL DEFAULT '', checked_at TEXT NOT NULL
		);
		CREATE TABLE provider_connections (
			id TEXT PRIMARY KEY, provider TEXT NOT NULL UNIQUE, protocol TEXT NOT NULL,
			api_base TEXT NOT NULL, credential_ref TEXT NOT NULL DEFAULT '', pricing_url TEXT NOT NULL DEFAULT '', timeout_seconds INTEGER NOT NULL,
			enabled INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
		);
		CREATE TABLE model_endpoint_connections (
			endpoint_id TEXT PRIMARY KEY REFERENCES model_endpoints(id) ON DELETE CASCADE,
			connection_id TEXT NOT NULL REFERENCES provider_connections(id) ON DELETE RESTRICT,
			updated_at TEXT NOT NULL
		);
		` + routingUndoSchema + `
		CREATE TABLE routing_control (id INTEGER PRIMARY KEY, mode TEXT NOT NULL, updated_at TEXT NOT NULL);
		INSERT INTO routing_control VALUES (1, 'auto', '2026-08-02T00:00:00Z');
		CREATE TABLE routing_lane_locks (
			lane TEXT PRIMARY KEY, endpoint_id TEXT NOT NULL REFERENCES model_endpoints(id) ON DELETE CASCADE,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE routing_lane_profiles (
			lane TEXT PRIMARY KEY, required_capabilities_json TEXT NOT NULL,
			preferred_capabilities_json TEXT NOT NULL, updated_at TEXT NOT NULL
		);
		INSERT INTO routing_lane_profiles VALUES ('chat', '["chat"]', '[]', '2026-08-02T00:00:00Z');
		INSERT INTO routing_lane_profiles VALUES ('image', '["image_generation"]', '[]', '2026-08-02T00:00:00Z');
		CREATE TABLE tools (
			id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, description TEXT NOT NULL,
			capabilities_json TEXT NOT NULL, risk_level INTEGER NOT NULL, enabled INTEGER NOT NULL,
			config_json TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
		);
		CREATE TABLE skills (id TEXT PRIMARY KEY);
		CREATE TABLE mcp_servers (id TEXT PRIMARY KEY);
		CREATE TABLE personas (id TEXT PRIMARY KEY);
		CREATE TABLE worldbook_entries (id TEXT PRIMARY KEY);
		CREATE TABLE knowledge_documents (id TEXT PRIMARY KEY);
		CREATE TABLE runs (id TEXT PRIMARY KEY);
		CREATE TABLE deliveries (id TEXT PRIMARY KEY);
		CREATE TABLE runtime_config (id INTEGER PRIMARY KEY);
		CREATE TABLE admin_directives (id TEXT PRIMARY KEY);
		CREATE TABLE knowledge_candidates (id TEXT PRIMARY KEY);
		CREATE TABLE transport_events (event_id TEXT PRIMARY KEY);
		CREATE TABLE agent_runs (id TEXT PRIMARY KEY);
		CREATE TABLE agent_deliveries (id TEXT PRIMARY KEY);
		CREATE TABLE run_stage_events (id INTEGER PRIMARY KEY);
		CREATE TABLE agent_transport_events (event_id TEXT PRIMARY KEY);
		CREATE TABLE integration_settings (
			id TEXT PRIMARY KEY, config_json TEXT NOT NULL, updated_at TEXT NOT NULL
		);
		CREATE TABLE agent_plugins (
			id TEXT PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL,
			version TEXT NOT NULL, author TEXT NOT NULL, source TEXT NOT NULL,
			enabled INTEGER NOT NULL, manifest_json TEXT NOT NULL,
			created_at TEXT NOT NULL, updated_at TEXT NOT NULL
		);
		INSERT INTO integration_settings VALUES (
			'channel_runtime',
			'{"mode":"off","agentCoreUrl":"http://erdai-agent-core:6280","consumerId":"erdai-runtime","captureUnaddressedGroups":false,"requestTimeoutSeconds":5,"deliveryPollSeconds":2,"fallbackOnCoreError":false,"compatibilitySyncEnabled":true}',
			'2026-08-02T00:00:00Z'
		);
		INSERT INTO integration_settings VALUES (
			'qq_official',
			'{"enabled":true,"groupC2C":true,"guildDirectMessage":true,"credentialConfigured":false,"platformId":"Doubao","appid":"","credentialRefs":{}}',
			'2026-08-02T00:00:00Z'
		);
		INSERT INTO integration_settings VALUES ('provider_policy', '{}', '2026-08-02T00:00:00Z');
		INSERT INTO integration_settings VALUES ('message_policy', '{}', '2026-08-02T00:00:00Z');
		INSERT INTO integration_settings VALUES ('group_chat_policy', '{}', '2026-08-02T00:00:00Z');
		INSERT INTO integration_settings VALUES ('companion_policy', '{}', '2026-08-02T00:00:00Z');
		INSERT INTO integration_settings VALUES ('runtime_policy', '{}', '2026-08-02T00:00:00Z');
		INSERT INTO integration_settings VALUES ('grok_policy', '{}', '2026-08-02T00:00:00Z');
		INSERT INTO integration_settings VALUES ('memory_policy', '{}', '2026-08-02T00:00:00Z');
		INSERT INTO integration_settings VALUES ('ops_policy', '{}', '2026-08-02T00:00:00Z');
		INSERT INTO integration_settings VALUES ('image_policy', '{}', '2026-08-02T00:00:00Z');
		CREATE TABLE platform_integrations (
			id TEXT PRIMARY KEY, platform_type TEXT NOT NULL, display_name TEXT NOT NULL,
			enabled INTEGER NOT NULL, credential_configured INTEGER NOT NULL,
			settings_json TEXT NOT NULL, credential_refs_json TEXT NOT NULL,
			created_at TEXT NOT NULL, updated_at TEXT NOT NULL
		);
		CREATE TABLE audit_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT, actor TEXT NOT NULL, action TEXT NOT NULL,
			target_type TEXT NOT NULL, target_id TEXT, details_json TEXT NOT NULL,
			created_at TEXT NOT NULL
		);
		CREATE TABLE shadow_interactions (
			id INTEGER PRIMARY KEY AUTOINCREMENT, transport TEXT NOT NULL,
			conversation_hash TEXT NOT NULL, sender_hash TEXT NOT NULL,
			message_length INTEGER NOT NULL, has_image INTEGER NOT NULL, has_audio INTEGER NOT NULL,
			legacy_model TEXT NOT NULL, lane TEXT NOT NULL,
			selected_endpoint_id TEXT REFERENCES model_endpoints(id) ON DELETE SET NULL,
			route_json TEXT NOT NULL, created_at TEXT NOT NULL
		);
	`)
	if err != nil {
		t.Fatal(err)
	}
	return &AgentRuntime{
		configStore: &coreConfigStore{db: db},
		adminToken:  managementAdminToken, runtimeToken: managementRuntimeToken,
	}
}

func managementRequest(t *testing.T, runtime *AgentRuntime, method, path string, payload any, auth string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&body).Encode(payload); err != nil {
			t.Fatal(err)
		}
	}
	request := httptest.NewRequest(method, path, &body)
	request.Header.Set("Content-Type", "application/json")
	switch auth {
	case "admin":
		request.Header.Set(adminTokenHeader, managementAdminToken)
	case "runtime":
		request.Header.Set("Authorization", "Bearer "+managementRuntimeToken)
	}
	recorder := httptest.NewRecorder()
	if !runtime.handleNativeManagement(recorder, request, request.URL.Path) {
		t.Fatalf("management route was not handled: %s", path)
	}
	return recorder
}

func managementData(t *testing.T, recorder *httptest.ResponseRecorder, target any) {
	t.Helper()
	if err := json.Unmarshal(recorder.Body.Bytes(), target); err != nil {
		t.Fatalf("decode %d response: %v: %s", recorder.Code, err, recorder.Body.String())
	}
}

func TestConfigLayerManifestIsExplicitAndReadOnly(t *testing.T) {
	runtime := newManagementRuntime(t)
	recorder := managementRequest(t, runtime, http.MethodGet, "/api/v1/config/layers", nil, "admin")
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected config layer manifest, got %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Data struct {
			Version    string   `json:"version"`
			MergeRule  string   `json:"mergeRule"`
			Precedence []string `json:"precedence"`
			Layers     []struct {
				ID       string            `json:"id"`
				Scope    string            `json:"scope"`
				Consumes []string          `json:"consumes"`
				Fields   map[string]string `json:"fields"`
			} `json:"layers"`
			Controls []struct {
				ID             string `json:"id"`
				CanonicalField string `json:"canonicalField"`
				Rule           string `json:"rule"`
			} `json:"controls"`
		} `json:"data"`
	}
	managementData(t, recorder, &payload)
	if payload.Data.Version == "" || payload.Data.MergeRule == "" || len(payload.Data.Precedence) != 6 || len(payload.Data.Layers) != 6 {
		t.Fatalf("incomplete config layer manifest: %#v", payload.Data)
	}
	seen := map[string]bool{}
	for _, layer := range payload.Data.Layers {
		if layer.ID == "" || layer.Scope == "" || len(layer.Consumes) == 0 || len(layer.Fields) == 0 {
			t.Fatalf("layer lacks ownership or consumption data: %#v", layer)
		}
		seen[layer.ID] = true
	}
	for _, id := range []string{"public_config", "public_policy", "role_config", "role_policy", "instance_config", "instance_policy"} {
		if !seen[id] {
			t.Fatalf("missing config layer %q", id)
		}
	}
	if len(payload.Data.Controls) < 5 {
		t.Fatalf("config control manifest is incomplete: %#v", payload.Data.Controls)
	}
	controlIDs := map[string]bool{}
	for _, control := range payload.Data.Controls {
		if control.ID == "" || control.CanonicalField == "" || control.Rule == "" {
			t.Fatalf("config control lacks canonical field or rule: %#v", control)
		}
		controlIDs[control.ID] = true
	}
	for _, id := range []string{"group_participation", "transport_takeover", "search_activation", "media_generation", "group_moderation"} {
		if !controlIDs[id] {
			t.Fatalf("missing config control %q", id)
		}
	}
	if managementRequest(t, runtime, http.MethodPut, "/api/v1/config/layers", map[string]any{}, "admin").Code != http.StatusMethodNotAllowed {
		t.Fatal("config layer manifest must remain read-only")
	}
}

func TestAgentRuntimeRoutesNativeManagement(t *testing.T) {
	runtime := newManagementRuntime(t)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil)
	recorder := httptest.NewRecorder()
	if !runtime.Handle(recorder, request) {
		t.Fatal("overview fell through to the legacy upstream")
	}
	if recorder.Code != http.StatusOK {
		t.Fatalf("native overview = %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestManagementAuthorizationAndStrictFields(t *testing.T) {
	runtime := newManagementRuntime(t)
	unauthorized := managementRequest(t, runtime, http.MethodPost, "/api/v1/tools", map[string]any{"name": "search"}, "")
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized mutation = %d: %s", unauthorized.Code, unauthorized.Body.String())
	}
	unknown := managementRequest(t, runtime, http.MethodPost, "/api/v1/tools", map[string]any{
		"name": "search", "apiKey": "must-not-be-stored",
	}, "admin")
	if unknown.Code != http.StatusBadRequest || !strings.Contains(unknown.Body.String(), "unsupported tool fields: apiKey") {
		t.Fatalf("unknown field response = %d: %s", unknown.Code, unknown.Body.String())
	}
	wrongAuthority := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/channel_runtime", map[string]any{"mode": "shadow"}, "runtime")
	if wrongAuthority.Code != http.StatusUnauthorized {
		t.Fatalf("runtime integration mutation = %d", wrongAuthority.Code)
	}
}

func TestManagementIntegrationAndPlatformCRUD(t *testing.T) {
	runtime := newManagementRuntime(t)
	opsPolicy := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/ops_policy", map[string]any{
		"enabled": true, "statusUrl": "https://ohlaoo.com/ops-bot/group-status",
		"statusTitle": "Synai996 分组检测", "credentialRef": "ERDAI_OPS_TOKEN",
		"requestTimeoutSeconds": 10, "commandAliases": []string{"/渠道", "/分组"},
		"timelinePoints": 10, "groupMultipliers": map[string]any{"Codex_GPT": 0.15},
		"showMultiplierNote": true, "radarEnabled": true,
		"radarUrl":            "https://codex-radar.roixw.com/api/model-ratings?history=14",
		"radarCommandAliases": []string{"/雷达"}, "radarMinimumSamples": 5,
		"radarFamilyOrder":         []string{"GPT-5.6 Sol"},
		"radarRecommendationOrder": []string{"日常开发"},
		"radarRecommendations":     map[string]any{"日常开发": "GPT-5.6 Sol"},
	}, "admin")
	if opsPolicy.Code != http.StatusOK || !strings.Contains(opsPolicy.Body.String(), `"radarMinimumSamples":5`) ||
		!strings.Contains(opsPolicy.Body.String(), `"Codex_GPT":0.15`) {
		t.Fatalf("OPS policy update = %d: %s", opsPolicy.Code, opsPolicy.Body.String())
	}
	invalidAlias := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/ops_policy", map[string]any{
		"commandAliases": []string{"渠道"},
	}, "admin")
	if invalidAlias.Code != http.StatusBadRequest {
		t.Fatalf("OPS policy accepted non-slash alias: %s", invalidAlias.Body.String())
	}
	updated := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/channel_runtime", map[string]any{
		"mode": "shadow", "captureUnaddressedGroups": true, "deliveryPollSeconds": 0.5,
	}, "admin")
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), `"mode":"shadow"`) ||
		!strings.Contains(updated.Body.String(), `"deliveryPollSeconds":0.5`) {
		t.Fatalf("integration update = %d: %s", updated.Code, updated.Body.String())
	}
	publicCore := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/channel_runtime", map[string]any{
		"agentCoreUrl": "https://public.example/core",
	}, "admin")
	if publicCore.Code != http.StatusBadRequest {
		t.Fatalf("public Core URL accepted: %s", publicCore.Body.String())
	}
	catalog := managementRequest(t, runtime, http.MethodGet, "/api/v1/platforms/catalog", nil, "")
	var catalogBody struct {
		Data []mgmtPlatformCatalogItem `json:"data"`
	}
	managementData(t, catalog, &catalogBody)
	webchatFound, qqWebhookFound, feishuFound, telegramFound, discordFound := false, false, false, false, false
	for _, item := range catalogBody.Data {
		webchatFound = webchatFound || (item.Type == "webchat" && !item.HasDefaultTemplate)
		qqWebhookFound = qqWebhookFound || item.Type == "qq_official_webhook"
		feishuFound = feishuFound || item.Type == "feishu"
		telegramFound = telegramFound || item.Type == "telegram"
		discordFound = discordFound || item.Type == "discord"
	}
	if catalog.Code != http.StatusOK || len(catalogBody.Data) != 7 || !webchatFound || !qqWebhookFound || !feishuFound || !telegramFound || !discordFound {
		t.Fatalf("platform catalog = %+v", catalogBody.Data)
	}
	webchat := managementRequest(t, runtime, http.MethodPost, "/api/v1/platforms", map[string]any{
		"id": "webchat-user-test", "type": "webchat", "displayName": "WebChat Test",
		"enabled": false, "settings": map[string]any{"webchat_port": 6201},
		"credentialRefs": map[string]any{"webchat_token": "ERDAI_WEBCHAT_TEST_TOKEN"},
	}, "admin")
	if webchat.Code != http.StatusCreated || !strings.Contains(webchat.Body.String(), `"webchat_port":6201`) {
		t.Fatalf("webchat platform create = %d: %s", webchat.Code, webchat.Body.String())
	}
	webchatDetails := managementRequest(t, runtime, http.MethodGet, "/api/v1/platforms/webchat-user-test", nil, "")
	if webchatDetails.Code != http.StatusOK || !strings.Contains(webchatDetails.Body.String(), `"webchat_token":"ERDAI_WEBCHAT_TEST_TOKEN"`) {
		t.Fatalf("webchat platform get = %d: %s", webchatDetails.Code, webchatDetails.Body.String())
	}
	created := managementRequest(t, runtime, http.MethodPost, "/api/v1/platforms", map[string]any{
		"id": "qq-webhook-primary", "type": "qq_official_webhook", "displayName": "Primary QQ Webhook",
		"enabled": true, "credentialConfigured": true,
		"settings":       map[string]any{"appid": "102030", "port": 6198},
		"credentialRefs": map[string]any{"secret": "ERDAI_QQ_WEBHOOK_SECRET", "webhook_uuid": "ERDAI_QQ_WEBHOOK_UUID"},
	}, "admin")
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"appid":"102030"`) {
		t.Fatalf("platform create = %d: %s", created.Code, created.Body.String())
	}
	updatedPlatform := managementRequest(t, runtime, http.MethodPut, "/api/v1/platforms/qq-webhook-primary", map[string]any{
		"settings": map[string]any{"appid": "102031"},
	}, "admin")
	if updatedPlatform.Code != http.StatusOK || !strings.Contains(updatedPlatform.Body.String(), `"appid":"102031"`) {
		t.Fatalf("platform update = %d: %s", updatedPlatform.Code, updatedPlatform.Body.String())
	}
	registry := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/channel_platforms", map[string]any{
		"instances": []map[string]any{
			{"id": "qq-webhook-primary", "type": "qq_official_webhook", "displayName": "QQ Webhook Updated", "enabled": true},
			{"id": "onebot-primary", "type": "aiocqhttp", "displayName": "OneBot Primary", "enabled": false},
		},
	}, "admin")
	if registry.Code != http.StatusOK || !strings.Contains(registry.Body.String(), `"runtimeVersion":"`+erdaiRuntimeVersion+`"`) || !strings.Contains(registry.Body.String(), `"id":"onebot-primary"`) {
		t.Fatalf("platform registry update = %d: %s", registry.Code, registry.Body.String())
	}
	catalogMutation := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/channel_platforms", map[string]any{
		"runtimeVersion": "changed", "instances": []any{},
	}, "admin")
	if catalogMutation.Code != http.StatusBadRequest {
		t.Fatalf("platform registry catalog mutation = %d: %s", catalogMutation.Code, catalogMutation.Body.String())
	}
	literalSecret := managementRequest(t, runtime, http.MethodPost, "/api/v1/platforms", map[string]any{
		"id": "qq-webhook-unsafe", "type": "qq_official_webhook",
		"credentialRefs": map[string]any{"secret": "123456:literal-token"},
	}, "admin")
	if literalSecret.Code != http.StatusBadRequest {
		t.Fatalf("literal platform secret accepted: %s", literalSecret.Body.String())
	}
	legacyDelete := managementRequest(t, runtime, http.MethodDelete, "/api/v1/platforms/qq_official", nil, "admin")
	if legacyDelete.Code != http.StatusBadRequest {
		t.Fatalf("legacy QQ deletion = %d", legacyDelete.Code)
	}
	deleted := managementRequest(t, runtime, http.MethodDelete, "/api/v1/platforms/qq-webhook-primary", nil, "admin")
	if deleted.Code != http.StatusOK {
		t.Fatalf("platform delete = %d: %s", deleted.Code, deleted.Body.String())
	}
	deleted = managementRequest(t, runtime, http.MethodDelete, "/api/v1/platforms/webchat-user-test", nil, "admin")
	if deleted.Code != http.StatusOK {
		t.Fatalf("webchat platform delete = %d: %s", deleted.Code, deleted.Body.String())
	}
}

func TestManagementModelsHealthAndRouting(t *testing.T) {
	runtime := newManagementRuntime(t)
	for _, endpoint := range []map[string]any{
		{"id": "preferred", "provider": "test", "model": "preferred", "capabilities": []string{"chat"}, "qualityScore": 1.0, "maxContextTokens": 100000},
		{"id": "locked", "provider": "test", "model": "locked", "capabilities": []string{"chat"}, "qualityScore": 0.2, "maxContextTokens": 100000},
		{"id": "video", "provider": "test", "model": "video", "capabilities": []string{"video_generation"}, "executionKind": "media", "adapterRef": "grok_generate_video", "inputCostPerMillion": 0.0, "outputCostPerMillion": 0.0},
	} {
		id := endpoint["id"].(string)
		delete(endpoint, "id")
		response := managementRequest(t, runtime, http.MethodPut, "/api/v1/model-endpoints/"+id, endpoint, "admin")
		if response.Code != http.StatusOK {
			t.Fatalf("model %s create = %d: %s", id, response.Code, response.Body.String())
		}
	}
	var zeroPriceSource, zeroPriceCheckedAt string
	if err := runtime.configStore.db.QueryRow(`SELECT pricing_source, pricing_checked_at FROM model_endpoints WHERE id = 'video'`).Scan(&zeroPriceSource, &zeroPriceCheckedAt); err != nil {
		t.Fatal(err)
	}
	if zeroPriceSource != "" || zeroPriceCheckedAt != "" {
		t.Fatalf("zero price marked as configured: source=%q checkedAt=%q", zeroPriceSource, zeroPriceCheckedAt)
	}
	health := managementRequest(t, runtime, http.MethodPut, "/api/v1/model-health/preferred", map[string]any{
		"status": "healthy", "latencyMs": 100, "errorRate": 0.01,
		"statusMessage": "must be cleared for healthy endpoints",
		"checkedAt":     time.Now().UTC().Format(time.RFC3339Nano),
	}, "runtime")
	if health.Code != http.StatusOK || strings.Contains(health.Body.String(), "must be cleared") {
		t.Fatalf("runtime health update = %d: %s", health.Code, health.Body.String())
	}
	unavailable := managementRequest(t, runtime, http.MethodPut, "/api/v1/model-health/video", map[string]any{
		"status": "unhealthy", "statusMessage": "无可用账号", "latencyMs": nil,
		"errorRate": 1.0, "checkedAt": time.Now().UTC().Format(time.RFC3339Nano),
	}, "runtime")
	if unavailable.Code != http.StatusOK || !strings.Contains(unavailable.Body.String(), `"statusMessage":"无可用账号"`) {
		t.Fatalf("unavailable health update = %d: %s", unavailable.Code, unavailable.Body.String())
	}
	unknownCapability := managementRequest(t, runtime, http.MethodPut, "/api/v1/model-endpoints/bad", map[string]any{
		"provider": "test", "model": "bad", "capabilities": []string{"telepathy"},
	}, "admin")
	if unknownCapability.Code != http.StatusBadRequest {
		t.Fatalf("unknown model capability accepted: %s", unknownCapability.Body.String())
	}
	control := managementRequest(t, runtime, http.MethodPut, "/api/v1/routing/control", map[string]any{
		"mode": "manual", "locks": map[string]string{"chat": "locked"},
	}, "admin")
	if control.Code != http.StatusOK {
		t.Fatalf("routing control = %d: %s", control.Code, control.Body.String())
	}
	simulated := managementRequest(t, runtime, http.MethodPost, "/api/v1/routing/simulate", map[string]any{"lane": "chat"}, "admin")
	if simulated.Code != http.StatusOK || !strings.Contains(simulated.Body.String(), `"id":"locked"`) || !strings.Contains(simulated.Body.String(), `"operatorMode":"manual"`) {
		t.Fatalf("manual route = %d: %s", simulated.Code, simulated.Body.String())
	}
	missingLock := managementRequest(t, runtime, http.MethodPut, "/api/v1/routing/control", map[string]any{
		"mode": "manual", "locks": map[string]string{"chat": "missing"},
	}, "admin")
	if missingLock.Code != http.StatusBadRequest {
		t.Fatalf("missing routing lock accepted: %s", missingLock.Body.String())
	}
}

func TestManagementToolValidationOverviewAndRedactedAudit(t *testing.T) {
	runtime := newManagementRuntime(t)
	sensitiveDescription := "lookup-with-private-context"
	created := managementRequest(t, runtime, http.MethodPost, "/api/v1/tools", map[string]any{
		"id": "ops-status", "name": "ops_status", "description": sensitiveDescription,
		"capabilities": []string{"tool_calling", "web_search"}, "riskLevel": 1,
		"adapterRef": "core:ops_status", "allowedAuthorities": []string{"member", "admin"},
		"approvalMode": "confirm", "timeoutSeconds": 12,
		"inputSchema": map[string]any{"type": "object"},
	}, "admin")
	if created.Code != http.StatusCreated {
		t.Fatalf("tool create = %d: %s", created.Code, created.Body.String())
	}
	highRisk := managementRequest(t, runtime, http.MethodPost, "/api/v1/tools", map[string]any{
		"name": "unsafe_tool", "riskLevel": 3,
		"allowedAuthorities": []string{"member", "admin"}, "approvalMode": "confirm",
	}, "admin")
	if highRisk.Code != http.StatusBadRequest || !strings.Contains(highRisk.Body.String(), "cannot be granted to members") {
		t.Fatalf("high-risk member tool = %d: %s", highRisk.Code, highRisk.Body.String())
	}
	var detailsJSON string
	if err := runtime.configStore.db.QueryRow(`
		SELECT details_json FROM audit_events
		WHERE target_type = 'tool' AND target_id = 'ops-status' ORDER BY id LIMIT 1
	`).Scan(&detailsJSON); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(detailsJSON, sensitiveDescription) || !strings.Contains(detailsJSON, "description") {
		t.Fatalf("audit details leaked value or omitted field: %s", detailsJSON)
	}
	overview := managementRequest(t, runtime, http.MethodGet, "/api/v1/overview", nil, "")
	if overview.Code != http.StatusOK || !strings.Contains(overview.Body.String(), `"tools":1`) || !strings.Contains(overview.Body.String(), `"schemaVersion":13`) {
		t.Fatalf("overview = %d: %s", overview.Code, overview.Body.String())
	}
	audit := managementRequest(t, runtime, http.MethodGet, "/api/v1/audit?limit=10", nil, "")
	if audit.Code != http.StatusOK || strings.Contains(audit.Body.String(), sensitiveDescription) {
		t.Fatalf("audit API = %d: %s", audit.Code, audit.Body.String())
	}
}

func TestManagementOverviewNorthStarMetrics(t *testing.T) {
	runtime := newIdleRuntime(t)
	defer runtime.Close()

	emptyResp := managementRequest(t, runtime, http.MethodGet, "/api/v1/overview", nil, "")
	if emptyResp.Code != http.StatusOK {
		t.Fatalf("empty overview status = %d: %s", emptyResp.Code, emptyResp.Body.String())
	}
	var emptyBody struct {
		Data struct {
			NorthStar overviewNorthStarMetrics `json:"northStar"`
		} `json:"data"`
	}
	managementData(t, emptyResp, &emptyBody)
	if emptyBody.Data.NorthStar.LatencyP50Ms != nil || emptyBody.Data.NorthStar.GroupReplyRate != nil ||
		emptyBody.Data.NorthStar.MediaFirstPassRate != nil || emptyBody.Data.NorthStar.ModelFallbackRate != nil {
		t.Fatalf("expected nil northStar metrics for empty db, got %+v", emptyBody.Data.NorthStar)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for index, row := range []struct {
		id, convKind, state, reason string
		calls, dur                  int
	}{
		{"run-ns-1", "group", "delivered", "direct", 1, 200},
		{"run-ns-2", "group", "delivered", "fallback:secondary", 2, 500},
		{"run-ns-3", "group", "ignored", "quiet", 1, 900},
		{"run-ns-4", "private", "delivered", "direct", 1, 1200},
	} {
		if _, err := runtime.db.Exec(`INSERT INTO agent_runs
			(id, event_id, reply_handle, conversation_ref, conversation_kind, sender_ref, state, route_reason, provider_calls, total_duration_ms, created_at, updated_at)
			VALUES (?, ?, 'rh', 'conv', ?, 'sender', ?, ?, ?, ?, ?, ?)`,
			row.id, fmt.Sprintf("evt-ns-%d", index), row.convKind, row.state, row.reason, row.calls, row.dur, now, now); err != nil {
			t.Fatalf("insert run %s: %v", row.id, err)
		}
	}
	if _, err := runtime.db.Exec(`
		INSERT INTO agent_task_steps (id, run_id, step_index, kind, name, status, attempts, created_at, updated_at)
		VALUES
			('step-ns-1', 'run-ns-1', 0, 'tool', 'media_quality:image', 'succeeded', 1, ?, ?),
			('step-ns-2', 'run-ns-2', 0, 'tool', 'media_quality:video', 'succeeded', 2, ?, ?)
	`, now, now, now, now); err != nil {
		t.Fatalf("insert media steps: %v", err)
	}

	filledResp := managementRequest(t, runtime, http.MethodGet, "/api/v1/overview", nil, "")
	if filledResp.Code != http.StatusOK {
		t.Fatalf("filled overview status = %d: %s", filledResp.Code, filledResp.Body.String())
	}
	var filledBody struct {
		Data struct {
			NorthStar overviewNorthStarMetrics `json:"northStar"`
		} `json:"data"`
	}
	managementData(t, filledResp, &filledBody)
	ns := filledBody.Data.NorthStar
	if ns.Samples.Latency != 4 || ns.LatencyP50Ms == nil || *ns.LatencyP50Ms != 500 || ns.LatencyP95Ms == nil || *ns.LatencyP95Ms != 900 {
		t.Fatalf("unexpected latency metrics: %+v", ns)
	}
	if ns.Samples.Group != 3 || ns.GroupReplyRate == nil || *ns.GroupReplyRate < 0.66 || *ns.GroupReplyRate > 0.67 {
		t.Fatalf("unexpected group reply rate: %+v", ns)
	}
	if ns.Samples.Media != 2 || ns.MediaFirstPassRate == nil || *ns.MediaFirstPassRate != 0.5 {
		t.Fatalf("unexpected media first pass rate: %+v", ns)
	}
	if ns.Samples.Model != 4 || ns.ModelFallbackRate == nil || *ns.ModelFallbackRate != 0.25 {
		t.Fatalf("unexpected model fallback rate: %+v", ns)
	}
}

func TestPutModelHealthUpdatesModelHealthTable(t *testing.T) {
	runtime := newManagementRuntime(t)
	created := managementRequest(t, runtime, http.MethodPut, "/api/v1/model-endpoints/health-check-ep", map[string]any{
		"provider": "test", "model": "health-check-model", "capabilities": []string{"chat"},
		"qualityScore": 0.9, "maxContextTokens": 64000, "inputCostPerMillion": 1.5, "outputCostPerMillion": 3.0,
	}, "admin")
	if created.Code != http.StatusOK {
		t.Fatalf("create model endpoint = %d: %s", created.Code, created.Body.String())
	}

	missing := managementRequest(t, runtime, http.MethodPut, "/api/v1/model-health/does-not-exist", map[string]any{
		"status": "healthy", "latencyMs": 10, "errorRate": 0.0,
		"checkedAt": time.Now().UTC().Format(time.RFC3339Nano),
	}, "runtime")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing endpoint health put = %d: %s", missing.Code, missing.Body.String())
	}

	t1 := time.Now().UTC().Add(-20 * time.Minute).Format(time.RFC3339Nano)
	firstFail := managementRequest(t, runtime, http.MethodPut, "/api/v1/model-health/health-check-ep", map[string]any{
		"status": "unhealthy", "statusMessage": "upstream 503", "latencyMs": nil,
		"errorRate": 1.0, "checkedAt": t1,
	}, "runtime")
	if firstFail.Code != http.StatusOK {
		t.Fatalf("first unhealthy put = %d: %s", firstFail.Code, firstFail.Body.String())
	}
	var putBody struct {
		Data mgmtModelHealth `json:"data"`
	}
	managementData(t, firstFail, &putBody)
	if putBody.Data.Status != "unhealthy" || putBody.Data.ConsecutiveFailures != 1 || putBody.Data.Healthy == nil || *putBody.Data.Healthy {
		t.Fatalf("unexpected first unhealthy put body: %+v", putBody.Data)
	}

	secondFail := managementRequest(t, runtime, http.MethodPut, "/api/v1/model-health/health-check-ep", map[string]any{
		"status": "unhealthy", "statusMessage": "upstream 502", "latencyMs": nil,
		"errorRate": 1.0, "checkedAt": t1,
	}, "runtime")
	if secondFail.Code != http.StatusOK {
		t.Fatalf("second unhealthy put = %d: %s", secondFail.Code, secondFail.Body.String())
	}
	managementData(t, secondFail, &putBody)
	if putBody.Data.ConsecutiveFailures != 2 {
		t.Fatalf("expected consecutiveFailures=2, got %+v", putBody.Data)
	}

	listResp := managementRequest(t, runtime, http.MethodGet, "/api/v1/model-health", nil, "")
	if listResp.Code != http.StatusOK {
		t.Fatalf("get model-health = %d: %s", listResp.Code, listResp.Body.String())
	}
	var listBody struct {
		Data []mgmtModelHealth `json:"data"`
	}
	managementData(t, listResp, &listBody)
	if len(listBody.Data) != 1 || listBody.Data[0].EndpointID != "health-check-ep" ||
		listBody.Data[0].Status != "unhealthy" || listBody.Data[0].ConsecutiveFailures != 2 ||
		listBody.Data[0].StatusMessage != "upstream 502" {
		t.Fatalf("GET /api/v1/model-health did not reflect PUT state: %+v", listBody.Data)
	}

	endpointsResp := managementRequest(t, runtime, http.MethodGet, "/api/v1/model-endpoints", nil, "")
	if endpointsResp.Code != http.StatusOK {
		t.Fatalf("get model-endpoints = %d: %s", endpointsResp.Code, endpointsResp.Body.String())
	}
	var endpointsBody struct {
		Data []mgmtModelEndpoint `json:"data"`
	}
	managementData(t, endpointsResp, &endpointsBody)
	if len(endpointsBody.Data) != 1 || endpointsBody.Data[0].Health == nil ||
		endpointsBody.Data[0].Health.Status != "unhealthy" || endpointsBody.Data[0].Health.ConsecutiveFailures != 2 ||
		!endpointsBody.Data[0].Usage.PricingConfigured || endpointsBody.Data[0].Usage.Source != "runtime_observed" {
		t.Fatalf("GET /api/v1/model-endpoints did not reflect health/usage: %+v", endpointsBody.Data)
	}

	// Recover with healthy check at 20m ago to also verify maxHealthAgeMs override in routing simulation.
	recovered := managementRequest(t, runtime, http.MethodPut, "/api/v1/model-health/health-check-ep", map[string]any{
		"status": "healthy", "statusMessage": "should clear", "latencyMs": 42,
		"errorRate": 0.0, "checkedAt": t1,
	}, "runtime")
	if recovered.Code != http.StatusOK {
		t.Fatalf("healthy recovery put = %d: %s", recovered.Code, recovered.Body.String())
	}
	var recoveredBody struct {
		Data mgmtModelHealth `json:"data"`
	}
	managementData(t, recovered, &recoveredBody)
	if recoveredBody.Data.Status != "healthy" || recoveredBody.Data.ConsecutiveFailures != 0 || recoveredBody.Data.StatusMessage != "" ||
		recoveredBody.Data.LatencyMS == nil || *recoveredBody.Data.LatencyMS != 42 {
		t.Fatalf("unexpected healthy recovery response: %+v", recoveredBody.Data)
	}

	listResp = managementRequest(t, runtime, http.MethodGet, "/api/v1/model-health", nil, "")
	var listBodyAfter struct {
		Data []mgmtModelHealth `json:"data"`
	}
	managementData(t, listResp, &listBodyAfter)
	if len(listBodyAfter.Data) != 1 || listBodyAfter.Data[0].Status != "healthy" || listBodyAfter.Data[0].ConsecutiveFailures != 0 || listBodyAfter.Data[0].StatusMessage != "" {
		t.Fatalf("GET /api/v1/model-health did not reset after healthy PUT: %+v", listBodyAfter.Data)
	}

	historyResp := managementRequest(t, runtime, http.MethodGet, "/api/v1/model-health/health-check-ep/history", nil, "")
	if historyResp.Code != http.StatusOK {
		t.Fatalf("get model-health history = %d: %s", historyResp.Code, historyResp.Body.String())
	}
	var historyBody struct {
		Data []map[string]any `json:"data"`
	}
	managementData(t, historyResp, &historyBody)
	if len(historyBody.Data) != 3 {
		t.Fatalf("expected 3 health samples, got %d", len(historyBody.Data))
	}

	// Default 15m stale filter rejects 20m-old health, while explicit 30m maxHealthAgeMs accepts it.
	staleSim := managementRequest(t, runtime, http.MethodPost, "/api/v1/routing/simulate", map[string]any{"lane": "chat"}, "admin")
	if staleSim.Code != http.StatusOK || !strings.Contains(staleSim.Body.String(), `"selected":null`) {
		t.Fatalf("default stale check should reject 20m health: %d %s", staleSim.Code, staleSim.Body.String())
	}
	overrideSim := managementRequest(t, runtime, http.MethodPost, "/api/v1/routing/simulate", map[string]any{
		"lane": "chat", "maxHealthAgeMs": 30 * 60 * 1000,
	}, "admin")
	if overrideSim.Code != http.StatusOK || !strings.Contains(overrideSim.Body.String(), `"id":"health-check-ep"`) || strings.Contains(overrideSim.Body.String(), `"selected":null`) {
		t.Fatalf("explicit maxHealthAgeMs should override default 15m limit: %d %s", overrideSim.Code, overrideSim.Body.String())
	}
}

func TestContentBoundaryPolicyPutStringSlicesAndNegativeTimezone(t *testing.T) {
	runtime := newCompleteManagementRuntime(t)

	// 1. PUT content_boundary_policy updating all 4 *Replies arrays succeeds.
	updatedBoundary := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/content_boundary_policy", map[string]any{
		"sexualReplies":      []string{"不聊这个哦"},
		"violenceReplies":    []string{"别说这么危险的事"},
		"abuseReplies":       []string{"好好说话呀"},
		"provocationReplies": []string{"冷静一点"},
	}, "admin")
	if updatedBoundary.Code != http.StatusOK || !strings.Contains(updatedBoundary.Body.String(), "不聊这个哦") ||
		!strings.Contains(updatedBoundary.Body.String(), "冷静一点") {
		t.Fatalf("PUT content_boundary_policy replies = %d: %s", updatedBoundary.Code, updatedBoundary.Body.String())
	}

	emptyReplies := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/content_boundary_policy", map[string]any{
		"sexualReplies": []string{},
	}, "admin")
	if emptyReplies.Code != http.StatusBadRequest {
		t.Fatalf("empty sexualReplies must be rejected, got %d: %s", emptyReplies.Code, emptyReplies.Body.String())
	}

	// 2. Negative timezoneOffsetMinutes (-720..-1) succeeds; out-of-range rejected.
	negTZ := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/memory_policy", map[string]any{
		"timezoneOffsetMinutes": -480,
	}, "admin")
	if negTZ.Code != http.StatusOK || !strings.Contains(negTZ.Body.String(), `"timezoneOffsetMinutes":-480`) {
		t.Fatalf("negative timezoneOffsetMinutes = %d: %s", negTZ.Code, negTZ.Body.String())
	}
	minTZ := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/memory_policy", map[string]any{
		"timezoneOffsetMinutes": -720,
	}, "admin")
	if minTZ.Code != http.StatusOK {
		t.Fatalf("min timezoneOffsetMinutes (-720) = %d: %s", minTZ.Code, minTZ.Body.String())
	}
	for _, invalidOffset := range []int{-721, 841} {
		badTZ := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/memory_policy", map[string]any{
			"timezoneOffsetMinutes": invalidOffset,
		}, "admin")
		if badTZ.Code != http.StatusBadRequest {
			t.Fatalf("out-of-range timezoneOffsetMinutes %d accepted: %d %s", invalidOffset, badTZ.Code, badTZ.Body.String())
		}
	}

	// 3. ttsCredentialRef, ttsApiBase, summaryUrl, registerBaseUrl security validation.
	for _, badRef := range []string{"sk-plaintext-secret", "ERDAI_ADMIN_TOKEN", "PATH", strings.Repeat("A", 97)} {
		resp := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/grok_policy", map[string]any{
			"ttsCredentialRef": badRef,
		}, "admin")
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("unsafe ttsCredentialRef %q accepted: %d %s", badRef, resp.Code, resp.Body.String())
		}
	}
	if resp := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/grok_policy", map[string]any{
		"ttsCredentialRef": "ERDAI_FISH_API_KEY",
		"ttsApiBase":       "https://api.example.com/v1beta",
	}, "admin"); resp.Code != http.StatusOK {
		t.Fatalf("valid tts settings rejected: %d %s", resp.Code, resp.Body.String())
	}
	if resp := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/grok_policy", map[string]any{
		"ttsCredentialRef": "",
		"ttsApiBase":       "",
	}, "admin"); resp.Code != http.StatusOK {
		t.Fatalf("clearing optional tts settings rejected: %d %s", resp.Code, resp.Body.String())
	}
	for _, badURL := range []string{
		"http://169.254.169.254/v1beta",
		"https://169.254.169.254/v1beta",
		"https://metadata.google.internal/v1beta",
		"http://public.example/v1beta",
	} {
		resp := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/voice_policy", map[string]any{
			"ttsApiBase": badURL,
		}, "admin")
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("unsafe ttsApiBase %q accepted: %d %s", badURL, resp.Code, resp.Body.String())
		}
	}
	if resp := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/affiliate_policy", map[string]any{
		"summaryUrl": "http://public.example/summary",
	}, "admin"); resp.Code != http.StatusBadRequest {
		t.Fatalf("cleartext summaryUrl accepted: %d %s", resp.Code, resp.Body.String())
	}
	if resp := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/affiliate_policy", map[string]any{
		"registerBaseUrl": "javascript:alert(1)",
	}, "admin"); resp.Code != http.StatusBadRequest {
		t.Fatalf("non-HTTP registerBaseUrl accepted: %d %s", resp.Code, resp.Body.String())
	}
	if resp := managementRequest(t, runtime, http.MethodPut, "/api/v1/integrations/affiliate_policy", map[string]any{
		"summaryUrl": "", "registerBaseUrl": "",
	}, "admin"); resp.Code != http.StatusOK {
		t.Fatalf("clearing optional affiliate URLs rejected: %d %s", resp.Code, resp.Body.String())
	}

	// 4. PATCH mutations on handleNativeManagement require admin auth just like POST/PUT/DELETE.
	unauthPatch := managementRequest(t, runtime, http.MethodPatch, "/api/v1/preset-songs/test-song-id", map[string]any{"title": "hacked"}, "")
	if unauthPatch.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated PATCH must return 401, got %d: %s", unauthPatch.Code, unauthPatch.Body.String())
	}
}
