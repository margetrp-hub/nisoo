package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	proSyncContractVersion          = "erdai-pro-sync-v1"
	deploymentModeDesktopStandalone = "desktop_standalone"
	deploymentModeServerStandalone  = "server_standalone"
	deploymentModeServerDesktopPRO  = "server_desktop_pro"
)

var proSyncCapabilities = []string{
	"companion_backup",
	"pro_sync",
	"mcp_host",
	"voice_tts",
	"sse_events",
}

var proSyncSafeIntegrationIDs = []string{
	"channel_runtime",
	"group_chat_policy",
	"companion_policy",
	"message_policy",
	"content_boundary_policy",
	"memory_policy",
	"grok_policy",
	"image_policy",
	"voice_policy",
	"media_policy",
	"document_policy",
	"search_policy",
	"retrieval_policy",
	"notify_policy",
	"system_env_policy",
	"provider_policy",
}

var proSyncSafeIntegrationSet = func() map[string]struct{} {
	out := make(map[string]struct{}, len(proSyncSafeIntegrationIDs))
	for _, id := range proSyncSafeIntegrationIDs {
		out[id] = struct{}{}
	}
	return out
}()

var (
	proSyncSecretKeyPattern     = regexp.MustCompile(`(?i)(secret|token|password|passwd|apikey|api_key|privatekey|private_key|cipher|authorization|cookie|credentialvalue)`)
	proSyncSafeKeySuffixPattern = regexp.MustCompile(`(?i)(ref|refs|configured|count|enabled|mode|style|seconds|hours|minutes|length|limit|size|url|base|id|ids|name|names)$`)
)

var proSyncSecretPrefixes = []string{
	"sk-",
	"sk-proj-",
	"aiza",
	"ghp_",
	"gho_",
	"github_pat_",
	"xoxb-",
	"xoxp-",
	"bearer ",
	"basic ",
}

func resolveRuntimeEdition() string {
	switch strings.ToLower(strings.TrimSpace(nisooEnv("EDITION"))) {
	case "pro":
		return "pro"
	case "lite":
		return "lite"
	}
	if isTruthyEnvFlag("ERDAI_LITE_MODE") || isTruthyEnvFlag("ERDAI_DESKTOP_MODE") {
		return "lite"
	}
	return "pro"
}

func resolveDeploymentMode() string {
	switch strings.ToLower(strings.TrimSpace(nisooEnv("DEPLOYMENT_MODE"))) {
	case deploymentModeDesktopStandalone:
		return deploymentModeDesktopStandalone
	case deploymentModeServerStandalone:
		return deploymentModeServerStandalone
	case deploymentModeServerDesktopPRO:
		return deploymentModeServerDesktopPRO
	}
	if isTruthyEnvFlag("ERDAI_DESKTOP_MODE") {
		return deploymentModeDesktopStandalone
	}
	return deploymentModeServerStandalone
}

func buildHealthzPayload() map[string]any {
	return map[string]any{
		"ok":               true,
		"version":          nisooRuntimeVersion,
		"minClientVersion": nisooMinClientVersion,
		"apiCompatVersion": nisooAPICompatVersion,
		"schemaVersion":    nativeCoreSchemaVersion,
		"edition":          resolveRuntimeEdition(),
		"deploymentMode":   resolveDeploymentMode(),
		"headlessCloud":    isTruthyEnvFlag("ERDAI_HEADLESS_CLOUD"),
		"proSyncContract":  proSyncContractVersion,
		"capabilities":     proSyncCapabilities,
	}
}

type proSyncSourceMeta struct {
	Edition        string `json:"edition"`
	DeploymentMode string `json:"deploymentMode"`
	RuntimeVersion string `json:"runtimeVersion,omitempty"`
	SchemaVersion  int    `json:"schemaVersion"`
}

type proSyncRuntimeConfig struct {
	ActivePersonaID           *string  `json:"activePersonaId"`
	PersonaInjectionEnabled   bool     `json:"personaInjectionEnabled"`
	KnowledgeInjectionEnabled bool     `json:"knowledgeInjectionEnabled"`
	WorldbookInjectionEnabled bool     `json:"worldbookInjectionEnabled"`
	ProtectedRules            string   `json:"protectedRules"`
	ReplyStyle                string   `json:"replyStyle"`
	MaxReplySentences         int      `json:"maxReplySentences"`
	MaxReplyChars             int      `json:"maxReplyChars"`
	AvoidRepetitiveOpeners    bool     `json:"avoidRepetitiveOpeners"`
	KnowledgeNamespace        string   `json:"knowledgeNamespace"`
	LearningEnabled           bool     `json:"learningEnabled,omitempty"`
	LearningTopics            []string `json:"learningTopics,omitempty"`
	LearningIntervalHours     int      `json:"learningIntervalHours,omitempty"`
}

type proSyncProviderConnection struct {
	ID             string `json:"id"`
	Provider       string `json:"provider"`
	Protocol       string `json:"protocol"`
	APIBase        string `json:"apiBase"`
	CredentialRef  string `json:"credentialRef"`
	PricingURL     string `json:"pricingUrl,omitempty"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
	Enabled        bool   `json:"enabled"`
}

type proSyncModelEndpoint struct {
	ID                   string   `json:"id"`
	Provider             string   `json:"provider"`
	Model                string   `json:"model"`
	ConnectionID         string   `json:"connectionId,omitempty"`
	Enabled              bool     `json:"enabled"`
	Capabilities         []string `json:"capabilities"`
	InputCostPerMillion  float64  `json:"inputCostPerMillion"`
	OutputCostPerMillion float64  `json:"outputCostPerMillion"`
	QualityScore         float64  `json:"qualityScore"`
	Priority             float64  `json:"priority"`
	MaxContextTokens     int      `json:"maxContextTokens"`
	ExecutionKind        string   `json:"executionKind"`
	AdapterRef           string   `json:"adapterRef,omitempty"`
}

type proSyncRouting struct {
	Mode  string            `json:"mode"`
	Locks map[string]string `json:"locks,omitempty"`
}

type proSyncMCPServer struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	Transport          string            `json:"transport"`
	Endpoint           string            `json:"endpoint,omitempty"`
	Command            string            `json:"command,omitempty"`
	Args               []string          `json:"args,omitempty"`
	ToolPrefix         string            `json:"toolPrefix,omitempty"`
	Enabled            bool              `json:"enabled"`
	SecretRef          string            `json:"secretRef,omitempty"`
	EnvHeaderRefs      map[string]string `json:"envHeaderRefs,omitempty"`
	AllowedTools       []string          `json:"allowedTools,omitempty"`
	AllowedAuthorities []string          `json:"allowedAuthorities,omitempty"`
	ApprovalMode       string            `json:"approvalMode,omitempty"`
	TimeoutSeconds     int               `json:"timeoutSeconds,omitempty"`
}

type proSyncAppearanceLibrary struct {
	ID                string   `json:"id"`
	Namespace         string   `json:"namespace"`
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	VisualDescription string   `json:"visualDescription"`
	FacialAnchor      string   `json:"facialAnchor"`
	DailyMotifAnchor  string   `json:"dailyMotifAnchor"`
	VideoMotionAnchor string   `json:"videoMotionAnchor"`
	OutfitLength      string   `json:"outfitLength"`
	SourcePersonaID   string   `json:"sourcePersonaId,omitempty"`
	Enabled           bool     `json:"enabled"`
	PersonaIDs        []string `json:"personaIds,omitempty"`
	CreatedAt         string   `json:"createdAt"`
	UpdatedAt         string   `json:"updatedAt"`
}

type proSyncPersonaMediaMeta struct {
	Stickers     []personaStickerRecord     `json:"stickers,omitempty"`
	PresetPhotos []personaPresetPhotoRecord `json:"presetPhotos,omitempty"`
	PresetVideos []personaPresetVideoRecord `json:"presetVideos,omitempty"`
}

type proSyncBundle struct {
	ContractVersion        string                      `json:"contractVersion"`
	ExportedAt             string                      `json:"exportedAt"`
	Source                 proSyncSourceMeta           `json:"source"`
	Companion              *companionBackupBundle      `json:"companion,omitempty"`
	RuntimeConfig          *proSyncRuntimeConfig       `json:"runtimeConfig,omitempty"`
	Integrations           map[string]map[string]any   `json:"integrations,omitempty"`
	Providers              []proSyncProviderConnection `json:"providers,omitempty"`
	ModelEndpoints         []proSyncModelEndpoint      `json:"modelEndpoints,omitempty"`
	Routing                *proSyncRouting             `json:"routing,omitempty"`
	Personas               []nativePersona             `json:"personas,omitempty"`
	WorldbookEntries       []nativeWorldbookEntry      `json:"worldbookEntries,omitempty"`
	PersonaRuntimeProfiles []personaRuntimeProfile     `json:"personaRuntimeProfiles,omitempty"`
	SharedWorldbooks       []sharedWorldbookRecord     `json:"sharedWorldbooks,omitempty"`
	VisualScenes           []visualSceneRecord         `json:"visualScenes,omitempty"`
	AppearanceLibraries    []proSyncAppearanceLibrary  `json:"appearanceLibraries,omitempty"`
	PersonaSamples         []nativePersonaSample       `json:"personaSamples,omitempty"`
	PersonaTraits          []nativePersonaTrait        `json:"personaTraits,omitempty"`
	PersonaMediaMeta       *proSyncPersonaMediaMeta    `json:"personaMediaMeta,omitempty"`
	MCPServers             []proSyncMCPServer          `json:"mcpServers,omitempty"`
	RequiredCredentialRefs []string                    `json:"requiredCredentialRefs,omitempty"`
}

type proSyncValidationResult struct {
	OK                    bool           `json:"ok"`
	Valid                 bool           `json:"valid"`
	ContractVersion       string         `json:"contractVersion"`
	TargetSchemaVersion   int            `json:"targetSchemaVersion"`
	SourceSchemaVersion   int            `json:"sourceSchemaVersion"`
	SecretFindings        []string       `json:"secretFindings"`
	ReadyCredentialRefs   []string       `json:"readyCredentialRefs"`
	MissingCredentialRefs []string       `json:"missingCredentialRefs"`
	Warnings              []string       `json:"warnings"`
	Summary               map[string]int `json:"summary"`
}

type proSyncImportRequest struct {
	Bundle                *proSyncBundle `json:"bundle,omitempty"`
	DryRun                bool           `json:"dryRun"`
	IncludeNodeTopology   *bool          `json:"includeNodeTopology,omitempty"`
	IncludeCompanion      *bool          `json:"includeCompanion,omitempty"`
	IncludeRuntimeConfig  *bool          `json:"includeRuntimeConfig,omitempty"`
	IncludeIntegrations   *bool          `json:"includeIntegrations,omitempty"`
	IncludeProviders      *bool          `json:"includeProviders,omitempty"`
	IncludeModelEndpoints *bool          `json:"includeModelEndpoints,omitempty"`
	IncludeRouting        *bool          `json:"includeRouting,omitempty"`
	IncludePersonas       *bool          `json:"includePersonas,omitempty"`
	IncludeMCPServers     *bool          `json:"includeMcpServers,omitempty"`
}

// isNodeLocalDockerURL identifies container-internal single-label HTTP hostnames
// (e.g. http://erdai-embedding:8080/v1, http://erdai-patch-sidecar:8092/v1)
// that are only resolvable inside one Docker network and must never poison other nodes.
func isNodeLocalDockerURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return false
	}
	if !strings.EqualFold(parsed.Scheme, "http") {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" || host == "localhost" || net.ParseIP(host) != nil {
		return false
	}
	return !strings.Contains(host, ".")
}

func looksLikeProSyncSecretValue(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	for _, prefix := range proSyncSecretPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func sanitizeProSyncValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			if k == "headers" || k == "env" || k == "environment" || k == "environmentOverrides" || k == "extraHeaders" {
				if _, isMap := v.(map[string]any); isMap {
					out[k] = map[string]any{}
					continue
				}
			}
			if proSyncSecretKeyPattern.MatchString(k) && !proSyncSafeKeySuffixPattern.MatchString(k) {
				continue
			}
			if strVal, ok := v.(string); ok && looksLikeProSyncSecretValue(strVal) {
				continue
			}
			out[k] = sanitizeProSyncValue(v)
		}
		return out
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			if strVal, ok := item.(string); ok && looksLikeProSyncSecretValue(strVal) {
				continue
			}
			out = append(out, sanitizeProSyncValue(item))
		}
		return out
	default:
		return value
	}
}

func scanProSyncSecrets(value any, path string, findings *[]string) {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for k := range typed {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := typed[k]
			childPath := path + "." + k
			if (k == "credentialRef" || k == "ttsCredentialRef" || k == "secretRef") && v != nil {
				if str, ok := v.(string); ok {
					trimmed := strings.TrimSpace(str)
					if trimmed != "" && !validRuntimeCredentialReference(trimmed) {
						*findings = append(*findings, childPath+" (non-env-ref credentialRef)")
					}
				}
			} else if k == "envHeaderRefs" {
				if refMap, ok := v.(map[string]any); ok {
					for hk, hv := range refMap {
						if str, ok := hv.(string); ok {
							trimmed := strings.TrimSpace(str)
							if trimmed != "" && !validRuntimeCredentialReference(trimmed) {
								*findings = append(*findings, childPath+"."+hk+" (non-env-ref envHeaderRef)")
							}
						}
					}
				}
				continue
			} else if proSyncSecretKeyPattern.MatchString(k) && !proSyncSafeKeySuffixPattern.MatchString(k) {
				switch inner := v.(type) {
				case string:
					if strings.TrimSpace(inner) != "" {
						*findings = append(*findings, childPath+" (secret-like key)")
					}
				case map[string]any:
					if len(inner) > 0 {
						*findings = append(*findings, childPath+" (non-empty secret-like map)")
					}
				}
			}
			scanProSyncSecrets(v, childPath, findings)
		}
	case []any:
		for idx, item := range typed {
			scanProSyncSecrets(item, fmt.Sprintf("%s[%d]", path, idx), findings)
		}
	case string:
		if looksLikeProSyncSecretValue(typed) {
			*findings = append(*findings, path+" (secret-like token prefix)")
		}
	}
}

func scanProSyncBundleSecrets(bundle any) []string {
	raw, err := json.Marshal(bundle)
	if err != nil {
		return []string{"$.marshal_error"}
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return []string{"$.unmarshal_error"}
	}
	findings := []string{}
	scanProSyncSecrets(generic, "$", &findings)
	return findings
}

func (a *AgentRuntime) handleProSync(w http.ResponseWriter, r *http.Request, path string) error {
	switch path {
	case "/api/v1/pro-sync/status":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		status, err := a.proSyncStatus()
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, status)
		return nil

	case "/api/v1/pro-sync/export":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		includeCompanion := r.URL.Query().Get("includeCompanion") != "0"
		includeConfig := r.URL.Query().Get("includeConfig") != "0"
		rawTopology := strings.TrimSpace(r.URL.Query().Get("includeNodeTopology"))
		includeNodeTopology := rawTopology == "1" || strings.EqualFold(rawTopology, "true")
		bundle, err := a.exportProSyncBundle(includeCompanion, includeConfig, includeNodeTopology)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, bundle)
		return nil

	case "/api/v1/pro-sync/validate":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		bundle, err := decodeProSyncBundleBody(r)
		if err != nil {
			return err
		}
		result := a.validateProSyncBundle(bundle)
		mgmtWriteData(w, http.StatusOK, result)
		return nil

	case "/api/v1/pro-sync/import":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		req, err := decodeProSyncImportRequest(r)
		if err != nil {
			return err
		}
		res, err := a.importProSyncBundle(r, req)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil

	default:
		return mgmtNotFound("route")
	}
}

func unwrapProSyncEnvelope(raw []byte) ([]byte, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope == nil {
		return nil, coreInvalid("invalid pro-sync JSON payload")
	}
	if _, hasContract := envelope["contractVersion"]; !hasContract {
		if inner, ok := envelope["data"]; ok && len(inner) > 0 {
			return inner, nil
		}
	}
	return raw, nil
}

func decodeProSyncBundleBody(r *http.Request) (proSyncBundle, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20+1))
	if err != nil {
		return proSyncBundle{}, coreInvalid("failed to read pro-sync payload")
	}
	if len(raw) > 8<<20 {
		return proSyncBundle{}, coreInvalid("pro-sync payload exceeds 8 MiB limit")
	}
	unwrapped, err := unwrapProSyncEnvelope(raw)
	if err != nil {
		return proSyncBundle{}, err
	}
	var bundle proSyncBundle
	if err := json.Unmarshal(unwrapped, &bundle); err != nil {
		return proSyncBundle{}, coreInvalid("invalid pro-sync bundle JSON: " + err.Error())
	}
	return bundle, nil
}

func decodeProSyncImportRequest(r *http.Request) (proSyncImportRequest, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20+1))
	if err != nil {
		return proSyncImportRequest{}, coreInvalid("failed to read pro-sync import payload")
	}
	if len(raw) > 8<<20 {
		return proSyncImportRequest{}, coreInvalid("pro-sync payload exceeds 8 MiB limit")
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope == nil {
		return proSyncImportRequest{}, coreInvalid("invalid pro-sync import JSON")
	}
	if _, hasBundle := envelope["bundle"]; hasBundle {
		var req proSyncImportRequest
		if err := json.Unmarshal(raw, &req); err != nil || req.Bundle == nil {
			return proSyncImportRequest{}, coreInvalid("invalid pro-sync import request")
		}
		return req, nil
	}
	unwrapped, err := unwrapProSyncEnvelope(raw)
	if err != nil {
		return proSyncImportRequest{}, err
	}
	var bundle proSyncBundle
	if err := json.Unmarshal(unwrapped, &bundle); err != nil {
		return proSyncImportRequest{}, coreInvalid("invalid pro-sync bundle JSON: " + err.Error())
	}
	return proSyncImportRequest{Bundle: &bundle}, nil
}

func (a *AgentRuntime) proSyncStatus() (map[string]any, error) {
	if a == nil || a.configStore == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	rdb := a.configStore.readOrPrimaryDB()
	tableCount := func(query string) int {
		if rdb == nil {
			return 0
		}
		var n int
		_ = rdb.QueryRow(query).Scan(&n)
		return n
	}
	var personasCnt, worldbookCnt, connCnt, epCnt, mcpCnt, skillsCnt int
	if rdb != nil {
		_ = rdb.QueryRow(`SELECT
			(SELECT COUNT(*) FROM personas),
			(SELECT COUNT(*) FROM worldbook_entries),
			(SELECT COUNT(*) FROM provider_connections),
			(SELECT COUNT(*) FROM model_endpoints),
			(SELECT COUNT(*) FROM mcp_servers),
			(SELECT COUNT(*) FROM skills)`).Scan(
			&personasCnt, &worldbookCnt, &connCnt, &epCnt, &mcpCnt, &skillsCnt,
		)
	}
	summary := map[string]int{
		"personas":             personasCnt,
		"worldbookEntries":     worldbookCnt,
		"providerConnections":  connCnt,
		"modelEndpoints":       epCnt,
		"mcpServers":           mcpCnt,
		"skills":               skillsCnt,
		"companionSessions":    tableCount("SELECT COUNT(*) FROM companion_sessions"),
		"relationshipMemories": tableCount("SELECT COUNT(*) FROM relationship_memories"),
		"customReplyStyles":    tableCount("SELECT COUNT(*) FROM custom_reply_styles"),
		"personaVoices":        tableCount("SELECT COUNT(*) FROM companion_persona_voices"),
	}
	creds, err := a.managedCredentials()
	if err != nil {
		return nil, err
	}
	mediaCheckURL := ""
	a.systemEnvMu.RLock()
	mediaCheckURL = strings.TrimSpace(a.systemEnv.MediaCheckURL)
	a.systemEnvMu.RUnlock()
	if mediaCheckURL == "" {
		mediaCheckURL = nisooEnv("MEDIA_CHECK_URL")
	}
	return map[string]any{
		"contractVersion": proSyncContractVersion,
		"edition":         resolveRuntimeEdition(),
		"deploymentMode":  resolveDeploymentMode(),
		"runtimeVersion":  nisooRuntimeVersion,
		"schemaVersion":   nativeCoreSchemaVersion,
		"capabilities":    proSyncCapabilities,
		"supportedDeploymentModes": []map[string]string{
			{"id": deploymentModeDesktopStandalone, "label": "单独桌面端", "description": "桌面端内嵌本地内核零配置运行，数据存在本机目录。"},
			{"id": deploymentModeServerStandalone, "label": "单独服务器", "description": "纯服务端 24h 运行，浏览器直连 WebUI 与分身通道。"},
			{"id": deploymentModeServerDesktopPRO, "label": "服务器 + 桌面端 PRO", "description": "远端 PRO 服务器 24h 运行，桌面端直连共享记忆并保留本地托盘/热键协同。"},
		},
		"summary":             summary,
		"credentialReadiness": creds,
		"sidecars": map[string]bool{
			"mediaCheckConfigured":   mediaCheckURL != "",
			"embeddingConfigured":    nisooEnv("LOCAL_SEMANTIC_KEY") != "",
			"patchSidecarConfigured": patchSidecarBaseURL() != "" && patchSidecarKey() != "",
		},
	}, nil
}

func (a *AgentRuntime) exportProSyncBundle(includeCompanion, includeConfig, includeNodeTopology bool) (proSyncBundle, error) {
	if a == nil || a.configStore == nil {
		return proSyncBundle{}, errors.New("configuration store is unavailable")
	}
	s := a.configStore
	rdb := s.readOrPrimaryDB()
	bundle := proSyncBundle{
		ContractVersion: proSyncContractVersion,
		ExportedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		Source: proSyncSourceMeta{
			Edition:        resolveRuntimeEdition(),
			DeploymentMode: resolveDeploymentMode(),
			RuntimeVersion: nisooRuntimeVersion,
			SchemaVersion:  nativeCoreSchemaVersion,
		},
	}
	requiredRefs := map[string]struct{}{}

	if includeCompanion {
		comp, err := s.exportCompanionBackup()
		if err != nil {
			return proSyncBundle{}, err
		}
		bundle.Companion = &comp
	}

	if includeConfig {
		cfg, err := s.runtimeConfig()
		if err != nil {
			return proSyncBundle{}, err
		}
		bundle.RuntimeConfig = &proSyncRuntimeConfig{
			ActivePersonaID:           cfg.ActivePersonaID,
			PersonaInjectionEnabled:   cfg.PersonaInjectionEnabled,
			KnowledgeInjectionEnabled: cfg.KnowledgeInjectionEnabled,
			WorldbookInjectionEnabled: cfg.WorldbookInjectionEnabled,
			ProtectedRules:            cfg.ProtectedRules,
			ReplyStyle:                cfg.ReplyStyle,
			MaxReplySentences:         cfg.MaxReplySentences,
			MaxReplyChars:             cfg.MaxReplyChars,
			AvoidRepetitiveOpeners:    cfg.AvoidRepetitiveOpeners,
			KnowledgeNamespace:        cfg.KnowledgeNamespace,
			LearningEnabled:           cfg.LearningEnabled,
			LearningTopics:            cfg.LearningTopics,
			LearningIntervalHours:     cfg.LearningIntervalHours,
		}

		// Integrations: brain-policy allowlist by default; node-local integration policies
		// only exported when includeNodeTopology is explicitly requested (TECH-DEBT D3).
		bundle.Integrations = map[string]map[string]any{}
		integRows, err := rdb.Query("SELECT id, config_json FROM integration_settings ORDER BY id")
		if err != nil {
			return proSyncBundle{}, err
		}
		for integRows.Next() {
			var id, raw string
			if integRows.Scan(&id, &raw) != nil {
				continue
			}
			if includeNodeTopology {
				if _, ok := proSyncSafeIntegrationSet[id]; !ok && !brainSyncAllowedIntegrationIDs[id] {
					continue
				}
			} else if !brainSyncAllowedIntegrationIDs[id] {
				continue
			}
			var parsed map[string]any
			if json.Unmarshal([]byte(raw), &parsed) != nil || parsed == nil {
				parsed = map[string]any{}
			}
			cleaned, _ := sanitizeProSyncValue(parsed).(map[string]any)
			for _, refKey := range []string{"credentialRef", "ttsCredentialRef"} {
				if ref, _ := cleaned[refKey].(string); validRuntimeCredentialReference(ref) {
					requiredRefs[strings.TrimSpace(ref)] = struct{}{}
				} else if ref != "" {
					delete(cleaned, refKey)
				}
			}
			bundle.Integrations[id] = cleaned
		}
		_ = integRows.Close()

		// Node-local execution topology (providers, endpoints, routing) excluded by default
		// per docs/BOUNDARIES.md §4; exported only when includeNodeTopology=true, with
		// Docker-internal single-label URLs stripped.
		if includeNodeTopology {
			provRows, err := rdb.Query("SELECT id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled FROM provider_connections ORDER BY id")
			if err != nil {
				return proSyncBundle{}, err
			}
			for provRows.Next() {
				var item proSyncProviderConnection
				var enabled int
				if provRows.Scan(&item.ID, &item.Provider, &item.Protocol, &item.APIBase, &item.CredentialRef, &item.PricingURL, &item.TimeoutSeconds, &enabled) != nil {
					continue
				}
				if isNodeLocalDockerURL(item.APIBase) {
					continue
				}
				item.Enabled = enabled == 1
				item.CredentialRef = strings.TrimSpace(item.CredentialRef)
				if validRuntimeCredentialReference(item.CredentialRef) {
					requiredRefs[item.CredentialRef] = struct{}{}
				} else {
					item.CredentialRef = ""
				}
				bundle.Providers = append(bundle.Providers, item)
			}
			_ = provRows.Close()

			// Model endpoints + connection mapping.
			connByEndpoint := map[string]string{}
			mapRows, mapErr := rdb.Query("SELECT endpoint_id, connection_id FROM model_endpoint_connections")
			if mapErr == nil {
				for mapRows.Next() {
					var epID, connID string
					if mapRows.Scan(&epID, &connID) == nil {
						connByEndpoint[epID] = connID
					}
				}
				_ = mapRows.Close()
			}
			epRows, err := rdb.Query(`SELECT id, provider, model, enabled, capabilities_json, input_cost_per_million,
				output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref
				FROM model_endpoints ORDER BY id`)
			if err != nil {
				return proSyncBundle{}, err
			}
			for epRows.Next() {
				var ep proSyncModelEndpoint
				var enabled int
				var capsRaw string
				if epRows.Scan(&ep.ID, &ep.Provider, &ep.Model, &enabled, &capsRaw, &ep.InputCostPerMillion,
					&ep.OutputCostPerMillion, &ep.QualityScore, &ep.Priority, &ep.MaxContextTokens, &ep.ExecutionKind, &ep.AdapterRef) != nil {
					continue
				}
				ep.Enabled = enabled == 1
				ep.ConnectionID = connByEndpoint[ep.ID]
				ep.Capabilities = decodeJSONStringList(capsRaw)
				bundle.ModelEndpoints = append(bundle.ModelEndpoints, ep)
			}
			_ = epRows.Close()

			// Routing control + lane locks.
			var mode string
			if rdb.QueryRow("SELECT mode FROM routing_control WHERE id = 1").Scan(&mode) == nil {
				routing := &proSyncRouting{Mode: mode, Locks: map[string]string{}}
				lockRows, lockErr := rdb.Query("SELECT lane, endpoint_id FROM routing_lane_locks ORDER BY lane")
				if lockErr == nil {
					for lockRows.Next() {
						var lane, epID string
						if lockRows.Scan(&lane, &epID) == nil {
							routing.Locks[lane] = epID
						}
					}
					_ = lockRows.Close()
				}
				bundle.Routing = routing
			}
		}

		// Personas, worldbook entries, runtime profiles, shared worldbooks, visual scenes, appearance libraries, samples, traits & media metadata (full tables, all namespaces).
		pRows, err := rdb.Query("SELECT " + nativePersonaColumns + " FROM personas ORDER BY namespace, updated_at DESC, id")
		if err != nil {
			return proSyncBundle{}, err
		}
		for pRows.Next() {
			pItem, scanErr := scanNativePersona(pRows)
			if scanErr != nil {
				_ = pRows.Close()
				return proSyncBundle{}, scanErr
			}
			bundle.Personas = append(bundle.Personas, pItem)
		}
		_ = pRows.Close()

		wbRows, wbErr := rdb.Query("SELECT " + nativeWorldbookColumns + " FROM worldbook_entries w ORDER BY w.persona_id, w.priority DESC, w.insertion_order, w.id")
		if wbErr == nil {
			for wbRows.Next() {
				wbItem, scanErr := scanNativeWorldbook(wbRows)
				if scanErr == nil {
					bundle.WorldbookEntries = append(bundle.WorldbookEntries, wbItem)
				}
			}
			_ = wbRows.Close()
		}

		if swbRows, swbErr := rdb.Query("SELECT id, namespace, name, description, enabled, priority, created_at, updated_at FROM worldbooks ORDER BY namespace, priority DESC, id"); swbErr == nil {
			for swbRows.Next() {
				var wb sharedWorldbookRecord
				var enabled int
				if swbRows.Scan(&wb.ID, &wb.Namespace, &wb.Name, &wb.Description, &enabled, &wb.Priority, &wb.CreatedAt, &wb.UpdatedAt) != nil {
					continue
				}
				wb.Enabled = enabled == 1
				wb.PersonaIDs = []string{}
				if entries, eErr := s.listSharedWorldbookEntriesByBook(wb.ID); eErr == nil {
					wb.Entries = entries
					wb.EntryCount = len(entries)
				}
				if linkRows, lErr := rdb.Query("SELECT persona_id FROM persona_worldbook_links WHERE worldbook_id = ? ORDER BY persona_id", wb.ID); lErr == nil {
					for linkRows.Next() {
						var pid string
						if linkRows.Scan(&pid) == nil && pid != "" {
							wb.PersonaIDs = append(wb.PersonaIDs, pid)
						}
					}
					_ = linkRows.Close()
				}
				bundle.SharedWorldbooks = append(bundle.SharedWorldbooks, wb)
			}
			_ = swbRows.Close()
		}

		if vsRows, vsErr := rdb.Query(`SELECT id, namespace, name, category, scene_prompt, lighting_hint, action_hint, camera_hint, mood_hint, tags_json, persona_ids_json, enabled, priority, created_at, updated_at FROM visual_scenes ORDER BY namespace, priority DESC, id`); vsErr == nil {
			for vsRows.Next() {
				var vs visualSceneRecord
				var tagsRaw, pidsRaw string
				var enabled int
				if vsRows.Scan(&vs.ID, &vs.Namespace, &vs.Name, &vs.Category, &vs.ScenePrompt, &vs.LightingHint, &vs.ActionHint, &vs.CameraHint, &vs.MoodHint, &tagsRaw, &pidsRaw, &enabled, &vs.Priority, &vs.CreatedAt, &vs.UpdatedAt) != nil {
					continue
				}
				vs.Tags = decodeJSONStringList(tagsRaw)
				vs.PersonaIDs = decodeJSONStringList(pidsRaw)
				vs.Enabled = enabled == 1
				bundle.VisualScenes = append(bundle.VisualScenes, vs)
			}
			_ = vsRows.Close()
		}

		if alRows, alErr := rdb.Query(`SELECT id, namespace, name, description, visual_description, COALESCE(facial_anchor, ''), COALESCE(daily_motif_anchor, ''), COALESCE(video_motion_anchor, ''), COALESCE(outfit_length, 'auto'), COALESCE(source_persona_id, ''), enabled, created_at, updated_at FROM appearance_libraries ORDER BY namespace, id`); alErr == nil {
			for alRows.Next() {
				var lib proSyncAppearanceLibrary
				var enabled int
				if alRows.Scan(&lib.ID, &lib.Namespace, &lib.Name, &lib.Description, &lib.VisualDescription, &lib.FacialAnchor, &lib.DailyMotifAnchor, &lib.VideoMotionAnchor, &lib.OutfitLength, &lib.SourcePersonaID, &enabled, &lib.CreatedAt, &lib.UpdatedAt) != nil {
					continue
				}
				lib.Enabled = enabled == 1
				if palRows, palErr := rdb.Query("SELECT persona_id FROM persona_appearance_libraries WHERE library_id = ? ORDER BY persona_id", lib.ID); palErr == nil {
					for palRows.Next() {
						var pid string
						if palRows.Scan(&pid) == nil && pid != "" {
							lib.PersonaIDs = append(lib.PersonaIDs, pid)
						}
					}
					_ = palRows.Close()
				}
				bundle.AppearanceLibraries = append(bundle.AppearanceLibraries, lib)
			}
			_ = alRows.Close()
		}

		if smRows, smErr := rdb.Query(`SELECT id, persona_id, scene_tags_json, relationship_stage, emotion, context, candidate_replies_json, forbidden_expressions_json, source, weight, enabled, created_at, updated_at FROM persona_samples ORDER BY persona_id, weight DESC, id`); smErr == nil {
			for smRows.Next() {
				var sm nativePersonaSample
				var tagsRaw, candRaw, forbRaw string
				var enabled int
				if smRows.Scan(&sm.ID, &sm.PersonaID, &tagsRaw, &sm.RelationshipStage, &sm.Emotion, &sm.Context, &candRaw, &forbRaw, &sm.Source, &sm.Weight, &enabled, &sm.CreatedAt, &sm.UpdatedAt) != nil {
					continue
				}
				sm.SceneTags = decodeJSONStringList(tagsRaw)
				sm.CandidateReplies = decodeJSONStringList(candRaw)
				sm.ForbiddenExpressions = decodeJSONStringList(forbRaw)
				sm.Enabled = enabled == 1
				bundle.PersonaSamples = append(bundle.PersonaSamples, sm)
			}
			_ = smRows.Close()
		}

		if trRows, trErr := rdb.Query(`SELECT id, persona_id, name, description, triggers_json, supports_json, conflicts_json, source, weight, enabled, created_at, updated_at FROM persona_traits ORDER BY persona_id, weight DESC, id`); trErr == nil {
			for trRows.Next() {
				var tr nativePersonaTrait
				var trigRaw, supRaw, confRaw string
				var enabled int
				if trRows.Scan(&tr.ID, &tr.PersonaID, &tr.Name, &tr.Description, &trigRaw, &supRaw, &confRaw, &tr.Source, &tr.Weight, &enabled, &tr.CreatedAt, &tr.UpdatedAt) != nil {
					continue
				}
				tr.Triggers = decodeJSONStringList(trigRaw)
				tr.Supports = decodeJSONStringList(supRaw)
				tr.Conflicts = decodeJSONStringList(confRaw)
				tr.Enabled = enabled == 1
				bundle.PersonaTraits = append(bundle.PersonaTraits, tr)
			}
			_ = trRows.Close()
		}

		mediaMeta := &proSyncPersonaMediaMeta{}
		if stRows, stErr := rdb.Query(`SELECT id, persona_id, emotion, label, tags_json, storage_name, mime_type, source, usage_count, enabled, created_at FROM persona_stickers ORDER BY persona_id, id`); stErr == nil {
			for stRows.Next() {
				var rec personaStickerRecord
				var tagsRaw string
				var enabled int
				if stRows.Scan(&rec.ID, &rec.PersonaID, &rec.Emotion, &rec.Label, &tagsRaw, &rec.StorageName, &rec.MimeType, &rec.Source, &rec.UsageCount, &enabled, &rec.CreatedAt) != nil {
					continue
				}
				rec.Tags = decodeJSONStringList(tagsRaw)
				rec.ContentURL = companionMediaContentURL(rec.StorageName)
				rec.Enabled = enabled == 1
				mediaMeta.Stickers = append(mediaMeta.Stickers, rec)
			}
			_ = stRows.Close()
		}
		if ppRows, ppErr := rdb.Query(`SELECT id, persona_id, title, scene, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at FROM persona_preset_photos ORDER BY persona_id, id`); ppErr == nil {
			for ppRows.Next() {
				var rec personaPresetPhotoRecord
				var trigRaw, tagsRaw string
				var enabled int
				if ppRows.Scan(&rec.ID, &rec.PersonaID, &rec.Title, &rec.Scene, &trigRaw, &tagsRaw, &rec.StorageName, &rec.MimeType, &rec.Caption, &rec.Source, &rec.UsageCount, &enabled, &rec.CreatedAt) != nil {
					continue
				}
				rec.Triggers = decodeJSONStringList(trigRaw)
				rec.Tags = decodeJSONStringList(tagsRaw)
				rec.ContentURL = companionMediaContentURL(rec.StorageName)
				rec.Enabled = enabled == 1
				mediaMeta.PresetPhotos = append(mediaMeta.PresetPhotos, rec)
			}
			_ = ppRows.Close()
		}
		if pvRows, pvErr := rdb.Query(`SELECT id, persona_id, title, scene, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at FROM persona_preset_videos ORDER BY persona_id, id`); pvErr == nil {
			for pvRows.Next() {
				var rec personaPresetVideoRecord
				var trigRaw, tagsRaw string
				var enabled int
				if pvRows.Scan(&rec.ID, &rec.PersonaID, &rec.Title, &rec.Scene, &trigRaw, &tagsRaw, &rec.StorageName, &rec.MimeType, &rec.Caption, &rec.Source, &rec.UsageCount, &enabled, &rec.CreatedAt) != nil {
					continue
				}
				rec.Triggers = decodeJSONStringList(trigRaw)
				rec.Tags = decodeJSONStringList(tagsRaw)
				rec.ContentURL = companionMediaContentURL(rec.StorageName)
				rec.Enabled = enabled == 1
				mediaMeta.PresetVideos = append(mediaMeta.PresetVideos, rec)
			}
			_ = pvRows.Close()
		}
		if len(mediaMeta.Stickers) > 0 || len(mediaMeta.PresetPhotos) > 0 || len(mediaMeta.PresetVideos) > 0 {
			bundle.PersonaMediaMeta = mediaMeta
		}
		profRows, profErr := rdb.Query("SELECT persona_id, profile_json, updated_at FROM persona_runtime_profiles ORDER BY persona_id")
		if profErr == nil {
			for profRows.Next() {
				var pid, raw, updatedAt string
				if profRows.Scan(&pid, &raw, &updatedAt) != nil {
					continue
				}
				var prof personaRuntimeProfile
				if json.Unmarshal([]byte(raw), &prof) == nil {
					prof.PersonaID = pid
					prof.UpdatedAt = updatedAt
					bundle.PersonaRuntimeProfiles = append(bundle.PersonaRuntimeProfiles, prof)
				}
			}
			_ = profRows.Close()
		}

		// MCP servers (node-local execution layer; exported only when includeNodeTopology=true,
		// stripping Docker-internal single-label URLs; never plaintext headers/env).
		if includeNodeTopology {
			mcpRows, err := rdb.Query("SELECT id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json FROM mcp_servers ORDER BY id")
			if err != nil {
				return proSyncBundle{}, err
			}
			for mcpRows.Next() {
				var srv proSyncMCPServer
				var argsRaw, cfgRaw string
				var enabled int
				if mcpRows.Scan(&srv.ID, &srv.Name, &srv.Transport, &srv.Endpoint, &srv.Command, &argsRaw, &srv.ToolPrefix, &enabled, &cfgRaw) != nil {
					continue
				}
				if isNodeLocalDockerURL(srv.Endpoint) {
					continue
				}
				srv.Enabled = enabled == 1
				srv.Args = decodeJSONStringList(argsRaw)
				var cfg struct {
					SecretRef          string            `json:"secretRef"`
					EnvHeaderRefs      map[string]string `json:"envHeaderRefs"`
					AllowedTools       []string          `json:"allowedTools"`
					AllowedAuthorities []string          `json:"allowedAuthorities"`
					ApprovalMode       string            `json:"approvalMode"`
					TimeoutSeconds     int               `json:"timeoutSeconds"`
				}
				if json.Unmarshal([]byte(cfgRaw), &cfg) == nil {
					if ref := strings.TrimSpace(cfg.SecretRef); validRuntimeCredentialReference(ref) {
						srv.SecretRef = ref
						requiredRefs[ref] = struct{}{}
					}
					if len(cfg.EnvHeaderRefs) > 0 {
						srv.EnvHeaderRefs = map[string]string{}
						for hk, hv := range cfg.EnvHeaderRefs {
							if ref := strings.TrimSpace(hv); validRuntimeCredentialReference(ref) {
								srv.EnvHeaderRefs[hk] = ref
								requiredRefs[ref] = struct{}{}
							}
						}
					}
					if len(cfg.AllowedTools) > 0 {
						srv.AllowedTools = cfg.AllowedTools
					}
					if len(cfg.AllowedAuthorities) > 0 {
						srv.AllowedAuthorities = cfg.AllowedAuthorities
					}
					srv.ApprovalMode = strings.TrimSpace(cfg.ApprovalMode)
					if cfg.TimeoutSeconds > 0 {
						srv.TimeoutSeconds = cfg.TimeoutSeconds
					}
				}
				bundle.MCPServers = append(bundle.MCPServers, srv)
			}
			_ = mcpRows.Close()
		}
	}

	refs := make([]string, 0, len(requiredRefs))
	for ref := range requiredRefs {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	bundle.RequiredCredentialRefs = refs

	if findings := scanProSyncBundleSecrets(bundle); len(findings) > 0 {
		return proSyncBundle{}, fmt.Errorf("pro-sync export aborted by Zero-Secret Guardrail at %s", strings.Join(findings, ", "))
	}
	return bundle, nil
}

func (a *AgentRuntime) validateProSyncBundle(bundle proSyncBundle) proSyncValidationResult {
	result := proSyncValidationResult{
		OK:                    true,
		Valid:                 true,
		ContractVersion:       strings.TrimSpace(bundle.ContractVersion),
		TargetSchemaVersion:   nativeCoreSchemaVersion,
		SourceSchemaVersion:   bundle.Source.SchemaVersion,
		SecretFindings:        scanProSyncBundleSecrets(bundle),
		ReadyCredentialRefs:   []string{},
		MissingCredentialRefs: []string{},
		Warnings:              []string{},
		Summary:               map[string]int{},
	}
	if len(result.SecretFindings) > 0 {
		result.Valid = false
	}
	if result.ContractVersion != proSyncContractVersion {
		result.Valid = false
		result.Warnings = append(result.Warnings, fmt.Sprintf("unsupported contractVersion %q (expected %q)", bundle.ContractVersion, proSyncContractVersion))
	}
	if bundle.Source.SchemaVersion > nativeCoreSchemaVersion {
		result.Valid = false
		result.Warnings = append(result.Warnings, fmt.Sprintf("source schemaVersion %d is newer than target %d", bundle.Source.SchemaVersion, nativeCoreSchemaVersion))
	}

	seenRefs := map[string]struct{}{}
	addRef := func(ref string) {
		ref = strings.TrimSpace(ref)
		if ref == "" || !validRuntimeCredentialReference(ref) {
			return
		}
		seenRefs[ref] = struct{}{}
	}
	for _, ref := range bundle.RequiredCredentialRefs {
		addRef(ref)
	}
	for _, p := range bundle.Providers {
		addRef(p.CredentialRef)
	}
	for _, m := range bundle.MCPServers {
		addRef(m.SecretRef)
		for _, hv := range m.EnvHeaderRefs {
			addRef(hv)
		}
	}
	for _, cfg := range bundle.Integrations {
		for _, key := range []string{"credentialRef", "ttsCredentialRef"} {
			if ref, ok := cfg[key].(string); ok {
				addRef(ref)
			}
		}
	}
	sortedRefs := make([]string, 0, len(seenRefs))
	for ref := range seenRefs {
		sortedRefs = append(sortedRefs, ref)
	}
	sort.Strings(sortedRefs)
	for _, ref := range sortedRefs {
		if strings.TrimSpace(getenv(ref)) != "" {
			result.ReadyCredentialRefs = append(result.ReadyCredentialRefs, ref)
		} else {
			result.MissingCredentialRefs = append(result.MissingCredentialRefs, ref)
		}
	}
	if len(result.MissingCredentialRefs) > 0 {
		result.Warnings = append(result.Warnings, "目标端尚有未配置的凭据环境变量（需在受管凭据或 .env 中补充后对应模型/通道才可用）")
	}

	result.Summary = map[string]int{
		"providers":              len(bundle.Providers),
		"modelEndpoints":         len(bundle.ModelEndpoints),
		"integrations":           len(bundle.Integrations),
		"personas":               len(bundle.Personas),
		"worldbookEntries":       len(bundle.WorldbookEntries),
		"personaRuntimeProfiles": len(bundle.PersonaRuntimeProfiles),
		"sharedWorldbooks":       len(bundle.SharedWorldbooks),
		"visualScenes":           len(bundle.VisualScenes),
		"appearanceLibraries":    len(bundle.AppearanceLibraries),
		"personaSamples":         len(bundle.PersonaSamples),
		"personaTraits":          len(bundle.PersonaTraits),
		"mcpServers":             len(bundle.MCPServers),
	}
	if bundle.PersonaMediaMeta != nil {
		result.Summary["personaMediaMeta"] = len(bundle.PersonaMediaMeta.Stickers) + len(bundle.PersonaMediaMeta.PresetPhotos) + len(bundle.PersonaMediaMeta.PresetVideos)
	}
	if bundle.Companion != nil {
		result.Summary["companionStyles"] = len(bundle.Companion.CustomReplyStyles)
		result.Summary["companionMemories"] = len(bundle.Companion.RelationshipMemories)
		result.Summary["companionVoices"] = len(bundle.Companion.PersonaVoices)
		result.Summary["companionSessions"] = len(bundle.Companion.Sessions)
	}
	return result
}

func boolFlagOrDefault(ptr *bool, fallback bool) bool {
	if ptr == nil {
		return fallback
	}
	return *ptr
}

func (a *AgentRuntime) importProSyncBundle(r *http.Request, req proSyncImportRequest) (map[string]any, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	if req.Bundle == nil {
		return nil, coreInvalid("pro-sync bundle is required")
	}
	validation := a.validateProSyncBundle(*req.Bundle)
	if !validation.Valid {
		detail := strings.Join(append(validation.SecretFindings, validation.Warnings...), "; ")
		return nil, coreInvalid("pro-sync bundle validation failed: " + detail)
	}
	if req.DryRun {
		return map[string]any{
			"ok":         true,
			"dryRun":     true,
			"validation": validation,
			"imported":   map[string]int{},
		}, nil
	}

	bundle := *req.Bundle
	imported := map[string]int{}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	s := a.configStore

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	includeTopologyDefault := boolFlagOrDefault(req.IncludeNodeTopology, false)

	if boolFlagOrDefault(req.IncludeProviders, includeTopologyDefault) {
		for _, p := range bundle.Providers {
			id := strings.TrimSpace(p.ID)
			provider := strings.TrimSpace(p.Provider)
			apiBase := strings.TrimSpace(p.APIBase)
			if id == "" || provider == "" || apiBase == "" || isNodeLocalDockerURL(apiBase) {
				continue
			}
			protocol := firstNonEmpty(strings.TrimSpace(p.Protocol), "openai_chat_completion")
			credRef := strings.TrimSpace(p.CredentialRef)
			if credRef != "" && !validRuntimeCredentialReference(credRef) {
				return nil, coreInvalid("invalid provider credentialRef: " + id)
			}
			timeoutSec := p.TimeoutSeconds
			if timeoutSec < 1 || timeoutSec > 600 {
				timeoutSec = 120
			}
			if _, err := tx.Exec(`
				INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					provider = excluded.provider,
					protocol = excluded.protocol,
					api_base = excluded.api_base,
					credential_ref = excluded.credential_ref,
					pricing_url = excluded.pricing_url,
					timeout_seconds = excluded.timeout_seconds,
					enabled = excluded.enabled,
					updated_at = excluded.updated_at
			`, id, provider, protocol, apiBase, credRef, strings.TrimSpace(p.PricingURL), timeoutSec, boolInt(p.Enabled), now, now); err != nil {
				return nil, err
			}
			imported["providers"]++
		}
	}

	if boolFlagOrDefault(req.IncludeModelEndpoints, includeTopologyDefault) {
		for _, ep := range bundle.ModelEndpoints {
			id := strings.TrimSpace(ep.ID)
			provider := strings.TrimSpace(ep.Provider)
			model := strings.TrimSpace(ep.Model)
			if id == "" || provider == "" || model == "" {
				continue
			}
			capsJSON, _ := json.Marshal(ep.Capabilities)
			execKind := firstNonEmpty(strings.TrimSpace(ep.ExecutionKind), "llm")
			if execKind != "llm" && execKind != "tool" && execKind != "media" {
				execKind = "llm"
			}
			quality := ep.QualityScore
			if quality < 0 || quality > 1 {
				quality = 0.5
			}
			if _, err := tx.Exec(`
				INSERT INTO model_endpoints (
					id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million,
					quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					provider = excluded.provider,
					model = excluded.model,
					enabled = excluded.enabled,
					capabilities_json = excluded.capabilities_json,
					input_cost_per_million = excluded.input_cost_per_million,
					output_cost_per_million = excluded.output_cost_per_million,
					quality_score = excluded.quality_score,
					priority = excluded.priority,
					max_context_tokens = excluded.max_context_tokens,
					execution_kind = excluded.execution_kind,
					adapter_ref = excluded.adapter_ref,
					updated_at = excluded.updated_at
			`, id, provider, model, boolInt(ep.Enabled), string(capsJSON), max(0.0, ep.InputCostPerMillion),
				max(0.0, ep.OutputCostPerMillion), quality, ep.Priority, max(0, ep.MaxContextTokens),
				execKind, strings.TrimSpace(ep.AdapterRef), now, now); err != nil {
				return nil, err
			}
			if connID := strings.TrimSpace(ep.ConnectionID); connID != "" {
				var exists int
				if tx.QueryRow("SELECT COUNT(*) FROM provider_connections WHERE id = ?", connID).Scan(&exists) == nil && exists > 0 {
					if _, err := tx.Exec(`
						INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
						VALUES (?, ?, ?)
						ON CONFLICT(endpoint_id) DO UPDATE SET connection_id = excluded.connection_id, updated_at = excluded.updated_at
					`, id, connID, now); err != nil {
						return nil, err
					}
				}
			}
			imported["modelEndpoints"]++
		}
	}

	if boolFlagOrDefault(req.IncludeRouting, includeTopologyDefault) && bundle.Routing != nil {
		mode := strings.ToLower(strings.TrimSpace(bundle.Routing.Mode))
		if mode == "auto" || mode == "manual" {
			if _, err := tx.Exec("UPDATE routing_control SET mode = ?, updated_at = ? WHERE id = 1", mode, now); err != nil {
				return nil, err
			}
			imported["routingControl"] = 1
		}
		for lane, epID := range bundle.Routing.Locks {
			lane = strings.TrimSpace(lane)
			epID = strings.TrimSpace(epID)
			if lane == "" || epID == "" {
				continue
			}
			var exists int
			if tx.QueryRow("SELECT COUNT(*) FROM model_endpoints WHERE id = ?", epID).Scan(&exists) == nil && exists > 0 {
				if _, err := tx.Exec(`
					INSERT INTO routing_lane_locks (lane, endpoint_id, updated_at) VALUES (?, ?, ?)
					ON CONFLICT(lane) DO UPDATE SET endpoint_id = excluded.endpoint_id, updated_at = excluded.updated_at
				`, lane, epID, now); err != nil {
					return nil, err
				}
				imported["routingLocks"]++
			}
		}
		if imported["routingControl"] > 0 || imported["routingLocks"] > 0 {
			if _, err := tx.Exec("DELETE FROM routing_undo"); err != nil {
				return nil, err
			}
		}
	}

	if boolFlagOrDefault(req.IncludePersonas, true) {
		for _, p := range bundle.Personas {
			id := strings.TrimSpace(p.ID)
			name := strings.TrimSpace(p.Name)
			if id == "" || name == "" {
				continue
			}
			ns := firstNonEmpty(strings.TrimSpace(p.Namespace), "default")
			altJSON, _ := json.Marshal(p.AlternateGreetings)
			tagsJSON, _ := json.Marshal(p.Tags)
			createdAt := firstNonEmpty(strings.TrimSpace(p.CreatedAt), now)
			if _, err := tx.Exec(`
				INSERT INTO personas (
					id, namespace, name, description, personality, scenario, first_message, system_prompt,
					post_history_instructions, message_example, alternate_greetings_json, tags_json, creator,
					character_version, source_format, source_version, avatar_data_uri, visual_description, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					name = excluded.name,
					description = excluded.description,
					personality = excluded.personality,
					scenario = excluded.scenario,
					first_message = excluded.first_message,
					system_prompt = excluded.system_prompt,
					post_history_instructions = excluded.post_history_instructions,
					message_example = excluded.message_example,
					alternate_greetings_json = excluded.alternate_greetings_json,
					tags_json = excluded.tags_json,
					creator = excluded.creator,
					character_version = excluded.character_version,
					source_format = excluded.source_format,
					source_version = excluded.source_version,
					avatar_data_uri = excluded.avatar_data_uri,
					visual_description = excluded.visual_description,
					updated_at = excluded.updated_at
			`, id, ns, name, p.Description, p.Personality, p.Scenario, p.FirstMessage, p.SystemPrompt,
				p.PostHistoryInstructions, p.MessageExample, string(altJSON), string(tagsJSON), p.Creator,
				p.CharacterVersion, firstNonEmpty(strings.TrimSpace(p.SourceFormat), "native"), p.SourceVersion,
				p.AvatarDataURI, p.VisualDescription, createdAt, now); err != nil {
				return nil, err
			}
			imported["personas"]++
		}
		for _, wb := range bundle.WorldbookEntries {
			id := strings.TrimSpace(wb.ID)
			pid := strings.TrimSpace(wb.PersonaID)
			if id == "" || pid == "" || strings.TrimSpace(wb.Content) == "" {
				continue
			}
			var personaExists int
			if tx.QueryRow("SELECT COUNT(*) FROM personas WHERE id = ?", pid).Scan(&personaExists) != nil || personaExists == 0 {
				continue
			}
			keysJSON, _ := json.Marshal(wb.Keys)
			secJSON, _ := json.Marshal(wb.SecondaryKeys)
			createdAt := firstNonEmpty(strings.TrimSpace(wb.CreatedAt), now)
			if _, err := tx.Exec(`
				INSERT INTO worldbook_entries (
					id, persona_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective,
					selective_logic, priority, position, insertion_order, scan_depth, token_budget, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					keys_json = excluded.keys_json,
					secondary_keys_json = excluded.secondary_keys_json,
					comment = excluded.comment,
					content = excluded.content,
					enabled = excluded.enabled,
					constant = excluded.constant,
					selective = excluded.selective,
					selective_logic = excluded.selective_logic,
					priority = excluded.priority,
					position = excluded.position,
					insertion_order = excluded.insertion_order,
					scan_depth = excluded.scan_depth,
					token_budget = excluded.token_budget,
					updated_at = excluded.updated_at
			`, id, pid, string(keysJSON), string(secJSON), wb.Comment, wb.Content, boolInt(wb.Enabled),
				boolInt(wb.Constant), boolInt(wb.Selective), normalizeSelectiveLogic(wb.SelectiveLogic),
				wb.Priority, firstNonEmpty(strings.TrimSpace(wb.Position), "before_char"), wb.InsertionOrder,
				wb.ScanDepth, wb.TokenBudget, createdAt, now); err != nil {
				return nil, err
			}
			imported["worldbookEntries"]++
		}
		for _, prof := range bundle.PersonaRuntimeProfiles {
			pid := strings.TrimSpace(prof.PersonaID)
			if pid == "" {
				continue
			}
			var personaExists int
			if tx.QueryRow("SELECT COUNT(*) FROM personas WHERE id = ?", pid).Scan(&personaExists) != nil || personaExists == 0 {
				continue
			}
			prof.UpdatedAt = now
			raw, _ := json.Marshal(prof)
			if _, err := tx.Exec(`
				INSERT INTO persona_runtime_profiles (persona_id, profile_json, updated_at)
				VALUES (?, ?, ?)
				ON CONFLICT(persona_id) DO UPDATE SET profile_json = excluded.profile_json, updated_at = excluded.updated_at
			`, pid, string(raw), now); err != nil {
				return nil, err
			}
			imported["personaRuntimeProfiles"]++
		}
		for _, wb := range bundle.SharedWorldbooks {
			wbID := strings.TrimSpace(wb.ID)
			wbName := strings.TrimSpace(wb.Name)
			if wbID == "" || wbName == "" {
				continue
			}
			wbNS := firstNonEmpty(strings.TrimSpace(wb.Namespace), "default")
			createdAt := firstNonEmpty(strings.TrimSpace(wb.CreatedAt), now)
			if _, err := tx.Exec(`
				INSERT INTO worldbooks (id, namespace, name, description, enabled, priority, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					namespace = excluded.namespace,
					name = excluded.name,
					description = excluded.description,
					enabled = excluded.enabled,
					priority = excluded.priority,
					updated_at = excluded.updated_at
			`, wbID, wbNS, wbName, wb.Description, boolInt(wb.Enabled), wb.Priority, createdAt, now); err != nil {
				return nil, err
			}
			for _, entry := range wb.Entries {
				eid := strings.TrimSpace(entry.ID)
				if eid == "" || strings.TrimSpace(entry.Content) == "" {
					continue
				}
				keysJSON, _ := json.Marshal(entry.Keys)
				secJSON, _ := json.Marshal(entry.SecondaryKeys)
				eCreated := firstNonEmpty(strings.TrimSpace(entry.CreatedAt), now)
				if _, err := tx.Exec(`
					INSERT INTO worldbook_book_entries (
						id, book_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective,
						selective_logic, priority, position, insertion_order, scan_depth, token_budget, created_at, updated_at
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(id) DO UPDATE SET
						book_id = excluded.book_id,
						keys_json = excluded.keys_json,
						secondary_keys_json = excluded.secondary_keys_json,
						comment = excluded.comment,
						content = excluded.content,
						enabled = excluded.enabled,
						constant = excluded.constant,
						selective = excluded.selective,
						selective_logic = excluded.selective_logic,
						priority = excluded.priority,
						position = excluded.position,
						insertion_order = excluded.insertion_order,
						scan_depth = excluded.scan_depth,
						token_budget = excluded.token_budget,
						updated_at = excluded.updated_at
				`, eid, wbID, string(keysJSON), string(secJSON), entry.Comment, entry.Content, boolInt(entry.Enabled),
					boolInt(entry.Constant), boolInt(entry.Selective), normalizeSelectiveLogic(entry.SelectiveLogic),
					entry.Priority, firstNonEmpty(strings.TrimSpace(entry.Position), "after_char"), entry.InsertionOrder,
					entry.ScanDepth, entry.TokenBudget, eCreated, now); err != nil {
					return nil, err
				}
			}
			for _, pid := range wb.PersonaIDs {
				pid = strings.TrimSpace(pid)
				if pid == "" {
					continue
				}
				var personaExists int
				if tx.QueryRow("SELECT COUNT(*) FROM personas WHERE id = ?", pid).Scan(&personaExists) != nil || personaExists == 0 {
					continue
				}
				if _, err := tx.Exec(`
					INSERT INTO persona_worldbook_links (persona_id, worldbook_id, updated_at)
					VALUES (?, ?, ?)
					ON CONFLICT(persona_id, worldbook_id) DO UPDATE SET updated_at = excluded.updated_at
				`, pid, wbID, now); err != nil {
					return nil, err
				}
			}
			imported["sharedWorldbooks"]++
		}
		for _, vs := range bundle.VisualScenes {
			id := strings.TrimSpace(vs.ID)
			name := strings.TrimSpace(vs.Name)
			if id == "" || name == "" || strings.TrimSpace(vs.ScenePrompt) == "" {
				continue
			}
			ns := firstNonEmpty(strings.TrimSpace(vs.Namespace), "default")
			cat := strings.ToLower(strings.TrimSpace(vs.Category))
			if cat != "solo" && cat != "ensemble" && cat != "both" {
				cat = "both"
			}
			tagsJSON, _ := json.Marshal(vs.Tags)
			pidsJSON, _ := json.Marshal(vs.PersonaIDs)
			createdAt := firstNonEmpty(strings.TrimSpace(vs.CreatedAt), now)
			if _, err := tx.Exec(`
				INSERT INTO visual_scenes (
					id, namespace, name, category, scene_prompt, lighting_hint, action_hint, camera_hint, mood_hint,
					tags_json, persona_ids_json, enabled, priority, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					namespace = excluded.namespace,
					name = excluded.name,
					category = excluded.category,
					scene_prompt = excluded.scene_prompt,
					lighting_hint = excluded.lighting_hint,
					action_hint = excluded.action_hint,
					camera_hint = excluded.camera_hint,
					mood_hint = excluded.mood_hint,
					tags_json = excluded.tags_json,
					persona_ids_json = excluded.persona_ids_json,
					enabled = excluded.enabled,
					priority = excluded.priority,
					updated_at = excluded.updated_at
			`, id, ns, name, cat, vs.ScenePrompt, vs.LightingHint, vs.ActionHint, vs.CameraHint, vs.MoodHint,
				string(tagsJSON), string(pidsJSON), boolInt(vs.Enabled), vs.Priority, createdAt, now); err != nil {
				return nil, err
			}
			imported["visualScenes"]++
		}
		for _, lib := range bundle.AppearanceLibraries {
			id := strings.TrimSpace(lib.ID)
			name := strings.TrimSpace(lib.Name)
			if id == "" || name == "" {
				continue
			}
			ns := firstNonEmpty(strings.TrimSpace(lib.Namespace), "default")
			var existingID string
			if tx.QueryRow("SELECT id FROM appearance_libraries WHERE namespace = ? AND name = ?", ns, name).Scan(&existingID) == nil && existingID != "" {
				id = existingID
			}
			var srcPID any
			if sp := strings.TrimSpace(lib.SourcePersonaID); sp != "" {
				var exists int
				if tx.QueryRow("SELECT COUNT(*) FROM personas WHERE id = ?", sp).Scan(&exists) == nil && exists > 0 {
					srcPID = sp
				}
			}
			outfit := strings.ToLower(strings.TrimSpace(lib.OutfitLength))
			if outfit != "auto" && outfit != "short" && outfit != "long" {
				outfit = "auto"
			}
			createdAt := firstNonEmpty(strings.TrimSpace(lib.CreatedAt), now)
			if _, err := tx.Exec(`
				INSERT INTO appearance_libraries (
					id, namespace, name, description, visual_description, facial_anchor, daily_motif_anchor, video_motion_anchor,
					source_persona_id, enabled, created_at, updated_at, outfit_length
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					description = excluded.description,
					visual_description = excluded.visual_description,
					facial_anchor = excluded.facial_anchor,
					daily_motif_anchor = excluded.daily_motif_anchor,
					video_motion_anchor = excluded.video_motion_anchor,
					source_persona_id = COALESCE(excluded.source_persona_id, appearance_libraries.source_persona_id),
					enabled = excluded.enabled,
					outfit_length = excluded.outfit_length,
					updated_at = excluded.updated_at
			`, id, ns, name, lib.Description, lib.VisualDescription, lib.FacialAnchor, lib.DailyMotifAnchor, lib.VideoMotionAnchor,
				srcPID, boolInt(lib.Enabled), createdAt, now, outfit); err != nil {
				return nil, err
			}
			for _, pid := range lib.PersonaIDs {
				pid = strings.TrimSpace(pid)
				if pid == "" {
					continue
				}
				var personaExists int
				if tx.QueryRow("SELECT COUNT(*) FROM personas WHERE id = ?", pid).Scan(&personaExists) != nil || personaExists == 0 {
					continue
				}
				if _, err := tx.Exec(`
					INSERT INTO persona_appearance_libraries (persona_id, library_id, updated_at)
					VALUES (?, ?, ?)
					ON CONFLICT(persona_id) DO UPDATE SET library_id = excluded.library_id, updated_at = excluded.updated_at
				`, pid, id, now); err != nil {
					return nil, err
				}
			}
			imported["appearanceLibraries"]++
		}
		for _, sm := range bundle.PersonaSamples {
			id := strings.TrimSpace(sm.ID)
			pid := strings.TrimSpace(sm.PersonaID)
			if id == "" || pid == "" {
				continue
			}
			var personaExists int
			if tx.QueryRow("SELECT COUNT(*) FROM personas WHERE id = ?", pid).Scan(&personaExists) != nil || personaExists == 0 {
				continue
			}
			tagsJSON, _ := json.Marshal(sm.SceneTags)
			candJSON, _ := json.Marshal(sm.CandidateReplies)
			forbJSON, _ := json.Marshal(sm.ForbiddenExpressions)
			createdAt := firstNonEmpty(strings.TrimSpace(sm.CreatedAt), now)
			if _, err := tx.Exec(`
				INSERT INTO persona_samples (
					id, persona_id, scene_tags_json, relationship_stage, emotion, context,
					candidate_replies_json, forbidden_expressions_json, source, weight, enabled, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					scene_tags_json = excluded.scene_tags_json,
					relationship_stage = excluded.relationship_stage,
					emotion = excluded.emotion,
					context = excluded.context,
					candidate_replies_json = excluded.candidate_replies_json,
					forbidden_expressions_json = excluded.forbidden_expressions_json,
					source = excluded.source,
					weight = excluded.weight,
					enabled = excluded.enabled,
					updated_at = excluded.updated_at
			`, id, pid, string(tagsJSON), sm.RelationshipStage, sm.Emotion, sm.Context,
				string(candJSON), string(forbJSON), sm.Source, sm.Weight, boolInt(sm.Enabled), createdAt, now); err != nil {
				return nil, err
			}
			imported["personaSamples"]++
		}
		for _, tr := range bundle.PersonaTraits {
			id := strings.TrimSpace(tr.ID)
			pid := strings.TrimSpace(tr.PersonaID)
			if id == "" || pid == "" || strings.TrimSpace(tr.Name) == "" {
				continue
			}
			var personaExists int
			if tx.QueryRow("SELECT COUNT(*) FROM personas WHERE id = ?", pid).Scan(&personaExists) != nil || personaExists == 0 {
				continue
			}
			trigJSON, _ := json.Marshal(tr.Triggers)
			supJSON, _ := json.Marshal(tr.Supports)
			confJSON, _ := json.Marshal(tr.Conflicts)
			createdAt := firstNonEmpty(strings.TrimSpace(tr.CreatedAt), now)
			if _, err := tx.Exec(`
				INSERT INTO persona_traits (
					id, persona_id, name, description, triggers_json, supports_json, conflicts_json,
					source, weight, enabled, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					name = excluded.name,
					description = excluded.description,
					triggers_json = excluded.triggers_json,
					supports_json = excluded.supports_json,
					conflicts_json = excluded.conflicts_json,
					source = excluded.source,
					weight = excluded.weight,
					enabled = excluded.enabled,
					updated_at = excluded.updated_at
			`, id, pid, tr.Name, tr.Description, string(trigJSON), string(supJSON), string(confJSON),
				tr.Source, tr.Weight, boolInt(tr.Enabled), createdAt, now); err != nil {
				return nil, err
			}
			imported["personaTraits"]++
		}
		if bundle.PersonaMediaMeta != nil {
			var hasStickers int
			if tx.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='persona_stickers'").Scan(&hasStickers) == nil && hasStickers > 0 {
				for _, rec := range bundle.PersonaMediaMeta.Stickers {
					if strings.TrimSpace(rec.ID) == "" || strings.TrimSpace(rec.StorageName) == "" {
						continue
					}
					tagsJSON, _ := json.Marshal(rec.Tags)
					if _, err := tx.Exec(`
						INSERT INTO persona_stickers (id, persona_id, emotion, label, tags_json, storage_name, mime_type, source, usage_count, enabled, created_at)
						VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
						ON CONFLICT(id) DO UPDATE SET
							persona_id = excluded.persona_id,
							emotion = excluded.emotion,
							label = excluded.label,
							tags_json = excluded.tags_json,
							storage_name = excluded.storage_name,
							mime_type = excluded.mime_type,
							source = excluded.source,
							enabled = excluded.enabled
					`, rec.ID, firstNonEmpty(strings.TrimSpace(rec.PersonaID), "*"), firstNonEmpty(strings.TrimSpace(rec.Emotion), "happy"),
						rec.Label, string(tagsJSON), rec.StorageName, firstNonEmpty(strings.TrimSpace(rec.MimeType), "image/png"),
						firstNonEmpty(strings.TrimSpace(rec.Source), "curated"), rec.UsageCount, boolInt(rec.Enabled),
						firstNonEmpty(strings.TrimSpace(rec.CreatedAt), now)); err != nil {
						return nil, err
					}
					imported["personaStickers"]++
				}
			}
			var hasPhotos int
			if tx.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='persona_preset_photos'").Scan(&hasPhotos) == nil && hasPhotos > 0 {
				for _, rec := range bundle.PersonaMediaMeta.PresetPhotos {
					if strings.TrimSpace(rec.ID) == "" || strings.TrimSpace(rec.StorageName) == "" {
						continue
					}
					trigJSON, _ := json.Marshal(rec.Triggers)
					tagsJSON, _ := json.Marshal(rec.Tags)
					if _, err := tx.Exec(`
						INSERT INTO persona_preset_photos (id, persona_id, title, scene, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at)
						VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
						ON CONFLICT(id) DO UPDATE SET
							persona_id = excluded.persona_id,
							title = excluded.title,
							scene = excluded.scene,
							triggers_json = excluded.triggers_json,
							tags_json = excluded.tags_json,
							storage_name = excluded.storage_name,
							mime_type = excluded.mime_type,
							caption = excluded.caption,
							source = excluded.source,
							enabled = excluded.enabled
					`, rec.ID, firstNonEmpty(strings.TrimSpace(rec.PersonaID), "*"), rec.Title, firstNonEmpty(strings.TrimSpace(rec.Scene), "portrait"),
						string(trigJSON), string(tagsJSON), rec.StorageName, firstNonEmpty(strings.TrimSpace(rec.MimeType), "image/jpeg"),
						rec.Caption, firstNonEmpty(strings.TrimSpace(rec.Source), "curated"), rec.UsageCount, boolInt(rec.Enabled),
						firstNonEmpty(strings.TrimSpace(rec.CreatedAt), now)); err != nil {
						return nil, err
					}
					imported["personaPresetPhotos"]++
				}
			}
			var hasVideos int
			if tx.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='persona_preset_videos'").Scan(&hasVideos) == nil && hasVideos > 0 {
				for _, rec := range bundle.PersonaMediaMeta.PresetVideos {
					if strings.TrimSpace(rec.ID) == "" || strings.TrimSpace(rec.StorageName) == "" {
						continue
					}
					trigJSON, _ := json.Marshal(rec.Triggers)
					tagsJSON, _ := json.Marshal(rec.Tags)
					if _, err := tx.Exec(`
						INSERT INTO persona_preset_videos (id, persona_id, title, scene, triggers_json, tags_json, storage_name, mime_type, caption, source, usage_count, enabled, created_at)
						VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
						ON CONFLICT(id) DO UPDATE SET
							persona_id = excluded.persona_id,
							title = excluded.title,
							scene = excluded.scene,
							triggers_json = excluded.triggers_json,
							tags_json = excluded.tags_json,
							storage_name = excluded.storage_name,
							mime_type = excluded.mime_type,
							caption = excluded.caption,
							source = excluded.source,
							enabled = excluded.enabled
					`, rec.ID, firstNonEmpty(strings.TrimSpace(rec.PersonaID), "*"), rec.Title, firstNonEmpty(strings.TrimSpace(rec.Scene), "showcase"),
						string(trigJSON), string(tagsJSON), rec.StorageName, firstNonEmpty(strings.TrimSpace(rec.MimeType), "video/mp4"),
						rec.Caption, firstNonEmpty(strings.TrimSpace(rec.Source), "curated"), rec.UsageCount, boolInt(rec.Enabled),
						firstNonEmpty(strings.TrimSpace(rec.CreatedAt), now)); err != nil {
						return nil, err
					}
					imported["personaPresetVideos"]++
				}
			}
		}
	}

	systemEnvUpdated := false
	if boolFlagOrDefault(req.IncludeIntegrations, true) {
		for id, cfg := range bundle.Integrations {
			if cfg == nil {
				continue
			}
			if includeTopologyDefault {
				if _, ok := proSyncSafeIntegrationSet[id]; !ok && !brainSyncAllowedIntegrationIDs[id] {
					continue
				}
			} else if !brainSyncAllowedIntegrationIDs[id] {
				continue
			}
			cleaned, _ := sanitizeProSyncValue(cfg).(map[string]any)
			if id == "system_env_policy" {
				validated := make(map[string]any, len(cleaned))
				for field, val := range cleaned {
					norm, vErr := validateSystemEnvPolicyField(field, val)
					if vErr != nil {
						return nil, vErr
					}
					validated[field] = norm
				}
				cleaned = validated
				systemEnvUpdated = true
			}
			raw, _ := json.Marshal(cleaned)
			if _, err := tx.Exec(`
				INSERT INTO integration_settings (id, config_json, updated_at) VALUES (?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET config_json = excluded.config_json, updated_at = excluded.updated_at
			`, id, string(raw), now); err != nil {
				return nil, err
			}
			imported["integrations"]++
		}
	}

	if boolFlagOrDefault(req.IncludeRuntimeConfig, true) && bundle.RuntimeConfig != nil {
		rc := bundle.RuntimeConfig
		var activeID any
		if rc.ActivePersonaID != nil && strings.TrimSpace(*rc.ActivePersonaID) != "" {
			pid := strings.TrimSpace(*rc.ActivePersonaID)
			var exists int
			if tx.QueryRow("SELECT COUNT(*) FROM personas WHERE id = ?", pid).Scan(&exists) == nil && exists > 0 {
				activeID = pid
			}
		}
		sentences := clampIntRange(rc.MaxReplySentences, 1, 6, 2)
		chars := clampIntRange(rc.MaxReplyChars, 20, 1000, 40)
		ns := firstNonEmpty(strings.TrimSpace(rc.KnowledgeNamespace), "default")
		topicsJSON, _ := json.Marshal(rc.LearningTopics)
		if rc.LearningTopics == nil {
			topicsJSON = []byte("[]")
		}
		learningInterval := clampIntRange(rc.LearningIntervalHours, 6, 168, 24)
		if activeID != nil {
			if _, err := tx.Exec(`
				UPDATE runtime_config SET
					active_persona_id = ?, persona_injection_enabled = ?, knowledge_injection_enabled = ?,
					worldbook_injection_enabled = ?, protected_rules = ?, reply_style = ?,
					max_reply_sentences = ?, max_reply_chars = ?, avoid_repetitive_openers = ?,
					knowledge_namespace = ?, learning_enabled = ?, learning_topics_json = ?,
					learning_interval_hours = ?, updated_at = ?
				WHERE id = 1
			`, activeID, boolInt(rc.PersonaInjectionEnabled), boolInt(rc.KnowledgeInjectionEnabled),
				boolInt(rc.WorldbookInjectionEnabled), rc.ProtectedRules, rc.ReplyStyle,
				sentences, chars, boolInt(rc.AvoidRepetitiveOpeners), ns, boolInt(rc.LearningEnabled), string(topicsJSON), learningInterval, now); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.Exec(`
				UPDATE runtime_config SET
					persona_injection_enabled = ?, knowledge_injection_enabled = ?,
					worldbook_injection_enabled = ?, protected_rules = ?, reply_style = ?,
					max_reply_sentences = ?, max_reply_chars = ?, avoid_repetitive_openers = ?,
					knowledge_namespace = ?, learning_enabled = ?, learning_topics_json = ?,
					learning_interval_hours = ?, updated_at = ?
				WHERE id = 1
			`, boolInt(rc.PersonaInjectionEnabled), boolInt(rc.KnowledgeInjectionEnabled),
				boolInt(rc.WorldbookInjectionEnabled), rc.ProtectedRules, rc.ReplyStyle,
				sentences, chars, boolInt(rc.AvoidRepetitiveOpeners), ns, boolInt(rc.LearningEnabled), string(topicsJSON), learningInterval, now); err != nil {
				return nil, err
			}
		}
		imported["runtimeConfig"] = 1
	}

	if boolFlagOrDefault(req.IncludeMCPServers, includeTopologyDefault) {
		for _, srv := range bundle.MCPServers {
			id := strings.TrimSpace(srv.ID)
			name := strings.TrimSpace(srv.Name)
			transport := strings.ToLower(strings.TrimSpace(srv.Transport))
			if id == "" || name == "" || transport == "" || isNodeLocalDockerURL(srv.Endpoint) {
				continue
			}
			var existingMCPID string
			if tx.QueryRow("SELECT id FROM mcp_servers WHERE name = ?", name).Scan(&existingMCPID) == nil && existingMCPID != "" {
				id = existingMCPID
			}
			argsJSON, _ := json.Marshal(srv.Args)
			cfgMap := map[string]any{}
			if ref := strings.TrimSpace(srv.SecretRef); ref != "" {
				if !validRuntimeCredentialReference(ref) {
					return nil, coreInvalid("invalid mcp secretRef for " + id)
				}
				cfgMap["secretRef"] = ref
			}
			if len(srv.EnvHeaderRefs) > 0 {
				refs := map[string]string{}
				for hk, hv := range srv.EnvHeaderRefs {
					ref := strings.TrimSpace(hv)
					if ref != "" {
						if !validRuntimeCredentialReference(ref) {
							return nil, coreInvalid("invalid mcp envHeaderRef for " + id)
						}
						refs[hk] = ref
					}
				}
				cfgMap["envHeaderRefs"] = refs
			}
			if len(srv.AllowedTools) > 0 {
				cfgMap["allowedTools"] = srv.AllowedTools
			}
			if len(srv.AllowedAuthorities) > 0 {
				cfgMap["allowedAuthorities"] = srv.AllowedAuthorities
			}
			if mode := strings.TrimSpace(srv.ApprovalMode); mode != "" {
				cfgMap["approvalMode"] = mode
			}
			if srv.TimeoutSeconds > 0 {
				cfgMap["timeoutSeconds"] = srv.TimeoutSeconds
			}
			cfgJSON, _ := json.Marshal(cfgMap)
			if _, err := tx.Exec(`
				INSERT INTO mcp_servers (id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					name = excluded.name,
					transport = excluded.transport,
					endpoint = excluded.endpoint,
					command = excluded.command,
					args_json = excluded.args_json,
					tool_prefix = excluded.tool_prefix,
					enabled = excluded.enabled,
					config_json = excluded.config_json,
					updated_at = excluded.updated_at
			`, id, name, transport, strings.TrimSpace(srv.Endpoint), strings.TrimSpace(srv.Command),
				string(argsJSON), strings.TrimSpace(srv.ToolPrefix), boolInt(srv.Enabled), string(cfgJSON), now, now); err != nil {
				return nil, err
			}
			imported["mcpServers"]++
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	if boolFlagOrDefault(req.IncludeCompanion, true) && bundle.Companion != nil {
		compCounts, compErr := s.importCompanionBackup(*bundle.Companion)
		if compErr != nil {
			return nil, coreInvalid(compErr.Error())
		}
		for k, v := range compCounts {
			imported["companion_"+k] = v
		}
	} else if boolFlagOrDefault(req.IncludePersonas, true) && len(bundle.PersonaRuntimeProfiles) > 0 {
		s.hydrateDynamicPersonaVoices()
	}
	if systemEnvUpdated {
		a.applySystemEnvPolicy(r.Context())
	}
	_ = s.mgmtAudit("pro_sync_import", "pro_sync", proSyncContractVersion, []string{"runtimeConfig", "integrations", "providers", "modelEndpoints", "personas", "mcpServers", "companion"})

	return map[string]any{
		"ok":         true,
		"dryRun":     false,
		"validation": validation,
		"imported":   imported,
	}, nil
}
