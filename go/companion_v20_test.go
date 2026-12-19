package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"erdai-agent-core/internal/desktop"
	"github.com/gorilla/websocket"
)

func TestTemplateDBSpeedupAndCustomEnvBypass(t *testing.T) {
	for _, k := range []string{
		"ERDAI_QQ_APP_ID", "ERDAI_QQ_APP_SECRET", "ERDAI_FEISHU_APP_ID",
		"ERDAI_TELEGRAM_BOT_TOKEN", "ERDAI_MODEL_API_KEY", "ERDAI_GEMINI_API_KEY",
		"ERDAI_DEEPSEEK_API_KEY", "ERDAI_GROK_API_KEY", "ERDAI_IMAGE_API_KEY",
		"ERDAI_ONEBOT_WS_URL",
	} {
		t.Setenv(k, "")
	}

	dir := t.TempDir()
	s1, err := openCoreConfigStore(filepath.Join(dir, "db1.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer s1.Close()
	s2, err := openCoreConfigStore(filepath.Join(dir, "db2.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	var v1, v2 int
	if err := s1.db.QueryRow(`PRAGMA user_version`).Scan(&v1); err != nil {
		t.Fatal(err)
	}
	if err := s2.db.QueryRow(`PRAGMA user_version`).Scan(&v2); err != nil {
		t.Fatal(err)
	}
	if v1 != nativeCoreSchemaVersion || v2 != nativeCoreSchemaVersion {
		t.Fatalf("expected template clones at schema %d, got v1=%d v2=%d", nativeCoreSchemaVersion, v1, v2)
	}
	for _, table := range []string{"companion_sessions", "companion_messages", "custom_reply_styles", "relationship_memories"} {
		var name string
		if err := s2.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Fatalf("missing companion table %s: %v", table, err)
		}
	}

	// Custom env bypasses template cleanly
	t.Setenv("ERDAI_MODEL_API_KEY", "sk-test-override")
	if canUseDefaultConfigTemplate() {
		t.Fatal("expected custom env var to bypass default template cache")
	}
}

func TestNaturalReplySegmentSplitting(t *testing.T) {
	short := "收到啦，这就办好。"
	if got := splitNaturalReplySegments(short); len(got) != 1 || got[0] != short {
		t.Fatalf("short reply should stay 1 segment, got %#v", got)
	}

	code := "给你写好啦：\n```go\nfunc hi() { println(\"ok\") }\n```\n试试看！"
	if got := splitNaturalReplySegments(code); len(got) != 1 {
		t.Fatalf("code reply must not be split, got %#v", got)
	}

	chat := "笑死，大晚上还在折腾这个呀？其实换现成库两行就能搞定，真不用硬手搓啦！我已经顺手给你配好了，明天早上起来直接用就行～"
	segs := splitNaturalReplySegments(chat)
	if len(segs) < 2 || len(segs) > 3 {
		t.Fatalf("expected 2-3 natural chat bubbles, got %d: %#v", len(segs), segs)
	}
}

func TestCompanionSessionsPersistenceAndSearch(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"id": "c1",
			"choices": []any{map[string]any{
				"message": map[string]string{
					"role":    "assistant",
					"content": "记下啦！你喜欢冰美式对不对？明天早上我提醒你点单！",
				},
			}},
		})
	}))
	defer upstream.Close()

	configPath, configDB := newTestCoreConfig(t)
	setTestIntegration(t, configDB, "provider_policy", map[string]any{
		"apiBase": upstream.URL + "/v1", "defaultModel": "mock-chat",
	})
	insertTestEndpoint(t, configDB, "mock-chat-ep", "mock-chat", []string{"chat"}, "llm", "openai")
	if _, err := configDB.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('mock-openai', 'mock-openai', 'openai_chat_completion', ?, 'ERDAI_TEST_MOB_KEY', 30, 1, 'now', 'now');
		INSERT OR REPLACE INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES ('mock-chat-ep', 'mock-openai', 'now');
	`, upstream.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	_ = configDB.Close()

	t.Setenv("ERDAI_TEST_MOB_KEY", "sk-mock-key-123456")
	runtime, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       filepath.Join(t.TempDir(), "runtime.sqlite3"),
		ConfigDatabasePath: configPath,
		AdminToken:         managementAdminToken,
		RuntimeToken:       testRuntimeToken,
		ModelAPIKey:        "sk-mock-key-123456",
		EncryptionKey:      base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)),
		HTTPClient:         upstream.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	// Create session
	createRes := managementRequest(t, runtime, http.MethodPost, "/api/v1/chat/sessions", map[string]any{
		"personaId": "doubao",
		"styleId":   "lively-natural",
	}, "admin")
	if createRes.Code != http.StatusCreated {
		t.Fatalf("create session failed: %d %s", createRes.Code, createRes.Body.String())
	}
	var createdEnv struct {
		Data companionSessionRecord `json:"data"`
	}
	if err := json.Unmarshal(createRes.Body.Bytes(), &createdEnv); err != nil {
		t.Fatal(err)
	}
	sessID := createdEnv.Data.ID

	// Stream chat bound to sessionId
	streamRes := managementRequest(t, runtime, http.MethodPost, "/api/v1/mobile/chat/stream", map[string]any{
		"personaId": "doubao",
		"sessionId": sessID,
		"styleId":   "gentle-healing",
		"message":   "我平时最喜欢喝冰美式了，记住哦",
	}, "admin")
	if streamRes.Code != http.StatusOK {
		t.Fatalf("stream failed: %d %s", streamRes.Code, streamRes.Body.String())
	}
	bodyStr := streamRes.Body.String()
	if !strings.Contains(bodyStr, `"segments"`) || !strings.Contains(bodyStr, `"moodLabel"`) || !strings.Contains(bodyStr, sessID) {
		t.Fatalf("expected segments, moodLabel and sessionId in SSE done payload, got:\n%s", bodyStr)
	}

	// Verify persisted session & messages + auto title
	getRes := managementRequest(t, runtime, http.MethodGet, "/api/v1/chat/sessions/"+sessID, nil, "admin")
	if getRes.Code != http.StatusOK {
		t.Fatalf("get session failed: %d", getRes.Code)
	}
	var detail struct {
		Data struct {
			Session  companionSessionRecord   `json:"session"`
			Messages []companionMessageRecord `json:"messages"`
		} `json:"data"`
	}
	if err := json.Unmarshal(getRes.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Data.Session.MessageCount != 2 || len(detail.Data.Messages) != 2 {
		t.Fatalf("expected 2 persisted messages, got count=%d len=%d", detail.Data.Session.MessageCount, len(detail.Data.Messages))
	}
	if detail.Data.Session.Title == "新对话" || !strings.Contains(detail.Data.Session.Title, "冰美式") {
		t.Fatalf("expected auto-generated title from first message, got %q", detail.Data.Session.Title)
	}

	// Chinese message search
	searchRes := managementRequest(t, runtime, http.MethodGet, "/api/v1/chat/sessions/search?q=冰美式", nil, "admin")
	if searchRes.Code != http.StatusOK || !strings.Contains(searchRes.Body.String(), sessID) {
		t.Fatalf("expected search hit for 冰美式, got %d %s", searchRes.Code, searchRes.Body.String())
	}

	// Delete session
	delRes := managementRequest(t, runtime, http.MethodDelete, "/api/v1/chat/sessions/"+sessID, nil, "admin")
	if delRes.Code != http.StatusOK {
		t.Fatalf("delete session failed: %d", delRes.Code)
	}
}

func TestCustomReplyStyleStudioAndSampleExtractor(t *testing.T) {
	runtime := newCompleteManagementRuntime(t)

	extractRes := managementRequest(t, runtime, http.MethodPost, "/api/v1/reply-styles/extract", map[string]any{
		"name": "元气打工人",
		"samples": []string{
			"哇哈哈这个 bug 终于修好啦！！",
			"走呀今天去喝杯椰云拿铁嘛～",
		},
		"save":  true,
		"apply": true,
	}, "admin")
	if extractRes.Code != http.StatusOK {
		t.Fatalf("extract style failed: %d %s", extractRes.Code, extractRes.Body.String())
	}
	var extEnv struct {
		Data customReplyStyleRecord `json:"data"`
	}
	if err := json.Unmarshal(extractRes.Body.Bytes(), &extEnv); err != nil {
		t.Fatal(err)
	}
	if extEnv.Data.ID == "" || extEnv.Data.Warmth < 80 {
		t.Fatalf("unexpected extracted style: %+v", extEnv.Data)
	}

	listRes := managementRequest(t, runtime, http.MethodGet, "/api/v1/runtime/style-presets", nil, "admin")
	if listRes.Code != http.StatusOK || !strings.Contains(listRes.Body.String(), extEnv.Data.ID) {
		t.Fatalf("expected custom style in presets snapshot, got %d %s", listRes.Code, listRes.Body.String())
	}
}

func TestRelationshipMemoriesCRUDAndPromptInjection(t *testing.T) {
	runtime := newCompleteManagementRuntime(t)

	postRes := managementRequest(t, runtime, http.MethodPost, "/api/v1/relationship/memories", map[string]any{
		"personaId":  "doubao",
		"category":   "nickname",
		"title":      "专属称呼",
		"content":    "叫我老板就行，晚上十一点后提醒我早睡",
		"importance": 5,
		"pinned":     true,
	}, "admin")
	if postRes.Code != http.StatusCreated {
		t.Fatalf("create relationship memory failed: %d %s", postRes.Code, postRes.Body.String())
	}

	promptBlock := runtime.configStore.formatRelationshipMemoryPrompt("doubao", 8)
	if !strings.Contains(promptBlock, "专属称呼") || !strings.Contains(promptBlock, "晚上十一点后") {
		t.Fatalf("unexpected formatted memory prompt: %q", promptBlock)
	}

	prepared, err := runtime.configStore.prepareRuntime(corePreparePayload{
		Transport:                "webchat",
		ConversationKind:         "private",
		Message:                  "晚安啦",
		IsAdmin:                  true,
		relationshipMemoryPrompt: promptBlock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prepared.CompiledSystemPrompt, "晚上十一点后") {
		t.Fatal("expected relationship memory to be injected into compiled prompt")
	}
}

func TestCompanionVoiceTTSAndSTTEndpoints(t *testing.T) {
	t.Setenv("ERDAI_MODEL_API_KEY", "")
	t.Setenv("ERDAI_VOICE_API_KEY", "")
	t.Setenv("ERDAI_GROK_API_KEY", "")
	runtime := newCompleteManagementRuntime(t)
	runtime.mediaDir = t.TempDir()

	// Unconfigured cloud voice should gracefully indicate browser fallback
	fallbackRes := managementRequest(t, runtime, http.MethodPost, "/api/v1/voice/tts", map[string]any{
		"text": "晚上好，今天辛苦啦",
	}, "admin")
	if fallbackRes.Code != http.StatusOK || !strings.Contains(fallbackRes.Body.String(), `"browser_speech"`) {
		t.Fatalf("expected graceful browser_speech fallback, got %d %s", fallbackRes.Code, fallbackRes.Body.String())
	}

	// Mock OpenAI TTS + STT server
	mockVoiceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/audio/speech":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("ID3-MOCK-AUDIO-BYTES"))
		case "/v1/audio/transcriptions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"text":"明天帮我定个八点闹钟"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockVoiceSrv.Close()

	t.Setenv("ERDAI_VOICE_API_BASE", mockVoiceSrv.URL+"/v1")
	t.Setenv("ERDAI_VOICE_API_KEY", "sk-voice-mock-key")

	ttsRes := managementRequest(t, runtime, http.MethodPost, "/api/v1/voice/tts", map[string]any{
		"text":  "已经记好啦",
		"voice": "nova",
	}, "admin")
	if ttsRes.Code != http.StatusOK {
		t.Fatalf("TTS request failed: %d %s", ttsRes.Code, ttsRes.Body.String())
	}
	var ttsPayload struct {
		Data struct {
			OK       bool   `json:"ok"`
			AudioURL string `json:"audioUrl"`
		} `json:"data"`
	}
	if err := json.Unmarshal(ttsRes.Body.Bytes(), &ttsPayload); err != nil {
		t.Fatal(err)
	}
	if !ttsPayload.Data.OK || !strings.HasPrefix(ttsPayload.Data.AudioURL, "/api/v1/companion/media/") {
		t.Fatalf("unexpected TTS payload: %+v", ttsPayload)
	}

	audioFetch := managementRequest(t, runtime, http.MethodGet, ttsPayload.Data.AudioURL, nil, "admin")
	if audioFetch.Code != http.StatusOK || audioFetch.Body.String() != "ID3-MOCK-AUDIO-BYTES" {
		t.Fatalf("failed to fetch synthesized audio: code=%d body=%q", audioFetch.Code, audioFetch.Body.String())
	}

	// Test multipart STT upload
	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	fw, err := mw.CreateFormFile("file", "clip.webm")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("FAKE-WEBM-AUDIO"))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/voice/stt", &formBuf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(adminTokenHeader, runtime.adminToken)
	sttRec := httptest.NewRecorder()
	runtime.Handle(sttRec, req)
	if sttRec.Code != http.StatusOK || !strings.Contains(sttRec.Body.String(), "八点闹钟") {
		t.Fatalf("STT failed: %d %s", sttRec.Code, sttRec.Body.String())
	}
}

func TestCompanionVoiceDoesNotFallBackToModelKeyForOpenAI(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	_, _ = rt.configStore.db.Exec(`DELETE FROM provider_connections`)
	t.Setenv("ERDAI_VOICE_API_BASE", "")
	t.Setenv("ERDAI_VOICE_API_KEY", "")
	t.Setenv("ERDAI_MODEL_API_KEY", "sk-main-model-secret")
	engine, base, key, _, _, _ := rt.resolveCompanionVoiceTarget(t.Context(), "openai")
	if engine != "" || strings.Contains(base, "api.openai.com") || key != "" {
		t.Fatalf("model key leaked to voice fallback: engine=%q base=%q", engine, base)
	}
}

func TestDesktopBootFlagsLockAndAuthRedirect(t *testing.T) {
	opts := parseStartupOptions([]string{"--desktop", "--port", "0"})
	if !opts.DesktopMode || !opts.LiteMode || !opts.PortSet || opts.Port != 0 {
		t.Fatalf("unexpected desktop startup opts: %+v", opts)
	}

	ln, addr, err := desktop.ListenAddr("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	if !strings.HasPrefix(addr, "127.0.0.1:") || strings.HasSuffix(addr, ":0") {
		t.Fatalf("expected non-zero dynamic addr, got %q", addr)
	}

	lockDir := t.TempDir()
	release, already, err := desktop.AcquireInstanceLock(lockDir)
	if err != nil || already {
		t.Fatalf("first AcquireInstanceLock failed: already=%v err=%v", already, err)
	}
	_, secondAlready, err := desktop.AcquireInstanceLock(lockDir)
	if err != nil || !secondAlready {
		t.Fatalf("second AcquireInstanceLock should report alreadyRunning=true, got %v err=%v", secondAlready, err)
	}
	release()

	// Stale dead PID lockfile should be reclaimed automatically
	stalePath := filepath.Join(lockDir, "erdai-desktop.lock")
	if err := os.WriteFile(stalePath, []byte(strconv.Itoa(99999999)), 0o600); err != nil {
		t.Fatal(err)
	}
	release2, already2, err := desktop.AcquireInstanceLock(lockDir)
	if err != nil || already2 {
		t.Fatalf("stale lock reclaim failed: already=%v err=%v", already2, err)
	}
	release2()

	// Test /auth/desktop-boot session cookie & redirect
	rt := newCompleteManagementRuntime(t)
	gw := NewGatewayWithCredentials(rt.adminToken, "", "")
	gw.runtime = rt
	tok := gw.ensureDesktopBootToken()

	bootReq := httptest.NewRequest(http.MethodGet, "/auth/desktop-boot?token="+tok+"&next=/chat?desktop=1", nil)
	bootRec := httptest.NewRecorder()
	gw.ServeHTTP(bootRec, bootReq)
	if bootRec.Code != http.StatusFound || bootRec.Header().Get("Location") != "/chat?desktop=1" {
		t.Fatalf("desktop boot redirect failed: code=%d loc=%q", bootRec.Code, bootRec.Header().Get("Location"))
	}
	cookies := bootRec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie from desktop boot")
	}

	stateReq := httptest.NewRequest(http.MethodGet, "/api/v1/companion/state", nil)
	stateReq.AddCookie(cookies[0])
	stateRec := httptest.NewRecorder()
	gw.ServeHTTP(stateRec, stateReq)
	if stateRec.Code != http.StatusOK || !strings.Contains(stateRec.Body.String(), "timeOfDay") {
		t.Fatalf("expected companion state with desktop cookie, got %d %s", stateRec.Code, stateRec.Body.String())
	}
}

func TestCompanionVoicesAndEdgeTTSIntegration(t *testing.T) {
	t.Setenv("ERDAI_MODEL_API_KEY", "")
	t.Setenv("ERDAI_VOICE_API_KEY", "")
	t.Setenv("ERDAI_GROK_API_KEY", "")

	runtime := newCompleteManagementRuntime(t)
	runtime.mediaDir = t.TempDir()

	// 1. Default GET voices lists curated Chinese neural voices and persona default
	listRes := managementRequest(t, runtime, http.MethodGet, "/api/v1/voice/voices?personaId=xiaoman", nil, "admin")
	if listRes.Code != http.StatusOK || !strings.Contains(listRes.Body.String(), "zh-CN-XiaoxiaoNeural") {
		t.Fatalf("GET /api/v1/voice/voices failed: %d %s", listRes.Code, listRes.Body.String())
	}

	// 2. PUT saves custom voice preference for persona
	putRes := managementRequest(t, runtime, http.MethodPut, "/api/v1/voice/voices", map[string]any{
		"personaId": "xiaoman",
		"engine":    "edge",
		"voiceId":   "zh-CN-XiaochenNeural",
		"rate":      "+5%",
		"pitch":     "+2Hz",
	}, "admin")
	if putRes.Code != http.StatusOK || !strings.Contains(putRes.Body.String(), "zh-CN-XiaochenNeural") {
		t.Fatalf("PUT /api/v1/voice/voices failed: %d %s", putRes.Code, putRes.Body.String())
	}

	// 3. Mock Edge-TTS WebSocket server and verify persona binding + MP3 synthesis
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var capturedVoice string
	mockEdge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				if strings.Contains(msg, "zh-CN-XiaochenNeural") {
					capturedVoice = "zh-CN-XiaochenNeural"
				}
				hdr := []byte("X-RequestId:r1\r\nContent-Type:audio/mpeg\r\nPath:audio\r\n")
				frame := make([]byte, 2+len(hdr)+len("EDGE-MP3-PAYLOAD"))
				binary.BigEndian.PutUint16(frame[:2], uint16(len(hdr)))
				copy(frame[2:], hdr)
				copy(frame[2+len(hdr):], []byte("EDGE-MP3-PAYLOAD"))
				_ = conn.WriteMessage(websocket.BinaryMessage, frame)
				_ = conn.WriteMessage(websocket.TextMessage, []byte("X-RequestId:r1\r\nPath:turn.end\r\n\r\n"))
				return
			}
		}
	}))
	defer mockEdge.Close()
	t.Setenv("ERDAI_EDGE_TTS_WSS_URL", "ws"+strings.TrimPrefix(mockEdge.URL, "http"))

	ttsRes := managementRequest(t, runtime, http.MethodPost, "/api/v1/voice/tts", map[string]any{
		"text":      "夜深了，早点休息哦",
		"personaId": "xiaoman",
	}, "admin")
	if ttsRes.Code != http.StatusOK || !strings.Contains(ttsRes.Body.String(), `"engine":"edge"`) || capturedVoice != "zh-CN-XiaochenNeural" {
		t.Fatalf("Edge-TTS integration failed: code=%d voice=%q body=%s", ttsRes.Code, capturedVoice, ttsRes.Body.String())
	}
}

func TestCompanionBackupExportAndImportRoundTrip(t *testing.T) {
	t.Parallel()

	rt := newCompleteManagementRuntime(t)
	if _, err := rt.configStore.upsertCustomReplyStyle(customReplyStyleRecord{
		ID:           "style-backup-1",
		Name:         "备份测试口吻",
		Prompt:       "自然简短聊日常",
		Catchphrases: []string{"哈哈"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
		ID:         "mem-backup-1",
		PersonaID:  "erdai",
		Category:   "preference",
		Title:      "喜欢美式咖啡",
		Content:    "早上常喝冰美式",
		Importance: 5,
		Pinned:     true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
		PersonaID: "erdai",
		Engine:    "edge",
		VoiceID:   "zh-CN-XiaoyiNeural",
	}); err != nil {
		t.Fatal(err)
	}
	sess, err := rt.configStore.createCompanionSession("erdai", "周末闲聊", "style-backup-1", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.appendCompanionMessage(sess.ID, "user", "记住我早上喝冰美式", "", nil, nil, nil, ""); err != nil {
		t.Fatal(err)
	}

	expRes := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/export", nil, "admin")
	if expRes.Code != http.StatusOK {
		t.Fatalf("export status=%d body=%s", expRes.Code, expRes.Body.String())
	}
	rawExport := expRes.Body.String()
	for _, forbidden := range []string{"ERDAI_ADMIN_TOKEN", "ERDAI_MODEL_API_KEY", "sk-"} {
		if strings.Contains(rawExport, forbidden) {
			t.Fatalf("backup export leaked sensitive token %q", forbidden)
		}
	}
	var env struct {
		Data companionBackupBundle `json:"data"`
	}
	if err := json.Unmarshal(expRes.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Version != companionBackupVersion || len(env.Data.RelationshipMemories) != 1 || len(env.Data.Sessions) != 1 {
		t.Fatalf("unexpected exported bundle: %+v", env.Data)
	}

	// Import into a brand new runtime and verify all assets restored cleanly.
	rt2 := newCompleteManagementRuntime(t)
	impRes := managementRequest(t, rt2, http.MethodPost, "/api/v1/companion/import", env.Data, "admin")
	if impRes.Code != http.StatusOK || !strings.Contains(impRes.Body.String(), `"memories":1`) || !strings.Contains(impRes.Body.String(), `"sessions":1`) {
		t.Fatalf("import failed: code=%d body=%s", impRes.Code, impRes.Body.String())
	}
	restoredMem, err := rt2.configStore.listRelationshipMemories("erdai", "", 20)
	if err != nil || len(restoredMem) != 1 || restoredMem[0].Title != "喜欢美式咖啡" {
		t.Fatalf("restored memories = %+v err=%v", restoredMem, err)
	}
	_, restoredMsgs, err := rt2.configStore.getCompanionSession(sess.ID)
	if err != nil || len(restoredMsgs) != 1 || !strings.Contains(restoredMsgs[0].Content, "冰美式") {
		t.Fatalf("restored session msgs = %+v err=%v", restoredMsgs, err)
	}
}

func TestCompanionBackupPreservesOver80MemoriesAndInnerThought(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	const totalMemories = 95
	for i := range totalMemories {
		if _, err := rt.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
			PersonaID:  "doubao",
			Category:   "preference",
			Title:      "记忆条目-" + strconv.Itoa(i),
			Content:    "偏好内容编号 " + strconv.Itoa(i),
			Importance: 3,
			Pinned:     i < 5,
		}); err != nil {
			t.Fatalf("seed memory %d: %v", i, err)
		}
	}

	sess, err := rt.configStore.createCompanionSession("doubao", "内心独白备份验证", "", false, false)
	if err != nil {
		t.Fatal(err)
	}
	const wantThought = "（其实刚刚看到他回消息偷偷开心了一下）"
	if _, err := rt.configStore.appendCompanionMessageWithThought(sess.ID, "assistant", "嗯哼，刚看到消息~", "", wantThought, nil, nil, nil, ""); err != nil {
		t.Fatal(err)
	}

	expRes := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/export", nil, "admin")
	if expRes.Code != http.StatusOK {
		t.Fatalf("export status=%d body=%s", expRes.Code, expRes.Body.String())
	}
	var env struct {
		Data companionBackupBundle `json:"data"`
	}
	if err := json.Unmarshal(expRes.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Data.RelationshipMemories) != totalMemories {
		t.Fatalf("expected all %d relationship memories exported (no 80-item truncation), got %d", totalMemories, len(env.Data.RelationshipMemories))
	}
	foundThought := false
	for _, sEntry := range env.Data.Sessions {
		if sEntry.Session.ID != sess.ID {
			continue
		}
		for _, m := range sEntry.Messages {
			if m.InnerThought == wantThought {
				foundThought = true
				break
			}
		}
	}
	if !foundThought {
		t.Fatalf("exported session messages lost innerThought=%q: %+v", wantThought, env.Data.Sessions)
	}

	rt2 := newCompleteManagementRuntime(t)
	impRes := managementRequest(t, rt2, http.MethodPost, "/api/v1/companion/import", env.Data, "admin")
	if impRes.Code != http.StatusOK {
		t.Fatalf("import failed: code=%d body=%s", impRes.Code, impRes.Body.String())
	}
	restoredMems, err := rt2.configStore.listRelationshipMemoriesForBackup(500)
	if err != nil || len(restoredMems) != totalMemories {
		t.Fatalf("expected %d restored memories, got %d (err=%v)", totalMemories, len(restoredMems), err)
	}
	_, restoredMsgs, err := rt2.configStore.getCompanionSession(sess.ID)
	if err != nil || len(restoredMsgs) != 1 || restoredMsgs[0].InnerThought != wantThought {
		t.Fatalf("expected restored innerThought=%q, got msgs=%+v err=%v", wantThought, restoredMsgs, err)
	}
}
