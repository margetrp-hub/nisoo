package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nisoo/runner"
)

var (
	tokenPoolCLIMu        sync.Mutex
	tokenPoolCLICachedAt  time.Time
	tokenPoolCLICachedMap map[string]bool
)

func invalidateTokenPoolCLICache() {
	tokenPoolCLIMu.Lock()
	tokenPoolCLICachedMap = nil
	tokenPoolCLICachedAt = time.Time{}
	tokenPoolCLIMu.Unlock()
}

func inspectCachedTokenPoolCLIs(ctx context.Context) map[string]bool {
	tokenPoolCLIMu.Lock()
	if tokenPoolCLICachedMap != nil && time.Since(tokenPoolCLICachedAt) < 30*time.Second {
		cp := make(map[string]bool, len(tokenPoolCLICachedMap))
		for k, v := range tokenPoolCLICachedMap {
			cp[k] = v
		}
		tokenPoolCLIMu.Unlock()
		return cp
	}
	tokenPoolCLIMu.Unlock()

	inspectCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	found := map[string]bool{}
	for _, item := range runner.Inspect(inspectCtx, false, "") {
		aid := strings.ToLower(strings.TrimSpace(item.ID))
		ready := strings.EqualFold(item.Status, "initialized") ||
			strings.EqualFold(item.Status, "detected") ||
			strings.EqualFold(item.Status, "ready") ||
			strings.EqualFold(item.Status, "available") ||
			strings.EqualFold(item.Status, "installed")
		found[aid] = ready
	}
	tokenPoolCLIMu.Lock()
	tokenPoolCLICachedMap = found
	tokenPoolCLICachedAt = time.Now()
	tokenPoolCLIMu.Unlock()
	return found
}

const (
	tokenPoolPath                = "/api/v1/token-pool"
	tokenPoolOrderPath           = "/api/v1/token-pool/order"
	tokenPoolSlotsPath           = "/api/v1/token-pool/slots"
	tokenPoolItemsPrefix         = "/api/v1/token-pool/items/"
	tokenPoolPoolsPrefix         = "/api/v1/token-pool/pools/"
	tokenPoolProvidersPrefix     = "/api/v1/token-pool/providers/"
	tokenPoolCleanupDisabledPath = "/api/v1/token-pool/cleanup-disabled"
)

var routingPoolRotateSeq uint64

type routingPoolDef struct {
	ID              string
	Name            string
	Description     string
	DefaultStrategy string
	MappedSlot      string
}

var builtinRoutingPools = []routingPoolDef{
	{
		ID:              "primary",
		Name:            "主力路由池",
		Description:     "主控日常对话与统筹决策，撞限流或超时自动冷却切换同池健康席位。",
		DefaultStrategy: "smart",
		MappedSlot:      "chat",
	},
	{
		ID:              "worker",
		Name:            "重活执行池",
		Description:     "代码工程、深度调研与长任务，优先借用已就绪顶级 Harness（Codex / Claude / Muse），无则切强推理模型。",
		DefaultStrategy: "cheap",
		MappedSlot:      "worker",
	},
	{
		ID:              "lightweight",
		Name:            "轻量后台池",
		Description:     "摘要提炼、记忆归档与标题生成，默认优先本机或低成本高速模型。",
		DefaultStrategy: "cheap",
		MappedSlot:      "fast",
	},
}

type routingPoolView struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	Strategy         string   `json:"strategy"` // smart | order | rotate | cheap
	MemberIDs        []string `json:"memberIds"`
	EffectiveMembers []string `json:"effectiveMembers"`
	AutoAssigned     bool     `json:"autoAssigned"`
	AutoFailover     bool     `json:"autoFailover"`
	CooldownSeconds  int      `json:"cooldownSeconds"`
	Enabled          bool     `json:"enabled"`
	ActiveCount      int      `json:"activeCount"`
	HealthyCount     int      `json:"healthyCount"`
	CoolingCount     int      `json:"coolingCount"`
	UpdatedAt        string   `json:"updatedAt,omitempty"`
}

var validTokenPoolSlots = map[string]string{
	"chat":    "主对话槽（Lead / 日常交流与交账）",
	"worker":  "重活执行槽（代码 / 调研 / 多步工具）",
	"fast":    "快反管家槽（摘要 / 记忆 / 护栏 / 本机）",
	"sensory": "感官工具槽（联网 / 看图生图 / 语音）",
}

type tokenPoolItem struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"` // api_key | subscription_cli | native_bot
	RefID         string   `json:"refId"`
	Label         string   `json:"label"`
	Provider      string   `json:"provider"`
	Model         string   `json:"model,omitempty"`
	Models        []string `json:"models,omitempty"`
	KeyCount      int      `json:"keyCount,omitempty"`
	LatencyMs     int      `json:"latencyMs,omitempty"`
	APIBase       string   `json:"apiBase,omitempty"`
	Priority      int      `json:"priority"` // lower number = higher priority (1, 2, 3...)
	Enabled       bool     `json:"enabled"`
	Ready         bool     `json:"ready"`
	CostTier      string   `json:"costTier"` // subscription | metered | local
	CooldownUntil string   `json:"cooldownUntil,omitempty"`
	LastError     string   `json:"lastError,omitempty"`
	UpdatedAt     string   `json:"updatedAt,omitempty"`
}

type tokenPoolSlotOverride struct {
	Slot       string   `json:"slot"`
	Label      string   `json:"label"`
	OrderedIDs []string `json:"orderedIds"`
	Inherited  bool     `json:"inherited"`
}

type tokenPoolSnapshot struct {
	Items     []tokenPoolItem         `json:"items"`
	Pools     []routingPoolView       `json:"pools"`
	Slots     []tokenPoolSlotOverride `json:"slots"`
	UpdatedAt string                  `json:"updatedAt"`
}

func (a *AgentRuntime) ensureTokenPoolSchema(ctx context.Context) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return fmt.Errorf("config store unavailable")
	}
	_, err := a.configStore.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS token_pool_entries (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL CHECK (kind IN ('api_key', 'subscription_cli', 'native_bot')),
	ref_id TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	priority INTEGER NOT NULL DEFAULT 100,
	enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
	cooldown_until TEXT NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS token_pool_slots (
	slot TEXT PRIMARY KEY,
	ordered_ids_json TEXT NOT NULL DEFAULT '[]',
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS routing_pools (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	strategy TEXT NOT NULL DEFAULT 'smart' CHECK (strategy IN ('smart', 'order', 'rotate', 'cheap')),
	member_ids_json TEXT NOT NULL DEFAULT '[]',
	auto_failover INTEGER NOT NULL DEFAULT 1 CHECK (auto_failover IN (0, 1)),
	cooldown_seconds INTEGER NOT NULL DEFAULT 60 CHECK (cooldown_seconds BETWEEN 10 AND 3600),
	enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
	updated_at TEXT NOT NULL DEFAULT ''
);`)
	return err
}

func (a *AgentRuntime) loadTokenPoolSnapshot(ctx context.Context) (tokenPoolSnapshot, error) {
	snap := tokenPoolSnapshot{
		Items:     []tokenPoolItem{},
		Slots:     []tokenPoolSlotOverride{},
		UpdatedAt: mgmtNow(),
	}
	if err := a.ensureTokenPoolSchema(ctx); err != nil {
		return snap, err
	}
	db := a.configStore.db

	// 1. Load persisted user priority & enabled flags
	saved := map[string]tokenPoolItem{}
	rows, err := db.QueryContext(ctx, `SELECT id, kind, ref_id, label, provider, model, priority, enabled, cooldown_until, last_error, updated_at FROM token_pool_entries`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var it tokenPoolItem
			var en int
			if rows.Scan(&it.ID, &it.Kind, &it.RefID, &it.Label, &it.Provider, &it.Model, &it.Priority, &en, &it.CooldownUntil, &it.LastError, &it.UpdatedAt) == nil {
				it.Enabled = en == 1
				saved[it.ID] = it
			}
		}
	}

	// 2. Discover live sources across all 3 Token kinds (API Key, Subscription CLI, Native Bot)
	discovered := map[string]tokenPoolItem{}
	nextAutoPriority := 10

	// 2a. API Key / relay connections from provider_connections (+ all models, multi-key count, latency)
	modelsByConn := map[string][]string{}
	modelsByProvider := map[string][]string{}
	appendUnique := func(m map[string][]string, k, v string) {
		if k == "" || v == "" {
			return
		}
		for _, ex := range m[k] {
			if ex == v {
				return
			}
		}
		m[k] = append(m[k], v)
	}
	latencyByProvider := map[string]int{}
	if bindRows, bErr := db.QueryContext(ctx, `
		SELECT b.connection_id, e.model, COALESCE(h.latency_ms, 0)
		FROM model_endpoint_connections b
		JOIN model_endpoints e ON e.id = b.endpoint_id
		LEFT JOIN model_health h ON h.endpoint_id = e.id
		ORDER BY e.enabled DESC, e.priority DESC, e.id ASC`); bErr == nil {
		for bindRows.Next() {
			var connID, mName string
			var lat int
			if bindRows.Scan(&connID, &mName, &lat) == nil {
				connID = strings.TrimSpace(connID)
				mName = strings.TrimSpace(mName)
				appendUnique(modelsByConn, connID, mName)
				if lat > 0 && (latencyByProvider[connID] == 0 || lat < latencyByProvider[connID]) {
					latencyByProvider[connID] = lat
				}
			}
		}
		_ = bindRows.Close()
	}
	if epRows, epErr := db.QueryContext(ctx, `SELECT provider, model FROM model_endpoints ORDER BY enabled DESC, priority DESC, id ASC`); epErr == nil {
		for epRows.Next() {
			var pKey, mName string
			if epRows.Scan(&pKey, &mName) == nil {
				appendUnique(modelsByProvider, strings.TrimSpace(pKey), strings.TrimSpace(mName))
			}
		}
		_ = epRows.Close()
	}
	extraKeysByConn := map[string]int{}
	if kRows, kErr := db.QueryContext(ctx, `SELECT connection_id, COUNT(*) FROM provider_connection_credentials WHERE enabled=1 GROUP BY connection_id`); kErr == nil {
		for kRows.Next() {
			var cid string
			var cnt int
			if kRows.Scan(&cid, &cnt) == nil {
				extraKeysByConn[strings.TrimSpace(cid)] = cnt
			}
		}
		_ = kRows.Close()
	}
	if conns, cErr := a.configStore.listProviderConnections(); cErr == nil {
		for _, c := range conns {
			id := "api:" + c.ID
			costTier := "metered"
			lowBase := strings.ToLower(c.APIBase)
			if strings.Contains(lowBase, "127.0.0.1") || strings.Contains(lowBase, "localhost") {
				costTier = "local"
			}
			extraKeys := extraKeysByConn[c.ID]
			keyCount := extraKeys
			if c.CredentialReady {
				keyCount++
			}
			ready := c.Enabled && (keyCount > 0 || costTier == "local")
			label := firstNonEmpty(strings.TrimSpace(c.Provider), strings.TrimSpace(c.ID))
			if strings.EqualFold(c.ID, "magpie") || strings.Contains(lowBase, ":3425") {
				id = "sub:magpie"
				costTier = "subscription"
				label = "Magpie 订阅代理"
			} else if strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.ID)), "bot-") {
				id = "bot:" + strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c.ID)), "bot-")
			}
			kind := "api_key"
			if strings.HasPrefix(id, "sub:") {
				kind = "subscription_cli"
			} else if strings.HasPrefix(id, "bot:") {
				kind = "native_bot"
			}
			connModels := modelsByConn[c.ID]
			if len(connModels) == 0 {
				connModels = modelsByProvider[c.Provider]
			}
			if len(connModels) == 0 {
				connModels = modelsByProvider[c.ID]
			}
			primaryModel := ""
			if len(connModels) > 0 {
				primaryModel = connModels[0]
			}
			discovered[id] = tokenPoolItem{
				ID:        id,
				Kind:      kind,
				RefID:     c.ID,
				Label:     label,
				Provider:  c.Provider,
				Model:     primaryModel,
				Models:    connModels,
				KeyCount:  keyCount,
				LatencyMs: latencyByProvider[c.ID],
				APIBase:   c.APIBase,
				Priority:  nextAutoPriority,
				Enabled:   c.Enabled,
				Ready:     ready,
				CostTier:  costTier,
			}
			nextAutoPriority += 10
		}
	}

	// 2b. Native Bots (Meta Muse)
	if museCfg, mErr := a.loadMuseNativeBotConfig(ctx); mErr == nil {
		id := "bot:muse"
		discovered[id] = tokenPoolItem{
			ID:       id,
			Kind:     "native_bot",
			RefID:    "muse",
			Label:    "Meta Muse 原生 Bot",
			Provider: "muse",
			Model:    museCfg.Model,
			APIBase:  museCfg.APIBase,
			Priority: nextAutoPriority,
			Enabled:  museCfg.Enabled,
			Ready:    museCfg.Enabled && museCfg.CredentialReady,
			CostTier: "metered",
		}
		nextAutoPriority += 10
	}

	// 2c. Local subscription CLI tools via 30s cached runner.Inspect (fast, bounded 800ms)
	knownCLIs := map[string]string{
		"codex":       "Codex CLI 订阅账号",
		"claude":      "Claude Code 订阅账号",
		"gemini":      "Gemini CLI 订阅账号",
		"antigravity": "Antigravity (agy)",
	}
	cliReady := inspectCachedTokenPoolCLIs(ctx)
	for _, aid := range []string{"codex", "claude", "gemini", "antigravity"} {
		id := "sub:" + aid
		ready := cliReady[aid]
		discovered[id] = tokenPoolItem{
			ID:       id,
			Kind:     "subscription_cli",
			RefID:    aid,
			Label:    knownCLIs[aid],
			Provider: aid,
			Priority: nextAutoPriority,
			Enabled:  ready,
			Ready:    ready,
			CostTier: "subscription",
		}
		nextAutoPriority += 10
	}

	// 3. Merge user saved priority/enabled/cooldown over discovered items
	merged := make([]tokenPoolItem, 0, len(discovered)+len(saved))
	seen := map[string]bool{}
	for id, live := range discovered {
		seen[id] = true
		if prev, ok := saved[id]; ok {
			live.Priority = prev.Priority
			live.Enabled = prev.Enabled
			if prev.Label != "" {
				live.Label = prev.Label
			}
			if prev.Model != "" {
				live.Model = prev.Model
			}
			live.CooldownUntil = prev.CooldownUntil
			live.LastError = prev.LastError
			live.UpdatedAt = prev.UpdatedAt
		}
		merged = append(merged, live)
	}
	for id, prev := range saved {
		if seen[id] {
			continue
		}
		if prev.CostTier == "" {
			if prev.Kind == "subscription_cli" {
				prev.CostTier = "subscription"
			} else {
				prev.CostTier = "metered"
			}
		}
		merged = append(merged, prev)
	}

	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].Priority != merged[j].Priority {
			return merged[i].Priority < merged[j].Priority
		}
		if merged[i].Ready != merged[j].Ready {
			return merged[i].Ready
		}
		return merged[i].ID < merged[j].ID
	})
	for i := range merged {
		merged[i].Priority = i + 1
	}
	snap.Items = merged

	// 4. Load 4-slot overrides
	slotSaved := map[string][]string{}
	sRows, sErr := db.QueryContext(ctx, `SELECT slot, ordered_ids_json FROM token_pool_slots`)
	if sErr == nil {
		defer sRows.Close()
		for sRows.Next() {
			var slot, raw string
			if sRows.Scan(&slot, &raw) == nil {
				var ids []string
				if json.Unmarshal([]byte(raw), &ids) == nil && len(ids) > 0 {
					slotSaved[slot] = ids
				}
			}
		}
	}
	for _, slotKey := range []string{"chat", "worker", "fast", "sensory"} {
		ids := slotSaved[slotKey]
		snap.Slots = append(snap.Slots, tokenPoolSlotOverride{
			Slot:       slotKey,
			Label:      validTokenPoolSlots[slotKey],
			OrderedIDs: ids,
			Inherited:  len(ids) == 0,
		})
	}

	// 5. Load Magpie-style semantic Routing Pools (configure once, auto-assign + auto-failover)
	savedPools := map[string]routingPoolView{}
	if pRows, pErr := db.QueryContext(ctx, `SELECT id, name, description, strategy, member_ids_json, auto_failover, cooldown_seconds, enabled, updated_at FROM routing_pools`); pErr == nil {
		for pRows.Next() {
			var pv routingPoolView
			var rawMembers string
			var af, en int
			if pRows.Scan(&pv.ID, &pv.Name, &pv.Description, &pv.Strategy, &rawMembers, &af, &pv.CooldownSeconds, &en, &pv.UpdatedAt) == nil {
				pv.AutoFailover = af == 1
				pv.Enabled = en == 1
				_ = json.Unmarshal([]byte(rawMembers), &pv.MemberIDs)
				savedPools[pv.ID] = pv
			}
		}
		_ = pRows.Close()
	}
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	byID := map[string]tokenPoolItem{}
	for _, it := range merged {
		byID[it.ID] = it
	}
	autoPickForPool := func(poolID string) []string {
		out := []string{}
		for _, it := range merged {
			if !it.Enabled {
				continue
			}
			switch poolID {
			case "worker":
				if it.Kind == "subscription_cli" || it.Kind == "native_bot" || it.Kind == "api_key" {
					out = append(out, it.ID)
				}
			case "lightweight":
				if it.CostTier == "local" || it.Kind == "api_key" || it.Kind == "subscription_cli" {
					out = append(out, it.ID)
				}
			default: // primary
				if it.Kind == "api_key" || it.ID == "sub:magpie" || it.Kind == "native_bot" {
					out = append(out, it.ID)
				}
			}
		}
		return out
	}
	snap.Pools = make([]routingPoolView, 0, len(builtinRoutingPools))
	for _, def := range builtinRoutingPools {
		pv, ok := savedPools[def.ID]
		if !ok {
			pv = routingPoolView{
				ID:              def.ID,
				Name:            def.Name,
				Description:     def.Description,
				Strategy:        def.DefaultStrategy,
				MemberIDs:       []string{},
				AutoFailover:    true,
				CooldownSeconds: 60,
				Enabled:         true,
			}
		}
		if pv.Name == "" {
			pv.Name = def.Name
		}
		if pv.Description == "" {
			pv.Description = def.Description
		}
		if pv.Strategy == "" {
			pv.Strategy = def.DefaultStrategy
		}
		if pv.CooldownSeconds < 10 {
			pv.CooldownSeconds = 60
		}
		// Filter out deleted members from explicit MemberIDs
		validExplicit := []string{}
		for _, mid := range pv.MemberIDs {
			if _, exists := byID[mid]; exists {
				validExplicit = append(validExplicit, mid)
			}
		}
		pv.MemberIDs = validExplicit
		pv.AutoAssigned = len(validExplicit) == 0
		if pv.AutoAssigned {
			pv.EffectiveMembers = autoPickForPool(def.ID)
		} else {
			pv.EffectiveMembers = validExplicit
		}
		// Order effective members according to pool strategy
		pv.EffectiveMembers = orderPoolMemberIDs(pv.Strategy, pv.EffectiveMembers, byID, false)
		for _, mid := range pv.EffectiveMembers {
			if it, ok := byID[mid]; ok && it.Enabled {
				pv.ActiveCount++
				if it.CooldownUntil != "" && it.CooldownUntil > nowISO {
					pv.CoolingCount++
				} else if it.Ready {
					pv.HealthyCount++
				}
			}
		}
		snap.Pools = append(snap.Pools, pv)
	}
	return snap, nil
}

func orderPoolMemberIDs(strategy string, ids []string, byID map[string]tokenPoolItem, advanceRotate bool) []string {
	if len(ids) == 0 {
		return []string{}
	}
	if len(ids) == 1 {
		return []string{ids[0]}
	}
	out := append([]string{}, ids...)
	switch strategy {
	case "order":
		return out
	case "rotate":
		if advanceRotate {
			seq := atomic.AddUint64(&routingPoolRotateSeq, 1) - 1
			shift := int(seq % uint64(len(out)))
			if shift > 0 {
				out = append(out[shift:], out[:shift]...)
			}
		}
		return out
	case "cheap":
		costRank := func(it tokenPoolItem) int {
			switch it.CostTier {
			case "local":
				return 0
			case "subscription":
				return 1
			default:
				return 2
			}
		}
		sort.SliceStable(out, func(i, j int) bool {
			a, b := byID[out[i]], byID[out[j]]
			if costRank(a) != costRank(b) {
				return costRank(a) < costRank(b)
			}
			if a.Ready != b.Ready {
				return a.Ready
			}
			return a.Priority < b.Priority
		})
		return out
	default: // smart: ready first -> lower observed latency -> lower priority rank
		sort.SliceStable(out, func(i, j int) bool {
			a, b := byID[out[i]], byID[out[j]]
			if a.Ready != b.Ready {
				return a.Ready
			}
			la, lb := a.LatencyMs, b.LatencyMs
			if la > 0 && lb > 0 && la != lb {
				return la < lb
			}
			return a.Priority < b.Priority
		})
		return out
	}
}

// resolveRoutingPool returns healthy, non-cooling-down candidates ordered by the pool's Magpie strategy.
func (a *AgentRuntime) resolveRoutingPool(ctx context.Context, poolID string) ([]tokenPoolItem, error) {
	snap, err := a.loadTokenPoolSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	byID := map[string]tokenPoolItem{}
	for _, it := range snap.Items {
		byID[it.ID] = it
	}
	var target *routingPoolView
	for i := range snap.Pools {
		if snap.Pools[i].ID == poolID {
			target = &snap.Pools[i]
			break
		}
	}
	if target == nil || !target.Enabled {
		return nil, nil
	}
	eligibleIDs := make([]string, 0, len(target.EffectiveMembers))
	for _, id := range target.EffectiveMembers {
		it, ok := byID[id]
		if !ok || !it.Enabled {
			continue
		}
		if it.CooldownUntil != "" && it.CooldownUntil > now {
			continue
		}
		eligibleIDs = append(eligibleIDs, id)
	}
	ordered := orderPoolMemberIDs(target.Strategy, eligibleIDs, byID, true)
	out := make([]tokenPoolItem, 0, len(ordered))
	for _, id := range ordered {
		out = append(out, byID[id])
		if !target.AutoFailover {
			break
		}
	}
	return out, nil
}

// resolveRuntimeTargetsForPool converts a Magpie routing pool ("primary" | "worker" | "lightweight")
// into live ordered runtimeProviderTarget candidates ready for chat/subagent/memory execution.
func (a *AgentRuntime) resolveRuntimeTargetsForPool(
	ctx context.Context,
	poolID string,
	policy providerPolicyConfig,
) ([]runtimeProviderTarget, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil, nil
	}
	items, err := a.resolveRoutingPool(ctx, poolID)
	if err != nil || len(items) == 0 {
		return nil, err
	}

	// Map (provider|model) -> endpointID for usage/health tracking
	endpointByKey := map[string]string{}
	if rows, qErr := a.configStore.readOrPrimaryDB().QueryContext(ctx,
		`SELECT id, provider, model FROM model_endpoints WHERE enabled = 1 AND execution_kind = 'llm' ORDER BY priority DESC, id ASC`,
	); qErr == nil {
		for rows.Next() {
			var epID, prov, mod string
			if rows.Scan(&epID, &prov, &mod) == nil {
				k := strings.ToLower(strings.TrimSpace(prov)) + "|" + strings.ToLower(strings.TrimSpace(mod))
				if _, exists := endpointByKey[k]; !exists {
					endpointByKey[k] = epID
				}
			}
		}
		_ = rows.Close()
	}

	out := make([]runtimeProviderTarget, 0, len(items)*2)
	seen := map[string]bool{}
	for _, it := range items {
		isMagpie := it.Kind == "subscription_cli" && strings.EqualFold(it.RefID, "magpie")
		if it.Kind != "api_key" && !isMagpie {
			continue
		}
		var conn providerConnectionConfig
		var ok bool
		if strings.TrimSpace(it.RefID) != "" {
			conn, ok, _ = a.providerConnectionByID(ctx, it.RefID)
		}
		if !ok && strings.TrimSpace(it.Provider) != "" {
			conn, ok, _ = a.providerConnection(it.Provider)
		}
		if !ok || strings.TrimSpace(conn.APIBase) == "" {
			continue
		}
		apiKey := a.providerCredentialForConnection(conn.ID, conn.CredentialRef)
		lowBase := strings.ToLower(strings.TrimSpace(conn.APIBase))
		isLocal := strings.Contains(lowBase, "127.0.0.1") || strings.Contains(lowBase, "localhost")
		if apiKey == "" && !isLocal {
			continue
		}
		models := it.Models
		if len(models) == 0 && strings.TrimSpace(it.Model) != "" {
			models = []string{strings.TrimSpace(it.Model)}
		}
		for _, m := range models {
			m = strings.TrimSpace(m)
			if m == "" {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(conn.Provider)) + "|" + strings.ToLower(m)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, runtimeProviderTarget{
				EndpointID:      endpointByKey[key],
				Provider:        conn.Provider,
				Protocol:        conn.Protocol,
				Model:           m,
				APIBase:         strings.TrimRight(strings.TrimSpace(conn.APIBase), "/"),
				APIKey:          apiKey,
				TimeoutSeconds:  conn.TimeoutSeconds,
				ProviderRetries: policy.ProviderRetries,
			})
		}
	}
	return out, nil
}

// resolveBestWorkerHarness selects the best ready external Agent Harness (Codex / Claude / Gemini / Antigravity / Muse)
// either from a partner's explicit preferredEngine ("harness:<id>") or from the `worker` routing pool order.
func (a *AgentRuntime) resolveBestWorkerHarness(ctx context.Context, preferredEngine string) (tokenPoolItem, bool) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return tokenPoolItem{}, false
	}
	pref := strings.TrimSpace(preferredEngine)
	if strings.HasPrefix(strings.ToLower(pref), "harness:") {
		want := strings.ToLower(strings.TrimSpace(pref[len("harness:"):]))
		if snap, err := a.loadTokenPoolSnapshot(ctx); err == nil {
			for _, it := range snap.Items {
				if !it.Enabled || !it.Ready {
					continue
				}
				if (it.Kind == "subscription_cli" || it.Kind == "native_bot") &&
					!strings.HasPrefix(strings.ToLower(strings.TrimSpace(it.RefID)), "bot-") &&
					(strings.EqualFold(it.RefID, want) || strings.EqualFold(it.ID, "sub:"+want) || strings.EqualFold(it.ID, "bot:"+want)) {
					return it, true
				}
			}
		}
	}
	items, err := a.resolveRoutingPool(ctx, "worker")
	if err != nil {
		return tokenPoolItem{}, false
	}
	for _, it := range items {
		if !it.Enabled || !it.Ready {
			continue
		}
		if (it.Kind == "subscription_cli" || it.Kind == "native_bot") &&
			!strings.EqualFold(it.RefID, "magpie") &&
			!strings.HasPrefix(strings.ToLower(strings.TrimSpace(it.RefID)), "bot-") {
			return it, true
		}
	}
	return tokenPoolItem{}, false
}

// resolveRuntimeTargetsForPreferredEngine honors a partner's explicitly assigned model/pool
// (e.g. "model:openai-primary|gpt-5.4" or "pool:worker"), falling back to the primary routing pool.
func (a *AgentRuntime) resolveRuntimeTargetsForPreferredEngine(
	ctx context.Context,
	preferredEngine string,
	policy providerPolicyConfig,
	fallback []runtimeProviderTarget,
) []runtimeProviderTarget {
	pref := strings.TrimSpace(preferredEngine)
	low := strings.ToLower(pref)
	if strings.HasPrefix(low, "pool:") {
		poolID := strings.TrimSpace(pref[len("pool:"):])
		if poolID != "" {
			return a.reorderTargetsByRoutingPool(ctx, poolID, policy, fallback)
		}
	}
	if strings.HasPrefix(low, "model:") {
		spec := strings.TrimSpace(pref[len("model:"):])
		wantProv, wantModel, hasSep := strings.Cut(spec, "|")
		wantProv = strings.TrimSpace(wantProv)
		wantModel = strings.TrimSpace(wantModel)
		if !hasSep {
			wantModel = wantProv
			wantProv = ""
		}
		base := a.reorderTargetsByRoutingPool(ctx, "primary", policy, fallback)
		if wantModel != "" {
			var matched []runtimeProviderTarget
			var rest []runtimeProviderTarget
			for _, t := range base {
				provMatch := wantProv == "" || strings.EqualFold(strings.TrimSpace(t.Provider), wantProv)
				modelMatch := strings.EqualFold(strings.TrimSpace(t.Model), wantModel)
				if provMatch && modelMatch {
					matched = append(matched, t)
				} else {
					rest = append(rest, t)
				}
			}
			// If exact provider connection exists in DB even if not in primary pool, synthesize a pinned target
			if len(matched) == 0 && wantProv != "" {
				if conn, ok, _ := a.providerConnection(wantProv); ok && strings.TrimSpace(conn.APIBase) != "" {
					apiKey := a.providerCredentialForConnection(conn.ID, conn.CredentialRef)
					lowBase := strings.ToLower(strings.TrimSpace(conn.APIBase))
					isLocal := strings.Contains(lowBase, "127.0.0.1") || strings.Contains(lowBase, "localhost")
					if apiKey != "" || isLocal {
						matched = append(matched, runtimeProviderTarget{
							Provider:        conn.Provider,
							Protocol:        conn.Protocol,
							Model:           wantModel,
							APIBase:         strings.TrimRight(strings.TrimSpace(conn.APIBase), "/"),
							APIKey:          apiKey,
							TimeoutSeconds:  conn.TimeoutSeconds,
							ProviderRetries: policy.ProviderRetries,
						})
					}
				}
			}
			if len(matched) > 0 {
				// Dedicated external BOT connections (bot2api / bot-*) stay strictly pinned so
				// an explicit external bot never silently falls back to the primary chat pool.
				lowProv := strings.ToLower(wantProv)
				if lowProv == bot2apiProviderName || strings.HasPrefix(lowProv, "bot-") {
					return matched
				}
				return append(matched, rest...)
			}
		}
		return base
	}
	return a.reorderTargetsByRoutingPool(ctx, "primary", policy, fallback)
}

// reorderTargetsByRoutingPool prioritizes runtime targets chosen by a Magpie routing pool
// while preserving any remaining lane/legacy targets as safe last-resort fallbacks.
func (a *AgentRuntime) reorderTargetsByRoutingPool(
	ctx context.Context,
	poolID string,
	policy providerPolicyConfig,
	fallback []runtimeProviderTarget,
) []runtimeProviderTarget {
	poolTargets, err := a.resolveRuntimeTargetsForPool(ctx, poolID, policy)
	if err != nil || len(poolTargets) == 0 {
		return fallback
	}
	out := make([]runtimeProviderTarget, 0, len(poolTargets)+len(fallback))
	seen := map[string]bool{}
	seenBase := map[string]bool{}
	pushTarget := func(t runtimeProviderTarget) {
		k := strings.ToLower(strings.TrimSpace(t.Provider)) + "|" + strings.ToLower(strings.TrimSpace(t.Model))
		bk := strings.TrimRight(strings.ToLower(strings.TrimSpace(t.APIBase)), "/") + "|" + strings.ToLower(strings.TrimSpace(t.Model))
		if seen[k] || (strings.TrimSpace(t.APIBase) != "" && seenBase[bk]) {
			return
		}
		seen[k] = true
		if strings.TrimSpace(t.APIBase) != "" {
			seenBase[bk] = true
		}
		out = append(out, t)
	}
	for _, t := range poolTargets {
		pushTarget(t)
	}
	for _, t := range fallback {
		pushTarget(t)
	}
	return out
}

// resolveTokenPoolSlot returns the user-ordered active, non-cooling-down candidates for a given slot.
func (a *AgentRuntime) resolveTokenPoolSlot(ctx context.Context, slot string) ([]tokenPoolItem, error) {
	snap, err := a.loadTokenPoolSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	byID := map[string]tokenPoolItem{}
	for _, it := range snap.Items {
		byID[it.ID] = it
	}
	var order []string
	for _, s := range snap.Slots {
		if s.Slot == slot && len(s.OrderedIDs) > 0 {
			order = s.OrderedIDs
			break
		}
	}
	out := make([]tokenPoolItem, 0, len(snap.Items))
	added := map[string]bool{}
	pushIfEligible := func(it tokenPoolItem) {
		if added[it.ID] || !it.Enabled {
			return
		}
		if it.CooldownUntil != "" && it.CooldownUntil > now {
			return
		}
		added[it.ID] = true
		out = append(out, it)
	}
	for _, id := range order {
		if it, ok := byID[id]; ok {
			pushIfEligible(it)
		}
	}
	for _, it := range snap.Items {
		pushIfEligible(it)
	}
	return out, nil
}

func (a *AgentRuntime) handleTokenPool(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	if err := a.ensureTokenPoolSchema(ctx); err != nil {
		return err
	}
	switch path {
	case tokenPoolPath:
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		if strings.TrimSpace(r.URL.Query().Get("refresh")) == "1" {
			invalidateTokenPoolCLICache()
		}
		snap, err := a.loadTokenPoolSnapshot(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, snap)
		return nil

	case tokenPoolOrderPath:
		if r.Method != http.MethodPut {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			Items []struct {
				ID       string `json:"id"`
				Kind     string `json:"kind"`
				RefID    string `json:"refId"`
				Label    string `json:"label"`
				Provider string `json:"provider"`
				Model    string `json:"model"`
				Enabled  *bool  `json:"enabled"`
			} `json:"items"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("items"), "token pool order", &body); err != nil {
			return err
		}
		if len(body.Items) == 0 {
			return coreInvalid("items 不能为空")
		}
		snap, err := a.loadTokenPoolSnapshot(ctx)
		if err != nil {
			return err
		}
		existing := map[string]tokenPoolItem{}
		for _, it := range snap.Items {
			existing[it.ID] = it
		}
		now := mgmtNow()
		tx, err := a.configStore.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for idx, reqItem := range body.Items {
			id := strings.TrimSpace(reqItem.ID)
			if id == "" || len(id) > 120 {
				return coreInvalid("无效的 Token 条目 ID")
			}
			base := existing[id]
			kind := firstNonEmpty(strings.TrimSpace(reqItem.Kind), base.Kind, "api_key")
			if kind != "api_key" && kind != "subscription_cli" && kind != "native_bot" {
				return coreInvalid("不支持的 Token 类型：" + kind)
			}
			refID := firstNonEmpty(strings.TrimSpace(reqItem.RefID), base.RefID, id)
			label := truncateRunes(firstNonEmpty(strings.TrimSpace(reqItem.Label), base.Label, id), 80)
			provider := truncateRunes(firstNonEmpty(strings.TrimSpace(reqItem.Provider), base.Provider), 64)
			model := truncateRunes(firstNonEmpty(strings.TrimSpace(reqItem.Model), base.Model), 96)
			en := 1
			if reqItem.Enabled != nil {
				if !*reqItem.Enabled {
					en = 0
				}
			} else if !base.Enabled && base.ID != "" {
				en = 0
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO token_pool_entries(id, kind, ref_id, label, provider, model, priority, enabled, cooldown_until, last_error, updated_at)
				VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					label = excluded.label,
					model = excluded.model,
					priority = excluded.priority,
					enabled = excluded.enabled,
					updated_at = excluded.updated_at`,
				id, kind, refID, label, provider, model, idx+1, en, base.CooldownUntil, base.LastError, now); err != nil {
				return err
			}
			if kind == "api_key" && refID != "" {
				var connProvider string
				_ = tx.QueryRowContext(ctx, `SELECT provider FROM provider_connections WHERE id=?`, refID).Scan(&connProvider)
				connProvider = firstNonEmpty(strings.TrimSpace(connProvider), provider, refID)
				_, _ = tx.ExecContext(ctx, `UPDATE provider_connections SET enabled=?, updated_at=? WHERE id=?`, en, now, refID)
				_, _ = tx.ExecContext(ctx, `
					UPDATE model_endpoints SET enabled=?, updated_at=?
					WHERE provider=? OR provider=? OR id IN (SELECT endpoint_id FROM model_endpoint_connections WHERE connection_id=?)`,
					en, now, connProvider, refID, refID)
			} else if kind == "native_bot" && refID == "muse" {
				_, _ = tx.ExecContext(ctx, `UPDATE native_bot_connections SET enabled=?, updated_at=? WHERE bot_id='muse'`, en, now)
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		updated, err := a.loadTokenPoolSnapshot(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, updated)
		return nil

	case tokenPoolSlotsPath:
		if r.Method != http.MethodPut {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			Slot       string   `json:"slot"`
			OrderedIDs []string `json:"orderedIds"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("slot", "orderedIds"), "token pool slot", &body); err != nil {
			return err
		}
		slot := strings.TrimSpace(body.Slot)
		if _, ok := validTokenPoolSlots[slot]; !ok {
			return coreInvalid("槽位必须是 chat / worker / fast / sensory 之一")
		}
		cleaned := make([]string, 0, len(body.OrderedIDs))
		seen := map[string]bool{}
		for _, id := range body.OrderedIDs {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				cleaned = append(cleaned, id)
			}
		}
		raw, _ := json.Marshal(cleaned)
		if _, err := a.configStore.db.ExecContext(ctx, `
			INSERT INTO token_pool_slots(slot, ordered_ids_json, updated_at)
			VALUES(?, ?, ?)
			ON CONFLICT(slot) DO UPDATE SET ordered_ids_json = excluded.ordered_ids_json, updated_at = excluded.updated_at`,
			slot, string(raw), mgmtNow()); err != nil {
			return err
		}
		updated, err := a.loadTokenPoolSnapshot(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, updated)
		return nil

	case tokenPoolCleanupDisabledPath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		snap, err := a.loadTokenPoolSnapshot(ctx)
		if err != nil {
			return err
		}
		tx, err := a.configStore.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		removedCount := 0
		for _, it := range snap.Items {
			if it.Enabled || it.Kind != "api_key" {
				continue
			}
			_, _ = tx.ExecContext(ctx, `DELETE FROM token_pool_entries WHERE id=?`, it.ID)
			refID := strings.TrimSpace(it.RefID)
			if refID != "" {
				var connProvider string
				_ = tx.QueryRowContext(ctx, `SELECT provider FROM provider_connections WHERE id=?`, refID).Scan(&connProvider)
				connProvider = firstNonEmpty(strings.TrimSpace(connProvider), strings.TrimSpace(it.Provider), refID)
				_, _ = tx.ExecContext(ctx, `
					DELETE FROM model_endpoints
					WHERE provider=? OR provider=? OR id IN (SELECT endpoint_id FROM model_endpoint_connections WHERE connection_id=?)`,
					connProvider, refID, refID)
				_, _ = tx.ExecContext(ctx, `DELETE FROM model_endpoint_connections WHERE connection_id=?`, refID)
				_, _ = tx.ExecContext(ctx, `DELETE FROM provider_connections WHERE id=?`, refID)
			}
			removedCount++
		}
		// Also clean orphaned disabled model endpoints whose connection is disabled or gone
		if res, dErr := tx.ExecContext(ctx, `
			DELETE FROM model_endpoints
			WHERE enabled=0
			  AND provider NOT IN (SELECT provider FROM provider_connections WHERE enabled=1)
			  AND id NOT IN (
				SELECT endpoint_id FROM model_endpoint_connections
				WHERE connection_id IN (SELECT id FROM provider_connections WHERE enabled=1)
			  )`); dErr == nil {
			if n, _ := res.RowsAffected(); n > 0 && removedCount == 0 {
				removedCount = int(n)
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		updated, err := a.loadTokenPoolSnapshot(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":           true,
			"removedCount": removedCount,
			"items":        updated.Items,
			"slots":        updated.Slots,
			"updatedAt":    updated.UpdatedAt,
		})
		return nil
	}

	if strings.HasPrefix(path, tokenPoolPoolsPrefix) {
		poolID := strings.TrimSpace(strings.TrimPrefix(path, tokenPoolPoolsPrefix))
		var matched *routingPoolDef
		for i := range builtinRoutingPools {
			if builtinRoutingPools[i].ID == poolID {
				matched = &builtinRoutingPools[i]
				break
			}
		}
		if matched == nil {
			return mgmtNotFound("routing pool")
		}
		if r.Method != http.MethodPut {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			Strategy        string   `json:"strategy"`
			MemberIDs       []string `json:"memberIds"`
			AutoFailover    *bool    `json:"autoFailover"`
			CooldownSeconds *int     `json:"cooldownSeconds"`
			Enabled         *bool    `json:"enabled"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("strategy", "memberIds", "autoFailover", "cooldownSeconds", "enabled"), "routing pool", &body); err != nil {
			return err
		}
		strategy := strings.ToLower(strings.TrimSpace(body.Strategy))
		if strategy == "" {
			strategy = matched.DefaultStrategy
		}
		switch strategy {
		case "smart", "order", "rotate", "cheap":
		default:
			return coreInvalid("路由策略必须是 smart / order / rotate / cheap 之一")
		}
		cooldownSec := 60
		if body.CooldownSeconds != nil {
			cooldownSec = *body.CooldownSeconds
			if cooldownSec < 10 || cooldownSec > 3600 {
				return coreInvalid("冷却时长必须在 10 到 3600 秒之间")
			}
		}
		af := 1
		if body.AutoFailover != nil && !*body.AutoFailover {
			af = 0
		}
		en := 1
		if body.Enabled != nil && !*body.Enabled {
			en = 0
		}
		cleanedMembers := make([]string, 0, len(body.MemberIDs))
		seen := map[string]bool{}
		for _, mid := range body.MemberIDs {
			mid = strings.TrimSpace(mid)
			if mid != "" && !seen[mid] {
				seen[mid] = true
				cleanedMembers = append(cleanedMembers, mid)
			}
		}
		rawMembers, _ := json.Marshal(cleanedMembers)
		now := mgmtNow()
		tx, err := a.configStore.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO routing_pools(id, name, description, strategy, member_ids_json, auto_failover, cooldown_seconds, enabled, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				strategy = excluded.strategy,
				member_ids_json = excluded.member_ids_json,
				auto_failover = excluded.auto_failover,
				cooldown_seconds = excluded.cooldown_seconds,
				enabled = excluded.enabled,
				updated_at = excluded.updated_at`,
			matched.ID, matched.Name, matched.Description, strategy, string(rawMembers), af, cooldownSec, en, now); err != nil {
			return err
		}
		if matched.MappedSlot != "" {
			_, _ = tx.ExecContext(ctx, `
				INSERT INTO token_pool_slots(slot, ordered_ids_json, updated_at)
				VALUES(?, ?, ?)
				ON CONFLICT(slot) DO UPDATE SET ordered_ids_json = excluded.ordered_ids_json, updated_at = excluded.updated_at`,
				matched.MappedSlot, string(rawMembers), now)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		updated, err := a.loadTokenPoolSnapshot(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, updated)
		return nil
	}

	if strings.HasPrefix(path, tokenPoolProvidersPrefix) {
		rest := strings.TrimPrefix(path, tokenPoolProvidersPrefix)
		refID, tail, ok := strings.Cut(rest, "/models")
		if !ok || strings.TrimSpace(refID) == "" {
			return mgmtNotFound("token pool provider route")
		}
		if unesc, uErr := url.PathUnescape(refID); uErr == nil {
			refID = unesc
		}
		refID = strings.TrimSpace(refID)
		var connProvider string
		var connEnabled int
		if err := a.configStore.db.QueryRowContext(ctx, `SELECT provider, enabled FROM provider_connections WHERE id=?`, refID).Scan(&connProvider, &connEnabled); err != nil {
			return mgmtNotFound("provider connection")
		}
		now := mgmtNow()
		if tail == "" && r.Method == http.MethodPost {
			var body struct {
				Model  string   `json:"model"`
				Models []string `json:"models"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("model", "models"), "provider models", &body); err != nil {
				return err
			}
			toAdd := make([]string, 0, len(body.Models)+1)
			if m := strings.TrimSpace(body.Model); m != "" {
				toAdd = append(toAdd, m)
			}
			for _, m := range body.Models {
				if cm := strings.TrimSpace(m); cm != "" {
					toAdd = append(toAdd, cm)
				}
			}
			if len(toAdd) == 0 {
				return coreInvalid("请至少填写一个模型名称")
			}
			tx, err := a.configStore.db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			for _, mName := range toAdd {
				if len([]rune(mName)) > 120 {
					return coreInvalid("模型名称过长")
				}
				safeID := strings.NewReplacer("/", "-", ":", "-", " ", "-").Replace(strings.ToLower(mName))
				epID := "ep-" + refID + "-" + truncateRunes(safeID, 48)
				_, err := tx.ExecContext(ctx, `
					INSERT INTO model_endpoints(id, provider, model, enabled, capabilities_json, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
					VALUES(?, ?, ?, ?, '["chat","vision","tool_calling","json_output"]', 0.85, 100, 128000, 'llm', 'openai', ?, ?)
					ON CONFLICT(provider, model) DO UPDATE SET enabled=excluded.enabled, updated_at=excluded.updated_at`,
					epID, connProvider, mName, connEnabled, now, now)
				if err != nil {
					return err
				}
				var actualEPID string
				_ = tx.QueryRowContext(ctx, `SELECT id FROM model_endpoints WHERE provider=? AND model=?`, connProvider, mName).Scan(&actualEPID)
				if actualEPID == "" {
					actualEPID = epID
				}
				_, _ = tx.ExecContext(ctx, `
					INSERT INTO model_endpoint_connections(endpoint_id, connection_id, updated_at)
					VALUES(?, ?, ?)
					ON CONFLICT(endpoint_id) DO UPDATE SET connection_id=excluded.connection_id, updated_at=excluded.updated_at`,
					actualEPID, refID, now)
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			updated, err := a.loadTokenPoolSnapshot(ctx)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, updated)
			return nil
		}
		if strings.HasPrefix(tail, "/") && r.Method == http.MethodDelete {
			mName := strings.TrimPrefix(tail, "/")
			if unesc, uErr := url.PathUnescape(mName); uErr == nil {
				mName = unesc
			}
			mName = strings.TrimSpace(mName)
			if mName == "" {
				return coreInvalid("缺少模型名称")
			}
			_, _ = a.configStore.db.ExecContext(ctx, `
				DELETE FROM model_endpoints
				WHERE model=? AND (provider=? OR id IN (SELECT endpoint_id FROM model_endpoint_connections WHERE connection_id=?))`,
				mName, connProvider, refID)
			updated, err := a.loadTokenPoolSnapshot(ctx)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, updated)
			return nil
		}
		return mgmtMethodNotAllowed()
	}

	if strings.HasPrefix(path, tokenPoolItemsPrefix) {
		if r.Method != http.MethodDelete {
			return mgmtMethodNotAllowed()
		}
		rawID := strings.TrimPrefix(path, tokenPoolItemsPrefix)
		if unesc, uErr := url.PathUnescape(rawID); uErr == nil {
			rawID = unesc
		}
		itemID := strings.TrimSpace(rawID)
		if itemID == "" {
			return coreInvalid("缺少通道 ID")
		}
		if !strings.HasPrefix(itemID, "api:") {
			return coreInvalid("内置本机 CLI 与原生 Bot 仅支持停用，不可删除")
		}
		refID := strings.TrimPrefix(itemID, "api:")
		tx, err := a.configStore.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		_, _ = tx.ExecContext(ctx, `DELETE FROM token_pool_entries WHERE id=?`, itemID)
		if refID != "" {
			var connProvider string
			_ = tx.QueryRowContext(ctx, `SELECT provider FROM provider_connections WHERE id=?`, refID).Scan(&connProvider)
			connProvider = firstNonEmpty(strings.TrimSpace(connProvider), refID)
			_, _ = tx.ExecContext(ctx, `
				DELETE FROM model_endpoints
				WHERE provider=? OR provider=? OR id IN (SELECT endpoint_id FROM model_endpoint_connections WHERE connection_id=?)`,
				connProvider, refID, refID)
			_, _ = tx.ExecContext(ctx, `DELETE FROM model_endpoint_connections WHERE connection_id=?`, refID)
			_, _ = tx.ExecContext(ctx, `DELETE FROM provider_connections WHERE id=?`, refID)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		updated, err := a.loadTokenPoolSnapshot(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, updated)
		return nil
	}
	return mgmtNotFound("token pool route")
}
