package voice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSynthesizeGeminiWrapsPCMIntoValidWAV(t *testing.T) {
	t.Parallel()

	pcmSamples := []byte{0x00, 0x01, 0x10, 0x02, 0x20, 0x03, 0x30, 0x04}
	var gotKey string
	var gotVoice string
	var gotText string
	var gotStyle string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1beta/models/gemini-3.8-flash-tts:generateContent" {
			t.Fatalf("unexpected endpoint: %s %s", r.Method, r.URL.Path)
		}
		gotKey = r.Header.Get("x-goog-api-key")
		var req struct {
			Contents []struct {
				Parts []struct {
					Text           string `json:"text"`
					SpeechMetadata struct {
						Style string `json:"style"`
					} `json:"speechMetadata"`
				} `json:"parts"`
			} `json:"contents"`
			GenerationConfig struct {
				ResponseModalities []string `json:"responseModalities"`
				SpeechConfig       struct {
					VoiceConfig struct {
						PrebuiltVoiceConfig struct {
							VoiceName string `json:"voiceName"`
						} `json:"prebuiltVoiceConfig"`
					} `json:"voiceConfig"`
				} `json:"speechConfig"`
			} `json:"generationConfig"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		gotVoice = req.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName
		if len(req.Contents) > 0 && len(req.Contents[0].Parts) > 0 {
			gotText = req.Contents[0].Parts[0].Text
			gotStyle = req.Contents[0].Parts[0].SpeechMetadata.Style
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{
					"content": map[string]any{
						"parts": []map[string]any{
							{
								"inlineData": map[string]any{
									"mimeType": "audio/L16;codec=pcm;rate=24000",
									"data":     base64.StdEncoding.EncodeToString(pcmSamples),
								},
							},
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	wavBytes, mimeType, err := SynthesizeGemini(context.Background(), srv.Client(), GeminiTTSConfig{
		APIBase:   srv.URL + "/v1beta",
		APIKey:    "test-gemini-key",
		Voice:     "Leda",
		StyleHint: "甜美灵动少女微信语音口吻：",
	}, "早安呀，今天也元气满满！")
	if err != nil {
		t.Fatalf("SynthesizeGemini failed: %v", err)
	}
	if mimeType != "audio/wav" || gotKey != "test-gemini-key" || gotVoice != "Leda" {
		t.Fatalf("mime=%q key=%q voice=%q", mimeType, gotKey, gotVoice)
	}
	if gotText != "早安呀，今天也元气满满！" || gotStyle != "甜美灵动少女微信语音口吻" {
		t.Fatalf("expected clean transcript + structured speechMetadata.style, got text=%q style=%q", gotText, gotStyle)
	}
	if len(wavBytes) != 44+len(pcmSamples) {
		t.Fatalf("expected 44-byte WAV header + PCM (%d bytes), got %d", 44+len(pcmSamples), len(wavBytes))
	}
	if string(wavBytes[:4]) != "RIFF" || string(wavBytes[8:12]) != "WAVE" || string(wavBytes[36:40]) != "data" {
		t.Fatalf("invalid WAV magic header: %q", wavBytes[:12])
	}
	sampleRate := binary.LittleEndian.Uint32(wavBytes[24:28])
	if sampleRate != 24000 || !bytes.Equal(wavBytes[44:], pcmSamples) {
		t.Fatalf("unexpected WAV rate=%d or data mismatch", sampleRate)
	}
}
