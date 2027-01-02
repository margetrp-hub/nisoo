// Package swarmguard enforces bounded budget, concurrency, and anti-loop rules
// across multi-agent orchestration scopes.
package swarmguard

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// BudgetConfig defines multi-dimensional anti-loop guardrails for multi-agent orchestration.
type BudgetConfig struct {
	MaxHopDepth           int
	MaxAutonomousTurns    int
	MaxPairPingPong       int
	DailyPairQuota        int
	HumanProgressCap      int
	DelegationProgressCap int
}

// DefaultBudgetConfig returns conservative, predictable defaults for Nisoo Agent Swarm P2.
func DefaultBudgetConfig() BudgetConfig {
	return BudgetConfig{
		MaxHopDepth:           3,
		MaxAutonomousTurns:    6,
		MaxPairPingPong:       3,
		DailyPairQuota:        20,
		HumanProgressCap:      3,
		DelegationProgressCap: 1,
	}
}

// CheckRequest describes one candidate agent-to-agent dispatch edge.
type CheckRequest struct {
	ScopeKey             string
	FromAgent            string
	ToAgent              string
	HopDepth             int
	StructuredDelegation bool
	Now                  time.Time
}

// ScopeSnapshot exposes read-only runtime telemetry for a coordination scope.
type ScopeSnapshot struct {
	ScopeKey             string `json:"scopeKey"`
	AutonomousTurns      int    `json:"autonomousTurns"`
	AutonomousTurnsLimit int    `json:"autonomousTurnsLimit"`
	ConsecutivePairKey   string `json:"consecutivePairKey,omitempty"`
	ConsecutivePairCount int    `json:"consecutivePairCount"`
	Blocked              bool   `json:"blocked"`
	BlockedReason        string `json:"blockedReason,omitempty"`
	ExtensionsGranted    int    `json:"extensionsGranted"`
	UpdatedAt            string `json:"updatedAt"`
}

// GuardDecision is the authoritative outcome of evaluating a dispatch edge.
type GuardDecision struct {
	Allowed    bool          `json:"allowed"`
	Blocked    bool          `json:"blocked"`
	ReasonCode string        `json:"reasonCode,omitempty"`
	Message    string        `json:"message,omitempty"`
	Snapshot   ScopeSnapshot `json:"snapshot"`
}

type scopeState struct {
	autonomousTurns      int
	extraAutonomousTurns int
	lastPairKey          string
	lastPairFrom         string
	consecutivePairCount int
	blocked              bool
	blockedReason        string
	extensionsGranted    int
	dailyPairCounts      map[string]int // "YYYY-MM-DD|a<->b" -> count
	extraDailyQuota      int
	updatedAt            time.Time
}

// Guard enforces self-trigger blocking, ping-pong detection, hop depth, autonomous
// turn caps, daily pair quotas, manual budget extensions, and progress caps.
type Guard struct {
	mu             sync.Mutex
	cfg            BudgetConfig
	scopes         map[string]*scopeState
	progressCounts map[string]int
	onChange       func()
}

type persistedScopeState struct {
	AutonomousTurns      int            `json:"autonomousTurns"`
	ExtraAutonomousTurns int            `json:"extraAutonomousTurns"`
	LastPairKey          string         `json:"lastPairKey,omitempty"`
	LastPairFrom         string         `json:"lastPairFrom,omitempty"`
	ConsecutivePairCount int            `json:"consecutivePairCount"`
	Blocked              bool           `json:"blocked"`
	BlockedReason        string         `json:"blockedReason,omitempty"`
	ExtensionsGranted    int            `json:"extensionsGranted"`
	DailyPairCounts      map[string]int `json:"dailyPairCounts,omitempty"`
	ExtraDailyQuota      int            `json:"extraDailyQuota"`
	UpdatedAt            string         `json:"updatedAt"`
}

type persistedGuardState struct {
	Scopes         map[string]persistedScopeState `json:"scopes"`
	ProgressCounts map[string]int                 `json:"progressCounts,omitempty"`
}

// SetOnChange registers a callback invoked outside the mutex whenever guard state mutates.
func (g *Guard) SetOnChange(fn func()) {
	g.mu.Lock()
	g.onChange = fn
	g.mu.Unlock()
}

func (g *Guard) notifyChanged(cb func()) {
	if cb != nil {
		cb()
	}
}

// ExportState serializes all scope budgets, block flags, and daily quotas for durable storage (TECH-DEBT E8).
func (g *Guard) ExportState() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := persistedGuardState{
		Scopes:         make(map[string]persistedScopeState, len(g.scopes)),
		ProgressCounts: make(map[string]int, len(g.progressCounts)),
	}
	cutoffDay := time.Now().UTC().AddDate(0, 0, -2).Format("2006-01-02")
	for k, st := range g.scopes {
		daily := make(map[string]int, len(st.dailyPairCounts))
		for bucket, count := range st.dailyPairCounts {
			if len(bucket) >= 10 && bucket[:10] < cutoffDay {
				continue
			}
			daily[bucket] = count
		}
		out.Scopes[k] = persistedScopeState{
			AutonomousTurns:      st.autonomousTurns,
			ExtraAutonomousTurns: st.extraAutonomousTurns,
			LastPairKey:          st.lastPairKey,
			LastPairFrom:         st.lastPairFrom,
			ConsecutivePairCount: st.consecutivePairCount,
			Blocked:              st.blocked,
			BlockedReason:        st.blockedReason,
			ExtensionsGranted:    st.extensionsGranted,
			DailyPairCounts:      daily,
			ExtraDailyQuota:      st.extraDailyQuota,
			UpdatedAt:            st.updatedAt.UTC().Format(time.RFC3339),
		}
	}
	for k, v := range g.progressCounts {
		out.ProgressCounts[k] = v
	}
	return json.Marshal(out)
}

// ImportState restores persisted guard state from JSON without overwriting newer keys unexpectedly.
func (g *Guard) ImportState(raw []byte) error {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	var in persistedGuardState
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, ps := range in.Scopes {
		ts, err := time.Parse(time.RFC3339, ps.UpdatedAt)
		if err != nil {
			ts = time.Now().UTC()
		}
		daily := make(map[string]int, len(ps.DailyPairCounts))
		for b, c := range ps.DailyPairCounts {
			daily[b] = c
		}
		g.scopes[canonicalScope(k)] = &scopeState{
			autonomousTurns:      ps.AutonomousTurns,
			extraAutonomousTurns: ps.ExtraAutonomousTurns,
			lastPairKey:          ps.LastPairKey,
			lastPairFrom:         ps.LastPairFrom,
			consecutivePairCount: ps.ConsecutivePairCount,
			blocked:              ps.Blocked,
			blockedReason:        ps.BlockedReason,
			extensionsGranted:    ps.ExtensionsGranted,
			dailyPairCounts:      daily,
			extraDailyQuota:      ps.ExtraDailyQuota,
			updatedAt:            ts,
		}
	}
	for k, v := range in.ProgressCounts {
		g.progressCounts[k] = v
	}
	return nil
}

// New constructs a Guard with defaults filled for any non-positive config fields.
func New(cfg BudgetConfig) *Guard {
	def := DefaultBudgetConfig()
	if cfg.MaxHopDepth <= 0 {
		cfg.MaxHopDepth = def.MaxHopDepth
	}
	if cfg.MaxAutonomousTurns <= 0 {
		cfg.MaxAutonomousTurns = def.MaxAutonomousTurns
	}
	if cfg.MaxPairPingPong <= 0 {
		cfg.MaxPairPingPong = def.MaxPairPingPong
	}
	if cfg.DailyPairQuota <= 0 {
		cfg.DailyPairQuota = def.DailyPairQuota
	}
	if cfg.HumanProgressCap <= 0 {
		cfg.HumanProgressCap = def.HumanProgressCap
	}
	if cfg.DelegationProgressCap <= 0 {
		cfg.DelegationProgressCap = def.DelegationProgressCap
	}
	return &Guard{
		cfg:            cfg,
		scopes:         make(map[string]*scopeState),
		progressCounts: make(map[string]int),
	}
}

func canonicalScope(scopeKey string) string {
	s := strings.TrimSpace(scopeKey)
	if s == "" {
		return "default"
	}
	return s
}

func canonicalAgent(id string) string {
	return strings.ToLower(strings.TrimSpace(id))
}

func unorderedPairKey(a, b string) string {
	if a <= b {
		return a + "<->" + b
	}
	return b + "<->" + a
}

func (g *Guard) getOrCreateScopeLocked(scopeKey string, now time.Time) *scopeState {
	key := canonicalScope(scopeKey)
	st, ok := g.scopes[key]
	if !ok {
		st = &scopeState{
			dailyPairCounts: make(map[string]int),
			updatedAt:       now,
		}
		g.scopes[key] = st
	}
	return st
}

func (g *Guard) snapshotLocked(scopeKey string, st *scopeState) ScopeSnapshot {
	return ScopeSnapshot{
		ScopeKey:             canonicalScope(scopeKey),
		AutonomousTurns:      st.autonomousTurns,
		AutonomousTurnsLimit: g.cfg.MaxAutonomousTurns + st.extraAutonomousTurns,
		ConsecutivePairKey:   st.lastPairKey,
		ConsecutivePairCount: st.consecutivePairCount,
		Blocked:              st.blocked,
		BlockedReason:        st.blockedReason,
		ExtensionsGranted:    st.extensionsGranted,
		UpdatedAt:            st.updatedAt.UTC().Format(time.RFC3339),
	}
}

// CheckAndRecord evaluates whether an agent-to-agent edge is allowed and records its consumption.
func (g *Guard) CheckAndRecord(req CheckRequest) GuardDecision {
	now := req.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	scopeKey := canonicalScope(req.ScopeKey)
	from := canonicalAgent(req.FromAgent)
	to := canonicalAgent(req.ToAgent)
	hop := req.HopDepth
	if hop <= 0 {
		hop = 1
	}

	g.mu.Lock()
	var onChange func()
	mutated := false
	defer func() {
		if mutated {
			g.notifyChanged(onChange)
		}
	}()
	unlock := func() {
		onChange = g.onChange
		g.mu.Unlock()
	}
	defer unlock()

	st := g.getOrCreateScopeLocked(scopeKey, now)
	st.updatedAt = now

	if from == "" || to == "" {
		return GuardDecision{
			Allowed:    false,
			Blocked:    st.blocked,
			ReasonCode: "invalid_agents",
			Message:    "缺少有效的源助手或目标助手标识。",
			Snapshot:   g.snapshotLocked(scopeKey, st),
		}
	}

	// Rule 1: Self-triggering is unconditionally prohibited.
	if from == to {
		return GuardDecision{
			Allowed:    false,
			Blocked:    st.blocked,
			ReasonCode: "self_trigger_blocked",
			Message:    fmt.Sprintf("已阻断助手 %s 自触发循环。", from),
			Snapshot:   g.snapshotLocked(scopeKey, st),
		}
	}

	// Rule 2: Hop depth always applies, including structured delegations, to guarantee termination.
	if hop > g.cfg.MaxHopDepth {
		st.blocked = true
		st.blockedReason = "hop_depth_exceeded"
		mutated = true
		return GuardDecision{
			Allowed:    false,
			Blocked:    true,
			ReasonCode: "hop_depth_exceeded",
			Message:    fmt.Sprintf("委派调用链深度 %d 超出上限 %d，已冻结待人工放行。", hop, g.cfg.MaxHopDepth),
			Snapshot:   g.snapshotLocked(scopeKey, st),
		}
	}

	pairKey := unorderedPairKey(from, to)
	dayBucket := now.Format("2006-01-02") + "|" + pairKey

	// Rule 3: Structured delegation chains bypass free-chat ping-pong and autonomous turn caps,
	// while still enforcing daily pair quota and hop depth so runaway delegation cannot burn quota.
	if !req.StructuredDelegation {
		if st.blocked {
			return GuardDecision{
				Allowed:    false,
				Blocked:    true,
				ReasonCode: st.blockedReason,
				Message:    "当前协作范围已达防环上限并冻结，请人工放行额度或介入对话后再继续。",
				Snapshot:   g.snapshotLocked(scopeKey, st),
			}
		}

		// Ping-pong detection: alternating messages between the same pair with no human turn.
		nextPairCount := 1
		if st.lastPairKey == pairKey && st.lastPairFrom != from {
			nextPairCount = st.consecutivePairCount + 1
		}
		if nextPairCount > g.cfg.MaxPairPingPong {
			st.blocked = true
			st.blockedReason = "ping_pong_blocked"
			mutated = true
			return GuardDecision{
				Allowed:    false,
				Blocked:    true,
				ReasonCode: "ping_pong_blocked",
				Message:    fmt.Sprintf("检测到 %s 之间连续往复超过 %d 次，已触发防环冻结。", pairKey, g.cfg.MaxPairPingPong),
				Snapshot:   g.snapshotLocked(scopeKey, st),
			}
		}

		turnsLimit := g.cfg.MaxAutonomousTurns + st.extraAutonomousTurns
		if st.autonomousTurns+1 > turnsLimit {
			st.blocked = true
			st.blockedReason = "autonomous_turn_limit"
			mutated = true
			return GuardDecision{
				Allowed:    false,
				Blocked:    true,
				ReasonCode: "autonomous_turn_limit",
				Message:    fmt.Sprintf("无人工介入的连续代理轮次已达上限 %d，请人工确认后延长额度。", turnsLimit),
				Snapshot:   g.snapshotLocked(scopeKey, st),
			}
		}

		dailyLimit := g.cfg.DailyPairQuota + st.extraDailyQuota
		if st.dailyPairCounts[dayBucket]+1 > dailyLimit {
			st.blocked = true
			st.blockedReason = "daily_pair_quota_exceeded"
			mutated = true
			return GuardDecision{
				Allowed:    false,
				Blocked:    true,
				ReasonCode: "daily_pair_quota_exceeded",
				Message:    fmt.Sprintf("今日 %s 协作配额已达上限 %d，已冻结待人工放行。", pairKey, dailyLimit),
				Snapshot:   g.snapshotLocked(scopeKey, st),
			}
		}

		st.autonomousTurns++
		st.lastPairKey = pairKey
		st.lastPairFrom = from
		st.consecutivePairCount = nextPairCount
		st.dailyPairCounts[dayBucket]++
		mutated = true
		return GuardDecision{
			Allowed:  true,
			Blocked:  false,
			Snapshot: g.snapshotLocked(scopeKey, st),
		}
	}

	// Structured delegation path: check daily quota only (hop depth & self-trigger already verified).
	dailyLimit := g.cfg.DailyPairQuota + st.extraDailyQuota
	if st.dailyPairCounts[dayBucket]+1 > dailyLimit {
		st.blocked = true
		st.blockedReason = "daily_pair_quota_exceeded"
		mutated = true
		return GuardDecision{
			Allowed:    false,
			Blocked:    true,
			ReasonCode: "daily_pair_quota_exceeded",
			Message:    fmt.Sprintf("今日结构化委派 %s 配额已达上限 %d，已冻结待人工放行。", pairKey, dailyLimit),
			Snapshot:   g.snapshotLocked(scopeKey, st),
		}
	}
	st.dailyPairCounts[dayBucket]++
	mutated = true
	return GuardDecision{
		Allowed:  true,
		Blocked:  false,
		Snapshot: g.snapshotLocked(scopeKey, st),
	}
}

// RecordHumanTurn resets autonomous-turn and ping-pong counters when a human intervenes.
func (g *Guard) RecordHumanTurn(scopeKey string, now time.Time) ScopeSnapshot {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	g.mu.Lock()
	st := g.getOrCreateScopeLocked(scopeKey, now)
	st.autonomousTurns = 0
	st.lastPairKey = ""
	st.lastPairFrom = ""
	st.consecutivePairCount = 0
	if st.blocked && (st.blockedReason == "ping_pong_blocked" || st.blockedReason == "autonomous_turn_limit") {
		st.blocked = false
		st.blockedReason = ""
	}
	st.updatedAt = now
	snap := g.snapshotLocked(scopeKey, st)
	cb := g.onChange
	g.mu.Unlock()
	g.notifyChanged(cb)
	return snap
}

// ExtendBudget manually unblocks a frozen scope and grants additional bounded budget.
func (g *Guard) ExtendBudget(scopeKey string, extraTurns, extraDailyQuota int, now time.Time) ScopeSnapshot {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if extraTurns < 0 {
		extraTurns = 0
	}
	if extraDailyQuota < 0 {
		extraDailyQuota = 0
	}
	if extraTurns == 0 && extraDailyQuota == 0 {
		extraTurns = 4
		extraDailyQuota = 10
	}
	g.mu.Lock()
	st := g.getOrCreateScopeLocked(scopeKey, now)
	st.extraAutonomousTurns += extraTurns
	st.extraDailyQuota += extraDailyQuota
	st.consecutivePairCount = 0
	st.lastPairFrom = ""
	st.blocked = false
	st.blockedReason = ""
	st.extensionsGranted++
	st.updatedAt = now
	snap := g.snapshotLocked(scopeKey, st)
	cb := g.onChange
	g.mu.Unlock()
	g.notifyChanged(cb)
	return snap
}

// Snapshots returns a read-only view of all tracked scopes.
func (g *Guard) Snapshots() []ScopeSnapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]ScopeSnapshot, 0, len(g.scopes))
	for k, st := range g.scopes {
		out = append(out, g.snapshotLocked(k, st))
	}
	return out
}

// AllowProgressUpdate enforces progress-message noise caps:
// <= 3 intermediate updates for human tasks, <= 1 for agent-delegated subtasks.
func (g *Guard) AllowProgressUpdate(invocationID string, isDelegation bool) bool {
	key := strings.TrimSpace(invocationID)
	if key == "" {
		return false
	}
	limit := g.cfg.HumanProgressCap
	if isDelegation {
		limit = g.cfg.DelegationProgressCap
	}
	g.mu.Lock()
	if g.progressCounts[key] >= limit {
		g.mu.Unlock()
		return false
	}
	g.progressCounts[key]++
	cb := g.onChange
	g.mu.Unlock()
	g.notifyChanged(cb)
	return true
}
