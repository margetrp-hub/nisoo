package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMultiPlatformRadarCommandRouting(t *testing.T) {
	rt := newDormantRuntime(t)
	defer rt.Close()

	cases := []struct {
		input string
		want  string
	}{
		{"/雷达", ""},
		{"/雷达 4题", "4题"},
		{"/雷达 速度", "速度"},
		{"/雷达 claude", "claude"},
		{"/雷达 国产", "国产"},
		{"/模型雷达 gemini", "gemini"},
	}
	for _, tc := range cases {
		cmd, ok := rt.resolveCoreDirectCommand(context.Background(), tc.input)
		if !ok || cmd.Kind != directCommandRadar || cmd.RadarSubcommand != tc.want {
			t.Fatalf("resolve %q = (%#v, %v), want sub=%q", tc.input, cmd, ok, tc.want)
		}
	}
	if _, ok := rt.resolveCoreDirectCommand(context.Background(), "/雷达呢"); ok {
		t.Fatal("/雷达呢 should not match radar command")
	}
}

func TestMultiPlatformRadarLiveBenchSpeedFourTaskAndCache(t *testing.T) {
	var liveBenchHits atomic.Int32
	var forceFail atomic.Bool

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if forceFail.Load() {
			http.Error(w, "upstream down", http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/data/20261106/table.csv":
			liveBenchHits.Add(1)
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write([]byte(strings.Join([]string{
				"model,long_agentic,reasoning,coding,browser,data_analysis,research,design",
				"gemini-4-neon,82.6,89.6,89.7,88.0,88.0,88.0,88.0",
				"claude-fable-5.2,82.9,88.8,79.2,86.0,86.0,86.0,86.0",
				"gpt-6.2-astra,70.8,91.6,91.9,87.0,87.0,87.0,87.0",
				"claude-opus-5.5,72.8,92.2,87.1,85.0,85.0,85.0,85.0",
				"gpt-6.2-sol,63.6,90.6,83.7,82.0,82.0,82.0,82.0",
				"gemini-4-hydrogen,61.8,88.6,78.5,80.0,80.0,80.0,80.0",
				"grok-4.7,58.0,88.0,81.0,78.0,78.0,78.0,78.0",
				"deepseek-v4.1-flash-1017,38.8,89.1,80.4,75.0,75.0,75.0,75.0",
				"glm-5.4,42.0,86.0,76.0,72.0,72.0,72.0,72.0",
				"kimi-k3.1-pro,38.7,91.1,67.8,72.0,72.0,72.0,72.0",
				"qwen4-max,46.6,92.2,69.8,76.0,76.0,76.0,76.0",
			}, "\n")))
		case "/data/20261106/categories.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Long Agentic":["long_agentic"],"Reasoning":["reasoning"],"Coding":["coding"],"Browser":["browser"],"Data Analysis":["data_analysis"],"Research":["research"],"Design":["design"],"_overall_weights":{"Long Agentic":2.0,"Coding":1.5,"Design":1.5}}`))
		case "/codex.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema":            "codex-four-task-results/1",
				"score_snapshot_at": "2026-12-08T04:03:44Z",
				"task_weights":      map[string]float64{"combined": 60, "pompeii": 45, "pelican": 22.5, "candy": 22.5},
				"models":            []string{"gpt-6.2-sol"},
				"model_names":       map[string]string{"gpt-6.2-sol": "GPT-6.2 Sol"},
				"rows": []map[string]any{{
					"model": "gpt-6.2-sol", "effort": "xhigh",
					"combined": map[string]any{"score": 100.0, "cost_usd": 0.40, "model_elapsed_seconds": 600.0},
					"pompeii":  map[string]any{"score100": 100.0, "cost_usd": 0.35, "model_elapsed_seconds": 420.0},
					"pelican":  map[string]any{"score": 100.0, "cost_usd": 0.20, "model_elapsed_seconds": 240.0},
					"candy":    map[string]any{"correct": true, "cost_usd": 0.10, "model_elapsed_seconds": 162.0},
				}},
			})
		case "/gemini.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"round": map[string]any{"published_at": "2026-12-08T08:57:46Z", "score_max": 150},
				"models": []map[string]any{
					{
						"id": "gemini-4-hydrogen", "name": "Gemini 4 Hydrogen",
						"variants": []map[string]any{
							{"effort": "high", "score": 140.0},
							{"effort": "xhigh", "score": 150.0},
						},
					},
					{
						"id": "gemini-4-neon", "name": "Gemini 4 Neon",
						"variants": []map[string]any{{"effort": "high", "score": 137.4}},
					},
				},
			})
		case "/speed":
			w.Header().Set("Content-Type", "application/json")
			win := r.URL.Query().Get("window")
			if win == "24h" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{
						{"model": "gemini-4-hydrogen", "outputTokS": 141.9, "requests": 219, "lowSample": false},
						{"model": "deepseek-flash", "outputTokS": 111.0, "requests": 155, "lowSample": false},
						{"model": "claude-opus-5-5", "outputTokS": 98.4, "requests": 250, "lowSample": false},
						{"model": "claude-fable-5-2", "outputTokS": 100.8, "requests": 83, "lowSample": false},
						{"model": "grok-4.7", "outputTokS": 68.0, "requests": 40, "lowSample": false},
						{"model": "local", "outputTokS": 500.0, "requests": 999, "lowSample": false},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"model": "gemini-4-neon", "outputTokS": 80.9, "requests": 327, "lowSample": false},
					{"model": "gpt-6.2-sol", "outputTokS": 43.2, "requests": 790, "lowSample": false},
					{"model": "gpt-6.2-astra", "outputTokS": 30.7, "requests": 202, "lowSample": false},
					{"model": "kimi-k3", "outputTokS": 59.0, "requests": 2, "lowSample": true},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rt := newIdleRuntime(t)
	rt.client = srv.Client()
	policy := opsPolicy{
		Enabled: true, RadarEnabled: true,
		RadarURL:          srv.URL + "/codex.json",
		RadarLiveBenchURL: srv.URL + "/data/20261106/table.csv",
		RadarGeminiURL:    srv.URL + "/gemini.json",
		RadarSpeedURL:     srv.URL + "/speed?window=5m&source=all",
	}

	decodeResult := func(res toolResult) string {
		var out struct {
			Result string `json:"result"`
		}
		if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
			t.Fatal(err)
		}
		return out.Result
	}

	// 1. Default overview `/雷达`
	res, err := rt.queryRadarWithArg(context.Background(), policy, "")
	if err != nil {
		t.Fatalf("overview radar failed: %v", err)
	}
	overview := decodeResult(res)
	for _, want := range []string{
		"📡 全平台模型雷达 · 综合天梯",
		"🥇 Gemini 4 Neon",
		"Claude Fable 5.2",
		"GPT-6.2 Astra",
		"Grok 4.7",
		"DeepSeek V4.1 Flash",
		"111 tok/s",
		"81 tok/s",
		"编码最强：GPT-6.2 Astra",
		"/雷达 4题",
	} {
		if !strings.Contains(overview, want) {
			t.Fatalf("overview missing %q:\n%s", want, overview)
		}
	}
	if liveBenchHits.Load() != 1 {
		t.Fatalf("expected 1 livebench hit, got %d", liveBenchHits.Load())
	}

	// Second call hits 5-minute memory cache without another HTTP request.
	if _, err := rt.queryRadarWithArg(context.Background(), policy, ""); err != nil {
		t.Fatalf("cached overview failed: %v", err)
	}
	if liveBenchHits.Load() != 1 {
		t.Fatalf("expected cache hit (1 total), got %d", liveBenchHits.Load())
	}

	// 2. Vendor filter `/雷达 claude` and `/雷达 国产`
	claudeRes, err := rt.queryRadarWithArg(context.Background(), policy, "claude")
	if err != nil {
		t.Fatalf("claude radar failed: %v", err)
	}
	claudeText := decodeResult(claudeRes)
	for _, want := range []string{"Anthropic / Claude", "Claude Fable 5.2", "101 tok/s", "Claude Opus 5.5", "98 tok/s", "CC MAX / Claude Cursor"} {
		if !strings.Contains(claudeText, want) {
			t.Fatalf("claude view missing %q:\n%s", want, claudeText)
		}
	}
	if strings.Contains(claudeText, "GPT-6.2") {
		t.Fatalf("non-claude model leaked into claude view:\n%s", claudeText)
	}

	cnRes, err := rt.queryRadarWithArg(context.Background(), policy, "国产")
	if err != nil {
		t.Fatalf("cn radar failed: %v", err)
	}
	cnText := decodeResult(cnRes)
	for _, want := range []string{"国产主力模型", "DeepSeek V4.1 Flash", "GLM-5.4", "Kimi K3.1 Pro", "Qwen4 Max"} {
		if !strings.Contains(cnText, want) {
			t.Fatalf("cn view missing %q:\n%s", want, cnText)
		}
	}

	// 3. Combined 4-task view `/雷达 4题` (OpenAI + Gemini on same 150-point benchmark)
	fourRes, err := rt.queryRadarWithArg(context.Background(), policy, "4题")
	if err != nil {
		t.Fatalf("four-task combined failed: %v", err)
	}
	fourText := decodeResult(fourRes)
	for _, want := range []string{"OpenAI + Gemini 同口径 IQ", "GPT-6.2 Sol xhigh  IQ 150", "Gemini 4 Hydrogen xhigh  IQ 150", "142 tok/s", "geminiradar.com"} {
		if !strings.Contains(fourText, want) {
			t.Fatalf("four-task combined missing %q:\n%s", want, fourText)
		}
	}

	// 4. Speed leaderboard `/雷达 速度`
	speedRes, err := rt.queryRadarWithArg(context.Background(), policy, "速度")
	if err != nil {
		t.Fatalf("speed leaderboard failed: %v", err)
	}
	speedText := decodeResult(speedRes)
	for _, want := range []string{"实时吐字速度", "🥇 Gemini 4 Hydrogen（Gemini） 142 tok/s", "DeepSeek Flash（DeepSeek） 111 tok/s"} {
		if !strings.Contains(speedText, want) {
			t.Fatalf("speed board missing %q:\n%s", want, speedText)
		}
	}
	if strings.Contains(speedText, "local") || strings.Contains(speedText, "500 tok/s") {
		t.Fatalf("noise model leaked into speed board:\n%s", speedText)
	}

	// 5. Stale cache fallback when upstream goes down
	rt.radarCacheMu.Lock()
	for k, v := range rt.radarCaches {
		v.fetchedAt = time.Now().Add(-10 * time.Minute)
		rt.radarCaches[k] = v
	}
	rt.radarCacheMu.Unlock()
	forceFail.Store(true)

	staleRes, err := rt.queryRadarWithArg(context.Background(), policy, "")
	if err != nil {
		t.Fatalf("expected stale cache fallback, got error: %v", err)
	}
	if !strings.Contains(decodeResult(staleRes), "暂用缓存快照") {
		t.Fatalf("stale fallback missing notice:\n%s", decodeResult(staleRes))
	}
}

func TestOPSGroupsCacheAndVendorGroupingSort(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"generated_at": "2026-12-08T13:00:00Z",
				"items": []map[string]any{
					{"group_name": "DeepSeek", "rate_multiplier": 0.08, "status": "operational", "status_source": "usage_window"},
					{"group_name": "GROK heavy", "rate_multiplier": 0.2, "status": "operational", "status_source": "usage_window"},
					{"group_name": "Gemini Ultra", "rate_multiplier": 0.55, "status": "operational", "status_source": "usage_window"},
					{"group_name": "CC MAX", "rate_multiplier": 1.1, "status": "observing", "status_source": "passive_monitor"},
					{"group_name": "ChatGPT 稳定", "rate_multiplier": 0.085, "status": "operational", "status_source": "passive_monitor"},
				},
			},
		})
	}))
	defer srv.Close()

	rt := newIdleRuntime(t)
	rt.client = srv.Client()
	rt.opsToken = "ops-secret"
	policy := opsPolicy{
		Enabled: true, StatusURL: srv.URL + "/api/ohlao/group-status?window=1h",
		StatusTitle: "渠道监控", RequestTimeoutSeconds: 5,
	}

	g1, err := rt.fetchOPSGroups(context.Background(), policy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.fetchOPSGroups(context.Background(), policy); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected OPS cache hit (1 request), got %d", hits.Load())
	}

	rendered := formatOPSAll(g1, policy)
	idxGPT := strings.Index(rendered, "ChatGPT 稳定")
	idxClaude := strings.Index(rendered, "CC MAX")
	idxGemini := strings.Index(rendered, "Gemini Ultra")
	idxGrok := strings.Index(rendered, "GROK heavy")
	idxDS := strings.Index(rendered, "DeepSeek")
	if !(idxGPT >= 0 && idxGPT < idxClaude && idxClaude < idxGemini && idxGemini < idxGrok && idxGrok < idxDS) {
		t.Fatalf("vendor ordering incorrect:\n%s", rendered)
	}
}
