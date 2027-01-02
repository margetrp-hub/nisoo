package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"nisoo-core/internal/workbench"
)

const (
	workspaceProjectsPath    = "/api/v1/projects"
	maxProjectCandidateRunes = 32000
)

type workspaceProject struct {
	ID                    string   `json:"id"`
	Name                  string   `json:"name"`
	RootPath              string   `json:"rootPath"`
	KnowledgeBaseID       string   `json:"knowledgeBaseId"`
	RulesMarkdown         string   `json:"rulesMarkdown"`
	RulesRevision         int      `json:"rulesRevision"`
	SOP                   []string `json:"sop"`
	DefaultStewardPersona string   `json:"defaultStewardPersonaId"`
	CreatedAt             string   `json:"createdAt"`
	UpdatedAt             string   `json:"updatedAt"`
}

type projectClientGrant struct {
	ID               string `json:"id"`
	ProjectID        string `json:"projectId"`
	ClientID         string `json:"clientId"`
	ClientName       string `json:"clientName"`
	AccessMode       string `json:"accessMode"` // readonly | candidate_write | revoked
	ConnectedAt      string `json:"connectedAt,omitempty"`
	LastReadAt       string `json:"lastReadAt,omitempty"`
	LastReadRulesRev int    `json:"lastReadRulesRev"`
	LastAppliedAt    string `json:"lastAppliedAt,omitempty"`
	UpdatedAt        string `json:"updatedAt"`
}

type projectCandidateAsset struct {
	ID           string `json:"id"`
	ProjectID    string `json:"projectId"`
	SourceClient string `json:"sourceClient"`
	Kind         string `json:"kind"` // artifact | rule | experience
	Title        string `json:"title"`
	Content      string `json:"content"`
	Status       string `json:"status"` // pending | confirmed | rejected
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

func scanWorkspaceProject(scanner interface{ Scan(...any) error }) (workspaceProject, error) {
	var p workspaceProject
	var sopJSON string
	err := scanner.Scan(
		&p.ID, &p.Name, &p.RootPath, &p.KnowledgeBaseID,
		&p.RulesMarkdown, &p.RulesRevision, &sopJSON, &p.DefaultStewardPersona,
		&p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return p, err
	}
	p.SOP = decodeJSONStringList(sopJSON)
	if p.SOP == nil {
		p.SOP = []string{}
	}
	return p, nil
}

func (a *AgentRuntime) listWorkspaceProjects(ctx context.Context) ([]workspaceProject, error) {
	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx,
		`SELECT id, name, root_path, knowledge_base_id, rules_markdown, rules_revision, sop_json, default_steward_persona_id, created_at, updated_at
		 FROM workspace_projects ORDER BY CASE WHEN id='default' THEN 0 ELSE 1 END, updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []workspaceProject{}
	for rows.Next() {
		p, sErr := scanWorkspaceProject(rows)
		if sErr != nil {
			return nil, sErr
		}
		items = append(items, p)
	}
	return items, rows.Err()
}

func (a *AgentRuntime) getWorkspaceProject(ctx context.Context, id string) (workspaceProject, bool, error) {
	p, err := scanWorkspaceProject(a.configStore.readOrPrimaryDB().QueryRowContext(ctx,
		`SELECT id, name, root_path, knowledge_base_id, rules_markdown, rules_revision, sop_json, default_steward_persona_id, created_at, updated_at
		 FROM workspace_projects WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

func (a *AgentRuntime) listProjectGrants(ctx context.Context, projectID string) ([]projectClientGrant, error) {
	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx,
		`SELECT id, project_id, client_id, client_name, access_mode, connected_at, last_read_at, last_read_rules_rev, last_applied_at, updated_at
		 FROM project_client_grants WHERE project_id=? ORDER BY updated_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []projectClientGrant{}
	for rows.Next() {
		var g projectClientGrant
		if err := rows.Scan(&g.ID, &g.ProjectID, &g.ClientID, &g.ClientName, &g.AccessMode, &g.ConnectedAt, &g.LastReadAt, &g.LastReadRulesRev, &g.LastAppliedAt, &g.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, g)
	}
	return items, rows.Err()
}

func (a *AgentRuntime) listProjectCandidates(ctx context.Context, projectID, status string) ([]projectCandidateAsset, error) {
	query := `SELECT id, project_id, source_client, kind, title, content, status, created_at, updated_at
	          FROM project_candidate_assets WHERE project_id=?`
	args := []any{projectID}
	if status != "" {
		query += ` AND status=?`
		args = append(args, status)
	}
	query += ` ORDER BY updated_at DESC LIMIT 100`
	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []projectCandidateAsset{}
	for rows.Next() {
		var c projectCandidateAsset
		if err := rows.Scan(&c.ID, &c.ProjectID, &c.SourceClient, &c.Kind, &c.Title, &c.Content, &c.Status, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, c)
	}
	return items, rows.Err()
}

func (a *AgentRuntime) handleWorkspaceProjects(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	db := a.configStore.db

	if path == workspaceProjectsPath {
		switch r.Method {
		case http.MethodGet:
			items, err := a.listWorkspaceProjects(ctx)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": items})
			return nil
		case http.MethodPost:
			var body struct {
				ID                    string   `json:"id"`
				Name                  string   `json:"name"`
				RootPath              string   `json:"rootPath"`
				KnowledgeBaseID       string   `json:"knowledgeBaseId"`
				RulesMarkdown         string   `json:"rulesMarkdown"`
				SOP                   []string `json:"sop"`
				DefaultStewardPersona string   `json:"defaultStewardPersonaId"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet(
				"id", "name", "rootPath", "knowledgeBaseId", "rulesMarkdown", "sop", "defaultStewardPersonaId",
			), "project", &body); err != nil {
				return err
			}
			name := truncateRunes(strings.TrimSpace(body.Name), 80)
			if name == "" {
				return coreInvalid("项目名称不能为空")
			}
			if sensitiveWorkText(body.RulesMarkdown) {
				return coreInvalid("项目规则中禁止写入明文密钥或凭据")
			}
			rootPath := strings.TrimSpace(body.RootPath)
			if rootPath != "" {
				validRoot, vErr := workbench.ValidateExternalWorkspaceDir(rootPath)
				if vErr != nil {
					return coreInvalid("无效的项目目录 rootPath: " + vErr.Error())
				}
				rootPath = validRoot
			}
			id := strings.TrimSpace(body.ID)
			if id == "" {
				var err error
				id, err = randomID("proj")
				if err != nil {
					return err
				}
			} else if _, err := parseCorePathID(id); err != nil {
				return err
			}
			sopRaw, _ := json.Marshal(body.SOP)
			if len(body.SOP) == 0 {
				sopRaw = []byte("[]")
			}
			now := mgmtNow()
			_, err := db.ExecContext(ctx,
				`INSERT INTO workspace_projects(id, name, root_path, knowledge_base_id, rules_markdown, rules_revision, sop_json, default_steward_persona_id, created_at, updated_at)
				 VALUES(?, ?, ?, ?, ?, 1, ?, ?, ?, ?)`,
				id, name, rootPath, strings.TrimSpace(body.KnowledgeBaseID),
				strings.TrimSpace(body.RulesMarkdown), string(sopRaw), strings.TrimSpace(body.DefaultStewardPersona), now, now)
			if err != nil {
				return mgmtConstraintError(err, "项目编号已存在")
			}
			proj, _, err := a.getWorkspaceProject(ctx, id)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusCreated, proj)
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}

	rest := strings.TrimPrefix(path, workspaceProjectsPath+"/")
	projID, sub, hasSub := strings.Cut(rest, "/")
	projID, err := parseCorePathID(projID)
	if err != nil {
		return err
	}
	proj, found, err := a.getWorkspaceProject(ctx, projID)
	if err != nil {
		return err
	}
	if !found {
		return mgmtNotFound("project")
	}

	if !hasSub {
		switch r.Method {
		case http.MethodGet:
			grants, gErr := a.listProjectGrants(ctx, projID)
			if gErr != nil {
				return gErr
			}
			candidates, cErr := a.listProjectCandidates(ctx, projID, "")
			if cErr != nil {
				return cErr
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"project":    proj,
				"grants":     grants,
				"candidates": candidates,
			})
			return nil
		case http.MethodPut:
			var body struct {
				Name                  *string   `json:"name"`
				RootPath              *string   `json:"rootPath"`
				KnowledgeBaseID       *string   `json:"knowledgeBaseId"`
				RulesMarkdown         *string   `json:"rulesMarkdown"`
				SOP                   *[]string `json:"sop"`
				DefaultStewardPersona *string   `json:"defaultStewardPersonaId"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet(
				"name", "rootPath", "knowledgeBaseId", "rulesMarkdown", "sop", "defaultStewardPersonaId",
			), "project update", &body); err != nil {
				return err
			}
			if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
				proj.Name = truncateRunes(strings.TrimSpace(*body.Name), 80)
			}
			if body.RootPath != nil {
				nextRoot := strings.TrimSpace(*body.RootPath)
				if nextRoot != "" {
					validRoot, vErr := workbench.ValidateExternalWorkspaceDir(nextRoot)
					if vErr != nil {
						return coreInvalid("无效的项目目录 rootPath: " + vErr.Error())
					}
					nextRoot = validRoot
				}
				proj.RootPath = nextRoot
			}
			if body.KnowledgeBaseID != nil {
				proj.KnowledgeBaseID = strings.TrimSpace(*body.KnowledgeBaseID)
			}
			rulesChanged := false
			if body.RulesMarkdown != nil {
				nextRules := strings.TrimSpace(*body.RulesMarkdown)
				if sensitiveWorkText(nextRules) {
					return coreInvalid("项目规则中禁止写入明文密钥或凭据")
				}
				if nextRules != proj.RulesMarkdown {
					proj.RulesMarkdown = nextRules
					rulesChanged = true
				}
			}
			if body.SOP != nil {
				proj.SOP = *body.SOP
				rulesChanged = true
			}
			if body.DefaultStewardPersona != nil {
				proj.DefaultStewardPersona = strings.TrimSpace(*body.DefaultStewardPersona)
			}
			if rulesChanged {
				proj.RulesRevision++
			}
			sopRaw, _ := json.Marshal(proj.SOP)
			now := mgmtNow()
			_, err = db.ExecContext(ctx,
				`UPDATE workspace_projects SET name=?, root_path=?, knowledge_base_id=?, rules_markdown=?, rules_revision=?, sop_json=?, default_steward_persona_id=?, updated_at=? WHERE id=?`,
				proj.Name, proj.RootPath, proj.KnowledgeBaseID, proj.RulesMarkdown, proj.RulesRevision, string(sopRaw), proj.DefaultStewardPersona, now, proj.ID)
			if err != nil {
				return err
			}
			updated, _, err := a.getWorkspaceProject(ctx, proj.ID)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, updated)
			return nil
		case http.MethodDelete:
			if proj.ID == "default" {
				return coreInvalid("默认工作空间不可删除")
			}
			if _, err := db.ExecContext(ctx, `DELETE FROM workspace_projects WHERE id=?`, proj.ID); err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"deleted": true, "id": proj.ID})
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}

	switch sub {
	case "grants":
		switch r.Method {
		case http.MethodGet:
			grants, gErr := a.listProjectGrants(ctx, projID)
			if gErr != nil {
				return gErr
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": grants})
			return nil
		case http.MethodPost:
			var body struct {
				ClientID   string `json:"clientId"`
				ClientName string `json:"clientName"`
				AccessMode string `json:"accessMode"` // readonly | candidate_write | revoked
			}
			if _, err := decodeCoreObject(r, coreFieldSet("clientId", "clientName", "accessMode"), "project grant", &body); err != nil {
				return err
			}
			clientID := strings.ToLower(strings.TrimSpace(body.ClientID))
			if clientID == "" || len(clientID) > 80 {
				return coreInvalid("clientId 无效")
			}
			switch body.AccessMode {
			case "readonly", "candidate_write", "revoked":
			default:
				return coreInvalid("accessMode 必须为 readonly、candidate_write 或 revoked")
			}
			clientName := truncateRunes(strings.TrimSpace(body.ClientName), 64)
			if clientName == "" {
				clientName = clientID
			}
			id, idErr := randomID("pgrant")
			if idErr != nil {
				return idErr
			}
			now := mgmtNow()
			connectedAt := now
			if body.AccessMode == "revoked" {
				connectedAt = ""
			}
			_, err := db.ExecContext(ctx, `
				INSERT INTO project_client_grants(id, project_id, client_id, client_name, access_mode, token_hash, connected_at, last_read_at, last_read_rules_rev, last_applied_at, updated_at)
				VALUES(?, ?, ?, ?, ?, '', ?, '', 0, '', ?)
				ON CONFLICT(project_id, client_id) DO UPDATE SET
					client_name=excluded.client_name,
					access_mode=excluded.access_mode,
					connected_at=CASE WHEN excluded.access_mode='revoked' THEN project_client_grants.connected_at WHEN project_client_grants.connected_at='' THEN excluded.connected_at ELSE project_client_grants.connected_at END,
					updated_at=excluded.updated_at`,
				id, projID, clientID, clientName, body.AccessMode, connectedAt, now)
			if err != nil {
				return err
			}
			grants, gErr := a.listProjectGrants(ctx, projID)
			if gErr != nil {
				return gErr
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": grants})
			return nil
		default:
			return mgmtMethodNotAllowed()
		}

	case "candidates":
		switch r.Method {
		case http.MethodGet:
			items, cErr := a.listProjectCandidates(ctx, projID, strings.TrimSpace(r.URL.Query().Get("status")))
			if cErr != nil {
				return cErr
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": items})
			return nil
		case http.MethodPost:
			var body struct {
				CandidateID string `json:"candidateId"`
				Action      string `json:"action"` // confirm | reject | create
				Kind        string `json:"kind"`
				Title       string `json:"title"`
				Content     string `json:"content"`
				Source      string `json:"source"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("candidateId", "action", "kind", "title", "content", "source"), "project candidate", &body); err != nil {
				return err
			}
			now := mgmtNow()
			switch body.Action {
			case "confirm", "reject":
				status := "confirmed"
				if body.Action == "reject" {
					status = "rejected"
				}
				res, uErr := db.ExecContext(ctx,
					`UPDATE project_candidate_assets SET status=?, updated_at=? WHERE id=? AND project_id=?`,
					status, now, strings.TrimSpace(body.CandidateID), projID)
				if uErr != nil {
					return uErr
				}
				if n, _ := res.RowsAffected(); n != 1 {
					return mgmtNotFound("candidate")
				}
			default:
				kind := strings.TrimSpace(body.Kind)
				if kind != "artifact" && kind != "rule" && kind != "experience" {
					kind = "artifact"
				}
				title := truncateRunes(strings.TrimSpace(body.Title), 120)
				content := strings.TrimSpace(body.Content)
				if len([]rune(content)) > maxProjectCandidateRunes {
					return coreInvalid("候选内容不能超过 32000 字")
				}
				if title == "" || content == "" || sensitiveWorkText(title+"\n"+content) {
					return coreInvalid("标题和正文不能为空且不得包含明文凭据")
				}
				cid, idErr := randomID("pcand")
				if idErr != nil {
					return idErr
				}
				src := truncateRunes(strings.TrimSpace(body.Source), 64)
				if src == "" {
					src = "user"
				}
				status := "confirmed"
				if src != "user" {
					status = "pending"
				}
				_, err := db.ExecContext(ctx,
					`INSERT INTO project_candidate_assets(id, project_id, source_client, kind, title, content, status, created_at, updated_at)
					 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					cid, projID, src, kind, title, content, status, now, now)
				if err != nil {
					return err
				}
			}
			items, cErr := a.listProjectCandidates(ctx, projID, "")
			if cErr != nil {
				return cErr
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": items})
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	case "docs", "docs/rollback":
		return a.handleProjectDocs(w, r, proj, sub)
	case "factory":
		return a.handleProjectFactory(w, r, proj)
	default:
		return mgmtNotFound("route")
	}
}

// mcpProjectContextRead serves external clients via /mcp, strictly checking
// project_client_grants and recording last_read_at + last_read_rules_rev.
// Private persona chats, vault secrets, and pending unconfirmed assets are never returned.
func mcpProjectContextRead(ctx context.Context, db *sql.DB, args map[string]any) (any, error) {
	if db == nil {
		return nil, errors.New("database unavailable")
	}
	projectID, _ := args["projectId"].(string)
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		projectID = "default"
	}
	clientID, _ := args["clientId"].(string)
	clientID = strings.ToLower(strings.TrimSpace(clientID))
	if clientID == "" {
		return nil, errors.New("clientId is required for project access governance")
	}

	var accessMode string
	err := db.QueryRowContext(ctx,
		`SELECT access_mode FROM project_client_grants WHERE project_id=? AND lower(client_id)=?
		 ORDER BY CASE WHEN access_mode='revoked' THEN 0 ELSE 1 END, updated_at DESC LIMIT 1`,
		projectID, clientID).Scan(&accessMode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("access denied: client is not authorized for this project")
	}
	if err != nil {
		return nil, err
	}
	if accessMode == "revoked" {
		return nil, errors.New("access revoked: client authorization has been revoked")
	}

	proj, err := scanWorkspaceProject(db.QueryRowContext(ctx,
		`SELECT id, name, root_path, knowledge_base_id, rules_markdown, rules_revision, sop_json, default_steward_persona_id, created_at, updated_at
		 FROM workspace_projects WHERE id=?`, projectID))
	if err != nil {
		return nil, errors.New("project not found")
	}

	now := mgmtNow()
	_, _ = db.ExecContext(ctx,
		`UPDATE project_client_grants SET connected_at=CASE WHEN connected_at='' THEN ? ELSE connected_at END, last_read_at=?, last_read_rules_rev=?, updated_at=? WHERE project_id=? AND lower(client_id)=?`,
		now, now, proj.RulesRevision, now, projectID, clientID)

	rows, qErr := db.QueryContext(ctx,
		`SELECT id, kind, title, content, updated_at FROM project_candidate_assets WHERE project_id=? AND status='confirmed' ORDER BY updated_at DESC LIMIT 20`,
		projectID)
	confirmed := []map[string]any{}
	if qErr == nil {
		defer rows.Close()
		for rows.Next() {
			var id, kind, title, content, updatedAt string
			if rows.Scan(&id, &kind, &title, &content, &updatedAt) == nil {
				confirmed = append(confirmed, map[string]any{
					"id": id, "kind": kind, "title": title, "content": content, "updatedAt": updatedAt,
				})
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	return map[string]any{
		"projectId":       proj.ID,
		"name":            proj.Name,
		"rulesRevision":   proj.RulesRevision,
		"rulesMarkdown":   proj.RulesMarkdown,
		"sop":             proj.SOP,
		"confirmedAssets": confirmed,
		"readAt":          now,
		"accessMode":      accessMode,
	}, nil
}

// mcpProjectCandidateSubmit lets candidate_write clients submit pending proposals
// for user confirmation. Readonly or revoked clients are immediately rejected.
func mcpProjectCandidateSubmit(ctx context.Context, db *sql.DB, args map[string]any) (any, error) {
	if db == nil {
		return nil, errors.New("database unavailable")
	}
	projectID, _ := args["projectId"].(string)
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		projectID = "default"
	}
	clientID, _ := args["clientId"].(string)
	clientID = strings.ToLower(strings.TrimSpace(clientID))
	if clientID == "" {
		return nil, errors.New("clientId is required")
	}

	var accessMode string
	err := db.QueryRowContext(ctx,
		`SELECT access_mode FROM project_client_grants WHERE project_id=? AND lower(client_id)=?
		 ORDER BY CASE WHEN access_mode='revoked' THEN 0 ELSE 1 END, updated_at DESC LIMIT 1`,
		projectID, clientID).Scan(&accessMode)
	if errors.Is(err, sql.ErrNoRows) || accessMode == "revoked" {
		return nil, errors.New("access revoked or unauthorized")
	}
	if err != nil {
		return nil, err
	}
	if accessMode != "candidate_write" {
		return nil, errors.New("permission denied: client has readonly access only")
	}

	kind, _ := args["kind"].(string)
	if kind != "artifact" && kind != "rule" && kind != "experience" {
		kind = "artifact"
	}
	title, _ := args["title"].(string)
	content, _ := args["content"].(string)
	title = truncateRunes(strings.TrimSpace(title), 120)
	content = strings.TrimSpace(content)
	if len([]rune(content)) > maxProjectCandidateRunes {
		return nil, errors.New("candidate content exceeds 32000 runes limit")
	}
	if title == "" || content == "" || sensitiveWorkText(title+"\n"+content) {
		return nil, errors.New("invalid or sensitive candidate payload")
	}

	cid, idErr := randomID("pcand")
	if idErr != nil {
		return nil, idErr
	}
	now := mgmtNow()
	_, err = db.ExecContext(ctx,
		`INSERT INTO project_candidate_assets(id, project_id, source_client, kind, title, content, status, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, 'pending', ?, ?)`,
		cid, projectID, clientID, kind, title, content, now, now)
	if err != nil {
		return nil, err
	}
	_, _ = db.ExecContext(ctx,
		`UPDATE project_client_grants SET last_applied_at=?, updated_at=? WHERE project_id=? AND lower(client_id)=?`,
		now, now, projectID, clientID)

	return map[string]any{
		"candidateId": cid,
		"status":      "pending",
		"note":        "已提交为待确认候选，等待用户在 Nisoo 资料页确认后正式生效。",
		"appliedAt":   now,
	}, nil
}
