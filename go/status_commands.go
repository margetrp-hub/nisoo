package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	directCommandOPSAll          = "ops_all"
	directCommandOPSGroup        = "ops_group"
	directCommandRadar           = "radar"
	directCommandAffiliateBind   = "affiliate_bind"
	directCommandAccountBind     = "account_bind"
	directCommandAffiliateLink   = "affiliate_link"
	directCommandAffiliatePoints = "affiliate_points"
	directCommandCheckIn         = "check_in"
	directCommandPointsRedeem    = "points_redeem"
	directCommandLottery         = "lottery"
	directCommandDurableJob      = "durable_job"
)

var (
	errCoreDirectCommandDisabled = errors.New("core direct command is disabled for this agent instance")
	errAdminCommandSuppressed    = errors.New("admin command suppressed for non-admin")
)

type opsPolicy struct {
	Enabled                  bool               `json:"enabled"`
	StatusURL                string             `json:"statusUrl"`
	StatusTitle              string             `json:"statusTitle"`
	CardPageURL              string             `json:"cardPageUrl,omitempty"`
	RequestTimeoutSeconds    int                `json:"requestTimeoutSeconds"`
	CommandAliases           []string           `json:"commandAliases"`
	TimelinePoints           int                `json:"timelinePoints"`
	EvaluationWindowMinutes  int                `json:"evaluationWindowMinutes"`
	EvaluationPollSeconds    int                `json:"evaluationPollSeconds"`
	GroupMultipliers         map[string]float64 `json:"groupMultipliers"`
	ShowMultiplierNote       bool               `json:"showMultiplierNote"`
	RadarEnabled             bool               `json:"radarEnabled"`
	RadarURL                 string             `json:"radarUrl"`
	RadarLiveBenchURL        string             `json:"radarLiveBenchUrl,omitempty"`
	RadarGeminiURL           string             `json:"radarGeminiUrl,omitempty"`
	RadarSpeedURL            string             `json:"radarSpeedUrl,omitempty"`
	RadarCommandAliases      []string           `json:"radarCommandAliases"`
	RadarMinimumSamples      int                `json:"radarMinimumSamples"`
	RadarFamilyOrder         []string           `json:"radarFamilyOrder"`
	RadarRecommendationOrder []string           `json:"radarRecommendationOrder"`
	RadarRecommendations     map[string]string  `json:"radarRecommendations"`
}

type coreDirectCommand struct {
	Kind             string
	Group            string
	RadarSubcommand  string
	AffiliateCode    string
	Groups           []opsGroup
	Policy           opsPolicy
	AffiliatePolicy  affiliatePolicy
	DurableJobAction string
	DurableJobID     string
	DurableJobGoal   string
}

func coreDirectCommandToolIDs(command coreDirectCommand) []string {
	switch command.Kind {
	case directCommandOPSAll, directCommandOPSGroup:
		return []string{"ops-status", "query_ops_status", "ops_status"}
	case directCommandRadar:
		return []string{"ops-status", "radar", "query_radar", "ops_status"}
	case directCommandAccountBind, directCommandAffiliateBind, directCommandAffiliateLink, directCommandAffiliatePoints,
		directCommandCheckIn, directCommandPointsRedeem, directCommandLottery:
		return []string{"affiliate"}
	case directCommandDurableJob:
		return []string{"durable-jobs"}
	default:
		return nil
	}
}

func (a *AgentRuntime) coreDirectCommandAllowed(personaID, instanceID string, command coreDirectCommand) (bool, error) {
	if command.Kind == directCommandAccountBind {
		return a.currentCentralPoints() != nil, nil
	}
	toolIDs := coreDirectCommandToolIDs(command)
	if len(toolIDs) == 0 {
		return false, nil
	}
	// Durable jobs are a Core control-plane capability. Their execution still
	// goes through the normal tool policy when the worker wakes the job; the
	// command itself only creates or changes the user's own job record.
	if command.Kind == directCommandDurableJob {
		return true, nil
	}
	if command.Kind == directCommandAffiliateBind || command.Kind == directCommandAffiliateLink || command.Kind == directCommandAffiliatePoints ||
		command.Kind == directCommandCheckIn || command.Kind == directCommandPointsRedeem || command.Kind == directCommandLottery {
		return command.AffiliatePolicy.Enabled, nil
	}
	profile, err := a.configStore.effectivePersonaRuntimeProfile(personaID, instanceID)
	if err != nil {
		return false, err
	}
	return personaRuntimeAllowsAnyTool(profile, toolIDs...), nil
}

type opsTimelinePoint struct {
	Status    string     `json:"status"`
	CheckedAt *time.Time `json:"checked_at"`
	LatencyMS *float64   `json:"latency_ms"`
	Requests  int64      `json:"requests"`
	ErrorRate *float64   `json:"error_rate"`
}

type opsGroup struct {
	Name              string             `json:"name"`
	GroupName         string             `json:"group_name"`
	RateMultiplier    *float64           `json:"rate_multiplier"`
	Multiplier        *float64           `json:"multiplier"`
	CurrentStatus     string             `json:"current_status"`
	Status            string             `json:"status"`
	StatusSource      string             `json:"status_source"`
	StatusReason      string             `json:"status_reason"`
	MonitorCheckedAt  *time.Time         `json:"monitor_checked_at"`
	MonitorWindowMin  int                `json:"monitor_window_minutes"`
	MonitorRequests   int64              `json:"monitor_requests"`
	MonitorErrorRate  *float64           `json:"monitor_error_rate"`
	SuccessRate24H    *float64           `json:"success_rate_24h"`
	AverageLatencyMS  *float64           `json:"average_latency_ms"`
	P90TTFTMS         *float64           `json:"p90_ttft_ms"`
	Samples24H        int64              `json:"samples_24h"`
	WindowKey         string             `json:"window_key"`
	TotalAccounts     int                `json:"total_accounts"`
	AvailableAccounts int                `json:"available_accounts"`
	ObservedAt        *time.Time         `json:"observed_at"`
	UpdatedAt         *time.Time         `json:"updated_at"`
	Timeline          []opsTimelinePoint `json:"timeline"`
	EvaluatedStatus   string             `json:"-"`
	EvaluationPoints  int                `json:"-"`
}

type opsStatusSample struct {
	Status    string
	CheckedAt time.Time
}

type radarModel struct {
	ID              string   `json:"id"`
	Label           string   `json:"label"`
	Group           string   `json:"group"`
	Average         *float64 `json:"average"`
	Count           int      `json:"count"`
	Model           string   `json:"model"`
	Effort          string   `json:"effort"`
	IQ              *float64 `json:"iq"`
	AveragePriceUSD *float64 `json:"average_price_usd"`
	AverageMinutes  *float64 `json:"average_minutes"`
	OutputTokS      *float64 `json:"output_tok_s,omitempty"`
	Passed          int      `json:"passed"`
	Total           int      `json:"total"`
	Runs24H         int      `json:"runs_24h"`
	Runs48H         int      `json:"runs_48h"`
	RunsTotal       int      `json:"runs_total"`
	FourTask        bool     `json:"-"`
}

type radarFourTaskEntry struct {
	Score               *float64 `json:"score"`
	Score100            *float64 `json:"score100"`
	Correct             *bool    `json:"correct"`
	CostUSD             *float64 `json:"cost_usd"`
	ModelElapsedSeconds *float64 `json:"model_elapsed_seconds"`
}

type radarFourTaskRow struct {
	Model    string              `json:"model"`
	Effort   string              `json:"effort"`
	Combined *radarFourTaskEntry `json:"combined"`
	Pompeii  *radarFourTaskEntry `json:"pompeii"`
	Pelican  *radarFourTaskEntry `json:"pelican"`
	Candy    *radarFourTaskEntry `json:"candy"`
}

type radarPayload struct {
	Schema          string             `json:"schema"`
	RoundID         string             `json:"round_id"`
	Models          []radarModel       `json:"models"`
	ModelIDs        []string           `json:"-"`
	ModelNames      map[string]string  `json:"model_names"`
	TaskWeights     map[string]float64 `json:"task_weights"`
	ScoreMax        float64            `json:"score_max"`
	Rows            []radarFourTaskRow `json:"rows"`
	Points          []radarModel       `json:"points"`
	UpdatedAt       time.Time          `json:"updated_at"`
	SourceUpdatedAt time.Time          `json:"source_updated_at"`
	ScoreSnapshotAt time.Time          `json:"score_snapshot_at"`
	VerifiedAt      time.Time          `json:"verified_at"`
	Runs24HTotal    int                `json:"runs_24h_total"`
	Window          string             `json:"window"`
	SpeedByModel    map[string]float64 `json:"-"`
}

func (p *radarPayload) UnmarshalJSON(data []byte) error {
	type radarPayloadAlias struct {
		Schema          string             `json:"schema"`
		RoundID         string             `json:"round_id"`
		RawModels       json.RawMessage    `json:"models"`
		ModelNames      map[string]string  `json:"model_names"`
		TaskWeights     map[string]float64 `json:"task_weights"`
		ScoreMax        float64            `json:"score_max"`
		Rows            []radarFourTaskRow `json:"rows"`
		Points          []radarModel       `json:"points"`
		UpdatedAt       time.Time          `json:"updated_at"`
		SourceUpdatedAt time.Time          `json:"source_updated_at"`
		ScoreSnapshotAt time.Time          `json:"score_snapshot_at"`
		VerifiedAt      time.Time          `json:"verified_at"`
		Runs24HTotal    int                `json:"runs_24h_total"`
		Window          string             `json:"window"`
	}
	var raw radarPayloadAlias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = radarPayload{
		Schema:          raw.Schema,
		RoundID:         raw.RoundID,
		ModelNames:      raw.ModelNames,
		TaskWeights:     raw.TaskWeights,
		ScoreMax:        raw.ScoreMax,
		Rows:            raw.Rows,
		Points:          raw.Points,
		UpdatedAt:       raw.UpdatedAt,
		SourceUpdatedAt: raw.SourceUpdatedAt,
		ScoreSnapshotAt: raw.ScoreSnapshotAt,
		VerifiedAt:      raw.VerifiedAt,
		Runs24HTotal:    raw.Runs24HTotal,
		Window:          raw.Window,
	}
	trimmed := strings.TrimSpace(string(raw.RawModels))
	if trimmed != "" && trimmed != "null" {
		var legacyModels []radarModel
		if err := json.Unmarshal(raw.RawModels, &legacyModels); err == nil {
			p.Models = legacyModels
		} else {
			var modelIDs []string
			if err := json.Unmarshal(raw.RawModels, &modelIDs); err == nil {
				p.ModelIDs = modelIDs
			}
		}
	}
	return nil
}

func isSlashCommand(message string) bool {
	message = strings.TrimSpace(message)
	return strings.HasPrefix(message, "/") && !strings.ContainsAny(message, "\r\n") && len([]rune(message)) <= 120
}

func commandAlias(message string, aliases []string) bool {
	message = strings.TrimSpace(message)
	for _, alias := range aliases {
		if strings.EqualFold(message, strings.TrimSpace(alias)) {
			return true
		}
	}
	return false
}

// parseDurableJobCommand keeps long-lived work explicit at the transport
// boundary. Ordinary prose is deliberately not parsed here; it remains a
// normal conversation and can later be promoted to a job by the model/router.
// The slash forms are stable and easy to discover for QQ users:
//
//	/任务 <目标>                  create and start a job
//	/长期任务 <目标>              create and start a job
//	/暂停任务 <id>                pause
//	/继续任务 <id>                resume
//	/取消任务 <id>                cancel
//	/重试任务 <id>                retry a failed/unknown job
//	/批准任务 <id>                approve a high-risk job
//	/任务改为 <id> <新目标>       replace the encrypted goal
func parseDurableJobCommand(message string) (coreDirectCommand, bool) {
	if !isSlashCommand(message) {
		return coreDirectCommand{}, false
	}
	text := strings.TrimSpace(message)
	parts := strings.Fields(text)
	if len(parts) == 0 {
		return coreDirectCommand{}, false
	}
	alias := strings.TrimPrefix(parts[0], "/")
	alias = strings.TrimSpace(alias)
	create := alias == "任务" || alias == "长期任务"
	if create {
		goal := strings.TrimSpace(strings.TrimPrefix(text, parts[0]))
		if goal == "" {
			return coreDirectCommand{}, false
		}
		return coreDirectCommand{Kind: directCommandDurableJob, DurableJobAction: "create", DurableJobGoal: goal}, true
	}
	action := map[string]string{
		"暂停任务": "pause", "继续任务": "resume", "取消任务": "cancel", "重试任务": "retry", "批准任务": "approve", "同意任务": "approve",
	}[alias]
	if action != "" && len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
		return coreDirectCommand{Kind: directCommandDurableJob, DurableJobAction: action, DurableJobID: strings.TrimSpace(parts[1])}, true
	}
	if alias == "任务改为" || alias == "修改任务" {
		if len(parts) < 3 || strings.TrimSpace(parts[1]) == "" {
			return coreDirectCommand{}, false
		}
		goal := strings.TrimSpace(strings.TrimPrefix(text, parts[0]))
		goal = strings.TrimSpace(strings.TrimPrefix(goal, parts[1]))
		if goal == "" {
			return coreDirectCommand{}, false
		}
		return coreDirectCommand{Kind: directCommandDurableJob, DurableJobAction: "update", DurableJobID: strings.TrimSpace(parts[1]), DurableJobGoal: goal}, true
	}
	return coreDirectCommand{}, false
}

func canonicalStatusName(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(value)), " "))
}

type opsFlightCall struct {
	wg     sync.WaitGroup
	groups []opsGroup
	err    error
}

type opsFlightGroup struct {
	mu    sync.Mutex
	calls map[string]*opsFlightCall
}

func (g *opsFlightGroup) Do(key string, fn func() ([]opsGroup, error)) ([]opsGroup, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = map[string]*opsFlightCall{}
	}
	if call, ok := g.calls[key]; ok {
		g.mu.Unlock()
		call.wg.Wait()
		return append([]opsGroup(nil), call.groups...), call.err
	}
	call := &opsFlightCall{}
	call.wg.Add(1)
	g.calls[key] = call
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		call.wg.Done()
	}()
	call.groups, call.err = fn()
	return append([]opsGroup(nil), call.groups...), call.err
}

var opsFetchFlight opsFlightGroup

func (a *AgentRuntime) cachedOPSGroups(cacheKey string) ([]opsGroup, bool) {
	if a == nil || cacheKey == "" {
		return nil, false
	}
	a.opsCacheMu.Lock()
	cached := a.opsCache
	a.opsCacheMu.Unlock()
	if cached.key != cacheKey || len(cached.groups) == 0 {
		return nil, false
	}
	age := time.Since(cached.fetchedAt)
	if age <= opsMemoryCacheTTL {
		return append([]opsGroup(nil), cached.groups...), true
	}
	if age <= opsStaleFallbackTTL {
		return append([]opsGroup(nil), cached.groups...), false
	}
	return nil, false
}

func (a *AgentRuntime) resolveCoreDirectCommand(ctx context.Context, message string) (coreDirectCommand, bool) {
	return a.resolveCoreDirectCommandInternal(ctx, message, true)
}

func (a *AgentRuntime) resolveCoreDirectCommandInternal(ctx context.Context, message string, explicitSlash bool) (coreDirectCommand, bool) {
	parts := strings.Fields(message)
	if len(parts) > 0 && parts[0] == "/绑定账号" {
		code := ""
		if len(parts) == 2 {
			code = parts[1]
		}
		return coreDirectCommand{Kind: directCommandAccountBind, AffiliateCode: code}, true
	}
	if !isSlashCommand(message) {
		return coreDirectCommand{}, false
	}
	if command, ok := parseDurableJobCommand(message); ok {
		return command, true
	}
	var affiliate affiliatePolicy
	if err := a.integrationConfig(ctx, "affiliate_policy", &affiliate); err == nil && affiliate.Enabled {
		trimmed := strings.TrimSpace(message)
		if commandAlias(trimmed, affiliate.BindAliases) || strings.HasPrefix(strings.ToLower(trimmed), "/绑定 ") {
			code := ""
			parts := strings.Fields(trimmed)
			if len(parts) == 2 {
				code = parts[1]
			}
			return coreDirectCommand{Kind: directCommandAffiliateBind, AffiliateCode: code, AffiliatePolicy: affiliate}, true
		}
		if commandAlias(trimmed, affiliate.LinkAliases) {
			return coreDirectCommand{Kind: directCommandAffiliateLink, AffiliatePolicy: affiliate}, true
		}
		if commandAlias(trimmed, affiliate.PointsAliases) {
			return coreDirectCommand{Kind: directCommandAffiliatePoints, AffiliatePolicy: affiliate}, true
		}
		if commandAlias(trimmed, affiliate.CheckInAliases) {
			return coreDirectCommand{Kind: directCommandCheckIn, AffiliatePolicy: affiliate}, true
		}
		if commandAlias(trimmed, affiliate.RedeemAliases) {
			return coreDirectCommand{Kind: directCommandPointsRedeem, AffiliatePolicy: affiliate}, true
		}
		if commandAlias(trimmed, affiliate.LotteryAliases) {
			return coreDirectCommand{Kind: directCommandLottery, AffiliatePolicy: affiliate}, true
		}
	}
	var policy opsPolicy
	if err := a.integrationConfig(ctx, "ops_policy", &policy); err != nil {
		return coreDirectCommand{}, false
	}
	if policy.Enabled && commandAlias(message, policy.CommandAliases) {
		return coreDirectCommand{Kind: directCommandOPSAll, Policy: policy}, true
	}
	if policy.Enabled && policy.RadarEnabled {
		trimmed := strings.TrimSpace(message)
		if commandAlias(trimmed, policy.RadarCommandAliases) {
			return coreDirectCommand{Kind: directCommandRadar, Policy: policy}, true
		}
		if fields := strings.Fields(trimmed); len(fields) >= 2 && commandAlias(fields[0], policy.RadarCommandAliases) {
			sub := strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
			return coreDirectCommand{Kind: directCommandRadar, RadarSubcommand: sub, Policy: policy}, true
		}
	}
	if !policy.Enabled {
		return coreDirectCommand{}, false
	}
	requested := canonicalStatusName(strings.TrimPrefix(strings.TrimSpace(message), "/"))
	if requested == "" {
		return coreDirectCommand{}, false
	}
	cacheKey := strings.TrimSpace(policy.StatusURL)
	groups, fresh := a.cachedOPSGroups(cacheKey)
	for _, group := range groups {
		if canonicalStatusName(group.Name) == requested {
			return coreDirectCommand{
				Kind: directCommandOPSGroup, Group: group.Name,
				Groups: groups, Policy: policy,
			}, true
		}
	}
	// Never fire a blocking live OPS HTTP fetch on ordinary addressed chat text;
	// only fetch live for explicit "/..." commands with a short group-like name.
	if !explicitSlash || fresh || len(strings.Fields(requested)) > 3 || len([]rune(requested)) > 40 {
		return coreDirectCommand{}, false
	}
	liveGroups, err := a.fetchOPSGroups(ctx, policy)
	if err != nil {
		return coreDirectCommand{}, false
	}
	for _, group := range liveGroups {
		if canonicalStatusName(group.Name) == requested {
			return coreDirectCommand{
				Kind: directCommandOPSGroup, Group: group.Name,
				Groups: liveGroups, Policy: policy,
			}, true
		}
	}
	return coreDirectCommand{}, false
}

// resolveAddressedCoreDirectCommand accepts the same command aliases after a
// platform has already established that the user explicitly addressed ErDai.
// This covers adapters such as OneBot that remove the @ segment before Core
// sees the message, while keeping bare words out of ordinary group chat.
func (a *AgentRuntime) resolveAddressedCoreDirectCommand(ctx context.Context, message string) (coreDirectCommand, bool) {
	message = strings.TrimSpace(message)
	if message == "" || isSlashCommand(message) || strings.ContainsAny(message, "\r\n") || len([]rune(message)) > 120 {
		return coreDirectCommand{}, false
	}
	return a.resolveCoreDirectCommandInternal(ctx, "/"+message, false)
}

func (a *AgentRuntime) fetchOPSGroups(ctx context.Context, policy opsPolicy) ([]opsGroup, error) {
	opsToken := a.getOpsToken()
	if opsToken == "" {
		return nil, errors.New("OPS status is not configured")
	}
	statusURL, err := url.Parse(policy.StatusURL)
	if err != nil || !validOPSStatusURL(statusURL) {
		return nil, errors.New("OPS status URL is invalid")
	}
	cacheKey := strings.TrimSpace(policy.StatusURL)
	if cached, fresh := a.cachedOPSGroups(cacheKey); fresh && len(cached) > 0 {
		return cached, nil
	}
	flightKey := fmt.Sprintf("%p|%s", a, cacheKey)
	return opsFetchFlight.Do(flightKey, func() ([]opsGroup, error) {
		if cached, fresh := a.cachedOPSGroups(cacheKey); fresh && len(cached) > 0 {
			return cached, nil
		}
		targetURL := *statusURL
		useHeaderOnly := strings.HasSuffix(strings.TrimRight(strings.ToLower(targetURL.Path), "/"), "/api/ohlao/group-status")
		if !useHeaderOnly {
			query := targetURL.Query()
			query.Set("token", opsToken)
			targetURL.RawQuery = query.Encode()
		}
		timeout := policy.RequestTimeoutSeconds
		if timeout < 1 || timeout > 30 {
			timeout = 10
		}
		requestCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		defer cancel()
		request, reqErr := http.NewRequestWithContext(requestCtx, http.MethodGet, targetURL.String(), nil)
		if reqErr != nil {
			return nil, errors.New(redactConnectorError(reqErr))
		}
		request.Header.Set("Accept", "application/json")
		request.Header.Set("X-Ops-Status-Token", opsToken)
		request.Header.Set("User-Agent", "ErDai-Agent-OPS/"+erdaiRuntimeVersion)
		response, doErr := a.client.Do(request)
		if doErr != nil {
			if stale, _ := a.cachedOPSGroups(cacheKey); len(stale) > 0 {
				return stale, nil
			}
			return nil, errors.New(redactConnectorError(doErr))
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			if stale, _ := a.cachedOPSGroups(cacheKey); len(stale) > 0 {
				return stale, nil
			}
			return nil, fmt.Errorf("OPS returned HTTP %d", response.StatusCode)
		}
		var payload struct {
			Data json.RawMessage `json:"data"`
		}
		if decodeErr := json.NewDecoder(io.LimitReader(response.Body, maxToolBody)).Decode(&payload); decodeErr != nil {
			return nil, decodeErr
		}
		groups, generatedAt, parseErr := decodeOPSGroupsPayload(payload.Data)
		if parseErr != nil {
			return nil, parseErr
		}
		for index := range groups {
			group := &groups[index]
			// The direct v2 OPS endpoint uses group_name/status; the bridge uses
			// name/current_status. Normalize both contracts before command formatting.
			if strings.TrimSpace(group.Name) == "" {
				group.Name = strings.TrimSpace(group.GroupName)
			}
			if strings.TrimSpace(group.CurrentStatus) == "" {
				group.CurrentStatus = strings.TrimSpace(group.Status)
			}
			if group.ObservedAt == nil && generatedAt != nil {
				group.ObservedAt = generatedAt
			}
		}
		a.recordAndEvaluateOPSGroups(ctx, groups, policy)
		if a != nil && len(groups) > 0 {
			a.opsCacheMu.Lock()
			a.opsCache = opsGroupsCacheEntry{
				key:       cacheKey,
				groups:    append([]opsGroup(nil), groups...),
				fetchedAt: time.Now(),
			}
			a.opsCacheMu.Unlock()
		}
		return groups, nil
	})
}

func decodeOPSGroupsPayload(raw json.RawMessage) ([]opsGroup, *time.Time, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil, nil
	}
	var direct []opsGroup
	if err := json.Unmarshal(raw, &direct); err == nil {
		return direct, nil, nil
	}
	var wrapped struct {
		Items       []opsGroup `json:"items"`
		GeneratedAt *time.Time `json:"generated_at"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, nil, err
	}
	return wrapped.Items, wrapped.GeneratedAt, nil
}

func validOPSStatusURL(statusURL *url.URL) bool {
	if statusURL == nil || statusURL.Host == "" {
		return false
	}
	if statusURL.Scheme == "https" {
		return true
	}
	if statusURL.Scheme != "http" {
		return false
	}
	// Private HTTP is accepted for an operator-owned internal monitor. Public
	// HTTP is rejected so a policy typo cannot send the OPS token in cleartext.
	ip := net.ParseIP(statusURL.Hostname())
	if ip == nil {
		return false
	}
	if ip.IsPrivate() || ip.IsLoopback() {
		return true
	}
	if ipv4 := ip.To4(); ipv4 != nil && ipv4[0] == 100 && ipv4[1] >= 64 && ipv4[1] <= 127 {
		return true
	}
	return false
}

func (a *AgentRuntime) startOPSStatusWorker(ctx context.Context) {
	if a == nil || a.getOpsToken() == "" {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		for {
			var policy opsPolicy
			if err := a.integrationConfig(ctx, "ops_policy", &policy); err != nil {
				if ctx.Err() != nil {
					return
				}
				retryTimer := time.NewTimer(15 * time.Second)
				select {
				case <-ctx.Done():
					retryTimer.Stop()
					return
				case <-retryTimer.C:
					continue
				}
			}
			interval := policy.EvaluationPollSeconds
			if interval < 15 || interval > 300 {
				interval = 60
			}
			timer := time.NewTimer(time.Duration(interval) * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				if policy.Enabled && strings.TrimSpace(policy.StatusURL) != "" {
					if parsed, parseErr := url.Parse(policy.StatusURL); parseErr == nil &&
						strings.HasSuffix(strings.TrimRight(strings.ToLower(parsed.Path), "/"), "/api/ohlao/group-status") {
						// ohlao-ops maintains its own rolling 15m/1h window; avoid idle 60s SQLite writes.
						continue
					}
					_, _ = a.fetchOPSGroups(ctx, policy)
				}
			}
		}
	}()
}

func normalizeOPSStatus(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "operational":
		return "operational"
	case "degraded":
		return "degraded"
	case "error", "failed", "unavailable":
		return "error"
	case "observing":
		return "observing"
	case "idle":
		return "idle"
	default:
		return "unknown"
	}
}

func evaluateOPSWindow(samples []opsStatusSample, previousStatus string) (string, int) {
	if len(samples) == 0 {
		return "unknown", 0
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].CheckedAt.Before(samples[j].CheckedAt) })
	hasOperational, hasDegraded, allErrors := false, false, true
	for _, sample := range samples {
		switch normalizeOPSStatus(sample.Status) {
		case "operational":
			hasOperational = true
			allErrors = false
		case "degraded":
			hasDegraded = true
			allErrors = false
		case "error":
		default:
			allErrors = false
		}
	}
	if hasOperational {
		return "operational", len(samples)
	}
	if hasDegraded {
		return "degraded", len(samples)
	}
	if allErrors && normalizeOPSStatus(previousStatus) == "error" {
		return "error", len(samples)
	}
	if allErrors {
		return "observing", len(samples)
	}
	return "unknown", len(samples)
}

func (a *AgentRuntime) recordAndEvaluateOPSGroups(ctx context.Context, groups []opsGroup, policy opsPolicy) {
	if a == nil || a.db == nil || len(groups) == 0 {
		return
	}
	now := time.Now().UTC()
	legacyIndices := make([]int, 0, len(groups))
	for index := range groups {
		group := &groups[index]
		source := strings.ToLower(strings.TrimSpace(group.StatusSource))
		if source == "passive_monitor" || source == "usage_window" {
			// Sub2API V2 / ohlao-ops already evaluates the rolling window. Do not
			// re-evaluate its minute buckets with the legacy active-probe rules.
			group.EvaluatedStatus = normalizeOPSStatus(group.CurrentStatus)
			group.EvaluationPoints = len(group.Timeline)
			continue
		}
		legacyIndices = append(legacyIndices, index)
	}
	if len(legacyIndices) == 0 {
		return
	}
	if tx, txErr := a.db.BeginTx(ctx, nil); txErr == nil {
		if stmt, prepErr := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO agent_ops_status_samples
			(group_name, status, checked_at, source) VALUES (?, ?, ?, ?)`); prepErr == nil {
			for _, index := range legacyIndices {
				group := &groups[index]
				for _, point := range group.Timeline {
					normStatus := normalizeOPSStatus(point.Status)
					if point.CheckedAt == nil || normStatus == "unknown" {
						continue
					}
					_, _ = stmt.ExecContext(ctx, group.Name, normStatus, point.CheckedAt.UTC().Format(time.RFC3339Nano), "ops_timeline")
				}
				if normCurr := normalizeOPSStatus(group.CurrentStatus); group.UpdatedAt != nil && normCurr != "unknown" {
					_, _ = stmt.ExecContext(ctx, group.Name, normCurr, group.UpdatedAt.UTC().Format(time.RFC3339Nano), "ops_current")
				}
			}
			_ = stmt.Close()
		}
		_, _ = tx.ExecContext(ctx, "DELETE FROM agent_ops_status_samples WHERE checked_at < ?", now.Add(-24*time.Hour).Format(time.RFC3339Nano))
		_ = tx.Commit()
	}
	readDB := a.readOrPrimaryDB()
	windowMinutes := policy.EvaluationWindowMinutes
	if windowMinutes < 1 || windowMinutes > 60 {
		windowMinutes = 5
	}
	for _, index := range legacyIndices {
		group := &groups[index]
		reference := groupReferenceTime(*group)
		cutoff := reference.Add(-time.Duration(windowMinutes) * time.Minute)
		rows, err := readDB.QueryContext(ctx, `SELECT status, checked_at FROM agent_ops_status_samples
			WHERE group_name = ? AND checked_at > ? AND checked_at <= ? ORDER BY checked_at`,
			group.Name, cutoff.Format(time.RFC3339Nano), reference.Format(time.RFC3339Nano))
		if err != nil {
			continue
		}
		samples := []opsStatusSample{}
		for rows.Next() {
			var sample opsStatusSample
			var checkedAt string
			if rows.Scan(&sample.Status, &checkedAt) == nil {
				if parsed, parseErr := time.Parse(time.RFC3339Nano, checkedAt); parseErr == nil {
					sample.CheckedAt = parsed
					samples = append(samples, sample)
				}
			}
		}
		rows.Close()
		var previousStatus string
		_ = readDB.QueryRowContext(ctx, `SELECT status FROM agent_ops_status_samples
			WHERE group_name = ? AND checked_at <= ? ORDER BY checked_at DESC LIMIT 1`,
			group.Name, cutoff.Format(time.RFC3339Nano)).Scan(&previousStatus)
		group.EvaluatedStatus, group.EvaluationPoints = evaluateOPSWindow(samples, previousStatus)
		if group.EvaluatedStatus == "unknown" {
			group.EvaluatedStatus = normalizeOPSStatus(group.CurrentStatus)
		}
	}
}

func groupReferenceTime(group opsGroup) time.Time {
	var latest time.Time
	if group.UpdatedAt != nil {
		latest = group.UpdatedAt.UTC()
	}
	for _, point := range group.Timeline {
		if point.CheckedAt != nil && point.CheckedAt.After(latest) {
			latest = point.CheckedAt.UTC()
		}
	}
	if latest.IsZero() {
		latest = time.Now().UTC()
	}
	return latest
}

func (a *AgentRuntime) queryOPS(ctx context.Context, groupName string) (toolResult, error) {
	return a.executeUnifiedMCPOPSStatus(ctx, groupName)
}

func formatOPSCardDisplay(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return trimmed
	}
	return strings.TrimRight(parsed.Host+parsed.Path, "/")
}

func (a *AgentRuntime) queryOPSNative(ctx context.Context, groupName string) (toolResult, error) {
	var policy opsPolicy
	if err := a.integrationConfig(ctx, "ops_policy", &policy); err != nil || !policy.Enabled {
		return toolResult{}, errors.New("OPS status is disabled")
	}
	if strings.TrimSpace(policy.StatusURL) == "" && strings.TrimSpace(policy.CardPageURL) != "" {
		title := strings.TrimSpace(policy.StatusTitle)
		if title == "" {
			title = "渠道监控"
		}
		text := fmt.Sprintf("📡 %s\n当前状态接口未开启轮询，实时监控请直接查看看板：\n🌐 %s", title, formatOPSCardDisplay(policy.CardPageURL))
		encoded, _ := json.Marshal(map[string]any{"ok": true, "result": text})
		return toolResult{Content: string(encoded)}, nil
	}
	groups, err := a.fetchOPSGroups(ctx, policy)
	if err != nil {
		return toolResult{}, err
	}
	text := ""
	if strings.TrimSpace(groupName) == "" {
		text = formatOPSAll(groups, policy)
	} else {
		for _, group := range groups {
			if canonicalStatusName(group.Name) == canonicalStatusName(groupName) {
				text = formatOPSGroup(group, policy)
				break
			}
		}
		if text == "" {
			return toolResult{}, errors.New("OPS group was not found")
		}
	}
	encoded, _ := json.Marshal(map[string]any{"ok": true, "result": text})
	return toolResult{Content: string(encoded)}, nil
}

func currentOPSStatus(group opsGroup) string {
	source := strings.ToLower(strings.TrimSpace(group.StatusSource))
	if source == "usage_window" {
		if status := normalizeOPSStatus(group.CurrentStatus); status != "unknown" && status != "idle" {
			return status
		}
		return "observing"
	}
	if source == "passive_monitor" {
		if status := latestOPSPassiveStatus(group.Timeline); status != "unknown" && status != "idle" {
			return status
		}
		return normalizeOPSStatus(group.CurrentStatus)
	}
	if strings.TrimSpace(group.EvaluatedStatus) != "" {
		return normalizeOPSStatus(group.EvaluatedStatus)
	}
	if strings.TrimSpace(group.CurrentStatus) != "" {
		return normalizeOPSStatus(group.CurrentStatus)
	}
	if len(group.Timeline) > 0 {
		return normalizeOPSStatus(group.Timeline[0].Status)
	}
	return "unknown"
}

func opsMultiplier(group opsGroup, configured map[string]float64) (float64, bool) {
	if group.RateMultiplier != nil {
		return *group.RateMultiplier, true
	}
	if group.Multiplier != nil {
		return *group.Multiplier, true
	}
	value, ok := configured[group.Name]
	return value, ok
}

func formatMultiplier(value float64, ok bool) string {
	if !ok {
		return "未知"
	}
	return strconv.FormatFloat(value, 'f', -1, 64) + "x"
}

func latestOPSUpdate(groups []opsGroup) time.Time {
	var latest time.Time
	for _, group := range groups {
		candidate := group.UpdatedAt
		if candidate == nil {
			candidate = group.MonitorCheckedAt
		}
		if candidate == nil {
			candidate = group.ObservedAt
		}
		if candidate == nil && len(group.Timeline) > 0 {
			candidate = group.Timeline[len(group.Timeline)-1].CheckedAt
		}
		if candidate != nil && candidate.After(latest) {
			latest = *candidate
		}
	}
	if latest.IsZero() {
		latest = time.Now()
	}
	return latest
}

func chinaTime(value time.Time) string {
	zone := time.FixedZone("Asia/Shanghai", 8*60*60)
	return value.In(zone).Format("01-02 15:04")
}

func formatOPSAll(groups []opsGroup, policy opsPolicy) string {
	groups = visibleOPSAllGroups(groups)
	sort.Slice(groups, func(i, j int) bool {
		ri, rj := opsGroupVendorRank(groups[i].Name), opsGroupVendorRank(groups[j].Name)
		if ri != rj {
			return ri < rj
		}
		return groups[i].Name < groups[j].Name
	})
	title := strings.TrimSpace(policy.StatusTitle)
	if title == "" {
		title = "渠道监控"
	}
	lines := []string{fmt.Sprintf("📡 %s  %s", title, chinaTime(latestOPSUpdate(groups))), "━━━━━━━━━━━━"}
	if len(groups) == 0 {
		lines = append(lines, "暂无已配置监控的分组")
	}
	for _, group := range groups {
		name := strings.Join(strings.Fields(group.Name), " ")
		if name == "" {
			continue
		}
		icon, status := formatOPSEvaluation(currentOPSStatus(group))
		multiplier, ok := opsMultiplier(group, policy.GroupMultipliers)
		line := fmt.Sprintf("%s %s  %s", icon, name, status)
		if availability := formatOPSAvailability(group); availability != "" {
			line += "  " + availability
		}
		line += "  " + formatMultiplier(multiplier, ok)
		if timeline := formatOPSTimeline(group.Timeline); timeline != "" {
			line += "  " + timeline
		}
		lines = append(lines, line)
	}
	lines = append(lines, "━━━━━━━━━━━━")
	if policy.ShowMultiplierNote {
		lines = append(lines, "💰 倍率越低越便宜")
	}
	if cardDisplay := formatOPSCardDisplay(policy.CardPageURL); cardDisplay != "" {
		lines = append(lines, "🌐 实时看板："+cardDisplay)
	}
	lines = append(lines, "🔎 /渠道查看，单组发 /名称，评分发 /雷达")
	return strings.Join(lines, "\n")
}

func formatOPSAvailability(group opsGroup) string {
	errorRate := group.MonitorErrorRate
	if strings.EqualFold(strings.TrimSpace(group.StatusSource), "passive_monitor") && len(group.Timeline) > 0 {
		latest := group.Timeline[len(group.Timeline)-1]
		if latest.ErrorRate != nil {
			errorRate = latest.ErrorRate
		}
	}
	if errorRate == nil {
		return ""
	}
	rate := *errorRate
	if rate < 0 {
		rate = 0
	}
	if rate > 1 {
		rate = 1
	}
	return fmt.Sprintf("可用率 %.1f%%", (1-rate)*100)
}

func latestOPSPassiveStatus(points []opsTimelinePoint) string {
	if len(points) == 0 {
		return "unknown"
	}
	return normalizeOPSStatus(points[len(points)-1].Status)
}

func formatOPSTimeline(points []opsTimelinePoint) string {
	if len(points) == 0 {
		return ""
	}
	const maxPoints = 3
	if len(points) > maxPoints {
		points = points[len(points)-maxPoints:]
	}
	icons := make([]string, 0, len(points))
	for _, point := range points {
		switch normalizeOPSStatus(point.Status) {
		case "operational":
			icons = append(icons, "🟢")
		case "degraded":
			icons = append(icons, "🟡")
		case "error":
			icons = append(icons, "🔴")
		case "observing":
			icons = append(icons, "⚪")
		case "idle":
			icons = append(icons, "⬜")
		default:
			icons = append(icons, "⚫")
		}
	}
	return strings.Join(icons, "")
}

func visibleOPSAllGroups(groups []opsGroup) []opsGroup {
	visible := make([]opsGroup, 0, len(groups))
	for _, group := range groups {
		source := strings.ToLower(strings.TrimSpace(group.StatusSource))
		if strings.EqualFold(strings.TrimSpace(group.StatusReason), "no_probe_configured") &&
			source != "usage_window" && source != "passive_monitor" {
			continue
		}
		visible = append(visible, group)
	}
	return visible
}

func formatOPSGroup(group opsGroup, policy opsPolicy) string {
	name := strings.Join(strings.Fields(group.Name), " ")
	icon, status := formatOPSEvaluation(currentOPSStatus(group))
	windowMinutes := policy.EvaluationWindowMinutes
	if windowMinutes < 1 || windowMinutes > 60 {
		windowMinutes = 5
	}
	success := "暂无数据"
	if group.SuccessRate24H != nil {
		success = strconv.FormatFloat(*group.SuccessRate24H, 'f', 1, 64) + "%"
	}
	latency := "暂无数据"
	latencyLabel := "平均延迟"
	if group.AverageLatencyMS != nil {
		if *group.AverageLatencyMS >= 1000 {
			latency = strconv.FormatFloat(*group.AverageLatencyMS/1000, 'f', 1, 64) + "s"
		} else {
			latency = strconv.FormatFloat(*group.AverageLatencyMS, 'f', 0, 64) + "ms"
		}
	} else if group.P90TTFTMS != nil {
		latencyLabel = "首字P90延迟"
		if *group.P90TTFTMS >= 1000 {
			latency = strconv.FormatFloat(*group.P90TTFTMS/1000, 'f', 1, 64) + "s"
		} else {
			latency = strconv.FormatFloat(*group.P90TTFTMS, 'f', 0, 64) + "ms"
		}
	}
	points := policy.TimelinePoints
	if points < 1 || points > 3 {
		points = 3
	}
	source := strings.ToLower(strings.TrimSpace(group.StatusSource))
	isChronological := source == "passive_monitor" || source == "usage_window" || strings.EqualFold(strings.TrimSpace(group.WindowKey), "1h")
	visible := group.Timeline
	if len(visible) > points {
		if isChronological {
			visible = visible[len(visible)-points:]
		} else {
			visible = visible[:points]
		}
	}
	trend := make([]string, points)
	for index := range trend {
		trend[index] = "⬛"
	}
	if isChronological {
		offset := points - len(visible)
		for index, point := range visible {
			trend[offset+index] = formatOPSTimeline([]opsTimelinePoint{point})
		}
	} else {
		for index, point := range visible {
			trend[points-1-index] = formatOPSTimeline([]opsTimelinePoint{point})
		}
	}
	multiplier, ok := opsMultiplier(group, policy.GroupMultipliers)
	evaluationLabel := fmt.Sprintf("%d分钟评估", windowMinutes)
	availabilityWindowLabel := "近15分钟"
	windowLabel := fmt.Sprintf("最近%d分钟·单格=5分钟", points*5)
	if source == "usage_window" || strings.EqualFold(strings.TrimSpace(group.WindowKey), "1h") || group.MonitorWindowMin == 60 {
		evaluationLabel = "近1小时状态"
		availabilityWindowLabel = "近1小时"
		windowLabel = "最近1小时窗口末段"
	} else if source == "passive_monitor" {
		evaluationLabel = "近15分钟状态"
		windowLabel = "最近15分钟·单格=5分钟"
	}
	availability := formatOPSAvailability(group)
	if availability == "" {
		availability = "可用率：暂无数据"
	}
	return strings.Join([]string{
		fmt.Sprintf("📊 %s 状态", name), "━━━━━━━━━━━━",
		fmt.Sprintf("%s %s：%s", icon, evaluationLabel, status),
		fmt.Sprintf("📈 %s%s", availabilityWindowLabel, availability),
		fmt.Sprintf("📈 近24h成功率：%s", success),
		fmt.Sprintf("⏱ %s：%s", latencyLabel, latency),
		"📉 近况：", strings.Join(trend, ""),
		fmt.Sprintf("🟢可用 🟡波动 🔴故障 ⚪观察 ⬛无数据 · %s", windowLabel),
		fmt.Sprintf("💰 倍率：%s", formatMultiplier(multiplier, ok)),
	}, "\n")
}

func formatOPSEvaluation(status string) (string, string) {
	switch normalizeOPSStatus(status) {
	case "operational":
		return "🟢", "可用"
	case "degraded":
		return "🟡", "波动"
	case "observing":
		return "⚪", "观察中"
	default:
		return "🔴", "暂不可用"
	}
}

const defaultCodexRadarSpeedURL = "https://speed-api.codexradar.com/api/agent-speed/public/models?window=5m&source=all"

func (a *AgentRuntime) fetchRadarSpeeds(ctx context.Context, policy opsPolicy, radarURL *url.URL) map[string]float64 {
	rawURL := strings.TrimSpace(policy.RadarSpeedURL)
	if rawURL == "" && radarURL != nil {
		host := strings.ToLower(strings.TrimSpace(radarURL.Hostname()))
		if host == "codexradar.com" || strings.HasSuffix(host, ".codexradar.com") {
			rawURL = defaultCodexRadarSpeedURL
		}
	}
	if rawURL == "" {
		return nil
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil
	}
	speedCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(speedCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ErDai-Agent-Radar/"+erdaiRuntimeVersion)
	resp, err := a.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	var payload struct {
		Items []struct {
			Model      string  `json:"model"`
			OutputTokS float64 `json:"outputTokS"`
			LowSample  bool    `json:"lowSample"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&payload); err != nil {
		return nil
	}
	speeds := make(map[string]float64, len(payload.Items))
	for _, item := range payload.Items {
		key := strings.ToLower(strings.TrimSpace(item.Model))
		if key == "" || item.OutputTokS <= 0 || item.LowSample {
			continue
		}
		speeds[key] = item.OutputTokS
	}
	if len(speeds) == 0 {
		return nil
	}
	return speeds
}

func (a *AgentRuntime) queryRadar(ctx context.Context, policy opsPolicy) (toolResult, error) {
	return a.queryRadarWithArg(ctx, policy, "")
}

func (a *AgentRuntime) querySingleSourceRadar(ctx context.Context, policy opsPolicy) (toolResult, error) {
	if !policy.Enabled || !policy.RadarEnabled {
		return toolResult{}, errors.New("model radar is disabled")
	}
	radarURL, err := url.Parse(policy.RadarURL)
	if err != nil || radarURL.Scheme != "https" || radarURL.Host == "" {
		return toolResult{}, errors.New("model radar URL is invalid")
	}
	timeout := policy.RequestTimeoutSeconds
	if timeout < 1 || timeout > 30 {
		timeout = 10
	}
	requestCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, radarURL.String(), nil)
	if err != nil {
		return toolResult{}, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "ErDai-Agent-Radar/"+erdaiRuntimeVersion)
	response, err := a.client.Do(request)
	if err != nil {
		return toolResult{}, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return toolResult{}, fmt.Errorf("model radar returned HTTP %d", response.StatusCode)
	}
	var payload radarPayload
	if err := json.NewDecoder(io.LimitReader(response.Body, maxToolBody)).Decode(&payload); err != nil {
		return toolResult{}, err
	}
	payload.SpeedByModel = a.fetchRadarSpeeds(ctx, policy, radarURL)
	text, err := formatRadar(payload, policy, radarURL.Host)
	if err != nil {
		return toolResult{}, err
	}
	encoded, _ := json.Marshal(map[string]any{"ok": true, "result": text})
	return toolResult{Content: string(encoded)}, nil
}

func radarOptionalFloat(ptr *float64) (float64, bool) {
	if ptr == nil || math.IsNaN(*ptr) || math.IsInf(*ptr, 0) {
		return 0, false
	}
	return *ptr, true
}

// radarModelCompare defines a deterministic strict total order over radarModel
// values (returning -1 when a ranks ahead of b, +1 when b ranks ahead of a, 0
// when equal). Every optional pointer field maps nil deterministically to worst
// rank so transitivity is guaranteed across mixed priced/unpriced models.
func radarModelCompare(a, b radarModel) int {
	aAvg, aHasAvg := radarOptionalFloat(a.Average)
	bAvg, bHasAvg := radarOptionalFloat(b.Average)
	if aHasAvg != bHasAvg {
		if aHasAvg {
			return -1
		}
		return 1
	}
	if aHasAvg && aAvg != bAvg {
		if aAvg > bAvg {
			return -1
		}
		return 1
	}

	aPrice, aHasPrice := radarOptionalFloat(a.AveragePriceUSD)
	bPrice, bHasPrice := radarOptionalFloat(b.AveragePriceUSD)
	if aHasPrice != bHasPrice {
		if aHasPrice {
			return -1
		}
		return 1
	}
	if aHasPrice && aPrice != bPrice {
		if aPrice < bPrice {
			return -1
		}
		return 1
	}

	aMin, aHasMin := radarOptionalFloat(a.AverageMinutes)
	bMin, bHasMin := radarOptionalFloat(b.AverageMinutes)
	if aHasMin != bHasMin {
		if aHasMin {
			return -1
		}
		return 1
	}
	if aHasMin && aMin != bMin {
		if aMin < bMin {
			return -1
		}
		return 1
	}

	aSpd, aHasSpd := radarOptionalFloat(a.OutputTokS)
	if aHasSpd && aSpd <= 0 {
		aHasSpd = false
	}
	bSpd, bHasSpd := radarOptionalFloat(b.OutputTokS)
	if bHasSpd && bSpd <= 0 {
		bHasSpd = false
	}
	if aHasSpd != bHasSpd {
		if aHasSpd {
			return -1
		}
		return 1
	}
	if aHasSpd && aSpd != bSpd {
		if aSpd > bSpd {
			return -1
		}
		return 1
	}

	if a.Count != b.Count {
		if a.Count > b.Count {
			return -1
		}
		return 1
	}
	if a.Label != b.Label {
		if a.Label < b.Label {
			return -1
		}
		return 1
	}
	if a.Model != b.Model {
		if a.Model < b.Model {
			return -1
		}
		return 1
	}
	if a.Effort != b.Effort {
		if a.Effort < b.Effort {
			return -1
		}
		return 1
	}
	return 0
}

func radarModelBetter(candidate, current radarModel) bool {
	return radarModelCompare(candidate, current) < 0
}

func bestRadarModelsFromEligible(eligible []radarModel) map[string]radarModel {
	best := make(map[string]radarModel)
	for _, model := range eligible {
		family := canonicalStatusName(model.Group)
		current, exists := best[family]
		if !exists || radarModelBetter(model, current) {
			best[family] = model
		}
	}
	return best
}

func bestRadarModels(payload radarPayload, policy opsPolicy) map[string]radarModel {
	return bestRadarModelsFromEligible(eligibleRadarModels(payload, policy))
}

func eligibleRadarModels(payload radarPayload, policy opsPolicy) []radarModel {
	minimum := policy.RadarMinimumSamples
	if minimum < 1 {
		minimum = 5
	}
	allModels := normalizedRadarModels(payload)
	allowed := make(map[string]bool, len(policy.RadarFamilyOrder))
	for _, family := range policy.RadarFamilyOrder {
		if key := canonicalStatusName(family); key != "" {
			allowed[key] = true
		}
	}
	hasFullFourTask := false
	for _, model := range allModels {
		if model.FourTask && model.Total >= 4 {
			hasFullFourTask = true
			break
		}
	}
	meetsSampleGate := func(model radarModel) bool {
		if model.Average == nil {
			return false
		}
		if model.FourTask {
			if hasFullFourTask {
				return model.Total >= 4
			}
			return model.Total >= 1
		}
		return model.Count >= minimum
	}
	eligible := make([]radarModel, 0, len(allModels))
	for _, model := range allModels {
		family := canonicalStatusName(model.Group)
		if !meetsSampleGate(model) {
			continue
		}
		if len(allowed) > 0 && !allowed[family] {
			continue
		}
		eligible = append(eligible, model)
	}
	// If the upstream four-task benchmark rolled forward to a newer model
	// generation not yet listed in radarFamilyOrder, surface all graded models
	// instead of failing with "no eligible samples".
	if len(eligible) == 0 && len(payload.Rows) > 0 {
		for _, model := range allModels {
			if meetsSampleGate(model) {
				eligible = append(eligible, model)
			}
		}
	}
	return eligible
}

func fourTaskScoreFraction(entry *radarFourTaskEntry) (float64, bool) {
	if entry == nil {
		return 0, false
	}
	if entry.Score != nil {
		return *entry.Score / 100.0, true
	}
	if entry.Score100 != nil {
		return *entry.Score100 / 100.0, true
	}
	if entry.Correct != nil {
		if *entry.Correct {
			return 1.0, true
		}
		return 0.0, true
	}
	return 0, false
}

func normalizedRadarModels(payload radarPayload) []radarModel {
	if len(payload.Rows) > 0 {
		weights := payload.TaskWeights
		if len(weights) == 0 {
			weights = map[string]float64{
				"combined": 60,
				"pompeii":  45,
				"pelican":  22.5,
				"candy":    22.5,
			}
		}
		models := make([]radarModel, 0, len(payload.Rows))
		for _, row := range payload.Rows {
			entries := map[string]*radarFourTaskEntry{
				"combined": row.Combined,
				"pompeii":  row.Pompeii,
				"pelican":  row.Pelican,
				"candy":    row.Candy,
			}
			var score, totalCost, totalSecs float64
			var gradedTasks int
			hasCost, hasTime := false, false
			for key, entry := range entries {
				if entry == nil {
					continue
				}
				if frac, ok := fourTaskScoreFraction(entry); ok {
					weight := weights[key]
					if weight > 0 {
						score += frac * weight
					}
					gradedTasks++
				}
				if entry.CostUSD != nil {
					totalCost += *entry.CostUSD
					hasCost = true
				}
				if entry.ModelElapsedSeconds != nil {
					totalSecs += *entry.ModelElapsedSeconds
					hasTime = true
				}
			}
			if gradedTasks == 0 {
				continue
			}
			family := strings.TrimSpace(payload.ModelNames[row.Model])
			if family == "" {
				family = radarFamilyName(row.Model)
			}
			scoreCopy := score
			item := radarModel{
				Model:    strings.TrimSpace(row.Model),
				Effort:   strings.TrimSpace(row.Effort),
				Group:    family,
				Label:    strings.TrimSpace(family + " " + strings.TrimSpace(row.Effort)),
				Average:  &scoreCopy,
				IQ:       &scoreCopy,
				Total:    gradedTasks,
				Count:    gradedTasks,
				FourTask: true,
			}
			if hasCost {
				costCopy := totalCost
				item.AveragePriceUSD = &costCopy
			}
			if hasTime {
				mins := totalSecs / 60.0
				item.AverageMinutes = &mins
			}
			if tokS, ok := payload.SpeedByModel[strings.ToLower(strings.TrimSpace(row.Model))]; ok && tokS > 0 {
				tokSCopy := tokS
				item.OutputTokS = &tokSCopy
			}
			models = append(models, item)
		}
		return models
	}
	if len(payload.Points) == 0 {
		return payload.Models
	}
	models := make([]radarModel, 0, len(payload.Points))
	for _, point := range payload.Points {
		family := radarFamilyName(point.Model)
		point.Group = family
		point.Label = strings.TrimSpace(family + " " + point.Effort)
		point.Average = point.IQ
		// Schema 3 exposes both benchmark coverage and recent activity. IQ is
		// based on the benchmark sample, while runs_24h only says how active a
		// model/effort pair was recently. Using runs_24h as the sample gate made
		// every point disappear whenever traffic was spread across many pairs.
		point.Count = point.Total
		if point.Count == 0 {
			point.Count = point.RunsTotal
		}
		if point.Count == 0 {
			point.Count = point.Runs48H
		}
		if point.Count == 0 {
			point.Count = point.Runs24H
		}
		if tokS, ok := payload.SpeedByModel[strings.ToLower(strings.TrimSpace(point.Model))]; ok && tokS > 0 {
			tokSCopy := tokS
			point.OutputTokS = &tokSCopy
		}
		models = append(models, point)
	}
	return models
}

func radarFamilyName(model string) string {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "gpt-6.2-sol":
		return "GPT-6.2 Sol"
	case "gpt-6.2-astra":
		return "GPT-6.2 Astra"
	case "gpt-6.1-terra":
		return "GPT-6.1 Terra"
	case "gpt-6.1-sol":
		return "GPT-6.1 Sol"
	case "gpt-6-astra":
		return "GPT-6 Astra"
	case "gpt-6-sol":
		return "GPT-6 Sol"
	case "gpt-6-luna":
		return "GPT-6 Luna"
	case "gpt-5.6-sol":
		return "GPT-5.6 Sol"
	case "gpt-5.6-terra":
		return "GPT-5.6 Terra"
	case "gpt-5.6-luna":
		return "GPT-5.6 Luna"
	case "gpt-5.5":
		return "GPT-5.5"
	case "deepseek-v4-flash":
		return "DeepSeek V4 Flash"
	default:
		return strings.TrimSpace(model)
	}
}

func formatScore(value float64) string {
	return strings.TrimSuffix(strconv.FormatFloat(value, 'f', 1, 64), ".0")
}

func radarModelName(model radarModel) (string, string) {
	family := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(model.Group), " ", "-"))
	effort := strings.TrimSpace(strings.TrimPrefix(model.Label, model.Group))
	return family, effort
}

func radarMetricRecommendations(models []radarModel) []string {
	if len(models) == 0 {
		return nil
	}
	strongest := models[0]
	for _, model := range models[1:] {
		if radarModelBetter(model, strongest) {
			strongest = model
		}
	}
	lines := []string{fmt.Sprintf("· 能力优先：%s（IQ %s）", strongest.Label, formatScore(*strongest.Average))}
	balancedRatio := 0.9
	if strongest.FourTask {
		balancedRatio = 0.85
	}
	balancedFloor := *strongest.Average * balancedRatio
	if balanced, ok := cheapestRadarModel(models, balancedFloor); ok && balanced.Label != strongest.Label {
		lines = append(lines, fmt.Sprintf("· 日常均衡：%s（IQ %s · $%s）", balanced.Label,
			formatScore(*balanced.Average), formatRadarPrice(*balanced.AveragePriceUSD)))
	}
	if economical, ok := cheapestRadarModel(models, 80); ok && economical.Label != strongest.Label {
		duplicate := false
		for _, line := range lines {
			duplicate = duplicate || strings.Contains(line, "："+economical.Label+"（")
		}
		if !duplicate {
			lines = append(lines, fmt.Sprintf("· 预算优先：%s（IQ %s · $%s）", economical.Label,
				formatScore(*economical.Average), formatRadarPrice(*economical.AveragePriceUSD)))
		}
	}
	return lines
}

func cheapestRadarModel(models []radarModel, minimumIQ float64) (radarModel, bool) {
	var selected radarModel
	found := false
	for _, model := range models {
		if model.Average == nil || *model.Average < minimumIQ || model.AveragePriceUSD == nil {
			continue
		}
		if !found || *model.AveragePriceUSD < *selected.AveragePriceUSD ||
			(*model.AveragePriceUSD == *selected.AveragePriceUSD && *model.Average > *selected.Average) {
			selected = model
			found = true
		}
	}
	return selected, found
}

func formatRadarPrice(value float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(value, 'f', 2, 64), "0"), ".")
}

func radarFailureReply(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "雷达数据源响应超时了，暂时不拿旧数据糊弄你。"
	case strings.Contains(strings.ToLower(err.Error()), "no eligible samples"):
		return "雷达源已连通，但当前没有达到门槛的评测样本，暂时不乱排。"
	default:
		return "雷达数据源暂时不可用，等数据恢复后再排；不是你的指令没生效。"
	}
}

func formatRadar(payload radarPayload, policy opsPolicy, source string) (string, error) {
	eligible := eligibleRadarModels(payload, policy)
	best := bestRadarModelsFromEligible(eligible)
	models := make([]radarModel, 0, len(best))
	seen := make(map[string]bool, len(best))
	for _, family := range policy.RadarFamilyOrder {
		key := canonicalStatusName(family)
		if model, ok := best[key]; ok && !seen[key] {
			models = append(models, model)
			seen[key] = true
		}
	}
	if len(models) == 0 && len(best) > 0 {
		for _, modelID := range payload.ModelIDs {
			family := strings.TrimSpace(payload.ModelNames[modelID])
			if family == "" {
				family = radarFamilyName(modelID)
			}
			key := canonicalStatusName(family)
			if model, ok := best[key]; ok && !seen[key] {
				models = append(models, model)
				seen[key] = true
			}
		}
		if len(models) < len(best) {
			keys := make([]string, 0, len(best))
			for key := range best {
				if !seen[key] {
					keys = append(keys, key)
				}
			}
			sort.Strings(keys)
			for _, key := range keys {
				models = append(models, best[key])
				seen[key] = true
			}
		}
	}
	if len(models) == 0 {
		return "", errors.New("model radar has no eligible samples")
	}
	sort.SliceStable(models, func(i, j int) bool {
		return radarModelBetter(models[i], models[j])
	})
	medals := []string{"🥇", "🥈", "🥉"}
	if len(payload.Points) > 0 || len(payload.Rows) > 0 {
		lines := []string{"📡 Codex 雷达 · 智力效率", "━━━━━━━━━━━━"}
		hasSpeed := false
		for index, model := range models {
			medal := "·"
			if index < len(medals) {
				medal = medals[index]
			}
			line := fmt.Sprintf("%s %s  IQ %s", medal, model.Label, formatScore(*model.Average))
			details := make([]string, 0, 4)
			if model.AveragePriceUSD != nil {
				details = append(details, "$"+strconv.FormatFloat(*model.AveragePriceUSD, 'f', 2, 64))
			}
			if model.AverageMinutes != nil {
				details = append(details, formatScore(*model.AverageMinutes)+"分钟")
			}
			if model.OutputTokS != nil && *model.OutputTokS > 0 {
				hasSpeed = true
				details = append(details, strconv.FormatFloat(*model.OutputTokS, 'f', 0, 64)+" tok/s")
			}
			if !model.FourTask {
				if model.Total > 0 {
					details = append(details, strconv.Itoa(model.Total)+"题")
					if model.Runs24H > 0 {
						details = append(details, "24h "+strconv.Itoa(model.Runs24H)+"次")
					}
				} else if model.Count > 0 {
					details = append(details, strconv.Itoa(model.Count)+"次")
				}
			}
			if len(details) > 0 {
				line += " · " + strings.Join(details, " · ")
			}
			lines = append(lines, line)
		}
		if recommendations := radarMetricRecommendations(eligible); len(recommendations) > 0 {
			lines = append(lines, "━━━━━━━━━━━━", "🎯 直接结论")
			lines = append(lines, recommendations...)
		}
		updated := payload.ScoreSnapshotAt
		if updated.IsZero() {
			updated = payload.VerifiedAt
		}
		if updated.IsZero() {
			updated = payload.SourceUpdatedAt
		}
		if updated.IsZero() {
			updated = payload.UpdatedAt
		}
		if updated.IsZero() {
			updated = time.Now()
		}
		footer := "📅 " + chinaTime(updated)
		if len(payload.Rows) > 0 {
			footer = fmt.Sprintf("📊 四题复测基准 · %d档位 · %s", len(payload.Rows), chinaTime(updated))
		} else if payload.Runs24HTotal > 0 {
			footer = fmt.Sprintf("📊 近24小时 %d 次 · %s", payload.Runs24HTotal, chinaTime(updated))
		}
		sourceLine := "数据来源：CodexRadar " + source
		if hasSpeed {
			sourceLine += "（含实时吐字速度）"
		}
		lines = append(lines, "━━━━━━━━━━━━", footer, sourceLine)
		return strings.Join(lines, "\n"), nil
	}
	lines := []string{"📡 Codex 模型雷达 · 社区评分", "━━━━━━━━━━━━"}
	for index, model := range models {
		medal := "·"
		if index < len(medals) {
			medal = medals[index]
		}
		lines = append(lines, fmt.Sprintf("%s %s  %s分 · %d样本", medal, model.Label, formatScore(*model.Average), model.Count))
	}
	lines = append(lines, "━━━━━━━━━━━━", "🎯 按任务推荐（社区评分推导）")
	for _, task := range policy.RadarRecommendationOrder {
		family := policy.RadarRecommendations[task]
		model, ok := best[canonicalStatusName(family)]
		if !ok {
			continue
		}
		name, effort := radarModelName(model)
		lines = append(lines, fmt.Sprintf("· %s：%s · 推理档 %s  %s分", task, name, effort, formatScore(*model.Average)))
	}
	minimum := policy.RadarMinimumSamples
	if minimum < 1 {
		minimum = 5
	}
	updated := payload.UpdatedAt
	if updated.IsZero() {
		updated = time.Now()
	}
	lines = append(lines, "━━━━━━━━━━━━",
		fmt.Sprintf("📅 数据更新于 %s · 近24h滚动 · 样本≥%d", chinaTime(updated), minimum),
		"数据来源：Codex 雷达 "+source)
	return strings.Join(lines, "\n"), nil
}
