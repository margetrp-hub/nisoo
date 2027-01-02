package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nisoo-core/internal/textguard"
)

const (
	assetsContinuityPath     = "/api/v1/assets/continuity-overview"
	assetsWikiMountsPath     = "/api/v1/assets/wiki-mounts"
	assetsWikiMountsPrefix   = "/api/v1/assets/wiki-mounts/"
	assetsOrganizePath       = "/api/v1/assets/organize"
	assetsImportHistoryPath  = "/api/v1/assets/import-history"
	projectsKickstartPath    = "/api/v1/projects/kickstart"
	companionPrimaryPath     = "/api/v1/companion/primary-persona"
	maxWikiMountScanFiles    = 120
	maxWikiDocBytes          = 48 * 1024
	maxHistoryImportBytes    = 2 << 20
)

type personalWikiMount struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	RootPath      string `json:"rootPath"`
	Namespace     string `json:"namespace"`
	DocCount      int    `json:"docCount"`
	AutoInject    bool   `json:"autoInject"`
	Enabled       bool   `json:"enabled"`
	LastIndexedAt string `json:"lastIndexedAt,omitempty"`
	LastError     string `json:"lastError,omitempty"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

type continuityOverview struct {
	PrimaryPersonaID       string              `json:"primaryPersonaId"`
	PrimaryPersonaName     string              `json:"primaryPersonaName"`
	SharedFactCount        int                 `json:"sharedFactCount"`
	PrimaryRelationCount   int                 `json:"primaryRelationCount"`
	KnowledgeDocCount      int                 `json:"knowledgeDocCount"`
	ProjectCount           int                 `json:"projectCount"`
	PendingCandidateCount  int                 `json:"pendingCandidateCount"`
	WorkspaceDir           string              `json:"workspaceDir,omitempty"`
	WikiMounts             []personalWikiMount `json:"wikiMounts"`
	LastOrganizedAt        string              `json:"lastOrganizedAt,omitempty"`
}

func (a *AgentRuntime) ensurePersonalWikiMountsSchema(ctx context.Context) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return fmt.Errorf("config store unavailable")
	}
	_, err := a.configStore.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS personal_wiki_mounts (
	id TEXT PRIMARY KEY,
	label TEXT NOT NULL,
	root_path TEXT NOT NULL UNIQUE,
	namespace TEXT NOT NULL,
	doc_count INTEGER NOT NULL DEFAULT 0,
	auto_inject INTEGER NOT NULL DEFAULT 1 CHECK (auto_inject IN (0, 1)),
	enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
	last_indexed_at TEXT NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);`)
	return err
}

func (a *AgentRuntime) listPersonalWikiMounts(ctx context.Context) ([]personalWikiMount, error) {
	if err := a.ensurePersonalWikiMountsSchema(ctx); err != nil {
		return nil, err
	}
	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx,
		`SELECT id, label, root_path, namespace, doc_count, auto_inject, enabled, last_indexed_at, last_error, created_at, updated_at
		 FROM personal_wiki_mounts ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []personalWikiMount{}
	for rows.Next() {
		var m personalWikiMount
		var autoInj, en int
		if err := rows.Scan(&m.ID, &m.Label, &m.RootPath, &m.Namespace, &m.DocCount, &autoInj, &en, &m.LastIndexedAt, &m.LastError, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		m.AutoInject = autoInj == 1
		m.Enabled = en == 1
		out = append(out, m)
	}
	return out, rows.Err()
}

func (a *AgentRuntime) scanPersonalWikiMount(ctx context.Context, mount personalWikiMount) (personalWikiMount, int, error) {
	info, err := os.Stat(mount.RootPath)
	if err != nil || !info.IsDir() {
		mount.LastError = "目录不存在或不可读"
		_, _ = a.configStore.db.ExecContext(ctx, `UPDATE personal_wiki_mounts SET last_error=?, updated_at=? WHERE id=?`, mount.LastError, mgmtNow(), mount.ID)
		return mount, 0, coreInvalid("本地 Wiki 目录不存在或无读取权限：" + mount.RootPath)
	}

	// Ensure a domain knowledge base exists so RAG searches mounted Wiki automatically when enabled.
	now := mgmtNow()
	kbID := "kb-" + safeKnowledgeBaseID(mount.Namespace)
	autoInc := 0
	if mount.AutoInject {
		autoInc = 1
	}
	_, _ = a.configStore.db.ExecContext(ctx, `
		INSERT INTO knowledge_bases(id, name, description, layer, owner_kind, owner_id, namespace, enabled, auto_include, priority, created_at, updated_at)
		VALUES(?, ?, ?, 'domain', '', '', ?, 1, ?, 50, ?, ?)
		ON CONFLICT(namespace) DO UPDATE SET name=excluded.name, auto_include=excluded.auto_include, enabled=1, updated_at=excluded.updated_at`,
		kbID, mount.Label, "本地挂载 Wiki 目录："+mount.RootPath, mount.Namespace, autoInc, now, now)

	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "lab": true, ".obsidian": true,
		"dist": true, "build": true, "vendor": true, ".venv": true, "__pycache__": true,
	}

	indexed := 0
	_ = filepath.WalkDir(mount.RootPath, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if path != mount.RootPath && skipDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			return nil
		}
		if indexed >= maxWikiMountScanFiles {
			return fs.SkipAll
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".md" && ext != ".markdown" && ext != ".txt" {
			return nil
		}
		fi, sErr := d.Info()
		if sErr != nil || fi.Size() == 0 || fi.Size() > maxWikiDocBytes {
			return nil
		}
		rawBytes, rErr := os.ReadFile(path)
		if rErr != nil {
			return nil
		}
		rawText := strings.TrimSpace(string(rawBytes))
		if rawText == "" {
			return nil
		}
		// Never ingest secret-like files or keys into searchable knowledge
		_, sanitized, _ := textguard.SanitizeCommandReceipt("", rawText, 12000)
		sanitized = truncateRunes(strings.TrimSpace(sanitized), 4000)
		if sanitized == "" {
			return nil
		}
		relPath, _ := filepath.Rel(mount.RootPath, path)
		relPath = filepath.ToSlash(relPath)
		title := extractMarkdownTitle(sanitized, strings.TrimSuffix(d.Name(), ext))
		hashBytes := sha256.Sum256([]byte(relPath + "\n" + sanitized))
		contentHash := hex.EncodeToString(hashBytes[:])
		docID := "wdoc_" + contentHash[:16]
		metaJSON, _ := json.Marshal(map[string]any{
			"mountId": mount.ID,
			"relPath": relPath,
			"source":  "local_wiki",
		})
		_, insErr := a.configStore.db.ExecContext(ctx, `
			INSERT INTO knowledge_documents(id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(namespace, content_hash) DO UPDATE SET title=excluded.title, source_uri=excluded.source_uri, content=excluded.content, updated_at=excluded.updated_at`,
			docID, mount.Namespace, truncateRunes(title, 120), "wiki://"+relPath, sanitized, contentHash, string(metaJSON), now, now)
		if insErr == nil {
			indexed++
		}
		return nil
	})

	mount.DocCount = indexed
	mount.LastIndexedAt = now
	mount.LastError = ""
	mount.UpdatedAt = now
	_, _ = a.configStore.db.ExecContext(ctx,
		`UPDATE personal_wiki_mounts SET doc_count=?, last_indexed_at=?, last_error='', updated_at=? WHERE id=?`,
		mount.DocCount, mount.LastIndexedAt, mount.UpdatedAt, mount.ID)
	return mount, indexed, nil
}

func extractMarkdownTitle(content, fallback string) string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") {
			title := strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			if title != "" {
				return title
			}
		}
	}
	return firstNonEmpty(strings.TrimSpace(fallback), "未命名笔记")
}

func (a *AgentRuntime) primaryPersonaSummary(ctx context.Context) (string, string) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return "", "Nisoo"
	}
	rdb := a.configStore.readOrPrimaryDB()
	var active string
	if err := rdb.QueryRowContext(ctx, `SELECT COALESCE(active_persona_id, '') FROM runtime_config WHERE id = 1`).Scan(&active); err == nil && strings.TrimSpace(active) != "" {
		pid := strings.TrimSpace(active)
		var pName string
		var fg int
		if err := rdb.QueryRowContext(ctx, `SELECT COALESCE(name, ''), COALESCE(foreground_active, 1) FROM personas WHERE id = ?`, pid).Scan(&pName, &fg); err == nil && fg != 0 {
			return pid, firstNonEmpty(strings.TrimSpace(pName), pid)
		}
	}
	// Fallback to the highest-priority resident local role (never promoting session visitors, Agents, or external BOTs).
	var pid, pName string
	if err := rdb.QueryRowContext(ctx, `
		SELECT id, COALESCE(name, '')
		FROM personas
		WHERE namespace = 'default'
		  AND COALESCE(foreground_active, 1) = 1
		  AND COALESCE(lifecycle_tier, '') IN ('', 'primary', 'promoted')
		  AND COALESCE(source_kind, '') IN ('', 'local')
		  AND COALESCE(source_format, '') != 'partner_bring_in'
		ORDER BY CASE WHEN lifecycle_tier = 'primary' THEN 0 ELSE 1 END, updated_at DESC, id ASC
		LIMIT 1
	`).Scan(&pid, &pName); err == nil && strings.TrimSpace(pid) != "" {
		return strings.TrimSpace(pid), firstNonEmpty(strings.TrimSpace(pName), strings.TrimSpace(pid))
	}
	return "", "Nisoo"
}

func (a *AgentRuntime) buildContinuityOverview(ctx context.Context) (continuityOverview, error) {
	if err := a.ensurePersonalWikiMountsSchema(ctx); err != nil {
		return continuityOverview{}, err
	}
	_ = ensureCompanionSchema(a.configStore.db)
	pid, pName := a.primaryPersonaSummary(ctx)
	ov := continuityOverview{
		PrimaryPersonaID:   pid,
		PrimaryPersonaName: pName,
		WorkspaceDir:       resolveWorkspaceDir(a.configStore.dbPath),
		WikiMounts:         []personalWikiMount{},
	}
	rdb := a.configStore.readOrPrimaryDB()
	_ = rdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM relationship_memories WHERE persona_id = '' AND COALESCE(valid_until, '') = ''`).Scan(&ov.SharedFactCount)
	_ = rdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM relationship_memories WHERE persona_id = ? AND COALESCE(valid_until, '') = ''`, pid).Scan(&ov.PrimaryRelationCount)
	_ = rdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM knowledge_documents`).Scan(&ov.KnowledgeDocCount)
	_ = rdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspace_projects`).Scan(&ov.ProjectCount)
	_ = rdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_candidate_assets WHERE status = 'pending'`).Scan(&ov.PendingCandidateCount)
	if mounts, err := a.listPersonalWikiMounts(ctx); err == nil {
		ov.WikiMounts = mounts
		for _, m := range mounts {
			if m.LastIndexedAt > ov.LastOrganizedAt {
				ov.LastOrganizedAt = m.LastIndexedAt
			}
		}
	}
	return ov, nil
}

func (a *AgentRuntime) handlePersonalAssetsAndWiki(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	if err := a.ensurePersonalWikiMountsSchema(ctx); err != nil {
		return err
	}

	switch {
	case path == assetsContinuityPath:
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		ov, err := a.buildContinuityOverview(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, ov)
		return nil

	case path == assetsWikiMountsPath:
		switch r.Method {
		case http.MethodGet:
			mounts, err := a.listPersonalWikiMounts(ctx)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": mounts})
			return nil
		case http.MethodPost:
			var body struct {
				Label      string `json:"label"`
				RootPath   string `json:"rootPath"`
				AutoInject *bool  `json:"autoInject"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("label", "rootPath", "autoInject"), "wiki mount", &body); err != nil {
				return err
			}
			rootPath := filepath.Clean(strings.TrimSpace(body.RootPath))
			if rootPath == "" || rootPath == "." || !filepath.IsAbs(rootPath) {
				return coreInvalid("请填写有效的本机绝对目录路径（例如 G:\\wiki）")
			}
			info, sErr := os.Stat(rootPath)
			if sErr != nil || !info.IsDir() {
				return coreInvalid("该目录不存在或不是文件夹：" + rootPath)
			}
			label := truncateRunes(firstNonEmpty(strings.TrimSpace(body.Label), filepath.Base(rootPath), "个人 Wiki"), 48)
			autoInject := true
			if body.AutoInject != nil {
				autoInject = *body.AutoInject
			}
			id, err := randomID("wiki")
			if err != nil {
				return err
			}
			ns := "wiki-" + safeKnowledgeBaseID(id)
			now := mgmtNow()
			autoInt := 1
			if !autoInject {
				autoInt = 0
			}
			_, err = a.configStore.db.ExecContext(ctx, `
				INSERT INTO personal_wiki_mounts(id, label, root_path, namespace, doc_count, auto_inject, enabled, last_indexed_at, last_error, created_at, updated_at)
				VALUES(?, ?, ?, ?, 0, ?, 1, '', '', ?, ?)
				ON CONFLICT(root_path) DO UPDATE SET label=excluded.label, auto_inject=excluded.auto_inject, enabled=1, updated_at=excluded.updated_at`,
				id, label, rootPath, ns, autoInt, now, now)
			if err != nil {
				return err
			}
			var saved personalWikiMount
			var ai, en int
			if err := a.configStore.db.QueryRowContext(ctx,
				`SELECT id, label, root_path, namespace, doc_count, auto_inject, enabled, last_indexed_at, last_error, created_at, updated_at
				 FROM personal_wiki_mounts WHERE root_path=?`, rootPath).Scan(
				&saved.ID, &saved.Label, &saved.RootPath, &saved.Namespace, &saved.DocCount,
				&ai, &en, &saved.LastIndexedAt, &saved.LastError, &saved.CreatedAt, &saved.UpdatedAt); err != nil {
				return err
			}
			saved.AutoInject = ai == 1
			saved.Enabled = en == 1
			scanned, _, _ := a.scanPersonalWikiMount(ctx, saved)
			mgmtWriteData(w, http.StatusCreated, scanned)
			return nil
		default:
			return mgmtMethodNotAllowed()
		}

	case strings.HasPrefix(path, assetsWikiMountsPrefix):
		rest := strings.TrimPrefix(path, assetsWikiMountsPrefix)
		if strings.HasSuffix(rest, "/scan") {
			if r.Method != http.MethodPost {
				return mgmtMethodNotAllowed()
			}
			id, err := parseCorePathID(strings.TrimSuffix(rest, "/scan"))
			if err != nil {
				return err
			}
			var m personalWikiMount
			var ai, en int
			err = a.configStore.db.QueryRowContext(ctx,
				`SELECT id, label, root_path, namespace, doc_count, auto_inject, enabled, last_indexed_at, last_error, created_at, updated_at
				 FROM personal_wiki_mounts WHERE id=?`, id).Scan(
				&m.ID, &m.Label, &m.RootPath, &m.Namespace, &m.DocCount, &ai, &en, &m.LastIndexedAt, &m.LastError, &m.CreatedAt, &m.UpdatedAt)
			if errors.Is(err, sql.ErrNoRows) {
				return mgmtNotFound("wiki mount")
			}
			if err != nil {
				return err
			}
			m.AutoInject = ai == 1
			m.Enabled = en == 1
			scanned, _, sErr := a.scanPersonalWikiMount(ctx, m)
			if sErr != nil {
				return sErr
			}
			mgmtWriteData(w, http.StatusOK, scanned)
			return nil
		}
		if r.Method == http.MethodDelete {
			id, err := parseCorePathID(rest)
			if err != nil {
				return err
			}
			res, err := a.configStore.db.ExecContext(ctx, `DELETE FROM personal_wiki_mounts WHERE id=?`, id)
			if err != nil {
				return err
			}
			if _, err := mgmtDeleteResult(res, "wiki mount"); err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
			return nil
		}
		return mgmtMethodNotAllowed()

	case path == assetsOrganizePath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		pid, _ := a.primaryPersonaSummary(ctx)
		mounts, _ := a.listPersonalWikiMounts(ctx)
		totalWikiDocs := 0
		for _, m := range mounts {
			if !m.Enabled {
				continue
			}
			if _, cnt, sErr := a.scanPersonalWikiMount(ctx, m); sErr == nil {
				totalWikiDocs += cnt
			}
		}
		var dream memoryDreamReport
		if a.memory != nil && a.db != nil {
			if rep, dErr := a.runMemoryDream(ctx, pid, false); dErr == nil {
				dream = rep
			}
		}
		var syncedFiles []string
		if snap, sErr := a.syncWorkspaceMarkdown(ctx, pid); sErr == nil {
			syncedFiles = snap.SyncedFiles
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":                   true,
			"primaryPersonaId":     pid,
			"wikiMountsScanned":    len(mounts),
			"wikiDocsIndexed":      totalWikiDocs,
			"deduplicatedMemories": dream.Deduplicated,
			"expiredCleaned":       dream.ExpiredCleaned,
			"syncedFiles":          syncedFiles,
			"organizedAt":          mgmtNow(),
		})
		return nil

	case path == assetsImportHistoryPath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			Source  string `json:"source"`  // markdown | chatgpt | claude
			Title   string `json:"title"`
			Content string `json:"content"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("source", "title", "content"), "import history", &body); err != nil {
			return err
		}
		rawContent := strings.TrimSpace(body.Content)
		if rawContent == "" {
			return coreInvalid("请粘贴或上传要导入的笔记或对话内容")
		}
		if len(rawContent) > maxHistoryImportBytes {
			return coreInvalid("单次导入体积超过 2MB 上限，请分批导入")
		}
		source := strings.ToLower(firstNonEmpty(strings.TrimSpace(body.Source), "markdown"))
		docsImported, factsImported := a.ingestHistoryIntoAssets(ctx, source, strings.TrimSpace(body.Title), rawContent)
		mgmtWriteData(w, http.StatusCreated, map[string]any{
			"ok":            true,
			"source":        source,
			"docsImported":  docsImported,
			"factsImported": factsImported,
		})
		return nil

	case path == projectsKickstartPath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			Name        string `json:"name"`
			RootPath    string `json:"rootPath"`
			WikiMountID string `json:"wikiMountId"`
			ExtraRules  string `json:"extraRules"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("name", "rootPath", "wikiMountId", "extraRules"), "kickstart project", &body); err != nil {
			return err
		}
		name := truncateRunes(strings.TrimSpace(body.Name), 64)
		if name == "" {
			return coreInvalid("请填写新项目名称")
		}
		pid, pName := a.primaryPersonaSummary(ctx)
		kbID := "default"
		var inheritedRules []string
		inheritedRules = append(inheritedRules, "# "+name+" · 协作与延续规则")
		inheritedRules = append(inheritedRules, "- 统筹主 BOT："+pName+"（"+pid+"），继承个人共享事实记忆与既有知识库。")
		if strings.TrimSpace(body.WikiMountID) != "" {
			var mLabel, mNS, mRoot string
			if err := a.configStore.db.QueryRowContext(ctx,
				`SELECT label, namespace, root_path FROM personal_wiki_mounts WHERE id=?`, strings.TrimSpace(body.WikiMountID)).Scan(&mLabel, &mNS, &mRoot); err == nil {
				kbID = mNS
				inheritedRules = append(inheritedRules, "- 绑定个人 Wiki 底座："+mLabel+"（"+mRoot+"）")
			}
		} else {
			if mounts, _ := a.listPersonalWikiMounts(ctx); len(mounts) > 0 {
				kbID = mounts[0].Namespace
				inheritedRules = append(inheritedRules, "- 默认继承个人 Wiki："+mounts[0].Label+"（"+mounts[0].RootPath+"）")
			}
		}
		// Pull top 5 pinned/high-importance shared facts as warm-start context
		if facts, fErr := a.configStore.listRelationshipMemories("", "", 5); fErr == nil {
			for _, f := range facts {
				if f.PersonaID == "" && strings.TrimSpace(f.Content) != "" {
					inheritedRules = append(inheritedRules, "- 长期偏好/约束："+truncateRunes(f.Content, 120))
				}
			}
		}
		if extra := strings.TrimSpace(body.ExtraRules); extra != "" {
			inheritedRules = append(inheritedRules, "", extra)
		}
		projID, err := randomID("proj")
		if err != nil {
			return err
		}
		now := mgmtNow()
		rulesText := strings.Join(inheritedRules, "\n")
		rootPath := strings.TrimSpace(body.RootPath)
		if rootPath != "" {
			rootPath = filepath.Clean(rootPath)
		}
		sopJSON, _ := json.Marshal([]string{"从个人知识底座继承上下文", "复杂任务拆分幕后工种并行推进", "阶段产出整理回写 Wiki"})
		_, err = a.configStore.db.ExecContext(ctx, `
			INSERT INTO workspace_projects(id, name, root_path, knowledge_base_id, rules_markdown, rules_revision, sop_json, default_steward_persona_id, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, 1, ?, ?, ?, ?)`,
			projID, name, rootPath, kbID, rulesText, string(sopJSON), pid, now, now)
		if err != nil {
			return err
		}
		created, _, _ := a.getWorkspaceProject(ctx, projID)
		mgmtWriteData(w, http.StatusCreated, created)
		return nil

	case path == companionPrimaryPath:
		switch r.Method {
		case http.MethodGet:
			pid, name := a.primaryPersonaSummary(ctx)
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"primaryPersonaId":   pid,
				"primaryPersonaName": name,
			})
			return nil
		case http.MethodPut:
			var body struct {
				PersonaID string `json:"personaId"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("personaId"), "promote primary persona", &body); err != nil {
				return err
			}
			targetID := strings.TrimSpace(body.PersonaID)
			if targetID == "" {
				return coreInvalid("personaId 不能为空")
			}
			var pName string
			if err := a.configStore.db.QueryRowContext(ctx, `SELECT name FROM personas WHERE id = ?`, targetID).Scan(&pName); err != nil {
				return mgmtNotFound("persona")
			}
			if _, err := a.configStore.db.ExecContext(ctx, `UPDATE runtime_config SET active_persona_id = ? WHERE id = 1`, targetID); err != nil {
				return err
			}
			_, _ = a.configStore.db.ExecContext(ctx, `UPDATE personas SET foreground_active = 1 WHERE id = ?`, targetID)
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":                 true,
				"primaryPersonaId":   targetID,
				"primaryPersonaName": pName,
				"promotedAt":         mgmtNow(),
			})
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}
	return mgmtNotFound("assets route")
}

func (a *AgentRuntime) ingestHistoryIntoAssets(ctx context.Context, source, title, raw string) (int, int) {
	now := mgmtNow()
	ns := "personal-history"
	_, _ = a.configStore.db.ExecContext(ctx, `
		INSERT INTO knowledge_bases(id, name, description, layer, owner_kind, owner_id, namespace, enabled, auto_include, priority, created_at, updated_at)
		VALUES('kb-personal-history', '历史积累与导入笔记', '用户从 Markdown / ChatGPT / Claude 导入的长期资产', 'domain', '', '', ?, 1, 1, 40, ?, ?)
		ON CONFLICT(namespace) DO UPDATE SET enabled=1, auto_include=1, updated_at=excluded.updated_at`,
		ns, now, now)

	type importDoc struct {
		Title   string
		Content string
	}
	var docs []importDoc

	if source == "chatgpt" || source == "claude" {
		var arr []map[string]any
		if json.Unmarshal([]byte(raw), &arr) == nil && len(arr) > 0 {
			for i, conv := range arr {
				if i >= 20 {
					break
				}
				cTitle := truncateRunes(firstNonEmpty(strFromAny(conv["title"]), strFromAny(conv["name"]), fmt.Sprintf("导入对话 #%d", i+1)), 80)
				var lines []string
				// ChatGPT mapping format
				if mapping, ok := conv["mapping"].(map[string]any); ok {
					for _, node := range mapping {
						nm, _ := node.(map[string]any)
						msg, _ := nm["message"].(map[string]any)
						if msg == nil {
							continue
						}
						contentObj, _ := msg["content"].(map[string]any)
						if parts, ok := contentObj["parts"].([]any); ok {
							for _, part := range parts {
								if s, ok := part.(string); ok && strings.TrimSpace(s) != "" {
									lines = append(lines, truncateRunes(strings.TrimSpace(s), 280))
								}
							}
						}
					}
				}
				// Claude chat_messages format
				if msgs, ok := conv["chat_messages"].([]any); ok {
					for _, item := range msgs {
						mm, _ := item.(map[string]any)
						if txt := strings.TrimSpace(strFromAny(mm["text"])); txt != "" {
							lines = append(lines, truncateRunes(txt, 280))
						}
					}
				}
				if len(lines) > 0 {
					docs = append(docs, importDoc{
						Title:   cTitle,
						Content: truncateRunes(strings.Join(lines, "\n"), 3600),
					})
				}
			}
		}
	}
	if len(docs) == 0 {
		// Markdown or plain text fallback
		docs = append(docs, importDoc{
			Title:   firstNonEmpty(title, extractMarkdownTitle(raw, "导入的个人笔记")),
			Content: truncateRunes(raw, 4000),
		})
	}

	docsImported := 0
	factsImported := 0
	for _, d := range docs {
		_, sanitized, _ := textguard.SanitizeCommandReceipt("", d.Content, 12000)
		sanitized = strings.TrimSpace(sanitized)
		if sanitized == "" {
			continue
		}
		h := sha256.Sum256([]byte(source + "\n" + d.Title + "\n" + sanitized))
		hashHex := hex.EncodeToString(h[:])
		docID := "hdoc_" + hashHex[:16]
		metaJSON, _ := json.Marshal(map[string]any{"source": source, "importedAt": now})
		if _, err := a.configStore.db.ExecContext(ctx, `
			INSERT INTO knowledge_documents(id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(namespace, content_hash) DO UPDATE SET title=excluded.title, updated_at=excluded.updated_at`,
			docID, ns, d.Title, "import://"+source+"/"+hashHex[:10], sanitized, hashHex, string(metaJSON), now, now); err == nil {
			docsImported++
		}
		// Crystallize top summary as a shared factual memory (persona_id = '') so Main BOT & secondary personas share it.
		if factsImported < 5 {
			if _, mErr := a.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
				PersonaID:  "", // global shared fact layer
				Category:   "preference",
				Title:      truncateRunes(d.Title, 48),
				Content:    truncateRunes(sanitized, 260),
				Importance: 4,
			}); mErr == nil {
				factsImported++
			}
		}
	}
	return docsImported, factsImported
}

var _ = time.Now
