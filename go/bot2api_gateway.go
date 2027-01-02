package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	bot2apiSettingID     = "bot2api_gateway"
	bot2apiConfigPath    = "/api/v1/bot2api/config"
	bot2apiProbePath     = "/api/v1/bot2api/probe"
	bot2apiAttachPath    = "/api/v1/bot2api/attach"
	bot2apiDefaultBase   = "http://127.0.0.1:18610"
	bot2apiDefaultCred   = "NISOO_BOT2API_API_KEY" // gitleaks:allow (env var reference name, not a secret)
	bot2apiConnectionID  = "bot-bot2api"
	bot2apiProviderName  = "bot2api"
)

type bot2apiPlatformSpec struct {
	Platform     string   `json:"platform"`
	Name         string   `json:"name"`
	Model        string   `json:"model"`
	Summary      string   `json:"summary"`
	Capabilities []string `json:"capabilities"`
	AlreadyAdded bool     `json:"alreadyAdded"`
	PartnerID    string   `json:"partnerId,omitempty"`
}

var canonicalBot2APIPlatforms = []bot2apiPlatformSpec{
	{
		Platform:     "muse",
		Name:         "Meta Muse",
		Model:        "muse-spark",
		Summary:      "纯 Noise_XX 原生协议 · 对话 / 生图 / 视频 2.0",
		Capabilities: []string{"chat", "image", "video"},
	},
	{
		Platform:     "grokbot",
		Name:         "Grok Bot",
		Model:        "grokbot",
		Summary:      "Sand ConnectRPC 原生流式协议",
		Capabilities: []string{"chat"},
	},
	{
		Platform:     "hark",
		Name:         "Hark",
		Model:        "hark",
		Summary:      "HTTP + Sync/Poll 原生对话通道",
		Capabilities: []string{"chat"},
	},
	{
		Platform:     "cue",
		Name:         "Cue · Manus",
		Model:        "cue",
		Summary:      "RPC + Socket.IO 原生流式代理",
		Capabilities: []string{"chat"},
	},
	{
		Platform:     "dot",
		Name:         "ChatGPT · Dot",
		Model:        "dot",
		Summary:      "Aeon Messaging Room 原生房间协议",
		Capabilities: []string{"chat"},
	},
	{
		Platform:     "xiaodou",
		Name:         "小豆 · 豆包",
		Model:        "xiaodou",
		Summary:      "Android SSE 原生对话协议",
		Capabilities: []string{"chat"},
	},
	{
		Platform:     "hermes",
		Name:         "Hermes Agent",
		Model:        "hermes",
		Summary:      "开源本地/远程网关 SSE 协议",
		Capabilities: []string{"chat"},
	},
	{
		Platform:     "gemini",
		Name:         "Gemini Agent",
		Model:        "gemini-agent",
		Summary:      "BardChatUi 原生流式 + RotateCookies 保活",
		Capabilities: []string{"chat"},
	},
	{
		Platform:     "openclaw",
		Name:         "OpenClaw Agent",
		Model:        "openclaw",
		Summary:      "OpenClaw 远端原生智能体通道",
		Capabilities: []string{"chat"},
	},
	{
		Platform:     "claude_cowork",
		Name:         "Claude Cowork",
		Model:        "claude-cowork",
		Summary:      "Claude Cowork 原生协作代理通道",
		Capabilities: []string{"chat"},
	},
}

type bot2apiGatewayConfig struct {
	Enabled           bool                  `json:"enabled"`
	BaseURL           string                `json:"baseUrl"`
	CredentialRef     string                `json:"credentialRef"`
	CredentialReady   bool                  `json:"credentialReady"`
	SyncMuseNativeBot bool                  `json:"syncMuseNativeBot"`
	UpdatedAt         string                `json:"updatedAt,omitempty"`
	Platforms         []bot2apiPlatformSpec `json:"platforms"`
}

func normalizeBot2APIBaseURL(raw string) (string, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", coreInvalid("请填写 bot2api 网关地址（例如 http://127.0.0.1:18610 或 Tailscale 地址）")
	}
	cleaned = strings.TrimRight(cleaned, "/")
	if strings.HasSuffix(strings.ToLower(cleaned), "/v1") {
		cleaned = strings.TrimRight(cleaned[:len(cleaned)-3], "/")
	}
	if err := validatePartnerBaseURL(cleaned); err != nil {
		return "", coreInvalid("bot2api 地址不合法：" + err.Error())
	}
	low := strings.ToLower(cleaned)
	if strings.Contains(low, "169.254.") || strings.Contains(low, "metadata.google.internal") {
		return "", coreInvalid("禁止访问云元数据或链路本地地址")
	}
	return cleaned, nil
}

func lookupBot2APIPlatform(id string) (bot2apiPlatformSpec, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	for _, spec := range canonicalBot2APIPlatforms {
		if spec.Platform == want || strings.EqualFold(spec.Model, want) {
			return spec, true
		}
	}
	return bot2apiPlatformSpec{}, false
}

func (a *AgentRuntime) resolveBot2APIToken(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = bot2apiDefaultCred
	}
	if tok := strings.TrimSpace(a.providerCredential(ref)); tok != "" {
		return tok
	}
	return strings.TrimSpace(a.resolveMuseBotToken(ref))
}

func (a *AgentRuntime) loadBot2APIGatewayConfig(ctx context.Context) bot2apiGatewayConfig {
	cfg := bot2apiGatewayConfig{
		Enabled:           false,
		BaseURL:           bot2apiDefaultBase,
		CredentialRef:     bot2apiDefaultCred,
		SyncMuseNativeBot: true,
		Platforms:         make([]bot2apiPlatformSpec, 0, len(canonicalBot2APIPlatforms)),
	}
	if a != nil && a.configStore != nil && a.configStore.db != nil {
		var raw, updatedAt string
		err := a.configStore.readOrPrimaryDB().QueryRowContext(
			ctx,
			`SELECT config_json, updated_at FROM integration_settings WHERE id = ?`,
			bot2apiSettingID,
		).Scan(&raw, &updatedAt)
		if err == nil && strings.TrimSpace(raw) != "" {
			var persisted struct {
				Enabled           bool   `json:"enabled"`
				BaseURL           string `json:"baseUrl"`
				CredentialRef     string `json:"credentialRef"`
				SyncMuseNativeBot *bool  `json:"syncMuseNativeBot"`
			}
			if json.Unmarshal([]byte(raw), &persisted) == nil {
				cfg.Enabled = persisted.Enabled
				if strings.TrimSpace(persisted.BaseURL) != "" {
					cfg.BaseURL = strings.TrimRight(strings.TrimSpace(persisted.BaseURL), "/")
				}
				if strings.TrimSpace(persisted.CredentialRef) != "" {
					cfg.CredentialRef = strings.TrimSpace(persisted.CredentialRef)
				}
				if persisted.SyncMuseNativeBot != nil {
					cfg.SyncMuseNativeBot = *persisted.SyncMuseNativeBot
				}
			}
			cfg.UpdatedAt = updatedAt
		}
	}
	cfg.CredentialReady = a.resolveBot2APIToken(cfg.CredentialRef) != ""

	existingByEngine := map[string]string{}
	if a != nil && a.configStore != nil && a.configStore.db != nil {
		if page, err := a.configStore.listPersonas("default", 200, 0); err == nil {
			for _, p := range page.Items {
				if p.LifecycleTier == "archived" || !p.ForegroundActive {
					continue
				}
				eng := strings.ToLower(strings.TrimSpace(p.PreferredEngine))
				if eng != "" {
					existingByEngine[eng] = p.ID
				}
			}
		}
	}
	for _, spec := range canonicalBot2APIPlatforms {
		item := spec
		engKey := strings.ToLower(fmt.Sprintf("model:%s|%s", bot2apiProviderName, spec.Model))
		if pid, ok := existingByEngine[engKey]; ok {
			item.AlreadyAdded = true
			item.PartnerID = pid
		} else if spec.Platform == "muse" {
			if pid, ok := existingByEngine["harness:muse"]; ok {
				item.AlreadyAdded = true
				item.PartnerID = pid
			}
		}
		cfg.Platforms = append(cfg.Platforms, item)
	}
	return cfg
}

func (a *AgentRuntime) upsertBot2APIConnection(ctx context.Context, baseURL, credRef string, enabled bool, extraModels ...string) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return coreInvalid("configuration store is unavailable")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	apiBase := strings.TrimRight(baseURL, "/") + "/v1"
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}
	tx, err := a.configStore.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err = tx.ExecContext(ctx, `
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
		VALUES (?, ?, 'openai', ?, ?, '', 180, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			provider = excluded.provider,
			protocol = 'openai',
			api_base = excluded.api_base,
			credential_ref = excluded.credential_ref,
			timeout_seconds = excluded.timeout_seconds,
			enabled = excluded.enabled,
			updated_at = excluded.updated_at
	`, bot2apiConnectionID, bot2apiProviderName, apiBase, credRef, enabledInt, now, now); err != nil {
		return err
	}

	modelsToEnsure := append([]string{"muse-spark"}, extraModels...)
	seen := map[string]bool{}
	for _, m := range modelsToEnsure {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		epID := fmt.Sprintf("%s-%s", bot2apiConnectionID, strings.NewReplacer("/", "-", ":", "-", ".", "-", " ", "-").Replace(strings.ToLower(m)))
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO model_endpoints (
				id, provider, model, enabled, capabilities_json,
				input_cost_per_million, output_cost_per_million,
				quality_score, priority, max_context_tokens, execution_kind, adapter_ref,
				created_at, updated_at
			) VALUES (?, ?, ?, ?, '["chat","vision"]', 0, 0, 0.9, 15, 128000, 'llm', 'openai', ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				provider = excluded.provider,
				model = excluded.model,
				priority = CASE WHEN model_endpoints.priority = 110 THEN 15 ELSE model_endpoints.priority END,
				enabled = excluded.enabled,
				updated_at = excluded.updated_at
		`, epID, bot2apiProviderName, m, enabledInt, now, now); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(endpoint_id) DO UPDATE SET connection_id = excluded.connection_id, updated_at = excluded.updated_at
		`, epID, bot2apiConnectionID, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a *AgentRuntime) syncBot2APIToMuseNativeBot(ctx context.Context, baseURL, credRef string, enabled bool) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil
	}
	if err := a.ensureNativeBotConnectionsTable(ctx); err != nil {
		return err
	}
	cur, _ := a.loadMuseNativeBotConfig(ctx)
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}
	apiBase := strings.TrimRight(baseURL, "/") + "/v1"
	now := mgmtNow()
	_, err := a.configStore.db.ExecContext(ctx, `
INSERT INTO native_bot_connections(bot_id, mode, api_base, model, credential_ref, space_webhook_url, reasoning_effort, enabled, revision, updated_at)
VALUES('muse', 'responses_api', ?, 'muse-spark', ?, ?, ?, ?, ?, ?)
ON CONFLICT(bot_id) DO UPDATE SET
	mode = 'responses_api',
	api_base = excluded.api_base,
	model = excluded.model,
	credential_ref = excluded.credential_ref,
	enabled = excluded.enabled,
	revision = excluded.revision,
	updated_at = excluded.updated_at`,
		apiBase, credRef, cur.SpaceWebhookURL, firstNonEmpty(cur.ReasoningEffort, "medium"), enabledInt, cur.Revision+1, now)
	if err == nil {
		_, _ = a.configStore.db.ExecContext(ctx, `
			UPDATE token_pool_entries SET enabled=?, model='muse-spark', updated_at=? WHERE id='bot:muse'`,
			enabledInt, now)
	}
	return err
}

func (a *AgentRuntime) handleBot2APIRoutes(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()

	switch path {
	case bot2apiConfigPath:
		if r.Method == http.MethodGet {
			mgmtWriteData(w, http.StatusOK, a.loadBot2APIGatewayConfig(ctx))
			return nil
		}
		if r.Method != http.MethodPut {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			BaseURL           string `json:"baseUrl"`
			APIKey            string `json:"apiKey"`
			CredentialRef     string `json:"credentialRef"`
			Enabled           *bool  `json:"enabled"`
			SyncMuseNativeBot *bool  `json:"syncMuseNativeBot"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet(
			"baseUrl", "apiKey", "credentialRef", "enabled", "syncMuseNativeBot",
		), "bot2api gateway config", &body); err != nil {
			return err
		}
		cur := a.loadBot2APIGatewayConfig(ctx)
		rawBase := strings.TrimSpace(body.BaseURL)
		if rawBase == "" {
			rawBase = cur.BaseURL
		}
		cleanBase, err := normalizeBot2APIBaseURL(rawBase)
		if err != nil {
			return err
		}
		credRef := strings.TrimSpace(body.CredentialRef)
		if credRef == "" {
			credRef = firstNonEmpty(cur.CredentialRef, bot2apiDefaultCred)
		}
		if sensitiveWorkText(credRef) || !validRuntimeCredentialReference(credRef) || !managedCredentialNameAllowed(credRef) {
			return coreInvalid("credentialRef 仅填写受信任的凭据引用名（例如 NISOO_BOT2API_API_KEY）")
		}
		if cleanKey := strings.TrimSpace(body.APIKey); cleanKey != "" {
			if len(cleanKey) > 16384 {
				return coreInvalid("apiKey 长度超限")
			}
			if credPath := managedCredentialPath(); strings.TrimSpace(credPath) != "" {
				if cErr := updateManagedEnvFile(credPath, credRef, cleanKey); cErr != nil && nisooEnv("MANAGED_CREDENTIALS_FILE") != "" {
					return cErr
				}
			}
			a.applyManagedCredential(credRef, cleanKey)
		}
		enabled := true
		if body.Enabled != nil {
			enabled = *body.Enabled
		}
		syncMuse := cur.SyncMuseNativeBot
		if body.SyncMuseNativeBot != nil {
			syncMuse = *body.SyncMuseNativeBot
		}
		persisted, _ := json.Marshal(map[string]any{
			"enabled":           enabled,
			"baseUrl":           cleanBase,
			"credentialRef":     credRef,
			"syncMuseNativeBot": syncMuse,
		})
		now := mgmtNow()
		if _, err := a.configStore.db.ExecContext(ctx, `
			INSERT INTO integration_settings (id, config_json, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET config_json = excluded.config_json, updated_at = excluded.updated_at
		`, bot2apiSettingID, string(persisted), now); err != nil {
			return err
		}
		if err := a.upsertBot2APIConnection(ctx, cleanBase, credRef, enabled); err != nil {
			return err
		}
		if syncMuse {
			_ = a.syncBot2APIToMuseNativeBot(ctx, cleanBase, credRef, enabled)
		}
		mgmtWriteData(w, http.StatusOK, a.loadBot2APIGatewayConfig(ctx))
		return nil

	case bot2apiProbePath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			BaseURL       string `json:"baseUrl"`
			APIKey        string `json:"apiKey"`
			CredentialRef string `json:"credentialRef"`
		}
		if r.Body != nil {
			raw, _ := io.ReadAll(io.LimitReader(r.Body, 32*1024))
			if len(strings.TrimSpace(string(raw))) > 0 {
				if err := json.Unmarshal(raw, &body); err != nil {
					return coreInvalid("invalid probe payload")
				}
			}
		}
		cur := a.loadBot2APIGatewayConfig(ctx)
		rawBase := firstNonEmpty(strings.TrimSpace(body.BaseURL), cur.BaseURL)
		cleanBase, err := normalizeBot2APIBaseURL(rawBase)
		if err != nil {
			return err
		}
		credRef := firstNonEmpty(strings.TrimSpace(body.CredentialRef), cur.CredentialRef, bot2apiDefaultCred)
		token := strings.TrimSpace(body.APIKey)
		if token == "" {
			token = a.resolveBot2APIToken(credRef)
		}

		client := partnerHardenedClient()
		client.Timeout = 10 * time.Second
		probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()

		started := time.Now()
		reachable := false
		totalAccounts := 0
		readyStatus := "unreachable"
		version := ""
		keyScope := "none"
		models := []string{}
		platformCounts := map[string]int{}

		// 1. /readyz (unauthenticated liveness + live account count)
		if req, rErr := http.NewRequestWithContext(probeCtx, http.MethodGet, cleanBase+"/readyz", nil); rErr == nil {
			if resp, dErr := client.Do(req); dErr == nil {
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
				_ = resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					reachable = true
					var rz struct {
						Status   string `json:"status"`
						Accounts int    `json:"accounts"`
					}
					if json.Unmarshal(raw, &rz) == nil {
						readyStatus = firstNonEmpty(rz.Status, "ok")
						totalAccounts = rz.Accounts
					}
				}
			}
		}

		// 2. /v1/models (authenticates client key or master key + discovers models)
		authOK := false
		httpStatus := 0
		reason := ""
		if req, rErr := http.NewRequestWithContext(probeCtx, http.MethodGet, cleanBase+"/v1/models", nil); rErr == nil {
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			resp, dErr := client.Do(req)
			if dErr != nil {
				reason = "无法连接到 bot2api：" + truncateRunes(dErr.Error(), 140)
			} else {
				httpStatus = resp.StatusCode
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
				_ = resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					reachable = true
					authOK = true
					keyScope = "client_key"
					var mp struct {
						Data []struct {
							ID string `json:"id"`
						} `json:"data"`
					}
					if json.Unmarshal(raw, &mp) == nil {
						for _, m := range mp.Data {
							if id := strings.TrimSpace(m.ID); id != "" {
								models = append(models, id)
							}
						}
					}
				} else if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
					reachable = true
					reason = "网关在线，但 API Key 未通过鉴权（HTTP 401/403）"
				} else {
					reachable = true
					reason = fmt.Sprintf("bot2api /v1/models 返回 HTTP %d", resp.StatusCode)
				}
			}
		}

		// 3. Optional /admin/status (succeeds if Master Key; gracefully skipped for scoped sk-b2a client key)
		if authOK && token != "" {
			if req, rErr := http.NewRequestWithContext(probeCtx, http.MethodGet, cleanBase+"/admin/status", nil); rErr == nil {
				req.Header.Set("Authorization", "Bearer "+token)
				if resp, dErr := client.Do(req); dErr == nil {
					raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
					_ = resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 300 {
						keyScope = "master_key"
						var st struct {
							Version  string `json:"bot2api_version"`
							Accounts []struct {
								Platform string `json:"platform"`
								Enabled  *bool  `json:"enabled"`
							} `json:"accounts"`
						}
						if json.Unmarshal(raw, &st) == nil {
							version = strings.TrimSpace(st.Version)
							for _, acc := range st.Accounts {
								if acc.Enabled != nil && !*acc.Enabled {
									continue
								}
								pl := strings.ToLower(strings.TrimSpace(acc.Platform))
								if pl == "" {
									pl = "muse"
								}
								platformCounts[pl]++
							}
							if len(st.Accounts) > 0 && totalAccounts == 0 {
								totalAccounts = len(st.Accounts)
							}
						}
					}
				}
			}
		}

		latencyMs := int(time.Since(started).Milliseconds())
		if reason == "" {
			if authOK {
				parts := []string{fmt.Sprintf("已连通 bot2api（%d 个模型）", len(models))}
				if version != "" {
					parts = append(parts, "v"+version)
				}
				if totalAccounts > 0 {
					parts = append(parts, fmt.Sprintf("%d 个在线账号", totalAccounts))
				}
				reason = strings.Join(parts, " · ")
			} else if !reachable {
				reason = "无法访问 bot2api 地址，请确认服务已启动且网络/Tailscale 可达"
			}
		}

		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":             authOK,
			"reachable":      reachable,
			"status":         readyStatus,
			"httpStatus":     httpStatus,
			"version":        version,
			"keyScope":       keyScope,
			"totalAccounts":  totalAccounts,
			"models":         models,
			"platformCounts": platformCounts,
			"latencyMs":      latencyMs,
			"reason":         reason,
			"checkedAt":      mgmtNow(),
		})
		return nil

	case bot2apiAttachPath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var req struct {
			Platform        string `json:"platform"`
			Name            string `json:"name"`
			Model           string `json:"model"`
			MemoryScope     string `json:"memoryScope"`
			PermissionLevel string `json:"permissionLevel"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet(
			"platform", "name", "model", "memoryScope", "permissionLevel",
		), "bot2api attach platform", &req); err != nil {
			return err
		}
		cfg := a.loadBot2APIGatewayConfig(ctx)
		if !cfg.Enabled || strings.TrimSpace(cfg.BaseURL) == "" {
			return coreInvalid("请先保存并启用 bot2api 网关配置")
		}
		spec, ok := lookupBot2APIPlatform(req.Platform)
		if !ok {
			return coreInvalid("不支持的 bot2api 平台：" + strings.TrimSpace(req.Platform))
		}
		name := truncateRunes(firstNonEmpty(strings.TrimSpace(req.Name), spec.Name), 48)
		model := truncateRunes(firstNonEmpty(strings.TrimSpace(req.Model), spec.Model), 100)
		memScope := strings.ToLower(strings.TrimSpace(req.MemoryScope))
		if memScope != "all" && memScope != "project" && memScope != "isolated" {
			memScope = "isolated"
		}
		permLevel := strings.ToLower(strings.TrimSpace(req.PermissionLevel))
		if permLevel != "readonly" && permLevel != "approve" && permLevel != "project_write" {
			permLevel = "readonly"
		}
		if err := a.upsertBot2APIConnection(ctx, cfg.BaseURL, cfg.CredentialRef, true, model); err != nil {
			return err
		}
		if spec.Platform == "muse" && cfg.SyncMuseNativeBot {
			_ = a.syncBot2APIToMuseNativeBot(ctx, cfg.BaseURL, cfg.CredentialRef, true)
		}

		prefEngine := fmt.Sprintf("model:%s|%s", bot2apiProviderName, model)
		if page, lErr := a.configStore.listPersonas("default", 200, 0); lErr == nil {
			for _, ex := range page.Items {
				if ex.LifecycleTier == "archived" || !ex.ForegroundActive {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(ex.PreferredEngine), prefEngine) {
					mgmtWriteData(w, http.StatusOK, map[string]any{
						"ok":      true,
						"partner": ex,
						"message": fmt.Sprintf("「%s」已接入（bot2api）", ex.Name),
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
		desc := fmt.Sprintf("bot2api · %s（%s）", spec.Summary, model)
		sysPrompt := fmt.Sprintf("你是通过 bot2api 网关接入本地治理中枢的外部 BOT「%s」。严格遵守当前分配的记忆边界与执行权限，直接高效协作。", name)
		firstMsg := fmt.Sprintf("已通过 bot2api 接入，我是 %s。", name)
		srcFmt := "partner_bring_in"
		srcVer := "1"
		charVer := "1.0"
		creator := "bot2api-gateway"
		invBy := "user"
		tier := "session"
		srcKind := "native_bot"
		fg := true
		tags := []string{"native_bot", "bot2api", spec.Platform, "可治理"}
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
			"message": fmt.Sprintf("已通过 bot2api 接入「%s」", created.Name),
		})
		return nil
	}
	return mgmtNotFound("route")
}
