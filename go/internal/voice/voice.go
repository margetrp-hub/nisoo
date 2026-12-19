package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

const (
	MaxTTSBytes    = 12 * 1024 * 1024
	MaxSTTBytes    = 20 * 1024 * 1024
	DefaultTimeout = 45 * time.Second
)

// TTSConfig defines remote speech synthesis settings.
type TTSConfig struct {
	Engine         string
	APIBase        string
	APIKey         string
	Model          string
	Voice          string
	Format         string
	Language       string
	Instructions   string
	TimeoutSeconds int
	RequestID      string
}

// STTConfig defines remote speech-to-text transcription settings.
type STTConfig struct {
	APIBase        string
	APIKey         string
	Model          string
	Language       string
	TimeoutSeconds int
}

func normalizedBase(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", errors.New("voice apiBase is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("voice apiBase must be a valid URL")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", errors.New("voice apiBase must use http or https")
	}
	return trimmed, nil
}

func resolveEndpoint(base, suffix string) string {
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, "/v1") {
		return base + suffix
	}
	return base + "/v1" + suffix
}

func timeoutFromSeconds(seconds int) time.Duration {
	if seconds <= 0 || seconds > 180 {
		return DefaultTimeout
	}
	return time.Duration(seconds) * time.Second
}

// Synthesize generates speech audio using OpenAI / OpenAI-compatible or Grok TTS APIs.
func Synthesize(ctx context.Context, client *http.Client, cfg TTSConfig, text string) ([]byte, string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, "", errors.New("tts text is empty")
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, "", errors.New("tts credential is not configured")
	}
	base, err := normalizedBase(cfg.APIBase)
	if err != nil {
		return nil, "", err
	}
	engine := strings.ToLower(strings.TrimSpace(cfg.Engine))
	if engine == "" {
		if strings.Contains(strings.ToLower(base), "x.ai") {
			engine = "grok"
		} else {
			engine = "openai"
		}
	}

	var endpoint string
	var payload map[string]any
	if engine == "grok" {
		endpoint = resolveEndpoint(base, "/tts")
		voiceID := strings.TrimSpace(cfg.Voice)
		if voiceID == "" {
			voiceID = "eve"
		}
		lang := strings.TrimSpace(cfg.Language)
		if lang == "" {
			lang = "zh"
		}
		payload = map[string]any{
			"text":     text,
			"voice_id": voiceID,
			"language": lang,
		}
	} else {
		endpoint = resolveEndpoint(base, "/audio/speech")
		model := strings.TrimSpace(cfg.Model)
		if model == "" {
			model = "gpt-4o-mini-tts"
		}
		voice := strings.TrimSpace(cfg.Voice)
		if voice == "" {
			voice = "nova"
		}
		format := strings.TrimSpace(cfg.Format)
		if format == "" {
			format = "mp3"
		}
		payload = map[string]any{
			"model":           model,
			"input":           text,
			"voice":           voice,
			"response_format": format,
		}
		if instr := strings.TrimSpace(cfg.Instructions); instr != "" && strings.Contains(strings.ToLower(model), "gpt-4o") {
			payload["instructions"] = instr
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	if client == nil {
		client = http.DefaultClient
	}

	maxAttempts := 1
	if engine == "grok" {
		maxAttempts = 3
	}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(600*attempt) * time.Millisecond
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, "", ctx.Err()
			case <-timer.C:
			}
		}

		audioData, mimeType, retryable, reqErr := synthesizeOnce(ctx, client, endpoint, cfg, body)
		if reqErr == nil {
			return audioData, mimeType, nil
		}
		lastErr = reqErr
		if !retryable || attempt+1 == maxAttempts {
			return nil, "", lastErr
		}
	}
	return nil, "", lastErr
}

func synthesizeOnce(ctx context.Context, client *http.Client, endpoint string, cfg TTSConfig, body []byte) ([]byte, string, bool, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeoutFromSeconds(cfg.TimeoutSeconds))
	defer cancel()

	req, err := http.NewRequestWithContext(runCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "", false, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.APIKey))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "audio/mpeg, audio/*, application/octet-stream;q=0.9")
	if strings.TrimSpace(cfg.RequestID) != "" {
		req.Header.Set("X-Client-Request-ID", strings.TrimSpace(cfg.RequestID))
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", ctx.Err() == nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		retryable := resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode == http.StatusBadGateway ||
			resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusGatewayTimeout
		return nil, "", retryable, fmt.Errorf("tts provider returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	ctype := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if ctype != "" && !strings.HasPrefix(ctype, "audio/") && !strings.HasPrefix(ctype, "application/octet-stream") {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, "", true, fmt.Errorf("tts provider returned unsupported content type %q", ctype)
	}
	if semi := strings.IndexByte(ctype, ';'); semi >= 0 {
		ctype = strings.TrimSpace(ctype[:semi])
	}
	if ctype == "" || ctype == "application/octet-stream" {
		ctype = "audio/mpeg"
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxTTSBytes+1))
	if err != nil {
		return nil, "", ctx.Err() == nil, err
	}
	if err := validateSynthesizedAudio(ctype, data); err != nil {
		return nil, "", true, err
	}
	return data, ctype, false, nil
}

func validateSynthesizedAudio(contentType string, data []byte) error {
	if len(data) == 0 {
		return errors.New("tts provider returned empty audio")
	}
	if len(data) > MaxTTSBytes {
		return errors.New("tts audio exceeds size limit")
	}
	trimmed := bytes.TrimSpace(data[:min(len(data), 128)])
	lowerPrefix := strings.ToLower(string(trimmed))
	if strings.HasPrefix(lowerPrefix, "<!doctype") ||
		strings.HasPrefix(lowerPrefix, "<html") ||
		strings.HasPrefix(lowerPrefix, "<head") ||
		strings.HasPrefix(lowerPrefix, "<?xml") ||
		strings.HasPrefix(lowerPrefix, "{") {
		return errors.New("tts provider returned non-audio markup/json payload")
	}
	if len(data) < 4 {
		return errors.New("tts audio payload too short")
	}
	if bytes.HasPrefix(data, []byte("ID3")) ||
		(data[0] == 0xFF && (data[1]&0xE0) == 0xE0) ||
		bytes.HasPrefix(data, []byte("RIFF")) ||
		bytes.HasPrefix(data, []byte("OggS")) ||
		bytes.HasPrefix(data, []byte("fLaC")) {
		return nil
	}
	return fmt.Errorf("tts provider returned unrecognized audio magic for %s", contentType)
}

// Transcribe submits recorded audio bytes to an OpenAI-compatible Whisper/STT
// transcription endpoint and returns recognized text.
func Transcribe(ctx context.Context, client *http.Client, cfg STTConfig, audio []byte, filename string) (string, error) {
	if len(audio) == 0 {
		return "", errors.New("audio payload is empty")
	}
	if len(audio) > MaxSTTBytes {
		return "", errors.New("audio payload exceeds size limit")
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return "", errors.New("stt credential is not configured")
	}
	base, err := normalizedBase(cfg.APIBase)
	if err != nil {
		return "", err
	}
	endpoint := resolveEndpoint(base, "/audio/transcriptions")
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "whisper-1"
	}
	name := filepath.Base(strings.TrimSpace(filename))
	if name == "" || name == "." || name == "/" {
		name = "voice.webm"
	}

	// Stream multipart body through io.Pipe so a 20 MiB audio buffer is never duplicated in memory.
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	contentType := mw.FormDataContentType()
	go func() {
		fw, wErr := mw.CreateFormFile("file", name)
		if wErr != nil {
			_ = pw.CloseWithError(wErr)
			return
		}
		if _, wErr = fw.Write(audio); wErr != nil {
			_ = pw.CloseWithError(wErr)
			return
		}
		if wErr = mw.WriteField("model", model); wErr != nil {
			_ = pw.CloseWithError(wErr)
			return
		}
		if lang := strings.TrimSpace(cfg.Language); lang != "" {
			if wErr = mw.WriteField("language", lang); wErr != nil {
				_ = pw.CloseWithError(wErr)
				return
			}
		}
		_ = pw.CloseWithError(mw.Close())
	}()

	runCtx, cancel := context.WithTimeout(ctx, timeoutFromSeconds(cfg.TimeoutSeconds))
	defer cancel()
	defer pr.Close()
	req, err := http.NewRequestWithContext(runCtx, http.MethodPost, endpoint, pr)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.APIKey))
	req.Header.Set("Content-Type", contentType)

	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errRaw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("stt provider returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errRaw)))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parsed) == nil && strings.TrimSpace(parsed.Text) != "" {
		return strings.TrimSpace(parsed.Text), nil
	}
	return strings.TrimSpace(string(raw)), nil
}
