package main

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const upstreamAlertCooldown = 15 * time.Minute

type observabilityLatencyPoint struct {
	Hour         string  `json:"hour"`
	AvgLatencyMs int     `json:"avgLatencyMs"`
	SuccessRate  float64 `json:"successRate"`
	Samples      int     `json:"samples"`
}

type observabilityDailyUsage struct {
	UnpricedCalls    int     `json:"unpricedCalls"`
	Date             string  `json:"date"`
	Calls            int     `json:"calls"`
	PromptTokens     int64   `json:"promptTokens"`
	CompletionTokens int64   `json:"completionTokens"`
	TotalTokens      int64   `json:"totalTokens"`
	EstimatedCost    float64 `json:"estimatedCost"`
}

type observabilityUpstreamAlert struct {
	EndpointID string `json:"endpointId"`
	Model      string `json:"model,omitempty"`
	Code       string `json:"code"`
	Summary    string `json:"summary"`
	RawMessage string `json:"rawMessage"`
	CheckedAt  string `json:"checkedAt,omitempty"`
}

func classifyProviderHTTPError(statusCode int, message string) (string, string) {
	lower := strings.ToLower(strings.TrimSpace(message))
	if statusCode == 0 {
		statusCode = extractHTTPStatusFromMessage(lower)
	}
	switch {
	case statusCode == http.StatusPaymentRequired ||
		strings.Contains(lower, "insufficient_balance") ||
		strings.Contains(lower, "insufficient balance") ||
		strings.Contains(lower, "insufficient_quota") ||
		strings.Contains(lower, "billing"):
		return "insufficient_balance", "上游余额不足"
	case statusCode == http.StatusTooManyRequests ||
		strings.Contains(lower, "rate_limit") ||
		strings.Contains(lower, "too many requests"):
		return "rate_limited", "上游触发限流"
	case statusCode == http.StatusUnauthorized ||
		statusCode == http.StatusForbidden ||
		strings.Contains(lower, "forbidden") ||
		strings.Contains(lower, "invalid_api_key") ||
		strings.Contains(lower, "unauthorized"):
		return "auth_forbidden", "上游鉴权或权限受限"
	case statusCode == http.StatusNotFound:
		return "model_not_found", "模型或接口路径不存在"
	case statusCode >= 500 && statusCode <= 599:
		if strings.Contains(lower, "upstream access forbidden") {
			return "auth_forbidden", "上游网关权限拒绝"
		}
		return "upstream_gateway", "上游网关服务异常"
	case strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded"):
		return "timeout", "上游响应超时"
	case strings.Contains(lower, "connection"):
		return "connection_error", "上游连接失败"
	default:
		if statusCode > 0 {
			return "provider_error", fmt.Sprintf("上游异常 (HTTP %d)", statusCode)
		}
		return "provider_error", "上游调用异常"
	}
}

func extractHTTPStatusFromMessage(lower string) int {
	idx := strings.Index(lower, "http ")
	if idx < 0 {
		return 0
	}
	rest := strings.TrimSpace(lower[idx+5:])
	if len(rest) < 3 {
		return 0
	}
	code, err := strconv.Atoi(rest[:3])
	if err != nil {
		return 0
	}
	return code
}

func (a *AgentRuntime) shouldEmitUpstreamAlert(key string, now time.Time) bool {
	if a == nil {
		return false
	}
	a.upstreamAlertMu.Lock()
	defer a.upstreamAlertMu.Unlock()
	if a.upstreamAlertLast == nil {
		a.upstreamAlertLast = make(map[string]time.Time)
	}
	if last, ok := a.upstreamAlertLast[key]; ok && now.Sub(last) < upstreamAlertCooldown {
		return false
	}
	if len(a.upstreamAlertLast) > 256 {
		for k, ts := range a.upstreamAlertLast {
			if now.Sub(ts) >= upstreamAlertCooldown {
				delete(a.upstreamAlertLast, k)
			}
		}
		if len(a.upstreamAlertLast) > 256 {
			a.upstreamAlertLast = make(map[string]time.Time)
		}
	}
	a.upstreamAlertLast[key] = now
	return true
}

func (a *AgentRuntime) reportUpstreamIssue(endpointID, model string, statusCode int, detail string) {
	if a == nil {
		return
	}
	code, zhSummary := classifyProviderHTTPError(statusCode, detail)
	target := strings.TrimSpace(endpointID)
	if target == "" {
		target = strings.TrimSpace(model)
	}
	if target == "" {
		target = "provider"
	}
	if !a.shouldEmitUpstreamAlert(target+":"+code, time.Now().UTC()) {
		return
	}

	msg := fmt.Sprintf("%s：%s", target, zhSummary)
	if statusCode > 0 && !strings.Contains(zhSummary, "HTTP ") {
		msg = fmt.Sprintf("%s：%s（HTTP %d）", target, zhSummary, statusCode)
	}
	severity := "warning"
	if code == "insufficient_balance" || code == "auth_forbidden" {
		severity = "critical"
	}
	a.publishCompanionEvent(companionEvent{
		Type:     "upstream_alert",
		Title:    "上游模型诊断告警",
		Text:     msg,
		Severity: severity,
		Data: map[string]any{
			"endpointId": endpointID,
			"model":      model,
			"code":       code,
			"summary":    zhSummary,
			"statusCode": statusCode,
		},
	})

	go func(text, sev, ep, mdl string) {
		ctx := a.lifecycle
		if ctx == nil {
			ctx = context.Background()
		}
		sendCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		_ = a.dispatchNotification(sendCtx, notifyMessage{
			Category: "upstream",
			Severity: sev,
			Title:    "上游模型诊断告警",
			Body:     text,
			Text:     "⚠️ 上游模型告警 | " + text,
			Source:   firstNonEmpty(ep, mdl),
		})
	}(msg, severity, endpointID, model)
}

func (a *AgentRuntime) handleObservabilityTrends(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return coreInvalid("configuration store is unavailable")
	}
	now := time.Now().UTC()
	latencySince := now.Truncate(time.Hour).Add(-23 * time.Hour).Format(time.RFC3339Nano)
	usageSince := now.Truncate(24*time.Hour).AddDate(0, 0, -6).Format(time.RFC3339Nano)
	rdb := a.configStore.readOrPrimaryDB()

	latencySeries := make([]observabilityLatencyPoint, 0, 24)
	rows, err := rdb.QueryContext(r.Context(), `
		SELECT substr(checked_at, 1, 13) || ':00Z' AS bucket,
		       CAST(ROUND(AVG(COALESCE(latency_ms, 0))) AS INTEGER) AS avg_latency,
		       AVG(CAST(healthy AS REAL)) AS success_rate,
		       COUNT(*) AS cnt
		FROM model_health_samples
		WHERE checked_at >= ?
		GROUP BY substr(checked_at, 1, 13)
		ORDER BY bucket ASC
		LIMIT 24`, latencySince)
	if err != nil {
		return err
	}
	for rows.Next() {
		var pt observabilityLatencyPoint
		if scanErr := rows.Scan(&pt.Hour, &pt.AvgLatencyMs, &pt.SuccessRate, &pt.Samples); scanErr == nil {
			latencySeries = append(latencySeries, pt)
		}
	}
	_ = rows.Close()

	dailyUsage := make([]observabilityDailyUsage, 0, 7)
	var totals observabilityDailyUsage
	totals.Date = "7d"
	uRows, err := rdb.QueryContext(r.Context(), `
		SELECT substr(created_at, 1, 10) AS day,
		       COUNT(*) AS calls,
		       COALESCE(SUM(prompt_tokens), 0),
		       COALESCE(SUM(completion_tokens), 0),
		       COALESCE(SUM(total_tokens), 0),
		       COALESCE(SUM(estimated_cost), 0),
               `+unpricedCallsSQL+`
		FROM model_usage_events
		WHERE created_at >= ?
		GROUP BY day
		ORDER BY day ASC
		LIMIT 7`, usageSince)
	if err == nil {
		for uRows.Next() {
			var item observabilityDailyUsage
			if scanErr := uRows.Scan(&item.Date, &item.Calls, &item.PromptTokens, &item.CompletionTokens, &item.TotalTokens, &item.EstimatedCost, &item.UnpricedCalls); scanErr == nil {
				dailyUsage = append(dailyUsage, item)
				totals.Calls += item.Calls
				totals.PromptTokens += item.PromptTokens
				totals.CompletionTokens += item.CompletionTokens
				totals.TotalTokens += item.TotalTokens
				totals.EstimatedCost += item.EstimatedCost
				totals.UnpricedCalls += item.UnpricedCalls
			}
		}
		_ = uRows.Close()
	}

	alerts := make([]observabilityUpstreamAlert, 0)
	seenAlerts := make(map[string]struct{})
	aRows, err := rdb.QueryContext(r.Context(), `
		SELECT e.id, e.model, e.execution_kind, e.adapter_ref,
		       COALESCE(h.status_message, ''), COALESCE(h.checked_at, ''),
		       COALESCE(c.api_base, pc.api_base, ''), COALESCE(c.credential_ref, pc.credential_ref, '')
		FROM model_endpoints e
		JOIN model_health h ON h.endpoint_id = e.id
		LEFT JOIN model_endpoint_connections mec ON mec.endpoint_id = e.id
		LEFT JOIN provider_connections c ON c.id = mec.connection_id AND c.enabled = 1
		LEFT JOIN provider_connections pc ON pc.provider = e.provider AND pc.enabled = 1
		WHERE e.enabled = 1 AND h.healthy = 0
		ORDER BY e.id`)
	if err == nil {
		for aRows.Next() {
			var endpointID, model, execKind, adapterRef, rawMsg, checkedAt, apiBase, credRef string
			if scanErr := aRows.Scan(&endpointID, &model, &execKind, &adapterRef, &rawMsg, &checkedAt, &apiBase, &credRef); scanErr == nil {
				if _, dup := seenAlerts[endpointID]; dup {
					continue
				}
				if !a.endpointCredentialReady(execKind, adapterRef, apiBase, credRef) {
					continue
				}
				seenAlerts[endpointID] = struct{}{}
				code, summary := classifyProviderHTTPError(0, rawMsg)
				alerts = append(alerts, observabilityUpstreamAlert{
					EndpointID: endpointID,
					Model:      model,
					Code:       code,
					Summary:    summary,
					RawMessage: rawMsg,
					CheckedAt:  checkedAt,
				})
			}
		}
		_ = aRows.Close()
	}

	mgmtWriteData(w, http.StatusOK, map[string]any{
		"generatedAt":   now.Format(time.RFC3339Nano),
		"latencySeries": latencySeries,
		"dailyUsage":    dailyUsage,
		"usageTotals":   totals,
		"alerts":        alerts,
	})
	return nil
}
