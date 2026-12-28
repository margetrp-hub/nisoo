package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// The 主动关怀 switch must mean something: scheduled theater runs and
// non-forced proactive care both honor enabled/quiet/daily-cap/spacing,
// while an explicit manual (force) trigger still works.
func TestCompanionProactivePolicyGates(t *testing.T) {
	rt := newTestSwarmRuntime(t)
	defer rt.Close()
	ctx := context.Background()
	// 2026-12-28 10:00 Asia/Shanghai = 02:00 UTC, outside default quiet hours.
	daytime := time.Date(2026, 12, 28, 2, 0, 0, 0, time.UTC)
	// 2026-12-28 23:45 Asia/Shanghai = 15:45 UTC, inside quiet hours.
	quiet := time.Date(2026, 12, 28, 15, 45, 0, 0, time.UTC)

	// Default policy: disabled. Both paths skip.
	res, err := rt.triggerCompanionDailyTheater(ctx, daytime, false)
	if err != nil || res["skipped"] != true || res["reason"] != "disabled" {
		t.Fatalf("theater disabled: res=%v err=%v", res, err)
	}
	res, err = rt.triggerCompanionProactiveCare(ctx, "", "", "", daytime, false)
	if err != nil || res["skipped"] != true || res["reason"] != "disabled" {
		t.Fatalf("care disabled: res=%v err=%v", res, err)
	}

	// Manual force still delivers even while the switch is off.
	res, err = rt.triggerCompanionProactiveCare(ctx, "", "", "", daytime, true)
	if err != nil || res["skipped"] == true || res["text"] == "" {
		t.Fatalf("care forced: res=%v err=%v", res, err)
	}

	// Enable: quiet hours still block scheduled runs.
	pol := defaultCompanionTheaterPolicy()
	pol.Enabled = true
	if _, err := rt.configStore.saveCompanionTheaterPolicy(pol); err != nil {
		t.Fatalf("save policy: %v", err)
	}
	res, err = rt.triggerCompanionDailyTheater(ctx, quiet, false)
	if err != nil || res["reason"] != "quiet_hours" {
		t.Fatalf("theater quiet: res=%v err=%v", res, err)
	}
	res, err = rt.triggerCompanionProactiveCare(ctx, "", "", "", quiet, false)
	if err != nil || res["reason"] != "quiet_hours" {
		t.Fatalf("care quiet: res=%v err=%v", res, err)
	}

	// Daytime scheduled run fires once, then spacing blocks an immediate
	// second run, and the daily cap blocks after MaxPerDay.
	res, err = rt.triggerCompanionDailyTheater(ctx, daytime, false)
	if err != nil || res["skipped"] != false {
		t.Fatalf("theater daytime: res=%v err=%v", res, err)
	}
	// Pin UpdatedAt to the fake run time so the spacing check is
	// deterministic regardless of when the test executes.
	pol, _ = rt.configStore.loadCompanionTheaterPolicy()
	pol.UpdatedAt = daytime.Format(companionSortableTimeFormat)
	raw, _ := json.Marshal(pol)
	if _, err := rt.configStore.db.Exec(
		`UPDATE integration_settings SET config_json = ? WHERE id = ?`,
		string(raw), dailyTheaterPolicyIntegrationKey,
	); err != nil {
		t.Fatalf("pin policy UpdatedAt: %v", err)
	}
	res, err = rt.triggerCompanionDailyTheater(ctx, daytime.Add(30*time.Minute), false)
	if err != nil || res["reason"] != "too_soon" {
		t.Fatalf("theater spacing: res=%v err=%v", res, err)
	}
	// Simulate the quota already spent today.
	pol, _ = rt.configStore.loadCompanionTheaterPolicy()
	pol.TodayCount = pol.MaxPerDay
	pol.LastRunDate = daytime.In(shanghaiLocation).Format("2006-01-02")
	if _, err := rt.configStore.saveCompanionTheaterPolicy(pol); err != nil {
		t.Fatalf("save policy cap: %v", err)
	}
	res, err = rt.triggerCompanionDailyTheater(ctx, daytime.Add(5*time.Hour), false)
	if err != nil || res["reason"] != "daily_limit_reached" {
		t.Fatalf("theater cap: res=%v err=%v", res, err)
	}
}
