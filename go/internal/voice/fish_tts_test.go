package voice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSynthesizeFishDefaultsToS3ProFreeAndPassesReferenceID(t *testing.T) {
	t.Parallel()

	var gotAuth, gotModel, gotRef, gotLang, gotText string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tts" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		gotModel = r.Header.Get("model")
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		gotRef, _ = req["reference_id"].(string)
		gotLang, _ = req["language"].(string)
		gotText, _ = req["text"].(string)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00fish-s3-audio"))
	}))
	defer srv.Close()

	audio, mime, err := SynthesizeFish(context.Background(), srv.Client(), FishTTSConfig{
		APIBase:     srv.URL,
		APIKey:      "fish-test-key",
		Model:       "gemini-2.5-flash-preview-tts", // non-Fish model should normalize to s3-pro-free
		ReferenceID: "7f92f8afb8ec43bf81429cc1c9199cb1",
		Language:    "zh",
	}, "晚上好呀，先喝口水。")
	if err != nil {
		t.Fatalf("SynthesizeFish failed: %v", err)
	}
	if mime != "audio/mpeg" || string(audio) != "ID3\x04\x00fish-s3-audio" {
		t.Fatalf("unexpected result: mime=%q len=%d", mime, len(audio))
	}
	if gotAuth != "Bearer fish-test-key" || gotModel != "s3-pro-free" {
		t.Fatalf("headers auth=%q model=%q", gotAuth, gotModel)
	}
	if gotRef != "7f92f8afb8ec43bf81429cc1c9199cb1" || gotLang != "zh" || gotText != "晚上好呀，先喝口水。" {
		t.Fatalf("payload ref=%q lang=%q text=%q", gotRef, gotLang, gotText)
	}
}

func TestSynthesizeFishReturnsStatusOnRateLimit(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"rate limit exceeded","status":429}`))
	}))
	defer srv.Close()

	_, _, err := SynthesizeFish(context.Background(), srv.Client(), FishTTSConfig{
		APIBase: srv.URL,
		APIKey:  "fish-test-key",
	}, "测试限流")
	if err == nil || !strings.Contains(err.Error(), "HTTP 429") {
		t.Fatalf("expected HTTP 429 error, got %v", err)
	}
}

func TestIsValidFishVoiceAcceptsCuratedAndCustomClonedIDs(t *testing.T) {
	t.Parallel()

	for _, id := range []string{
		"33f931ec7a8749c88cda37f1100a4809",
		"f82e3885ac22468eb6c773b96f2c5752",
		"5c353fdb312f4888836a9a5680099ef0",
		"7f92f8afb8ec43bf81429cc1c9199cb1",
		"fbe02f8306fc4d3d915e9871722a39d5",
		"6ce7ea8ada884bf3889fa7c7fb206691",
		"7708bff4633b4f55a636fa8075160eca",
		"abcd1234ef567890abcd1234ef567890",
	} {
		if !IsValidFishVoice(id) {
			t.Fatalf("expected %q to be valid Fish voice ID", id)
		}
	}
	for _, bad := range []string{"", "eve", "Aoede", "zh-CN-XiaoyiNeural", "bad/id"} {
		if IsValidFishVoice(bad) {
			t.Fatalf("expected %q to be rejected as Fish voice ID", bad)
		}
	}
}

func TestSynthesizeFishS3ProSamplingParamsAndFreeFallback(t *testing.T) {
	t.Parallel()

	var modelsSeen []string
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelsSeen = append(modelsSeen, r.Header.Get("model"))
		_ = json.NewDecoder(r.Body).Decode(&captured)
		if r.Header.Get("model") == "s3-pro" {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"message":"pro tier required"}`))
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00fish-s3-fallback-ok"))
	}))
	defer srv.Close()

	audio, mime, err := SynthesizeFish(context.Background(), srv.Client(), FishTTSConfig{
		APIBase:                   srv.URL,
		APIKey:                    "fish-key",
		Model:                     PreferredFishTTSProModel,
		ReferenceID:               "33f931ec7a8749c88cda37f1100a4809",
		Language:                  "zh",
		PreferProWithFreeFallback: true,
	}, "这就给你切回 Fish 啦。")
	if err != nil {
		t.Fatalf("expected automatic s3-pro -> s3-pro-free fallback to succeed, got %v", err)
	}
	if mime != "audio/mpeg" || len(audio) == 0 {
		t.Fatalf("unexpected audio response mime=%q len=%d", mime, len(audio))
	}
	if len(modelsSeen) != 2 || modelsSeen[0] != "s3-pro" || modelsSeen[1] != "s3-pro-free" {
		t.Fatalf("expected fallback sequence [s3-pro s3-pro-free], got %v", modelsSeen)
	}
	if captured["temperature"] != 0.7 || captured["top_p"] != 0.7 || captured["repetition_penalty"] != 1.2 || captured["max_new_tokens"] != float64(1024) {
		t.Fatalf("unexpected S3-Pro sampling baseline: %+v", captured)
	}
}

func TestFishNegativeEntitlementCacheScopedByKeyAndModel(t *testing.T) {
	t.Parallel()

	var proHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("model") == PreferredFishTTSProModel {
			proHits.Add(1)
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"message":"payment required"}`))
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00free-ok"))
	}))
	defer srv.Close()

	cfg := FishTTSConfig{
		APIBase:                   srv.URL,
		APIKey:                    "isolated-entitlement-key",
		Model:                     PreferredFishTTSProModel,
		ReferenceID:               "33f931ec7a8749c88cda37f1100a4809",
		PreferProWithFreeFallback: true,
	}
	for i := range 3 {
		if _, _, err := SynthesizeFish(context.Background(), srv.Client(), cfg, "测试缓存"); err != nil {
			t.Fatalf("call %d failed: %v", i, err)
		}
	}
	if proHits.Load() != 1 {
		t.Fatalf("expected s3-pro to be attempted only once across 3 calls, got %d", proHits.Load())
	}
}
