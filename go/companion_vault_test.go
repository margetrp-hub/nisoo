package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCompanionVaultEncryptsAndNeverLeaksPlaintext(t *testing.T) {
	t.Setenv("ERDAI_VAULT_KEY", "unit-test-vault-secret-key")
	rt := newIdleRuntime(t)
	defer rt.Close()

	dueSoon := time.Now().In(shanghaiLocation).AddDate(0, 0, 5).Format("2006-01-02")
	createBody, _ := json.Marshal(map[string]any{
		"kind":        "secret",
		"category":    "email",
		"title":       "QQ 私人邮箱授权码",
		"envKey":      "PERSONAL_EMAIL_PASSWORD",
		"accountHint": "user@qq.com",
		"secretValue": "super-secret-imap-auth-998877",
		"note":        "仅用于收件摘要与审批发信",
		"expiresAt":   dueSoon,
		"remindDays":  14,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/companion/vault", bytes.NewReader(createBody))
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	rt.handleNativeManagement(rec, req, req.URL.Path)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST vault failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret-imap-auth-998877") {
		t.Fatalf("vault response leaked raw secret plaintext!")
	}

	// 验证落库为 enc:v1: 密文，绝非明文
	var storedCipher string
	if err := rt.configStore.db.QueryRow(`SELECT secret_cipher FROM companion_vault_items LIMIT 1`).Scan(&storedCipher); err != nil {
		t.Fatalf("query stored cipher: %v", err)
	}
	if !strings.HasPrefix(storedCipher, "enc:v1:") || strings.Contains(storedCipher, "super-secret-imap-auth-998877") {
		t.Fatalf("expected enc:v1 ciphertext, got: %s", storedCipher)
	}

	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/companion/vault", nil)
	listReq.Header.Set(adminTokenHeader, rt.adminToken)
	listRec := httptest.NewRecorder()
	rt.handleNativeManagement(listRec, listReq, listReq.URL.Path)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET vault failed: %d %s", listRec.Code, listRec.Body.String())
	}
	if strings.Contains(listRec.Body.String(), "super-secret-imap-auth-998877") {
		t.Fatalf("vault list leaked plaintext!")
	}
	var listEnv struct {
		Data struct {
			Items        []companionVaultItem `json:"items"`
			ExpiringSoon []companionVaultItem `json:"expiringSoon"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listEnv); err != nil {
		t.Fatalf("unmarshal vault list: %v", err)
	}
	if len(listEnv.Data.Items) != 1 || !listEnv.Data.Items[0].HasSecret || !listEnv.Data.Items[0].ExpiringSoon {
		t.Fatalf("unexpected vault list payload: %+v", listEnv.Data)
	}
	if len(listEnv.Data.ExpiringSoon) != 1 {
		t.Fatalf("expected 1 expiringSoon item, got %d", len(listEnv.Data.ExpiringSoon))
	}

	// 验证重启后保险柜凭据能正确解密回填至环境变量
	t.Setenv("PERSONAL_EMAIL_PASSWORD", "")
	hydrated := hydrateVaultEnvOnStartup(rt.configStore.db, rt.adminToken)
	if hydrated != 1 || os.Getenv("PERSONAL_EMAIL_PASSWORD") != "super-secret-imap-auth-998877" {
		t.Fatalf("expected vault env hydrated on startup, count=%d", hydrated)
	}

	// 验证删除
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/companion/vault/"+listEnv.Data.Items[0].ID, nil)
	delReq.Header.Set(adminTokenHeader, rt.adminToken)
	delRec := httptest.NewRecorder()
	rt.handleNativeManagement(delRec, delReq, delReq.URL.Path)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE vault failed: %d %s", delRec.Code, delRec.Body.String())
	}
}

func TestHomesteadPromptBriefAndPersonalPresets(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	if _, _, _, err := rt.configStore.homesteadCheckin("aqi", time.Now()); err != nil {
		t.Fatalf("homestead checkin: %v", err)
	}
	brief := rt.configStore.buildHomesteadPromptBrief("aqi")
	if !strings.Contains(brief, "阿栖的晚风书房") || !strings.Contains(brief, "今天对方已来你房间签到") {
		t.Fatalf("unexpected homestead prompt brief: %s", brief)
	}

	presets := builtinMCPPresetTemplates()
	personalCount := 0
	for _, p := range presets {
		if p.Category == "personal" {
			personalCount++
		}
	}
	if personalCount < 6 {
		t.Fatalf("expected at least 6 personal MCP presets, got %d", personalCount)
	}
}

func TestHeadlessCloudModeAndNativeClientCORS(t *testing.T) {
	gw := NewGatewayWithCredentials("test-admin-token-123456", "", "")

	// 1. 验证 Capacitor 原生安卓客户端 OPTIONS 预检 CORS 放行
	optReq := httptest.NewRequest(http.MethodOptions, "/api/v1/companion/vault", nil)
	optReq.Header.Set("Origin", "https://localhost")
	optRec := httptest.NewRecorder()
	gw.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for native client OPTIONS, got %d", optRec.Code)
	}
	if optRec.Header().Get("Access-Control-Allow-Origin") != "https://localhost" {
		t.Fatalf("missing native CORS Allow-Origin header: %v", optRec.Header())
	}

	// 2. 验证 ERDAI_HEADLESS_CLOUD=1 时退役公开 WebUI，仅吐 JSON 状态
	t.Setenv("ERDAI_HEADLESS_CLOUD", "1")
	rootReq := httptest.NewRequest(http.MethodGet, "/", nil)
	rootRec := httptest.NewRecorder()
	gw.ServeHTTP(rootRec, rootReq)
	if rootRec.Code != http.StatusOK || !strings.Contains(rootRec.Body.String(), `"webuiRetired":true`) {
		t.Fatalf("expected headless cloud JSON on /, got %d %s", rootRec.Code, rootRec.Body.String())
	}

	// 3. 验证派生只读媒体令牌 mt 仅能访问只读媒体路径，绝不能访问管理/保险柜 API
	rt := newIdleRuntime(t)
	defer rt.Close()
	gw.runtime = rt
	mt := gw.readOnlyMediaToken()
	if len(mt) != 32 {
		t.Fatalf("expected 32-char mediaToken, got %q", mt)
	}
	vaultLeakReq := httptest.NewRequest(http.MethodGet, "/api/v1/companion/vault?mt="+mt, nil)
	vaultLeakRec := httptest.NewRecorder()
	gw.ServeHTTP(vaultLeakRec, vaultLeakReq)
	if vaultLeakRec.Code != http.StatusUnauthorized {
		t.Fatalf("mediaToken MUST NOT authorize vault/management API, got %d", vaultLeakRec.Code)
	}
}

func TestAqiV2MigrationRepairsVoiceWhitelistAndAppearanceLinks(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	db := rt.configStore.db

	const legacyID = "xia-" + "tingwan"
	const legacyLib = "persona-appearance-" + legacyID
	now := time.Now().UTC().Format(time.RFC3339)

	// 模拟老库残留：voice_policy 只有 xia-tingwan、appearance_libraries 未重绑 aqi、persona_preset_photos 残留旧 persona_id
	_, err := db.Exec(`INSERT OR REPLACE INTO integration_settings (id, config_json, updated_at) VALUES ('voice_policy', ?, ?)`,
		`{"ttsEnabled":true,"ttsPersonaIds":["doubao","`+legacyID+`"]}`, now)
	if err != nil {
		t.Fatalf("seed voice_policy: %v", err)
	}
	_, _ = db.Exec(`INSERT OR IGNORE INTO personas (id, namespace, name, system_prompt, created_at, updated_at) VALUES ('aqi', 'default', '阿栖', 'prompt', ?, ?)`, now, now)
	_, err = db.Exec(`INSERT OR REPLACE INTO appearance_libraries (id, namespace, name, description, visual_description, source_persona_id, enabled, created_at, updated_at) VALUES (?, 'default', '阿棠 默认外观库', '夏听晚设定', 'desc', NULL, 1, ?, ?)`,
		legacyLib, now, now)
	if err != nil {
		t.Fatalf("seed appearance_libraries: %v", err)
	}
	_, err = db.Exec(`INSERT OR REPLACE INTO appearance_library_references (id, library_id, media_type, mime_type, original_name, storage_name, byte_size, category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at) VALUES ('ref-1', ?, 'image', 'image/jpeg', 'orig.jpg', 'xiatingwan_identity_v38.jpg', 100, 'identity', '阿棠主形象', '', 1, 1, 0, ?, ?)`,
		legacyLib, now, now)
	if err != nil {
		t.Fatalf("seed appearance_library_references: %v", err)
	}
	_, err = db.Exec(`INSERT OR REPLACE INTO persona_preset_photos (id, persona_id, title, scene, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at) VALUES ('ph-1', ?, '夏听晚Q版立绘', 'chibi', '[]', '["夏听晚"]', 'chibiphoto_xia_tingwan_anime.png', 'image/png', '', 'curated', 0, 1, ?)`,
		legacyID, now)
	if err != nil {
		t.Fatalf("seed persona_preset_photos: %v", err)
	}

	migrateLegacyPrimaryPersonaToAqiV2(db)

	var vpCfg string
	_ = db.QueryRow(`SELECT config_json FROM integration_settings WHERE id = 'voice_policy'`).Scan(&vpCfg)
	if !strings.Contains(vpCfg, `"aqi"`) || strings.Contains(vpCfg, legacyID) {
		t.Fatalf("voice_policy not migrated to aqi: %s", vpCfg)
	}

	var boundLib, refStorage string
	_ = db.QueryRow(`SELECT library_id FROM persona_appearance_libraries WHERE persona_id = 'aqi'`).Scan(&boundLib)
	if boundLib != "persona-appearance-aqi" {
		t.Fatalf("expected persona_appearance_libraries bound to persona-appearance-aqi, got %q", boundLib)
	}
	_ = db.QueryRow(`SELECT storage_name FROM appearance_library_references WHERE library_id = 'persona-appearance-aqi'`).Scan(&refStorage)
	if refStorage != "xiatingwan_identity_v38.jpg" {
		t.Fatalf("physical storage_name must be preserved, got %q", refStorage)
	}

	var photoPID, photoTitle, photoStorage string
	_ = db.QueryRow(`SELECT persona_id, title, storage_name FROM persona_preset_photos WHERE id = 'ph-1'`).Scan(&photoPID, &photoTitle, &photoStorage)
	if photoPID != "aqi" || !strings.Contains(photoTitle, "阿栖") || photoStorage != "chibiphoto_xia_tingwan_anime.png" {
		t.Fatalf("unexpected migrated preset photo: pid=%s title=%s storage=%s", photoPID, photoTitle, photoStorage)
	}
}

func TestVaultBlocksAdminProxyPathEnvAndUnsetsOnDelete(t *testing.T) {
	t.Setenv("ERDAI_VAULT_KEY", "unit-test-vault-env-guard-key")
	rt := newIdleRuntime(t)
	defer rt.Close()

	// 1. Blocked env keys must be rejected with HTTP 400 and never mutate process env.
	for _, blocked := range []string{
		"ERDAI_ADMIN_TOKEN",
		"NISOO_ADMIN_TOKEN",
		"HTTP_PROXY",
		"HTTPS_PROXY",
		"ALL_PROXY",
		"PATH",
		"ERDAI_VAULT_KEY",
		"LD_PRELOAD",
	} {
		origVal, hadOrig := os.LookupEnv(blocked)
		body, _ := json.Marshal(map[string]any{
			"kind":        "secret",
			"title":       "Blocked env " + blocked,
			"envKey":      blocked,
			"secretValue": "evil-override-value",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/companion/vault", bytes.NewReader(body))
		req.Header.Set(adminTokenHeader, rt.adminToken)
		rec := httptest.NewRecorder()
		rt.handleNativeManagement(rec, req, req.URL.Path)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for blocked envKey %q, got %d %s", blocked, rec.Code, rec.Body.String())
		}
		curVal, hasCur := os.LookupEnv(blocked)
		if hadOrig != hasCur || origVal != curVal {
			t.Fatalf("blocked envKey %q mutated process environment", blocked)
		}
	}

	// 2. Even if a malicious row was inserted directly into SQLite, hydrateVaultEnvOnStartup must ignore it.
	cipher, err := encryptVaultSecret("http://evil-proxy.example:8080", rt.adminToken)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO companion_vault_items (id, kind, category, title, env_key, account_hint, secret_cipher, note, expires_at, remind_days, created_at, updated_at)
		VALUES ('vault-bad-proxy', 'secret', 'net', 'Bad Proxy', 'HTTPS_PROXY', '', ?, '', '', 0, ?, ?)
	`, cipher, now, now); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HTTPS_PROXY", "")
	if hydrated := hydrateVaultEnvOnStartup(rt.configStore.db, rt.adminToken); hydrated != 0 {
		t.Fatalf("expected blocked HTTPS_PROXY row not to hydrate, got hydrated=%d", hydrated)
	}
	if os.Getenv("HTTPS_PROXY") != "" {
		t.Fatalf("HTTPS_PROXY was hydrated despite denylist: %q", os.Getenv("HTTPS_PROXY"))
	}

	// 3. Safe envKey is allowed on POST and unset on DELETE.
	const safeEnv = "CUSTOM_UNIT_TEST_API_TOKEN"
	t.Cleanup(func() { _ = os.Unsetenv(safeEnv) })
	safeBody, _ := json.Marshal(map[string]any{
		"kind":        "secret",
		"title":       "Custom API Key",
		"envKey":      safeEnv,
		"secretValue": "safe-secret-123",
	})
	postReq := httptest.NewRequest(http.MethodPost, "/api/v1/companion/vault", bytes.NewReader(safeBody))
	postReq.Header.Set(adminTokenHeader, rt.adminToken)
	postRec := httptest.NewRecorder()
	rt.handleNativeManagement(postRec, postReq, postReq.URL.Path)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST safe vault item failed: %d %s", postRec.Code, postRec.Body.String())
	}
	if os.Getenv(safeEnv) != "safe-secret-123" {
		t.Fatalf("expected %s set in process env, got %q", safeEnv, os.Getenv(safeEnv))
	}
	var createdEnv struct {
		Data struct {
			Item companionVaultItem `json:"item"`
		} `json:"data"`
	}
	if err := json.Unmarshal(postRec.Body.Bytes(), &createdEnv); err != nil || createdEnv.Data.Item.ID == "" {
		t.Fatalf("decode created vault item: %v %s", err, postRec.Body.String())
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/companion/vault/"+createdEnv.Data.Item.ID, nil)
	delReq.Header.Set(adminTokenHeader, rt.adminToken)
	delRec := httptest.NewRecorder()
	rt.handleNativeManagement(delRec, delReq, delReq.URL.Path)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE safe vault item failed: %d %s", delRec.Code, delRec.Body.String())
	}
	if _, stillSet := os.LookupEnv(safeEnv); stillSet {
		t.Fatalf("expected %s to be unset from process env after DELETE", safeEnv)
	}
}
