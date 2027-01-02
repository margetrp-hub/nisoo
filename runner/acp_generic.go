// Package runner executes local coding assistants (Codex, Claude, Gemini, and
// ACP-compatible stdio harnesses) under isolated worktrees and command limits.
package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ACPSpec describes a declarative Agent Client Protocol (ACP 1) stdio adapter.
type ACPSpec struct {
	ID                  string   `json:"id"`
	Binary              string   `json:"binary"`
	Args                []string `json:"args"`
	ExpectedVersion     string   `json:"expectedVersion,omitempty"`
	WorkDir             string   `json:"workDir,omitempty"`
	AllowWorkspaceWrite bool     `json:"allowWorkspaceWrite,omitempty"`
	LockGitPush         bool     `json:"lockGitPush,omitempty"`
}

func BuiltinACPSpec(id string) (ACPSpec, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, a := range adapters {
		if a.id == id && a.acpGeneric {
			return ACPSpec{
				ID:              a.id,
				Binary:          a.binary,
				Args:            slices.Clone(a.args),
				ExpectedVersion: a.version,
			}, true
		}
	}
	return ACPSpec{}, false
}

// InspectCustomACP probes a user-declared ACP 1 CLI without launching arbitrary shell commands.
func InspectCustomACP(ctx context.Context, spec ACPSpec, handshake bool, fallbackDir string) Assistant {
	a := adapter{
		id:         strings.TrimSpace(spec.ID),
		binary:     strings.TrimSpace(spec.Binary),
		protocol:   "ACP 1",
		version:    strings.TrimSpace(spec.ExpectedVersion),
		args:       slices.Clone(spec.Args),
		acpGeneric: true,
	}
	if a.id == "" || a.binary == "" {
		return Assistant{ID: a.id, Protocol: "ACP 1", Status: "missing"}
	}
	return inspect(ctx, a, locateBinary(a.id, a.binary), handshake, fallbackDir)
}

// ACPStreamEvent carries incremental updates from an active ACP 1 stdio turn.
type ACPStreamEvent struct {
	Kind      string `json:"kind"` // delta | diff | approval_request
	Text      string `json:"text,omitempty"`
	Path      string `json:"path,omitempty"`
	Patch     string `json:"patch,omitempty"`
	RequestID string `json:"requestId,omitempty"`
	Title     string `json:"title,omitempty"`
	Scope     string `json:"scope,omitempty"`
}

// ACPStreamHooks lets callers stream token deltas, persist live diffs, and handle
// mid-turn permission requests through Core's single-authority approval queue.
type ACPStreamHooks struct {
	OnEvent      func(ACPStreamEvent)
	OnPermission func(ctx context.Context, reqID, title, target string) bool
}

// AskACP runs a single-turn or resumed ACP 1 session over stdio.
// It enforces A34: missing resume capability returns "unsupported_capability",
// version mismatch returns "unverified", incompatible handshake returns "incompatible",
// and missing binaries or offline failures return "unavailable" without mutating drafts.
func AskACP(ctx context.Context, spec ACPSpec, home, thread string, transcript []string) AssistantReceipt {
	return AskACPStream(ctx, spec, home, thread, transcript, ACPStreamHooks{})
}

// AskACPStream runs an ACP 1 stdio session while streaming deltas, diffs, and interactive permissions.
func AskACPStream(ctx context.Context, spec ACPSpec, home, thread string, transcript []string, hooks ACPStreamHooks) AssistantReceipt {
	x := locateBinary(spec.ID, spec.Binary)
	return askACPWithExecutable(ctx, spec, x, home, thread, transcript, hooks)
}

func askACPWithExecutable(ctx context.Context, spec ACPSpec, x executable, home, thread string, transcript []string, hooks ACPStreamHooks) (receipt AssistantReceipt) {
	receipt.State = "unavailable"
	if x.path == "" || !filepath.IsAbs(home) || len(transcript) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	cwd := filepath.Join(home, "empty")
	if os.MkdirAll(cwd, 0o700) != nil {
		return
	}
	if wd := strings.TrimSpace(spec.WorkDir); wd != "" && filepath.IsAbs(wd) {
		if info, statErr := os.Stat(wd); statErr == nil && info.IsDir() {
			cwd = wd
		}
	}
	// 1. Version verification before execution (A34).
	verOut, err := cachedVersionOutput(ctx, x, home)
	if err != nil {
		return
	}
	aSpec := adapter{id: spec.ID, binary: spec.Binary, protocol: "ACP 1", version: spec.ExpectedVersion, args: spec.Args, acpGeneric: true}
	ver := extractVersionToken(aSpec, verOut)
	if ver == "" {
		receipt.State = "incompatible"
		return
	}
	if !versionSatisfies(ver, spec.ExpectedVersion) {
		receipt.State = "unverified"
		return
	}

	cmd := x.isolatedCommand(ctx, home, spec.Args...)
	cmd.Dir = cwd
	allowWrite := spec.AllowWorkspaceWrite && strings.TrimSpace(spec.WorkDir) != "" && cwd == strings.TrimSpace(spec.WorkDir)
	cmd.Env = append(cmd.Env, "NISOO_WORKSPACE_WRITE="+map[bool]string{true: "1", false: "0"}[allowWrite])
	if spec.LockGitPush || strings.TrimSpace(spec.WorkDir) != "" {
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
		_ = in.Close()
		if cmd.ProcessState == nil {
			cancelChild(cmd)
		}
	}()

	lines := bufio.NewScanner(io.LimitReader(out, 8<<20))
	lines.Buffer(make([]byte, 4096), 2<<20)
	enc := json.NewEncoder(in)
	var reply strings.Builder
	replyTruncated := false

	call := func(id int, method string, params any, dst any) bool {
		if enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}) != nil {
			return false
		}
		for lines.Scan() {
			var frame struct {
				JSONRPC, Method string
				ID              json.RawMessage
				Result, Error   json.RawMessage
				Params          struct {
					SessionID string `json:"sessionId"`
					ToolCall  struct {
						ToolCallID string `json:"toolCallId"`
						Title      string `json:"title"`
						Kind       string `json:"kind"`
					} `json:"toolCall"`
					Update struct {
						SessionUpdate string `json:"sessionUpdate"`
						Path          string `json:"path"`
						Patch         string `json:"patch"`
						Title         string `json:"title"`
						Content       struct {
							Type string `json:"type"`
							Text string `json:"text"`
						} `json:"content"`
					} `json:"update"`
				} `json:"params"`
			}
			if json.Unmarshal(lines.Bytes(), &frame) != nil || frame.JSONRPC != "2.0" || frame.Error != nil {
				return false
			}
			hasID := len(frame.ID) > 0 && string(frame.ID) != "null"
			if hasID {
				if frame.Method != "" {
					if frame.Method == "session/request_permission" && hooks.OnPermission != nil {
						reqKey := frame.Params.ToolCall.ToolCallID
						if strings.TrimSpace(reqKey) == "" {
							reqKey = "acp-perm"
						}
						title := strings.TrimSpace(frame.Params.ToolCall.Title)
						if title == "" {
							title = "原生助手权限申请"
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
							"id":      frame.ID,
							"result":  map[string]any{"outcome": outcome},
						}) != nil {
							return false
						}
						continue
					}
					receipt.State = "blocked"
					return false
				}
				var gotID int
				return json.Unmarshal(frame.ID, &gotID) == nil && gotID == id && json.Unmarshal(frame.Result, dst) == nil
			}
			if frame.Method == "session/update" && id == 3 {
				switch frame.Params.Update.SessionUpdate {
				case "agent_message_chunk":
					if frame.Params.Update.Content.Type == "text" {
						chunk := frame.Params.Update.Content.Text
						if !replyTruncated {
							if reply.Len()+len(chunk) <= 32000 {
								reply.WriteString(chunk)
							} else {
								replyTruncated = true
							}
						}
						if hooks.OnEvent != nil && chunk != "" {
							hooks.OnEvent(ACPStreamEvent{Kind: "delta", Text: chunk})
						}
					}
				case "tool_call_diff", "file_diff":
					if hooks.OnEvent != nil {
						hooks.OnEvent(ACPStreamEvent{
							Kind:  "diff",
							Path:  frame.Params.Update.Path,
							Patch: frame.Params.Update.Patch,
							Title: frame.Params.Update.Title,
						})
					}
				}
			}
		}
		return false
	}

	var initRes struct {
		ProtocolVersion   int `json:"protocolVersion"`
		AgentCapabilities *struct {
			SessionCapabilities map[string]json.RawMessage `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	if !call(1, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]string{"name": "nisoo", "version": "1.4.0"},
		"clientCapabilities": struct{}{},
	}, &initRes) || initRes.ProtocolVersion != 1 || initRes.AgentCapabilities == nil {
		receipt.State = "incompatible"
		return
	}

	// Enforce A34: never attempt session/resume if adapter does not advertise resume capability.
	if thread != "" && initRes.AgentCapabilities.SessionCapabilities["resume"] == nil {
		receipt.State = "unsupported_capability"
		return
	}

	method := "session/new"
	params := map[string]any{"cwd": cwd, "mcpServers": []any{}}
	if thread != "" {
		method = "session/resume"
		params["sessionId"] = thread
	}
	var sessRes struct {
		SessionID string `json:"sessionId"`
	}
	if !call(2, method, params, &sessRes) {
		if receipt.State == "unavailable" {
			receipt.State = "interrupted"
		}
		return
	}
	sessionID := strings.TrimSpace(sessRes.SessionID)
	if sessionID == "" {
		sessionID = thread
	}
	receipt.Thread = sessionID

	promptText := transcript[len(transcript)-1]
	var promptRes struct {
		StopReason string `json:"stopReason"`
		TurnID     string `json:"turnId"`
	}
	if !call(3, "session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    []map[string]string{{"type": "text", "text": promptText}},
	}, &promptRes) {
		if receipt.State == "unavailable" {
			receipt.State = "interrupted"
		}
		return
	}

	receipt.Turn = promptRes.TurnID
	if receipt.Turn == "" {
		receipt.Turn = "acp-turn-1"
	}
	receipt.Reply = strings.TrimSpace(reply.String())
	if promptRes.StopReason == "" || promptRes.StopReason == "end_turn" || promptRes.StopReason == "completed" {
		receipt.State = "completed"
	} else {
		receipt.State = promptRes.StopReason
	}
	_ = in.Close()
	_ = waitOrKillChild(cmd, 1500*time.Millisecond)
	return receipt
}
