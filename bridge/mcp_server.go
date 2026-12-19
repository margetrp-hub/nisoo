package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	mcpProtocolVersion = "2025-06-18"
	maxMCPRequestBytes = 2 * 1024 * 1024
)

type MCPHTTPServer struct {
	Manager   *BridgeManager
	AuthToken string
}

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (s *MCPHTTPServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !s.authorized(r) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"service": "erdai-dev-bridge",
			"runners": s.Manager.ListRunners(),
			"repos":   s.Manager.Repos.Roots(),
		})
	})
	mux.HandleFunc("/mcp", s.handleMCP)
	return mux
}

func (s *MCPHTTPServer) authorized(r *http.Request) bool {
	expected := strings.TrimSpace(s.AuthToken)
	if expected == "" || len(r.Header.Values("Authorization")) != 1 {
		return false
	}
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
		got := strings.TrimSpace(authHeader[7:])
		if len(got) == len(expected) && subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1 {
			return true
		}
	}
	return false
}

func (s *MCPHTTPServer) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxMCPRequestBytes+1))
	if err != nil || len(rawBody) > maxMCPRequestBytes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid or oversized request"})
		return
	}
	var req jsonRPCRequest
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"jsonrpc": "2.0",
			"id":      nil,
			"error":   map[string]any{"code": -32700, "message": "parse error"},
		})
		return
	}
	// JSON-RPC notification (no id)
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	switch req.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "erdai-dev-bridge-session")
		writeRPCResult(w, req.ID, map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "erdai-dev-bridge",
				"version": "0.35.0",
			},
		})
	case "tools/list":
		writeRPCResult(w, req.ID, map[string]any{
			"tools": s.toolDefinitions(),
		})
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			writeRPCError(w, req.ID, -32602, "invalid params")
			return
		}
		payload, isErr := s.dispatchTool(r.Context(), params.Name, params.Arguments)
		writeRPCResult(w, req.ID, map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": mustJSONString(payload)},
			},
			"isError": isErr,
		})
	default:
		writeRPCError(w, req.ID, -32601, fmt.Sprintf("method %q not found", req.Method))
	}
}

var staticToolDefinitions = []map[string]any{
	{
		"name":        "dev_runners_list",
		"description": "列出本机开发机上所有受支持的外部编码引擎（agy/codex/claude/opencode/gemini）是否就绪及配置路径；调度前或用户询问可用引擎时先调用。",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	},
	{
		"name":        "dev_task_submit",
		"description": "向指定编码引擎提交异步开发任务。必须显式传入用户点名的 runner（如 agy、codex、claude、opencode、gemini），若指定引擎未安装会直接报错不会偷换。edit 模式会自动新建 git worktree 并先出规划等待批准。",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"goal"},
			"properties": map[string]any{
				"runner": map[string]any{"type": "string", "description": "点名调度的引擎：agy、codex、claude、opencode、gemini"},
				"repo":   map[string]any{"type": "string", "description": "白名单内的仓库名称或路径（单仓库白名单时可省略）"},
				"goal":   map[string]any{"type": "string", "description": "清晰的任务目标描述"},
				"mode":   map[string]any{"type": "string", "enum": []string{"readonly", "plan", "edit"}, "description": "执行模式：readonly(只读分析)、plan(仅规划)、edit(隔离worktree+先审后改)"},
			},
		},
	},
	{
		"name":        "dev_task_status",
		"description": "查询异步开发任务的当前状态、所属引擎、规划文本、隔离分支、改动文件列表与结果摘要；不传 job_id 时返回全部任务列表。",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"job_id": map[string]any{"type": "string"},
			},
		},
	},
	{
		"name":        "dev_task_approve",
		"description": "对处于 awaiting_approval（规划待批准）的 edit 任务执行主人批准或驳回清理。",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"job_id", "allow"},
			"properties": map[string]any{
				"job_id": map[string]any{"type": "string"},
				"allow":  map[string]any{"type": "boolean"},
				"note":   map[string]any{"type": "string"},
			},
		},
	},
	{
		"name":        "dev_task_cancel",
		"description": "立即取消正在规划或执行中的异步开发任务。",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"job_id"},
			"properties": map[string]any{
				"job_id": map[string]any{"type": "string"},
			},
		},
	},
	{
		"name":        "dev_ide_context",
		"description": "查询白名单仓库或某任务隔离 worktree 的 git 状态与 diff 摘要，或触发本地 IDE 打开该 worktree 目录。",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"repo":   map[string]any{"type": "string"},
				"action": map[string]any{"type": "string", "enum": []string{"status", "diff_summary", "open_worktree"}},
				"job_id": map[string]any{"type": "string"},
			},
		},
	},
	{
		"name":        "dev_recipes_list",
		"description": "列出可复用的多引擎标准开发配方（如先编码后交叉审查、先规划后实施），便于组合固定工程流程。",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	},
	{
		"name":        "dev_pipeline_submit",
		"description": "在共享隔离 worktree 上显式编排多引擎串行接力链（如第1步用 codex 写代码，第2步用 agy 或 claude 审查）。每一步都必须显式传入用户点名的 runner，绝不静默降级替换。",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"steps"},
			"properties": map[string]any{
				"repo": map[string]any{"type": "string", "description": "白名单仓库名称或路径"},
				"steps": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type":     "object",
						"required": []string{"runner", "goal"},
						"properties": map[string]any{
							"runner": map[string]any{"type": "string", "description": "本步必须显式指定的引擎（agy/codex/claude/opencode/gemini）"},
							"goal":   map[string]any{"type": "string"},
							"mode":   map[string]any{"type": "string", "enum": []string{"readonly", "plan", "edit"}},
						},
					},
				},
			},
		},
	},
}

func (s *MCPHTTPServer) toolDefinitions() []map[string]any {
	return staticToolDefinitions
}

func (s *MCPHTTPServer) dispatchTool(ctx context.Context, name string, args map[string]any) (any, bool) {
	strArg := func(k string) string {
		v, _ := args[k].(string)
		return strings.TrimSpace(v)
	}
	switch name {
	case "dev_runners_list":
		return map[string]any{
			"runners":       s.Manager.ListRunners(),
			"repos":         s.Manager.Repos.Roots(),
			"defaultRunner": s.Manager.DefaultRunner,
		}, false
	case "dev_task_submit":
		job, err := s.Manager.SubmitTask(ctx, strArg("runner"), strArg("repo"), strArg("goal"), strArg("mode"))
		if err != nil {
			var rErr *RunnerError
			if ok := asRunnerErr(err, &rErr); ok {
				return map[string]any{"ok": false, "code": rErr.Code, "error": rErr.Message, "detail": rErr.Detail}, true
			}
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{"ok": true, "job": job}, false
	case "dev_task_status":
		jid := strArg("job_id")
		if jid == "" {
			return map[string]any{"ok": true, "jobs": s.Manager.ListTasks()}, false
		}
		job, err := s.Manager.GetTask(jid)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{"ok": true, "job": job}, false
	case "dev_task_approve":
		allow, _ := args["allow"].(bool)
		job, err := s.Manager.ApproveTask(strArg("job_id"), allow, strArg("note"))
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{"ok": true, "job": job}, false
	case "dev_task_cancel":
		job, err := s.Manager.CancelTask(strArg("job_id"))
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{"ok": true, "job": job}, false
	case "dev_ide_context":
		res, err := s.Manager.IDEContext(strArg("repo"), strArg("action"), strArg("job_id"))
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		res["ok"] = true
		return res, false
	case "dev_recipes_list":
		return map[string]any{"ok": true, "recipes": ListBridgeRecipes()}, false
	case "dev_pipeline_submit":
		var req PipelineRequest
		req.Repo = strArg("repo")
		if rawSteps, ok := args["steps"].([]any); ok {
			for _, item := range rawSteps {
				m, _ := item.(map[string]any)
				if m == nil {
					continue
				}
				r, _ := m["runner"].(string)
				g, _ := m["goal"].(string)
				md, _ := m["mode"].(string)
				req.Steps = append(req.Steps, PipelineStep{Runner: r, Goal: g, Mode: md})
			}
		}
		job, err := s.Manager.SubmitPipeline(req)
		if err != nil {
			var rErr *RunnerError
			if ok := asRunnerErr(err, &rErr); ok {
				return map[string]any{"ok": false, "code": rErr.Code, "error": rErr.Message, "detail": rErr.Detail}, true
			}
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{"ok": true, "job": job}, false
	default:
		return map[string]any{"ok": false, "error": fmt.Sprintf("unknown tool %q", name)}, true
	}
}

func asRunnerErr(err error, target **RunnerError) bool {
	if err == nil {
		return false
	}
	if re, ok := err.(*RunnerError); ok {
		*target = re
		return true
	}
	return false
}

func writeRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
