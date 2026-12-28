package main

// Ledger transparency: every partner dispatch / room round lands in
// swarm_delegations with usage in result_summary. This file parses that
// usage back out for GET /api/v1/partners/ledger and estimates cost ONLY
// when a real price row exists in model_endpoints for the exact model
// that did the work. No price table, no invented number:
// costEstimate=null + costNote explaining why.

import (
	"encoding/json"
	"net/http"
	"strings"
)

// partnerUsageView is the normalized token usage for one ledger row.
type partnerUsageView struct {
	PromptTokens     int64                   `json:"promptTokens"`
	CompletionTokens int64                   `json:"completionTokens"`
	TotalTokens      int64                   `json:"totalTokens"`
	ByPartner        []partnerUsageByPartner `json:"byPartner,omitempty"`
}

type partnerUsageByPartner struct {
	PartnerID        string `json:"partnerId"`
	Model            string `json:"model,omitempty"`
	PromptTokens     int64  `json:"promptTokens"`
	CompletionTokens int64  `json:"completionTokens"`
	TotalTokens      int64  `json:"totalTokens"`
}

type partnerLedgerItem struct {
	swarmDelegationRecord
	Usage        *partnerUsageView `json:"usage"`
	CostEstimate *float64          `json:"costEstimate"`
	CostCurrency string            `json:"costCurrency,omitempty"`
	CostNote     string            `json:"costNote"`
}

// usageTokensFromMap normalizes the token field spellings partners and
// model channels actually return (prompt_tokens / input_tokens / camelCase).
func usageTokensFromMap(m map[string]any) (prompt, completion, total int64, present bool) {
	get := func(keys ...string) (int64, bool) {
		for _, key := range keys {
			if v, ok := m[key]; ok {
				if f, ok := v.(float64); ok {
					return int64(f), true
				}
			}
		}
		return 0, false
	}
	var pOK, cOK, tOK bool
	prompt, pOK = get("prompt_tokens", "input_tokens", "promptTokens", "inputTokens")
	completion, cOK = get("completion_tokens", "output_tokens", "completionTokens", "outputTokens")
	total, tOK = get("total_tokens", "totalTokens")
	if total == 0 && (prompt > 0 || completion > 0) {
		total = prompt + completion
	}
	return prompt, completion, total, pOK || cOK || tOK
}

// parseLedgerUsage extracts usage + the model(s) that produced it from a
// result_summary JSON blob. Dispatch rows carry {usage, model}; room/chat
// sediment carries {usage:{…, byPartner:[{partnerId, model, …}]}}.
func parseLedgerUsage(resultSummary string) (*partnerUsageView, []partnerUsageByPartner) {
	var summary map[string]any
	if json.Unmarshal([]byte(resultSummary), &summary) != nil {
		return nil, nil
	}
	rawUsage, _ := summary["usage"].(map[string]any)
	if rawUsage == nil {
		return nil, nil
	}
	prompt, completion, total, present := usageTokensFromMap(rawUsage)
	byPartner := []partnerUsageByPartner{}
	if list, ok := rawUsage["byPartner"].([]any); ok {
		for _, item := range list {
			entry, _ := item.(map[string]any)
			if entry == nil {
				continue
			}
			p, c, t, _ := usageTokensFromMap(entry)
			partnerID, _ := entry["partnerId"].(string)
			model, _ := entry["model"].(string)
			byPartner = append(byPartner, partnerUsageByPartner{
				PartnerID: partnerID, Model: model,
				PromptTokens: p, CompletionTokens: c, TotalTokens: t,
			})
		}
	}
	if len(byPartner) > 0 && total == 0 {
		for _, entry := range byPartner {
			prompt += entry.PromptTokens
			completion += entry.CompletionTokens
			total += entry.TotalTokens
		}
		present = true
	}
	if !present && len(byPartner) == 0 {
		return nil, nil
	}
	view := &partnerUsageView{
		PromptTokens: prompt, CompletionTokens: completion, TotalTokens: total,
	}
	if len(byPartner) > 0 {
		view.ByPartner = byPartner
	} else if model, _ := summary["model"].(string); strings.TrimSpace(model) != "" {
		partnerID, _ := summary["partnerId"].(string)
		byPartner = []partnerUsageByPartner{{
			PartnerID: partnerID, Model: model,
			PromptTokens: prompt, CompletionTokens: completion, TotalTokens: total,
		}}
	}
	return view, byPartner
}

// modelPricePerMillion returns the unique priced endpoint row for a model.
// Zero or multiple distinct prices → not priced (never guess which
// provider's table applies to a partner's platform model).
func (a *AgentRuntime) modelPricePerMillion(model string) (input, output float64, currency string, ok bool) {
	if a == nil || a.configStore == nil || a.configStore.db == nil || strings.TrimSpace(model) == "" {
		return 0, 0, "", false
	}
	rows, err := a.configStore.readOrPrimaryDB().Query(`
		SELECT input_cost_per_million, output_cost_per_million, COALESCE(pricing_currency, 'USD')
		FROM model_endpoints
		WHERE model = ? AND (input_cost_per_million > 0 OR output_cost_per_million > 0)
	`, model)
	if err != nil {
		return 0, 0, "", false
	}
	defer rows.Close()
	found := 0
	for rows.Next() {
		var in, out float64
		var cur string
		if err := rows.Scan(&in, &out, &cur); err != nil {
			continue
		}
		if found == 0 {
			input, output, currency = in, out, cur
		} else if in != input || out != output || cur != currency {
			return 0, 0, "", false // ambiguous price table
		}
		found++
	}
	return input, output, currency, found > 0
}

// enrichLedgerItem adds usage / costEstimate / costNote to one row.
func (a *AgentRuntime) enrichLedgerItem(rec swarmDelegationRecord) partnerLedgerItem {
	item := partnerLedgerItem{swarmDelegationRecord: rec}
	usage, byPartner := parseLedgerUsage(rec.ResultSummary)
	item.Usage = usage
	switch {
	case usage == nil:
		item.CostNote = "伙伴未回报用量，费用未知，不编造"
	case usage.TotalTokens == 0:
		item.CostNote = "伙伴回报用量为 0（网页通道估算/未计量），费用未知，不编造"
	default:
		// Price only when every contributing model has a unique real
		// price row; a partially priced row stays null rather than
		// understating the bill.
		total := 0.0
		currency := ""
		priced := len(byPartner) > 0
		for _, entry := range byPartner {
			in, out, cur, ok := a.modelPricePerMillion(entry.Model)
			if !ok || (currency != "" && cur != currency) {
				priced = false
				break
			}
			currency = cur
			total += float64(entry.PromptTokens)/1_000_000*in +
				float64(entry.CompletionTokens)/1_000_000*out
		}
		if priced {
			estimate := total
			item.CostEstimate = &estimate
			item.CostCurrency = currency
			item.CostNote = "按本地 model_endpoints 价格表估算（真实账单以伙伴/供应商为准）"
		} else {
			item.CostNote = "有真实用量，但本地没有该模型的价格表，费用估算未知，不编造"
		}
	}
	return item
}

func (a *AgentRuntime) handlePartnerLedger(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	records, err := a.listSwarmDelegations(r.Context(), "", "", 40)
	if err != nil {
		return err
	}
	items := make([]partnerLedgerItem, 0, len(records))
	var totalTokens int64
	pricedItems := 0
	var totalCost float64
	costCurrency := ""
	for _, rec := range records {
		item := a.enrichLedgerItem(rec)
		if item.Usage != nil {
			totalTokens += item.Usage.TotalTokens
		}
		if item.CostEstimate != nil {
			pricedItems++
			totalCost += *item.CostEstimate
			costCurrency = item.CostCurrency
		}
		items = append(items, item)
	}
	totals := map[string]any{
		"totalTokens": totalTokens,
		"pricedItems": pricedItems,
		"items":       len(items),
	}
	if pricedItems > 0 {
		totals["costEstimate"] = totalCost
		totals["costCurrency"] = costCurrency
		totals["costNote"] = "仅含本地有价格表的行；其余行费用未知，未计入"
	} else {
		totals["costEstimate"] = nil
		totals["costNote"] = "本地没有可用的模型价格表，总费用未知，不编造"
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "totals": totals})
	return nil
}

// aggregateOutcomeUsage folds per-member usage into the sediment ledger
// shape {promptTokens, completionTokens, totalTokens, byPartner:[…]}.
// Returns nil when nobody reported usage, so old rows stay honest.
func aggregateOutcomeUsage(outcomes []memberOutcome) map[string]any {
	byPartner := []map[string]any{}
	var prompt, completion, total int64
	for _, outcome := range outcomes {
		if outcome.usage == nil {
			continue
		}
		p, c, t, present := usageTokensFromMap(outcome.usage)
		if !present {
			continue
		}
		prompt += p
		completion += c
		total += t
		byPartner = append(byPartner, map[string]any{
			"partnerId":        outcome.partner.ID,
			"model":            outcome.partner.Model,
			"promptTokens":     p,
			"completionTokens": c,
			"totalTokens":      t,
		})
	}
	if len(byPartner) == 0 {
		return nil
	}
	return map[string]any{
		"promptTokens":     prompt,
		"completionTokens": completion,
		"totalTokens":      total,
		"byPartner":        byPartner,
	}
}
