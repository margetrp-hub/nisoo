package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMockCodexHelperProcess(t *testing.T) {
	mode := ""
	for i, arg := range os.Args {
		if arg == "--codex-mock" && i+1 < len(os.Args) {
			mode = os.Args[i+1]
			break
		}
	}
	if mode == "" {
		return
	}
	for _, arg := range os.Args {
		if arg == "--version" {
			fmt.Println("codex-cli " + adapters[0].version)
			os.Exit(0)
		}
	}
	// Trigger a single POST to the loopback relay parsed from $CODEX_HOME/config.toml so relay.forwarded is true.
	cfgPath := filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")
	rawCfg, _ := os.ReadFile(cfgPath)
	baseURL := ""
	for _, line := range strings.Split(string(rawCfg), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "base_url = ") {
			baseURL = strings.Trim(strings.TrimPrefix(strings.TrimSpace(line), "base_url = "), "\"")
		}
	}

	sc := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var req struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			os.Exit(2)
		}
		switch req.Method {
		case "initialize":
			_ = enc.Encode(map[string]any{"id": req.ID, "result": map[string]any{"userAgent": "codex-mock/1.4"}})
		case "thread/start":
			var p struct {
				Cwd     string `json:"cwd"`
				Sandbox string `json:"sandbox"`
				Model   string `json:"model"`
			}
			_ = json.Unmarshal(req.Params, &p)
			sbType := "readOnly"
			if p.Sandbox == "workspace-write" {
				sbType = "workspaceWrite"
			}
			_ = enc.Encode(map[string]any{
				"id": req.ID,
				"result": map[string]any{
					"thread":         map[string]any{"id": "th-stream-1", "turns": []any{}},
					"model":          p.Model,
					"modelProvider":  "nisoo_local",
					"approvalPolicy": "untrusted",
					"sandbox":        map[string]any{"type": sbType},
				},
			})
		case "turn/start":
			var p struct {
				Input []struct {
					Text string `json:"text"`
				} `json:"input"`
			}
			_ = json.Unmarshal(req.Params, &p)
			promptText := ""
			if len(p.Input) > 0 {
				promptText = p.Input[0].Text
			}
			if baseURL != "" {
				body, _ := json.Marshal(map[string]any{
					"model":  "fixture",
					"stream": true,
					"input": []map[string]any{{
						"role":    "user",
						"content": []map[string]string{{"type": "input_text", "text": promptText}},
					}},
				})
				resp, err := http.Post(baseURL+"/responses", "application/json", strings.NewReader(string(body)))
				if err == nil {
					_, _ = io.ReadAll(resp.Body)
					_ = resp.Body.Close()
				}
			}
			_ = enc.Encode(map[string]any{"id": req.ID, "result": map[string]any{"turn": map[string]any{"id": "turn-1", "status": "in_progress"}}})
			_ = enc.Encode(map[string]any{
				"method": "item/agentMessage/delta",
				"params": map[string]any{"threadId": "th-stream-1", "turnId": "turn-1", "delta": "Checking workspace. "},
			})
			_ = enc.Encode(map[string]any{
				"id":     77,
				"method": "item/commandExecution/requestApproval",
				"params": map[string]any{"approvalId": "appr-77", "command": "go test ./..."},
			})
			if !sc.Scan() {
				os.Exit(3)
			}
			var dec struct {
				Result struct {
					Decision string `json:"decision"`
				} `json:"result"`
			}
			_ = json.Unmarshal(sc.Bytes(), &dec)
			if dec.Result.Decision == "accept" {
				_ = enc.Encode(map[string]any{
					"method": "item/completed",
					"params": map[string]any{
						"threadId": "th-stream-1",
						"turnId":   "turn-1",
						"item":     map[string]any{"type": "fileChange", "path": "README.md", "patch": "@@ -1 +1 @@\n-old\n+new"},
					},
				})
				_ = enc.Encode(map[string]any{
					"method": "item/agentMessage/delta",
					"params": map[string]any{"threadId": "th-stream-1", "turnId": "turn-1", "delta": "Approved and updated."},
				})
				_ = enc.Encode(map[string]any{
					"method": "turn/completed",
					"params": map[string]any{"threadId": "th-stream-1", "turn": map[string]any{"id": "turn-1", "status": "completed"}},
				})
			} else {
				_ = enc.Encode(map[string]any{
					"method": "item/agentMessage/delta",
					"params": map[string]any{"threadId": "th-stream-1", "turnId": "turn-1", "delta": "Action declined."},
				})
				_ = enc.Encode(map[string]any{
					"method": "turn/completed",
					"params": map[string]any{"threadId": "th-stream-1", "turn": map[string]any{"id": "turn-1", "status": "completed"}},
				})
			}
			os.Exit(0)
		}
	}
	os.Exit(0)
}

func TestCodexAskStreamApprovalAndWorkspace(t *testing.T) {
	t.Parallel()
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"response.completed\"}\n\n")
	}))
	defer endpoint.Close()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	local := LocalProvider{Base: endpoint.URL + "/v1", Model: "fixture"}
	mockExec := executable{
		path:   exe,
		prefix: []string{"-test.run=TestMockCodexHelperProcess", "--", "--codex-mock", "stream"},
	}

	var deltas []string
	var diffs []ACPStreamEvent
	var permCount int
	res := local.askCodexWithExecutable(t.Context(), mockExec, CodexStreamOptions{
		Home:                t.TempDir(),
		WorkDir:             workDir,
		AllowWorkspaceWrite: true,
		Transcript:          []string{"Run workspace check"},
	}, ACPStreamHooks{
		OnEvent: func(ev ACPStreamEvent) {
			if ev.Kind == "delta" {
				deltas = append(deltas, ev.Text)
			}
			if ev.Kind == "diff" {
				diffs = append(diffs, ev)
			}
		},
		OnPermission: func(_ context.Context, reqID, title, scope string) bool {
			permCount++
			return reqID == "appr-77" && strings.Contains(title, "go test") && scope == "item/commandExecution/requestApproval"
		},
	})
	if res.State != "completed" || permCount != 1 || len(diffs) != 1 || diffs[0].Path != "README.md" {
		t.Fatalf("approved stream failed: res=%+v permCount=%d diffs=%+v deltas=%+v", res, permCount, diffs, deltas)
	}
	if !strings.Contains(res.Reply, "Approved and updated.") {
		t.Fatalf("unexpected reply: %q", res.Reply)
	}

	// Verify decline path stays fail-closed (0 diffs).
	var declinedDiffs int
	declined := local.askCodexWithExecutable(t.Context(), mockExec, CodexStreamOptions{
		Home:                t.TempDir(),
		WorkDir:             workDir,
		AllowWorkspaceWrite: true,
		Transcript:          []string{"Run workspace check"},
	}, ACPStreamHooks{
		OnEvent: func(ev ACPStreamEvent) {
			if ev.Kind == "diff" {
				declinedDiffs++
			}
		},
		OnPermission: func(_ context.Context, _, _, _ string) bool { return false },
	})
	if declined.State != "completed" || declinedDiffs != 0 || !strings.Contains(declined.Reply, "Action declined.") {
		t.Fatalf("declined stream failed: res=%+v diffs=%d", declined, declinedDiffs)
	}
}
