package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"erdai-agent-core/internal/workbench"
)

var safeWorktreeSlugPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,47}$`)
var safeGitBranchPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,79}$`)

const managedWorktreeDirName = ".nisoo-worktrees"

type worktreeEntry struct {
	Path   string `json:"path"`
	Head   string `json:"head,omitempty"`
	Branch string `json:"branch,omitempty"`
	Bare   bool   `json:"bare,omitempty"`
}

func workspaceWorktreeRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-workspace-worktree",
		Name:           "workspace_worktree",
		Description:    "在已获得 F13 candidate_write 授权的本地 Git 项目仓库内安全管理隔离 git worktree（list / create / remove）。严格限制于项目内 .nisoo-worktrees 目录，不复制依赖缓存，移除前强制检查脏工作区（仅管理员可用）。",
		AdapterRef:     "core:workspace_worktree",
		ApprovalMode:   "admin_only",
		RiskLevel:      2,
		TimeoutSeconds: 45,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"projectId": map[string]any{
					"type":        "string",
					"description": "已配置并授权 candidate_write 的项目 ID",
				},
				"clientId": map[string]any{
					"type":        "string",
					"description": "发起操作的受控客户端/助手标识（默认 codex）",
				},
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"list", "create", "remove"},
					"description": "worktree 操作类型",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "create/remove 时的短名称（仅字母数字及 ._-）",
				},
				"branch": map[string]any{
					"type":        "string",
					"description": "create 时的新分支名（默认 nisoo/<name>）",
				},
				"baseRef": map[string]any{
					"type":        "string",
					"description": "create 时的起点提交或分支（默认 HEAD）",
				},
			},
			"required": []string{"projectId", "action"},
		},
	}
}

func runGitInDir(ctx context.Context, dir string, args ...string) (string, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(out))
	if err != nil {
		if trimmed != "" {
			return trimmed, fmt.Errorf("git %s failed: %s", strings.Join(args, " "), trimmed)
		}
		return "", fmt.Errorf("git %s failed: %w", strings.Join(args, " "), err)
	}
	return trimmed, nil
}

func parseGitWorktreePorcelain(raw string) []worktreeEntry {
	blocks := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n\n")
	entries := make([]worktreeEntry, 0, len(blocks))
	for _, block := range blocks {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		var item worktreeEntry
		for _, line := range strings.Split(block, "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "worktree "):
				item.Path = strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
			case strings.HasPrefix(line, "HEAD "):
				item.Head = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
			case strings.HasPrefix(line, "branch "):
				item.Branch = strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(line, "branch ")), "refs/heads/")
			case line == "bare":
				item.Bare = true
			}
		}
		if item.Path != "" {
			entries = append(entries, item)
		}
	}
	return entries
}

func resolveManagedWorktreePath(repoRoot, name string) (string, error) {
	slug := strings.TrimSpace(name)
	if !safeWorktreeSlugPattern.MatchString(slug) || strings.Contains(slug, "..") {
		return "", errors.New("worktree name must match ^[A-Za-z0-9][A-Za-z0-9._-]{0,47}$ without '..'")
	}
	baseDir := filepath.Clean(filepath.Join(repoRoot, managedWorktreeDirName))
	target := filepath.Clean(filepath.Join(baseDir, slug))
	rel, err := filepath.Rel(baseDir, target)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", errors.New("worktree path escapes managed directory")
	}
	return target, nil
}

func (a *AgentRuntime) resolveAuthorizedProjectGitRoot(ctx context.Context, projectID, clientID string, requireWrite bool) (string, error) {
	projID := strings.TrimSpace(projectID)
	if projID == "" {
		return "", errors.New("projectId is required")
	}
	client := strings.ToLower(strings.TrimSpace(clientID))
	if client == "" {
		client = "codex"
	}
	grants, err := a.listProjectGrants(ctx, projID)
	if err != nil {
		return "", err
	}
	allowed := false
	for _, g := range grants {
		if strings.ToLower(strings.TrimSpace(g.ClientID)) != client {
			continue
		}
		if g.AccessMode == "revoked" {
			return "", errors.New("project_access_revoked: 客户端对该项目的访问权限已被撤销")
		}
		if g.AccessMode == "candidate_write" {
			allowed = true
		} else if !requireWrite && g.AccessMode == "readonly" {
			allowed = true
		}
	}
	if !allowed {
		if requireWrite {
			return "", errors.New("project_write_grant_required: 需要该项目 candidate_write 授权才允许创建或移除 worktree")
		}
		return "", errors.New("project_grant_required: 缺少该项目的有效访问授权")
	}
	proj, ok, err := a.getWorkspaceProject(ctx, projID)
	if err != nil {
		return "", err
	}
	if !ok || strings.TrimSpace(proj.RootPath) == "" {
		return "", errors.New("项目未绑定有效的本地 Git 根目录")
	}
	validRoot, err := workbench.ValidateExternalWorkspaceDir(proj.RootPath)
	if err != nil {
		return "", err
	}
	topOut, err := runGitInDir(ctx, validRoot, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(topOut) == "" {
		return "", errors.New("项目根目录不是有效的 Git 仓库")
	}
	return filepath.Clean(topOut), nil
}

func (a *AgentRuntime) executeWorkspaceWorktreeTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("workspace_worktree is restricted to administrators")
	}
	projectID := stringArgument(args, "projectId")
	clientID := stringArgument(args, "clientId")
	action := strings.ToLower(strings.TrimSpace(stringArgument(args, "action")))

	switch action {
	case "list":
		repoRoot, err := a.resolveAuthorizedProjectGitRoot(ctx, projectID, clientID, false)
		if err != nil {
			return toolResult{}, err
		}
		raw, err := runGitInDir(ctx, repoRoot, "worktree", "list", "--porcelain")
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":        true,
			"action":    "list",
			"repoRoot":  repoRoot,
			"worktrees": parseGitWorktreePorcelain(raw),
		})
		return toolResult{Content: string(encoded)}, nil

	case "create":
		repoRoot, err := a.resolveAuthorizedProjectGitRoot(ctx, projectID, clientID, true)
		if err != nil {
			return toolResult{}, err
		}
		name := stringArgument(args, "name")
		target, err := resolveManagedWorktreePath(repoRoot, name)
		if err != nil {
			return toolResult{}, err
		}
		branch := strings.TrimSpace(stringArgument(args, "branch"))
		if branch == "" {
			branch = "nisoo/" + strings.TrimSpace(name)
		}
		if !safeGitBranchPattern.MatchString(branch) || strings.Contains(branch, "..") || strings.HasPrefix(branch, "-") {
			return toolResult{}, errors.New("invalid git branch name")
		}
		baseRef := strings.TrimSpace(stringArgument(args, "baseRef"))
		if baseRef == "" {
			baseRef = "HEAD"
		}
		if strings.HasPrefix(baseRef, "-") || strings.ContainsAny(baseRef, " \t\r\n") {
			return toolResult{}, errors.New("invalid baseRef")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return toolResult{}, err
		}
		out, err := runGitInDir(ctx, repoRoot, "worktree", "add", "-b", branch, target, baseRef)
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":      true,
			"action":  "create",
			"path":    target,
			"branch":  branch,
			"baseRef": baseRef,
			"output":  out,
		})
		return toolResult{Content: string(encoded)}, nil

	case "remove":
		repoRoot, err := a.resolveAuthorizedProjectGitRoot(ctx, projectID, clientID, true)
		if err != nil {
			return toolResult{}, err
		}
		name := stringArgument(args, "name")
		target, err := resolveManagedWorktreePath(repoRoot, name)
		if err != nil {
			return toolResult{}, err
		}
		if _, statErr := os.Stat(target); statErr != nil {
			return toolResult{}, fmt.Errorf("worktree directory does not exist: %s", target)
		}
		// Hard safety gate: never delete a worktree with uncommitted changes.
		dirtyOut, dirtyErr := runGitInDir(ctx, target, "status", "--porcelain")
		if dirtyErr != nil {
			return toolResult{}, dirtyErr
		}
		if strings.TrimSpace(dirtyOut) != "" {
			return toolResult{}, errors.New("dirty_worktree_blocked: 目标 worktree 存在未提交改动，已阻止删除，请先提交或人工清理")
		}
		out, err := runGitInDir(ctx, repoRoot, "worktree", "remove", target)
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":     true,
			"action": "remove",
			"path":   target,
			"output": out,
		})
		return toolResult{Content: string(encoded)}, nil

	default:
		return toolResult{}, errors.New("action must be list, create, or remove")
	}
}
