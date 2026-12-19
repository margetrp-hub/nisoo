package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseReadyBannerLine(t *testing.T) {
	line := `2026/11/29 INFO ERDAI_DESKTOP_READY:{"ready":true,"adminUrl":"http://127.0.0.1:54321","coreUrl":"http://127.0.0.1:54320","bootPath":"/auth/desktop-boot?token=abc","dataDir":"C:\\ErDai","version":"0.20.0"}`
	info, ok := parseReadyBannerLine(line)
	if !ok {
		t.Fatal("expected valid ready banner to parse")
	}
	if info.AdminURL != "http://127.0.0.1:54321" || info.BootPath != "/auth/desktop-boot?token=abc" {
		t.Fatalf("unexpected parsed info: %+v", info)
	}
	if _, ok := parseReadyBannerLine("random log line"); ok {
		t.Fatal("expected non-banner line to be ignored")
	}
}

func TestBuildKernelProxyRedirectsRootAndStreamsSSE(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/mobile/chat/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: delta\ndata: {\"delta\":\"你好\"}\n\n"))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("proxied:" + r.URL.Path + ":" + r.Host))
		}
	}))
	defer backend.Close()

	proxy, err := buildKernelProxy(kernelReadyInfo{
		Ready:    true,
		AdminURL: backend.URL,
		BootPath: "/auth/desktop-boot?token=xyz&next=/chat?desktop=1",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Unauthenticated root request should redirect to desktop boot endpoint
	reqRoot := httptest.NewRequest(http.MethodGet, "/", nil)
	recRoot := httptest.NewRecorder()
	proxy.ServeHTTP(recRoot, reqRoot)
	if recRoot.Code != http.StatusFound || recRoot.Header().Get("Location") != "/auth/desktop-boot?token=xyz&next=/chat?desktop=1" {
		t.Fatalf("expected desktop-boot redirect, got code=%d loc=%q", recRoot.Code, recRoot.Header().Get("Location"))
	}

	// Authenticated root request proxies cleanly
	reqAuthed := httptest.NewRequest(http.MethodGet, "/", nil)
	reqAuthed.AddCookie(&http.Cookie{Name: "erdai_admin_session", Value: "valid"})
	recAuthed := httptest.NewRecorder()
	proxy.ServeHTTP(recAuthed, reqAuthed)
	if recAuthed.Code != http.StatusOK || !strings.HasPrefix(recAuthed.Body.String(), "proxied:/:") {
		t.Fatalf("expected proxied response, got code=%d body=%q", recAuthed.Code, recAuthed.Body.String())
	}

	// Streaming SSE route passes through
	reqSSE := httptest.NewRequest(http.MethodPost, "/api/v1/mobile/chat/stream", strings.NewReader("{}"))
	recSSE := httptest.NewRecorder()
	proxy.ServeHTTP(recSSE, reqSSE)
	if recSSE.Code != http.StatusOK || !strings.Contains(recSSE.Body.String(), "你好") {
		t.Fatalf("expected SSE body, got %d %q", recSSE.Code, recSSE.Body.String())
	}
}

func TestDIBToPNGDataURI24And32Bit(t *testing.T) {
	t.Parallel()

	// Build minimal 2x2 24-bit bottom-up DIB (row stride padded from 6 -> 8 bytes).
	dib24 := make([]byte, 40+8*2)
	dib24[0] = 40 // biSize
	dib24[4] = 2  // biWidth = 2
	dib24[8] = 2  // biHeight = 2
	dib24[12] = 1 // biPlanes = 1
	dib24[14] = 24
	// Bottom row: Blue, Green
	dib24[40], dib24[41], dib24[42] = 255, 0, 0
	dib24[43], dib24[44], dib24[45] = 0, 255, 0
	// Top row: Red, White
	dib24[48], dib24[49], dib24[50] = 0, 0, 255
	dib24[51], dib24[52], dib24[53] = 255, 255, 255

	uri24, err := dibToPNGDataURI(dib24)
	if err != nil || !strings.HasPrefix(uri24, "data:image/png;base64,") {
		t.Fatalf("24-bit dibToPNGDataURI failed: err=%v uri=%q", err, uri24)
	}

	// Build minimal 1x1 32-bit BGRA DIB.
	dib32 := make([]byte, 40+4)
	dib32[0] = 40
	dib32[4] = 1
	dib32[8] = 1
	dib32[12] = 1
	dib32[14] = 32
	dib32[40], dib32[41], dib32[42], dib32[43] = 10, 20, 200, 255
	uri32, err := dibToPNGDataURI(dib32)
	if err != nil || !strings.HasPrefix(uri32, "data:image/png;base64,") {
		t.Fatalf("32-bit dibToPNGDataURI failed: err=%v uri=%q", err, uri32)
	}
}

func TestDesktopQuietHoursAndRemoteModeConfig(t *testing.T) {
	t.Parallel()

	// Normal daytime check outside midnight-crossing quiet window
	if isQuietTimeNow(timeMustParseClock("12:00"), "23:30", "07:30") {
		t.Fatal("12:00 should not be quiet inside 23:30-07:30")
	}
	if !isQuietTimeNow(timeMustParseClock("23:45"), "23:30", "07:30") {
		t.Fatal("23:45 should be quiet inside 23:30-07:30")
	}
	if !isQuietTimeNow(timeMustParseClock("06:30"), "23:30", "07:30") {
		t.Fatal("06:30 should be quiet inside 23:30-07:30")
	}

	// Remote mode JSON override & local persistence round-trip
	dataDir := t.TempDir()
	if err := os.WriteFile(dataDir+"/desktop-mode.json", []byte(`{"remoteUrl":"https://erdai.example.com/"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := resolveDesktopRemoteURL(dataDir); got != "https://erdai.example.com" {
		t.Fatalf("resolveDesktopRemoteURL = %q", got)
	}

	cfg := loadDesktopModeConfig(dataDir)
	cfg.Mode = "local"
	cfg.QuietHoursEnabled = true
	cfg.QuietStart = "00:00"
	cfg.QuietEnd = "08:00"
	cfg.StartInPetMode = true
	if err := saveDesktopModeConfig(dataDir, cfg); err != nil {
		t.Fatal(err)
	}
	if got := resolveDesktopRemoteURL(dataDir); got != "" {
		t.Fatalf("expected empty remote URL when mode=local, got %q", got)
	}
	reloaded := loadDesktopModeConfig(dataDir)
	if reloaded.RemoteURL != "https://erdai.example.com" || !reloaded.QuietHoursEnabled || reloaded.QuietStart != "00:00" || !reloaded.StartInPetMode {
		t.Fatalf("unexpected reloaded desktop config: %+v", reloaded)
	}
}

func TestProbeRemoteServerAndEmbeddedICO(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"version":"0.22.0"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	ok, ver, msg := probeRemoteServer(srv.URL + "/")
	if !ok || ver != "0.22.0" {
		t.Fatalf("expected remote probe ok=true version=0.22.0, got ok=%v ver=%q msg=%q", ok, ver, msg)
	}
	if badOK, _, _ := probeRemoteServer("ftp://invalid"); badOK {
		t.Fatal("expected ftp scheme probe to fail")
	}

	frame, err := extractBestICOFrame(embeddedTrayIcon)
	if err != nil || len(frame) < 100 {
		t.Fatalf("extractBestICOFrame failed: len=%d err=%v", len(frame), err)
	}
}

func timeMustParseClock(hhmm string) time.Time {
	t, _ := time.ParseInLocation("15:04", hhmm, time.Local)
	return t
}

func TestBootStatusDistinguishesCloudSetupAndStartupFailure(t *testing.T) {
	t.Parallel()
	km := &kernelManager{dataDir: t.TempDir()}
	h := km.handler()
	for _, test := range []struct {
		err     error
		setup   bool
		message string
	}{
		{nil, false, ""},
		{fmt.Errorf("local: %w", errKernelNotFound), true, ""},
		{errors.New("kernel exited"), false, "kernel exited"},
	} {
		km.setError(test.err)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/__desktop/boot-status", nil))
		var status desktopBootStatus
		if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		if status.NeedsRemoteSetup != test.setup || status.Error != test.message || status.Ready || status.Starting {
			t.Fatalf("boot error %v gave %+v", test.err, status)
		}
	}
}

func TestFailedLocalSwitchPreservesRemoteConnection(t *testing.T) {
	dir := t.TempDir()
	// Present but not runnable, regardless of other installations on PATH.
	invalid := filepath.Join(dir, "invalid-kernel.exe")
	if err := os.WriteFile(invalid, []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ERDAI_KERNEL_BIN", invalid)
	t.Setenv("ERDAI_REMOTE_TOKEN", "")
	t.Setenv("ERDAI_REMOTE_URL", "")
	const remote = "https://example.invalid"
	if err := saveDesktopModeConfig(dir, desktopModeConfig{Mode: "remote", RemoteURL: remote}); err != nil {
		t.Fatal(err)
	}
	if err := saveDesktopRemoteToken(dir, "fixture", false); err != nil {
		t.Fatal(err)
	}
	ready := &kernelReadyInfo{Ready: true, AdminURL: remote}
	tr := &http.Transport{}
	km := &kernelManager{dataDir: dir, mode: "remote", remoteURL: remote, remoteConnected: true, authVerified: true, ready: ready, proxyTransport: tr,
		proxy: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })}
	defer km.stop()
	if err := km.applyConnectionMode("local", "https://other.invalid", "", true); err == nil {
		t.Fatal("expected invalid kernel startup to fail")
	}
	if km.mode != "remote" || km.remoteURL != remote || !km.remoteConnected || !km.authVerified || km.ready != ready || km.proxyTransport != tr || km.cmd != nil || km.lastErr != nil {
		t.Fatal("failed switch changed live connection")
	}
	if resolveDesktopRemoteURL(dir) != remote || loadDesktopRemoteToken(dir) != "fixture" {
		t.Fatal("failed switch changed saved connection")
	}
	rec := httptest.NewRecorder()
	km.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatal("remote proxy no longer available")
	}
}

func TestKernelHandlerBootStatusAndLocalSessionInjection(t *testing.T) {
	t.Parallel()

	km := &kernelManager{dataDir: t.TempDir(), mode: "local"}
	h := km.handler()

	// Before kernel starts, "/" should serve splash HTML with boot-status polling and "/?desktop=1" entry.
	recRoot := httptest.NewRecorder()
	h.ServeHTTP(recRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	if recRoot.Code != http.StatusOK || !strings.Contains(recRoot.Body.String(), "/__desktop/boot-status") || !strings.Contains(recRoot.Body.String(), "window.location.replace('/?desktop=1')") {
		t.Fatalf("expected splash HTML before kernel ready, got code=%d bodyLen=%d", recRoot.Code, recRoot.Body.Len())
	}

	// Boot status before start should report ready=false.
	recStatus := httptest.NewRecorder()
	h.ServeHTTP(recStatus, httptest.NewRequest(http.MethodGet, "/__desktop/boot-status", nil))
	var statusPayload struct {
		Ready    bool   `json:"ready"`
		Starting bool   `json:"starting"`
		Error    string `json:"error"`
	}
	if err := json.Unmarshal(recStatus.Body.Bytes(), &statusPayload); err != nil {
		t.Fatal(err)
	}
	if statusPayload.Ready || statusPayload.Error != "" {
		t.Fatalf("unexpected initial status: %+v", statusPayload)
	}

	// On startup error, boot-status exposes error string while "/" still serves splash HTML for retry UI.
	km.setError(errors.New("kernel binary missing"))
	recErrStatus := httptest.NewRecorder()
	h.ServeHTTP(recErrStatus, httptest.NewRequest(http.MethodGet, "/__desktop/boot-status", nil))
	if !strings.Contains(recErrStatus.Body.String(), "kernel binary missing") {
		t.Fatalf("expected boot-status to expose startup error, got %q", recErrStatus.Body.String())
	}

	// Mock backend supporting /auth/desktop-boot cookie issuance, /auth/session, and /chat CSP check.
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/desktop-boot":
			http.SetCookie(w, &http.Cookie{Name: "erdai_admin_session", Value: "sess-token-123", Path: "/"})
			http.Redirect(w, r, "/chat?desktop=1", http.StatusFound)
		case "/auth/session":
			c, err := r.Cookie("erdai_admin_session")
			authed := err == nil && c.Value == "sess-token-123"
			w.Header().Set("Content-Type", "application/json")
			if authed {
				_, _ = w.Write([]byte(`{"data":{"authenticated":true}}`))
			} else {
				_, _ = w.Write([]byte(`{"data":{"authenticated":false}}`))
			}
		case "/", "/chat":
			if r.Header.Get("Accept-Encoding") != "" || r.Header.Get("If-None-Match") != "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'")
			_, _ = w.Write([]byte("<html>chat</html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer backend.Close()

	proxy, err := buildKernelProxy(kernelReadyInfo{
		Ready:    true,
		AdminURL: backend.URL,
		BootPath: "/auth/desktop-boot?token=boot123&next=/chat?desktop=1",
	})
	if err != nil {
		t.Fatal(err)
	}
	km.mu.Lock()
	km.proxy = proxy
	km.lastErr = nil
	km.mu.Unlock()

	// Unauthenticated WebView2 request to /auth/session gets cached session injected automatically.
	recSession := httptest.NewRecorder()
	h.ServeHTTP(recSession, httptest.NewRequest(http.MethodGet, "/auth/session", nil))
	if recSession.Code != http.StatusOK || !strings.Contains(recSession.Body.String(), `"authenticated":true`) {
		t.Fatalf("expected auto-injected desktop session, got code=%d body=%q", recSession.Code, recSession.Body.String())
	}

	// Request to /?desktop=1 serves 200 OK directly (for Wails runtime injection), sets cookie, strips conditional/compression headers, and uses no-store.
	reqRoot := httptest.NewRequest(http.MethodGet, "/?desktop=1", nil)
	reqRoot.Header.Set("Accept-Encoding", "gzip, deflate")
	reqRoot.Header.Set("If-None-Match", `"v1"`)
	recEntry := httptest.NewRecorder()
	h.ServeHTTP(recEntry, reqRoot)
	if recEntry.Code != http.StatusOK ||
		!strings.Contains(recEntry.Header().Get("Content-Security-Policy"), "style-src 'self' 'unsafe-inline'") ||
		recEntry.Header().Get("Cache-Control") != "no-store" ||
		recEntry.Header().Get("ETag") != "" ||
		!strings.Contains(recEntry.Header().Get("Set-Cookie"), "erdai_admin_session=sess-token-123") {
		t.Fatalf("expected proxied /?desktop=1 HTML 200 with session & no-store, got code=%d csp=%q cc=%q etag=%q cookie=%q",
			recEntry.Code, recEntry.Header().Get("Content-Security-Policy"), recEntry.Header().Get("Cache-Control"), recEntry.Header().Get("ETag"), recEntry.Header().Get("Set-Cookie"))
	}
}

func TestProbeRemoteServerPROCapabilitiesAndLegacyFallback(t *testing.T) {
	t.Parallel()

	proSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"ok": true,
				"version": "1.0.3",
				"schemaVersion": 85,
				"edition": "pro",
				"deploymentMode": "server_standalone",
				"proSyncContract": "erdai-pro-sync-v1",
				"capabilities": ["companion_backup", "pro_sync", "sse_events"]
			}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer proSrv.Close()

	res := probeRemoteServerDetailed(proSrv.URL)
	if !res.OK || res.Version != "1.0.3" || res.SchemaVersion != 85 || res.Edition != "pro" ||
		res.DeploymentMode != "server_standalone" || res.ProSyncContract != "erdai-pro-sync-v1" ||
		len(res.Capabilities) != 3 {
		t.Fatalf("unexpected PRO probe result: %+v", res)
	}

	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer legacySrv.Close()

	legacy := probeRemoteServerDetailed(legacySrv.URL)
	if !legacy.OK {
		t.Fatalf("expected legacy /healthz to pass, got %+v", legacy)
	}

	unhealthySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":false}`))
	}))
	defer unhealthySrv.Close()

	unhealthy := probeRemoteServerDetailed(unhealthySrv.URL)
	if unhealthy.OK {
		t.Fatalf("expected ok=false /healthz to fail, got %+v", unhealthy)
	}
}

func TestDesktopModeConfigDeploymentModeRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfg := desktopModeConfig{
		Mode:               deploymentServerDesktopPRO,
		RemoteURL:          "https://pro.erdai.example.com/",
		RemoteEdition:      "pro",
		ProSyncContract:    proSyncContractVersion,
		RemoteCapabilities: []string{"companion_backup", "pro_sync"},
	}
	if err := saveDesktopModeConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	loaded := loadDesktopModeConfig(dir)
	if loaded.Mode != "remote" || loaded.DeploymentMode != deploymentServerDesktopPRO ||
		loaded.RemoteURL != "https://pro.erdai.example.com" || loaded.RemoteEdition != "pro" ||
		loaded.ProSyncContract != proSyncContractVersion || len(loaded.RemoteCapabilities) != 2 {
		t.Fatalf("unexpected round-trip deployment config: %+v", loaded)
	}
}

func TestKernelProxySSEAntiBufferingAndRemoteOfflineFallback(t *testing.T) {
	t.Parallel()

	sseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("ETag", `"bad-sse-etag"`)
		_, _ = w.Write([]byte("data: ok\n\n"))
	}))
	defer sseSrv.Close()

	var healthEvents []bool
	proxy, tr, err := buildKernelProxyWithCallbacks(kernelReadyInfo{
		Ready:    true,
		AdminURL: sseSrv.URL,
	}, func(ok bool, _ string) {
		healthEvents = append(healthEvents, ok)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.CloseIdleConnections()

	recSSE := httptest.NewRecorder()
	proxy.ServeHTTP(recSSE, httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil))
	if recSSE.Header().Get("Cache-Control") != "no-cache, no-transform" ||
		recSSE.Header().Get("X-Accel-Buffering") != "no" ||
		recSSE.Header().Get("ETag") != "" {
		t.Fatalf("unexpected SSE headers: cc=%q xab=%q etag=%q",
			recSSE.Header().Get("Cache-Control"), recSSE.Header().Get("X-Accel-Buffering"), recSSE.Header().Get("ETag"))
	}

	// Client-canceled request returns 499 and must not emit unhealthy callback.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	reqCanceled := httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil).WithContext(canceledCtx)
	recCanceled := httptest.NewRecorder()
	proxy.ServeHTTP(recCanceled, reqCanceled)
	if recCanceled.Code != 499 {
		t.Fatalf("expected 499 on canceled request, got %d", recCanceled.Code)
	}
	for _, ok := range healthEvents {
		if !ok {
			t.Fatal("client-canceled request must not record upstream failure")
		}
	}

	// Dead remote server triggers friendly offline HTML for navigation & remote_unreachable JSON for API.
	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	deadURL := deadSrv.URL
	deadSrv.Close()

	var failRecorded bool
	deadProxy, deadTr, err := buildKernelProxyWithCallbacks(kernelReadyInfo{
		Ready:    true,
		AdminURL: deadURL,
	}, func(ok bool, _ string) {
		if !ok {
			failRecorded = true
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer deadTr.CloseIdleConnections()

	reqHTML := httptest.NewRequest(http.MethodGet, "/?desktop=1", nil)
	reqHTML.Header.Set("Accept", "text/html,application/xhtml+xml")
	recHTML := httptest.NewRecorder()
	deadProxy.ServeHTTP(recHTML, reqHTML)
	if recHTML.Code != http.StatusBadGateway || !strings.Contains(recHTML.Body.String(), "降级为本地独立模式") {
		t.Fatalf("expected offline fallback HTML page, got code=%d body=%q", recHTML.Code, recHTML.Body.String())
	}

	recAPI := httptest.NewRecorder()
	deadProxy.ServeHTTP(recAPI, httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil))
	if recAPI.Code != http.StatusBadGateway || !strings.Contains(recAPI.Body.String(), `"remote_unreachable"`) || !failRecorded {
		t.Fatalf("expected remote_unreachable JSON & health failure, got code=%d body=%q fail=%v", recAPI.Code, recAPI.Body.String(), failRecorded)
	}
}

func TestDIBToPNGDataURIScalesDownOversizedDIB(t *testing.T) {
	t.Parallel()

	width := 1700
	height := 10
	stride := width * 4
	dib := make([]byte, 40+stride*height)
	binary.LittleEndian.PutUint32(dib[0:4], 40)
	binary.LittleEndian.PutUint32(dib[4:8], uint32(width))
	binary.LittleEndian.PutUint32(dib[8:12], uint32(height))
	binary.LittleEndian.PutUint16(dib[12:14], 1)
	binary.LittleEndian.PutUint16(dib[14:16], 32)

	uri, err := dibToPNGDataURI(dib)
	if err != nil {
		t.Fatalf("dibToPNGDataURI oversized failed: %v", err)
	}
	rawB64 := strings.TrimPrefix(uri, "data:image/png;base64,")
	decoded, err := base64.StdEncoding.DecodeString(rawB64)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(decoded))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != defaultDesktopScreenMaxDimension {
		t.Fatalf("expected downscaled DIB width %d, got %d", defaultDesktopScreenMaxDimension, cfg.Width)
	}
}

func TestDesktopRemoteTokenSecretsAndProxyInjection(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	if err := saveDesktopRemoteToken(dataDir, "secret-remote-token-1234567890abcdef", false); err != nil {
		t.Fatalf("saveDesktopRemoteToken failed: %v", err)
	}
	if !hasDesktopRemoteToken(dataDir) || loadDesktopRemoteToken(dataDir) != "secret-remote-token-1234567890abcdef" {
		t.Fatalf("expected persisted remote token in desktop-secrets.json")
	}
	// Ensure desktop-mode.json stays free of remote secrets.
	if err := saveDesktopModeConfig(dataDir, desktopModeConfig{Mode: "remote", RemoteURL: "https://erdai.example.com"}); err != nil {
		t.Fatal(err)
	}
	modeRaw, err := os.ReadFile(dataDir + "/desktop-mode.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(modeRaw), "secret-remote-token") {
		t.Fatalf("desktop-mode.json must never persist secrets: %s", string(modeRaw))
	}

	var loginCalls int
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"version":"1.0.9","edition":"pro"}`))
		case "/auth/login":
			loginCalls++
			var body struct {
				Token string `json:"token"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Token != "secret-remote-token-1234567890abcdef" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "erdai_admin_session", Value: "remote-sess-ok", Path: "/"})
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":{"authenticated":true}}`))
		case "/api/v1/companion/voice-mode":
			if r.Header.Get("X-Erdai-Admin-Token") != "secret-remote-token-1234567890abcdef" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			c, cErr := r.Cookie("erdai_admin_session")
			if cErr != nil || c.Value != "remote-sess-ok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer backend.Close()

	probe := probeRemoteServerWithToken(backend.URL, "")
	if !probe.OK || !probe.AuthRequired || probe.AuthVerified {
		t.Fatalf("expected AuthRequired=true when probing without token, got %+v", probe)
	}

	proxy, tr, err := buildKernelProxyWithCallbacks(kernelReadyInfo{
		Ready:       true,
		AdminURL:    backend.URL,
		RemoteToken: "secret-remote-token-1234567890abcdef",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.CloseIdleConnections()

	rec1 := httptest.NewRecorder()
	proxy.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/api/v1/companion/voice-mode", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 with auto-injected header & session cookie, got %d", rec1.Code)
	}
	rec2 := httptest.NewRecorder()
	proxy.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/v1/companion/voice-mode", nil))
	if rec2.Code != http.StatusOK || loginCalls != 1 {
		t.Fatalf("expected cached remote session reuse (loginCalls=1), got code=%d calls=%d", rec2.Code, loginCalls)
	}

	// Wrong token should trigger loginFailed once and stop spamming /auth/login.
	var badLoginCalls int
	badBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/login" {
			badLoginCalls++
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer badBackend.Close()
	badProxy, badTr, err := buildKernelProxyWithCallbacks(kernelReadyInfo{
		Ready:       true,
		AdminURL:    badBackend.URL,
		RemoteToken: "wrong-token",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer badTr.CloseIdleConnections()
	badProxy.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/companion/voice-mode", nil))
	badProxy.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/companion/voice-mode", nil))
	if badLoginCalls != 1 {
		t.Fatalf("expected bad login to short-circuit after 1 failure, got %d", badLoginCalls)
	}

	// Cold-start /__desktop/connect-remote endpoint connects directly without local kernel binary.
	km := &kernelManager{dataDir: t.TempDir(), mode: "local"}
	h := km.handler()
	connReq := httptest.NewRequest(http.MethodPost, "/__desktop/connect-remote", strings.NewReader(`{"remoteUrl":"`+backend.URL+`","remoteToken":"secret-remote-token-1234567890abcdef"}`))
	connRec := httptest.NewRecorder()
	h.ServeHTTP(connRec, connReq)
	if connRec.Code != http.StatusOK || !strings.Contains(connRec.Body.String(), `"ok":true`) {
		t.Fatalf("expected connect-remote 200 ok, got %d %s", connRec.Code, connRec.Body.String())
	}
	if loadDesktopRemoteToken(km.dataDir) != "secret-remote-token-1234567890abcdef" {
		t.Fatalf("expected connect-remote to persist token")
	}

	// Clear token removes secret file.
	if err := saveDesktopRemoteToken(dataDir, "", true); err != nil {
		t.Fatal(err)
	}
	if hasDesktopRemoteToken(dataDir) {
		t.Fatal("expected clear=true to delete stored remote token")
	}
}

func TestDesktopKernelProxyReplacesStaleCookieAndRefreshes401(t *testing.T) {
	t.Parallel()

	var currentSess atomic.Value
	currentSess.Store("sess-v1")
	var issueCount atomic.Int32

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/desktop-boot":
			n := issueCount.Add(1)
			tok := fmt.Sprintf("sess-v%d", n)
			currentSess.Store(tok)
			http.SetCookie(w, &http.Cookie{Name: "erdai_admin_session", Value: tok, Path: "/"})
			http.Redirect(w, r, "/chat?desktop=1", http.StatusFound)
		case "/", "/chat":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html>chat</html>"))
		case "/api/v1/session":
			themeVal := ""
			if themeCookie, err := r.Cookie("theme"); err == nil {
				themeVal = themeCookie.Value
			}
			c, err := r.Cookie("erdai_admin_session")
			want, _ := currentSess.Load().(string)
			if err != nil || c.Value != want {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"ok":true,"session":%q,"theme":%q}`, c.Value, themeVal)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer backend.Close()

	proxy, tr, err := buildKernelProxyWithCallbacks(kernelReadyInfo{
		Ready:    true,
		AdminURL: backend.URL,
		BootPath: "/auth/desktop-boot?token=boot123&next=/chat?desktop=1",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.CloseIdleConnections()

	// (a) Stale cookie on /chat and /api/v1/session gets replaced while unrelated cookies survive.
	reqChat := httptest.NewRequest(http.MethodGet, "/chat?desktop=1", nil)
	reqChat.AddCookie(&http.Cookie{Name: "erdai_admin_session", Value: "stale-old-cookie"})
	reqChat.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
	recChat := httptest.NewRecorder()
	proxy.ServeHTTP(recChat, reqChat)
	if recChat.Code != http.StatusOK || !strings.Contains(recChat.Header().Get("Set-Cookie"), "erdai_admin_session=sess-v1") {
		t.Fatalf("expected /chat to overwrite stale cookie with sess-v1, got code=%d set-cookie=%q", recChat.Code, recChat.Header().Get("Set-Cookie"))
	}

	reqAPI := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
	reqAPI.AddCookie(&http.Cookie{Name: "erdai_admin_session", Value: "stale-old-cookie"})
	reqAPI.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
	recAPI := httptest.NewRecorder()
	proxy.ServeHTTP(recAPI, reqAPI)
	if recAPI.Code != http.StatusOK || !strings.Contains(recAPI.Body.String(), `"session":"sess-v1"`) || !strings.Contains(recAPI.Body.String(), `"theme":"dark"`) {
		t.Fatalf("expected stale cookie replacement preserving theme cookie, got code=%d body=%q", recAPI.Code, recAPI.Body.String())
	}

	// (b) Backend invalidates sess-v1 -> upstream returns 401 -> proxy refreshes sess-v2 and sends Set-Cookie.
	currentSess.Store("forced-expire")
	req401 := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
	req401.AddCookie(&http.Cookie{Name: "erdai_admin_session", Value: "sess-v1"})
	rec401 := httptest.NewRecorder()
	proxy.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusUnauthorized || !strings.Contains(rec401.Header().Get("Set-Cookie"), "erdai_admin_session=sess-v2") {
		t.Fatalf("expected 401 response to refresh and issue sess-v2 cookie, got code=%d set-cookie=%q", rec401.Code, rec401.Header().Get("Set-Cookie"))
	}

	reqRetry := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
	reqRetry.AddCookie(&http.Cookie{Name: "erdai_admin_session", Value: "sess-v2"})
	recRetry := httptest.NewRecorder()
	proxy.ServeHTTP(recRetry, reqRetry)
	if recRetry.Code != http.StatusOK || !strings.Contains(recRetry.Body.String(), `"session":"sess-v2"`) {
		t.Fatalf("expected follow-up request with sess-v2 to succeed, got code=%d body=%q", recRetry.Code, recRetry.Body.String())
	}
}

func TestDesktopWebviewDir(t *testing.T) {
	data, profile := t.TempDir(), t.TempDir()
	t.Setenv("ERDAI_REMOTE_URL", "")
	fallback := filepath.Join(data, "webview2")
	if got := desktopWebviewDir(data); got != fallback {
		t.Fatalf("legacy profile = %q", got)
	}
	for _, dir := range []string{".", filepath.Join(data, "missing"), filepath.Join(data, "desktop-mode.json"), profile} {
		cfg := desktopModeConfig{Mode: "remote", RemoteURL: "https://example.org", WebviewProfileDir: dir}
		if err := saveDesktopModeConfig(data, cfg); err != nil {
			t.Fatal(err)
		}
		want := fallback
		if dir == profile {
			want = profile
		}
		if got := desktopWebviewDir(data); got != want {
			t.Fatalf("profile %q resolved to %q, want %q", dir, got, want)
		}
		if got := resolveDesktopRemoteURL(data); got != cfg.RemoteURL {
			t.Fatalf("changed cloud settings: %s", got)
		}
	}
}

func TestNativeDesktopLocalBoundary(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boot" {
			http.SetCookie(w, &http.Cookie{Name: "erdai_admin_session", Value: "test"})
			return
		}
		if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" {
			w.WriteHeader(403)
			return
		}
		w.WriteHeader(200)
	}))
	defer backend.Close()
	for _, tc := range []struct {
		boot, addr, forward string
		want                int
	}{{"/boot", "127.0.0.1:8", "", 200}, {"", "", "", 403}, {"/boot", "127.0.0.1:8", "192.0.2.1", 403}, {"/boot", "192.0.2.2:9", "", 403}} {
		proxy, err := buildKernelProxy(kernelReadyInfo{Ready: true, AdminURL: backend.URL, BootPath: tc.boot})
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/api/v1/system/native-assistants", "/api/v1/jobs/workspace"} {
			req := httptest.NewRequest("GET", path, nil)
			req.RemoteAddr = tc.addr
			req.Header.Set("X-Forwarded-For", tc.forward)
			rec := httptest.NewRecorder()
			proxy.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("%+v %d", tc, rec.Code)
			}
		}
	}
}
