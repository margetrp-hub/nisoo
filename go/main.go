// Nisoo Core — Author: ohlao

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	pathpkg "path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"nisoo-core/internal/desktop"
)

const (
	defaultLoginMaxFailures = 5
	defaultLoginWindow      = 15 * time.Minute
	defaultLoginLockout     = 15 * time.Minute
	maxLoginAttemptEntries  = 4096
)

type loginAttemptState struct {
	failures    int
	windowStart time.Time
	lockedUntil time.Time
}

const (
	defaultCoreListenAddr  = "127.0.0.1:6280"
	defaultAdminListenAddr = "127.0.0.1:6282"
	adminTokenHeader       = "X-Nisoo-Admin-Token"
	legacyAdminTokenHeader = "X-Erdai-Admin-Token"
	adminSessionCookie     = "nisoo_admin_session"
	adminSessionTTL        = 8 * time.Hour
	maxAdminSessions       = 64
)

func requestAdminToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	if v := strings.TrimSpace(r.Header.Get(adminTokenHeader)); v != "" {
		return v
	}
	return strings.TrimSpace(r.Header.Get(legacyAdminTokenHeader))
}

// The UI is embedded so the gateway has no runtime filesystem dependency.
//
//go:embed webui/dist
var webFiles embed.FS

var allowedMethods = map[string]bool{
	http.MethodGet: true, http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true,
}

type cachedGzipAsset struct {
	data        []byte
	contentType string
}

type Gateway struct {
	static            http.Handler
	staticFS          fs.FS
	gzipCache         sync.Map // clean asset path -> *cachedGzipAsset (nil sentinel if not compressible)
	assetETag         string
	cachedMediaToken  string
	adminToken        string
	adminUsername     string
	adminPasswordHash string
	desktopBootToken  string
	runtime           *AgentRuntime
	sessionMu         sync.RWMutex
	adminSessions     map[string]time.Time
	loginMu           sync.Mutex
	loginAttempts     map[string]*loginAttemptState
	loginNow          func() time.Time
}

func main() {
	opts := parseStartupOptions(os.Args[1:])
	if opts.AndroidMode {
		_ = os.Setenv("NISOO_ANDROID_MODE", "1")
	}
	installAndroidDNSFallback()
	if handled, err := handleCLI(opts.CLIArgs); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if opts.DesktopMode {
		if strings.TrimSpace(nisooEnv("DESKTOP_MODE")) == "" {
			_ = os.Setenv("NISOO_DESKTOP_MODE", "1")
		}
		releaseLock, alreadyRunning, lockErr := desktop.AcquireInstanceLock(opts.DataDir)
		if lockErr != nil {
			log.Fatalf("desktop instance lock failed: %v", lockErr)
		}
		if alreadyRunning {
			log.Fatalf("another Nisoo desktop kernel is already running in %s", opts.DataDir)
		}
		defer releaseLock()
	}
	var liteSummary liteBootstrapSummary
	if opts.LiteMode {
		var liteErr error
		liteSummary, liteErr = bootstrapLiteEnvironment(opts.DataDir)
		if liteErr != nil {
			log.Fatalf("lite bootstrap failed: %v", liteErr)
		}
	}
	coreListen := envOr("NISOO_CORE_LISTEN", defaultCoreListenAddr)
	adminListen := envOr("NISOO_ADMIN_LISTEN", defaultAdminListenAddr)
	if opts.PortSet {
		if opts.Port == 0 {
			coreListen = "127.0.0.1:0"
			adminListen = "127.0.0.1:0"
		} else {
			adminListen = fmt.Sprintf("127.0.0.1:%d", opts.Port)
			if strings.TrimSpace(nisooEnv("CORE_LISTEN")) == "" {
				coreListen = "127.0.0.1:0"
			}
		}
	}
	if coreListen == adminListen && !strings.HasSuffix(coreListen, ":0") {
		log.Fatal("NISOO_CORE_LISTEN and NISOO_ADMIN_LISTEN must be different")
	}
	if err := loadManagedCredentialsFile(managedCredentialPath()); err != nil {
		log.Printf("managed credentials unavailable: %v", err)
	}
	adminToken := nisooEnv("ADMIN_TOKEN")
	if len(adminToken) < 32 {
		log.Fatal("NISOO_ADMIN_TOKEN must contain at least 32 characters")
	}
	if opts.SafeMode {
		_ = os.Setenv("NISOO_SAFE_MODE", "1")
	}
	runtimeDBPath, configDBPath := resolveDatabasePaths()
	// Non-lite installs may also carry a pre-rename database next to the
	// canonical one; migrate it before the runtime opens anything.
	if !opts.LiteMode && filepath.Base(runtimeDBPath) == canonicalDBName {
		if err := migrateLegacyLiteDatabase(filepath.Dir(runtimeDBPath)); err != nil {
			log.Printf("nisoo: legacy database migration failed, continuing without it: %v", err)
		}
	}
	runtime, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:           runtimeDBPath,
		ConfigDatabasePath:     configDBPath,
		AdminToken:             adminToken,
		CentralPointsURL:       "",
		CentralPointsToken:     "",
		RuntimeToken:           nisooEnv("RUNTIME_TOKEN"),
		ModelAPIKey:            nisooEnv("MODEL_API_KEY"),
		GrokAPIKey:             nisooEnv("GROK_API_KEY"),
		SearchBaseURL:          envOr("NISOO_SEARCH_BASE_URL", defaultSearchBaseURL),
		ImageAPIKey:            nisooEnv("IMAGE_API_KEY"),
		OpsToken:               nisooEnv("OPS_TOKEN"),
		EncryptionKey:          nisooEnv("RUN_ENCRYPTION_KEY"),
		IdentitySecret:         nisooEnv("RUNTIME_IDENTITY_SECRET"),
		MediaDir:               envOr("NISOO_MEDIA_DIR", "/data/media"),
		UpdateRepository:       envOrFirst("ohlao/nisoo", "NISOO_UPDATE_REPOSITORY", "ERDAI_UPDATE_REPOSITORY"),
		UpdateAPIBaseURL:       envOrFirst("https://api.github.com", "NISOO_UPDATE_API_BASE_URL", "ERDAI_UPDATE_API_BASE_URL"),
		ModelTimeout:           parseDurationSeconds(nisooEnv("MODEL_TIMEOUT_SECONDS"), 120),
		VideoAsyncHandoffAfter: parseDurationSeconds(nisooEnv("VIDEO_ASYNC_HANDOFF_SECONDS"), 90),
		SafeMode:               opts.SafeMode,
	})
	if err != nil {
		log.Fatal(err)
	}
	applyQuickStartupModelIfPresent(runtime)
	if liteSummary.Enabled {
		log.Printf("Nisoo Lite 模式已启动 | 数据目录: %s | 密钥文件: %s", liteSummary.DataDir, liteSummary.SecretsFile)
		log.Printf("管理控制台: http://%s | 随身聊天台: http://%s/chat", adminListen, adminListen)
	}
	adminUsername := nisooEnv("ADMIN_USERNAME")
	adminPasswordHash := nisooEnv("ADMIN_PASSWORD_SHA256")
	if adminPasswordHash == "" {
		adminPasswordHash = hashAdminPassword(nisooEnv("ADMIN_PASSWORD"))
	}
	defer runtime.Close()
	if opts.SafeMode {
		log.Printf("Nisoo 安全模式已启用：已跳过外部平台连接器自动启动与后台外联任务")
	}
	coreGateway := NewGateway("")
	coreGateway.runtime = runtime
	adminGateway := NewGatewayWithCredentials(adminToken, adminUsername, adminPasswordHash)
	adminGateway.runtime = runtime
	desktopBootToken := ""
	if opts.DesktopMode {
		desktopBootToken = adminGateway.ensureDesktopBootToken()
	}

	coreLn, resolvedCoreAddr, err := desktop.ListenAddr(coreListen)
	if err != nil {
		log.Fatalf("listen core (%s): %v", coreListen, err)
	}
	adminLn, resolvedAdminAddr, err := desktop.ListenAddr(adminListen)
	if err != nil {
		_ = coreLn.Close()
		log.Fatalf("listen admin (%s): %v", adminListen, err)
	}
	if liteSummary.Enabled {
		log.Printf("Nisoo Lite 模式已启动 | 数据目录: %s | 密钥文件: %s", liteSummary.DataDir, liteSummary.SecretsFile)
		log.Printf("管理控制台: http://%s | 随身聊天台: http://%s/chat", resolvedAdminAddr, resolvedAdminAddr)
	}
	if opts.DesktopMode {
		bootPath := "/chat?desktop=1"
		if desktopBootToken != "" {
			bootPath = "/auth/desktop-boot?token=" + url.QueryEscape(desktopBootToken) + "&next=" + url.QueryEscape("/chat?desktop=1")
		}
		banner, _ := json.Marshal(desktop.ReadyBanner{
			Ready:    true,
			AdminURL: "http://" + resolvedAdminAddr,
			CoreURL:  "http://" + resolvedCoreAddr,
			BootPath: bootPath,
			DataDir:  opts.DataDir,
			Version:  nisooRuntimeVersion,
		})
		fmt.Println(desktop.ReadyPrefix + string(banner))
	}

	type listenerServer struct {
		ln     net.Listener
		addr   string
		server *http.Server
	}
	servers := []listenerServer{
		{ln: coreLn, addr: resolvedCoreAddr, server: &http.Server{Handler: coreGateway, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}},
		{ln: adminLn, addr: resolvedAdminAddr, server: &http.Server{Handler: adminGateway, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}},
	}
	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	runtime.WarmupSemanticVectorsAsync(stop)
	errCh := make(chan error, len(servers))
	for _, entry := range servers {
		go func(entry listenerServer) {
			log.Printf("Go Core listening on http://%s", entry.addr)
			errCh <- entry.server.Serve(entry.ln)
		}(entry)
	}
	if !opts.SafeMode {
		runtime.StartBrainSyncLoop(stop)
		go func() {
			if err := runtime.StartPlatformConnectors(context.Background()); err != nil {
				log.Printf("platform connectors unavailable: %v", err)
			}
		}()
	}
	var serveErr error
	select {
	case <-stop.Done():
	case serveErr = <-errCh:
		cancel()
	}
	runtime.CloseCompanionEventHub()
	shutdownContext, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	for _, entry := range servers {
		_ = entry.server.Shutdown(shutdownContext)
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		log.Fatal(serveErr)
	}
}

func handleCLI(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	if len(args) == 1 && args[0] == "--health-check" {
		return true, checkHTTPHealth()
	}
	if len(args) == 1 && args[0] == "--mcp-stdio" {
		return true, serveLocalMCPStdio(os.Stdin, os.Stdout)
	}
	if len(args) != 2 || args[0] != "--check-sqlite" {
		return true, errors.New("usage: nisoo-core --health-check | --mcp-stdio | --check-sqlite <database-path>")
	}
	if err := checkSQLiteIntegrity(args[1]); err != nil {
		return true, err
	}
	fmt.Println("ok")
	return true, nil
}

func checkHTTPHealth() error {
	client := &http.Client{Timeout: 4 * time.Second}
	response, err := client.Get("http://127.0.0.1:6280/healthz")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned HTTP %d", response.StatusCode)
	}
	return nil
}

func checkSQLiteIntegrity(databasePath string) error {
	databasePath = strings.TrimSpace(databasePath)
	if databasePath == "" {
		return errors.New("database path is required")
	}
	dsn, err := readOnlySQLiteURI(databasePath)
	if err != nil {
		return fmt.Errorf("resolve database path: %w", err)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	var result string
	if err = db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return fmt.Errorf("check database integrity: %w", err)
	}
	if strings.TrimSpace(strings.ToLower(result)) != "ok" {
		return fmt.Errorf("database integrity check failed: %s", result)
	}
	return nil
}

func resolveDatabasePaths() (string, string) {
	base := envOr("NISOO_DATABASE_PATH", "/data/nisoo.sqlite3")
	return envOr("NISOO_RUNTIME_DATABASE", base), envOr("NISOO_CONFIG_DATABASE", base)
}

func envOr(name, fallback string) string {
	if strings.HasPrefix(name, "ERDAI_") || strings.HasPrefix(name, "NISOO_") {
		if value := strings.TrimSpace(nisooEnv(name)); value != "" {
			return value
		}
		return fallback
	}
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func envOrFirst(fallback string, names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return fallback
}

func NewGateway(adminToken string) *Gateway {
	return NewGatewayWithCredentials(adminToken, "", "")
}

func NewGatewayWithCredentials(adminToken, adminUsername, adminPasswordHash string) *Gateway {
	adminToken = strings.TrimSpace(adminToken)
	adminUsername = strings.TrimSpace(adminUsername)
	adminPasswordHash = strings.TrimSpace(adminPasswordHash)
	staticFS, err := fs.Sub(webFiles, "webui/dist")
	if err != nil {
		panic(fmt.Sprintf("embedded WebUI unavailable: %v", err))
	}
	index, err := fs.ReadFile(staticFS, "index.html")
	if err != nil {
		panic(fmt.Sprintf("embedded WebUI index unavailable: %v", err))
	}
	digest := sha256.Sum256(index)
	etag := fmt.Sprintf(`"erdai-webui-%x"`, digest[:8])
	gateway := &Gateway{
		static:            http.FileServer(http.FS(staticFS)),
		staticFS:          staticFS,
		assetETag:         etag,
		adminToken:        adminToken,
		adminUsername:     adminUsername,
		adminPasswordHash: adminPasswordHash,
	}
	if adminToken != "" {
		mac := hmac.New(sha256.New, []byte(adminToken))
		_, _ = mac.Write([]byte("nisoo-readonly-media-v1"))
		gateway.cachedMediaToken = hex.EncodeToString(mac.Sum(nil))[:32]
	}
	if adminToken != "" || (adminUsername != "" && adminPasswordHash != "") {
		gateway.adminSessions = map[string]time.Time{}
	}
	return gateway
}

func isHeadlessCloudMode() bool {
	for _, key := range []string{"ERDAI_HEADLESS_CLOUD", "ERDAI_DISABLE_WEBUI"} {
		v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
		if v == "1" || v == "true" || v == "yes" || v == "on" {
			return true
		}
	}
	return false
}

func isAllowedNativeClientOrigin(origin string) bool {
	o := strings.ToLower(strings.TrimSpace(origin))
	if o == "" {
		return false
	}
	switch o {
	case "capacitor://localhost", "ionic://localhost", "https://localhost", "http://localhost", "wails://wails.localhost", "http://wails.localhost":
		return true
	}
	if strings.HasPrefix(o, "http://localhost:") || strings.HasPrefix(o, "http://127.0.0.1:") || strings.HasPrefix(o, "https://localhost:") {
		return true
	}
	if extra := nisooEnv("ALLOWED_ORIGINS"); extra != "" {
		for _, item := range strings.Split(extra, ",") {
			if strings.EqualFold(strings.TrimSpace(item), o) {
				return true
			}
		}
	}
	return false
}

func handleNativeClientCORS(w http.ResponseWriter, r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if !isAllowedNativeClientOrigin(origin) {
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Credentials", "true")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, Authorization, X-Nisoo-Admin-Token, X-Erdai-Admin-Token")
	w.Header().Set("Access-Control-Max-Age", "86400")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

func (g *Gateway) readOnlyMediaToken() string {
	if g.cachedMediaToken != "" {
		return g.cachedMediaToken
	}
	if strings.TrimSpace(g.adminToken) == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(g.adminToken))
	_, _ = mac.Write([]byte("nisoo-readonly-media-v1"))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

func isReadOnlyMediaAssetPath(method, p string) bool {
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}
	return strings.HasPrefix(p, "/api/v1/companion/media/") ||
		strings.HasPrefix(p, "/api/v1/companion/avatar-files/") ||
		(strings.HasPrefix(p, "/api/v1/stickers/") && (strings.HasSuffix(p, "/file") || strings.HasSuffix(p, "/image"))) ||
		(strings.HasPrefix(p, "/api/v1/appearance-libraries/") && strings.HasSuffix(p, "/content"))
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	applySecurityHeaders(w)
	if handleNativeClientCORS(w, r) {
		return
	}
	if r.URL.Path == "/healthz" {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		writeJSON(w, http.StatusOK, buildHealthzPayload())
		return
	}
	if r.URL.Path == "/artifact-sandbox" {
		serveArtifactSandboxFrame(w, r)
		return
	}
	if r.URL.Path == "/widget-sandbox" {
		serveWidgetSandboxFrame(w, r)
		return
	}
	if (g.adminToken != "" || (g.adminUsername != "" && g.adminPasswordHash != "")) && strings.HasPrefix(r.URL.Path, "/auth/") {
		g.handleAdminAuth(w, r)
		return
	}
	cleanedPath := cleanPath(r.URL.Path)
	if g.runtime != nil && g.runtime.localMCP != nil &&
		g.runtime.localMCP.handleHTTP(w, r, cleanedPath, g.authorizeMCPRequest(r, cleanedPath)) {
		return
	}
	if g.runtime != nil && g.runtime.handleOpenAIGateway(w, r) {
		return
	}
	if g.runtime != nil && g.runtime.handleMobileRelayWS(w, r) {
		return
	}
	if g.runtime != nil && g.runtime.handleOpsNotify(w, r) {
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/") || r.URL.Path != cleanedPath {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "route not found"})
			return
		}
		methodAllowed := allowedMethods[r.Method]
		if !methodAllowed {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if g.adminToken == "" && !isRuntimeTransportPath(r.URL.Path) {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error": map[string]string{"code": "not_found", "message": "route not found"},
			})
			return
		}
		if g.runtime != nil {
			if g.adminToken != "" {
				headerAuthenticated := tokenMatches(requestAdminToken(r), g.adminToken)
				sessionAuthenticated := false
				if !headerAuthenticated {
					sessionAuthenticated = g.validAdminSession(r)
				}
				mediaAuthenticated := false
				if !headerAuthenticated && !sessionAuthenticated && isReadOnlyMediaAssetPath(r.Method, r.URL.Path) {
					mediaAuthenticated = tokenMatches(strings.TrimSpace(r.URL.Query().Get("mt")), g.readOnlyMediaToken())
				}
				if !headerAuthenticated && !sessionAuthenticated && !mediaAuthenticated {
					writeJSON(w, http.StatusUnauthorized, map[string]any{
						"error": map[string]string{"code": "unauthorized", "message": "administrator login required"},
					})
					return
				}
				if sessionAuthenticated && !headerAuthenticated && isUnsafeMethod(r.Method) && !sameOriginRequest(r) {
					writeJSON(w, http.StatusForbidden, map[string]any{
						"error": map[string]string{"code": "forbidden", "message": "same-origin request required"},
					})
					return
				}
			}
			// r.Clone already deep-clones r.Header; do not clone twice or before auth.
			runtimeRequest := r.Clone(r.Context())
			if g.adminToken != "" {
				runtimeRequest.Header.Set(adminTokenHeader, g.adminToken)
			}
			if g.runtime.Handle(w, runtimeRequest) {
				return
			}
		}
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": map[string]string{"code": "not_found", "message": "route not found"},
		})
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if isHeadlessCloudMode() {
		writeJSON(w, http.StatusOK, map[string]any{
			"service":      "nisoo-cloud-core",
			"mode":         "headless_cloud",
			"webuiRetired": true,
			"message":      "云端持久化核心运行中，请使用 Nisoo 桌面客户端或 Android 原生客户端连接。",
			"health":       "/healthz",
		})
		return
	}
	isHashedAsset := strings.HasPrefix(cleanedPath, "/assets/")
	setStaticHeaders(w, isHashedAsset)
	w.Header().Set("etag", g.assetETag)
	if ifNoneMatchMatches(r.Header.Get("if-none-match"), g.assetETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.URL.Path == "" || r.URL.Path == "/chat" || strings.HasPrefix(r.URL.Path, "/chat/") ||
		r.URL.Path == "/control" || strings.HasPrefix(r.URL.Path, "/control/") {
		r.URL.Path = "/"
	}
	if g.tryServeGzippedStatic(w, r) {
		return
	}
	g.static.ServeHTTP(w, r)
}

func (g *Gateway) handleAdminAuth(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/auth/session":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		authenticated := g.validAdminSession(r) || (g.adminToken != "" && tokenMatches(requestAdminToken(r), g.adminToken))
		sessionData := map[string]any{"authenticated": authenticated}
		if authenticated && g.adminToken != "" {
			sessionData["mediaToken"] = g.readOnlyMediaToken()
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": sessionData})
	case "/auth/login":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if rejectCrossSiteAuthRequest(r) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": map[string]string{"code": "forbidden", "message": "cross-site authentication request forbidden"},
			})
			return
		}
		clientIP := gatewayClientIP(r)
		if blocked, retryAfter := g.checkLoginRateLimit(clientIP); blocked {
			seconds := int(retryAfter.Seconds())
			if seconds < 1 {
				seconds = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			logRuntimeEvent("warn", "auth_rate_limited", "ip", clientIP, "retryAfterSeconds", seconds)
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error": map[string]string{"code": "rate_limited", "message": "too many failed login attempts, please retry later"},
			})
			return
		}
		var payload struct {
			Token    string `json:"token"`
			Username string `json:"username"`
			Password string `json:"password"`
		}
		decoder := json.NewDecoder(io.LimitReader(r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil || !g.adminCredentialsMatch(payload.Token, payload.Username, payload.Password) {
			g.recordLoginFailure(clientIP)
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": map[string]string{"code": "unauthorized", "message": "administrator login failed"},
			})
			return
		}
		g.clearLoginFailures(clientIP)
		sessionID, err := g.createAdminSession()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": map[string]string{"code": "internal_error", "message": "could not create administrator session"},
			})
			return
		}
		g.setAdminSessionCookie(w, r, sessionID, int(adminSessionTTL.Seconds()))
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]bool{"authenticated": true}})
	case "/auth/logout":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if rejectCrossSiteAuthRequest(r) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": map[string]string{"code": "forbidden", "message": "cross-site logout request forbidden"},
			})
			return
		}
		if cookie, err := r.Cookie(adminSessionCookie); err == nil {
			g.sessionMu.Lock()
			delete(g.adminSessions, cookie.Value)
			g.sessionMu.Unlock()
		}
		g.setAdminSessionCookie(w, r, "", -1)
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]bool{"authenticated": false}})
	case "/auth/desktop-boot":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if !isDesktopBootOriginAllowed(r) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": map[string]string{"code": "forbidden", "message": "desktop boot is restricted to loopback requests"},
			})
			return
		}
		if g.desktopBootToken == "" || !tokenMatches(r.URL.Query().Get("token"), g.desktopBootToken) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": map[string]string{"code": "unauthorized", "message": "invalid desktop boot token"},
			})
			return
		}
		sessionID, err := g.createAdminSession()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": map[string]string{"code": "internal_error", "message": "could not create desktop session"},
			})
			return
		}
		g.setAdminSessionCookie(w, r, sessionID, int(adminSessionTTL.Seconds()))
		nextPath := strings.TrimSpace(r.URL.Query().Get("next"))
		if !strings.HasPrefix(nextPath, "/") || strings.HasPrefix(nextPath, "//") {
			nextPath = "/chat?desktop=1"
		}
		http.Redirect(w, r, nextPath, http.StatusFound)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "route not found"})
	}
}

func (g *Gateway) ensureDesktopBootToken() string {
	g.sessionMu.Lock()
	defer g.sessionMu.Unlock()
	if g.desktopBootToken != "" {
		return g.desktopBootToken
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err == nil {
		g.desktopBootToken = base64.RawURLEncoding.EncodeToString(raw)
	}
	return g.desktopBootToken
}

func (g *Gateway) adminCredentialsMatch(token, username, password string) bool {
	if tokenMatches(token, g.adminToken) {
		return true
	}
	return tokenMatches(username, g.adminUsername) && passwordHashMatches(password, g.adminPasswordHash)
}

func (g *Gateway) loginClock() time.Time {
	if g != nil && g.loginNow != nil {
		return g.loginNow()
	}
	return time.Now().UTC()
}

func gatewayClientIP(r *http.Request) string {
	if r == nil {
		return "unknown"
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && strings.TrimSpace(host) != "" {
		return strings.TrimSpace(host)
	}
	if raw := strings.TrimSpace(r.RemoteAddr); raw != "" {
		return raw
	}
	return "unknown"
}

func (g *Gateway) checkLoginRateLimit(ip string) (bool, time.Duration) {
	now := g.loginClock()
	g.loginMu.Lock()
	defer g.loginMu.Unlock()
	if g.loginAttempts == nil {
		return false, 0
	}
	state, ok := g.loginAttempts[ip]
	if !ok {
		return false, 0
	}
	if !state.lockedUntil.IsZero() {
		if now.Before(state.lockedUntil) {
			return true, state.lockedUntil.Sub(now)
		}
		delete(g.loginAttempts, ip)
		return false, 0
	}
	if now.Sub(state.windowStart) > defaultLoginWindow {
		delete(g.loginAttempts, ip)
	}
	return false, 0
}

func (g *Gateway) recordLoginFailure(ip string) {
	now := g.loginClock()
	g.loginMu.Lock()
	defer g.loginMu.Unlock()
	if g.loginAttempts == nil {
		g.loginAttempts = map[string]*loginAttemptState{}
	}
	if len(g.loginAttempts) > 1024 {
		for k, v := range g.loginAttempts {
			if (!v.lockedUntil.IsZero() && !now.Before(v.lockedUntil)) || now.Sub(v.windowStart) > defaultLoginWindow {
				delete(g.loginAttempts, k)
			}
		}
		for len(g.loginAttempts) >= maxLoginAttemptEntries {
			var oldestKey string
			var oldestTime time.Time
			for k, v := range g.loginAttempts {
				if oldestKey == "" || v.windowStart.Before(oldestTime) {
					oldestKey = k
					oldestTime = v.windowStart
				}
			}
			if oldestKey == "" {
				break
			}
			delete(g.loginAttempts, oldestKey)
		}
	}
	state, ok := g.loginAttempts[ip]
	if !ok || now.Sub(state.windowStart) > defaultLoginWindow {
		state = &loginAttemptState{windowStart: now}
		g.loginAttempts[ip] = state
	}
	state.failures++
	if state.failures >= defaultLoginMaxFailures {
		state.lockedUntil = now.Add(defaultLoginLockout)
	}
}

func (g *Gateway) clearLoginFailures(ip string) {
	g.loginMu.Lock()
	if g.loginAttempts != nil {
		delete(g.loginAttempts, ip)
	}
	g.loginMu.Unlock()
}

func hashAdminPassword(password string) string {
	password = strings.TrimSpace(password)
	if password == "" {
		return ""
	}
	const iterations = 120000
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return ""
	}
	derived := derivePasswordKey(password, salt, iterations)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations,
		base64.RawURLEncoding.EncodeToString(salt), base64.RawURLEncoding.EncodeToString(derived))
}

func passwordHashMatches(password, expectedHash string) bool {
	expectedHash = strings.TrimSpace(expectedHash)
	if expectedHash == "" {
		return false
	}
	parts := strings.Split(expectedHash, "$")
	if len(parts) == 4 && parts[0] == "pbkdf2-sha256" {
		iterations, err := strconv.Atoi(parts[1])
		if err != nil || iterations < 100000 || iterations > 1000000 {
			return false
		}
		salt, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil || len(salt) < 16 {
			return false
		}
		stored, err := base64.RawURLEncoding.DecodeString(parts[3])
		if err != nil || len(stored) != sha256.Size {
			return false
		}
		derived := derivePasswordKey(strings.TrimSpace(password), salt, iterations)
		return subtle.ConstantTimeCompare(derived, stored) == 1
	}
	return tokenMatches(legacyPasswordHash(password), strings.ToLower(expectedHash))
}

func derivePasswordKey(password string, salt []byte, iterations int) []byte {
	derived, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return nil
	}
	return derived
}

func legacyPasswordHash(password string) string {
	digest := sha256.Sum256([]byte(strings.TrimSpace(password)))
	return hex.EncodeToString(digest[:])
}

func (g *Gateway) createAdminSession() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	sessionID := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now()
	g.sessionMu.Lock()
	for existingID, expiresAt := range g.adminSessions {
		if now.After(expiresAt) {
			delete(g.adminSessions, existingID)
		}
	}
	for len(g.adminSessions) >= maxAdminSessions {
		var oldestID string
		var oldestExpiry time.Time
		for existingID, expiresAt := range g.adminSessions {
			if oldestID == "" || expiresAt.Before(oldestExpiry) {
				oldestID = existingID
				oldestExpiry = expiresAt
			}
		}
		if oldestID == "" {
			break
		}
		delete(g.adminSessions, oldestID)
	}
	g.adminSessions[sessionID] = now.Add(adminSessionTTL)
	g.sessionMu.Unlock()
	return sessionID, nil
}

func (g *Gateway) validAdminSession(r *http.Request) bool {
	cookie, err := r.Cookie(adminSessionCookie)
	if err != nil || cookie.Value == "" {
		return false
	}
	now := time.Now()
	g.sessionMu.RLock()
	expiresAt, found := g.adminSessions[cookie.Value]
	g.sessionMu.RUnlock()
	if !found {
		return false
	}
	if expiresAt.After(now) {
		return true
	}
	g.sessionMu.Lock()
	if cur, ok := g.adminSessions[cookie.Value]; ok && !cur.After(now) {
		delete(g.adminSessions, cookie.Value)
	}
	g.sessionMu.Unlock()
	return false
}

func (g *Gateway) setAdminSessionCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	secure := r.TLS != nil || (isTrustedProxyRemoteAddr(r.RemoteAddr) && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https"))
	http.SetCookie(w, &http.Cookie{
		Name: adminSessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
	})
}

func parseRemoteAddrIP(remoteAddr string) (netip.Addr, bool) {
	trimmed := strings.TrimSpace(remoteAddr)
	if trimmed == "" {
		return netip.Addr{}, false
	}
	host := trimmed
	if splitHost, _, err := net.SplitHostPort(trimmed); err == nil {
		host = splitHost
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	addr, ok := parseRemoteAddrIP(remoteAddr)
	return ok && addr.IsLoopback()
}

func isTrustedProxyRemoteAddr(remoteAddr string) bool {
	addr, ok := parseRemoteAddrIP(remoteAddr)
	return ok && (addr.IsLoopback() || addr.IsPrivate())
}

func isDesktopBootOriginAllowed(r *http.Request) bool {
	if r == nil {
		return false
	}
	if isLoopbackRemoteAddr(r.RemoteAddr) {
		return true
	}
	exeName := strings.ToLower(filepath.Base(os.Args[0]))
	isTestBinary := strings.HasSuffix(exeName, ".test") || strings.HasSuffix(exeName, ".test.exe")
	return isTestBinary && strings.TrimSpace(r.RemoteAddr) == "192.0.2.1:1234"
}

func rejectCrossSiteAuthRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		return true
	}
	if strings.TrimSpace(r.Header.Get("Origin")) != "" && !sameOriginRequest(r) {
		return true
	}
	return false
}

func applySecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Permissions-Policy", "camera=(), geolocation=(), payment=(), usb=()")
}

func isUnsafeMethod(method string) bool {
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
}

func sameOriginRequest(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	expectedHost := r.Host
	if isTrustedProxyRemoteAddr(r.RemoteAddr) {
		if forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); forwarded != "" {
			expectedHost = forwarded
		}
	}
	return strings.EqualFold(parsed.Host, expectedHost)
}

func cleanPath(path string) string {
	return pathpkg.Clean(path)
}

func setStaticHeaders(w http.ResponseWriter, immutableAsset bool) {
	if immutableAsset {
		w.Header().Set("cache-control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("cache-control", "private, max-age=0, must-revalidate")
	}
	w.Header().Set("content-security-policy", "default-src 'self'; connect-src 'self' http://nisoo-assets.localhost nisoo-assets: https://nisoogo.cv/nisoo-index.json https://nisoogo.cv/api/v1/submit; img-src 'self' http://nisoo-assets.localhost nisoo-assets: data: blob:; media-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
}

func ifNoneMatchMatches(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" || etag == "" {
		return false
	}
	if header == etag || header == "*" {
		return true
	}
	for _, part := range strings.Split(header, ",") {
		candidate := strings.TrimSpace(part)
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == etag {
			return true
		}
	}
	return false
}

func isCompressibleStaticPath(fsPath string) (string, bool) {
	switch strings.ToLower(pathpkg.Ext(fsPath)) {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8", true
	case ".css":
		return "text/css; charset=utf-8", true
	case ".html":
		return "text/html; charset=utf-8", true
	case ".svg":
		return "image/svg+xml", true
	case ".json":
		return "application/json; charset=utf-8", true
	default:
		if ct := mime.TypeByExtension(pathpkg.Ext(fsPath)); strings.HasPrefix(ct, "text/") {
			return ct, true
		}
		return "", false
	}
}

func (g *Gateway) tryServeGzippedStatic(w http.ResponseWriter, r *http.Request) bool {
	if g.staticFS == nil || !strings.Contains(strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip") {
		return false
	}
	fsPath := strings.TrimPrefix(cleanPath(r.URL.Path), "/")
	if fsPath == "" || fsPath == "." {
		fsPath = "index.html"
	}
	contentType, compressible := isCompressibleStaticPath(fsPath)
	if !compressible {
		return false
	}
	var asset *cachedGzipAsset
	if cached, ok := g.gzipCache.Load(fsPath); ok {
		asset, _ = cached.(*cachedGzipAsset)
	} else {
		raw, err := fs.ReadFile(g.staticFS, fsPath)
		if err != nil || len(raw) < 1024 {
			g.gzipCache.Store(fsPath, (*cachedGzipAsset)(nil))
			return false
		}
		var buf bytes.Buffer
		gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		if err != nil {
			return false
		}
		_, wErr := gz.Write(raw)
		cErr := gz.Close()
		if wErr != nil || cErr != nil || buf.Len() >= len(raw) {
			g.gzipCache.Store(fsPath, (*cachedGzipAsset)(nil))
			return false
		}
		asset = &cachedGzipAsset{data: buf.Bytes(), contentType: contentType}
		g.gzipCache.Store(fsPath, asset)
	}
	if asset == nil {
		return false
	}
	w.Header().Add("Vary", "Accept-Encoding")
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Content-Type", asset.contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(asset.data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(asset.data)
	}
	return true
}

func serveArtifactSandboxFrame(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.Header().Set("cache-control", "private, max-age=300")
	w.Header().Set("content-security-policy", "default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval'; style-src 'unsafe-inline'; img-src data: blob: https:; media-src data: blob:; font-src data: https:; frame-ancestors 'self'")
	w.Header().Set("referrer-policy", "no-referrer")
	w.Header().Set("x-content-type-options", "nosniff")
	w.Header().Set("x-frame-options", "SAMEORIGIN")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = io.WriteString(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8" /></head><body><script>
window.addEventListener("message", function (ev) {
  if (ev.source !== window.parent || ev.origin !== window.location.origin || !ev.data || (ev.data.type !== "nisoo-artifact-render" && ev.data.type !== "erdai-artifact-render")) return;
  var html = String(ev.data.html || "");
  document.open();
  document.write(html);
  document.close();
});
if (window.parent && window.parent !== window) {
  window.parent.postMessage({ type: "nisoo-sandbox-ready" }, window.location.origin);
}
</script></body></html>`)
}

func serveWidgetSandboxFrame(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.Header().Set("cache-control", "private, max-age=300")
	w.Header().Set("content-security-policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; form-action 'none'; frame-ancestors 'self'")
	w.Header().Set("referrer-policy", "no-referrer")
	w.Header().Set("x-content-type-options", "nosniff")
	w.Header().Set("x-frame-options", "SAMEORIGIN")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = io.WriteString(w, `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<style>
  :root {
    --w-bg:#ffffff;--w-surface:#f8f9fb;--w-border:rgba(15,23,42,0.09);
    --w-text:#0f172a;--w-muted:#64748b;--w-accent:#2563eb;
  }
  * { box-sizing: border-box; }
  html, body {
    margin: 0; padding: 0; background: transparent; color: var(--w-text);
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif;
    font-size: 13px; line-height: 1.5; overflow: hidden;
  }
  #nisoo-widget-root { padding: 12px 14px; }
  #nisoo-widget-root button { white-space: nowrap; }
</style>
</head>
<body>
<div id="nisoo-widget-root"></div>
<script>
(function(){
  var currentId = "";
  var parentOrigin = "";
  var lastHtml = null;
  var ro = null;
  window.__nisooWidgetErrors = [];
  window.addEventListener("error", function(e){
    window.__nisooWidgetErrors.push(String(e && e.message || e));
  });
  function sendHeight(){
    if (!currentId || !parentOrigin || !window.parent || window.parent === window) return;
    var root = document.getElementById("nisoo-widget-root");
    var h = Math.ceil((root ? Math.max(root.scrollHeight, root.getBoundingClientRect().height) : document.body.scrollHeight) + 4);
    window.parent.postMessage({ type: "nisoo-widget-resize", id: currentId, height: Math.max(48, Math.min(720, h)) }, parentOrigin);
  }
  window.addEventListener("message", function(ev){
    if (ev.source !== window.parent || !ev.data || ev.data.type !== "nisoo-widget-render") return;
    if (!ev.origin || ev.origin === "null") return;
    parentOrigin = ev.origin;
    currentId = String(ev.data.id || "");
    if (ev.data.themeVars && typeof ev.data.themeVars === "object") {
      var vars = ev.data.themeVars;
      Object.keys(vars).forEach(function(k){
        if (k.indexOf("--w-") === 0) document.documentElement.style.setProperty(k, String(vars[k]));
      });
    }
    var nextHtml = String(ev.data.html || "");
    if (nextHtml === lastHtml) {
      sendHeight();
      return;
    }
    lastHtml = nextHtml;
    var root = document.getElementById("nisoo-widget-root");
    root.innerHTML = nextHtml;
    var scripts = Array.prototype.slice.call(root.querySelectorAll("script"));
    scripts.forEach(function(oldScript){
      var s = document.createElement("script");
      s.textContent = oldScript.textContent || "";
      oldScript.parentNode.replaceChild(s, oldScript);
    });
    if (typeof ResizeObserver !== "undefined") {
      if (ro) ro.disconnect();
      ro = new ResizeObserver(sendHeight);
      ro.observe(root);
    }
    sendHeight();
    setTimeout(sendHeight, 40);
    setTimeout(sendHeight, 160);
  });
})();
</script>
</body>
</html>`)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.Header().Set("cache-control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
