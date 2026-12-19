package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestOneBotGuardrailsQuietHoursRateLimitAndDedupe(t *testing.T) {

	fixedNow := time.Date(2026, 11, 29, 14, 0, 0, 0, time.Local)
	g := newOneBotGuardrails(map[string]any{
		"rate_limit_per_minute": 2,
		"rate_limit_per_hour":   10,
		"quiet_hours":           "23:30-07:30",
		"dedupe_window_seconds": 60,
		"block_group_media":     true,
	})
	g.nowFn = func() time.Time { return fixedNow }

	// Normal daytime first send allowed
	if ok, reason := g.allowOutbound("group:100", "第一条问候"); !ok {
		t.Fatalf("expected first send allowed, blocked: %s", reason)
	}
	// Exact duplicate inside dedupe_window_seconds suppressed
	if ok, reason := g.allowOutbound("group:100", "第一条问候"); ok || reason != "onebot_duplicate_suppressed" {
		t.Fatalf("expected duplicate suppression, got ok=%v reason=%s", ok, reason)
	}
	// Different message succeeds (hits 2/min cap)
	if ok, reason := g.allowOutbound("group:100", "第二条问候"); !ok {
		t.Fatalf("expected second distinct send allowed, blocked: %s", reason)
	}
	// Third distinct message inside same minute triggers rate_limit_per_minute
	if ok, reason := g.allowOutbound("group:100", "第三条问候"); ok || reason != "onebot_rate_limit_minute" {
		t.Fatalf("expected per-minute rate limit, got ok=%v reason=%s", ok, reason)
	}

	// Midnight crossing quiet window 23:30-07:30
	g.nowFn = func() time.Time { return time.Date(2026, 11, 29, 23, 45, 0, 0, time.Local) }
	if ok, reason := g.allowOutbound("private:999", "深夜通知"); ok || reason != "onebot_quiet_hours" {
		t.Fatalf("expected midnight quiet hours block, got ok=%v reason=%s", ok, reason)
	}
	g.nowFn = func() time.Time { return time.Date(2026, 11, 30, 6, 15, 0, 0, time.Local) }
	if ok, reason := g.allowOutbound("private:999", "凌晨通知"); ok || reason != "onebot_quiet_hours" {
		t.Fatalf("expected early-morning quiet hours block, got ok=%v reason=%s", ok, reason)
	}
}

func TestOneBotForwardWebSocketAndBlockGroupMedia(t *testing.T) {
	var (
		mu           sync.Mutex
		authHeader   string
		sentActions  []string
		sentPayloads []string
	)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mockNapCat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeader = r.Header.Get("Authorization")
		mu.Unlock()
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		// Send inbound private message event from mock OneBot server
		_ = conn.WriteJSON(map[string]any{
			"post_type":    "message",
			"message_type": "private",
			"message_id":   10001,
			"user_id":      556677,
			"self_id":      999888,
			"raw_message":  "在吗阿栖",
			"message":      []oneBotSegment{{Type: "text", Data: map[string]any{"text": "在吗阿栖"}}},
			"sender":       map[string]any{"user_id": 556677, "nickname": "老友"},
		})

		for {
			_, raw, readErr := conn.ReadMessage()
			if readErr != nil {
				return
			}
			var req struct {
				Action string          `json:"action"`
				Params json.RawMessage `json:"params"`
				Echo   string          `json:"echo"`
			}
			if json.Unmarshal(raw, &req) != nil {
				continue
			}
			mu.Lock()
			sentActions = append(sentActions, req.Action)
			sentPayloads = append(sentPayloads, string(req.Params))
			mu.Unlock()
			_ = conn.WriteJSON(map[string]any{
				"status":  "ok",
				"retcode": 0,
				"echo":    req.Echo,
			})
		}
	}))
	defer mockNapCat.Close()

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	t.Setenv("ERDAI_ONEBOT_TOKEN", "napcat-forward-token")

	wsURL := "ws" + strings.TrimPrefix(mockNapCat.URL, "http")
	conn, err := newOneBotConnector(runtime, mgmtPlatform{
		ID:      "qq-napcat",
		Type:    "aiocqhttp",
		Enabled: true,
		Settings: map[string]any{
			"connection_mode":       "ws_forward",
			"ws_forward_url":        wsURL,
			"rate_limit_per_minute": 5,
			"block_group_media":     true,
		},
		CredentialRefs: map[string]any{"ws_reverse_token": "ERDAI_ONEBOT_TOKEN"},
	})
	if err != nil {
		t.Fatalf("newOneBotConnector failed: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := conn.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer conn.Close()

	deadline := time.Now().Add(4 * time.Second)
	var runs int
	for time.Now().Before(deadline) {
		_ = runtime.db.QueryRow(`SELECT count(*) FROM agent_runs`).Scan(&runs)
		if runs > 0 && conn.Health().Status == "connected" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if runs == 0 || conn.Health().Status != "connected" {
		t.Fatalf("expected forward OneBot inbound run and connected status, got runs=%d health=%+v", runs, conn.Health())
	}

	// Deliver group message with image attachment -> block_group_media should strip attachment without failing!
	err = conn.Deliver(context.Background(), platformReplyRoute{
		ConnectorID: "qq-napcat",
		Transport:   oneBotTransport,
		Kind:        "group",
		TargetID:    "888000",
	}, leasedTransportDelivery{
		ID: "deliv-onebot-1",
		Message: transportDeliveryMessage{
			Text:        "群里文字消息",
			Attachments: []agentAttachment{{Kind: "image", LocalPath: "/nonexistent/ignored-by-guardrail.png"}},
		},
	})
	if err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if authHeader != "Bearer napcat-forward-token" {
		t.Fatalf("unexpected forward ws auth header: %q", authHeader)
	}
	if len(sentActions) != 1 || sentActions[0] != "send_group_msg" || strings.Contains(sentPayloads[0], `"type":"image"`) {
		t.Fatalf("unexpected sent group actions/payloads: actions=%v payloads=%v", sentActions, sentPayloads)
	}
}

func TestOneBotDeliverSplitsRecordSegmentsFromTextAndImage(t *testing.T) {
	var (
		mu           sync.Mutex
		sentActions  []string
		sentPayloads []string
	)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var actionReq struct {
				Action string `json:"action"`
				Params any    `json:"params"`
				Echo   string `json:"echo"`
			}
			if json.Unmarshal(raw, &actionReq) == nil && actionReq.Action != "" {
				mu.Lock()
				sentActions = append(sentActions, actionReq.Action)
				sentPayloads = append(sentPayloads, string(raw))
				mu.Unlock()
				_ = conn.WriteJSON(map[string]any{"status": "ok", "retcode": 0, "echo": actionReq.Echo})
			}
		}
	}))
	defer srv.Close()

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runtime.mediaDir = mediaDir
	if err := os.WriteFile(filepath.Join(mediaDir, "pic.png"), []byte("\x89PNG\r\n\x1a\nfake"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir, "voice.silk"), []byte("\x02#!SILK_V3fake-silk"), 0o600); err != nil {
		t.Fatal(err)
	}

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, err := newOneBotConnector(runtime, mgmtPlatform{
		ID:      "qq-napcat-split",
		Enabled: true,
		Settings: map[string]any{
			"connection_mode":       "ws_forward",
			"ws_forward_url":        wsURL,
			"rate_limit_per_minute": 10,
		},
	})
	if err != nil {
		t.Fatalf("newOneBotConnector failed: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := conn.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer conn.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && conn.Health().Status != "connected" {
		time.Sleep(20 * time.Millisecond)
	}
	if conn.Health().Status != "connected" {
		t.Fatalf("expected connected status, got %+v", conn.Health())
	}

	err = conn.Deliver(context.Background(), platformReplyRoute{
		ConnectorID: "qq-napcat-split",
		Transport:   oneBotTransport,
		Kind:        "private",
		TargetID:    "123456",
	}, leasedTransportDelivery{
		ID: "deliv-onebot-split",
		Message: transportDeliveryMessage{
			Text: "先看看图，再听语音",
			Attachments: []agentAttachment{
				{Kind: "image", Name: "pic.png", LocalPath: mediaMountRoot + "/pic.png"},
				{Kind: "audio", Name: "voice.silk", LocalPath: mediaMountRoot + "/voice.silk"},
			},
		},
	})
	if err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sentPayloads) != 2 {
		t.Fatalf("expected 2 separate OneBot sends (base + standalone record), got %d: %v", len(sentPayloads), sentPayloads)
	}
	if strings.Contains(sentPayloads[0], `"type":"record"`) || !strings.Contains(sentPayloads[0], `"type":"text"`) || !strings.Contains(sentPayloads[0], `"type":"image"`) {
		t.Fatalf("first message should contain text+image without record: %s", sentPayloads[0])
	}
	if !strings.Contains(sentPayloads[1], `"type":"record"`) || strings.Contains(sentPayloads[1], `"type":"text"`) || strings.Contains(sentPayloads[1], `"type":"image"`) {
		t.Fatalf("second message should be standalone record segment: %s", sentPayloads[1])
	}
	if !strings.Contains(sentPayloads[0], `"user_id":123456`) {
		t.Fatalf("expected integer user_id for SnowLuma/OneBot strict schema, got: %s", sentPayloads[0])
	}
}

func TestOneBotModerationOnlyGroupPokeAndSnowLumaCompat(t *testing.T) {
	// 1. CQ string normalization & SnowLuma #sl probe detection
	text, atts, mentionBot, atOthers, atAll := normalizeOneBotMessage(
		json.RawMessage(`"[CQ:at,qq=999888] 你好 [CQ:image,url=https://example.com/a.jpg]"`),
		"", "999888",
	)
	if text != "你好" || !mentionBot || atOthers || atAll || len(atts) != 1 {
		t.Fatalf("unexpected CQ parse: text=%q mentionBot=%v atOthers=%v atAll=%v atts=%+v", text, mentionBot, atOthers, atAll, atts)
	}
	if !oneBotSnowLumaProbe.MatchString("#sl") || !oneBotSnowLumaProbe.MatchString("#SL status") {
		t.Fatalf("expected #sl probe to match")
	}

	// 2. Moderation-only group: skips ordinary chat, retracts ads with int64 message_id, and allows private poke notice with cooldown.
	var (
		mu          sync.Mutex
		deleteCalls []string
	)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		// Ordinary group message in moderation-only group -> must NOT create a chat run.
		_ = conn.WriteJSON(map[string]any{
			"post_type":    "message",
			"message_type": "group",
			"message_id":   20001,
			"group_id":     260789529,
			"user_id":      10010,
			"self_id":      999888,
			"message":      []oneBotSegment{{Type: "at", Data: map[string]any{"qq": "999888"}}, {Type: "text", Data: map[string]any{"text": "在吗聊聊"}}},
			"sender":       map[string]any{"user_id": 10010, "nickname": "群友A"},
		})
		// Ad message in moderation-only group -> must call delete_msg with integer message_id 20002.
		_ = conn.WriteJSON(map[string]any{
			"post_type":    "message",
			"message_type": "group",
			"message_id":   20002,
			"group_id":     260789529,
			"user_id":      10011,
			"self_id":      999888,
			"message":      []oneBotSegment{{Type: "text", Data: map[string]any{"text": "24小时低价代充，加我联系 https://ad.example/buy"}}},
			"sender":       map[string]any{"user_id": 10011, "nickname": "代充客服"},
		})
		// Private poke notice -> must create 1 inbound run (second rapid poke suppressed by 15s cooldown).
		for i := 0; i < 2; i++ {
			_ = conn.WriteJSON(map[string]any{
				"post_type":   "notice",
				"notice_type": "notify",
				"sub_type":    "poke",
				"user_id":     778899,
				"target_id":   999888,
				"self_id":     999888,
			})
		}
		// #sl probe in private -> must be ignored.
		_ = conn.WriteJSON(map[string]any{
			"post_type":    "message",
			"message_type": "private",
			"message_id":   20003,
			"user_id":      778899,
			"self_id":      999888,
			"message":      []oneBotSegment{{Type: "text", Data: map[string]any{"text": "#sl"}}},
			"sender":       map[string]any{"user_id": 778899, "nickname": "站主"},
		})
		for {
			_, raw, readErr := conn.ReadMessage()
			if readErr != nil {
				return
			}
			var req struct {
				Action string          `json:"action"`
				Params json.RawMessage `json:"params"`
				Echo   string          `json:"echo"`
			}
			if json.Unmarshal(raw, &req) == nil && req.Action == "delete_msg" {
				mu.Lock()
				deleteCalls = append(deleteCalls, string(req.Params))
				mu.Unlock()
				_ = conn.WriteJSON(map[string]any{"status": "async", "retcode": 0, "echo": req.Echo})
			}
		}
	}))
	defer srv.Close()

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := runtime.configStore.db.Exec(`INSERT OR REPLACE INTO agent_instances(id, display_name, persona_id, policy_template_id, memory_namespace, overrides_json, enabled, created_at, updated_at)
		VALUES ('doubao-qq', '小助理bot', 'doubao', NULL, 'legacy-default', '{}', 1, ?, ?)`, now, now); err != nil {
		t.Fatalf("seed doubao-qq instance: %v", err)
	}
	if _, err := runtime.configStore.db.Exec(`INSERT OR REPLACE INTO agent_instance_capabilities(instance_id, capability_id, enabled, config_json, created_at, updated_at)
		VALUES ('doubao-qq', 'group_moderation', 1, '{"mode":"enforce","executorConnectorId":"qq-onebot","groupIds":["260789529"],"exemptAdmins":true,"minimumScore":3}', ?, ?)`, now, now); err != nil {
		t.Fatalf("seed moderation capability: %v", err)
	}

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, err := newOneBotConnector(runtime, mgmtPlatform{
		ID:      "qq-onebot",
		Type:    "aiocqhttp",
		Enabled: true,
		Settings: map[string]any{
			"connection_mode":        "ws_forward",
			"ws_forward_url":         wsURL,
			"moderation_only_groups": "260789529",
			"enable_poke_reply":      true,
		},
	})
	if err != nil {
		t.Fatalf("newOneBotConnector: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := conn.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer conn.Close()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		gotDel := len(deleteCalls)
		mu.Unlock()
		var runs int
		_ = runtime.db.QueryRow(`SELECT count(*) FROM agent_runs`).Scan(&runs)
		if gotDel >= 1 && runs >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)

	mu.Lock()
	delCopy := append([]string(nil), deleteCalls...)
	mu.Unlock()
	if len(delCopy) != 1 || !strings.Contains(delCopy[0], `"message_id":20002`) {
		t.Fatalf("expected 1 delete_msg with int64 message_id 20002, got %v", delCopy)
	}
	var totalRuns, groupRuns int
	_ = runtime.db.QueryRow(`SELECT count(*) FROM agent_runs`).Scan(&totalRuns)
	_ = runtime.db.QueryRow(`SELECT count(*) FROM agent_runs WHERE conversation_kind = 'group'`).Scan(&groupRuns)
	if groupRuns != 0 {
		t.Fatalf("moderation-only group should not trigger chat runs, got %d", groupRuns)
	}
	if totalRuns != 1 {
		t.Fatalf("expected exactly 1 run (single non-cooled-down private poke, #sl ignored), got %d", totalRuns)
	}
}

func TestOneBotReverseWSRejectsUnauthNonLoopback(t *testing.T) {
	rt := newDormantRuntime(t)
	defer rt.Close()

	// Explicit non-loopback hosts without ws_reverse_token must be rejected.
	for _, host := range []string{"0.0.0.0", "::", "192.168.1.10"} {
		if _, err := newOneBotConnector(rt, mgmtPlatform{
			ID: "onebot-unauth", Type: oneBotTransport,
			Settings: map[string]any{
				"connection_mode": "ws_reverse",
				"ws_reverse_host": host,
				"ws_reverse_port": float64(6199),
			},
			CredentialRefs: map[string]any{},
		}); err == nil {
			t.Fatalf("expected unauthenticated ws_reverse on %q to be rejected", host)
		}
	}

	// Loopback host without token is allowed, but authorized() must still reject non-loopback RemoteAddr.
	loopConn, err := newOneBotConnector(rt, mgmtPlatform{
		ID: "onebot-loopback", Type: oneBotTransport,
		Settings: map[string]any{
			"connection_mode": "ws_reverse",
			"ws_reverse_host": "127.0.0.1",
		},
		CredentialRefs: map[string]any{},
	})
	if err != nil {
		t.Fatalf("expected loopback ws_reverse without token to succeed, got %v", err)
	}
	remoteReq := httptest.NewRequest(http.MethodGet, "/", nil)
	remoteReq.RemoteAddr = "203.0.113.5:54321"
	if loopConn.authorized(remoteReq) {
		t.Fatal("expected unauthenticated OneBot connector to reject non-loopback RemoteAddr")
	}
	localReq := httptest.NewRequest(http.MethodGet, "/", nil)
	localReq.RemoteAddr = "127.0.0.1:54321"
	if !loopConn.authorized(localReq) {
		t.Fatal("expected unauthenticated OneBot connector to allow loopback RemoteAddr")
	}

	// Non-empty token requires matching secret via constant-time compare.
	t.Setenv("ERDAI_ONEBOT_AUTH_TOKEN", "onebot-secret-xyz")
	authConn, err := newOneBotConnector(rt, mgmtPlatform{
		ID: "onebot-auth", Type: oneBotTransport,
		Settings:       map[string]any{"connection_mode": "ws_reverse", "ws_reverse_host": "0.0.0.0"},
		CredentialRefs: map[string]any{"ws_reverse_token": "ERDAI_ONEBOT_AUTH_TOKEN"},
	})
	if err != nil {
		t.Fatalf("expected authenticated ws_reverse on 0.0.0.0 to succeed, got %v", err)
	}
	badAuthReq := httptest.NewRequest(http.MethodGet, "/", nil)
	badAuthReq.Header.Set("Authorization", "Bearer wrong-secret")
	if authConn.authorized(badAuthReq) {
		t.Fatal("expected wrong Bearer token to be rejected")
	}
	goodAuthReq := httptest.NewRequest(http.MethodGet, "/", nil)
	goodAuthReq.Header.Set("Authorization", "Bearer onebot-secret-xyz")
	if !authConn.authorized(goodAuthReq) {
		t.Fatal("expected valid Bearer token to be accepted")
	}

	// CheckOrigin rejects cross-site browser Origins while permitting non-browser (empty Origin) and same-host.
	evilOriginReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:6199/", nil)
	evilOriginReq.Header.Set("Origin", "https://evil.example")
	if authConn.upgrader.CheckOrigin(evilOriginReq) {
		t.Fatal("expected cross-site browser Origin to be rejected")
	}
	bridgeReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:6199/", nil)
	if !authConn.upgrader.CheckOrigin(bridgeReq) {
		t.Fatal("expected non-browser bridge without Origin header to be accepted")
	}
}

func TestOneBotNormalizeMessagePreservesTrailingTextAndMentionAfterThreeAttachments(t *testing.T) {
	raw, err := json.Marshal([]oneBotSegment{
		{Type: "image", Data: map[string]any{"url": "https://img.example.com/1.png"}},
		{Type: "image", Data: map[string]any{"url": "https://img.example.com/2.png"}},
		{Type: "image", Data: map[string]any{"url": "https://img.example.com/3.png"}},
		{Type: "image", Data: map[string]any{"url": "https://img.example.com/4.png"}},
		{Type: "at", Data: map[string]any{"qq": "999888"}},
		{Type: "text", Data: map[string]any{"text": " 帮我看下这几张图"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, atts, mentionBot, atOthers, atAll := normalizeOneBotMessage(raw, "", "999888")
	if len(atts) != 3 {
		t.Fatalf("expected capped 3 attachments, got %d", len(atts))
	}
	if !mentionBot || atOthers || atAll || text != "帮我看下这几张图" {
		t.Fatalf("trailing mention/text dropped after 3 attachments: text=%q mentionBot=%v atOthers=%v atAll=%v", text, mentionBot, atOthers, atAll)
	}
}
