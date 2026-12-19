package voice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var paralinguisticTagPattern = regexp.MustCompile(`(?i)\s*(?:\[(?:laugh|chuckle|sigh|gasp|pause|breath|smile|giggle|cry|cough)\]|（(?:轻笑|笑声|叹气|停顿|喘气|抽泣)）|\((?:laugh|sigh|chuckle|pause)\))\s*`)

// StripParalinguisticTags removes expressive sidecar markers so regular TTS engines
// never pronounce literal stage directions when falling back.
func StripParalinguisticTags(text string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	cleaned := paralinguisticTagPattern.ReplaceAllString(text, " ")
	return strings.TrimSpace(strings.Join(strings.Fields(cleaned), " "))
}

// SynthesizeEmotionSidecar invokes an optional local or container-hosted expressive
// TTS sidecar (e.g. CosyVoice / IndexTTS / Fish-Speech adapter) over HTTP.
func SynthesizeEmotionSidecar(
	ctx context.Context,
	client *http.Client,
	sidecarURL, apiKey, voiceID, personaID, text string,
) ([]byte, string, error) {
	base := strings.TrimRight(strings.TrimSpace(sidecarURL), "/")
	if base == "" {
		return nil, "", errors.New("emotion tts sidecar url is not configured")
	}
	if strings.TrimSpace(text) == "" {
		return nil, "", errors.New("tts text is empty")
	}
	endpoint := base + "/v1/tts"
	if strings.HasSuffix(strings.ToLower(base), "/v1/tts") || strings.HasSuffix(strings.ToLower(base), "/tts") {
		endpoint = base
	}
	payload := map[string]any{
		"text":       text,
		"voice_id":   strings.TrimSpace(voiceID),
		"persona_id": strings.TrimSpace(personaID),
		"format":     "wav",
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(apiKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, "", fmt.Errorf("emotion tts sidecar returned HTTP %d", resp.StatusCode)
	}

	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if strings.Contains(ct, "application/json") {
		var envelope struct {
			AudioBase64 string `json:"audio_base64"`
			MimeType    string `json:"mime_type"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, MaxTTSBytes*2)).Decode(&envelope); err != nil || strings.TrimSpace(envelope.AudioBase64) == "" {
			return nil, "", errors.New("invalid json payload from emotion tts sidecar")
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(envelope.AudioBase64))
		if err != nil || len(decoded) == 0 || len(decoded) > MaxTTSBytes {
			return nil, "", errors.New("invalid audio_base64 from emotion tts sidecar")
		}
		mimeType := strings.TrimSpace(envelope.MimeType)
		if mimeType == "" {
			mimeType = "audio/wav"
		}
		return decoded, mimeType, nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxTTSBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(body) > MaxTTSBytes {
		return nil, "", errors.New("emotion tts audio exceeds max bytes")
	}
	if len(body) == 0 {
		return nil, "", errors.New("empty audio response from emotion tts sidecar")
	}
	if ct == "" || !strings.HasPrefix(ct, "audio/") {
		ct = "audio/wav"
	}
	return body, ct, nil
}
