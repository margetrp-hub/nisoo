package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed frontend/dist/index.html
var embeddedSplashHTML []byte

const readyBannerPrefix = "ERDAI_DESKTOP_READY:"

type kernelReadyInfo struct {
	Ready       bool   `json:"ready"`
	AdminURL    string `json:"adminUrl"`
	CoreURL     string `json:"coreUrl"`
	BootPath    string `json:"bootPath"`
	DataDir     string `json:"dataDir"`
	Version     string `json:"version"`
	RemoteToken string `json:"-"`
}

var desktopChannel = "stable"

func resolveDesktopDataDir() string {
	if env := strings.TrimSpace(os.Getenv("NISOO_DATA_DIR")); env != "" {
		return env
	}
	if env := strings.TrimSpace(os.Getenv("ERDAI_DATA_DIR")); env != "" {
		return env
	}
	preferNisooOrExistingLegacy := func(nisooDir, legacyDir string) string {
		if _, err := os.Stat(nisooDir); err == nil {
			return nisooDir
		}
		if _, err := os.Stat(legacyDir); err == nil {
			return legacyDir
		}
		return nisooDir
	}
	switch runtime.GOOS {
	case "windows":
		if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
			if desktopChannel == "preview" {
				return filepath.Join(local, "Nisoo", "Preview")
			}
			return preferNisooOrExistingLegacy(filepath.Join(local, "Nisoo"), filepath.Join(local, "ErDai"))
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			appSupport := filepath.Join(home, "Library", "Application Support")
			return preferNisooOrExistingLegacy(filepath.Join(appSupport, "Nisoo"), filepath.Join(appSupport, "ErDai"))
		}
	default:
		if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
			return preferNisooOrExistingLegacy(filepath.Join(xdg, "nisoo"), filepath.Join(xdg, "erdai"))
		}
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			share := filepath.Join(home, ".local", "share")
			return preferNisooOrExistingLegacy(filepath.Join(share, "nisoo"), filepath.Join(share, "erdai"))
		}
	}
	return "./data"
}

var (
	errKernelNotFound      = errors.New("未找到本地运行时。请重新安装 Nisoo 桌面端。")
	embeddedKernelProvider = embeddedKernelBinary

	embeddedKernelHashMu  sync.Mutex
	embeddedKernelHashPtr *byte
	embeddedKernelHashLen int
	embeddedKernelHashHex string
)

func embeddedKernelSHA256Hex(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	ptr := &payload[0]
	n := len(payload)
	embeddedKernelHashMu.Lock()
	if embeddedKernelHashPtr == ptr && embeddedKernelHashLen == n && embeddedKernelHashHex != "" {
		h := embeddedKernelHashHex
		embeddedKernelHashMu.Unlock()
		return h
	}
	embeddedKernelHashMu.Unlock()

	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	embeddedKernelHashMu.Lock()
	embeddedKernelHashPtr = ptr
	embeddedKernelHashLen = n
	embeddedKernelHashHex = hexSum
	embeddedKernelHashMu.Unlock()
	return hexSum
}

func formatKernelMeta(buf []byte, size int64, modTimeUnixNano int64, hashHex string) []byte {
	buf = strconv.AppendInt(buf[:0], size, 10)
	buf = append(buf, ':')
	buf = strconv.AppendInt(buf, modTimeUnixNano, 10)
	buf = append(buf, ':')
	buf = append(buf, hashHex...)
	return buf
}

func fileSHA256Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var buf [32 * 1024]byte
	if _, err := io.CopyBuffer(h, f, buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func renameFileWithRetry(src, dst string) error {
	var err error
	backoff := 25 * time.Millisecond
	for attempt := 0; attempt < 8; attempt++ {
		err = os.Rename(src, dst)
		if err == nil || runtime.GOOS != "windows" {
			return err
		}
		time.Sleep(backoff)
		if backoff < 200*time.Millisecond {
			backoff *= 2
		}
	}
	return err
}

func writeKernelMeta(metaPath string, info os.FileInfo, hashHex string) {
	var buf [128]byte
	meta := formatKernelMeta(buf[:0], info.Size(), info.ModTime().UnixNano(), hashHex)
	tmpMeta := metaPath + ".tmp"
	if err := os.WriteFile(tmpMeta, meta, 0o600); err == nil {
		if err := renameFileWithRetry(tmpMeta, metaPath); err != nil {
			_ = os.Remove(tmpMeta)
		}
	}
}

func materializeEmbeddedKernel(dataDir string) (string, error) {
	payload := embeddedKernelProvider()
	if len(payload) == 0 {
		return "", errKernelNotFound
	}
	if strings.TrimSpace(dataDir) == "" {
		return "", errors.New("本地运行时目录为空")
	}
	runtimeDir := filepath.Join(dataDir, "runtime")
	binName := "nisoo-runtime"
	if runtime.GOOS == "windows" {
		binName = "nisoo-runtime.exe"
	}
	target := filepath.Join(runtimeDir, binName)
	metaPath := target + ".meta"
	expectedHash := embeddedKernelSHA256Hex(payload)

	if info, err := os.Stat(target); err == nil && !info.IsDir() && info.Size() == int64(len(payload)) {
		var wantBuf [128]byte
		wantMeta := formatKernelMeta(wantBuf[:0], info.Size(), info.ModTime().UnixNano(), expectedHash)
		if mf, mErr := os.Open(metaPath); mErr == nil {
			var gotBuf [128]byte
			n, _ := mf.Read(gotBuf[:])
			_ = mf.Close()
			if n == len(wantMeta) && bytes.Equal(gotBuf[:n], wantMeta) {
				return target, nil
			}
		}
		// Fallback for upgrades where target exists without matching .meta: stream-hash without loading 32MB into RAM.
		if gotHash, hErr := fileSHA256Hex(target); hErr == nil && gotHash == expectedHash {
			writeKernelMeta(metaPath, info, expectedHash)
			return target, nil
		}
	}

	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return "", fmt.Errorf("create runtime directory: %w", err)
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o700); err != nil {
		return "", fmt.Errorf("write embedded runtime: %w", err)
	}
	if err := renameFileWithRetry(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("activate embedded runtime: %w", err)
	}
	if info, err := os.Stat(target); err == nil {
		writeKernelMeta(metaPath, info, expectedHash)
	}
	return target, nil
}

func resolveKernelBinary(dataDir string) (string, error) {
	if custom := strings.TrimSpace(os.Getenv("NISOO_KERNEL_BIN")); custom != "" {
		if info, err := os.Stat(custom); err == nil && !info.IsDir() {
			return custom, nil
		}
	}
	if custom := strings.TrimSpace(os.Getenv("ERDAI_KERNEL_BIN")); custom != "" {
		if info, err := os.Stat(custom); err == nil && !info.IsDir() {
			return custom, nil
		}
	}
	// Windows releases must never discover an old service in the working directory or PATH.
	if len(embeddedKernelProvider()) > 0 || (runtime.GOOS == "windows" && embeddedUI != nil) {
		return materializeEmbeddedKernel(dataDir)
	}
	exeNames := []string{"nisoo-runtime", "nisoo-agent", "erdai-agent"}
	if runtime.GOOS == "windows" {
		exeNames = []string{"nisoo-runtime.exe", "nisoo-agent.exe", "erdai-agent.exe"}
	}
	var candidates []string
	for _, exeName := range exeNames {
		if selfExe, err := os.Executable(); err == nil {
			dir := filepath.Dir(selfExe)
			candidates = append(candidates,
				filepath.Join(dir, exeName),
				filepath.Join(dir, "..", exeName),
			)
		}
		if wd, err := os.Getwd(); err == nil {
			candidates = append(candidates,
				filepath.Join(wd, exeName),
				filepath.Join(wd, "go", exeName),
				filepath.Join(wd, "..", "go", exeName),
			)
		}
	}
	for _, cand := range candidates {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand, nil
		}
	}
	for _, exeName := range exeNames {
		if inPath, err := exec.LookPath(exeName); err == nil {
			return inPath, nil
		}
	}
	return materializeEmbeddedKernel(dataDir)
}

func parseReadyBannerLine(line string) (kernelReadyInfo, bool) {
	idx := strings.Index(line, readyBannerPrefix)
	if idx < 0 {
		return kernelReadyInfo{}, false
	}
	raw := strings.TrimSpace(line[idx+len(readyBannerPrefix):])
	var info kernelReadyInfo
	if err := json.Unmarshal([]byte(raw), &info); err != nil || !info.Ready || strings.TrimSpace(info.AdminURL) == "" {
		return kernelReadyInfo{}, false
	}
	return info, true
}

const (
	deploymentDesktopStandalone = "desktop_standalone"
	deploymentServerDesktopPRO  = "server_desktop_pro"
	proSyncContractVersion      = "erdai-pro-sync-v1"
)

type desktopModeConfig struct {
	CloseAction            string   `json:"closeAction,omitempty"`
	WebviewProfileDir      string   `json:"webviewProfileDir,omitempty"`
	Mode                   string   `json:"mode,omitempty"`
	DeploymentMode         string   `json:"deploymentMode,omitempty"`
	RemoteURL              string   `json:"remoteUrl,omitempty"`
	RemoteEdition          string   `json:"remoteEdition,omitempty"`
	ProSyncContract        string   `json:"proSyncContract,omitempty"`
	RemoteCapabilities     []string `json:"remoteCapabilities,omitempty"`
	QuietHoursEnabled      bool     `json:"quietHoursEnabled"`
	QuietStart             string   `json:"quietStart,omitempty"`
	QuietEnd               string   `json:"quietEnd,omitempty"`
	ForegroundSenseEnabled bool     `json:"foregroundSenseEnabled"`
	StartInPetMode         bool     `json:"startInPetMode"`
}

func normalizeDesktopMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "remote", deploymentServerDesktopPRO:
		return "remote"
	default:
		return "local"
	}
}

func deploymentModeForMode(mode string) string {
	if normalizeDesktopMode(mode) == "remote" {
		return deploymentServerDesktopPRO
	}
	return deploymentDesktopStandalone
}

func normalizeHTTPBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("请输入远程服务器地址")
	}
	parsed, err := url.ParseRequestURI(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("请输入有效的 http:// 或 https:// 地址")
	}
	return strings.TrimRight(trimmed, "/"), nil
}

var desktopModeConfigMu sync.Mutex

func loadDesktopModeConfig(dataDir string) desktopModeConfig {
	desktopModeConfigMu.Lock()
	defer desktopModeConfigMu.Unlock()
	cfg := desktopModeConfig{
		Mode:           "local",
		DeploymentMode: deploymentDesktopStandalone,
		QuietStart:     "23:30",
		QuietEnd:       "07:30",
	}
	if strings.TrimSpace(dataDir) != "" {
		if raw, err := os.ReadFile(filepath.Join(dataDir, "desktop-mode.json")); err == nil {
			var parsed desktopModeConfig
			if json.Unmarshal(raw, &parsed) == nil {
				if clean, nErr := normalizeHTTPBaseURL(parsed.RemoteURL); nErr == nil {
					cfg.RemoteURL = clean
				}
				mode := strings.ToLower(strings.TrimSpace(parsed.Mode))
				depMode := strings.ToLower(strings.TrimSpace(parsed.DeploymentMode))
				if mode == "remote" || mode == "local" {
					cfg.Mode = mode
				} else if depMode == deploymentServerDesktopPRO {
					cfg.Mode = "remote"
				} else if depMode == deploymentDesktopStandalone {
					cfg.Mode = "local"
				} else if cfg.RemoteURL != "" {
					// Backward compatible with legacy config that only carried remoteUrl.
					cfg.Mode = "remote"
				}
				cfg.DeploymentMode = deploymentModeForMode(cfg.Mode)
				cfg.RemoteEdition = strings.TrimSpace(parsed.RemoteEdition)
				cfg.ProSyncContract = strings.TrimSpace(parsed.ProSyncContract)
				if len(parsed.RemoteCapabilities) > 0 {
					cfg.RemoteCapabilities = append([]string(nil), parsed.RemoteCapabilities...)
				}
				cfg.WebviewProfileDir = strings.TrimSpace(parsed.WebviewProfileDir)
				cfg.QuietHoursEnabled = parsed.QuietHoursEnabled
				cfg.ForegroundSenseEnabled = parsed.ForegroundSenseEnabled
				cfg.StartInPetMode = parsed.StartInPetMode
				cfg.CloseAction = normalizeCloseAction(parsed.CloseAction)
				if strings.TrimSpace(parsed.QuietStart) != "" {
					cfg.QuietStart = strings.TrimSpace(parsed.QuietStart)
				}
				if strings.TrimSpace(parsed.QuietEnd) != "" {
					cfg.QuietEnd = strings.TrimSpace(parsed.QuietEnd)
				}
			}
		}
	}
	if env := strings.TrimSpace(os.Getenv("ERDAI_REMOTE_URL")); env != "" {
		if clean, err := normalizeHTTPBaseURL(env); err == nil {
			cfg.Mode = "remote"
			cfg.DeploymentMode = deploymentServerDesktopPRO
			cfg.RemoteURL = clean
		}
	}
	return cfg
}

func saveDesktopModeConfig(dataDir string, cfg desktopModeConfig) error {
	desktopModeConfigMu.Lock()
	defer desktopModeConfigMu.Unlock()
	if strings.TrimSpace(dataDir) == "" {
		return errors.New("data directory is empty")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	cfg.Mode = normalizeDesktopMode(cfg.Mode)
	cfg.DeploymentMode = deploymentModeForMode(cfg.Mode)
	if clean, err := normalizeHTTPBaseURL(cfg.RemoteURL); err == nil {
		cfg.RemoteURL = clean
	} else {
		cfg.RemoteURL = ""
	}
	if strings.TrimSpace(cfg.QuietStart) == "" {
		cfg.QuietStart = "23:30"
	}
	if strings.TrimSpace(cfg.QuietEnd) == "" {
		cfg.QuietEnd = "07:30"
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	target := filepath.Join(dataDir, "desktop-mode.json")
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := renameFileWithRetry(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func resolveDesktopRemoteURL(dataDir string) string {
	cfg := loadDesktopModeConfig(dataDir)
	if cfg.Mode == "remote" && cfg.RemoteURL != "" {
		return cfg.RemoteURL
	}
	return ""
}

const desktopSecretsFileName = "desktop-secrets.json"

// desktopClientVersion matches ../VERSION and can be overridden at build time
// with -ldflags "-X main.desktopClientVersion=x.y.z".
var desktopClientVersion = "1.4.0"

const desktopAPICompatVersion = 2

type desktopSecretsConfig struct {
	RemoteAdminToken          string `json:"remoteAdminToken,omitempty"`
	RemoteAdminTokenProtected string `json:"remoteAdminTokenProtected,omitempty"`
}

func loadDesktopRemoteToken(dataDir string) string {
	if env := strings.TrimSpace(os.Getenv("NISOO_REMOTE_TOKEN")); env != "" {
		return env
	}
	if env := strings.TrimSpace(os.Getenv("ERDAI_REMOTE_TOKEN")); env != "" {
		return env
	}
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, desktopSecretsFileName))
	if err != nil {
		return ""
	}
	var parsed desktopSecretsConfig
	if json.Unmarshal(raw, &parsed) != nil {
		return ""
	}
	if strings.TrimSpace(parsed.RemoteAdminTokenProtected) != "" {
		if plain, decErr := unprotectDesktopSecret(parsed.RemoteAdminTokenProtected); decErr == nil && strings.TrimSpace(plain) != "" {
			return strings.TrimSpace(plain)
		}
	}
	legacy := strings.TrimSpace(parsed.RemoteAdminToken)
	if legacy != "" {
		// Transparently migrate legacy plaintext JSON to OS-protected DPAPI storage.
		_ = saveDesktopRemoteToken(dataDir, legacy, false)
	}
	return legacy
}

func saveDesktopRemoteToken(dataDir, token string, clear bool) error {
	if strings.TrimSpace(dataDir) == "" {
		return errors.New("data directory is empty")
	}
	secretPath := filepath.Join(dataDir, desktopSecretsFileName)
	trimmed := strings.TrimSpace(token)
	if clear {
		if err := os.Remove(secretPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if trimmed == "" {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	payload := desktopSecretsConfig{}
	if protected, err := protectDesktopSecret(trimmed); err == nil && protected != "" {
		payload.RemoteAdminTokenProtected = protected
	} else {
		payload.RemoteAdminToken = trimmed
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(secretPath, raw, 0o600)
}

func hasDesktopRemoteToken(dataDir string) bool {
	return loadDesktopRemoteToken(dataDir) != ""
}

type remoteProbeResult struct {
	OK                  bool     `json:"ok"`
	Version             string   `json:"version"`
	MinClientVersion    string   `json:"minClientVersion,omitempty"`
	APICompatVersion    int      `json:"apiCompatVersion,omitempty"`
	VersionIncompatible bool     `json:"versionIncompatible,omitempty"`
	SchemaVersion       int      `json:"schemaVersion,omitempty"`
	Edition             string   `json:"edition,omitempty"`
	DeploymentMode      string   `json:"deploymentMode,omitempty"`
	ProSyncContract     string   `json:"proSyncContract,omitempty"`
	Capabilities        []string `json:"capabilities,omitempty"`
	LatencyMs           int64    `json:"latencyMs,omitempty"`
	HasRemoteToken      bool     `json:"hasRemoteToken"`
	AuthRequired        bool     `json:"authRequired,omitempty"`
	AuthVerified        bool     `json:"authVerified,omitempty"`
	Message             string   `json:"message"`
}

type remoteStatusSnapshot struct {
	Mode               string   `json:"mode"`
	DeploymentMode     string   `json:"deploymentMode"`
	RemoteURL          string   `json:"remoteUrl,omitempty"`
	RemoteConnected    bool     `json:"remoteConnected"`
	RemoteEdition      string   `json:"remoteEdition,omitempty"`
	RemoteVersion      string   `json:"remoteVersion,omitempty"`
	ProSyncContract    string   `json:"proSyncContract,omitempty"`
	RemoteCapabilities []string `json:"remoteCapabilities,omitempty"`
	RemoteLatencyMs    int64    `json:"remoteLatencyMs,omitempty"`
	RemoteLastError    string   `json:"remoteLastError,omitempty"`
	RemoteLastChecked  string   `json:"remoteLastChecked,omitempty"`
	HasRemoteToken     bool     `json:"hasRemoteToken"`
	AuthRequired       bool     `json:"authRequired,omitempty"`
	AuthVerified       bool     `json:"authVerified,omitempty"`
}

func newProxyTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   6 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		MaxConnsPerHost:       32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DisableCompression:    true,
	}
}

var sharedProbeClient = &http.Client{
	Timeout: 4 * time.Second,
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   3 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     45 * time.Second,
		TLSHandshakeTimeout: 4 * time.Second,
	},
}

func probeRemoteServerDetailed(rawURL string) remoteProbeResult {
	return probeRemoteServerWithToken(rawURL, "")
}

func probeRemoteServerWithToken(rawURL, adminToken string) remoteProbeResult {
	base, err := normalizeHTTPBaseURL(rawURL)
	if err != nil {
		return remoteProbeResult{OK: false, Message: err.Error()}
	}
	trimmedToken := strings.TrimSpace(adminToken)
	started := time.Now()
	req, err := http.NewRequest(http.MethodGet, base+"/healthz", nil)
	if err != nil {
		return remoteProbeResult{OK: false, Message: err.Error()}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "nisoo-desktop/"+desktopClientVersion)
	resp, err := sharedProbeClient.Do(req)
	latencyMs := time.Since(started).Milliseconds()
	if err != nil {
		return remoteProbeResult{
			OK:             false,
			LatencyMs:      latencyMs,
			HasRemoteToken: trimmedToken != "",
			Message:        fmt.Sprintf("云端不可用（断网或地址不可达，云端模式下本机无离线记忆）：%v", err),
		}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return remoteProbeResult{
			OK:             false,
			LatencyMs:      latencyMs,
			HasRemoteToken: trimmedToken != "",
			Message:        fmt.Sprintf("服务端返回 HTTP %d", resp.StatusCode),
		}
	}
	var payload struct {
		OK               *bool    `json:"ok"`
		Version          string   `json:"version"`
		MinClientVersion string   `json:"minClientVersion"`
		APICompatVersion int      `json:"apiCompatVersion"`
		SchemaVersion    int      `json:"schemaVersion"`
		Edition          string   `json:"edition"`
		DeploymentMode   string   `json:"deploymentMode"`
		ProSyncContract  string   `json:"proSyncContract"`
		Capabilities     []string `json:"capabilities"`
		Data             struct {
			OK               *bool    `json:"ok"`
			Version          string   `json:"version"`
			MinClientVersion string   `json:"minClientVersion"`
			APICompatVersion int      `json:"apiCompatVersion"`
			SchemaVersion    int      `json:"schemaVersion"`
			Edition          string   `json:"edition"`
			DeploymentMode   string   `json:"deploymentMode"`
			ProSyncContract  string   `json:"proSyncContract"`
			Capabilities     []string `json:"capabilities"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &payload)
	if (payload.OK != nil && !*payload.OK) || (payload.Data.OK != nil && !*payload.Data.OK) {
		return remoteProbeResult{
			OK:             false,
			LatencyMs:      latencyMs,
			HasRemoteToken: trimmedToken != "",
			Message:        "服务端健康检查返回 ok=false",
		}
	}
	ver := firstNonEmpty(payload.Version, payload.Data.Version)
	minClientVer := firstNonEmpty(payload.MinClientVersion, payload.Data.MinClientVersion)
	apiCompat := payload.APICompatVersion
	if apiCompat == 0 {
		apiCompat = payload.Data.APICompatVersion
	}
	edition := strings.ToLower(firstNonEmpty(payload.Edition, payload.Data.Edition))
	depMode := firstNonEmpty(payload.DeploymentMode, payload.Data.DeploymentMode)
	contract := firstNonEmpty(payload.ProSyncContract, payload.Data.ProSyncContract)
	schemaVer := payload.SchemaVersion
	if schemaVer == 0 {
		schemaVer = payload.Data.SchemaVersion
	}
	caps := payload.Capabilities
	if len(caps) == 0 {
		caps = payload.Data.Capabilities
	}
	var cleanCaps []string
	for _, c := range caps {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			cleanCaps = append(cleanCaps, trimmed)
		}
	}

	if incompatMsg := checkRemoteClientCompat(desktopClientVersion, desktopAPICompatVersion, minClientVer, apiCompat); incompatMsg != "" {
		return remoteProbeResult{
			OK:                  false,
			Version:             ver,
			MinClientVersion:    minClientVer,
			APICompatVersion:    apiCompat,
			VersionIncompatible: true,
			SchemaVersion:       schemaVer,
			Edition:             edition,
			DeploymentMode:      depMode,
			ProSyncContract:     contract,
			Capabilities:        cleanCaps,
			LatencyMs:           latencyMs,
			HasRemoteToken:      trimmedToken != "",
			Message:             incompatMsg,
		}
	}

	msg := "连接成功"
	if ver != "" {
		msg = fmt.Sprintf("云端连接成功（v%s · %dms）", ver, latencyMs)
	}
	out := remoteProbeResult{
		OK:               true,
		Version:          ver,
		MinClientVersion: minClientVer,
		APICompatVersion: apiCompat,
		SchemaVersion:    schemaVer,
		Edition:          edition,
		DeploymentMode:   depMode,
		ProSyncContract:  contract,
		Capabilities:     cleanCaps,
		LatencyMs:        latencyMs,
		HasRemoteToken:   trimmedToken != "",
		Message:          msg,
	}
	probeRemoteAuth(base, trimmedToken, &out)
	return out
}

func checkRemoteClientCompat(clientVer string, clientCompat int, minClientVer string, serverCompat int) string {
	if minClientVer != "" && desktopSemverLessThan(clientVer, minClientVer) {
		return fmt.Sprintf("当前 Nisoo 桌面端版本 (v%s) 低于云端要求的最低版本 (v%s)，请先更新桌面客户端后再连接。", strings.TrimPrefix(clientVer, "v"), strings.TrimPrefix(minClientVer, "v"))
	}
	if serverCompat > 0 && clientCompat > 0 && serverCompat > clientCompat {
		return fmt.Sprintf("云端 API 协议代际 (v%d) 高于当前桌面端支持上限 (v%d)，请先更新 Nisoo 桌面端。", serverCompat, clientCompat)
	}
	return ""
}

func desktopSemverLessThan(a, b string) bool {
	pa, okA := parseDesktopSemver(a)
	pb, okB := parseDesktopSemver(b)
	if !okA || !okB {
		return false
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

func parseDesktopSemver(raw string) ([3]int, bool) {
	clean := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if idx := strings.IndexAny(clean, "-+"); idx >= 0 {
		clean = clean[:idx]
	}
	parts := strings.Split(clean, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i := 0; i < len(parts); i++ {
		n := 0
		if parts[i] == "" {
			return [3]int{}, false
		}
		for _, ch := range parts[i] {
			if ch < '0' || ch > '9' {
				return [3]int{}, false
			}
			n = n*10 + int(ch-'0')
		}
		out[i] = n
	}
	return out, true
}

func probeRemoteAuth(base, trimmedToken string, out *remoteProbeResult) {
	if out == nil || !out.OK {
		return
	}
	authReq, err := http.NewRequest(http.MethodGet, base+"/api/v1/companion/voice-mode", nil)
	if err != nil {
		return
	}
	authReq.Header.Set("Accept", "application/json")
	authReq.Header.Set("User-Agent", "erdai-desktop")
	if trimmedToken != "" {
		authReq.Header.Set("X-Erdai-Admin-Token", trimmedToken)
	}
	authResp, err := sharedProbeClient.Do(authReq)
	if err != nil {
		return
	}
	defer authResp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(authResp.Body, 4096))
	if authResp.StatusCode >= 200 && authResp.StatusCode < 300 {
		out.AuthVerified = true
		out.AuthRequired = false
		if trimmedToken != "" && !strings.Contains(out.Message, "鉴权已就绪") {
			out.Message += " · 鉴权已就绪"
		}
		return
	}
	if authResp.StatusCode == http.StatusUnauthorized || authResp.StatusCode == http.StatusForbidden {
		out.AuthRequired = true
		out.AuthVerified = false
		if trimmedToken != "" {
			out.Message = "服务在线，但访问令牌校验未通过，请核对 Admin Token"
		} else {
			out.Message = "服务在线，伴侣接口需填写远端访问令牌"
		}
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func probeRemoteServer(rawURL string) (bool, string, string) {
	res := probeRemoteServerDetailed(rawURL)
	return res.OK, res.Version, res.Message
}

type kernelManager struct {
	// Serialize mode changes and shutdown while a new kernel is starting.
	switchMu           sync.Mutex
	mu                 sync.RWMutex
	cmd                *exec.Cmd
	cmdDone            chan struct{}
	ready              *kernelReadyInfo
	proxy              http.Handler
	proxyTransport     *http.Transport
	dataDir            string
	mode               string
	remoteURL          string
	remoteConnected    bool
	remoteEdition      string
	remoteVersion      string
	proSyncContract    string
	remoteCapabilities []string
	remoteLatencyMs    int64
	remoteLastError    string
	remoteLastChecked  time.Time
	hasRemoteToken     bool
	authRequired       bool
	authVerified       bool
	backgroundPaused   bool
	powerSuspended     bool
	starting           bool
	safeMode           bool
	safeModeReason     string
	lastErr            error
	healthWakeCh       chan struct{}
	onStatusChange     func(remoteStatusSnapshot)
}

func newKernelManager() *kernelManager {
	dataDir := resolveDesktopDataDir()
	cfg := loadDesktopModeConfig(dataDir)
	mode := normalizeDesktopMode(cfg.Mode)
	safeMode, reason, _ := detectSafeModeTrigger(os.Args[1:], dataDir)
	recordBootAttempt(dataDir)
	return &kernelManager{
		dataDir:            dataDir,
		mode:               mode,
		safeMode:           safeMode,
		safeModeReason:     reason,
		remoteURL:          cfg.RemoteURL,
		remoteEdition:      cfg.RemoteEdition,
		proSyncContract:    cfg.ProSyncContract,
		remoteCapabilities: append([]string(nil), cfg.RemoteCapabilities...),
		hasRemoteToken:     hasDesktopRemoteToken(dataDir),
		healthWakeCh:       make(chan struct{}, 1),
	}
}

func (k *kernelManager) wakeHealthLoop() {
	if k == nil || k.healthWakeCh == nil {
		return
	}
	select {
	case k.healthWakeCh <- struct{}{}:
	default:
	}
}

func (k *kernelManager) setBackgroundPaused(paused bool) {
	k.mu.Lock()
	changed := k.backgroundPaused != paused
	k.backgroundPaused = paused
	isRemote := k.mode == "remote"
	k.mu.Unlock()
	if changed && !paused && isRemote {
		k.wakeHealthLoop()
	}
}

func (k *kernelManager) setPowerSuspended(suspended bool) {
	k.mu.Lock()
	changed := k.powerSuspended != suspended
	k.powerSuspended = suspended
	isRemote := k.mode == "remote"
	k.mu.Unlock()
	if changed && !suspended && isRemote {
		k.wakeHealthLoop()
	}
}

func (k *kernelManager) setStatusCallback(cb func(remoteStatusSnapshot)) {
	k.mu.Lock()
	k.onStatusChange = cb
	k.mu.Unlock()
}

func (k *kernelManager) emitStatusSnapshot() {
	k.mu.RLock()
	cb := k.onStatusChange
	snap := k.statusSnapshotLocked()
	k.mu.RUnlock()
	if cb != nil {
		cb(snap)
	}
}

func (k *kernelManager) statusSnapshotLocked() remoteStatusSnapshot {
	mode := normalizeDesktopMode(k.mode)
	checked := ""
	if !k.remoteLastChecked.IsZero() {
		checked = k.remoteLastChecked.Format(time.RFC3339)
	}
	hasToken := k.hasRemoteToken
	return remoteStatusSnapshot{
		Mode:               mode,
		DeploymentMode:     deploymentModeForMode(mode),
		RemoteURL:          k.remoteURL,
		RemoteConnected:    k.remoteConnected,
		RemoteEdition:      k.remoteEdition,
		RemoteVersion:      k.remoteVersion,
		ProSyncContract:    k.proSyncContract,
		RemoteCapabilities: append([]string(nil), k.remoteCapabilities...),
		RemoteLatencyMs:    k.remoteLatencyMs,
		RemoteLastError:    k.remoteLastError,
		RemoteLastChecked:  checked,
		HasRemoteToken:     hasToken,
		AuthRequired:       k.authRequired,
		AuthVerified:       k.authVerified,
	}
}

func (k *kernelManager) statusSnapshot() remoteStatusSnapshot {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.statusSnapshotLocked()
}

func (k *kernelManager) localPID() int {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if k.cmd != nil && k.cmd.Process != nil {
		return k.cmd.Process.Pid
	}
	return 0
}

func (k *kernelManager) recordProxyHealth(isRemote bool, ok bool, errMsg string) {
	if !isRemote {
		return
	}
	k.mu.Lock()
	if k.mode != "remote" {
		k.mu.Unlock()
		return
	}
	prev := k.remoteConnected
	prevErr := k.remoteLastError
	k.remoteConnected = ok
	k.remoteLastChecked = time.Now()
	if ok {
		k.remoteLastError = ""
	} else if errMsg != "" {
		k.remoteLastError = errMsg
	}
	changed := prev != ok || (!ok && prevErr != k.remoteLastError)
	k.mu.Unlock()
	if changed {
		k.emitStatusSnapshot()
		if !ok {
			k.wakeHealthLoop()
		}
	}
}

func (k *kernelManager) start(timeout time.Duration) error {
	k.mu.Lock()
	k.starting = true
	k.lastErr = nil
	k.mu.Unlock()
	defer func() {
		k.mu.Lock()
		k.starting = false
		k.mu.Unlock()
	}()

	if remote := resolveDesktopRemoteURL(k.dataDir); remote != "" {
		remoteTok := loadDesktopRemoteToken(k.dataDir)
		info := kernelReadyInfo{
			Ready:       true,
			AdminURL:    remote,
			DataDir:     k.dataDir,
			Version:     "remote",
			RemoteToken: remoteTok,
		}
		proxy, tr, err := buildKernelProxyWithCallbacks(info, func(ok bool, errMsg string) {
			k.recordProxyHealth(true, ok, errMsg)
		})
		if err != nil {
			k.setError(err)
			return err
		}
		k.mu.Lock()
		oldTr := k.proxyTransport
		k.mode = "remote"
		k.remoteURL = remote
		k.ready = &info
		k.proxy = proxy
		k.proxyTransport = tr
		k.remoteConnected = true
		k.remoteLastError = ""
		k.hasRemoteToken = remoteTok != ""
		k.lastErr = nil
		k.mu.Unlock()
		if oldTr != nil && oldTr != tr {
			oldTr.CloseIdleConnections()
		}
		k.wakeHealthLoop()
		return nil
	}
	return k.startLocal(timeout)
}

func (k *kernelManager) retryStart() {
	k.mu.Lock()
	alreadyReady := k.proxy != nil
	alreadyStarting := k.starting
	if !alreadyReady && !alreadyStarting {
		k.starting = true
		k.lastErr = nil
	}
	k.mu.Unlock()
	if alreadyReady || alreadyStarting {
		return
	}
	go func() {
		_ = k.start(30 * time.Second)
	}()
}

type desktopBootStatus struct {
	Ready            bool   `json:"ready"`
	Starting         bool   `json:"starting"`
	NeedsRemoteSetup bool   `json:"needsRemoteSetup"`
	Error            string `json:"error"`
	DataDir          string `json:"dataDir"`
}

func (k *kernelManager) bootStatus() desktopBootStatus {
	k.mu.RLock()
	defer k.mu.RUnlock()
	s := desktopBootStatus{Ready: k.proxy != nil, Starting: k.starting, DataDir: k.dataDir}
	if !s.Ready && !s.Starting && k.lastErr != nil {
		if errors.Is(k.lastErr, errKernelNotFound) {
			s.NeedsRemoteSetup = true
		} else {
			s.Error = k.lastErr.Error()
		}
	}
	return s
}

func (k *kernelManager) startLocal(timeout time.Duration) error {
	binPath, err := resolveKernelBinary(k.dataDir)
	if err != nil {
		k.setError(err)
		return err
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	args := []string{"--desktop", "--lite", "--port", "0", "--data-dir", k.dataDir}
	k.mu.RLock()
	inSafeMode := k.safeMode
	k.mu.RUnlock()
	if inSafeMode {
		args = append(args, "--safe-mode")
	}
	cmd := exec.Command(binPath, args...)
	configureKernelCmd(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		k.setError(err)
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		k.setError(err)
		return err
	}

	if err := cmd.Start(); err != nil {
		k.setError(fmt.Errorf("start kernel %s: %w", binPath, err))
		return err
	}

	cmdDone := make(chan struct{})
	k.mu.Lock()
	k.cmd = cmd
	k.cmdDone = cmdDone
	k.mu.Unlock()

	readyCh := make(chan kernelReadyInfo, 1)
	errCh := make(chan error, 2)
	stdoutDone := make(chan struct{})

	go func() {
		defer close(stdoutDone)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)
		sent := false
		for scanner.Scan() {
			line := scanner.Text()
			if !sent {
				if info, ok := parseReadyBannerLine(line); ok {
					sent = true
					readyCh <- info
				}
			}
		}
		_, _ = io.Copy(io.Discard, stdout)
	}()

	go func() {
		defer close(cmdDone)
		var tail []string
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)
		for scanner.Scan() {
			line := scanner.Text()
			tail = append(tail, line)
			if len(tail) > 12 {
				tail = tail[1:]
			}
		}
		_, _ = io.Copy(io.Discard, stderr)
		<-stdoutDone
		var exitErr error
		if waitErr := cmd.Wait(); waitErr != nil {
			exitErr = fmt.Errorf("kernel exited (%v): %s", waitErr, strings.Join(tail, " | "))
		} else {
			exitErr = errors.New("kernel process exited unexpectedly")
		}
		select {
		case errCh <- exitErr:
		default:
		}
	}()

	select {
	case info := <-readyCh:
		if strings.TrimSpace(info.DataDir) != "" {
			k.mu.Lock()
			k.dataDir = info.DataDir
			k.mu.Unlock()
		}
		proxy, tr, err := buildKernelProxyWithCallbacks(info, nil)
		if err != nil {
			k.stop()
			k.setError(err)
			return err
		}
		k.mu.Lock()
		oldTr := k.proxyTransport
		k.mode = "local"
		k.ready = &info
		k.proxy = proxy
		k.proxyTransport = tr
		k.remoteConnected = false
		k.remoteLastError = ""
		k.lastErr = nil
		k.mu.Unlock()
		if oldTr != nil && oldTr != tr {
			oldTr.CloseIdleConnections()
		}
		return nil
	case exitErr := <-errCh:
		k.setError(exitErr)
		return exitErr
	case <-time.After(timeout):
		k.stop()
		tErr := errors.New("timed out waiting for Nisoo runtime startup")
		k.setError(tErr)
		return tErr
	}
}

func (k *kernelManager) setError(err error) {
	k.mu.Lock()
	k.lastErr = err
	k.mu.Unlock()
}

func (k *kernelManager) info() (kernelReadyInfo, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if k.ready == nil {
		return kernelReadyInfo{DataDir: k.dataDir}, false
	}
	return *k.ready, true
}

func (k *kernelManager) connectionMeta() (mode, remoteURL string) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if k.mode == "" {
		return "local", k.remoteURL
	}
	return k.mode, k.remoteURL
}

func (k *kernelManager) probeAndUpdateRemote(targetURL string) (remoteProbeResult, bool) {
	remoteTok := loadDesktopRemoteToken(k.dataDir)
	res := probeRemoteServerWithToken(targetURL, remoteTok)
	k.mu.Lock()
	if normalizeDesktopMode(k.mode) != "remote" || k.remoteURL != targetURL {
		k.mu.Unlock()
		return res, false
	}
	prevConnected := k.remoteConnected
	prevErr := k.remoteLastError
	prevEdition := k.remoteEdition
	prevContract := k.proSyncContract
	prevHasTok := k.hasRemoteToken
	prevAuthReq := k.authRequired
	prevAuthVer := k.authVerified

	k.remoteLastChecked = time.Now()
	k.remoteLatencyMs = res.LatencyMs
	k.hasRemoteToken = remoteTok != ""
	if res.OK {
		k.remoteConnected = true
		k.remoteLastError = ""
		k.authRequired = res.AuthRequired
		k.authVerified = res.AuthVerified
		if res.Version != "" {
			k.remoteVersion = res.Version
		}
		if res.Edition != "" {
			k.remoteEdition = res.Edition
		}
		if res.ProSyncContract != "" {
			k.proSyncContract = res.ProSyncContract
		}
		if len(res.Capabilities) > 0 {
			k.remoteCapabilities = append([]string(nil), res.Capabilities...)
		}
	} else {
		k.remoteConnected = false
		k.remoteLastError = res.Message
		k.authVerified = false
	}
	changed := prevConnected != k.remoteConnected ||
		prevErr != k.remoteLastError ||
		prevEdition != k.remoteEdition ||
		prevContract != k.proSyncContract ||
		prevHasTok != k.hasRemoteToken ||
		prevAuthReq != k.authRequired ||
		prevAuthVer != k.authVerified
	dataDir := k.dataDir
	edition := k.remoteEdition
	contract := k.proSyncContract
	caps := append([]string(nil), k.remoteCapabilities...)
	k.mu.Unlock()

	if res.OK && dataDir != "" && (edition != prevEdition || contract != prevContract) {
		cfg := loadDesktopModeConfig(dataDir)
		cfg.RemoteEdition = edition
		cfg.ProSyncContract = contract
		cfg.RemoteCapabilities = caps
		_ = saveDesktopModeConfig(dataDir, cfg)
	}
	if changed {
		k.emitStatusSnapshot()
	}
	return res, changed
}

func (k *kernelManager) reconnectRemote() (remoteProbeResult, error) {
	k.mu.RLock()
	mode := normalizeDesktopMode(k.mode)
	remoteURL := k.remoteURL
	hasProxy := k.proxy != nil
	k.mu.RUnlock()

	if mode != "remote" {
		if !hasProxy {
			if err := k.startLocal(30 * time.Second); err != nil {
				return remoteProbeResult{OK: false, Message: err.Error()}, err
			}
		}
		return remoteProbeResult{OK: true, DeploymentMode: deploymentDesktopStandalone, Message: "当前处于本地独立内核模式"}, nil
	}
	if remoteURL == "" {
		return remoteProbeResult{OK: false, Message: "未配置远端 PRO 服务器地址"}, errors.New("missing remote server url")
	}
	if !hasProxy {
		remoteTok := loadDesktopRemoteToken(k.dataDir)
		info := kernelReadyInfo{
			Ready:       true,
			AdminURL:    remoteURL,
			DataDir:     k.dataDir,
			Version:     "remote",
			RemoteToken: remoteTok,
		}
		proxy, tr, err := buildKernelProxyWithCallbacks(info, func(ok bool, errMsg string) {
			k.recordProxyHealth(true, ok, errMsg)
		})
		if err == nil {
			k.mu.Lock()
			oldTr := k.proxyTransport
			k.ready = &info
			k.proxy = proxy
			k.proxyTransport = tr
			k.hasRemoteToken = remoteTok != ""
			k.mu.Unlock()
			if oldTr != nil && oldTr != tr {
				oldTr.CloseIdleConnections()
			}
		}
	}
	res, _ := k.probeAndUpdateRemote(remoteURL)
	k.emitStatusSnapshot()
	if !res.OK {
		return res, errors.New(res.Message)
	}
	return res, nil
}

func (k *kernelManager) runRemoteHealthLoop(stopCh <-chan struct{}) {
	var timer *time.Timer
	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
		}
	}
	defer stopTimer()

	backoff := 3 * time.Second
	for {
		k.mu.RLock()
		isRemote := normalizeDesktopMode(k.mode) == "remote"
		remoteURL := k.remoteURL
		paused := k.backgroundPaused || k.powerSuspended
		connected := k.remoteConnected
		k.mu.RUnlock()

		if !isRemote || remoteURL == "" || paused {
			stopTimer()
			select {
			case <-stopCh:
				return
			case <-k.healthWakeCh:
				backoff = 3 * time.Second
				continue
			}
		}

		interval := 30 * time.Second
		if !connected {
			interval = backoff
		} else {
			backoff = 3 * time.Second
		}
		stopTimer()
		timer = time.NewTimer(interval)

		select {
		case <-stopCh:
			return
		case <-k.healthWakeCh:
			// Immediate re-evaluation on wake / reconnect / mode change.
			k.mu.RLock()
			stillRemote := normalizeDesktopMode(k.mode) == "remote" && !k.backgroundPaused && !k.powerSuspended
			target := k.remoteURL
			k.mu.RUnlock()
			if stillRemote && target != "" {
				res, _ := k.probeAndUpdateRemote(target)
				if res.OK {
					backoff = 3 * time.Second
				}
			}
		case <-timer.C:
			res, _ := k.probeAndUpdateRemote(remoteURL)
			if res.OK {
				backoff = 3 * time.Second
			} else if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
		}
	}
}

func (k *kernelManager) applyConnectionMode(mode, remoteURL, remoteToken string, clearToken bool) error {
	k.switchMu.Lock()
	defer k.switchMu.Unlock()
	nextMode := normalizeDesktopMode(mode)
	cfg := loadDesktopModeConfig(k.dataDir)
	if nextMode == "remote" {
		cleanRemote, err := normalizeHTTPBaseURL(remoteURL)
		if err != nil {
			return err
		}
		if err := saveDesktopRemoteToken(k.dataDir, remoteToken, clearToken); err != nil {
			return err
		}
		remoteTok := loadDesktopRemoteToken(k.dataDir)
		probe := probeRemoteServerWithToken(cleanRemote, remoteTok)
		info := kernelReadyInfo{
			Ready:       true,
			AdminURL:    cleanRemote,
			DataDir:     k.dataDir,
			Version:     firstNonEmpty(probe.Version, "remote"),
			RemoteToken: remoteTok,
		}
		proxy, tr, err := buildKernelProxyWithCallbacks(info, func(ok bool, errMsg string) {
			k.recordProxyHealth(true, ok, errMsg)
		})
		if err != nil {
			return err
		}
		cfg.Mode = "remote"
		cfg.DeploymentMode = deploymentServerDesktopPRO
		cfg.RemoteURL = cleanRemote
		if probe.OK {
			cfg.RemoteEdition = probe.Edition
			cfg.ProSyncContract = probe.ProSyncContract
			cfg.RemoteCapabilities = append([]string(nil), probe.Capabilities...)
		}
		if err := saveDesktopModeConfig(k.dataDir, cfg); err != nil {
			return err
		}
		k.stopActive()
		k.mu.Lock()
		oldTr := k.proxyTransport
		k.mode = "remote"
		k.remoteURL = cleanRemote
		k.ready = &info
		k.proxy = proxy
		k.proxyTransport = tr
		k.remoteConnected = probe.OK
		k.remoteVersion = probe.Version
		k.remoteEdition = cfg.RemoteEdition
		k.proSyncContract = cfg.ProSyncContract
		k.remoteCapabilities = append([]string(nil), cfg.RemoteCapabilities...)
		k.remoteLatencyMs = probe.LatencyMs
		k.remoteLastChecked = time.Now()
		k.hasRemoteToken = remoteTok != ""
		k.authRequired = probe.AuthRequired
		k.authVerified = probe.AuthVerified
		if probe.OK {
			k.remoteLastError = ""
		} else {
			k.remoteLastError = probe.Message
		}
		k.lastErr = nil
		k.mu.Unlock()
		if oldTr != nil && oldTr != tr {
			oldTr.CloseIdleConnections()
		}
		k.wakeHealthLoop()
		k.emitStatusSnapshot()
		return nil
	}

	if strings.TrimSpace(remoteURL) != "" {
		if cleanRemote, err := normalizeHTTPBaseURL(remoteURL); err == nil {
			cfg.RemoteURL = cleanRemote
		}
	}
	cfg.Mode = "local"
	cfg.DeploymentMode = deploymentDesktopStandalone
	k.mu.RLock()
	alreadyLocalRunning := k.mode == "local" && k.cmd != nil && k.proxy != nil
	k.mu.RUnlock()

	// A cloud-only install may have no local kernel. Keep the live proxy and
	// saved connection untouched until the replacement is actually ready.
	var candidate *kernelManager
	if !alreadyLocalRunning {
		candidate = &kernelManager{dataDir: k.dataDir}
		if err := candidate.startLocal(30 * time.Second); err != nil {
			return err
		}
	}
	if err := saveDesktopRemoteToken(k.dataDir, remoteToken, clearToken); err != nil {
		if candidate != nil {
			candidate.stop()
		}
		return err
	}
	if err := saveDesktopModeConfig(k.dataDir, cfg); err != nil {
		if candidate != nil {
			candidate.stop()
		}
		return err
	}

	k.mu.Lock()
	var oldTr *http.Transport
	if candidate != nil {
		oldTr = k.proxyTransport
		k.cmd, k.cmdDone, k.ready = candidate.cmd, candidate.cmdDone, candidate.ready
		k.proxy, k.proxyTransport = candidate.proxy, candidate.proxyTransport
	}
	k.mode = "local"
	k.lastErr = nil
	k.remoteURL = cfg.RemoteURL
	k.remoteConnected = false
	k.remoteLastError = ""
	k.authRequired = false
	k.authVerified = false
	k.hasRemoteToken = hasDesktopRemoteToken(k.dataDir)
	k.mu.Unlock()
	if oldTr != nil {
		oldTr.CloseIdleConnections()
	}
	k.wakeHealthLoop()
	k.emitStatusSnapshot()
	return nil
}

func (k *kernelManager) stop() {
	k.switchMu.Lock()
	defer k.switchMu.Unlock()
	k.stopActive()
}

func (k *kernelManager) stopActive() {
	k.mu.Lock()
	cmd := k.cmd
	done := k.cmdDone
	k.cmd = nil
	k.cmdDone = nil
	oldTr := k.proxyTransport
	k.proxyTransport = nil
	k.mu.Unlock()
	if oldTr != nil {
		oldTr.CloseIdleConnections()
	}
	if cmd != nil && cmd.Process != nil {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			_ = cmd.Process.Kill()
		}
		if done != nil {
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = cmd.Process.Kill()
				select {
				case <-done:
				case <-time.After(1 * time.Second):
				}
			}
		}
	}
}

type desktopSessionHolder struct {
	mu             sync.Mutex
	fetchMu        sync.Mutex
	bootURL        string
	remoteLoginURL string
	remoteOrigin   string
	remoteToken    string
	session        string
	loginFailed    atomic.Bool
	client         *http.Client
}

func (h *desktopSessionHolder) get() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.session
}

func (h *desktopSessionHolder) clear() {
	h.mu.Lock()
	h.session = ""
	h.mu.Unlock()
}

func (h *desktopSessionHolder) getOrFetch() string {
	h.mu.Lock()
	if h.session != "" {
		sess := h.session
		h.mu.Unlock()
		return sess
	}
	h.mu.Unlock()

	h.fetchMu.Lock()
	defer h.fetchMu.Unlock()

	h.mu.Lock()
	if h.session != "" {
		sess := h.session
		h.mu.Unlock()
		return sess
	}
	bootURL := h.bootURL
	remoteLoginURL := h.remoteLoginURL
	remoteOrigin := h.remoteOrigin
	remoteToken := h.remoteToken
	client := h.client
	h.mu.Unlock()

	if bootURL == "" && (remoteLoginURL == "" || remoteToken == "" || h.loginFailed.Load()) {
		return ""
	}
	if client == nil {
		client = &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	var resp *http.Response
	var err error
	if bootURL != "" {
		resp, err = client.Get(bootURL)
	} else {
		bodyBytes, _ := json.Marshal(map[string]string{"token": remoteToken})
		req, reqErr := http.NewRequest(http.MethodPost, remoteLoginURL, strings.NewReader(string(bodyBytes)))
		if reqErr != nil {
			return ""
		}
		req.Header.Set("Content-Type", "application/json")
		if remoteOrigin != "" {
			req.Header.Set("Origin", remoteOrigin)
			req.Header.Set("Referer", remoteOrigin+"/")
		}
		resp, err = client.Do(req)
	}
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))

	if bootURL == "" && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests) {
		h.loginFailed.Store(true)
		return ""
	}

	var extracted string
	for _, c := range resp.Cookies() {
		if c.Name == "erdai_admin_session" && strings.TrimSpace(c.Value) != "" {
			extracted = strings.TrimSpace(c.Value)
			break
		}
	}
	if extracted != "" {
		h.mu.Lock()
		h.session = extracted
		h.mu.Unlock()
	} else if bootURL == "" && resp.StatusCode >= 400 {
		h.loginFailed.Store(true)
	}
	return extracted
}

func buildKernelProxy(info kernelReadyInfo) (http.Handler, error) {
	h, _, err := buildKernelProxyWithCallbacks(info, nil)
	return h, err
}

func buildKernelProxyWithCallbacks(info kernelReadyInfo, onHealth func(connected bool, errMsg string)) (http.Handler, *http.Transport, error) {
	target, err := url.Parse(info.AdminURL)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid kernel adminUrl %q: %w", info.AdminURL, err)
	}

	var bootURL string
	if strings.TrimSpace(info.BootPath) != "" {
		if strings.HasPrefix(info.BootPath, "http://") || strings.HasPrefix(info.BootPath, "https://") {
			bootURL = info.BootPath
		} else {
			bootPath := info.BootPath
			if !strings.HasPrefix(bootPath, "/") {
				bootPath = "/" + bootPath
			}
			bootURL = target.Scheme + "://" + target.Host + bootPath
		}
	}

	isRemoteTarget := info.BootPath == ""
	remoteToken := strings.TrimSpace(info.RemoteToken)
	tr := newProxyTransport()
	sessionHolder := &desktopSessionHolder{
		bootURL: bootURL,
		client: &http.Client{
			Timeout:   5 * time.Second,
			Transport: tr,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	if isRemoteTarget && remoteToken != "" {
		sessionHolder.remoteLoginURL = target.Scheme + "://" + target.Host + "/auth/login"
		sessionHolder.remoteOrigin = target.Scheme + "://" + target.Host
		sessionHolder.remoteToken = remoteToken
	}
	if bootURL != "" {
		_ = sessionHolder.getOrFetch()
	}

	var lastOKNotifyUnix atomic.Int64
	replaceSessionCookie := func(req *http.Request, session string) {
		session = strings.TrimSpace(session)
		if req == nil || session == "" {
			return
		}
		if c, cErr := req.Cookie("erdai_admin_session"); cErr == nil && strings.TrimSpace(c.Value) == session {
			return
		}
		existing := req.Cookies()
		req.Header.Del("Cookie")
		for _, c := range existing {
			if c != nil && c.Name != "erdai_admin_session" {
				req.AddCookie(c)
			}
		}
		req.AddCookie(&http.Cookie{Name: "erdai_admin_session", Value: session})
	}

	rp := httputil.NewSingleHostReverseProxy(target)
	rp.Transport = tr
	rp.FlushInterval = -1 // Flush SSE chunks immediately for real-time token streaming.
	origDirector := rp.Director
	rp.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = target.Host
		// The embedded WebView is not a remote proxy hop. Preserve any actual
		// forwarding chain, and keep cloud requests explicitly marked remote.
		if req.URL.Path == "/api/v1/system/native-assistants" || req.URL.Path == "/api/v1/jobs/workspace" {
			host, _, _ := net.SplitHostPort(req.RemoteAddr)
			if isRemoteTarget {
				req.Header.Set("Forwarded", "for=unknown")
			} else if net.ParseIP(target.Hostname()).IsLoopback() && net.ParseIP(host).IsLoopback() && req.Header.Get("X-Forwarded-For") == "" {
				req.Header["X-Forwarded-For"] = nil
			}
		}
		// Rewrite Origin/Referer to match target backend host for SameSite/CSRF checks.
		if origin := req.Header.Get("Origin"); origin != "" {
			req.Header.Set("Origin", target.Scheme+"://"+target.Host)
		}
		if ref := req.Header.Get("Referer"); ref != "" {
			if parsedRef, refErr := url.Parse(ref); refErr == nil {
				parsedRef.Scheme = target.Scheme
				parsedRef.Host = target.Host
				req.Header.Set("Referer", parsedRef.String())
			}
		}
		req.Header.Del("Sec-Fetch-Site")
		// Keep upstream HTML uncompressed and bypass 304 so Wails AssetServer always injects runtime scripts on "/".
		req.Header.Del("Accept-Encoding")
		if req.URL.Path == "/" || req.URL.Path == "/chat" || req.URL.Path == "/chat/" {
			req.Header.Del("If-None-Match")
			req.Header.Del("If-Modified-Since")
		}
		if bootURL != "" {
			if sess := sessionHolder.getOrFetch(); sess != "" {
				replaceSessionCookie(req, sess)
			}
		} else if isRemoteTarget && remoteToken != "" {
			if strings.TrimSpace(req.Header.Get("X-Erdai-Admin-Token")) == "" && strings.TrimSpace(req.Header.Get("Authorization")) == "" {
				req.Header.Set("X-Erdai-Admin-Token", remoteToken)
			}
			if sess := sessionHolder.getOrFetch(); sess != "" {
				replaceSessionCookie(req, sess)
			}
		}
	}
	rp.ModifyResponse = func(resp *http.Response) error {
		if resp.StatusCode == http.StatusUnauthorized {
			if bootURL != "" || (isRemoteTarget && !sessionHolder.loginFailed.Load()) {
				sessionHolder.clear()
				if freshSess := sessionHolder.getOrFetch(); freshSess != "" {
					resp.Header.Add("Set-Cookie", (&http.Cookie{
						Name:     "erdai_admin_session",
						Value:    freshSess,
						Path:     "/",
						HttpOnly: true,
						SameSite: http.SameSiteLaxMode,
					}).String())
				} else {
					resp.Header.Add("Set-Cookie", (&http.Cookie{
						Name:     "erdai_admin_session",
						Value:    "",
						Path:     "/",
						MaxAge:   -1,
						HttpOnly: true,
						SameSite: http.SameSiteLaxMode,
					}).String())
				}
			}
		}
		if onHealth != nil && resp.StatusCode < 500 {
			nowSec := time.Now().Unix()
			prev := lastOKNotifyUnix.Load()
			if nowSec-prev >= 5 && lastOKNotifyUnix.CompareAndSwap(prev, nowSec) {
				onHealth(true, "")
			}
		}
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "text/event-stream") {
			// Enforce zero-buffering for SSE across proxies and WebView2.
			resp.Header.Set("Cache-Control", "no-cache, no-transform")
			resp.Header.Set("X-Accel-Buffering", "no")
			resp.Header.Del("ETag")
		} else if strings.Contains(ct, "text/html") {
			resp.Header.Set("Cache-Control", "no-store")
			resp.Header.Del("ETag")
			if csp := resp.Header.Get("Content-Security-Policy"); csp != "" &&
				strings.Contains(csp, "style-src 'self'") &&
				!strings.Contains(csp, "'unsafe-inline'") {
				resp.Header.Set(
					"Content-Security-Policy",
					strings.Replace(csp, "style-src 'self'", "style-src 'self' 'unsafe-inline'", 1),
				)
			}
		}
		return nil
	}
	rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, proxyErr error) {
		// Do not report client-initiated aborts (e.g. user stops streaming) as upstream failure.
		if errors.Is(proxyErr, context.Canceled) || (r != nil && r.Context().Err() != nil) {
			w.WriteHeader(499)
			return
		}
		if onHealth != nil {
			onHealth(false, proxyErr.Error())
		}
		if isRemoteTarget && r != nil && strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, renderRemoteOfflineHTML(target.String(), proxyErr.Error()))
			return
		}
		errCode := "kernel_unreachable"
		if isRemoteTarget {
			errCode = "remote_unreachable"
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, fmt.Sprintf(`{"error":{"code":%q,"message":%q,"recoverable":true}}`, errCode, proxyErr.Error()))
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/chat" || r.URL.Path == "/chat/") {
			if info.BootPath != "" {
				if sess := sessionHolder.getOrFetch(); sess != "" {
					if c, cErr := r.Cookie("erdai_admin_session"); cErr != nil || strings.TrimSpace(c.Value) != sess {
						http.SetCookie(w, &http.Cookie{
							Name:     "erdai_admin_session",
							Value:    sess,
							Path:     "/",
							HttpOnly: true,
							SameSite: http.SameSiteLaxMode,
						})
					}
				} else if c, cErr := r.Cookie("erdai_admin_session"); cErr != nil || strings.TrimSpace(c.Value) == "" {
					http.Redirect(w, r, info.BootPath, http.StatusFound)
					return
				}
			} else if isRemoteTarget && remoteToken != "" {
				if sess := sessionHolder.getOrFetch(); sess != "" {
					if c, cErr := r.Cookie("erdai_admin_session"); cErr != nil || strings.TrimSpace(c.Value) != sess {
						http.SetCookie(w, &http.Cookie{
							Name:     "erdai_admin_session",
							Value:    sess,
							Path:     "/",
							HttpOnly: true,
							SameSite: http.SameSiteLaxMode,
						})
					}
				}
			}
		}
		rp.ServeHTTP(w, r)
	}), tr, nil
}

func renderRemoteOfflineHTML(remoteURL, errMsg string) string {
	safeURL := html.EscapeString(remoteURL)
	safeErr := html.EscapeString(errMsg)
	return fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <title>PRO 服务器暂不可达 · Nisoo 桌面端</title>
  <style>
    body{margin:0;min-height:100vh;display:grid;place-items:center;font-family:"HarmonyOS Sans SC","Microsoft YaHei UI",system-ui,sans-serif;background:#fff;color:#111827}
    .box{max-width:440px;padding:28px;border:1px solid #e5e7eb;border-radius:16px;text-align:center}
    h1{margin:0 0 8px;font-size:17px}
    p{margin:6px 0;font-size:13px;color:#6b7280;line-height:1.6;word-break:break-word}
    .actions{margin-top:16px;display:flex;gap:10px;justify-content:center;flex-wrap:wrap}
    button{border:1px solid #e5e7eb;background:#fff;color:#111827;border-radius:999px;padding:8px 16px;font-size:12.5px;cursor:pointer}
    button.primary{background:#18181b;border-color:#18181b;color:#fff}
  </style>
</head>
<body>
  <div class="box">
    <h1>远端 PRO 服务器暂时无法连接</h1>
    <p>目标地址：%s</p>
    <p>%s</p>
    <p>本地系统托盘与快捷键仍在线，你可以重连 PRO 服务器、修改云端地址，或降级回本地独立模式。</p>
    <p id="offlineMsg" style="display:none;color:#dc2626"></p>
    <div class="actions">
      <button type="button" class="primary" onclick="reconnectPro()">重新连接 PRO</button>
      <button type="button" onclick="fallbackLocal()">降级为本地独立模式</button>
    </div>
  </div>
  <script>
    function reconnectPro(){
      var app = window.go && window.go.main && window.go.main.App;
      if(app && app.ReconnectRemoteServer){
        app.ReconnectRemoteServer().finally(function(){ location.replace('/?desktop=1'); });
      }else{ location.reload(); }
    }
    function fallbackLocal(){
      var app = window.go && window.go.main && window.go.main.App;
      if(app && app.SaveConnectionMode){
        app.SaveConnectionMode('local','').then(function(){
          location.replace('/?desktop=1');
        }).catch(function(err){
          var el = document.getElementById('offlineMsg');
          if(el){
            el.style.display = 'block';
            el.textContent = '切换本地模式失败。请确认使用完整桌面包，或重新连接云端。' + (err && err.message ? err.message : err);
          }
        });
      }
    }
  </script>
</body>
</html>`, safeURL, safeErr)
}

func (k *kernelManager) writeBootStatusJSON(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(k.bootStatus())
}

func (k *kernelManager) handler() http.Handler {
	uiHandler := localBundledUIHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if k.handleSafeModeRoutes(w, r) {
			return
		}
		switch r.URL.Path {
		case "/__desktop/boot-status":
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			k.writeBootStatusJSON(w)
			return
		case "/__desktop/retry":
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			k.retryStart()
			k.writeBootStatusJSON(w)
			return
		case "/__desktop/connect-remote":
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			var payload struct {
				RemoteURL   string `json:"remoteUrl"`
				RemoteToken string `json:"remoteToken"`
				ClearToken  bool   `json:"clearToken"`
			}
			if decErr := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&payload); decErr != nil {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "请求格式无效"})
				return
			}
			cleanRemote, normErr := normalizeHTTPBaseURL(payload.RemoteURL)
			if normErr != nil {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": normErr.Error()})
				return
			}
			if applyErr := k.applyConnectionMode("remote", cleanRemote, payload.RemoteToken, payload.ClearToken); applyErr != nil {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": applyErr.Error()})
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "remoteUrl": cleanRemote})
			return
		}

		k.mu.RLock()
		proxy := k.proxy
		mode := k.mode
		k.mu.RUnlock()

		if proxy != nil {
			// The headless cloud provides APIs only. Serve its UI from the desktop.
			if mode == "remote" && uiHandler != nil && !isBackendAPIPath(r.URL.Path) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
				uiHandler.ServeHTTP(w, r)
				return
			}
			proxy.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(embeddedSplashHTML)
	})
}
