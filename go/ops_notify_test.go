package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpsNotifyAuthAndStatus(t *testing.T) {
	t.Setenv("ERDAI_OPS_NOTIFY_TOKEN", "ops-secret-token-123456")
	t.Setenv("ERDAI_OPS_TG_CHAT_ID", "123456789")

	runtime := &AgentRuntime{}

	unauthReq := httptest.NewRequest(http.MethodGet, "/api/v1/ops/notify/status", nil)
	unauthRec := httptest.NewRecorder()
	if !runtime.handleOpsNotify(unauthRec, unauthReq) {
		t.Fatal("expected handleOpsNotify to claim /api/v1/ops/notify/status")
	}
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", unauthRec.Code)
	}

	okReq := httptest.NewRequest(http.MethodGet, "/api/v1/ops/notify/status", nil)
	okReq.Header.Set("Authorization", "Bearer ops-secret-token-123456")
	okRec := httptest.NewRecorder()
	if !runtime.handleOpsNotify(okRec, okReq) {
		t.Fatal("expected handleOpsNotify to claim status route")
	}
	if okRec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", okRec.Code, okRec.Body.String())
	}
	var statusBody map[string]any
	if err := json.Unmarshal(okRec.Body.Bytes(), &statusBody); err != nil {
		t.Fatal(err)
	}
	if statusBody["ok"] != true || statusBody["default_chat_id_set"] != true || statusBody["telegram_ready"] != false {
		t.Fatalf("unexpected status body: %+v", statusBody)
	}

	postReq := httptest.NewRequest(http.MethodPost, "/api/v1/ops/notify", bytes.NewBufferString(`{"severity":"warn","title":"测试","body":"内容"}`))
	postReq.Header.Set("X-Ops-Notify-Token", "ops-secret-token-123456")
	postRec := httptest.NewRecorder()
	runtime.handleOpsNotify(postRec, postReq)
	if postRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when telegram not running, got %d: %s", postRec.Code, postRec.Body.String())
	}
}

func TestNativeMCPEndpointTailscaleAllowlist(t *testing.T) {
	t.Setenv("ERDAI_MCP_ALLOWED_HOSTS", "100.89.170.4")

	// Allowed Tailscale CGNAT http endpoint
	if _, err := validateNativeMCPEndpoint(context.Background(), "http://100.89.170.4:9090/mcp", net.DefaultResolver); err != nil {
		t.Fatalf("expected Tailscale allowlisted host to pass, got %v", err)
	}

	// Non-allowlisted Tailscale/private/metadata addresses remain strictly blocked
	for _, blocked := range []string{
		"http://100.89.170.5:9090/mcp",
		"https://100.89.170.5:9090/mcp",
		"https://169.254.169.254/mcp",
		"https://10.0.0.1/mcp",
	} {
		if _, err := validateNativeMCPEndpoint(context.Background(), blocked, net.DefaultResolver); err == nil {
			t.Fatalf("expected %s to remain blocked", blocked)
		}
	}
}
