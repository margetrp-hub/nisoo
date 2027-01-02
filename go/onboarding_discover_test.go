package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOnboardingDiscoverDetectsMagpieOllamaAndEnvWithoutLeakingSecrets(t *testing.T) {
	magpieSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"text-embedding-3-small"},{"id":"claude-sonnet-4-6"},{"id":"gpt-5.4"}]}`))
	}))
	defer magpieSrv.Close()

	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"name":"bge-m3:latest"},{"name":"nisoo-chat-4b:latest"},{"name":"qwen2.5:7b"}]}`))
	}))
	defer ollamaSrv.Close()

	prevMagpie, prevOllama := onboardingMagpieProbeURL, onboardingOllamaProbeURL
	onboardingMagpieProbeURL = magpieSrv.URL
	onboardingOllamaProbeURL = ollamaSrv.URL
	defer func() {
		onboardingMagpieProbeURL = prevMagpie
		onboardingOllamaProbeURL = prevOllama
	}()

	const secretVal = "sk-deepseek-super-secret-value-99999"
	t.Setenv("DEEPSEEK_API_KEY", secretVal)

	rt := newCompleteManagementRuntime(t)
	req := httptest.NewRequest(http.MethodGet, onboardingDiscoverPath, nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, onboardingDiscoverPath) || rec.Code != http.StatusOK {
		t.Fatalf("onboarding discover failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secretVal) {
		t.Fatalf("raw env secret leaked in discovery response!")
	}

	var env struct {
		Data struct {
			Local    bool                     `json:"local"`
			Gateways []onboardingLocalGateway `json:"gateways"`
			EnvKeys  []onboardingEnvCandidate `json:"envKeys"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !env.Data.Local || len(env.Data.Gateways) != 2 {
		t.Fatalf("expected 2 local gateways, got local=%v gateways=%+v", env.Data.Local, env.Data.Gateways)
	}
	if env.Data.Gateways[0].Preset != "magpie" || env.Data.Gateways[0].Model != "claude-sonnet-4-6" {
		t.Fatalf("expected magpie chat model filtered past embedding, got %+v", env.Data.Gateways[0])
	}
	if env.Data.Gateways[1].Preset != "nisoo-local" || env.Data.Gateways[1].Model != "nisoo-chat-4b:latest" {
		t.Fatalf("expected ollama nisoo-local prioritized, got %+v", env.Data.Gateways[1])
	}
	foundDeepSeek := false
	for _, k := range env.Data.EnvKeys {
		if k.Preset == "deepseek" && k.EnvVar == "DEEPSEEK_API_KEY" {
			foundDeepSeek = true
		}
	}
	if !foundDeepSeek {
		t.Fatalf("expected deepseek env key candidate, got %+v", env.Data.EnvKeys)
	}
}

func TestQuickSetupSupportsMagpieAndServerSideEnvKey(t *testing.T) {
	const envSecret = "sk-test-env-deepseek-1234567890abcdef"
	t.Setenv("DEEPSEEK_API_KEY", envSecret)

	rt := newCompleteManagementRuntime(t)

	// 1. Magpie preset connects with optional placeholder key
	res, err := rt.applyQuickModelSetup(quickSetupPayload{
		ProviderPreset: "magpie",
		Model:          "claude-sonnet-4-6",
	}, false)
	if err != nil {
		t.Fatalf("magpie quick setup failed: %v", err)
	}
	if res["apiBase"] != "http://127.0.0.1:3425/v1" || res["model"] != "claude-sonnet-4-6" {
		t.Fatalf("unexpected magpie setup result: %+v", res)
	}

	// 2. useEnvKey resolves DEEPSEEK_API_KEY server-side without client transmitting raw key
	res2, err := rt.applyQuickModelSetup(quickSetupPayload{
		ProviderPreset: "deepseek",
		UseEnvKey:      "DEEPSEEK_API_KEY",
	}, false)
	if err != nil {
		t.Fatalf("useEnvKey quick setup failed: %v", err)
	}
	if res2["credentialRef"] != "ERDAI_DEEPSEEK_API_KEY" {
		t.Fatalf("unexpected credentialRef: %+v", res2)
	}

	// 3. Anthropic Claude preset supports custom relay URL and flagship model
	res3, err := rt.applyQuickModelSetup(quickSetupPayload{
		ProviderPreset: "anthropic",
		APIBase:        "https://relay.example.com/v1",
		APIKey:         "sk-ant-test-key-1234567890",
		Model:          "claude-opus-4-6",
	}, false)
	if err != nil {
		t.Fatalf("anthropic quick setup failed: %v", err)
	}
	if res3["apiBase"] != "https://relay.example.com/v1" || res3["model"] != "claude-opus-4-6" || res3["credentialRef"] != "ERDAI_ANTHROPIC_API_KEY" {
		t.Fatalf("unexpected anthropic setup result: %+v", res3)
	}
}
