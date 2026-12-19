package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func nisooPackAdminRequest(t *testing.T, rt *AgentRuntime, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		switch v := body.(type) {
		case string:
			buf.WriteString(v)
		case []byte:
			buf.Write(v)
		default:
			if err := json.NewEncoder(&buf).Encode(v); err != nil {
				t.Fatalf("encode request body: %v", err)
			}
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, strings.Split(path, "?")[0]) {
		t.Fatalf("route not handled: %s %s", method, path)
	}
	return rec
}

func TestNisooPackExportValidateZeroSecretAndRoundTrip(t *testing.T) {
	t.Setenv("ERDAI_MODEL_API_KEY", "sk-real-secret-must-never-leak-into-pack")
	src := newCompleteManagementRuntime(t)

	// Seed rich data for aqi: trait, sample, worldbook, voice, runtime profile, appearance library, scoped skill
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO persona_traits (id, persona_id, name, description, triggers_json, supports_json, conflicts_json, source, weight, enabled, created_at, updated_at) VALUES ('tr-pack-1', 'aqi', '暖灯陪伴', '深夜轻声接住情绪', '["晚安"]', '[]', '[]', 'curated', 1.5, 1, '2026-12-15T00:00:00Z', '2026-12-15T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO persona_samples (id, persona_id, scene_tags_json, relationship_stage, emotion, context, candidate_replies_json, forbidden_expressions_json, source, weight, enabled, created_at, updated_at) VALUES ('sm-pack-1', 'aqi', '["夜聊"]', 'partner', 'warm', '加班太累了', '["先倒杯温水歇五分钟吧"]', '[]', 'curated', 2.0, 1, '2026-12-15T00:00:00Z', '2026-12-15T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO worldbook_entries (id, persona_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective, selective_logic, priority, position, insertion_order, scan_depth, token_budget, created_at, updated_at) VALUES ('wb-pack-1', 'aqi', '["阁楼"]', '[]', '暖灯小屋', '窗台放着一盏暖色台灯', 1, 1, 0, 'and_any', 90, 'before_char', 1, 4, NULL, '2026-12-15T00:00:00Z', '2026-12-15T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.configStore.db.Exec(`INSERT OR REPLACE INTO skills (id, name, description, instructions, enabled, activation_mode, triggers_json, attachment_kinds_json, required_tools_json, required_mcp_servers_json, allowed_authorities_json, persona_ids_json, priority, created_at, updated_at) VALUES ('skill-pack-1', 'aqi-lullaby', '哄睡技能', '用柔和短句陪用户放松', 1, 'any', '["哄睡"]', '[]', '[]', '[]', '["member","admin"]', '["aqi"]', 10, '2026-12-15T00:00:00Z', '2026-12-15T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	// 1. Unauthorized export must be rejected
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/v1/nisoo-pack/export?personaId=aqi", nil)
	unauthRec := httptest.NewRecorder()
	src.handleNativeManagement(unauthRec, unauthReq, "/api/v1/nisoo-pack/export")
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin token, got %d", unauthRec.Code)
	}

	// 2. Export aqi pack
	rec := nisooPackAdminRequest(t, src, http.MethodGet, "/api/v1/nisoo-pack/export?personaId=aqi", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("export failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "sk-real-secret") {
		t.Fatalf("exported pack leaked real API secret")
	}

	var env struct {
		Data nisooPackDocument `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	pack := env.Data
	if pack.Format != nisooPackFormatName || pack.FormatVersion != nisooPackFormatVersion {
		t.Fatalf("unexpected pack format metadata: %+v", pack)
	}
	if pack.ContentLicense != nisooPackLicenseNotice {
		t.Fatalf("expected contentLicense %q, got %q", nisooPackLicenseNotice, pack.ContentLicense)
	}
	if len(pack.Personas) != 1 || pack.Personas[0].ID != "aqi" {
		t.Fatalf("expected exactly persona aqi, got %+v", pack.Personas)
	}
	if len(pack.Traits) == 0 || len(pack.Samples) == 0 || len(pack.Worldbook) == 0 || len(pack.Skills) == 0 {
		t.Fatalf("expected traits/samples/worldbook/skills exported, got traits=%d samples=%d wb=%d skills=%d",
			len(pack.Traits), len(pack.Samples), len(pack.Worldbook), len(pack.Skills))
	}

	// 3. Validate on target runtime detects conflict with existing aqi
	dst := newCompleteManagementRuntime(t)
	valRec := nisooPackAdminRequest(t, dst, http.MethodPost, "/api/v1/nisoo-pack/validate", pack)
	if valRec.Code != http.StatusOK {
		t.Fatalf("validate failed: %d %s", valRec.Code, valRec.Body.String())
	}
	var valEnv struct {
		Data nisooPackValidationResult `json:"data"`
	}
	if err := json.Unmarshal(valRec.Body.Bytes(), &valEnv); err != nil {
		t.Fatal(err)
	}
	if !valEnv.Data.Valid || len(valEnv.Data.Conflicts) != 1 || valEnv.Data.Conflicts[0].PersonaID != "aqi" {
		t.Fatalf("expected valid=true with 1 conflict on aqi, got %+v", valEnv.Data)
	}

	// 4. Zero-Secret guardrail blocks secret-tainted pack
	tainted := pack
	tainted.Personas = append([]nativePersona(nil), pack.Personas...)
	tainted.Personas[0].Description = "sk-proj-leaked-secret-value-123456"
	taintValRec := nisooPackAdminRequest(t, dst, http.MethodPost, "/api/v1/nisoo-pack/validate", tainted)
	if taintValRec.Code != http.StatusOK {
		t.Fatalf("tainted validate HTTP = %d", taintValRec.Code)
	}
	var taintValEnv struct {
		Data nisooPackValidationResult `json:"data"`
	}
	if err := json.Unmarshal(taintValRec.Body.Bytes(), &taintValEnv); err != nil {
		t.Fatal(err)
	}
	if taintValEnv.Data.Valid || len(taintValEnv.Data.SecretFindings) == 0 {
		t.Fatalf("expected secret guardrail finding, got %+v", taintValEnv.Data)
	}
	taintImpRec := nisooPackAdminRequest(t, dst, http.MethodPost, "/api/v1/nisoo-pack/import", map[string]any{
		"pack":     tainted,
		"strategy": "overwrite",
	})
	if taintImpRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when importing secret-tainted pack, got %d %s", taintImpRec.Code, taintImpRec.Body.String())
	}
}

func TestNisooPackImportStrategiesRollbackAtomicityAndCCv3(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// Record original aqi name before modifying
	var origName string
	if err := rt.configStore.db.QueryRow("SELECT name FROM personas WHERE id = 'aqi'").Scan(&origName); err != nil {
		t.Fatalf("read original aqi: %v", err)
	}

	incoming := nisooPackDocument{
		Format:         nisooPackFormatName,
		FormatVersion:  nisooPackFormatVersion,
		ExportedAt:     "2026-12-15T10:00:00Z",
		SourceVersion:  erdaiRuntimeVersion,
		SchemaVersion:  nativeCoreSchemaVersion,
		ContentLicense: nisooPackLicenseNotice,
		Personas: []nativePersona{
			{
				ID:          "aqi",
				Namespace:   "default",
				Name:        "阿栖·新版覆盖",
				Description: "覆盖后的新简介",
			},
			{
				ID:          "mori-new",
				Namespace:   "default",
				Name:        "森野",
				Description: "新来的原创森系角色",
			},
		},
		Worldbook: []nativeWorldbookEntry{
			{
				ID:        "wb-aqi-new",
				PersonaID: "aqi",
				Keys:      []string{"星火"},
				Comment:   "新世界书",
				Content:   "覆盖写入的新背景",
				Enabled:   true,
				Constant:  true,
				Position:  "before_char",
			},
			{
				ID:        "wb-mori-1",
				PersonaID: "mori-new",
				Keys:      []string{"森林"},
				Comment:   "森野背景",
				Content:   "住在松林木屋的植物标本师",
				Enabled:   true,
				Constant:  true,
				Position:  "before_char",
			},
		},
	}

	// A. Merge strategy: must keep existing aqi name intact while inserting mori-new
	mergeRec := nisooPackAdminRequest(t, rt, http.MethodPost, "/api/v1/nisoo-pack/import", map[string]any{
		"pack":     incoming,
		"strategy": "merge",
	})
	if mergeRec.Code != http.StatusOK {
		t.Fatalf("merge import failed: %d %s", mergeRec.Code, mergeRec.Body.String())
	}
	var currentAqiName, moriName string
	_ = rt.configStore.db.QueryRow("SELECT name FROM personas WHERE id = 'aqi'").Scan(&currentAqiName)
	_ = rt.configStore.db.QueryRow("SELECT name FROM personas WHERE id = 'mori-new'").Scan(&moriName)
	if currentAqiName != origName {
		t.Fatalf("merge strategy should preserve existing aqi name %q, got %q", origName, currentAqiName)
	}
	if moriName != "森野" {
		t.Fatalf("merge strategy should insert mori-new, got %q", moriName)
	}

	// B. Overwrite strategy + rollback restoration
	var mergeResp struct {
		Data struct {
			RollbackID string `json:"rollbackId"`
		} `json:"data"`
	}
	_ = json.Unmarshal(mergeRec.Body.Bytes(), &mergeResp)
	if mergeResp.Data.RollbackID == "" {
		t.Fatalf("expected rollbackId after merge import")
	}
	// Roll back merge first to prove created persona mori-new is cleaned up cleanly
	rbMergeRec := nisooPackAdminRequest(t, rt, http.MethodPost, "/api/v1/nisoo-pack/rollback", map[string]any{
		"rollbackId": mergeResp.Data.RollbackID,
	})
	if rbMergeRec.Code != http.StatusOK {
		t.Fatalf("rollback merge failed: %d %s", rbMergeRec.Code, rbMergeRec.Body.String())
	}
	var moriCount int
	_ = rt.configStore.db.QueryRow("SELECT COUNT(*) FROM personas WHERE id = 'mori-new'").Scan(&moriCount)
	if moriCount != 0 {
		t.Fatalf("expected mori-new removed by rollback, count=%d", moriCount)
	}

	// Now overwrite aqi + insert mori-new
	owRec := nisooPackAdminRequest(t, rt, http.MethodPost, "/api/v1/nisoo-pack/import", map[string]any{
		"pack":     incoming,
		"strategy": "overwrite",
	})
	if owRec.Code != http.StatusOK {
		t.Fatalf("overwrite import failed: %d %s", owRec.Code, owRec.Body.String())
	}
	var owResp struct {
		Data struct {
			RollbackID string `json:"rollbackId"`
		} `json:"data"`
	}
	_ = json.Unmarshal(owRec.Body.Bytes(), &owResp)
	_ = rt.configStore.db.QueryRow("SELECT name FROM personas WHERE id = 'aqi'").Scan(&currentAqiName)
	if currentAqiName != "阿栖·新版覆盖" {
		t.Fatalf("overwrite should update aqi name, got %q", currentAqiName)
	}
	// Rollback overwrite
	rbOwRec := nisooPackAdminRequest(t, rt, http.MethodPost, "/api/v1/nisoo-pack/rollback", map[string]any{
		"rollbackId": owResp.Data.RollbackID,
	})
	if rbOwRec.Code != http.StatusOK {
		t.Fatalf("rollback overwrite failed: %d %s", rbOwRec.Code, rbOwRec.Body.String())
	}
	_ = rt.configStore.db.QueryRow("SELECT name FROM personas WHERE id = 'aqi'").Scan(&currentAqiName)
	if currentAqiName != origName {
		t.Fatalf("rollback should restore aqi name to %q, got %q", origName, currentAqiName)
	}

	// C. copy_as_new strategy: must not touch aqi and must allocate aqi-copy-1
	copyRec := nisooPackAdminRequest(t, rt, http.MethodPost, "/api/v1/nisoo-pack/import", map[string]any{
		"pack":     incoming,
		"strategy": "copy_as_new",
	})
	if copyRec.Code != http.StatusOK {
		t.Fatalf("copy_as_new import failed: %d %s", copyRec.Code, copyRec.Body.String())
	}
	var copyCount int
	_ = rt.configStore.db.QueryRow("SELECT COUNT(*) FROM personas WHERE id = 'aqi-copy-1'").Scan(&copyCount)
	if copyCount != 1 {
		t.Fatalf("expected aqi-copy-1 created, got count=%d", copyCount)
	}

	// D. Transaction atomicity: skill priority 99999 violates CHECK(priority BETWEEN -1000 AND 1000) -> entire tx must rollback!
	atomicFailPack := nisooPackDocument{
		Format:         nisooPackFormatName,
		FormatVersion:  nisooPackFormatVersion,
		ExportedAt:     "2026-12-15T10:00:00Z",
		SourceVersion:  erdaiRuntimeVersion,
		SchemaVersion:  nativeCoreSchemaVersion,
		ContentLicense: nisooPackLicenseNotice,
		Personas: []nativePersona{
			{ID: "atomic-ghost", Namespace: "default", Name: "不应落库的幽灵角色"},
		},
		Skills: []nisooPackSkill{
			{
				ID:           "skill-bad-priority",
				Name:         "bad-priority-skill",
				Instructions: "boom",
				Enabled:      true,
				PersonaIDs:   []string{"atomic-ghost"},
				Priority:     99999,
			},
		},
	}
	failRec := nisooPackAdminRequest(t, rt, http.MethodPost, "/api/v1/nisoo-pack/import", map[string]any{
		"pack":     atomicFailPack,
		"strategy": "overwrite",
	})
	if failRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 SQL constraint rollback failure (not 400 validation error), got %d %s", failRec.Code, failRec.Body.String())
	}
	var ghostCount int
	_ = rt.configStore.db.QueryRow("SELECT COUNT(*) FROM personas WHERE id = 'atomic-ghost'").Scan(&ghostCount)
	if ghostCount != 0 {
		t.Fatalf("transaction atomicity violated: atomic-ghost remained in DB")
	}

	// E. CCv3 JSON compatibility via Nisoo Pack validate & import
	ccv3Card := map[string]any{
		"spec":         "chara_card_v3",
		"spec_version": "3.0",
		"data": map[string]any{
			"name":        "星野萤",
			"description": "观星台守夜人",
			"personality": "温柔冷静",
			"character_book": map[string]any{
				"entries": []map[string]any{
					{
						"keys":     []string{"望远镜"},
						"comment":  "天文台设定",
						"content":  "山顶有一台老式折射望远镜",
						"enabled":  true,
						"constant": true,
					},
				},
			},
		},
	}
	ccValRec := nisooPackAdminRequest(t, rt, http.MethodPost, "/api/v1/nisoo-pack/validate", ccv3Card)
	if ccValRec.Code != http.StatusOK {
		t.Fatalf("ccv3 validate failed: %d %s", ccValRec.Code, ccValRec.Body.String())
	}
	var ccVal struct {
		Data nisooPackValidationResult `json:"data"`
	}
	_ = json.Unmarshal(ccValRec.Body.Bytes(), &ccVal)
	if !ccVal.Data.Valid || ccVal.Data.DetectedFormat != "chara_card_v3" || ccVal.Data.Summary["worldbook"] != 1 {
		t.Fatalf("unexpected ccv3 validation result: %+v", ccVal.Data)
	}
	ccImpRec := nisooPackAdminRequest(t, rt, http.MethodPost, "/api/v1/nisoo-pack/import", map[string]any{
		"pack":     ccv3Card,
		"strategy": "merge",
	})
	if ccImpRec.Code != http.StatusOK {
		t.Fatalf("ccv3 import failed: %d %s", ccImpRec.Code, ccImpRec.Body.String())
	}

	// F. Path traversal rollbackId rejected
	badRbRec := nisooPackAdminRequest(t, rt, http.MethodPost, "/api/v1/nisoo-pack/rollback", map[string]any{
		"rollbackId": "../../etc/passwd",
	})
	if badRbRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on path traversal rollbackId, got %d", badRbRec.Code)
	}
}

func TestNisooPackJournal(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	db := rt.configStore.db
	pack := nisooPackDocument{Format: nisooPackFormatName, FormatVersion: 1, Personas: []nativePersona{{ID: "journal-p", Name: "测试"}}, Skills: []nisooPackSkill{{ID: "journal-sk", Name: "journal", Enabled: true, Instructions: "example", PersonaIDs: []string{"journal-p"}}}}
	install := func() (map[string]any, error) { return rt.importNisooPack(pack, "", nil, "overwrite", false) }
	check := func(query string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Fatal(query, got, err)
		}
	}
	if _, err := db.Exec(packJournalSchema + `CREATE TRIGGER fail_rollback BEFORE INSERT ON nisoo_install_rows BEGIN SELECT RAISE(ABORT,'disk error');END;`); err != nil {
		t.Fatal(err)
	}
	if _, err := install(); err == nil {
		t.Fatal("ignored journal failure")
	}
	check(`SELECT count(*) FROM personas WHERE id='journal-p'`, 0)
	if _, err := db.Exec(`DROP TRIGGER fail_rollback`); err != nil {
		t.Fatal(err)
	}
	res, err := install()
	if err != nil {
		t.Fatal(err)
	}
	id := res["rollbackId"].(string)
	check(`SELECT enabled FROM skills WHERE id='journal-sk'`, 0)
	if _, err = db.Exec(`UPDATE personas SET name='new' WHERE id='journal-p'`); err != nil {
		t.Fatal(err)
	}
	if _, err = rt.rollbackNisooPack(id); err == nil {
		t.Fatal("overwrote user edit")
	}
	check(`SELECT count(*) FROM skills WHERE id='journal-sk'`, 1)
	if _, err = db.Exec(`UPDATE personas SET name='测试' WHERE id='journal-p'`); err != nil {
		t.Fatal(err)
	}
	if _, err = rt.rollbackNisooPack(id); err != nil {
		t.Fatal(err)
	}
	check(`SELECT count(*) FROM skills WHERE id='journal-sk'`, 0)
	if _, err = rt.rollbackNisooPack(id); err == nil {
		t.Fatal("consumed twice")
	}
	if _, err = install(); err != nil {
		t.Fatal(err)
	}
	pack.Skills[0].Instructions = "different"
	if _, err = install(); err != nil {
		t.Fatal(err)
	}
	check(`SELECT count(*) FROM skills WHERE id='journal-sk' AND instructions='example'`, 1)
}

func TestNisooPackStablePreview(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	card := map[string]any{"spec": "chara_card_v3", "spec_version": "3.0", "data": map[string]string{"name": "夜莺", "description": "本地测试"}}
	validate := func() nisooPackValidationResult {
		t.Helper()
		rec := nisooPackAdminRequest(t, rt, "POST", "/api/v1/nisoo-pack/validate", card)
		var resp struct{ Data nisooPackValidationResult }
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.Data.Valid || len(resp.Data.Personas) != 1 || len(resp.Data.Digest) != 64 {
			t.Fatal(rec.Body.String(), err)
		}
		return resp.Data
	}
	first, second := validate(), validate()
	if first.Personas[0].ID != second.Personas[0].ID || first.Digest != second.Digest {
		t.Fatal("unstable preview")
	}
	install := func(digest string, code int) string {
		t.Helper()
		rec := nisooPackAdminRequest(t, rt, "POST", "/api/v1/nisoo-pack/import", map[string]any{"pack": card, "strategy": "merge", "previewDigest": digest})
		if rec.Code != code {
			t.Fatal(rec.Code, rec.Body.String())
		}
		var resp struct{ Data struct{ RollbackID string } }
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Data.RollbackID
	}
	install("stale", 409)
	if validate().Personas[0].Exists {
		t.Fatal("stale preview installed")
	}
	id := install(first.Digest, 200)
	if id == "" || !validate().Personas[0].Exists {
		t.Fatal("previewed persona missing")
	}
	if install(first.Digest, 200) != "" {
		t.Fatal("no-op created undo point")
	}
	if _, err := rt.rollbackNisooPack(id); err != nil {
		t.Fatal(err)
	}
	if validate().Personas[0].Exists {
		t.Fatal("undo failed")
	}
}

func TestExportNisooPackNoDeadlockSingleConn(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// Force a single SQLite connection on both writer and reader pools to catch any nested-rows deadlock.
	rt.configStore.db.SetMaxOpenConns(1)
	if rt.configStore.readDB != nil {
		rt.configStore.readDB.SetMaxOpenConns(1)
	}

	type result struct {
		pack nisooPackDocument
		err  error
	}
	done := make(chan result, 1)
	go func() {
		pack, err := rt.exportNisooPack([]string{"doubao"})
		done <- result{pack: pack, err: err}
	}()

	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("exportNisooPack failed under MaxOpenConns(1): %v", res.err)
		}
		if len(res.pack.Personas) != 1 || res.pack.Personas[0].ID != "doubao" {
			t.Fatalf("expected doubao exported, got %+v", res.pack.Personas)
		}
		if len(res.pack.AppearanceLibraries) == 0 {
			t.Fatalf("expected appearance libraries exported cleanly under MaxOpenConns(1)")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("exportNisooPack deadlocked under MaxOpenConns(1)")
	}
}
