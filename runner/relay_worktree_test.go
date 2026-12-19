package runner

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLocalRelayFlushesSSEChunksImmediately(t *testing.T) {
	t.Parallel()
	gate := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		rc := http.NewResponseController(w)
		_, _ = fmt.Fprint(w, "data: {\"chunk\":1}\n\n")
		_ = rc.Flush()
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
		_, _ = fmt.Fprint(w, "data: {\"chunk\":2}\n\n")
		_ = rc.Flush()
	}))
	defer upstream.Close()
	defer func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lp := LocalProvider{Base: upstream.URL, Model: "fixture"}
	relay, err := lp.startRelay(ctx, "/responses", func(raw []byte) ([]byte, bool) {
		return raw, true
	})
	if err != nil {
		t.Fatalf("startRelay failed: %v", err)
	}
	defer relay.server.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, relay.base+"/responses", strings.NewReader(`{"stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatalf("relay request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("expected Cache-Control: no-cache, got %q", got)
	}

	lineCh := make(chan string, 1)
	errCh := make(chan error, 1)
	br := bufio.NewReader(resp.Body)
	go func() {
		line, readErr := br.ReadString('\n')
		if readErr != nil {
			errCh <- readErr
			return
		}
		lineCh <- line
	}()

	// Chunk 1 MUST arrive BEFORE closing gate — proves relay flushes SSE incrementally instead of buffering.
	select {
	case line := <-lineCh:
		if !strings.Contains(line, `"chunk":1`) {
			t.Fatalf("unexpected first SSE chunk: %q", line)
		}
	case readErr := <-errCh:
		t.Fatalf("failed reading first SSE chunk: %v", readErr)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first SSE chunk before upstream completed (relay buffered SSE!)")
	}

	close(gate)
	var second string
	for {
		line, readErr := br.ReadString('\n')
		if strings.Contains(line, `"chunk":2`) {
			second = line
			break
		}
		if readErr != nil {
			t.Fatalf("failed reading second SSE chunk: %v", readErr)
		}
	}
	if !strings.Contains(second, `"chunk":2`) {
		t.Fatalf("expected chunk 2, got %q", second)
	}
}

func TestVersionSatisfiesSemverRange(t *testing.T) {
	t.Parallel()
	cases := []struct {
		got, req string
		want     bool
	}{
		{"0.1.0", ">=0.1.0", true},
		{"1.2.3", ">=0.1.0", true},
		{"0.0.9", ">=0.1.0", false},
		{"5.0.0", ">=5.0.0", true},
		{"5.12.1", ">=5.0.0", true},
		{"4.9.9", ">=5.0.0", false},
		{"2.1.0-beta.1", ">=1.0.0", true},
		{"0.9.9", ">=1.0.0", false},
		{"0.178.0-alpha.5", "0.178.0-alpha.5", true},
		{"0.178.0-alpha.4", "0.178.0-alpha.5", false},
		{"not-a-version", ">=0.1.0", false},
		{"", ">=0.1.0", false},
	}
	for _, tc := range cases {
		if got := versionSatisfies(tc.got, tc.req); got != tc.want {
			t.Errorf("versionSatisfies(%q, %q) = %v, want %v", tc.got, tc.req, got, tc.want)
		}
	}
}

func TestParseGitStatusPorcelainSingleCharFile(t *testing.T) {
	t.Parallel()
	raw := " M a\n?? b\nA  sub/c.go\nR  old.txt -> new.txt\n\n"
	got := parseGitStatusPorcelainFiles(raw)
	want := []string{"a", "b", "sub/c.go", "new.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseGitStatusPorcelainFiles got %#v, want %#v", got, want)
	}
}
