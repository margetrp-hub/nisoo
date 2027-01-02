package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// LocalProvider only uses a separately configured loopback provider.
// No inherited account, MCP configuration, shell or project directory.
type LocalProvider struct {
	Base  string `json:"base"`
	Model string `json:"model"`
}

var modelID = regexp.MustCompile(`^[a-zA-Z0-9_.:/-]{1,100}$`)

func (c LocalProvider) Valid() bool {
	u, err := url.Parse(c.Base)
	if err != nil {
		return false
	}
	port, err := strconv.Atoi(u.Port())
	return err == nil && port > 0 && port <= 65535 && u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "" && c.Base == "http://127.0.0.1:"+u.Port()+"/v1" && modelID.MatchString(c.Model)
}

type AssistantReceipt struct {
	Thread string `json:"thread,omitempty"`
	Turn   string `json:"turn,omitempty"`
	State  string `json:"state"`
	Reply  string `json:"reply,omitempty"`
}
type codexFrame struct {
	ID                    *int
	Method                string
	Params, Result, Error json.RawMessage
}
type codexTurn struct {
	ID, Status string
	Items      []struct{ Type, Text string }
}

// A native thread may contain automatically discovered workspace instructions.
// The text-only preview reconstructs its input from confirmed local receipts.
func (c LocalProvider) codexPayload(raw []byte, transcript []string) ([]byte, bool) {
	var request struct {
		Model  string
		Stream bool
		Input  []struct {
			Role    string
			Content json.RawMessage
		}
	}
	if json.Unmarshal(raw, &request) != nil || request.Model != c.Model || !request.Stream || len(request.Input) == 0 || len(transcript)%2 != 1 {
		return nil, false
	}
	last := request.Input[len(request.Input)-1]
	var content []struct{ Type, Text string }
	if last.Role != "user" || json.Unmarshal(last.Content, &content) != nil || len(content) != 1 || content[0].Type != "input_text" || content[0].Text != transcript[len(transcript)-1] {
		return nil, false
	}
	input := make([]map[string]string, 0, len(transcript))
	for i, text := range transcript {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		input = append(input, map[string]string{"role": role, "content": text})
	}
	body, err := json.Marshal(map[string]any{"input": input, "model": c.Model, "stream": true, "store": false})
	return body, err == nil
}
// CodexStreamOptions controls native Codex App Server streaming, workspace binding,
// and mid-turn interactive approval forwarding.
type CodexStreamOptions struct {
	Home                string
	WorkDir             string
	Thread              string
	PriorTurn           string
	AllowWorkspaceWrite bool
	Transcript          []string
}

func (c LocalProvider) Ask(ctx context.Context, home, thread, priorTurn string, transcript []string) AssistantReceipt {
	return c.AskStream(ctx, CodexStreamOptions{
		Home:       home,
		Thread:     thread,
		PriorTurn:  priorTurn,
		Transcript: transcript,
	}, ACPStreamHooks{})
}

func (c LocalProvider) AskStream(ctx context.Context, opts CodexStreamOptions, hooks ACPStreamHooks) AssistantReceipt {
	x := locate("codex")
	return c.askCodexWithExecutable(ctx, x, opts, hooks)
}

func (c LocalProvider) askCodexWithExecutable(ctx context.Context, x executable, opts CodexStreamOptions, hooks ACPStreamHooks) (r AssistantReceipt) {
	r.State = "unavailable"
	home := opts.Home
	thread := opts.Thread
	priorTurn := opts.PriorTurn
	transcript := opts.Transcript
	if !c.Valid() || !filepath.IsAbs(home) || len(transcript)%2 != 1 || (thread == "") != (len(transcript) == 1) || strings.TrimSpace(transcript[len(transcript)-1]) == "" {
		return
	}
	if x.path == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cwd := filepath.Join(home, "empty")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		return
	}
	usingWorkspace := false
	if wd := strings.TrimSpace(opts.WorkDir); wd != "" && filepath.IsAbs(wd) {
		if info, err := os.Stat(wd); err == nil && info.IsDir() {
			cwd = wd
			usingWorkspace = true
		}
	}
	version, err := cachedVersionOutput(ctx, x, home)
	extracted := extractVersionToken(adapters[0], version)
	if err != nil || extracted == "" || !versionSatisfies(extracted, adapters[0].version) {
		return
	}
	prompt := transcript[len(transcript)-1]
	relay, err := c.startRelay(ctx, "/responses", func(raw []byte) ([]byte, bool) { return c.codexPayload(raw, transcript) })
	if err != nil {
		return
	}
	defer relay.server.Close()
	allowWrite := usingWorkspace && opts.AllowWorkspaceWrite
	shellTool := "false"
	sandboxMode := "read-only"
	if allowWrite {
		shellTool = "true"
		sandboxMode = "workspace-write"
	}
	config := fmt.Sprintf(`model_provider = "nisoo_local"
model = %q
check_for_update_on_startup = false
web_search = "disabled"
[features]
shell_tool = %s
[model_providers.nisoo_local]
name = "Nisoo local"
base_url = %q
wire_api = "responses"
request_max_retries = 0
stream_max_retries = 0
`, c.Model, shellTool, relay.base)
	cfg := filepath.Join(home, "config.toml")
	if err = os.WriteFile(cfg, []byte(config), 0600); err != nil {
		return
	}
	cmd := x.isolatedCommand(ctx, home, adapters[0].args...)
	cmd.Dir = cwd
	if usingWorkspace {
		cmd.Env = LockGitPushEnv(cmd.Env)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if cmd.Start() != nil {
		return
	}
	defer func() {
		in.Close()
		if cmd.ProcessState == nil {
			cancelChild(cmd)
		}
	}()
	enc := json.NewEncoder(in)
	lines := bufio.NewScanner(io.LimitReader(out, 8<<20))
	lines.Buffer(make([]byte, 4096), 2<<20)
	send := func(id int, method string, params any) bool {
		m := map[string]any{"method": method, "params": params}
		if id > 0 {
			m["id"] = id
		}
		return enc.Encode(m) == nil
	}
	handleApproval := func(f codexFrame) (handled bool, ok bool) {
		switch f.Method {
		case "item/commandExecution/requestApproval",
			"item/fileChange/requestApproval",
			"execCommandApproval",
			"applyPatchApproval":
		default:
			return false, false
		}
		var req struct {
			ApprovalID string `json:"approvalId"`
			ItemID     string `json:"itemId"`
			Command    string `json:"command"`
			Reason     string `json:"reason"`
			Path       string `json:"path"`
		}
		_ = json.Unmarshal(f.Params, &req)
		reqID := strings.TrimSpace(req.ApprovalID)
		if reqID == "" {
			reqID = strings.TrimSpace(req.ItemID)
		}
		if reqID == "" && f.ID != nil {
			reqID = fmt.Sprintf("codex-req-%d", *f.ID)
		}
		target := strings.TrimSpace(req.Command)
		if target == "" {
			target = strings.TrimSpace(req.Path)
		}
		if target == "" {
			target = strings.TrimSpace(req.Reason)
		}
		if target == "" {
			target = f.Method
		}
		if hooks.OnEvent != nil {
			hooks.OnEvent(ACPStreamEvent{Kind: "approval_request", RequestID: reqID, Title: target, Scope: f.Method})
		}
		approved := hooks.OnPermission != nil && hooks.OnPermission(ctx, reqID, target, f.Method)
		decision := "decline"
		if approved {
			decision = "accept"
		}
		if enc.Encode(map[string]any{
			"id":     *f.ID,
			"result": map[string]any{"decision": decision},
		}) != nil {
			return true, false
		}
		return true, true
	}
	read := func(id int, dst any) bool {
		for lines.Scan() {
			var f codexFrame
			if json.Unmarshal(lines.Bytes(), &f) != nil || f.Error != nil {
				return false
			}
			if f.ID == nil {
				if f.Method == "" {
					return false
				}
				continue
			}
			// Fail closed on unknown server requests; allow known approval requests only via hooks.OnPermission.
			if f.Method != "" {
				if handled, ok := handleApproval(f); handled && ok {
					continue
				}
				r.State = "blocked"
				return false
			}
			return *f.ID == id && json.Unmarshal(f.Result, dst) == nil
		}
		return false
	}
	var init struct{ UserAgent string }
	if !send(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "nisoo_local", "version": "1.4.0"}}) || !read(1, &init) || init.UserAgent == "" || !send(0, "initialized", struct{}{}) {
		return
	}
	method := "thread/start"
	params := map[string]any{"cwd": cwd, "sandbox": sandboxMode, "approvalPolicy": "untrusted", "modelProvider": "nisoo_local", "model": c.Model}
	if thread != "" {
		params["threadId"] = thread
		method = "thread/resume"
	}
	var res struct {
		Thread struct {
			ID    string
			Turns []codexTurn
		}
		Model, ModelProvider, ApprovalPolicy string
		Sandbox                              struct{ Type string }
	}
	expectedSandbox := "readOnly"
	if allowWrite {
		expectedSandbox = "workspaceWrite"
	}
	if !send(2, method, params) || !read(2, &res) || res.Thread.ID == "" || res.ModelProvider != "nisoo_local" || res.Model != c.Model || (res.Sandbox.Type != expectedSandbox && res.Sandbox.Type != "readOnly") || res.ApprovalPolicy != "untrusted" {
		return
	}
	if thread != "" {
		ts := res.Thread.Turns
		if thread != res.Thread.ID || len(ts) == 0 || ts[len(ts)-1].ID != priorTurn || ts[len(ts)-1].Status != "completed" {
			r.State = "changed"
			return
		}
	}
	r.Thread = res.Thread.ID
	r.State = "unknown"
	var started struct{ Turn codexTurn }
	if !send(3, "turn/start", map[string]any{"threadId": r.Thread, "input": []any{map[string]any{"type": "text", "text": prompt, "text_elements": []any{}}}}) || !read(3, &started) || started.Turn.ID == "" {
		return
	}
	r.Turn = started.Turn.ID
	var streamed strings.Builder
	for lines.Scan() {
		var f codexFrame
		if json.Unmarshal(lines.Bytes(), &f) != nil || f.Error != nil {
			return
		}
		if f.ID != nil {
			if f.Method != "" {
				if handled, ok := handleApproval(f); handled && ok {
					continue
				}
			}
			r.State = "blocked"
			return
		}
		switch f.Method {
		case "item/agentMessage/delta", "agentMessage/delta":
			var deltaEv struct {
				ThreadID string `json:"threadId"`
				TurnID   string `json:"turnId"`
				Delta    string `json:"delta"`
			}
			if json.Unmarshal(f.Params, &deltaEv) == nil && (deltaEv.ThreadID == "" || deltaEv.ThreadID == r.Thread) && deltaEv.Delta != "" {
				if streamed.Len()+len(deltaEv.Delta) <= 32000 {
					streamed.WriteString(deltaEv.Delta)
					if hooks.OnEvent != nil {
						hooks.OnEvent(ACPStreamEvent{Kind: "delta", Text: deltaEv.Delta})
					}
				}
			}
			continue
		case "item/completed", "turn/completed":
		default:
			continue
		}
		var event struct {
			ThreadID, TurnID string
			Turn             codexTurn
			Item             struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Path  string `json:"path"`
				Patch string `json:"patch"`
				Diff  string `json:"diff"`
			}
		}
		if json.Unmarshal(f.Params, &event) != nil || event.ThreadID != r.Thread {
			return
		}
		if f.Method == "item/completed" {
			if event.TurnID != r.Turn {
				return
			}
			switch event.Item.Type {
			case "agentMessage":
				if len(event.Item.Text) > 32000 {
					return
				}
				r.Reply = event.Item.Text
				if streamed.Len() == 0 && r.Reply != "" && hooks.OnEvent != nil {
					hooks.OnEvent(ACPStreamEvent{Kind: "delta", Text: r.Reply})
				}
			case "fileChange":
				patch := event.Item.Patch
				if patch == "" {
					patch = event.Item.Diff
				}
				if hooks.OnEvent != nil {
					hooks.OnEvent(ACPStreamEvent{
						Kind:  "diff",
						Path:  event.Item.Path,
						Patch: patch,
						Title: "Codex 文件改动",
					})
				}
			}
			continue
		}
		if event.Turn.ID != r.Turn {
			return
		}
		if r.Reply == "" && streamed.Len() > 0 {
			r.Reply = streamed.String()
		}
		switch event.Turn.Status {
		case "completed":
			if relay.forwarded.Load() && strings.TrimSpace(r.Reply) != "" {
				r.State = "completed"
			}
		case "failed", "interrupted":
			r.State = event.Turn.Status
		}
		_ = in.Close()
		_ = waitOrKillChild(cmd, 2*time.Second)
		return
	}
	return
}
