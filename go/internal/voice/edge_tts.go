// Package voice implements zero-key Edge Neural TTS, Fish Audio, Gemini TTS,
// and persona voice profile helpers.
package voice

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"math/bits"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

var defaultEdgeWSDialer = &websocket.Dialer{
	HandshakeTimeout: 12 * time.Second,
	TLSClientConfig: &tls.Config{
		ClientSessionCache: tls.NewLRUClientSessionCache(64),
	},
}

const (
	EdgeTrustedClientToken = "6A5AA1D4EAFF4E9FB37E23D68491D6F4" //gitleaks:allow Public Microsoft Edge Read-Aloud client identifier
	DefaultEdgeWSSURL      = "wss://speech.platform.bing.com/consumer/speech/synthesize/readaloud/edge/v1"
	DefaultEdgeGECVersion  = "2-143.0.3650.75"
	EdgeWinEpochSeconds    = int64(11644473600)
	defaultEdgeVoice       = "zh-CN-XiaoxiaoNeural"
	FallbackEdgeVoice      = defaultEdgeVoice
	defaultEdgeTimeout     = 18 * time.Second
)

// EdgeTTSConfig defines synthesis options for the free Microsoft Edge Neural TTS service.
type EdgeTTSConfig struct {
	EndpointURL    string
	Voice          string
	Rate           string
	Pitch          string
	Volume         string
	OutputFormat   string
	GECVersion     string
	HTTPProxy      string
	TimeoutSeconds int
	RequestID      string
}

// EdgeVoiceSpec describes a curated Chinese neural voice preset.
type EdgeVoiceSpec struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Gender         string `json:"gender"`
	Style          string `json:"style"`
	Description    string `json:"description"`
	RecommendedFor string `json:"recommendedFor,omitempty"`
}

var curatedEdgeChineseVoices = []EdgeVoiceSpec{
	{
		ID:             "zh-CN-XiaoyiNeural",
		Name:           "晓伊 · 元气甜美",
		Gender:         "female",
		Style:          "cheerful",
		Description:    "清脆灵动、亲切有朝气，日常陪聊情绪感强",
		RecommendedFor: "doubao,xiaoman,erdai,hajimi",
	},
	{
		ID:             "zh-CN-XiaoxiaoNeural",
		Name:           "晓晓 · 温暖自然",
		Gender:         "female",
		Style:          "warm",
		Description:    "公认高拟人中文女声，温暖舒展、贴心细腻",
		RecommendedFor: "dafeiyu,gmei,xiaoman",
	},
	{
		ID:             "zh-TW-HsiaoChenNeural",
		Name:           "晓臻 · 活泼俏皮",
		Gender:         "female",
		Style:          "lively",
		Description:    "语调明快轻巧，亲切甜美带台湾口音",
	},
	{
		ID:             "zh-TW-HsiaoYuNeural",
		Name:           "晓雨 · 温柔知性",
		Gender:         "female",
		Style:          "gentle",
		Description:    "温柔知性姐姐声线，从容舒缓适合陪伴交谈",
		RecommendedFor: "cmei",
	},
	{
		ID:             "en-US-AvaMultilingualNeural",
		Name:           "Ava · 御姐高拟真 (多语种)",
		Gender:         "female",
		Style:          "warm",
		Description:    "新一代高拟真温润御姐女声，中文表达自然带真实呼吸气口",
		RecommendedFor: "gmei",
	},
	{
		ID:             "en-US-EmmaMultilingualNeural",
		Name:           "Emma · 清柔静谧 (多语种)",
		Gender:         "female",
		Style:          "gentle",
		Description:    "清澈舒缓、安静通透的多语种女声，适合克制陪伴角色",
		RecommendedFor: "luna-lab",
	},
	{
		ID:          "zh-CN-liaoning-XiaobeiNeural",
		Name:        "晓北 · 东北幽默",
		Gender:      "female",
		Style:       "humorous",
		Description: "带亲切东北腔调，接地气有梗",
	},
	{
		ID:          "zh-CN-shaanxi-XiaoniNeural",
		Name:        "晓妮 · 陕西特色",
		Gender:      "female",
		Style:       "warm",
		Description: "温和清爽的关中腔调，自然亲和",
	},
	{
		ID:          "zh-HK-HiuGaaiNeural",
		Name:        "晓佳 · 粤语亲和",
		Gender:      "female",
		Style:       "friendly",
		Description: "明朗自然的粤语女声",
	},
	{
		ID:          "zh-HK-HiuMaanNeural",
		Name:        "晓曼 · 粤语温婉",
		Gender:      "female",
		Style:       "gentle",
		Description: "温和柔润的粤语女声",
	},
	{
		ID:          "zh-CN-YunxiNeural",
		Name:        "云希 · 清朗男声",
		Gender:      "male",
		Style:       "bright",
		Description: "阳光干净的青年男声，口语表达自然",
	},
	{
		ID:          "zh-CN-YunjianNeural",
		Name:        "云健 · 沉稳男声",
		Gender:      "male",
		Style:       "steady",
		Description: "低沉稳重、条理清晰，适合播报与工作协助",
	},
	{
		ID:          "zh-CN-YunxiaNeural",
		Name:        "云夏 · 少年清亮",
		Gender:      "male",
		Style:       "cute",
		Description: "轻快活泼的少年音色",
	},
	{
		ID:          "zh-CN-YunyangNeural",
		Name:        "云扬 · 专业播报",
		Gender:      "male",
		Style:       "professional",
		Description: "清晰笃定的资讯播报男声",
	},
}

// EdgeChineseVoices returns the curated list of free Edge Neural Chinese voices.
func EdgeChineseVoices() []EdgeVoiceSpec {
	out := make([]EdgeVoiceSpec, len(curatedEdgeChineseVoices))
	copy(out, curatedEdgeChineseVoices)
	return out
}

// DefaultEdgeVoiceForPersona picks a distinct high-fit Chinese neural voice per persona.
func DefaultEdgeVoiceForPersona(personaID string) string {
	return DefaultPersonaVoiceProfile(personaID).EdgeVoice
}

func edgeVoiceLocale(voiceID string) string {
	parts := strings.Split(strings.TrimSpace(voiceID), "-")
	if len(parts) >= 2 && len(parts[0]) == 2 && len(parts[1]) == 2 {
		return strings.ToLower(parts[0]) + "-" + strings.ToUpper(parts[1])
	}
	return "zh-CN"
}

// IsEdgeUnsupportedVoiceError reports whether Edge-TTS rejected a configured voice ID.
func IsEdgeUnsupportedVoiceError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unsupported voice") || strings.Contains(msg, "close 1007")
}

var (
	v2SHA256Initial = [8]uint32{
		0x6A09E667, 0xBB67AE85, 0x3C6EF372, 0xA54FF53A,
		0x510E527F, 0x9B05688C, 0x1F83D9AB, 0x5BE0CD19,
	}
	v2SHA256State = [8]uint32{
		0xFD9FBEA2, 0x91243CE7, 0xBE499094, 0xCD2E1E0A,
		0x6C006F49, 0x04BD35AB, 0xFEB0A7E4, 0x03EFFBD2,
	}
	v2SHA256Schedule = [14]uint32{
		0xEB24BF9E, 0x1558691F, 0xA0C09EE2, 0x0CFA32BA,
		0xA622EE8C, 0xD1DD9491, 0xC0DD25A0, 0xF9E70AB6,
		0xF0C31573, 0x7058CE4E, 0x7188E606, 0x00E5AB33,
		0xD258B060, 0x72766564,
	}
	v2SHA256RoundConstants = [64]uint32{
		0x428A2F98, 0x71374491, 0xB5C0FBCF, 0xE9B5DBA5,
		0x3956C25B, 0x59F111F1, 0x923F82A4, 0xAB1C5ED5,
		0xD807AA98, 0x12835B01, 0x243185BE, 0x550C7DC3,
		0x72BE5D74, 0x80DEB1FE, 0x9BDC06A7, 0xC19BF174,
		0xE49B69C1, 0xEFBE4786, 0x0FC19DC6, 0x240CA1CC,
		0x2DE92C6F, 0x4A7484AA, 0x5CB0A9DC, 0x76F988DA,
		0x983E5152, 0xA831C66D, 0xB00327C8, 0xBF597FC7,
		0xC6E00BF3, 0xD5A79147, 0x06CA6351, 0x14292967,
		0x27B70A85, 0x2E1B2138, 0x4D2C6DFC, 0x53380D13,
		0x650A7354, 0x766A0ABB, 0x81C2C92E, 0x92722C85,
		0xA2BFE8A1, 0xA81A664B, 0xC24B8B70, 0xC76C51A3,
		0xD192E819, 0xD6990624, 0xF40E3585, 0x106AA070,
		0x19A4C116, 0x1E376C08, 0x2748774C, 0x34B0BCB5,
		0x391C0CB3, 0x4ED8AA4A, 0x5B9CCA4F, 0x682E6FF3,
		0x748F82EE, 0x78A5636F, 0x84C87814, 0x8CC70208,
		0x90BEFFFA, 0xA4506CEB, 0xBEF9A3F7, 0xC67178F2,
	}
	v2SHA256BlockConstants = func() [64]uint32 {
		c := v2SHA256RoundConstants
		c[14] = 0xC9DC06A7
		return c
	}()
	v2CS64Coefficients = [14][2]uint32{
		{0xE82E91B1, 0xB32700D0},
		{0x44DE24C6, 0x88DFF51D},
		{0x3BEB65BC, 0x29514038},
		{0xC89C5933, 0xB328CBDF},
		{0x8D1EC211, 0xD405B4D5},
		{0x314EF5D5, 0x26E55F3C},
		{0xE92491B1, 0x607801C6},
		{0xF0A5B9D5, 0x82B2C1FB},
		{0x06064CF3, 0xFA51A3DA},
		{0xDA79FA60, 0x207CC464},
		{0xBED20560, 0x3C3C74F3},
		{0x89F9C9F8, 0xD2D14B61},
		{0x35FA38C6, 0xBB04A2C1},
		{0xCB49E3C6, 0xC5626167},
	}
)

const (
	v2SHA256Adjustment       uint32 = 0xC9DC06A7
	v2SHA256Sigma0Adjustment uint32 = 0x059C0B80
	v2SHA256Sigma1Adjustment uint32 = 0x000B92C0
	v2CS64Factor             uint32 = 0x82893933
	v2CS64Adjustment0        uint32 = 0xF2F90B1A
	v2CS64Adjustment1        uint32 = 0x0B1A0000
)

func v2Sigma0(v uint32) uint32 {
	return bits.RotateLeft32(v, -7) ^ bits.RotateLeft32(v, -18) ^ (v >> 3)
}

func v2Sigma1(v uint32) uint32 {
	return bits.RotateLeft32(v, -17) ^ bits.RotateLeft32(v, -19) ^ (v >> 10)
}

func v2SHA256Rounds(state [8]uint32, words [64]uint32, firstRound int) [8]uint32 {
	a, b, c, d, e, f, g, h := state[0], state[1], state[2], state[3], state[4], state[5], state[6], state[7]
	constants := &v2SHA256RoundConstants
	if firstRound == 14 {
		constants = &v2SHA256BlockConstants
	}
	for i := firstRound; i < 64; i++ {
		s1 := bits.RotateLeft32(e, -6) ^ bits.RotateLeft32(e, -11) ^ bits.RotateLeft32(e, -25)
		ch := g ^ (e & (f ^ g))
		t1 := h + s1 + ch + constants[i] + words[i]
		s0 := bits.RotateLeft32(a, -2) ^ bits.RotateLeft32(a, -13) ^ bits.RotateLeft32(a, -22)
		maj := (a & b) | (c & (a | b))
		t2 := s0 + maj
		a, b, c, d, e, f, g, h = t1+t2, a, b, c, d+t1, e, f, g
	}
	return [8]uint32{a, b, c, d, e, f, g, h}
}

func v2ExpandSchedule(words *[64]uint32, firstWord int) {
	for i := firstWord; i < 64; i++ {
		words[i] = v2Sigma1(words[i-2]) + words[i-7] + v2Sigma0(words[i-15]) + words[i-16]
	}
}

func v2SHA256Init(prefix []byte) [8]uint32 {
	var words [64]uint32
	words[14] = uint32(prefix[0])<<16 | uint32(prefix[1])<<8 | uint32(prefix[2])
	words[15] = binary.BigEndian.Uint32(prefix[3:7])
	for i := 16; i < 30; i++ {
		val := v2SHA256Schedule[i-16]
		if i-2 >= 14 {
			if i == 16 {
				val += v2Sigma1(words[i-2]) ^ v2SHA256Sigma1Adjustment
			} else {
				val += v2Sigma1(words[i-2])
			}
		}
		if i-7 >= 14 {
			val += words[i-7]
		}
		if i-15 >= 14 {
			if i == 29 {
				val += v2Sigma0(words[i-15]) ^ v2SHA256Sigma0Adjustment
			} else {
				val += v2Sigma0(words[i-15])
			}
		}
		words[i] = val
	}
	words[30] = v2Sigma1(words[28]) + words[23] + v2Sigma0(words[15]) + words[14] + v2SHA256Adjustment - v2SHA256RoundConstants[14]
	v2ExpandSchedule(&words, 31)
	working := v2SHA256Rounds(v2SHA256State, words, 14)
	var out [8]uint32
	for i := 0; i < 8; i++ {
		out[i] = v2SHA256Initial[i] + working[i]
	}
	return out
}

func v2SHA256Digest(data []byte) [32]byte {
	totalLen := uint64(57 + len(data))
	padZeroCount := ((55 - int(totalLen))%64 + 64) % 64
	padded := make([]byte, 0, len(data)-7+1+padZeroCount+8)
	padded = append(padded, data[7:]...)
	padded = append(padded, 0x80)
	padded = append(padded, make([]byte, padZeroCount)...)
	padded = binary.BigEndian.AppendUint64(padded, totalLen*8)

	state := v2SHA256Init(data[:7])
	for off := 0; off < len(padded); off += 64 {
		var words [64]uint32
		for j := 0; j < 16; j++ {
			words[j] = binary.BigEndian.Uint32(padded[off+j*4 : off+(j+1)*4])
		}
		v2ExpandSchedule(&words, 16)
		working := v2SHA256Rounds(state, words, 0)
		for i := 0; i < 8; i++ {
			state[i] += working[i]
		}
	}
	var out [32]byte
	for i := 0; i < 8; i++ {
		binary.BigEndian.PutUint32(out[i*4:(i+1)*4], state[i])
	}
	return out
}

func v2WordsLE4Even(data []byte) []uint32 {
	if len(data) == 0 {
		return nil
	}
	pad := ((-len(data))%4 + 4) % 4
	padded := make([]byte, len(data)+pad)
	copy(padded, data)
	words := make([]uint32, len(padded)/4)
	for i := range words {
		words[i] = binary.LittleEndian.Uint32(padded[i*4 : (i+1)*4])
	}
	if len(words)%2 == 1 {
		words = append(words, 0)
	}
	return words
}

func v2CS64Digest(data []byte, digest [32]byte) (uint32, uint32) {
	keyA := binary.LittleEndian.Uint32(digest[0:4]) | 1
	keyB := binary.LittleEndian.Uint32(digest[4:8]) | 1
	factors := [2]uint32{keyA * v2CS64Factor, keyB * v2CS64Factor}

	terms := make([]uint32, 0, 32)
	offsets := make([]uint32, 0, 32)
	for i, pair := range v2CS64Coefficients {
		terms = append(terms, pair[0]*factors[i%2])
		offsets = append(offsets, pair[1])
	}

	in := make([]byte, 1+len(data))
	copy(in[1:], data)
	for idx, word := range v2WordsLE4Even(in) {
		var term, off uint32
		if idx%2 == 0 {
			term = word * keyA
			off = bits.RotateLeft32(word, 16) * 0xEF0569FB
		} else {
			term = word * keyB
			off = bits.RotateLeft32(word, 16) * 0xC31713DB
		}
		if idx == 0 {
			term += v2CS64Adjustment0 * factors[0]
			off += v2CS64Adjustment1
		}
		terms = append(terms, term)
		offsets = append(offsets, off)
	}

	var swapAcc, swapLast, state, acc uint32
	for i := 0; i < len(terms); i += 2 {
		x, y := terms[i], terms[i+1]
		t := bits.RotateLeft32(offsets[i]+x, 16)
		q := t * 0x76F50F34
		swapAcc += bits.RotateLeft32(q, 16)*0xC3EFEA97 + q
		t = bits.RotateLeft32(offsets[i+1]+y, 16)
		q = t * 0x1881CE3C
		swapLast = bits.RotateLeft32(q, 16)*0x35BD1EC9 + q
		swapAcc += swapLast

		state = state*keyA + x
		state = bits.RotateLeft32(state, 16) * 0xCF98B111
		state = bits.RotateLeft32(state, 16) * 0x87085B9F
		state = bits.RotateLeft32(state, 16) * 0x12CEB96D
		state = bits.RotateLeft32(state, 16) * 0x257E1D83
		acc += state
		t = state*keyB + y
		t = bits.RotateLeft32(t, 16) * 0xA27416F5
		t = bits.RotateLeft32(t, 16) * 0xD38396FF
		state = bits.RotateLeft32(bits.RotateLeft32(t, 16)*0x7C932B89, 16) * 0xBFA49F69
		acc += state
	}
	return swapLast ^ state, swapAcc ^ acc
}

// GenerateSecMSGEC computes Microsoft's 5-minute aligned v2 Sec-MS-GEC token (<16hex>-<64hex>).
func GenerateSecMSGEC(now time.Time) string {
	unixSeconds := now.UTC().Unix()
	ticks := unixSeconds + EdgeWinEpochSeconds
	ticks -= ticks % 300
	winTicks := ticks * 10_000_000
	payload := []byte(fmt.Sprintf("%d%s", winTicks, EdgeTrustedClientToken))
	digest := v2SHA256Digest(payload)
	c0, c1 := v2CS64Digest(payload, digest)
	var cs64 [8]byte
	binary.LittleEndian.PutUint32(cs64[0:4], c0)
	binary.LittleEndian.PutUint32(cs64[4:8], c1)
	return strings.ToUpper(hex.EncodeToString(cs64[:])) + "-" + strings.ToUpper(hex.EncodeToString(digest[:]))
}

func randomHexID(numBytes int) string {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func sanitizeEdgeProsody(raw, fallback string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 12 {
		return fallback
	}
	for _, r := range trimmed {
		if (r < '0' || r > '9') && !strings.ContainsRune("+-%.Hzhz", r) {
			return fallback
		}
	}
	return trimmed
}

func sanitizeEdgeVoiceID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultEdgeVoice
	}
	for _, r := range trimmed {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return defaultEdgeVoice
		}
	}
	return trimmed
}

func edgeSpeechTimestamp(t time.Time) string {
	return t.UTC().Format("Mon Jan 02 2006 15:04:05 GMT+0000 (Coordinated Universal Time)")
}

func extractEdgeAudioPayload(frame []byte) ([]byte, bool) {
	if len(frame) < 2 {
		return nil, false
	}
	headerLen := int(binary.BigEndian.Uint16(frame[:2]))
	if headerLen > 0 && 2+headerLen <= len(frame) {
		return frame[2+headerLen:], true
	}
	marker := []byte("Path:audio\r\n")
	if idx := bytes.Index(frame, marker); idx >= 0 {
		return frame[idx+len(marker):], true
	}
	return nil, false
}

// SynthesizeEdge generates speech MP3 bytes using Microsoft Edge Neural Read Aloud WebSocket.
func SynthesizeEdge(ctx context.Context, cfg EdgeTTSConfig, text string) ([]byte, string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, "", errors.New("edge tts text is empty")
	}

	baseURL := strings.TrimSpace(cfg.EndpointURL)
	if baseURL == "" {
		baseURL = DefaultEdgeWSSURL
	}
	parsedURL, err := url.Parse(baseURL)
	if err != nil || (parsedURL.Scheme != "wss" && parsedURL.Scheme != "ws") || parsedURL.Host == "" {
		return nil, "", errors.New("invalid edge tts endpoint URL")
	}

	connID := strings.TrimSpace(cfg.RequestID)
	if connID == "" {
		connID = randomHexID(16)
	}
	gecVersion := strings.TrimSpace(cfg.GECVersion)
	if gecVersion == "" {
		gecVersion = DefaultEdgeGECVersion
	}

	q := parsedURL.Query()
	q.Set("TrustedClientToken", EdgeTrustedClientToken)
	q.Set("Sec-MS-GEC", GenerateSecMSGEC(time.Now().UTC()))
	q.Set("Sec-MS-GEC-Version", gecVersion)
	q.Set("ConnectionId", connID)
	parsedURL.RawQuery = q.Encode()

	timeout := defaultEdgeTimeout
	if cfg.TimeoutSeconds > 0 && cfg.TimeoutSeconds <= 120 {
		timeout = time.Duration(cfg.TimeoutSeconds) * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	dialer := defaultEdgeWSDialer
	if proxyRaw := strings.TrimSpace(cfg.HTTPProxy); proxyRaw != "" {
		if parsedProxy, pErr := url.ParseRequestURI(proxyRaw); pErr == nil {
			cloned := *defaultEdgeWSDialer
			cloned.Proxy = http.ProxyURL(parsedProxy)
			dialer = &cloned
		}
	}

	headers := http.Header{}
	headers.Set("Pragma", "no-cache")
	headers.Set("Cache-Control", "no-cache")
	headers.Set("Origin", "chrome-extension://jdiccldimpdaibmpdkjnbmckianbfold")
	headers.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	headers.Set("Accept-Language", "en-US,en;q=0.9")
	headers.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0")
	headers.Set("Cookie", "muid="+strings.ToUpper(randomHexID(16))+";")

	conn, resp, err := dialer.DialContext(runCtx, parsedURL.String(), headers)
	if err != nil {
		if resp != nil {
			if resp.Body != nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
			}
			return nil, "", fmt.Errorf("edge tts handshake HTTP %d: %w", resp.StatusCode, err)
		}
		return nil, "", fmt.Errorf("edge tts dial failed: %w", err)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	defer conn.Close()

	if deadline, ok := runCtx.Deadline(); ok {
		_ = conn.SetReadDeadline(deadline)
		_ = conn.SetWriteDeadline(deadline)
	}
	stopCancel := context.AfterFunc(runCtx, func() {
		_ = conn.Close()
	})
	defer stopCancel()

	voiceID := sanitizeEdgeVoiceID(cfg.Voice)
	rate := sanitizeEdgeProsody(cfg.Rate, "+0%")
	pitch := sanitizeEdgeProsody(cfg.Pitch, "+0Hz")
	volume := sanitizeEdgeProsody(cfg.Volume, "+0%")
	outputFormat := strings.TrimSpace(cfg.OutputFormat)
	if outputFormat == "" {
		outputFormat = "audio-24khz-96kbitrate-mono-mp3"
	}

	ts := edgeSpeechTimestamp(time.Now())
	configMsg := fmt.Sprintf(
		"X-Timestamp:%s\r\nContent-Type:application/json; charset=utf-8\r\nPath:speech.config\r\n\r\n{\"context\":{\"synthesis\":{\"audio\":{\"metadataoptions\":{\"sentenceBoundaryEnabled\":\"false\",\"wordBoundaryEnabled\":\"false\"},\"outputFormat\":%q}}}}",
		ts,
		outputFormat,
	)
	if err := conn.WriteMessage(websocket.TextMessage, []byte(configMsg)); err != nil {
		return nil, "", fmt.Errorf("edge tts write config: %w", err)
	}

	escapedText := html.EscapeString(text)
	ssmlBody := fmt.Sprintf(
		"<speak version='1.0' xmlns='http://www.w3.org/2001/10/synthesis' xml:lang='%s'><voice name='%s'><prosody pitch='%s' rate='%s' volume='%s'>%s</prosody></voice></speak>",
		edgeVoiceLocale(voiceID),
		voiceID,
		pitch,
		rate,
		volume,
		escapedText,
	)
	ssmlMsg := fmt.Sprintf(
		"X-RequestId:%s\r\nContent-Type:application/ssml+xml\r\nX-Timestamp:%sZ\r\nPath:ssml\r\n\r\n%s",
		connID,
		ts,
		ssmlBody,
	)
	if err := conn.WriteMessage(websocket.TextMessage, []byte(ssmlMsg)); err != nil {
		return nil, "", fmt.Errorf("edge tts write ssml: %w", err)
	}

	var audioBuf bytes.Buffer
	for {
		msgType, payload, readErr := conn.ReadMessage()
		if readErr != nil {
			if audioBuf.Len() > 0 && runCtx.Err() == nil {
				break
			}
			return nil, "", fmt.Errorf("edge tts read frame: %w", readErr)
		}
		switch msgType {
		case websocket.BinaryMessage:
			if chunk, ok := extractEdgeAudioPayload(payload); ok && len(chunk) > 0 {
				if audioBuf.Len()+len(chunk) > MaxTTSBytes {
					return nil, "", errors.New("edge tts audio exceeds size limit")
				}
				_, _ = audioBuf.Write(chunk)
			}
		case websocket.TextMessage:
			if strings.Contains(string(payload), "Path:turn.end") {
				if audioBuf.Len() == 0 {
					return nil, "", errors.New("edge tts returned empty audio")
				}
				return audioBuf.Bytes(), "audio/mpeg", nil
			}
		}
	}

	if audioBuf.Len() == 0 {
		return nil, "", errors.New("edge tts returned empty audio")
	}
	return audioBuf.Bytes(), "audio/mpeg", nil
}
