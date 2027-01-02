package netguard

import (
	"context"
	"net/netip"
	"testing"
)

func TestIsBlockedAddrAndReservedHosts(t *testing.T) {
	t.Parallel()
	blocked := []string{"127.0.0.1", "10.0.0.5", "172.16.4.1", "192.168.1.9", "169.254.169.254", "::1", "fc00::1"}
	for _, raw := range blocked {
		addr := netip.MustParseAddr(raw)
		if !IsBlockedAddr(addr, false) {
			t.Fatalf("expected %s blocked when allowLoopback=false", raw)
		}
	}
	if IsBlockedAddr(netip.MustParseAddr("127.0.0.1"), true) {
		t.Fatal("expected 127.0.0.1 allowed when allowLoopback=true")
	}
	if IsBlockedAddr(netip.MustParseAddr("93.184.216.34"), false) {
		t.Fatal("expected public IP 93.184.216.34 allowed")
	}
	if !IsBlockedAddr(netip.MustParseAddr("198.18.5.4"), false) {
		t.Fatal("expected literal 198.18.5.4 blocked by IsBlockedAddr")
	}
	if !AllowDomainResolvedTunFakeIP("docs.mcp.cloudflare.com", netip.MustParseAddr("198.18.5.4")) {
		t.Fatal("expected public domain resolved to TUN fake-IP 198.18.5.4 to be allowed")
	}
	if AllowDomainResolvedTunFakeIP("198.18.5.4", netip.MustParseAddr("198.18.5.4")) {
		t.Fatal("expected literal IP 198.18.5.4 NOT allowed as TUN fake-IP")
	}
	if AllowDomainResolvedTunFakeIP("service.local", netip.MustParseAddr("198.18.5.4")) {
		t.Fatal("expected reserved host NOT allowed as TUN fake-IP")
	}
	for _, host := range []string{"localhost", "api.localhost", "printer.local", "db.internal"} {
		if !IsReservedHost(host) {
			t.Fatalf("expected reserved host %s", host)
		}
	}
}

func TestValidateSafePublicURLRejectsPrivateTargets(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"",
		"file:///etc/passwd",
		"http://127.0.0.1:6282/healthz",
		"http://169.254.169.254/latest/meta-data/",
		"https://localhost/admin",
		"https://internal.service.local/api",
	} {
		if _, err := ValidateSafePublicURL(context.Background(), raw, false); err == nil {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
	u, err := ValidateSafePublicURL(context.Background(), "http://127.0.0.1:8080/ok", true)
	if err != nil || u == nil {
		t.Fatalf("expected loopback allowed in test mode, got err=%v", err)
	}
}

func TestNetguardIsReservedHostTrailingDot(t *testing.T) {
	t.Parallel()
	for _, host := range []string{
		"localhost.",
		"LOCALHOST..",
		"api.localhost.",
		"printer.local.",
		"metadata.google.internal.",
		"[localhost.]",
	} {
		if !IsReservedHost(host) {
			t.Fatalf("expected reserved host with trailing dot %q to be blocked", host)
		}
	}
	for _, raw := range []string{
		"http://localhost./admin",
		"https://metadata.google.internal./computeMetadata/v1/",
		"http://service.local./api",
	} {
		if _, err := ValidateSafePublicURL(context.Background(), raw, false); err == nil {
			t.Fatalf("expected trailing-dot reserved URL %q to be rejected", raw)
		}
	}
	tr := NewSafePublicTransport(false)
	defer tr.CloseIdleConnections()
	if tr.Proxy != nil {
		t.Fatal("expected NewSafePublicTransport to disable Proxy")
	}
	client := NewSafePublicHTTPClientWithTransport(tr, 0, false)
	if client.Transport != tr {
		t.Fatal("expected client to reuse shared transport")
	}
}
