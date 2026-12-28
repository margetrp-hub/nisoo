package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func decideCall(t *testing.T, rt *AgentRuntime, body string) error {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, partnersDecidePath, strings.NewReader(body))
	return rt.handlePartnerDecide(rec, req)
}

func coreStatus(err error) int {
	var apiErr *coreAPIError
	if errors.As(err, &apiErr) {
		return apiErr.status
	}
	return 0
}

// Decision-gate table: approve, reject, repeat approve, approve-then-reject,
// unknown id, concurrent approve (exactly one wins), resultHash binding.
func TestPartnerDecideHardeningTable(t *testing.T) {
	a := mockBot2API(t, "Muse A", time.Millisecond, "")
	defer a.Close()
	b := mockBot2API(t, "Muse B", time.Millisecond, "")
	defer b.Close()
	rt := partnerTestRuntime(t, a, b)

	dispatch := func() partnerDispatchResult {
		res := rt.dispatchToPartner(t.Context(), partnerDispatchRequest{Goal: "一单", PartnerID: "muse-a", PersonaID: "小满"})
		if res.State != "awaiting_decision" || res.ResultHash == "" || res.Mode != "propose" {
			t.Fatalf("dispatch: %+v", res)
		}
		return res
	}

	// approve with correct resultHash, then repeat approve -> 409,
	// approve-then-reject -> 409.
	res := dispatch()
	if err := decideCall(t, rt, fmt.Sprintf(`{"delegationId":%q,"decision":"approve","resultHash":%q}`, res.DelegationID, res.ResultHash)); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if err := decideCall(t, rt, fmt.Sprintf(`{"delegationId":%q,"decision":"approve"}`, res.DelegationID)); coreStatus(err) != http.StatusConflict {
		t.Fatalf("repeat approve want 409, got %v", err)
	}
	if err := decideCall(t, rt, fmt.Sprintf(`{"delegationId":%q,"decision":"reject"}`, res.DelegationID)); coreStatus(err) != http.StatusConflict {
		t.Fatalf("approve-then-reject want 409, got %v", err)
	}

	// reject works once.
	res = dispatch()
	if err := decideCall(t, rt, fmt.Sprintf(`{"delegationId":%q,"decision":"reject","note":"重做"}`, res.DelegationID)); err != nil {
		t.Fatalf("reject: %v", err)
	}

	// unknown id -> 404.
	if err := decideCall(t, rt, `{"delegationId":"swm_nope","decision":"approve"}`); coreStatus(err) != http.StatusNotFound {
		t.Fatalf("unknown id want 404, got %v", err)
	}

	// resultHash mismatch -> 409 and order stays decidable.
	res = dispatch()
	if err := decideCall(t, rt, fmt.Sprintf(`{"delegationId":%q,"decision":"approve","resultHash":"deadbeef"}`, res.DelegationID)); coreStatus(err) != http.StatusConflict {
		t.Fatalf("hash mismatch want 409, got %v", err)
	}
	if err := decideCall(t, rt, fmt.Sprintf(`{"delegationId":%q,"decision":"approve","resultHash":%q}`, res.DelegationID, res.ResultHash)); err != nil {
		t.Fatalf("approve after mismatch: %v", err)
	}

	// concurrent approve: exactly one succeeds.
	res = dispatch()
	var wg sync.WaitGroup
	var successes atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := decideCall(t, rt, fmt.Sprintf(`{"delegationId":%q,"decision":"approve"}`, res.DelegationID)); err == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("concurrent approve successes = %d, want 1", successes.Load())
	}
}

// Partners GET endpoints require the admin token like other sensitive reads;
// unsafe methods already did. A partner key cannot decide.
func TestPartnerAuthHardening(t *testing.T) {
	a := mockBot2API(t, "Muse A", time.Millisecond, "")
	defer a.Close()
	b := mockBot2API(t, "Muse B", time.Millisecond, "")
	defer b.Close()
	rt := partnerTestRuntime(t, a, b)
	rt.adminToken = "test-admin-token-0123456789abcdef0123"

	for _, path := range []string{partnersPath, partnersLedgerPath} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if !rt.handleNativeManagement(rec, req, path) || rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s without token: handled code=%d, want 401", path, rec.Code)
		}
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set(adminTokenHeader, rt.adminToken)
		if !rt.handleNativeManagement(rec, req, path) || rec.Code != http.StatusOK {
			t.Fatalf("GET %s with token: code=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	for _, path := range []string{partnersDispatchPath, partnersDecidePath} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
		if !rt.handleNativeManagement(rec, req, path) || rec.Code != http.StatusUnauthorized {
			t.Fatalf("POST %s without token: code=%d, want 401", path, rec.Code)
		}
	}

	// Partner credential presented to decide -> 403 even before body checks.
	t.Setenv("PARTNER_KEY_FOR_TEST", "partner-secret-key-0123456789")
	registry, _ := json.Marshal([]partnerConfig{
		{ID: "muse-a", Name: "A", BaseURL: a.URL, Model: "muse-spark", APIKeyEnv: "PARTNER_KEY_FOR_TEST"},
	})
	t.Setenv("NISOO_PARTNERS_JSON", string(registry))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, partnersDecidePath, strings.NewReader(`{"delegationId":"x","decision":"approve"}`))
	req.Header.Set("Authorization", "Bearer partner-secret-key-0123456789")
	err := rt.handlePartnerDecide(rec, req)
	if coreStatus(err) != http.StatusForbidden {
		t.Fatalf("partner-key decide want 403, got %v", err)
	}
}

func TestPartnerBriefSecretScanAndBaseURLPolicy(t *testing.T) {
	for _, brief := range []string{
		"用这个 key 调接口 sk-1234567890abcdefghij",
		"api_key: abcdefgh12345678",
		"Authorization: Bearer abcdefghijklmnop1234",
		"-----BEGIN RSA PRIVATE KEY-----",
		"cookie: session=abcdefgh12345678",
	} {
		if scanPartnerBrief(brief) == "" {
			t.Fatalf("secret not detected: %q", brief)
		}
		if err := validatePartnerBrief(partnerDispatchRequest{Goal: brief}); err == nil {
			t.Fatalf("brief with secret accepted: %q", brief)
		}
	}
	if err := validatePartnerBrief(partnerDispatchRequest{Goal: "审查派单设计，指出风险"}); err != nil {
		t.Fatalf("clean brief rejected: %v", err)
	}
	if err := validatePartnerBrief(partnerDispatchRequest{Goal: "x", Mode: "yolo"}); err == nil {
		t.Fatal("invalid mode accepted")
	}

	for raw, ok := range map[string]bool{
		"https://partner.example.com":      true,
		"http://127.0.0.1:18610":           true,
		"http://localhost:9101":            true,
		"http://100.64.41.43:18610":        true, // tailnet CGNAT
		"http://oracle-sg.tail1234.ts.net": true,
		"http://192.168.1.10:9101":         true,
		"http://partner.example.com":       false, // public plain HTTP
		"http://8.8.8.8:9101":              false,
		"ftp://127.0.0.1":                  false,
		"https://user:pass@example.com":    false,
	} {
		err := validatePartnerBaseURL(raw)
		if ok && err != nil {
			t.Fatalf("%s should be allowed: %v", raw, err)
		}
		if !ok && err == nil {
			t.Fatalf("%s should be rejected", raw)
		}
	}

	// Registry load rejects a public-HTTP partner outright.
	t.Setenv("NISOO_PARTNERS_JSON", `[{"id":"x","baseUrl":"http://partner.example.com","model":"muse-spark"}]`)
	if _, err := partnerLoadRegistry(); err == nil {
		t.Fatal("public HTTP registry accepted")
	}
}

func TestPartnerIdempotencyAndWriteTimeoutUnknown(t *testing.T) {
	var calls atomic.Int32
	counting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			calls.Add(1)
			time.Sleep(50 * time.Millisecond)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"done"}}],"data":[{"id":"muse-spark"}]}`)
	}))
	defer counting.Close()
	rt := partnerTestRuntime(t, counting, counting)

	req := partnerDispatchRequest{Goal: "幂等单", PartnerID: "muse-a", IdempotencyKey: "test-idem-1"}
	first := rt.dispatchToPartner(t.Context(), req)
	second := rt.dispatchToPartner(t.Context(), req)
	if first.DelegationID == "" || first.DelegationID != second.DelegationID {
		t.Fatalf("idempotent dispatch diverged: %+v vs %+v", first, second)
	}
	if calls.Load() != 1 {
		t.Fatalf("partner called %d times, want 1", calls.Load())
	}

	// Write-class timeout: no redispatch to B, state unknown, ledger parked.
	slow := mockBot2API(t, "Slow", 400*time.Millisecond, "")
	defer slow.Close()
	fast := mockBot2API(t, "Fast", time.Millisecond, "")
	defer fast.Close()
	rt2 := partnerTestRuntime(t, slow, fast)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer cancel()
	res := rt2.dispatchToPartner(ctx, partnerDispatchRequest{Goal: "写类单", PartnerID: "muse-a", Mode: "write"})
	if res.State != "unknown" || len(res.Attempts) != 1 {
		t.Fatalf("write timeout: %+v", res)
	}
	items, err := rt2.listSwarmDelegations(t.Context(), "", "", 5)
	if err != nil || len(items) == 0 || items[0].State != "unknown_after_crash" {
		t.Fatalf("unknown ledger: %v %+v", err, items)
	}
}

func TestPartnerRedirectRefusesCrossHost(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"muse-spark"}]}`)
	}))
	defer target.Close()
	// Redirect 127.0.0.1 -> localhost (different host) must be refused.
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(target.URL, "127.0.0.1", "localhost", 1)+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()
	view := partnerProbe(t.Context(), partnerConfig{ID: "x", BaseURL: redirector.URL, Model: "muse-spark"})
	if view.Available || !strings.Contains(view.Detail, "cross-host") {
		t.Fatalf("cross-host redirect not refused: %+v", view)
	}
}
