package main

import (
	"context"
	"fmt"
	"nisoo/runner"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type RunnerID string

const (
	RunnerAgy      RunnerID = "agy"
	RunnerCodex    RunnerID = "codex"
	RunnerClaude   RunnerID = "claude"
	RunnerOpenCode RunnerID = "opencode"
	RunnerGemini   RunnerID = "gemini"
	RunnerMock     RunnerID = "mock"
)

var allSupportedRunners = []RunnerID{
	RunnerAgy,
	RunnerCodex,
	RunnerClaude,
	RunnerOpenCode,
	RunnerGemini,
	RunnerMock,
}

type RunnerConfig struct {
	AgyBin      string `json:"agyBin,omitempty"`
	CodexBin    string `json:"codexBin,omitempty"`
	ClaudeBin   string `json:"claudeBin,omitempty"`
	OpenCodeBin string `json:"opencodeBin,omitempty"`
	GeminiBin   string `json:"geminiBin,omitempty"`
	EnableMock  bool   `json:"enableMock,omitempty"`
}

type RunnerStatus struct {
	ID        RunnerID `json:"id"`
	Label     string   `json:"label"`
	Available bool     `json:"available"`
	Path      string   `json:"path,omitempty"`
	Notes     string   `json:"notes,omitempty"`
}

type RunnerExecRequest struct {
	Runner  RunnerID
	WorkDir string
	Mode    string // readonly | plan | edit
	Phase   string // plan | execute
	Prompt  string
	JobID   string
}

type RunnerExecResult struct {
	Summary    string
	StdoutTail string
	StderrTail string
	ExitCode   int
}

type RunnerError struct {
	Code    string
	Message string
	Detail  string
}

func (e *RunnerError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%s: %s (%s)", e.Code, e.Message, e.Detail)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func NormalizeRunnerID(raw string) (RunnerID, bool) {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	switch cleaned {
	case "agy", "antigravity", "反重力":
		return RunnerAgy, true
	case "codex", "codex-cli", "openai-codex":
		return RunnerCodex, true
	case "claude", "claude-code", "claudecode":
		return RunnerClaude, true
	case "opencode", "open-code":
		return RunnerOpenCode, true
	case "gemini", "gemini-cli":
		return RunnerGemini, true
	case "mock", "test-mock":
		return RunnerMock, true
	default:
		return "", false
	}
}

func runnerDisplayName(id RunnerID) string {
	switch id {
	case RunnerAgy:
		return "Antigravity CLI (agy)"
	case RunnerCodex:
		return "OpenAI Codex CLI (codex)"
	case RunnerClaude:
		return "Claude Code CLI (claude)"
	case RunnerOpenCode:
		return "OpenCode CLI (opencode)"
	case RunnerGemini:
		return "Gemini CLI (gemini)"
	case RunnerMock:
		return "Offline Mock Runner (mock)"
	default:
		return string(id)
	}
}

type runnerDetectCacheEntry struct {
	statuses  []RunnerStatus
	expiresAt time.Time
}

const runnerDetectCacheTTL = 15 * time.Second

var (
	runnerDetectCacheMu sync.Mutex
	runnerDetectCache   = map[RunnerConfig]runnerDetectCacheEntry{}
)

func DetectRunners(cfg RunnerConfig) []RunnerStatus {
	now := time.Now()
	runnerDetectCacheMu.Lock()
	if entry, ok := runnerDetectCache[cfg]; ok && now.Before(entry.expiresAt) {
		out := append([]RunnerStatus(nil), entry.statuses...)
		runnerDetectCacheMu.Unlock()
		return out
	}
	runnerDetectCacheMu.Unlock()

	statuses := make([]RunnerStatus, 0, len(allSupportedRunners))
	for _, id := range allSupportedRunners {
		st := RunnerStatus{ID: id, Label: runnerDisplayName(id)}
		switch id {
		case RunnerAgy:
			st.Path = runner.FindExecutable(cfg.AgyBin, "agy")
			st.Available = st.Path != ""
			st.Notes = "官方 Antigravity CLI（无头模式 agy -p）"
		case RunnerCodex:
			st.Path = runner.FindExecutable(cfg.CodexBin, "codex")
			st.Available = st.Path != ""
			st.Notes = "官方 Codex CLI（codex exec）"
		case RunnerClaude:
			st.Path = runner.FindExecutable(cfg.ClaudeBin, "claude")
			st.Available = st.Path != ""
			st.Notes = "Claude Code CLI（claude -p）"
		case RunnerOpenCode:
			st.Path = runner.FindExecutable(cfg.OpenCodeBin, "opencode")
			st.Available = st.Path != ""
			st.Notes = "OpenCode CLI（opencode run）"
		case RunnerGemini:
			st.Path = runner.FindExecutable(cfg.GeminiBin, "gemini")
			st.Available = st.Path != ""
			st.Notes = "Gemini CLI（gemini -p）"
		case RunnerMock:
			st.Available = cfg.EnableMock
			if st.Available {
				st.Path = "builtin://mock"
			}
			st.Notes = "仅用于离线联调与测试的模拟引擎"
		}
		statuses = append(statuses, st)
	}

	runnerDetectCacheMu.Lock()
	if len(runnerDetectCache) > 32 {
		clear(runnerDetectCache)
	}
	runnerDetectCache[cfg] = runnerDetectCacheEntry{
		statuses:  append([]RunnerStatus(nil), statuses...),
		expiresAt: time.Now().Add(runnerDetectCacheTTL),
	}
	runnerDetectCacheMu.Unlock()
	return statuses
}

// ResolveRunner strictly resolves the requested runner without silent cross-engine fallback.
func ResolveRunner(requested string, defaultRunner string, cfg RunnerConfig) (RunnerStatus, error) {
	targetRaw := strings.TrimSpace(requested)
	if targetRaw == "" {
		targetRaw = strings.TrimSpace(defaultRunner)
	}
	statuses := DetectRunners(cfg)
	var availableNames []string
	for _, st := range statuses {
		if st.Available {
			availableNames = append(availableNames, string(st.ID))
		}
	}
	if targetRaw == "" {
		return RunnerStatus{}, &RunnerError{
			Code:    "runner_required",
			Message: "未指定调度引擎，请明确点名要派给哪个引擎（例如 agy、codex、claude、opencode、gemini）",
			Detail:  fmt.Sprintf("当前本机已就绪引擎: %v", availableNames),
		}
	}
	normID, ok := NormalizeRunnerID(targetRaw)
	if !ok {
		return RunnerStatus{}, &RunnerError{
			Code:    "runner_unknown",
			Message: fmt.Sprintf("不支持的引擎名称 %q", targetRaw),
			Detail:  "受支持引擎: agy, codex, claude, opencode, gemini",
		}
	}
	for _, st := range statuses {
		if st.ID == normID {
			if !st.Available {
				return RunnerStatus{}, &RunnerError{
					Code:    "runner_unavailable",
					Message: fmt.Sprintf("点名的引擎 %s (%s) 在本机未安装或未配置可执行文件路径；已拒绝自动切换为其他引擎", st.ID, st.Label),
					Detail:  fmt.Sprintf("请安装或通过环境变量指定路径（例如 %s_BIN），当前已就绪引擎: %v", strings.ToUpper(string(st.ID)), availableNames),
				}
			}
			return st, nil
		}
	}
	return RunnerStatus{}, &RunnerError{Code: "runner_unavailable", Message: "engine not found"}
}

func executeRunnerCommand(ctx context.Context, st RunnerStatus, req RunnerExecRequest) (RunnerExecResult, error) {
	if st.ID == RunnerMock {
		return executeMockRunner(ctx, req)
	}
	if strings.TrimSpace(st.Path) == "" {
		return RunnerExecResult{}, &RunnerError{
			Code:    "runner_unavailable",
			Message: fmt.Sprintf("引擎 %s 可执行路径为空", st.ID),
		}
	}

	var args []string
	switch st.ID {
	case RunnerAgy:
		args = []string{"-p", req.Prompt}
	case RunnerCodex:
		if req.Mode == "readonly" || req.Mode == "plan" || req.Phase == "plan" {
			args = []string{"exec", "--sandbox", "read-only", req.Prompt}
		} else {
			args = []string{"exec", "--sandbox", "workspace-write", req.Prompt}
		}
	case RunnerClaude:
		if req.Mode == "readonly" || req.Mode == "plan" || req.Phase == "plan" {
			args = []string{"-p", req.Prompt, "--permission-mode", "plan"}
		} else {
			args = []string{"-p", req.Prompt}
		}
	case RunnerOpenCode:
		if req.Mode == "readonly" || req.Mode == "plan" || req.Phase == "plan" {
			args = []string{"run", "--agent", "plan", req.Prompt}
		} else {
			args = []string{"run", req.Prompt}
		}
	case RunnerGemini:
		args = []string{"-p", req.Prompt}
	default:
		return RunnerExecResult{}, &RunnerError{Code: "runner_unknown", Message: "unsupported runner"}
	}

	result, err := runner.Run(ctx, st.Path, req.WorkDir, args...)
	return RunnerExecResult{Summary: result.Summary, StdoutTail: result.Stdout, StderrTail: result.Stderr, ExitCode: result.ExitCode}, err
}

func executeMockRunner(ctx context.Context, req RunnerExecRequest) (RunnerExecResult, error) {
	select {
	case <-ctx.Done():
		return RunnerExecResult{ExitCode: -1}, ctx.Err()
	case <-time.After(15 * time.Millisecond):
	}
	if req.Phase == "plan" {
		plan := fmt.Sprintf("[mock][plan] 将在工作目录 %s 针对目标「%s」执行检查与修改。", filepath.Base(req.WorkDir), req.Prompt)
		return RunnerExecResult{Summary: plan, StdoutTail: plan, ExitCode: 0}, nil
	}
	if req.Mode == "edit" {
		notePath := filepath.Join(req.WorkDir, "BRIDGE_TASK_NOTE.md")
		content := fmt.Sprintf("# Task %s\n\n- Runner: mock\n- Goal: %s\n- ExecutedAt: %s\n", req.JobID, req.Prompt, time.Now().UTC().Format(time.RFC3339))
		if err := os.WriteFile(notePath, []byte(content), 0o644); err != nil {
			return RunnerExecResult{ExitCode: 1, StderrTail: err.Error()}, err
		}
		summary := fmt.Sprintf("[mock][edit] 已在隔离 worktree 写入 BRIDGE_TASK_NOTE.md 响应目标「%s」。", req.Prompt)
		return RunnerExecResult{Summary: summary, StdoutTail: summary, ExitCode: 0}, nil
	}
	summary := fmt.Sprintf("[mock][%s] 已只读分析目录 %s，未改动任何文件。", req.Mode, filepath.Base(req.WorkDir))
	return RunnerExecResult{Summary: summary, StdoutTail: summary, ExitCode: 0}, nil
}
