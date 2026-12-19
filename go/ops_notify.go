package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type opsNotifyRequest struct {
	Severity    string `json:"severity"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Source      string `json:"source"`
	Channel     string `json:"channel"`
	Target      string `json:"target"`
	ChatID      string `json:"chat_id"`
	Mode        string `json:"mode"`
	ConnectorID string `json:"connector_id"`
}

func (a *AgentRuntime) opsNotifyAuthorized(r *http.Request) (bool, bool) {
	expected := strings.TrimSpace(os.Getenv("ERDAI_OPS_NOTIFY_TOKEN"))
	if expected == "" {
		return false, false
	}
	candidate := strings.TrimSpace(r.Header.Get("X-Ops-Notify-Token"))
	if candidate == "" {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
			candidate = strings.TrimSpace(auth[7:])
		}
	}
	if candidate == "" {
		return false, true
	}
	ok := len(candidate) == len(expected) && subtle.ConstantTimeCompare([]byte(candidate), []byte(expected)) == 1
	return ok, true
}

func (a *AgentRuntime) handleOpsNotify(w http.ResponseWriter, r *http.Request) bool {
	path := cleanPath(r.URL.Path)
	if path != "/api/v1/ops/notify" && path != "/api/v1/ops/notify/status" {
		return false
	}
	ok, configured := a.opsNotifyAuthorized(r)
	if !configured {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": map[string]string{"code": "ops_notify_disabled", "message": "ERDAI_OPS_NOTIFY_TOKEN is not configured"},
		})
		return true
	}
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"ok":    false,
			"error": map[string]string{"code": "unauthorized", "message": "valid ops notify token required"},
		})
		return true
	}

	preferred := strings.TrimSpace(os.Getenv("ERDAI_OPS_TG_CONNECTOR_ID"))
	if path == "/api/v1/ops/notify/status" {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return true
		}
		ready, connID := a.platformManager.TelegramStatus(preferred)
		policy := a.loadNotifyPolicy(r.Context())
		defaultChatSet := strings.TrimSpace(a.effectiveOpsTGChatID()) != ""
		for _, item := range policy.DefaultTargets {
			if strings.EqualFold(item.Channel, "telegram") && strings.TrimSpace(item.Target) != "" {
				defaultChatSet = true
			}
		}
		configuredTargets := len(policy.DefaultTargets) + len(policy.OpsTargets) + len(policy.UpstreamTargets) + len(policy.ReminderTargets)
		channels := map[string]string{}
		if a.platformManager != nil {
			channels = a.platformManager.ReadyNotificationChannels()
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                  true,
			"telegram_ready":      ready,
			"connector_id":        connID,
			"default_chat_id_set": defaultChatSet,
			"channels":            channels,
			"configured_targets":  configuredTargets,
		})
		return true
	}

	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return true
	}
	var req opsNotifyRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 32*1024))
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": map[string]string{"code": "invalid_json", "message": "invalid JSON request body"},
		})
		return true
	}
	req.Title = strings.TrimSpace(req.Title)
	req.Body = strings.TrimSpace(req.Body)
	if req.Title == "" && req.Body == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": map[string]string{"code": "empty_alert", "message": "title or body is required"},
		})
		return true
	}
	if req.ConnectorID != "" {
		preferred = strings.TrimSpace(req.ConnectorID)
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "direct"
	}
	text := formatOpsNotifyText(req)
	usedMode := "direct"
	if mode == "persona" {
		if rewritten := a.rewriteOpsAlertInPersona(r.Context(), req); rewritten != "" {
			text = rewritten
			usedMode = "persona"
		}
	}

	overrideTarget := firstNonEmpty(strings.TrimSpace(req.Target), strings.TrimSpace(req.ChatID))
	overrideChannel := strings.ToLower(strings.TrimSpace(req.Channel))
	if overrideTarget != "" && overrideChannel == "" && strings.TrimSpace(req.ChatID) != "" {
		overrideChannel = "telegram"
	}

	sendCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res := a.dispatchNotification(sendCtx, notifyMessage{
		Category:            "ops",
		Severity:            strings.TrimSpace(req.Severity),
		Title:               req.Title,
		Body:                req.Body,
		Text:                text,
		Source:              strings.TrimSpace(req.Source),
		OverrideChannel:     overrideChannel,
		OverrideTarget:      overrideTarget,
		OverrideConnectorID: preferred,
	})
	if res.DeliveredCount == 0 {
		status := http.StatusBadGateway
		code := res.ErrorCode
		if code == "" {
			code = "notify_failed"
		}
		switch code {
		case "missing_target", "invalid_target":
			status = http.StatusPreconditionFailed
			if code == "missing_target" {
				code = "missing_chat_id"
			}
		case "telegram_not_ready", "feishu_not_ready", "discord_not_ready", "qq_not_ready", "notify_disabled":
			status = http.StatusServiceUnavailable
		case "blocked_webhook_url", "unsupported_channel", "empty_alert":
			status = http.StatusBadRequest
		}
		safeErrMsg := res.FirstError
		if safeErrMsg != "" {
			safeErrMsg = redactConnectorError(errors.New(safeErrMsg))
		}
		writeJSON(w, status, map[string]any{
			"ok":    false,
			"error": map[string]string{"code": code, "message": safeErrMsg},
		})
		return true
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"delivered":       true,
		"delivered_count": res.DeliveredCount,
		"mode":            usedMode,
		"channel":         res.Channel,
		"connector_id":    res.ConnectorID,
	})
	return true
}

func formatOpsNotifyText(req opsNotifyRequest) string {
	badge := "ℹ️ 通知"
	switch strings.ToLower(strings.TrimSpace(req.Severity)) {
	case "critical", "error":
		badge = "🚨 严重告警"
	case "warn", "warning":
		badge = "⚠️ 警告"
	case "resolved", "ok", "recovery":
		badge = "✅ 已恢复"
	}
	var b strings.Builder
	if req.Title != "" {
		fmt.Fprintf(&b, "%s | %s", badge, req.Title)
	} else {
		fmt.Fprintf(&b, "%s | 基础设施运维播报", badge)
	}
	if req.Source != "" {
		fmt.Fprintf(&b, "\n来源: %s", strings.TrimSpace(req.Source))
	}
	if req.Body != "" {
		fmt.Fprintf(&b, "\n%s", req.Body)
	}
	return b.String()
}

func (a *AgentRuntime) rewriteOpsAlertInPersona(ctx context.Context, req opsNotifyRequest) string {
	targets, err := a.subagentProviderTargets()
	if err != nil || len(targets) == 0 {
		return ""
	}
	llmCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	raw := formatOpsNotifyText(req)
	payload := map[string]any{
		"stream":     false,
		"max_tokens": 220,
		"messages": []map[string]any{
			{
				"role":    "system",
				"content": "你是主人贴心的运维助手“阿栖”。请用简短、自然、靠谱的中文口吻把下面的服务器告警/恢复事件转述给主人。必须保留所有主机名、数字指标、域名和结论，不准编造原因，控制在150字以内。",
			},
			{
				"role":    "user",
				"content": raw,
			},
		},
	}
	completion, _, err := a.chatCompletionWithTargets(llmCtx, payload, targets, 0, nil)
	if err != nil || len(completion.Choices) == 0 {
		return ""
	}
	return strings.TrimSpace(completion.Choices[0].Message.Content)
}
