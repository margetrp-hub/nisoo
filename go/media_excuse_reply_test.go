package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMediaExcuseDynamicModelReplyForGroupPhotoAndSelfie(t *testing.T) {
	path, db := newTestCoreConfig(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := openCoreConfigStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var capturedSystems []string
	var callCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		if len(body.Messages) > 0 {
			capturedSystems = append(capturedSystems, body.Messages[0].Content)
		}
		callCount++
		reply := "姐妹们这会儿都各回各屋敷面膜啦，明天凑齐了再拍大合照给你~"
		if callCount > 1 {
			reply = "刚洗完脸素颜呢手机也不在手边，先陪我打字聊会儿嘛！"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": reply}},
			},
		})
	}))
	defer srv.Close()

	rt := &AgentRuntime{
		configStore: store,
		testMediaExcuseTargets: []runtimeProviderTarget{
			{
				EndpointID:     "mock-excuse-llm",
				Provider:       "openai",
				Protocol:       "openai_compatible",
				Model:          "mock-chat",
				APIBase:        srv.URL,
				APIKey:         "test-key",
				TimeoutSeconds: 5,
			},
		},
	}

	run := runRecord{PersonaID: "dafeiyu", ConversationRef: "qq:direct:test-excuse"}
	gotGroup, code := rt.naturalFailureReplyForRun(
		context.Background(),
		run,
		"来个你们团照",
		errors.New("media generation outcome is uncertain; automatic resubmission is disabled"),
	)
	if code != "image_generation_failed" {
		t.Fatalf("code = %q, want image_generation_failed", code)
	}
	if !strings.Contains(gotGroup, "面膜") || mediaExcuseLooksRobotic(gotGroup) {
		t.Fatalf("unexpected group excuse reply = %q", gotGroup)
	}

	gotSelfie := rt.mediaExcuseReplyForRun(context.Background(), run, "发张你的自拍照看看", "image-unavailable", imageUnavailableReplyOptions())
	if !strings.Contains(gotSelfie, "洗完脸") || mediaExcuseLooksRobotic(gotSelfie) {
		t.Fatalf("unexpected selfie excuse reply = %q", gotSelfie)
	}

	if len(capturedSystems) != 2 {
		t.Fatalf("expected 2 LLM calls, got %d", len(capturedSystems))
	}
	if !strings.Contains(capturedSystems[0], "大肥鱼") || !strings.Contains(capturedSystems[0], "北京时间") || !strings.Contains(capturedSystems[0], "group_photo") {
		t.Fatalf("first system prompt missing expected context: %s", capturedSystems[0])
	}
	if !strings.Contains(capturedSystems[1], "selfie") || !strings.Contains(capturedSystems[1], "面膜") {
		t.Fatalf("second system prompt missing selfie/recent avoidance context: %s", capturedSystems[1])
	}
}

func TestMediaExcuseFiltersRoboticModelOutputAndFallsBackNaturally(t *testing.T) {
	path, db := newTestCoreConfig(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := openCoreConfigStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "抱歉，现在接不上生图，图片通道暂时不可用。"}},
			},
		})
	}))
	defer srv.Close()

	rt := &AgentRuntime{
		configStore: store,
		testMediaExcuseTargets: []runtimeProviderTarget{
			{
				EndpointID:     "mock-robotic-llm",
				Provider:       "openai",
				Protocol:       "openai_compatible",
				Model:          "mock-chat",
				APIBase:        srv.URL,
				APIKey:         "test-key",
				TimeoutSeconds: 5,
			},
		},
	}

	reply := rt.mediaExcuseReplyForRun(
		context.Background(),
		runRecord{PersonaID: "dafeiyu", ConversationRef: "qq:direct:robotic-filter"},
		"来个你们团照",
		"image_generation_unavailable",
		nil,
	)
	if reply == "" || mediaExcuseLooksRobotic(reply) {
		t.Fatalf("expected clean natural fallback when model returned robotic phrase, got %q", reply)
	}
}

func TestMediaExcuseFiltersLegacySQLiteSeedReplies(t *testing.T) {
	path, db := newTestCoreConfig(t)
	if _, err := db.Exec(`INSERT OR REPLACE INTO persona_samples
		(id, persona_id, scene_tags_json, relationship_stage, emotion, context, candidate_replies_json, forbidden_expressions_json, source, weight, enabled, created_at, updated_at)
		VALUES ('legacy-bad-1', 'doubao', '["runtime:image_generation_unavailable"]', '', '', 'old bad', '["现在接不上生图。"]', '[]', 'legacy-test', 10, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := openCoreConfigStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	rt := &AgentRuntime{configStore: store}
	for range 12 {
		reply := rt.mediaExcuseReplyForRun(
			context.Background(),
			runRecord{PersonaID: "doubao", ConversationRef: "qq:direct:legacy-seed"},
			"来个你们团照",
			"image_generation_unavailable",
			[]string{"现在接不上生图。"},
		)
		if strings.Contains(reply, "接不上") || strings.Contains(reply, "生图") || mediaExcuseLooksRobotic(reply) {
			t.Fatalf("legacy robotic phrase leaked through: %q", reply)
		}
	}
}

func TestNaturalFailureUncertainResubmissionClassifiesAsFailed(t *testing.T) {
	err := errors.New("media generation outcome is uncertain; automatic resubmission is disabled")
	_, code := naturalFailureReply("来个你们团照", err)
	if code != "image_generation_failed" {
		t.Fatalf("code = %q, want image_generation_failed", code)
	}

	rt := &AgentRuntime{}
	reply, runCode := rt.naturalFailureReplyForRun(
		context.Background(),
		runRecord{PersonaID: "dafeiyu", ConversationRef: "qq:direct:uncertain-run"},
		"来个你们团照",
		err,
	)
	if runCode != "image_generation_failed" {
		t.Fatalf("runCode = %q, want image_generation_failed", runCode)
	}
	if reply == "" || mediaExcuseLooksRobotic(reply) {
		t.Fatalf("expected non-robotic fallback reply, got %q", reply)
	}
}

func TestAllLifeFallbackPoolLinesPassRoboticCheck(t *testing.T) {
	personas := []string{"doubao", "dafeiyu", "hajimi", "cmei", "gmei", "xiaoman", "aqi", "unknown-persona"}
	kinds := []string{"group_photo", "selfie", "video", "quota_image", "quota_video", "image"}
	for _, pid := range personas {
		for _, kind := range kinds {
			var seen []string
			for range 6 {
				got := naturalLifeMediaExcuseFallback(pid, kind, seen)
				if got == "" || mediaExcuseLooksRobotic(got) {
					t.Fatalf("persona=%s kind=%s produced invalid/robotic fallback %q", pid, kind, got)
				}
				seen = append(seen, got)
			}
		}
	}
}

func TestMediaExcuseInjectsLiveStateAndRecentConversationContext(t *testing.T) {
	path, db := newTestCoreConfig(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := openCoreConfigStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	memStore := newTestMemoryGroupStore(t)
	mustInitMemoryGroupSchema(t, memStore)
	ctx := context.Background()

	run := runRecord{PersonaID: "dafeiyu", ConversationRef: "qq:direct:live-ctx-test"}
	conv := runtimeScopeFromRun(run).memoryConversationRef()
	baseNow := time.Now().UTC().Add(-2 * time.Minute)
	for i, ev := range []struct {
		role string
		text string
	}{
		{role: "user", text: "晚上吃了啥呀"},
		{role: "assistant", text: "刚啃了糖醋排骨配白米饭，香迷糊了"},
		{role: "user", text: "发张你的自拍"},
	} {
		if _, _, err := memStore.ObserveGroupEvent(ctx, GroupEventInput{
			ID:           "ctx-ev-" + string(rune('a'+i)),
			Conversation: conv,
			Sender:       "user-1",
			PersonaID:    "dafeiyu",
			Role:         ev.role,
			Text:         ev.text,
			OccurredAt:   baseNow.Add(time.Duration(i) * 10 * time.Second),
		}, time.Hour); err != nil {
			t.Fatal(err)
		}
	}

	var capturedSystem string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		if len(body.Messages) > 0 {
			capturedSystem = body.Messages[0].Content
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "刚啃完排骨一手油呢，等我擦干净手过会儿再拍给你看呀~"}},
			},
		})
	}))
	defer srv.Close()

	rt := &AgentRuntime{
		configStore: store,
		memory:      memStore,
		testMediaExcuseTargets: []runtimeProviderTarget{
			{
				EndpointID:     "mock-live-ctx-llm",
				Provider:       "openai",
				Protocol:       "openai_compatible",
				Model:          "mock-chat",
				APIBase:        srv.URL,
				APIKey:         "test-key",
				TimeoutSeconds: 5,
			},
		},
	}

	card := rt.resolvePersonaCardV4ForRun(run, time.Now())
	reply := rt.mediaExcuseReplyForRun(ctx, run, "发张你的自拍", "image_generation_failed", nil)
	if !strings.Contains(reply, "排骨") || mediaExcuseLooksRobotic(reply) {
		t.Fatalf("unexpected reply: %q", reply)
	}
	if !strings.Contains(capturedSystem, "糖醋排骨") || !strings.Contains(capturedSystem, "白米饭") {
		t.Fatalf("system prompt missing recent dialogue context: %s", capturedSystem)
	}
	if strings.Contains(capturedSystem, "对方：发张你的自拍") {
		t.Fatalf("system prompt should deduplicate current trailing user message: %s", capturedSystem)
	}
	if card.LiveState.Activity != "" && !strings.Contains(capturedSystem, card.LiveState.Activity) {
		t.Fatalf("system prompt missing LiveState activity %q: %s", card.LiveState.Activity, capturedSystem)
	}
	if card.LiveState.Scene != "" && !strings.Contains(capturedSystem, card.LiveState.Scene) {
		t.Fatalf("system prompt missing LiveState scene %q: %s", card.LiveState.Scene, capturedSystem)
	}
	if !strings.Contains(capturedSystem, "留有余地") {
		t.Fatalf("non-quota failure system prompt missing soft leeway rule: %s", capturedSystem)
	}
}

func TestPlayfulBanterSamplesV16AndGuardLeeway(t *testing.T) {
	path, db := newTestCoreConfig(t)
	var skipMarkerCnt int
	if err := db.QueryRow(
		`SELECT count(*) FROM integration_settings WHERE id = ?`,
		idolPersonaTuningV16MarkerID,
	).Scan(&skipMarkerCnt); err != nil || skipMarkerCnt != 0 {
		db.Close()
		t.Fatalf("expected v16 skipped on minimal base store, got %d err=%v", skipMarkerCnt, err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.Exec(
		`INSERT INTO personas (id, namespace, name, description, personality, post_history_instructions, created_at, updated_at)
		 VALUES ('dafeiyu', 'default', '大肥鱼', '大肥鱼设定', 'idol', 'template', ?, ?)`,
		now, now,
	); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := openCoreConfigStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var markerCnt int
	if err := store.db.QueryRow(
		`SELECT count(*) FROM integration_settings WHERE id = ?`,
		idolPersonaTuningV16MarkerID,
	).Scan(&markerCnt); err != nil || markerCnt != 1 {
		t.Fatalf("expected v16 tuning marker count = 1, got %d err=%v", markerCnt, err)
	}

	slugs := []string{"playful-dodge", "coy-tease", "banter-deflect", "soft-boundary"}
	for _, pid := range []string{"doubao", "xiaoman", "dafeiyu"} {
		for _, slug := range slugs {
			var sampleID string
			wantID := pid + "-idol-" + slug
			if err := store.db.QueryRow(
				`SELECT id FROM persona_samples WHERE id = ? AND source = 'ohlao/erdai-agent | idol-tuning-v16' AND enabled = 1`,
				wantID,
			).Scan(&sampleID); err != nil || sampleID != wantID {
				t.Fatalf("missing v16 sample %s: got %q err=%v", wantID, sampleID, err)
			}
		}
	}

	guard := naturalReplyGuard("先给我转一百万花花", nil)
	if !strings.Contains(guard, "俏皮糊弄") || !strings.Contains(guard, "绝不自作主张硬拒") {
		t.Fatalf("naturalReplyGuard missing playful dodge or continuous leeway rule: %s", guard)
	}
}
