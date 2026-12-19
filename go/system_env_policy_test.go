package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSystemEnvPolicyHotReloadAndValidation(t *testing.T) {
	t.Setenv("ERDAI_MEDIA_CHECK_URL", "http://127.0.0.1:19100")
	t.Setenv("ERDAI_SEARCH_BASE_URL", "https://fallback-search.example/rss")
	t.Setenv("ERDAI_VOICE_API_BASE", "https://fallback-voice.example/v1")
	t.Setenv("ERDAI_EDGE_TTS_PROXY", "http://127.0.0.1:7890")
	t.Setenv("ERDAI_EDGE_TTS_DISABLE", "0")
	t.Setenv("ERDAI_MODEL_TIMEOUT_SECONDS", "75")
	t.Setenv("ERDAI_VIDEO_ASYNC_HANDOFF_SECONDS", "60")
	t.Setenv("ERDAI_QQ_ADMIN_OPENIDS", "ADMIN_ENV_1")
	t.Setenv("ERDAI_MCP_ALLOWED_HOSTS", "100.64.0.10")
	t.Setenv("ERDAI_OPS_TG_CHAT_ID", "998877")

	rt := newManagementRuntime(t)

	// 1. Listed under /api/v1/integrations and readable directly with env defaults.
	listResp := managementRequest(t, rt, http.MethodGet, "/api/v1/integrations", nil, "admin")
	if listResp.Code != http.StatusOK || !strings.Contains(listResp.Body.String(), `"id":"system_env_policy"`) {
		t.Fatalf("GET /api/v1/integrations failed: %d %s", listResp.Code, listResp.Body.String())
	}

	getResp := managementRequest(t, rt, http.MethodGet, "/api/v1/integrations/system_env_policy", nil, "admin")
	if getResp.Code != http.StatusOK {
		t.Fatalf("GET system_env_policy failed: %d %s", getResp.Code, getResp.Body.String())
	}
	var envPayload struct {
		Data struct {
			ID     string         `json:"id"`
			Config map[string]any `json:"config"`
		} `json:"data"`
	}
	if err := json.Unmarshal(getResp.Body.Bytes(), &envPayload); err != nil {
		t.Fatal(err)
	}
	if envPayload.Data.Config["mediaCheckUrl"] != "http://127.0.0.1:19100" ||
		envPayload.Data.Config["opsTgChatId"] != "998877" ||
		envPayload.Data.Config["edgeTtsDisable"] != false {
		t.Fatalf("unexpected fallback config: %#v", envPayload.Data.Config)
	}

	// 2. Reject invalid inputs.
	for _, invalid := range []map[string]any{
		{"mediaCheckUrl": "https://public.example.com/check"},
		{"searchBaseUrl": "http://insecure.example/rss"},
		{"voiceApiBase": "http://public-voice.example/v1"},
		{"edgeTtsProxy": "ftp://proxy.example:21"},
		{"centralPointsUrl": "http://points.example"},
		{"modelTimeoutSeconds": 3},
		{"videoAsyncHandoffSeconds": 99999},
		{"mcpAllowedHosts": "http://100.64.0.1:8080/mcp"},
	} {
		bad := managementRequest(t, rt, http.MethodPut, "/api/v1/integrations/system_env_policy", invalid, "admin")
		if bad.Code == http.StatusOK {
			t.Fatalf("expected invalid system_env_policy payload %#v to be rejected", invalid)
		}
	}

	// 3. Hot-reload all 11 fields via PUT without restarting runtime.
	token := strings.Repeat("c", 40)
	t.Setenv("ERDAI_CENTRAL_POINTS_TOKEN", token)
	putResp := managementRequest(t, rt, http.MethodPut, "/api/v1/integrations/system_env_policy", map[string]any{
		"mediaCheckUrl":            "http://erdai-media-check:8090",
		"searchBaseUrl":            "https://db-search.example/search?q={query}",
		"voiceApiBase":             "https://db-voice.example/v1",
		"edgeTtsProxy":             "socks5://127.0.0.1:1080",
		"edgeTtsDisable":           true,
		"modelTimeoutSeconds":      180,
		"videoAsyncHandoffSeconds": 150,
		"centralPointsUrl":         "https://points.example",
		"qqAdminOpenIds":           "ADMIN_DB_1,ADMIN_DB_2",
		"mcpAllowedHosts":          "100.89.170.4",
		"opsTgChatId":              "554433",
	}, "admin")
	if putResp.Code != http.StatusOK {
		t.Fatalf("PUT system_env_policy failed: %d %s", putResp.Code, putResp.Body.String())
	}

	if got := rt.effectiveMediaCheckURL(); got != "http://erdai-media-check:8090" {
		t.Fatalf("effectiveMediaCheckURL = %q", got)
	}
	if got := rt.effectiveSearchBaseURL(); got != "https://db-search.example/search?q={query}" {
		t.Fatalf("effectiveSearchBaseURL = %q", got)
	}
	if got := rt.effectiveVoiceAPIBase(); got != "https://db-voice.example/v1" {
		t.Fatalf("effectiveVoiceAPIBase = %q", got)
	}
	if got := rt.effectiveEdgeTTSProxy(); got != "socks5://127.0.0.1:1080" {
		t.Fatalf("effectiveEdgeTTSProxy = %q", got)
	}
	if !rt.effectiveEdgeTTSDisabled() {
		t.Fatal("expected effectiveEdgeTTSDisabled = true")
	}
	if got := rt.effectiveModelTimeout(); got != 180*time.Second {
		t.Fatalf("effectiveModelTimeout = %v", got)
	}
	if got := rt.httpClient().Timeout; got != 180*time.Second {
		t.Fatalf("httpClient().Timeout = %v", got)
	}
	if got := rt.effectiveVideoAsyncHandoffAfter(); got != 150*time.Second {
		t.Fatalf("effectiveVideoAsyncHandoffAfter = %v", got)
	}
	if got := rt.effectiveQQAdminOpenIDs(); got != "ADMIN_DB_1,ADMIN_DB_2" {
		t.Fatalf("effectiveQQAdminOpenIDs = %q", got)
	}
	if got := rt.effectiveOpsTGChatID(); got != "554433" {
		t.Fatalf("effectiveOpsTGChatID = %q", got)
	}
	if cp := rt.currentCentralPoints(); cp == nil || cp.base != "https://points.example" {
		t.Fatalf("currentCentralPoints = %#v", cp)
	}
	if !allowedInternalMCPHost("100.89.170.4") || allowedInternalMCPHost("100.64.0.10") {
		t.Fatal("MCP allowed hosts override did not take effect")
	}

	// 4. Clearing searchBaseUrl returns empty in API echo (so save checks succeed), while runtime falls back safely.
	clearResp := managementRequest(t, rt, http.MethodPut, "/api/v1/integrations/system_env_policy", map[string]any{
		"searchBaseUrl": "",
		"opsTgChatId":   "",
	}, "admin")
	if clearResp.Code != http.StatusOK {
		t.Fatalf("clear PUT failed: %d %s", clearResp.Code, clearResp.Body.String())
	}
	var cleared struct {
		Data struct {
			Config map[string]any `json:"config"`
		} `json:"data"`
	}
	if err := json.Unmarshal(clearResp.Body.Bytes(), &cleared); err != nil {
		t.Fatal(err)
	}
	if cleared.Data.Config["searchBaseUrl"] != "" || cleared.Data.Config["opsTgChatId"] != "" {
		t.Fatalf("expected cleared fields to stay empty in echo, got %#v", cleared.Data.Config)
	}
	if got := rt.effectiveOpsTGChatID(); got != "" {
		t.Fatalf("expected cleared opsTgChatId to stay empty instead of falling back to env, got %q", got)
	}
	if got := rt.effectiveSearchBaseURL(); got != "https://fallback-search.example/rss" {
		t.Fatalf("expected runtime search URL fallback to startup env base, got %q", got)
	}
	if u, err := url.Parse(rt.effectiveSearchBaseURL()); err != nil || u.Scheme != "https" {
		t.Fatalf("invalid runtime search URL: %v", err)
	}
}

func TestSystemServiceTokensAndExpandedBusinessCredentials(t *testing.T) {
	credFile := filepath.Join(t.TempDir(), "managed-credentials.env")
	t.Setenv("ERDAI_MANAGED_CREDENTIALS_FILE", credFile)
	t.Setenv("ERDAI_MCP_SERVER_TOKEN", "")
	t.Setenv("ERDAI_OPS_NOTIFY_TOKEN", "")
	t.Setenv("ERDAI_CENTRAL_POINTS_TOKEN", "")
	t.Setenv("ERDAI_QQ_APP_ID", "")
	t.Setenv("ERDAI_MEDIA_CHECK_TOKEN", "")

	rt := newManagementRuntime(t)

	// Configure centralPointsUrl first so token hot-reload attaches centralPoints client.
	putURL := managementRequest(t, rt, http.MethodPut, "/api/v1/integrations/system_env_policy", map[string]any{
		"centralPointsUrl": "https://points-hot.example",
	}, "admin")
	if putURL.Code != http.StatusOK {
		t.Fatalf("PUT centralPointsUrl failed: %d %s", putURL.Code, putURL.Body.String())
	}

	// Expanded business credentials via /api/v1/credentials succeed (including ERDAI_QQ_APP_ID).
	putAppID := managementRequest(t, rt, http.MethodPut, "/api/v1/credentials/ERDAI_QQ_APP_ID", map[string]string{"value": "102999888"}, "admin")
	if putAppID.Code != http.StatusOK || os.Getenv("ERDAI_QQ_APP_ID") != "102999888" {
		t.Fatalf("PUT ERDAI_QQ_APP_ID failed: %d %s", putAppID.Code, putAppID.Body.String())
	}
	putMediaTok := managementRequest(t, rt, http.MethodPut, "/api/v1/credentials/ERDAI_MEDIA_CHECK_TOKEN", map[string]string{"value": "media-token-value"}, "admin")
	if putMediaTok.Code != http.StatusOK || os.Getenv("ERDAI_MEDIA_CHECK_TOKEN") != "media-token-value" {
		t.Fatalf("PUT ERDAI_MEDIA_CHECK_TOKEN failed: %d %s", putMediaTok.Code, putMediaTok.Body.String())
	}

	// Internal service tokens remain strictly blocked on /api/v1/credentials.
	for _, blocked := range []string{"ERDAI_MCP_SERVER_TOKEN", "ERDAI_OPS_NOTIFY_TOKEN", "ERDAI_CENTRAL_POINTS_TOKEN", "ERDAI_ADMIN_TOKEN"} {
		res := managementRequest(t, rt, http.MethodPut, "/api/v1/credentials/"+blocked, map[string]string{"value": strings.Repeat("x", 40)}, "admin")
		if res.Code == http.StatusOK {
			t.Fatalf("expected /api/v1/credentials to block %s", blocked)
		}
	}

	// /api/v1/system/service-tokens rejects bootstrap keys & short ERDAI_CENTRAL_POINTS_TOKEN.
	shortRes := managementRequest(t, rt, http.MethodPut, "/api/v1/system/service-tokens/ERDAI_CENTRAL_POINTS_TOKEN", map[string]string{"value": "too-short"}, "admin")
	if shortRes.Code == http.StatusOK {
		t.Fatal("expected short ERDAI_CENTRAL_POINTS_TOKEN to be rejected")
	}
	adminRes := managementRequest(t, rt, http.MethodPut, "/api/v1/system/service-tokens/ERDAI_ADMIN_TOKEN", map[string]string{"value": strings.Repeat("a", 40)}, "admin")
	if adminRes.Code == http.StatusOK {
		t.Fatal("expected ERDAI_ADMIN_TOKEN to stay rejected even on /api/v1/system/service-tokens")
	}

	// Valid service tokens persist and hot-reload.
	cpToken := strings.Repeat("z", 40)
	okCP := managementRequest(t, rt, http.MethodPut, "/api/v1/system/service-tokens/ERDAI_CENTRAL_POINTS_TOKEN", map[string]string{"value": cpToken}, "admin")
	if okCP.Code != http.StatusOK || strings.Contains(okCP.Body.String(), cpToken) {
		t.Fatalf("PUT ERDAI_CENTRAL_POINTS_TOKEN unexpected: %d %s", okCP.Code, okCP.Body.String())
	}
	if cp := rt.currentCentralPoints(); cp == nil || cp.base != "https://points-hot.example" || cp.token != cpToken {
		t.Fatalf("centralPoints did not hot-reload with new token: %#v", cp)
	}
	okMCP := managementRequest(t, rt, http.MethodPut, "/api/v1/system/service-tokens/ERDAI_MCP_SERVER_TOKEN", map[string]string{"value": "mcp-srv-tok-123"}, "admin")
	if okMCP.Code != http.StatusOK {
		t.Fatalf("PUT ERDAI_MCP_SERVER_TOKEN failed: %d", okMCP.Code)
	}

	listRes := managementRequest(t, rt, http.MethodGet, "/api/v1/system/service-tokens", nil, "admin")
	if listRes.Code != http.StatusOK || strings.Contains(listRes.Body.String(), cpToken) || strings.Contains(listRes.Body.String(), "mcp-srv-tok-123") {
		t.Fatalf("GET /api/v1/system/service-tokens leaked secret or failed: %d %s", listRes.Code, listRes.Body.String())
	}

	// Reload from managed-credentials.env simulates process restart recovery.
	t.Setenv("ERDAI_CENTRAL_POINTS_TOKEN", "")
	t.Setenv("ERDAI_MCP_SERVER_TOKEN", "")
	if err := loadManagedCredentialsFile(credFile); err != nil {
		t.Fatalf("loadManagedCredentialsFile: %v", err)
	}
	if os.Getenv("ERDAI_CENTRAL_POINTS_TOKEN") != cpToken || os.Getenv("ERDAI_MCP_SERVER_TOKEN") != "mcp-srv-tok-123" {
		t.Fatal("loadManagedCredentialsFile did not restore persisted service tokens")
	}

	// Re-apply picks up restored token.
	t.Setenv("ERDAI_CENTRAL_POINTS_TOKEN", "")
	delRes := managementRequest(t, rt, http.MethodDelete, "/api/v1/system/service-tokens/ERDAI_CENTRAL_POINTS_TOKEN", nil, "admin")
	if delRes.Code != http.StatusOK {
		t.Fatalf("DELETE service token failed: %d", delRes.Code)
	}
	rt.applySystemEnvPolicy(context.Background())
	if cp := rt.currentCentralPoints(); cp != nil {
		t.Fatalf("expected centralPoints client to clear after token deletion, got %#v", cp)
	}
}
