package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nisoo-core/internal/desktop"
	"nisoo-core/internal/netguard"
)

type liteBootstrapSummary struct {
	Enabled        bool
	DataDir        string
	SecretsFile    string
	GeneratedNames []string
}

func isTruthyEnvFlag(name string) bool {
	if strings.HasPrefix(name, "ERDAI_") || strings.HasPrefix(name, "NISOO_") {
		return nisooEnvFlag(name)
	}
	v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

type startupOptions struct {
	LiteMode    bool
	DesktopMode bool
	AndroidMode bool
	SafeMode    bool
	DataDir     string
	PortSet     bool
	Port        int
	CLIArgs     []string
}

func parseStartupOptions(args []string) startupOptions {
	opts := startupOptions{
		LiteMode:    isTruthyEnvFlag("NISOO_LITE_MODE"),
		DesktopMode: isTruthyEnvFlag("NISOO_DESKTOP_MODE"),
		AndroidMode: isTruthyEnvFlag("NISOO_ANDROID_MODE"),
		SafeMode:    isTruthyEnvFlag("NISOO_SAFE_MODE"),
		DataDir:     nisooEnv("DATA_DIR"),
	}
	if opts.AndroidMode {
		opts.DesktopMode = true
		opts.LiteMode = true
	}
	if opts.DesktopMode {
		opts.LiteMode = true
	}
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "--lite":
			opts.LiteMode = true
		case arg == "--desktop":
			opts.DesktopMode = true
			opts.LiteMode = true
		case arg == "--android":
			opts.AndroidMode = true
			opts.DesktopMode = true
			opts.LiteMode = true
		case arg == "--safe-mode":
			opts.SafeMode = true
		case arg == "--data-dir" && i+1 < len(args):
			opts.DataDir = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(arg, "--data-dir="):
			opts.DataDir = strings.TrimSpace(strings.TrimPrefix(arg, "--data-dir="))
		case arg == "--port" && i+1 < len(args):
			if p, err := strconv.Atoi(strings.TrimSpace(args[i+1])); err == nil && p >= 0 && p <= 65535 {
				opts.Port = p
				opts.PortSet = true
			}
			i++
		case strings.HasPrefix(arg, "--port="):
			if p, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(arg, "--port="))); err == nil && p >= 0 && p <= 65535 {
				opts.Port = p
				opts.PortSet = true
			}
		default:
			opts.CLIArgs = append(opts.CLIArgs, args[i])
		}
	}
	if opts.DataDir == "" {
		if opts.DesktopMode {
			opts.DataDir = desktop.DefaultDataDir()
		} else {
			opts.DataDir = "./data"
		}
	}
	return opts
}

func randomHexSecret(byteCount int) (string, error) {
	buf := make([]byte, byteCount)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func randomBase64Key32() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf), nil
}

func setEnvIfEmpty(key, val string) {
	if strings.HasPrefix(key, "NISOO_") {
		legacy := "ERDAI_" + strings.TrimPrefix(key, "NISOO_")
		if lv, hasLegacy := os.LookupEnv(legacy); hasLegacy && strings.TrimSpace(lv) != "" {
			return
		}
	}
	if strings.HasPrefix(key, "ERDAI_") {
		if pv, hasPrimary := os.LookupEnv("NISOO_" + strings.TrimPrefix(key, "ERDAI_")); hasPrimary && strings.TrimSpace(pv) != "" {
			return
		}
	}
	if strings.TrimSpace(os.Getenv(key)) == "" && strings.TrimSpace(val) != "" {
		_ = os.Setenv(key, val)
	}
}

// bootstrapLiteEnvironment initializes data directories, default paths and any
// missing host secrets into <dataDir>/lite-secrets.env (0600) for zero-friction startup.
func bootstrapLiteEnvironment(dataDir string) (liteBootstrapSummary, error) {
	cleanDir := filepath.Clean(strings.TrimSpace(dataDir))
	if cleanDir == "" || cleanDir == "." {
		cleanDir = "data"
	}
	mediaDir := filepath.Join(cleanDir, "media")
	skillsDir := filepath.Join(cleanDir, "skills")
	for _, dir := range []string{cleanDir, mediaDir, skillsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return liteBootstrapSummary{}, fmt.Errorf("create lite data directory %s: %w", dir, err)
		}
	}

	// Pre-rename installs keep their data in nisoo-core.sqlite3;
	// migrate it into place before anything opens the canonical database.
	// Failure must not brick startup: the legacy file stays untouched and
	// the next boot retries (an empty canonical shell does not block it).
	if err := migrateLegacyLiteDatabase(cleanDir); err != nil {
		log.Printf("nisoo: legacy database migration failed, continuing without it: %v", err)
	}

	dbPath := filepath.Join(cleanDir, "nisoo.sqlite3")
	credPath := filepath.Join(cleanDir, "managed-credentials.env")
	secretsFile := filepath.Join(cleanDir, "lite-secrets.env")

	setEnvIfEmpty("NISOO_CONFIG_DATABASE", dbPath)
	setEnvIfEmpty("NISOO_RUNTIME_DATABASE", dbPath)
	setEnvIfEmpty("NISOO_MEDIA_DIR", mediaDir)
	setEnvIfEmpty("NISOO_MANAGED_CREDENTIALS_FILE", credPath)

	required := []struct {
		name      string
		generator func() (string, error)
	}{
		{"NISOO_ADMIN_TOKEN", func() (string, error) { return randomHexSecret(24) }},
		{"NISOO_RUN_ENCRYPTION_KEY", randomBase64Key32},
		{"NISOO_RUNTIME_IDENTITY_SECRET", func() (string, error) { return randomHexSecret(24) }},
		{"NISOO_RUNTIME_TOKEN", func() (string, error) { return randomHexSecret(24) }},
		{"NISOO_MOBILE_API_TOKEN", func() (string, error) { return randomHexSecret(16) }},
	}

	existing := map[string]string{}
	if lines, ok, readErr := managedEnvLines(secretsFile); readErr == nil && ok {
		for _, line := range lines {
			key := managedEnvKey(line)
			if key == "" {
				continue
			}
			_, rawVal, hasEq := strings.Cut(line, "=")
			if hasEq {
				rawVal = strings.TrimSpace(rawVal)
				if unquoted, unqErr := unquoteManagedEnvValue(rawVal); unqErr == nil {
					existing[key] = unquoted
				} else {
					existing[key] = rawVal
				}
			}
		}
	}

	var generatedNames []string
	for _, spec := range required {
		suffix := strings.TrimPrefix(spec.name, "NISOO_")
		legacyKey := "ERDAI_" + suffix
		if legacyVal, hasLegacy := os.LookupEnv(legacyKey); hasLegacy && strings.TrimSpace(legacyVal) != "" && strings.TrimSpace(os.Getenv(spec.name)) == "" {
			continue
		}
		val := strings.TrimSpace(os.Getenv(spec.name))
		if val == "" {
			val = strings.TrimSpace(existing[spec.name])
		}
		if val == "" {
			val = strings.TrimSpace(existing[legacyKey])
		}
		if val == "" {
			gen, err := spec.generator()
			if err != nil {
				return liteBootstrapSummary{}, fmt.Errorf("generate %s: %w", spec.name, err)
			}
			val = gen
			existing[spec.name] = val
			generatedNames = append(generatedNames, spec.name)
		}
		_ = os.Setenv(spec.name, val)
	}

	if len(generatedNames) > 0 {
		var out strings.Builder
		out.WriteString("# Auto-generated by Nisoo --lite mode (keep private, 0600 permissions)\n")
		for _, spec := range required {
			if v := strings.TrimSpace(existing[spec.name]); v != "" {
				out.WriteString(spec.name + "=" + formatManagedEnvValue(v) + "\n")
			}
		}
		if err := os.WriteFile(secretsFile, []byte(out.String()), 0o600); err != nil {
			return liteBootstrapSummary{}, fmt.Errorf("write lite secrets file: %w", err)
		}
	}

	return liteBootstrapSummary{
		Enabled:        true,
		DataDir:        cleanDir,
		SecretsFile:    secretsFile,
		GeneratedNames: generatedNames,
	}, nil
}

func unquoteManagedEnvValue(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		return strings.ReplaceAll(raw[1:len(raw)-1], "\\'", "'"), nil
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		var out string
		err := json.Unmarshal([]byte(raw), &out)
		return out, err
	}
	return raw, nil
}

type quickSetupPresetSpec struct {
	ID            string
	Provider      string
	Protocol      string
	DefaultBase   string
	DefaultModel  string
	CredentialRef string
}

var quickSetupPresets = map[string]quickSetupPresetSpec{
	"anthropic": {
		ID: "anthropic", Provider: "anthropic", Protocol: "openai_chat_completion",
		DefaultBase:   "https://api.anthropic.com/v1",
		DefaultModel:  "claude-sonnet-4-6",
		CredentialRef: "ERDAI_ANTHROPIC_API_KEY",
	},
	"gemini": {
		ID: "gemini", Provider: "google", Protocol: "google_gemini",
		DefaultBase:   "https://generativelanguage.googleapis.com/v1beta",
		DefaultModel:  "gemini-2.5-flash",
		CredentialRef: "ERDAI_GEMINI_API_KEY",
	},
	"deepseek": {
		ID: "deepseek", Provider: "deepseek", Protocol: "openai_chat_completion",
		DefaultBase:   "https://api.deepseek.com/v1",
		DefaultModel:  "deepseek-chat",
		CredentialRef: "ERDAI_DEEPSEEK_API_KEY",
	},
	"zhipu": {
		ID: "zhipu", Provider: "zhipu", Protocol: "openai_chat_completion",
		DefaultBase:   "https://open.bigmodel.cn/api/paas/v4",
		DefaultModel:  "glm-4.5-air",
		CredentialRef: "ERDAI_ZHIPU_API_KEY",
	},
	"volcengine": {
		ID: "volcengine", Provider: "volcengine", Protocol: "openai_chat_completion",
		DefaultBase:   "https://ark.cn-beijing.volces.com/api/v3",
		DefaultModel:  "doubao-seed-1-6-flash-250615",
		CredentialRef: "ERDAI_VOLCENGINE_API_KEY",
	},
	"xai": {
		ID: "xai", Provider: "xai", Protocol: "openai_chat_completion",
		DefaultBase:   "https://api.x.ai/v1",
		DefaultModel:  "grok-3-mini",
		CredentialRef: "ERDAI_GROK_API_KEY",
	},
	"siliconflow": {
		ID: "siliconflow", Provider: "siliconflow", Protocol: "openai_chat_completion",
		DefaultBase:   "https://api.siliconflow.cn/v1",
		DefaultModel:  "Qwen/Qwen2.5-72B-Instruct",
		CredentialRef: "ERDAI_MODEL_API_KEY",
	},
	"dashscope": {
		ID: "dashscope", Provider: "dashscope", Protocol: "openai_chat_completion",
		DefaultBase:   "https://dashscope.aliyuncs.com/compatible-mode/v1",
		DefaultModel:  "qwen-plus",
		CredentialRef: "ERDAI_MODEL_API_KEY",
	},
	"moonshot": {
		ID: "moonshot", Provider: "moonshot", Protocol: "openai_chat_completion",
		DefaultBase:   "https://api.moonshot.cn/v1",
		DefaultModel:  "moonshot-v1-8k",
		CredentialRef: "ERDAI_MODEL_API_KEY",
	},
	"openai": {
		ID: "openai", Provider: "openai", Protocol: "openai_chat_completion",
		DefaultBase:   "https://api.openai.com/v1",
		DefaultModel:  "gpt-4o-mini",
		CredentialRef: "ERDAI_MODEL_API_KEY",
	},
	"openrouter": {
		ID: "openrouter", Provider: "openrouter", Protocol: "openai_chat_completion",
		DefaultBase:   "https://openrouter.ai/api/v1",
		DefaultModel:  "openai/gpt-4o-mini",
		CredentialRef: "ERDAI_MODEL_API_KEY",
	},
	"magpie": {
		ID: "magpie", Provider: "magpie", Protocol: "openai_chat_completion",
		DefaultBase:   "http://127.0.0.1:3425/v1",
		DefaultModel:  "auto",
		CredentialRef: "ERDAI_MAGPIE_API_KEY",
	},
	"ollama": {
		ID: "ollama", Provider: "ollama", Protocol: "openai_chat_completion",
		DefaultBase:   "http://127.0.0.1:11434/v1",
		DefaultModel:  "qwen2.5:7b",
		CredentialRef: "ERDAI_MODEL_API_KEY",
	},
	"nisoo-local": {
		ID: "nisoo-local", Provider: "nisoo-ollama", Protocol: "openai_chat_completion",
		DefaultBase:   "http://127.0.0.1:11434/v1",
		DefaultModel:  "nisoo-chat-4b",
		CredentialRef: "ERDAI_MODEL_API_KEY",
	},
	"custom": {
		ID: "custom", Provider: "custom", Protocol: "openai_chat_completion",
		DefaultBase:   "",
		DefaultModel:  "gpt-4o-mini",
		CredentialRef: "ERDAI_MODEL_API_KEY",
	},
}

type quickSetupPayload struct {
	ProviderPreset       string `json:"providerPreset"`
	APIBase              string `json:"apiBase"`
	APIKey               string `json:"apiKey"`
	UseEnvKey            string `json:"useEnvKey"`
	Model                string `json:"model"`
	ReplyStylePresetID   string `json:"replyStylePresetId"`
	VoiceID              string `json:"voiceId"`
	DiscordBotToken      string `json:"discordBotToken"`
	DiscordAllowChannels string `json:"discordAllowChannels"`
	MobileAPIToken       string `json:"mobileApiToken"`
}

func (a *AgentRuntime) applyQuickModelSetup(input quickSetupPayload, persistEnv bool) (map[string]any, error) {
	if a == nil || a.configStore == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	presetKey := strings.ToLower(strings.TrimSpace(input.ProviderPreset))
	if presetKey == "" {
		presetKey = "openai"
	}
	spec, ok := quickSetupPresets[presetKey]
	if !ok {
		return nil, coreInvalid("providerPreset must be one of: anthropic, openai, gemini, xai, deepseek, openrouter, dashscope, zhipu, volcengine, moonshot, siliconflow, magpie, ollama, nisoo-local, custom")
	}
	apiBase := normalizeQuickSetupAPIBase(presetKey, spec.Protocol, input.APIBase)
	if apiBase == "" {
		apiBase = spec.DefaultBase
	}
	parsedURL, err := url.Parse(apiBase)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return nil, coreInvalid("apiBase must be a valid http(s) URL")
	}
	modelName := strings.TrimSpace(input.Model)
	if modelName == "" {
		modelName = spec.DefaultModel
	}
	if modelName == "" || len(modelName) > 160 {
		return nil, coreInvalid("model must be between 1 and 160 characters")
	}

	if mobileTok := strings.TrimSpace(input.MobileAPIToken); mobileTok != "" {
		if len(mobileTok) < minMobileGatewayTokenLen {
			return nil, coreInvalid("mobileApiToken must contain at least 16 characters")
		}
		if persistEnv {
			if credErr := updateManagedEnvFile(managedCredentialPath(), "ERDAI_MOBILE_API_TOKEN", mobileTok); credErr != nil {
				return nil, credErr
			}
		}
		a.applyManagedCredential("ERDAI_MOBILE_API_TOKEN", mobileTok)
	}

	apiKey := strings.TrimSpace(input.APIKey)
	if apiKey == "" && strings.TrimSpace(input.UseEnvKey) != "" {
		if resolved, ok := resolveAllowedOnboardingEnvKey(input.UseEnvKey); ok {
			apiKey = resolved
		} else {
			return nil, coreInvalid("未在本机环境变量中找到指定的 API Key")
		}
	}
	if apiKey == "" && (spec.ID == "ollama" || spec.ID == "nisoo-local") && strings.TrimSpace(os.Getenv(spec.CredentialRef)) == "" {
		apiKey = "ollama"
	}
	if apiKey == "" && spec.ID == "magpie" && strings.TrimSpace(os.Getenv(spec.CredentialRef)) == "" {
		apiKey = "magpie-nisoo"
	}
	if apiKey != "" {
		if persistEnv {
			if credErr := updateManagedEnvFile(managedCredentialPath(), spec.CredentialRef, apiKey); credErr != nil {
				return nil, credErr
			}
		}
		a.applyManagedCredential(spec.CredentialRef, apiKey)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	connID := "quick-" + spec.ID
	endpointID := "quick-" + spec.ID + "-chat"

	tx, err := a.configStore.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err = tx.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, '', 120, 1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			provider = excluded.provider,
			protocol = excluded.protocol,
			api_base = excluded.api_base,
			credential_ref = excluded.credential_ref,
			enabled = 1,
			updated_at = excluded.updated_at
	`, connID, "quick-"+spec.Provider, spec.Protocol, apiBase, spec.CredentialRef, now, now); err != nil {
		return nil, err
	}

	capsJSON := `["chat","vision","tool_calling","json_output"]`
	if _, err = tx.Exec(`
		INSERT INTO model_endpoints (
			id, provider, model, enabled, capabilities_json,
			input_cost_per_million, output_cost_per_million,
			quality_score, priority, max_context_tokens, execution_kind, adapter_ref,
			created_at, updated_at
		) VALUES (?, ?, ?, 1, ?, 0, 0, 0.9, 200, 128000, 'llm', 'openai', ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			provider = excluded.provider,
			model = excluded.model,
			enabled = 1,
			capabilities_json = excluded.capabilities_json,
			priority = 200,
			updated_at = excluded.updated_at
	`, endpointID, "quick-"+spec.Provider, modelName, capsJSON, now, now); err != nil {
		return nil, err
	}

	if _, err = tx.Exec(`
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(endpoint_id) DO UPDATE SET connection_id = excluded.connection_id, updated_at = excluded.updated_at
	`, endpointID, connID, now); err != nil {
		return nil, err
	}

	// Keep provider_policy synced with quick-setup defaults so fallback rules align.
	var policyRaw string
	policyMap := map[string]any{}
	if err = tx.QueryRow(`SELECT config_json FROM integration_settings WHERE id = 'provider_policy'`).Scan(&policyRaw); err == nil {
		_ = json.Unmarshal([]byte(policyRaw), &policyMap)
	}
	policyMap["apiBase"] = apiBase
	policyMap["defaultModel"] = modelName
	policyMap["credentialRef"] = spec.CredentialRef
	policyMap["providerType"] = spec.Protocol
	policyBytes, _ := json.Marshal(policyMap)
	if _, err = tx.Exec(`
		INSERT INTO integration_settings (id, config_json, updated_at) VALUES ('provider_policy', ?, ?)
		ON CONFLICT(id) DO UPDATE SET config_json = excluded.config_json, updated_at = excluded.updated_at
	`, string(policyBytes), now); err != nil {
		return nil, err
	}

	if err = tx.Commit(); err != nil {
		return nil, err
	}

	activeStyleID := ""
	if styleID := strings.TrimSpace(input.ReplyStylePresetID); styleID != "" {
		if _, _, styleErr := a.applyReplyStylePreset(styleID, "", false); styleErr != nil {
			return nil, styleErr
		}
		activeStyleID = styleID
	} else if curID, _, _, snapErr := a.replyStylePresetsSnapshot(); snapErr == nil {
		activeStyleID = curID
	}

	activeVoiceID := ""
	if voiceID := strings.TrimSpace(input.VoiceID); voiceID != "" {
		personaID := "erdai"
		if cfg, cfgErr := a.configStore.runtimeConfig(); cfgErr == nil && cfg.ActivePersonaID != nil && strings.TrimSpace(*cfg.ActivePersonaID) != "" {
			personaID = strings.TrimSpace(*cfg.ActivePersonaID)
		}
		savedVoice, vErr := a.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
			PersonaID: personaID,
			Engine:    "edge",
			VoiceID:   voiceID,
		})
		if vErr != nil {
			return nil, vErr
		}
		activeVoiceID = savedVoice.VoiceID
	}

	discordConfigured := false
	if discordTok := strings.TrimSpace(input.DiscordBotToken); discordTok != "" {
		if persistEnv {
			if credErr := updateManagedEnvFile(managedCredentialPath(), "ERDAI_DISCORD_BOT_TOKEN", discordTok); credErr != nil {
				return nil, credErr
			}
		}
		a.applyManagedCredential("ERDAI_DISCORD_BOT_TOKEN", discordTok)

		discordSettings := map[string]any{
			"enable_group_chat":     true,
			"allow_channel_ids":     strings.TrimSpace(input.DiscordAllowChannels),
			"admin_ids":             "",
			"http_proxy":            "",
			"discord_activity_name": "陪你聊天中",
			"discord_api_base_url":  "",
			"discord_gateway_url":   "",
		}
		settingsBytes, _ := json.Marshal(discordSettings)
		credsBytes, _ := json.Marshal(map[string]any{"bot_token": "ERDAI_DISCORD_BOT_TOKEN"})
		_, upErr := a.configStore.db.Exec(`
			INSERT INTO platform_integrations (
				id, platform_type, display_name, enabled, credential_configured,
				settings_json, credential_refs_json, created_at, updated_at
			) VALUES ('discord-main', 'discord', 'Discord 频道分身', 1, 1, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				platform_type = 'discord',
				enabled = 1,
				credential_configured = 1,
				settings_json = excluded.settings_json,
				credential_refs_json = excluded.credential_refs_json,
				updated_at = excluded.updated_at
		`, string(settingsBytes), string(credsBytes), now, now)
		if upErr != nil {
			return nil, upErr
		}
		discordConfigured = true
	}

	_ = a.configStore.mgmtAudit("quick_setup", "runtime", connID, []string{
		"providerPreset", "apiBase", "model", "replyStylePresetId",
	})

	return map[string]any{
		"ok":                true,
		"connectionId":      connID,
		"endpointId":        endpointID,
		"protocol":          spec.Protocol,
		"apiBase":           apiBase,
		"model":             modelName,
		"credentialRef":     spec.CredentialRef,
		"activeStyleId":     activeStyleID,
		"activeVoiceId":     activeVoiceID,
		"discordConfigured": discordConfigured,
		"chatUrl":           "/chat",
	}, nil
}

func (a *AgentRuntime) handleQuickSetupAPI(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return coreInvalid("failed to read quick setup payload")
	}
	var payload quickSetupPayload
	decoder := json.NewDecoder(strings.NewReader(string(rawBody)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&payload); err != nil {
		return coreInvalid("invalid quick setup payload: " + err.Error())
	}
	result, err := a.applyQuickModelSetup(payload, true)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, result)
	return nil
}

func (a *AgentRuntime) handleQuickSetupTestAPI(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 256*1024))
	if err != nil {
		return coreInvalid("failed to read quick setup test payload")
	}
	var payload struct {
		ProviderPreset string `json:"providerPreset"`
		APIBase        string `json:"apiBase"`
		APIKey         string `json:"apiKey"`
		UseEnvKey      string `json:"useEnvKey"`
		Model          string `json:"model"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(rawBody)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&payload); err != nil {
		return coreInvalid("invalid test payload: " + err.Error())
	}

	presetKey := strings.ToLower(strings.TrimSpace(payload.ProviderPreset))
	if presetKey == "" {
		presetKey = "openai"
	}
	spec, ok := quickSetupPresets[presetKey]
	if !ok {
		return coreInvalid("unsupported providerPreset")
	}
	apiBase := normalizeQuickSetupAPIBase(presetKey, spec.Protocol, payload.APIBase)
	if apiBase == "" {
		apiBase = spec.DefaultBase
	}
	if _, pErr := netguard.ValidateQuickSetupBaseURL(r.Context(), apiBase); pErr != nil {
		return coreInvalid("apiBase must be a valid http(s) URL (metadata/link-local addresses are blocked)")
	}
	apiKey := strings.TrimSpace(payload.APIKey)
	if apiKey == "" && strings.TrimSpace(payload.UseEnvKey) != "" {
		if resolved, ok := resolveAllowedOnboardingEnvKey(payload.UseEnvKey); ok {
			apiKey = resolved
		}
	}
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv(spec.CredentialRef))
	}
	if apiKey == "" && spec.ID != "ollama" && spec.ID != "nisoo-local" && spec.ID != "magpie" {
		return coreInvalid("请先填写 API Key 再测试连通性")
	}

	probeClient := &http.Client{Timeout: 10 * time.Second}
	if a != nil && a.client != nil {
		clone := *a.client
		clone.Timeout = 10 * time.Second
		probeClient = &clone
	}

	started := time.Now()
	var probeURL string
	if spec.Protocol == "google_gemini" {
		probeURL = providerEndpointURL(spec.Protocol, apiBase, "/models") + "?key=" + url.QueryEscape(apiKey)
	} else {
		probeURL = providerEndpointURL(spec.Protocol, apiBase, "/models")
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, probeURL, nil)
	if err != nil {
		return coreInvalid("invalid probe URL: " + err.Error())
	}
	if spec.Protocol != "google_gemini" && apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, doErr := probeClient.Do(req)
	latencyMs := time.Since(started).Milliseconds()
	if doErr != nil {
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":        false,
			"latencyMs": latencyMs,
			"message":   "连接失败：" + redactConnectorError(doErr),
		})
		return nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":         true,
			"statusCode": resp.StatusCode,
			"latencyMs":  latencyMs,
			"message":    fmt.Sprintf("连接成功！模型接口响应正常（%d ms）", latencyMs),
		})
		return nil
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"ok":         false,
		"statusCode": resp.StatusCode,
		"latencyMs":  latencyMs,
		"message":    fmt.Sprintf("接口返回 HTTP %d，请检查 API Key 或地址是否正确", resp.StatusCode),
	})
	return nil
}

// applyQuickStartupModelIfPresent provisions an enabled model connection on first
// boot if ERDAI_QUICK_API_KEY (or standalone ERDAI_GEMINI_API_KEY) is present and
// no quick-* or active connection with a configured credential exists yet.
func applyQuickStartupModelIfPresent(runtime *AgentRuntime) {
	if runtime == nil || runtime.configStore == nil {
		return
	}
	// Check if any enabled connection already has an active credential env value.
	rows, qErr := runtime.configStore.readOrPrimaryDB().Query(`SELECT credential_ref FROM provider_connections WHERE enabled = 1 AND trim(credential_ref) <> ''`)
	if qErr == nil {
		hasReadyConn := false
		for rows.Next() {
			var ref string
			if rows.Scan(&ref) == nil && strings.TrimSpace(os.Getenv(strings.TrimSpace(ref))) != "" {
				hasReadyConn = true
				break
			}
		}
		_ = rows.Close()
		if hasReadyConn {
			return
		}
	}

	quickKey := nisooEnv("QUICK_API_KEY")
	geminiKey := nisooEnv("GEMINI_API_KEY")
	switch {
	case quickKey != "":
		preset := strings.ToLower(nisooEnv("QUICK_PROVIDER"))
		if preset == "" {
			preset = "openai"
		}
		_, err := runtime.applyQuickModelSetup(quickSetupPayload{
			ProviderPreset: preset,
			APIBase:        nisooEnv("QUICK_API_BASE"),
			APIKey:         quickKey,
			Model:          nisooEnv("QUICK_MODEL"),
		}, false)
		if err != nil {
			log.Printf("quick startup model setup skipped: %v", err)
		}
	case geminiKey != "":
		_, err := runtime.applyQuickModelSetup(quickSetupPayload{
			ProviderPreset: "gemini",
			APIKey:         geminiKey,
		}, false)
		if err != nil {
			log.Printf("quick gemini startup setup skipped: %v", err)
		}
	}
}
