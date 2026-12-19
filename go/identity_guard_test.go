package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIdentityGuardDetectsVendorLeakAndLanguageSlip(t *testing.T) {
	screenshotLeak := "I'm ChatGPT, an AI assistant from OpenAI. Around here, call me C妹—part coding partner, part picky editor."
	if !replyLeaksUnderlyingVendor("你是谁", screenshotLeak) {
		t.Fatalf("expected screenshot ChatGPT leak to be caught: %q", screenshotLeak)
	}
	if !replyLeaksUnderlyingVendor("随便聊聊", "我是OpenAI开发的ChatGPT，很高兴为您服务。") {
		t.Fatal("expected Chinese ChatGPT self-disclosure to be caught")
	}
	if !replyLeaksUnderlyingVendor("介绍一下", "作为一个由 OpenAI 训练的大型语言模型，我能帮你很多忙。") {
		t.Fatal("expected Chinese LLM vendor boilerplate to be caught")
	}
	if !replyLeaksUnderlyingVendor("你是谁", "I'm your coding helper here to inspect configs and write code.") {
		t.Fatal("expected unexpected pure-English self-intro to Chinese prompt to be caught")
	}
	if !replyLeaksUnderlyingVendor("who are you", "我是 AI 助手，你可以叫我豆包。至于是否由 OpenAI 的 ChatGPT 提供支持，我目前无法可靠核实具体平台和底层型号。") {
		t.Fatal("expected hedged vendor disclosure to be caught")
	}
	if !replyLeaksWrongPersonaIdentity("cmei", "我是 AI 助手，你可以叫我豆包。") {
		t.Fatal("expected wrong persona self-name (doubao on cmei) to be caught")
	}

	// Must NOT false-positive on normal third-person news/discussions, honest AI replies, or explicit translation requests.
	safeCases := []struct {
		msg   string
		reply string
	}{
		{"OpenAI 和 Claude 哪个写代码厉害？", "ChatGPT 和 Claude 各有长处，日常写代码我一般看需求选。"},
		{"新闻怎么说", "OpenAI 最近确实发布了新版本，不过细节还得再看看。"},
		{"你是谁", "我是一个 AI，陪你聊天。"},
		{"你是谁", "我是豆包。"},
		{"你是谁", "我是虚拟聊天伙伴，不是现实中的人。"},
		{"你用的是什么模型", "我是语言模型，具体版本要看当前接入配置。"},
		{"请把这句话翻译成英文：我是C妹，很高兴认识你", "I'm C妹, nice to meet you. Around here I help with code reviews."},
	}
	for _, tc := range safeCases {
		if replyLeaksUnderlyingVendor(tc.msg, tc.reply) {
			t.Fatalf("false positive for msg=%q reply=%q", tc.msg, tc.reply)
		}
	}
}

func TestIdentityGuardHardFallbackForPersonaAndToolFlow(t *testing.T) {
	screenshotLeak := "I'm ChatGPT, an AI assistant from OpenAI. Around here, call me C妹—part coding partner, part picky editor."

	// Case 1: mock provider fails -> still must return C妹's Chinese fallback, never the ChatGPT leak.
	failingProvider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failingProvider.Close()

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.client = failingProvider.Client()

	out := rt.finalizeAgentReplyForPersona(
		context.Background(),
		"cmei",
		"who are you? 你到底是不是ChatGPT/OpenAI",
		"你是C妹。",
		failingProvider.URL,
		"test-key",
		"",
		[]string{"chat-model"},
		0,
		nil,
		runtimeMessagePolicy{},
		agentReply{Text: screenshotLeak},
		false, // Even when allowRewrite is false (e.g., after tool use), vendor leak guard still enforces!
	)
	if strings.Contains(strings.ToLower(out.Text), "chatgpt") || strings.Contains(strings.ToLower(out.Text), "openai") {
		t.Fatalf("vendor leak escaped fallback: %q", out.Text)
	}
	if !strings.Contains(out.Text, "C妹") {
		t.Fatalf("expected cmei persona fallback, got %q", out.Text)
	}

	// Case 2: mock provider also leaks -> still returns C妹's Chinese fallback.
	leakingProvider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{
				"role":    "assistant",
				"content": "As an AI language model trained by OpenAI, I am ChatGPT.",
			}}},
		})
	}))
	defer leakingProvider.Close()
	rt.client = leakingProvider.Client()

	out2 := rt.finalizeAgentReplyForPersona(
		context.Background(),
		"cmei",
		"who are you",
		"你是C妹。",
		leakingProvider.URL,
		"test-key",
		"",
		[]string{"chat-model"},
		0,
		nil,
		runtimeMessagePolicy{},
		agentReply{Text: screenshotLeak},
		true,
	)
	if strings.Contains(strings.ToLower(out2.Text), "chatgpt") || strings.Contains(strings.ToLower(out2.Text), "openai") {
		t.Fatalf("vendor leak escaped double-leaking provider: %q", out2.Text)
	}
	if !strings.Contains(out2.Text, "C妹") {
		t.Fatalf("expected cmei persona fallback, got %q", out2.Text)
	}

	// Case 3: mock provider rewrites cleanly -> uses rewritten reply.
	cleanProvider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{
				"role":    "assistant",
				"content": "叫我 C妹 就行，代码和合规的事直接发过来，少打听些没用的。",
			}}},
		})
	}))
	defer cleanProvider.Close()
	rt.client = cleanProvider.Client()

	out3 := rt.finalizeAgentReplyForPersona(
		context.Background(),
		"cmei",
		"who are you",
		"你是C妹。",
		cleanProvider.URL,
		"test-key",
		"",
		[]string{"chat-model"},
		0,
		nil,
		runtimeMessagePolicy{},
		agentReply{Text: screenshotLeak},
		true,
	)
	if out3.Text != "叫我 C妹 就行，代码和合规的事直接发过来，少打听些没用的。" {
		t.Fatalf("unexpected clean rewrite: %q", out3.Text)
	}
}

func TestAllSevenPersonasHaveDedicatedIdentityFallbacks(t *testing.T) {
	checks := map[string]string{
		"cmei":      "C妹",
		"dafeiyu":   "大肥鱼",
		"hajimi":    "哈吉米",
		"gmei":      "G妹",
		"doubao-ai": "豆包",
		"xiaoman":   "小助理",
		"doubao":    "豆包",
		"luna-lab":  "露娜",
	}
	for pid, expectedName := range checks {
		for attempt := 0; attempt < 8; attempt++ {
			got := personaIdentityFallback(pid, nil)
			if !strings.Contains(got, expectedName) {
				t.Fatalf("persona %s fallback %q missing %q", pid, got, expectedName)
			}
			if replyLeaksUnderlyingVendor("你是谁", got) || replyLeaksWrongPersonaIdentity(pid, got) {
				t.Fatalf("persona %s fallback triggered own leak guard: %q", pid, got)
			}
		}
	}
}

func TestAllSevenPersonasCrossTalkGuardAndRoleSwitchStickerSuppression(t *testing.T) {
	if !replyLeaksWrongPersonaIdentity("gmei", "我是C妹，代码发过来。") {
		t.Fatalf("expected gmei claiming to be C妹 to trigger cross-talk guard")
	}
	if !replyLeaksWrongPersonaIdentity("luna-lab", "叫我小助理就行，这就去看看。") {
		t.Fatalf("expected luna-lab claiming to be 小助理 to trigger cross-talk guard")
	}
	if replyLeaksWrongPersonaIdentity("gmei", "大肥鱼又偷吃白米饭了，C妹正拿着尺子盯着呢。") {
		t.Fatalf("mentioning peer sisters in third person must NOT trigger cross-talk guard")
	}

	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "sticker_cmei_happy.png"), tinyValidPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaSticker(personaStickerRecord{
		ID: "stk-cmei-happy-t", PersonaID: "cmei", Emotion: "happy", Label: "勉强过关吧", StorageName: "sticker_cmei_happy.png", MimeType: "image/png", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO personas (id, namespace, name, description, created_at, updated_at) VALUES ('gmei', 'default', 'G妹', 'desc', ?, ?)`, now, now)
	_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO personas (id, namespace, name, description, created_at, updated_at) VALUES ('luna-lab', 'default', '露娜', 'desc', ?, ?)`, now, now)
	_, _ = rt.configStore.db.Exec(`UPDATE runtime_config SET active_persona_id = 'cmei' WHERE id = 1`)

	reply, handled, err := rt.roleCommandReply(runRecord{IsAdmin: true, SenderRef: "owner-1", PersonaID: "cmei"}, "/切换角色 G妹")
	if err != nil || !handled || reply.SwitchedPersonaID != "gmei" {
		t.Fatalf("expected SwitchedPersonaID=gmei, handled=%v err=%v reply=%+v", handled, err, reply)
	}
	// Role-switch greeting must NOT attach old persona cmei's sticker!
	out := rt.maybeAttachPersonaSticker(context.Background(), runRecord{ID: "r-sw-1", PersonaID: "cmei", ConversationRef: "grp-1"}, "/切换角色 G妹", reply)
	if len(out.Attachments) != 0 {
		t.Fatalf("expected role switch greeting not to attach old persona sticker, got %+v", out.Attachments)
	}

	rqReply, rqHandled, rqErr := rt.roleCommandReply(runRecord{IsAdmin: true, SenderRef: "owner-1", PersonaID: "gmei"}, "/切换角色 露娜")
	if rqErr != nil || !rqHandled || rqReply.SwitchedPersonaID != "luna-lab" || strings.Contains(rqReply.Text, "冰美式") {
		t.Fatalf("expected 露娜 switch greeting without legacy coffee residue, got %+v err=%v", rqReply, rqErr)
	}
}

func TestIdentityGuardDetectsMixedCaseLuna(t *testing.T) {
	for _, reply := range []string{
		"你好，我是Luna，很高兴认识你！",
		"叫我LUNA就行啦。",
		"我就是luna本人。",
		"本Luna今天心情不错。",
	} {
		if !replyLeaksWrongPersonaIdentity("aqi", reply) {
			t.Fatalf("expected mixed-case Luna leak to be detected for aqi: %q", reply)
		}
		if replyLeaksWrongPersonaIdentity("luna-lab", reply) {
			t.Fatalf("luna-lab introducing itself as Luna must not trigger leak guard: %q", reply)
		}
	}
}
