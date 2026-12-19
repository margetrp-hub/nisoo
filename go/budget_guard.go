package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const usageBudgetPath = "/api/v1/usage/budget"

type workspaceBudgetPolicy struct {
	ScopeType     string  `json:"scopeType"` // workspace | project
	ScopeID       string  `json:"scopeId"`
	HardLimitUSD  float64 `json:"hardLimitUsd"`
	WarnRatio     float64 `json:"warnRatio"`
	MaxTurnTokens int     `json:"maxTurnTokens"`
	Enabled       bool    `json:"enabled"`
	SpentMonthUSD float64 `json:"spentMonthUsd"`
	Exceeded      bool    `json:"exceeded"`
	Warning       bool    `json:"warning"`
	UpdatedAt     string  `json:"updatedAt,omitempty"`
}

func (a *AgentRuntime) loadBudgetPolicy(ctx context.Context, scopeType, scopeID string) (workspaceBudgetPolicy, error) {
	return a.loadBudgetPolicyWithSpend(ctx, scopeType, scopeID, true)
}

func (a *AgentRuntime) loadBudgetPolicyWithSpend(ctx context.Context, scopeType, scopeID string, alwaysComputeSpend bool) (workspaceBudgetPolicy, error) {
	if scopeType == "" {
		scopeType = "workspace"
	}
	if scopeID == "" {
		scopeID = "default"
	}
	pol := workspaceBudgetPolicy{
		ScopeType: scopeType,
		ScopeID:   scopeID,
		WarnRatio: 0.8,
	}
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return pol, nil
	}
	db := a.configStore.readOrPrimaryDB()
	var enabled int
	err := db.QueryRowContext(ctx,
		`SELECT hard_limit_usd, warn_ratio, max_turn_tokens, enabled, updated_at
		 FROM workspace_budget_policies WHERE scope_type=? AND scope_id=?`,
		scopeType, scopeID).Scan(&pol.HardLimitUSD, &pol.WarnRatio, &pol.MaxTurnTokens, &enabled, &pol.UpdatedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return pol, err
	}
	pol.Enabled = enabled == 1
	if !alwaysComputeSpend && (!pol.Enabled || pol.HardLimitUSD <= 0) {
		return pol, nil
	}

	monthStart := time.Now().UTC().Format("2006-01") + "-01T00:00:00Z"
	var spent float64
	if scopeType == "project" && scopeID != "" && scopeID != "default" {
		_ = db.QueryRowContext(ctx,
			`SELECT COALESCE(SUM(estimated_cost), 0) FROM model_usage_events WHERE project_id = ? AND created_at >= ?`,
			scopeID, monthStart).Scan(&spent)
	} else {
		_ = db.QueryRowContext(ctx,
			`SELECT COALESCE(SUM(estimated_cost), 0) FROM model_usage_events WHERE created_at >= ?`,
			monthStart).Scan(&spent)
	}
	pol.SpentMonthUSD = spent
	if pol.Enabled && pol.HardLimitUSD > 0 {
		pol.Exceeded = spent >= pol.HardLimitUSD
		pol.Warning = !pol.Exceeded && spent >= pol.HardLimitUSD*pol.WarnRatio
	}
	return pol, nil
}

// checkBudgetAllowance blocks paid external LLM calls when a configured hard
// workspace or project budget ceiling has been reached.
func (a *AgentRuntime) checkBudgetAllowance(ctx context.Context, projectID string) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil
	}
	wsPol, err := a.loadBudgetPolicyWithSpend(ctx, "workspace", "default", false)
	if err == nil && wsPol.Enabled && wsPol.HardLimitUSD > 0 && wsPol.SpentMonthUSD >= wsPol.HardLimitUSD {
		return &coreAPIError{
			status:  http.StatusTooManyRequests,
			code:    "budget_exceeded",
			message: fmt.Sprintf("本月全局模型费用（$%.4f）已达预算硬上限（$%.2f），本次付费调用已停止。可在「设置 → 模型与用量」调整上限或切换本机免费模型。", wsPol.SpentMonthUSD, wsPol.HardLimitUSD),
		}
	}
	if pid := strings.TrimSpace(projectID); pid != "" && pid != "default" {
		pPol, pErr := a.loadBudgetPolicyWithSpend(ctx, "project", pid, false)
		if pErr == nil && pPol.Enabled && pPol.HardLimitUSD > 0 && pPol.SpentMonthUSD >= pPol.HardLimitUSD {
			return &coreAPIError{
				status:  http.StatusTooManyRequests,
				code:    "budget_exceeded",
				message: fmt.Sprintf("当前项目本月模型费用（$%.4f）已达项目预算上限（$%.2f），已阻断新调用。", pPol.SpentMonthUSD, pPol.HardLimitUSD),
			}
		}
	}
	return nil
}

func (a *AgentRuntime) handleUsageBudget(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	scopeType := strings.TrimSpace(r.URL.Query().Get("scopeType"))
	if scopeType == "" {
		scopeType = "workspace"
	}
	if scopeType != "workspace" && scopeType != "project" {
		return coreInvalid("scopeType 必须为 workspace 或 project")
	}
	scopeID := strings.TrimSpace(r.URL.Query().Get("scopeId"))
	if scopeID == "" {
		scopeID = "default"
	}
	switch r.Method {
	case http.MethodGet:
		pol, err := a.loadBudgetPolicy(r.Context(), scopeType, scopeID)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, pol)
		return nil
	case http.MethodPut:
		var body struct {
			HardLimitUSD  float64 `json:"hardLimitUsd"`
			WarnRatio     float64 `json:"warnRatio"`
			MaxTurnTokens int     `json:"maxTurnTokens"`
			Enabled       bool    `json:"enabled"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("hardLimitUsd", "warnRatio", "maxTurnTokens", "enabled"), "budget policy", &body); err != nil {
			return err
		}
		if body.HardLimitUSD < 0 || body.HardLimitUSD > 1000000 {
			return coreInvalid("hardLimitUsd 超出有效范围")
		}
		if body.WarnRatio <= 0 || body.WarnRatio > 1 {
			body.WarnRatio = 0.8
		}
		if body.MaxTurnTokens < 0 {
			return coreInvalid("maxTurnTokens 不能为负数")
		}
		enabledInt := 0
		if body.Enabled {
			enabledInt = 1
		}
		now := mgmtNow()
		_, err := a.configStore.db.ExecContext(r.Context(), `
			INSERT INTO workspace_budget_policies(scope_type, scope_id, hard_limit_usd, warn_ratio, max_turn_tokens, enabled, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(scope_type, scope_id) DO UPDATE SET
				hard_limit_usd=excluded.hard_limit_usd,
				warn_ratio=excluded.warn_ratio,
				max_turn_tokens=excluded.max_turn_tokens,
				enabled=excluded.enabled,
				updated_at=excluded.updated_at`,
			scopeType, scopeID, body.HardLimitUSD, body.WarnRatio, body.MaxTurnTokens, enabledInt, now)
		if err != nil {
			return err
		}
		pol, err := a.loadBudgetPolicy(r.Context(), scopeType, scopeID)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, pol)
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}
