package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"erdai-agent-core/internal/voice"
	"github.com/gorilla/websocket"
)

func TestTTSRequestRequiresVoiceIntentUnlessAlwaysEnabled(t *testing.T) {
	policy := grokTTSPolicy{
		TriggerKeywords: []string{"\u53d1\u8bed\u97f3", "tts"},
	}
	if ttsRequested("\u4f60\u597d\u5417", policy) {
		t.Fatal("ordinary chat unexpectedly requested TTS")
	}
	if !ttsRequested("\u8bf7\u53d1\u8bed\u97f3\u56de\u590d", policy) {
		t.Fatal("voice request was not recognized")
	}
	if ttsRequested("不要发语音，打字就行", policy) || ttsRequested("别发语音了", policy) || ttsRequested("关闭语音模式", policy) {
		t.Fatal("negated voice message must not trigger TTS")
	}
	if !ttsPersonaAllowed("luna-lab", grokTTSPolicy{}) {
		t.Fatal("luna-lab (Luna) must be allowed in default TTS persona list")
	}
	policy.Always = true
	if !ttsRequested("\u4f60\u597d\u5417", policy) {
		t.Fatal("always-enabled TTS did not trigger")
	}
}

func TestConversationVoiceModeToggleAndContinuousSpeech(t *testing.T) {
	audio := []byte("ID3\x04\x00voice-mode-audio")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(audio)
	}))
	defer server.Close()

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.client = server.Client()
	runtime.grokAPIKey = "tts-test-key"
	runtime.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, runtime.configStore.db, "grok_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "grok", "ttsApiBase": server.URL + "/v1",
		"ttsCredentialRef": "ERDAI_GROK_API_KEY", "ttsVoiceId": "eve",
		"ttsLanguage": "zh", "ttsMaxChars": 240,
	})

	run := runRecord{
		ID: "run-vm-1", EventID: "evt-vm-1",
		Transport: webchatTransport, ConversationRef: "mobile:sess-vm",
		ConversationKind: "private", PersonaID: "doubao",
	}

	// 1. Enable voice interaction mode via natural command -> returns persona reply + attaches speech immediately
	enableReply, handled := runtime.tryHandleVoiceModeCommand(context.Background(), run, "开启语音互动模式")
	if !handled || enableReply.Text == "" {
		t.Fatalf("expected voice mode enable handled, got handled=%v reply=%+v", handled, enableReply)
	}
	enableReply = runtime.maybeAttachPersonaSpeech(context.Background(), run, "开启语音互动模式", enableReply)
	if len(enableReply.Attachments) != 1 || enableReply.Attachments[0].Kind != "audio" {
		t.Fatalf("expected audio attachment on voice mode enable, got %+v", enableReply.Attachments)
	}

	// 2. Ordinary follow-up message without "语音" keyword still gets speech while voice mode is active
	run2 := run
	run2.ID = "run-vm-2"
	run2.EventID = "evt-vm-2"
	followReply := runtime.maybeAttachPersonaSpeech(context.Background(), run2, "今天吃了什么好吃的", agentReply{Text: "刚炫了两个热乎的小笼包，超香的～"})
	if len(followReply.Attachments) != 1 || followReply.Attachments[0].Kind != "audio" {
		t.Fatalf("expected continuous voice reply during active voice mode, got %+v", followReply.Attachments)
	}

	// 3. Disable voice mode -> returns plain text confirmation and stops attaching speech
	run3 := run
	run3.ID = "run-vm-3"
	run3.EventID = "evt-vm-3"
	disableReply, handledOff := runtime.tryHandleVoiceModeCommand(context.Background(), run3, "关闭语音模式")
	if !handledOff || disableReply.Text == "" {
		t.Fatalf("expected voice mode disable handled, got %v %+v", handledOff, disableReply)
	}
	disableReply = runtime.maybeAttachPersonaSpeech(context.Background(), run3, "关闭语音模式", disableReply)
	if len(disableReply.Attachments) != 0 {
		t.Fatalf("expected no audio attachment when disabling voice mode, got %+v", disableReply.Attachments)
	}

	// 4. Subsequent chat returns to plain text
	run4 := run
	run4.ID = "run-vm-4"
	run4.EventID = "evt-vm-4"
	afterOff := runtime.maybeAttachPersonaSpeech(context.Background(), run4, "那我们继续打字聊", agentReply{Text: "好呀，打字聊也随时都在～"})
	if len(afterOff.Attachments) != 0 {
		t.Fatalf("expected plain text after voice mode disabled, got %+v", afterOff.Attachments)
	}
}

func TestMaybeAttachPersonaSpeechStoresMP3AndUsesOfficialPayload(t *testing.T) {
	var received struct {
		Text     string `json:"text"`
		VoiceID  string `json:"voice_id"`
		Language string `json:"language"`
	}
	audio := []byte("ID3\x04\x00test-audio")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/tts" {
			t.Fatalf("TTS request = %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer tts-test-key" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(audio)
	}))
	defer server.Close()

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.client = server.Client()
	runtime.grokAPIKey = "tts-test-key"
	runtime.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, runtime.configStore.db, "grok_policy", map[string]any{
		"ttsEnabled": true, "ttsApiBase": server.URL + "/v1",
		"ttsCredentialRef": "ERDAI_GROK_API_KEY", "ttsVoiceId": "ara",
		"ttsLanguage": "zh", "ttsPersonaIds": []string{"xiaoman"},
		"ttsTriggerKeywords": []string{"\u53d1\u8bed\u97f3"}, "ttsMaxChars": 240,
	})

	reply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-tts", EventID: "event-tts", PersonaID: "xiaoman"},
		"\u8bf7\u53d1\u8bed\u97f3",
		agentReply{Text: "\u4f60\u597d\uff0c\u6211\u662f\u5c0f\u52a9\u7406\u3002"},
	)
	if len(reply.Attachments) != 1 {
		t.Fatalf("attachments = %+v", reply.Attachments)
	}
	attachment := reply.Attachments[0]
	if attachment.Kind != "audio" || attachment.MimeType != "audio/mpeg" ||
		!bytes.HasSuffix([]byte(attachment.LocalPath), []byte(".mp3")) {
		t.Fatalf("audio attachment = %+v", attachment)
	}
	if received.Text == "" || received.VoiceID != "eve" || received.Language != "zh" {
		t.Fatalf("TTS payload = %+v", received)
	}
	stored, err := os.ReadFile(filepath.Join(runtime.mediaDir, filepath.Base(attachment.LocalPath)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, audio) {
		t.Fatalf("stored audio = %q", stored)
	}
}

func startMockEdgeWSSServer(t *testing.T, mp3Payload []byte, expectedVoice *string) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			msgType, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if msgType != websocket.TextMessage {
				continue
			}
			txt := string(data)
			if strings.Contains(txt, "Path:ssml") {
				if expectedVoice != nil && !strings.Contains(txt, *expectedVoice) {
					t.Errorf("expected voice %s in SSML, got %s", *expectedVoice, txt)
				}
				frame := append([]byte{0x00, 0x0a}, []byte("Path:audio")...)
				frame = append(frame, mp3Payload...)
				_ = conn.WriteMessage(websocket.BinaryMessage, frame)
				_ = conn.WriteMessage(websocket.TextMessage, []byte("Path:turn.end\r\n\r\n{}"))
				return
			}
		}
	}))
}

func TestEdgeTTSToQQSilkAndGracefulFallback(t *testing.T) {
	wantVoice := "zh-CN-XiaoxiaoNeural"
	mp3Bytes := []byte("ID3\x04\x00edge-dafeiyu-voice")
	edgeSrv := startMockEdgeWSSServer(t, mp3Bytes, &wantVoice)
	defer edgeSrv.Close()
	t.Setenv("ERDAI_EDGE_TTS_WSS_URL", "ws"+strings.TrimPrefix(edgeSrv.URL, "http"))

	silkPayload := []byte("\x02#!SILK_V3fake-silk-frames")
	var encodeCalls int
	mediaCheckSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/encode-silk" || r.Header.Get("Authorization") != "Bearer media-check-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		encodeCalls++
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(silkPayload)
	}))
	defer mediaCheckSrv.Close()
	t.Setenv("ERDAI_MEDIA_CHECK_URL", mediaCheckSrv.URL)
	t.Setenv("ERDAI_MEDIA_CHECK_TOKEN", "media-check-tok")

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.mediaDir = filepath.Join(t.TempDir(), "media")
	_, _ = runtime.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
		PersonaID: "dafeiyu", Engine: "edge", VoiceID: wantVoice,
	})
	setTestIntegration(t, runtime.configStore.db, "grok_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "edge",
		"ttsPersonaIds": []string{"dafeiyu", "doubao"},
		"ttsMaxChars":   180,
	})

	reply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-qq-silk", EventID: "evt-qq-silk", Transport: qqOfficialTransport, ConversationKind: "private", PersonaID: "dafeiyu"},
		"大肥鱼，用语音跟我打个招呼",
		agentReply{Text: "哈喽，我是大肥鱼，今天白米饭管够。"},
	)
	if encodeCalls != 1 || len(reply.Attachments) != 1 {
		t.Fatalf("expected silk attachment, calls=%d attachments=%+v", encodeCalls, reply.Attachments)
	}
	att := reply.Attachments[0]
	if att.MimeType != "audio/silk" || !strings.HasSuffix(att.LocalPath, ".silk") {
		t.Fatalf("unexpected silk attachment: %+v", att)
	}
	stored, err := os.ReadFile(filepath.Join(runtime.mediaDir, filepath.Base(att.LocalPath)))
	if err != nil || !bytes.Equal(stored, silkPayload) {
		t.Fatalf("stored silk mismatch: err=%v len=%d", err, len(stored))
	}

	// Transcoder failure on QQ must degrade cleanly to plain text without non-silk audio attachment
	t.Setenv("ERDAI_MEDIA_CHECK_TOKEN", "wrong-token")
	fallbackReply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-qq-fail", EventID: "evt-qq-fail", Transport: qqOfficialTransport, ConversationKind: "private", PersonaID: "dafeiyu"},
		"发语音",
		agentReply{Text: "降级为纯文字也要稳稳回复。"},
	)
	if len(fallbackReply.Attachments) != 0 {
		t.Fatalf("expected graceful degradation to text only, got %+v", fallbackReply.Attachments)
	}
}

func TestGroupCasualTTSProbabilityAndCooldown(t *testing.T) {
	runtime := newIdleRuntime(t)
	defer runtime.Close()

	enabled := true
	policy := grokTTSPolicy{
		Enabled:                true,
		Engine:                 "edge",
		PersonaIDs:             []string{"dafeiyu"},
		GroupCasualEnabled:     &enabled,
		GroupCasualProbability: 0.5,
		GroupCooldownSeconds:   1800,
	}

	// Code blocks must never trigger casual group speech
	if ok, _ := runtime.shouldAttachPersonaSpeech(runRecord{ID: "r1", EventID: "e1", ConversationKind: "group", ConversationRef: "grp-1", PersonaID: "dafeiyu"}, "聊聊", "```go\nfmt.Println(1)\n```", policy); ok {
		t.Fatal("code block should not trigger casual speech")
	}

	// Find deterministic event seed that passes 0.5 roll
	var hitRun runRecord
	for i := 0; i < 40; i++ {
		cand := runRecord{ID: fmt.Sprintf("r-%d", i), EventID: fmt.Sprintf("e-%d", i), ConversationKind: "group", ConversationRef: "grp-1", PersonaID: "dafeiyu"}
		if deterministicGroupSpeechRoll(cand) < 0.5 {
			hitRun = cand
			break
		}
	}
	if hitRun.ID == "" {
		t.Fatal("failed to find seed within 40 tries")
	}

	ok, casual := runtime.shouldAttachPersonaSpeech(hitRun, "哈哈今天摸鱼", "对呀，能省一点算一点，咱先把这波需求稳稳摸过去。", policy)
	if !ok || !casual {
		t.Fatal("expected first casual group speech to trigger")
	}
	// Reset cooldown and verify shell commands, technical disclaimers, >48 chars, and high-ASCII text are blocked
	for _, tc := range []struct {
		name  string
		msg   string
		reply string
	}{
		{name: "shell input", msg: "ip addr", reply: "想套我服务器地址啊，门都没有。"},
		{name: "tool disclaimer", msg: "帮我看下", reply: "我这里没有终端执行工具，你把输出贴来我看看。"},
		{name: "admin notice", msg: "画个风景", reply: "与姐姐们无关的杂图仅限管理员使用哦。"},
		{name: "over 48 chars", msg: "今天怎样", reply: "今天状态还不错啦，就是有点忙不过来，晚上准备好好吃一顿大餐顺便再早点休息，弥补一下这周的疲惫明天还要继续忙呢。"},
		{name: "high ascii", msg: "什么命令", reply: "试试 ip addr show eth0 up 吧。"},
	} {
		runtime.groupTTSMu.Lock()
		runtime.groupTTSLastAt = map[string]time.Time{}
		runtime.groupTTSMu.Unlock()
		if blockedOK, _ := runtime.shouldAttachPersonaSpeech(hitRun, tc.msg, tc.reply, policy); blockedOK {
			t.Fatalf("casual group speech should be blocked for %s (%q / %q)", tc.name, tc.msg, tc.reply)
		}
	}
	// Second trigger in same group within cooldown must be blocked
	runtime.groupTTSMu.Lock()
	runtime.groupTTSLastAt["grp-1"] = time.Now().UTC()
	runtime.groupTTSMu.Unlock()
	if ok2, _ := runtime.shouldAttachPersonaSpeech(hitRun, "接着聊", "对呀，能省一点算一点，咱先把这波需求稳稳摸过去。", policy); ok2 {
		t.Fatal("expected cooldown to block consecutive group casual speech")
	}
}

func TestRoleAndDurableCommandsAdminOnly(t *testing.T) {
	runtime := newIdleRuntime(t)
	defer runtime.Close()
	ownerOpenID := "OWNER_QQ_OPENID_32CHARS_EXAMPLE1"
	setTestIntegration(t, runtime.configStore.db, "qq_official", map[string]any{
		"adminOpenIds": ownerOpenID,
	})
	pseudonym := runtime.platformPseudonym("sender", ownerOpenID)

	// Non-admin blocked silently from /角色列表, /切换角色, and /任务
	for _, cmd := range []string{"/角色", "/角色列表", "/切换角色 doubao", "/撤销角色切换"} {
		reply, handled, err := runtime.roleCommandReply(runRecord{IsAdmin: false, SenderRef: "member-1"}, cmd)
		if !handled || !errors.Is(err, errAdminCommandSuppressed) || reply.Text != "" || len(reply.Attachments) != 0 {
			t.Fatalf("non-admin should be silently suppressed on %s: handled=%v err=%v reply=%+v", cmd, handled, err, reply)
		}
	}
	jobReply, err := runtime.handleDurableJobDirectCommand(context.Background(), runRecord{IsAdmin: false, SenderRef: "member-1"}, coreDirectCommand{Kind: directCommandDurableJob})
	if !errors.Is(err, errAdminCommandSuppressed) || jobReply.Text != "" || len(jobReply.Attachments) != 0 {
		t.Fatalf("non-admin should be silently suppressed on durable job command: err=%v reply=%+v", err, jobReply)
	}

	// End-to-end queued run for non-admin /切换角色 doubao must produce 0 outbox deliveries
	dormant := newDormantRuntime(t)
	ciphertext, err := dormant.encrypt([]byte("/切换角色 doubao"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := dormant.db.Exec(`INSERT INTO agent_runs (
		id, event_id, message_id, reply_to_message_id, thread_key, transport, reply_handle,
		conversation_ref, conversation_kind, sender_ref, persona_id, input_cipher,
		attachments_cipher, is_admin, is_wake, is_mention_bot, ownership_reason, state,
		created_at, updated_at
	) VALUES ('run-nonadmin-cmd', 'evt-nonadmin-cmd', '', '', '', 'qq_official', 'reply-grp', 'group-1', 'group',
		'member-1', 'hajimi', ?, NULL, 0, 1, 1, 'direct_address', 'queued', ?, ?)`,
		ciphertext, now, now); err != nil {
		t.Fatal(err)
	}
	if !dormant.processNext(context.Background()) {
		t.Fatal("expected processNext to claim queued non-admin command run")
	}
	var deliveryCount int
	if err := dormant.db.QueryRow(`SELECT count(*) FROM agent_deliveries WHERE run_id = 'run-nonadmin-cmd'`).Scan(&deliveryCount); err != nil {
		t.Fatal(err)
	}
	if deliveryCount != 0 {
		t.Fatalf("expected 0 outbox deliveries for suppressed non-admin command, got %d", deliveryCount)
	}
	var runState, errorCode string
	if err := dormant.db.QueryRow(`SELECT state, COALESCE(error_code, '') FROM agent_runs WHERE id = 'run-nonadmin-cmd'`).Scan(&runState, &errorCode); err != nil {
		t.Fatal(err)
	}
	if runState != "failed" || errorCode != "admin_command_suppressed" {
		t.Fatalf("expected state=failed error_code=admin_command_suppressed, got state=%q error_code=%q", runState, errorCode)
	}

	// Admin with pseudonymized SenderRef passes trustedRoleSwitch and can query /角色列表
	adminRun := runRecord{IsAdmin: true, SenderRef: pseudonym}
	if !runtime.trustedRoleSwitch(adminRun) {
		t.Fatalf("expected pseudonymized admin SenderRef to pass trustedRoleSwitch")
	}
	listReply, handled, err := runtime.roleCommandReply(adminRun, "/角色列表")
	if err != nil || !handled || !strings.Contains(listReply.Text, "可用角色") {
		t.Fatalf("admin should pass /角色列表: handled=%v err=%v reply=%+v", handled, err, listReply)
	}
}

func TestCleanTextForTTSStripsDuplicateVoiceStageLabel(t *testing.T) {
	got := cleanTextForTTS("嗨，长岛的雪~这么晚还没睡呀？（语音：嗨~长岛的雪，晚上好呀！）", 180)
	want := "嗨，长岛的雪这么晚还没睡呀？"
	if got != want {
		t.Fatalf("cleanTextForTTS duplicate stage label = %q, want %q", got, want)
	}
	onlyStage := cleanTextForTTS("（语音：晚上好呀！）", 180)
	if onlyStage != "晚上好呀！" {
		t.Fatalf("cleanTextForTTS stage-only text = %q, want %q", onlyStage, "晚上好呀！")
	}
}

func TestEdgeTTSUnsupportedVoiceAutoFallbackToSilk(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var seenVoices []string
	edgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			txt := string(data)
			if !strings.Contains(txt, "Path:ssml") {
				continue
			}
			if strings.Contains(txt, "zh-CN-XiaomengNeural") {
				seenVoices = append(seenVoices, "zh-CN-XiaomengNeural")
				_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(1007, "Unsupported voice zh-CN-XiaomengNeural."))
				return
			}
			if strings.Contains(txt, "zh-CN-XiaoxiaoNeural") {
				seenVoices = append(seenVoices, "zh-CN-XiaoxiaoNeural")
				frame := append([]byte{0x00, 0x0a}, []byte("Path:audio")...)
				frame = append(frame, []byte("ID3\x04\x00fallback-voice")...)
				_ = conn.WriteMessage(websocket.BinaryMessage, frame)
				_ = conn.WriteMessage(websocket.TextMessage, []byte("Path:turn.end\r\n\r\n{}"))
				return
			}
		}
	}))
	defer edgeSrv.Close()
	t.Setenv("ERDAI_EDGE_TTS_WSS_URL", "ws"+strings.TrimPrefix(edgeSrv.URL, "http"))

	silkPayload := []byte("\x02#!SILK_V3fallback-silk")
	mediaCheckSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/encode-silk" || r.Header.Get("Authorization") != "Bearer media-check-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(silkPayload)
	}))
	defer mediaCheckSrv.Close()
	t.Setenv("ERDAI_MEDIA_CHECK_URL", mediaCheckSrv.URL)
	t.Setenv("ERDAI_MEDIA_CHECK_TOKEN", "media-check-tok")

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.mediaDir = filepath.Join(t.TempDir(), "media")
	_, _ = runtime.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
		PersonaID: "hajimi", Engine: "edge", VoiceID: "zh-CN-XiaomengNeural", Rate: "+5%", Pitch: "+2Hz",
	})
	setTestIntegration(t, runtime.configStore.db, "grok_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "edge", "ttsPersonaIds": []string{"hajimi"}, "ttsMaxChars": 180,
	})

	reply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-fallback", EventID: "evt-fallback", Transport: qqOfficialTransport, ConversationKind: "private", PersonaID: "hajimi"},
		"用语音跟我打个招呼",
		agentReply{Text: "嗨，这么晚还没睡呀？"},
	)
	if len(reply.Attachments) != 1 || reply.Attachments[0].MimeType != "audio/silk" {
		t.Fatalf("expected fallback silk attachment, got %+v (seen=%v)", reply.Attachments, seenVoices)
	}
	if len(seenVoices) != 2 || seenVoices[0] != "zh-CN-XiaomengNeural" || seenVoices[1] != "zh-CN-XiaoxiaoNeural" {
		t.Fatalf("unexpected voice retry sequence: %v", seenVoices)
	}
}

func TestMaybeAttachPersonaSpeechStripsStageLabelAndSendsVoiceOnlyOnQQ(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	edgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if strings.Contains(string(data), "Path:ssml") {
				frame := append([]byte{0x00, 0x0a}, []byte("Path:audio")...)
				frame = append(frame, []byte("ID3\x04\x00voice-only")...)
				_ = conn.WriteMessage(websocket.BinaryMessage, frame)
				_ = conn.WriteMessage(websocket.TextMessage, []byte("Path:turn.end\r\n\r\n{}"))
				return
			}
		}
	}))
	defer edgeSrv.Close()
	t.Setenv("ERDAI_EDGE_TTS_WSS_URL", "ws"+strings.TrimPrefix(edgeSrv.URL, "http"))

	silkPayload := []byte("\x02#!SILK_V3voice-only")
	mediaCheckSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/encode-silk" || r.Header.Get("Authorization") != "Bearer media-check-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(silkPayload)
	}))
	defer mediaCheckSrv.Close()
	t.Setenv("ERDAI_MEDIA_CHECK_URL", mediaCheckSrv.URL)
	t.Setenv("ERDAI_MEDIA_CHECK_TOKEN", "media-check-tok")

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, runtime.configStore.db, "grok_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "edge", "ttsPersonaIds": []string{"hajimi"}, "ttsMaxChars": 180,
	})

	// Plain QQ voice reply should send ONLY the .silk voice bar with empty text.
	qqReply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-qq-voice", EventID: "evt-qq-voice", Transport: qqOfficialTransport, ConversationKind: "private", PersonaID: "hajimi"},
		"用语音跟我打个招呼",
		agentReply{
			Text:     "嗨～早上好呀！今天也来找哈吉米玩啦？ (语音：嗨～早上好呀！)",
			Segments: []string{"嗨～早上好呀！今天也来找哈吉米玩啦？ (语音：嗨～早上好呀！)"},
		},
	)
	if qqReply.Text != "" || len(qqReply.Segments) != 0 {
		t.Fatalf("expected QQ voice-only reply with empty text, got text=%q segments=%+v", qqReply.Text, qqReply.Segments)
	}
	if len(qqReply.Attachments) != 1 || qqReply.Attachments[0].MimeType != "audio/silk" {
		t.Fatalf("expected single silk attachment, got %+v", qqReply.Attachments)
	}

	// Reply containing a URL keeps sanitized text (stage label stripped) alongside audio.
	urlReply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-qq-url", EventID: "evt-qq-url", Transport: qqOfficialTransport, ConversationKind: "private", PersonaID: "hajimi"},
		"用语音总结链接",
		agentReply{Text: "详情看这里 https://example.com/a （语音：点开看看）"},
	)
	if strings.Contains(urlReply.Text, "语音：") || !strings.Contains(urlReply.Text, "https://example.com/a") {
		t.Fatalf("expected clean text preserving URL without stage annotation, got %q", urlReply.Text)
	}
}

func TestGeminiTTSMockAndQQSilkPipeline(t *testing.T) {
	geminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "gem-test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{
					"content": map[string]any{
						"parts": []map[string]any{
							{"inlineData": map[string]any{"mimeType": "audio/L16;codec=pcm;rate=24000", "data": "AAECAw=="}},
						},
					},
				},
			},
		})
	}))
	defer geminiSrv.Close()
	t.Setenv("ERDAI_GEMINI_API_KEY", "gem-test-key")

	var encodedName string
	silkPayload := []byte("\x02#!SILK_V3gemini-silk")
	mediaCheckSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		encodedName = body.Name
		_, _ = w.Write(silkPayload)
	}))
	defer mediaCheckSrv.Close()
	t.Setenv("ERDAI_MEDIA_CHECK_URL", mediaCheckSrv.URL)
	t.Setenv("ERDAI_MEDIA_CHECK_TOKEN", "media-tok")

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, runtime.configStore.db, "grok_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "gemini", "ttsApiBase": geminiSrv.URL + "/v1beta",
		"ttsPersonaIds": []string{"hajimi"}, "ttsMaxChars": 180,
	})

	reply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-gem-qq", EventID: "evt-gem-qq", Transport: qqOfficialTransport, ConversationKind: "private", PersonaID: "hajimi"},
		"用语音打个招呼",
		agentReply{Text: "早上好呀！"},
	)
	if reply.Text != "" {
		t.Fatalf("expected voice-only empty text on QQ, got %q", reply.Text)
	}
	if !strings.HasSuffix(encodedName, ".wav") {
		t.Fatalf("expected .wav sent to media-check encode-silk, got %q", encodedName)
	}
	if len(reply.Attachments) != 1 || reply.Attachments[0].MimeType != "audio/silk" {
		t.Fatalf("expected audio/silk attachment, got %+v", reply.Attachments)
	}
}

func TestAutoVoiceRoutingAndPersonaStylePromptPropagation(t *testing.T) {
	var seenGrokVoices []string
	var grokCalls int
	grokSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		grokCalls++
		if grokCalls == 1 {
			// Simulate upstream reverse proxy dirty HTML page -> must retry automatically.
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html>busy</html>"))
			return
		}
		var req struct {
			VoiceID string `json:"voice_id"`
			Text    string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seenGrokVoices = append(seenGrokVoices, req.VoiceID)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00grok-tuned-mp3"))
	}))
	defer grokSrv.Close()

	var seenGeminiPrompt string
	var seenGeminiText string
	var seenGeminiVoice string
	geminiSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				SpeechConfig struct {
					VoiceConfig struct {
						PrebuiltVoiceConfig struct {
							VoiceName string `json:"voiceName"`
						} `json:"prebuiltVoiceConfig"`
					} `json:"voiceConfig"`
				} `json:"speechConfig"`
			} `json:"generationConfig"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seenGeminiVoice = req.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName
		if len(req.Contents) > 0 && len(req.Contents[0].Parts) > 0 {
			seenGeminiText = req.Contents[0].Parts[0].Text
			seenGeminiPrompt = req.Contents[0].Parts[0].SpeechMetadata.Style
			if seenGeminiPrompt == "" {
				seenGeminiPrompt = seenGeminiText
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{"content": map[string]any{"parts": []map[string]any{
					{"inlineData": map[string]any{"mimeType": "audio/L16;codec=pcm;rate=24000", "data": "AAECAw=="}},
				}}},
			},
		})
	}))
	defer geminiSrv.Close()

	runtime := newCompleteManagementRuntime(t)
	runtime.client = grokSrv.Client()
	runtime.grokAPIKey = "sk-grok-auto"
	runtime.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, runtime.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "auto", "ttsApiBase": grokSrv.URL + "/v1",
		"ttsCredentialRef": "ERDAI_GROK_API_KEY", "ttsPersonaIds": []string{"dafeiyu", "cmei"},
	})

	// 1. Without Gemini key, auto routes to Grok using persona-tuned una for dafeiyu and recovers from dirty HTML.
	grokReply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-auto-grok", EventID: "evt-auto-grok", PersonaID: "dafeiyu"},
		"发语音",
		agentReply{Text: "测完喊我，我先去干饭了。"},
	)
	if len(grokReply.Attachments) != 1 || grokReply.Attachments[0].MimeType != "audio/mpeg" {
		t.Fatalf("expected Grok MP3 attachment via auto engine, got %+v", grokReply.Attachments)
	}
	if grokCalls != 2 || len(seenGrokVoices) != 1 || seenGrokVoices[0] != "una" {
		t.Fatalf("expected 1 dirty retry + voice una, calls=%d voices=%v", grokCalls, seenGrokVoices)
	}

	// 2. Persist custom stylePrompt for cmei and verify GET /api/v1/voice/voices exposes grokVoices + grokConfigured.
	putRes := managementRequest(t, runtime, http.MethodPut, "/api/v1/voice/voices", map[string]any{
		"personaId":   "cmei",
		"engine":      "auto",
		"voiceId":     "Kore",
		"stylePrompt": "用高冷傲娇大小姐的克制声线说：",
	}, "admin")
	if putRes.Code != http.StatusOK || !strings.Contains(putRes.Body.String(), "高冷傲娇大小姐") {
		t.Fatalf("PUT stylePrompt failed: %d %s", putRes.Code, putRes.Body.String())
	}
	getRes := managementRequest(t, runtime, http.MethodGet, "/api/v1/voice/voices?personaId=cmei", nil, "admin")
	if getRes.Code != http.StatusOK || !strings.Contains(getRes.Body.String(), `"grokConfigured":true`) || !strings.Contains(getRes.Body.String(), `"id":"una"`) {
		t.Fatalf("GET voices missing grokVoices/grokConfigured: %d %s", getRes.Code, getRes.Body.String())
	}

	// 3. When Gemini key is present, auto prefers Gemini and propagates saved stylePrompt.
	runtime.client = geminiSrv.Client()
	t.Setenv("ERDAI_GEMINI_API_KEY", "gem-auto-key")
	setTestIntegration(t, runtime.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "auto", "ttsApiBase": geminiSrv.URL + "/v1beta",
		"ttsCredentialRef": "ERDAI_GROK_API_KEY", "ttsPersonaIds": []string{"cmei"},
	})
	gemReply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-auto-gem", EventID: "evt-auto-gem", PersonaID: "cmei"},
		"发语音",
		agentReply{Text: "注意边界，小心风控。"},
	)
	if len(gemReply.Attachments) != 1 || seenGeminiVoice != "Kore" || !strings.HasPrefix(seenGeminiPrompt, "用高冷傲娇大小姐的克制声线说") || seenGeminiText != "注意边界，小心风控。" {
		t.Fatalf("expected Gemini auto upgrade with Kore & structured stylePrompt, got voice=%q style=%q text=%q att=%+v", seenGeminiVoice, seenGeminiPrompt, seenGeminiText, gemReply.Attachments)
	}
}

func TestTTSFishS3ProFreeSynthesizesAndEncodesSilkForQQ(t *testing.T) {
	var seenModel, seenRef string
	fishSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tts" {
			t.Fatalf("unexpected fish path: %s", r.URL.Path)
		}
		seenModel = r.Header.Get("model")
		var req struct {
			ReferenceID string `json:"reference_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seenRef = req.ReferenceID
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00fish-mp3-payload"))
	}))
	defer fishSrv.Close()
	t.Setenv("ERDAI_FISH_API_KEY", "fish-unit-test-key")

	var encodedName string
	mediaCheckSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		encodedName = body.Name
		_, _ = w.Write([]byte("\x02#!SILK_V3fish-silk"))
	}))
	defer mediaCheckSrv.Close()
	t.Setenv("ERDAI_MEDIA_CHECK_URL", mediaCheckSrv.URL)
	t.Setenv("ERDAI_MEDIA_CHECK_TOKEN", "media-tok")

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, runtime.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "fish", "ttsModel": "s3-pro-free",
		"ttsApiBase": fishSrv.URL, "ttsPersonaIds": []string{"doubao"}, "ttsMaxChars": 180,
	})

	reply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-fish-qq", EventID: "evt-fish-qq", Transport: qqOfficialTransport, ConversationKind: "private", PersonaID: "doubao"},
		"用语音打个招呼",
		agentReply{Text: "晚上好呀，喝口热水。"},
	)
	if reply.Text != "" {
		t.Fatalf("expected voice-only empty text on QQ, got %q", reply.Text)
	}
	if seenModel != "s3-pro-free" || seenRef != "33f931ec7a8749c88cda37f1100a4809" {
		t.Fatalf("unexpected fish headers/ref: model=%q ref=%q", seenModel, seenRef)
	}
	if !strings.HasSuffix(encodedName, ".mp3") || len(reply.Attachments) != 1 || reply.Attachments[0].MimeType != "audio/silk" {
		t.Fatalf("expected .mp3 -> audio/silk, encoded=%q att=%+v", encodedName, reply.Attachments)
	}
}

func TestTTSFishRateLimitFallsBackToEdge(t *testing.T) {
	fishSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"fair-use rate limit","status":429}`))
	}))
	defer fishSrv.Close()
	t.Setenv("ERDAI_FISH_API_KEY", "fish-unit-test-key")

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	edgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if strings.Contains(string(data), "Path:ssml") {
				frame := append([]byte{0x00, 0x0a}, []byte("Path:audio")...)
				frame = append(frame, []byte("ID3\x04\x00edge-fallback-mp3")...)
				_ = conn.WriteMessage(websocket.BinaryMessage, frame)
				_ = conn.WriteMessage(websocket.TextMessage, []byte("Path:turn.end\r\n\r\n{}"))
				return
			}
		}
	}))
	defer edgeSrv.Close()
	t.Setenv("ERDAI_EDGE_TTS_WSS_URL", "ws"+strings.TrimPrefix(edgeSrv.URL, "http"))

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, runtime.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "fish", "ttsModel": "s3-pro-free",
		"ttsApiBase": fishSrv.URL, "ttsPersonaIds": []string{"gmei"}, "ttsMaxChars": 180,
	})

	reply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-fish-fallback", EventID: "evt-fish-fallback", Transport: "webchat", ConversationKind: "private", PersonaID: "gmei"},
		"发语音",
		agentReply{Text: "先稳住，别慌。"},
	)
	if len(reply.Attachments) != 1 || reply.Attachments[0].MimeType != "audio/mpeg" {
		t.Fatalf("expected Edge fallback audio/mpeg attachment, got %+v", reply.Attachments)
	}
}

func TestPersonaVoiceEngineAndFishPriorityAndOneBotSilkFallback(t *testing.T) {
	var fishRefs []string
	fishSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ReferenceID string `json:"reference_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		fishRefs = append(fishRefs, req.ReferenceID)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00fish-mp3-priority"))
	}))
	defer fishSrv.Close()
	t.Setenv("ERDAI_FISH_API_KEY", "fish-unit-test-key")

	var failMediaCheck bool
	mediaCheckSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMediaCheck {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("\x02#!SILK_V3onebot-silk"))
	}))
	defer mediaCheckSrv.Close()
	t.Setenv("ERDAI_MEDIA_CHECK_URL", mediaCheckSrv.URL)
	t.Setenv("ERDAI_MEDIA_CHECK_TOKEN", "media-tok")

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.mediaDir = filepath.Join(t.TempDir(), "media")

	// Global policy pins Edge + doubao's Fish ID; cmei explicitly prefers fish without overriding voice_id.
	setTestIntegration(t, runtime.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "edge", "ttsVoiceId": "33f931ec7a8749c88cda37f1100a4809",
		"ttsApiBase": fishSrv.URL, "ttsPersonaIds": []string{"cmei", "doubao", "doubao-ai"}, "ttsMaxChars": 180,
	})
	if _, err := runtime.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
		PersonaID: "cmei",
		Engine:    "fish",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
		PersonaID: "doubao",
		Engine:    "fish",
		VoiceID:   "0eb38bc974e1459facca38b359e13511",
	}); err != nil {
		t.Fatal(err)
	}

	cmeiReply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-cmei-onebot", EventID: "evt-cmei-onebot", Transport: oneBotTransport, ConversationKind: "private", PersonaID: "cmei"},
		"发语音",
		agentReply{Text: "先按要求核对一下。"},
	)
	if len(cmeiReply.Attachments) != 1 || cmeiReply.Attachments[0].MimeType != "audio/silk" {
		t.Fatalf("expected OneBot with media-check to convert to audio/silk, got %+v", cmeiReply.Attachments)
	}
	if len(fishRefs) != 1 || fishRefs[0] != "a1600a7b5e544805bfc5a71b5be8fc9e" {
		t.Fatalf("expected cmei persona FishVoice instead of global doubao voice, got %v", fishRefs)
	}

	failMediaCheck = true
	doubaoAliasReply := runtime.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-doubao-alias", EventID: "evt-doubao-alias", Transport: oneBotTransport, ConversationKind: "private", PersonaID: "doubao-ai"},
		"发语音",
		agentReply{Text: "来啦来啦，我刚理好红围巾。"},
	)
	if len(doubaoAliasReply.Attachments) != 1 || doubaoAliasReply.Attachments[0].MimeType != "audio/mpeg" {
		t.Fatalf("expected OneBot silk failure fallback to keep audio/mpeg, got %+v", doubaoAliasReply.Attachments)
	}
	if len(fishRefs) != 2 || fishRefs[1] != "0eb38bc974e1459facca38b359e13511" {
		t.Fatalf("expected doubao-ai alias to read saved doubao custom voice, got %v", fishRefs)
	}
}

func TestTTSDefaultEdgeDoesNotBlockGlobalFishAndSingingExpandsBudget(t *testing.T) {
	var seenLatency string
	var seenBitrate int
	var seenRef string
	fishSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ReferenceID string `json:"reference_id"`
			Latency     string `json:"latency"`
			MP3Bitrate  int    `json:"mp3_bitrate"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seenRef = req.ReferenceID
		seenLatency = req.Latency
		seenBitrate = req.MP3Bitrate
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00fish-mp3-override-check"))
	}))
	defer fishSrv.Close()
	t.Setenv("ERDAI_FISH_API_KEY", "fish-unit-test-key")

	rt := newCompleteManagementRuntime(t)
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, rt.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "fish", "ttsModel": "s3-pro-free",
		"ttsApiBase": fishSrv.URL, "ttsPersonaIds": []string{"gmei"}, "ttsMaxChars": 260,
	})

	// Even with seeded default Edge row in companion_persona_voices, global Fish policy applies.
	reply := rt.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-gmei-sing", EventID: "evt-gmei-sing", Transport: "webchat", ConversationKind: "private", PersonaID: "gmei"},
		"语音唱个歌",
		agentReply{Text: "晚风轻轻吹过露台，灯火点亮整片夜色，嗯，就顺手给你哼一小段吧，今晚早点歇息。"},
	)
	if seenRef != "7f92f8afb8ec43bf81429cc1c9199cb1" || seenLatency != "normal" || seenBitrate != 192 {
		t.Fatalf("expected global Fish engine to override default seeded Edge row with tuned params, got ref=%q latency=%q bitrate=%d", seenRef, seenLatency, seenBitrate)
	}
	if len(reply.Attachments) != 1 || reply.Attachments[0].MimeType != "audio/mpeg" {
		t.Fatalf("expected audio attachment, got %+v", reply.Attachments)
	}
	if !isVoicePerformanceRequest("语音唱个歌") || compactReplyBudgetApplies("语音唱个歌", runtimeMessagePolicy{MaxReplyChars: 40, MaxReplySentences: 2}) {
		t.Fatalf("expected 语音唱个歌 to relax compact reply budget")
	}
}

func TestGemini38TTSQuarantines403KeyAndFallsBackToLiteOn503(t *testing.T) {
	var paths []string
	var keys []string
	var lastText, lastStyle string

	gemSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("x-goog-api-key")
		keys = append(keys, key)
		paths = append(paths, r.URL.Path)
		var req struct {
			Contents []struct {
				Parts []struct {
					Text           string `json:"text"`
					SpeechMetadata struct {
						Style string `json:"style"`
					} `json:"speechMetadata"`
				} `json:"parts"`
			} `json:"contents"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Contents) > 0 && len(req.Contents[0].Parts) > 0 {
			lastText = req.Contents[0].Parts[0].Text
			lastStyle = req.Contents[0].Parts[0].SpeechMetadata.Style
		}
		if key == "dead-403-key" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":403,"message":"free tier is not available for this project"}}`))
			return
		}
		if strings.Contains(r.URL.Path, "gemini-3.8-flash-tts:") {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":503,"message":"Service Unavailable"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/L16;codec=pcm;rate=24000","data":"AAECAwQFBgc="}}]}}]}`))
	}))
	defer gemSrv.Close()

	t.Setenv("GEMINI_API_KEY_1", "dead-403-key")
	t.Setenv("GEMINI_API_KEY_2", "healthy-key-2")

	rt := newCompleteManagementRuntime(t)
	rt.client = gemSrv.Client()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	// Even if companion_persona_voices has default 'fish' row for gmei, explicit global 'gemini' policy wins.
	_, _ = rt.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
		PersonaID: "gmei",
		Engine:    "fish",
		VoiceID:   "7f92f8afb8ec43bf81429cc1c9199cb1",
	})
	setTestIntegration(t, rt.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "gemini", "ttsModel": "gemini-3.8-flash-tts",
		"ttsApiBase": gemSrv.URL + "/v1beta", "ttsCredentialRef": "GEMINI_API_KEY_1",
		"ttsPersonaIds": []string{"gmei"}, "ttsMaxChars": 260,
	})

	reply := rt.maybeAttachPersonaSpeech(
		context.Background(),
		runRecord{ID: "run-gem38-sing", EventID: "evt-gem38-sing", Transport: "webchat", ConversationKind: "private", PersonaID: "gmei"},
		"语音唱个歌",
		agentReply{Text: "晚风轻轻吹过露台，（轻叹）就给你哼两句吧。"},
	)
	if len(reply.Attachments) != 1 || reply.Attachments[0].MimeType != "audio/wav" {
		t.Fatalf("expected WAV attachment via lite fallback, got %+v", reply.Attachments)
	}
	if !strings.Contains(lastText, "<sigh>") || strings.Contains(lastText, "口吻") || !strings.Contains(lastStyle, "轻柔清唱哼歌") {
		t.Fatalf("expected <sigh> inline tag + singing styleMetadata without leaking prompt into text, text=%q style=%q", lastText, lastStyle)
	}
	if !isGeminiTTSKeyQuarantined("dead-403-key", time.Now().UTC()) {
		t.Fatal("expected dead-403-key to be quarantined after HTTP 403")
	}
	if len(paths) == 0 || !strings.Contains(paths[len(paths)-1], "gemini-3.8-flash-lite-tts:generateContent") {
		t.Fatalf("expected final attempt to succeed on gemini-3.8-flash-lite-tts, paths=%v keys=%v", paths, keys)
	}
}

func TestVoicePerformanceKeywordsAlwaysTriggerTTSAndSkipKeywordFilter(t *testing.T) {
	policy := grokTTSPolicy{
		Enabled:         true,
		Always:          false,
		TriggerKeywords: []string{"语音"},
	}
	cases := []string{
		"什么？不是唱歌吗？",
		"唱首欢快的歌",
		"哼歌",
		"再唱两句",
		"讲个睡前故事",
	}
	for _, msg := range cases {
		if !isVoicePerformanceRequest(msg) {
			t.Fatalf("expected isVoicePerformanceRequest(%q)=true", msg)
		}
		if !ttsRequested(msg, policy) {
			t.Fatalf("expected ttsRequested(%q)=true even when TriggerKeywords omits it", msg)
		}
	}
	if ttsRequested("别发语音，打字聊", policy) {
		t.Fatalf("expected negated TTS request to stay false")
	}
}

func TestResolveGeminiTTSCandidatesPrefersPolicyCredentialRefFirst(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	t.Setenv("GEMINI_API_KEY_1", "test-gem-key-1")
	t.Setenv("GEMINI_API_KEY_2", "test-gem-key-2")
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO provider_connections
		 (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		 VALUES ('connection-gemini-k1', 'google-k1', 'google_gemini', 'https://generativelanguage.googleapis.com/v1beta', 'GEMINI_API_KEY_1', 60, 1, ?, ?)`,
		now, now,
	); err != nil {
		t.Fatal(err)
	}
	cands := rt.resolveGeminiTTSCandidates(grokTTSPolicy{
		Enabled:       true,
		Engine:        "gemini",
		CredentialRef: "GEMINI_API_KEY_2",
	})
	if len(cands) < 2 {
		t.Fatalf("expected at least 2 candidates, got %+v", cands)
	}
	if cands[0].APIKey != "test-gem-key-2" {
		t.Fatalf("expected explicit policy CredentialRef GEMINI_API_KEY_2 first before DB k1, got %q (all=%+v)", cands[0].APIKey, cands)
	}
}

func TestCompanionVoicesAndTTSPreferFishOverLegacyGemini(t *testing.T) {
	var usedRef string
	var usedTemp float64
	var usedRepPen float64
	fishSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ReferenceID       string  `json:"reference_id"`
			Temperature       float64 `json:"temperature"`
			RepetitionPenalty float64 `json:"repetition_penalty"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		usedRef = req.ReferenceID
		usedTemp = req.Temperature
		usedRepPen = req.RepetitionPenalty
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00fish-s3-priority-ok"))
	}))
	defer fishSrv.Close()

	t.Setenv("GEMINI_API_KEY_1", "gem-key-1")
	t.Setenv("ERDAI_FISH_API_KEY", "fish-key-1")

	rt := newCompleteManagementRuntime(t)
	rt.client = fishSrv.Client()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	_, _ = rt.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
		PersonaID:   "luna-lab",
		Engine:      "gemini",
		VoiceID:     "Gacrux",
		GeminiVoice: "Gacrux",
		FishVoice:   "7708bff4633b4f55a636fa8075160eca",
	})
	setTestIntegration(t, rt.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "fish", "ttsModel": "s3-pro-free",
		"ttsApiBase": fishSrv.URL, "ttsCredentialRef": "ERDAI_FISH_API_KEY",
	})

	reqVoices := httptest.NewRequest(http.MethodGet, "/api/v1/voice/voices?personaId=luna-lab", nil)
	recVoices := httptest.NewRecorder()
	if err := rt.handleCompanionVoices(recVoices, reqVoices); err != nil {
		t.Fatalf("handleCompanionVoices error: %v", err)
	}
	var voicesResp struct {
		Data struct {
			Active struct {
				Engine  string `json:"engine"`
				VoiceID string `json:"voiceId"`
			} `json:"active"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recVoices.Body.Bytes(), &voicesResp); err != nil {
		t.Fatal(err)
	}
	if voicesResp.Data.Active.Engine != "fish" || voicesResp.Data.Active.VoiceID != "7708bff4633b4f55a636fa8075160eca" {
		t.Fatalf("expected active voice aligned to fish/7708bff4633b4f55a636fa8075160eca, got %+v", voicesResp.Data.Active)
	}

	reqTTS := httptest.NewRequest(http.MethodPost, "/api/v1/voice/tts", strings.NewReader(`{"text":"穹顶防御系统在线。","personaId":"luna-lab"}`))
	recTTS := httptest.NewRecorder()
	if err := rt.handleCompanionTTS(recTTS, reqTTS); err != nil {
		t.Fatalf("handleCompanionTTS error: %v", err)
	}
	if usedRef != "7708bff4633b4f55a636fa8075160eca" || usedTemp <= 0 || usedRepPen < 1.1 || !strings.Contains(recTTS.Body.String(), `"engine":"fish"`) {
		t.Fatalf("expected /api/v1/voice/tts to synthesize with tuned fish, ref=%q temp=%.2f repPen=%.2f body=%s", usedRef, usedTemp, usedRepPen, recTTS.Body.String())
	}
}

func TestTTSContentHashCacheHitAndFishEntitlementCache(t *testing.T) {
	// Part A: Content-addressed TTS cache deduplicates identical synthesis requests.
	var fishHits atomic.Int32
	fishSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fishHits.Add(1)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00cached-fish-audio-bytes"))
	}))
	defer fishSrv.Close()

	t.Setenv("ERDAI_FISH_API_KEY", "fish-cache-test-key")
	rt := newCompleteManagementRuntime(t)
	rt.client = fishSrv.Client()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	setTestIntegration(t, rt.configStore.db, "voice_policy", map[string]any{
		"ttsEnabled": true, "ttsEngine": "fish", "ttsModel": "s3-pro-free",
		"ttsApiBase": fishSrv.URL, "ttsCredentialRef": "ERDAI_FISH_API_KEY",
	})

	callTTS := func() string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/voice/tts", strings.NewReader(`{"text":"今天晚风好温柔呀。","personaId":"doubao"}`))
		rec := httptest.NewRecorder()
		if err := rt.handleCompanionTTS(rec, req); err != nil {
			t.Fatalf("handleCompanionTTS error: %v", err)
		}
		var out struct {
			Data struct {
				AudioURL string `json:"audioUrl"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Data.AudioURL == "" {
			t.Fatalf("unexpected TTS response: %s (err=%v)", rec.Body.String(), err)
		}
		return out.Data.AudioURL
	}

	url1 := callTTS()
	url2 := callTTS()
	if url1 != url2 {
		t.Fatalf("expected deterministic cached audioUrl match: url1=%q url2=%q", url1, url2)
	}
	if fishHits.Load() != 1 {
		t.Fatalf("expected content-addressed TTS cache hit (1 upstream call), got %d", fishHits.Load())
	}

	// Verify HEAD + ETag + immutable Cache-Control on handleCompanionAudioMedia.
	headReq := httptest.NewRequest(http.MethodHead, url1, nil)
	headRec := httptest.NewRecorder()
	if err := rt.handleCompanionAudioMedia(headRec, headReq, url1); err != nil {
		t.Fatalf("HEAD companion audio media error: %v", err)
	}
	if headRec.Code != http.StatusOK || headRec.Header().Get("ETag") == "" || !strings.Contains(headRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("unexpected HEAD response: code=%d headers=%v", headRec.Code, headRec.Header())
	}

	// Part B: Fish negative entitlement cache prevents repeated 402 s3-pro round-trips while remaining key-scoped.
	var proCallsKeyA, freeCallsKeyA, proCallsKeyB atomic.Int32
	entSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		model := r.Header.Get("model")
		if auth == "Bearer fish-ent-key-A" {
			if model == voice.PreferredFishTTSProModel {
				proCallsKeyA.Add(1)
				w.WriteHeader(http.StatusPaymentRequired)
				_, _ = w.Write([]byte(`{"message":"pro tier required"}`))
				return
			}
			freeCallsKeyA.Add(1)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("ID3\x04\x00free-fallback-A"))
			return
		}
		if model == voice.PreferredFishTTSProModel {
			proCallsKeyB.Add(1)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("ID3\x04\x00pro-ok-B"))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer entSrv.Close()

	cfgA := voice.FishTTSConfig{
		APIBase:                   entSrv.URL,
		APIKey:                    "fish-ent-key-A",
		Model:                     voice.PreferredFishTTSProModel,
		ReferenceID:               "33f931ec7a8749c88cda37f1100a4809",
		Language:                  "zh",
		PreferProWithFreeFallback: true,
	}
	if _, _, err := voice.SynthesizeFish(context.Background(), entSrv.Client(), cfgA, "第一句测试"); err != nil {
		t.Fatalf("first fish synthesis failed: %v", err)
	}
	if _, _, err := voice.SynthesizeFish(context.Background(), entSrv.Client(), cfgA, "第二句测试"); err != nil {
		t.Fatalf("second fish synthesis failed: %v", err)
	}
	if proCallsKeyA.Load() != 1 || freeCallsKeyA.Load() != 2 {
		t.Fatalf("expected Fish negative entitlement cache to skip 2nd s3-pro call: proCalls=%d freeCalls=%d",
			proCallsKeyA.Load(), freeCallsKeyA.Load())
	}

	// Distinct key B on the same server must NOT be poisoned by key A's cached 402.
	cfgB := cfgA
	cfgB.APIKey = "fish-ent-key-B"
	if audioB, _, err := voice.SynthesizeFish(context.Background(), entSrv.Client(), cfgB, "键B测试"); err != nil || string(audioB) != "ID3\x04\x00pro-ok-B" {
		t.Fatalf("distinct key B unexpectedly poisoned: err=%v audio=%q proCallsB=%d", err, string(audioB), proCallsKeyB.Load())
	}
}
