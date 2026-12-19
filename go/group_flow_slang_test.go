package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGroupFlowAssessmentAndFatigue(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()

	// Quiet room + interest keyword boosts score within clamp bounds.
	quietFlow := assessGroupFlow(now, []RecalledGroupEvent{
		{Role: "user", OccurredAt: now.Add(-10 * time.Minute)},
	}, []string{"奶茶", "自拍"}, "今天谁喝奶茶呀")
	if quietFlow.DensityLevel != "quiet" || !quietFlow.InterestMatched || quietFlow.Multiplier <= 1.0 || quietFlow.Multiplier > 1.35 {
		t.Fatalf("unexpected quietFlow = %+v", quietFlow)
	}

	// Hot chat + consecutive bot replies triggers fatigue cooldown.
	var hotEvents []RecalledGroupEvent
	for i := 0; i < 10; i++ {
		role := "user"
		if i >= 8 {
			role = "assistant"
		}
		hotEvents = append(hotEvents, RecalledGroupEvent{
			Role:       role,
			OccurredAt: now.Add(-time.Duration(10-i) * 15 * time.Second),
		})
	}
	hotFlow := assessGroupFlow(now, hotEvents, []string{"奶茶"}, "刷屏刷屏")
	if hotFlow.DensityLevel != "hot" || hotFlow.ConsecutiveBot != 2 || hotFlow.Multiplier >= 0.7 || hotFlow.Multiplier < 0.45 {
		t.Fatalf("unexpected hotFlow = %+v", hotFlow)
	}
}

func TestGroupSlangLexiconCaptureCapAndAPI(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	// Event-driven capture via explicit colloquial phrase.
	rt.configStore.detectAndCaptureGroupSlang("grp-alpha", "记住群梗：yyds就是永远的神")
	prompt := rt.configStore.compileGroupSlangPromptSection("grp-alpha", "今天大肥鱼 yyds")
	if !strings.Contains(prompt, "yyds（永远的神）") {
		t.Fatalf("expected slang prompt to contain captured slang, got %q", prompt)
	}
	if len([]rune(prompt)) > maxGroupSlangPromptRunes {
		t.Fatalf("slang prompt exceeded rune budget: %d", len([]rune(prompt)))
	}

	// Hard cap of 60 entries per group.
	for i := 0; i < 72; i++ {
		if _, err := rt.configStore.upsertGroupSlang(groupSlangEntry{
			GroupRef: "grp-cap",
			Term:     fmt.Sprintf("梗%02d", i),
			Meaning:  fmt.Sprintf("含义%02d", i),
			HitCount: 1,
		}); err != nil {
			t.Fatalf("upsert slang #%d: %v", i, err)
		}
	}
	items, err := rt.configStore.listGroupSlang("grp-cap", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != maxGroupSlangPerGroup {
		t.Fatalf("expected group slang cap %d, got %d", maxGroupSlangPerGroup, len(items))
	}

	// Management API POST / GET / DELETE round-trip.
	rec := managementRequest(t, rt, http.MethodPost, "/api/v1/group-slang", map[string]any{
		"groupRef": "grp-api",
		"term":     "摸鱼王",
		"meaning":  "指天天划水的人",
	}, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/group-slang = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Data groupSlangEntry `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Data.ID == "" {
		t.Fatalf("decode created slang failed: %v %s", err, rec.Body.String())
	}

	recGet := managementRequest(t, rt, http.MethodGet, "/api/v1/group-slang?groupRef=grp-api", nil, "admin")
	if recGet.Code != http.StatusOK || !strings.Contains(recGet.Body.String(), "摸鱼王") {
		t.Fatalf("GET /api/v1/group-slang = %d %s", recGet.Code, recGet.Body.String())
	}

	recDel := managementRequest(t, rt, http.MethodDelete, "/api/v1/group-slang/"+created.Data.ID, nil, "admin")
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/group-slang = %d %s", recDel.Code, recDel.Body.String())
	}
}

func TestStickerAntiRepeatAndTagMatch(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"stk-tea.png", "stk-sleep.png"} {
		if err := os.WriteFile(filepath.Join(rt.mediaDir, f), tinyValidPNG, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rt.configStore.upsertPersonaSticker(personaStickerRecord{
		ID: "stk-tea", PersonaID: "doubao", Emotion: "happy", Label: "喝奶茶",
		Tags: []string{"奶茶", "快乐水"}, StorageName: "stk-tea.png", MimeType: "image/png", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaSticker(personaStickerRecord{
		ID: "stk-sleep", PersonaID: "doubao", Emotion: "happy", Label: "摸鱼躺平",
		Tags: []string{"摸鱼", "困了"}, StorageName: "stk-sleep.png", MimeType: "image/png", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	_, id1, ok := rt.pickStickerAttachmentWithContext("doubao", "happy", "grp-stk", "喝奶茶开心", "好耶", false)
	if !ok || id1 != "stk-tea" {
		t.Fatalf("expected tag-matched stk-tea, got ok=%v id=%q", ok, id1)
	}
	rt.recordRecentStickerUse("grp-stk", id1, time.Now().UTC())

	_, id2, ok := rt.pickStickerAttachmentWithContext("doubao", "happy", "grp-stk", "再来一张", "嘿嘿", false)
	if !ok || id2 != "stk-sleep" {
		t.Fatalf("expected anti-repeat fallback to stk-sleep, got ok=%v id=%q", ok, id2)
	}
}

func TestGroupPeerImpressionHintBudget(t *testing.T) {
	t.Parallel()
	hint := compileGroupPeerImpressionHint(
		&RelationshipState{Intimacy: 78, ReplyCount: 14, InteractionCount: 25},
		&RelationshipPulse{Ready: true, HoursSinceInteraction: 96, RecentInteractions: 2},
	)
	if hint == "" {
		t.Fatal("expected non-empty impression hint")
	}
	if len([]rune(hint)) > 120 {
		t.Fatalf("hint exceeded 120 runes: %d", len([]rune(hint)))
	}
	if strings.Contains(strings.ToLower(hint), "intimacy") || strings.Contains(hint, "78") {
		t.Fatalf("hint leaked internal telemetry: %q", hint)
	}
}
