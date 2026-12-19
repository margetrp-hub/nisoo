package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestOneBotReverseWebSocketInboundAndOutbound(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	connector, err := newOneBotConnector(runtime, mgmtPlatform{
		ID: "onebot-primary", Type: oneBotTransport,
		Settings: map[string]any{"admin_ids": "42"}, CredentialRefs: map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	connector.token = "reverse-token"
	server := httptest.NewServer(http.HandlerFunc(connector.handleWebSocket))
	defer server.Close()
	header := http.Header{"Authorization": {"Bearer reverse-token"}}
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	client, response, err := websocket.DefaultDialer.Dial(wsURL, header)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err = client.WriteJSON(map[string]any{
		"post_type": "message", "message_type": "group", "message_id": 1001,
		"user_id": 42, "group_id": 88, "self_id": 99, "time": 1785772800,
		"sender": map[string]any{"user_id": 42, "nickname": "管理员", "card": "群管理"},
		"message": []map[string]any{
			{"type": "at", "data": map[string]any{"qq": "99"}},
			{"type": "text", "data": map[string]any{"text": " 帮我看看"}},
			{"type": "image", "data": map[string]any{"url": "https://img.example/test.png"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	eventID := runtime.platformPseudonym("event", "onebot-primary:1001")
	waitForPlatformRun(t, runtime, eventID)
	var transport, replyHandle string
	var isAdmin bool
	var inputCipher []byte
	if err = runtime.db.QueryRow(`
		SELECT transport, reply_handle, is_admin, input_cipher
		FROM agent_runs WHERE event_id = ?
	`, eventID).Scan(&transport, &replyHandle, &isAdmin, &inputCipher); err != nil {
		t.Fatal(err)
	}
	plain, err := runtime.decrypt(inputCipher)
	if err != nil || transport != oneBotTransport || !isAdmin || strings.TrimSpace(string(plain)) != "帮我看看" {
		t.Fatalf("OneBot run = transport=%q admin=%v input=%q err=%v", transport, isAdmin, plain, err)
	}
	route, err := runtime.platformRoute(context.Background(), replyHandle)
	if err != nil || route.Kind != "group" || route.TargetID != "88" || route.MessageID != "1001" {
		t.Fatalf("OneBot route = %+v: %v", route, err)
	}

	delivered := make(chan error, 1)
	go func() {
		delivered <- connector.Deliver(context.Background(), route, leasedTransportDelivery{
			Message: transportDeliveryMessage{Text: "查好了。"},
		})
	}()
	var request struct {
		Action string         `json:"action"`
		Params map[string]any `json:"params"`
		Echo   string         `json:"echo"`
	}
	if err = client.ReadJSON(&request); err != nil {
		t.Fatal(err)
	}
	if request.Action != "send_group_msg" || fmt.Sprint(request.Params["group_id"]) != "88" || request.Echo == "" {
		t.Fatalf("OneBot outbound request = %+v", request)
	}
	if err = client.WriteJSON(map[string]any{"status": "ok", "retcode": 0, "echo": request.Echo}); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-delivered:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("OneBot delivery did not complete")
	}
}

func TestNormalizeOneBotMessageDistinguishesMentionTargets(t *testing.T) {
	raw, err := json.Marshal([]map[string]any{
		{"type": "at", "data": map[string]any{"qq": "4014088643", "name": "豆包"}},
		{"type": "text", "data": map[string]any{"text": "？"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, _, mentionBot, atOthers, atAll := normalizeOneBotMessage(raw, "", "3639159672")
	if mentionBot || !atOthers || atAll || text != "@豆包 ？" {
		t.Fatalf("other mention = text=%q mentionBot=%v atOthers=%v atAll=%v", text, mentionBot, atOthers, atAll)
	}

	raw, err = json.Marshal([]map[string]any{{"type": "at", "data": map[string]any{"qq": "3639159672"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, mentionBot, atOthers, atAll = normalizeOneBotMessage(raw, "", "3639159672")
	if !mentionBot || atOthers || atAll {
		t.Fatalf("self mention = mentionBot=%v atOthers=%v atAll=%v", mentionBot, atOthers, atAll)
	}

	raw, err = json.Marshal([]map[string]any{{"type": "at", "data": map[string]any{"qq": "all"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, mentionBot, atOthers, atAll = normalizeOneBotMessage(raw, "", "3639159672")
	if mentionBot || atOthers || !atAll {
		t.Fatalf("all mention = mentionBot=%v atOthers=%v atAll=%v", mentionBot, atOthers, atAll)
	}
}

func TestOneBotGroupAtOtherIsObservedWithoutCreatingRun(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	setTestIntegration(t, runtime.configStore.db, "channel_runtime", map[string]any{
		"mode": "active", "captureUnaddressedGroups": true,
	})
	setTestIntegration(t, runtime.configStore.db, "group_chat_policy", map[string]any{
		"enabled": true, "initialProbability": 1.0, "proactiveChatEnabled": true,
		"messageQualityEnabled": true, "ignoreAtOthers": true,
	})
	connector, err := newOneBotConnector(runtime, mgmtPlatform{
		ID: "xiaoman-qq-connector", Type: oneBotTransport,
		Settings: map[string]any{}, CredentialRefs: map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal([]map[string]any{
		{"type": "at", "data": map[string]any{"qq": "4014088643", "name": "豆包"}},
		{"type": "text", "data": map[string]any{"text": " ？"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	event := oneBotEvent{
		PostType: "message", MessageType: "group", MessageID: json.Number("2001"),
		UserID: json.Number("80404674"), GroupID: json.Number("88"), SelfID: json.Number("3639159672"),
		Message: raw, Sender: oneBotSender{Nickname: "管理员"},
	}
	if err = connector.handleMessage(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	var runs int
	if err = runtime.db.QueryRow("SELECT count(*) FROM agent_runs").Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if runs != 0 {
		t.Fatalf("@ other created %d runs", runs)
	}
	var disposition, reason string
	eventID := runtime.platformPseudonym("event", "xiaoman-qq-connector:2001")
	if err = runtime.db.QueryRow(`SELECT disposition, reason FROM agent_transport_events WHERE event_id = ?`, eventID).
		Scan(&disposition, &reason); err != nil {
		t.Fatal(err)
	}
	if disposition != "observe" || reason != "mention_other_ignored" {
		t.Fatalf("@ other audit = disposition=%q reason=%q", disposition, reason)
	}
	var observed int
	if err = runtime.db.QueryRow("SELECT count(*) FROM conversation_events").Scan(&observed); err != nil {
		t.Fatal(err)
	}
	if observed != 0 {
		t.Fatalf("@ other polluted the current instance with %d memory events", observed)
	}
}

func TestOneBotHighConfidenceAdIsRetractedWithoutChatRun(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	if _, err := runtime.configStore.db.Exec(`INSERT OR REPLACE INTO agent_instances
		(id, display_name, persona_id, policy_template_id, memory_namespace, overrides_json, enabled, created_at, updated_at)
		VALUES ('doubao-qq', '豆包 QQ', 'doubao', 'doubao-default', 'legacy-default', '{}', 1, 'now', 'now')`); err != nil {
		t.Fatal(err)
	}
	config, _ := json.Marshal(groupModerationConfig{
		Mode: "enforce", ExecutorConnectorID: "onebot-moderator", GroupIDs: []string{"88"}, ExemptAdmins: true, MinimumScore: 3,
	})
	if _, err := runtime.configStore.db.Exec(`INSERT INTO agent_instance_capabilities(instance_id, capability_id, enabled, config_json, created_at, updated_at)
		VALUES ('doubao-qq', ?, 1, ?, 'now', 'now')`, groupModerationCapabilityID, string(config)); err != nil {
		t.Fatal(err)
	}
	connector, err := newOneBotConnector(runtime, mgmtPlatform{ID: "onebot-moderator", Type: oneBotTransport, Settings: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(connector.handleWebSocket))
	defer server.Close()
	client, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err = client.WriteJSON(map[string]any{
		"post_type": "message", "message_type": "group", "message_id": 3001,
		"user_id": 100, "group_id": 88, "self_id": 99,
		"sender":  map[string]any{"user_id": 100, "nickname": "https://ad.example/register"},
		"message": []map[string]any{{"type": "text", "data": map[string]any{"text": "24小时低价充值，为你服务"}}},
	}); err != nil {
		t.Fatal(err)
	}
	var request struct {
		Action string         `json:"action"`
		Params map[string]any `json:"params"`
		Echo   string         `json:"echo"`
	}
	if err = client.ReadJSON(&request); err != nil {
		t.Fatal(err)
	}
	if request.Action != "delete_msg" || fmt.Sprint(request.Params["message_id"]) != "3001" {
		t.Fatalf("moderation request = %+v", request)
	}
	if err = client.WriteJSON(map[string]any{"status": "ok", "retcode": 0, "echo": request.Echo}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var retracted int
		_ = runtime.configStore.db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'group_moderation_retracted'`).Scan(&retracted)
		if retracted == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var runs, events, retracted int
	_ = runtime.db.QueryRow(`SELECT count(*) FROM agent_runs`).Scan(&runs)
	_ = runtime.db.QueryRow(`SELECT count(*) FROM agent_transport_events`).Scan(&events)
	_ = runtime.configStore.db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'group_moderation_retracted'`).Scan(&retracted)
	if runs != 0 || events != 0 || retracted != 1 {
		t.Fatalf("moderated ad leaked into chat: runs=%d events=%d retracted=%d", runs, events, retracted)
	}
}

func TestQQOfficialWebhookChallengeSignedInboundDedupeAndOutbound(t *testing.T) {
	runtime := newDormantRuntime(t)
	defer runtime.Close()
	setTestIntegration(t, runtime.configStore.db, "channel_runtime", map[string]any{
		"mode": "active", "captureUnaddressedGroups": true,
	})
	setTestIntegration(t, runtime.configStore.db, "group_chat_policy", map[string]any{
		"enabled": true, "initialProbability": 1.0, "afterReplyProbability": 1.0,
		"proactiveChatEnabled": true, "messageQualityEnabled": true, "replyDensityEnabled": false,
	})
	t.Setenv("ERDAI_QQ_WEBHOOK_TEST_SECRET", "qq-webhook-secret")
	t.Setenv("ERDAI_QQ_WEBHOOK_TEST_PATH", "qq-webhook-path")
	connector, err := newQQOfficialWebhookConnector(runtime, mgmtPlatform{
		ID: "qq-webhook-primary", Type: qqOfficialWebhookTransport,
		Settings: map[string]any{
			"appid": "1024", "callback_server_host": "127.0.0.1", "port": float64(6196),
			"admin_openids": "admin-openid", "enable_group_c2c": true, "enable_guild_direct_message": true,
		},
		CredentialRefs: map[string]any{
			"secret": "ERDAI_QQ_WEBHOOK_TEST_SECRET", "webhook_uuid": "ERDAI_QQ_WEBHOOK_TEST_PATH",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	fakeAPI := &fakeQQOfficialAPI{}
	connector.qq.api = fakeAPI
	connector.port = 0
	if err = connector.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer connector.Close()
	endpoint := "http://" + connector.server.Address() + connector.webhookPath()

	challengeTS := strconv.FormatInt(time.Now().Unix(), 10)
	challengeBody, _ := json.Marshal(map[string]any{
		"op": 13, "d": map[string]any{"event_ts": challengeTS, "plain_token": "plain-token"},
	})
	challengeResponse := postQQWebhook(t, endpoint, challengeBody, "", "")
	if challengeResponse.StatusCode != http.StatusOK {
		challengeResponse.Body.Close()
		t.Fatalf("QQ webhook challenge status = %d", challengeResponse.StatusCode)
	}
	var challenge map[string]string
	if err = json.NewDecoder(challengeResponse.Body).Decode(&challenge); err != nil {
		challengeResponse.Body.Close()
		t.Fatal(err)
	}
	challengeResponse.Body.Close()
	privateKey, _ := qqWebhookPrivateKey("qq-webhook-secret")
	challengeSignature, err := hex.DecodeString(challenge["signature"])
	if err != nil || challenge["plain_token"] != "plain-token" ||
		!ed25519.Verify(privateKey.Public().(ed25519.PublicKey), []byte(challengeTS+"plain-token"), challengeSignature) {
		t.Fatalf("QQ webhook challenge response = %+v: %v", challenge, err)
	}

	groupBody, _ := json.Marshal(map[string]any{
		"id": "webhook-event-group", "op": 0, "t": "GROUP_AT_MESSAGE_CREATE",
		"d": map[string]any{
			"id": "webhook-group-message", "group_openid": "group-openid", "content": "豆包，看看这个",
			"timestamp": "2026-08-04T00:00:00+00:00",
			"author":    map[string]any{"member_openid": "admin-openid", "username": "管理员"},
		},
	})
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	signature := signQQWebhookTestPayload(t, "qq-webhook-secret", timestamp, groupBody)
	groupResponse := postQQWebhook(t, endpoint, groupBody, timestamp, signature)
	if groupResponse.StatusCode != http.StatusOK {
		groupResponse.Body.Close()
		t.Fatalf("QQ webhook group status = %d", groupResponse.StatusCode)
	}
	groupResponse.Body.Close()
	groupEventID := runtime.platformPseudonym("event", "qq-webhook-primary:webhook-group-message")
	waitForPlatformRun(t, runtime, groupEventID)
	var replyHandle, transport string
	var isAdmin bool
	if err = runtime.db.QueryRow(`SELECT reply_handle, transport, is_admin FROM agent_runs WHERE event_id = ?`, groupEventID).
		Scan(&replyHandle, &transport, &isAdmin); err != nil {
		t.Fatal(err)
	}
	groupRoute, err := runtime.platformRoute(context.Background(), replyHandle)
	if err != nil || transport != qqOfficialWebhookTransport || !isAdmin || groupRoute.Kind != "group" || groupRoute.TargetID != "group-openid" {
		t.Fatalf("QQ webhook group route = %+v transport=%q admin=%v: %v", groupRoute, transport, isAdmin, err)
	}

	duplicateResponse := postQQWebhook(t, endpoint, groupBody, timestamp, signature)
	duplicateResponse.Body.Close()
	var duplicateRuns int
	if err = runtime.db.QueryRow(`SELECT count(*) FROM agent_runs WHERE event_id = ?`, groupEventID).Scan(&duplicateRuns); err != nil || duplicateRuns != 1 {
		t.Fatalf("QQ webhook duplicate runs = %d: %v", duplicateRuns, err)
	}

	plainBody, _ := json.Marshal(map[string]any{
		"id": "webhook-event-plain", "op": 0, "t": "GROUP_MESSAGE_CREATE",
		"d": map[string]any{
			"id": "webhook-plain-message", "group_openid": "group-openid", "content": "这个方案靠谱吗？",
			"author": map[string]any{"member_openid": "member-openid", "username": "群友"},
		},
	})
	plainSignature := signQQWebhookTestPayload(t, "qq-webhook-secret", timestamp, plainBody)
	plainResponse := postQQWebhook(t, endpoint, plainBody, timestamp, plainSignature)
	plainResponse.Body.Close()
	plainEventID := runtime.platformPseudonym("event", "qq-webhook-primary:webhook-plain-message")
	waitForPlatformRun(t, runtime, plainEventID)
	var plainReply string
	if err = runtime.db.QueryRow(`SELECT reply_handle FROM agent_runs WHERE event_id = ?`, plainEventID).Scan(&plainReply); err != nil {
		t.Fatal(err)
	}
	plainRoute, err := runtime.platformRoute(context.Background(), plainReply)
	if err != nil || plainRoute.Kind != "group" {
		t.Fatalf("QQ webhook plain route = %+v: %v", plainRoute, err)
	}

	c2cBody, _ := json.Marshal(map[string]any{
		"id": "webhook-event-c2c", "op": 0, "t": "C2C_MESSAGE_CREATE",
		"d": map[string]any{
			"id": "webhook-c2c-message", "content": "帮我看看这段话",
			"author": map[string]any{"user_openid": "friend-openid", "username": "朋友"},
		},
	})
	c2cSignature := signQQWebhookTestPayload(t, "qq-webhook-secret", timestamp, c2cBody)
	c2cResponse := postQQWebhook(t, endpoint, c2cBody, timestamp, c2cSignature)
	c2cResponse.Body.Close()
	c2cEventID := runtime.platformPseudonym("event", "qq-webhook-primary:webhook-c2c-message")
	waitForPlatformRun(t, runtime, c2cEventID)
	var c2cReply string
	if err = runtime.db.QueryRow(`SELECT reply_handle FROM agent_runs WHERE event_id = ?`, c2cEventID).Scan(&c2cReply); err != nil {
		t.Fatal(err)
	}
	c2cRoute, err := runtime.platformRoute(context.Background(), c2cReply)
	if err != nil || c2cRoute.Kind != "c2c" || c2cRoute.TargetID != "friend-openid" {
		t.Fatalf("QQ webhook C2C route = %+v: %v", c2cRoute, err)
	}
	if err = connector.Deliver(context.Background(), c2cRoute, leasedTransportDelivery{
		ReplyHandle: c2cReply, Message: transportDeliveryMessage{Text: "看到了。"},
	}); err != nil {
		t.Fatal(err)
	}
	if len(fakeAPI.c2cMessages) != 1 {
		t.Fatalf("QQ webhook C2C sends = %d", len(fakeAPI.c2cMessages))
	}

	invalidResponse := postQQWebhook(t, endpoint, groupBody, timestamp, "bad-signature")
	invalidResponse.Body.Close()
	if invalidResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("QQ webhook invalid signature status = %d", invalidResponse.StatusCode)
	}
}

func signQQWebhookTestPayload(t *testing.T, secret, timestamp string, body []byte) string {
	t.Helper()
	privateKey, err := qqWebhookPrivateKey(secret)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(ed25519.Sign(privateKey, append([]byte(timestamp), body...)))
}

func postQQWebhook(t *testing.T, endpoint string, body []byte, timestamp, signature string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if timestamp != "" {
		request.Header.Set(qqWebhookTimestampHeader, timestamp)
	}
	if signature != "" {
		request.Header.Set(qqWebhookSignatureHeader, signature)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func waitForPlatformRun(t *testing.T, runtime *AgentRuntime, eventID string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var count int
		if err := runtime.db.QueryRow("SELECT count(*) FROM agent_runs WHERE event_id = ?", eventID).Scan(&count); err == nil && count == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("platform run %s was not created", eventID)
}
