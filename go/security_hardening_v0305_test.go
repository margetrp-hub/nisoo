package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var minimalTestPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

func TestSecurityHardeningGlobalHeadersAndSandboxOrigin(t *testing.T) {
	gw := NewGatewayWithCredentials("test-admin-token-0305-abcdefghij", "", "")

	healthReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	healthRec := httptest.NewRecorder()
	gw.ServeHTTP(healthRec, healthReq)
	if healthRec.Code != http.StatusOK {
		t.Fatalf("GET /healthz = %d", healthRec.Code)
	}
	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
		"Permissions-Policy":     "camera=(), geolocation=(), payment=(), usb=()",
	} {
		if got := healthRec.Header().Get(header); got != want {
			t.Fatalf("/healthz header %s = %q, want %q", header, got, want)
		}
	}

	sandboxReq := httptest.NewRequest(http.MethodGet, "/artifact-sandbox", nil)
	sandboxRec := httptest.NewRecorder()
	gw.ServeHTTP(sandboxRec, sandboxReq)
	if sandboxRec.Code != http.StatusOK {
		t.Fatalf("GET /artifact-sandbox = %d", sandboxRec.Code)
	}
	if got := sandboxRec.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("/artifact-sandbox X-Frame-Options = %q, want SAMEORIGIN", got)
	}
	html := sandboxRec.Body.String()
	if !strings.Contains(html, "ev.origin !== window.location.origin") {
		t.Fatalf("sandbox missing strict ev.origin check")
	}
	if !strings.Contains(html, "nisoo-artifact-render") || !strings.Contains(html, `postMessage({ type: "nisoo-sandbox-ready" }, window.location.origin);`) {
		t.Fatalf("sandbox missing nisoo-artifact-render / nisoo-sandbox-ready handshake: %s", html)
	}
	if strings.Contains(html, `postMessage({ type: "nisoo-sandbox-ready" }, "*")`) || strings.Contains(html, `postMessage({ type: "erdai-sandbox-ready" }, "*")`) {
		t.Fatalf("sandbox must not postMessage with wildcard origin: %s", html)
	}
}

func TestSecurityHardeningTrustedForwardedHeadersAndCSRF(t *testing.T) {
	token := "test-admin-token-0305-abcdefghij"
	gw := NewGatewayWithCredentials(token, "", "")

	// 1. Untrusted public RemoteAddr forging X-Forwarded-Host must fail Origin CSRF check.
	forgedReq := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"token":"`+token+`"}`))
	forgedReq.RemoteAddr = "203.0.113.10:1234"
	forgedReq.Host = "erdai.example"
	forgedReq.Header.Set("X-Forwarded-Host", "evil.example")
	forgedReq.Header.Set("Origin", "https://evil.example")
	forgedRec := httptest.NewRecorder()
	gw.ServeHTTP(forgedRec, forgedReq)
	if forgedRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for forged X-Forwarded-Host from public IP, got %d (%s)", forgedRec.Code, forgedRec.Body.String())
	}

	// 2. Untrusted public RemoteAddr forging X-Forwarded-Proto: https must NOT set Secure cookie.
	untrustedLogin := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"token":"`+token+`"}`))
	untrustedLogin.RemoteAddr = "203.0.113.10:1234"
	untrustedLogin.Header.Set("X-Forwarded-Proto", "https")
	untrustedRec := httptest.NewRecorder()
	gw.ServeHTTP(untrustedRec, untrustedLogin)
	if untrustedRec.Code != http.StatusOK {
		t.Fatalf("untrusted login failed: %d %s", untrustedRec.Code, untrustedRec.Body.String())
	}
	cookies := untrustedRec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Secure {
		t.Fatalf("cookie Secure should be false for untrusted proxy header, got %+v", cookies)
	}

	// 3. Trusted private/loopback proxy X-Forwarded-Proto: https SHOULD set Secure cookie.
	trustedLogin := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"token":"`+token+`"}`))
	trustedLogin.RemoteAddr = "172.18.0.5:4321"
	trustedLogin.Header.Set("X-Forwarded-Proto", "https")
	trustedRec := httptest.NewRecorder()
	gw.ServeHTTP(trustedRec, trustedLogin)
	if trustedRec.Code != http.StatusOK {
		t.Fatalf("trusted proxy login failed: %d %s", trustedRec.Code, trustedRec.Body.String())
	}
	trustedCookies := trustedRec.Result().Cookies()
	if len(trustedCookies) == 0 || !trustedCookies[0].Secure {
		t.Fatalf("cookie Secure should be true for trusted private proxy HTTPS, got %+v", trustedCookies)
	}

	// 4. Cross-site Sec-Fetch-Site or Origin on /auth/logout must return 403.
	logoutReq := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	logoutReq.Header.Set("Sec-Fetch-Site", "cross-site")
	logoutRec := httptest.NewRecorder()
	gw.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site /auth/logout, got %d", logoutRec.Code)
	}
}

func TestSecurityHardeningAdminSessionCapAndDesktopBoot(t *testing.T) {
	gw := NewGatewayWithCredentials("test-admin-token-0305-abcdefghij", "", "")

	firstID, err := gw.createAdminSession()
	if err != nil {
		t.Fatal(err)
	}
	gw.sessionMu.Lock()
	gw.adminSessions[firstID] = gw.adminSessions[firstID].Add(-time.Hour)
	gw.sessionMu.Unlock()

	var lastID string
	for i := 0; i < maxAdminSessions+5; i++ {
		sid, err := gw.createAdminSession()
		if err != nil {
			t.Fatal(err)
		}
		lastID = sid
	}
	gw.sessionMu.Lock()
	count := len(gw.adminSessions)
	_, hasFirst := gw.adminSessions[firstID]
	_, hasLast := gw.adminSessions[lastID]
	gw.sessionMu.Unlock()
	if count > maxAdminSessions {
		t.Fatalf("adminSessions exceeded cap: %d > %d", count, maxAdminSessions)
	}
	if hasFirst || !hasLast {
		t.Fatalf("expected oldest session evicted and newest kept (hasFirst=%v hasLast=%v)", hasFirst, hasLast)
	}

	tok := gw.ensureDesktopBootToken()
	remoteBoot := httptest.NewRequest(http.MethodGet, "/auth/desktop-boot?token="+tok+"&next=/chat", nil)
	remoteBoot.RemoteAddr = "203.0.113.9:1234"
	remoteRec := httptest.NewRecorder()
	gw.ServeHTTP(remoteRec, remoteBoot)
	if remoteRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback /auth/desktop-boot, got %d", remoteRec.Code)
	}
	if got := remoteRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("desktop-boot Cache-Control = %q, want no-store", got)
	}

	localBoot := httptest.NewRequest(http.MethodGet, "/auth/desktop-boot?token="+tok+"&next=/chat", nil)
	localBoot.RemoteAddr = "127.0.0.1:54321"
	localRec := httptest.NewRecorder()
	gw.ServeHTTP(localRec, localBoot)
	if localRec.Code != http.StatusFound || localRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("loopback desktop-boot unexpected response: code=%d cache-control=%q", localRec.Code, localRec.Header().Get("Cache-Control"))
	}
}

func TestSecurityHardeningMCPStreamableHTTP(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	if rt.localMCP == nil {
		rt.localMCP = newLocalMCPHub(rt.configStore.db)
	}
	rt.localMCP.bindRuntime(rt)
	gw := &Gateway{
		runtime:    rt,
		adminToken: "admin-secret-token-for-mcp-host-012345",
	}
	t.Setenv("ERDAI_MCP_SERVER_TOKEN", "mcp-token-security-test-0123456789")

	// 1. Cross-origin /mcp request must be rejected with 403.
	badOriginReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	badOriginReq.Host = "127.0.0.1:6282"
	badOriginReq.Header.Set("Authorization", "Bearer mcp-token-security-test-0123456789")
	badOriginReq.Header.Set("Origin", "https://attacker.example")
	badOriginRec := httptest.NewRecorder()
	gw.ServeHTTP(badOriginRec, badOriginReq)
	if badOriginRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin /mcp, got %d (%s)", badOriginRec.Code, badOriginRec.Body.String())
	}

	// 2. Invalid Mcp-Session-Id must be rejected with 400.
	badSIDReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	badSIDReq.Header.Set("Authorization", "Bearer mcp-token-security-test-0123456789")
	badSIDReq.Header.Set("Mcp-Session-Id", "bad/session\tid")
	badSIDRec := httptest.NewRecorder()
	gw.ServeHTTP(badSIDRec, badSIDReq)
	if badSIDRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid Mcp-Session-Id, got %d (%s)", badSIDRec.Code, badSIDRec.Body.String())
	}

	// 3. Batch larger than maxMCPBatchSize must be rejected with 400.
	items := make([]map[string]any, 0, maxMCPBatchSize+1)
	for i := 0; i < maxMCPBatchSize+1; i++ {
		items = append(items, map[string]any{"jsonrpc": "2.0", "id": i + 1, "method": "tools/list"})
	}
	rawBatch, _ := json.Marshal(items)
	batchReq := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(rawBatch))
	batchReq.Header.Set("Authorization", "Bearer mcp-token-security-test-0123456789")
	batchRec := httptest.NewRecorder()
	gw.ServeHTTP(batchRec, batchReq)
	if batchRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized MCP batch, got %d (%s)", batchRec.Code, batchRec.Body.String())
	}
}

func TestSecurityHardeningStickerAndHardenedArtifacts(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	rt.adminToken = "test-admin-token-0305-abcdefghij"
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}

	gw := NewGatewayWithCredentials(rt.adminToken, "", "")
	gw.runtime = rt

	callStickerAPI := func(method, path string, body any) *httptest.ResponseRecorder {
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, reader)
		req.Header.Set(adminTokenHeader, rt.adminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		return rec
	}

	badIDRec := callStickerAPI(http.MethodPost, "/api/v1/stickers", map[string]any{
		"id":      "../escape",
		"dataUri": "data:image/png;base64," + base64.StdEncoding.EncodeToString(minimalTestPNG),
	})
	if badIDRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal sticker id, got %d (%s)", badIDRec.Code, badIDRec.Body.String())
	}

	badStorageRec := callStickerAPI(http.MethodPost, "/api/v1/stickers", map[string]any{
		"id":          "stk-bad-path",
		"storageName": "../secret.png",
	})
	if badStorageRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal storageName, got %d (%s)", badStorageRec.Code, badStorageRec.Body.String())
	}

	okRec := callStickerAPI(http.MethodPost, "/api/v1/stickers", map[string]any{
		"id":        "stk-sec-1",
		"personaId": "gmei",
		"emotion":   "happy",
		"label":     "security-ok",
		"dataUri":   "data:image/png;base64," + base64.StdEncoding.EncodeToString(minimalTestPNG),
	})
	if okRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid sticker, got %d (%s)", okRec.Code, okRec.Body.String())
	}
	expectedDisk := filepath.Join(rt.mediaDir, "stk-sec-1.png")
	if _, err := os.Stat(expectedDisk); err != nil {
		t.Fatalf("expected sticker file on disk (%s): %v", expectedDisk, err)
	}

	delRec := callStickerAPI(http.MethodDelete, "/api/v1/stickers/stk-sec-1", nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on delete, got %d (%s)", delRec.Code, delRec.Body.String())
	}
	if _, err := os.Stat(expectedDisk); !os.IsNotExist(err) {
		t.Fatalf("expected sticker file removed after delete, stat err=%v", err)
	}

	autoRec := callStickerAPI(http.MethodPost, "/api/v1/stickers", map[string]any{
		"personaId": "gmei",
		"emotion":   "happy",
		"label":     "security-auto",
		"dataUri":   "data:image/png;base64," + base64.StdEncoding.EncodeToString(minimalTestPNG),
	})
	if autoRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for auto-id sticker, got %d (%s)", autoRec.Code, autoRec.Body.String())
	}
	var autoPayload struct {
		Data personaStickerRecord `json:"data"`
	}
	if err := json.Unmarshal(autoRec.Body.Bytes(), &autoPayload); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(autoPayload.Data.StorageName, "sticker_") {
		t.Fatalf("expected auto storageName to keep sticker_ prefix, got %q", autoPayload.Data.StorageName)
	}
	autoDisk := filepath.Join(rt.mediaDir, autoPayload.Data.StorageName)
	if _, err := os.Stat(autoDisk); err != nil {
		t.Fatalf("expected auto sticker file on disk (%s): %v", autoDisk, err)
	}
	delAutoRec := callStickerAPI(http.MethodDelete, "/api/v1/stickers/"+autoPayload.Data.ID, nil)
	if delAutoRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting auto sticker, got %d", delAutoRec.Code)
	}
	if _, err := os.Stat(autoDisk); !os.IsNotExist(err) {
		t.Fatalf("expected auto sticker file removed after delete, stat err=%v", err)
	}

	mediaCheckPy, err := os.ReadFile(filepath.Join("..", "media-check", "server.py"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mediaCheckPy), `"-xerror"`) || !strings.Contains(string(mediaCheckPy), `"-protocol_whitelist"`) {
		t.Fatalf("media-check/server.py missing hardened ffmpeg flags")
	}

	composeRaw, err := os.ReadFile(filepath.Join("..", "compose.production.yml"))
	if err != nil {
		t.Fatal(err)
	}
	composeText := string(composeRaw)
	if !strings.Contains(composeText, "read_only: true") || !strings.Contains(composeText, "- ALL") {
		t.Fatalf("compose.production.yml missing hardened read_only / cap_drop directives")
	}
}

func TestOverviewPendingKnowledgeCountAndRetentionPrune(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = "test-admin-token-0305-abcdefghij"

	now := time.Now().UTC()
	ts90d := now.Add(-90 * 24 * time.Hour).Format(time.RFC3339Nano)
	ts40d := now.Add(-40 * 24 * time.Hour).Format(time.RFC3339Nano)
	ts5d := now.Add(-5 * 24 * time.Hour).Format(time.RFC3339Nano)

	for _, seed := range []struct {
		id, status, created, reviewed string
	}{
		{"cand-pending", "pending", ts90d, ""},
		{"cand-old-rejected", "rejected", ts40d, ts40d},
		{"cand-recent-approved", "approved", ts5d, ts5d},
	} {
		var reviewed any
		if seed.reviewed != "" {
			reviewed = seed.reviewed
		}
		if _, err := rt.configStore.db.Exec(
			`INSERT INTO knowledge_candidates (id, status, title, content, source_uri, tags_json, created_at, reviewed_at) VALUES (?, ?, ?, ?, '', '[]', ?, ?)`,
			seed.id, seed.status, seed.id, "content", seed.created, reviewed,
		); err != nil {
			t.Fatalf("insert candidate %s: %v", seed.id, err)
		}
	}

	gw := NewGatewayWithCredentials(rt.adminToken, "", "")
	gw.runtime = rt

	overviewCount := func() int64 {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil)
		req.Header.Set(adminTokenHeader, rt.adminToken)
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/overview = %d (%s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data struct {
				Counts map[string]int64 `json:"counts"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Data.Counts["knowledge_candidates"]
	}

	if got := overviewCount(); got != 1 {
		t.Fatalf("overview pending knowledge_candidates = %d, want 1", got)
	}

	pruned, err := rt.pruneHistoricalRuntimeTables(context.Background(), now)
	if err != nil {
		t.Fatalf("pruneHistoricalRuntimeTables failed: %v", err)
	}
	if pruned["knowledge_candidates"] == 0 {
		// Startup retention loop may have pruned cand-old-rejected right before our direct call;
		// verify it is gone, then insert a fresh expired row after initial startup prune is quiescent.
		var staleLeft int
		_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM knowledge_candidates WHERE id = 'cand-old-rejected'`).Scan(&staleLeft)
		if staleLeft != 0 {
			t.Fatalf("expected cand-old-rejected to be pruned, still found %d", staleLeft)
		}
		if _, err := rt.configStore.db.Exec(
			`INSERT INTO knowledge_candidates (id, status, title, content, source_uri, tags_json, created_at, reviewed_at) VALUES ('cand-old-rejected-2', 'rejected', 'old2', 'content', '', '[]', ?, ?)`,
			ts40d, ts40d,
		); err != nil {
			t.Fatal(err)
		}
		pruned, err = rt.pruneHistoricalRuntimeTables(context.Background(), now)
		if err != nil {
			t.Fatalf("second pruneHistoricalRuntimeTables failed: %v", err)
		}
	}
	if pruned["knowledge_candidates"] != 1 {
		t.Fatalf("expected 1 stale reviewed candidate pruned, got %+v", pruned)
	}

	var remaining int
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM knowledge_candidates`).Scan(&remaining)
	if remaining != 2 {
		t.Fatalf("expected 2 remaining candidates (pending + recent), got %d", remaining)
	}
	if got := overviewCount(); got != 1 {
		t.Fatalf("overview pending knowledge_candidates after prune = %d, want 1", got)
	}
}
