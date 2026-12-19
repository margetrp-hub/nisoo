package main

import (
	"context"
	"errors"
	"strings"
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
	rt.platformManager = &platformConnectorManager{
		connectors: map[string]platformConnector{"qq_official": qqConn},
	}

	channels := rt.platformManager.ReadyNotificationChannels()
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
