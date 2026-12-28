package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tencent-connect/botgo/dto"
	"github.com/tencent-connect/botgo/openapi/options"
)

type failingQQDirectAPI struct {
	fakeQQOfficialAPI
	err error
}

func (f *failingQQDirectAPI) PostC2CMessage(_ context.Context, _ string, _ dto.APIMessage, _ ...options.Option) (*dto.Message, error) {
	return nil, f.err
}

func TestQQOfficialRawGroupParsingAndDedupe(t *testing.T) {
	raw := []byte(`{
		"op": 0,
		"t": "GROUP_AT_MESSAGE_CREATE",
		"d": {
			"id": "msg-raw-1",
			"content": "<@!bot-123>   查下今天天气  ",
			"group_openid": "GROUP-OPENID-1",
			"author": {"member_openid": "USER-OPENID-1", "username": "测试用户"},
			"mentions": [{"id": "bot-123", "is_you": true}]
		}
	}`)
	parsed, err := parseQQOfficialRawMessage(raw)
	if err != nil {
		t.Fatalf("parseQQOfficialRawMessage failed: %v", err)
	}
	inbound := normalizeQQOfficialRawMessage(parsed, "group")
	if inbound.ID != "msg-raw-1" || inbound.GroupID != "GROUP-OPENID-1" || inbound.AuthorID != "USER-OPENID-1" {
		t.Fatalf("unexpected normalized inbound: %+v", inbound)
	}

	conn := &qqOfficialConnector{
		platform:         mgmtPlatform{ID: "qq_official"},
		dedupe:           map[string]time.Time{},
		outboundMessages: map[string]time.Time{},
	}
	if _, duplicate := conn.claimAddressedInbound("group", "msg-raw-1"); duplicate {
		t.Fatal("first claimAddressedInbound should not be marked duplicate")
	}
	if _, duplicate := conn.claimAddressedInbound("group", "msg-raw-1"); !duplicate {
		t.Fatal("duplicate claimAddressedInbound should return true")
	}
}

func TestQQOfficialSendDirectRoutesAndRedactsErrors(t *testing.T) {
	api := &fakeQQOfficialAPI{}
	conn := &qqOfficialConnector{api: api}

	if err := conn.SendDirect(context.Background(), "USER-RAW-1", "私聊告警"); err != nil {
		t.Fatalf("SendDirect default c2c failed: %v", err)
	}
	if err := conn.SendDirect(context.Background(), "c2c:USER-PREFIX-2", "显式私聊"); err != nil {
		t.Fatalf("SendDirect c2c: failed: %v", err)
	}
	if err := conn.SendDirect(context.Background(), "group:GRP-9", "群通知"); err != nil {
		t.Fatalf("SendDirect group: failed: %v", err)
	}
	if err := conn.SendDirect(context.Background(), "channel:CH-8", "频道通知"); err != nil {
		t.Fatalf("SendDirect channel: failed: %v", err)
	}
	if len(api.c2cMessages) != 2 || len(api.groupMessages) != 1 || len(api.groupTargets) != 1 || api.groupTargets[0] != "GRP-9" {
		t.Fatalf("unexpected dispatch counts: c2c=%d group=%d targets=%v", len(api.c2cMessages), len(api.groupMessages), api.groupTargets)
	}

	// Secret values in underlying SDK errors must be redacted.
	errConn := &qqOfficialConnector{
		api: &failingQQDirectAPI{
			err: errors.New(`Post "https://api.sgroup.qq.com/v2/users/u1/messages?access_token=top-secret-token": Authorization: Bearer super-secret`),
		},
	}
	err := errConn.SendDirect(context.Background(), "u1", "alert")
	if err == nil {
		t.Fatal("expected SendDirect failure")
	}
	if strings.Contains(err.Error(), "top-secret-token") || strings.Contains(err.Error(), "super-secret") {
		t.Fatalf("SendDirect leaked secret in error: %v", err)
	}

	// Nil API cleanly returns readiness error.
	if err := (&qqOfficialConnector{}).SendDirect(context.Background(), "u1", "hi"); err == nil {
		t.Fatal("expected uninitialized connector SendDirect to fail")
	}
}

func TestQQOfficialNotificationRouterIntegration(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	api := &fakeQQOfficialAPI{}
	qqConn := &qqOfficialConnector{
		runtime:  rt,
		platform: mgmtPlatform{ID: "qq_official", Type: qqOfficialTransport},
		api:      api,
	}
	rt.platformManager.Store(&platformConnectorManager{
		connectors: map[string]platformConnector{"qq_official": qqConn},
	})

	channels := rt.platformMgr().ReadyNotificationChannels()
	if channels["qq_official"] != "qq_official" {
		t.Fatalf("expected qq_official in ReadyNotificationChannels, got %+v", channels)
	}

	res := rt.dispatchNotification(context.Background(), notifyMessage{
		Category:        "ops",
		Title:           "监控测试",
		Body:            "全部健康",
		OverrideChannel: "qq_official",
		OverrideTarget:  "group:OPS-GROUP-1",
	})
	if res.DeliveredCount != 1 || res.Channel != "qq_official" || len(api.groupTargets) != 1 || api.groupTargets[0] != "OPS-GROUP-1" {
		t.Fatalf("unexpected notify router QQ delivery: %+v targets=%v", res, api.groupTargets)
	}
}

func TestSanitizeQQPlainTextStripsNoisyMarkdownSearchLinksAndPreservesShortLinks(t *testing.T) {
	noisy := "给你两个按时间刷的 X 入口：[免费 API 额度](https://x.com/search?q=%28%22free%20credits%22%20OR%20%22%E5%85%8D%E8%B4%B9%E9%A2%9D%E5%BA%A6%22%29%20API%20since%3A2026-11-27&f=live) | [AI 会员试用](https://x.com/search?q=%28%22free%20trial%22%29)"
	got := sanitizeQQPlainText(noisy)
	if strings.Contains(got, "x.com/search") || strings.Contains(got, "%28") || strings.Contains(got, "](") {
		t.Fatalf("expected noisy encoded search URLs stripped, got %q", got)
	}
	if !strings.Contains(got, "免费 API 额度") || !strings.Contains(got, "AI 会员试用") {
		t.Fatalf("expected link labels preserved, got %q", got)
	}

	short := "官方文档看这里：[OpenRouter](https://openrouter.ai/docs)"
	gotShort := sanitizeQQPlainText(short)
	if strings.Contains(gotShort, "](") || !strings.Contains(gotShort, "OpenRouter（https://openrouter.ai/docs）") {
		t.Fatalf("expected short direct link formatted cleanly, got %q", gotShort)
	}

	code := "示例：\n```\n[keep](https://x.com/search?q=%28raw%29)\n```"
	gotCode := sanitizeQQPlainText(code)
	if !strings.Contains(gotCode, "[keep](https://x.com/search?q=%28raw%29)") {
		t.Fatalf("expected fenced code block untouched, got %q", gotCode)
	}
}

func TestQQWebhookOp13RejectsForagedJSONAndStaleTimestamp(t *testing.T) {
	t.Setenv("ERDAI_QQ_TEST_SECRET", "qq-webhook-test-secret")
	rt := newDormantRuntime(t)
	defer rt.Close()

	// Empty webhook_uuid must be refused on non-loopback bind hosts.
	if _, err := newQQOfficialWebhookConnector(rt, mgmtPlatform{
		ID: "qq-wh-nonloopback", Type: qqOfficialWebhookTransport,
		Settings:       map[string]any{"appid": "1024", "callback_server_host": "0.0.0.0"},
		CredentialRefs: map[string]any{"secret": "ERDAI_QQ_TEST_SECRET"},
	}); err == nil {
		t.Fatal("expected empty webhook_uuid on 0.0.0.0 to be rejected")
	}

	// Loopback bind host with empty webhook_uuid remains allowed for local testing.
	conn, err := newQQOfficialWebhookConnector(rt, mgmtPlatform{
		ID: "qq-wh-loopback", Type: qqOfficialWebhookTransport,
		Settings:       map[string]any{"appid": "1024", "callback_server_host": "127.0.0.1"},
		CredentialRefs: map[string]any{"secret": "ERDAI_QQ_TEST_SECRET"},
	})
	if err != nil {
		t.Fatalf("loopback webhook connector failed: %v", err)
	}
	conn.qq.api = &fakeQQOfficialAPI{}

	post := func(body []byte, ts, sig string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, conn.webhookPath(), bytes.NewReader(body))
		if ts != "" {
			req.Header.Set(qqWebhookTimestampHeader, ts)
		}
		if sig != "" {
			req.Header.Set(qqWebhookSignatureHeader, sig)
		}
		rec := httptest.NewRecorder()
		conn.handleWebhook(rec, req)
		return rec
	}

	nowTS := strconv.FormatInt(time.Now().Unix(), 10)
	staleTS := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)
	futureTS := strconv.FormatInt(time.Now().Add(10*time.Minute).Unix(), 10)

	// 1. Forged JSON event payload smuggled as plain_token must be rejected (prevents Ed25519 signing oracle).
	forgedJSON, _ := json.Marshal(map[string]any{
		"op": 13,
		"d": map[string]any{
			"event_ts":    nowTS,
			"plain_token": `{"op":0,"t":"C2C_MESSAGE_CREATE","d":{"id":"forged"}}`,
		},
	})
	if rec := post(forgedJSON, "", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected Op13 forged JSON plain_token rejected with 400, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Stale, future, and non-numeric timestamps on Op13 must be rejected.
	for _, badTS := range []string{staleTS, futureTS, "not-a-timestamp", ""} {
		badChallenge, _ := json.Marshal(map[string]any{
			"op": 13,
			"d":  map[string]any{"event_ts": badTS, "plain_token": "valid_token-123"},
		})
		if rec := post(badChallenge, "", ""); rec.Code != http.StatusBadRequest {
			t.Fatalf("expected Op13 bad event_ts=%q rejected with 400, got %d", badTS, rec.Code)
		}
	}

	// 3. Fresh timestamp + valid token succeeds with verifiable Ed25519 signature.
	validChallenge, _ := json.Marshal(map[string]any{
		"op": 13,
		"d":  map[string]any{"event_ts": nowTS, "plain_token": "valid_token-123"},
	})
	okRec := post(validChallenge, "", "")
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected valid Op13 challenge 200, got %d: %s", okRec.Code, okRec.Body.String())
	}
	var challengeResp map[string]string
	if err := json.Unmarshal(okRec.Body.Bytes(), &challengeResp); err != nil {
		t.Fatal(err)
	}
	privKey, _ := qqWebhookPrivateKey("qq-webhook-test-secret")
	sigBytes, decErr := hex.DecodeString(challengeResp["signature"])
	if decErr != nil || challengeResp["plain_token"] != "valid_token-123" ||
		!ed25519.Verify(privKey.Public().(ed25519.PublicKey), []byte(nowTS+"valid_token-123"), sigBytes) {
		t.Fatalf("unexpected Op13 response: %+v err=%v", challengeResp, decErr)
	}

	// 4. verifyQQWebhookSignature must reject stale timestamps even with a mathematically valid signature.
	evBody := []byte(`{"id":"evt-1","op":0,"t":"C2C_MESSAGE_CREATE","d":{"id":"m1","content":"hi","author":{"user_openid":"u1"}}}`)
	staleSig := hex.EncodeToString(ed25519.Sign(privKey, append([]byte(staleTS), evBody...)))
	if verifyQQWebhookSignature("qq-webhook-test-secret", staleTS, staleSig, evBody) {
		t.Fatal("expected verifyQQWebhookSignature to reject stale timestamp")
	}

	// 5. Op0 event with empty envelope.ID must be rejected with 400.
	emptyIDBody := []byte(`{"id":"","op":0,"t":"C2C_MESSAGE_CREATE","d":{"id":"m2","content":"hi","author":{"user_openid":"u1"}}}`)
	freshSig := hex.EncodeToString(ed25519.Sign(privKey, append([]byte(nowTS), emptyIDBody...)))
	if rec := post(emptyIDBody, nowTS, freshSig); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected Op0 empty envelope.ID rejected with 400, got %d", rec.Code)
	}

	// 6. ActiveQQOfficialConnector and ReadyNotificationChannels recognize webhook connector.
	mgr := &platformConnectorManager{
		connectors: map[string]platformConnector{"qq-wh-loopback": conn},
	}
	if qq, id := mgr.ActiveQQOfficialConnector(""); qq == nil || id != "qq-wh-loopback" {
		t.Fatalf("ActiveQQOfficialConnector failed for webhook connector: qq=%v id=%q", qq, id)
	}
	if ready := mgr.ReadyNotificationChannels(); ready["qq_official"] != "qq-wh-loopback" {
		t.Fatalf("ReadyNotificationChannels missing qq_official webhook: %+v", ready)
	}
}

func TestQQOfficialHealthConcurrentNoRace(t *testing.T) {
	conn := &qqOfficialConnector{
		platform: mgmtPlatform{ID: "qq-race", Type: qqOfficialTransport},
		health:   platformConnectorHealth{ID: "qq-race", Type: qqOfficialTransport, Status: "connected"},
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// Writers mutating health.Details and timestamp pointers concurrently.
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				select {
				case <-stop:
					return
				default:
				}
				conn.markGatewayActivity("HeartbeatAck")
				conn.markRawInbound("group")
				conn.markInboundError(errors.New("transient"))
				conn.markEvent("group", worker%2 == 0)
				conn.markDelivery()
				ready := &dto.WSReadyData{}
				ready.User.ID = "bot-1"
				ready.User.Username = "bot"
				conn.markReady(ready)
			}
		}(w)
	}

	// Readers calling Health() and JSON-marshaling (iterating Details map) concurrently.
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				h := conn.Health()
				if _, err := json.Marshal(h); err != nil {
					t.Errorf("marshal Health() failed: %v", err)
					return
				}
				if h.Details != nil {
					h.Details["caller_mutated"] = true
				}
			}
		}()
	}

	wg.Wait()
	close(stop)

	snap := conn.Health()
	if _, leaked := snap.Details["caller_mutated"]; leaked {
		t.Fatal("Health() returned shallow copy of Details map")
	}
}

func TestQQAttachmentKindFromNameMalformedURLNoPanic(t *testing.T) {
	for _, raw := range []string{"%zz", "http://a:bad/photo.jpg", "\x00bad.png", "http://[::1]:bad/clip.mp4"} {
		_ = qqAttachmentKindFromName(raw)
	}
	if got := qqAttachmentKindFromName("http://a:bad/photo.jpg"); got != "image" {
		t.Fatalf("fallback extension detection failed: got %q, want image", got)
	}
}
