package main

import (
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Unknown tokens and incomplete input/output prices cannot establish a free call.
const unpricedCallsSQL = `COALESCE(SUM(CASE WHEN total_tokens<=0 OR total_tokens>prompt_tokens+completion_tokens OR (prompt_tokens>0 AND input_cost_per_million<=0) OR (completion_tokens>0 AND output_cost_per_million<=0) THEN 1 ELSE 0 END),0)`

type providerUsageSummary struct {
	UnpricedCalls      int64   `json:"unpricedCalls"`
	Calls              int64   `json:"calls"`
	PromptTokens       int64   `json:"promptTokens"`
	CompletionTokens   int64   `json:"completionTokens"`
	TotalTokens        int64   `json:"totalTokens"`
	EstimatedCost      float64 `json:"estimatedCost"`
	LastUsedAt         string  `json:"lastUsedAt,omitempty"`
	Source             string  `json:"source"`
	TokenDataAvailable bool    `json:"tokenDataAvailable"`
	PricingConfigured  bool    `json:"pricingConfigured"`
}

type providerUsageModelSummary struct {
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	Calls            int64   `json:"calls"`
	PromptTokens     int64   `json:"promptTokens"`
	CompletionTokens int64   `json:"completionTokens"`
	TotalTokens      int64   `json:"totalTokens"`
	EstimatedCost    float64 `json:"estimatedCost"`
	UnpricedCalls    int64   `json:"unpricedCalls"`
	PricingComplete  bool    `json:"pricingComplete"`
}

type providerUsageScopeSummary struct {
	Scope         string  `json:"scope"`
	Calls         int64   `json:"calls"`
	TotalTokens   int64   `json:"totalTokens"`
	EstimatedCost float64 `json:"estimatedCost"`
}

type providerUsageWindowSummary struct {
	WindowHours        int                         `json:"windowHours"`
	Calls              int64                       `json:"calls"`
	PromptTokens       int64                       `json:"promptTokens"`
	CompletionTokens   int64                       `json:"completionTokens"`
	TotalTokens        int64                       `json:"totalTokens"`
	EstimatedCost      float64                     `json:"estimatedCost"`
	AvgFirstTokenMS    int64                       `json:"avgFirstTokenMs"`
	LastUsedAt         string                      `json:"lastUsedAt,omitempty"`
	Source             string                      `json:"source"`
	TokenDataAvailable bool                        `json:"tokenDataAvailable"`
	UnpricedCalls      int64                       `json:"unpricedCalls"`
	PricingComplete    bool                        `json:"pricingComplete"`
	ByModel            []providerUsageModelSummary `json:"byModel"`
	ByChannel          []providerUsageScopeSummary `json:"byChannel"`
	ByPersona          []providerUsageScopeSummary `json:"byPersona"`
	BySource           []providerUsageScopeSummary `json:"bySource"`
}

var providerUsageSchemaMu sync.Mutex

func ensureProviderUsageTable(db *sql.DB) error {
	if db == nil {
		return errors.New("provider usage database is nil")
	}
	if isSchemaReady(db, "provider_usage_schema_v2") {
		return nil
	}
	providerUsageSchemaMu.Lock()
	defer providerUsageSchemaMu.Unlock()
	if isSchemaReady(db, "provider_usage_schema_v2") {
		return nil
	}
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS model_usage_events (
			id TEXT PRIMARY KEY,
			run_id TEXT NOT NULL DEFAULT '',
			endpoint_id TEXT NOT NULL DEFAULT '',
			provider TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens INTEGER NOT NULL DEFAULT 0,
			input_cost_per_million REAL NOT NULL DEFAULT 0,
			output_cost_per_million REAL NOT NULL DEFAULT 0,
			estimated_cost REAL NOT NULL DEFAULT 0,
			source TEXT NOT NULL DEFAULT 'runtime_observed',
			persona_id TEXT NOT NULL DEFAULT '',
			channel TEXT NOT NULL DEFAULT '',
			lane TEXT NOT NULL DEFAULT '',
			first_token_ms INTEGER NOT NULL DEFAULT 0,
			usage_source TEXT NOT NULL DEFAULT 'observed',
			project_id TEXT NOT NULL DEFAULT '',
			task_id TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_model_usage_endpoint_created
			ON model_usage_events(endpoint_id, created_at);
		CREATE INDEX IF NOT EXISTS idx_model_usage_provider_created
			ON model_usage_events(provider, created_at);
		CREATE INDEX IF NOT EXISTS idx_model_usage_created_cost
			ON model_usage_events(created_at, estimated_cost);
	`)
	if err != nil {
		return err
	}
	for _, col := range [][2]string{
		{"persona_id", "TEXT NOT NULL DEFAULT ''"},
		{"channel", "TEXT NOT NULL DEFAULT ''"},
		{"lane", "TEXT NOT NULL DEFAULT ''"},
		{"first_token_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"usage_source", "TEXT NOT NULL DEFAULT 'observed'"},
		{"project_id", "TEXT NOT NULL DEFAULT ''"},
		{"task_id", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := ensureRuntimeColumn(db, "model_usage_events", col[0], col[1]); err != nil {
			return err
		}
	}
	markSchemaReady(db, "provider_usage_schema_v2")
	return nil
}

func (s *coreConfigStore) handleUsageStats(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	hours := 24
	if raw := strings.TrimSpace(r.URL.Query().Get("hours")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 336 {
			return coreInvalid("hours must be an integer between 1 and 336")
		}
		hours = parsed
	}
	if err := ensureProviderUsageTable(s.db); err != nil {
		return err
	}
	value, err := providerUsageForWindowRead(s.readOrPrimaryDB(), hours, time.Now().UTC())
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, value)
	return nil
}

func providerUsageForWindow(db *sql.DB, hours int, now time.Time) (providerUsageWindowSummary, error) {
	if err := ensureProviderUsageTable(db); err != nil {
		return providerUsageWindowSummary{
			WindowHours: hours,
			Source:      "runtime_observed",
			ByModel:     []providerUsageModelSummary{},
			ByChannel:   []providerUsageScopeSummary{},
			ByPersona:   []providerUsageScopeSummary{},
			BySource:    []providerUsageScopeSummary{},
		}, err
	}
	return providerUsageForWindowRead(db, hours, now)
}

func providerUsageForWindowRead(db *sql.DB, hours int, now time.Time) (providerUsageWindowSummary, error) {
	value := providerUsageWindowSummary{
		WindowHours: hours,
		Source:      "runtime_observed",
		ByModel:     []providerUsageModelSummary{},
		ByChannel:   []providerUsageScopeSummary{},
		ByPersona:   []providerUsageScopeSummary{},
		BySource:    []providerUsageScopeSummary{},
	}
	since := now.Add(-time.Duration(hours) * time.Hour).Format(time.RFC3339Nano)
	rows, err := db.Query(`SELECT provider, model, prompt_tokens, completion_tokens, total_tokens,
		input_cost_per_million, output_cost_per_million, estimated_cost,
		first_token_ms, channel, persona_id, usage_source, created_at
		FROM model_usage_events WHERE created_at >= ?`, since)
	if err != nil {
		return value, err
	}
	defer rows.Close()

	type modelKey struct{ provider, model string }
	modelMap := make(map[modelKey]*providerUsageModelSummary)
	channelMap := make(map[string]*providerUsageScopeSummary)
	personaMap := make(map[string]*providerUsageScopeSummary)
	sourceMap := make(map[string]*providerUsageScopeSummary)

	var firstTokenSum int64
	var firstTokenCount int64

	addScope := func(m map[string]*providerUsageScopeSummary, scope string, totalTokens int64, estCost float64) {
		entry := m[scope]
		if entry == nil {
			entry = &providerUsageScopeSummary{Scope: scope}
			m[scope] = entry
		}
		entry.Calls++
		entry.TotalTokens += totalTokens
		entry.EstimatedCost += estCost
	}

	for rows.Next() {
		var provider, model, channel, personaID, usageSource, createdAt string
		var promptTokens, completionTokens, totalTokens, firstTokenMS int64
		var inputRate, outputRate, estCost float64
		if scanErr := rows.Scan(
			&provider, &model, &promptTokens, &completionTokens, &totalTokens,
			&inputRate, &outputRate, &estCost,
			&firstTokenMS, &channel, &personaID, &usageSource, &createdAt,
		); scanErr != nil {
			return value, scanErr
		}
		unpriced := totalTokens <= 0 ||
			totalTokens > promptTokens+completionTokens ||
			(promptTokens > 0 && inputRate <= 0) ||
			(completionTokens > 0 && outputRate <= 0)

		value.Calls++
		value.PromptTokens += promptTokens
		value.CompletionTokens += completionTokens
		value.TotalTokens += totalTokens
		value.EstimatedCost += estCost
		if createdAt > value.LastUsedAt {
			value.LastUsedAt = createdAt
		}
		if totalTokens > 0 {
			value.TokenDataAvailable = true
		}
		if unpriced {
			value.UnpricedCalls++
		}
		if firstTokenMS > 0 {
			firstTokenSum += firstTokenMS
			firstTokenCount++
		}

		mk := modelKey{provider: provider, model: model}
		me := modelMap[mk]
		if me == nil {
			me = &providerUsageModelSummary{Provider: provider, Model: model}
			modelMap[mk] = me
		}
		me.Calls++
		me.PromptTokens += promptTokens
		me.CompletionTokens += completionTokens
		me.TotalTokens += totalTokens
		me.EstimatedCost += estCost
		if unpriced {
			me.UnpricedCalls++
		}

		chScope := channel
		if strings.TrimSpace(chScope) == "" {
			chScope = "unknown"
		}
		addScope(channelMap, chScope, totalTokens, estCost)

		pScope := personaID
		if strings.TrimSpace(pScope) == "" {
			pScope = "default"
		}
		addScope(personaMap, pScope, totalTokens, estCost)

		sScope := usageSource
		if strings.TrimSpace(sScope) == "" {
			sScope = "observed"
		}
		addScope(sourceMap, sScope, totalTokens, estCost)
	}
	if err := rows.Err(); err != nil {
		return value, err
	}
	if firstTokenCount > 0 {
		value.AvgFirstTokenMS = int64(float64(firstTokenSum)/float64(firstTokenCount) + 0.5)
	}
	value.PricingComplete = value.Calls == 0 || value.UnpricedCalls == 0

	if len(modelMap) > 0 {
		value.ByModel = make([]providerUsageModelSummary, 0, len(modelMap))
		for _, item := range modelMap {
			item.PricingComplete = item.UnpricedCalls == 0
			value.ByModel = append(value.ByModel, *item)
		}
		sort.Slice(value.ByModel, func(i, j int) bool {
			if value.ByModel[i].TotalTokens != value.ByModel[j].TotalTokens {
				return value.ByModel[i].TotalTokens > value.ByModel[j].TotalTokens
			}
			if value.ByModel[i].Provider != value.ByModel[j].Provider {
				return value.ByModel[i].Provider < value.ByModel[j].Provider
			}
			return value.ByModel[i].Model < value.ByModel[j].Model
		})
	}
	topScopes := func(m map[string]*providerUsageScopeSummary) []providerUsageScopeSummary {
		if len(m) == 0 {
			return []providerUsageScopeSummary{}
		}
		out := make([]providerUsageScopeSummary, 0, len(m))
		for _, item := range m {
			out = append(out, *item)
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].TotalTokens != out[j].TotalTokens {
				return out[i].TotalTokens > out[j].TotalTokens
			}
			if out[i].Calls != out[j].Calls {
				return out[i].Calls > out[j].Calls
			}
			return out[i].Scope < out[j].Scope
		})
		if len(out) > 10 {
			out = out[:10]
		}
		return out
	}
	value.ByChannel = topScopes(channelMap)
	value.ByPersona = topScopes(personaMap)
	value.BySource = topScopes(sourceMap)
	return value, nil
}

func (a *AgentRuntime) recordProviderUsage(runID string, target runtimeProviderTarget, usage chatUsage) {
	a.recordProviderUsageWithContext(runRecord{ID: runID}, "", target, usage, 0)
}

func (a *AgentRuntime) recordProviderUsageWithContext(run runRecord, lane string, target runtimeProviderTarget, usage chatUsage, firstTokenMS int64) {
	if a == nil || a.db == nil {
		return
	}
	usageDB := a.db
	if a.configStore != nil && a.configStore.db != nil {
		usageDB = a.configStore.db
	}
	if err := ensureProviderUsageTable(usageDB); err != nil {
		return
	}
	inputTokens, outputTokens, totalTokens := usage.normalized()
	var provider, model string
	provider, model = target.Provider, target.Model
	inputRate, outputRate := 0.0, 0.0
	if target.EndpointID != "" {
		pricingDB := a.db
		if a.configStore != nil && a.configStore.db != nil {
			pricingDB = a.configStore.db
		}
		_ = pricingDB.QueryRow(`SELECT provider, model, input_cost_per_million, output_cost_per_million
			FROM model_endpoints WHERE id = ?`, target.EndpointID).
			Scan(&provider, &model, &inputRate, &outputRate)
	}
	if provider == "" {
		provider = "unknown"
	}
	if model == "" {
		model = "unknown"
	}
	estimatedCost := float64(inputTokens)/1_000_000*inputRate + float64(outputTokens)/1_000_000*outputRate
	id, err := randomID("usage")
	if err != nil {
		return
	}
	_, _ = usageDB.Exec(`INSERT INTO model_usage_events (
		id, run_id, endpoint_id, provider, model, prompt_tokens, completion_tokens,
		total_tokens, input_cost_per_million, output_cost_per_million, estimated_cost,
		source, persona_id, channel, lane, first_token_ms, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'runtime_observed', ?, ?, ?, ?, ?)`,
		id, run.ID, target.EndpointID, provider, model,
		inputTokens, outputTokens, totalTokens, inputRate, outputRate, estimatedCost,
		strings.TrimSpace(run.PersonaID), strings.TrimSpace(run.Transport), strings.TrimSpace(lane), firstTokenMS,
		time.Now().UTC().Format(time.RFC3339Nano))
}

func providerUsageForEndpoint(db *sql.DB, endpointID string) (providerUsageSummary, error) {
	value, err := providerUsageQuery(db, "endpoint_id = ?", endpointID)
	if err != nil {
		return value, err
	}
	var inputRate, outputRate float64
	if err := db.QueryRow(`SELECT input_cost_per_million, output_cost_per_million
		FROM model_endpoints WHERE id = ?`, endpointID).Scan(&inputRate, &outputRate); err == nil {
		value.PricingConfigured = value.PricingConfigured || inputRate > 0 || outputRate > 0
	}
	return value, nil
}

func providerUsageForConnection(db *sql.DB, connectionID string) (providerUsageSummary, error) {
	value, err := providerUsageQuery(db, `endpoint_id IN (
		SELECT endpoint_id FROM model_endpoint_connections WHERE connection_id = ?
	)`, connectionID)
	if err != nil {
		return value, err
	}
	var inputRate, outputRate float64
	if err := db.QueryRow(`SELECT COALESCE(MAX(endpoint.input_cost_per_million), 0),
		COALESCE(MAX(endpoint.output_cost_per_million), 0)
		FROM model_endpoints endpoint
		JOIN model_endpoint_connections binding ON binding.endpoint_id = endpoint.id
		WHERE binding.connection_id = ?`, connectionID).Scan(&inputRate, &outputRate); err == nil {
		value.PricingConfigured = value.PricingConfigured || inputRate > 0 || outputRate > 0
	}
	return value, nil
}

func providerUsageByConnectionMap(writeDB, readDB *sql.DB) (map[string]providerUsageSummary, error) {
	if err := ensureProviderUsageTable(writeDB); err != nil {
		return nil, err
	}
	if readDB == nil {
		readDB = writeDB
	}
	result := make(map[string]providerUsageSummary)
	rows, err := readDB.Query(`SELECT b.connection_id, COUNT(*), COALESCE(SUM(u.prompt_tokens), 0),
		COALESCE(SUM(u.completion_tokens), 0), COALESCE(SUM(u.total_tokens), 0),
		COALESCE(SUM(u.estimated_cost), 0), MAX(u.created_at),
		COALESCE(MAX(CASE WHEN u.total_tokens > 0 THEN 1 ELSE 0 END), 0),
		COALESCE(MAX(CASE WHEN u.input_cost_per_million > 0 OR u.output_cost_per_million > 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN u.total_tokens<=0 OR u.total_tokens>u.prompt_tokens+u.completion_tokens OR (u.prompt_tokens>0 AND u.input_cost_per_million<=0) OR (u.completion_tokens>0 AND u.output_cost_per_million<=0) THEN 1 ELSE 0 END),0)
		FROM model_usage_events u
		JOIN (SELECT DISTINCT connection_id, endpoint_id FROM model_endpoint_connections) b
		  ON b.endpoint_id = u.endpoint_id
		GROUP BY b.connection_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var connID string
		var value providerUsageSummary
		var lastUsed sql.NullString
		var tokenData, pricing int
		if scanErr := rows.Scan(
			&connID, &value.Calls, &value.PromptTokens, &value.CompletionTokens, &value.TotalTokens,
			&value.EstimatedCost, &lastUsed, &tokenData, &pricing, &value.UnpricedCalls,
		); scanErr != nil {
			return nil, scanErr
		}
		value.LastUsedAt = lastUsed.String
		value.Source = "runtime_observed"
		value.TokenDataAvailable = tokenData == 1
		value.PricingConfigured = pricing == 1
		result[connID] = value
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	pRows, err := readDB.Query(`SELECT binding.connection_id,
		COALESCE(MAX(endpoint.input_cost_per_million), 0),
		COALESCE(MAX(endpoint.output_cost_per_million), 0)
		FROM model_endpoints endpoint
		JOIN model_endpoint_connections binding ON binding.endpoint_id = endpoint.id
		GROUP BY binding.connection_id`)
	if err == nil {
		defer pRows.Close()
		for pRows.Next() {
			var connID string
			var inputRate, outputRate float64
			if pRows.Scan(&connID, &inputRate, &outputRate) == nil && (inputRate > 0 || outputRate > 0) {
				entry := result[connID]
				if entry.Source == "" {
					entry.Source = "runtime_observed"
				}
				entry.PricingConfigured = true
				result[connID] = entry
			}
		}
	}
	return result, nil
}

func providerUsageQuery(db *sql.DB, predicate string, arg string) (providerUsageSummary, error) {
	var value providerUsageSummary
	if err := ensureProviderUsageTable(db); err != nil {
		return value, err
	}
	var lastUsed sql.NullString
	var tokenData, pricing int
	err := db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(prompt_tokens), 0),
		COALESCE(SUM(completion_tokens), 0), COALESCE(SUM(total_tokens), 0),
		COALESCE(SUM(estimated_cost), 0), MAX(created_at),
		COALESCE(MAX(CASE WHEN total_tokens > 0 THEN 1 ELSE 0 END), 0),
		COALESCE(MAX(CASE WHEN input_cost_per_million > 0 OR output_cost_per_million > 0 THEN 1 ELSE 0 END), 0),`+unpricedCallsSQL+`
		FROM model_usage_events WHERE `+predicate, arg).Scan(
		&value.Calls, &value.PromptTokens, &value.CompletionTokens, &value.TotalTokens,
		&value.EstimatedCost, &lastUsed, &tokenData, &pricing, &value.UnpricedCalls)
	if err != nil {
		return value, err
	}
	value.LastUsedAt = lastUsed.String
	value.Source = "runtime_observed"
	value.TokenDataAvailable = tokenData == 1
	value.PricingConfigured = pricing == 1
	return value, nil
}
