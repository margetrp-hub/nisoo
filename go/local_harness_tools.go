package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
)

// AutonomyMode mirrors the composer's 3-tier execution authority:
//   - "approve": 危险先批 (read-only runs immediately; write/mutating commands ask approval)
//   - "auto":    常规放行 (read-only & normal workspace commands run; destructive commands ask approval)
//   - "solo":    静默执行 (autonomous execution; hard destructive commands still require approval)
type AutonomyMode string

const (
	AutonomyApprove AutonomyMode = "approve"
	AutonomyAuto    AutonomyMode = "auto"
	AutonomySolo    AutonomyMode = "solo"
)

type autonomyModeContextKey struct{}
type projectIDContextKey struct{}

func normalizeAutonomyMode(raw string) AutonomyMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "solo", "静默执行":
		return AutonomySolo
	case "auto", "常规放行":
		return AutonomyAuto
	case "approve", "危险先批":
		return AutonomyApprove
	default:
		return AutonomyApprove
	}
}

func withAutonomyMode(ctx context.Context, mode AutonomyMode) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, autonomyModeContextKey{}, normalizeAutonomyMode(string(mode)))
}

func autonomyModeFromContext(ctx context.Context) AutonomyMode {
	if ctx == nil {
		return AutonomyApprove
	}
	if v, ok := ctx.Value(autonomyModeContextKey{}).(AutonomyMode); ok && v != "" {
		return normalizeAutonomyMode(string(v))
	}
	return AutonomyApprove
}

func withProjectIDContext(ctx context.Context, projectID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, projectIDContextKey{}, strings.TrimSpace(projectID))
}

func projectIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(projectIDContextKey{}).(string)
	return strings.TrimSpace(v)
}

// streamToolEvent carries real-time Harness step progress over SSE (`event: tool`).
type streamToolEvent struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Label      string `json:"label"`
	Summary    string `json:"summary,omitempty"`
	Status     string `json:"status"` // running | done | error | waiting_approval
	Output     string `json:"output,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

func runCommandRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-run-command",
		Name:           "run_command",
		Description:    "在本机执行受控 Shell 命令（ssh 命令直接原样执行远端 Linux 命令；Windows 本机命令使用 PowerShell 5.1，禁止用 && 连接，多条命令请用 ; 分隔或并行调用多个 run_command）：可直接执行只读探查（如 ssh -o BatchMode=yes -o ConnectTimeout=6 <host> \"uptime; df -h /; free -h; docker ps\"、git status/log/diff、curl 健康检查、查看本机进程/目录/端口）；涉及修改/写入或破坏性操作时自动按当前权限档位（危险先批/常规放行/静默执行）决定直接执行或弹出看板审批卡。禁止打印任何密钥/私钥/凭据文件。",
		AdapterRef:     "core:run_command",
		ApprovalMode:   "admin_private_only",
		RiskLevel:      1,
		TimeoutSeconds: 60,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command": map[string]any{
					"type":        "string",
					"description": "要执行的单行命令（SSH 探查请务必带 -o BatchMode=yes -o ConnectTimeout=6 避免密码阻塞）",
				},
				"cwd": map[string]any{
					"type":        "string",
					"description": "可选工作目录，默认当前绑定项目目录或用户主目录",
				},
				"timeoutSeconds": map[string]any{
					"type":        "integer",
					"description": "超时秒数（默认 25，上限 90）",
				},
			},
			"required": []string{"command"},
		},
	}
}

func readLocalFileRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-read-file",
		Name:           "read_file",
		Description:    "只读读取本机文本文件（支持按行号范围读取），自动屏蔽私钥、密码与凭据文件。",
		AdapterRef:     "core:read_file",
		ApprovalMode:   "admin_private_only",
		RiskLevel:      0,
		TimeoutSeconds: 15,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":      map[string]any{"type": "string", "description": "本地文件路径（支持 ~/ 开头）"},
				"startLine": map[string]any{"type": "integer", "description": "起始行号（1-based，可选）"},
				"endLine":   map[string]any{"type": "integer", "description": "结束行号（1-based，可选）"},
			},
			"required": []string{"path"},
		},
	}
}

func listLocalDirRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-list-dir",
		Name:           "list_dir",
		Description:    "列出本机目录中的文件与子目录（只读）。",
		AdapterRef:     "core:list_dir",
		ApprovalMode:   "admin_private_only",
		RiskLevel:      0,
		TimeoutSeconds: 15,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":       map[string]any{"type": "string", "description": "目录路径（支持 ~/ 开头，留空默认项目根目录）"},
				"maxEntries": map[string]any{"type": "integer", "description": "最多返回条目数（默认 80，上限 200）"},
			},
		},
	}
}

func searchLocalFilesRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-search-files",
		Name:           "search_files",
		Description:    "在本机目录中递归按文本或正则搜索文件内容（自动跳过 .git、node_modules 与凭据文件）。",
		AdapterRef:     "core:search_files",
		ApprovalMode:   "admin_private_only",
		RiskLevel:      0,
		TimeoutSeconds: 20,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern":    map[string]any{"type": "string", "description": "要搜索的关键词或正则表达式"},
				"path":       map[string]any{"type": "string", "description": "搜索根目录（默认当前项目根目录）"},
				"maxResults": map[string]any{"type": "integer", "description": "最多返回匹配行数（默认 40，上限 100）"},
			},
			"required": []string{"pattern"},
		},
	}
}

func writeLocalFileRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-write-file",
		Name:           "write_file",
		Description:    "创建、覆盖或局部替换本机文本文件。在「危险先批」模式下自动弹出审批卡等待确认；「常规放行 / 静默执行」下直接落盘；禁止写入敏感密钥/系统文件。",
		AdapterRef:     "core:write_file",
		ApprovalMode:   "admin_private_only",
		RiskLevel:      1,
		TimeoutSeconds: 20,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":        map[string]any{"type": "string", "description": "目标文件路径"},
				"content":     map[string]any{"type": "string", "description": "整文件写入内容（与 target/replacement 二选一）"},
				"target":      map[string]any{"type": "string", "description": "局部替换的原文本（精确匹配）"},
				"replacement": map[string]any{"type": "string", "description": "替换后的新文本"},
			},
			"required": []string{"path"},
		},
	}
}

func expandLocalUserPath(raw, fallbackDir string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		if strings.TrimSpace(fallbackDir) != "" {
			return filepath.Clean(fallbackDir), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return home, nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, strings.TrimLeft(p[1:], `/\`))
	}
	if !filepath.IsAbs(p) && strings.TrimSpace(fallbackDir) != "" {
		p = filepath.Join(fallbackDir, p)
	}
	return filepath.Abs(p)
}

func isProtectedSecretFilePath(absPath string) bool {
	low := strings.ToLower(filepath.ToSlash(strings.TrimSpace(absPath)))
	base := strings.ToLower(filepath.Base(low))
	if base == ".env" || strings.HasPrefix(base, ".env.") ||
		base == "managed-credentials.env" ||
		base == "lite-secrets.env" ||
		base == "desktop-secrets.json" ||
		base == "id_rsa" || base == "id_ed25519" || base == "id_ecdsa" || base == "id_dsa" ||
		strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".p12") || strings.HasSuffix(base, ".pfx") ||
		base == "credentials.json" || base == "secrets.json" || base == "secret.yaml" {
		return true
	}
	if strings.Contains(low, "/.ssh/") && base != "config" && base != "known_hosts" && !strings.HasSuffix(base, ".pub") {
		return true
	}
	return false
}

var (
	destructiveCmdPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f\b`),
		regexp.MustCompile(`(?i)\brm\s+-[a-z]*f[a-z]*r\b`),
		regexp.MustCompile(`(?i)\bremove-item\b.*-recurse.*-force|\bremove-item\b.*-force.*-recurse`),
		regexp.MustCompile(`(?i)\bdel\s+/[sqf]`),
		regexp.MustCompile(`(?i)\brmdir\s+/s\b`),
		regexp.MustCompile(`(?i)(?:^|[;&|]\s*)format(?:\.com)?\s+(?:[a-z]:|/)`),
		regexp.MustCompile(`(?i)\b(mkfs|fdisk|diskpart|shutdown|reboot|poweroff|halt)\b`),
		regexp.MustCompile(`(?i)\bgit\s+push\b.*(--force|-f\b|\+)`),
		regexp.MustCompile(`(?i)\bgit\s+reset\s+--hard\b`),
		regexp.MustCompile(`(?i)\b(drop\s+table|drop\s+database|truncate\s+table)\b`),
		regexp.MustCompile(`(?i)(id_rsa|id_ed25519|managed-credentials\.env|lite-secrets\.env|desktop-secrets\.json)`),
	}
	harmlessNullRedirectRe = regexp.MustCompile(`(?i)(?:[012&]?>>?\s*(?:/dev/null|\$null|NUL)\b|[12]>&[12]\b)`)
	remoteMutatingPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(rm|mv|cp|chmod|chown|kill|pkill|systemctl\s+(restart|stop|start|disable|enable)|docker\s+(rm|stop|restart|kill|compose\s+down|compose\s+up)|apt|yum|dnf|apk|pip\s+install|npm\s+install|tee|sed\s+-i|dd\s+if=|reboot|shutdown)\b`),
		regexp.MustCompile(`(?:^|[\s;|&(])(?:[012&]?>>?)\s*[./~$a-zA-Z_-]`),
	}
	localReadOnlyHeads = map[string]bool{
		"echo": true, "pwd": true, "whoami": true, "hostname": true, "date": true, "uname": true,
		"ls": true, "dir": true, "tree": true, "stat": true, "wc": true, "head": true, "tail": true,
		"cat": true, "type": true, "findstr": true, "rg": true, "grep": true, "which": true, "where": true,
		"ps": true, "top": true, "uptime": true, "df": true, "free": true, "du": true, "ipconfig": true,
		"ifconfig": true, "netstat": true, "ss": true, "ping": true, "nslookup": true, "dig": true,
		"get-childitem": true, "get-content": true, "get-process": true, "get-service": true,
		"get-item": true, "get-location": true, "get-date": true, "select-string": true,
		"test-path": true, "test-netconnection": true,
	}
)

type localCommandRisk string

const (
	cmdRiskReadOnly    localCommandRisk = "readonly"
	cmdRiskWrite       localCommandRisk = "write"
	cmdRiskDestructive localCommandRisk = "destructive"
)

func classifyLocalCommand(rawCmd string) localCommandRisk {
	cmd := strings.TrimSpace(rawCmd)
	if cmd == "" {
		return cmdRiskReadOnly
	}
	for _, pat := range destructiveCmdPatterns {
		if pat.MatchString(cmd) {
			return cmdRiskDestructive
		}
	}
	low := strings.ToLower(cmd)
	fields := strings.Fields(low)
	if len(fields) == 0 {
		return cmdRiskReadOnly
	}
	head := strings.TrimSuffix(filepath.Base(fields[0]), ".exe")

	// SSH read-only probe check: allow immediate read-only server diagnostics unless remote command mutates state.
	// Strip harmless stderr/null redirects (2>/dev/null, 2>&1, 2>$null) before checking file-write redirects.
	if head == "ssh" {
		sanitized := harmlessNullRedirectRe.ReplaceAllString(cmd, "")
		for _, pat := range remoteMutatingPatterns {
			if pat.MatchString(sanitized) {
				return cmdRiskWrite
			}
		}
		return cmdRiskReadOnly
	}
	// Git read-only subcommands
	if head == "git" && len(fields) >= 2 {
		switch fields[1] {
		case "status", "log", "diff", "branch", "tag", "show", "rev-parse", "remote", "worktree":
			if fields[1] == "remote" && len(fields) >= 3 && fields[2] != "-v" {
				return cmdRiskWrite
			}
			if fields[1] == "worktree" && len(fields) >= 3 && fields[2] != "list" {
				return cmdRiskWrite
			}
			return cmdRiskReadOnly
		default:
			return cmdRiskWrite
		}
	}
	// Docker read-only subcommands
	if head == "docker" && len(fields) >= 2 {
		switch fields[1] {
		case "ps", "images", "info", "version", "stats", "logs", "inspect", "network", "volume":
			if (fields[1] == "network" || fields[1] == "volume") && len(fields) >= 3 && fields[2] != "ls" && fields[2] != "inspect" {
				return cmdRiskWrite
			}
			return cmdRiskReadOnly
		default:
			return cmdRiskWrite
		}
	}
	// gh read-only checks
	if head == "gh" && len(fields) >= 3 {
		sub := fields[1] + " " + fields[2]
		switch sub {
		case "pr list", "pr view", "pr status", "pr checks", "issue list", "issue view", "run list", "run view", "release list", "release view", "repo view", "auth status":
			return cmdRiskReadOnly
		}
	}
	// curl read-only (no -X POST/PUT/DELETE/PATCH, no -d/--data/-F/-o)
	if head == "curl" {
		if strings.Contains(low, " -x ") || strings.Contains(low, " -d ") || strings.Contains(low, "--data") ||
			strings.Contains(low, " -f ") || strings.Contains(low, " -o ") || strings.Contains(low, "--upload") {
			return cmdRiskWrite
		}
		return cmdRiskReadOnly
	}

	sanitizedLocal := harmlessNullRedirectRe.ReplaceAllString(cmd, "")
	if localReadOnlyHeads[head] && !strings.ContainsAny(sanitizedLocal, ">") {
		return cmdRiskReadOnly
	}
	return cmdRiskWrite
}

// splitPOSIXShellArgs tokenizes a single shell command (no unquoted top-level pipes/chains)
// so ssh can be invoked directly without PowerShell stripping quotes or splitting remote ';'.
func splitPOSIXShellArgs(cmd string) ([]string, bool) {
	var args []string
	var cur strings.Builder
	inToken := false
	inSingle := false
	inDouble := false
	escaped := false

	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if escaped {
			cur.WriteByte(ch)
			inToken = true
			escaped = false
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
			inToken = true
			continue
		}
		if inDouble {
			if ch == '\\' && i+1 < len(cmd) {
				next := cmd[i+1]
				if next == '"' || next == '\\' || next == '$' || next == '`' {
					cur.WriteByte(next)
					i++
					inToken = true
					continue
				}
			}
			if ch == '"' {
				inDouble = false
			} else {
				cur.WriteByte(ch)
			}
			inToken = true
			continue
		}
		switch ch {
		case '\\':
			escaped = true
		case '\'':
			inSingle = true
			inToken = true
		case '"':
			inDouble = true
			inToken = true
		case ' ', '\t', '\r', '\n':
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		case ';', '|', '&', '>', '<':
			return nil, false
		default:
			cur.WriteByte(ch)
			inToken = true
		}
	}
	if inSingle || inDouble || escaped {
		return nil, false
	}
	if inToken {
		args = append(args, cur.String())
	}
	if len(args) == 0 {
		return nil, false
	}
	return args, true
}

func encodePowerShellCommandUTF16LE(script string) string {
	u16 := utf16.Encode([]rune(script))
	buf := make([]byte, len(u16)*2)
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(buf[i*2:], v)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

func buildLocalHarnessExecCmd(ctx context.Context, cmdStr string) *exec.Cmd {
	if argv, ok := splitPOSIXShellArgs(cmdStr); ok && len(argv) >= 2 {
		head := strings.ToLower(strings.TrimSuffix(filepath.Base(argv[0]), ".exe"))
		if head == "ssh" {
			sshArgs := make([]string, 0, len(argv)+5)
			lowCmd := strings.ToLower(cmdStr)
			hasNoStdin := false
			for _, a := range argv[1:] {
				if a == "-n" {
					hasNoStdin = true
					break
				}
			}
			if !hasNoStdin {
				sshArgs = append(sshArgs, "-n")
			}
			if !strings.Contains(lowCmd, "batchmode=") {
				sshArgs = append(sshArgs, "-o", "BatchMode=yes")
			}
			if !strings.Contains(lowCmd, "connecttimeout=") {
				sshArgs = append(sshArgs, "-o", "ConnectTimeout=6")
			}
			sshArgs = append(sshArgs, argv[1:]...)
			return exec.CommandContext(ctx, "ssh", sshArgs...)
		}
	}
	if runtime.GOOS == "windows" {
		return exec.CommandContext(ctx, "powershell", "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", encodePowerShellCommandUTF16LE(cmdStr))
	}
	return exec.CommandContext(ctx, "sh", "-lc", cmdStr)
}

var secretOutputMaskRe = regexp.MustCompile(`(?i)((?:api[_-]?key|token|secret|password|authorization|bearer)\s*[:=]\s*["']?)([^\s"',;]{8,})`)

func redactCommandOutput(raw string) string {
	clean := secretOutputMaskRe.ReplaceAllString(raw, `${1}[REDACTED]`)
	const maxRunes = 10000
	runes := []rune(clean)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + fmt.Sprintf("\n…(已截断，共 %d 字符)", len(runes))
	}
	return clean
}

func (a *AgentRuntime) defaultHarnessWorkDir(ctx context.Context) string {
	if pid := projectIDFromContext(ctx); pid != "" && pid != "default" {
		if dir := a.resolveProjectWorkDir(ctx, pid); dir != "" {
			return dir
		}
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return home
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

func (a *AgentRuntime) executeRunCommandTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("run_command is restricted to owner private mode")
	}
	cmdStr := strings.TrimSpace(stringArgument(args, "command"))
	if cmdStr == "" {
		return toolResult{}, coreInvalid("command is required")
	}
	workDir, err := expandLocalUserPath(stringArgument(args, "cwd"), a.defaultHarnessWorkDir(ctx))
	if err != nil {
		return toolResult{}, err
	}
	timeoutSec := intArgument(args, "timeoutSeconds", 25)
	if timeoutSec <= 0 {
		timeoutSec = 25
	}
	if timeoutSec > 90 {
		timeoutSec = 90
	}

	risk := classifyLocalCommand(cmdStr)
	autonomy := autonomyModeFromContext(ctx)
	needsApproval := risk == cmdRiskDestructive || (risk == cmdRiskWrite && autonomy == AutonomyApprove)
	if needsApproval {
		approved, receiptID, finalState := a.awaitInteractiveToolApproval(
			ctx, run, "run_command",
			fmt.Sprintf("[%s] %s", risk, cmdStr),
			"harness_run_command",
		)
		if !approved {
			raw, _ := json.Marshal(map[string]any{
				"ok":        false,
				"error":     "approval_rejected",
				"state":     finalState,
				"receiptId": receiptID,
				"risk":      risk,
				"command":   cmdStr,
			})
			return toolResult{Content: string(raw)}, nil
		}
	}

	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := buildLocalHarnessExecCmd(execCtx, cmdStr)
	cmd.Dir = workDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	started := time.Now()
	runErr := cmd.Run()
	elapsedMs := time.Since(started).Milliseconds()
	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	outStr := redactCommandOutput(strings.TrimSpace(stdout.String()))
	errStr := redactCommandOutput(strings.TrimSpace(stderr.String()))
	payload := map[string]any{
		"ok":         runErr == nil,
		"command":    cmdStr,
		"cwd":        workDir,
		"risk":       risk,
		"autonomy":   autonomy,
		"exitCode":   exitCode,
		"durationMs": elapsedMs,
		"stdout":     outStr,
	}
	if errStr != "" {
		payload["stderr"] = errStr
	}
	if runErr != nil && errStr == "" {
		payload["error"] = redactConnectorError(runErr)
	}
	raw, _ := json.Marshal(payload)
	return toolResult{Content: string(raw)}, nil
}

func (a *AgentRuntime) executeReadLocalFileTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("read_file is restricted to owner private mode")
	}
	absPath, err := expandLocalUserPath(stringArgument(args, "path"), a.defaultHarnessWorkDir(ctx))
	if err != nil {
		return toolResult{}, err
	}
	if isProtectedSecretFilePath(absPath) {
		raw, _ := json.Marshal(map[string]any{
			"ok":    false,
			"error": "protected_secret_file",
			"path":  absPath,
			"hint":  "该文件属于敏感密钥/凭据文件，出于安全边界禁止直接读取明文。",
		})
		return toolResult{Content: string(raw)}, nil
	}
	info, err := os.Stat(absPath)
	if err != nil {
		raw, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error(), "path": absPath})
		return toolResult{Content: string(raw)}, nil
	}
	if info.IsDir() {
		raw, _ := json.Marshal(map[string]any{"ok": false, "error": "path is a directory; use list_dir", "path": absPath})
		return toolResult{Content: string(raw)}, nil
	}
	if info.Size() > 512*1024 {
		raw, _ := json.Marshal(map[string]any{"ok": false, "error": "file exceeds 512KB limit; use search_files or run_command head/tail", "path": absPath, "bytes": info.Size()})
		return toolResult{Content: string(raw)}, nil
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		raw, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error(), "path": absPath})
		return toolResult{Content: string(raw)}, nil
	}
	lines := strings.Split(string(data), "\n")
	startLine := intArgument(args, "startLine", 1)
	endLine := intArgument(args, "endLine", 0)
	if startLine <= 0 {
		startLine = 1
	}
	if endLine <= 0 || endLine > len(lines) {
		endLine = min(len(lines), startLine+299)
	}
	if startLine > len(lines) {
		startLine = len(lines)
	}
	if endLine < startLine {
		endLine = startLine
	}
	slice := strings.Join(lines[startLine-1:endLine], "\n")
	raw, _ := json.Marshal(map[string]any{
		"ok":         true,
		"path":       absPath,
		"totalLines": len(lines),
		"startLine":  startLine,
		"endLine":    endLine,
		"content":    redactCommandOutput(slice),
	})
	return toolResult{Content: string(raw)}, nil
}

func (a *AgentRuntime) executeListLocalDirTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("list_dir is restricted to owner private mode")
	}
	absPath, err := expandLocalUserPath(stringArgument(args, "path"), a.defaultHarnessWorkDir(ctx))
	if err != nil {
		return toolResult{}, err
	}
	maxEntries := intArgument(args, "maxEntries", 80)
	if maxEntries <= 0 {
		maxEntries = 80
	}
	if maxEntries > 200 {
		maxEntries = 200
	}
	entries, err := os.ReadDir(absPath)
	if err != nil {
		raw, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error(), "path": absPath})
		return toolResult{Content: string(raw)}, nil
	}
	out := make([]map[string]any, 0, min(len(entries), maxEntries))
	for _, entry := range entries {
		name := entry.Name()
		if name == ".git" || name == "node_modules" {
			continue
		}
		item := map[string]any{"name": name, "isDir": entry.IsDir()}
		if info, iErr := entry.Info(); iErr == nil && !entry.IsDir() {
			item["size"] = info.Size()
		}
		out = append(out, item)
		if len(out) >= maxEntries {
			break
		}
	}
	raw, _ := json.Marshal(map[string]any{
		"ok":        true,
		"path":      absPath,
		"count":     len(out),
		"truncated": len(entries) > len(out),
		"entries":   out,
	})
	return toolResult{Content: string(raw)}, nil
}

func (a *AgentRuntime) executeSearchLocalFilesTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("search_files is restricted to owner private mode")
	}
	pattern := strings.TrimSpace(stringArgument(args, "pattern"))
	if pattern == "" {
		return toolResult{}, coreInvalid("pattern is required")
	}
	re, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(pattern))
	}
	rootDir, err := expandLocalUserPath(stringArgument(args, "path"), a.defaultHarnessWorkDir(ctx))
	if err != nil {
		return toolResult{}, err
	}
	maxResults := intArgument(args, "maxResults", 40)
	if maxResults <= 0 {
		maxResults = 40
	}
	if maxResults > 100 {
		maxResults = 100
	}

	type matchRow struct {
		Path string `json:"path"`
		Line int    `json:"line"`
		Text string `json:"text"`
	}
	matches := make([]matchRow, 0, min(maxResults, 24))
	filesScanned := 0
	const maxFiles = 800

	_ = filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || ctx.Err() != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "target" || name == "dist" || name == ".venv" {
				return filepath.SkipDir
			}
			return nil
		}
		if filesScanned >= maxFiles || len(matches) >= maxResults {
			return fs.SkipAll
		}
		if isProtectedSecretFilePath(p) {
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil || info.Size() > 256*1024 {
			return nil
		}
		filesScanned++
		data, rErr := os.ReadFile(p)
		if rErr != nil || bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		rel, _ := filepath.Rel(rootDir, p)
		for idx, line := range strings.Split(string(data), "\n") {
			if re.MatchString(line) {
				matches = append(matches, matchRow{
					Path: filepath.ToSlash(rel),
					Line: idx + 1,
					Text: truncateRunes(strings.TrimSpace(line), 180),
				})
				if len(matches) >= maxResults {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	raw, _ := json.Marshal(map[string]any{
		"ok":           true,
		"root":         rootDir,
		"pattern":      pattern,
		"filesScanned": filesScanned,
		"count":        len(matches),
		"matches":      matches,
	})
	return toolResult{Content: string(raw)}, nil
}

func (a *AgentRuntime) executeWriteLocalFileTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("write_file is restricted to owner private mode")
	}
	absPath, err := expandLocalUserPath(stringArgument(args, "path"), a.defaultHarnessWorkDir(ctx))
	if err != nil {
		return toolResult{}, err
	}
	if isProtectedSecretFilePath(absPath) {
		raw, _ := json.Marshal(map[string]any{"ok": false, "error": "protected_secret_file", "path": absPath})
		return toolResult{Content: string(raw)}, nil
	}
	// TECH-DEBT E6: enforce canonical governance policy (readonly / project_write boundary).
	if gov, gErr := a.resolvePartnerGovernancePolicy(ctx, "", run.PersonaID, "", projectIDFromContext(ctx)); gErr == nil {
		if gov.Revoked || gov.PermissionLevel == "readonly" {
			raw, _ := json.Marshal(map[string]any{"ok": false, "error": "permission_denied_readonly", "path": absPath})
			return toolResult{Content: string(raw)}, nil
		}
		if gov.PermissionLevel == "project_write" {
			if gov.ProjectRootDir == "" || !isPathWithinProjectRoot(absPath, gov.ProjectRootDir) {
				raw, _ := json.Marshal(map[string]any{
					"ok":          false,
					"error":       "project_write_boundary_violation",
					"message":     "当前伙伴权限为「项目可写」，仅允许写入已绑定项目根目录内的文件。",
					"path":        absPath,
					"projectRoot": gov.ProjectRootDir,
				})
				return toolResult{Content: string(raw)}, nil
			}
		}
	}
	autonomy := autonomyModeFromContext(ctx)
	if autonomy == AutonomyApprove {
		approved, receiptID, finalState := a.awaitInteractiveToolApproval(
			ctx, run, "write_file",
			fmt.Sprintf("写入文件：%s", absPath),
			"harness_write_file",
		)
		if !approved {
			raw, _ := json.Marshal(map[string]any{
				"ok":        false,
				"error":     "approval_rejected",
				"state":     finalState,
				"receiptId": receiptID,
				"path":      absPath,
			})
			return toolResult{Content: string(raw)}, nil
		}
	}

	target := stringArgument(args, "target")
	replacement := stringArgument(args, "replacement")
	content := stringArgument(args, "content")

	if target != "" {
		existing, rErr := os.ReadFile(absPath)
		if rErr != nil {
			raw, _ := json.Marshal(map[string]any{"ok": false, "error": rErr.Error(), "path": absPath})
			return toolResult{Content: string(raw)}, nil
		}
		orig := string(existing)
		if !strings.Contains(orig, target) {
			raw, _ := json.Marshal(map[string]any{"ok": false, "error": "target text not found", "path": absPath})
			return toolResult{Content: string(raw)}, nil
		}
		updated := strings.Replace(orig, target, replacement, 1)
		if wErr := os.WriteFile(absPath, []byte(updated), 0o644); wErr != nil {
			return toolResult{}, wErr
		}
		raw, _ := json.Marshal(map[string]any{"ok": true, "mode": "patch", "path": absPath, "bytes": len(updated)})
		return toolResult{Content: string(raw)}, nil
	}

	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return toolResult{}, err
	}
	if err := os.WriteFile(absPath, []byte(content), 0o644); err != nil {
		return toolResult{}, err
	}
	raw, _ := json.Marshal(map[string]any{"ok": true, "mode": "write", "path": absPath, "bytes": len(content)})
	return toolResult{Content: string(raw)}, nil
}

func humanToolStepMeta(toolName, rawArgs string) (label string, summary string) {
	var parsed map[string]any
	_ = json.Unmarshal([]byte(rawArgs), &parsed)
	getStr := func(keys ...string) string {
		for _, k := range keys {
			if s, ok := parsed[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	switch canonicalToolAdapter(toolName) {
	case "run_command":
		return "执行命令", truncateRunes(getStr("command"), 96)
	case "read_file":
		return "读取文件", truncateRunes(getStr("path"), 96)
	case "list_dir":
		return "浏览目录", truncateRunes(firstNonEmpty(getStr("path"), "当前工作区"), 96)
	case "search_files":
		return "搜索文件", truncateRunes(getStr("pattern"), 80)
	case "write_file":
		return "写入文件", truncateRunes(getStr("path"), 96)
	case "inspect_local_status":
		return "探查本机环境", truncateRunes(firstNonEmpty(getStr("scope"), "environment"), 64)
	case "dispatch_work":
		return "派发并行工作", truncateRunes(getStr("goal"), 80)
	case "ask_human":
		return "推送决策卡", truncateRunes(getStr("question"), 80)
	case "web_search":
		return "联网检索", truncateRunes(getStr("query"), 80)
	case "fetch_webpage":
		return "净读网页", truncateRunes(getStr("url"), 96)
	case "manage_mcp_ecosystem":
		return "管理 MCP 插件", truncateRunes(getStr("action"), 64)
	case "manage_scheduled_job":
		return "配置定时巡检", truncateRunes(firstNonEmpty(getStr("name"), getStr("action")), 64)
	default:
		return "调用工具 · " + toolName, truncateRunes(rawArgs, 80)
	}
}

func summarizeToolResultForStream(rawContent string) (ok bool, preview string) {
	trimmed := strings.TrimSpace(rawContent)
	if trimmed == "" {
		return true, ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(trimmed), &m) == nil {
		isOK := true
		if b, exists := m["ok"].(bool); exists {
			isOK = b
		}
		for _, k := range []string{"stdout", "content", "summary", "error", "detail", "message"} {
			if s, okStr := m[k].(string); okStr && strings.TrimSpace(s) != "" {
				return isOK, truncateRunes(strings.TrimSpace(s), 480)
			}
		}
		return isOK, truncateRunes(trimmed, 360)
	}
	return true, truncateRunes(trimmed, 360)
}
