package voice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultGeminiTTSBase       = "https://generativelanguage.googleapis.com/v1beta"
	DefaultGeminiTTSModel      = "gemini-3.8-flash-tts"
	FallbackGeminiTTSLiteModel = "gemini-3.8-flash-lite-tts"
	DefaultGeminiTTSVoice      = "Aoede"
	defaultGeminiTimeout       = 45 * time.Second
)

// GeminiTTSConfig configures speech synthesis via the native Gemini v1beta TTS endpoint.
type GeminiTTSConfig struct {
	APIBase        string
	APIKey         string
	Model          string
	Voice          string
	StyleHint      string
	TimeoutSeconds int
}

var curatedGeminiVoices = []EdgeVoiceSpec{
	{
		ID:             "Autonoe",
		Name:           "Autonoe · 元气明朗 (Gemini)",
		Gender:         "female",
		Style:          "lively",
		Description:    "明朗温暖、轻快有笑意与生活气口的元气邻家女声",
		RecommendedFor: "doubao",
	},
	{
		ID:             "Laomedeia",
		Name:           "Laomedeia · 活泼呆萌 (Gemini)",
		Gender:         "female",
		Style:          "lively",
		Description:    "语调鲜活跳跃、带天真小话痨碎碎念感的元气少女女声",
		RecommendedFor: "dafeiyu",
	},
	{
		ID:             "Gacrux",
		Name:           "Gacrux · 成熟冷艳 (Gemini)",
		Gender:         "female",
		Style:          "poised",
		Description:    "成熟稳重、清冽磁性的御姐女王主控声线",
		RecommendedFor: "luna-lab",
	},
	{
		ID:             "Erinome",
		Name:           "Erinome · 清澈冷冽 (Gemini)",
		Gender:         "female",
		Style:          "gentle",
		Description:    "吐字清澈疏离、外冷内热带傲娇张力的校花御姐声线",
		RecommendedFor: "aqi",
	},
	{
		ID:             "Achernar",
		Name:           "Achernar · 轻柔温婉 (Gemini)",
		Gender:         "female",
		Style:          "gentle",
		Description:    "柔美细腻、轻声倾诉的温婉女声",
	},
	{
		ID:             "Aoede",
		Name:           "Aoede · 灵动自然 (Gemini)",
		Gender:         "female",
		Style:          "cheerful",
		Description:    "Gemini 3.8 高拟真女声，轻快有呼吸感、情绪表达丰富",
		RecommendedFor: "xiaoman,erdai",
	},
	{
		ID:             "Leda",
		Name:           "Leda · 少女甜润 (Gemini)",
		Gender:         "female",
		Style:          "lively",
		Description:    "甜美明朗少女声线，日常语音聊天亲和力强",
		RecommendedFor: "hajimi",
	},
	{
		ID:             "Zephyr",
		Name:           "Zephyr · 清新温暖 (Gemini)",
		Gender:         "female",
		Style:          "warm",
		Description:    "柔和清亮、松弛自然的陪伴声线",
		RecommendedFor: "xiaoman,dafeiyu,gmei",
	},
	{
		ID:             "Kore",
		Name:           "Kore · 知性稳重 (Gemini)",
		Gender:         "female",
		Style:          "gentle",
		Description:    "知性干练女声，适合助手讲解与高冷傲娇声线",
		RecommendedFor: "cmei",
	},
	{
		ID:             "Callirrhoe",
		Name:           "Callirrhoe · 邻家轻快 (Gemini)",
		Gender:         "female",
		Style:          "lively",
		Description:    "亲切随和、语调轻快带生活烟火气",
		RecommendedFor: "doubao",
	},
	{
		ID:             "Despina",
		Name:           "Despina · 优雅从容 (Gemini)",
		Gender:         "female",
		Style:          "warm",
		Description:    "温润流畅、从容大气的御姐/大姐头声线",
		RecommendedFor: "gmei",
	},
	{
		ID:             "Vindemiatrix",
		Name:           "Vindemiatrix · 轻缓清柔 (Gemini)",
		Gender:         "female",
		Style:          "gentle",
		Description:    "克制轻柔、干净通透的安静陪伴声线",
		RecommendedFor: "luna-lab",
	},
	{
		ID:             "Sulafat",
		Name:           "Sulafat · 温柔松弛 (Gemini)",
		Gender:         "female",
		Style:          "gentle",
		Description:    "温润细腻、松弛自然的陪伴与吐槽声线",
		RecommendedFor: "dafeiyu",
	},
	{
		ID:          "Puck",
		Name:        "Puck · 活力青年 (Gemini)",
		Gender:      "male",
		Style:       "bright",
		Description: "阳光明快的年轻男声",
	},
	{
		ID:          "Fenrir",
		Name:        "Fenrir · 沉稳磁性 (Gemini)",
		Gender:      "male",
		Style:       "steady",
		Description: "沉稳富有磁性的男声",
	},
	{
		ID:          "Charon",
		Name:        "Charon · 低沉醇厚 (Gemini)",
		Gender:      "male",
		Style:       "steady",
		Description: "低沉克制、条理清晰的男声",
	},
}

// GeminiChineseVoices returns the curated prebuilt Gemini 2.5 native TTS voices.
func GeminiChineseVoices() []EdgeVoiceSpec {
	out := make([]EdgeVoiceSpec, len(curatedGeminiVoices))
	copy(out, curatedGeminiVoices)
	return out
}

// DefaultGeminiVoiceForPersona selects an expressive Gemini prebuilt voice per persona.
func DefaultGeminiVoiceForPersona(personaID string) string {
	return DefaultPersonaVoiceProfile(personaID).GeminiVoice
}

// NormalizeGeminiTTSModel normalizes model names so cross-engine or legacy retired
// model IDs fall back cleanly to gemini-3.8-flash-tts.
func NormalizeGeminiTTSModel(rawModel string) string {
	m := strings.TrimPrefix(strings.TrimSpace(rawModel), "models/")
	lower := strings.ToLower(m)
	if m == "" || !strings.HasPrefix(lower, "gemini-") || !strings.Contains(lower, "tts") || lower == "gemini-2.5-flash-preview-tts" {
		return DefaultGeminiTTSModel
	}
	return m
}

func isStructuredGemini38TTSModel(model string) bool {
	lower := strings.ToLower(NormalizeGeminiTTSModel(model))
	return strings.HasPrefix(lower, "gemini-3.8") || strings.HasPrefix(lower, "gemini-3.9") || strings.HasPrefix(lower, "gemini-4")
}

func resolveGeminiTTSEndpoint(rawBase, model string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(rawBase), "/")
	if base == "" {
		base = DefaultGeminiTTSBase
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", errors.New("gemini tts apiBase must be a valid http or https URL")
	}
	if strings.Contains(base, ":generateContent") {
		return base, nil
	}
	m := NormalizeGeminiTTSModel(model)
	if strings.ContainsAny(m, "/?#") {
		return "", errors.New("gemini tts model name is invalid")
	}
	return base + "/models/" + url.PathEscape(m) + ":generateContent", nil
}

func writeWAVHeaderInPlace(dst []byte, dataSize, sampleRate int) {
	if sampleRate <= 0 {
		sampleRate = 24000
	}
	const (
		numChannels   = 1
		bitsPerSample = 16
	)
	byteRate := sampleRate * numChannels * bitsPerSample / 8
	blockAlign := numChannels * bitsPerSample / 8
	riffSize := 36 + dataSize

	copy(dst[0:4], "RIFF")
	binary.LittleEndian.PutUint32(dst[4:8], uint32(riffSize))
	copy(dst[8:12], "WAVE")
	copy(dst[12:16], "fmt ")
	binary.LittleEndian.PutUint32(dst[16:20], 16)
	binary.LittleEndian.PutUint16(dst[20:22], 1)
	binary.LittleEndian.PutUint16(dst[22:24], numChannels)
	binary.LittleEndian.PutUint32(dst[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(dst[28:32], uint32(byteRate))
	binary.LittleEndian.PutUint16(dst[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(dst[34:36], bitsPerSample)
	copy(dst[36:40], "data")
	binary.LittleEndian.PutUint32(dst[40:44], uint32(dataSize))
}

func wrapPCM16MonoAsWAV(pcm []byte, sampleRate int) ([]byte, error) {
	if len(pcm) == 0 {
		return nil, errors.New("pcm audio payload is empty")
	}
	out := make([]byte, 44+len(pcm))
	writeWAVHeaderInPlace(out, len(pcm), sampleRate)
	copy(out[44:], pcm)
	return out, nil
}

func parseSampleRateFromMime(mimeType string) int {
	for _, part := range strings.Split(mimeType, ";") {
		trimmed := strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(trimmed), "rate=") {
			if n, err := strconv.Atoi(strings.TrimSpace(trimmed[5:])); err == nil && n >= 8000 && n <= 96000 {
				return n
			}
		}
	}
	return 24000
}

// SynthesizeGemini calls Gemini 2.5 Native TTS via v1beta generateContent and returns
// audio bytes (wrapping raw 24kHz PCM into standard WAV so browsers and media-check consume it directly).
func SynthesizeGemini(ctx context.Context, client *http.Client, cfg GeminiTTSConfig, text string) ([]byte, string, error) {
	cleanText := strings.TrimSpace(text)
	if cleanText == "" {
		return nil, "", errors.New("gemini tts text is empty")
	}
	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return nil, "", errors.New("gemini tts credential is not configured")
	}
	endpoint, err := resolveGeminiTTSEndpoint(cfg.APIBase, cfg.Model)
	if err != nil {
		return nil, "", err
	}
	voiceName := strings.TrimSpace(cfg.Voice)
	if voiceName == "" {
		voiceName = DefaultGeminiTTSVoice
	}

	resolvedModel := NormalizeGeminiTTSModel(cfg.Model)
	cleanStyle := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(cfg.StyleHint), "：:"))
	part := map[string]any{"text": cleanText}
	if isStructuredGemini38TTSModel(resolvedModel) {
		if cleanStyle != "" {
			part["speechMetadata"] = map[string]string{"style": cleanStyle}
		}
	} else if cleanStyle != "" {
		part["text"] = cleanStyle + "：\n" + cleanText
	}

	payload := map[string]any{
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]any{part},
			},
		},
		"generationConfig": map[string]any{
			"responseModalities": []string{"AUDIO"},
			"speechConfig": map[string]any{
				"voiceConfig": map[string]any{
					"prebuiltVoiceConfig": map[string]string{
						"voiceName": voiceName,
					},
				},
			},
		},
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}

	timeout := defaultGeminiTimeout
	if cfg.TimeoutSeconds > 0 && cfg.TimeoutSeconds <= 180 {
		timeout = time.Duration(cfg.TimeoutSeconds) * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(runCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", apiKey)

	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, "", fmt.Errorf("gemini tts returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBytes)))
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData *struct {
						MimeType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, MaxTTSBytes*2)).Decode(&parsed); err != nil {
		return nil, "", fmt.Errorf("decode gemini tts response: %w", err)
	}

	for _, cand := range parsed.Candidates {
		for _, part := range cand.Content.Parts {
			if part.InlineData == nil {
				continue
			}
			b64 := strings.TrimSpace(part.InlineData.Data)
			if b64 == "" {
				continue
			}
			maxDecoded := base64.StdEncoding.DecodedLen(len(b64))
			if maxDecoded > MaxTTSBytes+4 {
				return nil, "", errors.New("gemini tts returned invalid audio size")
			}
			mimeLower := strings.ToLower(strings.TrimSpace(part.InlineData.MimeType))
			isPCM := mimeLower == "" || strings.Contains(mimeLower, "pcm") || strings.Contains(mimeLower, "l16")
			if isPCM {
				// Decode directly into out[44:] and stamp the 44-byte WAV header in place.
				out := make([]byte, 44+maxDecoded)
				n, err := base64.StdEncoding.Decode(out[44:], []byte(b64))
				if err != nil {
					return nil, "", fmt.Errorf("decode gemini inline audio: %w", err)
				}
				if n == 0 || n > MaxTTSBytes {
					return nil, "", errors.New("gemini tts returned invalid audio size")
				}
				writeWAVHeaderInPlace(out[:44], n, parseSampleRateFromMime(part.InlineData.MimeType))
				return out[:44+n], "audio/wav", nil
			}
			decoded := make([]byte, maxDecoded)
			n, err := base64.StdEncoding.Decode(decoded, []byte(b64))
			if err != nil {
				return nil, "", fmt.Errorf("decode gemini inline audio: %w", err)
			}
			if n == 0 || n > MaxTTSBytes {
				return nil, "", errors.New("gemini tts returned invalid audio size")
			}
			if semi := strings.IndexByte(mimeLower, ';'); semi >= 0 {
				mimeLower = strings.TrimSpace(mimeLower[:semi])
			}
			return decoded[:n], mimeLower, nil
		}
	}
	return nil, "", errors.New("gemini tts response contained no audio data")
}
