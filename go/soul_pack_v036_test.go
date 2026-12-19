package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"erdai-agent-core/internal/voice"
)

func idleAdminRequest(t *testing.T, rt *AgentRuntime, method, path string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&body).Encode(payload); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, req.URL.Path) {
		t.Fatalf("route not handled: %s", path)
	}
	return rec
}

func TestExtractCompanionMoodTag(t *testing.T) {
	clean, code, label := extractCompanionMoodTag("今天写完好多代码呀 [mood:happy]")
	if clean != "今天写完好多代码呀" || code != "happy" || label != "心情很好" {
		t.Fatalf("unexpected mood tag parse: clean=%q code=%q label=%q", clean, code, label)
	}
	raw := "普通的一句话"
	c2, code2, _ := extractCompanionMoodTag(raw)
	if c2 != raw || code2 != "" {
		t.Fatalf("expected unchanged text when no mood tag present")
	}
}

func TestSleepReflectionExtractsPromisesIdempotently(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	if err := ensureCompanionSchema(rt.configStore.db); err != nil {
		t.Fatal(err)
	}
	sess, err := rt.configStore.createCompanionSession("erdai", "晚间聊天", "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.appendCompanionMessage(sess.ID, "user", "我明天要记得去寄快递，周五前还要交周报", "", nil, nil, nil, ""); err != nil {
		t.Fatal(err)
	}

	rep, err := rt.configStore.runSleepReflection(context.Background(), "erdai", "2026-12-01", true, false)
	if err != nil {
		t.Fatalf("runSleepReflection failed: %v", err)
	}
	if len(rep.ExtractedPromises) == 0 {
		t.Fatalf("expected promise extracted, got %+v", rep)
	}
	reminders, err := rt.configStore.listCompanionReminders("erdai", "pending", 20)
	if err != nil || len(reminders) == 0 {
		t.Fatalf("expected pending promise reminder stored, got len=%d err=%v", len(reminders), err)
	}
	// Running again must deduplicate the identical pending reminder.
	_, err = rt.configStore.runSleepReflection(context.Background(), "erdai", "2026-12-02", true, false)
	if err != nil {
		t.Fatal(err)
	}
	reminders2, _ := rt.configStore.listCompanionReminders("erdai", "pending", 20)
	if len(reminders2) != len(reminders) {
		t.Fatalf("expected idempotent promise reminders count=%d, got %d", len(reminders), len(reminders2))
	}
}

func TestDailyTheaterRateLimitAndPrivacyIsolation(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	// Seed a strictly private relationship memory that theater MUST NEVER leak.
	if err := ensureCompanionSchema(rt.configStore.db); err != nil {
		t.Fatal(err)
	}
	_, _ = rt.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
		PersonaID:  "erdai",
		Category:   "preference",
		Title:      "私密暗号",
		Content:    "SUPER_PRIVATE_PASSWORD_DO_NOT_LEAK",
		Importance: 5,
	})

	// Disabled by default
	resDisabled, err := rt.triggerCompanionDailyTheater(context.Background(), time.Date(2026, 12, 1, 14, 0, 0, 0, shanghaiLocation), false)
	if err != nil || resDisabled["skipped"] != true {
		t.Fatalf("expected theater disabled by default, got %+v err=%v", resDisabled, err)
	}

	putRes := idleAdminRequest(t, rt, http.MethodPut, "/api/v1/companion/theater/policy", map[string]any{
		"enabled":   true,
		"maxPerDay": 1,
	})
	if putRes.Code != http.StatusOK {
		t.Fatalf("PUT theater policy failed: %d %s", putRes.Code, putRes.Body.String())
	}

	daytime := time.Date(2026, 12, 1, 14, 0, 0, 0, shanghaiLocation)
	first, err := rt.triggerCompanionDailyTheater(context.Background(), daytime, false)
	if err != nil || first["skipped"] != false {
		t.Fatalf("expected first theater trigger to run, got %+v err=%v", first, err)
	}
	recent := rt.eventHub().Recent()
	if len(recent) == 0 || strings.Contains(recent[len(recent)-1].Text, "SUPER_PRIVATE_PASSWORD") {
		t.Fatalf("unexpected or leaky theater output: %+v", recent)
	}

	second, _ := rt.triggerCompanionDailyTheater(context.Background(), daytime, false)
	if second["skipped"] != true || second["reason"] != "daily_limit_reached" {
		t.Fatalf("expected daily limit enforced, got %+v", second)
	}
}

func TestEmotionSidecarTTSAndParalinguisticStrip(t *testing.T) {
	stripped := voice.StripParalinguisticTags("哼才没有想你呢 [laugh] 真的没有（轻笑）")
	if strings.Contains(stripped, "[laugh]") || strings.Contains(stripped, "（轻笑）") {
		t.Fatalf("expected paralinguistic tags stripped, got %q", stripped)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("RIFFFAKEWAVE"))
	}))
	defer srv.Close()

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.mediaDir = t.TempDir()
	t.Setenv("ERDAI_EMOTION_TTS_URL", srv.URL)

	res := idleAdminRequest(t, rt, http.MethodPost, "/api/v1/voice/tts", map[string]any{
		"text":      "早安呀 [laugh]",
		"engine":    "sidecar",
		"personaId": "erdai",
	})
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"engine":"sidecar"`) {
		t.Fatalf("expected sidecar TTS response, got %d %s", res.Code, res.Body.String())
	}

	// Simulate unreachable sidecar -> fallback without leaking literal tags.
	t.Setenv("ERDAI_EMOTION_TTS_URL", "http://127.0.0.1:1")
	t.Setenv("ERDAI_EDGE_TTS_WSS_URL", "ws://127.0.0.1:1")
	fallbackRes := idleAdminRequest(t, rt, http.MethodPost, "/api/v1/voice/tts", map[string]any{
		"text":      "哎呀 [sigh]",
		"engine":    "sidecar",
		"personaId": "erdai",
	})
	if fallbackRes.Code != http.StatusOK || !strings.Contains(fallbackRes.Body.String(), "browser_speech") {
		t.Fatalf("expected graceful fallback when sidecar unreachable, got %d %s", fallbackRes.Code, fallbackRes.Body.String())
	}
}

func TestProviderUsageAggregatesScopesAndFirstTokenLatency(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	rt.recordProviderUsageWithContext(
		runRecord{ID: "r1", PersonaID: "erdai", Transport: "qq_official"},
		"chat",
		runtimeProviderTarget{EndpointID: "ohlaoo-gpt-5.6-luna", Provider: "ohlaoo", Model: "gpt-5.6-luna"},
		chatUsage{PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150},
		240,
	)
	rt.recordProviderUsageWithContext(
		runRecord{ID: "r2", PersonaID: "xiaoman", Transport: "webchat"},
		"chat",
		runtimeProviderTarget{EndpointID: "ohlaoo-gpt-5.6-luna", Provider: "ohlaoo", Model: "gpt-5.6-luna"},
		chatUsage{PromptTokens: 200, CompletionTokens: 100, TotalTokens: 300},
		360,
	)
	summary, err := providerUsageForWindow(rt.configStore.db, 24, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if summary.AvgFirstTokenMS != 300 || len(summary.ByChannel) != 2 || len(summary.ByPersona) != 2 {
		t.Fatalf("unexpected usage summary dimensions: %+v", summary)
	}
}
