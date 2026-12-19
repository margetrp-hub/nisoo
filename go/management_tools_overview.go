package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type mgmtToolConfig struct {
	AdapterRef         string         `json:"adapterRef"`
	AllowedAuthorities []string       `json:"allowedAuthorities"`
	ApprovalMode       string         `json:"approvalMode"`
	TimeoutSeconds     int            `json:"timeoutSeconds"`
	InputSchema        map[string]any `json:"inputSchema"`
}

type mgmtTool struct {
	ID                 string         `json:"id"`
	Name               string         `json:"name"`
	Description        string         `json:"description"`
	Capabilities       []string       `json:"capabilities"`
	RiskLevel          int            `json:"riskLevel"`
	Enabled            bool           `json:"enabled"`
	AdapterRef         string         `json:"adapterRef"`
	AllowedAuthorities []string       `json:"allowedAuthorities"`
	ApprovalMode       string         `json:"approvalMode"`
	TimeoutSeconds     int            `json:"timeoutSeconds"`
	InputSchema        map[string]any `json:"inputSchema"`
	CreatedAt          string         `json:"createdAt"`
	UpdatedAt          string         `json:"updatedAt"`
}

func scanMgmtTool(scanner interface{ Scan(...any) error }) (mgmtTool, error) {
	var value mgmtTool
	var capabilitiesJSON, configJSON string
	var enabled int
	err := scanner.Scan(
		&value.ID, &value.Name, &value.Description, &capabilitiesJSON,
		&value.RiskLevel, &enabled, &configJSON, &value.CreatedAt, &value.UpdatedAt,
	)
	if err != nil {
		return value, err
	}
	value.Enabled = enabled == 1
	value.Capabilities = decodeJSONStringList(capabilitiesJSON)
	config := mgmtToolConfig{
		AllowedAuthorities: []string{"admin"}, ApprovalMode: "admin_only",
		TimeoutSeconds: 30, InputSchema: map[string]any{},
	}
	if json.Unmarshal([]byte(configJSON), &config) != nil {
		config = mgmtToolConfig{
			AllowedAuthorities: []string{"admin"}, ApprovalMode: "admin_only",
			TimeoutSeconds: 30, InputSchema: map[string]any{},
		}
	}
	if config.AllowedAuthorities == nil {
		config.AllowedAuthorities = []string{"admin"}
	}
	if config.InputSchema == nil {
		config.InputSchema = map[string]any{}
	}
	value.AdapterRef = config.AdapterRef
	value.AllowedAuthorities = config.AllowedAuthorities
	value.ApprovalMode = config.ApprovalMode
	value.TimeoutSeconds = config.TimeoutSeconds
	value.InputSchema = config.InputSchema
	return value, nil
}

func (s *coreConfigStore) mgmtTool(id string) (mgmtTool, bool, error) {
	return s.mgmtToolContext(context.Background(), id)
}

func (s *coreConfigStore) mgmtToolContext(ctx context.Context, id string) (mgmtTool, bool, error) {
	value, err := scanMgmtTool(s.readOrPrimaryDB().QueryRowContext(ctx, `
		SELECT id, name, description, capabilities_json, risk_level, enabled,
			config_json, created_at, updated_at FROM tools WHERE id = ?
	`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return value, false, nil
	}
	return value, err == nil, err
}

func (s *coreConfigStore) mgmtTools() ([]mgmtTool, error) {
	return s.mgmtToolsContext(context.Background())
}

func (s *coreConfigStore) mgmtToolsContext(ctx context.Context) ([]mgmtTool, error) {
	rows, err := s.readOrPrimaryDB().QueryContext(ctx, `
		SELECT id, name, description, capabilities_json, risk_level, enabled,
			config_json, created_at, updated_at FROM tools ORDER BY name, id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []mgmtTool{}
	for rows.Next() {
		value, err := scanMgmtTool(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

type mgmtToolPayload struct {
	ID                 *string         `json:"id"`
	Name               *string         `json:"name"`
	Description        *string         `json:"description"`
	Capabilities       *[]string       `json:"capabilities"`
	RiskLevel          *int            `json:"riskLevel"`
	Enabled            *bool           `json:"enabled"`
	AdapterRef         *string         `json:"adapterRef"`
	AllowedAuthorities *[]string       `json:"allowedAuthorities"`
	ApprovalMode       *string         `json:"approvalMode"`
	TimeoutSeconds     *int            `json:"timeoutSeconds"`
	InputSchema        *map[string]any `json:"inputSchema"`
}

var (
	mgmtToolCreateFields = coreFieldSet(
		"id", "name", "description", "capabilities", "riskLevel", "enabled",
		"adapterRef", "allowedAuthorities", "approvalMode", "timeoutSeconds", "inputSchema",
	)
	mgmtToolUpdateFields = coreFieldSet(
		"name", "description", "capabilities", "riskLevel", "enabled",
		"adapterRef", "allowedAuthorities", "approvalMode", "timeoutSeconds", "inputSchema",
	)
)

func mgmtFieldNames(fields map[string]json.RawMessage) []string {
	values := make([]string, 0, len(fields))
	for field := range fields {
		values = append(values, field)
	}
	sort.Strings(values)
	return values
}

func mgmtRejectNullFields(fields map[string]json.RawMessage) error {
	for field, raw := range fields {
		if strings.TrimSpace(string(raw)) == "null" {
			return coreInvalid(field + " must not be null")
		}
	}
	return nil
}

func mgmtAuthorities(values []string) ([]string, error) {
	values, err := normalizeCoreStrings(values, "allowedAuthorities", 2, 20)
	if err != nil {
		return nil, err
	}
	for _, value := range values {
		if value != "member" && value != "admin" {
			return nil, coreInvalid("allowedAuthorities contains unsupported values: " + value)
		}
	}
	if len(values) == 0 {
		return nil, coreInvalid("allowedAuthorities must not be empty")
	}
	return values, nil
}

func mgmtContains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func mgmtToolValues(input mgmtToolPayload, current *mgmtTool) (mgmtTool, error) {
	value := mgmtTool{
		Enabled: true, RiskLevel: 0, Capabilities: []string{},
		AllowedAuthorities: []string{"member", "admin"}, ApprovalMode: "auto",
		TimeoutSeconds: 30, InputSchema: map[string]any{},
	}
	if current != nil {
		value = *current
	}
	var err error
	if input.Name != nil {
		value.Name, err = mgmtIdentifier(*input.Name, "name")
		if err != nil {
			return value, err
		}
	} else if current == nil {
		return value, coreInvalid("name is required")
	}
	if input.Description != nil {
		value.Description, err = normalizeCoreText(*input.Description, "description", 2000, false)
		if err != nil {
			return value, err
		}
	}
	if input.Capabilities != nil {
		value.Capabilities, err = mgmtCapabilities(*input.Capabilities)
		if err != nil {
			return value, err
		}
	}
	if input.RiskLevel != nil {
		value.RiskLevel = *input.RiskLevel
	}
	if value.RiskLevel < 0 || value.RiskLevel > 3 {
		return value, coreInvalid("riskLevel must be an integer between 0 and 3")
	}
	if input.Enabled != nil {
		value.Enabled = *input.Enabled
	}
	if input.AdapterRef != nil {
		value.AdapterRef, err = normalizeCoreText(*input.AdapterRef, "adapterRef", 240, false)
		if err != nil {
			return value, err
		}
	}
	if input.AllowedAuthorities != nil {
		value.AllowedAuthorities, err = mgmtAuthorities(*input.AllowedAuthorities)
		if err != nil {
			return value, err
		}
	} else if current == nil && value.RiskLevel >= 2 {
		value.AllowedAuthorities = []string{"admin"}
	}
	if input.ApprovalMode != nil {
		value.ApprovalMode, err = normalizeCoreText(*input.ApprovalMode, "approvalMode", 20, true)
		if err != nil {
			return value, err
		}
	} else if current == nil && value.RiskLevel >= 2 {
		value.ApprovalMode = "admin_only"
	}
	if value.ApprovalMode != "auto" && value.ApprovalMode != "confirm" && value.ApprovalMode != "admin_only" {
		return value, coreInvalid("approvalMode is not supported")
	}
	if value.RiskLevel >= 2 && mgmtContains(value.AllowedAuthorities, "member") {
		return value, coreInvalid("risk level 2 or 3 tools cannot be granted to members")
	}
	if value.ApprovalMode == "admin_only" && mgmtContains(value.AllowedAuthorities, "member") {
		return value, coreInvalid("admin_only tools cannot be granted to members")
	}
	if input.TimeoutSeconds != nil {
		value.TimeoutSeconds = *input.TimeoutSeconds
	}
	if value.TimeoutSeconds < 1 || value.TimeoutSeconds > 300 {
		return value, coreInvalid("timeoutSeconds must be an integer between 1 and 300")
	}
	if input.InputSchema != nil {
		if *input.InputSchema == nil {
			return value, coreInvalid("inputSchema must be an object")
		}
		if len(mgmtJSON(*input.InputSchema)) > 50000 {
			return value, coreInvalid("inputSchema is too large")
		}
		value.InputSchema = *input.InputSchema
	}
	return value, nil
}

func (s *coreConfigStore) mgmtCreateTool(r *http.Request) (mgmtTool, error) {
	var input mgmtToolPayload
	fields, err := decodeCoreObject(r, mgmtToolCreateFields, "tool", &input)
	if err != nil {
		return mgmtTool{}, err
	}
	if err = mgmtRejectNullFields(fields); err != nil {
		return mgmtTool{}, err
	}
	id := ""
	if input.ID != nil {
		id, err = mgmtIdentifier(*input.ID, "id")
	} else {
		id, err = newCoreUUID()
	}
	if err != nil {
		return mgmtTool{}, err
	}
	value, err := mgmtToolValues(input, nil)
	if err != nil {
		return mgmtTool{}, err
	}
	now := mgmtNow()
	config := mgmtToolConfig{
		AdapterRef: value.AdapterRef, AllowedAuthorities: value.AllowedAuthorities,
		ApprovalMode: value.ApprovalMode, TimeoutSeconds: value.TimeoutSeconds,
		InputSchema: value.InputSchema,
	}
	_, err = s.db.Exec(`
		INSERT INTO tools (
			id, name, description, capabilities_json, risk_level, enabled,
			config_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, id, value.Name, value.Description, mgmtJSON(value.Capabilities), value.RiskLevel,
		boolInt(value.Enabled), mgmtJSON(config), now, now)
	if err != nil {
		return mgmtTool{}, mgmtConstraintError(err, "tool id or name already exists")
	}
	if err = s.mgmtAudit("create", "tool", id, mgmtFieldNames(fields)); err != nil {
		return mgmtTool{}, err
	}
	value, _, err = s.mgmtTool(id)
	return value, err
}

func (s *coreConfigStore) mgmtUpdateTool(r *http.Request, id string) (mgmtTool, bool, error) {
	current, found, err := s.mgmtTool(id)
	if err != nil || !found {
		return current, found, err
	}
	var input mgmtToolPayload
	fields, err := decodeCoreObject(r, mgmtToolUpdateFields, "tool", &input)
	if err != nil {
		return current, true, err
	}
	if err = mgmtRejectNullFields(fields); err != nil {
		return current, true, err
	}
	value, err := mgmtToolValues(input, &current)
	if err != nil {
		return current, true, err
	}
	config := mgmtToolConfig{
		AdapterRef: value.AdapterRef, AllowedAuthorities: value.AllowedAuthorities,
		ApprovalMode: value.ApprovalMode, TimeoutSeconds: value.TimeoutSeconds,
		InputSchema: value.InputSchema,
	}
	_, err = s.db.Exec(`
		UPDATE tools SET name = ?, description = ?, capabilities_json = ?, risk_level = ?,
			enabled = ?, config_json = ?, updated_at = ? WHERE id = ?
	`, value.Name, value.Description, mgmtJSON(value.Capabilities), value.RiskLevel,
		boolInt(value.Enabled), mgmtJSON(config), mgmtNow(), id)
	if err != nil {
		return current, true, mgmtConstraintError(err, "tool id or name already exists")
	}
	if err = s.mgmtAudit("update", "tool", id, mgmtFieldNames(fields)); err != nil {
		return current, true, err
	}
	value, _, err = s.mgmtTool(id)
	return value, true, err
}

func (s *coreConfigStore) handleManagementTools(w http.ResponseWriter, r *http.Request, path string) error {
	if path == "/api/v1/tools" {
		switch r.Method {
		case http.MethodGet:
			values, err := s.mgmtToolsContext(r.Context())
			if err == nil {
				mgmtWriteData(w, http.StatusOK, values)
			}
			return err
		case http.MethodPost:
			value, err := s.mgmtCreateTool(r)
			if err == nil {
				mgmtWriteData(w, http.StatusCreated, value)
			}
			return err
		default:
			return mgmtMethodNotAllowed()
		}
	}
	id, err := mgmtPathID(path, "/api/v1/tools/")
	if err != nil {
		return err
	}
	id, err = mgmtIdentifier(id, "id")
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodGet:
		value, found, err := s.mgmtToolContext(r.Context(), id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("tool")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodPut:
		value, found, err := s.mgmtUpdateTool(r, id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("tool")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodDelete:
		result, err := s.db.Exec("DELETE FROM tools WHERE id = ?", id)
		if err != nil {
			return err
		}
		if _, err = mgmtDeleteResult(result, "tool"); err != nil {
			return err
		}
		if err = s.mgmtAudit("delete", "tool", id, nil); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}

type overviewNorthStarSamples struct {
	Latency int `json:"latency"`
	Group   int `json:"group"`
	Media   int `json:"media"`
	Model   int `json:"model"`
}

type overviewNorthStarMetrics struct {
	WindowHours        int                      `json:"windowHours"`
	LatencyP50Ms       *int64                   `json:"latencyP50Ms"`
	LatencyP95Ms       *int64                   `json:"latencyP95Ms"`
	GroupReplyRate     *float64                 `json:"groupReplyRate"`
	MediaFirstPassRate *float64                 `json:"mediaFirstPassRate"`
	ModelFallbackRate  *float64                 `json:"modelFallbackRate"`
	Samples            overviewNorthStarSamples `json:"samples"`
}

func (a *AgentRuntime) collectOverviewNorthStar(r *http.Request) overviewNorthStarMetrics {
	metrics := overviewNorthStarMetrics{WindowHours: 24}
	db := a.readOrPrimaryDB()
	if a == nil || db == nil {
		return metrics
	}
	ctx := r.Context()
	since := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339Nano)

	// Single index-backed pass over 24h agent_runs for latency, group fallback, and model fallback.
	var latencies []int64
	var totalGroup, deliveredGroup int
	var totalModelCalls, fallbackRuns int
	if rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(NULLIF(first_response_ms, 0), COALESCE(total_duration_ms, 0)),
			COALESCE(conversation_kind, ''), COALESCE(conversation_ref, ''),
			COALESCE(state, ''), COALESCE(provider_calls, 0), COALESCE(route_reason, '')
		FROM agent_runs
		WHERE created_at >= ?
	`, since); err == nil {
		for rows.Next() {
			var ms int64
			var convKind, convRef, state, routeReason string
			var providerCalls int
			if rows.Scan(&ms, &convKind, &convRef, &state, &providerCalls, &routeReason) != nil {
				continue
			}
			if ms > 0 {
				latencies = append(latencies, ms)
			}
			if convKind == "group" || strings.HasPrefix(convRef, "group:") {
				totalGroup++
				if state == "delivered" {
					deliveredGroup++
				}
			}
			if providerCalls > 0 {
				totalModelCalls++
				if providerCalls > 1 || strings.Contains(strings.ToLower(routeReason), "fallback") || strings.Contains(routeReason, "回退") {
					fallbackRuns++
				}
			}
		}
		_ = rows.Close()
	}

	// 1. Latency P50 / P95 (ms)
	if n := len(latencies); n > 0 {
		slices.Sort(latencies)
		metrics.Samples.Latency = n
		p50 := latencies[(n-1)*50/100]
		p95 := latencies[(n-1)*95/100]
		metrics.LatencyP50Ms = &p50
		metrics.LatencyP95Ms = &p95
	}

	// 2. Group reply rate
	if obs, err := a.groupParticipationObservability(ctx); err == nil && obs.Attempts > 0 {
		metrics.Samples.Group = obs.Attempts
		rate := float64(obs.Replies) / float64(obs.Attempts)
		metrics.GroupReplyRate = &rate
	} else if totalGroup > 0 {
		metrics.Samples.Group = totalGroup
		rate := float64(deliveredGroup) / float64(totalGroup)
		metrics.GroupReplyRate = &rate
	}

	// 3. Media first-pass rate
	var totalMedia, firstPassMedia int
	if err := db.QueryRowContext(ctx, `
		SELECT count(*), coalesce(sum(CASE WHEN status = 'succeeded' AND attempts <= 1 THEN 1 ELSE 0 END), 0)
		FROM agent_task_steps
		WHERE created_at >= ? AND name IN ('media_quality:image', 'media_quality:video') AND status IN ('succeeded', 'failed')
	`, since).Scan(&totalMedia, &firstPassMedia); err == nil && totalMedia > 0 {
		metrics.Samples.Media = totalMedia
		rate := float64(firstPassMedia) / float64(totalMedia)
		metrics.MediaFirstPassRate = &rate
	}

	// 4. Model fallback rate
	if totalModelCalls > 0 {
		metrics.Samples.Model = totalModelCalls
		rate := float64(fallbackRuns) / float64(totalModelCalls)
		metrics.ModelFallbackRate = &rate
	}

	return metrics
}

func (a *AgentRuntime) handleManagementOverview(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	ctx := r.Context()
	s := a.configStore
	configReadDB := s.readOrPrimaryDB()
	runtimeReadDB := a.readOrPrimaryDB()
	tables := map[string]string{
		"model_endpoints": "model_endpoints", "personas": "personas", "worldbook_entries": "worldbook_entries",
		"knowledge_documents": "knowledge_documents", "tools": "tools", "skills": "skills", "mcp_servers": "mcp_servers",
		"runs": "agent_runs", "deliveries": "agent_deliveries", "run_stage_events": "run_stage_events",
		"audit_events": "audit_events", "routing_control": "routing_control",
		"routing_lane_locks": "routing_lane_locks", "runtime_config": "runtime_config",
		"admin_directives": "admin_directives", "knowledge_candidates": "knowledge_candidates",
		"routing_lane_profiles": "routing_lane_profiles", "integration_settings": "integration_settings",
		"platform_integrations": "platform_integrations", "transport_events": "agent_transport_events",
	}
	runtimeTables := map[string]bool{
		"runs": true, "deliveries": true, "run_stage_events": true, "transport_events": true,
	}
	counts := make(map[string]int64, len(tables))
	for key, table := range tables {
		var count int64
		targetDB := configReadDB
		if runtimeTables[key] && runtimeReadDB != nil {
			targetDB = runtimeReadDB
		}
		var err error
		if key == "knowledge_candidates" {
			err = targetDB.QueryRowContext(ctx, "SELECT count(*) FROM knowledge_candidates WHERE status = 'pending'").Scan(&count)
			if err != nil {
				err = targetDB.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count)
			}
		} else {
			err = targetDB.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count)
		}
		if err != nil {
			if runtimeTables[key] && targetDB != configReadDB {
				if err2 := configReadDB.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err2 == nil {
					counts[key] = count
					continue
				}
			}
			return err
		}
		counts[key] = count
	}
	var schemaVersion int
	if err := configReadDB.QueryRowContext(ctx, "PRAGMA user_version").Scan(&schemaVersion); err != nil {
		return err
	}
	models := struct {
		Configured   int64 `json:"configured"`
		Healthy      int64 `json:"healthy"`
		Unhealthy    int64 `json:"unhealthy"`
		Unknown      int64 `json:"unknown"`
		Unconfigured int64 `json:"unconfigured"`
	}{}
	mRows, err := configReadDB.QueryContext(ctx, `
		SELECT e.id, e.provider, e.execution_kind, e.adapter_ref,
			h.endpoint_id IS NOT NULL, COALESCE(h.healthy, 0),
			COALESCE(c.api_base, pc.api_base, ''),
			COALESCE(c.credential_ref, pc.credential_ref, '')
		FROM model_endpoints e
		LEFT JOIN model_health h ON h.endpoint_id = e.id
		LEFT JOIN model_endpoint_connections mec ON mec.endpoint_id = e.id
		LEFT JOIN provider_connections c ON c.id = mec.connection_id AND c.enabled = 1
		LEFT JOIN provider_connections pc ON pc.provider = e.provider AND pc.enabled = 1
		WHERE e.enabled = 1
	`)
	if err != nil {
		return err
	}
	for mRows.Next() {
		var epID, provider, execKind, adapterRef, apiBase, credRef string
		var hasHealth bool
		var healthy int
		if scanErr := mRows.Scan(&epID, &provider, &execKind, &adapterRef, &hasHealth, &healthy, &apiBase, &credRef); scanErr != nil {
			_ = mRows.Close()
			return scanErr
		}
		if !a.endpointCredentialReady(execKind, adapterRef, apiBase, credRef) {
			models.Unconfigured++
			continue
		}
		models.Configured++
		if !hasHealth {
			models.Unknown++
		} else if healthy == 1 {
			models.Healthy++
		} else {
			models.Unhealthy++
		}
	}
	if err := mRows.Err(); err != nil {
		_ = mRows.Close()
		return err
	}
	_ = mRows.Close()
	routing, err := s.mgmtRoutingControlContext(ctx)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"schemaVersion": schemaVersion,
		"counts":        counts,
		"models":        models,
		"routing": map[string]any{
			"mode": routing.Mode, "updatedAt": routing.UpdatedAt,
			"lockedLaneCount": len(routing.Locks), "locks": routing.Locks,
		},
		"northStar": a.collectOverviewNorthStar(r),
	})
	return nil
}

type mgmtAuditEvent struct {
	ID         int64   `json:"id"`
	Actor      string  `json:"actor"`
	Action     string  `json:"action"`
	TargetType string  `json:"targetType"`
	TargetID   *string `json:"targetId"`
	CreatedAt  string  `json:"createdAt"`
}

func (s *coreConfigStore) handleManagementAudit(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err == nil {
			limit = parsed
		}
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.readOrPrimaryDB().QueryContext(r.Context(), `
		SELECT id, actor, action, target_type, target_id, created_at
		FROM audit_events ORDER BY id DESC LIMIT ?
	`, limit)
	if err != nil {
		return err
	}
	defer rows.Close()
	values := []mgmtAuditEvent{}
	for rows.Next() {
		var value mgmtAuditEvent
		var targetID sql.NullString
		if err = rows.Scan(&value.ID, &value.Actor, &value.Action, &value.TargetType, &targetID, &value.CreatedAt); err != nil {
			return err
		}
		if targetID.Valid {
			value.TargetID = &targetID.String
		}
		values = append(values, value)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, values)
	return nil
}

func mgmtBoundedText(value string, maximum int) string {
	value = strings.Map(func(r rune) rune {
		if r <= 31 || r == 127 {
			return -1
		}
		return r
	}, value)
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > maximum {
		value = string(runes[:maximum])
	}
	return value
}
