package main

// Partner dispatch hardening (stacked on the dispatch PR):
//  1. Auth: partners GET endpoints join the sensitive-read list (admin token);
//     unsafe methods already require it. A partner's own API key can never
//     call decide — partner credentials are for outbound calls only.
//  2. Side-effect isolation: dispatch is propose-only by default; nisoo never
//     executes writes from partner output. Write-class tasks that time out go
//     to unknown (may have executed) instead of being redispatched.
//  3. Egress safety: briefs are scanned for credential shapes before leaving
//     (fail-closed), plain HTTP is limited to loopback/private/tailnet hosts,
//     and Authorization never follows a cross-host redirect.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// --- result binding -------------------------------------------------------

func partnerResultHash(result string) string {
	sum := sha256.Sum256([]byte(result))
	return hex.EncodeToString(sum[:])
}

// --- brief secret scan (fail-closed) --------------------------------------

var partnerSecretPatterns = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"private-key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"bearer-token", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._\-]{16,}`)},
	{"api-key-assignment", regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|secret|password|passwd|cookie)\s*[:=]\s*\S{8,}`)},
	{"openai-style-key", regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{16,}`)},
	{"bot2api-key", regexp.MustCompile(`\bm2a_[A-Za-z0-9]{16,}`)},
	{"github-token", regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}|\bgithub_pat_[A-Za-z0-9_]{20,}`)},
	{"aws-access-key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"google-api-key", regexp.MustCompile(`\bAIza[A-Za-z0-9_\-]{20,}`)},
	{"slack-token", regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9\-]{10,}`)},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}`)},
}

// scanPartnerBrief returns the kind of credential shape found, or "".
// The matched value is never returned or logged.
func scanPartnerBrief(text string) string {
	for _, p := range partnerSecretPatterns {
		if p.re.MatchString(text) {
			return p.kind
		}
	}
	return ""
}

func validatePartnerBrief(req partnerDispatchRequest) error {
	if kind := scanPartnerBrief(req.Goal + "\n" + req.Context); kind != "" {
		return coreInvalid("派单简报疑似包含凭据（" + kind + "），已拒绝外发；请移除密钥/token/cookie 后重试")
	}
	switch req.Mode {
	case "", "propose", "write":
	default:
		return coreInvalid("mode 需为 propose 或 write")
	}
	return nil
}

// --- base URL policy --------------------------------------------------------

func validatePartnerBaseURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return fmt.Errorf("partner baseUrl 无效: %q", raw)
	}
	if u.User != nil {
		return fmt.Errorf("partner baseUrl 不得内嵌凭据")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if partnerHostIsPrivate(u.Hostname()) {
			return nil
		}
		return fmt.Errorf("partner baseUrl 明文 HTTP 仅限 loopback/私网/tailnet 地址，公网请用 HTTPS: %s", u.Host)
	default:
		return fmt.Errorf("partner baseUrl scheme 需为 http 或 https: %q", u.Scheme)
	}
}

func partnerHostIsPrivate(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "localhost" || strings.HasSuffix(host, ".ts.net") || strings.HasSuffix(host, ".local") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return true
	}
	// Tailscale CGNAT range 100.64.0.0/10.
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return true
	}
	return false
}

// --- outbound HTTP: never leak Authorization across hosts -------------------

func partnerHardenedClient() *http.Client {
	return &http.Client{
		Timeout: partnerHTTPTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("partner redirect: too many hops")
			}
			prev := via[len(via)-1]
			if !strings.EqualFold(req.URL.Host, prev.URL.Host) {
				return fmt.Errorf("partner redirect: refusing cross-host hop %s -> %s (Authorization must not follow)", prev.URL.Host, req.URL.Host)
			}
			if prev.URL.Scheme == "https" && req.URL.Scheme == "http" {
				return errors.New("partner redirect: refusing https -> http downgrade")
			}
			return nil
		},
	}
}

// --- partner credential must not decide -------------------------------------

// partnerCredentialPresented reports whether the request carries one of the
// registered partners' API keys (Bearer or x-api-key). Such a caller is a
// partner, not the user, and must never approve its own work.
func partnerCredentialPresented(r *http.Request) bool {
	presented := []string{
		strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")),
		strings.TrimSpace(r.Header.Get("x-api-key")),
	}
	partners, err := partnerLoadRegistry()
	if err != nil {
		return false
	}
	for _, p := range partners {
		if p.APIKeyEnv == "" {
			continue
		}
		key := os.Getenv(p.APIKeyEnv)
		if key == "" {
			continue
		}
		for _, candidate := range presented {
			if candidate != "" && tokenMatches(candidate, key) {
				return true
			}
		}
	}
	return false
}

// --- idempotency --------------------------------------------------------------

type partnerIdemEntry struct {
	done   chan struct{}
	result partnerDispatchResult
}

var partnerIdempotency = struct {
	sync.Mutex
	m map[string]*partnerIdemEntry
}{m: map[string]*partnerIdemEntry{}}

// dispatchIdempotent runs fn once per idempotency key; concurrent or repeat
// calls with the same key wait for and return the original result instead of
// dispatching (and spending quota) twice.
func dispatchIdempotent(key string, fn func() partnerDispatchResult) partnerDispatchResult {
	if strings.TrimSpace(key) == "" {
		return fn()
	}
	partnerIdempotency.Lock()
	if entry, ok := partnerIdempotency.m[key]; ok {
		partnerIdempotency.Unlock()
		<-entry.done
		return entry.result
	}
	entry := &partnerIdemEntry{done: make(chan struct{})}
	partnerIdempotency.m[key] = entry
	partnerIdempotency.Unlock()

	entry.result = fn()
	close(entry.done)
	return entry.result
}

const partnerChatPersonaTimeout = 45 * time.Second

func (a *AgentRuntime) rejectPartnerCredential(r *http.Request) error {
	if partnerCredentialPresented(r) && !tokenMatches(requestAdminToken(r), a.adminToken) {
		return &coreAPIError{status: http.StatusForbidden, code: "partner_cannot_chat", message: "伙伴凭证不能冒充用户发消息"}
	}
	return nil
}

// --- timeout classification ---------------------------------------------------

func partnerCallTimedOut(err error) bool {
	if err == nil {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "context deadline exceeded") ||
		strings.Contains(msg, "Client.Timeout") ||
		strings.Contains(msg, "timeout awaiting response headers")
}
