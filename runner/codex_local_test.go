package runner

import (
	"context"

	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"

	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Opt-in integration test. Exercise the installed app-server with a loopback
// Responses fixture and an empty home. No account, project or user prompt.
func TestCodexLocalRoundTrip(t *testing.T) {
	if os.Getenv("NISOO_TEST_CODEX_SESSION") != "1" {
		t.Skip("opt in to isolated local Codex test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	home := t.TempDir()
	// Windows may hold the CLI working directory briefly after process exit.
	t.Cleanup(func() {
		deadline := time.Now().Add(20 * time.Second)
		for {
			err := os.RemoveAll(home)
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Error(err)
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
	})
	x := locate("codex")
	if x.path == "" {
		t.Fatal("Codex unavailable")
	}
	version, err := x.isolatedCommand(ctx, home, "--version").Output()
	extracted := extractVersionToken(adapters[0], string(version))
	if err != nil || extracted == "" || !versionSatisfies(extracted, adapters[0].version) {
		t.Fatal("unverified Codex version")
	}
	var calls atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "" {
			http.Error(w, "unsupported", 400)
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if !strings.Contains(string(raw), "NISOO_LOCAL_CHECK") {
			http.Error(w, "unexpected input", 400)
			return
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range []string{
			`{"type":"response.created","response":{"id":"resp_local"}}`,
			`{"type":"response.output_item.added","item":{"type":"message","id":"msg_local","role":"assistant","content":[]}}`,
			`{"type":"response.output_text.delta","delta":"LOCAL_OK"}`,
			`{"type":"response.output_item.done","item":{"type":"message","id":"msg_local","role":"assistant","content":[{"type":"output_text","text":"LOCAL_OK"}]}}`,
			`{"type":"response.completed","response":{"id":"resp_local","usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", frame)
		}
	}))
	defer endpoint.Close()
	local := LocalProvider{Base: endpoint.URL + "/v1", Model: "fixture"}
	first := local.Ask(ctx, home, "", "", []string{"NISOO_LOCAL_CHECK"})
	if first.State != "completed" || first.Reply != "LOCAL_OK" || first.Thread == "" || first.Turn == "" {
		t.Fatalf("first: %+v", first)
	}
	stale := local.Ask(ctx, home, first.Thread, "stale", []string{"NISOO_LOCAL_CHECK", "LOCAL_OK", "NISOO_LOCAL_CHECK"})
	if stale.State != "changed" || calls.Load() != 1 {
		t.Fatalf("stale %+v", stale)
	}
	second := local.Ask(ctx, home, first.Thread, first.Turn, []string{"NISOO_LOCAL_CHECK", "LOCAL_OK", "NISOO_LOCAL_CHECK second"})
	if second.State != "completed" || second.Reply != "LOCAL_OK" || second.Thread != first.Thread || second.Turn == first.Turn || calls.Load() != 2 {
		t.Fatalf("follow-up: %+v calls=%d", second, calls.Load())
	}
}
func TestCodexLocalBoundary(t *testing.T) {
	for _, base := range []string{"https://example.invalid/v1", "http://127.0.0.1:80/v1?key=x", "http://u:p@127.0.0.1:123/v1", "http://localhost:999/v1"} {
		if (LocalProvider{base, "fixture"}).Valid() {
			t.Fatal(base)
		}
	}
}
