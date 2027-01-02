package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

type memoryDreamReport struct {
	PersonaID      string `json:"personaId,omitempty"`
	DryRun         bool   `json:"dryRun"`
	Scanned        int    `json:"scanned"`
	Deduplicated   int    `json:"deduplicated"`
	ExpiredCleaned int    `json:"expiredCleaned"`
	Kept           int    `json:"kept"`
	ExecutedAt     string `json:"executedAt"`
}

type workspaceMarkdownSnapshot struct {
	PersonaID      string   `json:"personaId"`
	SoulMarkdown   string   `json:"soulMarkdown"`
	MemoryMarkdown string   `json:"memoryMarkdown"`
	SkillsMarkdown string   `json:"skillsMarkdown"`
	SkillsDirs     []string `json:"skillsDirs"`
	WorkspaceDir   string   `json:"workspaceDir,omitempty"`
	SyncedFiles    []string `json:"syncedFiles,omitempty"`
}

func resolveWorkspaceDir(configDBPath string) string {
	if envDir := nisooEnv("WORKSPACE_DIR"); envDir != "" {
		return filepath.Clean(envDir)
	}
	trimmed := strings.TrimSpace(configDBPath)
	if trimmed == "" || trimmed == ":memory:" || strings.HasPrefix(trimmed, "file:") {
		return ""
	}
	return filepath.Join(filepath.Dir(trimmed), "workspace")
}

func (a *AgentRuntime) handleWorkspaceMarkdown(w http.ResponseWriter, r *http.Request, path string) error {
	personaID := strings.TrimSpace(r.URL.Query().Get("personaId"))
	if path == "/api/v1/workspace/markdown/sync" {
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		snapshot, err := a.syncWorkspaceMarkdown(r.Context(), personaID)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, snapshot)
		return nil
	}
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	snapshot, err := a.renderWorkspaceMarkdown(r.Context(), personaID)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, snapshot)
	return nil
}

func (a *AgentRuntime) handleMemoryDream(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	if a.memory == nil {
		return &coreAPIError{status: http.StatusServiceUnavailable, code: "memory_unavailable", message: "memory is unavailable"}
	}
	personaID := strings.TrimSpace(r.URL.Query().Get("personaId"))
	dryRun := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("dryRun")), "true")
	report, err := a.runMemoryDream(r.Context(), personaID, dryRun)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, report)
	return nil
}

func (a *AgentRuntime) runMemoryDream(ctx context.Context, personaID string, dryRun bool) (memoryDreamReport, error) {
	if a == nil || a.memory == nil || a.db == nil {
		return memoryDreamReport{}, errors.New("memory runtime is unavailable")
	}
	now := time.Now().UTC()
	nowText := formatStoreTime(now)
	report := memoryDreamReport{
		PersonaID:  strings.TrimSpace(personaID),
		DryRun:     dryRun,
		ExecutedAt: now.Format(time.RFC3339),
	}

	// 1. 清理已过期的非手工记忆
	expiredQuery := "SELECT count(*) FROM agent_memories WHERE expires_at IS NOT NULL AND expires_at <= ? AND source != 'manual'"
	expiredArgs := []any{nowText}
	if report.PersonaID != "" {
		expiredQuery += " AND persona_id = ?"
		expiredArgs = append(expiredArgs, report.PersonaID)
	}
	var expiredCount int
	if err := a.db.QueryRowContext(ctx, expiredQuery, expiredArgs...).Scan(&expiredCount); err != nil {
		return report, err
	}
	report.ExpiredCleaned = expiredCount
	if !dryRun && expiredCount > 0 {
		delQuery := "DELETE FROM agent_memories WHERE expires_at IS NOT NULL AND expires_at <= ? AND source != 'manual'"
		if report.PersonaID != "" {
			delQuery += " AND persona_id = ?"
		}
		if _, err := a.db.ExecContext(ctx, delQuery, expiredArgs...); err != nil {
			return report, err
		}
	}

	// 2. 分角色按 scope 分组进行规范化去重
	personaIDs, err := a.dreamPersonaIDs(ctx, report.PersonaID)
	if err != nil {
		return report, err
	}
	var duplicateIDs []string
	for _, pid := range personaIDs {
		memories, listErr := a.listAllPersonaMemoriesForDream(ctx, pid)
		if listErr != nil {
			return report, listErr
		}
		report.Scanned += len(memories)
		byScope := map[string][]RecalledMemory{}
		for _, item := range memories {
			scopeKey := item.ScopeKind + "|" + item.ScopeReference
			byScope[scopeKey] = append(byScope[scopeKey], item)
		}
		for _, group := range byScope {
			// 高优先级排前：manual > importance > confidence > updated_at > 文本更完整
			sort.Slice(group, func(i, j int) bool {
				mi := group[i].Source == "manual"
				mj := group[j].Source == "manual"
				if mi != mj {
					return mi
				}
				if group[i].Importance != group[j].Importance {
					return group[i].Importance > group[j].Importance
				}
				if group[i].Confidence != group[j].Confidence {
					return group[i].Confidence > group[j].Confidence
				}
				if !group[i].UpdatedAt.Equal(group[j].UpdatedAt) {
					return group[i].UpdatedAt.After(group[j].UpdatedAt)
				}
				return len(group[i].UntrustedContent) > len(group[j].UntrustedContent)
			})
			seenKeys := map[string]bool{}
			for _, item := range group {
				norm := normalizeDreamMemoryKey(item.UntrustedContent)
				if norm == "" {
					continue
				}
				if seenKeys[norm] {
					duplicateIDs = append(duplicateIDs, item.ID)
					continue
				}
				seenKeys[norm] = true
			}
		}
	}
	report.Deduplicated = len(duplicateIDs)
	report.Kept = report.Scanned - report.Deduplicated
	if report.Kept < 0 {
		report.Kept = 0
	}
	if !dryRun && len(duplicateIDs) > 0 {
		tx, txErr := a.db.BeginTx(ctx, nil)
		if txErr != nil {
			return report, txErr
		}
		defer tx.Rollback()
		for _, id := range duplicateIDs {
			if _, execErr := tx.ExecContext(ctx, "DELETE FROM agent_memories WHERE id = ?", id); execErr != nil {
				return report, execErr
			}
		}
		if err = tx.Commit(); err != nil {
			return report, err
		}
	}
	if a.configStore != nil && !dryRun {
		_ = a.configStore.mgmtAudit("memory_dream_completed", "memory", report.PersonaID, []string{"deduplicated", "expiredCleaned"})
	}
	return report, nil
}

func (a *AgentRuntime) dreamPersonaIDs(ctx context.Context, targetPersonaID string) ([]string, error) {
	if targetPersonaID != "" {
		return []string{targetPersonaID}, nil
	}
	rows, err := a.db.QueryContext(ctx, "SELECT DISTINCT persona_id FROM agent_memories WHERE persona_id != '' ORDER BY persona_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			return nil, scanErr
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (a *AgentRuntime) listAllPersonaMemoriesForDream(ctx context.Context, personaID string) ([]RecalledMemory, error) {
	personaID = strings.TrimSpace(personaID)
	if personaID == "" {
		return nil, errors.New("persona is required")
	}
	rows, err := a.readOrPrimaryDB().QueryContext(ctx, `
		SELECT id, content_cipher, source, kind, confidence, importance, access_count,
			last_accessed_at, expires_at, created_at, updated_at,
			persona_id, scope_kind, scope_ref_cipher
		FROM agent_memories
		WHERE persona_id = ? AND (expires_at IS NULL OR expires_at > ?)
		ORDER BY updated_at DESC, id DESC
		LIMIT 2000
	`, personaID, formatStoreTime(a.memory.now().UTC()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := make([]RecalledMemory, 0, 128)
	for rows.Next() {
		memory, scanErr := a.memory.scanManagedMemory(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		all = append(all, memory)
	}
	return all, rows.Err()
}

func normalizeDreamMemoryKey(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (a *AgentRuntime) renderWorkspaceMarkdown(ctx context.Context, requestedPersonaID string) (workspaceMarkdownSnapshot, error) {
	if a == nil || a.configStore == nil {
		return workspaceMarkdownSnapshot{}, errors.New("configuration store is unavailable")
	}
	config, err := a.configStore.runtimeConfig()
	if err != nil {
		return workspaceMarkdownSnapshot{}, err
	}
	personaID := strings.TrimSpace(requestedPersonaID)
	if personaID == "" && config.ActivePersonaID != nil {
		personaID = strings.TrimSpace(*config.ActivePersonaID)
	}
	var personaPtr *string
	if personaID != "" {
		personaPtr = &personaID
	}
	persona, _, err := a.configStore.personaAndWorldbook(config, personaPtr, "")
	if err != nil {
		return workspaceMarkdownSnapshot{}, err
	}
	if persona != nil {
		personaID = persona.ID
	}
	directives, _ := a.configStore.enabledAdminDirectives()
	var boundaryPolicy contentBoundaryPolicy
	if raw, rawErr := a.configStore.integrationRaw("content_boundary_policy"); rawErr == nil {
		_ = json.Unmarshal(raw, &boundaryPolicy)
	}

	var soul strings.Builder
	soul.WriteString("# SOUL.md — 角色与人格工作区\n\n")
	if persona != nil {
		fmt.Fprintf(&soul, "- **角色 ID**: `%s`\n", persona.ID)
		fmt.Fprintf(&soul, "- **名称**: %s\n\n", persona.Name)
		if strings.TrimSpace(persona.Description) != "" {
			soul.WriteString("## 角色简介\n\n" + strings.TrimSpace(persona.Description) + "\n\n")
		}
		if strings.TrimSpace(persona.Personality) != "" {
			soul.WriteString("## 性格特征\n\n" + strings.TrimSpace(persona.Personality) + "\n\n")
		}
		if strings.TrimSpace(persona.SystemPrompt) != "" {
			soul.WriteString("## 核心设定\n\n" + strings.TrimSpace(persona.SystemPrompt) + "\n\n")
		}
	}
	if strings.TrimSpace(config.ReplyStyle) != "" {
		soul.WriteString("## 说话习惯\n\n" + strings.TrimSpace(config.ReplyStyle) + "\n\n")
	}
	if len(directives) > 0 {
		soul.WriteString("## 管理员长期交代\n\n")
		for _, item := range directives {
			soul.WriteString("- " + item + "\n")
		}
		soul.WriteString("\n")
	}
	soul.WriteString("## 安全与权限边界\n\n")
	if strings.TrimSpace(config.ProtectedRules) != "" {
		soul.WriteString(strings.TrimSpace(config.ProtectedRules) + "\n\n")
	}
	fmt.Fprintf(&soul, "- 内容边界开关: `%v`（越界动作: 色情=%s, 暴力=%s, 辱骂=%s）\n",
		boundaryPolicy.Enabled, boundaryPolicy.SexualAction, boundaryPolicy.ViolenceAction, boundaryPolicy.AbuseAction)

	var memMD strings.Builder
	memMD.WriteString("# MEMORY.md — 长期记忆视图\n\n")
	fmt.Fprintf(&memMD, "> 角色：`%s` · 导出时间：%s\n\n", personaID, time.Now().Format("2006-01-02 15:04:05"))
	if blocks, bErr := a.configStore.listCoreMemoryBlocks(personaID); bErr == nil && len(blocks) > 0 {
		hasNonEmpty := false
		for _, blk := range blocks {
			if strings.TrimSpace(blk.Content) != "" {
				hasNonEmpty = true
				break
			}
		}
		if hasNonEmpty {
			memMD.WriteString("## 核心陪伴侧写\n\n")
			for _, blk := range blocks {
				if strings.TrimSpace(blk.Content) != "" {
					fmt.Fprintf(&memMD, "- **%s** (`%s` v%d)：%s\n", blk.Label, blk.BlockKey, blk.Version, strings.TrimSpace(blk.Content))
				}
			}
			memMD.WriteString("\n## 长期事实档案\n\n")
		}
	}
	if a.memory != nil && personaID != "" {
		items, memErr := a.listAllPersonaMemoriesForDream(ctx, personaID)
		if memErr == nil && len(items) > 0 {
			for _, item := range items {
				scopeLabel := item.ScopeKind
				if strings.TrimSpace(item.ScopeReference) != "" {
					scopeLabel += ":" + item.ScopeReference
				}
				fmt.Fprintf(&memMD, "- `[%s]` (%s · 重要度 %.2f) %s\n",
					scopeLabel, item.Source, item.Importance, strings.TrimSpace(item.UntrustedContent))
			}
		} else {
			memMD.WriteString("（当前暂无长期记忆条目）\n")
		}
	} else {
		memMD.WriteString("（记忆模块未启用或未选择角色）\n")
	}

	var skillsMD strings.Builder
	skillsMD.WriteString("# SKILLS.md — 当前已加载技能目录\n\n")
	allSkills, _ := a.configStore.mgmtSkills()
	if len(allSkills) == 0 {
		skillsMD.WriteString("（当前暂无技能）\n")
	} else {
		for _, sk := range allSkills {
			source := sk.Source
			if source == "" {
				source = "db"
			}
			triggers := "（无特定触发词）"
			if len(sk.Triggers) > 0 {
				triggers = strings.Join(sk.Triggers, ", ")
			}
			schedTag := ""
			if strings.TrimSpace(sk.Schedule) != "" {
				schedTag = fmt.Sprintf(" · 定时 `%s`", strings.TrimSpace(sk.Schedule))
			}
			fmt.Fprintf(&skillsMD, "- **%s** (`%s` · 来源 `%s` · 启用=%v%s) — %s\n  - 触发词: %s\n",
				sk.Name, sk.ID, source, sk.Enabled, schedTag, strings.TrimSpace(sk.Description), triggers)
		}
	}

	return workspaceMarkdownSnapshot{
		PersonaID:      personaID,
		SoulMarkdown:   soul.String(),
		MemoryMarkdown: memMD.String(),
		SkillsMarkdown: skillsMD.String(),
		SkillsDirs:     a.configStore.skillsDirs(),
		WorkspaceDir:   resolveWorkspaceDir(a.configStore.dbPath),
	}, nil
}

func (a *AgentRuntime) syncWorkspaceMarkdown(ctx context.Context, requestedPersonaID string) (workspaceMarkdownSnapshot, error) {
	snapshot, err := a.renderWorkspaceMarkdown(ctx, requestedPersonaID)
	if err != nil {
		return snapshot, err
	}
	dir := strings.TrimSpace(snapshot.WorkspaceDir)
	if dir == "" {
		return snapshot, coreInvalid("workspace directory is unavailable for in-memory database")
	}
	if err = os.MkdirAll(dir, 0o750); err != nil {
		return snapshot, err
	}
	files := []struct {
		name    string
		content string
	}{
		{"SOUL.md", snapshot.SoulMarkdown},
		{"MEMORY.md", snapshot.MemoryMarkdown},
		{"SKILLS.md", snapshot.SkillsMarkdown},
	}
	synced := make([]string, 0, len(files))
	for _, f := range files {
		target := filepath.Join(dir, f.name)
		tmpFile, tmpErr := os.CreateTemp(dir, "."+f.name+".*.tmp")
		if tmpErr != nil {
			return snapshot, tmpErr
		}
		tmpName := tmpFile.Name()
		writeErr := tmpFile.Chmod(0o600)
		if writeErr == nil {
			_, writeErr = tmpFile.WriteString(f.content)
		}
		if closeErr := tmpFile.Close(); writeErr == nil {
			writeErr = closeErr
		}
		if writeErr != nil {
			_ = os.Remove(tmpName)
			return snapshot, writeErr
		}
		if err = os.Rename(tmpName, target); err != nil {
			_ = os.Remove(tmpName)
			return snapshot, err
		}
		synced = append(synced, target)
	}
	snapshot.SyncedFiles = synced
	if _, _, _, idxErr := a.syncBrainVaultAndStatus(ctx); idxErr == nil {
		if root := a.resolveBrainVaultRoot(); root != "" {
			snapshot.SyncedFiles = append(snapshot.SyncedFiles, filepath.Join(root, "index.md"))
		}
	}
	return snapshot, nil
}
