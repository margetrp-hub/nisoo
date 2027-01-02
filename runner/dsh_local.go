package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const DSHModel = "deepseek-v4-flash"

// DSH injects workspace reminders, metadata and local directories even in an
// empty cwd. Compare every message against the approved transcript. Rebuild
// the outgoing request instead of forwarding the CLI body or its headers.
func dshPayload(raw []byte, transcript []string) ([]byte, bool) {
	var req struct {
		Model    string
		Stream   bool
		Tools    []json.RawMessage
		Messages []struct {
			Role    string
			Content []struct{ Type, Text string }
		}
	}
	if json.Unmarshal(raw, &req) != nil || req.Model != DSHModel || !req.Stream || len(req.Tools) != 0 || len(transcript)%2 != 1 || len(req.Messages) != len(transcript) {
		return nil, false
	}
	messages := make([]map[string]string, 0, len(transcript))
	for i, m := range req.Messages {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if m.Role != role || len(m.Content) == 0 || m.Content[0].Type != "text" || m.Content[0].Text != transcript[i] {
			return nil, false
		}
		for _, extra := range m.Content[1:] {
			if role != "user" || extra.Type != "text" || !strings.HasPrefix(extra.Text, "<system-reminder>") {
				return nil, false
			}
		}
		messages = append(messages, map[string]string{"role": role, "content": transcript[i]})
	}
	body, err := json.Marshal(map[string]any{"model": DSHModel, "stream": true, "messages": messages, "max_tokens": 4096})
	return body, err == nil
}

// DSHStreamOptions configures a single DSH ACP turn with explicit write governance.
type DSHStreamOptions struct {
	WorkDir             string
	Home                string
	Thread              string
	AllowWorkspaceWrite bool
	Transcript          []string
}

func (c LocalProvider) AskDSH(ctx context.Context, home, thread string, transcript []string) AssistantReceipt {
	return c.AskDSHStreamWithOptions(ctx, DSHStreamOptions{
		Home:       home,
		Thread:     thread,
		Transcript: transcript,
	}, ACPStreamHooks{})
}

func (c LocalProvider) AskDSHStream(ctx context.Context, workDir, home, thread string, transcript []string, hooks ACPStreamHooks) (receipt AssistantReceipt) {
	return c.AskDSHStreamWithOptions(ctx, DSHStreamOptions{
		WorkDir:    workDir,
		Home:       home,
		Thread:     thread,
		Transcript: transcript,
	}, hooks)
}

func (c LocalProvider) AskDSHStreamWithOptions(ctx context.Context, opts DSHStreamOptions, hooks ACPStreamHooks) (receipt AssistantReceipt) {
	workDir, home, thread, transcript := opts.WorkDir, opts.Home, opts.Thread, opts.Transcript
	receipt.State = "unavailable"
	if !c.Valid() || c.Model != DSHModel || !filepath.IsAbs(home) || len(transcript)%2 != 1 || (thread == "") != (len(transcript) == 1) {
		return
	}
	x := locate("dsh")
	if x.path == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cwd := filepath.Join(home, "empty")
	if os.MkdirAll(cwd, 0700) != nil {
		return
	}
	if wd := strings.TrimSpace(workDir); wd != "" && filepath.IsAbs(wd) {
		if info, statErr := os.Stat(wd); statErr == nil && info.IsDir() {
			cwd = wd
		}
	}
	version, err := cachedVersionOutput(ctx, x, home)
	if err != nil || strings.TrimSpace(version) != adapters[1].version {
		return
	}
	relay, err := c.startRelay(ctx, "/messages", func(raw []byte) ([]byte, bool) { return dshPayload(raw, transcript) })
	if err != nil {
		return
	}
	defer relay.server.Close()
	patch := []map[string]any{{"id": "llm-deepseek", "config": map[string]string{"baseURL": relay.base}}}
	for _, name := range strings.Fields("agent-instructions skill-filesystem session-log-deepseek plugin-package-inventory-deepseek session-title-llm llm-deepseek-account tool-fs tool-bash tool-pwsh tool-web tool-fs-search tool-subagent tool-subagent-fork tool-skill tool-jobs tool-agent-team tool-subagent-control tool-workflow tool-working-directory tool-goal tool-todo") {
		patch = append(patch, map[string]any{"id": name, "disabled": true})
	}
	config, _ := json.Marshal(patch)
	file := filepath.Join(home, "nisoo.yaml")
	if os.WriteFile(file, config, 0600) != nil {
		return
	}
	cmd := x.isolatedCommand(ctx, home, "--profile", "acp", "--patch", file)
	cmd.Dir = cwd
	dshPermMode := "read-only"
	allowWrite := opts.AllowWorkspaceWrite && strings.TrimSpace(workDir) != "" && cwd == strings.TrimSpace(workDir)
	if allowWrite {
		dshPermMode = "default"
	}
	cmd.Env = append(cmd.Env,
		"DSH_PERMISSION_MODE="+dshPermMode,
		"NISOO_WORKSPACE_WRITE="+map[bool]string{true: "1", false: "0"}[allowWrite],
		"DEEPSEEK_API_KEY=nisoo-local-placeholder",
	)
	if allowWrite {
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
	lines := bufio.NewScanner(io.LimitReader(out, 8<<20))
	lines.Buffer(make([]byte, 4096), 2<<20)
	enc := json.NewEncoder(in)
	var reply strings.Builder
	call := func(id int, method string, params any, dst any) bool {
		if enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}) != nil {
			return false
		}
		for lines.Scan() {
			var frame struct {
				JSONRPC, Method string
				ID              *int
				Result, Error   json.RawMessage
				Params          struct {
					SessionID string
					ToolCall  struct {
						ToolCallID string `json:"toolCallId"`
						Title      string `json:"title"`
						Kind       string `json:"kind"`
					} `json:"toolCall"`
					Update struct {
						SessionUpdate string
						Path          string
						Patch         string
						Title         string
						Content       struct{ Type, Text string }
					}
				}
			}
			if json.Unmarshal(lines.Bytes(), &frame) != nil || frame.JSONRPC != "2.0" || frame.Error != nil {
				return false
			}
			if frame.ID != nil {
				if frame.Method != "" {
					if frame.Method == "session/request_permission" && hooks.OnPermission != nil {
						reqKey := strings.TrimSpace(frame.Params.ToolCall.ToolCallID)
						if reqKey == "" {
							reqKey = "dsh-perm"
						}
						title := strings.TrimSpace(frame.Params.ToolCall.Title)
						if title == "" {
							title = "DSH 权限申请"
						}
						scope := strings.TrimSpace(frame.Params.ToolCall.Kind)
						if scope == "" {
							scope = "execute"
						}
						if hooks.OnEvent != nil {
							hooks.OnEvent(ACPStreamEvent{Kind: "approval_request", RequestID: reqKey, Title: title, Scope: scope})
						}
						approved := hooks.OnPermission(ctx, reqKey, title, scope)
						outcome := map[string]any{"outcome": "cancelled"}
						if approved {
							outcome = map[string]any{"outcome": "selected", "optionId": "allow_once"}
						}
						if enc.Encode(map[string]any{
							"jsonrpc": "2.0",
							"id":      *frame.ID,
							"result":  map[string]any{"outcome": outcome},
						}) != nil {
							return false
						}
						continue
					}
					receipt.State = "blocked"
					return false
				}
				return *frame.ID == id && json.Unmarshal(frame.Result, dst) == nil
			}
			if id != 3 {
				continue
			}
			if frame.Method != "session/update" || frame.Params.SessionID != receipt.Thread {
				return false
			}
			update := frame.Params.Update
			switch update.SessionUpdate {
			case "agent_message_chunk":
				if update.Content.Type != "text" || reply.Len()+len(update.Content.Text) > 32000 {
					return false
				}
				reply.WriteString(update.Content.Text)
				if hooks.OnEvent != nil && update.Content.Text != "" {
					hooks.OnEvent(ACPStreamEvent{Kind: "delta", Text: update.Content.Text})
				}
			case "tool_call_diff", "file_diff":
				if hooks.OnEvent != nil {
					hooks.OnEvent(ACPStreamEvent{Kind: "diff", Path: update.Path, Patch: update.Patch, Title: update.Title})
				}
			case "usage_update", "agent_thought_chunk", "session_info_update":
			default:
				receipt.State = "blocked"
				return false
			}
		}
		return false
	}
	var init struct {
		ProtocolVersion   int
		AgentCapabilities struct{ SessionCapabilities map[string]json.RawMessage }
	}
	if !call(1, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": struct{}{}}, &init) || init.ProtocolVersion != 1 || init.AgentCapabilities.SessionCapabilities["resume"] == nil {
		return
	}
	method := "session/new"
	params := map[string]any{"cwd": cwd, "mcpServers": []any{}}
	if thread != "" {
		method = "session/resume"
		params["sessionId"] = thread
	}
	var session struct {
		SessionID     string
		ConfigOptions []struct {
			ID           string
			CurrentValue string
		}
	}
	if !call(2, method, params, &session) {
		return
	}
	matched := false
	for _, o := range session.ConfigOptions {
		if o.ID == "model" && o.CurrentValue == `["deepseek-official","deepseek-v4-flash"]` {
			matched = true
		}
	}
	if !matched || thread != "" && session.SessionID != "" && thread != session.SessionID {
		return
	}
	if thread == "" {
		thread = session.SessionID
	}
	if thread == "" {
		return
	}
	receipt.Thread = thread
	receipt.State = "unknown"
	var terminal struct{ StopReason string }
	if !call(3, "session/prompt", map[string]any{"sessionId": thread, "prompt": []map[string]string{{"type": "text", "text": transcript[len(transcript)-1]}}}, &terminal) {
		return
	}
	if terminal.StopReason != "end_turn" || !relay.forwarded.Load() || strings.TrimSpace(reply.String()) == "" {
		receipt.State = "failed"
		return
	}
	receipt.State = "completed"
	receipt.Reply = reply.String()
	call(4, "session/close", map[string]string{"sessionId": thread}, &struct{}{})
	_ = in.Close()
	_ = waitOrKillChild(cmd, 2*time.Second)
	return
}
