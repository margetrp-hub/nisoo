package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type notifyTarget struct {
	Channel     string `json:"channel"`
	Target      string `json:"target"`
	ConnectorID string `json:"connectorId,omitempty"`
}

type notifyPolicyConfig struct {
	Enabled               *bool          `json:"enabled"`
	DefaultTargets        []notifyTarget `json:"defaultTargets"`
	OpsTargets            []notifyTarget `json:"opsTargets"`
	UpstreamTargets       []notifyTarget `json:"upstreamTargets"`
	ReminderTargets       []notifyTarget `json:"reminderTargets"`
	WebhookTimeoutSeconds int            `json:"webhookTimeoutSeconds"`
}

type notifyMessage struct {
	Category            string
	Severity            string
	Title               string
	Body                string
	Text                string
	Source              string
	PersonaID           string
	SessionID           string
	OverrideChannel     string
	OverrideTarget      string
	OverrideConnectorID string
}

type notifyDispatchResult struct {
	DeliveredCount int
	Channel        string
	ConnectorID    string
	ErrorCode      string
	FirstError     string
}

func (a *AgentRuntime) loadNotifyPolicy(ctx context.Context) notifyPolicyConfig {
	var policy notifyPolicyConfig
	if a != nil && a.configStore != nil {
		_ = a.integrationConfig(ctx, "notify_policy", &policy)
	}
	if len(policy.DefaultTargets) == 0 {
		if rawChatID := strings.TrimSpace(a.effectiveOpsTGChatID()); rawChatID != "" {
			policy.DefaultTargets = append(policy.DefaultTargets, notifyTarget{
				Channel:     "telegram",
				Target:      rawChatID,
				ConnectorID: strings.TrimSpace(os.Getenv("ERDAI_OPS_TG_CONNECTOR_ID")),
			})
		}
		if webhookURL := strings.TrimSpace(os.Getenv("ERDAI_NOTIFY_WEBHOOK_URL")); webhookURL != "" {
			policy.DefaultTargets = append(policy.DefaultTargets, notifyTarget{
				Channel: "webhook",
				Target:  webhookURL,
			})
		}
		if ch := strings.ToLower(strings.TrimSpace(os.Getenv("ERDAI_NOTIFY_CHANNEL"))); ch != "" {
			if tgt := strings.TrimSpace(os.Getenv("ERDAI_NOTIFY_TARGET")); tgt != "" {
				policy.DefaultTargets = append(policy.DefaultTargets, notifyTarget{
					Channel: ch,
					Target:  tgt,
				})
			}
		}
	}
	return policy
}

func canonicalNotifyChannel(ch string) string {
	switch strings.ToLower(strings.TrimSpace(ch)) {
	case "tg":
		return "telegram"
	case "lark":
		return "feishu"
	case "qq":
		return "qq_official"
	default:
		return strings.ToLower(strings.TrimSpace(ch))
	}
}

func (a *AgentRuntime) resolveNotificationTargets(policy notifyPolicyConfig, msg notifyMessage) []notifyTarget {
	if target := strings.TrimSpace(msg.OverrideTarget); target != "" {
		channel := strings.ToLower(strings.TrimSpace(msg.OverrideChannel))
		if channel == "" {
			channel = "telegram"
		}
		return []notifyTarget{{
			Channel:     channel,
			Target:      target,
			ConnectorID: strings.TrimSpace(msg.OverrideConnectorID),
		}}
	}
	var selected []notifyTarget
	switch strings.ToLower(strings.TrimSpace(msg.Category)) {
	case "ops":
		selected = policy.OpsTargets
	case "upstream":
		selected = policy.UpstreamTargets
	case "reminder":
		selected = policy.ReminderTargets
	}
	if len(selected) == 0 {
		selected = policy.DefaultTargets
	}
	if wantCh := canonicalNotifyChannel(msg.OverrideChannel); wantCh != "" {
		filtered := make([]notifyTarget, 0, len(selected))
		for _, item := range selected {
			if canonicalNotifyChannel(item.Channel) == wantCh {
				filtered = append(filtered, item)
			}
		}
		return filtered
	}
	return selected
}

func (a *AgentRuntime) dispatchNotification(ctx context.Context, msg notifyMessage) notifyDispatchResult {
	if a == nil {
		return notifyDispatchResult{ErrorCode: "runtime_unavailable", FirstError: "runtime unavailable"}
	}
	policy := a.loadNotifyPolicy(ctx)
	if policy.Enabled != nil && !*policy.Enabled {
		return notifyDispatchResult{ErrorCode: "notify_disabled", FirstError: "notifications are disabled by notify_policy"}
	}
	targets := a.resolveNotificationTargets(policy, msg)
	if len(targets) == 0 {
		return notifyDispatchResult{
			ErrorCode:  "missing_target",
			FirstError: "target chat_id or notify_policy target is not configured",
		}
	}
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		if msg.Title != "" && msg.Body != "" {
			text = msg.Title + "\n" + msg.Body
		} else {
			text = firstNonEmpty(msg.Title, msg.Body)
		}
	}
	if text == "" {
		return notifyDispatchResult{ErrorCode: "empty_alert", FirstError: "notification text is empty"}
	}

	timeoutSec := policy.WebhookTimeoutSeconds
	if timeoutSec <= 0 || timeoutSec > 30 {
		timeoutSec = 10
	}

	var result notifyDispatchResult
	for _, item := range targets {
		channel := strings.ToLower(strings.TrimSpace(item.Channel))
		target := strings.TrimSpace(item.Target)
		if channel == "" || target == "" {
			continue
		}
		connID, code, err := a.deliverNotificationToTarget(ctx, channel, target, strings.TrimSpace(item.ConnectorID), text, msg, timeoutSec)
		if err != nil {
			if result.ErrorCode == "" {
				result.ErrorCode = code
				result.FirstError = redactConnectorError(err)
			}
			continue
		}
		result.DeliveredCount++
		if result.Channel == "" {
			result.Channel = channel
			result.ConnectorID = connID
		}
	}
	return result
}

func (a *AgentRuntime) deliverNotificationToTarget(
	ctx context.Context,
	channel, target, connectorID, text string,
	msg notifyMessage,
	webhookTimeoutSec int,
) (string, string, error) {
	switch channel {
	case "telegram", "tg":
		chatID, err := strconv.ParseInt(target, 10, 64)
		if err != nil || chatID == 0 {
			return "", "invalid_target", errors.New("target Telegram chat_id is invalid")
		}
		if a.platformMgr() == nil {
			return "", "telegram_not_ready", errors.New("no enabled Telegram connector is running")
		}
		tg, connID := a.platformMgr().ActiveTelegramConnector(connectorID)
		if tg == nil {
			return "", "telegram_not_ready", errors.New("no enabled Telegram connector is running")
		}
		if err := tg.SendDirect(ctx, chatID, text); err != nil {
			return connID, "telegram_send_failed", errors.New(redactConnectorError(err))
		}
		return connID, "", nil

	case "feishu", "lark":
		if a.platformMgr() == nil {
			return "", "feishu_not_ready", errors.New("no enabled Feishu connector is running")
		}
		feishu, connID := a.platformMgr().ActiveFeishuConnector(connectorID)
		if feishu == nil {
			return "", "feishu_not_ready", errors.New("no enabled Feishu connector is running")
		}
		if err := feishu.SendDirect(ctx, target, text); err != nil {
			return connID, "feishu_send_failed", errors.New(redactConnectorError(err))
		}
		return connID, "", nil

	case "discord":
		if a.platformMgr() == nil {
			return "", "discord_not_ready", errors.New("no enabled Discord connector is running")
		}
		disc, connID := a.platformMgr().ActiveDiscordConnector(connectorID)
		if disc == nil {
			return "", "discord_not_ready", errors.New("no enabled Discord connector is running")
		}
		if err := disc.SendDirect(ctx, target, text); err != nil {
			return connID, "discord_send_failed", errors.New(redactConnectorError(err))
		}
		return connID, "", nil

	case "qq", "qq_official":
		if a.platformMgr() == nil {
			return "", "qq_not_ready", errors.New("no enabled QQ official connector is running")
		}
		qq, connID := a.platformMgr().ActiveQQOfficialConnector(connectorID)
		if qq == nil {
			return "", "qq_not_ready", errors.New("no enabled QQ official connector is running")
		}
		if err := qq.SendDirect(ctx, target, text); err != nil {
			return connID, "qq_send_failed", errors.New(redactConnectorError(err))
		}
		return connID, "", nil

	case "webhook":
		parsedURL, err := validateSafePublicURL(ctx, target, a.webFetchAllowLoopbackForTest)
		if err != nil {
			return "", "blocked_webhook_url", fmt.Errorf("webhook target blocked: %w", err)
		}
		payload, _ := json.Marshal(map[string]any{
			"category":  msg.Category,
			"severity":  msg.Severity,
			"title":     msg.Title,
			"body":      msg.Body,
			"text":      text,
			"source":    msg.Source,
			"personaId": msg.PersonaID,
			"sessionId": msg.SessionID,
			"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
		})
		sendCtx, cancel := context.WithTimeout(ctx, time.Duration(webhookTimeoutSec)*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, parsedURL.String(), bytes.NewReader(payload))
		if err != nil {
			return "", "webhook_request_failed", errors.New(redactConnectorError(err))
		}
		req.Header.Set("Content-Type", "application/json")
		client := a.safePublicClient(time.Duration(webhookTimeoutSec) * time.Second)
		client.CheckRedirect = func(nextReq *http.Request, via []*http.Request) error {
			return errors.New("webhook redirects are not allowed")
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", "webhook_send_failed", errors.New(redactConnectorError(err))
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", "webhook_send_failed", fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
		}
		return "webhook", "", nil

	default:
		return "", "unsupported_channel", fmt.Errorf("unsupported notification channel: %s", channel)
	}
}

func (m *platformConnectorManager) ActiveFeishuConnector(preferredID string) (*feishuConnector, string) {
	if m == nil {
		return nil, ""
	}
	connectors := m.connectorSnapshot()
	preferredID = strings.TrimSpace(preferredID)
	if preferredID != "" {
		if conn, ok := connectors[preferredID]; ok {
			if feishu, ok := conn.(*feishuConnector); ok {
				return feishu, preferredID
			}
		}
	}
	ids := make([]string, 0, len(connectors))
	for id, conn := range connectors {
		if _, ok := conn.(*feishuConnector); ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if feishu, ok := connectors[id].(*feishuConnector); ok {
			return feishu, id
		}
	}
	return nil, ""
}

func (m *platformConnectorManager) ActiveDiscordConnector(preferredID string) (*discordConnector, string) {
	if m == nil {
		return nil, ""
	}
	connectors := m.connectorSnapshot()
	preferredID = strings.TrimSpace(preferredID)
	if preferredID != "" {
		if conn, ok := connectors[preferredID]; ok {
			if disc, ok := conn.(*discordConnector); ok {
				return disc, preferredID
			}
		}
	}
	ids := make([]string, 0, len(connectors))
	for id, conn := range connectors {
		if _, ok := conn.(*discordConnector); ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if disc, ok := connectors[id].(*discordConnector); ok {
			return disc, id
		}
	}
	return nil, ""
}

func qqOfficialFromConnector(conn platformConnector) *qqOfficialConnector {
	switch typed := conn.(type) {
	case *qqOfficialConnector:
		if typed != nil && typed.api != nil {
			return typed
		}
	case *qqOfficialWebhookConnector:
		if typed != nil && typed.qq != nil && typed.qq.api != nil {
			return typed.qq
		}
	}
	return nil
}

func (m *platformConnectorManager) ActiveQQOfficialConnector(preferredID string) (*qqOfficialConnector, string) {
	if m == nil {
		return nil, ""
	}
	connectors := m.connectorSnapshot()
	preferredID = strings.TrimSpace(preferredID)
	if preferredID != "" {
		if conn, ok := connectors[preferredID]; ok {
			if qq := qqOfficialFromConnector(conn); qq != nil {
				return qq, preferredID
			}
		}
	}
	ids := make([]string, 0, len(connectors))
	for id, conn := range connectors {
		if qqOfficialFromConnector(conn) != nil {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if qq := qqOfficialFromConnector(connectors[id]); qq != nil {
			return qq, id
		}
	}
	return nil, ""
}

func (m *platformConnectorManager) ReadyNotificationChannels() map[string]string {
	channels := map[string]string{}
	if m == nil {
		return channels
	}
	if ready, id := m.TelegramStatus(""); ready {
		channels["telegram"] = id
	}
	if feishu, id := m.ActiveFeishuConnector(""); feishu != nil && feishu.apiClient != nil {
		channels["feishu"] = id
	}
	if disc, id := m.ActiveDiscordConnector(""); disc != nil {
		channels["discord"] = id
	}
	if qq, id := m.ActiveQQOfficialConnector(""); qq != nil {
		channels["qq_official"] = id
	}
	return channels
}
