package main

import (
	"testing"
	"time"
)

func TestExplicitWebSearchIntentCatchesNaturalChineseRequests(t *testing.T) {
	t.Parallel()
	for _, message := range []string{
		"豆包，帮我去找一下今天的AI新鲜事",
		"帮我查查这个人物的出处",
		"网上看看最近发生了什么",
		"看看最近网上的消息",
		"26 号像是 OpenAI 拿枪追着两个对手，28 号 Anthropic 也被卷进来，到了 30 号连 Gemini 就是这几个时间他们干了什么呀",
	} {
		if !explicitWebSearchIntent(message) {
			t.Fatalf("search intent not detected: %q", message)
		}
	}
	if inferNativeLane("帮我去找一下今天的AI新鲜事", false, false) != "search" {
		t.Fatal("natural search request did not enter search lane")
	}
}

func TestSearchIntentGateFiftyScenarios(t *testing.T) {
	t.Parallel()
	positive := []string{
		"帮我搜索一下今天的 AI 新闻", "查一下 Grok 4.5 最新价格", "网上看看这个项目", "帮我找官方文档",
		"今天的 AI 新鲜事", "最近发生了什么", "有没有新的 Codex 版本", "给我查这个人物出处",
		"帮我查目前的汇率", "找资料说明 MCP", "search latest xAI news", "look up the current release",
		"查一下这个人是谁？", "它的来源是什么？", "官网现在写了什么？", "价格是多少？", "目前谁是 CEO？",
		"什么时候发布的？", "哪家公司做的？", "最新版本是什么？", "请搜索项目许可证", "找一下今天的天气",
		"搜一下官方公告", "帮我去找论文原文", "网上看看最近更新",
	}
	negative := []string{
		"Edpuzzle 是教育科技平台", "这是一张猫猫表情包", "我今天有点累", "豆包在吗", "数据库",
		"资料挺多的", "新闻看得头疼", "最近很忙", "现在不想说话", "价格不重要", "官网设计不错",
		"来源写在页脚", "这是 Grok 4.5", "AI 真有意思", "帮我画一张图", "生成一个视频", "记住这句话",
		"总结这个附件", "给我做个 PPT", "/渠道", "你好", "哈哈哈哈", "这个人很眼熟", "我不知道是谁",
		"晚安",
	}
	if len(positive)+len(negative) != 50 {
		t.Fatalf("scenario count = %d", len(positive)+len(negative))
	}
	for _, message := range positive {
		if !explicitWebSearchIntent(message) {
			t.Errorf("positive intent missed: %q", message)
		}
	}
	for _, message := range negative {
		if explicitWebSearchIntent(message) {
			t.Errorf("negative intent searched: %q", message)
		}
	}
}

func TestSocialQuestionsStayInConversation(t *testing.T) {
	t.Parallel()
	for _, message := range []string{"你是谁", "你是谁呀？", "在吗", "你在干嘛?", "认识我吗",
		"正常人的智力是多少?", "@豆包 正常人的智力是多少？", "三角形内角和是多少？", "一年有多少天？", "李白是谁？", "太阳什么时候升起？"} {
		if explicitWebSearchIntent(message) {
			t.Fatalf("%q should not trigger web search", message)
		}
		if inferNativeLane(message, false, false) != "chat" {
			t.Fatalf("%q should remain chat lane", message)
		}
	}
}

func TestSearchIntentRejectsColloquialFalsePositives(t *testing.T) {
	t.Parallel()
	for _, msg := range []string{
		"你怎么回事",
		"你今天干了什么",
		"I love research",
		"reading newspaper every morning",
	} {
		if explicitWebSearchIntent(msg) {
			t.Fatalf("false positive search intent for %q", msg)
		}
	}
}

func TestSearchIntentStripsMobileHistoryPrefix(t *testing.T) {
	t.Parallel()
	positiveA := "（前面刚聊过：用户：看看最近网上的消息 | 我：刚才查实时消息没跑起来，别让我硬编新闻糊你。你想看 AI 科技、国际，还是国内？我可以按你选的方向再试着查。）\n26 号像是 OpenAI 拿枪追着两个对手，28 号 Anthropic 也被卷进来，到了 30 号连 Gemini 就是这几个时间他们干了什么呀"
	if !explicitWebSearchIntent(positiveA) {
		t.Fatalf("expected explicitWebSearchIntent=true after stripping mobile history prefix")
	}
	if lane := inferNativeLane(positiveA, false, false); lane != "search" {
		t.Fatalf("expected inferNativeLane=search, got %q", lane)
	}

	positiveB := "（前面刚聊过：用户：你在吗）\n看看最近网上的消息"
	if !explicitWebSearchIntent(positiveB) {
		t.Fatalf("expected explicitWebSearchIntent=true for positiveB")
	}

	negativeC := "（前面刚聊过：用户：帮我搜索今天新闻）\n晚安"
	if explicitWebSearchIntent(negativeC) {
		t.Fatalf("expected explicitWebSearchIntent=false when current message is 晚安")
	}
	if lane := inferNativeLane(negativeC, false, false); lane != "chat" {
		t.Fatalf("expected inferNativeLane=chat, got %q", lane)
	}
}

func TestPrepareRuntimePreservesWebSearchWhenExplicitIntentMissesSkillKeywords(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`DELETE FROM skills`); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO skills (id, name, description, instructions, enabled, activation_mode, triggers_json, attachment_kinds_json, required_tools_json, required_mcp_servers_json, allowed_authorities_json, persona_ids_json, priority, created_at, updated_at)
		VALUES
		('web-research', '联网检索', 'desc', 'inst', 1, 'any', '["搜索"]', '[]', '["grok_web_search"]', '[]', '["member","admin"]', '[]', 70, ?, ?),
		('natural-cn-dialogue', '中文自然对话', 'desc', 'inst', 1, 'always', '[]', '[]', '[]', '[]', '["member","admin"]', '[]', 50, ?, ?)
	`, now, now, now, now); err != nil {
		t.Fatal(err)
	}

	hasGrokSearch := func(msg string) bool {
		prepared, err := rt.configStore.prepareRuntime(corePreparePayload{
			Transport:        webchatTransport,
			ConversationKind: "private",
			IsAdmin:          true,
			Message:          msg,
		})
		if err != nil {
			t.Fatalf("prepareRuntime(%q) failed: %v", msg, err)
		}
		for _, tool := range prepared.ToolPolicy.Tools {
			if normalizeAdapterRef(tool.AdapterRef) == "grok_web_search" {
				return true
			}
		}
		return false
	}

	if !hasGrokSearch("看看最近网上的消息") {
		t.Fatalf("expected grok_web_search preserved for natural search message")
	}
	if !hasGrokSearch("（前面刚聊过：用户：看看最近网上的消息 | 我：刚才查实时消息没跑起来，别让我硬编新闻糊你。你想看 AI 科技、国际，还是国内？我可以按你选的方向再试着查。）\n26 号像是 OpenAI 拿枪追着两个对手，28 号 Anthropic 也被卷进来，到了 30 号连 Gemini 就是这几个时间他们干了什么呀") {
		t.Fatalf("expected grok_web_search preserved for multi-turn screenshot follow-up")
	}
	if hasGrokSearch("晚安") {
		t.Fatalf("expected grok_web_search omitted for plain goodnight message")
	}

	visionPrepared, visionErr := rt.configStore.prepareRuntime(corePreparePayload{
		Transport:        webchatTransport,
		ConversationKind: "group",
		HasImage:         true,
		Message:          "告诉我发生了什么",
	})
	if visionErr != nil {
		t.Fatalf("prepareRuntime(vision) failed: %v", visionErr)
	}
	foundVisionSearch := false
	for _, tool := range visionPrepared.ToolPolicy.Tools {
		if normalizeAdapterRef(tool.AdapterRef) == "grok_web_search" {
			foundVisionSearch = true
			break
		}
	}
	if !foundVisionSearch {
		t.Fatalf("expected grok_web_search preserved on vision lane")
	}
}

func TestKeywordLikeEscapesWildcards(t *testing.T) {
	store, err := openCoreConfigStore(t.TempDir() + "/like_escape.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	insertVectorTestDocument(t, store, "doc-percent", "折扣说明", "全场 100% 返现优惠")
	insertVectorTestDocument(t, store, "doc-plain", "普通说明", "全场 100 元优惠")
	insertVectorTestDocument(t, store, "doc-underscore", "配置键", "set max_retries=5")
	insertVectorTestDocument(t, store, "doc-other", "普通键", "set maxXretries=5")

	cond, args := buildKeywordLikeCondition([]string{"100%"}, "title", "content")
	if cond == "" || len(args) != 2 {
		t.Fatalf("buildKeywordLikeCondition(100%%) = %q, %v", cond, args)
	}
	rows, err := store.db.Query(`SELECT id FROM knowledge_documents WHERE namespace = 'default' AND `+cond, args...)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	if len(ids) != 1 || ids[0] != "doc-percent" {
		t.Fatalf("100%% LIKE query matched wrong rows (wildcard leaked): %v", ids)
	}

	cond2, args2 := buildKeywordLikeCondition([]string{"max_retries"}, "title", "content")
	rows2, err := store.db.Query(`SELECT id FROM knowledge_documents WHERE namespace = 'default' AND `+cond2, args2...)
	if err != nil {
		t.Fatal(err)
	}
	var ids2 []string
	for rows2.Next() {
		var id string
		if err := rows2.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids2 = append(ids2, id)
	}
	_ = rows2.Close()
	if len(ids2) != 1 || ids2[0] != "doc-underscore" {
		t.Fatalf("max_retries LIKE query matched wrong rows (underscore wildcard leaked): %v", ids2)
	}
}
