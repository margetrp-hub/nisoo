package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func floatPointer(value float64) *float64 { return &value }

func timePointer(value time.Time) *time.Time { return &value }

func TestAffiliatePointsQueryAliasRoutesDirectly(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	if _, err := runtime.configStore.db.Exec("UPDATE integration_settings SET config_json = json_set(config_json, '$.enabled', json('true')) WHERE id = 'affiliate_policy'"); err != nil {
		t.Fatalf("enable affiliate_policy for test: %v", err)
	}
	command, ok := runtime.resolveCoreDirectCommand(context.Background(), "/积分查询")
	if !ok || command.Kind != directCommandAffiliatePoints {
		t.Fatalf("/积分查询 route = %#v, %v", command, ok)
	}
}

func TestDurableJobSlashCommandsStayExplicit(t *testing.T) {
	cases := []struct {
		message, action, id, goal string
	}{
		{message: "/任务 每天早上九点检查渠道", action: "create", goal: "每天早上九点检查渠道"},
		{message: "/长期任务 发现异常就提醒我", action: "create", goal: "发现异常就提醒我"},
		{message: "/暂停任务 job-123", action: "pause", id: "job-123"},
		{message: "/继续任务 job-123", action: "resume", id: "job-123"},
		{message: "/取消任务 job-123", action: "cancel", id: "job-123"},
		{message: "/重试任务 job-123", action: "retry", id: "job-123"},
		{message: "/批准任务 job-123", action: "approve", id: "job-123"},
		{message: "/任务改为 job-123 每天十点检查渠道", action: "update", id: "job-123", goal: "每天十点检查渠道"},
	}
	for _, tt := range cases {
		command, ok := parseDurableJobCommand(tt.message)
		if !ok || command.Kind != directCommandDurableJob || command.DurableJobAction != tt.action || command.DurableJobID != tt.id || command.DurableJobGoal != tt.goal {
			t.Fatalf("parse %q = %#v, %v", tt.message, command, ok)
		}
	}
	for _, message := range []string{"帮我每天检查渠道", "任务完成了吗", "暂停一下这个话题"} {
		if _, ok := parseDurableJobCommand(message); ok {
			t.Fatalf("ordinary prose was treated as durable command: %q", message)
		}
	}
}

func TestRewardsCommandAliasesRouteDirectly(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	if _, err := runtime.configStore.db.Exec("UPDATE integration_settings SET config_json = json_set(config_json, '$.enabled', json('true')) WHERE id = 'affiliate_policy'"); err != nil {
		t.Fatalf("enable affiliate_policy for test: %v", err)
	}
	for message, want := range map[string]string{
		"/签到":   directCommandCheckIn,
		"/积分兑换": directCommandPointsRedeem,
		"/抽奖":   directCommandLottery,
	} {
		command, ok := runtime.resolveCoreDirectCommand(context.Background(), message)
		if !ok || command.Kind != want {
			t.Fatalf("%s route = %#v, %v; want %s", message, command, ok, want)
		}
	}
}

func TestAddressedBareAliasRoutesDirectly(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	command, ok := runtime.resolveAddressedCoreDirectCommand(context.Background(), "雷达")
	if !ok || command.Kind != directCommandRadar {
		t.Fatalf("addressed bare radar route = %#v, %v", command, ok)
	}
	if _, ok := runtime.resolveAddressedCoreDirectCommand(context.Background(), "雷达呢"); ok {
		t.Fatal("ordinary addressed sentence was treated as a radar command")
	}
}

func TestOPSFormatsAllGroupsAndOneDetailedGroup(t *testing.T) {
	updated := time.Date(2026, 8, 3, 6, 21, 0, 0, time.UTC)
	groups := []opsGroup{
		{
			Name: "Codex_GPT", RateMultiplier: floatPointer(0.15), CurrentStatus: "operational",
			SuccessRate24H: floatPointer(100), AverageLatencyMS: floatPointer(10200),
			UpdatedAt: timePointer(updated), Timeline: []opsTimelinePoint{
				{Status: "operational"}, {Status: "degraded"}, {Status: "error"},
			},
		},
		{Name: "default", RateMultiplier: floatPointer(0), CurrentStatus: "error", UpdatedAt: timePointer(updated)},
	}
	policy := opsPolicy{
		StatusTitle: "分组检测", TimelinePoints: 5,
		EvaluationWindowMinutes: 5,
		ShowMultiplierNote:      true, GroupMultipliers: map[string]float64{},
	}

	all := formatOPSAll(groups, policy)
	for _, expected := range []string{
		"📡 分组检测  08-03 14:21",
		"🟢 Codex_GPT  可用  0.15x",
		"🔴 default  暂不可用  0x",
		"倍率越低越便宜",
		"/渠道查看，单组发 /名称，评分发 /雷达",
	} {
		if !strings.Contains(all, expected) {
			t.Fatalf("all-groups output missing %q:\n%s", expected, all)
		}
	}

	detail := formatOPSGroup(groups[0], policy)
	for _, expected := range []string{
		"📊 Codex_GPT 状态", "5分钟评估：可用", "近24h成功率：100.0%",
		"平均延迟：10.2s", "🔴🟡🟢", "最近15分钟·单格=5分钟", "倍率：0.15x",
	} {
		if !strings.Contains(detail, expected) {
			t.Fatalf("group output missing %q:\n%s", expected, detail)
		}
	}
}

func TestOPSStatusIconsDistinguishEvaluationStates(t *testing.T) {
	tests := []struct {
		status string
		icon   string
		label  string
	}{
		{status: "operational", icon: "🟢", label: "可用"},
		{status: "degraded", icon: "🟡", label: "波动"},
		{status: "observing", icon: "⚪", label: "观察中"},
		{status: "error", icon: "🔴", label: "暂不可用"},
		{status: "failed", icon: "🔴", label: "暂不可用"},
		{status: "unavailable", icon: "🔴", label: "暂不可用"},
	}
	for _, tt := range tests {
		icon, label := formatOPSEvaluation(tt.status)
		if icon != tt.icon || label != tt.label {
			t.Fatalf("formatOPSEvaluation(%q) = %q, %q; want %q, %q", tt.status, icon, label, tt.icon, tt.label)
		}
	}
}

func TestFormatOPSAllOmitsUnmonitoredGroups(t *testing.T) {
	rate := 0.08
	text := formatOPSAll([]opsGroup{
		{Name: "No Probe", RateMultiplier: &rate, CurrentStatus: "observing", StatusSource: "account_capacity", StatusReason: "no_probe_configured"},
		{Name: "Stale Probe", RateMultiplier: &rate, CurrentStatus: "observing", StatusSource: "active_probe", StatusReason: "probe_stale"},
		{Name: "Healthy", RateMultiplier: &rate, CurrentStatus: "operational", StatusSource: "account_capacity", StatusReason: "available_accounts"},
	}, opsPolicy{StatusTitle: "分组检测", ShowMultiplierNote: true})
	if strings.Contains(text, "No Probe") {
		t.Fatalf("unmonitored group leaked into /渠道 output: %s", text)
	}
	for _, want := range []string{"Stale Probe", "Healthy"} {
		if !strings.Contains(text, want) {
			t.Fatalf("configured group %q missing from /渠道 output: %s", want, text)
		}
	}
}

func TestFormatOPSAllUsesPassiveTenMinuteTimeline(t *testing.T) {
	rate := 0.08
	firstRate := 0.70
	secondRate := 0.02
	latestRate := 0.03
	text := formatOPSAll([]opsGroup{
		{
			Name: "ChatGPT 标准", RateMultiplier: &rate, CurrentStatus: "error",
			StatusSource: "passive_monitor", StatusReason: "passive_error_warning",
			MonitorErrorRate: floatPointer(0.602),
			Timeline: []opsTimelinePoint{
				{Status: "degraded", Requests: 50, ErrorRate: &firstRate},
				{Status: "operational", Requests: 100, ErrorRate: &secondRate},
				{Status: "operational", Requests: 100, ErrorRate: &latestRate},
			},
		},
	}, opsPolicy{StatusTitle: "渠道监控", ShowMultiplierNote: true})
	for _, expected := range []string{
		"📡 渠道监控",
		"🟢 ChatGPT 标准  可用  可用率 97.0%  0.08x  🟡🟢🟢",
		"倍率越低越便宜",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("passive output missing %q:\n%s", expected, text)
		}
	}
}

func TestLatestPassiveWindowFallsBackToAggregateWithoutTimeline(t *testing.T) {
	rate := 0.08
	group := opsGroup{
		Name: "ChatGPT 标准", RateMultiplier: &rate, CurrentStatus: "degraded",
		StatusSource: "passive_monitor", MonitorErrorRate: floatPointer(0.091),
	}
	if got := currentOPSStatus(group); got != "degraded" {
		t.Fatalf("status fallback = %q", got)
	}
	if got := formatOPSAvailability(group); got != "可用率 90.9%" {
		t.Fatalf("availability fallback = %q", got)
	}
}

func TestOPSFiveMinuteWindowDoesNotFailOnOneSample(t *testing.T) {
	now := time.Date(2026, 8, 7, 1, 42, 0, 0, time.UTC)
	status, count := evaluateOPSWindow([]opsStatusSample{
		{Status: "operational", CheckedAt: now.Add(-2 * time.Minute)},
		{Status: "error", CheckedAt: now},
	}, "operational")
	if status != "operational" || count != 2 {
		t.Fatalf("transient evaluation = %q, %d", status, count)
	}
}

func TestOPSFiveMinuteWindowRequiresContinuousFailure(t *testing.T) {
	now := time.Date(2026, 8, 7, 1, 42, 0, 0, time.UTC)
	samples := []opsStatusSample{
		{Status: "error", CheckedAt: now.Add(-4 * time.Minute)},
		{Status: "error", CheckedAt: now},
	}
	if status, _ := evaluateOPSWindow(samples, "operational"); status != "observing" {
		t.Fatalf("short failure = %q", status)
	}
	if status, _ := evaluateOPSWindow(samples, "error"); status != "error" {
		t.Fatalf("continuous failure = %q", status)
	}
}

func TestRadarFormattingUsesEligibleRollingSamples(t *testing.T) {
	updated := time.Date(2026, 8, 3, 6, 48, 0, 0, time.UTC)
	payload := radarPayload{UpdatedAt: updated, Window: "rolling_24h", Models: []radarModel{
		{Label: "GPT-5.6 Sol medium", Group: "GPT-5.6 Sol", Average: floatPointer(8.8), Count: 122},
		{Label: "GPT-5.6 Sol ultra", Group: "GPT-5.6 Sol", Average: floatPointer(9.9), Count: 2},
		{Label: "GPT-5.6 Terra max", Group: "GPT-5.6 Terra", Average: floatPointer(8.5), Count: 19},
		{Label: "GPT-5.6 Luna max", Group: "GPT-5.6 Luna", Average: floatPointer(8), Count: 46},
		{Label: "DeepSeek V4 Flash max", Group: "DeepSeek V4 Flash", Average: floatPointer(9.5), Count: 200},
	}}
	policy := opsPolicy{
		RadarMinimumSamples:      5,
		RadarFamilyOrder:         []string{"GPT-5.6 Sol", "GPT-5.6 Terra", "GPT-5.6 Luna"},
		RadarRecommendationOrder: []string{"复杂任务", "日常开发", "轻量任务"},
		RadarRecommendations: map[string]string{
			"复杂任务": "GPT-5.6 Terra", "日常开发": "GPT-5.6 Sol", "轻量任务": "GPT-5.6 Luna",
		},
	}

	text, err := formatRadar(payload, policy, "codex-radar.roixw.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"🥇 GPT-5.6 Sol medium  8.8分 · 122样本",
		"🥈 GPT-5.6 Terra max  8.5分 · 19样本",
		"🥉 GPT-5.6 Luna max  8分 · 46样本",
		"复杂任务：gpt-5.6-terra · 推理档 max  8.5分",
		"数据更新于 08-03 14:48 · 近24h滚动 · 样本≥5",
		"数据来源：Codex 雷达 codex-radar.roixw.com",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("radar output missing %q:\n%s", expected, text)
		}
	}
	if strings.Contains(text, "Sol ultra") || strings.Contains(text, "DeepSeek") {
		t.Fatalf("ineligible radar model leaked into output:\n%s", text)
	}
}

func TestRadarFormattingUsesCodexRadarIntelligenceMetrics(t *testing.T) {
	updated := time.Date(2026, 8, 9, 4, 32, 0, 0, time.UTC)
	payload := radarPayload{SourceUpdatedAt: updated, Runs24HTotal: 1246, Points: []radarModel{
		{Model: "gpt-5.6-sol", Effort: "xhigh", IQ: floatPointer(106.4), AveragePriceUSD: floatPointer(6.32), AverageMinutes: floatPointer(25), Runs24H: 39},
		{Model: "gpt-5.6-sol", Effort: "low", IQ: floatPointer(77.1), AveragePriceUSD: floatPointer(2), AverageMinutes: floatPointer(11), Runs24H: 44},
		{Model: "gpt-5.6-terra", Effort: "max", IQ: floatPointer(94.6), AveragePriceUSD: floatPointer(3.84), AverageMinutes: floatPointer(31), Runs24H: 47},
		{Model: "gpt-5.6-luna", Effort: "max", IQ: floatPointer(92.9), AveragePriceUSD: floatPointer(0.47), AverageMinutes: floatPointer(33), Runs24H: 70},
		{Model: "gpt-5.5", Effort: "xhigh", IQ: floatPointer(90.4), AveragePriceUSD: floatPointer(5.75), AverageMinutes: floatPointer(23), Runs24H: 64},
		{Model: "deepseek-v4-flash", Effort: "max", IQ: floatPointer(79.3), AveragePriceUSD: floatPointer(0.10), AverageMinutes: floatPointer(28), Runs24H: 146},
	}}
	policy := opsPolicy{RadarMinimumSamples: 5, RadarFamilyOrder: []string{
		"GPT-5.6 Sol", "GPT-5.6 Terra", "GPT-5.6 Luna", "GPT-5.5", "DeepSeek V4 Flash",
	}}

	text, err := formatRadar(payload, policy, "api.codexradar.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"📡 Codex 雷达 · 智力效率",
		"🥇 GPT-5.6 Sol xhigh  IQ 106.4 · $6.32 · 25分钟 · 39次",
		"GPT-5.6 Terra max  IQ 94.6 · $3.84 · 31分钟 · 47次",
		"GPT-5.6 Luna max  IQ 92.9 · $0.47 · 33分钟 · 70次",
		"近24小时 1246 次 · 08-09 12:32",
		"数据来源：CodexRadar api.codexradar.com",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("metrics output missing %q:\n%s", expected, text)
		}
	}
	if strings.Contains(text, "Sol low") || strings.Contains(text, "按任务推荐") {
		t.Fatalf("metrics output contains an inferior effort or inferred recommendation:\n%s", text)
	}
}

func TestRadarFormattingIncludesGPT6Astra(t *testing.T) {
	payload := radarPayload{
		SourceUpdatedAt: time.Date(2026, 9, 5, 5, 42, 42, 0, time.UTC),
		Runs24HTotal:    18,
		Points: []radarModel{{
			Model: "gpt-6-astra", Effort: "max", IQ: floatPointer(133.33),
			Total: 18, AveragePriceUSD: floatPointer(5.14), AverageMinutes: floatPointer(24.56), Runs24H: 18,
		}},
	}
	text, err := formatRadar(payload, opsPolicy{
		RadarMinimumSamples: 5,
		RadarFamilyOrder:    []string{"GPT-6 Astra"},
	}, "api.codexradar.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"GPT-6 Astra max", "IQ 133.3", "18题", "api.codexradar.com"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("Astra radar output missing %q:\n%s", expected, text)
		}
	}
}

func TestRadarFormattingUsesBenchmarkCoverageInsteadOfRecentRuns(t *testing.T) {
	payload := radarPayload{Runs24HTotal: 9, Points: []radarModel{
		{Model: "gpt-5.6-sol", Effort: "xhigh", IQ: floatPointer(106.4), AveragePriceUSD: floatPointer(6.32), Total: 336, Runs24H: 2},
		{Model: "gpt-5.6-terra", Effort: "max", IQ: floatPointer(95), AveragePriceUSD: floatPointer(3.84), Total: 336, Runs24H: 3},
		{Model: "gpt-5.6-luna", Effort: "max", IQ: floatPointer(90), AveragePriceUSD: floatPointer(0.47), Total: 336, Runs24H: 4},
	}}
	policy := opsPolicy{RadarMinimumSamples: 5, RadarFamilyOrder: []string{
		"GPT-5.6 Sol", "GPT-5.6 Terra", "GPT-5.6 Luna",
	}}

	text, err := formatRadar(payload, policy, "api.codexradar.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"336题", "24h 2次", "🎯 直接结论"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("production-shaped radar output missing %q:\n%s", expected, text)
		}
	}
}

func TestRadarFailureReplyDoesNotExposeTechnicalDetails(t *testing.T) {
	technical := errors.New("dial tcp 10.0.0.1: secret-token")
	reply := radarFailureReply(technical)
	if strings.Contains(reply, "10.0.0.1") || strings.Contains(reply, "secret-token") || strings.Contains(reply, "dial tcp") {
		t.Fatalf("radar failure reply leaked technical details: %q", reply)
	}
}

func TestSlashCommandCandidateIsBounded(t *testing.T) {
	for _, value := range []string{"/渠道", "/Codex_GPT", "/雷达"} {
		if !isSlashCommand(value) {
			t.Fatalf("expected slash command: %q", value)
		}
	}
	for _, value := range []string{"渠道", "/渠道\n/雷达", "/" + strings.Repeat("a", 121)} {
		if isSlashCommand(value) {
			t.Fatalf("unexpected slash command: %q", value)
		}
	}
}

func TestOPSStatusSkillIsBoundToDoubao(t *testing.T) {
	store, err := openCoreConfigStore(filepath.Join(t.TempDir(), "core.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var personas string
	if err = store.db.QueryRow("SELECT persona_ids_json FROM skills WHERE id = 'ops-status'").Scan(&personas); err != nil {
		t.Fatal(err)
	}
	if personas != `["doubao"]` {
		t.Fatalf("OPS persona binding = %s", personas)
	}
}

func TestFetchOPSGroupsSupportsOhlaoWrappedItemsAndHeaderAuth(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ohlao/group-status" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("token") != "" {
			t.Fatalf("ohlao group-status leaked token in query string: %q", r.URL.RawQuery)
		}
		if r.Header.Get("X-Ops-Status-Token") != "ops-header-secret" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"generated_at": "2026-12-08T13:00:00Z",
				"items": []map[string]any{
					{
						"group_name": "ChatGPT 稳定", "rate_multiplier": 0.085,
						"status": "operational", "status_source": "usage_window", "status_reason": "no_probe_configured",
						"monitor_window_minutes": 60, "window_key": "1h", "monitor_requests": 274,
						"monitor_error_rate": 0.036, "p90_ttft_ms": 8500.0,
						"timeline": []map[string]any{
							{"status": "idle"}, {"status": "degraded"}, {"status": "operational"},
						},
					},
					{
						"group_name": "DeepSeek", "rate_multiplier": 0.08,
						"status": "observing", "status_source": "account_capacity", "status_reason": "no_probe_configured",
					},
				},
			},
		})
	}))
	defer srv.Close()

	rt := newIdleRuntime(t)
	rt.client = srv.Client()
	rt.opsToken = "ops-header-secret"
	policy := opsPolicy{
		Enabled: true, StatusURL: srv.URL + "/api/ohlao/group-status?window=1h",
		StatusTitle: "渠道监控", CardPageURL: "https://ohlao.cfd/monitor/cards",
		ShowMultiplierNote: true, TimelinePoints: 3, RequestTimeoutSeconds: 5,
	}
	setTestIntegration(t, rt.configStore.db, "ops_policy", policy)

	res, err := rt.queryOPSNative(context.Background(), "")
	if err != nil {
		t.Fatalf("queryOPSNative all failed: %v", err)
	}
	var out struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"📡 渠道监控  12-08 21:00",
		"🟢 ChatGPT 稳定  可用  可用率 96.4%  0.085x  ⬜🟡🟢",
		"🌐 实时看板：ohlao.cfd/monitor/cards",
	} {
		if !strings.Contains(out.Result, want) {
			t.Fatalf("all output missing %q:\n%s", want, out.Result)
		}
	}
	if humanized := humanizeSearchReply(out.Result); !strings.Contains(humanized, "🌐 实时看板：ohlao.cfd/monitor/cards") {
		t.Fatalf("humanizeSearchReply stripped card page label:\n%s", humanized)
	}
	if strings.Contains(out.Result, "DeepSeek") {
		t.Fatalf("unmonitored account_capacity group leaked:\n%s", out.Result)
	}

	detailRes, err := rt.queryOPSNative(context.Background(), "ChatGPT 稳定")
	if err != nil {
		t.Fatalf("queryOPSNative single failed: %v", err)
	}
	if err := json.Unmarshal([]byte(detailRes.Content), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"近1小时状态：可用", "近1小时可用率 96.4%", "首字P90延迟：8.5s", "⬜🟡🟢"} {
		if !strings.Contains(out.Result, want) {
			t.Fatalf("detail output missing %q:\n%s", want, out.Result)
		}
	}
}

func TestQueryOPSNativeFallsBackToCardPageURLWhenStatusURLBlank(t *testing.T) {
	rt := newIdleRuntime(t)
	setTestIntegration(t, rt.configStore.db, "ops_policy", map[string]any{
		"enabled": true, "statusUrl": "", "statusTitle": "渠道监控",
		"cardPageUrl": "https://ohlao.cfd/monitor/cards",
	})
	res, err := rt.queryOPSNative(context.Background(), "")
	if err != nil {
		t.Fatalf("expected graceful fallback, got error: %v", err)
	}
	if !strings.Contains(res.Content, "ohlao.cfd/monitor/cards") {
		t.Fatalf("fallback missing cardPageUrl: %s", res.Content)
	}
}

func TestQueryRadarSupportsFourTaskBenchmarkAndLiveSpeed(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/data/codex-four-task-results.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema":            "codex-four-task-results/1",
				"round_id":          "codex-four-repeat-oauth-20261207",
				"score_snapshot_at": "2026-12-08T04:03:44Z",
				"score_max":         150,
				"task_weights":      map[string]float64{"combined": 60, "pompeii": 45, "pelican": 22.5, "candy": 22.5},
				"models":            []string{"gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-terra", "gpt-6-luna"},
				"model_names": map[string]string{
					"gpt-6.2-sol":   "GPT-6.2 Sol",
					"gpt-6.2-astra": "GPT-6.2 Astra",
					"gpt-6.1-terra": "GPT-6.1 Terra",
					"gpt-6-luna":    "GPT-6 Luna",
				},
				"rows": []map[string]any{
					{
						"model": "gpt-6.2-sol", "effort": "max",
						"combined": map[string]any{"score": 100.0, "cost_usd": 0.60, "model_elapsed_seconds": 900.0},
						"pompeii":  map[string]any{"score100": 100.0, "cost_usd": 0.50, "model_elapsed_seconds": 600.0},
						"pelican":  map[string]any{"score": 100.0, "cost_usd": 0.30, "model_elapsed_seconds": 500.0},
						"candy":    map[string]any{"correct": true, "cost_usd": 0.17, "model_elapsed_seconds": 346.0},
					},
					{
						"model": "gpt-6.2-sol", "effort": "xhigh",
						"combined": map[string]any{"score": 100.0, "cost_usd": 0.40, "model_elapsed_seconds": 600.0},
						"pompeii":  map[string]any{"score100": 100.0, "cost_usd": 0.35, "model_elapsed_seconds": 420.0},
						"pelican":  map[string]any{"score": 100.0, "cost_usd": 0.20, "model_elapsed_seconds": 240.0},
						"candy":    map[string]any{"correct": true, "cost_usd": 0.10, "model_elapsed_seconds": 162.0},
					},
					{
						"model": "gpt-6.2-astra", "effort": "max",
						"combined": map[string]any{"score": 100.0, "cost_usd": 3.00, "model_elapsed_seconds": 1800.0},
						"pompeii":  map[string]any{"score100": 100.0, "cost_usd": 2.48, "model_elapsed_seconds": 1200.0},
						"pelican":  map[string]any{"score": 100.0, "cost_usd": 1.00, "model_elapsed_seconds": 600.0},
						"candy":    map[string]any{"correct": true, "cost_usd": 1.00, "model_elapsed_seconds": 564.0},
					},
					{
						"model": "gpt-6.1-terra", "effort": "max",
						"combined": map[string]any{"score": 90.0, "cost_usd": 0.30, "model_elapsed_seconds": 800.0},
						"pompeii":  map[string]any{"score100": 80.0, "cost_usd": 0.25, "model_elapsed_seconds": 700.0},
						"pelican":  map[string]any{"score": 80.0, "cost_usd": 0.15, "model_elapsed_seconds": 400.0},
						"candy":    map[string]any{"correct": true, "cost_usd": 0.10, "model_elapsed_seconds": 230.0},
					},
					{
						"model": "gpt-6-luna", "effort": "xhigh",
						"combined": map[string]any{"score": 70.0, "cost_usd": 0.03, "model_elapsed_seconds": 600.0},
						"pompeii":  map[string]any{"score100": 60.0, "cost_usd": 0.02, "model_elapsed_seconds": 500.0},
						"pelican":  map[string]any{"score": 60.0, "cost_usd": 0.01, "model_elapsed_seconds": 300.0},
						"candy":    map[string]any{"correct": true, "cost_usd": 0.01, "model_elapsed_seconds": 286.0},
					},
				},
			})
		case "/speed":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"model": "gpt-6.2-sol", "outputTokS": 39.6, "lowSample": false},
					{"model": "gpt-6.2-astra", "outputTokS": 29.4, "lowSample": false},
					{"model": "gpt-6-luna", "outputTokS": 99.0, "lowSample": true},
				},
			})
		case "/speed-fail":
			http.Error(w, "down", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rt := newIdleRuntime(t)
	rt.client = srv.Client()

	// Use stale RadarFamilyOrder to verify automatic generation fallback.
	policy := opsPolicy{
		Enabled: true, RadarEnabled: true,
		RadarURL:            srv.URL + "/data/codex-four-task-results.json",
		RadarSpeedURL:       srv.URL + "/speed",
		RadarMinimumSamples: 5,
		RadarFamilyOrder:    []string{"GPT-5.6 Sol"},
	}
	res, err := rt.queryRadar(context.Background(), policy)
	if err != nil {
		t.Fatalf("queryRadar four-task failed: %v", err)
	}
	var out struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"🥇 GPT-6.2 Sol xhigh  IQ 150 · $1.05 · 23.7分钟 · 40 tok/s",
		"🥈 GPT-6.2 Astra max  IQ 150 · $7.48 · 69.4分钟 · 29 tok/s",
		"🥉 GPT-6.1 Terra max  IQ 130.5 · $0.80 · 35.5分钟",
		"· 能力优先：GPT-6.2 Sol xhigh（IQ 150）",
		"· 日常均衡：GPT-6.1 Terra max（IQ 130.5 · $0.8）",
		"· 预算优先：GPT-6 Luna xhigh（IQ 105 · $0.07）",
		"📊 四题复测基准 · 5档位 · 12-08 12:03",
		"（含实时吐字速度）",
	} {
		if !strings.Contains(out.Result, want) {
			t.Fatalf("four-task radar output missing %q:\n%s", want, out.Result)
		}
	}
	if strings.Contains(out.Result, "99 tok/s") {
		t.Fatalf("lowSample speed leaked into radar output:\n%s", out.Result)
	}

	// Verify graceful degradation when speed API returns 500.
	policy.RadarSpeedURL = srv.URL + "/speed-fail"
	res2, err := rt.queryRadar(context.Background(), policy)
	if err != nil {
		t.Fatalf("queryRadar should degrade gracefully when speed fails: %v", err)
	}
	if err := json.Unmarshal([]byte(res2.Content), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Result, "🥇 GPT-6.2 Sol xhigh  IQ 150 · $1.05 · 23.7分钟") || strings.Contains(out.Result, "含实时吐字速度") {
		t.Fatalf("unexpected degraded radar output:\n%s", out.Result)
	}
}

func TestRadarModelBetterStrictTotalOrderNoCycle(t *testing.T) {
	models := []radarModel{
		{Label: "A", Average: floatPointer(150), AveragePriceUSD: floatPointer(1.05), OutputTokS: floatPointer(40), Count: 4},
		{Label: "B", Average: floatPointer(150), AveragePriceUSD: floatPointer(7.48), OutputTokS: floatPointer(50), Count: 4},
		{Label: "C", Average: floatPointer(150), AveragePriceUSD: nil, OutputTokS: floatPointer(45), Count: 4},
		{Label: "D", Average: floatPointer(150), AveragePriceUSD: nil, AverageMinutes: floatPointer(10), OutputTokS: nil, Count: 4},
		{Label: "E", Average: floatPointer(150), AveragePriceUSD: floatPointer(1.05), AverageMinutes: floatPointer(5), OutputTokS: floatPointer(30), Count: 4},
		{Label: "F", Average: nil, Count: 4},
	}
	for i := range models {
		if radarModelBetter(models[i], models[i]) {
			t.Fatalf("irreflexivity violated for %s", models[i].Label)
		}
		for j := range models {
			ij := radarModelBetter(models[i], models[j])
			ji := radarModelBetter(models[j], models[i])
			if ij && ji {
				t.Fatalf("asymmetry violated for %s vs %s", models[i].Label, models[j].Label)
			}
			for k := range models {
				jk := radarModelBetter(models[j], models[k])
				ik := radarModelBetter(models[i], models[k])
				if ij && jk && !ik {
					t.Fatalf("transitivity violated: %s < %s < %s but !(%s < %s)",
						models[i].Label, models[j].Label, models[k].Label, models[i].Label, models[k].Label)
				}
			}
		}
	}
}

func TestAddressedChatDoesNotTriggerLiveOPSFetch(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"items":[{"group_name":"ChatGPT 稳定","status":"operational","status_source":"usage_window"}]}}`))
	}))
	defer srv.Close()

	rt := newDormantRuntime(t)
	defer rt.Close()
	rt.client = srv.Client()
	rt.opsToken = "ops-secret-token"
	setTestIntegration(t, rt.configStore.db, "ops_policy", opsPolicy{
		Enabled:               true,
		StatusURL:             srv.URL + "/api/ohlao/group-status",
		RequestTimeoutSeconds: 5,
	})

	// Ordinary addressed chat text must NEVER fire a live HTTP request when cache is cold.
	if _, ok := rt.resolveAddressedCoreDirectCommand(context.Background(), "帮我看一下这段代码"); ok {
		t.Fatal("ordinary addressed chat matched direct command")
	}
	if hits.Load() != 0 {
		t.Fatalf("ordinary addressed chat triggered %d live OPS HTTP fetches, want 0", hits.Load())
	}

	// Explicit slash command for a real group name still fetches and matches.
	cmd, ok := rt.resolveCoreDirectCommand(context.Background(), "/ChatGPT 稳定")
	if !ok || cmd.Kind != directCommandOPSGroup || cmd.Group != "ChatGPT 稳定" {
		t.Fatalf("explicit slash group command failed: cmd=%+v ok=%v", cmd, ok)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 live OPS fetch for explicit slash command, got %d", hits.Load())
	}

	// Once cached, addressed bare group name matches from cache with 0 additional HTTP requests.
	cmd2, ok2 := rt.resolveAddressedCoreDirectCommand(context.Background(), "ChatGPT 稳定")
	if !ok2 || cmd2.Kind != directCommandOPSGroup || hits.Load() != 1 {
		t.Fatalf("cached addressed group match = (%+v, %v) hits=%d", cmd2, ok2, hits.Load())
	}
}
