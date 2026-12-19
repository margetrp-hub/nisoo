package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReplyLooksMechanicalCatchesCustomerServiceChoices(t *testing.T) {
	roboticSamples := []string{
		"有呀，反代就是“反向代理”的简称，像 Nginx 替后面的服务接请求、转发流量。你是问这个词怎么用，还是想问反代怎么配？",
		"得通过聊天服务提供的 API 来接，Nginx 负责转发请求，不能直接拿这个聊天窗口当接口呀。",
		"如果你需要进一步了解如何配置，欢迎随时问我。",
	}
	for _, sample := range roboticSamples {
		if !replyLooksMechanical(sample) {
			t.Fatalf("expected mechanical customer-service cue detected: %q", sample)
		}
	}
	naturalSamples := []string{
		"哇你又丢这么硬核的词考我……反代我只听过是替后面服务传话的中间人，真要配去喊小助理呀~",
		"群聊天框可没法当 API 捅啊，Nginx 得找正经后台接口转发才行！",
	}
	for _, sample := range naturalSamples {
		if replyLooksMechanical(sample) {
			t.Fatalf("natural persona reply should not be flagged mechanical: %q", sample)
		}
	}
}

func TestFilterGroupCasualToolsAndChatTemperature(t *testing.T) {
	allTools := []map[string]any{
		{"type": "function", "function": map[string]any{"name": "grok_web_search"}},
		{"type": "function", "function": map[string]any{"name": "grok_generate_image"}},
		{"type": "function", "function": map[string]any{"name": "save_skill_file"}},
		{"type": "function", "function": map[string]any{"name": "manage_mcp_ecosystem"}},
		{"type": "function", "function": map[string]any{"name": "manage_scheduled_job"}},
		{"type": "function", "function": map[string]any{"name": "create_office_document"}},
	}

	casualGroup := filterGroupCasualTools("group", "你们在聊啥，哈哈我刚吃饱", allTools)
	if len(casualGroup) != 2 {
		t.Fatalf("expected 2 casual group tools left (search+image), got %d: %+v", len(casualGroup), casualGroup)
	}
	explicitGroup := filterGroupCasualTools("group", "帮我把刚才的流程存成 skill 技能", allTools)
	if len(explicitGroup) != 5 {
		t.Fatalf("expected heavy tools preserved when explicitly requested, got %d", len(explicitGroup))
	}
	privateTools := filterGroupCasualTools("private", "早安", allTools)
	if len(privateTools) != len(allTools) {
		t.Fatalf("private mode should retain all %d tools, got %d", len(allTools), len(privateTools))
	}

	if temp, ok := chatCompletionTemperature("你懂反代不", false, 0); !ok || temp != 0.75 {
		t.Fatalf("expected step-0 chat temperature 0.75, got (%v, %v)", temp, ok)
	}
	if temp, ok := chatCompletionTemperature("你懂反代不", false, 1); !ok || temp != 0.55 {
		t.Fatalf("expected post-tool chat temperature 0.55, got (%v, %v)", temp, ok)
	}
	for _, message := range []string{"㊗️?", "你是㊗️", "不是啦，我说的是另一个角色"} {
		if temp, ok := chatCompletionTemperature(message, false, 0); !ok || temp != 0.35 {
			t.Errorf("expected cautious temperature for %q, got (%v, %v)", message, temp, ok)
		}
	}
	if _, ok := chatCompletionTemperature("帮我写一段 Go 代码测试", false, 0); ok {
		t.Fatalf("code lane should not set chat temperature override")
	}

	srvAuto := runtimeMCPServer{ID: "ohlao-watch", ApprovalMode: "auto"}
	srvConfirm := runtimeMCPServer{ID: "context7-docs", Name: "Context7", ToolPrefix: "docs_", ApprovalMode: "confirm", AllowedTools: []string{"query-docs"}}
	if !groupCasualSkipsMCP("group", "今天吃什么呀", []runtimeMCPServer{srvAuto, srvConfirm}) {
		t.Fatalf("expected casual group chat to skip auto MCP discovery")
	}
	if groupCasualSkipsMCP("group", "查一下服务器容器健康状态", []runtimeMCPServer{srvAuto, srvConfirm}) {
		t.Fatalf("expected ops health query in group chat to retain MCP discovery")
	}
	if groupCasualSkipsMCP("group", "Use Context7 to check docs", []runtimeMCPServer{srvAuto, srvConfirm}) {
		t.Fatalf("expected explicit confirm MCP mention in group chat to retain MCP discovery")
	}
}

func TestDetectStickerEmotionCoversColloquialCues(t *testing.T) {
	cases := []struct {
		msg, reply, want string
	}{
		{"你是不是又算错了", "嘿嘿真被你绕进去啦", "love"},
		{"nginx 怎么配", "哎呀我挠头想半天没想明白", "shocked"},
		{"好困啊", "算了我也先歇会儿", "lazy"},
		{"就你这水平", "切，少来这套", "angry"},
		{"今天怎么样", "哈哈哈稳得很", "happy"},
	}
	for _, tc := range cases {
		if got := detectStickerEmotion(tc.msg, tc.reply); got != tc.want {
			t.Fatalf("detectStickerEmotion(%q, %q) = %q, want %q", tc.msg, tc.reply, got, tc.want)
		}
	}
}

func TestSeedIdolPersonaTuningV5SplitRoutingAndPacing(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, ep := range []struct{ id, model string }{
		{"grok-4.6-chat", "grok-4.6"},
		{"ohlao-gpt-6.1-sol", "gpt-6.1-sol"},
		{"ohlao-gpt-5.6-sol", "gpt-5.6-sol"},
	} {
		insertTestEndpoint(t, rt.configStore.db, ep.id, ep.model, []string{"chat"}, "llm", "")
	}
	personas := []struct{ id, name string }{
		{"doubao-ai", "豆包"},
		{"dafeiyu", "大肥鱼"},
		{"hajimi", "哈吉米"},
		{"cmei", "C妹"},
		{"gmei", "G妹"},
		{"xiaoman", "小满"},
	}
	for _, p := range personas {
		if _, err := rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO personas (id, namespace, name, description, personality, created_at, updated_at)
			 VALUES (?, 'default', ?, ?, 'idol', ?, ?)`,
			p.id, p.name, p.name+"设定", now, now,
		); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at)
			 VALUES (?, '{"chatEndpointId":"ohlao-gpt-6.1-sol","maxReplyChars":64,"maxReplySentences":3}', ?)`,
			p.id, now,
		); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rt.configStore.db.Exec(`UPDATE personas SET name = '小助理' WHERE id = 'doubao'`); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at)
		 VALUES ('doubao', '{"chatEndpointId":"ohlao-gpt-6.1-sol","maxReplyChars":64,"maxReplySentences":3}', ?)`,
		now,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO agent_instances (id, display_name, persona_id, policy_template_id, memory_namespace, overrides_json, enabled, created_at, updated_at)
		 VALUES ('doubao-qq', '豆包 QQ', 'doubao-ai', 'doubao-default', 'default', '{"expressionPrompt":"旧通用模板","visualPromptOverride":"旧视觉覆盖","maxReplyChars":64}', 1, ?, ?)`,
		now, now,
	); err != nil {
		t.Fatal(err)
	}

	tx, err := rt.configStore.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := seedCoreConfig(tx, nativeCoreSchemaVersion); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	checkChatEP := func(pid, wantEP string) {
		t.Helper()
		var raw string
		if err := rt.configStore.db.QueryRow(`SELECT profile_json FROM persona_runtime_profiles WHERE persona_id = ?`, pid).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed["chatEndpointId"] != wantEP || parsed["taskEndpointId"] != "ohlao-gpt-6.1-sol" || parsed["decisionEndpointId"] != "ohlao-gpt-5.6-sol" {
			t.Fatalf("%s profile routing unexpected: %+v", pid, parsed)
		}
	}
	checkChatEP("doubao", "grok-4.6-chat")
	checkChatEP("dafeiyu", "grok-4.6-chat")
	checkChatEP("hajimi", "grok-4.6-chat")
	checkChatEP("xiaoman", "ohlao-gpt-6.1-sol")
	checkChatEP("cmei", "ohlao-gpt-6.1-sol")
	checkChatEP("gmei", "ohlao-gpt-6.1-sol")

	var ov, qqPersona string
	if err := rt.configStore.db.QueryRow(`SELECT persona_id, overrides_json FROM agent_instances WHERE id = 'doubao-qq'`).Scan(&qqPersona, &ov); err != nil {
		t.Fatal(err)
	}
	if qqPersona != "doubao" {
		t.Fatalf("expected doubao-qq migrated to doubao, got %q", qqPersona)
	}
	if strings.Contains(ov, "expressionPrompt") || strings.Contains(ov, "visualPromptOverride") || !strings.Contains(ov, `"maxReplyChars":110`) {
		t.Fatalf("doubao-qq overrides not cleaned properly: %s", ov)
	}

	var msgPolRaw string
	if err := rt.configStore.db.QueryRow(`SELECT config_json FROM integration_settings WHERE id = 'message_policy'`).Scan(&msgPolRaw); err != nil {
		t.Fatal(err)
	}
	var msgPol map[string]any
	if err := json.Unmarshal([]byte(msgPolRaw), &msgPol); err != nil {
		t.Fatal(err)
	}
	if msgPol["segmentedReplyEnabled"] != true || msgPol["maxReplySegments"] != float64(2) {
		t.Fatalf("expected message_policy 2-segment pacing enabled, got %s", msgPolRaw)
	}

	for _, pid := range []string{"doubao", "dafeiyu", "hajimi", "cmei", "gmei", "xiaoman"} {
		for _, scene := range []string{"image_generation_timeout", "image-quality-soft"} {
			got := rt.personaFixedReply(context.Background(), runRecord{PersonaID: pid}, scene, []string{"FALLBACK"})
			if got == "" || got == "FALLBACK" {
				t.Fatalf("%s scene %s missed V5 fixed reply", pid, scene)
			}
		}
	}
	// Ensure runtime_chat humanizedMediaResultText softens quality warning for persona runs.
	soft := rt.humanizedMediaResultText(
		context.Background(), runRecord{PersonaID: "doubao"}, runtimeMessagePolicy{}, "image-completion",
		toolResult{UserMessage: "图片已生成，但质量核验仍未通过。", Attachments: []agentAttachment{{Kind: "image"}}},
	)
	if strings.Contains(soft, "质量核验仍未通过") {
		t.Fatalf("expected humanized soft image text instead of raw QA warning, got %q", soft)
	}
	// Keep test server unused import satisfied cleanly by checking temperature via real HTTP roundtrip on plain chat.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["temperature"] != 0.75 {
			t.Errorf("expected temperature=0.75 on chat payload, got %v", body["temperature"])
		}
		writeJSON(w, http.StatusOK, map[string]any{"choices": []any{map[string]any{
			"message": map[string]string{"role": "assistant", "content": "嘿嘿在呢~"},
		}}})
	}))
	defer srv.Close()
	rt.client = srv.Client()
	rep, err := rt.runAgentLoopWithTargets(
		context.Background(), runRecord{ConversationKind: "group", PersonaID: "doubao"},
		"今天天气真好", "自然接话",
		[]runtimeProviderTarget{{EndpointID: "ep", Model: "m", APIBase: srv.URL}},
		runtimeToolPolicy{Authority: "member"}, runtimeMessagePolicy{},
	)
	if err != nil || rep.Text != "嘿嘿在呢~" {
		t.Fatalf("unexpected chat roundtrip: %+v err=%v", rep, err)
	}
}
