package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"nisoo-core/internal/textguard"
	"nisoo-core/internal/workbench"
)

const (
	maxProjectDocBytes    = 256 * 1024
	maxProjectDocsListing = 80
)

type projectDocEntry struct {
	Path      string `json:"path"`
	Title     string `json:"title"`
	SizeBytes int64  `json:"sizeBytes"`
	UpdatedAt string `json:"updatedAt"`
}

type projectDocSnapshotInfo struct {
	SnapshotID string `json:"snapshotId"`
	DocPath    string `json:"docPath"`
	CreatedAt  string `json:"createdAt"`
	SizeBytes  int64  `json:"sizeBytes"`
}

type projectDocWriteResult struct {
	OK          bool   `json:"ok"`
	ProjectID   string `json:"projectId"`
	Path        string `json:"path"`
	Created     bool   `json:"created"`
	SnapshotID  string `json:"snapshotId,omitempty"`
	Diff        string `json:"diff,omitempty"`
	UpdatedAt   string `json:"updatedAt"`
	Undoable    bool   `json:"undoable"`
}

func createCompanionPersonaRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-create-companion-persona",
		Name:           "create_companion_persona",
		Description:    "当用户提出「邀请一位伙伴 / 安排个评审搭子 / 找个专长伙伴」或任务需要特定专长协作者时，自动邀请一位本会话临时伙伴入场（绝不替换默认主控、不自动入住家园），聊天流会展示可切换/留作常驻/撤销的操作卡。",
		AdapterRef:     "core:create_companion_persona",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 15,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"create", "undo"},
					"description": "默认 create；若用户要撤销刚建的角色则传 undo",
				},
				"personaId": map[string]any{
					"type":        "string",
					"description": "可选角色 ID（小写字母/数字/连字符）；undo 时必填",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "副角色显示名称（如：林审 · 论文评审）",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "一句定位简介",
				},
				"personality": map[string]any{
					"type":        "string",
					"description": "性格与说话风格要点",
				},
				"systemPrompt": map[string]any{
					"type":        "string",
					"description": "该副角色的详细行为与专业规范提示词",
				},
				"firstMessage": map[string]any{
					"type":        "string",
					"description": "初次开聊的开场白",
				},
				"tags": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "标签列表",
				},
			},
		},
	}
}

func manageWorkspaceProjectRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-manage-workspace-project",
		Name:           "manage_workspace_project",
		Description:    "通过对话直接管理用户的长期项目与成果文档（不限定叫 Wiki）：支持新建项目、列出/读取项目下 Markdown 文档、定向更新某篇文档并自动留快照出 Diff、以及一键回滚旧版本。",
		AdapterRef:     "core:manage_workspace_project",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 20,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"list_projects", "create_project", "list_docs", "read_doc", "write_doc", "rollback_doc"},
					"description": "操作类型",
				},
				"projectId": map[string]any{
					"type":        "string",
					"description": "目标项目 ID（默认 default）",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "新建项目名称",
				},
				"rootPath": map[string]any{
					"type":        "string",
					"description": "可选：绑定的本机绝对目录路径（如用户已有的本地知识库/项目目录）",
				},
				"rulesMarkdown": map[string]any{
					"type":        "string",
					"description": "可选：新建项目的协作规则",
				},
				"docPath": map[string]any{
					"type":        "string",
					"description": "项目内相对 Markdown 路径（例如 01-大纲.md 或 chapters/ch3.md）",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "write_doc 时要写入的完整 Markdown 正文",
				},
				"snapshotId": map[string]any{
					"type":        "string",
					"description": "rollback_doc 时要恢复的快照编号",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (a *AgentRuntime) executeCreateCompanionPersonaTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("create_companion_persona is restricted to administrators")
	}
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return toolResult{}, errors.New("configuration store is unavailable")
	}
	action := strings.ToLower(firstNonEmpty(strings.TrimSpace(stringArgument(args, "action")), "create"))
	if action == "undo" {
		pid := strings.TrimSpace(stringArgument(args, "personaId"))
		if pid == "" {
			return toolResult{}, errors.New("personaId is required for undo")
		}
		var sourceFmt string
		if err := a.configStore.db.QueryRowContext(ctx, `SELECT COALESCE(source_format, '') FROM personas WHERE id = ?`, pid).Scan(&sourceFmt); err != nil {
			return toolResult{}, errors.New("persona not found")
		}
		if sourceFmt != "conversational_create" {
			return toolResult{}, errors.New("only conversationally created personas can be undone via this tool")
		}
		// Never delete currently active primary persona
		primaryID, _ := a.primaryPersonaSummary(ctx)
		if pid == primaryID {
			return toolResult{}, errors.New("cannot undo the active default primary persona")
		}
		if _, err := a.configStore.db.ExecContext(ctx, `DELETE FROM personas WHERE id = ?`, pid); err != nil {
			return toolResult{}, err
		}
		out, _ := json.Marshal(map[string]any{"ok": true, "undone": true, "personaId": pid})
		return toolResult{Content: string(out)}, nil
	}

	name := truncateRunes(strings.TrimSpace(stringArgument(args, "name")), 48)
	if name == "" {
		return toolResult{}, errors.New("name is required")
	}
	description := truncateRunes(strings.TrimSpace(stringArgument(args, "description")), 240)
	personality := truncateRunes(strings.TrimSpace(stringArgument(args, "personality")), 600)
	systemPrompt := truncateRunes(strings.TrimSpace(stringArgument(args, "systemPrompt")), 4000)
	if systemPrompt == "" {
		systemPrompt = fmt.Sprintf("你是「%s」。%s\n性格与表达：%s\n请以清晰、真诚、专业的方式协助用户。", name, description, personality)
	}
	firstMessage := truncateRunes(strings.TrimSpace(stringArgument(args, "firstMessage")), 320)
	if firstMessage == "" {
		firstMessage = fmt.Sprintf("你好，我是%s。说说你现在卡在哪一步，我们直接开始。", name)
	}
	if sensitiveWorkText(systemPrompt) || sensitiveWorkText(description) || sensitiveWorkText(personality) {
		return toolResult{}, errors.New("refused to store credential-like text in persona prompt")
	}

	pid := strings.ToLower(strings.TrimSpace(stringArgument(args, "personaId")))
	if pid == "" || !skillSlugPattern.MatchString(pid) {
		gen, err := randomID("role")
		if err != nil {
			return toolResult{}, err
		}
		pid = strings.ToLower(strings.ReplaceAll(gen, "_", "-"))
	}
	tags := stringSliceArgument(args, "tags")
	if len(tags) == 0 {
		tags = []string{"受邀伙伴", "本会话"}
	}
	tagsRaw, _ := json.Marshal(tags)
	now := mgmtNow()
	sessionID := strings.TrimPrefix(strings.TrimSpace(run.ConversationRef), "mobile:")

	// Insert strictly as a session-scoped invited partner — NEVER mutates runtime_config.active_persona_id
	// and NEVER auto-moves into Homestead until the user explicitly promotes them.
	_, err := a.configStore.db.ExecContext(ctx, `
		INSERT INTO personas (
			id, namespace, name, description, personality, scenario, first_message, system_prompt,
			post_history_instructions, message_example, alternate_greetings_json, tags_json, creator,
			character_version, source_format, source_version, avatar_data_uri, visual_description,
			foreground_active, lifecycle_tier, invited_by, invited_session_id, created_at, updated_at
		) VALUES (?, 'default', ?, ?, ?, '', ?, ?, '', '', '[]', ?, 'user-via-main-bot', '1.0', 'conversational_create', '1', '', '', 1, 'session', 'auto', ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			description = excluded.description,
			personality = excluded.personality,
			first_message = excluded.first_message,
			system_prompt = excluded.system_prompt,
			tags_json = excluded.tags_json,
			foreground_active = 1,
			lifecycle_tier = 'session',
			invited_by = 'auto',
			invited_session_id = excluded.invited_session_id,
			updated_at = excluded.updated_at`,
		pid, name, description, personality, firstMessage, systemPrompt, string(tagsRaw), sessionID, now, now)
	if err != nil {
		return toolResult{}, err
	}

	// Emit a rich partner_invite receipt so the chat timeline renders an interactive card (talk / promote / undo)
	if sessionID != "" {
		evID, _ := randomID("evrole")
		_, _ = a.upsertExecutionReceipt(ctx, executionReceiptRecord{
			SessionID: sessionID,
			RunID:     run.ID,
			Source:    "core",
			EventID:   evID,
			Seq:       1,
			Kind:      "command_receipt",
			State:     "verified",
			Payload: map[string]any{
				"workerRole":         "邀请伙伴",
				"partnerAction":      "invited",
				"engineLabel":        "主控自动邀请",
				"tokenSource":        "local",
				"pipeline":           fmt.Sprintf("已邀请「%s」加入本会话（事实记忆共享 · 关系独立 · 可留作常驻入住家园）", name),
				"createdPersonaId":   pid,
				"createdPersonaName": name,
				"createdPersonaDesc": description,
				"lifecycleTier":      "session",
				"homesteadResident":  false,
				"undoable":           true,
				"waypoints":          []string{"turn", "tool", "write"},
			},
		})
	}

	encoded, _ := json.Marshal(map[string]any{
		"ok":                true,
		"personaId":         pid,
		"name":              name,
		"scope":             "secondary_session_level",
		"lifecycleTier":     "session",
		"homesteadResident": false,
		"primaryUnchanged":  true,
		"undoable":          true,
	})
	return toolResult{Content: string(encoded)}, nil
}

func (a *AgentRuntime) resolveProjectDocsDir(proj workspaceProject) (string, error) {
	if root := strings.TrimSpace(proj.RootPath); root != "" {
		clean := filepath.Clean(root)
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			return clean, nil
		}
	}
	wsDir := resolveWorkspaceDir(a.configStore.dbPath)
	if wsDir == "" {
		return "", errors.New("workspace directory unavailable")
	}
	dir := filepath.Join(wsDir, "projects", safeKnowledgeBaseID(firstNonEmpty(proj.ID, "default")))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func sanitizeProjectDocRelPath(raw string) (string, error) {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" || strings.Contains(cleaned, "..") || strings.ContainsAny(cleaned, ":*?\"<>|\x00") {
		return "", coreInvalid("文档路径不合法，仅允许项目内相对路径")
	}
	ext := strings.ToLower(filepath.Ext(cleaned))
	if ext == "" {
		cleaned += ".md"
	} else if ext != ".md" && ext != ".markdown" && ext != ".txt" {
		return "", coreInvalid("项目文档仅支持 .md / .markdown / .txt 文件")
	}
	if strings.HasPrefix(cleaned, ".nisoo-snapshots/") || strings.HasPrefix(cleaned, ".git/") {
		return "", coreInvalid("禁止读写内部快照或系统目录")
	}
	return filepath.ToSlash(filepath.Clean(cleaned)), nil
}

func (a *AgentRuntime) listProjectDocs(proj workspaceProject) ([]projectDocEntry, string, error) {
	dir, err := a.resolveProjectDocsDir(proj)
	if err != nil {
		return nil, "", err
	}
	skipDirs := map[string]bool{
		".git": true, ".nisoo-snapshots": true, "node_modules": true, "lab": true,
		".obsidian": true, "dist": true, "build": true, "vendor": true, ".venv": true,
	}
	entries := []projectDocEntry{}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if path != dir && skipDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			return nil
		}
		if len(entries) >= maxProjectDocsListing {
			return fs.SkipAll
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".md" && ext != ".markdown" && ext != ".txt" {
			return nil
		}
		fi, sErr := d.Info()
		if sErr != nil || fi.Size() > maxProjectDocBytes {
			return nil
		}
		rel, rErr := filepath.Rel(dir, path)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		title := strings.TrimSuffix(d.Name(), ext)
		if head, rErr := os.ReadFile(path); rErr == nil {
			title = extractMarkdownTitle(string(head), title)
		}
		entries = append(entries, projectDocEntry{
			Path:      relSlash,
			Title:     truncateRunes(title, 80),
			SizeBytes: fi.Size(),
			UpdatedAt: fi.ModTime().UTC().Format(time.RFC3339),
		})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].UpdatedAt != entries[j].UpdatedAt {
			return entries[i].UpdatedAt > entries[j].UpdatedAt
		}
		return entries[i].Path < entries[j].Path
	})
	return entries, dir, nil
}

func (a *AgentRuntime) readProjectDoc(proj workspaceProject, relPath string) (string, []projectDocSnapshotInfo, error) {
	safeRel, err := sanitizeProjectDocRelPath(relPath)
	if err != nil {
		return "", nil, err
	}
	dir, err := a.resolveProjectDocsDir(proj)
	if err != nil {
		return "", nil, err
	}
	fullPath := filepath.Join(dir, filepath.FromSlash(safeRel))
	if relCheck, rErr := filepath.Rel(dir, fullPath); rErr != nil || strings.HasPrefix(relCheck, "..") {
		return "", nil, coreInvalid("文档路径越界")
	}
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, mgmtNotFound("project document")
		}
		return "", nil, err
	}
	snaps := listProjectDocSnapshots(dir, safeRel)
	return string(raw), snaps, nil
}

func snapshotDirForDoc(projectDir, safeRel string) string {
	h := sha256.Sum256([]byte(safeRel))
	return filepath.Join(projectDir, ".nisoo-snapshots", hex.EncodeToString(h[:8]))
}

func listProjectDocSnapshots(projectDir, safeRel string) []projectDocSnapshotInfo {
	snapDir := snapshotDirForDoc(projectDir, safeRel)
	entries, err := os.ReadDir(snapDir)
	if err != nil {
		return []projectDocSnapshotInfo{}
	}
	out := make([]projectDocSnapshotInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".bak") {
			continue
		}
		fi, sErr := e.Info()
		if sErr != nil {
			continue
		}
		out = append(out, projectDocSnapshotInfo{
			SnapshotID: strings.TrimSuffix(e.Name(), ".bak"),
			DocPath:    safeRel,
			CreatedAt:  fi.ModTime().UTC().Format(time.RFC3339),
			SizeBytes:  fi.Size(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SnapshotID > out[j].SnapshotID })
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

func buildSimpleUnifiedDiff(relPath, before, after string) string {
	if before == after {
		return ""
	}
	oldLines := strings.Split(strings.ReplaceAll(before, "\r\n", "\n"), "\n")
	newLines := strings.Split(strings.ReplaceAll(after, "\r\n", "\n"), "\n")
	var sb strings.Builder
	sb.WriteString("--- a/" + relPath + "\n")
	sb.WriteString("+++ b/" + relPath + "\n")
	maxShow := 24
	shown := 0
	maxLen := len(oldLines)
	if len(newLines) > maxLen {
		maxLen = len(newLines)
	}
	for i := 0; i < maxLen && shown < maxShow; i++ {
		var o, n string
		hasO := i < len(oldLines)
		hasN := i < len(newLines)
		if hasO {
			o = oldLines[i]
		}
		if hasN {
			n = newLines[i]
		}
		if hasO && hasN && o == n {
			continue
		}
		if hasO && o != "" {
			sb.WriteString("- " + truncateRunes(o, 160) + "\n")
			shown++
		}
		if hasN && n != "" {
			sb.WriteString("+ " + truncateRunes(n, 160) + "\n")
			shown++
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

func (a *AgentRuntime) writeProjectDoc(ctx context.Context, proj workspaceProject, relPath, content string) (projectDocWriteResult, error) {
	safeRel, err := sanitizeProjectDocRelPath(relPath)
	if err != nil {
		return projectDocWriteResult{}, err
	}
	if len(content) > maxProjectDocBytes {
		return projectDocWriteResult{}, coreInvalid("单篇项目文档超过 256KB 上限")
	}
	if sensitiveWorkText(content) {
		return projectDocWriteResult{}, coreInvalid("文档正文包含疑似密钥或凭据，已阻止写入")
	}
	dir, err := a.resolveProjectDocsDir(proj)
	if err != nil {
		return projectDocWriteResult{}, err
	}
	fullPath := filepath.Join(dir, filepath.FromSlash(safeRel))
	if relCheck, rErr := filepath.Rel(dir, fullPath); rErr != nil || strings.HasPrefix(relCheck, "..") {
		return projectDocWriteResult{}, coreInvalid("文档路径越界")
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return projectDocWriteResult{}, err
	}

	var prevText string
	existed := false
	snapshotID := ""
	if oldBytes, rErr := os.ReadFile(fullPath); rErr == nil {
		existed = true
		prevText = string(oldBytes)
		if prevText != content {
			snapDir := snapshotDirForDoc(dir, safeRel)
			if mkErr := os.MkdirAll(snapDir, 0o755); mkErr == nil {
				snapshotID = time.Now().UTC().Format("20060102T150405.000Z")
				_ = os.WriteFile(filepath.Join(snapDir, snapshotID+".bak"), oldBytes, 0o600)
			}
		}
	}

	if err := os.WriteFile(fullPath, []byte(content), 0o600); err != nil {
		return projectDocWriteResult{}, err
	}
	now := mgmtNow()
	diff := buildSimpleUnifiedDiff(safeRel, prevText, content)

	// Index updated doc into the project's knowledge namespace so subsequent sessions immediately inherit the latest version!
	ns := firstNonEmpty(strings.TrimSpace(proj.KnowledgeBaseID), "proj-"+safeKnowledgeBaseID(proj.ID))
	_, sanitized, _ := textguard.SanitizeCommandReceipt("", content, 12000)
	sanitized = truncateRunes(strings.TrimSpace(sanitized), 4000)
	if sanitized != "" && a.configStore != nil && a.configStore.db != nil {
		title := extractMarkdownTitle(sanitized, strings.TrimSuffix(filepath.Base(safeRel), filepath.Ext(safeRel)))
		h := sha256.Sum256([]byte(proj.ID + ":" + safeRel + "\n" + sanitized))
		hashHex := hex.EncodeToString(h[:])
		docID := "pdoc_" + hashHex[:16]
		metaJSON, _ := json.Marshal(map[string]any{"projectId": proj.ID, "relPath": safeRel})
		_, _ = a.configStore.db.ExecContext(ctx, `
			INSERT INTO knowledge_documents(id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(namespace, content_hash) DO UPDATE SET title=excluded.title, content=excluded.content, updated_at=excluded.updated_at`,
			docID, ns, truncateRunes(title, 120), "project://"+proj.ID+"/"+safeRel, sanitized, hashHex, string(metaJSON), now, now)
	}

	return projectDocWriteResult{
		OK:         true,
		ProjectID:  proj.ID,
		Path:       safeRel,
		Created:    !existed,
		SnapshotID: snapshotID,
		Diff:       diff,
		UpdatedAt:  now,
		Undoable:   snapshotID != "",
	}, nil
}

func (a *AgentRuntime) rollbackProjectDoc(ctx context.Context, proj workspaceProject, relPath, snapshotID string) (projectDocWriteResult, error) {
	safeRel, err := sanitizeProjectDocRelPath(relPath)
	if err != nil {
		return projectDocWriteResult{}, err
	}
	snapID := strings.TrimSpace(snapshotID)
	if snapID == "" || strings.Contains(snapID, "..") || strings.ContainsAny(snapID, "/\\") {
		return projectDocWriteResult{}, coreInvalid("无效的 snapshotId")
	}
	dir, err := a.resolveProjectDocsDir(proj)
	if err != nil {
		return projectDocWriteResult{}, err
	}
	snapFile := filepath.Join(snapshotDirForDoc(dir, safeRel), snapID+".bak")
	oldBytes, err := os.ReadFile(snapFile)
	if err != nil {
		if os.IsNotExist(err) {
			return projectDocWriteResult{}, mgmtNotFound("document snapshot")
		}
		return projectDocWriteResult{}, err
	}
	return a.writeProjectDoc(ctx, proj, safeRel, string(oldBytes))
}

func (a *AgentRuntime) handleProjectDocs(w http.ResponseWriter, r *http.Request, proj workspaceProject, sub string) error {
	ctx := r.Context()
	if sub == "docs/rollback" {
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			Path       string `json:"path"`
			SnapshotID string `json:"snapshotId"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("path", "snapshotId"), "rollback project doc", &body); err != nil {
			return err
		}
		res, err := a.rollbackProjectDoc(ctx, proj, body.Path, body.SnapshotID)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil
	}

	switch r.Method {
	case http.MethodGet:
		fileRel := strings.TrimSpace(r.URL.Query().Get("file"))
		if fileRel != "" {
			content, snaps, err := a.readProjectDoc(proj, fileRel)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"projectId": proj.ID,
				"path":      fileRel,
				"content":   content,
				"snapshots": snaps,
			})
			return nil
		}
		items, dir, err := a.listProjectDocs(proj)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"projectId": proj.ID,
			"docsDir":   dir,
			"items":     items,
		})
		return nil
	case http.MethodPut:
		var body struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("path", "content"), "write project doc", &body); err != nil {
			return err
		}
		res, err := a.writeProjectDoc(ctx, proj, body.Path, body.Content)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) executeManageWorkspaceProjectTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("manage_workspace_project is restricted to administrators")
	}
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return toolResult{}, errors.New("configuration store is unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArgument(args, "action")))
	switch action {
	case "list_projects":
		items, err := a.listWorkspaceProjects(ctx)
		if err != nil {
			return toolResult{}, err
		}
		raw, _ := json.Marshal(map[string]any{"ok": true, "projects": items})
		return toolResult{Content: string(raw)}, nil

	case "create_project":
		name := truncateRunes(strings.TrimSpace(stringArgument(args, "name")), 80)
		if name == "" {
			return toolResult{}, errors.New("name is required")
		}
		rootPath := strings.TrimSpace(stringArgument(args, "rootPath"))
		if rootPath != "" {
			validRoot, vErr := workbench.ValidateExternalWorkspaceDir(rootPath)
			if vErr != nil {
				return toolResult{}, vErr
			}
			rootPath = validRoot
		}
		rules := strings.TrimSpace(stringArgument(args, "rulesMarkdown"))
		if sensitiveWorkText(rules) {
			return toolResult{}, errors.New("refused secret-like text in project rules")
		}
		projID, err := randomID("proj")
		if err != nil {
			return toolResult{}, err
		}
		pid, _ := a.primaryPersonaSummary(ctx)
		now := mgmtNow()
		kbID := "proj-" + safeKnowledgeBaseID(projID)
		if _, err := a.configStore.db.ExecContext(ctx, `
			INSERT INTO workspace_projects(id, name, root_path, knowledge_base_id, rules_markdown, rules_revision, sop_json, default_steward_persona_id, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, 1, '[]', ?, ?, ?)`,
			projID, name, rootPath, kbID, rules, pid, now, now); err != nil {
			return toolResult{}, err
		}
		proj, _, _ := a.getWorkspaceProject(ctx, projID)
		_, _ = a.resolveProjectDocsDir(proj)
		raw, _ := json.Marshal(map[string]any{"ok": true, "project": proj})
		return toolResult{Content: string(raw)}, nil

	case "list_docs", "read_doc", "write_doc", "rollback_doc":
		projID := firstNonEmpty(strings.TrimSpace(stringArgument(args, "projectId")), "default")
		proj, found, err := a.getWorkspaceProject(ctx, projID)
		if err != nil {
			return toolResult{}, err
		}
		if !found {
			return toolResult{}, fmt.Errorf("project %s not found", projID)
		}
		switch action {
		case "list_docs":
			items, dir, err := a.listProjectDocs(proj)
			if err != nil {
				return toolResult{}, err
			}
			raw, _ := json.Marshal(map[string]any{"ok": true, "projectId": proj.ID, "docsDir": dir, "docs": items})
			return toolResult{Content: string(raw)}, nil
		case "read_doc":
			docPath := strings.TrimSpace(stringArgument(args, "docPath"))
			content, snaps, err := a.readProjectDoc(proj, docPath)
			if err != nil {
				return toolResult{}, err
			}
			raw, _ := json.Marshal(map[string]any{"ok": true, "projectId": proj.ID, "path": docPath, "content": content, "snapshots": snaps})
			return toolResult{Content: string(raw)}, nil
		case "write_doc":
			docPath := strings.TrimSpace(stringArgument(args, "docPath"))
			content := stringArgument(args, "content")
			res, err := a.writeProjectDoc(ctx, proj, docPath, content)
			if err != nil {
				return toolResult{}, err
			}
			sessionID := strings.TrimPrefix(strings.TrimSpace(run.ConversationRef), "mobile:")
			if sessionID != "" && res.Diff != "" {
				evID, _ := randomID("evdoc")
				_, _ = a.upsertExecutionReceipt(ctx, executionReceiptRecord{
					SessionID: sessionID,
					RunID:     run.ID,
					Source:    "core",
					EventID:   evID,
					Seq:       1,
					Kind:      "diff_card",
					State:     "verified",
					Payload: map[string]any{
						"workerRole":  "文档更新",
						"engineLabel": proj.Name,
						"tokenSource": "local",
						"filePath":    res.Path,
						"snapshotId":  res.SnapshotID,
						"projectId":   proj.ID,
						"diff":        res.Diff,
						"waypoints":   []string{"turn", "tool", "edit", "write"},
					},
				})
			}
			raw, _ := json.Marshal(res)
			return toolResult{Content: string(raw)}, nil
		case "rollback_doc":
			docPath := strings.TrimSpace(stringArgument(args, "docPath"))
			snapID := strings.TrimSpace(stringArgument(args, "snapshotId"))
			res, err := a.rollbackProjectDoc(ctx, proj, docPath, snapID)
			if err != nil {
				return toolResult{}, err
			}
			raw, _ := json.Marshal(res)
			return toolResult{Content: string(raw)}, nil
		}
	}
	return toolResult{}, errors.New("unsupported manage_workspace_project action")
}
