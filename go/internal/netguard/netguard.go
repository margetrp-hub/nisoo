// Package netguard provides SSRF protection, private-network CIDR blocking,
// and TOCTOU-safe DNS-pinning HTTP clients for outbound web and MCP requests.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"
)

// TunFakeIPPrefix is the RFC 2544 benchmark range commonly used by local desktop
// TUN proxies (Clash / Mihomo / Sing-box) to resolve public domain names.
var TunFakeIPPrefix = netip.MustParsePrefix("198.18.0.0/15")

// BlockedPrefixes lists RFC-reserved, loopback, link-local, carrier-grade NAT,
// multicast, and documentation IPv4/IPv6 ranges denied for public fetches.
var BlockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("ff00::/8"),
}

// IsReservedHost reports whether host is a local or internal DNS suffix.
func IsReservedHost(host string) bool {
	lower := strings.ToLower(strings.TrimSpace(host))
	lower = strings.TrimPrefix(strings.TrimSuffix(lower, "]"), "[")
	lower = strings.TrimRight(lower, ".")
	return lower == "localhost" ||
		strings.HasSuffix(lower, ".localhost") ||
		strings.HasSuffix(lower, ".local") ||
		strings.HasSuffix(lower, ".internal")
}

// IsLinkLocalOrMetadataAddr reports whether addr is link-local (including cloud
// instance metadata 169.254.169.254 and IPv6 fe80::/10) or unspecified.
func IsLinkLocalOrMetadataAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsUnspecified()
}

// ValidateQuickSetupBaseURL checks an admin-configured model API base URL so
// loopback/LAN engines (e.g., Ollama, vLLM) continue to work while non-HTTP(S)
// schemes and cloud metadata / link-local targets are rejected.
func ValidateQuickSetupBaseURL(ctx context.Context, rawURL string) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, errors.New("url is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil {
		return nil, errors.New("url is invalid")
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("only http and https URLs are allowed")
	}
	host := strings.TrimRight(strings.ToLower(strings.TrimSpace(parsed.Hostname())), ".")
	if host == "" {
		return nil, errors.New("url host is missing")
	}
	if host == "metadata.google.internal" || host == "metadata.goog" || host == "metadata" {
		return nil, errors.New("blocked_metadata_endpoint")
	}
	if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
		if IsLinkLocalOrMetadataAddr(ip) {
			return nil, errors.New("blocked_metadata_endpoint")
		}
		return parsed, nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, lookupErr := net.DefaultResolver.LookupIPAddr(lookupCtx, host)
	if lookupErr != nil || len(addrs) == 0 {
		// Allow caller's HTTP dialer to surface network error if DNS is offline,
		// while still rejecting any resolved link-local/metadata addresses.
		return parsed, nil
	}
	for _, item := range addrs {
		if addr, ok := netip.AddrFromSlice(item.IP); ok && IsLinkLocalOrMetadataAddr(addr) {
			return nil, errors.New("blocked_metadata_endpoint")
		}
	}
	return parsed, nil
}

// AllowDomainResolvedTunFakeIP returns true when a real public domain name
// resolves into the local TUN fake-IP range (198.18.0.0/15, e.g. Clash/Mihomo).
// Literal IP URLs (https://198.18.0.1/...) and reserved/internal hostnames stay blocked.
func AllowDomainResolvedTunFakeIP(host string, addr netip.Addr) bool {
	if strings.TrimSpace(os.Getenv("NISOO_BLOCK_TUN_FAKE_IP")) == "1" {
		return false
	}
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" || !strings.Contains(h, ".") || IsReservedHost(h) {
		return false
	}
	if _, err := netip.ParseAddr(strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")); err == nil {
		return false
	}
	return TunFakeIPPrefix.Contains(addr.Unmap())
}

// IsBlockedAddr reports whether addr falls within a denied non-public range.
func IsBlockedAddr(addr netip.Addr, allowLoopback bool) bool {
	addr = addr.Unmap()
	if allowLoopback && addr.IsLoopback() {
		return false
	}
	for _, prefix := range BlockedPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// ValidateSafePublicURL parses rawURL, checks scheme/host, resolves DNS, and
// ensures every returned IP is outside private/internal ranges.
func ValidateSafePublicURL(ctx context.Context, rawURL string, allowLoopback bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, errors.New("url is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil {
		return nil, errors.New("url is invalid")
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("only http and https URLs are allowed")
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return nil, errors.New("url host is missing")
	}
	if !allowLoopback && IsReservedHost(host) {
		return nil, errors.New("blocked_private_network")
	}
	if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
		if IsBlockedAddr(ip, allowLoopback) {
			return nil, errors.New("blocked_private_network")
		}
		return parsed, nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, lookupErr := net.DefaultResolver.LookupIPAddr(lookupCtx, host)
	if lookupErr != nil || len(addrs) == 0 {
		return nil, fmt.Errorf("failed to resolve host %q", host)
	}
	for _, item := range addrs {
		addr, ok := netip.AddrFromSlice(item.IP)
		if !ok {
			continue
		}
		if IsBlockedAddr(addr.Unmap(), allowLoopback) && !AllowDomainResolvedTunFakeIP(host, addr) {
			return nil, errors.New("blocked_private_network")
		}
	}
	return parsed, nil
}

// SafePublicDialContext resolves DNS once, checks every resolved IP against
// BlockedPrefixes, and dials verified IP literals directly to stop DNS rebinding.
func SafePublicDialContext(allowLoopback bool, onBlocked func(host, reason string)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	notify := func(host, reason string) {
		if onBlocked != nil {
			onBlocked(host, reason)
		}
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
		if err != nil {
			return nil, fmt.Errorf("invalid target address %q: %w", addr, err)
		}
		lowerHost := strings.ToLower(strings.TrimSpace(host))
		if !allowLoopback && IsReservedHost(lowerHost) {
			notify(lowerHost, "reserved_hostname")
			return nil, errors.New("blocked_private_network")
		}
		if parsedIP, parseErr := netip.ParseAddr(lowerHost); parseErr == nil {
			if IsBlockedAddr(parsedIP, allowLoopback) {
				notify(lowerHost, "blocked_ip")
				return nil, errors.New("blocked_private_network")
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(parsedIP.Unmap().String(), port))
		}
		addrs, lookupErr := net.DefaultResolver.LookupIPAddr(ctx, lowerHost)
		if lookupErr != nil || len(addrs) == 0 {
			return nil, fmt.Errorf("failed to resolve host %q", lowerHost)
		}
		verifiedIPs := make([]string, 0, len(addrs))
		for _, item := range addrs {
			ipAddr, ok := netip.AddrFromSlice(item.IP)
			if !ok {
				continue
			}
			ipAddr = ipAddr.Unmap()
			if IsBlockedAddr(ipAddr, allowLoopback) && !AllowDomainResolvedTunFakeIP(lowerHost, ipAddr) {
				notify(lowerHost, "dns_resolved_private_ip")
				return nil, errors.New("blocked_private_network")
			}
			verifiedIPs = append(verifiedIPs, ipAddr.String())
		}
		if len(verifiedIPs) == 0 {
			return nil, fmt.Errorf("no valid public IP resolved for %q", lowerHost)
		}
		var lastErr error
		for _, ipStr := range verifiedIPs {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ipStr, port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr == nil {
			lastErr = errors.New("dial failed")
		}
		return nil, lastErr
	}
}

// NewSafePublicTransport constructs a reusable, keep-alive-enabled http.Transport
// pinned to SafePublicDialContext with Proxy disabled so environment proxies
// cannot bypass SSRF host/IP checks. Callers should share one transport and
// close idle connections on shutdown.
func NewSafePublicTransport(allowLoopback bool) *http.Transport {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.Proxy = nil
	tr.DialContext = SafePublicDialContext(allowLoopback, nil)
	if tr.MaxIdleConns < 64 {
		tr.MaxIdleConns = 64
	}
	if tr.MaxIdleConnsPerHost < 16 {
		tr.MaxIdleConnsPerHost = 16
	}
	tr.ForceAttemptHTTP2 = true
	return tr
}

// NewSafePublicHTTPClientWithTransport returns a lightweight http.Client backed
// by a shared safe transport with SSRF redirect re-validation (no per-call
// transport cloning or idle connection leaks).
func NewSafePublicHTTPClientWithTransport(tr *http.Transport, timeout time.Duration, allowLoopback bool) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	if tr == nil {
		tr = NewSafePublicTransport(allowLoopback)
	}
	const maxRedirects = 4
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			_, err := ValidateSafePublicURL(req.Context(), req.URL.String(), allowLoopback)
			return err
		},
	}
}

// NewSafeHTTPClient builds an HTTP client protected by SafePublicDialContext and
// redirect-target SSRF re-validation.
func NewSafeHTTPClient(timeout time.Duration, maxRedirects int, allowLoopback bool, existing *http.Client, onBlocked func(host, reason string)) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	if maxRedirects <= 0 {
		maxRedirects = 4
	}
	var transport http.RoundTripper
	if existing != nil && existing.Transport != nil {
		if std, ok := existing.Transport.(*http.Transport); ok {
			cloned := std.Clone()
			cloned.DialContext = SafePublicDialContext(allowLoopback, onBlocked)
			transport = cloned
		} else {
			transport = existing.Transport
		}
	} else {
		base, _ := http.DefaultTransport.(*http.Transport)
		if base != nil {
			cloned := base.Clone()
			cloned.DialContext = SafePublicDialContext(allowLoopback, onBlocked)
			transport = cloned
		} else {
			transport = &http.Transport{DialContext: SafePublicDialContext(allowLoopback, onBlocked)}
		}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			_, err := ValidateSafePublicURL(req.Context(), req.URL.String(), allowLoopback)
			return err
		},
	}
}
