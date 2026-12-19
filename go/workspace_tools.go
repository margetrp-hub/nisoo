package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxWorkspaceNoteBytes = 64 * 1024
	maxSavedSkillBytes    = 24 * 1024
)

var (
	workspaceSafeNamePattern = regexp.MustCompile(`^[A-Za-z0-9._\-\p{Han}]{1,64}$`)
	skillSlugPattern         = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,47}$`)
)

func workspaceNoteRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-workspace-note",
		Name:           "workspace_note",
		Description:    "在受控私人工作区（data/workspace/notes）列出、读取、写入、追加或删除 Markdown/文本/JSON 笔记（仅管理员可用）。",
		AdapterRef:     "core:workspace_note",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 15,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"list", "read", "write", "append", "delete"},
					"description": "操作类型：list/read/write/append/delete",
				},
				"filename": map[string]any{
					"type":        "string",
					"description": "安全单文件名（仅支持 .md/.txt/.json，省略后缀默认 .md）",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "要写入或追加的文本内容",
				},
			},
			"required": []string{"action"},
		},
	}
}

func saveSkillFileRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-save-skill-file",
		Name:           "save_skill_file",
		Description:    "把总结成熟的工作流一键沉淀为标准 SKILL.md 目录文件并立即热加载生效（仅管理员可用）。",
		AdapterRef:     "core:save_skill_file",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 15,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"slug": map[string]any{
					"type":        "string",
					"description": "技能目录标识，仅允许小写字母、数字和连字符（2-48 字符，如 ai-news-digest）",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "技能显示名称",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "一句简短触发说明",
				},
				"triggers": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "触发关键词列表",
				},
				"instructions": map[string]any{
					"type":        "string",
					"description": "Markdown 执行步骤正文",
				},
				"adminOnly": map[string]any{
					"type":        "boolean",
					"description": "是否仅限管理员/主人触发，默认 true",
				},
				"requiredTools": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "可选声明关联的内置工具名列表",
				},
			},
			"required": []string{"slug", "name", "description", "instructions"},
		},
	}
}

func runMemoryDreamRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-run-memory-dream",
		Name:           "run_memory_dream",
		Description:    "立即执行或预览一次 Dream 记忆整理（清理过期非手工记忆、按作用域合并去重，仅管理员可用）。",
		AdapterRef:     "core:run_memory_dream",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 20,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"personaId": map[string]any{
					"type":        "string",
					"description": "可选角色 ID；为空时整理全部角色记忆",
				},
				"dryRun": map[string]any{
					"type":        "boolean",
					"description": "true 为只预览统计不真实删除，默认 false",
				},
			},
		},
	}
}

func (a *AgentRuntime) workspaceNotesRoot() (string, error) {
	if a == nil || a.configStore == nil {
		return "", errors.New("configuration store is unavailable")
	}
	base := resolveWorkspaceDir(a.configStore.dbPath)
	if strings.TrimSpace(base) == "" {
		return "", errors.New("workspace directory is unavailable for in-memory database")
	}
	return filepath.Join(base, "notes"), nil
}

func sanitizeWorkspaceNoteFilename(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
		return "", errors.New("invalid note filename")
	}
	if !strings.Contains(name, ".") {
		name += ".md"
	}
	if !workspaceSafeNamePattern.MatchString(name) {
		return "", errors.New("note filename contains unsupported characters")
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".md" && ext != ".txt" && ext != ".json" {
		return "", errors.New("only .md, .txt, and .json note files are supported")
	}
	return name, nil
}

func (a *AgentRuntime) executeWorkspaceNoteTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("workspace_note is restricted to administrators")
	}
	action := strings.ToLower(strings.TrimSpace(stringArgument(args, "action")))
	if isSubagentContext(ctx) && action != "list" && action != "read" {
		return toolResult{}, errors.New("subagent may only execute read-only workspace_note actions")
	}
	notesRoot, err := a.workspaceNotesRoot()
	if err != nil {
		return toolResult{}, err
	}
	if action == "list" {
		entries, readErr := os.ReadDir(notesRoot)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				encoded, _ := json.Marshal(map[string]any{"ok": true, "action": "list", "files": []any{}})
				return toolResult{Content: string(encoded)}, nil
			}
			return toolResult{}, readErr
		}
		files := []map[string]any{}
		for _, entry := range entries {
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			info, infoErr := entry.Info()
			if infoErr != nil {
				continue
			}
			files = append(files, map[string]any{
				"filename":  entry.Name(),
				"sizeBytes": info.Size(),
				"updatedAt": info.ModTime().UTC().Format("2006-01-02T15:04:05Z"),
			})
		}
		sort.Slice(files, func(i, j int) bool {
			return fmt.Sprint(files[i]["filename"]) < fmt.Sprint(files[j]["filename"])
		})
		encoded, _ := json.Marshal(map[string]any{"ok": true, "action": "list", "files": files})
		return toolResult{Content: string(encoded)}, nil
	}

	safeName, err := sanitizeWorkspaceNoteFilename(stringArgument(args, "filename"))
	if err != nil {
		return toolResult{}, err
	}
	if err = os.MkdirAll(notesRoot, 0o750); err != nil {
		return toolResult{}, err
	}
	realRoot, err := filepath.EvalSymlinks(notesRoot)
	if err != nil {
		realRoot = notesRoot
	}
	rootFS, err := os.OpenRoot(realRoot)
	if err != nil {
		return toolResult{}, err
	}
	defer rootFS.Close()

	if info, lErr := rootFS.Lstat(safeName); lErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return toolResult{}, errors.New("symlink or non-regular note access is denied")
		}
	} else if !errors.Is(lErr, os.ErrNotExist) {
		return toolResult{}, lErr
	}
	targetPath := filepath.Join(realRoot, safeName)
	if !isPathWithinRoot(realRoot, targetPath) {
		return toolResult{}, errors.New("note path escapes workspace root")
	}

	switch action {
	case "read":
		f, openErr := rootFS.Open(safeName)
		if openErr != nil {
			return toolResult{}, openErr
		}
		data, readErr := io.ReadAll(io.LimitReader(f, maxWorkspaceNoteBytes+1))
		_ = f.Close()
		if readErr != nil {
			return toolResult{}, readErr
		}
		if len(data) > maxWorkspaceNoteBytes {
			data = trimUTF8Bytes(data[:maxWorkspaceNoteBytes])
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok": true, "action": "read", "filename": safeName, "content": string(data),
		})
		return toolResult{Content: string(encoded)}, nil

	case "write", "append":
		content := stringArgument(args, "content")
		if content == "" {
			return toolResult{}, errors.New("content is required")
		}
		finalContent := content
		if action == "append" {
			if f, openErr := rootFS.Open(safeName); openErr == nil {
				existing, readErr := io.ReadAll(io.LimitReader(f, maxWorkspaceNoteBytes+1))
				_ = f.Close()
				if readErr != nil {
					return toolResult{}, readErr
				}
				if len(existing) > maxWorkspaceNoteBytes {
					return toolResult{}, fmt.Errorf("note exceeds %d bytes limit", maxWorkspaceNoteBytes)
				}
				if len(existing) > 0 && existing[len(existing)-1] != '\n' {
					finalContent = string(existing) + "\n" + content
				} else if len(existing) > 0 {
					finalContent = string(existing) + content
				}
			} else if !errors.Is(openErr, os.ErrNotExist) {
				return toolResult{}, openErr
			}
		}
		if len(finalContent) > maxWorkspaceNoteBytes {
			return toolResult{}, fmt.Errorf("note exceeds %d bytes limit", maxWorkspaceNoteBytes)
		}
		tmpFile, tmpErr := os.CreateTemp(realRoot, ".note-*.tmp")
		if tmpErr != nil {
			return toolResult{}, tmpErr
		}
		tmpPath := tmpFile.Name()
		if err = tmpFile.Chmod(0o600); err != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
			return toolResult{}, err
		}
		if _, err = tmpFile.WriteString(finalContent); err != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
			return toolResult{}, err
		}
		if err = tmpFile.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return toolResult{}, err
		}
		if err = os.Rename(tmpPath, targetPath); err != nil {
			_ = os.Remove(tmpPath)
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok": true, "action": action, "filename": safeName, "bytes": len(finalContent),
		})
		return toolResult{Content: string(encoded)}, nil

	case "delete":
		if err = rootFS.Remove(safeName); err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{"ok": true, "action": "delete", "filename": safeName})
		return toolResult{Content: string(encoded)}, nil

	default:
		return toolResult{}, fmt.Errorf("unsupported workspace_note action %q", action)
	}
}

func trimUTF8Bytes(data []byte) []byte {
	for len(data) > 0 && !utf8.Valid(data) {
		data = data[:len(data)-1]
	}
	return data
}

func (a *AgentRuntime) executeSaveSkillFileTool(run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("save_skill_file is restricted to administrators")
	}
	if a == nil || a.configStore == nil {
		return toolResult{}, errors.New("configuration store is unavailable")
	}
	dirs := a.configStore.skillsDirs()
	if len(dirs) == 0 {
		return toolResult{}, errors.New("no writable skills directory is configured")
	}
	slug := strings.TrimSpace(strings.ToLower(stringArgument(args, "slug")))
	if !skillSlugPattern.MatchString(slug) {
		return toolResult{}, errors.New("slug must match ^[a-z0-9][a-z0-9-]{1,47}$")
	}
	name := strings.TrimSpace(stringArgument(args, "name"))
	description := strings.TrimSpace(stringArgument(args, "description"))
	instructions := strings.TrimSpace(stringArgument(args, "instructions"))
	if name == "" || description == "" || instructions == "" {
		return toolResult{}, errors.New("name, description, and instructions are required")
	}
	if len(instructions) > maxSavedSkillBytes {
		return toolResult{}, fmt.Errorf("skill instructions exceed %d bytes limit", maxSavedSkillBytes)
	}

	adminOnly := true
	if rawAdminOnly, exists := args["adminOnly"]; exists {
		if b, ok := rawAdminOnly.(bool); ok {
			adminOnly = b
		}
	}
	triggers := stringSliceArgument(args, "triggers")
	if len(triggers) == 0 {
		triggers = deriveSkillTriggers(slug, name)
	}
	skillsRoot := dirs[0]
	requiredTools := stringSliceArgument(args, "requiredTools")
	saved, err := writeManagedSkillMarkdown(skillsRoot, managedSkillWriteSpec{
		Slug:           slug,
		Name:           name,
		Description:    description,
		Instructions:   instructions,
		Enabled:        true,
		ActivationMode: "any",
		Triggers:       triggers,
		RequiredTools:  requiredTools,
		AllowedAuthorities: func() []string {
			if adminOnly {
				return []string{"admin"}
			}
			return []string{"member", "admin"}
		}(),
		Priority: 75,
	})
	if err != nil {
		return toolResult{}, err
	}
	if a.configStore != nil {
		_ = a.configStore.mgmtAudit("skill_file_saved", "skill", saved.ID, []string{"triggers"})
	}
	targetFile := filepath.Join(skillsRoot, slug, "SKILL.md")
	encoded, _ := json.Marshal(map[string]any{
		"ok": true, "id": saved.ID, "path": targetFile, "name": saved.Name, "hotLoaded": true,
	})
	return toolResult{Content: string(encoded)}, nil
}

func (a *AgentRuntime) executeRunMemoryDreamTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("run_memory_dream is restricted to administrators")
	}
	personaID := stringArgument(args, "personaId")
	dryRun := false
	if rawDryRun, exists := args["dryRun"]; exists {
		if b, ok := rawDryRun.(bool); ok {
			dryRun = b
		}
	}
	report, err := a.runMemoryDream(ctx, personaID, dryRun)
	if err != nil {
		return toolResult{}, err
	}
	encoded, _ := json.Marshal(map[string]any{"ok": true, "report": report})
	return toolResult{Content: string(encoded)}, nil
}

func stringSliceArgument(args map[string]any, key string) []string {
	raw, exists := args[key]
	if !exists || raw == nil {
		return nil
	}
	var out []string
	switch values := raw.(type) {
	case []string:
		for _, v := range values {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	case []any:
		for _, item := range values {
			if s, ok := item.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					out = append(out, trimmed)
				}
			}
		}
	}
	return out
}
