package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"nisoo-core/internal/workbench"
)

type personalSpaceConfig struct {
	ExperienceMode         string `json:"experienceMode"`
	WorkspaceDir           string `json:"workspaceDir"`
	ResolvedDir            string `json:"resolvedDir"`
	ForegroundSenseEnabled bool   `json:"foregroundSenseEnabled"`
	UpdatedAt              string `json:"updatedAt,omitempty"`
}

func personalSpaceRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-personal-space",
		Name:           "personal_space",
		Description:    "检索、阅读、保存主人「✦ 我的空间」中的个人笔记、待办目标与阅读摘录，自动严格过滤 privacy: local_only 私密笔记与敏感文件（仅主人私聊可用，群聊不可见）。",
		AdapterRef:     "core:personal_space",
		ApprovalMode:   "admin_private_only",
		RiskLevel:      1,
		TimeoutSeconds: 15,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"overview", "search", "read", "save_note", "list_goals"},
					"description": "操作类型：overview(空间概览)/search(搜索笔记)/read(读某篇笔记)/save_note(记一笔到安全目录)/list_goals(列出进行中的事)",
				},
				"query": map[string]any{
					"type":        "string",
					"description": "search 时填写搜索关键词",
				},
				"category": map[string]any{
					"type":        "string",
					"enum":        []string{"all", "note", "goal", "digest"},
					"description": "按分类筛选：all/note/goal/digest",
				},
				"path": map[string]any{
					"type":        "string",
					"description": "read 时填写相对路径（如 notes/plan.md）",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "save_note 时的笔记标题",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "save_note 时的 Markdown 正文",
				},
				"tags": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "save_note 时的可选标签",
				},
			},
			"required": []string{"action"},
		},
	}
}

func normalizeExperienceMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "creator":
		return "creator"
	case "geek":
		return "geek"
	default:
		return "companion"
	}
}

func (a *AgentRuntime) defaultPersonalSpaceDir() string {
	if a != nil && a.configStore != nil {
		if base := resolveWorkspaceDir(a.configStore.dbPath); strings.TrimSpace(base) != "" {
			return filepath.Join(base, "personal-space")
		}
	}
	if a != nil && strings.TrimSpace(a.mediaDir) != "" {
		return filepath.Join(filepath.Dir(a.mediaDir), "personal-space")
	}
	return filepath.Join(".", "personal-space")
}

func (s *coreConfigStore) loadPersonalSpaceConfig(defaultDir string) (personalSpaceConfig, error) {
	cfg := personalSpaceConfig{
		ExperienceMode: "companion",
		WorkspaceDir:   "",
		ResolvedDir:    defaultDir,
	}
	if s == nil || s.db == nil {
		return cfg, nil
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return cfg, err
	}
	var mode, dir, updatedAt string
	var sense int
	err := s.db.QueryRow(`
		SELECT experience_mode, workspace_dir, foreground_sense_enabled, updated_at
		FROM companion_space_settings WHERE id = 1
	`).Scan(&mode, &dir, &sense, &updatedAt)
	if err == nil {
		cfg.ExperienceMode = normalizeExperienceMode(mode)
		cfg.WorkspaceDir = strings.TrimSpace(dir)
		cfg.ForegroundSenseEnabled = sense == 1
		cfg.UpdatedAt = updatedAt
	}
	if cfg.WorkspaceDir != "" {
		cfg.ResolvedDir = cfg.WorkspaceDir
	}
	return cfg, nil
}

func (s *coreConfigStore) savePersonalSpaceConfig(defaultDir string, patch struct {
	ExperienceMode         *string `json:"experienceMode"`
	WorkspaceDir           *string `json:"workspaceDir"`
	ForegroundSenseEnabled *bool   `json:"foregroundSenseEnabled"`
}) (personalSpaceConfig, error) {
	if s == nil || s.db == nil {
		return personalSpaceConfig{}, errors.New("configuration store is unavailable")
	}
	cur, err := s.loadPersonalSpaceConfig(defaultDir)
	if err != nil {
		return personalSpaceConfig{}, err
	}
	if patch.ExperienceMode != nil {
		cur.ExperienceMode = normalizeExperienceMode(*patch.ExperienceMode)
	}
	if patch.WorkspaceDir != nil {
		trimmed := strings.TrimSpace(*patch.WorkspaceDir)
		if trimmed == "" {
			cur.WorkspaceDir = ""
			cur.ResolvedDir = defaultDir
		} else {
			validDir, vErr := workbench.ValidateExternalWorkspaceDir(trimmed)
			if vErr != nil {
				return personalSpaceConfig{}, coreInvalid("invalid workspaceDir: " + vErr.Error())
			}
			cur.WorkspaceDir = validDir
			cur.ResolvedDir = validDir
		}
	}
	if patch.ForegroundSenseEnabled != nil {
		cur.ForegroundSenseEnabled = *patch.ForegroundSenseEnabled
	}
	now := companionNowISO()
	senseInt := 0
	if cur.ForegroundSenseEnabled {
		senseInt = 1
	}
	_, err = s.db.Exec(`
		INSERT INTO companion_space_settings (id, experience_mode, workspace_dir, foreground_sense_enabled, updated_at)
		VALUES (1, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			experience_mode = excluded.experience_mode,
			workspace_dir = excluded.workspace_dir,
			foreground_sense_enabled = excluded.foreground_sense_enabled,
			updated_at = excluded.updated_at
	`, cur.ExperienceMode, cur.WorkspaceDir, senseInt, now)
	if err != nil {
		return personalSpaceConfig{}, err
	}
	cur.UpdatedAt = now
	return cur, nil
}

func (a *AgentRuntime) personalSpaceEngineAndConfig() (*workbench.Engine, personalSpaceConfig, error) {
	defaultDir := a.defaultPersonalSpaceDir()
	cfg, err := a.configStore.loadPersonalSpaceConfig(defaultDir)
	if err != nil {
		return nil, cfg, err
	}
	root := cfg.ResolvedDir
	if strings.TrimSpace(root) == "" {
		root = defaultDir
		cfg.ResolvedDir = defaultDir
	}

	a.workbenchMu.Lock()
	if a.workbenchEng == nil {
		a.workbenchEng = workbench.NewEngine(root)
	} else {
		a.workbenchEng.SetRoot(root)
	}
	eng := a.workbenchEng
	a.workbenchMu.Unlock()

	if cfg.WorkspaceDir == "" {
		_ = eng.EnsureDefaultInitialized()
	}
	return eng, cfg, nil
}

func (a *AgentRuntime) handleWorkbenchAPI(w http.ResponseWriter, r *http.Request, path string) error {
	eng, cfg, err := a.personalSpaceEngineAndConfig()
	if err != nil {
		return err
	}

	switch path {
	case "/api/v1/workbench/config":
		if r.Method == http.MethodGet {
			mgmtWriteData(w, http.StatusOK, cfg)
			return nil
		}
		if r.Method == http.MethodPut || r.Method == http.MethodPost {
			var patch struct {
				ExperienceMode         *string `json:"experienceMode"`
				WorkspaceDir           *string `json:"workspaceDir"`
				ForegroundSenseEnabled *bool   `json:"foregroundSenseEnabled"`
			}
			if err := decodeJSONBody(r, &patch); err != nil {
				return coreInvalid("invalid workbench config body")
			}
			updated, err := a.configStore.savePersonalSpaceConfig(a.defaultPersonalSpaceDir(), patch)
			if err != nil {
				return err
			}
			eng.SetRoot(updated.ResolvedDir)
			if updated.WorkspaceDir == "" {
				_ = eng.EnsureDefaultInitialized()
			}
			eng.Invalidate()
			mgmtWriteData(w, http.StatusOK, updated)
			return nil
		}
		return mgmtMethodNotAllowed()

	case "/api/v1/workbench/overview":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		force := strings.TrimSpace(r.URL.Query().Get("refresh")) == "1"
		ov, err := eng.Overview(cfg.ExperienceMode, force, true)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, ov)
		return nil

	case "/api/v1/workbench/graph":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		graph, err := eng.Graph(true, 260)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, graph)
		return nil

	case "/api/v1/workbench/notes":
		if r.Method == http.MethodGet {
			q := r.URL.Query().Get("q")
			cat := r.URL.Query().Get("category")
			limit := 60
			if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
				if parsed, convErr := strconv.Atoi(raw); convErr == nil && parsed > 0 {
					limit = parsed
				}
			}
			hits, err := eng.Search(q, cat, true, limit)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": hits, "total": len(hits)})
			return nil
		}
		if r.Method == http.MethodPost {
			var input struct {
				Title     string   `json:"title"`
				Content   string   `json:"content"`
				Bucket    string   `json:"bucket"`
				FileName  string   `json:"fileName"`
				Tags      []string `json:"tags"`
				SourceURL string   `json:"sourceUrl"`
				LocalOnly bool     `json:"localOnly"`
				Append    bool     `json:"append"`
			}
			if err := decodeJSONBody(r, &input); err != nil {
				return coreInvalid("invalid note payload")
			}
			saved, err := eng.SaveNote(workbench.SaveNoteInput{
				Title:          input.Title,
				Content:        input.Content,
				Bucket:         input.Bucket,
				FileName:       input.FileName,
				Tags:           input.Tags,
				SourceURL:      input.SourceURL,
				LocalOnly:      input.LocalOnly,
				AllowLocalOnly: true,
				Append:         input.Append,
			})
			if err != nil {
				return coreInvalid(err.Error())
			}
			mgmtWriteData(w, http.StatusCreated, saved)
			return nil
		}
		return mgmtMethodNotAllowed()

	case "/api/v1/workbench/note":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		relPath := strings.TrimSpace(r.URL.Query().Get("path"))
		if relPath == "" {
			return coreInvalid("path query parameter is required")
		}
		detail, err := eng.ReadNote(relPath, true)
		if err != nil {
			return mgmtNotFound("note")
		}
		mgmtWriteData(w, http.StatusOK, detail)
		return nil

	case "/api/v1/workbench/bridge-jobs":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		resp := a.fetchWorkbenchBridgeJobs(r.Context())
		mgmtWriteData(w, http.StatusOK, resp)
		return nil

	case "/api/v1/workbench/bridge-approve":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var req struct {
			JobID string `json:"jobId"`
			Allow bool   `json:"allow"`
			Note  string `json:"note"`
		}
		if err := decodeJSONBody(r, &req); err != nil {
			return coreInvalid("invalid approval payload")
		}
		if strings.TrimSpace(req.JobID) == "" {
			return coreInvalid("jobId is required")
		}
		res, err := a.approveWorkbenchBridgeJob(r.Context(), req.JobID, req.Allow, req.Note)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil

	default:
		return mgmtNotFound("route")
	}
}

func (a *AgentRuntime) findEnabledDevBridgeServerID() string {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return ""
	}
	var serverID string
	_ = a.configStore.db.QueryRow(`
		SELECT id FROM mcp_servers
		WHERE enabled = 1 AND (
			lower(id) LIKE '%dev-bridge%' OR
			lower(id) LIKE '%dev_bridge%' OR
			tool_prefix = 'dev_' OR
			config_json LIKE '%dev_task_status%'
		)
		ORDER BY updated_at DESC, id ASC
		LIMIT 1
	`).Scan(&serverID)
	return strings.TrimSpace(serverID)
}

func (a *AgentRuntime) fetchWorkbenchBridgeJobs(ctx context.Context) map[string]any {
	serverID := a.findEnabledDevBridgeServerID()
	if serverID == "" {
		return map[string]any{"configured": false, "jobs": []any{}, "runners": []any{}}
	}
	rawRunners, _ := a.callNativeMCPTool(ctx, mcpBridgeRoute{
		ServerID: serverID, ToolName: "dev_runners_list", Authority: "admin", ConversationKind: "private", Approved: true, TimeoutSeconds: 10,
	}, map[string]any{})
	rawJobs, jobErr := a.callNativeMCPTool(ctx, mcpBridgeRoute{
		ServerID: serverID, ToolName: "dev_task_status", Authority: "admin", ConversationKind: "private", Approved: true, TimeoutSeconds: 10,
	}, map[string]any{})
	if jobErr != nil {
		return map[string]any{"configured": true, "reachable": false, "error": jobErr.Error(), "jobs": []any{}}
	}
	var parsedJobs any = []any{}
	if len(rawJobs) > 0 {
		_ = json.Unmarshal(rawJobs, &parsedJobs)
	}
	var parsedRunners any = []any{}
	if len(rawRunners) > 0 {
		_ = json.Unmarshal(rawRunners, &parsedRunners)
	}
	return map[string]any{
		"configured": true,
		"reachable":  true,
		"serverId":   serverID,
		"jobsRaw":    parsedJobs,
		"runnersRaw": parsedRunners,
	}
}

func (a *AgentRuntime) dispatchWorkbenchBridgeApprove(ctx context.Context, jobID string, allow bool, note string) (any, error) {
	serverID := a.findEnabledDevBridgeServerID()
	if serverID == "" {
		return nil, coreInvalid("nisoo-dev-bridge MCP server is not enabled")
	}
	raw, err := a.callNativeMCPTool(ctx, mcpBridgeRoute{
		ServerID:         serverID,
		ToolName:         "dev_task_approve",
		Authority:        "admin",
		ConversationKind: "private",
		Approved:         true,
		TimeoutSeconds:   15,
	}, map[string]any{
		"job_id": jobID,
		"allow":  allow,
		"note":   note,
	})
	if err != nil {
		return nil, err
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return map[string]any{"ok": true, "raw": string(raw)}, nil
	}
	return parsed, nil
}

func (a *AgentRuntime) approveWorkbenchBridgeJob(ctx context.Context, jobID string, allow bool, note string) (any, error) {
	parsed, err := a.dispatchWorkbenchBridgeApprove(ctx, jobID, allow, note)
	if err != nil {
		return nil, err
	}
	// TECH-DEBT E5: record/settle bridge approval in execution_receipts as single audit source of truth.
	if a.configStore != nil && a.configStore.db != nil && strings.TrimSpace(jobID) != "" {
		state := "rejected"
		if allow {
			state = "approved"
		}
		now := mgmtNow()
		res, _ := a.configStore.db.ExecContext(ctx,
			`UPDATE execution_receipts
			 SET state=?, decided_by='admin-client', decided_at=?, updated_at=?, action_version=action_version+1
			 WHERE source='dev_bridge' AND event_id=? AND state='pending'`,
			state, now, now, "bridge:"+strings.TrimSpace(jobID))
		if n, _ := res.RowsAffected(); n == 0 {
			_, _ = a.upsertExecutionReceipt(ctx, executionReceiptRecord{
				WorkID:    strings.TrimSpace(jobID),
				Source:    "dev_bridge",
				EventID:   "bridge:" + strings.TrimSpace(jobID),
				Seq:       1,
				Kind:      "approval_card",
				State:     state,
				DecidedBy: "admin-client",
				DecidedAt: now,
				Payload: map[string]any{
					"jobId":  strings.TrimSpace(jobID),
					"target": "dev-bridge job " + strings.TrimSpace(jobID),
					"scope":  "dev_bridge_approval",
					"note":   truncateRunes(strings.TrimSpace(note), 300),
				},
			})
		}
	}
	return parsed, nil
}

func (a *AgentRuntime) executePersonalSpaceTool(_ context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin || !strings.EqualFold(strings.TrimSpace(run.ConversationKind), "private") {
		return toolResult{}, errors.New("personal_space is strictly restricted to administrator private conversations")
	}
	eng, cfg, err := a.personalSpaceEngineAndConfig()
	if err != nil {
		return toolResult{}, err
	}
	action := strings.ToLower(strings.TrimSpace(stringArgument(args, "action")))
	switch action {
	case "overview", "":
		ov, err := eng.Overview(cfg.ExperienceMode, false, false)
		if err != nil {
			return toolResult{}, err
		}
		// Never include local-only asset inventory in AI tool output.
		ov.Assets = workbench.AssetInventory{Configured: false, LocalOnly: true, Items: []map[string]any{}}
		ov.Goals = nil
		safeNotes, _ := eng.Search("", "all", false, 8)
		payload, _ := json.Marshal(map[string]any{
			"ok":             true,
			"experienceMode": ov.ExperienceMode,
			"totalNotes":     ov.TotalNotes,
			"totalLinks":     ov.TotalLinks,
			"openGoals":      ov.OpenGoals,
			"recentNotes":    safeNotes,
		})
		return toolResult{Content: string(payload)}, nil

	case "search":
		hits, err := eng.Search(stringArgument(args, "query"), stringArgument(args, "category"), false, 15)
		if err != nil {
			return toolResult{}, err
		}
		payload, _ := json.Marshal(map[string]any{"ok": true, "items": hits, "total": len(hits)})
		return toolResult{Content: string(payload)}, nil

	case "read":
		detail, err := eng.ReadNote(stringArgument(args, "path"), false)
		if err != nil {
			return toolResult{}, err
		}
		payload, _ := json.Marshal(map[string]any{"ok": true, "note": detail})
		return toolResult{Content: string(payload)}, nil

	case "list_goals":
		goals, err := eng.ListGoals(false, 25)
		if err != nil {
			return toolResult{}, err
		}
		payload, _ := json.Marshal(map[string]any{"ok": true, "goals": goals})
		return toolResult{Content: string(payload)}, nil

	case "save_note":
		saved, err := eng.SaveNote(workbench.SaveNoteInput{
			Title:     stringArgument(args, "title"),
			Content:   stringArgument(args, "content"),
			Tags:      stringSliceArgument(args, "tags"),
			LocalOnly: false,
		})
		if err != nil {
			return toolResult{}, err
		}
		payload, _ := json.Marshal(map[string]any{"ok": true, "saved": saved})
		return toolResult{Content: string(payload)}, nil

	default:
		return toolResult{}, errors.New("unsupported personal_space action")
	}
}
