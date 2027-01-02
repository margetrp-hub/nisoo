package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const partnerPolicySettingID = "nisoo_partner_policy"

type partnerPolicyConfig struct {
	AutoInviteEnabled bool `json:"autoInviteEnabled"`
}

type partnerWorkItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	State     string `json:"state"`
	UpdatedAt string `json:"updatedAt"`
}

type partnerSessionThread struct {
	SessionID          string `json:"sessionId"`
	Title              string `json:"title"`
	ProjectID          string `json:"projectId,omitempty"`
	ProjectName        string `json:"projectName,omitempty"`
	PersonaID          string `json:"personaId"`
	EngineID           string `json:"engineId,omitempty"`
	NativeThreadID     string `json:"nativeThreadId,omitempty"`
	IsEphemeral        bool   `json:"isEphemeral,omitempty"`
	MessageCount       int    `json:"messageCount"`
	LastMessagePreview string `json:"lastMessagePreview,omitempty"`
	UpdatedAt          string `json:"updatedAt"`
}

type partnerEngineOption struct {
	Value string `json:"value"` // "" | "harness:<id>" | "pool:<id>" | "model:<provider>|<model>"
	Label string `json:"label"`
	Group string `json:"group"` // auto | harness | pool | model
	Ready bool   `json:"ready"`
}

type partnerBringInCandidate struct {
	Key             string `json:"key"`
	Name            string `json:"name"`
	Detail          string `json:"detail,omitempty"`
	SourceKind      string `json:"sourceKind"`      // subscription | native_bot | local
	PreferredEngine string `json:"preferredEngine"` // harness:<id> | model:<prov>|<model>
	MemoryScope     string `json:"memoryScope"`
	PermissionLevel string `json:"permissionLevel"`
	Ready           bool   `json:"ready"`
	AlreadyAdded    bool   `json:"alreadyAdded"`
}

type partnerCardView struct {
	ID                   string            `json:"id"`
	Name                 string            `json:"name"`
	Description          string            `json:"description"`
	Personality          string            `json:"personality"`
	FirstMessage         string            `json:"firstMessage"`
	AvatarDataURI        string            `json:"avatarDataUri"`
	Tags                 []string          `json:"tags"`
	SourceFormat         string            `json:"sourceFormat"`
	LifecycleTier        string            `json:"lifecycleTier"`
	InvitedBy            string            `json:"invitedBy"`
	InvitedSessionID     string            `json:"invitedSessionId"`
	PreferredEngine      string            `json:"preferredEngine"`
	PreferredEngineLabel string            `json:"preferredEngineLabel"`
	SourceKind           string            `json:"sourceKind"`
	EntityKind           string            `json:"entityKind"` // role | agent | bot
	MemoryScope          string            `json:"memoryScope"`
	PermissionLevel      string            `json:"permissionLevel"`
	HomesteadResident    bool              `json:"homesteadResident"`
	IsPrimary            bool              `json:"isPrimary"`
	Status               string            `json:"status"` // working | resident | visiting | archived
	ActiveTaskCount      int                    `json:"activeTaskCount"`
	CompletedTaskCount   int                    `json:"completedTaskCount"`
	SessionCount         int                    `json:"sessionCount"`
	RecentWork           []partnerWorkItem      `json:"recentWork"`
	Threads              []partnerSessionThread `json:"threads"`
	UpdatedAt            string                 `json:"updatedAt"`
}

type partnersInventoryResponse struct {
	Primary            *partnerCardView          `json:"primary"`
	Promoted           []partnerCardView         `json:"promoted"`
	SessionPartners    []partnerCardView         `json:"sessionPartners"`
	Archived           []partnerCardView         `json:"archived"`
	HomesteadResidents []partnerCardView         `json:"homesteadResidents"`
	AutoInviteEnabled  bool                      `json:"autoInviteEnabled"`
	AvailableEngines   []partnerEngineOption     `json:"availableEngines"`
	BringInCandidates  []partnerBringInCandidate `json:"bringInCandidates"`
	BestWorkerHarness  string                    `json:"bestWorkerHarness,omitempty"`
}

// isRetiredModelBrandPersonaID returns true for legacy model-brand test cards
// that must never surface in the partner hub or new-partner pickers.
func isRetiredModelBrandPersonaID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "doubao", "doubao-ai", "qwen", "glm", "grok", "cmei", "gmei", "kmei":
		return true
	default:
		return false
	}
}

// isLegacyUninvitedTemplatePersona returns true for immature early seed/template
// personas that were archived by the single-companion default migration and never
// explicitly invited by the user.
func isLegacyUninvitedTemplatePersona(p nativePersona) bool {
	id := strings.ToLower(strings.TrimSpace(p.ID))
	if isRetiredModelBrandPersonaID(id) {
		return true
	}
	if p.LifecycleTier == "archived" || !p.ForegroundActive {
		switch id {
		case "aqi", "xiaoman", "su-wan", "xia-xingye", "lin-zhixia", "shen-qinghan",
			"chen-jianan", "bai-luowei", "taotaonai", "zero-cyber", "gu-yan",
			"lu-yao", "hajimi", "dafeiyu":
			if strings.TrimSpace(p.InvitedBy) == "" && p.SourceFormat != "partner_invite" && p.SourceFormat != "conversational_create" {
				return true
			}
		}
	}
	return false
}

func (a *AgentRuntime) buildAvailablePartnerEngines(ctx context.Context) ([]partnerEngineOption, map[string]string, string) {
	opts := []partnerEngineOption{
		{Value: "", Label: "自动调度（主力对话 · 重活优先借最强 Harness）", Group: "auto", Ready: true},
		{Value: "pool:primary", Label: "路由组 · 主力路由池", Group: "pool", Ready: true},
		{Value: "pool:worker", Label: "路由组 · 重活执行池", Group: "pool", Ready: true},
		{Value: "pool:lightweight", Label: "路由组 · 轻量后台池", Group: "pool", Ready: true},
	}
	labels := map[string]string{}
	for _, o := range opts {
		labels[o.Value] = o.Label
	}
	bestHarness := ""
	if h, ok := a.resolveBestWorkerHarness(ctx, ""); ok {
		bestHarness = firstNonEmpty(strings.TrimSpace(h.Label), strings.TrimSpace(h.RefID))
	}
	snap, err := a.loadTokenPoolSnapshot(ctx)
	if err != nil {
		return opts, labels, bestHarness
	}
	seen := map[string]bool{}
	// 1. Ready external Agent Harnesses (Codex / Claude Code / Gemini CLI / Antigravity / Meta Muse)
	for _, it := range snap.Items {
		if !it.Enabled || (it.Kind != "subscription_cli" && it.Kind != "native_bot") {
			continue
		}
		if strings.EqualFold(it.RefID, "magpie") || strings.TrimSpace(it.RefID) == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(it.RefID)), "bot-") {
			prov := firstNonEmpty(strings.TrimSpace(it.Provider), strings.TrimSpace(it.RefID))
			firstModel := strings.TrimSpace(it.Model)
			if len(it.Models) > 0 && strings.TrimSpace(it.Models[0]) != "" {
				firstModel = strings.TrimSpace(it.Models[0])
			}
			if prov == "" || firstModel == "" {
				continue
			}
			val := fmt.Sprintf("model:%s|%s", prov, firstModel)
			if seen[val] {
				continue
			}
			seen[val] = true
			lbl := fmt.Sprintf("外部 BOT · %s / %s", prov, firstModel)
			opts = append(opts, partnerEngineOption{Value: val, Label: lbl, Group: "model", Ready: it.Ready})
			labels[val] = lbl
			continue
		}
		val := "harness:" + strings.TrimSpace(it.RefID)
		if seen[val] {
			continue
		}
		seen[val] = true
		lbl := fmt.Sprintf("外部 Harness · %s", firstNonEmpty(strings.TrimSpace(it.Label), strings.TrimSpace(it.RefID)))
		if !it.Ready {
			lbl += "（未就绪）"
		}
		opts = append(opts, partnerEngineOption{Value: val, Label: lbl, Group: "harness", Ready: it.Ready})
		labels[val] = lbl
	}
	// 2. Enabled models from registered API / Magpie / Local providers
	for _, it := range snap.Items {
		isMagpie := it.Kind == "subscription_cli" && strings.EqualFold(it.RefID, "magpie")
		if !it.Enabled || (it.Kind != "api_key" && !isMagpie) {
			continue
		}
		prov := firstNonEmpty(strings.TrimSpace(it.Provider), strings.TrimSpace(it.RefID))
		models := it.Models
		if len(models) == 0 && strings.TrimSpace(it.Model) != "" {
			models = []string{strings.TrimSpace(it.Model)}
		}
		for _, m := range models {
			m = strings.TrimSpace(m)
			if m == "" {
				continue
			}
			val := fmt.Sprintf("model:%s|%s", prov, m)
			if seen[val] {
				continue
			}
			seen[val] = true
			lbl := fmt.Sprintf("指定模型 · %s / %s", prov, m)
			opts = append(opts, partnerEngineOption{Value: val, Label: lbl, Group: "model", Ready: it.Ready})
			labels[val] = lbl
		}
	}
	return opts, labels, bestHarness
}

func formatPreferredEngineLabel(pref string, labels map[string]string, bestHarness string) string {
	pref = strings.TrimSpace(pref)
	if pref == "" {
		if bestHarness != "" {
			return fmt.Sprintf("自动调度（重活优先借 %s）", bestHarness)
		}
		return "自动调度（跟随全局路由池）"
	}
	if lbl, ok := labels[pref]; ok {
		return lbl
	}
	if strings.HasPrefix(strings.ToLower(pref), "harness:") {
		return "外部 Harness · " + strings.TrimSpace(pref[len("harness:"):])
	}
	if strings.HasPrefix(strings.ToLower(pref), "model:") {
		return "指定模型 · " + strings.ReplaceAll(strings.TrimSpace(pref[len("model:"):]), "|", " / ")
	}
	return pref
}

func (a *AgentRuntime) loadPartnerPolicy(ctx context.Context) partnerPolicyConfig {
	cfg := partnerPolicyConfig{AutoInviteEnabled: true}
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return cfg
	}
	var raw string
	err := a.configStore.readOrPrimaryDB().QueryRowContext(
		ctx,
		`SELECT config_json FROM integration_settings WHERE id = ?`,
		partnerPolicySettingID,
	).Scan(&raw)
	if err == nil && strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	return cfg
}

func (a *AgentRuntime) savePartnerPolicy(ctx context.Context, cfg partnerPolicyConfig) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return coreInvalid("configuration store is unavailable")
	}
	raw, _ := json.Marshal(cfg)
	_, err := a.configStore.db.ExecContext(ctx, `
		INSERT INTO integration_settings (id, config_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET config_json = excluded.config_json, updated_at = excluded.updated_at
	`, partnerPolicySettingID, string(raw), mgmtNow())
	return err
}

func (a *AgentRuntime) loadPartnerWorkTelemetry(ctx context.Context) (
	activeByPersona map[string]int,
	doneByPersona map[string]int,
	allThreads []partnerSessionThread,
	recentByPersona map[string][]partnerWorkItem,
) {
	activeByPersona = map[string]int{}
	doneByPersona = map[string]int{}
	allThreads = []partnerSessionThread{}
	recentByPersona = map[string][]partnerWorkItem{}
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return
	}
	_ = ensureCompanionSessionsV3(a.configStore.db)
	rdb := a.configStore.readOrPrimaryDB()

	projectNames := map[string]string{}
	if pRows, err := rdb.QueryContext(ctx, `SELECT id, name FROM workspace_projects`); err == nil {
		for pRows.Next() {
			var pid, pname string
			if pRows.Scan(&pid, &pname) == nil {
				projectNames[strings.TrimSpace(pid)] = strings.TrimSpace(pname)
			}
		}
		_ = pRows.Close()
	}

	if rows, err := rdb.QueryContext(ctx, `
		SELECT id, persona_id, COALESCE(project_id, ''), COALESCE(engine_id, ''),
			COALESCE(native_thread_id, ''), COALESCE(is_ephemeral, 0),
			title, message_count, last_message_preview, updated_at
		FROM companion_sessions
		ORDER BY updated_at DESC
		LIMIT 200
	`); err == nil {
		for rows.Next() {
			var th partnerSessionThread
			var eph int
			if rows.Scan(
				&th.SessionID, &th.PersonaID, &th.ProjectID, &th.EngineID,
				&th.NativeThreadID, &eph,
				&th.Title, &th.MessageCount, &th.LastMessagePreview, &th.UpdatedAt,
			) != nil {
				continue
			}
			th.IsEphemeral = eph != 0
			if th.ProjectID != "" {
				th.ProjectName = projectNames[th.ProjectID]
			}
			allThreads = append(allThreads, th)
		}
		_ = rows.Close()
	}

	if rows, err := rdb.QueryContext(ctx, `
		SELECT delegation_id, from_agent, to_agent, goal, state, updated_at
		FROM swarm_delegations
		ORDER BY updated_at DESC
		LIMIT 120
	`); err == nil {
		for rows.Next() {
			var id, fromAgent, toAgent, goal, state, updatedAt string
			if rows.Scan(&id, &fromAgent, &toAgent, &goal, &state, &updatedAt) != nil {
				continue
			}
			keys := []string{strings.ToLower(strings.TrimSpace(fromAgent))}
			toKey := strings.ToLower(strings.TrimSpace(toAgent))
			if toKey != "" && toKey != keys[0] {
				keys = append(keys, toKey)
			}
			for _, k := range keys {
				if k == "" {
					continue
				}
				switch strings.ToLower(strings.TrimSpace(state)) {
				case "running", "queued", "waiting_human":
					activeByPersona[k]++
				case "completed":
					doneByPersona[k]++
				}
				if len(recentByPersona[k]) < 3 {
					title := strings.TrimSpace(goal)
					if toAgent != "" && !strings.EqualFold(toAgent, k) {
						title = fmt.Sprintf("[%s] %s", strings.TrimSpace(toAgent), truncateRunes(title, 64))
					} else {
						title = truncateRunes(title, 72)
					}
					recentByPersona[k] = append(recentByPersona[k], partnerWorkItem{
						ID:        id,
						Title:     title,
						State:     state,
						UpdatedAt: updatedAt,
					})
				}
			}
		}
		_ = rows.Close()
	}
	return
}

func (a *AgentRuntime) buildBringInCandidates(ctx context.Context, existing []nativePersona) []partnerBringInCandidate {
	existingEngines := map[string]bool{}
	for _, p := range existing {
		if p.LifecycleTier == "archived" || !p.ForegroundActive {
			continue
		}
		if pe := strings.ToLower(strings.TrimSpace(p.PreferredEngine)); pe != "" {
			existingEngines[pe] = true
		}
	}
	snap, err := a.loadTokenPoolSnapshot(ctx)
	if err != nil {
		return []partnerBringInCandidate{}
	}
	out := make([]partnerBringInCandidate, 0, 8)
	seen := map[string]bool{}
	for _, it := range snap.Items {
		if !it.Enabled {
			continue
		}
		// 1. Own subscription CLIs (Codex / Claude Code / Gemini CLI / Antigravity)
		if it.Kind == "subscription_cli" && !strings.EqualFold(it.RefID, "magpie") && strings.TrimSpace(it.RefID) != "" {
			eng := "harness:" + strings.TrimSpace(it.RefID)
			if seen[eng] {
				continue
			}
			seen[eng] = true
			out = append(out, partnerBringInCandidate{
				Key:             eng,
				Name:            firstNonEmpty(strings.TrimSpace(it.Label), strings.TrimSpace(it.RefID)),
				Detail:          "本机订阅 CLI · " + strings.TrimSpace(it.RefID),
				SourceKind:      "subscription",
				PreferredEngine: eng,
				MemoryScope:     "project",
				PermissionLevel: "approve",
				Ready:           it.Ready,
				AlreadyAdded:    existingEngines[strings.ToLower(eng)],
			})
			continue
		}
		// 2. Own external native bots (Meta Muse, etc.)
		if it.Kind == "native_bot" && strings.TrimSpace(it.RefID) != "" {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(it.RefID)), "bot-") {
				// Dedicated external bot connections are already registered directly via connect-bot.
				continue
			}
			eng := "harness:" + strings.TrimSpace(it.RefID)
			if seen[eng] {
				continue
			}
			seen[eng] = true
			detail := strings.TrimSpace(it.Model)
			if detail != "" {
				detail = "原生连接 · " + detail
			}
			out = append(out, partnerBringInCandidate{
				Key:             eng,
				Name:            firstNonEmpty(strings.TrimSpace(it.Label), strings.TrimSpace(it.RefID)),
				Detail:          detail,
				SourceKind:      "native_bot",
				PreferredEngine: eng,
				MemoryScope:     "isolated",
				PermissionLevel: "readonly",
				Ready:           it.Ready,
				AlreadyAdded:    existingEngines[strings.ToLower(eng)],
			})
			continue
		}
		// 3. Dedicated chat-capable native bots / local engines only (never dump raw API-Key routing pools, image/video, or search connections)
		if it.Kind == "api_key" {
			prov := firstNonEmpty(strings.TrimSpace(it.Provider), strings.TrimSpace(it.RefID))
			firstModel := strings.TrimSpace(it.Model)
			if len(it.Models) > 0 && strings.TrimSpace(it.Models[0]) != "" {
				firstModel = strings.TrimSpace(it.Models[0])
			}
			if prov == "" || firstModel == "" {
				continue
			}
			lowAll := strings.ToLower(prov + " " + it.Label + " " + firstModel)
			// Skip non-chat media/search/embedding/rerank providers.
			if strings.Contains(lowAll, "image") ||
				strings.Contains(lowAll, "video") ||
				strings.Contains(lowAll, "imagine") ||
				strings.Contains(lowAll, "search") ||
				strings.Contains(lowAll, "responses") ||
				strings.Contains(lowAll, "embed") ||
				strings.Contains(lowAll, "rerank") ||
				strings.Contains(lowAll, "tts") ||
				strings.Contains(lowAll, "whisper") {
				continue
			}
			isGrok := strings.Contains(lowAll, "grok")
			isLocalEngine := strings.Contains(lowAll, "ollama") || it.CostTier == "local"
			if !isGrok && !isLocalEngine {
				continue
			}
			// Deduplicate Grok to at most one chat bot candidate.
			dedupKey := fmt.Sprintf("model:%s|%s", prov, firstModel)
			if isGrok {
				dedupKey = "bot:grok"
			}
			if seen[dedupKey] {
				continue
			}
			seen[dedupKey] = true
			eng := fmt.Sprintf("model:%s|%s", prov, firstModel)
			display := firstNonEmpty(strings.TrimSpace(it.Label), prov)
			srcKind := "native_bot"
			memScope := "isolated"
			perm := "readonly"
			if isGrok {
				display = "Grok"
			} else if isLocalEngine {
				srcKind = "local"
				memScope = "project"
				perm = "approve"
			}
			out = append(out, partnerBringInCandidate{
				Key:             eng,
				Name:            display,
				Detail:          fmt.Sprintf("%s · %s", prov, firstModel),
				SourceKind:      srcKind,
				PreferredEngine: eng,
				MemoryScope:     memScope,
				PermissionLevel: perm,
				Ready:           it.Ready,
				AlreadyAdded:    existingEngines[strings.ToLower(eng)],
			})
		}
	}
	return out
}

func resolvePartnerEntityKind(p nativePersona, isPrimary bool) string {
	if isPrimary {
		return "role"
	}
	sk := strings.ToLower(strings.TrimSpace(p.SourceKind))
	if sk == "subscription" {
		return "agent"
	}
	if sk == "native_bot" || strings.EqualFold(strings.TrimSpace(p.SourceFormat), "partner_bring_in") {
		return "bot"
	}
	return "role"
}

func (a *AgentRuntime) buildPartnersInventory(ctx context.Context, sessionFilter string) (partnersInventoryResponse, error) {
	resp := partnersInventoryResponse{
		Promoted:           []partnerCardView{},
		SessionPartners:    []partnerCardView{},
		Archived:           []partnerCardView{},
		HomesteadResidents: []partnerCardView{},
		AutoInviteEnabled:  a.loadPartnerPolicy(ctx).AutoInviteEnabled,
	}
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return resp, nil
	}
	primaryID, _ := a.primaryPersonaSummary(ctx)
	engineOpts, engineLabels, bestHarness := a.buildAvailablePartnerEngines(ctx)
	resp.AvailableEngines = engineOpts
	resp.BestWorkerHarness = bestHarness

	page, err := a.configStore.listPersonas("default", 200, 0)
	if err != nil {
		return resp, err
	}
	resp.BringInCandidates = a.buildBringInCandidates(ctx, page.Items)
	activeMap, doneMap, allThreads, recentMap := a.loadPartnerWorkTelemetry(ctx)
	sessionFilter = strings.TrimSpace(sessionFilter)

	for _, p := range page.Items {
		if isRetiredModelBrandPersonaID(p.ID) && !strings.EqualFold(p.ID, primaryID) {
			continue
		}
		if isLegacyUninvitedTemplatePersona(p) && !strings.EqualFold(p.ID, primaryID) {
			continue
		}
		isPrimary := primaryID != "" && strings.EqualFold(p.ID, primaryID)
		entityKind := resolvePartnerEntityKind(p, isPrimary)
		tier := p.LifecycleTier
		if isPrimary {
			tier = "primary"
		} else if tier == "primary" {
			tier = "promoted"
		}
		homesteadResident := entityKind == "role" && (tier == "primary" || tier == "promoted")

		key := strings.ToLower(strings.TrimSpace(p.ID))
		activeTasks := activeMap[key]
		doneTasks := doneMap[key]
		recent := recentMap[key]
		if recent == nil {
			recent = []partnerWorkItem{}
		}
		partnerHarnessID := ""
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(p.PreferredEngine)), "harness:") {
			partnerHarnessID = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(p.PreferredEngine)), "harness:")))
		}
		matchedThreads := make([]partnerSessionThread, 0, 8)
		seenThread := map[string]bool{}
		for _, th := range allThreads {
			if seenThread[th.SessionID] {
				continue
			}
			isDirectPersona := strings.EqualFold(strings.TrimSpace(th.PersonaID), p.ID)
			isEngineMatch := th.EngineID != "" && (strings.EqualFold(th.EngineID, partnerHarnessID) || strings.EqualFold(th.EngineID, p.ID) || strings.EqualFold(th.EngineID, p.Name))
			if isDirectPersona || isEngineMatch {
				seenThread[th.SessionID] = true
				matchedThreads = append(matchedThreads, th)
				if len(matchedThreads) >= 24 {
					break
				}
			}
		}
		sessCnt := len(matchedThreads)

		var status string
		switch {
		case activeTasks > 0:
			status = "working"
		case tier == "session":
			status = "visiting"
		case tier == "archived":
			status = "archived"
		default:
			status = "resident"
		}

		card := partnerCardView{
			ID:                   p.ID,
			Name:                 p.Name,
			Description:          p.Description,
			Personality:          p.Personality,
			FirstMessage:         p.FirstMessage,
			AvatarDataURI:        p.AvatarDataURI,
			Tags:                 nonNilStrings(p.Tags),
			SourceFormat:         p.SourceFormat,
			LifecycleTier:        tier,
			InvitedBy:            p.InvitedBy,
			InvitedSessionID:     p.InvitedSessionID,
			PreferredEngine:      p.PreferredEngine,
			PreferredEngineLabel: formatPreferredEngineLabel(p.PreferredEngine, engineLabels, bestHarness),
			SourceKind:           p.SourceKind,
			EntityKind:           entityKind,
			MemoryScope:          p.MemoryScope,
			PermissionLevel:      p.PermissionLevel,
			HomesteadResident:    homesteadResident,
			IsPrimary:            isPrimary,
			Status:               status,
			ActiveTaskCount:      activeTasks,
			CompletedTaskCount:   doneTasks,
			SessionCount:         sessCnt,
			RecentWork:           recent,
			Threads:              matchedThreads,
			UpdatedAt:            p.UpdatedAt,
		}

		switch tier {
		case "primary":
			c := card
			resp.Primary = &c
			if homesteadResident {
				resp.HomesteadResidents = append(resp.HomesteadResidents, card)
			}
		case "promoted":
			resp.Promoted = append(resp.Promoted, card)
			if homesteadResident {
				resp.HomesteadResidents = append(resp.HomesteadResidents, card)
			}
		case "session":
			if sessionFilter == "" || p.InvitedSessionID == "" || strings.EqualFold(p.InvitedSessionID, sessionFilter) || entityKind != "role" {
				resp.SessionPartners = append(resp.SessionPartners, card)
			}
		case "archived":
			resp.Archived = append(resp.Archived, card)
		}
	}

	// Ensure Primary is always first in HomesteadResidents
	if resp.Primary != nil && len(resp.HomesteadResidents) > 1 && resp.HomesteadResidents[0].ID != resp.Primary.ID {
		reordered := make([]partnerCardView, 0, len(resp.HomesteadResidents))
		reordered = append(reordered, *resp.Primary)
		for _, r := range resp.HomesteadResidents {
			if r.ID != resp.Primary.ID {
				reordered = append(reordered, r)
			}
		}
		resp.HomesteadResidents = reordered
	}
	return resp, nil
}

func (a *AgentRuntime) handleCompanionPartners(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	switch path {
	case "/api/v1/companion/partners":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		sessionID := strings.TrimSpace(r.URL.Query().Get("sessionId"))
		inv, err := a.buildPartnersInventory(r.Context(), sessionID)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, inv)
		return nil

	case "/api/v1/companion/partners/policy":
		switch r.Method {
		case http.MethodGet:
			mgmtWriteData(w, http.StatusOK, a.loadPartnerPolicy(r.Context()))
			return nil
		case http.MethodPut:
			var req struct {
				AutoInviteEnabled bool `json:"autoInviteEnabled"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("autoInviteEnabled"), "partner policy", &req); err != nil {
				return err
			}
			cfg := partnerPolicyConfig{AutoInviteEnabled: req.AutoInviteEnabled}
			if err := a.savePartnerPolicy(r.Context(), cfg); err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, cfg)
			return nil
		default:
			return mgmtMethodNotAllowed()
		}

	case "/api/v1/companion/partners/invite":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var req struct {
			Name            string   `json:"name"`
			Description     string   `json:"description"`
			Personality     string   `json:"personality"`
			SystemPrompt    string   `json:"systemPrompt"`
			FirstMessage    string   `json:"firstMessage"`
			Scope           string   `json:"scope"`           // session | promoted
			SessionID       string   `json:"sessionId"`       // optional active session
			InvitedBy       string   `json:"invitedBy"`       // user | auto
			PreferredEngine string   `json:"preferredEngine"` // "" | harness:<id> | pool:<id> | model:<prov>|<model>
			SourceKind      string   `json:"sourceKind"`      // local | subscription | native_bot
			MemoryScope     string   `json:"memoryScope"`     // all | project | isolated
			PermissionLevel string   `json:"permissionLevel"` // readonly | approve | project_write
			Tags            []string `json:"tags"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet(
			"name", "description", "personality", "systemPrompt", "firstMessage",
			"scope", "sessionId", "invitedBy", "preferredEngine", "sourceKind",
			"memoryScope", "permissionLevel", "tags",
		), "partner invite", &req); err != nil {
			return err
		}
		name := truncateRunes(strings.TrimSpace(req.Name), 48)
		if name == "" {
			return coreInvalid("请填写要邀请的伙伴称呼")
		}
		desc := truncateRunes(strings.TrimSpace(req.Description), 240)
		pers := truncateRunes(strings.TrimSpace(req.Personality), 600)
		sysPrompt := truncateRunes(strings.TrimSpace(req.SystemPrompt), 4000)
		if sysPrompt == "" {
			sysPrompt = fmt.Sprintf("你是被邀请加入协作的伙伴「%s」。%s\n性格与表达：%s\n请以清晰、真诚、专业的方式协助用户。", name, desc, pers)
		}
		firstMsg := truncateRunes(strings.TrimSpace(req.FirstMessage), 320)
		if firstMsg == "" {
			firstMsg = fmt.Sprintf("你好，我是%s。说说你现在想推进什么，我们直接开始。", name)
		}
		if sensitiveWorkText(sysPrompt) || sensitiveWorkText(desc) || sensitiveWorkText(pers) {
			return coreInvalid("伙伴设定中检测到敏感凭据片段，已拒绝保存")
		}

		scope := strings.ToLower(strings.TrimSpace(req.Scope))
		if scope != "promoted" {
			scope = "session"
		}
		invitedBy := strings.ToLower(strings.TrimSpace(req.InvitedBy))
		if invitedBy != "auto" {
			invitedBy = "user"
		}
		sessionID := strings.TrimSpace(req.SessionID)
		if scope == "promoted" {
			sessionID = ""
		}

		existingPrimary, _ := a.primaryPersonaSummary(r.Context())
		if existingPrimary == "" {
			scope = "primary"
			sessionID = ""
		}

		pid, err := randomID("partner")
		if err != nil {
			return err
		}
		pid = strings.ToLower(strings.ReplaceAll(pid, "_", "-"))

		tags := req.Tags
		if len(tags) == 0 {
			switch scope {
			case "primary":
				tags = []string{"主控伙伴", "已入住家园"}
			case "promoted":
				tags = []string{"常驻伙伴", "已入住家园"}
			default:
				tags = []string{"受邀伙伴", "本会话"}
			}
		}

		ns := "default"
		srcFmt := "partner_invite"
		srcVer := "1"
		charVer := "1.0"
		creator := "user-invite"
		if invitedBy == "auto" {
			creator = "auto-invite"
		}
		fg := true
		prefEngine := truncateRunes(strings.TrimSpace(req.PreferredEngine), 160)
		srcKind := strings.TrimSpace(req.SourceKind)
		memScope := strings.TrimSpace(req.MemoryScope)
		permLevel := strings.TrimSpace(req.PermissionLevel)
		created, err := a.configStore.createPersona(corePersonaPayload{
			ID:               &pid,
			Namespace:        &ns,
			Name:             &name,
			Description:      &desc,
			Personality:      &pers,
			FirstMessage:     &firstMsg,
			SystemPrompt:     &sysPrompt,
			Tags:             &tags,
			Creator:          &creator,
			CharacterVersion: &charVer,
			SourceFormat:     &srcFmt,
			SourceVersion:    &srcVer,
			ForegroundActive: &fg,
			LifecycleTier:    &scope,
			InvitedBy:        &invitedBy,
			InvitedSessionID: &sessionID,
			PreferredEngine:  &prefEngine,
			SourceKind:       &srcKind,
			MemoryScope:      &memScope,
			PermissionLevel:  &permLevel,
		})
		if err != nil {
			return err
		}
		if scope == "primary" {
			_, _ = a.configStore.db.ExecContext(
				r.Context(),
				`UPDATE runtime_config SET active_persona_id = ?, updated_at = ? WHERE id = 1`,
				created.ID, mgmtNow(),
			)
		}
		_ = a.configStore.ensurePersonaReadyForCompanion(created, companionReadyOptions{})

		if sessionID != "" {
			if evID, idErr := randomID("evinv"); idErr == nil {
				_, _ = a.upsertExecutionReceipt(r.Context(), executionReceiptRecord{
					SessionID: sessionID,
					Source:    "core",
					EventID:   evID,
					Seq:       1,
					Kind:      "command_receipt",
					State:     "verified",
					Payload: map[string]any{
						"workerRole":         "邀请伙伴",
						"partnerAction":      "invited",
						"engineLabel":        "主控",
						"tokenSource":        "local",
						"pipeline":           fmt.Sprintf("已邀请「%s」加入（%s）", name, firstNonEmpty(desc, "按需协助")),
						"createdPersonaId":   created.ID,
						"createdPersonaName": created.Name,
						"createdPersonaDesc": created.Description,
						"lifecycleTier":      created.LifecycleTier,
						"homesteadResident":  created.HomesteadResident,
						"undoable":           true,
						"waypoints":          []string{"turn", "write"},
					},
				})
			}
		}

		mgmtWriteData(w, http.StatusCreated, map[string]any{
			"ok":                true,
			"partner":           created,
			"homesteadResident": created.HomesteadResident,
		})
		return nil

	case "/api/v1/companion/partners/bring-in":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var req struct {
			Name            string `json:"name"`
			SourceKind      string `json:"sourceKind"`      // subscription | native_bot | local
			PreferredEngine string `json:"preferredEngine"` // harness:<id> | model:<prov>|<model>
			MemoryScope     string `json:"memoryScope"`     // all | project | isolated
			PermissionLevel string `json:"permissionLevel"` // readonly | approve | project_write
			Resident        bool   `json:"resident"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet(
			"name", "sourceKind", "preferredEngine", "memoryScope", "permissionLevel", "resident",
		), "partner bring-in", &req); err != nil {
			return err
		}
		name := truncateRunes(strings.TrimSpace(req.Name), 48)
		prefEngine := truncateRunes(strings.TrimSpace(req.PreferredEngine), 160)
		if name == "" || prefEngine == "" {
			return coreInvalid("name and preferredEngine are required")
		}
		srcKind := strings.ToLower(strings.TrimSpace(req.SourceKind))
		if srcKind != "subscription" && srcKind != "native_bot" && srcKind != "local" {
			srcKind = "native_bot"
		}
		memScope := strings.ToLower(strings.TrimSpace(req.MemoryScope))
		if memScope == "" {
			switch srcKind {
			case "subscription":
				memScope = "project"
			case "local":
				memScope = "all"
			default:
				memScope = "isolated"
			}
		}
		permLevel := strings.ToLower(strings.TrimSpace(req.PermissionLevel))
		if permLevel == "" {
			if srcKind == "native_bot" {
				permLevel = "readonly"
			} else {
				permLevel = "approve"
			}
		}
		tier := "session"
		if req.Resident {
			tier = "promoted"
		}
		existingPrimary, _ := a.primaryPersonaSummary(r.Context())
		if existingPrimary == "" && req.Resident {
			tier = "primary"
		}
		// Idempotent check: if an active partner with the exact same preferredEngine already exists, reuse it.
		if page, lErr := a.configStore.listPersonas("default", 200, 0); lErr == nil {
			for _, ex := range page.Items {
				if ex.LifecycleTier == "archived" || !ex.ForegroundActive {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(ex.PreferredEngine), prefEngine) {
					mgmtWriteData(w, http.StatusOK, map[string]any{
						"ok":      true,
						"partner": ex,
						"message": fmt.Sprintf("「%s」已在 BOT / Agent 列表中", ex.Name),
					})
					return nil
				}
			}
		}
		pid, err := randomID("bot")
		if err != nil {
			return err
		}
		pid = strings.ToLower(strings.ReplaceAll(pid, "_", "-"))
		ns := "default"
		desc := "已纳入本地治理"
		sysPrompt := fmt.Sprintf("你是被纳入用户本地治理中枢的协作伙伴「%s」。严格遵守当前分配的记忆边界与执行权限，直接高效协作。", name)
		firstMsg := fmt.Sprintf("已接入，我是 %s。", name)
		srcFmt := "partner_bring_in"
		srcVer := "1"
		charVer := "1.0"
		creator := "user-bring-in"
		invBy := "user"
		fg := true
		tags := []string{srcKind, "可治理"}
		created, err := a.configStore.createPersona(corePersonaPayload{
			ID:               &pid,
			Namespace:        &ns,
			Name:             &name,
			Description:      &desc,
			FirstMessage:     &firstMsg,
			SystemPrompt:     &sysPrompt,
			Tags:             &tags,
			Creator:          &creator,
			CharacterVersion: &charVer,
			SourceFormat:     &srcFmt,
			SourceVersion:    &srcVer,
			ForegroundActive: &fg,
			LifecycleTier:    &tier,
			InvitedBy:        &invBy,
			PreferredEngine:  &prefEngine,
			SourceKind:       &srcKind,
			MemoryScope:      &memScope,
			PermissionLevel:  &permLevel,
		})
		if err != nil {
			return err
		}
		if tier == "primary" {
			_, _ = a.configStore.db.ExecContext(
				r.Context(),
				`UPDATE runtime_config SET active_persona_id = ?, updated_at = ? WHERE id = 1`,
				created.ID, mgmtNow(),
			)
		}
		_ = a.configStore.ensurePersonaReadyForCompanion(created, companionReadyOptions{})
		mgmtWriteData(w, http.StatusCreated, map[string]any{
			"ok":      true,
			"partner": created,
			"message": fmt.Sprintf("已将「%s」带入伙伴", created.Name),
		})
		return nil

	case "/api/v1/companion/partners/connect-bot":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var req struct {
			Name            string `json:"name"`
			Preset          string `json:"preset"` // grok | custom
			APIBase         string `json:"apiBase"`
			Model           string `json:"model"`
			APIKey          string `json:"apiKey"`
			MemoryScope     string `json:"memoryScope"`     // all | project | isolated
			PermissionLevel string `json:"permissionLevel"` // readonly | approve | project_write
		}
		if _, err := decodeCoreObject(r, coreFieldSet(
			"name", "preset", "apiBase", "model", "apiKey", "memoryScope", "permissionLevel",
		), "connect external bot", &req); err != nil {
			return err
		}
		preset := strings.ToLower(strings.TrimSpace(req.Preset))
		name := truncateRunes(strings.TrimSpace(req.Name), 48)
		if name == "" {
			if preset == "grok" {
				name = "Grok Bot"
			} else {
				return coreInvalid("请填写外部 BOT 称呼")
			}
		}
		rawBase := strings.TrimSpace(req.APIBase)
		if rawBase == "" && preset == "grok" {
			rawBase = "https://api.x.ai/v1"
		}
		rawBase = strings.TrimRight(rawBase, "/")
		parsedURL, err := url.Parse(rawBase)
		if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
			return coreInvalid("请填写有效的 http(s) API 地址")
		}
		modelName := strings.TrimSpace(req.Model)
		if modelName == "" && preset == "grok" {
			modelName = "grok-4"
		}
		if modelName == "" || len([]rune(modelName)) > 160 {
			return coreInvalid("请填写有效的 Bot 模型标识（1-160 字符）")
		}
		lowHost := strings.ToLower(parsedURL.Hostname())
		isLocal := lowHost == "127.0.0.1" || lowHost == "localhost" || lowHost == "::1"
		apiKey := strings.TrimSpace(req.APIKey)
		if apiKey == "" && !isLocal {
			return coreInvalid("请填写该外部 BOT 的 API Key")
		}
		if len(apiKey) > 16384 {
			return coreInvalid("API Key 长度超限")
		}
		if apiKey == "" && isLocal {
			apiKey = "local-bot"
		}
		memScope := strings.ToLower(strings.TrimSpace(req.MemoryScope))
		if memScope != "all" && memScope != "project" && memScope != "isolated" {
			memScope = "isolated"
		}
		permLevel := strings.ToLower(strings.TrimSpace(req.PermissionLevel))
		if permLevel != "readonly" && permLevel != "approve" && permLevel != "project_write" {
			permLevel = "readonly"
		}

		pid, err := randomID("bot")
		if err != nil {
			return err
		}
		pid = strings.ToLower(strings.ReplaceAll(pid, "_", "-"))
		// Safe uppercase alphanumeric suffix for managed credential ref (NISOO_BOT_<HEX>_API_KEY)
		var refBuf strings.Builder
		for _, ch := range strings.ToUpper(pid) {
			if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
				refBuf.WriteRune(ch)
			}
		}
		credRef := "NISOO_" + refBuf.String() + "_API_KEY"
		if len(credRef) > 64 {
			credRef = credRef[:56] + "_API_KEY"
		}
		if !managedCredentialNameAllowed(credRef) {
			return coreInvalid("无法生成受信任的凭据引用名")
		}
		if credPath := managedCredentialPath(); strings.TrimSpace(credPath) != "" {
			if cErr := updateManagedEnvFile(credPath, credRef, apiKey); cErr != nil && nisooEnv("MANAGED_CREDENTIALS_FILE") != "" {
				return cErr
			}
		}
		a.applyManagedCredential(credRef, apiKey)

		now := time.Now().UTC().Format(time.RFC3339Nano)
		connID := pid
		endpointID := pid + "-chat"
		tx, err := a.configStore.db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err = tx.Exec(`
			INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
			VALUES (?, ?, 'openai', ?, ?, '', 120, 1, ?, ?)
		`, connID, connID, rawBase, credRef, now, now); err != nil {
			return err
		}
		if _, err = tx.Exec(`
			INSERT INTO model_endpoints (
				id, provider, model, enabled, capabilities_json,
				input_cost_per_million, output_cost_per_million,
				quality_score, priority, max_context_tokens, execution_kind, adapter_ref,
				created_at, updated_at
			) VALUES (?, ?, ?, 1, '["chat","vision","tool_calling","json_output"]', 0, 0, 0.9, 120, 128000, 'llm', 'openai', ?, ?)
		`, endpointID, connID, modelName, now, now); err != nil {
			return err
		}
		if _, err = tx.Exec(`
			INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
			VALUES (?, ?, ?)
		`, endpointID, connID, now); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}

		prefEngine := fmt.Sprintf("model:%s|%s", connID, modelName)
		ns := "default"
		desc := fmt.Sprintf("外部 BOT · %s（%s）", parsedURL.Host, modelName)
		sysPrompt := fmt.Sprintf("你是被纳入用户本地治理中枢的外部 BOT「%s」。严格遵守当前分配的记忆边界与执行权限，直接高效协作。", name)
		firstMsg := fmt.Sprintf("已接入，我是 %s。", name)
		srcFmt := "partner_bring_in"
		srcVer := "1"
		charVer := "1.0"
		creator := "user-connect-bot"
		invBy := "user"
		tier := "session"
		srcKind := "native_bot"
		fg := true
		tags := []string{"native_bot", "可治理"}
		created, err := a.configStore.createPersona(corePersonaPayload{
			ID:               &pid,
			Namespace:        &ns,
			Name:             &name,
			Description:      &desc,
			FirstMessage:     &firstMsg,
			SystemPrompt:     &sysPrompt,
			Tags:             &tags,
			Creator:          &creator,
			CharacterVersion: &charVer,
			SourceFormat:     &srcFmt,
			SourceVersion:    &srcVer,
			ForegroundActive: &fg,
			LifecycleTier:    &tier,
			InvitedBy:        &invBy,
			PreferredEngine:  &prefEngine,
			SourceKind:       &srcKind,
			MemoryScope:      &memScope,
			PermissionLevel:  &permLevel,
		})
		if err != nil {
			return err
		}
		_ = a.configStore.ensurePersonaReadyForCompanion(created, companionReadyOptions{})
		mgmtWriteData(w, http.StatusCreated, map[string]any{
			"ok":      true,
			"partner": created,
			"message": fmt.Sprintf("已接入外部 BOT「%s」", created.Name),
		})
		return nil
	}

	// Item actions: /api/v1/companion/partners/{id}/{promote|archive|restore|set-primary|engine|governance}
	if strings.HasPrefix(path, "/api/v1/companion/partners/") {
		rest := strings.TrimPrefix(path, "/api/v1/companion/partners/")
		parts := strings.Split(strings.Trim(rest, "/"), "/")
		if len(parts) != 2 {
			return coreInvalid("invalid partner action path")
		}
		pid := strings.TrimSpace(parts[0])
		action := strings.ToLower(strings.TrimSpace(parts[1]))
		if action == "engine" || action == "governance" {
			if r.Method != http.MethodPut && r.Method != http.MethodPost {
				return mgmtMethodNotAllowed()
			}
		} else if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		if pid == "" {
			return coreInvalid("partner id is required")
		}
		target, found, err := a.configStore.persona("default", pid)
		if err != nil {
			return err
		}
		if !found {
			return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "未找到该伙伴"}
		}
		primaryID, _ := a.primaryPersonaSummary(r.Context())

		switch action {
		case "governance":
			var req struct {
				MemoryScope       *string `json:"memoryScope"`
				PermissionLevel   *string `json:"permissionLevel"`
				PreferredEngine   *string `json:"preferredEngine"`
				HomesteadResident *bool   `json:"homesteadResident"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet(
				"memoryScope", "permissionLevel", "preferredEngine", "homesteadResident",
			), "partner governance", &req); err != nil {
				return err
			}
			upd := corePersonaPayload{
				MemoryScope:     req.MemoryScope,
				PermissionLevel: req.PermissionLevel,
				PreferredEngine: req.PreferredEngine,
			}
			if req.HomesteadResident != nil && !strings.EqualFold(pid, primaryID) {
				if resolvePartnerEntityKind(target, false) != "role" && *req.HomesteadResident {
					return coreInvalid("外部 BOT 与执行 Agent 不入住家园，仅本地角色可入住家园")
				}
				if *req.HomesteadResident {
					tier := "promoted"
					fg := true
					emptySess := ""
					upd.LifecycleTier = &tier
					upd.ForegroundActive = &fg
					upd.InvitedSessionID = &emptySess
				} else {
					tier := "session"
					fg := true
					upd.LifecycleTier = &tier
					upd.ForegroundActive = &fg
				}
			}
			updated, _, uErr := a.configStore.updatePersona("default", pid, upd)
			if uErr != nil {
				return uErr
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":      true,
				"partner": updated,
				"message": fmt.Sprintf("已更新「%s」的治理规则", updated.Name),
			})
			return nil

		case "engine":
			var req struct {
				PreferredEngine string `json:"preferredEngine"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("preferredEngine"), "partner engine", &req); err != nil {
				return err
			}
			pref := truncateRunes(strings.TrimSpace(req.PreferredEngine), 160)
			updated, _, uErr := a.configStore.updatePersona("default", pid, corePersonaPayload{
				PreferredEngine: &pref,
			})
			if uErr != nil {
				return uErr
			}
			_, labels, bestHarness := a.buildAvailablePartnerEngines(r.Context())
			lbl := formatPreferredEngineLabel(updated.PreferredEngine, labels, bestHarness)
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":                   true,
				"partner":              updated,
				"preferredEngine":      updated.PreferredEngine,
				"preferredEngineLabel": lbl,
				"message":              fmt.Sprintf("已更新「%s」的指派引擎：%s", updated.Name, lbl),
			})
			return nil
		case "promote":
			tier := "promoted"
			fg := true
			emptySess := ""
			updated, _, uErr := a.configStore.updatePersona("default", pid, corePersonaPayload{
				LifecycleTier:    &tier,
				ForegroundActive: &fg,
				InvitedSessionID: &emptySess,
			})
			if uErr != nil {
				return uErr
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":                true,
				"partner":           updated,
				"homesteadResident": true,
				"message":           fmt.Sprintf("「%s」已留作常驻并入住家园", updated.Name),
			})
			return nil

		case "archive":
			if strings.EqualFold(pid, primaryID) {
				return coreInvalid("不能送走当前默认主控，请先切换其他常驻伙伴为主控")
			}
			tier := "archived"
			fg := false
			updated, _, uErr := a.configStore.updatePersona("default", pid, corePersonaPayload{
				LifecycleTier:    &tier,
				ForegroundActive: &fg,
			})
			if uErr != nil {
				return uErr
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":                true,
				"partner":           updated,
				"homesteadResident": false,
				"message":           fmt.Sprintf("已送走「%s」（随时可从已送走列表中请回）", updated.Name),
			})
			return nil

		case "restore":
			tier := "promoted"
			fg := true
			updated, _, uErr := a.configStore.updatePersona("default", pid, corePersonaPayload{
				LifecycleTier:    &tier,
				ForegroundActive: &fg,
			})
			if uErr != nil {
				return uErr
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":                true,
				"partner":           updated,
				"homesteadResident": true,
				"message":           fmt.Sprintf("已请回「%s」并重新入住家园", updated.Name),
			})
			return nil

		case "set-primary":
			now := mgmtNow()
			if primaryID != "" && !strings.EqualFold(primaryID, pid) {
				_, _ = a.configStore.db.ExecContext(
					r.Context(),
					`UPDATE personas SET lifecycle_tier = 'promoted', foreground_active = 1, updated_at = ? WHERE namespace = 'default' AND id = ?`,
					now, primaryID,
				)
			}
			tier := "primary"
			fg := true
			emptySess := ""
			updated, _, uErr := a.configStore.updatePersona("default", pid, corePersonaPayload{
				LifecycleTier:    &tier,
				ForegroundActive: &fg,
				InvitedSessionID: &emptySess,
			})
			if uErr != nil {
				return uErr
			}
			_, _ = a.configStore.db.ExecContext(
				r.Context(),
				`UPDATE runtime_config SET active_persona_id = ?, updated_at = ? WHERE id = 1`,
				updated.ID, now,
			)
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":                true,
				"partner":           updated,
				"primaryPersonaId":  updated.ID,
				"homesteadResident": true,
				"message":           fmt.Sprintf("「%s」已设为默认主控", updated.Name),
			})
			return nil

		default:
			_ = target
			return coreInvalid("unsupported partner action: " + action)
		}
	}

	return coreInvalid("unsupported partner endpoint")
}
