package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMuseMediaCapabilitiesAndBudgetLimits(t *testing.T) {
	t.Parallel()
	if !referenceImageCandidate(mediaProviderCandidate{
		Connection: providerConnectionConfig{Provider: "muse2api", Protocol: providerProtocolMuseMedia},
		Model:      "muse-image-2.0",
	}) {
		t.Fatal("expected muse-image-2.0 to be eligible for reference image generation")
	}
	if !referenceImageCandidate(mediaProviderCandidate{
		Connection: providerConnectionConfig{Provider: "custom-gateway", Protocol: "openai_compatible"},
		Model:      "muse-image",
	}) {
		t.Fatal("expected muse-image over openai_compatible to be eligible for reference image generation")
	}
	if referenceImageCandidate(mediaProviderCandidate{Model: "dall-e-3"}) {
		t.Fatal("dall-e-3 must remain ineligible for reference image generation")
	}

	// Muse video supports 1080p, 21:9, and 4-30s duration
	museReq := map[string]any{}
	if err := applyVideoGenerationOptions(museReq, "生成20秒 21:9 1080p电影感短片", "muse-video-2.0"); err != nil {
		t.Fatalf("muse-video-2.0 options failed: %v", err)
	}
	if museReq["duration"] != 20 || museReq["aspect_ratio"] != "21:9" || museReq["resolution"] != "1080p" {
		t.Fatalf("unexpected muse video options: %+v", museReq)
	}

	// Grok video retains 1080p guard and 10s clamp
	grokReq := map[string]any{}
	if err := applyVideoGenerationOptions(grokReq, "生成1080p视频", "grok-imagine-video"); err == nil {
		t.Fatal("expected grok-imagine-video to reject 1080p")
	}
	grokDurReq := map[string]any{}
	if err := applyVideoGenerationOptions(grokDurReq, "生成15秒横屏视频", "grok-imagine-video"); err != nil {
		t.Fatalf("grok duration options failed: %v", err)
	}
	if grokDurReq["duration"] != 10 {
		t.Fatalf("expected grok 15s clamped to 10s, got %v", grokDurReq["duration"])
	}

	longPrompt := strings.Repeat("分镜动作与光线描述；", 400) // ~10.8KB UTF-8
	if got := fitVideoProviderPromptForModel(longPrompt, "muse-video-2.0"); len([]byte(got)) != len([]byte(longPrompt)) {
		t.Fatalf("muse-video-2.0 should keep 10.8KB prompt intact, got %d bytes", len([]byte(got)))
	}
	if got := fitVideoProviderPromptForModel(longPrompt, "grok-imagine-video"); len([]byte(got)) > maxVideoPromptBytes {
		t.Fatalf("grok-imagine-video should clamp to 4000B, got %d bytes", len([]byte(got)))
	}
}

func TestMuseVideoGenerationUsesVideosRouteAndFallback(t *testing.T) {
	mp4 := testMP4()
	longStoryboard := "傍晚海边18秒竖屏微风回眸视频。" + strings.Repeat("镜头自然手持跟随发丝微动；", 200)

	runCase := func(t *testing.T, fallbackToGenerations bool) {
		t.Helper()
		var gotCreatePath string
		var gotDuration float64
		var gotPromptLen int
		var gotImagesCount int
		var srv *httptest.Server
		srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
				if fallbackToGenerations {
					http.NotFound(w, r)
					return
				}
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				gotCreatePath = r.URL.Path
				gotDuration, _ = body["duration"].(float64)
				p, _ := body["prompt"].(string)
				gotPromptLen = len([]byte(p))
				imgs, _ := body["images"].([]any)
				gotImagesCount = len(imgs)
				writeJSON(w, http.StatusOK, map[string]any{"task_id": "muse-vid-1", "status": "queued"})
			case r.Method == http.MethodPost && r.URL.Path == "/v1/videos/generations":
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				gotCreatePath = r.URL.Path
				gotDuration, _ = body["duration"].(float64)
				p, _ := body["prompt"].(string)
				gotPromptLen = len([]byte(p))
				imgs, _ := body["images"].([]any)
				gotImagesCount = len(imgs)
				writeJSON(w, http.StatusOK, map[string]any{"id": "muse-vid-1", "status": "queued"})
			case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/muse-vid-1":
				writeJSON(w, http.StatusOK, map[string]any{
					"id":     "muse-vid-1",
					"status": "succeeded",
					"output": map[string]any{"video_url": srv.URL + "/v1/media/clip.mp4"},
				})
			case r.Method == http.MethodGet && r.URL.Path == "/v1/media/clip.mp4":
				w.Header().Set("Content-Type", "video/mp4")
				_, _ = w.Write(mp4)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		rt := newIdleRuntime(t)
		rt.client = srv.Client()
		rt.mediaDir = filepath.Join(t.TempDir(), "media")
		rt.videoPollInterval = time.Millisecond
		t.Setenv("MUSE_TEST_KEY", "m2a_test_secret")

		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := rt.configStore.db.Exec(`
			INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
			VALUES ('conn-muse-test', 'muse2api', 'muse_media', ?, 'MUSE_TEST_KEY', '', 60, 1, ?, ?)`,
			srv.URL+"/v1", now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(`
			INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, pricing_source, pricing_checked_at, pricing_currency, quality_score, max_context_tokens, execution_kind, adapter_ref, priority, created_at, updated_at)
			VALUES ('ep-muse-video', 'muse2api', 'muse-video-2.0', 1, '["video_generation"]', 0, 0, '', '', 'USD', 0.92, 0, 'media', '', 99, ?, ?)`, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(`
			INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
			VALUES ('ep-muse-video', 'conn-muse-test', ?)`, now); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(`UPDATE integration_settings SET config_json = '{"enabled":true}' WHERE id = 'image_policy'`); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO integration_settings (id, config_json, updated_at) VALUES ('media_policy', '{"enabled":true,"mediaConnectionIds":["conn-muse-test"],"videoTimeoutSeconds":60}', ?)`, now); err != nil {
			t.Fatal(err)
		}

		res, err := rt.generateVideoAttempt(
			context.Background(),
			runRecord{ID: "run-muse-vid"},
			longStoryboard,
			"拍一段18秒9:16竖屏视频",
			testVideoPersonaAvatar,
			"op-muse-vid",
			0,
		)
		if err != nil {
			t.Fatalf("generateVideoAttempt failed: %v", err)
		}
		if len(res.Attachments) != 1 {
			t.Fatalf("expected 1 video attachment, got %d", len(res.Attachments))
		}
		wantPath := "/v1/videos"
		if fallbackToGenerations {
			wantPath = "/v1/videos/generations"
		}
		if gotCreatePath != wantPath {
			t.Fatalf("create path = %q, want %q", gotCreatePath, wantPath)
		}
		if gotDuration != 18 {
			t.Fatalf("duration = %v, want 18", gotDuration)
		}
		if gotPromptLen <= maxVideoPromptBytes {
			t.Fatalf("expected >4000B Muse prompt preserved, got %d", gotPromptLen)
		}
		if gotImagesCount != 1 {
			t.Fatalf("expected images array with 1 reference, got %d", gotImagesCount)
		}
	}

	t.Run("native_videos_route", func(t *testing.T) { runCase(t, false) })
	t.Run("fallback_videos_generations_route", func(t *testing.T) { runCase(t, true) })
}

func TestMuseImageGenerationPreservesModelAndSendsImagesArray(t *testing.T) {
	pngData, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(testVideoPersonaAvatar, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	b64PNG := base64.StdEncoding.EncodeToString(pngData)

	var gotModel string
	var gotPath string
	var gotImagesCount int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/images/generations" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotPath = r.URL.Path
			gotModel, _ = body["model"].(string)
			imgs, _ := body["images"].([]any)
			gotImagesCount = len(imgs)
			writeJSON(w, http.StatusOK, map[string]any{
				"data": []map[string]string{{"b64_json": b64PNG}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	rt := newIdleRuntime(t)
	rt.client = srv.Client()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	t.Setenv("MUSE_IMG_TEST_KEY", "m2a_img_secret")

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-muse-img', 'muse2api', 'muse_media', ?, 'MUSE_IMG_TEST_KEY', '', 60, 1, ?, ?)`,
		srv.URL+"/v1", now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, pricing_source, pricing_checked_at, pricing_currency, quality_score, max_context_tokens, execution_kind, adapter_ref, priority, created_at, updated_at)
		VALUES ('ep-muse-img', 'muse2api', 'muse-image-2.0', 1, '["image_generation"]', 0, 0, '', '', 'USD', 0.92, 0, 'media', '', 99, ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES ('ep-muse-img', 'conn-muse-img', ?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`UPDATE integration_settings SET config_json = '{"enabled":true}' WHERE id = 'image_policy'`); err != nil {
		t.Fatal(err)
	}
	// Explicitly keep grok-imagine-image as imageEditModel to verify Muse model is NOT overwritten.
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO integration_settings (id, config_json, updated_at) VALUES ('media_policy', '{"enabled":true,"mediaConnectionIds":["conn-muse-img"],"imageEditModel":"grok-imagine-image"}', ?)`, now); err != nil {
		t.Fatal(err)
	}

	res, err := rt.generateImageOnceWithRefs(
		context.Background(),
		"3:4 竖图傍晚卧室日系CCD人像",
		true,
		testVideoPersonaAvatar,
		[]string{testVideoPersonaAvatar, testVideoPersonaAvatar},
	)
	if err != nil {
		t.Fatalf("generateImageOnceWithRefs failed: %v", err)
	}
	if len(res.Attachments) != 1 {
		t.Fatalf("expected 1 image attachment, got %d", len(res.Attachments))
	}
	if gotPath != "/v1/images/generations" || gotModel != "muse-image-2.0" || gotImagesCount != 2 {
		t.Fatalf("unexpected Muse image request: path=%q model=%q images=%d", gotPath, gotModel, gotImagesCount)
	}
}

func TestMuseMediaProtocolRegistrationAndHealthProbe(t *testing.T) {
	var probedPath string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probedPath = r.URL.Path
		writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]string{{"id": "muse-video-2.0"}}})
	}))
	defer srv.Close()

	rt := newIdleRuntime(t)
	rt.adminToken = testAdminToken
	rt.client = srv.Client()
	t.Setenv("MUSE_API_KEY", "m2a_probe_key")

	resp := nativeConfigRequest(t, rt, http.MethodPut, "/api/v1/provider-connections/conn-muse-probe", map[string]any{
		"provider":       "muse2api",
		"protocol":       providerProtocolMuseMedia,
		"apiBase":        srv.URL + "/v1",
		"credentialRef":  "MUSE_API_KEY",
		"timeoutSeconds": 30,
		"enabled":        true,
	}, "admin")
	if resp.Code != http.StatusOK {
		t.Fatalf("PUT provider-connection muse_media status=%d body=%s", resp.Code, resp.Body.String())
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, pricing_source, pricing_checked_at, pricing_currency, quality_score, max_context_tokens, execution_kind, adapter_ref, priority, created_at, updated_at)
		VALUES ('ep-muse-probe', 'muse2api', 'muse-video-2.0', 1, '["video_generation"]', 0, 0, '', '', 'USD', 0.92, 0, 'media', '', 90, ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	_, _ = rt.configStore.db.Exec(`INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at) VALUES ('ep-muse-probe', 'conn-muse-probe', ?)`, now)

	if err := rt.checkOneProvider(context.Background(), "ep-muse-probe", "muse2api", "muse-video-2.0", "media", `["video_generation"]`); err != nil {
		t.Fatalf("checkOneProvider muse_media failed: %v", err)
	}
	if probedPath != "/v1/models" {
		t.Fatalf("expected /v1/models health probe, got %q", probedPath)
	}
}
