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

func TestRoutingPoolRuntimeOrderingAndSubtaskLabel(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := context.Background()

	t.Setenv("ERDAI_POOL_TEST_A", "sk-pool-test-a")
	t.Setenv("ERDAI_POOL_TEST_B", "sk-pool-test-b")

	// Seed two enabled providers with distinct endpoints
	for _, seed := range []struct {
		connID, prov, epID, model, envRef string
		prio                              int
	}{
		{"conn-alpha", "alpha-prov", "ep-alpha", "alpha-model", "ERDAI_POOL_TEST_A", 10},
		{"conn-beta", "beta-prov", "ep-beta", "beta-model", "ERDAI_POOL_TEST_B", 20},
	} {
		if _, err := rt.configStore.db.ExecContext(ctx, `
			INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
			VALUES (?, ?, 'openai_chat_completion', 'https://api.example.com/v1', ?, '', 60, 1, '2026-12-29T00:00:00Z', '2026-12-29T00:00:00Z')
		`, seed.connID, seed.prov, seed.envRef); err != nil {
			t.Fatalf("seed conn %s: %v", seed.connID, err)
		}
		if _, err := rt.configStore.db.ExecContext(ctx, `
			INSERT INTO model_endpoints (id, provider, model, capabilities_json, quality_score, priority, max_context_tokens, enabled, execution_kind, adapter_ref, created_at, updated_at)
			VALUES (?, ?, ?, '["chat"]', 0.9, ?, 128000, 1, 'llm', '', '2026-12-29T00:00:00Z', '2026-12-29T00:00:00Z')
		`, seed.epID, seed.prov, seed.model, seed.prio); err != nil {
			t.Fatalf("seed ep %s: %v", seed.epID, err)
		}
		if _, err := rt.configStore.db.ExecContext(ctx, `
			INSERT OR IGNORE INTO model_endpoint_connections (endpoint_id, connection_id) VALUES (?, ?)
		`, seed.epID, seed.connID); err != nil {
			t.Fatalf("bind ep %s: %v", seed.epID, err)
		}
	}

	// Put worker pool in explicit "order" strategy favoring beta first, then alpha
	putBody := `{"strategy":"order","memberIds":["api:conn-beta","api:conn-alpha"],"autoFailover":true,"enabled":true}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/token-pool/pools/worker", strings.NewReader(putBody))
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, "/api/v1/token-pool/pools/worker") || rec.Code != http.StatusOK {
		t.Fatalf("PUT worker pool failed: %d %s", rec.Code, rec.Body.String())
	}

	targets, err := rt.resolveRuntimeTargetsForPool(ctx, "worker", providerPolicyConfig{ProviderRetries: 1})
	if err != nil {
		t.Fatalf("resolveRuntimeTargetsForPool: %v", err)
	}
	if len(targets) < 2 {
		t.Fatalf("expected >=2 targets, got %d", len(targets))
	}
	if targets[0].Model != "beta-model" || targets[1].Model != "alpha-model" {
		t.Fatalf("expected worker pool order [beta-model, alpha-model], got [%s, %s]", targets[0].Model, targets[1].Model)
	}

	// Verify per-partner explicit model pinning overrides default routing order cleanly
	pinned := rt.resolveRuntimeTargetsForPreferredEngine(ctx, "model:alpha-prov|alpha-model", providerPolicyConfig{ProviderRetries: 1}, targets)
	if len(pinned) < 2 || pinned[0].Model != "alpha-model" {
		t.Fatalf("expected pinned partner model alpha-model first, got %+v", pinned)
	}

	// Verify delegate_subtask schema exposes open taskLabel without rigid enum lock-in
	tool := delegateSubtaskRuntimeTool()
	props, _ := tool.InputSchema["properties"].(map[string]any)
	taskLabelProp, ok := props["taskLabel"].(map[string]any)
	if !ok {
		t.Fatalf("expected open taskLabel property in delegate_subtask schema")
	}
	if _, hasEnum := taskLabelProp["enum"]; hasEnum {
		t.Fatalf("taskLabel must stay open-ended without rigid enum restriction")
	}
}

func TestCompanionPartnersLifecycleHomesteadAndModelBrandRetirement(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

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

	// 1. Model-brand test cards are stripped from archetype views
	archRec := doReq(http.MethodGet, "/api/v1/companion/persona-archetypes", nil)
	if archRec.Code != http.StatusOK {
		t.Fatalf("GET archetypes failed: %d %s", archRec.Code, archRec.Body.String())
	}
	var archEnv struct {
		Data struct {
			Items []personaArchetypeView `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(archRec.Body.Bytes(), &archEnv)
	for _, it := range archEnv.Data.Items {
		if isRetiredModelBrandPersonaID(it.ID) {
			t.Fatalf("retired model-brand card leaked into archetypes: %s", it.ID)
		}
	}

	// 2. Initial partners inventory has NO forced built-in aqi; clean slate until user imports/invites
	invRec := doReq(http.MethodGet, "/api/v1/companion/partners", nil)
	if invRec.Code != http.StatusOK {
		t.Fatalf("GET partners failed: %d %s", invRec.Code, invRec.Body.String())
	}
	var invEnv struct {
		Data partnersInventoryResponse `json:"data"`
	}
	if err := json.Unmarshal(invRec.Body.Bytes(), &invEnv); err != nil {
		t.Fatalf("decode partners: %v", err)
	}
	if invEnv.Data.Primary != nil || len(invEnv.Data.HomesteadResidents) != 0 {
		t.Fatalf("expected clean initial slate with aqi retired, got primary=%+v residents=%d", invEnv.Data.Primary, len(invEnv.Data.HomesteadResidents))
	}
	if !invEnv.Data.AutoInviteEnabled || len(invEnv.Data.AvailableEngines) == 0 {
		t.Fatalf("expected autoInviteEnabled=true and availableEngines populated")
	}

	// 2b. First invited/imported partner (哈吉米) automatically becomes primary & Homestead resident
	firstRec := doReq(http.MethodPost, "/api/v1/companion/partners/invite", map[string]any{
		"name":        "哈吉米",
		"description": "我的长期主控伙伴，平时统筹协作并借外部顶级 Harness 干重活",
		"scope":       "promoted",
	})
	if firstRec.Code != http.StatusCreated {
		t.Fatalf("POST invite first partner failed: %d %s", firstRec.Code, firstRec.Body.String())
	}
	var firstEnv struct {
		Data struct {
			Partner nativePersona `json:"partner"`
		} `json:"data"`
	}
	_ = json.Unmarshal(firstRec.Body.Bytes(), &firstEnv)
	primaryID := firstEnv.Data.Partner.ID
	if primaryID == "" || firstEnv.Data.Partner.LifecycleTier != "primary" {
		t.Fatalf("expected first partner to become primary, got %+v", firstEnv.Data.Partner)
	}

	// 2c. Assign a specific model/engine to primary partner via PUT /engine
	engRec := doReq(http.MethodPut, "/api/v1/companion/partners/"+primaryID+"/engine", map[string]any{
		"preferredEngine": "pool:worker",
	})
	if engRec.Code != http.StatusOK {
		t.Fatalf("PUT partner engine failed: %d %s", engRec.Code, engRec.Body.String())
	}

	// 3. Invite a second session-scoped partner -> visiting, NOT a Homestead resident yet
	invPost := doReq(http.MethodPost, "/api/v1/companion/partners/invite", map[string]any{
		"name":            "林审 · 论文搭子",
		"description":     "专注论文结构与论证逻辑复核",
		"scope":           "session",
		"sessionId":       "sess-paper-1",
		"preferredEngine": "harness:codex",
	})
	if invPost.Code != http.StatusCreated {
		t.Fatalf("POST invite failed: %d %s", invPost.Code, invPost.Body.String())
	}
	var createdEnv struct {
		Data struct {
			Partner           nativePersona `json:"partner"`
			HomesteadResident bool          `json:"homesteadResident"`
		} `json:"data"`
	}
	_ = json.Unmarshal(invPost.Body.Bytes(), &createdEnv)
	pid := createdEnv.Data.Partner.ID
	if pid == "" || createdEnv.Data.Partner.LifecycleTier != "session" || createdEnv.Data.HomesteadResident || createdEnv.Data.Partner.PreferredEngine != "harness:codex" {
		t.Fatalf("expected session visiting partner with preferredEngine=harness:codex, got %+v", createdEnv.Data)
	}

	// 4. Promote partner -> becomes promoted AND automatically enters Homestead!
	promoRec := doReq(http.MethodPost, "/api/v1/companion/partners/"+pid+"/promote", nil)
	if promoRec.Code != http.StatusOK {
		t.Fatalf("POST promote failed: %d %s", promoRec.Code, promoRec.Body.String())
	}
	invAfterPromo := doReq(http.MethodGet, "/api/v1/companion/partners", nil)
	_ = json.Unmarshal(invAfterPromo.Body.Bytes(), &invEnv)
	if len(invEnv.Data.HomesteadResidents) != 2 {
		t.Fatalf("expected 2 Homestead residents after promote, got %d", len(invEnv.Data.HomesteadResidents))
	}

	// 5. Toggle auto-invite policy off and verify persistence
	polRec := doReq(http.MethodPut, "/api/v1/companion/partners/policy", map[string]any{"autoInviteEnabled": false})
	if polRec.Code != http.StatusOK {
		t.Fatalf("PUT policy failed: %d %s", polRec.Code, polRec.Body.String())
	}
	invAfterPol := doReq(http.MethodGet, "/api/v1/companion/partners", nil)
	_ = json.Unmarshal(invAfterPol.Body.Bytes(), &invEnv)
	if invEnv.Data.AutoInviteEnabled {
		t.Fatalf("expected autoInviteEnabled=false after PUT")
	}

	// 6. Archive promoted partner -> leaves Homestead, appears in archived, can restore
	archPartnerRec := doReq(http.MethodPost, "/api/v1/companion/partners/"+pid+"/archive", nil)
	if archPartnerRec.Code != http.StatusOK {
		t.Fatalf("POST archive failed: %d %s", archPartnerRec.Code, archPartnerRec.Body.String())
	}
	invAfterArch := doReq(http.MethodGet, "/api/v1/companion/partners", nil)
	_ = json.Unmarshal(invAfterArch.Body.Bytes(), &invEnv)
	if len(invEnv.Data.HomesteadResidents) != 1 || len(invEnv.Data.Archived) != 1 {
		t.Fatalf("expected 1 resident + 1 archived, got residents=%d archived=%d", len(invEnv.Data.HomesteadResidents), len(invEnv.Data.Archived))
	}
	restRec := doReq(http.MethodPost, "/api/v1/companion/partners/"+pid+"/restore", nil)
	if restRec.Code != http.StatusOK {
		t.Fatalf("POST restore failed: %d %s", restRec.Code, restRec.Body.String())
	}

	// 7. Cannot archive active primary companion
	badArch := doReq(http.MethodPost, "/api/v1/companion/partners/"+primaryID+"/archive", nil)
	if badArch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when archiving active primary, got %d", badArch.Code)
	}

	// 8. Bring-in own Grok provider into Partners -> defaults to isolated + readonly + non-resident
	bringInRec := doReq(http.MethodPost, "/api/v1/companion/partners/bring-in", map[string]any{
		"name":            "Grok",
		"sourceKind":      "native_bot",
		"preferredEngine": "model:grok-main|grok-4.6",
	})
	if bringInRec.Code != http.StatusCreated {
		t.Fatalf("POST bring-in failed: %d %s", bringInRec.Code, bringInRec.Body.String())
	}
	var broughtEnv struct {
		Data struct {
			Partner nativePersona `json:"partner"`
		} `json:"data"`
	}
	_ = json.Unmarshal(bringInRec.Body.Bytes(), &broughtEnv)
	grokID := broughtEnv.Data.Partner.ID
	if broughtEnv.Data.Partner.MemoryScope != "isolated" || broughtEnv.Data.Partner.PermissionLevel != "readonly" || broughtEnv.Data.Partner.HomesteadResident {
		t.Fatalf("expected brought-in Grok to default to isolated+readonly+non-resident, got %+v", broughtEnv.Data.Partner)
	}

	// 9. Update governance atomically via PUT /governance
	govRec := doReq(http.MethodPut, "/api/v1/companion/partners/"+grokID+"/governance", map[string]any{
		"memoryScope":     "project",
		"permissionLevel": "approve",
	})
	if govRec.Code != http.StatusOK {
		t.Fatalf("PUT governance failed: %d %s", govRec.Code, govRec.Body.String())
	}
	var govEnv struct {
		Data struct {
			Partner nativePersona `json:"partner"`
		} `json:"data"`
	}
	_ = json.Unmarshal(govRec.Body.Bytes(), &govEnv)
	if govEnv.Data.Partner.MemoryScope != "project" || govEnv.Data.Partner.PermissionLevel != "approve" {
		t.Fatalf("governance update did not persist: %+v", govEnv.Data.Partner)
	}

	// 10. Hard runtime enforcement: readonly strips mutating tools and MCP servers
	rawPol := runtimeToolPolicy{
		Authority: "admin",
		Tools: []runtimeTool{
			{ID: "t-search", Name: "grok_web_search", AdapterRef: "core:grok_web_search", RiskLevel: 1},
			{ID: "t-write", Name: "manage_workspace_project", AdapterRef: "core:manage_workspace_project", RiskLevel: 2},
			{ID: "t-exec", Name: "run_shell", AdapterRef: "core:exec", RiskLevel: 3},
		},
		MCPServers: []runtimeMCPServer{{ID: "mcp-1", Name: "local-mcp"}},
	}
	roPol := applyPartnerGovernanceToolPolicy(rawPol, "readonly")
	if len(roPol.Tools) != 1 || roPol.Tools[0].Name != "grok_web_search" || len(roPol.MCPServers) != 0 {
		t.Fatalf("expected readonly governance to strip write tools and MCP servers, got %+v", roPol)
	}
	apPol := applyPartnerGovernanceToolPolicy(rawPol, "approve")
	for _, tool := range apPol.Tools {
		if tool.RiskLevel >= 2 && tool.ApprovalMode != "approval_required" {
			t.Fatalf("expected approve governance to require approval on high-risk tool %s", tool.Name)
		}
	}

	// 11. Idempotent bring-in returns 200 and reuses existing active partner for same preferredEngine
	bringAgainRec := doReq(http.MethodPost, "/api/v1/companion/partners/bring-in", map[string]any{
		"name":            "Grok",
		"sourceKind":      "native_bot",
		"preferredEngine": "model:grok-main|grok-4.6",
	})
	if bringAgainRec.Code != http.StatusOK {
		t.Fatalf("expected idempotent bring-in 200, got %d %s", bringAgainRec.Code, bringAgainRec.Body.String())
	}

	// 12. Dedicated connect-bot creates isolated external BOT connection + partner without touching primary pool
	connectRec := doReq(http.MethodPost, "/api/v1/companion/partners/connect-bot", map[string]any{
		"name":            "我的 Grok Bot",
		"preset":          "grok",
		"apiBase":         "https://api.x.ai/v1",
		"model":           "grok-4",
		"apiKey":          "xai-test-key-1234567890",
		"memoryScope":     "isolated",
		"permissionLevel": "readonly",
	})
	if connectRec.Code != http.StatusCreated {
		t.Fatalf("POST connect-bot failed: %d %s", connectRec.Code, connectRec.Body.String())
	}
	var connectedEnv struct {
		Data struct {
			Partner nativePersona `json:"partner"`
		} `json:"data"`
	}
	_ = json.Unmarshal(connectRec.Body.Bytes(), &connectedEnv)
	gotBot := connectedEnv.Data.Partner
	if gotBot.ID == "" || gotBot.SourceKind != "native_bot" || !strings.HasPrefix(gotBot.PreferredEngine, "model:bot-") || !strings.HasSuffix(gotBot.PreferredEngine, "|grok-4") {
		t.Fatalf("unexpected connected bot partner: %+v", gotBot)
	}
	// Verify dedicated bot target resolves directly via resolveRuntimeTargetsForPreferredEngine
	botTargets := rt.resolveRuntimeTargetsForPreferredEngine(context.Background(), gotBot.PreferredEngine, providerPolicyConfig{ProviderRetries: 1}, nil)
	if len(botTargets) == 0 || botTargets[0].APIBase != "https://api.x.ai/v1" || botTargets[0].Model != "grok-4" {
		t.Fatalf("expected dedicated bot target to resolve to https://api.x.ai/v1 grok-4, got %+v", botTargets)
	}
}

func TestParallelEngineThreadsHandoffAndEphemeralPromote(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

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

	// Seed primary 哈吉米 + brought-in Codex partner + project
	p1 := doReq(http.MethodPost, "/api/v1/companion/partners/invite", map[string]any{
		"name":  "哈吉米",
		"scope": "promoted",
	})
	if p1.Code != http.StatusCreated {
		t.Fatalf("invite primary: %d %s", p1.Code, p1.Body.String())
	}
	var p1Env struct {
		Data struct {
			Partner nativePersona `json:"partner"`
		} `json:"data"`
	}
	_ = json.Unmarshal(p1.Body.Bytes(), &p1Env)
	primaryID := p1Env.Data.Partner.ID

	pCodex := doReq(http.MethodPost, "/api/v1/companion/partners/bring-in", map[string]any{
		"name":            "Codex",
		"sourceKind":      "subscription",
		"preferredEngine": "harness:codex",
	})
	if pCodex.Code != http.StatusCreated {
		t.Fatalf("bring-in codex: %d %s", pCodex.Code, pCodex.Body.String())
	}
	var codexEnv struct {
		Data struct {
			Partner nativePersona `json:"partner"`
		} `json:"data"`
	}
	_ = json.Unmarshal(pCodex.Body.Bytes(), &codexEnv)
	codexPartnerID := codexEnv.Data.Partner.ID

	if _, err := rt.configStore.db.Exec(`
		INSERT OR REPLACE INTO workspace_projects(id, name, root_path, knowledge_base_id, rules_markdown, rules_revision, sop_json, default_steward_persona_id, created_at, updated_at)
		VALUES ('proj-refactor', '重构项目', '', '', '', 1, '[]', ?, '2026-12-29T00:00:00Z', '2026-12-29T00:00:00Z')
	`, primaryID); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	// 1. Create two parallel independent Codex threads in the same project
	s1Rec := doReq(http.MethodPost, "/api/v1/chat/sessions", map[string]any{
		"personaId":      primaryID,
		"projectId":      "proj-refactor",
		"engineId":       "codex",
		"nativeThreadId": "thr-codex-a",
		"title":          "接口重构",
	})
	s2Rec := doReq(http.MethodPost, "/api/v1/chat/sessions", map[string]any{
		"personaId":      codexPartnerID,
		"projectId":      "proj-refactor",
		"engineId":       "codex",
		"nativeThreadId": "thr-codex-b",
		"title":          "测试补齐",
	})
	if s1Rec.Code != http.StatusCreated || s2Rec.Code != http.StatusCreated {
		t.Fatalf("create parallel sessions failed: %d / %d", s1Rec.Code, s2Rec.Code)
	}
	var s1, s2 struct {
		Data companionSessionRecord `json:"data"`
	}
	_ = json.Unmarshal(s1Rec.Body.Bytes(), &s1)
	_ = json.Unmarshal(s2Rec.Body.Bytes(), &s2)
	if s1.Data.EngineID != "codex" || s1.Data.NativeThreadID != "thr-codex-a" || s2.Data.NativeThreadID != "thr-codex-b" {
		t.Fatalf("parallel thread metadata lost: s1=%+v s2=%+v", s1.Data, s2.Data)
	}

	// Verify Codex partner card rolls up BOTH parallel threads with projectName
	invRec := doReq(http.MethodGet, "/api/v1/companion/partners", nil)
	if invRec.Code != http.StatusOK {
		t.Fatalf("GET partners: %d %s", invRec.Code, invRec.Body.String())
	}
	var invEnv struct {
		Data partnersInventoryResponse `json:"data"`
	}
	_ = json.Unmarshal(invRec.Body.Bytes(), &invEnv)
	var codexCard *partnerCardView
	allCards := append(append([]partnerCardView{}, invEnv.Data.Promoted...), invEnv.Data.SessionPartners...)
	for i := range allCards {
		if allCards[i].ID == codexPartnerID {
			codexCard = &allCards[i]
			break
		}
	}
	if codexCard == nil || codexCard.EntityKind != "agent" || codexCard.HomesteadResident || len(codexCard.Threads) < 2 {
		t.Fatalf("expected Codex entityKind=agent, non-resident, and >=2 parallel threads, got %+v", codexCard)
	}
	if invEnv.Data.Primary == nil || invEnv.Data.Primary.EntityKind != "role" {
		t.Fatalf("expected primary 哈吉米 to have entityKind=role, got %+v", invEnv.Data.Primary)
	}
	foundA, foundB := false, false
	for _, th := range codexCard.Threads {
		if th.SessionID == s1.Data.ID && th.ProjectName == "重构项目" && th.NativeThreadID == "thr-codex-a" {
			foundA = true
		}
		if th.SessionID == s2.Data.ID && th.ProjectName == "重构项目" && th.NativeThreadID == "thr-codex-b" {
			foundB = true
		}
	}
	if !foundA || !foundB {
		t.Fatalf("expected both parallel Codex threads with project name in partner rollup, got %+v", codexCard.Threads)
	}

	// 2. Inter-session handoff from s1 -> s2 delivers structured summary without raw chatter
	_, _ = rt.configStore.appendCompanionMessage(s1.Data.ID, "assistant", "接口 schema 已冻结：POST /handoff 与 /promote-project 通过单测。", "", nil, nil, nil, "")
	handoffRec := doReq(http.MethodPost, "/api/v1/chat/sessions/"+s1.Data.ID+"/handoff", map[string]any{
		"targetSessionId": s2.Data.ID,
	})
	if handoffRec.Code != http.StatusOK {
		t.Fatalf("POST handoff failed: %d %s", handoffRec.Code, handoffRec.Body.String())
	}
	_, s2Msgs, err := rt.configStore.getCompanionSession(s2.Data.ID)
	if err != nil || len(s2Msgs) != 1 || !strings.Contains(s2Msgs[0].Content, "成果交接") || !strings.Contains(s2Msgs[0].Content, "接口 schema 已冻结") {
		t.Fatalf("expected handoff deliverable in target session s2, got err=%v msgs=%+v", err, s2Msgs)
	}

	// 3. Ephemeral temp-worker session -> isolated from projects & memory capture, then 1-click promote to project
	ephRec := doReq(http.MethodPost, "/api/v1/chat/sessions", map[string]any{
		"personaId":   primaryID,
		"projectId":   "proj-refactor", // should be cleared while ephemeral
		"isEphemeral": true,
		"title":       "帮我把这段 JSON 转成表格",
	})
	if ephRec.Code != http.StatusCreated {
		t.Fatalf("create ephemeral session failed: %d %s", ephRec.Code, ephRec.Body.String())
	}
	var eph struct {
		Data companionSessionRecord `json:"data"`
	}
	_ = json.Unmarshal(ephRec.Body.Bytes(), &eph)
	if !eph.Data.IsEphemeral || eph.Data.ProjectID != "" || !rt.configStore.isCompanionSessionEphemeral(eph.Data.ID) {
		t.Fatalf("expected ephemeral session isolated from project, got %+v", eph.Data)
	}

	promRec := doReq(http.MethodPost, "/api/v1/chat/sessions/"+eph.Data.ID+"/promote-project", map[string]any{
		"projectId": "proj-refactor",
	})
	if promRec.Code != http.StatusOK {
		t.Fatalf("POST promote-project failed: %d %s", promRec.Code, promRec.Body.String())
	}
	var prom struct {
		Data struct {
			Session companionSessionRecord `json:"session"`
		} `json:"data"`
	}
	_ = json.Unmarshal(promRec.Body.Bytes(), &prom)
	if prom.Data.Session.IsEphemeral || prom.Data.Session.ProjectID != "proj-refactor" || rt.configStore.isCompanionSessionEphemeral(eph.Data.ID) {
		t.Fatalf("expected promoted session in proj-refactor with isEphemeral=false, got %+v", prom.Data.Session)
	}
}
