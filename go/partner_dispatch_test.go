package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mockBot2API simulates one bot2api endpoint fronting one Muse partner.
func mockBot2API(t *testing.T, name string, delay time.Duration, failOn string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"object":"list","data":[{"id":"muse-spark","object":"model","owned_by":"muse"}]}`)
		case "/v1/chat/completions":
			var req struct {
				Stream   bool `json:"stream"`
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			goal := ""
			if len(req.Messages) > 0 {
				goal = req.Messages[len(req.Messages)-1].Content
			}
			if failOn != "" && strings.Contains(goal, failOn) {
				w.WriteHeader(http.StatusBadGateway)
				fmt.Fprint(w, `{"error":{"message":"simulated partner failure","type":"upstream_error","code":502}}`)
				return
			}
			time.Sleep(delay)
			content := name + " 已完成：结论先行（模拟）"
			if req.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				for _, piece := range []string{name + " 已完成：", "结论先行（模拟）"} {
					chunk, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]string{"content": piece}}}})
					fmt.Fprintf(w, "data: %s\n\n", chunk)
				}
				fmt.Fprint(w, "data: [DONE]\n\n")
				return
			}
			resp, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": content}}},
				"usage":   map[string]int{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
			})
			w.Write(resp)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func partnerTestRuntime(t *testing.T, a, b *httptest.Server) *AgentRuntime {
	t.Helper()
	store, err := openCoreConfigStore(filepath.Join(t.TempDir(), "core.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	registry, _ := json.Marshal([]partnerConfig{
		{ID: "muse-a", Name: "Muse A（模拟）", BaseURL: a.URL, Model: "muse-spark", Capabilities: []string{"code"}, Simulated: true},
		{ID: "muse-b", Name: "Muse B（模拟）", BaseURL: b.URL, Model: "muse-spark", Capabilities: []string{"research"}, Simulated: true},
	})
	t.Setenv("NISOO_PARTNERS_JSON", string(registry))
	return &AgentRuntime{configStore: store}
}

func TestPartnerDispatchFailoverLedgerAndDecision(t *testing.T) {
	a := mockBot2API(t, "Muse A", 10*time.Millisecond, "FAIL-A")
	defer a.Close()
	b := mockBot2API(t, "Muse B", 10*time.Millisecond, "")
	defer b.Close()
	rt := partnerTestRuntime(t, a, b)

	// Discovery sees both partners.
	partners, err := partnerLoadRegistry()
	if err != nil || len(partners) != 2 {
		t.Fatalf("registry: %v %d", err, len(partners))
	}
	for _, p := range partners {
		if view := partnerProbe(t.Context(), p); !view.Available {
			t.Fatalf("partner %s not available: %s", p.ID, view.Detail)
		}
	}

	// Capability routing picks B for research.
	res := rt.dispatchToPartner(t.Context(), partnerDispatchRequest{Goal: "调研一件事", Capability: "research", PersonaID: "小满"})
	if res.State != "awaiting_decision" || res.PartnerID != "muse-b" || res.Summary == "" {
		t.Fatalf("capability dispatch: %+v", res)
	}

	// Explicit A fails on FAIL-A, redispatches to B, both attempts ledgered.
	res = rt.dispatchToPartner(t.Context(), partnerDispatchRequest{Goal: "FAIL-A 的单", PartnerID: "muse-a", PersonaID: "小满"})
	if res.State != "awaiting_decision" || res.PartnerID != "muse-b" || len(res.Attempts) != 2 || res.Attempts[0].OK {
		t.Fatalf("failover dispatch: %+v", res)
	}
	items, err := rt.listSwarmDelegations(t.Context(), "", "", 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("ledger: %v %d", err, len(items))
	}

	// Decision gate approves exactly once.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, partnersDecidePath,
		strings.NewReader(fmt.Sprintf(`{"delegationId":%q,"decision":"approve"}`, res.DelegationID)))
	if err := rt.handlePartnerDecide(rec, req); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, partnersDecidePath,
		strings.NewReader(fmt.Sprintf(`{"delegationId":%q,"decision":"approve"}`, res.DelegationID)))
	if err := rt.handlePartnerDecide(rec, req); err == nil {
		t.Fatal("second approve should fail")
	}
}

func TestPartnerDispatchParallelAndStream(t *testing.T) {
	a := mockBot2API(t, "Muse A", 400*time.Millisecond, "")
	defer a.Close()
	b := mockBot2API(t, "Muse B", 400*time.Millisecond, "")
	defer b.Close()
	rt := partnerTestRuntime(t, a, b)

	start := time.Now()
	done := make(chan partnerDispatchResult, 2)
	go func() {
		done <- rt.dispatchToPartner(t.Context(), partnerDispatchRequest{Goal: "单1", PartnerID: "muse-a", Stream: true})
	}()
	go func() {
		done <- rt.dispatchToPartner(t.Context(), partnerDispatchRequest{Goal: "单2", PartnerID: "muse-b"})
	}()
	for i := 0; i < 2; i++ {
		res := <-done
		if res.State != "awaiting_decision" {
			t.Fatalf("parallel dispatch: %+v", res)
		}
		if res.PartnerID == "muse-a" && res.StreamChunks == 0 {
			t.Fatalf("stream chunks missing: %+v", res)
		}
	}
	if elapsed := time.Since(start); elapsed > 750*time.Millisecond {
		t.Fatalf("two 400ms tasks took %v, not parallel", elapsed)
	}
}
