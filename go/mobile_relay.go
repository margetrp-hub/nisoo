package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"nisoo-core/internal/relaye2e"

	"github.com/gorilla/websocket"
)

const (
	mobileRelayStatusPath     = "/api/v1/mobile-relay/status"
	mobileRelayEnablePath     = "/api/v1/mobile-relay/enable"
	mobileRelayDisablePath    = "/api/v1/mobile-relay/disable"
	mobileRelayRegeneratePath = "/api/v1/mobile-relay/regenerate"
	mobileRelayDevicesPrefix  = "/api/v1/mobile-relay/devices/"
	mobileRelayWSPath         = "/ws/mobile-relay/e2e"
	mobileDeviceHeader        = "X-Nisoo-Mobile-Device"
	maxRetiredConnectCodes    = 3
	retiredConnectCodeTTL     = 30 * 24 * time.Hour
)

type retiredConnectCode struct {
	Code      string `json:"code"`
	RetiredAt string `json:"retiredAt"`
}

type mobileRelayConfigRow struct {
	Enabled          bool
	E2EEnabled       bool
	LANDirectEnabled bool
	RelayURL         string
	ConnectCode      string
	RetiredCodes     []retiredConnectCode
	DesktopDeviceID  string
	UpdatedAt        string
}

type mobilePairedDevice struct {
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
	Platform   string `json:"platform"`
	LastRoute  string `json:"lastRoute"`
	LastSeenAt string `json:"lastSeenAt"`
	PairedAt   string `json:"pairedAt"`
	Connected  bool   `json:"connected"`
}

type activeMobileTunnel struct {
	id       string
	deviceID string
	route    string
	conn     *websocket.Conn
	ciph     *relaye2e.Cipher
	writeMu  sync.Mutex
}

func (t *activeMobileTunnel) sendEncrypted(frame any) error {
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	pkt, err := t.ciph.Seal(raw)
	if err != nil {
		return err
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	_ = t.conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
	return t.conn.WriteMessage(websocket.BinaryMessage, pkt)
}

func (t *activeMobileTunnel) closeWith(code int, reason string) {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	_ = t.conn.WriteControl(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(code, reason),
		time.Now().Add(2*time.Second),
	)
	_ = t.conn.Close()
}

type mobileRelayManager struct {
	mu       sync.RWMutex
	sessions map[string]*activeMobileTunnel // tunnelID -> session
}

func newMobileRelayManager() *mobileRelayManager {
	return &mobileRelayManager{sessions: map[string]*activeMobileTunnel{}}
}

func (a *AgentRuntime) mobileRelayMgr() *mobileRelayManager {
	a.mobileRelayOnce.Do(func() {
		a.mobileRelay = newMobileRelayManager()
	})
	return a.mobileRelay
}

func ensureMobileRelaySchema(db *sql.DB) error {
	if db == nil {
		return nil
	}
	const ddl = `
CREATE TABLE IF NOT EXISTS mobile_relay_config (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	enabled INTEGER NOT NULL DEFAULT 0,
	e2e_enabled INTEGER NOT NULL DEFAULT 1,
	lan_direct_enabled INTEGER NOT NULL DEFAULT 1,
	relay_url TEXT NOT NULL DEFAULT '',
	connect_code_enc TEXT NOT NULL DEFAULT '',
	retired_codes_json TEXT NOT NULL DEFAULT '[]',
	desktop_device_id TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS mobile_paired_devices (
	device_id TEXT PRIMARY KEY,
	device_name TEXT NOT NULL DEFAULT '',
	platform TEXT NOT NULL DEFAULT '',
	last_route TEXT NOT NULL DEFAULT 'lan',
	last_seen_at TEXT NOT NULL DEFAULT '',
	paired_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS mobile_revoked_devices (
	device_id TEXT PRIMARY KEY,
	revoked_at TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT ''
);`
	_, err := db.Exec(ddl)
	return err
}

func (a *AgentRuntime) sealRelaySecret(plain string) string {
	if plain == "" || a == nil || a.aead == nil {
		return plain
	}
	nonce := make([]byte, a.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return plain
	}
	ct := a.aead.Seal(nonce, nonce, []byte(plain), []byte("nisoo-mobile-relay-code"))
	return "enc:" + base64.RawURLEncoding.EncodeToString(ct)
}

func (a *AgentRuntime) openRelaySecret(stored string) string {
	if !strings.HasPrefix(stored, "enc:") {
		return stored
	}
	if a == nil || a.aead == nil {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(stored, "enc:"))
	if err != nil || len(raw) <= a.aead.NonceSize() {
		return ""
	}
	nonce := raw[:a.aead.NonceSize()]
	pt, err := a.aead.Open(nil, nonce, raw[a.aead.NonceSize():], []byte("nisoo-mobile-relay-code"))
	if err != nil {
		return ""
	}
	return string(pt)
}

func randomDesktopDeviceID() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return "desk-" + hex.EncodeToString(buf)
}

func (a *AgentRuntime) loadOrInitMobileRelayConfig(ctx context.Context) (mobileRelayConfigRow, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return mobileRelayConfigRow{}, errors.New("config store unavailable")
	}
	if err := ensureMobileRelaySchema(a.configStore.db); err != nil {
		return mobileRelayConfigRow{}, err
	}
	var (
		enabledInt, e2eInt, lanInt              int
		relayURL, codeEnc, retiredJSON, deskID  string
		updatedAt                               string
	)
	err := a.configStore.db.QueryRowContext(ctx, `
		SELECT enabled, e2e_enabled, lan_direct_enabled, relay_url, connect_code_enc, retired_codes_json, desktop_device_id, updated_at
		FROM mobile_relay_config WHERE id = 1
	`).Scan(&enabledInt, &e2eInt, &lanInt, &relayURL, &codeEnc, &retiredJSON, &deskID, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		deskID = randomDesktopDeviceID()
		now := mgmtNow()
		_, insErr := a.configStore.db.ExecContext(ctx, `
			INSERT INTO mobile_relay_config (id, enabled, e2e_enabled, lan_direct_enabled, relay_url, connect_code_enc, retired_codes_json, desktop_device_id, updated_at)
			VALUES (1, 0, 1, 1, '', '', '[]', ?, ?)
		`, deskID, now)
		if insErr != nil {
			return mobileRelayConfigRow{}, insErr
		}
		return mobileRelayConfigRow{
			Enabled:          false,
			E2EEnabled:       true,
			LANDirectEnabled: true,
			DesktopDeviceID:  deskID,
			UpdatedAt:        now,
		}, nil
	}
	if err != nil {
		return mobileRelayConfigRow{}, err
	}
	var retired []retiredConnectCode
	_ = json.Unmarshal([]byte(retiredJSON), &retired)
	// Prune retired codes older than 30 days
	cutoff := time.Now().UTC().Add(-retiredConnectCodeTTL)
	activeRetired := make([]retiredConnectCode, 0, len(retired))
	for _, item := range retired {
		t, pErr := time.Parse(time.RFC3339Nano, item.RetiredAt)
		if pErr != nil {
			t, pErr = time.Parse(time.RFC3339, item.RetiredAt)
		}
		if pErr == nil && t.After(cutoff) {
			plain := a.openRelaySecret(item.Code)
			if plain != "" {
				activeRetired = append(activeRetired, retiredConnectCode{Code: plain, RetiredAt: item.RetiredAt})
			}
		}
	}
	if deskID == "" {
		deskID = randomDesktopDeviceID()
	}
	return mobileRelayConfigRow{
		Enabled:          enabledInt != 0,
		E2EEnabled:       e2eInt != 0,
		LANDirectEnabled: lanInt != 0,
		RelayURL:         strings.TrimSpace(relayURL),
		ConnectCode:      a.openRelaySecret(codeEnc),
		RetiredCodes:     activeRetired,
		DesktopDeviceID:  deskID,
		UpdatedAt:        updatedAt,
	}, nil
}

func (a *AgentRuntime) saveMobileRelayConfig(ctx context.Context, cfg mobileRelayConfigRow) error {
	if err := ensureMobileRelaySchema(a.configStore.db); err != nil {
		return err
	}
	if len(cfg.RetiredCodes) > maxRetiredConnectCodes {
		cfg.RetiredCodes = cfg.RetiredCodes[len(cfg.RetiredCodes)-maxRetiredConnectCodes:]
	}
	sealedRetired := make([]retiredConnectCode, 0, len(cfg.RetiredCodes))
	for _, r := range cfg.RetiredCodes {
		sealedRetired = append(sealedRetired, retiredConnectCode{
			Code:      a.sealRelaySecret(r.Code),
			RetiredAt: r.RetiredAt,
		})
	}
	retiredBytes, _ := json.Marshal(sealedRetired)
	now := mgmtNow()
	_, err := a.configStore.db.ExecContext(ctx, `
		INSERT INTO mobile_relay_config (id, enabled, e2e_enabled, lan_direct_enabled, relay_url, connect_code_enc, retired_codes_json, desktop_device_id, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			enabled = excluded.enabled,
			e2e_enabled = excluded.e2e_enabled,
			lan_direct_enabled = excluded.lan_direct_enabled,
			relay_url = excluded.relay_url,
			connect_code_enc = excluded.connect_code_enc,
			retired_codes_json = excluded.retired_codes_json,
			desktop_device_id = excluded.desktop_device_id,
			updated_at = excluded.updated_at
	`, boolInt(cfg.Enabled), boolInt(cfg.E2EEnabled), boolInt(cfg.LANDirectEnabled),
		strings.TrimSpace(cfg.RelayURL), a.sealRelaySecret(cfg.ConnectCode),
		string(retiredBytes), cfg.DesktopDeviceID, now)
	return err
}

func detectLocalLANURLs(r *http.Request) []string {
	port := "8080"
	scheme := "http"
	if r != nil {
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		if _, p, err := net.SplitHostPort(r.Host); err == nil && p != "" {
			port = p
		}
	}
	out := make([]string, 0, 3)
	seen := map[string]bool{}
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			lowerName := strings.ToLower(iface.Name)
			if strings.Contains(lowerName, "vethernet") || strings.Contains(lowerName, "docker") || strings.Contains(lowerName, "wsl") || strings.Contains(lowerName, "vmware") || strings.Contains(lowerName, "tun") || strings.Contains(lowerName, "tap") || strings.Contains(lowerName, "clash") || strings.Contains(lowerName, "mihomo") || strings.Contains(lowerName, "sing") || strings.Contains(lowerName, "meta") || strings.Contains(lowerName, "loopback") {
				continue
			}
			addrs, aErr := iface.Addrs()
			if aErr != nil {
				continue
			}
			for _, addr := range addrs {
				ipNet, ok := addr.(*net.IPNet)
				if !ok || ipNet.IP == nil {
					continue
				}
				ip4 := ipNet.IP.To4()
				if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
					continue
				}
				// Skip RFC 2544 / virtual TUN proxy range 198.18.0.0/15 (Clash/mihomo/sing-box)
				if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
					continue
				}
				u := fmt.Sprintf("%s://%s:%s", scheme, ip4.String(), port)
				if !seen[u] {
					seen[u] = true
					out = append(out, u)
				}
			}
		}
	}
	if len(out) == 0 && r != nil && strings.TrimSpace(r.Host) != "" {
		out = append(out, fmt.Sprintf("%s://%s", scheme, strings.TrimSpace(r.Host)))
	}
	return out
}

func buildMobilePairingURI(cfg mobileRelayConfigRow, lanURLs []string) string {
	if !cfg.Enabled || cfg.ConnectCode == "" {
		return ""
	}
	q := url.Values{}
	if cfg.RelayURL != "" {
		q.Set("u", cfg.RelayURL)
	} else if len(lanURLs) > 0 {
		q.Set("u", lanURLs[0])
	}
	if cfg.LANDirectEnabled && len(lanURLs) > 0 {
		q.Set("lan", lanURLs[0])
	}
	q.Set("k", cfg.ConnectCode)
	if cfg.E2EEnabled {
		q.Set("e2e", "1")
	} else {
		q.Set("e2e", "0")
	}
	q.Set("v", "1")
	return "nisoo://connect?" + q.Encode()
}

func (a *AgentRuntime) listPairedMobileDevices(ctx context.Context) ([]mobilePairedDevice, error) {
	if err := ensureMobileRelaySchema(a.configStore.db); err != nil {
		return nil, err
	}
	mgr := a.mobileRelayMgr()
	connectedSet := map[string]bool{}
	mgr.mu.RLock()
	for _, s := range mgr.sessions {
		connectedSet[s.deviceID] = true
	}
	mgr.mu.RUnlock()

	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx, `
		SELECT device_id, device_name, platform, last_route, last_seen_at, paired_at
		FROM mobile_paired_devices ORDER BY last_seen_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []mobilePairedDevice{}
	for rows.Next() {
		var d mobilePairedDevice
		if scanErr := rows.Scan(&d.DeviceID, &d.DeviceName, &d.Platform, &d.LastRoute, &d.LastSeenAt, &d.PairedAt); scanErr == nil {
			d.Connected = connectedSet[d.DeviceID]
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

func (a *AgentRuntime) isMobileDeviceRevoked(ctx context.Context, deviceID string) bool {
	if deviceID == "" || a == nil || a.configStore == nil || a.configStore.db == nil {
		return false
	}
	var count int
	_ = a.configStore.readOrPrimaryDB().QueryRowContext(ctx, `SELECT count(*) FROM mobile_revoked_devices WHERE device_id = ?`, deviceID).Scan(&count)
	return count > 0
}

func (a *AgentRuntime) mobileRelayStatusPayload(ctx context.Context, r *http.Request) (map[string]any, error) {
	cfg, err := a.loadOrInitMobileRelayConfig(ctx)
	if err != nil {
		return nil, err
	}
	lanURLs := detectLocalLANURLs(r)
	pairingURI := buildMobilePairingURI(cfg, lanURLs)
	qrDataURI := ""
	routingTokenHash := ""
	if pairingURI != "" {
		if svgURI, qrErr := relaye2e.RenderQRSVGDataURI(pairingURI); qrErr == nil {
			qrDataURI = svgURI
		}
		if rt, rtErr := relaye2e.DeriveRoutingToken(cfg.ConnectCode); rtErr == nil {
			routingTokenHash = relaye2e.RoutingTokenHash(rt)
		}
	}
	devices, _ := a.listPairedMobileDevices(ctx)
	var pendingApprovals int
	_ = a.configStore.readOrPrimaryDB().QueryRowContext(ctx, `SELECT count(*) FROM execution_receipts WHERE kind IN ('approval_card','decision_card') AND state IN ('pending','waiting_human')`).Scan(&pendingApprovals)

	return map[string]any{
		"enabled":               cfg.Enabled,
		"e2eEnabled":            cfg.E2EEnabled,
		"lanDirectEnabled":      cfg.LANDirectEnabled,
		"relayUrl":              cfg.RelayURL,
		"desktopDeviceId":       cfg.DesktopDeviceID,
		"lanAddresses":          lanURLs,
		"pairingUri":            pairingURI,
		"qrSvgDataUri":          qrDataURI,
		"routingTokenHash":      routingTokenHash,
		"pairedDevices":         devices,
		"retiredCodeCount":      len(cfg.RetiredCodes),
		"pendingApprovalsCount": pendingApprovals,
		"updatedAt":             cfg.UpdatedAt,
	}, nil
}

func (a *AgentRuntime) disconnectMobileTunnels(deviceID string, code int, reason string) {
	mgr := a.mobileRelayMgr()
	var toClose []*activeMobileTunnel
	mgr.mu.Lock()
	for tid, sess := range mgr.sessions {
		if deviceID == "" || sess.deviceID == deviceID {
			toClose = append(toClose, sess)
			delete(mgr.sessions, tid)
		}
	}
	mgr.mu.Unlock()
	for _, sess := range toClose {
		sess.closeWith(code, reason)
	}
}

// broadcastMobileRelayEvent pushes real-time notifications (e.g. approval_needed)
// over all active E2E encrypted mobile tunnels.
func (a *AgentRuntime) broadcastMobileRelayEvent(eventType string, payload map[string]any) {
	if a == nil || a.mobileRelay == nil {
		return
	}
	mgr := a.mobileRelay
	mgr.mu.RLock()
	targets := make([]*activeMobileTunnel, 0, len(mgr.sessions))
	for _, s := range mgr.sessions {
		targets = append(targets, s)
	}
	mgr.mu.RUnlock()
	if len(targets) == 0 {
		return
	}
	frame := map[string]any{
		"t":       "push",
		"event":   eventType,
		"payload": payload,
		"ts":      time.Now().UTC().Format(time.RFC3339),
	}
	for _, s := range targets {
		_ = s.sendEncrypted(frame)
	}
}

func (a *AgentRuntime) handleMobileRelayManagement(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()

	switch {
	case path == mobileRelayStatusPath:
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		payload, err := a.mobileRelayStatusPayload(ctx, r)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, payload)
		return nil

	case path == mobileRelayEnablePath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			RelayURL         *string `json:"relayUrl"`
			E2EEnabled       *bool   `json:"e2eEnabled"`
			LANDirectEnabled *bool   `json:"lanDirectEnabled"`
		}
		if r.ContentLength != 0 {
			_, _ = decodeCoreObject(r, coreFieldSet("relayUrl", "e2eEnabled", "lanDirectEnabled"), "mobile relay enable", &body)
		}
		cfg, err := a.loadOrInitMobileRelayConfig(ctx)
		if err != nil {
			return err
		}
		cfg.Enabled = true
		if body.E2EEnabled != nil {
			cfg.E2EEnabled = *body.E2EEnabled
		}
		if body.LANDirectEnabled != nil {
			cfg.LANDirectEnabled = *body.LANDirectEnabled
		}
		if body.RelayURL != nil {
			u := strings.TrimRight(strings.TrimSpace(*body.RelayURL), "/")
			if u != "" {
				parsed, pErr := url.Parse(u)
				if pErr != nil || (parsed.Scheme != "https" && parsed.Scheme != "http" && parsed.Scheme != "wss" && parsed.Scheme != "ws") || parsed.Host == "" {
					return coreInvalid("中继地址必须是有效的 http(s):// 或 ws(s):// URL")
				}
			}
			cfg.RelayURL = u
		}
		if cfg.ConnectCode == "" {
			code, genErr := relaye2e.GenerateConnectCode()
			if genErr != nil {
				return genErr
			}
			cfg.ConnectCode = code
		}
		if err := a.saveMobileRelayConfig(ctx, cfg); err != nil {
			return err
		}
		payload, err := a.mobileRelayStatusPayload(ctx, r)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, payload)
		return nil

	case path == mobileRelayDisablePath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		cfg, err := a.loadOrInitMobileRelayConfig(ctx)
		if err != nil {
			return err
		}
		cfg.Enabled = false
		if err := a.saveMobileRelayConfig(ctx, cfg); err != nil {
			return err
		}
		a.disconnectMobileTunnels("", websocket.CloseNormalClosure, "relay_disabled")
		payload, err := a.mobileRelayStatusPayload(ctx, r)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, payload)
		return nil

	case path == mobileRelayRegeneratePath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		cfg, err := a.loadOrInitMobileRelayConfig(ctx)
		if err != nil {
			return err
		}
		if cfg.ConnectCode != "" {
			cfg.RetiredCodes = append(cfg.RetiredCodes, retiredConnectCode{
				Code:      cfg.ConnectCode,
				RetiredAt: mgmtNow(),
			})
		}
		newCode, genErr := relaye2e.GenerateConnectCode()
		if genErr != nil {
			return genErr
		}
		cfg.ConnectCode = newCode
		cfg.Enabled = true
		if err := a.saveMobileRelayConfig(ctx, cfg); err != nil {
			return err
		}
		a.disconnectMobileTunnels("", 4409, "pairing-replaced")
		payload, err := a.mobileRelayStatusPayload(ctx, r)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, payload)
		return nil

	case strings.HasPrefix(path, mobileRelayDevicesPrefix):
		if r.Method != http.MethodDelete {
			return mgmtMethodNotAllowed()
		}
		// Security invariant (matching Alma mobilerelay/phones.go): only desktop may revoke devices.
		if strings.TrimSpace(r.Header.Get(mobileDeviceHeader)) != "" {
			return &coreAPIError{
				status:  http.StatusForbidden,
				code:    "desktop_only",
				message: "移除已配对设备仅允许在桌面端执行。",
			}
		}
		deviceID := strings.TrimSpace(strings.TrimPrefix(path, mobileRelayDevicesPrefix))
		if deviceID == "" || strings.Contains(deviceID, "/") {
			return coreInvalid("无效的设备编号")
		}
		if err := ensureMobileRelaySchema(a.configStore.db); err != nil {
			return err
		}
		now := mgmtNow()
		tx, err := a.configStore.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, `
			INSERT INTO mobile_revoked_devices (device_id, revoked_at, reason) VALUES (?, ?, 'revoked_by_desktop')
			ON CONFLICT(device_id) DO UPDATE SET revoked_at = excluded.revoked_at, reason = excluded.reason
		`, deviceID, now)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM mobile_paired_devices WHERE device_id = ?`, deviceID)
		if err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		a.disconnectMobileTunnels(deviceID, 4403, "device_revoked")
		mgmtWriteData(w, http.StatusOK, map[string]any{"deviceId": deviceID, "revoked": true})
		return nil
	}

	return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "route not found"}
}

var mobileRelayWSUpgrader = websocket.Upgrader{
	ReadBufferSize:  8192,
	WriteBufferSize: 8192,
	CheckOrigin: func(r *http.Request) bool {
		// Mutual E2E cryptographic handshake with 256-bit connectCode authenticates every peer.
		return true
	},
}

func isAllowedMobileTunnelRoute(method, path string) bool {
	m := strings.ToUpper(strings.TrimSpace(method))
	p := strings.SplitN(strings.TrimSpace(path), "?", 2)[0]
	switch {
	case m == http.MethodGet && p == "/healthz":
		return true
	case m == http.MethodGet && p == executionReceiptsPath:
		return true
	case m == http.MethodPost && (p == approvalsDecidePath || p == decisionsAnswerPath):
		return true
	case (m == http.MethodGet || m == http.MethodPost) && (p == "/api/v1/chat/sessions" || strings.HasPrefix(p, "/api/v1/chat/sessions/")):
		return true
	case m == http.MethodPost && p == "/api/v1/mobile/chat":
		return true
	case m == http.MethodGet && p == "/api/v1/companion/state":
		return true
	default:
		return false
	}
}

// handleMobileRelayWS upgrades `/ws/mobile-relay/e2e`, completes the P-256 + HKDF + AES-256-GCM
// mutual handshake using the desktop's 256-bit connectCode, and proxies allowlisted mobile
// requests (status, chat, approvals) over the encrypted tunnel.
func (a *AgentRuntime) handleMobileRelayWS(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != mobileRelayWSPath {
		return false
	}
	if a == nil || a.configStore == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return true
	}
	cfg, err := a.loadOrInitMobileRelayConfig(r.Context())
	if err != nil || !cfg.Enabled || cfg.ConnectCode == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": map[string]string{"code": "relay_disabled", "message": "桌面端尚未开启手机配对"},
		})
		return true
	}

	conn, err := mobileRelayWSUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return true
	}
	defer conn.Close()

	// Step 1: Read initiator `hi`
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, hiRaw, err := conn.ReadMessage()
	if err != nil {
		return true
	}
	var clientHi relaye2e.HandshakeHi
	if err := json.Unmarshal(hiRaw, &clientHi); err != nil || clientHi.Type != "hi" {
		_ = conn.WriteJSON(relaye2e.HandshakeErr{Type: "err", Code: "bad_handshake", Message: "无效握手消息"})
		return true
	}
	deviceID := truncateRunes(strings.TrimSpace(clientHi.DeviceID), 64)
	if deviceID == "" {
		deviceID = "mob-anon"
	}
	deviceName := truncateRunes(strings.TrimSpace(clientHi.Name), 64)
	if deviceName == "" {
		deviceName = "移动设备"
	}
	route := strings.ToLower(strings.TrimSpace(clientHi.Route))
	if route != "relay" {
		route = "lan"
	}

	// Reject revoked devices immediately before deriving session keys.
	if a.isMobileDeviceRevoked(r.Context(), deviceID) {
		_ = conn.WriteJSON(relaye2e.HandshakeErr{
			Type:    "err",
			Code:    "device_revoked",
			Message: "该设备已在桌面端被移除，请重新扫码配对",
		})
		return true
	}

	// Step 2: Responder hello (`hi` + `cr`)
	serverHi, expectedCI, ciph, err := relaye2e.ResponderHello(clientHi, cfg.ConnectCode, cfg.DesktopDeviceID)
	if err != nil {
		_ = conn.WriteJSON(relaye2e.HandshakeErr{Type: "err", Code: "bad_key", Message: "握手密钥无效"})
		return true
	}
	if err := conn.WriteJSON(serverHi); err != nil {
		return true
	}

	// Step 3: Read client `ok` + verify `ci`
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, okRaw, err := conn.ReadMessage()
	if err != nil {
		// If client aborted after failing ConfirmR, check if it was trying a retired code?
		// Client already disconnects cleanly; if client sends an explicit retry-hint we can also answer pairing-replaced.
		return true
	}
	var clientOk relaye2e.HandshakeOk
	if err := json.Unmarshal(okRaw, &clientOk); err != nil || clientOk.Type != "ok" {
		return true
	}
	if err := relaye2e.VerifyConfirmI(expectedCI, clientOk.ConfirmI); err != nil {
		// Check if client nonce matches a retired code proof request (best-effort authenticated notice)
		if len(cfg.RetiredCodes) > 0 {
			if nonceI, decErr := base64.RawURLEncoding.DecodeString(clientHi.Nonce); decErr == nil {
				lastRetired := cfg.RetiredCodes[len(cfg.RetiredCodes)-1]
				_ = conn.WriteJSON(relaye2e.HandshakeErr{
					Type:    "err",
					Code:    "pairing-replaced",
					Message: "桌面端已重置配对码，请重新扫码",
					Proof:   relaye2e.SignPairingReplaced(lastRetired.Code, nonceI),
				})
				return true
			}
		}
		_ = conn.WriteJSON(relaye2e.HandshakeErr{Type: "err", Code: "auth_failed", Message: "端到端密钥验证失败"})
		return true
	}

	// Handshake succeeded! Register paired device + live session.
	now := mgmtNow()
	_, _ = a.configStore.db.Exec(`
		INSERT INTO mobile_paired_devices (device_id, device_name, platform, last_route, last_seen_at, paired_at)
		VALUES (?, ?, 'mobile', ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			device_name = excluded.device_name,
			last_route = excluded.last_route,
			last_seen_at = excluded.last_seen_at
	`, deviceID, deviceName, route, now, now)

	tunnelID, _ := randomID("mtun")
	tunnel := &activeMobileTunnel{
		id:       tunnelID,
		deviceID: deviceID,
		route:    route,
		conn:     conn,
		ciph:     ciph,
	}
	mgr := a.mobileRelayMgr()
	mgr.mu.Lock()
	mgr.sessions[tunnelID] = tunnel
	mgr.mu.Unlock()
	defer func() {
		mgr.mu.Lock()
		delete(mgr.sessions, tunnelID)
		mgr.mu.Unlock()
	}()

	_ = conn.SetReadDeadline(time.Time{})
	for {
		msgType, data, readErr := conn.ReadMessage()
		if readErr != nil {
			return true
		}
		if msgType != websocket.BinaryMessage && msgType != websocket.TextMessage {
			continue
		}
		pkt := data
		if msgType == websocket.TextMessage {
			if dec, decErr := base64.RawURLEncoding.DecodeString(string(data)); decErr == nil {
				pkt = dec
			}
		}
		plain, openErr := ciph.Open(pkt)
		if openErr != nil {
			// Drop replayed or corrupted frames without aborting legitimate sessions (matching Alma)
			continue
		}
		var frame struct {
			Type   string `json:"t"`
			ID     string `json:"id"`
			Method string `json:"method"`
			Path   string `json:"path"`
			Body   string `json:"body"`
		}
		if json.Unmarshal(plain, &frame) != nil {
			continue
		}
		switch frame.Type {
		case "ping":
			_ = tunnel.sendEncrypted(map[string]any{"t": "pong", "ts": time.Now().UTC().UnixMilli()})
		case "hreq":
			a.dispatchMobileTunnelHTTP(tunnel, frame.ID, frame.Method, frame.Path, frame.Body)
		}
	}
}

func (a *AgentRuntime) dispatchMobileTunnelHTTP(tunnel *activeMobileTunnel, reqID, method, rawPath, body string) {
	if !isAllowedMobileTunnelRoute(method, rawPath) {
		_ = tunnel.sendEncrypted(map[string]any{
			"t":      "hres",
			"id":     reqID,
			"status": http.StatusForbidden,
			"body":   `{"error":{"code":"forbidden","message":"该接口不允许通过移动端隧道访问"}}`,
		})
		return
	}
	if strings.SplitN(rawPath, "?", 2)[0] == "/healthz" {
		raw, _ := json.Marshal(buildHealthzPayload())
		_ = tunnel.sendEncrypted(map[string]any{
			"t":      "hres",
			"id":     reqID,
			"status": http.StatusOK,
			"body":   string(raw),
		})
		return
	}

	req := httptest.NewRequest(strings.ToUpper(strings.TrimSpace(method)), rawPath, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(mobileDeviceHeader, tunnel.deviceID)
	if a.adminToken != "" {
		req.Header.Set(adminTokenHeader, a.adminToken)
	}
	rec := httptest.NewRecorder()
	if !a.Handle(rec, req) {
		rec.Code = http.StatusNotFound
		_, _ = rec.WriteString(`{"error":{"code":"not_found","message":"route not found"}}`)
	}
	_ = tunnel.sendEncrypted(map[string]any{
		"t":      "hres",
		"id":     reqID,
		"status": rec.Code,
		"body":   rec.Body.String(),
	})
}
