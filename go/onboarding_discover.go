package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nisoo/runner"
)

const onboardingDiscoverPath = "/api/v1/system/onboarding-discover"

type onboardingEnvCandidate struct {
	Preset string `json:"preset"`
	Label  string `json:"label"`
	EnvVar string `json:"envVar"`
	Model  string `json:"model"`
}

type onboardingLocalGateway struct {
	Detected   bool     `json:"detected"`
	Preset     string   `json:"preset"`
	Label      string   `json:"label"`
	APIBase    string   `json:"apiBase"`
	Model      string   `json:"model,omitempty"`
	ModelCount int      `json:"modelCount"`
	Models     []string `json:"models,omitempty"`
	LatencyMs  int64    `json:"latencyMs,omitempty"`
}

type onboardingLocalHand struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
}

var (
	onboardingMagpieProbeURL = "http://127.0.0.1:3425/v1/models"
	onboardingOllamaProbeURL = "http://127.0.0.1:11434/api/tags"
	onboardingProbeClient    = &http.Client{Timeout: 800 * time.Millisecond}
)

type onboardingEnvSpec struct {
	envVar string
	preset string
	label  string
}

var onboardingAllowedEnvKeys = []onboardingEnvSpec{
	{envVar: "ANTHROPIC_API_KEY", preset: "anthropic", label: "Claude"},
	{envVar: "ERDAI_ANTHROPIC_API_KEY", preset: "anthropic", label: "Claude"},
	{envVar: "OPENAI_API_KEY", preset: "openai", label: "OpenAI"},
	{envVar: "GEMINI_API_KEY", preset: "gemini", label: "Gemini"},
	{envVar: "GOOGLE_API_KEY", preset: "gemini", label: "Gemini"},
	{envVar: "ERDAI_GEMINI_API_KEY", preset: "gemini", label: "Gemini"},
	{envVar: "XAI_API_KEY", preset: "xai", label: "Grok"},
	{envVar: "ERDAI_GROK_API_KEY", preset: "xai", label: "Grok"},
	{envVar: "DEEPSEEK_API_KEY", preset: "deepseek", label: "DeepSeek"},
	{envVar: "ERDAI_DEEPSEEK_API_KEY", preset: "deepseek", label: "DeepSeek"},
	{envVar: "OPENROUTER_API_KEY", preset: "openrouter", label: "OpenRouter"},
	{envVar: "DASHSCOPE_API_KEY", preset: "dashscope", label: "通义千问"},
	{envVar: "ZHIPU_API_KEY", preset: "zhipu", label: "智谱 GLM"},
	{envVar: "ERDAI_ZHIPU_API_KEY", preset: "zhipu", label: "智谱 GLM"},
	{envVar: "MOONSHOT_API_KEY", preset: "moonshot", label: "Kimi"},
	{envVar: "SILICONFLOW_API_KEY", preset: "siliconflow", label: "硅基流动"},
}

func resolveAllowedOnboardingEnvKey(envVar string) (string, bool) {
	trimmed := strings.TrimSpace(envVar)
	if trimmed == "" {
		return "", false
	}
	for _, spec := range onboardingAllowedEnvKeys {
		if spec.envVar == trimmed {
			val := strings.TrimSpace(os.Getenv(spec.envVar))
			if val != "" {
				return val, true
			}
			return "", false
		}
	}
	return "", false
}

func isOnboardingChatModelName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, skip := range []string{"embed", "embedding", "bge-", "nomic-", "rerank", "whisper", "tts", "dall-e", "flux", "image", "video", "moderation", "audio"} {
		if strings.Contains(lower, skip) {
			return false
		}
	}
	return true
}

func probeOnboardingMagpie(ctx context.Context, targetURL string) onboardingLocalGateway {
	res := onboardingLocalGateway{
		Preset:  "magpie",
		Label:   "本机 Magpie 网关",
		APIBase: "http://127.0.0.1:3425/v1",
	}
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return res
	}
	resp, err := onboardingProbeClient.Do(req)
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		return res
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return res
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return res
	}
	models := make([]string, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		id := strings.TrimSpace(item.ID)
		if id != "" && isOnboardingChatModelName(id) {
			models = append(models, id)
		}
	}
	res.Detected = true
	res.ModelCount = len(models)
	if len(models) > 0 {
		res.Model = models[0]
		if len(models) > 12 {
			res.Models = models[:12]
		} else {
			res.Models = models
		}
	} else {
		res.Model = "auto"
	}
	return res
}

func probeOnboardingOllama(ctx context.Context, targetURL string) onboardingLocalGateway {
	res := onboardingLocalGateway{
		Preset:  "ollama",
		Label:   "本机 Ollama",
		APIBase: "http://127.0.0.1:11434/v1",
	}
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return res
	}
	resp, err := onboardingProbeClient.Do(req)
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		return res
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return res
	}
	var parsed struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return res
	}
	var nisooModels []string
	var otherModels []string
	for _, item := range parsed.Models {
		name := strings.TrimSpace(item.Name)
		if name == "" || !isOnboardingChatModelName(name) {
			continue
		}
		lower := strings.ToLower(name)
		if strings.Contains(lower, "nisoo") || strings.Contains(lower, "erdai") {
			nisooModels = append(nisooModels, name)
		} else {
			otherModels = append(otherModels, name)
		}
	}
	all := append(nisooModels, otherModels...)
	if len(all) == 0 {
		return res
	}
	res.Detected = true
	res.ModelCount = len(all)
	res.Model = all[0]
	if len(nisooModels) > 0 {
		res.Preset = "nisoo-local"
		res.Label = "本机 Nisoo 离线模型"
	}
	if len(all) > 12 {
		res.Models = all[:12]
	} else {
		res.Models = all
	}
	return res
}

func discoverOnboardingEnvKeys() []onboardingEnvCandidate {
	seenPreset := map[string]bool{}
	out := make([]onboardingEnvCandidate, 0, 4)
	for _, spec := range onboardingAllowedEnvKeys {
		if seenPreset[spec.preset] {
			continue
		}
		if strings.TrimSpace(os.Getenv(spec.envVar)) == "" {
			continue
		}
		seenPreset[spec.preset] = true
		model := ""
		if p, ok := quickSetupPresets[spec.preset]; ok {
			model = p.DefaultModel
		}
		out = append(out, onboardingEnvCandidate{
			Preset: spec.preset,
			Label:  spec.label,
			EnvVar: spec.envVar,
			Model:  model,
		})
	}
	return out
}

// handleSystemOnboardingDiscover performs a fast, read-only, loopback-only discovery
// of local model gateways (Magpie/Ollama), allowlisted env keys (existence-only), and
// local CLI hands so first-launch setup reaches first chat in under 30 seconds.
func (a *AgentRuntime) handleSystemOnboardingDiscover(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	w.Header().Set("Cache-Control", "no-store")
	if !localAssistantRequest(r) {
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"checkedAt": time.Now().UTC().Format(time.RFC3339),
			"local":     false,
			"gateways":  []onboardingLocalGateway{},
			"envKeys":   []onboardingEnvCandidate{},
			"cliHands":  []onboardingLocalHand{},
		})
		return nil
	}

	probeCtx, cancel := context.WithTimeout(r.Context(), 900*time.Millisecond)
	defer cancel()

	var (
		wg        sync.WaitGroup
		magpieRes onboardingLocalGateway
		ollamaRes onboardingLocalGateway
		cliHands  []onboardingLocalHand
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		magpieRes = probeOnboardingMagpie(probeCtx, onboardingMagpieProbeURL)
	}()
	go func() {
		defer wg.Done()
		ollamaRes = probeOnboardingOllama(probeCtx, onboardingOllamaProbeURL)
	}()
	go func() {
		defer wg.Done()
		var fallback string
		if a != nil && a.configStore != nil && a.configStore.dbPath != "" && a.configStore.dbPath != ":memory:" && !strings.HasPrefix(a.configStore.dbPath, "file:") {
			fallback, _ = filepath.Abs(filepath.Dir(a.configStore.dbPath))
		}
		items := runner.Inspect(probeCtx, false, fallback)
		for _, item := range items {
			st := strings.ToLower(strings.TrimSpace(item.Status))
			if st == "" || st == "missing" || st == "not_found" || st == "unavailable" || st == "unsupported" {
				continue
			}
			label := strings.TrimSpace(item.ID)
			switch strings.ToLower(label) {
			case "codex":
				label = "Codex CLI"
			case "claude", "claude-code":
				label = "Claude Code"
			case "opencode":
				label = "OpenCode"
			case "gemini":
				label = "Gemini CLI"
			}
			cliHands = append(cliHands, onboardingLocalHand{
				ID:        item.ID,
				Name:      label,
				Available: true,
				Version:   strings.TrimSpace(item.Version),
			})
		}
	}()
	wg.Wait()

	gateways := make([]onboardingLocalGateway, 0, 2)
	if magpieRes.Detected {
		gateways = append(gateways, magpieRes)
	}
	if ollamaRes.Detected {
		gateways = append(gateways, ollamaRes)
	}
	envKeys := discoverOnboardingEnvKeys()
	if cliHands == nil {
		cliHands = []onboardingLocalHand{}
	}

	mgmtWriteData(w, http.StatusOK, map[string]any{
		"checkedAt": time.Now().UTC().Format(time.RFC3339),
		"local":     true,
		"gateways":  gateways,
		"envKeys":   envKeys,
		"cliHands":  cliHands,
	})
	return nil
}
