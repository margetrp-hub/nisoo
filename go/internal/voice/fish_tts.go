package voice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	DefaultFishTTSBase        = "https://api.fish.audio"
	DefaultFishTTSModel       = "s3-pro-free"
	PreferredFishTTSProModel  = "s3-pro"
	DefaultFishTTSVoice       = "33f931ec7a8749c88cda37f1100a4809" // 豆包
	defaultFishTimeout        = 45 * time.Second
	fishNegativeCacheTTL      = 30 * time.Minute
	maxFishNegativeCacheItems = 256
)

type fishEntitlementCacheKey struct {
	credHash [32]byte
	model    string
}

var (
	fishEntitlementMu    sync.RWMutex
	fishEntitlementCache = map[fishEntitlementCacheKey]time.Time{}
)

func fishEntitlementKey(apiBase, apiKey, model string) fishEntitlementCacheKey {
	return fishEntitlementCacheKey{
		credHash: sha256.Sum256([]byte(strings.TrimRight(strings.TrimSpace(apiBase), "/") + "\x00" + strings.TrimSpace(apiKey))),
		model:    strings.TrimSpace(model),
	}
}

func isFishModelNegativeCached(apiBase, apiKey, model string, now time.Time) bool {
	key := fishEntitlementKey(apiBase, apiKey, model)
	fishEntitlementMu.RLock()
	until, ok := fishEntitlementCache[key]
	fishEntitlementMu.RUnlock()
	if !ok {
		return false
	}
	if !now.Before(until) {
		fishEntitlementMu.Lock()
		if cur, exists := fishEntitlementCache[key]; exists && !now.Before(cur) {
			delete(fishEntitlementCache, key)
		}
		fishEntitlementMu.Unlock()
		return false
	}
	return true
}

func markFishModelNegativeCached(apiBase, apiKey, model string, now time.Time) {
	key := fishEntitlementKey(apiBase, apiKey, model)
	fishEntitlementMu.Lock()
	if len(fishEntitlementCache) >= maxFishNegativeCacheItems {
		for k, exp := range fishEntitlementCache {
			if !now.Before(exp) {
				delete(fishEntitlementCache, k)
			}
		}
		if len(fishEntitlementCache) >= maxFishNegativeCacheItems {
			var oldestKey fishEntitlementCacheKey
			var oldestExp time.Time
			first := true
			for k, exp := range fishEntitlementCache {
				if first || exp.Before(oldestExp) {
					oldestKey = k
					oldestExp = exp
					first = false
				}
			}
			delete(fishEntitlementCache, oldestKey)
		}
	}
	fishEntitlementCache[key] = now.Add(fishNegativeCacheTTL)
	fishEntitlementMu.Unlock()
}

// ResetFishEntitlementCacheForTest clears the negative model entitlement cache.
func ResetFishEntitlementCacheForTest() {
	fishEntitlementMu.Lock()
	clear(fishEntitlementCache)
	fishEntitlementMu.Unlock()
}

// FishTTSConfig configures speech synthesis via the Fish Audio /v1/tts endpoint.
type FishTTSConfig struct {
	APIBase                   string
	APIKey                    string
	Model                     string
	ReferenceID               string
	Language                  string
	Format                    string
	Latency                   string
	ChunkLength               int
	Temperature               float64
	TopP                      float64
	RepetitionPenalty         float64
	MaxNewTokens              int
	ProsodySpeed              float64
	ProsodyVolume             float64
	SampleRate                int
	PreferProWithFreeFallback bool
	TimeoutSeconds            int
}

var fishReferenceIDPattern = regexp.MustCompile(`^[0-9A-Za-z_-]{16,64}$`)

var curatedFishVoices = []EdgeVoiceSpec{
	{
		ID:             "33f931ec7a8749c88cda37f1100a4809",
		Name:           "豆包 · 流畅自然 (Fish S3)",
		Gender:         "female",
		Style:          "lively",
		Description:    "表达流畅、清晰亲切的暖萌女声（豆包专属）",
		RecommendedFor: "doubao",
	},
	{
		ID:             "f82e3885ac22468eb6c773b96f2c5752",
		Name:           "萝莉萌妹 · 甜美可爱 (Fish S3)",
		Gender:         "female",
		Style:          "cheerful",
		Description:    "甜美可爱、活力俏皮的少女萌音（哈吉米专属）",
		RecommendedFor: "hajimi",
	},
	{
		ID:             "7f92f8afb8ec43bf81429cc1c9199cb1",
		Name:           "AD学姐 · 女友感御姐 (Fish S3)",
		Gender:         "female",
		Style:          "warm",
		Description:    "超高人气女友感舒缓御姐女声（G妹专属）",
		RecommendedFor: "gmei",
	},
	{
		ID:             "fbe02f8306fc4d3d915e9871722a39d5",
		Name:           "嘉岚3.0 · 柔和自然 (Fish S3)",
		Gender:         "female",
		Style:          "cheerful",
		Description:    "柔和顺滑、对话感强的高质感年轻女声（小助理专属）",
		RecommendedFor: "xiaoman,erdai",
	},
	{
		ID:             "6ce7ea8ada884bf3889fa7c7fb206691",
		Name:           "御女茉莉 · 轻柔御女 (Fish S3)",
		Gender:         "female",
		Style:          "gentle",
		Description:    "轻柔带呼吸感与微妙俏皮气的温柔御姐声线",
		RecommendedFor: "queen",
	},
	{
		ID:             "a1600a7b5e544805bfc5a71b5be8fc9e",
		Name:           "傲娇学妹 · 清脆少女 (Fish S3)",
		Gender:         "female",
		Style:          "cheerful",
		Description:    "18岁清脆明亮、尾音微扬口是心非的傲娇少女声线（C妹专属）",
		RecommendedFor: "cmei",
	},
	{
		ID:             "4adf7a16833c4fdbbf480dd3e5c96b3d",
		Name:           "潼兮兮 · 俏皮傲娇少女 (Fish S3)",
		Gender:         "female",
		Style:          "cheerful",
		Description:    "活力明快、带率真俏皮傲娇感的高甜年轻少女声线（备选少女音）",
		RecommendedFor: "cmei,hajimi",
	},
	{
		ID:             "9f04aa1c1c324905bd31fb93711df970",
		Name:           "元气少女 · 清脆活力 (Fish S3)",
		Gender:         "female",
		Style:          "lively",
		Description:    "清晰脆爽、充满朝气的青少女日常对话声线（备选少女音）",
		RecommendedFor: "cmei,kmei",
	},
	{
		ID:             "5c353fdb312f4888836a9a5680099ef0",
		Name:           "女大学生 · 明亮元气 (Fish S3)",
		Gender:         "female",
		Style:          "lively",
		Description:    "明朗亲和、自然元气的年轻中文女声（大肥鱼专属）",
		RecommendedFor: "dafeiyu",
	},
	{
		ID:             "7708bff4633b4f55a636fa8075160eca",
		Name:           "灵动少女幻音 · 灵动空灵 (Fish S3)",
		Gender:         "female",
		Style:          "gentle",
		Description:    "清冽通透、带电子冷艳感的赛博女声（露娜专属）",
		RecommendedFor: "luna-lab",
	},
	{
		ID:             "faccba1a8ac54016bcfc02761285e67f",
		Name:           "温柔动听女声 · 松弛治愈 (Fish S3)",
		Gender:         "female",
		Style:          "gentle",
		Description:    "清澈克制、外冷内热的校花御姐女声（阿栖专属）",
		RecommendedFor: "aqi",
	},
	{
		ID:             "0eb38bc974e1459facca38b359e13511",
		Name:           "赛马娘 · 活力元气 (Fish S3)",
		Gender:         "female",
		Style:          "cheerful",
		Description:    "元气饱满、清亮灵动的甜妹学霸声线（K妹专属）",
		RecommendedFor: "kmei",
	},
}

// FishChineseVoices returns the curated Fish Audio voice model presets.
func FishChineseVoices() []EdgeVoiceSpec {
	out := make([]EdgeVoiceSpec, len(curatedFishVoices))
	copy(out, curatedFishVoices)
	return out
}

// DefaultFishVoiceForPersona selects a distinct Fish Audio voice model ID per persona.
func DefaultFishVoiceForPersona(personaID string) string {
	return DefaultPersonaVoiceProfile(personaID).FishVoice
}

// IsValidFishVoice reports whether id matches a curated Fish voice or a valid Fish reference_id.
func IsValidFishVoice(voiceID string) bool {
	trimmed := strings.TrimSpace(voiceID)
	if trimmed == "" {
		return false
	}
	for _, spec := range curatedFishVoices {
		if strings.EqualFold(spec.ID, trimmed) {
			return true
		}
	}
	// Accept user-cloned or custom Fish reference IDs while rejecting Edge Neural IDs.
	if strings.HasSuffix(trimmed, "Neural") && strings.Contains(trimmed, "-") {
		return false
	}
	return fishReferenceIDPattern.MatchString(trimmed)
}

func resolveFishTTSEndpoint(rawBase string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(rawBase), "/")
	if base == "" {
		base = DefaultFishTTSBase
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", errors.New("fish tts apiBase must be a valid http or https URL")
	}
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, "/v1/tts") {
		return base, nil
	}
	return resolveEndpoint(base, "/tts"), nil
}

var (
	fishExpressiveXMLTagRe = regexp.MustCompile(`(?i)</?(?:whisper|soft|slow|fast|emphasis|stress|forceful)\b[^>]*>`)
	fishBracketCueRe       = regexp.MustCompile(`\[[^\[\]\r\n]{1,40}\]`)
	fishMultiSpaceRe       = regexp.MustCompile(`\s{2,}`)
)

// FishModelSupportsExpressiveTags reports whether a Fish Audio model header
// natively understands S3 expressive tags (<whisper>, <soft>, etc.) and [...] cues.
func FishModelSupportsExpressiveTags(model string) bool {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "s3-pro", "s3-pro-free", "drama-3":
		return true
	default:
		return false
	}
}

// StripFishPerformanceTags removes Fish S3 inline <whisper>/<soft>/... XML tags
// and [...] sound cues while preserving all spoken dialogue text.
func StripFishPerformanceTags(raw string) string {
	cleaned := fishExpressiveXMLTagRe.ReplaceAllString(raw, "")
	cleaned = fishBracketCueRe.ReplaceAllString(cleaned, " ")
	cleaned = fishMultiSpaceRe.ReplaceAllString(cleaned, " ")
	return strings.TrimSpace(cleaned)
}

// SanitizeTextForFishModel adapts expressive performance tags to the exact target
// Fish model so fallback to legacy models never speaks markup tags aloud.
func SanitizeTextForFishModel(raw, model string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if FishModelSupportsExpressiveTags(model) {
		return trimmed
	}
	stripped := StripFishPerformanceTags(trimmed)
	if stripped == "" {
		return trimmed
	}
	return stripped
}

func normalizeFishModel(rawModel string) string {
	m := strings.ToLower(strings.TrimSpace(rawModel))
	switch m {
	case "s3-pro", "s3-pro-free", "s2.1-pro", "s2.1-pro-free", "s2-pro", "drama-3", "s1":
		return m
	default:
		return DefaultFishTTSModel
	}
}

// SynthesizeFish synthesizes speech via Fish Audio's POST /v1/tts endpoint
// using the configured model (defaulting to s3-pro-free) and reference_id.
func SynthesizeFish(ctx context.Context, client *http.Client, cfg FishTTSConfig, text string) ([]byte, string, error) {
	cleanText := strings.TrimSpace(text)
	if cleanText == "" {
		return nil, "", errors.New("fish tts text is empty")
	}
	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return nil, "", errors.New("fish tts credential is not configured")
	}
	endpoint, err := resolveFishTTSEndpoint(cfg.APIBase)
	if err != nil {
		return nil, "", err
	}

	format := strings.ToLower(strings.TrimSpace(cfg.Format))
	if format == "" {
		format = "mp3"
	}
	latency := strings.TrimSpace(cfg.Latency)
	if latency == "" {
		latency = "normal"
	}
	chunkLength := cfg.ChunkLength
	if chunkLength < 100 || chunkLength > 300 {
		chunkLength = 200
	}
	temperature := cfg.Temperature
	if temperature <= 0 || temperature > 1.0 {
		temperature = 0.70
	}
	topP := cfg.TopP
	if topP <= 0 || topP > 1.0 {
		topP = 0.70
	}
	repPenalty := cfg.RepetitionPenalty
	if repPenalty < 0.9 || repPenalty > 2.0 {
		repPenalty = 1.20
	}
	maxNewTokens := cfg.MaxNewTokens
	if maxNewTokens <= 0 || maxNewTokens > 4096 {
		maxNewTokens = 1024
	}
	buildRequestBody := func(modelHeader string) ([]byte, error) {
		payload := map[string]any{
			"text":               SanitizeTextForFishModel(cleanText, modelHeader),
			"format":             format,
			"latency":            latency,
			"normalize":          true,
			"chunk_length":       chunkLength,
			"temperature":        temperature,
			"top_p":              topP,
			"repetition_penalty": repPenalty,
			"max_new_tokens":     maxNewTokens,
		}
		if cfg.ProsodySpeed > 0 || cfg.ProsodyVolume != 0 {
			speed := cfg.ProsodySpeed
			if speed <= 0 {
				speed = 1.0
			}
			payload["prosody"] = map[string]any{
				"speed":  speed,
				"volume": cfg.ProsodyVolume,
			}
		}
		if format == "mp3" {
			payload["mp3_bitrate"] = 192
			if cfg.SampleRate > 0 {
				payload["sample_rate"] = cfg.SampleRate
			} else {
				payload["sample_rate"] = 44100
			}
		}
		if ref := strings.TrimSpace(cfg.ReferenceID); ref != "" {
			payload["reference_id"] = ref
		}
		if lang := strings.TrimSpace(cfg.Language); lang != "" {
			payload["language"] = lang
		}
		return json.Marshal(payload)
	}

	timeout := defaultFishTimeout
	if cfg.TimeoutSeconds > 0 && cfg.TimeoutSeconds <= 180 {
		timeout = time.Duration(cfg.TimeoutSeconds) * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if client == nil {
		client = http.DefaultClient
	}
	chosenModel := normalizeFishModel(cfg.Model)
	doRequest := func(modelHeader string) ([]byte, string, int, error) {
		rawBody, err := buildRequestBody(modelHeader)
		if err != nil {
			return nil, "", 0, err
		}
		req, err := http.NewRequestWithContext(runCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
		if err != nil {
			return nil, "", 0, err
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("model", modelHeader)

		resp, err := client.Do(req)
		if err != nil {
			return nil, "", 0, err
		}
		defer resp.Body.Close()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			return nil, "", resp.StatusCode, fmt.Errorf("fish tts returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
		}

		ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
		if strings.Contains(ct, "html") || strings.Contains(ct, "json") {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			return nil, "", resp.StatusCode, fmt.Errorf("fish tts returned non-audio content-type %q", ct)
		}

		audioBytes, err := io.ReadAll(io.LimitReader(resp.Body, MaxTTSBytes+1))
		if err != nil {
			return nil, "", resp.StatusCode, err
		}
		if len(audioBytes) == 0 || len(audioBytes) > MaxTTSBytes {
			return nil, "", resp.StatusCode, errors.New("fish tts returned invalid audio size")
		}

		mimeType := "audio/mpeg"
		switch format {
		case "wav":
			mimeType = "audio/wav"
		case "opus":
			mimeType = "audio/ogg"
		}
		if strings.HasPrefix(ct, "audio/") {
			if semi := strings.IndexByte(ct, ';'); semi >= 0 {
				ct = strings.TrimSpace(ct[:semi])
			}
			mimeType = ct
		}
		return audioBytes, mimeType, resp.StatusCode, nil
	}

	isQuotaOrPermErr := func(code int) bool {
		return code == http.StatusPaymentRequired || code == http.StatusForbidden
	}

	modelsToTry := []string{chosenModel}
	if (chosenModel == PreferredFishTTSProModel || cfg.PreferProWithFreeFallback) && chosenModel != DefaultFishTTSModel {
		modelsToTry = append(modelsToTry, DefaultFishTTSModel)
	}
	if (chosenModel == PreferredFishTTSProModel || chosenModel == DefaultFishTTSModel || cfg.PreferProWithFreeFallback) && chosenModel != "s2.1-pro-free" {
		modelsToTry = append(modelsToTry, "s2.1-pro-free")
	}

	now := time.Now()
	var (
		audioBytes []byte
		mimeType   string
		lastErr    error
	)
	for i, modelHeader := range modelsToTry {
		hasFallback := i+1 < len(modelsToTry)
		if hasFallback && isFishModelNegativeCached(endpoint, apiKey, modelHeader, now) {
			continue
		}
		var statusCode int
		audioBytes, mimeType, statusCode, lastErr = doRequest(modelHeader)
		if lastErr == nil {
			return audioBytes, mimeType, nil
		}
		if !isQuotaOrPermErr(statusCode) || runCtx.Err() != nil {
			return nil, "", lastErr
		}
		markFishModelNegativeCached(endpoint, apiKey, modelHeader, now)
	}
	if lastErr == nil {
		lastErr = errors.New("fish tts failed on all candidate models")
	}
	return nil, "", lastErr
}
