package runner

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDSHPayload(t *testing.T) {
	raw := `{"model":"deepseek-v4-flash","stream":true,"system":"secret","messages":[{"role":"user","content":[{"type":"text","text":"ok"},{"type":"text","text":"<system-reminder>secret"}]}]}`
	body, ok := dshPayload([]byte(raw), []string{"ok"})
	if !ok || strings.Contains(string(body), "secret") {
		t.Fatal(string(body))
	}
	for _, bad := range []string{strings.Replace(raw, `"ok"`, `"no"`, 1), strings.Replace(raw, `"system"`, `"tools":[{}],"system"`, 1), strings.Replace(raw, "<system-reminder>", "", 1)} {
		if _, ok := dshPayload([]byte(bad), []string{"ok"}); ok {
			t.Fatal("unapproved input")
		}
	}
}
func TestLocalDSH(t *testing.T) {
	if os.Getenv("NISOO_TEST_DSH_SESSION") != "1" {
		t.Skip("requires local DSH")
	}
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "AGENTS.md"), []byte("PRIVATE_RULE"), 0600)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		text := string(raw)
		n := calls.Add(1)
		if r.URL.Path != "/v1/messages" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Api-Key") != "" || strings.Contains(text, "PRIVATE_RULE") || strings.Contains(text, "reminder") || !strings.Contains(text, "FIRST") || (n == 2) != strings.Contains(text, "DSH_OK") {
			t.Error("unexpected model input")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, s := range []string{
			`{"type":"message_start","message":{"id":"msg","type":"message","role":"assistant","content":[],"model":"deepseek-v4-flash","usage":{"input_tokens":1,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"DSH_OK"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":2}}`,
			`{"type":"message_stop"}`} {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", strings.Split(s, `"`)[3], s)
		}
	}))
	defer server.Close()
	c := LocalProvider{Base: server.URL + "/v1", Model: DSHModel}
	first := c.AskDSH(t.Context(), home, "", []string{"FIRST"})
	if first.State != "completed" || first.Reply != "DSH_OK" {
		t.Fatalf("first %+v calls %d", first, calls.Load())
	}
	next := c.AskDSH(t.Context(), home, first.Thread, []string{"FIRST", "DSH_OK", "SECOND"})
	if next.Thread != first.Thread || next.State != "completed" || next.Reply != "DSH_OK" || calls.Load() != 2 {
		t.Fatalf("next %+v calls %d", next, calls.Load())
	}
}
