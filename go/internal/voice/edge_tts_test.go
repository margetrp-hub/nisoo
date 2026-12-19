package voice

import (
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestGenerateSecMSGECAndPersonaVoices(t *testing.T) {
	t.Parallel()

	cases := []struct {
		ts   time.Time
		want string
	}{
		{
			ts:   time.Date(2026, 11, 29, 7, 13, 45, 0, time.UTC),
			want: "2E1658DB6C003DD6-4E8E0DB2377EDCE4CB293B793124FECB77127998AF83C35E3185A53842FD0691",
		},
		{
			ts:   time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC),
			want: "CDED7B234134FC88-01BE6EEC2F71A98BBA79678B3AA94943B81A567453D989391BB47C25E1F412E8",
		},
	}
	for _, tc := range cases {
		got := GenerateSecMSGEC(tc.ts)
		if got != tc.want || len(got) != 81 {
			t.Fatalf("GenerateSecMSGEC(%v) = %q (len=%d), want %q", tc.ts, got, len(got), tc.want)
		}
	}

	// Time within same 5-minute window must yield identical Sec-MS-GEC.
	sameWindow := cases[0].ts.Add(30 * time.Second)
	if GenerateSecMSGEC(sameWindow) != cases[0].want {
		t.Fatal("expected identical Sec-MS-GEC inside same 5-minute bucket")
	}

	if v := DefaultEdgeVoiceForPersona("xiaoman"); v != "zh-CN-XiaoxiaoNeural" {
		t.Fatalf("xiaoman default voice = %q", v)
	}
	if v := DefaultEdgeVoiceForPersona("doubao"); v != "zh-CN-XiaoyiNeural" {
		t.Fatalf("doubao default voice = %q", v)
	}
	if v := DefaultEdgeVoiceForPersona("hajimi"); v != "zh-TW-HsiaoChenNeural" {
		t.Fatalf("hajimi default voice = %q", v)
	}
	if v := DefaultEdgeVoiceForPersona("cmei"); v != "zh-TW-HsiaoYuNeural" {
		t.Fatalf("cmei default voice = %q", v)
	}
	if got := edgeVoiceLocale("zh-TW-HsiaoChenNeural"); got != "zh-TW" {
		t.Fatalf("edgeVoiceLocale(zh-TW-HsiaoChenNeural) = %q", got)
	}
	if !IsEdgeUnsupportedVoiceError(errors.New("edge tts read frame: websocket: close 1007 (invalid payload data): Unsupported voice zh-CN-XiaomengNeural.")) {
		t.Fatal("expected IsEdgeUnsupportedVoiceError to detect close 1007 Unsupported voice")
	}
	if len(EdgeChineseVoices()) < 6 {
		t.Fatalf("expected curated Chinese voice list, got %d", len(EdgeChineseVoices()))
	}
}

func TestSynthesizeEdgeMockWebSocket(t *testing.T) {
	t.Parallel()

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var (
		capturedSSML       string
		capturedToken      string
		capturedGEC        string
		capturedGECVersion string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedToken = r.URL.Query().Get("TrustedClientToken")
		capturedGEC = r.URL.Query().Get("Sec-MS-GEC")
		capturedGECVersion = r.URL.Query().Get("Sec-MS-GEC-Version")
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		for {
			_, raw, readErr := conn.ReadMessage()
			if readErr != nil {
				return
			}
			msg := string(raw)
			if strings.Contains(msg, "Path:ssml") {
				capturedSSML = msg
				header := []byte("X-RequestId:req1\r\nContent-Type:audio/mpeg\r\nPath:audio\r\n")
				frame := make([]byte, 2+len(header)+len("ID3-EDGE-MP3"))
				binary.BigEndian.PutUint16(frame[:2], uint16(len(header)))
				copy(frame[2:], header)
				copy(frame[2+len(header):], []byte("ID3-EDGE-MP3"))
				_ = conn.WriteMessage(websocket.BinaryMessage, frame)
				_ = conn.WriteMessage(websocket.TextMessage, []byte("X-RequestId:req1\r\nPath:turn.end\r\n\r\n"))
				return
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	audio, mimeType, err := SynthesizeEdge(t.Context(), EdgeTTSConfig{
		EndpointURL: wsURL,
		Voice:       "zh-TW-HsiaoChenNeural",
		Rate:        "+5%",
		Pitch:       "+2Hz",
	}, "今天 & 明天 <开心>")
	if err != nil {
		t.Fatalf("SynthesizeEdge failed: %v", err)
	}
	if mimeType != "audio/mpeg" || string(audio) != "ID3-EDGE-MP3" {
		t.Fatalf("unexpected edge tts output: mime=%q audio=%q", mimeType, string(audio))
	}
	if capturedToken != EdgeTrustedClientToken || len(capturedGEC) != 81 || !strings.Contains(capturedGEC, "-") || capturedGECVersion != DefaultEdgeGECVersion {
		t.Fatalf("invalid handshake query: token=%q gec=%q ver=%q", capturedToken, capturedGEC, capturedGECVersion)
	}
	if !strings.Contains(capturedSSML, "xml:lang='zh-TW'") || !strings.Contains(capturedSSML, "zh-TW-HsiaoChenNeural") || !strings.Contains(capturedSSML, "&amp;") || !strings.Contains(capturedSSML, "&lt;开心&gt;") {
		t.Fatalf("unexpected SSML payload: %s", capturedSSML)
	}
}
