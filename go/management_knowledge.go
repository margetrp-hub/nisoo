package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

type mgmtCapability struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

var mgmtCapabilityCatalog = []mgmtCapability{
	{ID: "chat", Label: "Chat", Description: "General conversational completion"},
	{ID: "reasoning", Label: "Reasoning", Description: "Multi-step analysis and planning"},
	{ID: "vision", Label: "Vision", Description: "Understand image inputs"},
	{ID: "tool_calling", Label: "Tool calling", Description: "Emit structured tool calls"},
	{ID: "json_output", Label: "JSON output", Description: "Reliable structured JSON output"},
	{ID: "long_context", Label: "Long context", Description: "Handle extended context windows"},
	{ID: "web_search", Label: "Web search", Description: "Search current web information"},
	{ID: "image_generation", Label: "Image generation", Description: "Generate images"},
	{ID: "video_generation", Label: "Video generation", Description: "Generate videos"},
	{ID: "embedding", Label: "Embedding", Description: "Create semantic embeddings"},
	{ID: "document_reading", Label: "Document reading", Description: "Read Word, PowerPoint, Excel and text attachments"},
	{ID: "rerank", Label: "Rerank", Description: "Rerank retrieved passages by relevance"},
	{ID: "code", Label: "Code", Description: "Code-oriented reasoning and generation"},
}

func (s *coreConfigStore) handleManagementCapabilities(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	profiles, err := s.mgmtLaneProfilesContext(r.Context())
	if err != nil {
		return err
	}
	lanes := make(map[string]any, len(profiles))
	for _, profile := range profiles {
		lanes[profile.Lane] = map[string]any{
			"required": profile.RequiredCapabilities, "preferred": profile.PreferredCapabilities,
		}
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"capabilities": mgmtCapabilityCatalog, "lanes": lanes,
	})
	return nil
}

type mgmtKnowledgeDocument struct {
	ID          string         `json:"id"`
	Namespace   string         `json:"namespace"`
	Title       string         `json:"title"`
	SourceURI   string         `json:"sourceUri"`
	ContentHash string         `json:"contentHash"`
	Metadata    map[string]any `json:"metadata"`
	CreatedAt   string         `json:"createdAt"`
	UpdatedAt   string         `json:"updatedAt"`
	Content     *string        `json:"content,omitempty"`
}

func mgmtJSONObject(raw string) map[string]any {
	value := map[string]any{}
	if json.Unmarshal([]byte(raw), &value) != nil || value == nil {
		return map[string]any{}
	}
	return value
}

func scanMgmtKnowledge(scanner interface{ Scan(...any) error }, includeContent bool) (mgmtKnowledgeDocument, error) {
	var value mgmtKnowledgeDocument
	var content, metadataJSON string
	err := scanner.Scan(
		&value.ID, &value.Namespace, &value.Title, &value.SourceURI, &content,
		&value.ContentHash, &metadataJSON, &value.CreatedAt, &value.UpdatedAt,
	)
	if err != nil {
		return value, err
	}
	value.Metadata = mgmtJSONObject(metadataJSON)
	if includeContent {
		value.Content = &content
	}
	return value, nil
}

func scanMgmtKnowledgeList(scanner interface{ Scan(...any) error }) (mgmtKnowledgeDocument, error) {
	var value mgmtKnowledgeDocument
	var metadataJSON string
	err := scanner.Scan(
		&value.ID, &value.Namespace, &value.Title, &value.SourceURI,
		&value.ContentHash, &metadataJSON, &value.CreatedAt, &value.UpdatedAt,
	)
	if err != nil {
		return value, err
	}
	value.Metadata = mgmtJSONObject(metadataJSON)
	return value, nil
}

const mgmtKnowledgeSelect = `
	SELECT id, namespace, title, source_uri, content, content_hash, metadata_json,
		created_at, updated_at FROM knowledge_documents`

const mgmtKnowledgeListSelect = `
	SELECT id, namespace, title, source_uri, content_hash, metadata_json,
		created_at, updated_at FROM knowledge_documents`

func (s *coreConfigStore) mgmtKnowledge(namespace, id string) (mgmtKnowledgeDocument, bool, error) {
	return s.mgmtKnowledgeContext(context.Background(), namespace, id)
}

func (s *coreConfigStore) mgmtKnowledgeContext(ctx context.Context, namespace, id string) (mgmtKnowledgeDocument, bool, error) {
	value, err := scanMgmtKnowledge(s.readOrPrimaryDB().QueryRowContext(ctx,
		mgmtKnowledgeSelect+" WHERE namespace = ? AND id = ?", namespace, id,
	), true)
	if errors.Is(err, sql.ErrNoRows) {
		return value, false, nil
	}
	return value, err == nil, err
}

func (s *coreConfigStore) mgmtKnowledgeList(namespace string, limit, offset int) (map[string]any, error) {
	return s.mgmtKnowledgeListContext(context.Background(), namespace, limit, offset)
}

func (s *coreConfigStore) mgmtKnowledgeListContext(ctx context.Context, namespace string, limit, offset int) (map[string]any, error) {
	var total int64
	if err := s.readOrPrimaryDB().QueryRowContext(ctx,
		"SELECT count(*) FROM knowledge_documents WHERE namespace = ?", namespace,
	).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := s.readOrPrimaryDB().QueryContext(ctx, mgmtKnowledgeListSelect+`
		WHERE namespace = ? ORDER BY updated_at DESC, id LIMIT ? OFFSET ?
	`, namespace, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []mgmtKnowledgeDocument{}
	for rows.Next() {
		value, scanErr := scanMgmtKnowledgeList(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, value)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return map[string]any{"items": items, "total": total, "limit": limit, "offset": offset}, nil
}

type mgmtKnowledgePayload struct {
	ID        *string         `json:"id"`
	Namespace *string         `json:"namespace"`
	Title     *string         `json:"title"`
	SourceURI *string         `json:"sourceUri"`
	Content   *string         `json:"content"`
	Metadata  *map[string]any `json:"metadata"`
}

type mgmtKnowledgeValues struct {
	Title, SourceURI, Content, ContentHash string
	Metadata                               map[string]any
}

var (
	mgmtKnowledgeCreateFields  = coreFieldSet("id", "namespace", "title", "sourceUri", "content", "metadata")
	mgmtKnowledgeUpdateFields  = coreFieldSet("title", "sourceUri", "content", "metadata")
	mgmtKnowledgePreviewFields = coreFieldSet("namespace", "query", "limit")
)

func mgmtKnowledgePayloadValues(input mgmtKnowledgePayload, current *mgmtKnowledgeDocument) (mgmtKnowledgeValues, error) {
	value := mgmtKnowledgeValues{Metadata: map[string]any{}}
	if current != nil {
		value.Title = current.Title
		value.SourceURI = current.SourceURI
		value.Content = *current.Content
		value.Metadata = current.Metadata
	}
	var err error
	if input.Title != nil {
		value.Title, err = normalizeCoreText(*input.Title, "title", 500, true)
		if err != nil {
			return value, err
		}
	} else if current == nil {
		return value, coreInvalid("title is required")
	}
	if input.SourceURI != nil {
		value.SourceURI, err = normalizeCoreText(*input.SourceURI, "sourceUri", 2000, false)
		if err != nil {
			return value, err
		}
	}
	if input.Content != nil {
		value.Content, err = normalizeCoreText(*input.Content, "content", 1000000, true)
		if err != nil {
			return value, err
		}
	} else if current == nil {
		return value, coreInvalid("content is required")
	}
	if input.Metadata != nil {
		if *input.Metadata == nil {
			return value, coreInvalid("metadata must be an object")
		}
		value.Metadata = *input.Metadata
	}
	metadataJSON, err := json.Marshal(value.Metadata)
	if err != nil {
		return value, coreInvalid("metadata must be an object")
	}
	if len(metadataJSON) > 64*1024 {
		return value, coreInvalid("metadata is too large")
	}
	hash := sha256.Sum256([]byte(value.Content))
	value.ContentHash = hex.EncodeToString(hash[:])
	return value, nil
}

func (s *coreConfigStore) mgmtCreateKnowledge(r *http.Request) (mgmtKnowledgeDocument, error) {
	var input mgmtKnowledgePayload
	_, err := decodeCoreObject(r, mgmtKnowledgeCreateFields, "knowledge document", &input)
	if err != nil {
		return mgmtKnowledgeDocument{}, err
	}
	id := ""
	if input.ID == nil {
		id, err = newCoreUUID()
	} else {
		id, err = normalizeCoreText(*input.ID, "id", 120, true)
	}
	if err != nil {
		return mgmtKnowledgeDocument{}, err
	}
	namespace := ""
	if input.Namespace != nil {
		namespace = *input.Namespace
	}
	if namespace, err = normalizeCoreNamespace(namespace); err != nil {
		return mgmtKnowledgeDocument{}, err
	}
	if err = s.ensureKnowledgeBaseNamespace(namespace); err != nil {
		return mgmtKnowledgeDocument{}, err
	}
	value, err := mgmtKnowledgePayloadValues(input, nil)
	if err != nil {
		return mgmtKnowledgeDocument{}, err
	}
	var exists int
	if queryErr := s.db.QueryRow("SELECT 1 FROM knowledge_documents WHERE id = ?", id).Scan(&exists); queryErr == nil {
		return mgmtKnowledgeDocument{}, coreInvalid("knowledge document id already exists")
	} else if !errors.Is(queryErr, sql.ErrNoRows) {
		return mgmtKnowledgeDocument{}, queryErr
	}
	if queryErr := s.db.QueryRow(`
		SELECT 1 FROM knowledge_documents WHERE namespace = ? AND content_hash = ?
	`, namespace, value.ContentHash).Scan(&exists); queryErr == nil {
		return mgmtKnowledgeDocument{}, coreInvalid("knowledge document content already exists in namespace")
	} else if !errors.Is(queryErr, sql.ErrNoRows) {
		return mgmtKnowledgeDocument{}, queryErr
	}
	now := mgmtNow()
	_, err = s.db.Exec(`
		INSERT INTO knowledge_documents (
			id, namespace, title, source_uri, content, content_hash, metadata_json,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, id, namespace, value.Title, value.SourceURI, value.Content, value.ContentHash,
		mgmtJSON(value.Metadata), now, now)
	if err != nil {
		return mgmtKnowledgeDocument{}, mgmtConstraintError(err, "knowledge document id or content already exists")
	}
	created, _, err := s.mgmtKnowledge(namespace, id)
	return created, err
}

func (s *coreConfigStore) mgmtUpdateKnowledge(r *http.Request, namespace, id string) (mgmtKnowledgeDocument, bool, error) {
	current, found, err := s.mgmtKnowledge(namespace, id)
	if err != nil || !found {
		return current, found, err
	}
	var input mgmtKnowledgePayload
	_, err = decodeCoreObject(r, mgmtKnowledgeUpdateFields, "knowledge document", &input)
	if err != nil {
		return current, true, err
	}
	value, err := mgmtKnowledgePayloadValues(input, &current)
	if err != nil {
		return current, true, err
	}
	var duplicateID string
	err = s.db.QueryRow(`
		SELECT id FROM knowledge_documents
		WHERE namespace = ? AND content_hash = ? AND id <> ?
	`, namespace, value.ContentHash, id).Scan(&duplicateID)
	if err == nil {
		return current, true, coreInvalid("knowledge document content already exists in namespace")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return current, true, err
	}
	_, err = s.db.Exec(`
		UPDATE knowledge_documents SET title = ?, source_uri = ?, content = ?,
			content_hash = ?, metadata_json = ?, updated_at = ?
		WHERE namespace = ? AND id = ?
	`, value.Title, value.SourceURI, value.Content, value.ContentHash,
		mgmtJSON(value.Metadata), mgmtNow(), namespace, id)
	if err != nil {
		return current, true, mgmtConstraintError(err, "knowledge document content already exists in namespace")
	}
	updated, _, err := s.mgmtKnowledge(namespace, id)
	return updated, true, err
}

type mgmtKnowledgeHit struct {
	ID        string         `json:"id"`
	Namespace string         `json:"namespace"`
	Title     string         `json:"title"`
	SourceURI string         `json:"sourceUri"`
	Snippet   string         `json:"snippet"`
	Rank      *float64       `json:"rank"`
	Metadata  map[string]any `json:"metadata"`
}

type mgmtKnowledgePreviewPayload struct {
	Namespace *string `json:"namespace"`
	Query     *string `json:"query"`
	Limit     *int    `json:"limit"`
}

func (s *coreConfigStore) mgmtPreviewKnowledge(r *http.Request) (map[string]any, error) {
	var input mgmtKnowledgePreviewPayload
	_, err := decodeCoreObject(r, mgmtKnowledgePreviewFields, "knowledge preview", &input)
	if err != nil {
		return nil, err
	}
	namespace := ""
	if input.Namespace != nil {
		namespace = *input.Namespace
	}
	if namespace, err = normalizeCoreNamespace(namespace); err != nil {
		return nil, err
	}
	if input.Query == nil {
		return nil, coreInvalid("query is required")
	}
	query, err := normalizeCoreText(*input.Query, "query", 500, true)
	if err != nil {
		return nil, err
	}
	limit := 5
	if input.Limit != nil {
		limit = *input.Limit
	}
	if limit < 1 || limit > 50 {
		return nil, coreInvalid("limit must be between 1 and 50")
	}
	items, err := s.mgmtSearchKnowledge(namespace, query, limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"namespace": namespace, "query": query, "items": items}, nil
}

func (s *coreConfigStore) mgmtSearchKnowledge(namespace, query string, limit int) ([]mgmtKnowledgeHit, error) {
	hits, err := s.searchHybridKnowledge(namespace, query, limit)
	if err != nil {
		return nil, err
	}
	items := make([]mgmtKnowledgeHit, 0, len(hits))
	for _, hit := range hits {
		items = append(items, mgmtKnowledgeHit{
			ID: hit.ID, Namespace: hit.Namespace, Title: hit.Title, SourceURI: hit.SourceURI,
			Snippet: hit.Snippet, Rank: hit.Rank, Metadata: hit.Metadata,
		})
	}
	return items, nil
}

func (s *coreConfigStore) handleManagementKnowledge(w http.ResponseWriter, r *http.Request, path string) error {
	if path == "/api/v1/knowledge/search-preview" {
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		value, err := s.mgmtPreviewKnowledge(r)
		if err == nil {
			mgmtWriteData(w, http.StatusOK, value)
		}
		return err
	}
	if path == "/api/v1/knowledge/documents" {
		switch r.Method {
		case http.MethodGet:
			namespace, err := normalizeCoreNamespace(r.URL.Query().Get("namespace"))
			if err != nil {
				return err
			}
			limit, offset, err := parseCorePage(r.URL.Query())
			if err != nil {
				return err
			}
			value, err := s.mgmtKnowledgeListContext(r.Context(), namespace, limit, offset)
			if err == nil {
				mgmtWriteData(w, http.StatusOK, value)
			}
			return err
		case http.MethodPost:
			value, err := s.mgmtCreateKnowledge(r)
			if err == nil {
				mgmtWriteData(w, http.StatusCreated, value)
			}
			return err
		default:
			return mgmtMethodNotAllowed()
		}
	}
	id, err := mgmtPathID(path, "/api/v1/knowledge/documents/")
	if err != nil {
		return err
	}
	id, err = normalizeCoreText(id, "id", 120, true)
	if err != nil {
		return err
	}
	namespace, err := normalizeCoreNamespace(r.URL.Query().Get("namespace"))
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodGet:
		value, found, err := s.mgmtKnowledgeContext(r.Context(), namespace, id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("knowledge document")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodPut:
		value, found, err := s.mgmtUpdateKnowledge(r, namespace, id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("knowledge document")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodDelete:
		result, err := s.db.Exec("DELETE FROM knowledge_documents WHERE namespace = ? AND id = ?", namespace, id)
		if err != nil {
			return err
		}
		if _, err = mgmtDeleteResult(result, "knowledge document"); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}

type mgmtAdminDirective struct {
	ID                 string `json:"id"`
	Content            string `json:"content"`
	Enabled            bool   `json:"enabled"`
	CreatedByAuthority string `json:"createdByAuthority"`
	CreatedAt          string `json:"createdAt"`
	UpdatedAt          string `json:"updatedAt"`
}

func scanMgmtDirective(scanner interface{ Scan(...any) error }) (mgmtAdminDirective, error) {
	var value mgmtAdminDirective
	var enabled int
	err := scanner.Scan(
		&value.ID, &value.Content, &enabled, &value.CreatedByAuthority,
		&value.CreatedAt, &value.UpdatedAt,
	)
	value.Enabled = enabled == 1
	return value, err
}

func (s *coreConfigStore) mgmtDirective(id string) (mgmtAdminDirective, bool, error) {
	return s.mgmtDirectiveContext(context.Background(), id)
}

func (s *coreConfigStore) mgmtDirectiveContext(ctx context.Context, id string) (mgmtAdminDirective, bool, error) {
	value, err := scanMgmtDirective(s.readOrPrimaryDB().QueryRowContext(ctx, `
		SELECT id, content, enabled, created_by_authority, created_at, updated_at
		FROM admin_directives WHERE id = ?
	`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return value, false, nil
	}
	return value, err == nil, err
}

func (s *coreConfigStore) mgmtDirectiveList(limit, offset int) (map[string]any, error) {
	return s.mgmtDirectiveListContext(context.Background(), limit, offset)
}

func (s *coreConfigStore) mgmtDirectiveListContext(ctx context.Context, limit, offset int) (map[string]any, error) {
	var total int64
	if err := s.readOrPrimaryDB().QueryRowContext(ctx, "SELECT count(*) FROM admin_directives").Scan(&total); err != nil {
		return nil, err
	}
	rows, err := s.readOrPrimaryDB().QueryContext(ctx, `
		SELECT id, content, enabled, created_by_authority, created_at, updated_at
		FROM admin_directives ORDER BY created_at, id LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []mgmtAdminDirective{}
	for rows.Next() {
		value, scanErr := scanMgmtDirective(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, value)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return map[string]any{"items": items, "total": total, "limit": limit, "offset": offset}, nil
}

type mgmtDirectivePayload struct {
	ID      *string `json:"id"`
	Content *string `json:"content"`
	Enabled *bool   `json:"enabled"`
}

var (
	mgmtDirectiveCreateFields = coreFieldSet("id", "content", "enabled")
	mgmtDirectiveUpdateFields = coreFieldSet("content", "enabled")
)

func (s *coreConfigStore) mgmtCreateDirective(r *http.Request) (mgmtAdminDirective, error) {
	var input mgmtDirectivePayload
	fields, err := decodeCoreObject(r, mgmtDirectiveCreateFields, "administrator directive", &input)
	if err != nil {
		return mgmtAdminDirective{}, err
	}
	if raw, ok := fields["content"]; !ok || strings.TrimSpace(string(raw)) == "null" || input.Content == nil {
		return mgmtAdminDirective{}, coreInvalid("content is required")
	}
	id := ""
	if input.ID == nil {
		id, err = newCoreUUID()
	} else {
		id, err = normalizeCoreText(*input.ID, "id", 120, true)
	}
	if err != nil {
		return mgmtAdminDirective{}, err
	}
	content, err := normalizeCoreText(*input.Content, "content", 20000, true)
	if err != nil {
		return mgmtAdminDirective{}, err
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	now := mgmtNow()
	_, err = s.db.Exec(`
		INSERT INTO admin_directives (
			id, content, enabled, created_by_authority, created_at, updated_at
		) VALUES (?, ?, ?, 'admin', ?, ?)
	`, id, content, boolInt(enabled), now, now)
	if err != nil {
		return mgmtAdminDirective{}, mgmtConstraintError(err, "administrator directive id already exists")
	}
	value, _, err := s.mgmtDirective(id)
	return value, err
}

func (s *coreConfigStore) mgmtUpdateDirective(r *http.Request, id string) (mgmtAdminDirective, bool, error) {
	current, found, err := s.mgmtDirective(id)
	if err != nil || !found {
		return current, found, err
	}
	var input mgmtDirectivePayload
	fields, err := decodeCoreObject(r, mgmtDirectiveUpdateFields, "administrator directive", &input)
	if err != nil {
		return current, true, err
	}
	content := current.Content
	if raw, ok := fields["content"]; ok {
		if strings.TrimSpace(string(raw)) == "null" || input.Content == nil {
			return current, true, coreInvalid("content is required")
		}
		content, err = normalizeCoreText(*input.Content, "content", 20000, true)
		if err != nil {
			return current, true, err
		}
	}
	enabled := current.Enabled
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	_, err = s.db.Exec(`
		UPDATE admin_directives SET content = ?, enabled = ?, updated_at = ? WHERE id = ?
	`, content, boolInt(enabled), mgmtNow(), id)
	if err != nil {
		return current, true, err
	}
	value, _, err := s.mgmtDirective(id)
	return value, true, err
}

func (s *coreConfigStore) handleManagementDirectives(w http.ResponseWriter, r *http.Request, path string) error {
	if path == "/api/v1/runtime/directives" {
		switch r.Method {
		case http.MethodGet:
			limit, offset, err := parseCorePage(r.URL.Query())
			if err != nil {
				return err
			}
			value, err := s.mgmtDirectiveListContext(r.Context(), limit, offset)
			if err == nil {
				mgmtWriteData(w, http.StatusOK, value)
			}
			return err
		case http.MethodPost:
			value, err := s.mgmtCreateDirective(r)
			if err == nil {
				mgmtWriteData(w, http.StatusCreated, value)
			}
			return err
		default:
			return mgmtMethodNotAllowed()
		}
	}
	id, err := mgmtPathID(path, "/api/v1/runtime/directives/")
	if err != nil {
		return err
	}
	id, err = normalizeCoreText(id, "id", 120, true)
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodGet:
		value, found, err := s.mgmtDirectiveContext(r.Context(), id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("administrator directive")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodPut:
		value, found, err := s.mgmtUpdateDirective(r, id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("administrator directive")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodDelete:
		result, err := s.db.Exec("DELETE FROM admin_directives WHERE id = ?", id)
		if err != nil {
			return err
		}
		if _, err = mgmtDeleteResult(result, "administrator directive"); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}

type mgmtKnowledgeCandidate struct {
	ID         string   `json:"id"`
	Status     string   `json:"status"`
	Title      string   `json:"title"`
	Content    string   `json:"content"`
	SourceURI  string   `json:"sourceUri"`
	Tags       []string `json:"tags"`
	CreatedAt  string   `json:"createdAt"`
	ReviewedAt *string  `json:"reviewedAt"`
}

func scanMgmtCandidate(scanner interface{ Scan(...any) error }) (mgmtKnowledgeCandidate, error) {
	var value mgmtKnowledgeCandidate
	var tagsJSON string
	var reviewedAt sql.NullString
	err := scanner.Scan(
		&value.ID, &value.Status, &value.Title, &value.Content, &value.SourceURI,
		&tagsJSON, &value.CreatedAt, &reviewedAt,
	)
	if err != nil {
		return value, err
	}
	value.Tags = decodeJSONStringList(tagsJSON)
	if value.Tags == nil {
		value.Tags = []string{}
	}
	if reviewedAt.Valid {
		value.ReviewedAt = &reviewedAt.String
	}
	return value, nil
}

func (s *coreConfigStore) mgmtCandidate(id string) (mgmtKnowledgeCandidate, bool, error) {
	return s.mgmtCandidateContext(context.Background(), id)
}

func (s *coreConfigStore) mgmtCandidateContext(ctx context.Context, id string) (mgmtKnowledgeCandidate, bool, error) {
	value, err := scanMgmtCandidate(s.readOrPrimaryDB().QueryRowContext(ctx, `
		SELECT id, status, title, content, source_uri, tags_json, created_at, reviewed_at
		FROM knowledge_candidates WHERE id = ?
	`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return value, false, nil
	}
	return value, err == nil, err
}

func (s *coreConfigStore) mgmtCandidateList(status string, limit, offset int) (map[string]any, error) {
	return s.mgmtCandidateListContext(context.Background(), status, limit, offset)
}

func (s *coreConfigStore) mgmtCandidateListContext(ctx context.Context, status string, limit, offset int) (map[string]any, error) {
	where := ""
	parameters := []any{}
	if status != "" {
		where = " WHERE status = ?"
		parameters = append(parameters, status)
	}
	var total int64
	if err := s.readOrPrimaryDB().QueryRowContext(ctx, "SELECT count(*) FROM knowledge_candidates"+where, parameters...).Scan(&total); err != nil {
		return nil, err
	}
	parameters = append(parameters, limit, offset)
	rows, err := s.readOrPrimaryDB().QueryContext(ctx, `
		SELECT id, status, title, content, source_uri, tags_json, created_at, reviewed_at
		FROM knowledge_candidates`+where+` ORDER BY created_at DESC, id LIMIT ? OFFSET ?
	`, parameters...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []mgmtKnowledgeCandidate{}
	for rows.Next() {
		value, scanErr := scanMgmtCandidate(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, value)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return map[string]any{"items": items, "total": total, "limit": limit, "offset": offset}, nil
}

type mgmtCandidatePayload struct {
	ID        *string   `json:"id"`
	Title     *string   `json:"title"`
	Content   *string   `json:"content"`
	SourceURI *string   `json:"sourceUri"`
	Tags      *[]string `json:"tags"`
}

var (
	mgmtCandidateCreateFields = coreFieldSet("id", "title", "content", "sourceUri", "tags")
	mgmtCandidateUpdateFields = coreFieldSet("title", "content", "sourceUri", "tags")
	mgmtCandidateReviewFields = coreFieldSet("decision", "knowledgeNamespace", "authority")
)

func (s *coreConfigStore) mgmtCreateCandidate(r *http.Request) (mgmtKnowledgeCandidate, error) {
	var input mgmtCandidatePayload
	fields, err := decodeCoreObject(r, mgmtCandidateCreateFields, "knowledge candidate", &input)
	if err != nil {
		return mgmtKnowledgeCandidate{}, err
	}
	if raw, ok := fields["title"]; !ok || strings.TrimSpace(string(raw)) == "null" || input.Title == nil {
		return mgmtKnowledgeCandidate{}, coreInvalid("title is required")
	}
	if raw, ok := fields["content"]; !ok || strings.TrimSpace(string(raw)) == "null" || input.Content == nil {
		return mgmtKnowledgeCandidate{}, coreInvalid("content is required")
	}
	id := ""
	if input.ID == nil {
		id, err = newCoreUUID()
	} else {
		id, err = normalizeCoreText(*input.ID, "id", 110, true)
	}
	if err != nil {
		return mgmtKnowledgeCandidate{}, err
	}
	title, err := normalizeCoreText(*input.Title, "title", 500, true)
	if err != nil {
		return mgmtKnowledgeCandidate{}, err
	}
	content, err := normalizeCoreText(*input.Content, "content", 1000000, true)
	if err != nil {
		return mgmtKnowledgeCandidate{}, err
	}
	sourceURI := ""
	if input.SourceURI != nil {
		sourceURI, err = normalizeCoreText(*input.SourceURI, "sourceUri", 2000, false)
		if err != nil {
			return mgmtKnowledgeCandidate{}, err
		}
	}
	tags := []string{}
	if input.Tags != nil {
		tags, err = normalizeCoreStrings(*input.Tags, "tags", 64, 100)
		if err != nil {
			return mgmtKnowledgeCandidate{}, err
		}
	}
	now := mgmtNow()
	_, err = s.db.Exec(`
		INSERT INTO knowledge_candidates (
			id, status, title, content, source_uri, tags_json, created_at, reviewed_at
		) VALUES (?, 'pending', ?, ?, ?, ?, ?, NULL)
	`, id, title, content, sourceURI, mgmtJSON(tags), now)
	if err != nil {
		return mgmtKnowledgeCandidate{}, mgmtConstraintError(err, "knowledge candidate id already exists")
	}
	value, _, err := s.mgmtCandidate(id)
	return value, err
}

func (s *coreConfigStore) mgmtUpdateCandidate(r *http.Request, id string) (mgmtKnowledgeCandidate, bool, error) {
	current, found, err := s.mgmtCandidate(id)
	if err != nil || !found {
		return current, found, err
	}
	if current.Status != "pending" {
		return current, true, coreInvalid("reviewed knowledge candidate cannot be edited")
	}
	var input mgmtCandidatePayload
	fields, err := decodeCoreObject(r, mgmtCandidateUpdateFields, "knowledge candidate", &input)
	if err != nil {
		return current, true, err
	}
	title, content, sourceURI, tags := current.Title, current.Content, current.SourceURI, current.Tags
	if raw, ok := fields["title"]; ok {
		if strings.TrimSpace(string(raw)) == "null" || input.Title == nil {
			return current, true, coreInvalid("title is required")
		}
		title, err = normalizeCoreText(*input.Title, "title", 500, true)
		if err != nil {
			return current, true, err
		}
	}
	if raw, ok := fields["content"]; ok {
		if strings.TrimSpace(string(raw)) == "null" || input.Content == nil {
			return current, true, coreInvalid("content is required")
		}
		content, err = normalizeCoreText(*input.Content, "content", 1000000, true)
		if err != nil {
			return current, true, err
		}
	}
	if raw, ok := fields["sourceUri"]; ok {
		if strings.TrimSpace(string(raw)) == "null" {
			sourceURI = ""
		} else if input.SourceURI != nil {
			sourceURI, err = normalizeCoreText(*input.SourceURI, "sourceUri", 2000, false)
			if err != nil {
				return current, true, err
			}
		}
	}
	if raw, ok := fields["tags"]; ok {
		if strings.TrimSpace(string(raw)) == "null" {
			tags = []string{}
		} else if input.Tags != nil {
			tags, err = normalizeCoreStrings(*input.Tags, "tags", 64, 100)
			if err != nil {
				return current, true, err
			}
		}
	}
	_, err = s.db.Exec(`
		UPDATE knowledge_candidates SET title = ?, content = ?, source_uri = ?, tags_json = ?
		WHERE id = ?
	`, title, content, sourceURI, mgmtJSON(tags), id)
	if err != nil {
		return current, true, err
	}
	value, _, err := s.mgmtCandidate(id)
	return value, true, err
}

type mgmtCandidateReviewPayload struct {
	Decision           string  `json:"decision"`
	KnowledgeNamespace *string `json:"knowledgeNamespace"`
	Authority          string  `json:"authority"`
}

type mgmtCandidateReviewResult struct {
	Candidate         mgmtKnowledgeCandidate `json:"candidate"`
	PublishedDocument *mgmtKnowledgeDocument `json:"publishedDocument"`
}

func (s *coreConfigStore) mgmtReviewCandidate(r *http.Request, id string) (mgmtCandidateReviewResult, bool, error) {
	var input mgmtCandidateReviewPayload
	_, err := decodeCoreObject(r, mgmtCandidateReviewFields, "knowledge candidate review", &input)
	if err != nil {
		return mgmtCandidateReviewResult{}, true, err
	}
	if input.Authority != "admin" {
		return mgmtCandidateReviewResult{}, true, coreInvalid("administrator authority is required to review knowledge")
	}
	decision, err := normalizeCoreText(input.Decision, "decision", 20, true)
	if err != nil {
		return mgmtCandidateReviewResult{}, true, err
	}
	if decision != "approved" && decision != "rejected" {
		return mgmtCandidateReviewResult{}, true, coreInvalid("knowledge candidate decision must be approved or rejected")
	}
	namespace := ""
	if input.KnowledgeNamespace != nil {
		namespace = *input.KnowledgeNamespace
	} else if err = s.readOrPrimaryDB().QueryRowContext(r.Context(), "SELECT knowledge_namespace FROM runtime_config WHERE id = 1").Scan(&namespace); err != nil {
		return mgmtCandidateReviewResult{}, true, err
	}
	if namespace, err = normalizeCoreNamespace(namespace); err != nil {
		return mgmtCandidateReviewResult{}, true, err
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		return mgmtCandidateReviewResult{}, true, err
	}
	defer tx.Rollback()
	current, err := scanMgmtCandidate(tx.QueryRow(`
		SELECT id, status, title, content, source_uri, tags_json, created_at, reviewed_at
		FROM knowledge_candidates WHERE id = ?
	`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return mgmtCandidateReviewResult{}, false, nil
	}
	if err != nil {
		return mgmtCandidateReviewResult{}, true, err
	}
	if current.Status != "pending" {
		return mgmtCandidateReviewResult{}, true, coreInvalid("knowledge candidate has already been reviewed")
	}
	reviewedAt := mgmtNow()
	var published *mgmtKnowledgeDocument
	if decision == "approved" {
		if err = syncKnowledgeBaseNamespace(tx, namespace); err != nil {
			return mgmtCandidateReviewResult{}, true, err
		}
		contentHash := sha256.Sum256([]byte(current.Content))
		document := mgmtKnowledgeDocument{
			ID: "candidate-" + current.ID, Namespace: namespace, Title: current.Title,
			SourceURI: current.SourceURI, ContentHash: hex.EncodeToString(contentHash[:]),
			Metadata: map[string]any{
				"candidateId": current.ID, "source": "reviewed_candidate", "tags": current.Tags,
			},
			CreatedAt: reviewedAt, UpdatedAt: reviewedAt,
		}
		document.Content = &current.Content
		_, err = tx.Exec(`
			INSERT INTO knowledge_documents (
				id, namespace, title, source_uri, content, content_hash, metadata_json,
				created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, document.ID, namespace, document.Title, document.SourceURI, current.Content,
			document.ContentHash, mgmtJSON(document.Metadata), reviewedAt, reviewedAt)
		if err != nil {
			return mgmtCandidateReviewResult{}, true,
				mgmtConstraintError(err, "knowledge document id or content already exists")
		}
		published = &document
	}
	if _, err = tx.Exec(`
		UPDATE knowledge_candidates SET status = ?, reviewed_at = ? WHERE id = ?
	`, decision, reviewedAt, id); err != nil {
		return mgmtCandidateReviewResult{}, true, err
	}
	if err = tx.Commit(); err != nil {
		return mgmtCandidateReviewResult{}, true, err
	}
	current.Status = decision
	current.ReviewedAt = &reviewedAt
	return mgmtCandidateReviewResult{Candidate: current, PublishedDocument: published}, true, nil
}

func (s *coreConfigStore) handleManagementKnowledgeCandidates(w http.ResponseWriter, r *http.Request, path string) error {
	if path == "/api/v1/runtime/knowledge-candidates" {
		switch r.Method {
		case http.MethodGet:
			limit, offset, err := parseCorePage(r.URL.Query())
			if err != nil {
				return err
			}
			status := strings.TrimSpace(r.URL.Query().Get("status"))
			if status != "" && status != "pending" && status != "approved" && status != "rejected" {
				return coreInvalid("knowledge candidate status is not supported")
			}
			value, err := s.mgmtCandidateListContext(r.Context(), status, limit, offset)
			if err == nil {
				mgmtWriteData(w, http.StatusOK, value)
			}
			return err
		case http.MethodPost:
			value, err := s.mgmtCreateCandidate(r)
			if err == nil {
				mgmtWriteData(w, http.StatusCreated, value)
			}
			return err
		default:
			return mgmtMethodNotAllowed()
		}
	}
	const prefix = "/api/v1/runtime/knowledge-candidates/"
	if strings.HasSuffix(path, "/review") {
		id, err := mgmtPathID(strings.TrimSuffix(path, "/review"), prefix)
		if err != nil {
			return err
		}
		id, err = normalizeCoreText(id, "id", 120, true)
		if err != nil {
			return err
		}
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		value, found, err := s.mgmtReviewCandidate(r, id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("knowledge candidate")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	}
	id, err := mgmtPathID(path, prefix)
	if err != nil {
		return err
	}
	id, err = normalizeCoreText(id, "id", 120, true)
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodGet:
		value, found, err := s.mgmtCandidateContext(r.Context(), id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("knowledge candidate")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodPut:
		value, found, err := s.mgmtUpdateCandidate(r, id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("knowledge candidate")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodDelete:
		result, err := s.db.Exec("DELETE FROM knowledge_candidates WHERE id = ?", id)
		if err != nil {
			return err
		}
		if _, err = mgmtDeleteResult(result, "knowledge candidate"); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}
