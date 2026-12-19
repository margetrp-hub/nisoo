package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestClassifyProviderHTTPErrorAndCooldown(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{402, `{"error":{"code":"insufficient_balance"}}`, "insufficient_balance"},
		{429, `rate limit reached`, "rate_limited"},
		{403, `forbidden`, "auth_forbidden"},
		{404, `not found`, "model_not_found"},
		{502, `{"error":{"message":"Upstream access forbidden"}}`, "auth_forbidden"},
		{503, `service unavailable`, "upstream_gateway"},
		{0, `provider returned HTTP 402`, "insufficient_balance"},
	}
	for _, tc := range cases {
		code, summary := classifyProviderHTTPError(tc.status, tc.body)
		if code != tc.want || summary == "" {
			t.Fatalf("classify(%d, %q) = (%q, %q), want %q", tc.status, tc.body, code, summary, tc.want)
		}
	}

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.reportUpstreamIssue("ohlao-gpt-image-2.5", "gpt-image-2.5", 402, "insufficient_balance")
	rt.reportUpstreamIssue("ohlao-gpt-image-2.5", "gpt-image-2.5", 402, "insufficient_balance")
	recent := rt.eventHub().Recent()
	if len(recent) != 1 || recent[0].Type != "upstream_alert" || recent[0].Severity != "critical" {
		t.Fatalf("expected single cooldown-guarded upstream alert, got %+v", recent)
	}
}

func TestObservabilityTrendsEndpointReturnsSeriesUsageAndAlerts(t *testing.T) {
	t.Parallel()
	rt := newManagementRuntime(t)
	now := time.Now().UTC()
	hourTS := now.Add(-1 * time.Hour).Format(time.RFC3339Nano)
	rt.modelAPIKey = "test-configured-key"
	insertTestEndpoint(t, rt.configStore.db, "broken-img", "gpt-image-2.5", []string{"image_generation"}, "media", "")
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_health (endpoint_id, healthy, latency_ms, error_rate, consecutive_failures, status_message, checked_at)
		VALUES ('broken-img', 0, 120, 1, 3, 'provider returned HTTP 402', ?)
		ON CONFLICT(endpoint_id) DO UPDATE SET healthy=0, status_message='provider returned HTTP 402'`, hourTS); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_health_samples (endpoint_id, healthy, latency_ms, error_rate, status_message, checked_at)
		VALUES ('broken-img', 1, 320, 0, '', ?), ('broken-img', 0, 180, 1, 'HTTP 402', ?)`, hourTS, hourTS); err != nil {
		t.Fatal(err)
	}
	if err := ensureProviderUsageTable(rt.configStore.db); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_usage_events (id, run_id, endpoint_id, provider, model, prompt_tokens, completion_tokens, total_tokens, estimated_cost, source, created_at)
		VALUES ('u1', 'r1', 'broken-img', 'fast', 'gpt-image-2.5', 120, 30, 150, 0.01, 'runtime', ?)`, hourTS); err != nil {
		t.Fatal(err)
	}

	rec := managementRequest(t, rt, http.MethodGet, "/api/v1/observability/trends", nil, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("trends status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data struct {
			LatencySeries []observabilityLatencyPoint  `json:"latencySeries"`
			DailyUsage    []observabilityDailyUsage    `json:"dailyUsage"`
			UsageTotals   observabilityDailyUsage      `json:"usageTotals"`
			Alerts        []observabilityUpstreamAlert `json:"alerts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data.LatencySeries) == 0 || body.Data.UsageTotals.TotalTokens != 150 {
		t.Fatalf("unexpected trends series/usage: %+v", body.Data)
	}
	if len(body.Data.Alerts) != 1 || body.Data.Alerts[0].Code != "insufficient_balance" {
		t.Fatalf("expected insufficient_balance alert, got %+v", body.Data.Alerts)
	}
}

func TestObservabilityTrendsIncludesTodayAndCurrentHour(t *testing.T) {
	t.Parallel()
	rt := newManagementRuntime(t)
	now := time.Now().UTC()
	if err := ensureProviderUsageTable(rt.configStore.db); err != nil {
		t.Fatal(err)
	}
	// Populate 25 consecutive hourly buckets (now-24h .. now) and 8 daily buckets (now-7d .. now)
	// so LIMIT 24 / LIMIT 7 with unaligned lookback would previously drop the current hour & today.
	for h := 0; h <= 24; h++ {
		ts := now.Truncate(time.Hour).Add(-time.Duration(h) * time.Hour).Add(5 * time.Minute).Format(time.RFC3339Nano)
		if _, err := rt.configStore.db.Exec(`
			INSERT INTO model_health_samples (endpoint_id, healthy, latency_ms, error_rate, status_message, checked_at)
			VALUES ('ep-trend', 1, 100, 0, '', ?)`, ts); err != nil {
			t.Fatal(err)
		}
	}
	for d := 0; d <= 7; d++ {
		dayTS := now.Truncate(24*time.Hour).AddDate(0, 0, -d).Add(1 * time.Hour).Format(time.RFC3339Nano)
		if _, err := rt.configStore.db.Exec(`
			INSERT INTO model_usage_events (id, run_id, endpoint_id, provider, model, prompt_tokens, completion_tokens, total_tokens, estimated_cost, source, created_at)
			VALUES (?, 'r-trend', 'ep-trend', 'fast', 'gpt-test', 10, 5, 15, 0.001, 'runtime', ?)`,
			"u-day-"+time.Duration(d).String(), dayTS); err != nil {
			t.Fatal(err)
		}
	}

	rec := managementRequest(t, rt, http.MethodGet, "/api/v1/observability/trends", nil, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("trends status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data struct {
			LatencySeries []observabilityLatencyPoint `json:"latencySeries"`
			DailyUsage    []observabilityDailyUsage   `json:"dailyUsage"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	wantHour := now.Truncate(time.Hour).Format("2006-01-02T15") + ":00Z"
	foundHour := false
	for _, pt := range body.Data.LatencySeries {
		if pt.Hour == wantHour {
			foundHour = true
			break
		}
	}
	if !foundHour {
		t.Fatalf("expected current hour %q in latencySeries, got %+v", wantHour, body.Data.LatencySeries)
	}
	wantDay := now.Format("2006-01-02")
	foundDay := false
	for _, item := range body.Data.DailyUsage {
		if item.Date == wantDay {
			foundDay = true
			break
		}
	}
	if !foundDay {
		t.Fatalf("expected today %q in dailyUsage, got %+v", wantDay, body.Data.DailyUsage)
	}
}
