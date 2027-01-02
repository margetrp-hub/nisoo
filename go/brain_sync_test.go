package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func startTestBrainNodeServer(t *testing.T, rt *AgentRuntime) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !rt.handleNativeManagement(w, r, r.URL.Path) {
			http.NotFound(w, r)
		}
	}))
}

func doBrainReq(t *testing.T, rt *AgentRuntime, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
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

func TestSeamlessThreeNodeSharedBrainSync(t *testing.T) {
	ctx := context.Background()

	// Spin up 3 completely independent Nisoo Brain nodes: Cloud Hub, Desktop PC, and Standalone Mobile
	cloudRT := newCompleteManagementRuntime(t)
	pcRT := newCompleteManagementRuntime(t)
	mobileRT := newCompleteManagementRuntime(t)

	// Give each node a distinct managed-credentials.env path via env switch during vault checks
	tmp := t.TempDir()
	cloudVault := filepath.Join(tmp, "cloud-creds.env")
	pcVault := filepath.Join(tmp, "pc-creds.env")
	mobileVault := filepath.Join(tmp, "mobile-creds.env")

	cloudSrv := startTestBrainNodeServer(t, cloudRT)
	defer cloudSrv.Close()

	// 1. Offline work on PC: create a partner role, a session + message, a memory, a bot2api gateway & encrypted credential
	t.Setenv("NISOO_MANAGED_CREDENTIALS_FILE", pcVault)
	const testVaultDummyValue = "fixture-b2a-vault-val-9988" // gitleaks:allow
	if err := updateManagedEnvFile(pcVault, "NISOO_BOT2API_API_KEY", testVaultDummyValue); err != nil {
		t.Fatalf("write pc vault: %v", err)
	}
	pcRT.applyManagedCredential("NISOO_BOT2API_API_KEY", testVaultDummyValue)

	invPC := doBrainReq(t, pcRT, http.MethodPost, "/api/v1/companion/partners/invite", map[string]any{
		"name":        "哈吉米",
		"description": "三端共享主控猫娘",
		"scope":       "promoted",
	})
	if invPC.Code != http.StatusCreated {
		t.Fatalf("pc invite failed: %d %s", invPC.Code, invPC.Body.String())
	}
	var pcPartnerEnv struct {
		Data struct {
			Partner nativePersona `json:"partner"`
		} `json:"data"`
	}
	_ = json.Unmarshal(invPC.Body.Bytes(), &pcPartnerEnv)
	hajimiID := pcPartnerEnv.Data.Partner.ID

	sessPC, err := pcRT.configStore.createCompanionSession(hajimiID, "跨端同一对话", "", true, false)
	if err != nil {
		t.Fatalf("pc create session: %v", err)
	}
	if _, err := pcRT.configStore.appendCompanionMessage(sessPC.ID, "user", "电脑端发出的第 1 句话", "", nil, nil, nil, ""); err != nil {
		t.Fatalf("pc msg 1: %v", err)
	}
	if _, err := pcRT.configStore.appendCompanionMessage(sessPC.ID, "assistant", "收到！三端共享同一个大脑。", "", nil, nil, nil, ""); err != nil {
		t.Fatalf("pc msg 2: %v", err)
	}

	// Also insert node-local QQ integration, Docker-internal provider connection, and channel secret on Cloud (must NOT leak to PC/Mobile!)
	_, _ = cloudRT.configStore.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO integration_settings (id, config_json, updated_at)
		VALUES ('channel_runtime', '{"qq":"cloud-only"}', '2026-12-30T10:00:00Z'),
		       ('provider_policy', '{"apiBase":"http://erdai-patch-sidecar:8092/v1"}', '2026-12-30T10:00:00Z')
	`)
	_, _ = cloudRT.configStore.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('connection-cloud-docker', 'local-rerank', 'cohere_rerank', 'http://erdai-patch-sidecar:8092/v1', '', '', 30, 1, '2026-12-30T10:00:00Z', '2026-12-30T10:00:00Z')
	`)

	// 2. Pair PC -> Cloud Hub and trigger initial seamless bidirectional sync
	t.Setenv("NISOO_MANAGED_CREDENTIALS_FILE", pcVault)
	pairPC := doBrainReq(t, pcRT, http.MethodPost, brainSyncPeersPath, map[string]any{
		"id":        "cloud-hub",
		"name":      "云端中枢",
		"baseUrl":   cloudSrv.URL,
		"token":     cloudRT.adminToken,
		"syncVault": true,
		"autoSync":  false,
		"syncNow":   false,
	})
	if pairPC.Code != http.StatusOK {
		t.Fatalf("pair PC -> Cloud failed: %d %s", pairPC.Code, pairPC.Body.String())
	}

	// Run sync while cloud writes vault to cloudVault on push
	// First sync pushes PC's role, session, messages, and vault -> Cloud
	t.Setenv("NISOO_MANAGED_CREDENTIALS_FILE", pcVault)
	syncPC1 := doBrainReq(t, pcRT, http.MethodPost, brainSyncNowPath, map[string]any{"peerId": "cloud-hub"})
	if syncPC1.Code != http.StatusOK {
		t.Fatalf("sync PC -> Cloud failed: %d %s", syncPC1.Code, syncPC1.Body.String())
	}
	var syncRes1 struct {
		Data struct {
			Results []brainSyncRunSummary `json:"results"`
		} `json:"data"`
	}
	_ = json.Unmarshal(syncPC1.Body.Bytes(), &syncRes1)
	if len(syncRes1.Data.Results) != 1 || !syncRes1.Data.Results[0].OK || syncRes1.Data.Results[0].Pushed == 0 {
		t.Fatalf("unexpected PC->Cloud sync result: %+v", syncRes1.Data.Results)
	}

	// Verify Cloud received Hajimi, session, both messages, AND hot-applied vault credential without leaking channel_runtime
	if _, found, _ := cloudRT.configStore.persona("default", hajimiID); !found {
		t.Fatalf("Cloud did not receive persona %s", hajimiID)
	}
	if gotKey := cloudRT.providerCredential("NISOO_BOT2API_API_KEY"); gotKey != "fixture-b2a-vault-val-9988" {
		t.Fatalf("Cloud did not seamlessly receive encrypted vault key, got %q", gotKey)
	}
	var pcChJSON, pcProvPol string
	_ = pcRT.configStore.db.QueryRowContext(ctx, `SELECT COALESCE(config_json, '') FROM integration_settings WHERE id = 'channel_runtime'`).Scan(&pcChJSON)
	if strings.Contains(pcChJSON, "cloud-only") {
		t.Fatalf("node-local channel_runtime must NOT sync from Cloud to PC: %s", pcChJSON)
	}
	_ = pcRT.configStore.db.QueryRowContext(ctx, `SELECT COALESCE(config_json, '') FROM integration_settings WHERE id = 'provider_policy'`).Scan(&pcProvPol)
	if strings.Contains(pcProvPol, "erdai-patch-sidecar") {
		t.Fatalf("node-local provider_policy must NOT sync from Cloud to PC: %s", pcProvPol)
	}
	var leakedConn int
	_ = pcRT.configStore.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM provider_connections WHERE id = 'connection-cloud-docker'`).Scan(&leakedConn)
	if leakedConn != 0 {
		t.Fatalf("node-local provider_connections must NOT sync from Cloud to PC (got %d)", leakedConn)
	}

	// 3. Mobile works independently offline -> pairs with Cloud -> receives EVERYTHING seamlessly!
	t.Setenv("NISOO_MANAGED_CREDENTIALS_FILE", cloudVault)
	_ = updateManagedEnvFile(cloudVault, "NISOO_BOT2API_API_KEY", testVaultDummyValue)
	t.Setenv("NISOO_MANAGED_CREDENTIALS_FILE", mobileVault)
	pairMob := doBrainReq(t, mobileRT, http.MethodPost, brainSyncPeersPath, map[string]any{
		"id":        "cloud-hub",
		"name":      "云端中枢",
		"baseUrl":   cloudSrv.URL,
		"token":     cloudRT.adminToken,
		"syncVault": true,
		"autoSync":  false,
		"syncNow":   true,
	})
	if pairMob.Code != http.StatusOK {
		t.Fatalf("pair Mobile -> Cloud failed: %d %s", pairMob.Code, pairMob.Body.String())
	}
	if _, found, _ := mobileRT.configStore.persona("default", hajimiID); !found {
		t.Fatalf("Mobile did not receive Hajimi persona from Cloud")
	}
	readMsgs := func(rt *AgentRuntime, sid string) []string {
		rows, qErr := rt.configStore.db.QueryContext(ctx, `SELECT content FROM companion_messages WHERE session_id = ? ORDER BY created_at ASC, id ASC`, sid)
		if qErr != nil {
			t.Fatalf("query messages: %v", qErr)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var c string
			if rows.Scan(&c) == nil {
				out = append(out, c)
			}
		}
		return out
	}
	mobMsgs := readMsgs(mobileRT, sessPC.ID)
	if len(mobMsgs) != 2 {
		t.Fatalf("Mobile expected 2 synced messages in shared session, got %d", len(mobMsgs))
	}

	// 4. Both Mobile AND PC write offline simultaneously to the SAME session!
	if _, err := mobileRT.configStore.appendCompanionMessage(sessPC.ID, "user", "手机地铁离线发出的第 3 句话", "", nil, nil, nil, ""); err != nil {
		t.Fatalf("mobile offline msg: %v", err)
	}
	if _, err := pcRT.configStore.appendCompanionMessage(sessPC.ID, "user", "电脑同时离线发出的第 4 句话", "", nil, nil, nil, ""); err != nil {
		t.Fatalf("pc offline msg: %v", err)
	}

	// Mobile syncs -> Cloud, PC syncs <-> Cloud, Mobile syncs <-> Cloud: ALL 3 nodes converge to ALL 4 messages losslessly!
	doBrainReq(t, mobileRT, http.MethodPost, brainSyncNowPath, map[string]any{"peerId": "cloud-hub"})
	t.Setenv("NISOO_MANAGED_CREDENTIALS_FILE", pcVault)
	doBrainReq(t, pcRT, http.MethodPost, brainSyncNowPath, map[string]any{"peerId": "cloud-hub"})
	t.Setenv("NISOO_MANAGED_CREDENTIALS_FILE", mobileVault)
	doBrainReq(t, mobileRT, http.MethodPost, brainSyncNowPath, map[string]any{"peerId": "cloud-hub"})

	for label, rt := range map[string]*AgentRuntime{"Cloud": cloudRT, "PC": pcRT, "Mobile": mobileRT} {
		msgs := readMsgs(rt, sessPC.ID)
		if len(msgs) != 4 {
			t.Fatalf("%s expected 4 merged messages across offline devices, got %d", label, len(msgs))
		}
		joined := strings.Join(msgs, "|")
		if !strings.Contains(joined, "手机地铁离线发出的第 3 句话") || !strings.Contains(joined, "电脑同时离线发出的第 4 句话") {
			t.Fatalf("%s missing offline concurrent messages: %s", label, joined)
		}
	}

	// 5. Repeat sync produces 0 new applied ops (zero echo loop!)
	echoRes := doBrainReq(t, pcRT, http.MethodPost, brainSyncNowPath, map[string]any{"peerId": "cloud-hub"})
	var echoEnv struct {
		Data struct {
			Results []brainSyncRunSummary `json:"results"`
		} `json:"data"`
	}
	_ = json.Unmarshal(echoRes.Body.Bytes(), &echoEnv)
	if len(echoEnv.Data.Results) != 1 || !echoEnv.Data.Results[0].OK || echoEnv.Data.Results[0].Applied != 0 || echoEnv.Data.Results[0].Pushed != 0 {
		t.Fatalf("expected zero echo ops on steady-state sync, got %+v", echoEnv.Data.Results)
	}
}

func TestBrainSyncD4D5D6TriggersHLCFKAndOptInPresentation(t *testing.T) {
	ctx := context.Background()
	hubRT := newCompleteManagementRuntime(t)
	workRT := newCompleteManagementRuntime(t)
	hubSrv := startTestBrainNodeServer(t, hubRT)
	defer hubSrv.Close()

	// 1. D5: HLC conflict ordering handles mixed RFC3339 timezone offsets & monotonic HLC ties cleanly.
	if !brainRowNewerOrTieWins("2026-12-31T10:00:01Z", "op_a", "2026-12-31T18:00:00+08:00", "op_z") {
		t.Fatal("UTC 10:00:01Z must beat +08:00 18:00:00 (which is 10:00:00Z)")
	}
	if !brainRowNewerOrTieWins("0001798786000000-0002-nodeA", "op_1", "0001798786000000-0001-nodeZ", "op_9") {
		t.Fatal("higher HLC logical counter must win at same physical millisecond")
	}

	// 2. D5: Dirty-table SQLite triggers ensure steady-state capture scans 0 tables and single-table write scans only 1 table.
	if _, err := hubRT.captureLocalBrainChanges(ctx); err != nil {
		t.Fatalf("initial baseline capture failed: %v", err)
	}
	if _, err := hubRT.captureLocalBrainChanges(ctx); err != nil {
		t.Fatalf("steady-state capture failed: %v", err)
	}
	if scanned := hubRT.getBrainSync().lastScannedTables; scanned != 0 {
		t.Fatalf("steady-state capture should scan 0 tables via dirty triggers, scanned %d", scanned)
	}

	// Write 1 canonical brain row (D4: execution_receipts + admin_directives + knowledge_documents)
	// AND 1 presentation-layer row (D6: visual_scenes) on hubRT.
	now := mgmtNow()
	if _, err := hubRT.upsertExecutionReceipt(ctx, executionReceiptRecord{
		ID:      "rcpt_d4_sync_test",
		Source:  "core",
		EventID: "ev_d4_1",
		Seq:     1,
		Kind:    "command_receipt",
		State:   "verified",
		Payload: map[string]any{"summary": "d4 receipt synced"},
	}); err != nil {
		t.Fatalf("upsert execution_receipt: %v", err)
	}
	if _, err := hubRT.configStore.db.ExecContext(ctx,
		`INSERT INTO admin_directives(id, content, enabled, created_by_authority, created_at, updated_at) VALUES('dir_d4', '永远如实汇报', 1, 'admin', ?, ?)`,
		now, now); err != nil {
		t.Fatalf("insert admin_directive: %v", err)
	}
	if _, err := hubRT.configStore.db.ExecContext(ctx,
		`INSERT INTO visual_scenes(id, namespace, name, category, scene_prompt, priority, enabled, created_at, updated_at) VALUES('scene_d6_chit', 'default', '海边黄昏', 'solo', 'sunset beach', 10, 1, ?, ?)`,
		now, now); err != nil {
		t.Fatalf("insert visual_scene: %v", err)
	}

	captured, err := hubRT.captureLocalBrainChanges(ctx)
	if err != nil {
		t.Fatalf("incremental trigger capture failed: %v", err)
	}
	if captured < 3 {
		t.Fatalf("expected >= 3 captured ops from dirty triggers, got %d", captured)
	}
	if scanned := hubRT.getBrainSync().lastScannedTables; scanned > 4 {
		t.Fatalf("expected dirty triggers to scan only mutated tables (<=4), scanned %d", scanned)
	}

	// 3. D6: Pair a pure-work node with syncPresentation=false -> pulls D4 brain tables, skips visual_scenes!
	pairWork := doBrainReq(t, workRT, http.MethodPost, brainSyncPeersPath, map[string]any{
		"id":               "cloud-hub",
		"name":             "云端中枢",
		"baseUrl":          hubSrv.URL,
		"token":            hubRT.adminToken,
		"syncVault":        false,
		"syncPresentation": false,
		"autoSync":         false,
		"syncNow":          true,
	})
	if pairWork.Code != http.StatusOK {
		t.Fatalf("pair workRT failed: %d %s", pairWork.Code, pairWork.Body.String())
	}

	var gotReceipt, gotDir, gotScene int
	_ = workRT.configStore.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM execution_receipts WHERE id = 'rcpt_d4_sync_test'`).Scan(&gotReceipt)
	_ = workRT.configStore.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_directives WHERE id = 'dir_d4'`).Scan(&gotDir)
	_ = workRT.configStore.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM visual_scenes WHERE id = 'scene_d6_chit'`).Scan(&gotScene)
	if gotReceipt != 1 || gotDir != 1 {
		t.Fatalf("D4 canonical brain tables did not sync to work node: receipt=%d dir=%d", gotReceipt, gotDir)
	}
	if gotScene != 0 {
		t.Fatalf("D6 presentation table visual_scenes leaked into work node with syncPresentation=false")
	}

	// 4. D5: Post-merge PRAGMA foreign_key_check catches and prunes an orphan child op whose parent persona does not exist.
	orphanPayload, _ := json.Marshal(map[string]any{
		"id":          "trait_orphan_1",
		"persona_id":  "nonexistent_persona_xyz",
		"name":        "孤儿特征",
		"description": "不应残留",
		"weight":      10,
		"source":      "manual",
		"enabled":     1,
		"created_at":  now,
		"updated_at":  now,
	})
	_, _, _, fkCleaned, applyErr := workRT.applyRemoteBrainOpsFiltered(ctx, []brainOpRecord{
		{
			OpID:         "op_orphan_fk_1",
			OriginNodeID: "remote_node",
			TableName:    "persona_traits",
			PKJSON:       `{"id":"trait_orphan_1"}`,
			OpKind:       "upsert",
			UpdatedAt:    hubRT.getBrainSync().nextHLC("remote_node"),
			ContentHash:  "hash_orphan_1",
			Payload:      orphanPayload,
			CreatedAt:    now,
		},
	}, true)
	if applyErr != nil {
		t.Fatalf("applyRemoteBrainOpsFiltered returned error on orphan row: %v", applyErr)
	}
	if fkCleaned != 1 {
		t.Fatalf("expected post-merge PRAGMA foreign_key_check to clean 1 orphan row, got %d", fkCleaned)
	}
	var orphanCount int
	_ = workRT.configStore.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM persona_traits WHERE id = 'trait_orphan_1'`).Scan(&orphanCount)
	if orphanCount != 0 {
		t.Fatalf("orphan persona_traits row was not pruned after merge")
	}
}
