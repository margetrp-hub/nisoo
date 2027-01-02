package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"nisoo/runner"
)

const (
	nativeBotMusePath      = "/api/v1/native-bots/muse"
	nativeBotMuseProbePath = "/api/v1/native-bots/muse/probe"
	defaultMuseAPIBase     = "https://api.meta.ai/v1"
	defaultMuseModel       = "muse-wonder-1.0"
	defaultMuseCredRef     = "NISOO_MUSE_API_KEY"
)

type museNativeBotConfig struct {
	BotID                string   `json:"botId"`
	DisplayName          string   `json:"displayName"`
	Mode                 string   `json:"mode"` // responses_api | space_webhook
	APIBase              string   `json:"apiBase"`
	Model                string   `json:"model"`
	CredentialRef        string   `json:"credentialRef"`
	SpaceWebhookURL      string   `json:"spaceWebhookUrl,omitempty"`
	ReasoningEffort      string   `json:"reasoningEffort"`
	Enabled              bool     `json:"enabled"`
	Revision             int      `json:"revision"`
	UpdatedAt            string   `json:"updatedAt,omitempty"`
	CloudComputerManaged bool     `json:"cloudComputerManaged"`
	InteractionMode      string   `json:"interactionMode"`
	CredentialReady      bool     `json:"credentialReady"`
	SupportedModels      []string `json:"supportedModels"`
}

func (a *AgentRuntime) ensureNativeBotConnectionsTable(ctx context.Context) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return fmt.Errorf("config store unavailable")
	}
	_, err := a.configStore.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS native_bot_connections (
	bot_id TEXT PRIMARY KEY,
	mode TEXT NOT NULL DEFAULT 'responses_api',
	api_base TEXT NOT NULL DEFAULT 'https://api.meta.ai/v1',
	model TEXT NOT NULL DEFAULT 'muse-wonder-1.0',
	credential_ref TEXT NOT NULL DEFAULT 'NISOO_MUSE_API_KEY',
	space_webhook_url TEXT NOT NULL DEFAULT '',
	reasoning_effort TEXT NOT NULL DEFAULT 'medium',
	enabled INTEGER NOT NULL DEFAULT 0,
	revision INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL DEFAULT ''
)`)
	return err
}

func defaultMuseBotConfig() museNativeBotConfig {
	return museNativeBotConfig{
		BotID:                "muse",
		DisplayName:          "Meta Muse 原生 Bot",
		Mode:                 "responses_api",
		APIBase:              defaultMuseAPIBase,
		Model:                defaultMuseModel,
		CredentialRef:        defaultMuseCredRef,
		ReasoningEffort:      "medium",
		Enabled:              false,
		Revision:             0,
		CloudComputerManaged: false,
		InteractionMode:      "full_session",
		SupportedModels:      []string{"muse-wonder-1.0", "muse-spark-1.3"},
	}
}

func validateMuseEndpointURL(raw string) (string, error) {
	cleaned := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(cleaned)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("无效的服务地址")
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "169.254.169.254" || host == "metadata.google.internal" || host == "metadata" || strings.HasPrefix(host, "169.254.") {
		return "", fmt.Errorf("禁止访问云元数据地址")
	}
	if err := validatePartnerBaseURL(cleaned); err != nil {
		return "", err
	}
	return cleaned, nil
}

func (a *AgentRuntime) loadMuseNativeBotConfig(ctx context.Context) (museNativeBotConfig, error) {
	cfg := defaultMuseBotConfig()
	if err := a.ensureNativeBotConnectionsTable(ctx); err != nil {
		return cfg, err
	}
	var enabledInt int
	err := a.configStore.db.QueryRowContext(ctx, `
SELECT mode, api_base, model, credential_ref, space_webhook_url, reasoning_effort, enabled, revision, updated_at
FROM native_bot_connections WHERE bot_id='muse'`).Scan(
		&cfg.Mode, &cfg.APIBase, &cfg.Model, &cfg.CredentialRef, &cfg.SpaceWebhookURL,
		&cfg.ReasoningEffort, &enabledInt, &cfg.Revision, &cfg.UpdatedAt,
	)
	if err == nil {
		cfg.Enabled = enabledInt != 0
	}
	if strings.TrimSpace(cfg.Mode) == "" {
		cfg.Mode = "responses_api"
	}
	if strings.TrimSpace(cfg.APIBase) == "" {
		cfg.APIBase = defaultMuseAPIBase
	}
	if strings.TrimSpace(cfg.Model) == "" {
		cfg.Model = defaultMuseModel
	}
	if strings.TrimSpace(cfg.CredentialRef) == "" {
		cfg.CredentialRef = defaultMuseCredRef
	}
	if strings.TrimSpace(cfg.ReasoningEffort) == "" {
		cfg.ReasoningEffort = "medium"
	}
	cfg.CloudComputerManaged = false
	if cfg.Mode == "space_webhook" {
		cfg.InteractionMode = "async_webhook"
	} else {
		cfg.InteractionMode = "full_session"
	}
	cfg.CredentialReady = a.resolveMuseBotToken(cfg.CredentialRef) != ""
	cfg.SupportedModels = []string{"muse-wonder-1.0", "muse-spark-1.3"}
	return cfg, nil
}

func (a *AgentRuntime) resolveMuseBotToken(ref string) string {
	if tok := a.resolveCredential(ref, defaultMuseCredRef); tok != "" {
		return tok
	}
	if tok := a.resolveCredential("MUSE_API_KEY", ""); tok != "" {
		return tok
	}
	return ""
}

func (a *AgentRuntime) handleNativeBotRoutes(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	switch path {
	case nativeBotMusePath:
		if r.Method == http.MethodGet {
			cfg, err := a.loadMuseNativeBotConfig(r.Context())
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, cfg)
			return nil
		}
		if r.Method == http.MethodPut {
			var body struct {
				Mode            string `json:"mode"`
				APIBase         string `json:"apiBase"`
				Model           string `json:"model"`
				CredentialRef   string `json:"credentialRef"`
				APIKey          string `json:"apiKey"`
				SpaceWebhookURL string `json:"spaceWebhookUrl"`
				ReasoningEffort string `json:"reasoningEffort"`
				Enabled         *bool  `json:"enabled"`
				Revision        *int   `json:"revision"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet(
				"mode", "apiBase", "model", "credentialRef", "apiKey", "spaceWebhookUrl", "reasoningEffort", "enabled", "revision",
			), "muse native bot config", &body); err != nil {
				return err
			}
			cur, err := a.loadMuseNativeBotConfig(r.Context())
			if err != nil {
				return err
			}
			if body.Revision != nil && *body.Revision != cur.Revision {
				return routingConflict("Muse 连接配置已被更新，请刷新后重试。")
			}
			mode := strings.ToLower(strings.TrimSpace(body.Mode))
			if mode == "" {
				mode = cur.Mode
			}
			if mode != "responses_api" && mode != "space_webhook" {
				return coreInvalid("mode 仅支持 responses_api 或 space_webhook")
			}
			apiBase := strings.TrimSpace(body.APIBase)
			if apiBase == "" {
				apiBase = cur.APIBase
			}
			cleanBase, err := validateMuseEndpointURL(apiBase)
			if err != nil {
				return coreInvalid("apiBase 不合法：" + err.Error())
			}
			model := strings.TrimSpace(body.Model)
			if model == "" {
				model = cur.Model
			}
			if len([]rune(model)) > 100 || sensitiveWorkText(model) {
				return coreInvalid("model 长度超限或包含敏感文本")
			}
			credRef := strings.TrimSpace(body.CredentialRef)
			if credRef == "" {
				credRef = cur.CredentialRef
			}
			if sensitiveWorkText(credRef) || !validRuntimeCredentialReference(credRef) {
				return coreInvalid("credentialRef 仅填写保险柜凭据引用名（例如 NISOO_MUSE_API_KEY），禁止直接写入明文密钥")
			}
			if cleanKey := strings.TrimSpace(body.APIKey); cleanKey != "" {
				if len(cleanKey) > 16384 {
					return coreInvalid("apiKey 长度超限")
				}
				if managedCredentialNameAllowed(credRef) {
					if path := managedCredentialPath(); strings.TrimSpace(path) != "" {
						_ = updateManagedEnvFile(path, credRef, cleanKey)
					}
					a.applyManagedCredential(credRef, cleanKey)
				}
			}
			webhookURL := strings.TrimSpace(body.SpaceWebhookURL)
			if webhookURL != "" {
				cleanHook, hErr := validateMuseEndpointURL(webhookURL)
				if hErr != nil {
					return coreInvalid("spaceWebhookUrl 不合法：" + hErr.Error())
				}
				webhookURL = cleanHook
			} else if mode == "space_webhook" && cur.SpaceWebhookURL == "" {
				return coreInvalid("选择 space_webhook 模式时必须提供受信任的 HTTPS 或本机回环 Space Webhook 地址")
			} else if body.SpaceWebhookURL == "" && mode == "space_webhook" {
				webhookURL = cur.SpaceWebhookURL
			}
			effort := strings.ToLower(strings.TrimSpace(body.ReasoningEffort))
			if effort == "" {
				effort = cur.ReasoningEffort
			}
			switch effort {
			case "low", "medium", "high":
			default:
				return coreInvalid("reasoningEffort 仅支持 low、medium 或 high")
			}
			enabled := cur.Enabled
			if body.Enabled != nil {
				enabled = *body.Enabled
			}
			enabledInt := 0
			if enabled {
				enabledInt = 1
			}
			now := mgmtNow()
			nextRev := cur.Revision + 1
			_, err = a.configStore.db.ExecContext(r.Context(), `
INSERT INTO native_bot_connections(bot_id, mode, api_base, model, credential_ref, space_webhook_url, reasoning_effort, enabled, revision, updated_at)
VALUES('muse', ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(bot_id) DO UPDATE SET
	mode=excluded.mode,
	api_base=excluded.api_base,
	model=excluded.model,
	credential_ref=excluded.credential_ref,
	space_webhook_url=excluded.space_webhook_url,
	reasoning_effort=excluded.reasoning_effort,
	enabled=excluded.enabled,
	revision=excluded.revision,
	updated_at=excluded.updated_at`,
				mode, cleanBase, model, credRef, webhookURL, effort, enabledInt, nextRev, now)
			if err != nil {
				return err
			}
			// Sync enabled flag into token_pool_entries if user already ordered the pool
			_, _ = a.configStore.db.ExecContext(r.Context(), `
				UPDATE token_pool_entries SET enabled=?, model=?, updated_at=? WHERE id='bot:muse'`,
				enabledInt, model, now)
			updated, err := a.loadMuseNativeBotConfig(r.Context())
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, updated)
			return nil
		}
		return mgmtMethodNotAllowed()

	case nativeBotMuseProbePath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		cfg, err := a.loadMuseNativeBotConfig(r.Context())
		if err != nil {
			return err
		}
		status := "ready"
		reason := "Muse 连接配置完整，等待发起会话核验"
		reachable := false
		httpStatus := 0
		if !cfg.Enabled {
			status = "disabled"
			reason = "Muse 原生 Bot 尚未启用"
		} else if cfg.Mode == "responses_api" && !cfg.CredentialReady {
			status = "missing_credential"
			reason = fmt.Sprintf("缺少凭据引用 %s（请先在保险柜添加密钥）", cfg.CredentialRef)
		} else if cfg.Mode == "space_webhook" && cfg.SpaceWebhookURL == "" {
			status = "unconfigured"
			reason = "尚未填写 Muse Space Webhook 地址"
		} else {
			probeTarget := cfg.APIBase + "/models"
			if cfg.Mode == "space_webhook" {
				probeTarget = cfg.SpaceWebhookURL
			}
			probeCtx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			defer cancel()
			req, reqErr := http.NewRequestWithContext(probeCtx, http.MethodGet, probeTarget, nil)
			if reqErr == nil {
				if tok := a.resolveMuseBotToken(cfg.CredentialRef); tok != "" {
					req.Header.Set("Authorization", "Bearer "+tok)
				}
				client := a.client
				if client == nil {
					client = &http.Client{Timeout: 8 * time.Second}
				}
				resp, doErr := client.Do(req)
				if doErr != nil {
					status = "unreachable"
					reason = "端点暂不可达：" + truncateRunes(doErr.Error(), 120)
				} else {
					httpStatus = resp.StatusCode
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
					_ = resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 400 {
						reachable = true
						status = "ready"
						reason = fmt.Sprintf("端点握手正常 (HTTP %d)", resp.StatusCode)
					} else if resp.StatusCode == http.StatusMethodNotAllowed {
						reachable = true
						status = "ready"
						reason = "Webhook 端点在线（仅接受 POST 请求）"
					} else if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
						status = "unauthorized"
						reason = fmt.Sprintf("凭据未获授权 (HTTP %d)", resp.StatusCode)
					} else {
						status = "degraded"
						reason = fmt.Sprintf("端点返回 HTTP %d", resp.StatusCode)
					}
				}
			}
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"botId":                "muse",
			"mode":                 cfg.Mode,
			"interactionMode":      cfg.InteractionMode,
			"cloudComputerManaged": false,
			"status":               status,
			"reachable":            reachable,
			"httpStatus":           httpStatus,
			"credentialReady":      cfg.CredentialReady,
			"reason":               reason,
			"checkedAt":            mgmtNow(),
		})
		return nil
	default:
		return mgmtNotFound("route")
	}
}

func (a *AgentRuntime) dispatchMuseNativeBotTurn(
	ctx context.Context,
	sessionID string,
	composedPrompt string,
	threadID string,
	emitSSE func(eventName string, payload any),
) (runner.AssistantReceipt, string, error) {
	cfg, err := a.loadMuseNativeBotConfig(ctx)
	if err != nil {
		return runner.AssistantReceipt{State: "failed"}, "full_session", err
	}
	if !cfg.Enabled {
		return runner.AssistantReceipt{State: "failed"}, cfg.InteractionMode, &coreAPIError{
			status:  http.StatusPreconditionFailed,
			code:    "native_bot_unconfigured",
			message: "Meta Muse 原生 Bot 尚未启用，请先在「设置 → 原生 Bot」启用并保存配置。",
		}
	}
	client := a.client
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	token := a.resolveMuseBotToken(cfg.CredentialRef)

	if cfg.Mode == "space_webhook" {
		if cfg.SpaceWebhookURL == "" {
			return runner.AssistantReceipt{State: "failed"}, cfg.InteractionMode, &coreAPIError{
				status:  http.StatusPreconditionFailed,
				code:    "native_bot_unconfigured",
				message: "Muse Space Webhook 地址尚未填写。",
			}
		}
		payload := map[string]any{
			"action":    "talk",
			"sessionId": sessionID,
			"threadId":  threadID,
			"text":      composedPrompt,
		}
		rawBody, _ := json.Marshal(payload)
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, cfg.SpaceWebhookURL, bytes.NewReader(rawBody))
		if reqErr != nil {
			return runner.AssistantReceipt{State: "failed"}, cfg.InteractionMode, reqErr
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, doErr := client.Do(req)
		if doErr != nil {
			return runner.AssistantReceipt{State: "failed", Reply: "Muse Space 连接失败：" + truncateRunes(doErr.Error(), 180)}, cfg.InteractionMode, nil
		}
		defer resp.Body.Close()
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return runner.AssistantReceipt{
				State: "failed",
				Reply: fmt.Sprintf("Muse Space 返回 HTTP %d", resp.StatusCode),
			}, cfg.InteractionMode, nil
		}
		var parsed struct {
			ID       string `json:"id"`
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Status   string `json:"status"`
			Reply    string `json:"reply"`
			Text     string `json:"text"`
		}
		_ = json.Unmarshal(respBytes, &parsed)
		nextThread := firstNonEmpty(parsed.ThreadID, parsed.ID, threadID)
		reply := strings.TrimSpace(firstNonEmpty(parsed.Reply, parsed.Text))
		state := "completed"
		if strings.EqualFold(parsed.Status, "accepted") || strings.EqualFold(parsed.Status, "pending") || (resp.StatusCode == http.StatusAccepted && reply == "") {
			state = "waiting_external"
			if reply == "" {
				reply = "已投递至 Muse Space 异步处理，等待外部回执（厂商云端环境由 Muse 自行执行）。"
			}
		}
		if reply != "" && emitSSE != nil {
			emitSSE("delta", map[string]any{"agent": "muse", "text": reply})
		}
		return runner.AssistantReceipt{
			State:  state,
			Thread: nextThread,
			Turn:   parsed.TurnID,
			Reply:  reply,
		}, "async_webhook", nil
	}

	// Default mode: Meta Model API /v1/responses
	if token == "" {
		return runner.AssistantReceipt{State: "failed"}, cfg.InteractionMode, &coreAPIError{
			status:  http.StatusPreconditionFailed,
			code:    "native_bot_missing_credential",
			message: fmt.Sprintf("Meta Muse 凭据引用 %s 尚未在保险柜配置，请先添加密钥后再试。", cfg.CredentialRef),
		}
	}
	endpoint := strings.TrimRight(cfg.APIBase, "/") + "/responses"
	reqPayload := map[string]any{
		"model": cfg.Model,
		"input": composedPrompt,
		"reasoning": map[string]any{
			"effort": cfg.ReasoningEffort,
		},
	}
	if threadID != "" {
		reqPayload["previous_response_id"] = threadID
	}
	rawBody, _ := json.Marshal(reqPayload)
	httpReq, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if reqErr != nil {
		return runner.AssistantReceipt{State: "failed"}, cfg.InteractionMode, reqErr
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+token)

	resp, doErr := client.Do(httpReq)
	if doErr != nil {
		return runner.AssistantReceipt{State: "failed", Reply: "Meta Muse 请求失败：" + truncateRunes(doErr.Error(), 180)}, cfg.InteractionMode, nil
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return runner.AssistantReceipt{
			State: "failed",
			Reply: fmt.Sprintf("Meta Muse API 返回 HTTP %d", resp.StatusCode),
		}, cfg.InteractionMode, nil
	}
	var parsed struct {
		ID         string `json:"id"`
		Status     string `json:"status"`
		OutputText string `json:"output_text"`
		Output     []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return runner.AssistantReceipt{State: "failed", Reply: "Meta Muse 返回了无法解析的响应格式"}, cfg.InteractionMode, nil
	}
	reply := strings.TrimSpace(parsed.OutputText)
	if reply == "" {
		var parts []string
		for _, item := range parsed.Output {
			for _, block := range item.Content {
				if t := strings.TrimSpace(block.Text); t != "" {
					parts = append(parts, t)
				}
			}
		}
		reply = strings.Join(parts, "\n")
	}
	state := "completed"
	if strings.EqualFold(parsed.Status, "failed") || strings.EqualFold(parsed.Status, "cancelled") {
		state = strings.ToLower(parsed.Status)
	} else if strings.EqualFold(parsed.Status, "in_progress") || strings.EqualFold(parsed.Status, "queued") {
		state = "waiting_external"
	}
	if reply != "" && emitSSE != nil {
		emitSSE("delta", map[string]any{"agent": "muse", "text": reply})
	}
	nextThread := firstNonEmpty(parsed.ID, threadID)
	return runner.AssistantReceipt{
		State:  state,
		Thread: nextThread,
		Turn:   parsed.ID,
		Reply:  reply,
	}, "full_session", nil
}
