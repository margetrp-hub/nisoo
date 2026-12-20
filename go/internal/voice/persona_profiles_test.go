package voice

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCanonicalPersonasHaveDistinctGeminiVoicesAndHints(t *testing.T) {
	t.Parallel()

	seenGemini := map[string]string{}
	seenFish := map[string]string{}
	allCanonical := []string{"doubao", "dafeiyu", "hajimi", "cmei", "gmei", "xiaoman", "luna-lab", "kmei", "aqi", "glm", "qwen", "grok"}
	for _, pid := range allCanonical {
		prof := DefaultPersonaVoiceProfile(pid)
		if !IsValidFishVoice(prof.FishVoice) {
			t.Fatalf("persona %s invalid FishVoice %q", pid, prof.FishVoice)
		}
		if prev, dup := seenFish[prof.FishVoice]; dup {
			t.Fatalf("personas %s and %s share duplicate FishVoice %q", prev, pid, prof.FishVoice)
		}
		seenFish[prof.FishVoice] = pid
		if !IsValidGrokVoice(prof.GrokVoice) {
			t.Fatalf("persona %s invalid GrokVoice %q", pid, prof.GrokVoice)
		}
		if !IsValidGeminiVoice(prof.GeminiVoice) {
			t.Fatalf("persona %s invalid GeminiVoice %q", pid, prof.GeminiVoice)
		}
		if prev, dup := seenGemini[prof.GeminiVoice]; dup {
			t.Fatalf("personas %s and %s share duplicate GeminiVoice %q", prev, pid, prof.GeminiVoice)
		}
		seenGemini[prof.GeminiVoice] = pid
		if strings.TrimSpace(prof.GeminiStyleHint) == "" {
			t.Fatalf("persona %s missing GeminiStyleHint", pid)
		}
		if !IsValidEdgeVoice(prof.EdgeVoice) || prof.EdgeRate == "" || prof.EdgePitch == "" {
			t.Fatalf("persona %s invalid Edge profile: %+v", pid, prof)
		}
	}
	if len(seenGemini) != 12 || len(seenFish) != 12 {
		t.Fatalf("expected 12 unique Gemini & Fish voices, got %d / %d", len(seenGemini), len(seenFish))
	}
	aliasCases := map[string]string{
		"doubao-ai": "doubao",
		"SEED豆包":    "doubao",
		"seed":      "doubao",
		"G小谱":       "glm",
		"小谱":        "glm",
		"GLM":       "glm",
		"智谱":        "glm",
		"清言":        "glm",
		"千问大小姐":     "qwen",
		"千问":        "qwen",
		"Qwen":      "qwen",
		"通义":        "qwen",
		"X妹":        "grok",
		"Grok":      "grok",
		"C妹":        "cmei",
		"G妹":        "gmei",
		"大肥鱼":       "dafeiyu",
		"哈吉米":       "hajimi",
		"苏晚":        "su-wan",
		"晚姐":        "su-wan",
		"夏星野":       "xia-xingye",
		"林知夏":       "lin-zhixia",
		"沈清寒":       "shen-qinghan",
		"陈迦南":       "chen-jianan",
		"南姐":        "chen-jianan",
		"白洛薇":       "bai-luowei",
		"桃桃奈":       "taotaonai",
		"零":         "zero-cyber",
		"顾言":        "gu-yan",
		"顾律":        "gu-yan",
		"陆遥":        "lu-yao",
	}
	for alias, wantKey := range aliasCases {
		got := DefaultPersonaVoiceProfile(alias)
		want := DefaultPersonaVoiceProfile(wantKey)
		if got.PersonaID != want.PersonaID || got.GeminiVoice != want.GeminiVoice || got.FishVoice != want.FishVoice {
			t.Fatalf("alias %q resolved to %+v, want %+v", alias, got, want)
		}
	}
	all22BuiltIn := []string{
		"doubao", "dafeiyu", "hajimi", "cmei", "gmei", "xiaoman", "luna-lab", "kmei", "aqi", "glm", "qwen", "grok",
		"su-wan", "xia-xingye", "lin-zhixia", "shen-qinghan", "chen-jianan", "bai-luowei", "taotaonai", "zero-cyber", "gu-yan", "lu-yao",
	}
	for _, pid := range all22BuiltIn {
		prof := DefaultPersonaVoiceProfile(pid)
		if prof.PersonaID != pid {
			t.Fatalf("expected dedicated built-in voice profile for %s, got %+v", pid, prof)
		}
		if !IsValidEdgeVoice(prof.EdgeVoice) || !strings.HasSuffix(prof.EdgeVoice, "Neural") || prof.EdgeRate == "" || prof.EdgePitch == "" {
			t.Fatalf("built-in persona %s invalid Edge Neural profile: %+v", pid, prof)
		}
		if !IsValidGeminiVoice(prof.GeminiVoice) || strings.TrimSpace(prof.GeminiStyleHint) == "" {
			t.Fatalf("built-in persona %s invalid Gemini profile: %+v", pid, prof)
		}
		if !IsValidFishVoice(prof.FishVoice) || prof.FishTemperature <= 0 || prof.FishTopP <= 0 || prof.FishRepetitionPenalty <= 0 || prof.FishSpeed <= 0 {
			t.Fatalf("built-in persona %s invalid Fish profile: %+v", pid, prof)
		}
		if !IsValidGrokVoice(prof.GrokVoice) {
			t.Fatalf("built-in persona %s invalid GrokVoice: %+v", pid, prof)
		}
	}
	fishList := FishChineseVoices()
	for _, pid := range []string{"doubao", "dafeiyu", "hajimi", "cmei", "gmei", "xiaoman", "luna-lab", "kmei", "aqi"} {
		prof := DefaultPersonaVoiceProfile(pid)
		matched := false
		for _, item := range fishList {
			if strings.EqualFold(item.ID, prof.FishVoice) {
				for _, rec := range strings.Split(item.RecommendedFor, ",") {
					if strings.EqualFold(strings.TrimSpace(rec), pid) {
						matched = true
						break
					}
				}
			}
		}
		if !matched {
			t.Fatalf("expected FishChineseVoices() to tag RecommendedFor containing %q on voice %s", pid, prof.FishVoice)
		}
	}
}

func TestFormatGrokExpressiveTextAddsRestrainedCues(t *testing.T) {
	t.Parallel()

	got := FormatGrokExpressiveText("hajimi", "（笑）今天真是太开心啦，我们一起去抓小鱼干吃吧！")
	if !strings.Contains(got, "[giggle]") || !strings.Contains(got, "[pause]") {
		t.Fatalf("expected giggle and pause cues for hajimi, got %q", got)
	}
	if got := FormatGrokExpressiveText("dafeiyu", "（叹气）别催了，这就干活。"); !strings.Contains(got, "[sigh]") {
		t.Fatalf("expected sigh cue for dafeiyu, got %q", got)
	}
	if got := FormatGrokExpressiveText("cmei", "好的。"); got != "好的。" {
		t.Fatalf("short sentence should stay untouched, got %q", got)
	}
}

func TestGrokSynthesizeRetriesHTMLDirtyResponseAndRejectsNonAudio(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	mp3Bytes := []byte("ID3\x04\x00real-grok-mp3-audio")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html><html><body>challenge</body></html>"))
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(mp3Bytes)
	}))
	defer srv.Close()

	got, mimeType, err := Synthesize(context.Background(), srv.Client(), TTSConfig{
		Engine:   "grok",
		APIBase:  srv.URL + "/v1",
		APIKey:   "sk-grok-retry",
		Voice:    "una",
		Language: "zh",
	}, "测完喊我，我先去干饭了。")
	if err != nil {
		t.Fatalf("expected Grok retry to succeed on 2nd attempt, got err=%v", err)
	}
	if attempts.Load() != 2 || mimeType != "audio/mpeg" || string(got) != string(mp3Bytes) {
		t.Fatalf("unexpected result attempts=%d mime=%q len=%d", attempts.Load(), mimeType, len(got))
	}

	// Persistent HTML payload with spoofed audio/mpeg header must also be caught.
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("<html>oops</html>"))
	}))
	defer badSrv.Close()

	if _, _, err := Synthesize(context.Background(), badSrv.Client(), TTSConfig{
		Engine:   "grok",
		APIBase:  badSrv.URL + "/v1",
		APIKey:   "sk-grok-bad",
		Voice:    "eve",
		Language: "zh",
	}, "测试"); err == nil {
		t.Fatal("expected HTML payload disguised as audio/mpeg to fail validation")
	}
}

func TestInferPersonaVoiceProfileDifferentiatesArchetypes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		id         string
		desc       string
		pers       string
		wantGemini string
		wantEdge   string
	}{
		{"gu-yan", "理性律政精英大御姐", "冷静果断", "Kore", "zh-TW-HsiaoYuNeural"},
		{"su-wan", "微醺居酒屋老板娘", "慵懒成熟", "Despina", "zh-CN-XiaoxiaoNeural"},
		{"taotaonai", "元气电波系虚拟主播", "甜妹造梗", "Leda", "zh-TW-HsiaoChenNeural"},
		{"xia-xingye", "毒舌电竞天才学妹", "活力傲娇", "Aoede", "zh-CN-XiaoyiNeural"},
		{"lin-zhixia", "温柔心理系邻家学姐", "细腻治愈", "Sulafat", "zh-CN-XiaoxiaoNeural"},
		{"shen-qinghan", "清冷谪仙古风师尊", "言简意赅", "Vindemiatrix", "zh-TW-HsiaoYuNeural"},
	}
	for _, tc := range cases {
		got := InferPersonaVoiceProfile(tc.id, tc.desc, tc.pers)
		if got.GeminiVoice != tc.wantGemini || got.EdgeVoice != tc.wantEdge {
			t.Fatalf("%s inferred voice = (%s, %s), want (%s, %s)", tc.id, got.GeminiVoice, got.EdgeVoice, tc.wantGemini, tc.wantEdge)
		}
		if !IsValidFishVoice(got.FishVoice) || !IsValidGrokVoice(got.GrokVoice) || !IsValidGeminiVoice(got.GeminiVoice) || !IsValidEdgeVoice(got.EdgeVoice) {
			t.Fatalf("%s inferred invalid voice preset: %+v", tc.id, got)
		}
		if strings.TrimSpace(got.GeminiStyleHint) == "" {
			t.Fatalf("%s missing GeminiStyleHint", tc.id)
		}
	}

	builtIn := InferPersonaVoiceProfile("doubao", "随便什么描述", "高冷御姐")
	if builtIn.FishVoice != DefaultPersonaVoiceProfile("doubao").FishVoice {
		t.Fatalf("expected built-in persona to keep canonical voice preset, got %+v", builtIn)
	}

	// Custom persona IDs containing built-in substrings must NOT be hijacked by substring matching.
	customSolo := DefaultPersonaVoiceProfile("solo-doubao-fan")
	if customSolo.PersonaID != "solo-doubao-fan" || customSolo.GeminiVoice != defaultFallbackVoiceProfile.GeminiVoice {
		t.Fatalf("expected custom solo-doubao-fan not to hijack doubao voice preset, got %+v", customSolo)
	}
	for _, pid := range []string{"doubao", "dafeiyu", "hajimi", "cmei", "gmei", "xiaoman", "luna-lab", "kmei", "aqi", "glm", "qwen", "grok"} {
		prof := DefaultPersonaVoiceProfile(pid)
		if prof.FishTemperature <= 0 || prof.FishTopP <= 0 || prof.FishRepetitionPenalty <= 0 || prof.FishSpeed <= 0 {
			t.Fatalf("expected persona %s to expose tuned Fish acoustic parameters, got %+v", pid, prof)
		}
	}
}
