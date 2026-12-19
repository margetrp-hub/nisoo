package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	mgmtKnownCapabilities = map[string]struct{}{
		"chat": {}, "reasoning": {}, "vision": {}, "tool_calling": {},
		"json_output": {}, "long_context": {}, "web_search": {},
		"image_generation": {}, "video_generation": {}, "embedding": {}, "document_reading": {}, "rerank": {}, "code": {},
	}
	mgmtIdentifierPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	mgmtUTCTimePattern    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$`)
)

func mgmtNow() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func mgmtIdentifier(value, name string) (string, error) {
	value, err := normalizeCoreText(value, name, 120, true)
	if err != nil {
		return "", err
	}
	if !mgmtIdentifierPattern.MatchString(value) {
		return "", coreInvalid(name + " may contain only letters, numbers, dot, underscore, and dash")
	}
	return value, nil
}

func mgmtCapabilities(values []string) ([]string, error) {
	values, err := normalizeCoreStrings(values, "capabilities", 32, 120)
	if err != nil {
		return nil, err
	}
	unknown := make([]string, 0)
	for _, value := range values {
		if _, ok := mgmtKnownCapabilities[value]; !ok {
			unknown = append(unknown, value)
		}
	}
	if len(unknown) > 0 {
		return nil, coreInvalid("unknown capabilities: " + strings.Join(unknown, ", "))
	}
	sort.Strings(values)
	return values, nil
}

func mgmtJSON(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func (s *coreConfigStore) mgmtAudit(action, targetType, targetID string, fields []string) error {
	fields = append([]string{}, fields...)
	sort.Strings(fields)
	_, err := s.db.Exec(`
		INSERT INTO audit_events (actor, action, target_type, target_id, details_json, created_at)
		VALUES ('admin', ?, ?, ?, ?, ?)
	`, action, targetType, targetID, mgmtJSON(map[string]any{"fields": fields}), mgmtNow())
	return err
}

type mgmtModelHealth struct {
	EndpointID          string  `json:"endpointId,omitempty"`
	Status              string  `json:"status"`
	StatusMessage       string  `json:"statusMessage,omitempty"`
	Healthy             *bool   `json:"healthy,omitempty"`
	LatencyMS           *int    `json:"latencyMs"`
	ErrorRate           float64 `json:"errorRate"`
	ConsecutiveFailures int     `json:"consecutiveFailures"`
	CheckedAt           string  `json:"checkedAt"`
}

type mgmtModelEndpoint struct {
	ID                   string               `json:"id"`
	Provider             string               `json:"provider"`
	Model                string               `json:"model"`
	Enabled              bool                 `json:"enabled"`
	Capabilities         []string             `json:"capabilities"`
	InputCostPerMillion  float64              `json:"inputCostPerMillion"`
	OutputCostPerMillion float64              `json:"outputCostPerMillion"`
	PricingSource        string               `json:"pricingSource"`
	PricingCheckedAt     string               `json:"pricingCheckedAt"`
	PricingCurrency      string               `json:"pricingCurrency"`
	QualityScore         float64              `json:"qualityScore"`
	Priority             float64              `json:"priority"`
	MaxContextTokens     int                  `json:"maxContextTokens"`
	ExecutionKind        string               `json:"executionKind"`
	AdapterRef           string               `json:"adapterRef"`
	ConnectionID         string               `json:"connectionId,omitempty"`
	Health               *mgmtModelHealth     `json:"health"`
	Usage                providerUsageSummary `json:"usage"`
	CreatedAt            string               `json:"createdAt"`
	UpdatedAt            string               `json:"updatedAt"`
}

func scanMgmtModel(scanner interface{ Scan(...any) error }) (mgmtModelEndpoint, error) {
	var value mgmtModelEndpoint
	var enabled int
	var capabilities string
	var statusMessage string
	var healthy, latency, failures sql.NullInt64
	var errorRate sql.NullFloat64
	var checkedAt sql.NullString
	err := scanner.Scan(
		&value.ID, &value.Provider, &value.Model, &enabled, &capabilities,
		&value.InputCostPerMillion, &value.OutputCostPerMillion, &value.QualityScore,
		&value.Priority, &value.MaxContextTokens, &value.ExecutionKind, &value.AdapterRef,
		&value.PricingSource, &value.PricingCheckedAt, &value.PricingCurrency,
		&value.CreatedAt, &value.UpdatedAt, &value.ConnectionID,
		&healthy, &latency, &errorRate, &failures,
		&statusMessage, &checkedAt,
	)
	if err != nil {
		return value, err
	}
	value.Enabled = enabled == 1
	value.Capabilities = decodeJSONStringList(capabilities)
	if healthy.Valid {
		healthyBool := healthy.Int64 == 1
		health := &mgmtModelHealth{
			Status: "unhealthy", Healthy: &healthyBool, ErrorRate: errorRate.Float64,
			ConsecutiveFailures: int(failures.Int64), StatusMessage: statusMessage,
			CheckedAt: checkedAt.String,
		}
		if healthyBool {
			health.Status = "healthy"
		}
		if latency.Valid {
			latencyValue := int(latency.Int64)
			health.LatencyMS = &latencyValue
		}
		value.Health = health
	}
	return value, nil
}

const mgmtModelSelect = `
	SELECT e.id, e.provider, e.model, e.enabled, e.capabilities_json,
		e.input_cost_per_million, e.output_cost_per_million, e.quality_score,
		e.priority, e.max_context_tokens, e.execution_kind, e.adapter_ref,
		e.pricing_source, e.pricing_checked_at, e.pricing_currency,
		e.created_at, e.updated_at, COALESCE(mec.connection_id, ''),
		h.healthy, h.latency_ms, h.error_rate,
		h.consecutive_failures, COALESCE(h.status_message, ''), h.checked_at
	FROM model_endpoints e
	LEFT JOIN model_health h ON h.endpoint_id = e.id
	LEFT JOIN model_endpoint_connections mec ON mec.endpoint_id = e.id`

func (s *coreConfigStore) mgmtUsageByEndpointMap(ctx context.Context) (map[string]providerUsageSummary, error) {
	if err := ensureProviderUsageTable(s.db); err != nil {
		return nil, err
	}
	rows, err := s.readOrPrimaryDB().QueryContext(ctx, `
		SELECT endpoint_id, COUNT(*), COALESCE(SUM(prompt_tokens), 0),
			COALESCE(SUM(completion_tokens), 0), COALESCE(SUM(total_tokens), 0),
			COALESCE(SUM(estimated_cost), 0), MAX(created_at),
			COALESCE(MAX(CASE WHEN total_tokens > 0 THEN 1 ELSE 0 END), 0),
			COALESCE(MAX(CASE WHEN input_cost_per_million > 0 OR output_cost_per_million > 0 THEN 1 ELSE 0 END), 0),`+unpricedCallsSQL+`
		FROM model_usage_events
		WHERE endpoint_id <> ''
		GROUP BY endpoint_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byEndpoint := make(map[string]providerUsageSummary)
	for rows.Next() {
		var endpointID string
		var value providerUsageSummary
		var lastUsed sql.NullString
		var tokenData, pricing int
		if err := rows.Scan(
			&endpointID, &value.Calls, &value.PromptTokens, &value.CompletionTokens,
			&value.TotalTokens, &value.EstimatedCost, &lastUsed, &tokenData,
			&pricing, &value.UnpricedCalls,
		); err != nil {
			return nil, err
		}
		value.LastUsedAt = lastUsed.String
		value.Source = "runtime_observed"
		value.TokenDataAvailable = tokenData == 1
		value.PricingConfigured = pricing == 1
		byEndpoint[endpointID] = value
	}
	return byEndpoint, rows.Err()
}

func (s *coreConfigStore) mgmtUsageForEndpoint(ctx context.Context, endpointID string) (providerUsageSummary, error) {
	var value providerUsageSummary
	if err := ensureProviderUsageTable(s.db); err != nil {
		return value, err
	}
	var lastUsed sql.NullString
	var tokenData, pricing int
	err := s.readOrPrimaryDB().QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(prompt_tokens), 0),
			COALESCE(SUM(completion_tokens), 0), COALESCE(SUM(total_tokens), 0),
			COALESCE(SUM(estimated_cost), 0), MAX(created_at),
			COALESCE(MAX(CASE WHEN total_tokens > 0 THEN 1 ELSE 0 END), 0),
			COALESCE(MAX(CASE WHEN input_cost_per_million > 0 OR output_cost_per_million > 0 THEN 1 ELSE 0 END), 0),`+unpricedCallsSQL+`
		FROM model_usage_events WHERE endpoint_id = ?
	`, endpointID).Scan(
		&value.Calls, &value.PromptTokens, &value.CompletionTokens, &value.TotalTokens,
		&value.EstimatedCost, &lastUsed, &tokenData, &pricing, &value.UnpricedCalls,
	)
	if err != nil {
		return value, err
	}
	value.LastUsedAt = lastUsed.String
	value.Source = "runtime_observed"
	value.TokenDataAvailable = tokenData == 1
	value.PricingConfigured = pricing == 1
	return value, nil
}

func (s *coreConfigStore) mgmtModels() ([]mgmtModelEndpoint, error) {
	return s.mgmtModelsContext(context.Background())
}

func (s *coreConfigStore) mgmtModelsContext(ctx context.Context) ([]mgmtModelEndpoint, error) {
	rows, err := s.readOrPrimaryDB().QueryContext(ctx, mgmtModelSelect+" ORDER BY e.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []mgmtModelEndpoint{}
	for rows.Next() {
		value, err := scanMgmtModel(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	usageByEndpoint, err := s.mgmtUsageByEndpointMap(ctx)
	if err != nil {
		return nil, err
	}
	for index := range values {
		usage, ok := usageByEndpoint[values[index].ID]
		if !ok {
			usage = providerUsageSummary{Source: "runtime_observed"}
		}
		usage.PricingConfigured = usage.PricingConfigured || values[index].InputCostPerMillion > 0 || values[index].OutputCostPerMillion > 0
		values[index].Usage = usage
	}
	return values, nil
}

func (s *coreConfigStore) mgmtModel(id string) (mgmtModelEndpoint, bool, error) {
	return s.mgmtModelContext(context.Background(), id)
}

func (s *coreConfigStore) mgmtModelContext(ctx context.Context, id string) (mgmtModelEndpoint, bool, error) {
	value, err := scanMgmtModel(s.readOrPrimaryDB().QueryRowContext(ctx, mgmtModelSelect+" WHERE e.id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return value, false, nil
	}
	if err == nil {
		value.Usage, err = s.mgmtUsageForEndpoint(ctx, id)
		if err == nil {
			value.Usage.PricingConfigured = value.Usage.PricingConfigured || value.InputCostPerMillion > 0 || value.OutputCostPerMillion > 0
		}
	}
	return value, err == nil, err
}

type mgmtModelPayload struct {
	Provider             string   `json:"provider"`
	Model                string   `json:"model"`
	Enabled              *bool    `json:"enabled"`
	Capabilities         []string `json:"capabilities"`
	InputCostPerMillion  *float64 `json:"inputCostPerMillion"`
	OutputCostPerMillion *float64 `json:"outputCostPerMillion"`
	QualityScore         *float64 `json:"qualityScore"`
	Priority             *float64 `json:"priority"`
	MaxContextTokens     *int     `json:"maxContextTokens"`
	ExecutionKind        string   `json:"executionKind"`
	AdapterRef           string   `json:"adapterRef"`
	ConnectionID         string   `json:"connectionId"`
}

var mgmtModelFields = coreFieldSet(
	"provider", "model", "enabled", "capabilities", "inputCostPerMillion",
	"outputCostPerMillion", "qualityScore", "priority", "maxContextTokens",
	"executionKind", "adapterRef", "connectionId",
)

func (s *coreConfigStore) mgmtUpsertModel(r *http.Request, id string) (mgmtModelEndpoint, error) {
	var input mgmtModelPayload
	_, err := decodeCoreObject(r, mgmtModelFields, "model endpoint", &input)
	if err != nil {
		return mgmtModelEndpoint{}, err
	}
	provider, err := normalizeCoreText(input.Provider, "provider", 160, true)
	if err != nil {
		return mgmtModelEndpoint{}, err
	}
	model, err := normalizeCoreText(input.Model, "model", 240, true)
	if err != nil {
		return mgmtModelEndpoint{}, err
	}
	capabilities, err := mgmtCapabilities(input.Capabilities)
	if err != nil {
		return mgmtModelEndpoint{}, err
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	inputCost, outputCost, quality, priority, context := 0.0, 0.0, 0.5, 0.0, 0
	if input.InputCostPerMillion != nil {
		inputCost = *input.InputCostPerMillion
	}
	if input.OutputCostPerMillion != nil {
		outputCost = *input.OutputCostPerMillion
	}
	if input.QualityScore != nil {
		quality = *input.QualityScore
	}
	if input.Priority != nil {
		priority = *input.Priority
	}
	if input.MaxContextTokens != nil {
		context = *input.MaxContextTokens
	}
	for name, value := range map[string]float64{
		"inputCostPerMillion": inputCost, "outputCostPerMillion": outputCost,
		"qualityScore": quality, "priority": priority,
	} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return mgmtModelEndpoint{}, coreInvalid(name + " must be a finite number")
		}
	}
	if inputCost < 0 || outputCost < 0 || context < 0 {
		return mgmtModelEndpoint{}, coreInvalid("model costs and maxContextTokens must be non-negative")
	}
	if quality < 0 || quality > 1 {
		return mgmtModelEndpoint{}, coreInvalid("qualityScore must be between 0 and 1")
	}
	executionKind := strings.TrimSpace(input.ExecutionKind)
	if executionKind == "" {
		executionKind = "llm"
	}
	if executionKind != "llm" && executionKind != "tool" && executionKind != "media" {
		return mgmtModelEndpoint{}, coreInvalid("executionKind must be llm, tool or media")
	}
	adapterRef, err := normalizeCoreText(input.AdapterRef, "adapterRef", 240, false)
	if err != nil {
		return mgmtModelEndpoint{}, err
	}
	connectionID, err := normalizeCoreText(input.ConnectionID, "connectionId", 240, false)
	if err != nil {
		return mgmtModelEndpoint{}, err
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		return mgmtModelEndpoint{}, err
	}
	defer tx.Rollback()
	if connectionID != "" {
		var connectionProvider string
		if err = tx.QueryRowContext(r.Context(), "SELECT provider FROM provider_connections WHERE id = ? AND enabled = 1", connectionID).Scan(&connectionProvider); errors.Is(err, sql.ErrNoRows) {
			return mgmtModelEndpoint{}, coreInvalid("provider connection does not exist or is disabled")
		} else if err != nil {
			return mgmtModelEndpoint{}, err
		}
		if connectionProvider != provider {
			return mgmtModelEndpoint{}, coreInvalid("model provider must match its provider connection")
		}
	}
	now := mgmtNow()
	pricingSource, pricingCheckedAt := "", ""
	if (input.InputCostPerMillion != nil || input.OutputCostPerMillion != nil) && (inputCost > 0 || outputCost > 0) {
		pricingSource, pricingCheckedAt = "manual", now
	}
	_, err = tx.ExecContext(r.Context(), `
		INSERT INTO model_endpoints (
			id, provider, model, enabled, capabilities_json, input_cost_per_million,
			output_cost_per_million, quality_score, priority, max_context_tokens,
			execution_kind, adapter_ref, pricing_source, pricing_checked_at, pricing_currency,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'USD', ?, ?)
		ON CONFLICT(id) DO UPDATE SET provider = excluded.provider, model = excluded.model,
			enabled = excluded.enabled, capabilities_json = excluded.capabilities_json,
			input_cost_per_million = excluded.input_cost_per_million,
			output_cost_per_million = excluded.output_cost_per_million,
			quality_score = excluded.quality_score, priority = excluded.priority,
			max_context_tokens = excluded.max_context_tokens,
			execution_kind = excluded.execution_kind, adapter_ref = excluded.adapter_ref,
			pricing_source = CASE
				WHEN excluded.input_cost_per_million = 0 AND excluded.output_cost_per_million = 0 THEN ''
				WHEN excluded.pricing_source != '' AND (
					model_endpoints.input_cost_per_million != excluded.input_cost_per_million OR
					model_endpoints.output_cost_per_million != excluded.output_cost_per_million OR
					model_endpoints.provider != excluded.provider OR model_endpoints.model != excluded.model OR
					model_endpoints.pricing_source = '') THEN excluded.pricing_source
				ELSE model_endpoints.pricing_source END,
			pricing_checked_at = CASE
				WHEN excluded.input_cost_per_million = 0 AND excluded.output_cost_per_million = 0 THEN ''
				WHEN excluded.pricing_checked_at != '' AND (
					model_endpoints.input_cost_per_million != excluded.input_cost_per_million OR
					model_endpoints.output_cost_per_million != excluded.output_cost_per_million OR
					model_endpoints.provider != excluded.provider OR model_endpoints.model != excluded.model OR
					model_endpoints.pricing_source = '') THEN excluded.pricing_checked_at
				ELSE model_endpoints.pricing_checked_at END,
			updated_at = excluded.updated_at
	`, id, provider, model, boolInt(enabled), mgmtJSON(capabilities), inputCost, outputCost,
		quality, priority, context, executionKind, adapterRef, pricingSource, pricingCheckedAt, now, now)
	if err != nil {
		return mgmtModelEndpoint{}, mgmtConstraintError(err, "model endpoint id or provider/model already exists")
	}
	if connectionID != "" {
		if _, err = tx.ExecContext(r.Context(), `INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
			VALUES (?, ?, ?) ON CONFLICT(endpoint_id) DO UPDATE SET connection_id=excluded.connection_id, updated_at=excluded.updated_at`, id, connectionID, now); err != nil {
			return mgmtModelEndpoint{}, mgmtConstraintError(err, "provider connection does not exist")
		}
	} else {
		_, err = tx.ExecContext(r.Context(), "DELETE FROM model_endpoint_connections WHERE endpoint_id = ?", id)
		if err != nil {
			return mgmtModelEndpoint{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return mgmtModelEndpoint{}, err
	}
	value, _, err := s.mgmtModelContext(r.Context(), id)
	return value, err
}

func (s *coreConfigStore) handleManagementModels(w http.ResponseWriter, r *http.Request, path string) error {
	if path == "/api/v1/model-endpoints" {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		values, err := s.mgmtModelsContext(r.Context())
		if err == nil {
			mgmtWriteData(w, http.StatusOK, values)
		}
		return err
	}
	id, err := mgmtPathID(path, "/api/v1/model-endpoints/")
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodGet:
		value, found, err := s.mgmtModelContext(r.Context(), id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("model endpoint")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodPut:
		value, err := s.mgmtUpsertModel(r, id)
		if err == nil {
			mgmtWriteData(w, http.StatusOK, value)
		}
		return err
	case http.MethodDelete:
		result, err := s.db.Exec("DELETE FROM model_endpoints WHERE id = ?", id)
		if err != nil {
			return err
		}
		if _, err = mgmtDeleteResult(result, "model endpoint"); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}

func scanMgmtHealth(scanner interface{ Scan(...any) error }) (mgmtModelHealth, error) {
	var value mgmtModelHealth
	var healthy int
	var latency sql.NullInt64
	err := scanner.Scan(
		&value.EndpointID, &healthy, &latency, &value.ErrorRate,
		&value.ConsecutiveFailures, &value.StatusMessage, &value.CheckedAt,
	)
	if err != nil {
		return value, err
	}
	value.Status = "unhealthy"
	if healthy == 1 {
		value.Status = "healthy"
	}
	if latency.Valid {
		latencyValue := int(latency.Int64)
		value.LatencyMS = &latencyValue
	}
	return value, nil
}

func (s *coreConfigStore) mgmtHealthList() ([]mgmtModelHealth, error) {
	return s.mgmtHealthListContext(context.Background())
}

func (s *coreConfigStore) mgmtHealthListContext(ctx context.Context) ([]mgmtModelHealth, error) {
	rows, err := s.readOrPrimaryDB().QueryContext(ctx, `
		SELECT endpoint_id, healthy, latency_ms, error_rate, consecutive_failures,
			status_message, checked_at
		FROM model_health ORDER BY endpoint_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []mgmtModelHealth{}
	for rows.Next() {
		value, err := scanMgmtHealth(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

type mgmtHealthPayload struct {
	Status        string   `json:"status"`
	StatusMessage string   `json:"statusMessage"`
	LatencyMS     *int     `json:"latencyMs"`
	ErrorRate     *float64 `json:"errorRate"`
	CheckedAt     string   `json:"checkedAt"`
}

func (s *coreConfigStore) handleManagementHealth(w http.ResponseWriter, r *http.Request, path string) error {
	if path == "/api/v1/model-health" {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		values, err := s.mgmtHealthListContext(r.Context())
		if err == nil {
			mgmtWriteData(w, http.StatusOK, values)
		}
		return err
	}
	if strings.HasSuffix(path, "/history") {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		id, err := mgmtPathID(strings.TrimSuffix(path, "/history"), "/api/v1/model-health/")
		if err != nil {
			return err
		}
		rows, err := s.readOrPrimaryDB().QueryContext(r.Context(), `SELECT id, endpoint_id, healthy, latency_ms, error_rate, status_message, checked_at
			FROM model_health_samples WHERE endpoint_id = ? ORDER BY id DESC LIMIT 200`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		values := []map[string]any{}
		for rows.Next() {
			var sampleID int64
			var endpointID, message, checkedAt string
			var healthy int
			var latency sql.NullInt64
			var errorRate float64
			if err := rows.Scan(&sampleID, &endpointID, &healthy, &latency, &errorRate, &message, &checkedAt); err != nil {
				return err
			}
			values = append(values, map[string]any{
				"id": sampleID, "endpointId": endpointID, "healthy": healthy == 1,
				"latencyMs": nullableInt(latency), "errorRate": errorRate,
				"statusMessage": message, "checkedAt": checkedAt,
			})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, values)
		return nil
	}
	if r.Method != http.MethodPut {
		return mgmtMethodNotAllowed()
	}
	id, err := mgmtPathID(path, "/api/v1/model-health/")
	if err != nil {
		return err
	}
	var input mgmtHealthPayload
	fields, err := decodeCoreObject(
		r, coreFieldSet("status", "statusMessage", "latencyMs", "errorRate", "checkedAt"),
		"model health", &input,
	)
	if err != nil {
		return err
	}
	for _, required := range []string{"status", "latencyMs", "errorRate", "checkedAt"} {
		if _, ok := fields[required]; !ok {
			return coreInvalid("status, latencyMs, errorRate and checkedAt are required")
		}
	}
	if input.Status != "healthy" && input.Status != "unhealthy" {
		return coreInvalid("status must be healthy or unhealthy")
	}
	input.StatusMessage, err = normalizeCoreText(input.StatusMessage, "statusMessage", 120, false)
	if err != nil {
		return err
	}
	if input.Status == "healthy" {
		input.StatusMessage = ""
	}
	if input.LatencyMS != nil && *input.LatencyMS < 0 {
		return coreInvalid("latencyMs must be a non-negative integer or null")
	}
	if input.ErrorRate == nil || math.IsNaN(*input.ErrorRate) || math.IsInf(*input.ErrorRate, 0) || *input.ErrorRate < 0 || *input.ErrorRate > 1 {
		return coreInvalid("errorRate must be a number between 0 and 1")
	}
	if !mgmtUTCTimePattern.MatchString(input.CheckedAt) {
		return coreInvalid("checkedAt must be an ISO-8601 UTC timestamp")
	}
	checkedAt, err := time.Parse(time.RFC3339Nano, input.CheckedAt)
	if err != nil {
		return coreInvalid("checkedAt must be an ISO-8601 UTC timestamp")
	}
	checkedAtValue := checkedAt.UTC().Format("2006-01-02T15:04:05.000Z")
	healthy := input.Status == "healthy"
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRowContext(r.Context(), "SELECT 1 FROM model_endpoints WHERE id = ?", id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return mgmtNotFound("model endpoint")
	} else if err != nil {
		return err
	}
	consecutiveFailures := 0
	if !healthy {
		var currentFailures int
		if qErr := tx.QueryRowContext(r.Context(), "SELECT consecutive_failures FROM model_health WHERE endpoint_id = ?", id).Scan(&currentFailures); qErr == nil {
			consecutiveFailures = currentFailures + 1
		} else if errors.Is(qErr, sql.ErrNoRows) {
			consecutiveFailures = 1
		} else {
			return qErr
		}
	}
	_, err = tx.ExecContext(r.Context(), `
		INSERT INTO model_health (
			endpoint_id, healthy, latency_ms, error_rate, consecutive_failures,
			status_message, checked_at
		) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(endpoint_id) DO UPDATE SET
			healthy = excluded.healthy,
			latency_ms = excluded.latency_ms,
			error_rate = excluded.error_rate,
			consecutive_failures = excluded.consecutive_failures,
			status_message = excluded.status_message,
			checked_at = excluded.checked_at
	`, id, boolInt(healthy), input.LatencyMS, *input.ErrorRate, consecutiveFailures, input.StatusMessage, checkedAtValue)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(r.Context(), `INSERT INTO model_health_samples
		(endpoint_id, healthy, latency_ms, error_rate, status_message, checked_at)
		VALUES (?, ?, ?, ?, ?, ?)`, id, boolInt(healthy), input.LatencyMS,
		*input.ErrorRate, input.StatusMessage, checkedAtValue)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	value := mgmtModelHealth{
		EndpointID: id, Status: input.Status, StatusMessage: input.StatusMessage,
		Healthy: &healthy, LatencyMS: input.LatencyMS, ErrorRate: *input.ErrorRate,
		ConsecutiveFailures: consecutiveFailures, CheckedAt: checkedAtValue,
	}
	mgmtWriteData(w, http.StatusOK, value)
	return nil
}

func nullableInt(value sql.NullInt64) any {
	if !value.Valid {
		return nil
	}
	return value.Int64
}

type mgmtRoutingControl struct {
	Mode      string            `json:"mode"`
	Locks     map[string]string `json:"locks"`
	Revision  string            `json:"revision"`
	Previous  *routingSettings  `json:"previous,omitempty"`
	UpdatedAt string            `json:"updatedAt"`
}

type mgmtSQLQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *coreConfigStore) mgmtRoutingControl() (mgmtRoutingControl, error) {
	return s.mgmtRoutingControlContext(context.Background())
}

func (s *coreConfigStore) mgmtRoutingControlContext(ctx context.Context) (mgmtRoutingControl, error) {
	if s.readDB != nil {
		tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return mgmtRoutingControl{}, err
		}
		defer tx.Rollback()
		return readRoutingControlContext(ctx, tx)
	}
	return readRoutingControlContext(ctx, s.readOrPrimaryDB())
}

func readRoutingControl(tx *sql.Tx) (mgmtRoutingControl, error) {
	return readRoutingControlContext(context.Background(), tx)
}

func readRoutingControlContext(ctx context.Context, q mgmtSQLQuerier) (mgmtRoutingControl, error) {
	value := mgmtRoutingControl{Locks: map[string]string{}}
	if err := q.QueryRowContext(ctx, "SELECT mode, updated_at FROM routing_control WHERE id = 1").Scan(&value.Mode, &value.UpdatedAt); err != nil {
		return value, err
	}
	rows, err := q.QueryContext(ctx, "SELECT lane, endpoint_id FROM routing_lane_locks ORDER BY lane")
	if err != nil {
		return value, err
	}
	defer rows.Close()
	for rows.Next() {
		var lane, endpointID string
		if err = rows.Scan(&lane, &endpointID); err != nil {
			return value, err
		}
		value.Locks[lane] = endpointID
	}
	if err = rows.Err(); err != nil {
		return value, err
	}
	// Cascading endpoint deletion can change locks without touching updated_at.
	value.Revision = value.revision()
	var previous string
	err = q.QueryRowContext(ctx, "SELECT previous FROM routing_undo WHERE id=1 AND revision=?", value.Revision).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		return value, nil
	}
	if err != nil {
		return value, err
	}
	err = json.Unmarshal([]byte(previous), &value.Previous)
	return value, err
}

type routingSettings struct {
	Mode  string            `json:"mode"`
	Locks map[string]string `json:"locks"`
}

func (c mgmtRoutingControl) revision() string {
	data, _ := json.Marshal(routingSettings{c.Mode, c.Locks})
	return fmt.Sprintf("%x", sha256.Sum256(append(data, c.UpdatedAt...)))
}
func routingConflict(message string) error {
	return &coreAPIError{status: http.StatusConflict, code: "routing_conflict", message: message}
}
func (s *coreConfigStore) mgmtSetRoutingControl(r *http.Request) (mgmtRoutingControl, error) {
	var input struct {
		routingSettings
		Revision string `json:"revision"`
		Undo     bool   `json:"undo"`
	}
	fields, err := decodeCoreObject(r, coreFieldSet("mode", "locks", "revision", "undo"), "routing control", &input)
	if err != nil {
		return mgmtRoutingControl{}, err
	}
	_, versioned := fields["revision"]
	if (versioned || input.Undo) && input.Revision == "" {
		return mgmtRoutingControl{}, coreInvalid("缺少路由版本，请刷新后重试。")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return mgmtRoutingControl{}, err
	}
	defer tx.Rollback()
	// Reserve SQLite's writer before checking the snapshot, including across processes.
	if _, err = tx.Exec("UPDATE routing_control SET mode=mode WHERE id=1"); err != nil {
		return mgmtRoutingControl{}, err
	}
	current, err := readRoutingControl(tx)
	if err != nil {
		return mgmtRoutingControl{}, err
	}
	if versioned && input.Revision != current.Revision {
		return mgmtRoutingControl{}, routingConflict("路由已在别处更新。请刷新核对，当前修改未写入。")
	}
	if input.Undo {
		if len(fields) != 2 {
			return mgmtRoutingControl{}, coreInvalid("撤销不能同时指定路由设置。")
		}
		if current.Previous == nil {
			return mgmtRoutingControl{}, routingConflict("已没有可撤销的路由修改。")
		}
		input.routingSettings = *current.Previous
	}
	if input.Mode != "auto" && input.Mode != "manual" {
		return mgmtRoutingControl{}, coreInvalid("routing mode must be auto or manual")
	}
	if input.Locks == nil {
		return mgmtRoutingControl{}, coreInvalid("routing locks must be an object")
	}
	for lane, endpointID := range input.Locks {
		if _, ok := defaultLaneCapabilities[lane]; !ok {
			return mgmtRoutingControl{}, coreInvalid("unknown routing lane: " + lane)
		}
		endpointID = strings.TrimSpace(endpointID)
		if endpointID == "" {
			return mgmtRoutingControl{}, coreInvalid("routing lock for " + lane + " requires an endpoint id")
		}
		var exists int
		if err = tx.QueryRow("SELECT 1 FROM model_endpoints WHERE id = ?", endpointID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
			if input.Undo {
				return mgmtRoutingControl{}, routingConflict("原模型端点已删除，无法撤销。")
			}
			return mgmtRoutingControl{}, coreInvalid("routing lock endpoint does not exist: " + endpointID)
		} else if err != nil {
			return mgmtRoutingControl{}, err
		}
		input.Locks[lane] = endpointID
	}
	if input.Mode == current.Mode && maps.Equal(input.Locks, current.Locks) {
		return current, nil
	}
	now := mgmtNow()
	if _, err = tx.Exec("UPDATE routing_control SET mode = ?, updated_at = ? WHERE id = 1", input.Mode, now); err != nil {
		return mgmtRoutingControl{}, err
	}
	if _, err = tx.Exec("DELETE FROM routing_lane_locks"); err != nil {
		return mgmtRoutingControl{}, err
	}
	lanes := make([]string, 0, len(input.Locks))
	for lane := range input.Locks {
		lanes = append(lanes, lane)
	}
	sort.Strings(lanes)
	for _, lane := range lanes {
		if _, err = tx.Exec(`
			INSERT INTO routing_lane_locks (lane, endpoint_id, updated_at) VALUES (?, ?, ?)
		`, lane, input.Locks[lane], now); err != nil {
			return mgmtRoutingControl{}, err
		}
	}
	next := mgmtRoutingControl{Mode: input.Mode, Locks: input.Locks, UpdatedAt: now}
	next.Revision = next.revision()
	if input.Undo {
		_, err = tx.Exec("DELETE FROM routing_undo")
	} else {
		next.Previous = &routingSettings{current.Mode, current.Locks}
		previous, _ := json.Marshal(next.Previous)
		_, err = tx.Exec("INSERT OR REPLACE INTO routing_undo (id,revision,previous) VALUES(1,?,?)", next.Revision, string(previous))
	}
	if err != nil {
		return mgmtRoutingControl{}, err
	}
	if err = tx.Commit(); err != nil {
		return mgmtRoutingControl{}, err
	}
	return next, nil
}

type mgmtLaneProfile struct {
	Lane                  string   `json:"lane"`
	RequiredCapabilities  []string `json:"requiredCapabilities"`
	PreferredCapabilities []string `json:"preferredCapabilities"`
	UpdatedAt             string   `json:"updatedAt"`
}

func (s *coreConfigStore) mgmtLaneProfiles() ([]mgmtLaneProfile, error) {
	return s.mgmtLaneProfilesContext(context.Background())
}

func (s *coreConfigStore) mgmtLaneProfilesContext(ctx context.Context) ([]mgmtLaneProfile, error) {
	rows, err := s.readOrPrimaryDB().QueryContext(ctx, `
		SELECT lane, required_capabilities_json, preferred_capabilities_json, updated_at
		FROM routing_lane_profiles ORDER BY lane
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []mgmtLaneProfile{}
	for rows.Next() {
		var value mgmtLaneProfile
		var required, preferred string
		if err = rows.Scan(&value.Lane, &required, &preferred, &value.UpdatedAt); err != nil {
			return nil, err
		}
		value.RequiredCapabilities = decodeJSONStringList(required)
		value.PreferredCapabilities = decodeJSONStringList(preferred)
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *coreConfigStore) mgmtSetLaneProfile(r *http.Request) (mgmtLaneProfile, error) {
	var input mgmtLaneProfile
	_, err := decodeCoreObject(
		r, coreFieldSet("lane", "requiredCapabilities", "preferredCapabilities"),
		"routing lane profile", &input,
	)
	if err != nil {
		return mgmtLaneProfile{}, err
	}
	input.Lane = strings.TrimSpace(input.Lane)
	if _, ok := defaultLaneCapabilities[input.Lane]; !ok {
		return mgmtLaneProfile{}, coreInvalid("unknown routing lane: " + input.Lane)
	}
	if input.RequiredCapabilities, err = mgmtCapabilities(input.RequiredCapabilities); err != nil {
		return mgmtLaneProfile{}, err
	}
	if input.PreferredCapabilities, err = mgmtCapabilities(input.PreferredCapabilities); err != nil {
		return mgmtLaneProfile{}, err
	}
	input.UpdatedAt = mgmtNow()
	_, err = s.db.Exec(`
		INSERT INTO routing_lane_profiles (lane, required_capabilities_json, preferred_capabilities_json, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(lane) DO UPDATE SET required_capabilities_json = excluded.required_capabilities_json,
			preferred_capabilities_json = excluded.preferred_capabilities_json, updated_at = excluded.updated_at
	`, input.Lane, mgmtJSON(input.RequiredCapabilities), mgmtJSON(input.PreferredCapabilities), input.UpdatedAt)
	return input, err
}

type mgmtRoutePayload struct {
	Lane                         string   `json:"lane"`
	RequiredCapabilities         []string `json:"requiredCapabilities"`
	PreferredCapabilities        []string `json:"preferredCapabilities"`
	MinimumContextTokens         *int     `json:"minimumContextTokens"`
	MaximumLatencyMS             *float64 `json:"maximumLatencyMs"`
	MaximumBlendedCostPerMillion *float64 `json:"maximumBlendedCostPerMillion"`
	MaxHealthAgeMS               *float64 `json:"maxHealthAgeMs"`
}

func (s *coreConfigStore) mgmtSimulateRoute(r *http.Request) (nativeRouteDecision, error) {
	var input mgmtRoutePayload
	_, err := decodeCoreObject(r, coreFieldSet(
		"lane", "requiredCapabilities", "preferredCapabilities", "minimumContextTokens",
		"maximumLatencyMs", "maximumBlendedCostPerMillion", "maxHealthAgeMs",
	), "routing simulation", &input)
	if err != nil {
		return nativeRouteDecision{}, err
	}
	return s.mgmtSimulateRouteInputContext(r.Context(), input)
}

func (s *coreConfigStore) mgmtSimulateRouteInput(input mgmtRoutePayload) (nativeRouteDecision, error) {
	return s.mgmtSimulateRouteInputContext(context.Background(), input)
}

func (s *coreConfigStore) mgmtSimulateRouteInputContext(ctx context.Context, input mgmtRoutePayload) (nativeRouteDecision, error) {
	lane := strings.TrimSpace(input.Lane)
	if lane == "" {
		lane = "chat"
	}
	if _, ok := defaultLaneCapabilities[lane]; !ok {
		return nativeRouteDecision{}, coreInvalid("unknown routing lane: " + lane)
	}
	baseRequired, basePreferred, err := s.laneCapabilities(lane)
	if err != nil {
		return nativeRouteDecision{}, err
	}
	extraRequired, err := mgmtCapabilities(input.RequiredCapabilities)
	if err != nil {
		return nativeRouteDecision{}, err
	}
	extraPreferred, err := mgmtCapabilities(input.PreferredCapabilities)
	if err != nil {
		return nativeRouteDecision{}, err
	}
	minimumContext := 0
	if input.MinimumContextTokens != nil {
		minimumContext = *input.MinimumContextTokens
	}
	if minimumContext < 0 {
		return nativeRouteDecision{}, coreInvalid("minimumContextTokens must be a non-negative number")
	}
	for name, value := range map[string]*float64{
		"maximumLatencyMs":             input.MaximumLatencyMS,
		"maximumBlendedCostPerMillion": input.MaximumBlendedCostPerMillion,
		"maxHealthAgeMs":               input.MaxHealthAgeMS,
	} {
		if value != nil && (math.IsNaN(*value) || math.IsInf(*value, 0) || *value < 0) {
			return nativeRouteDecision{}, coreInvalid(name + " must be a non-negative number")
		}
	}
	required := uniqueNativeStrings(baseRequired, extraRequired)
	preferred := uniqueNativeStrings(basePreferred, extraPreferred)
	decision := nativeRouteDecision{
		Lane: lane,
		Constraints: nativeRouteConstraints{
			RequiredCapabilities: required, PreferredCapabilities: preferred,
			MinimumContextTokens: minimumContext, MaximumLatencyMS: input.MaximumLatencyMS,
			MaximumBlendedCostPerMillion: input.MaximumBlendedCostPerMillion,
			MaxHealthAgeMS:               input.MaxHealthAgeMS,
		},
		Fallbacks: []nativeRouteCandidate{}, Rejected: []nativeRouteRejection{},
	}
	control, err := s.mgmtRoutingControlContext(ctx)
	if err != nil {
		return decision, err
	}
	decision.OperatorMode = control.Mode
	rows, err := s.readOrPrimaryDB().QueryContext(ctx, `
		SELECT e.id, e.provider, e.model, e.capabilities_json, e.input_cost_per_million,
			e.output_cost_per_million, e.quality_score, e.priority, e.max_context_tokens,
			e.execution_kind, e.adapter_ref, h.healthy, h.latency_ms, h.error_rate, h.checked_at
		FROM model_endpoints e LEFT JOIN model_health h ON h.endpoint_id = e.id
		WHERE e.enabled = 1 ORDER BY e.id
	`)
	if err != nil {
		return decision, err
	}
	defer rows.Close()
	candidates := []nativeRouteCandidate{}
	now := time.Now().UTC()
	for rows.Next() {
		endpoint, _, err := scanNativeEndpoint(rows)
		if err != nil {
			return decision, err
		}
		reasons := []string{}
		missing := []string{}
		for _, capability := range required {
			if !containsNativeString(endpoint.Capabilities, capability) {
				missing = append(missing, capability)
			}
		}
		if len(missing) > 0 {
			reasons = append(reasons, "missing capabilities: "+strings.Join(missing, ", "))
		}
		if endpoint.Health == "unhealthy" {
			reasons = append(reasons, "endpoint is unhealthy")
		}
		if endpoint.HealthCheckedAt != nil {
			checkedAt, parseErr := time.Parse(time.RFC3339Nano, *endpoint.HealthCheckedAt)
			if parseErr != nil {
				if input.MaxHealthAgeMS != nil {
					reasons = append(reasons, "health record has an invalid checkedAt timestamp")
				}
			} else if input.MaxHealthAgeMS != nil {
				age := math.Max(0, float64(now.Sub(checkedAt)/time.Millisecond))
				if age > *input.MaxHealthAgeMS {
					reasons = append(reasons, fmt.Sprintf("health record is stale: %gms > %gms", age, *input.MaxHealthAgeMS))
				}
			} else if now.Sub(checkedAt) > defaultModelHealthMaxAge {
				reasons = append(reasons, "health record is stale: older than 15m")
			}
		}
		if minimumContext > 0 && endpoint.MaxContextTokens < minimumContext {
			reasons = append(reasons, fmt.Sprintf("context %d < %d", endpoint.MaxContextTokens, minimumContext))
		}
		if input.MaximumLatencyMS != nil && endpoint.LatencyMS != nil && float64(*endpoint.LatencyMS) > *input.MaximumLatencyMS {
			reasons = append(reasons, fmt.Sprintf("latency %dms > %gms", *endpoint.LatencyMS, *input.MaximumLatencyMS))
		}
		blendedCost := (endpoint.InputCostPerMillion + endpoint.OutputCostPerMillion) / 2
		if input.MaximumBlendedCostPerMillion != nil && blendedCost > *input.MaximumBlendedCostPerMillion {
			reasons = append(reasons, fmt.Sprintf("blended cost %g > %g", blendedCost, *input.MaximumBlendedCostPerMillion))
		}
		if len(reasons) > 0 {
			decision.Rejected = append(decision.Rejected, nativeRouteRejection{Endpoint: endpoint, Reasons: reasons})
		} else {
			candidates = append(candidates, nativeRouteCandidate{Endpoint: endpoint, Score: scoreNativeEndpoint(endpoint, preferred)})
		}
	}
	if err = rows.Err(); err != nil {
		return decision, err
	}
	if err = rows.Close(); err != nil {
		return decision, err
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Score.Total == candidates[j].Score.Total {
			return candidates[i].Endpoint.ID < candidates[j].Endpoint.ID
		}
		return candidates[i].Score.Total > candidates[j].Score.Total
	})
	if control.Mode == "manual" {
		lockedID := control.Locks[lane]
		if lockedID == "" {
			return decision, coreInvalid("manual routing has no endpoint lock for lane: " + lane)
		}
		for _, candidate := range candidates {
			if candidate.Endpoint.ID == lockedID {
				selected := candidate
				decision.Selected = &selected
				decision.Explanation = fmt.Sprintf("Selected manually locked endpoint %s for lane %s; automatic scoring and fallback were bypassed.", lockedID, lane)
				return decision, nil
			}
		}
		for _, rejected := range decision.Rejected {
			if rejected.Endpoint.ID == lockedID {
				return decision, coreInvalid(fmt.Sprintf("manual endpoint %s rejected for lane %s: %s", lockedID, lane, strings.Join(rejected.Reasons, "; ")))
			}
		}
		var enabled int
		if err = s.readOrPrimaryDB().QueryRowContext(ctx, "SELECT enabled FROM model_endpoints WHERE id = ?", lockedID).Scan(&enabled); errors.Is(err, sql.ErrNoRows) {
			return decision, coreInvalid(fmt.Sprintf("manual endpoint %s rejected for lane %s: endpoint does not exist", lockedID, lane))
		} else if err != nil {
			return decision, err
		}
		return decision, coreInvalid(fmt.Sprintf("manual endpoint %s rejected for lane %s: endpoint is disabled", lockedID, lane))
	}
	if len(candidates) > 0 {
		selected := candidates[0]
		decision.Selected = &selected
		decision.Fallbacks = append(decision.Fallbacks, candidates[1:]...)
		decision.Explanation = fmt.Sprintf(
			"Selected %s from %d eligible endpoint(s) by quality, reliability, latency, cost, priority and preferred-capability score.",
			selected.Endpoint.ID, len(candidates),
		)
	} else {
		decision.Explanation = fmt.Sprintf("No endpoint satisfies all hard constraints; %d endpoint(s) rejected.", len(decision.Rejected))
	}
	return decision, nil
}

func (s *coreConfigStore) handleManagementRouting(w http.ResponseWriter, r *http.Request, path string) error {
	switch path {
	case "/api/v1/routing/control":
		if r.Method == http.MethodGet {
			value, err := s.mgmtRoutingControlContext(r.Context())
			if err == nil {
				mgmtWriteData(w, http.StatusOK, value)
			}
			return err
		}
		if r.Method == http.MethodPut {
			value, err := s.mgmtSetRoutingControl(r)
			if err == nil {
				mgmtWriteData(w, http.StatusOK, value)
			}
			return err
		}
	case "/api/v1/routing/lanes":
		if r.Method == http.MethodGet {
			values, err := s.mgmtLaneProfilesContext(r.Context())
			if err == nil {
				mgmtWriteData(w, http.StatusOK, values)
			}
			return err
		}
		if r.Method == http.MethodPut {
			value, err := s.mgmtSetLaneProfile(r)
			if err == nil {
				mgmtWriteData(w, http.StatusOK, value)
			}
			return err
		}
	case "/api/v1/routing/simulate":
		if r.Method == http.MethodPost {
			value, err := s.mgmtSimulateRoute(r)
			if err == nil {
				mgmtWriteData(w, http.StatusOK, value)
			}
			return err
		}
	}
	return mgmtMethodNotAllowed()
}
