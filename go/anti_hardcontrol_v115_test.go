package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGPTImageEditMultiSendsArrayAndFallsBackToComposite(t *testing.T) {
	pngBytes := encodeSolidPNG(t, 64, 64, color.NRGBA{100, 140, 220, 255})
	refURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	t.Run("multi-ref-image-array-succeeds", func(t *testing.T) {
		var receivedMultiCount int
		var sawSingleField bool
		service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/gpt/images/edits" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if err := r.ParseMultipartForm(4 * 1024 * 1024); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer r.MultipartForm.RemoveAll()
			receivedMultiCount = len(r.MultipartForm.File["image[]"])
			sawSingleField = len(r.MultipartForm.File["image"]) > 0
			writeJSON(w, http.StatusOK, map[string]any{
				"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString(pngBytes)}},
			})
		}))
		defer service.Close()

		rt := newGPTImageEditRuntime(t, service, false)
		res, err := rt.generateImageOnceWithRefs(t.Context(), "团照分镜", true, refURI, []string{refURI, refURI, refURI})
		if err != nil || len(res.Attachments) != 1 {
			t.Fatalf("expected multi-ref GPT edit to succeed, got err=%v res=%+v", err, res)
		}
		if receivedMultiCount != 3 || sawSingleField {
			t.Fatalf("expected 3 image[] parts and 0 single image part, got multi=%d single=%v", receivedMultiCount, sawSingleField)
		}
	})

	t.Run("multi-ref-400-falls-back-to-composite-sheet", func(t *testing.T) {
		var calls atomic.Int32
		var sawComposite bool
		service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/gpt/images/edits" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if err := r.ParseMultipartForm(4 * 1024 * 1024); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer r.MultipartForm.RemoveAll()
			step := calls.Add(1)
			if step == 1 && len(r.MultipartForm.File["image[]"]) == 2 {
				http.Error(w, `{"error":"array image[] unsupported"}`, http.StatusBadRequest)
				return
			}
			if files := r.MultipartForm.File["image"]; len(files) == 1 {
				f, _ := files[0].Open()
				raw, _ := io.ReadAll(f)
				_ = f.Close()
				sawComposite = bytes.Equal(raw, pngBytes)
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString(pngBytes)}},
			})
		}))
		defer service.Close()

		rt := newGPTImageEditRuntime(t, service, false)
		res, err := rt.generateImageOnceWithRefs(t.Context(), "团照分镜", true, refURI, []string{refURI, refURI})
		if err != nil || len(res.Attachments) != 1 {
			t.Fatalf("expected fallback to composite ref to succeed, got err=%v", err)
		}
		if calls.Load() != 2 || !sawComposite {
			t.Fatalf("expected 2 calls with composite fallback, calls=%d sawComposite=%v", calls.Load(), sawComposite)
		}
	})
}

func TestEnsemblePromptFrontLoadsStoryboardAndDiverseShotTypes(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	mediaDir := filepath.Join(t.TempDir(), "media")
	_ = os.MkdirAll(mediaDir, 0o750)
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir
	seedEnsembleTestRoster(t, rt, mediaDir)

	shotTypes := map[string]bool{}
	ratios := map[string]bool{}
	for i := 0; i < 6; i++ {
		run := runRecord{
			ID:               "run-shot-" + itoa(i),
			ConversationRef:  "conv-shot",
			ConversationKind: "group",
			SenderRef:        "user-shot",
			PersonaID:        "doubao",
			AgentInstanceID:  "inst-shot",
			Transport:        "qq_official",
			MemoryNamespace:  "ns",
			IsMentionBot:     true,
			CreatedAt:        time.Now().UTC().Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
		}
		plan, err := rt.prepareVisualGeneration(context.Background(), run, "来张女团团照", "image", 0)
		if err != nil {
			t.Fatalf("round %d prepareVisualGeneration failed: %v", i, err)
		}
		if len(plan.EnsembleReferences) < 5 {
			t.Fatalf("expected EnsembleReferences populated, got %d", len(plan.EnsembleReferences))
		}
		sbIdx := strings.Index(plan.Prompt, "【本次合影构图与实拍分镜")
		idIdx := strings.Index(plan.Prompt, "多角色外貌特征参考表")
		if sbIdx < 0 || idIdx < 0 || sbIdx >= idIdx {
			t.Fatalf("storyboard must appear before reference sheet table: sb=%d id=%d prompt=%s", sbIdx, idIdx, plan.Prompt)
		}
		shotTypes[plan.Variables["shotType"]] = true
		ratios[plan.Variables["aspectRatio"]] = true
	}
	if len(shotTypes) < 3 {
		t.Fatalf("expected diverse ensemble shot archetypes across runs, got %+v", shotTypes)
	}
	if len(ratios) < 2 {
		t.Fatalf("expected aspect ratio variety instead of locked 16:9, got %+v", ratios)
	}
}

func TestIndependentVisualSceneRespectsTimeOfDayAndPreservesEnsembleLayout(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	mediaDir := filepath.Join(t.TempDir(), "media")
	_ = os.MkdirAll(mediaDir, 0o750)
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir
	seedEnsembleTestRoster(t, rt, mediaDir)

	lateNight := time.Date(2026, 12, 8, 2, 15, 0, 0, shanghaiTime)
	for seed := uint64(0); seed < 32; seed++ {
		sc, ok := rt.configStore.pickIndependentVisualSceneAt("doubao", true, seed, nil, lateNight)
		if !ok {
			t.Fatal("expected scene at 02:15")
		}
		if strings.Contains(sc.ScenePrompt, "碧海蓝天") || strings.Contains(sc.ScenePrompt, "日光") || strings.Contains(sc.LightingHint, "午后") {
			t.Fatalf("02:15 picked glaring daytime scene %q (%s)", sc.Name, sc.ScenePrompt)
		}
	}

	noon := time.Date(2026, 12, 8, 13, 0, 0, 0, shanghaiTime)
	for seed := uint64(0); seed < 32; seed++ {
		sc, ok := rt.configStore.pickIndependentVisualSceneAt("doubao", true, seed, nil, noon)
		if !ok {
			t.Fatal("expected scene at 13:00")
		}
		if strings.Contains(sc.Name, "夜景") || strings.Contains(sc.Name, "夏夜") || strings.Contains(sc.ScenePrompt, "天幕串灯") {
			t.Fatalf("13:00 picked nighttime scene %q (%s)", sc.Name, sc.ScenePrompt)
		}
	}

	// Ensemble prepareVisualGeneration keeps archetype action/camera intact when visual_scenes picks a scene.
	run := runRecord{PersonaID: "doubao", ConversationKind: "group", IsMentionBot: true}
	plan, err := rt.prepareVisualGeneration(context.Background(), run, "拍张姐妹团照", "image", 0)
	if err != nil {
		t.Fatal(err)
	}
	matchedArchetype := false
	for _, arc := range ensembleShotArchetypes {
		if plan.Variables["shotType"] == arc.Name && plan.Variables["action"] == arc.Action && plan.Variables["camera"] == arc.Camera {
			matchedArchetype = true
			break
		}
	}
	if !matchedArchetype {
		t.Fatalf("visual_scenes overwrote ensemble action/camera: vars=%+v", plan.Variables)
	}
}

func TestHasDanglingEnglishTagSuffixAllowsNormalWords(t *testing.T) {
	allowed := []string{
		"今天跑一下 docker",
		"帮我看看 nginx",
		"去问下 claude",
		"直接用 golang",
		"改下 python",
	}
	for _, sample := range allowed {
		if hasDanglingEnglishTagSuffix(sample) {
			t.Fatalf("normal trailing word falsely stripped: %q", sample)
		}
		if got := sanitizeDanglingOrLeakedReply("cmei", sample); got != sample {
			t.Fatalf("sanitize altered normal text %q -> %q", sample, got)
		}
	}
	if !hasDanglingEnglishTagSuffix("系统异常 prompt") || !hasDanglingEnglishTagSuffix("C妹 tsund") {
		t.Fatalf("expected leaked prompt tag suffix to still be cleaned")
	}
}

func TestSeedIdolPersonaTuningV17ClearsOverridesAndUpdatesSharedWorldbook(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	idols := []struct{ id, name string }{
		{"doubao", "豆包"}, {"doubao-ai", "豆包AI"}, {"dafeiyu", "大肥鱼"},
		{"hajimi", "哈吉米"}, {"cmei", "C妹"}, {"gmei", "G妹"},
		{"xiaoman", "小助理"}, {"kmei", "K妹"}, {"aqi", "阿栖"},
		{"luna-lab", "露娜"},
	}
	for _, item := range idols {
		_, _ = rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO personas (id, namespace, name, personality, created_at, updated_at) VALUES (?, 'default', ?, 'test', ?, ?)`,
			item.id, item.name, now, now,
		)
		_, _ = rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES (?, ?, ?)`,
			item.id, `{"maxReplyChars":110,"visualPromptOverride":"恒定保留亮红色针织大围巾与女仆裙异色瞳"}`, now,
		)
	}
	_, _ = rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO worldbooks (id, namespace, name, description, enabled, priority, created_at, updated_at)
		 VALUES ('wb-book-ai-girlgroup', 'default', 'AI 女团共享世界书', 'desc', 1, 90, ?, ?)`,
		now, now,
	)
	_, _ = rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO worldbook_book_entries (id, book_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective, priority, position, insertion_order, token_budget, created_at, updated_at)
		 VALUES ('wbe-ai-girlgroup-sisters', 'wb-book-ai-girlgroup', '[]', '[]', '女团全员互认背景', '旧版亮红大围巾与28岁高颧骨微方颌', 1, 1, 0, 90, 'after_char', 0, 420, ?, ?)`,
		now, now,
	)

	_, _ = rt.configStore.db.Exec(`DELETE FROM integration_settings WHERE id = ?`, idolPersonaTuningV17MarkerID)

	for round := 0; round < 2; round++ {
		tx, err := rt.configStore.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := seedIdolPersonaTuningV17(tx, now); err != nil {
			_ = tx.Rollback()
			t.Fatalf("seedIdolPersonaTuningV17 round %d failed: %v", round, err)
		}
		_ = tx.Commit()
	}

	for _, item := range idols {
		var raw string
		if err := rt.configStore.db.QueryRow(`SELECT profile_json FROM persona_runtime_profiles WHERE persona_id = ?`, item.id).Scan(&raw); err != nil {
			t.Fatalf("query %s profile failed: %v", item.id, err)
		}
		if strings.Contains(raw, "visualPromptOverride") || strings.Contains(raw, "亮红色针织大围巾") {
			t.Fatalf("persona %s still holds stale visualPromptOverride: %s", item.id, raw)
		}
	}

	var wbContent string
	if err := rt.configStore.db.QueryRow(`SELECT content FROM worldbook_book_entries WHERE id = 'wbe-ai-girlgroup-sisters'`).Scan(&wbContent); err != nil {
		t.Fatal(err)
	}
	for _, old := range []string{"亮红大围巾", "鲸鱼女仆装", "异色瞳", "28岁高颧骨"} {
		if strings.Contains(wbContent, old) {
			t.Fatalf("worldbook still has outdated cue %q: %s", old, wbContent)
		}
	}
	for _, want := range []string{"红色细发夹", "纯紫罗兰色大杏瞳", "K妹", "阿栖"} {
		if !strings.Contains(wbContent, want) {
			t.Fatalf("worldbook missing updated cue %q: %s", want, wbContent)
		}
	}
}

func TestExplicitEdgeVoiceNotHijackedByFish(t *testing.T) {
	var fishCalled atomic.Int32
	fishSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fishCalled.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer fishSrv.Close()
	t.Setenv("ERDAI_FISH_API_KEY", "fish-key-present")

	rt := newCompleteManagementRuntime(t)
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, rt.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "fish", "ttsApiBase": fishSrv.URL,
		"ttsPersonaIds": []string{"doubao"}, "ttsMaxChars": 260,
	})
	_, _ = rt.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
		PersonaID: "doubao",
		Engine:    "edge",
		VoiceID:   "zh-CN-XiaoxiaoNeural",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	})

	_ = rt.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-edge-stay", EventID: "evt-edge-stay", Transport: "webchat", ConversationKind: "private", PersonaID: "doubao"},
		"发语音跟我说句话",
		agentReply{Text: "早上好呀，今天太阳挺大的。"},
	)
	if fishCalled.Load() != 0 {
		t.Fatalf("explicit edge persona setting was hijacked to Fish TTS (%d calls)", fishCalled.Load())
	}
}
