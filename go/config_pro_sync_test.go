package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthzIncludesPROCapabilitiesAndDeploymentMode(t *testing.T) {
	t.Setenv("ERDAI_EDITION", "pro")
	t.Setenv("ERDAI_DEPLOYMENT_MODE", "server_standalone")

	gw := NewGateway("")
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz = %d %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		OK              bool     `json:"ok"`
		Version         string   `json:"version"`
		SchemaVersion   int      `json:"schemaVersion"`
		Edition         string   `json:"edition"`
		DeploymentMode  string   `json:"deploymentMode"`
		ProSyncContract string   `json:"proSyncContract"`
		Capabilities    []string `json:"capabilities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.OK || payload.Version != nisooRuntimeVersion || payload.SchemaVersion != nativeCoreSchemaVersion {
		t.Fatalf("unexpected healthz core metadata: %+v", payload)
	}
	if payload.Edition != "pro" || payload.DeploymentMode != "server_standalone" || payload.ProSyncContract != proSyncContractVersion {
		t.Fatalf("unexpected healthz pro metadata: %+v", payload)
	}
	if len(payload.Capabilities) < 3 {
		t.Fatalf("expected capabilities list, got %+v", payload.Capabilities)
	}
}

func TestProSyncStatusExportValidateAndImportRoundTrip(t *testing.T) {
	t.Setenv("ERDAI_EDITION", "lite")
	t.Setenv("ERDAI_DESKTOP_MODE", "1")
	t.Setenv("ERDAI_MODEL_API_KEY", "sk-real-secret-must-never-appear-in-export")

	src := newCompleteManagementRuntime(t)

	// Seed custom style, relationship memory, learning topics, MCP metadata, shared worldbook, visual scene, appearance library, sample, trait & dynamic voice profile.
	if _, err := src.configStore.db.Exec(`UPDATE runtime_config SET learning_enabled = 1, learning_topics_json = '["AI动态","二次元热梗"]', learning_interval_hours = 12 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at) VALUES ('conn-docker-internal', 'local-rerank', 'cohere_rerank', 'http://erdai-patch-sidecar:8092/v1', '', '', 30, 1, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO mcp_servers (id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json, created_at, updated_at) VALUES ('mcp-sync-1', 'sync-test-mcp', 'http', 'https://mcp.example.com', '', '[]', 'sync_', 1, '{"secretRef":"ERDAI_MCP_TEST_SECRET","allowedTools":["tool_a"],"allowedAuthorities":["admin"],"approvalMode":"auto","timeoutSeconds":33}', '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO worldbooks (id, namespace, name, description, enabled, priority, created_at, updated_at) VALUES ('wb-sync-shared', 'default', '同步共享书', 'desc', 1, 20, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO worldbook_book_entries (id, book_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective, selective_logic, priority, position, insertion_order, scan_depth, token_budget, created_at, updated_at) VALUES ('wbe-sync-1', 'wb-sync-shared', '["咖啡"]', '[]', 'c', '大家一起去喝咖啡', 1, 0, 1, 'and_any', 10, 'after_char', 1, 4, NULL, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO persona_worldbook_links (persona_id, worldbook_id, updated_at) VALUES ('doubao', 'wb-sync-shared', '2026-12-06T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO visual_scenes (id, namespace, name, category, scene_prompt, lighting_hint, action_hint, camera_hint, mood_hint, tags_json, persona_ids_json, enabled, priority, created_at, updated_at) VALUES ('vs-sync-1', 'default', '屋顶夜聊', 'solo', 'rooftop night city lights', 'warm lantern', 'leaning on rail', '35mm', 'cozy', '["夜景"]', '["doubao"]', 1, 50, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO persona_samples (id, persona_id, scene_tags_json, relationship_stage, emotion, context, candidate_replies_json, forbidden_expressions_json, source, weight, enabled, created_at, updated_at) VALUES ('sm-sync-1', 'doubao', '["问候"]', 'partner', 'happy', '早安', '["早呀！"]', '[]', 'curated', 2.0, 1, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO persona_traits (id, persona_id, name, description, triggers_json, supports_json, conflicts_json, source, weight, enabled, created_at, updated_at) VALUES ('tr-sync-1', 'doubao', '护短', '关键时刻护着群主', '["护着"]', '[]', '[]', 'curated', 1.5, 1, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO appearance_libraries (id, namespace, name, description, visual_description, facial_anchor, daily_motif_anchor, video_motion_anchor, source_persona_id, enabled, created_at, updated_at, outfit_length) VALUES ('lib-sync-1', 'default', '同步外观库', 'desc', 'white hoodie', 'round cheeks', 'silver clip', 'smooth walk', 'doubao', 1, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z', 'short')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.upsertCustomReplyStyle(customReplyStyleRecord{
		ID:     "style-pro-sync-1",
		Name:   "精炼同步风格",
		Prompt: "自然口语接话",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
		ID:         "rmem-pro-sync-1",
		PersonaID:  "doubao",
		Category:   "preference",
		Title:      "同步咖啡偏好",
		Content:    "早上喜欢冰美式不加糖",
		Importance: 4,
		Pinned:     true,
	}); err != nil {
		t.Fatal(err)
	}

	statusRes := managementRequest(t, src, http.MethodGet, "/api/v1/pro-sync/status", nil, "admin")
	if statusRes.Code != http.StatusOK {
		t.Fatalf("status = %d %s", statusRes.Code, statusRes.Body.String())
	}
	if strings.Contains(statusRes.Body.String(), "sk-real-secret-must-never-appear-in-export") {
		t.Fatal("pro-sync status leaked secret value")
	}

	// Default export excludes node-local topology (providers, endpoints, routing, MCP) per BOUNDARIES §4.
	defaultExpRes := managementRequest(t, src, http.MethodGet, "/api/v1/pro-sync/export", nil, "admin")
	if defaultExpRes.Code != http.StatusOK {
		t.Fatalf("default export = %d %s", defaultExpRes.Code, defaultExpRes.Body.String())
	}
	var defaultEnv struct {
		Data proSyncBundle `json:"data"`
	}
	if err := json.Unmarshal(defaultExpRes.Body.Bytes(), &defaultEnv); err != nil {
		t.Fatal(err)
	}
	if len(defaultEnv.Data.Providers) != 0 || len(defaultEnv.Data.ModelEndpoints) != 0 || len(defaultEnv.Data.MCPServers) != 0 || defaultEnv.Data.Routing != nil {
		t.Fatalf("default pro-sync export must exclude node topology, got providers=%d endpoints=%d mcp=%d routing=%v",
			len(defaultEnv.Data.Providers), len(defaultEnv.Data.ModelEndpoints), len(defaultEnv.Data.MCPServers), defaultEnv.Data.Routing != nil)
	}

	// Explicit includeNodeTopology=1 exports valid external topology while still stripping Docker-internal URLs.
	expRes := managementRequest(t, src, http.MethodGet, "/api/v1/pro-sync/export?includeNodeTopology=1", nil, "admin")
	if expRes.Code != http.StatusOK {
		t.Fatalf("export = %d %s", expRes.Code, expRes.Body.String())
	}
	rawExport := expRes.Body.String()
	if strings.Contains(rawExport, "sk-real-secret-must-never-appear-in-export") {
		t.Fatal("pro-sync export leaked secret value")
	}
	if strings.Contains(rawExport, "erdai-patch-sidecar") {
		t.Fatal("pro-sync topology export must strip Docker-internal single-label URLs")
	}
	var env struct {
		Data proSyncBundle `json:"data"`
	}
	if err := json.Unmarshal(expRes.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.ContractVersion != proSyncContractVersion || env.Data.Source.Edition != "lite" || env.Data.Source.DeploymentMode != deploymentModeDesktopStandalone {
		t.Fatalf("unexpected exported metadata: %+v", env.Data.Source)
	}

	// Target PRO runtime validates & dry-runs, then imports cleanly.
	t.Setenv("ERDAI_EDITION", "pro")
	t.Setenv("ERDAI_DESKTOP_MODE", "0")
	dst := newCompleteManagementRuntime(t)

	valRes := managementRequest(t, dst, http.MethodPost, "/api/v1/pro-sync/validate", env.Data, "admin")
	if valRes.Code != http.StatusOK {
		t.Fatalf("validate = %d %s", valRes.Code, valRes.Body.String())
	}
	var valEnv struct {
		Data proSyncValidationResult `json:"data"`
	}
	if err := json.Unmarshal(valRes.Body.Bytes(), &valEnv); err != nil {
		t.Fatal(err)
	}
	if !valEnv.Data.Valid || len(valEnv.Data.SecretFindings) != 0 {
		t.Fatalf("expected valid bundle, got %+v", valEnv.Data)
	}

	before := managementRequest(t, dst, "PUT", "/api/v1/routing/control", map[string]any{"mode": "manual", "locks": map[string]string{}}, "admin")
	if before.Code != 200 {
		t.Fatal(before.Body.String())
	}
	impRes := managementRequest(t, dst, http.MethodPost, "/api/v1/pro-sync/import", map[string]any{"bundle": env.Data, "includeNodeTopology": true}, "admin")
	if impRes.Code != http.StatusOK || !strings.Contains(impRes.Body.String(), `"ok":true`) {
		t.Fatalf("import failed: %d %s", impRes.Code, impRes.Body.String())
	}
	var records int
	if err := dst.configStore.db.QueryRow("SELECT COUNT(*) FROM routing_undo").Scan(&records); err != nil || records != 0 {
		t.Fatalf("undo survives import: %d %v", records, err)
	}
	memories, err := dst.configStore.listRelationshipMemories("doubao", "", 20)
	if err != nil || len(memories) == 0 || memories[0].Title != "同步咖啡偏好" {
		t.Fatalf("expected imported memory, got %+v err=%v", memories, err)
	}
	dstCfg, cfgErr := dst.configStore.runtimeConfig()
	if cfgErr != nil || !dstCfg.LearningEnabled || dstCfg.LearningIntervalHours != 12 || len(dstCfg.LearningTopics) != 2 {
		t.Fatalf("expected imported runtime learning fields, got %+v err=%v", dstCfg, cfgErr)
	}
	var mcpCfgRaw string
	if err := dst.configStore.db.QueryRow(`SELECT config_json FROM mcp_servers WHERE id = 'mcp-sync-1'`).Scan(&mcpCfgRaw); err != nil || !strings.Contains(mcpCfgRaw, `"allowedTools":["tool_a"]`) || !strings.Contains(mcpCfgRaw, `"timeoutSeconds":33`) {
		t.Fatalf("expected imported mcp config fields, got %q err=%v", mcpCfgRaw, err)
	}
	var vsCount, smCount, trCount, wbCount, alCount int
	_ = dst.configStore.db.QueryRow(`SELECT COUNT(*) FROM visual_scenes WHERE id = 'vs-sync-1'`).Scan(&vsCount)
	_ = dst.configStore.db.QueryRow(`SELECT COUNT(*) FROM persona_samples WHERE id = 'sm-sync-1'`).Scan(&smCount)
	_ = dst.configStore.db.QueryRow(`SELECT COUNT(*) FROM persona_traits WHERE id = 'tr-sync-1'`).Scan(&trCount)
	_ = dst.configStore.db.QueryRow(`SELECT COUNT(*) FROM worldbook_book_entries WHERE id = 'wbe-sync-1'`).Scan(&wbCount)
	_ = dst.configStore.db.QueryRow(`SELECT COUNT(*) FROM appearance_libraries WHERE name = '同步外观库' AND facial_anchor = 'round cheeks'`).Scan(&alCount)
	if vsCount != 1 || smCount != 1 || trCount != 1 || wbCount != 1 || alCount != 1 {
		t.Fatalf("expected full pro-sync persona ecosystem import, got vs=%d sm=%d tr=%d wb=%d al=%d", vsCount, smCount, trCount, wbCount, alCount)
	}
}

func TestProSyncRejectsPlaintextSecretsOnValidateAndImport(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	dirty := proSyncBundle{
		ContractVersion: proSyncContractVersion,
		Source:          proSyncSourceMeta{Edition: "lite", DeploymentMode: deploymentModeDesktopStandalone, SchemaVersion: nativeCoreSchemaVersion},
		Providers: []proSyncProviderConnection{
			{
				ID:            "bad-prov",
				Provider:      "openai",
				Protocol:      "openai_chat_completion",
				APIBase:       "https://api.openai.com/v1",
				CredentialRef: "sk-proj-leaked-token-1234567890",
				Enabled:       true,
			},
		},
		MCPServers: []proSyncMCPServer{
			{
				ID:            "bad-mcp",
				Name:          "bad-mcp",
				Transport:     "http",
				Endpoint:      "https://mcp.example.com",
				EnvHeaderRefs: map[string]string{"Authorization": "raw-leaked-header-secret"},
			},
		},
	}

	valRes := managementRequest(t, rt, http.MethodPost, "/api/v1/pro-sync/validate", dirty, "admin")
	if valRes.Code != http.StatusOK {
		t.Fatalf("validate = %d %s", valRes.Code, valRes.Body.String())
	}
	if strings.Contains(valRes.Body.String(), "sk-proj-leaked-token-1234567890") {
		t.Fatal("validate response echoed secret value")
	}
	var valEnv struct {
		Data proSyncValidationResult `json:"data"`
	}
	if err := json.Unmarshal(valRes.Body.Bytes(), &valEnv); err != nil {
		t.Fatal(err)
	}
	if valEnv.Data.Valid || len(valEnv.Data.SecretFindings) == 0 {
		t.Fatalf("expected secret findings to fail validation: %+v", valEnv.Data)
	}

	impRes := managementRequest(t, rt, http.MethodPost, "/api/v1/pro-sync/import", dirty, "admin")
	if impRes.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on dirty import, got %d %s", impRes.Code, impRes.Body.String())
	}
}
