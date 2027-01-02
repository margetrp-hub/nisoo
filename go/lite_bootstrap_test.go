package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiteBootstrapGeneratesAndReusesSecrets(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "lite-data")
	keysToClear := []string{
		"NISOO_ADMIN_TOKEN",
		"NISOO_RUN_ENCRYPTION_KEY",
		"NISOO_RUNTIME_IDENTITY_SECRET",
		"NISOO_RUNTIME_TOKEN",
		"NISOO_MOBILE_API_TOKEN",
		"NISOO_CONFIG_DATABASE",
		"NISOO_RUNTIME_DATABASE",
		"NISOO_MEDIA_DIR",
		"NISOO_MANAGED_CREDENTIALS_FILE",
		"ERDAI_ADMIN_TOKEN",
		"ERDAI_RUN_ENCRYPTION_KEY",
		"ERDAI_RUNTIME_IDENTITY_SECRET",
		"ERDAI_RUNTIME_TOKEN",
		"ERDAI_MOBILE_API_TOKEN",
		"ERDAI_CONFIG_DATABASE",
		"ERDAI_RUNTIME_DATABASE",
		"ERDAI_MEDIA_DIR",
		"ERDAI_MANAGED_CREDENTIALS_FILE",
	}
	for _, k := range keysToClear {
		t.Setenv(k, "")
	}

	summary1, err := bootstrapLiteEnvironment(dataDir)
	if err != nil {
		t.Fatalf("first bootstrapLiteEnvironment failed: %v", err)
	}
	if !summary1.Enabled || len(summary1.GeneratedNames) != 5 {
		t.Fatalf("expected 5 generated secrets on fresh lite boot, got %+v", summary1)
	}
	firstAdmin := os.Getenv("NISOO_ADMIN_TOKEN")
	firstEnc := os.Getenv("NISOO_RUN_ENCRYPTION_KEY")
	firstMob := os.Getenv("NISOO_MOBILE_API_TOKEN")
	if len(firstAdmin) < 32 || firstEnc == "" || len(firstMob) < 16 {
		t.Fatalf("generated secrets violate length requirements: admin=%d enc=%q mob=%d", len(firstAdmin), firstEnc, len(firstMob))
	}
	if !strings.HasSuffix(os.Getenv("NISOO_CONFIG_DATABASE"), "nisoo.sqlite3") {
		t.Fatalf("expected nisoo.sqlite3 default database path, got %q", os.Getenv("NISOO_CONFIG_DATABASE"))
	}
	if _, statErr := os.Stat(summary1.SecretsFile); statErr != nil {
		t.Fatalf("expected secrets file at %s: %v", summary1.SecretsFile, statErr)
	}

	// Second boot with cleared env should reload the exact persisted secrets cleanly
	for _, k := range keysToClear {
		t.Setenv(k, "")
	}
	summary2, err := bootstrapLiteEnvironment(dataDir)
	if err != nil {
		t.Fatalf("second bootstrapLiteEnvironment failed: %v", err)
	}
	if len(summary2.GeneratedNames) != 0 {
		t.Fatalf("expected second lite boot to reuse persisted secrets, regenerated: %v", summary2.GeneratedNames)
	}
	if os.Getenv("NISOO_ADMIN_TOKEN") != firstAdmin || os.Getenv("NISOO_RUN_ENCRYPTION_KEY") != firstEnc {
		t.Fatal("reloaded lite secrets differed from persisted values")
	}

	// Explicit env var must take precedence over secrets file
	explicitAdmin := strings.Repeat("A", 40)
	t.Setenv("NISOO_ADMIN_TOKEN", explicitAdmin)
	if _, err := bootstrapLiteEnvironment(dataDir); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("NISOO_ADMIN_TOKEN") != explicitAdmin {
		t.Fatalf("explicit env admin token overridden: got %q", os.Getenv("NISOO_ADMIN_TOKEN"))
	}
}

func TestQuickSetupAPIConfiguresProviderModelAndStyle(t *testing.T) {
	runtime := newCompleteManagementRuntime(t)
	credFile := filepath.Join(t.TempDir(), "managed-credentials.env")
	t.Setenv("ERDAI_MANAGED_CREDENTIALS_FILE", credFile)
	t.Setenv("ERDAI_DEEPSEEK_API_KEY", "")
	t.Setenv("ERDAI_GEMINI_API_KEY", "")

	// Unauthenticated request must fail
	unauth := managementRequest(t, runtime, http.MethodPost, "/api/v1/quick-setup", map[string]any{
		"providerPreset": "deepseek",
		"apiKey":         "sk-deepseek-fake-test-key",
	}, "")
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated quick-setup, got %d", unauth.Code)
	}

	// DeepSeek preset + voice style + mobile token
	res := managementRequest(t, runtime, http.MethodPost, "/api/v1/quick-setup", map[string]any{
		"providerPreset":     "deepseek",
		"apiKey":             "sk-deepseek-fake-test-key",
		"replyStylePresetId": "gentle-healing",
		"mobileApiToken":     "erdai-lite-mobile-token-1234",
	}, "admin")
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"deepseek-chat"`) || !strings.Contains(res.Body.String(), `"gentle-healing"`) {
		t.Fatalf("quick-setup deepseek failed: %d %s", res.Code, res.Body.String())
	}

	// Credential must be written to managed env file and applied to runtime env, not SQLite
	rawCreds, err := os.ReadFile(credFile)
	if err != nil || !strings.Contains(string(rawCreds), "ERDAI_DEEPSEEK_API_KEY") || !strings.Contains(string(rawCreds), "ERDAI_MOBILE_API_TOKEN") {
		t.Fatalf("managed credentials file missing expected keys: err=%v content=%s", err, string(rawCreds))
	}

	// Database should now have quick-deepseek connection and endpoint linked
	var model string
	if err = runtime.configStore.db.QueryRow(`
		SELECT e.model FROM model_endpoints e
		JOIN model_endpoint_connections b ON b.endpoint_id = e.id
		WHERE b.connection_id = 'quick-deepseek' AND e.enabled = 1
	`).Scan(&model); err != nil || model != "deepseek-chat" {
		t.Fatalf("expected quick-deepseek linked endpoint, got model=%q err=%v", model, err)
	}

	// Gemini native preset check
	gem := managementRequest(t, runtime, http.MethodPost, "/api/v1/quick-setup", map[string]any{
		"providerPreset": "gemini",
		"apiKey":         "AIzaFakeGeminiQuickSetupKey123456",
	}, "admin")
	if gem.Code != http.StatusOK || !strings.Contains(gem.Body.String(), `"google_gemini"`) || !strings.Contains(gem.Body.String(), `"gemini-2.5-flash"`) {
		t.Fatalf("quick-setup gemini failed: %d %s", gem.Code, gem.Body.String())
	}

	// Probe endpoint check + Ollama + voiceId + discordBotToken onboarding
	mockModels := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer probe-secret-123" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen-mock"}]}`)
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer mockModels.Close()

	probeOK := managementRequest(t, runtime, http.MethodPost, "/api/v1/quick-setup/test", map[string]any{
		"providerPreset": "siliconflow",
		"apiBase":        mockModels.URL + "/v1",
		"apiKey":         "probe-secret-123",
	}, "admin")
	if probeOK.Code != http.StatusOK || !strings.Contains(probeOK.Body.String(), `"ok":true`) {
		t.Fatalf("quick-setup test probe failed: %d %s", probeOK.Code, probeOK.Body.String())
	}
	if strings.Contains(probeOK.Body.String(), "probe-secret-123") {
		t.Fatal("quick-setup test leaked apiKey")
	}

	fullRes := managementRequest(t, runtime, http.MethodPost, "/api/v1/quick-setup", map[string]any{
		"providerPreset":       "ollama",
		"apiBase":              mockModels.URL + "/v1",
		"voiceId":              "zh-CN-XiaoxiaoNeural",
		"discordBotToken":      "discord-onboard-token-xyz",
		"discordAllowChannels": "111222,333444",
	}, "admin")
	if fullRes.Code != http.StatusOK || !strings.Contains(fullRes.Body.String(), `"discordConfigured":true`) || !strings.Contains(fullRes.Body.String(), `"activeVoiceId":"zh-CN-XiaoxiaoNeural"`) {
		t.Fatalf("quick-setup ollama + voice + discord failed: %d %s", fullRes.Code, fullRes.Body.String())
	}

	// Zhipu GLM + nisoo-local presets
	zhipuRes := managementRequest(t, runtime, http.MethodPost, "/api/v1/quick-setup", map[string]any{
		"providerPreset": "zhipu",
		"apiKey":         "zhipu-test-key-123456",
	}, "admin")
	if zhipuRes.Code != http.StatusOK || !strings.Contains(zhipuRes.Body.String(), `"glm-4.5-air"`) {
		t.Fatalf("quick-setup zhipu failed: %d %s", zhipuRes.Code, zhipuRes.Body.String())
	}
	nisooLocalRes := managementRequest(t, runtime, http.MethodPost, "/api/v1/quick-setup", map[string]any{
		"providerPreset": "nisoo-local",
		"apiBase":        mockModels.URL,
	}, "admin")
	if nisooLocalRes.Code != http.StatusOK || !strings.Contains(nisooLocalRes.Body.String(), `"nisoo-chat-4b"`) {
		t.Fatalf("quick-setup nisoo-local failed: %d %s", nisooLocalRes.Code, nisooLocalRes.Body.String())
	}
}
