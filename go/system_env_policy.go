package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// systemEnvPolicy stores non-bootstrap environment settings managed in SQLite and hot-reloaded at runtime.
type systemEnvPolicy struct {
	MediaCheckURL           string `json:"mediaCheckUrl"`
	SearchBaseURL           string `json:"searchBaseUrl"`
	VoiceAPIBase            string `json:"voiceApiBase"`
	EdgeTTSProxy            string `json:"edgeTtsProxy"`
	EdgeTTSDisable          bool   `json:"edgeTtsDisable"`
	ModelTimeoutSeconds     int    `json:"modelTimeoutSeconds"`
	VideoAsyncHandoffSecond int    `json:"videoAsyncHandoffSeconds"`
	CentralPointsURL        string `json:"centralPointsUrl"`
	QQAdminOpenIDs          string `json:"qqAdminOpenIds"`
	MCPAllowedHosts         string `json:"mcpAllowedHosts"`
	OpsTGChatID             string `json:"opsTgChatId"`
}

var (
	globalMCPAllowedHostsMu         sync.RWMutex
	globalMCPAllowedHostsConfigured bool
	globalMCPAllowedHosts           string
)

func setGlobalMCPAllowedHosts(configured bool, hosts string) {
	globalMCPAllowedHostsMu.Lock()
	defer globalMCPAllowedHostsMu.Unlock()
	globalMCPAllowedHostsConfigured = configured
	globalMCPAllowedHosts = strings.TrimSpace(hosts)
}

func currentMCPAllowedHostsRaw() string {
	globalMCPAllowedHostsMu.RLock()
	configured := globalMCPAllowedHostsConfigured
	hosts := globalMCPAllowedHosts
	globalMCPAllowedHostsMu.RUnlock()
	if configured && hosts != "" {
		return hosts
	}
	if configured && hosts == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv("ERDAI_MCP_ALLOWED_HOSTS"))
}

func parseEnvPositiveSeconds(raw string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func validateSystemEnvPolicyField(field string, value any) (any, error) {
	switch field {
	case "edgeTtsDisable":
		b, ok := value.(bool)
		if !ok {
			return nil, coreInvalid("edgeTtsDisable must be a boolean")
		}
		return b, nil
	case "modelTimeoutSeconds":
		n, err := mgmtFiniteNumber(value, field)
		if err != nil || n < 5 || n > 1800 || n != float64(int(n)) {
			return nil, coreInvalid("modelTimeoutSeconds must be an integer between 5 and 1800")
		}
		return n, nil
	case "videoAsyncHandoffSeconds":
		n, err := mgmtFiniteNumber(value, field)
		if err != nil || n < 10 || n > 3600 || n != float64(int(n)) {
			return nil, coreInvalid("videoAsyncHandoffSeconds must be an integer between 10 and 3600")
		}
		return n, nil
	case "mediaCheckUrl":
		raw, ok := value.(string)
		if !ok {
			return nil, coreInvalid("mediaCheckUrl must be a string")
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", nil
		}
		normalized, err := mgmtHTTPURL(trimmed, "mediaCheckUrl", false, false, false)
		if err != nil {
			return nil, err
		}
		parsed, _ := url.Parse(normalized)
		if parsed == nil || (!mgmtPrivateHost(parsed.Hostname()) && parsed.Hostname() != "erdai-media-check") {
			return nil, coreInvalid("mediaCheckUrl must use a private host or erdai-media-check")
		}
		return normalized, nil
	case "searchBaseUrl":
		raw, ok := value.(string)
		if !ok {
			return nil, coreInvalid("searchBaseUrl must be a string")
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", nil
		}
		if _, err := secureSearchBase(trimmed); err != nil {
			return nil, coreInvalid("searchBaseUrl must be an HTTPS URL without credentials or fragment")
		}
		return strings.TrimRight(trimmed, "/"), nil
	case "voiceApiBase":
		raw, ok := value.(string)
		if !ok {
			return nil, coreInvalid("voiceApiBase must be a string")
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", nil
		}
		return mgmtHTTPURL(trimmed, "voiceApiBase", false, true, false)
	case "edgeTtsProxy":
		raw, ok := value.(string)
		if !ok {
			return nil, coreInvalid("edgeTtsProxy must be a string")
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", nil
		}
		if len(trimmed) > 300 || strings.ContainsAny(trimmed, " \t\r\n") {
			return nil, coreInvalid("edgeTtsProxy must be a valid proxy URL")
		}
		parsed, err := url.ParseRequestURI(trimmed)
		scheme := ""
		if parsed != nil {
			scheme = strings.ToLower(parsed.Scheme)
		}
		if err != nil || parsed == nil || parsed.Host == "" || (scheme != "http" && scheme != "https" && scheme != "socks5" && scheme != "socks5h") {
			return nil, coreInvalid("edgeTtsProxy must use http/https/socks5 URL")
		}
		return trimmed, nil
	case "centralPointsUrl":
		raw, ok := value.(string)
		if !ok {
			return nil, coreInvalid("centralPointsUrl must be a string")
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", nil
		}
		parsed, err := url.Parse(trimmed)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, coreInvalid("centralPointsUrl must be an HTTPS origin")
		}
		return strings.TrimRight(trimmed, "/"), nil
	case "qqAdminOpenIds":
		raw, ok := value.(string)
		if !ok {
			return nil, coreInvalid("qqAdminOpenIds must be a string")
		}
		normalized, err := normalizeCoreText(raw, "qqAdminOpenIds", 2000, false)
		if err != nil {
			return nil, err
		}
		return normalized, nil
	case "mcpAllowedHosts":
		raw, ok := value.(string)
		if !ok {
			return nil, coreInvalid("mcpAllowedHosts must be a string")
		}
		normalized, err := normalizeCoreText(raw, "mcpAllowedHosts", 1000, false)
		if err != nil {
			return nil, err
		}
		if normalized != "" {
			items := make([]string, 0)
			for _, item := range strings.Split(normalized, ",") {
				host := strings.TrimSpace(item)
				if host == "" {
					continue
				}
				if strings.ContainsAny(host, " \t\r\n/:?#") || (net.ParseIP(host) == nil && strings.Contains(host, "..")) {
					return nil, coreInvalid("mcpAllowedHosts entries must be hostnames or IP addresses without port or path")
				}
				items = append(items, host)
			}
			normalized = strings.Join(items, ",")
		}
		return normalized, nil
	case "opsTgChatId":
		raw, ok := value.(string)
		if !ok {
			return nil, coreInvalid("opsTgChatId must be a string")
		}
		normalized, err := normalizeCoreText(raw, "opsTgChatId", 120, false)
		if err != nil {
			return nil, err
		}
		return normalized, nil
	default:
		return nil, coreInvalid("unsupported system_env_policy field: " + field)
	}
}

func (a *AgentRuntime) loadRawSystemEnvConfig() (map[string]any, error) {
	if a == nil || a.configStore == nil {
		return map[string]any{}, nil
	}
	stored, found, err := a.configStore.mgmtStoredIntegration("system_env_policy")
	if err != nil {
		return nil, err
	}
	if !found || stored.Config == nil {
		return map[string]any{}, nil
	}
	return stored.Config, nil
}

func decodeSystemEnvFromRaw(raw map[string]any) (policy systemEnvPolicy, present map[string]bool) {
	present = map[string]bool{}
	if raw == nil {
		return policy, present
	}
	for k, v := range raw {
		present[k] = true
		switch k {
		case "mediaCheckUrl":
			if s, ok := v.(string); ok {
				policy.MediaCheckURL = strings.TrimSpace(s)
			}
		case "searchBaseUrl":
			if s, ok := v.(string); ok {
				policy.SearchBaseURL = strings.TrimRight(strings.TrimSpace(s), "/")
			}
		case "voiceApiBase":
			if s, ok := v.(string); ok {
				policy.VoiceAPIBase = strings.TrimSpace(s)
			}
		case "edgeTtsProxy":
			if s, ok := v.(string); ok {
				policy.EdgeTTSProxy = strings.TrimSpace(s)
			}
		case "edgeTtsDisable":
			if b, ok := v.(bool); ok {
				policy.EdgeTTSDisable = b
			}
		case "modelTimeoutSeconds":
			if n, err := mgmtFiniteNumber(v, k); err == nil {
				policy.ModelTimeoutSeconds = int(n)
			}
		case "videoAsyncHandoffSeconds":
			if n, err := mgmtFiniteNumber(v, k); err == nil {
				policy.VideoAsyncHandoffSecond = int(n)
			}
		case "centralPointsUrl":
			if s, ok := v.(string); ok {
				policy.CentralPointsURL = strings.TrimRight(strings.TrimSpace(s), "/")
			}
		case "qqAdminOpenIds":
			if s, ok := v.(string); ok {
				policy.QQAdminOpenIDs = strings.TrimSpace(s)
			}
		case "mcpAllowedHosts":
			if s, ok := v.(string); ok {
				policy.MCPAllowedHosts = strings.TrimSpace(s)
			}
		case "opsTgChatId":
			if s, ok := v.(string); ok {
				policy.OpsTGChatID = strings.TrimSpace(s)
			}
		}
	}
	return policy, present
}

func (a *AgentRuntime) resolveEffectiveSystemEnv(raw map[string]any) (systemEnvPolicy, map[string]bool) {
	policy, present := decodeSystemEnvFromRaw(raw)
	if !present["mediaCheckUrl"] {
		policy.MediaCheckURL = strings.TrimSpace(getenv("ERDAI_MEDIA_CHECK_URL"))
	}
	if !present["searchBaseUrl"] {
		baseSearch := ""
		if a != nil {
			baseSearch = strings.TrimSpace(a.baseSearchBaseURL)
		}
		if envSearch := strings.TrimSpace(os.Getenv("ERDAI_SEARCH_BASE_URL")); envSearch != "" {
			baseSearch = envSearch
		}
		if baseSearch == "" {
			baseSearch = defaultSearchBaseURL
		}
		policy.SearchBaseURL = strings.TrimRight(baseSearch, "/")
	}
	if !present["voiceApiBase"] {
		policy.VoiceAPIBase = strings.TrimSpace(os.Getenv("ERDAI_VOICE_API_BASE"))
	}
	if !present["edgeTtsProxy"] {
		policy.EdgeTTSProxy = strings.TrimSpace(os.Getenv("ERDAI_EDGE_TTS_PROXY"))
	}
	if !present["edgeTtsDisable"] {
		policy.EdgeTTSDisable = strings.TrimSpace(os.Getenv("ERDAI_EDGE_TTS_DISABLE")) == "1"
	}
	if !present["modelTimeoutSeconds"] || policy.ModelTimeoutSeconds <= 0 {
		fallbackTimeout := 120
		if a != nil && a.baseModelTimeout > 0 {
			fallbackTimeout = int(a.baseModelTimeout.Seconds())
		} else {
			fallbackTimeout = parseEnvPositiveSeconds(os.Getenv("ERDAI_MODEL_TIMEOUT_SECONDS"), 120)
		}
		policy.ModelTimeoutSeconds = fallbackTimeout
	}
	if !present["videoAsyncHandoffSeconds"] || policy.VideoAsyncHandoffSecond <= 0 {
		fallbackHandoff := 90
		if a != nil && a.baseVideoAsyncHandoffAfter > 0 {
			fallbackHandoff = int(a.baseVideoAsyncHandoffAfter.Seconds())
		} else {
			fallbackHandoff = parseEnvPositiveSeconds(os.Getenv("ERDAI_VIDEO_ASYNC_HANDOFF_SECONDS"), 90)
		}
		policy.VideoAsyncHandoffSecond = fallbackHandoff
	}
	if !present["centralPointsUrl"] {
		cpURL := strings.TrimSpace(os.Getenv("ERDAI_CENTRAL_POINTS_URL"))
		if cpURL == "" && a != nil {
			cpURL = strings.TrimSpace(a.baseCentralPointsURL)
		}
		policy.CentralPointsURL = strings.TrimRight(cpURL, "/")
	}
	if !present["qqAdminOpenIds"] {
		policy.QQAdminOpenIDs = strings.TrimSpace(os.Getenv("ERDAI_QQ_ADMIN_OPENIDS"))
	}
	if !present["mcpAllowedHosts"] {
		policy.MCPAllowedHosts = strings.TrimSpace(os.Getenv("ERDAI_MCP_ALLOWED_HOSTS"))
	}
	if !present["opsTgChatId"] {
		policy.OpsTGChatID = strings.TrimSpace(os.Getenv("ERDAI_OPS_TG_CHAT_ID"))
	}
	return policy, present
}

func (a *AgentRuntime) applySystemEnvPolicy(ctx context.Context) {
	if a == nil {
		return
	}
	_ = ctx
	raw, err := a.loadRawSystemEnvConfig()
	if err != nil {
		return
	}
	stored, present := decodeSystemEnvFromRaw(raw)
	effective, _ := a.resolveEffectiveSystemEnv(raw)

	a.systemEnvMu.Lock()
	a.systemEnv = stored
	a.systemEnvPresent = present
	a.systemEnvMu.Unlock()

	if present["mcpAllowedHosts"] {
		setGlobalMCPAllowedHosts(true, stored.MCPAllowedHosts)
	} else {
		setGlobalMCPAllowedHosts(false, "")
	}

	a.refreshCentralPointsClient(effective.CentralPointsURL)
}

func (a *AgentRuntime) refreshCentralPointsClient(baseURL string) {
	if a == nil {
		return
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token := strings.TrimSpace(os.Getenv("ERDAI_CENTRAL_POINTS_TOKEN"))

	a.systemEnvMu.Lock()
	defer a.systemEnvMu.Unlock()
	if baseURL == "" && token == "" {
		if a.centralPointsManaged {
			a.centralPoints = nil
			a.centralPointsManaged = false
		}
		return
	}
	if baseURL == "" || token == "" {
		if a.centralPointsManaged {
			a.centralPoints = nil
		}
		return
	}
	client, err := newCentralPointsClient(baseURL, token)
	if err != nil {
		return
	}
	a.centralPoints = client
	a.centralPointsManaged = true
}

func (a *AgentRuntime) clearGlobalSystemEnvHooks() {
	if a == nil {
		return
	}
	a.systemEnvMu.RLock()
	configured := a.systemEnvPresent["mcpAllowedHosts"]
	a.systemEnvMu.RUnlock()
	if configured {
		setGlobalMCPAllowedHosts(false, "")
	}
}

func (a *AgentRuntime) currentCentralPoints() *centralPointsClient {
	if a == nil {
		return nil
	}
	a.systemEnvMu.RLock()
	defer a.systemEnvMu.RUnlock()
	return a.centralPoints
}

func (a *AgentRuntime) effectiveMediaCheckURL() string {
	if a != nil {
		a.systemEnvMu.RLock()
		present := a.systemEnvPresent["mediaCheckUrl"]
		val := a.systemEnv.MediaCheckURL
		a.systemEnvMu.RUnlock()
		if present {
			return val
		}
	}
	return strings.TrimSpace(getenv("ERDAI_MEDIA_CHECK_URL"))
}

func (a *AgentRuntime) effectiveSearchBaseURL() string {
	if a != nil {
		a.systemEnvMu.RLock()
		present := a.systemEnvPresent["searchBaseUrl"]
		val := a.systemEnv.SearchBaseURL
		base := a.searchBaseURL
		a.systemEnvMu.RUnlock()
		if present && val != "" {
			return val
		}
		if base != "" {
			return base
		}
	}
	if envVal := strings.TrimSpace(os.Getenv("ERDAI_SEARCH_BASE_URL")); envVal != "" {
		return strings.TrimRight(envVal, "/")
	}
	return defaultSearchBaseURL
}

func (a *AgentRuntime) effectiveVoiceAPIBase() string {
	if a != nil {
		a.systemEnvMu.RLock()
		present := a.systemEnvPresent["voiceApiBase"]
		val := a.systemEnv.VoiceAPIBase
		a.systemEnvMu.RUnlock()
		if present {
			return val
		}
	}
	return strings.TrimSpace(os.Getenv("ERDAI_VOICE_API_BASE"))
}

func (a *AgentRuntime) effectiveEdgeTTSProxy() string {
	if a != nil {
		a.systemEnvMu.RLock()
		present := a.systemEnvPresent["edgeTtsProxy"]
		val := a.systemEnv.EdgeTTSProxy
		a.systemEnvMu.RUnlock()
		if present {
			return val
		}
	}
	return strings.TrimSpace(os.Getenv("ERDAI_EDGE_TTS_PROXY"))
}

func (a *AgentRuntime) effectiveEdgeTTSDisabled() bool {
	if a != nil {
		a.systemEnvMu.RLock()
		present := a.systemEnvPresent["edgeTtsDisable"]
		val := a.systemEnv.EdgeTTSDisable
		a.systemEnvMu.RUnlock()
		if present {
			return val
		}
	}
	return strings.TrimSpace(os.Getenv("ERDAI_EDGE_TTS_DISABLE")) == "1"
}

func (a *AgentRuntime) effectiveModelTimeout() time.Duration {
	if a != nil {
		a.systemEnvMu.RLock()
		secs := a.systemEnv.ModelTimeoutSeconds
		present := a.systemEnvPresent["modelTimeoutSeconds"]
		base := a.baseModelTimeout
		a.systemEnvMu.RUnlock()
		if present && secs > 0 {
			return time.Duration(secs) * time.Second
		}
		if base > 0 {
			return base
		}
	}
	return 120 * time.Second
}

func (a *AgentRuntime) httpClient() *http.Client {
	if a == nil {
		return http.DefaultClient
	}
	base := a.client
	if base == nil {
		base = http.DefaultClient
	}
	a.systemEnvMu.RLock()
	secs := a.systemEnv.ModelTimeoutSeconds
	present := a.systemEnvPresent["modelTimeoutSeconds"]
	a.systemEnvMu.RUnlock()
	if !present || secs <= 0 {
		return base
	}
	copied := *base
	copied.Timeout = time.Duration(secs) * time.Second
	return &copied
}

func (a *AgentRuntime) effectiveVideoAsyncHandoffAfter() time.Duration {
	if a != nil {
		a.systemEnvMu.RLock()
		secs := a.systemEnv.VideoAsyncHandoffSecond
		present := a.systemEnvPresent["videoAsyncHandoffSeconds"]
		direct := a.videoAsyncHandoffAfter
		a.systemEnvMu.RUnlock()
		// Keep explicit sub-second test overrides working when DB policy is not set.
		if present && secs > 0 && (direct == 0 || direct == a.baseVideoAsyncHandoffAfter) {
			return time.Duration(secs) * time.Second
		}
		return direct
	}
	return 90 * time.Second
}

func (a *AgentRuntime) effectiveQQAdminOpenIDs() string {
	if a != nil {
		a.systemEnvMu.RLock()
		present := a.systemEnvPresent["qqAdminOpenIds"]
		val := a.systemEnv.QQAdminOpenIDs
		a.systemEnvMu.RUnlock()
		if present {
			return val
		}
	}
	return strings.TrimSpace(os.Getenv("ERDAI_QQ_ADMIN_OPENIDS"))
}

func (a *AgentRuntime) effectiveOpsTGChatID() string {
	if a != nil {
		a.systemEnvMu.RLock()
		present := a.systemEnvPresent["opsTgChatId"]
		val := a.systemEnv.OpsTGChatID
		a.systemEnvMu.RUnlock()
		if present {
			return val
		}
	}
	return strings.TrimSpace(os.Getenv("ERDAI_OPS_TG_CHAT_ID"))
}

func (a *AgentRuntime) effectiveSystemEnvPolicyMap() map[string]any {
	raw, _ := a.loadRawSystemEnvConfig()
	effective, _ := a.resolveEffectiveSystemEnv(raw)
	encoded, err := json.Marshal(effective)
	if err != nil {
		return map[string]any{}
	}
	out := map[string]any{}
	_ = json.Unmarshal(encoded, &out)
	return out
}

func (a *AgentRuntime) handleRuntimeManagementIntegrations(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil {
		return errors.New("config store unavailable")
	}
	if path == "/api/v1/integrations" {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		values, err := a.configStore.mgmtIntegrations()
		if err != nil {
			return err
		}
		foundSystemEnv := false
		for i := range values {
			if values[i].ID == "system_env_policy" {
				values[i].Config = a.effectiveSystemEnvPolicyMap()
				foundSystemEnv = true
			}
		}
		if !foundSystemEnv {
			values = append(values, mgmtIntegration{
				ID:     "system_env_policy",
				Config: a.effectiveSystemEnvPolicyMap(),
			})
			sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
		}
		mgmtWriteData(w, http.StatusOK, values)
		return nil
	}
	id, err := mgmtPathID(path, "/api/v1/integrations/")
	if err != nil {
		return err
	}
	if id == "system_env_policy" {
		switch r.Method {
		case http.MethodGet:
			value, found, err := a.configStore.mgmtIntegration(id)
			if err != nil {
				return err
			}
			if !found {
				value = mgmtIntegration{ID: id, Config: map[string]any{}}
			}
			value.Config = a.effectiveSystemEnvPolicyMap()
			mgmtWriteData(w, http.StatusOK, value)
			return nil
		case http.MethodPut:
			value, found, err := a.configStore.mgmtUpdateIntegration(r, id)
			if err != nil {
				return err
			}
			if !found {
				return mgmtNotFound("integration")
			}
			a.applySystemEnvPolicy(r.Context())
			value.Config = a.effectiveSystemEnvPolicyMap()
			mgmtWriteData(w, http.StatusOK, value)
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}
	return a.configStore.handleManagementIntegrations(w, r, path)
}
