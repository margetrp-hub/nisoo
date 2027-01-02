package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nisoo-core/internal/relaye2e"

	"github.com/gorilla/websocket"
)

func TestMobileRelayEnableQRHandshakeTunnelApproveAndDesktopOnlyRevoke(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	gw := NewGateway(rt.adminToken)
	gw.runtime = rt
	srv := httptest.NewServer(gw)
	defer srv.Close()

	// 1. Enable mobile relay pairing via desktop management API
	enableReq := httptest.NewRequest(http.MethodPost, mobileRelayEnablePath, strings.NewReader(`{"e2eEnabled":true,"lanDirectEnabled":true}`))
	enableReq.Header.Set(adminTokenHeader, rt.adminToken)
	enableRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(enableRec, enableReq, mobileRelayEnablePath) || enableRec.Code != http.StatusOK {
		t.Fatalf("enable mobile relay failed: %d %s", enableRec.Code, enableRec.Body.String())
	}
	var statusEnv struct {
		Data struct {
			Enabled      bool   `json:"enabled"`
			PairingURI   string `json:"pairingUri"`
			QRSvgDataURI string `json:"qrSvgDataUri"`
		} `json:"data"`
	}
	if err := json.Unmarshal(enableRec.Body.Bytes(), &statusEnv); err != nil {
		t.Fatalf("decode enable response: %v", err)
	}
	if !statusEnv.Data.Enabled || !strings.HasPrefix(statusEnv.Data.PairingURI, "nisoo://connect?") || !strings.HasPrefix(statusEnv.Data.QRSvgDataURI, "data:image/svg+xml;base64,") {
		t.Fatalf("unexpected pairing status payload: %+v", statusEnv.Data)
	}

	// Extract connectCode from pairing URI
	cfg, err := rt.loadOrInitMobileRelayConfig(t.Context())
	if err != nil || cfg.ConnectCode == "" {
		t.Fatalf("load config failed: %v", err)
	}

	// Create a pending approval card to verify remote approval through E2E tunnel
	approval, err := rt.upsertExecutionReceipt(t.Context(), executionReceiptRecord{
		SessionID: "sess-mobile-relay",
		Source:    "codex",
		EventID:   "ev-remote-approve",
		Seq:       1,
		Kind:      "approval_card",
		State:     "pending",
		ExpiresAt: time.Now().UTC().Add(10 * time.Minute).Format(time.RFC3339Nano),
		Payload:   map[string]any{"target": "发送周报到团队群", "scope": "outbound_message"},
	})
	if err != nil {
		t.Fatalf("seed approval: %v", err)
	}

	// 2. Dial live /ws/mobile-relay/e2e and run full P-256 ECDH + AES-256-GCM handshake
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + mobileRelayWSPath
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	defer conn.Close()

	initState, clientHi, err := relaye2e.StartInitiator("mob-iphone-1", "我的手机", "lan")
	if err != nil {
		t.Fatalf("StartInitiator: %v", err)
	}
	if err := conn.WriteJSON(clientHi); err != nil {
		t.Fatalf("write hi: %v", err)
	}
	var serverHi relaye2e.HandshakeHi
	if err := conn.ReadJSON(&serverHi); err != nil {
		t.Fatalf("read server hi: %v", err)
	}
	clientOk, ciph, err := initState.Finish(serverHi, cfg.ConnectCode)
	if err != nil {
		t.Fatalf("Finish handshake: %v", err)
	}
	if err := conn.WriteJSON(clientOk); err != nil {
		t.Fatalf("write ok: %v", err)
	}

	sendReq := func(id, method, path, body string) map[string]any {
		raw, _ := json.Marshal(map[string]any{"t": "hreq", "id": id, "method": method, "path": path, "body": body})
		pkt, sealErr := ciph.Seal(raw)
		if sealErr != nil {
			t.Fatalf("seal hreq: %v", sealErr)
		}
		if wErr := conn.WriteMessage(websocket.BinaryMessage, pkt); wErr != nil {
			t.Fatalf("write hreq: %v", wErr)
		}
		_, respPkt, rErr := conn.ReadMessage()
		if rErr != nil {
			t.Fatalf("read hres: %v", rErr)
		}
		plain, openErr := ciph.Open(respPkt)
		if openErr != nil {
			t.Fatalf("open hres: %v", openErr)
		}
		var out map[string]any
		_ = json.Unmarshal(plain, &out)
		return out
	}

	// 3. Healthz over E2E tunnel succeeds
	healthRes := sendReq("r1", "GET", "/healthz", "")
	if int(healthRes["status"].(float64)) != http.StatusOK {
		t.Fatalf("expected 200 healthz over tunnel, got %+v", healthRes)
	}

	// 4. Disallowed management route (/api/v1/credentials) is strictly blocked with 403
	blockedRes := sendReq("r2", "GET", "/api/v1/credentials", "")
	if int(blockedRes["status"].(float64)) != http.StatusForbidden {
		t.Fatalf("expected 403 on blocked route over tunnel, got %+v", blockedRes)
	}

	// 5. Remote approval over E2E tunnel succeeds and transitions approval to approved
	approveBody, _ := json.Marshal(map[string]any{
		"id":            approval.ID,
		"actionVersion": approval.ActionVersion,
		"decision":      "approve",
		"actorDevice":   "mob-iphone-1",
	})
	approveRes := sendReq("r3", "POST", approvalsDecidePath, string(approveBody))
	if int(approveRes["status"].(float64)) != http.StatusOK {
		t.Fatalf("expected 200 remote approval over tunnel, got %+v", approveRes)
	}
	updated, err := rt.getExecutionReceipt(t.Context(), approval.ID)
	if err != nil || updated.State != "approved" {
		t.Fatalf("expected approval updated to approved, got state=%q err=%v", updated.State, err)
	}

	// 6. Revoking a device MUST fail with 403 if caller presents X-Nisoo-Mobile-Device
	mobRevokeReq := httptest.NewRequest(http.MethodDelete, mobileRelayDevicesPrefix+"mob-iphone-1", nil)
	mobRevokeReq.Header.Set(adminTokenHeader, rt.adminToken)
	mobRevokeReq.Header.Set(mobileDeviceHeader, "mob-iphone-1")
	mobRevokeRec := httptest.NewRecorder()
	rt.handleNativeManagement(mobRevokeRec, mobRevokeReq, mobileRelayDevicesPrefix+"mob-iphone-1")
	if mobRevokeRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when mobile tries to revoke device, got %d %s", mobRevokeRec.Code, mobRevokeRec.Body.String())
	}

	// 7. Desktop revoke succeeds and blocks subsequent reconnect from revoked device
	deskRevokeReq := httptest.NewRequest(http.MethodDelete, mobileRelayDevicesPrefix+"mob-iphone-1", nil)
	deskRevokeReq.Header.Set(adminTokenHeader, rt.adminToken)
	deskRevokeRec := httptest.NewRecorder()
	rt.handleNativeManagement(deskRevokeRec, deskRevokeReq, mobileRelayDevicesPrefix+"mob-iphone-1")
	if deskRevokeRec.Code != http.StatusOK {
		t.Fatalf("desktop revoke failed: %d %s", deskRevokeRec.Code, deskRevokeRec.Body.String())
	}

	conn2, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial revoked ws: %v", err)
	}
	defer conn2.Close()
	_, hi2, _ := relaye2e.StartInitiator("mob-iphone-1", "我的手机", "lan")
	_ = conn2.WriteJSON(hi2)
	var errFrame relaye2e.HandshakeErr
	if err := conn2.ReadJSON(&errFrame); err != nil || errFrame.Code != "device_revoked" {
		t.Fatalf("expected device_revoked error frame, got %+v err=%v", errFrame, err)
	}
}
