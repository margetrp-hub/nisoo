package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestMockACPHelperProcess(t *testing.T) {
	mode := ""
	for i, arg := range os.Args {
		if arg == "--acp-mock" && i+1 < len(os.Args) {
			mode = os.Args[i+1]
			break
		}
	}
	if mode == "" {
		return
	}
	for _, arg := range os.Args {
		if arg == "--version" {
			switch mode {
			case "mismatch":
				fmt.Println("agy 9.9.9-beta")
			default:
				fmt.Println("agy 1.2.0")
			}
			os.Exit(0)
		}
	}
	sc := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			os.Exit(2)
		}
		switch req.Method {
		case "initialize":
			caps := map[string]any{"list": map[string]any{}, "resume": map[string]any{}, "close": map[string]any{}}
			proto := 1
			switch mode {
			case "no-resume":
				caps = map[string]any{"list": map[string]any{}}
			case "bad-proto":
				proto = 2
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": proto,
					"agentCapabilities": map[string]any{
						"sessionCapabilities": caps,
					},
				},
			})
		case "session/new":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"sessionId": "acp-sess-42"},
			})
		case "session/resume":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"sessionId": "acp-sess-42"},
			})
		case "session/prompt":
			if mode == "disconnect" {
				os.Exit(1)
			}
			if mode == "stream-perm" {
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "acp-sess-42",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "Plan ready. "},
						},
					},
				})
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      99,
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": "acp-sess-42",
						"toolCall": map[string]any{
							"toolCallId": "perm-99",
							"title":      "Apply README patch",
							"kind":       "edit",
						},
					},
				})
				if !sc.Scan() {
					os.Exit(1)
				}
				var permResp struct {
					ID     int `json:"id"`
					Result struct {
						Outcome struct {
							Outcome string `json:"outcome"`
						} `json:"outcome"`
					} `json:"result"`
				}
				if json.Unmarshal(sc.Bytes(), &permResp) != nil || permResp.ID != 99 {
					os.Exit(2)
				}
				if permResp.Result.Outcome.Outcome != "selected" {
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result":  map[string]any{"stopReason": "cancelled", "turnId": "turn-42"},
					})
					os.Exit(0)
				}
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "acp-sess-42",
						"update": map[string]any{
							"sessionUpdate": "file_diff",
							"path":          "README.md",
							"patch":         "+Nisoo v1.4.0",
						},
					},
				})
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "acp-sess-42",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "Applied."},
						},
					},
				})
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"stopReason": "end_turn", "turnId": "turn-42"},
				})
				os.Exit(0)
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "acp-sess-42",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": "ACP hello world"},
					},
				},
			})
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"stopReason": "end_turn", "turnId": "turn-42"},
			})
			os.Exit(0)
		}
	}
	os.Exit(0)
}

func TestACPGenericLifecycleAndA34Degradation(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	makeExec := func(mode string) executable {
		return executable{path: exe, prefix: []string{"-test.run=^TestMockACPHelperProcess$", "--", "--acp-mock", mode}}
	}

	// 1. Full ACP 1 happy path (session/new + session/prompt).
	spec := ACPSpec{ID: "antigravity", Binary: "agy", Args: []string{"acp"}, ExpectedVersion: "1.2.0"}
	r := askACPWithExecutable(t.Context(), spec, makeExec("ok"), t.TempDir(), "", []string{"ping"}, ACPStreamHooks{})
	if r.State != "completed" || r.Thread != "acp-sess-42" || r.Reply != "ACP hello world" {
		t.Fatalf("unexpected ok receipt: %+v", r)
	}

	// 2. A34: missing resume capability fails closed on follow-up thread without crash.
	rNoResume := askACPWithExecutable(t.Context(), spec, makeExec("no-resume"), t.TempDir(), "acp-sess-42", []string{"ping", "pong", "follow"}, ACPStreamHooks{})
	if rNoResume.State != "unsupported_capability" {
		t.Fatalf("expected unsupported_capability, got %+v", rNoResume)
	}

	// 3. A34: version mismatch blocks execution as unverified.
	rMismatch := askACPWithExecutable(t.Context(), spec, makeExec("mismatch"), t.TempDir(), "", []string{"ping"}, ACPStreamHooks{})
	if rMismatch.State != "unverified" {
		t.Fatalf("expected unverified on version mismatch, got %+v", rMismatch)
	}

	// 4. A34: incompatible protocolVersion returns incompatible.
	rBadProto := askACPWithExecutable(t.Context(), spec, makeExec("bad-proto"), t.TempDir(), "", []string{"ping"}, ACPStreamHooks{})
	if rBadProto.State != "incompatible" {
		t.Fatalf("expected incompatible on proto v2, got %+v", rBadProto)
	}

	// 5. A34: mid-turn disconnect returns interrupted.
	rDisc := askACPWithExecutable(t.Context(), spec, makeExec("disconnect"), t.TempDir(), "", []string{"ping"}, ACPStreamHooks{})
	if rDisc.State != "interrupted" {
		t.Fatalf("expected interrupted on disconnect, got %+v", rDisc)
	}

	// 6. Offline / missing binary returns unavailable.
	rMiss := askACPWithExecutable(t.Context(), spec, executable{}, t.TempDir(), "", []string{"ping"}, ACPStreamHooks{})
	if rMiss.State != "unavailable" {
		t.Fatalf("expected unavailable when binary missing, got %+v", rMiss)
	}

	// 7. Streaming + interactive permission approve emits deltas, diff, and completes.
	var seenEvents []ACPStreamEvent
	rApproved := askACPWithExecutable(t.Context(), spec, makeExec("stream-perm"), t.TempDir(), "", []string{"edit readme"}, ACPStreamHooks{
		OnEvent: func(ev ACPStreamEvent) { seenEvents = append(seenEvents, ev) },
		OnPermission: func(_ context.Context, reqID, title, scope string) bool {
			return reqID == "perm-99" && title == "Apply README patch" && scope == "edit"
		},
	})
	if rApproved.State != "completed" || rApproved.Reply != "Plan ready. Applied." {
		t.Fatalf("expected approved streaming turn, got %+v", rApproved)
	}
	hasDiff := false
	for _, ev := range seenEvents {
		if ev.Kind == "diff" && ev.Path == "README.md" {
			hasDiff = true
		}
	}
	if !hasDiff {
		t.Fatalf("expected streamed diff event, got %+v", seenEvents)
	}

	// 8. Interactive permission rejection cancels guarded edit cleanly without diff.
	var rejectedDiffs int
	rRejected := askACPWithExecutable(t.Context(), spec, makeExec("stream-perm"), t.TempDir(), "", []string{"edit readme"}, ACPStreamHooks{
		OnEvent: func(ev ACPStreamEvent) {
			if ev.Kind == "diff" {
				rejectedDiffs++
			}
		},
		OnPermission: func(_ context.Context, _, _, _ string) bool { return false },
	})
	if rRejected.State != "cancelled" || rejectedDiffs != 0 {
		t.Fatalf("expected cancelled with zero diffs on rejection, got state=%q diffs=%d", rRejected.State, rejectedDiffs)
	}

	// 9. Fail-closed when OnPermission is nil.
	rBlocked := askACPWithExecutable(t.Context(), spec, makeExec("stream-perm"), t.TempDir(), "", []string{"edit readme"}, ACPStreamHooks{})
	if rBlocked.State != "blocked" {
		t.Fatalf("expected blocked without interactive permission hook, got %+v", rBlocked)
	}

	// 7. Inspect returns all 9 built-in candidate adapters.
	rows := Inspect(t.Context(), false, t.TempDir())
	if len(rows) != 9 {
		t.Fatalf("expected 9 candidate adapters, got %d: %+v", len(rows), rows)
	}
	if _, ok := BuiltinACPSpec("antigravity"); !ok {
		t.Fatal("expected builtin antigravity ACP spec")
	}
	if _, ok := BuiltinACPSpec("opencode"); !ok {
		t.Fatal("expected builtin opencode ACP spec")
	}
	if got := strings.Join([]string{rows[0].ID, rows[1].ID, rows[2].ID, rows[3].ID, rows[4].ID, rows[5].ID, rows[6].ID, rows[7].ID, rows[8].ID}, ","); got != "codex,dsh,antigravity,workbuddy,claude,gemini,opencode,cursor,grok" {
		t.Fatalf("unexpected adapter order: %s", got)
	}
}
