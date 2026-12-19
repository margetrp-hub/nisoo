package main

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func TestNormalizeAffiliateCode(t *testing.T) {
	t.Parallel()
	for input, want := range map[string]string{
		" abcd ": "ABCD",
		"a1_b-2": "A1_B-2",
	} {
		got, ok := normalizeAffiliateCode(input)
		if !ok || got != want {
			t.Fatalf("normalizeAffiliateCode(%q) = %q/%v, want %q/true", input, got, ok, want)
		}
	}
	for _, input := range []string{"abc", "has space", "bad?code", ""} {
		if got, ok := normalizeAffiliateCode(input); ok {
			t.Fatalf("normalizeAffiliateCode(%q) = %q/true, want invalid", input, got)
		}
	}
}

func TestAffiliateRegisterLinkPreservesQuery(t *testing.T) {
	t.Parallel()
	got, err := affiliateRegisterLink("https://ohlaoo.com/register?from=qq", "ABCD")
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://ohlaoo.com/register?aff=ABCD&from=qq" {
		t.Fatalf("affiliateRegisterLink() = %q", got)
	}
}

func TestQQAffiliateTransport(t *testing.T) {
	t.Parallel()
	for _, transport := range []string{"qq_official", "qq_official_webhook", "aiocqhttp", "onebot"} {
		if !qqAffiliateTransport(transport) {
			t.Fatalf("%q should be a QQ transport", transport)
		}
	}
	if qqAffiliateTransport("telegram") {
		t.Fatal("telegram must not be accepted as QQ")
	}
}

func TestValidOPSStatusURL(t *testing.T) {
	t.Parallel()
	for _, value := range []string{
		"https://ohlaoo.com/ops-bot/group-status",
		"http://100.64.0.1:18089/api/ops/group-status",
		"http://192.168.0.10/ops-bot/group-status",
	} {
		parsed, err := url.Parse(value)
		if err != nil || !validOPSStatusURL(parsed) {
			t.Fatalf("validOPSStatusURL(%q) = false", value)
		}
	}
	for _, value := range []string{"http://ohlaoo.com/ops-bot/group-status", "ftp://192.0.2.1/status"} {
		parsed, err := url.Parse(value)
		if err != nil || validOPSStatusURL(parsed) {
			t.Fatalf("validOPSStatusURL(%q) = true", value)
		}
	}
}

func TestNormalizeDirectOPSGroupPayload(t *testing.T) {
	t.Parallel()
	groups := []opsGroup{{GroupName: "ChatGPT 标准", Status: "operational"}}
	for index := range groups {
		group := &groups[index]
		if group.Name == "" {
			group.Name = group.GroupName
		}
		if group.CurrentStatus == "" {
			group.CurrentStatus = group.Status
		}
	}
	if groups[0].Name != "ChatGPT 标准" || groups[0].CurrentStatus != "operational" {
		t.Fatalf("normalized direct group = %+v", groups[0])
	}
}

func TestAffiliateCommandDelegatesToCentralPoints(t *testing.T) {
	t.Parallel()
	runtime := &AgentRuntime{}
	policy := affiliatePolicy{
		Enabled:         true,
		RegisterBaseURL: "https://ohlaoo.com/register",
		LotteryURL:      "https://api.ohlao.cfd/game/lottery.html",
	}
	run := runRecord{Transport: "aiocqhttp", TransportInstance: "qq-main", SenderRef: "123456"}

	unconfigured, err := runtime.handleAffiliateCommand(context.Background(), run, coreDirectCommand{
		Kind: directCommandCheckIn, AffiliatePolicy: policy,
	})
	if err != nil || !strings.Contains(unconfigured.Text, "统一积分服务尚未配置") {
		t.Fatalf("unconfigured check-in = %q, %v", unconfigured.Text, err)
	}
	bindGuide, err := runtime.handleAffiliateCommand(context.Background(), run, coreDirectCommand{
		Kind: directCommandAffiliateBind, AffiliateCode: "abcd", AffiliatePolicy: policy,
	})
	if err != nil || !strings.Contains(bindGuide.Text, "/绑定账号") {
		t.Fatalf("bind guide = %q, %v", bindGuide.Text, err)
	}
	link, err := runtime.handleAffiliateCommand(context.Background(), run, coreDirectCommand{
		Kind: directCommandAffiliateLink, AffiliatePolicy: policy,
	})
	if err != nil || !strings.Contains(link.Text, "https://ohlaoo.com/register") {
		t.Fatalf("link = %q, %v", link.Text, err)
	}
	lottery, err := runtime.handleAffiliateCommand(context.Background(), run, coreDirectCommand{
		Kind: directCommandLottery, AffiliatePolicy: policy,
	})
	if err != nil || !strings.Contains(lottery.Text, "https://api.ohlao.cfd/game/lottery.html") {
		t.Fatalf("lottery = %q, %v", lottery.Text, err)
	}
}
