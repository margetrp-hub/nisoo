// Nisoo Core — Author: ohlao

package main

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var identityQuestionPattern = regexp.MustCompile(`(?i)(?:你是谁|你叫什么(?:名字)?|介绍(?:一下)?(?:你自己)?|自我介绍(?:一下)?|你(?:到底)?(?:是|是不是)(?:ai|人工智能|机器人|模型|真人|人类|chatgpt|openai|claude|gemini|deepseek)|你(?:用|使用|接入|基于|跑的|底层是)(?:的)?(?:什么|哪个|哪种)?(?:ai|人工智能|大语言模型|语言模型|模型|系统|架构)?|(?:你(?:的)?)?(?:底层模型|模型架构|具体型号|底层细节)(?:是|是什么|叫什么)?|(?:什么|哪个|哪种)(?:ai|大语言模型|语言模型|模型)(?:在和我聊|在回复)?|who\s+are\s+you|what\s+are\s+you|what\s+model\s+are\s+you|are\s+you\s+(?:chatgpt|openai|claude|an?\s+ai))[啊呀呢嘛吗\s?？!！。]*$`)

var (
	selfInfraProbeTaskExcludePattern = regexp.MustCompile(`(?i)(?:帮我|帮忙|查一下|查查|看看|排查|报错|错误|日志|状态|重装|重启|配置|监控|告警|怎么部署|怎么搭|怎么配|如何部署|如何配置|我的服务器|那台服务器|这台服务器|公司服务器|线上服务器|生产服务器|测试服务器|代码|接口|bug)`)
	selfInfraProbePattern            = regexp.MustCompile(`(?i)^[\s，,。？！?!]*(?:那|话说|对了|问下|问一下)?[，,\s]*(?:你(?:到底|究竟|现在|平时|是不是)?(?:是)?(?:部署|跑|运行|托管|装|住|在)(?:在|于|到)?(?:哪台|哪个|什么)?(?:服务器|云端|云服务器|机房|容器|docker|vps|电脑|主机|本地|后台|哪台机器)(?:上|里|中)?(?:运行|跑|的)?|(?:你的|你)(?:服务器|主机|机房|节点|程序|本体)(?:在|放|部署在|跑在)(?:哪|哪里|哪儿|什么地方))[啊呀呢嘛吗么吧\s?？!！。~～]*$`)
)

func isSelfInfraProbeMessage(message string) bool {
	trimmed := strings.TrimSpace(stripMobileHistoryPrefix(message))
	if trimmed == "" || utf8.RuneCountInString(trimmed) > 40 {
		return false
	}
	if selfInfraProbeTaskExcludePattern.MatchString(trimmed) {
		return false
	}
	return selfInfraProbePattern.MatchString(trimmed)
}

type slimLoRAModeContextKey struct{}

func withSlimLoRAMode(ctx context.Context, slim bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, slimLoRAModeContextKey{}, slim)
}

func isSlimLoRAMode(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(slimLoRAModeContextKey{}).(bool)
	return v
}

func (a *AgentRuntime) recordRecentBadPhrase(personaID, phrase string) {
	if a == nil {
		return
	}
	pid := canonicalCardPersonaID(personaID)
	trimmed := strings.TrimSpace(phrase)
	if pid == "" || trimmed == "" {
		return
	}
	a.badPhrasesMu.Lock()
	defer a.badPhrasesMu.Unlock()
	if a.recentBadPhrases == nil {
		a.recentBadPhrases = map[string][]string{}
	}
	existing := a.recentBadPhrases[pid]
	for _, item := range existing {
		if item == trimmed {
			return
		}
	}
	existing = append(existing, trimmed)
	if len(existing) > 24 {
		existing = existing[len(existing)-24:]
	}
	a.recentBadPhrases[pid] = existing
}

func (a *AgentRuntime) matchesRecentBadPhrase(personaID, reply string) bool {
	if a == nil {
		return false
	}
	pid := canonicalCardPersonaID(personaID)
	trimmed := strings.TrimSpace(reply)
	if pid == "" || trimmed == "" {
		return false
	}
	a.badPhrasesMu.Lock()
	phrases := append([]string(nil), a.recentBadPhrases[pid]...)
	a.badPhrasesMu.Unlock()
	if len(phrases) == 0 {
		return false
	}
	prepared := prepareReplyForComparison(trimmed)
	for _, phrase := range phrases {
		if phrase != "" && (strings.Contains(trimmed, phrase) || prepared.nearDuplicateOf(phrase)) {
			return true
		}
	}
	return false
}

const naturalReplyGuardHeading = "\n\n## 本轮回复质量约束\n"

type naturalReplyScene string

const (
	naturalReplySceneSocial   naturalReplyScene = "social"
	naturalReplySceneEmotion  naturalReplyScene = "emotion"
	naturalReplySceneTask     naturalReplyScene = "task"
	naturalReplySceneQuestion naturalReplyScene = "question"
	naturalReplySceneIdentity naturalReplyScene = "identity"
	naturalReplySceneClarify  naturalReplyScene = "clarify"
)

var (
	ambiguousCorrectionMarkers = []string{"我说的是", "我刚才说的是", "你理解错了", "别猜", "不是这个意思", "我不是说"}
	naturalReplyTaskMarkers    = []string{"帮我", "帮忙", "查一下", "搜一下", "生成", "做一个", "弄一下", "部署", "修复", "发布", "请给我建议", "给点建议", "怎么办", "怎么处理", "帮我想想"}
	naturalReplyQuestionCues   = []string{"为什么", "怎么", "哪个", "是否", "能不能", "可不可以", "你觉得", "怎么看"}
	compactBudgetExcludeCues   = []string{
		"详细", "展开", "一步一步", "全过程", "推导", "证明", "列出", "完整说明",
		"长一点", "深入分析", "为什么", "写一篇", "文章", "报告", "方案", "教程", "代码", "脚本",
		"发生了什么", "怎么回事", "其他日期", "逐个", "完整",
	}
	replyConclusionMarkers  = []string{"答案", "所以", "因此", "结论", "结果", "总面积", "等于"}
	plainChatMarkupReplacer = strings.NewReplacer(
		"\\[", "", "\\]", "", "\\(", "", "\\)", "", "$$", "", "$", "",
		"**", "", "__", "", "`", "", "\\Rightarrow", "→", "\\times", "×", "\\cdot", "·",
	)
	plainChatBraceReplacer  = strings.NewReplacer("{", "", "}", "")
	hardProtocolLeakMarkers = []string{
		"任务id", "任务 id",
		"没有终端", "终端执行工具", "没有执行权限", "无法执行命令",
		"作为ai", "作为人工智能", "作为一名ai", "我是人工智能",
		"系统安全边界", "这个聊天窗口", "提供的 api", "提供的api",
		"绘图提示词：", "绘图提示词:", "生图提示词：", "生图提示词:",
		"正向提示词：", "反向提示词：", "image prompt:", "negative prompt:",
		"未通过校验", "安全构图", "不予出图", "图像资产", "空回执", "渲染链路", "物理连贯性",
	}
	mechanicalReplyMarkers = []string{
		"您好", "尊敬的用户", "很高兴为您", "感谢您的", "如有需要", "如有疑问",
		"请耐心等待", "正在为您", "已为您", "为您精简", "回复如下", "抱歉给您带来", "希望以上内容",
		"根据您的描述", "根据查询结果", "公开资料显示", "官方目前", "目前官方",
		"综合来看", "以下是详细",
		"执行工具", "无法直接执行",
		"目标机器", "把输出贴", "输出贴来", "输出发给我", "运行后把", "把结果贴",
		"我这里没有", "我这边无法执行",
		"请提供更多信息", "如果你需要我帮你", "如果有其他问题", "随时告诉我", "希望能帮到你",
		"修改系统环境", "让有权限的管理员", "我这边不执行", "我这里不执行", "这边不执行", "不执行这条", "高影响操作", "需要明确授权", "管理员在服务器上",
		"还是想问", "你是想问", "你是问这个", "你想了解哪", "需要我帮你", "需要我为您", "有需要随时", "有什么我可以帮", "如果你需要进一步", "我可以帮你整理", "请问你具体", "欢迎随时问我",
	}
	incompleteReplySuffixes = []string{"但是", "所以", "因为", "然后", "以及", "或者", "不过", "而且"}
	officialIdentityMarkers = []string{
		"默认配置", "系统设定", "处理图片", "查资料", "查询资料", "能帮你", "可以帮你", "我的能力", "功能包括", "职责",
		"不方便透露", "不便透露", "不方便报", "不能透露", "不便公开", "技术细节保密",
		"住在", "我的职业", "我今年",
		"我是真人", "我是现实中的人",
	}
)

func isAmbiguousOrCorrectionMessage(message string) bool {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return false
	}
	if trimmed == "不是" || strings.HasPrefix(trimmed, "不是，") || strings.HasPrefix(trimmed, "不是,") || strings.HasPrefix(trimmed, "不是啦") || strings.HasPrefix(trimmed, "不是啊") {
		return true
	}
	for _, marker := range ambiguousCorrectionMarkers {
		if strings.Contains(trimmed, marker) {
			return true
		}
	}
	if utf8.RuneCountInString(trimmed) > 8 {
		return false
	}
	lexical, symbols := 0, 0
	for _, r := range trimmed {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			lexical++
			continue
		}
		if unicode.IsSymbol(r) {
			symbols++
		}
	}
	return symbols > 0 && lexical <= 5
}

func naturalReplySceneFor(message string) naturalReplyScene {
	trimmed := strings.TrimSpace(message)
	if isAmbiguousOrCorrectionMessage(trimmed) {
		return naturalReplySceneClarify
	}
	if identityQuestionPattern.MatchString(trimmed) || isSelfInfraProbeMessage(trimmed) {
		return naturalReplySceneIdentity
	}
	// Explicit requests take precedence over an emotion marker or a question
	// mark: "能不能帮我部署" is still a task, while "你觉得哪个更好" is not.
	if containsAnyText(trimmed, naturalReplyTaskMarkers) {
		return naturalReplySceneTask
	}
	if strings.ContainsAny(trimmed, "？?") || containsAnyText(trimmed, naturalReplyQuestionCues) {
		return naturalReplySceneQuestion
	}
	// Reuse the social parser so quoted or negated words do not set the tone.
	if stableConversationEmotion(trimmed) != "" {
		return naturalReplySceneEmotion
	}
	return naturalReplySceneSocial
}

func (a *AgentRuntime) recentAssistantReplyTexts(ctx context.Context, conversation, personaID string, limit int) []string {
	if a.memory == nil || strings.TrimSpace(conversation) == "" {
		return nil
	}
	events, err := a.memory.RecentPersonaGroupEvents(ctx, conversation, personaID, max(limit*2, 6))
	if err != nil {
		return nil
	}
	result := make([]string, 0, limit)
	for index := len(events) - 1; index >= 0 && len(result) < limit; index-- {
		if events[index].Role != "assistant" {
			continue
		}
		if text := strings.TrimSpace(events[index].UntrustedText); text != "" {
			result = append(result, truncateRunes(text, 160))
		}
	}
	return result
}

func naturalReplyGuard(message string, recent []string) string {
	var guard strings.Builder
	guard.WriteString(naturalReplyGuardHeading)
	guard.WriteString("按当前角色设定及对话中已经使用的语言自然接话，不套用其他角色的口癖，也不用客服或说明书腔。\n")
	guard.WriteString("遇到玩笑刁难或夸张要求时，按角色性格俏皮糊弄或打趣接住；但对方认真求助或正当继续提要求时立刻配合，绝不自作主张硬拒。\n")
	if !compactReplyBudgetApplies(message, runtimeMessagePolicy{MaxReplyChars: 50, MaxReplySentences: 2}) {
		guard.WriteString("本轮需要展开时，通用短句建议不能删减本轮必要细节；只有对方自己叫简短时才缩短。\n")
	}
	switch naturalReplySceneFor(message) {
	case naturalReplySceneEmotion:
		guard.WriteString("这是情绪分享或倾诉：先顺着情绪接住感受，陪着聊两句就行；对方没讨主意就不要强塞方案，别反问推回去。\n")
	case naturalReplySceneTask:
		guard.WriteString("这是明确任务：干脆给结果或下一步，真缺关键条件再问一句；不要用玩笑拖慢办事。\n")
	case naturalReplySceneQuestion:
		guard.WriteString("这是观点或事实问题：先说结论或倾向，再补一两句实在理由；不要为了延长聊天连续反问。\n")
	case naturalReplySceneIdentity:
		guard.WriteString("这是身份追问：按当前角色设定与对话语言自然回答，不假装成角色设定之外的真实身份，也不编造现实隐私住址。\n")
	case naturalReplySceneClarify:
		guard.WriteString("这句话含义不明确或用户正在纠正你。优先依据用户原话和已知上下文，不要沿用自己上一轮的猜测，不要把符号、表情或谐音擅自解释成事实；确实无法确定时，只用当前角色口吻简短问清楚。保持当前角色的语言，不借用其他角色口癖。\n")
	default:
		guard.WriteString("这是普通闲聊或分享：像朋友接茬一样聊，不要求每次都提问，也不用硬逗笑。\n")
	}
	if len(recent) > 0 {
		guard.WriteString("近期发过的回复仅作避重参考（不得近似复用开头与句式）：\n")
		for _, text := range recent {
			guard.WriteString("- ")
			guard.WriteString(text)
			guard.WriteByte('\n')
		}
	}
	return guard.String()
}

func withNaturalReplyGuard(systemPrompt, message string, recent []string) string {
	return withNaturalReplyGuardForMode(systemPrompt, message, recent, TurnModeChitchat)
}

func withNaturalReplyGuardForMode(systemPrompt, message string, recent []string, mode TurnMode) string {
	if strings.Contains(systemPrompt, naturalReplyGuardHeading) {
		return systemPrompt
	}
	if mode == TurnModeWork {
		var guard strings.Builder
		guard.WriteString(naturalReplyGuardHeading)
		guard.WriteString("当前为干活模式：保留伙伴自然语气，但优先直接解决问题、调用可用工具或给出可执行步骤；允许完整展开与 Markdown 排版。\n")
		guard.WriteString("工具未接通或执行失败时如实说明原因，严禁以人设玩笑敷衍或让用户转找其他角色。\n")
		return systemPrompt + guard.String()
	}
	return systemPrompt + naturalReplyGuard(message, recent)
}

func (a *AgentRuntime) ensureNaturalChatReply(
	ctx context.Context,
	message, systemPrompt, text, apiBase string,
	models []string,
	modelIndex int,
	recent []string,
) string {
	return a.ensureNaturalChatReplyKey(ctx, message, systemPrompt, text, apiBase, a.modelAPIKey, models, modelIndex, recent)
}

func (a *AgentRuntime) ensureNaturalChatReplyKey(
	ctx context.Context,
	message, systemPrompt, text, apiBase, apiKey string,
	models []string,
	modelIndex int,
	recent []string,
	budget ...int,
) string {
	return a.ensureNaturalChatReplyWithProtocol(
		ctx, message, systemPrompt, text, apiBase, apiKey, "",
		models, modelIndex, recent, budget...,
	)
}

func (a *AgentRuntime) ensureNaturalChatReplyWithProtocol(
	ctx context.Context,
	message, systemPrompt, text, apiBase, apiKey, protocol string,
	models []string,
	modelIndex int,
	recent []string,
	budget ...int,
) string {
	return a.ensureNaturalChatReplyForPersona(
		ctx, "", message, systemPrompt, text, apiBase, apiKey, protocol,
		models, modelIndex, recent, budget...,
	)
}

func (a *AgentRuntime) ensureNaturalChatReplyForPersona(
	ctx context.Context,
	personaID, message, systemPrompt, text, apiBase, apiKey, protocol string,
	models []string,
	modelIndex int,
	recent []string,
	budget ...int,
) string {
	return a.ensureNaturalChatReplyForPersonaWithGuard(
		ctx, personaID, message, systemPrompt, text, apiBase, apiKey, protocol,
		models, modelIndex, recent, nil, budget...,
	)
}

func (a *AgentRuntime) ensureNaturalChatReplyForPersonaWithGuard(
	ctx context.Context,
	personaID, message, systemPrompt, text, apiBase, apiKey, protocol string,
	models []string,
	modelIndex int,
	recent []string,
	preGuard *patchSidecarClassification,
	budget ...int,
) string {
	maxChars, maxSentences := 0, 0
	if len(budget) > 0 {
		maxChars = budget[0]
	}
	if len(budget) > 1 {
		maxSentences = budget[1]
	}
	if isVoicePerformanceForContext(ctx, patchRunIDFromContext(ctx), message) {
		if maxChars > 0 && maxChars < 150 {
			maxChars = 150
		}
		if maxSentences > 0 && maxSentences < 5 {
			maxSentences = 5
		}
	}
	vendorLeak := replyLeaksUnderlyingVendor(message, text) ||
		replyLeaksWrongPersonaIdentity(personaID, text) ||
		replyBreaksPersonaImmersion(personaID, message, text)
	badPhraseHit := a != nil && a.matchesRecentBadPhrase(personaID, text)
	overBudget := replyExceedsBudget(text, maxChars, maxSentences)
	hardNeedsRewrite := vendorLeak || badPhraseHit || replyNeedsRewriteWithoutSoftMechanical(message, text, recent)
	needsStyleRewrite := hardNeedsRewrite
	guardReason := ""
	guardIdentityLeak := false
	guardUnbackedOOC := false
	guardOnline := false
	if isSlimLoRAMode(ctx) && !vendorLeak && !badPhraseHit && !hardReplyViolationWithoutSoftMechanical(message, text) {
		return text
	}
	if !needsStyleRewrite {
		guardStarted := time.Now()
		var (
			guard patchSidecarClassification
			ok    bool
		)
		if preGuard != nil {
			guard = *preGuard
			ok = true
		} else {
			guard, ok = a.evaluateHumanReplyGuardWithContext(ctx, humanGuardContextFromContext(ctx), text)
		}
		if ok {
			guardOnline = true
			if isHumanGuardIdentityLeakForMessage(message, guard) {
				needsStyleRewrite = true
				guardIdentityLeak = true
				guardReason = "AI身份泄露"
			} else if isHumanGuardSlop(guard) {
				needsStyleRewrite = true
				guardReason = "客服说教清单腔"
			} else if isHumanGuardUnbackedOrOOC(guard) {
				needsStyleRewrite = true
				guardUnbackedOOC = true
				guardReason = "空头承诺或人设出戏"
			}
			_ = a.recordRunStage(patchRunIDFromContext(ctx), "patch_guard", guardStarted, map[string]any{
				"label":       guard.Label,
				"confidence":  guard.Confidence,
				"triggered":   guardReason != "",
				"reason":      guardReason,
				"guardOnline": true,
			})
		} else if replyLooksMechanical(text) {
			needsStyleRewrite = true
		}
	}
	severeBudgetOverflow := overBudget && ((maxChars > 0 && runeCount(text) > maxChars*3/2) || (maxSentences > 0 && len(naturalReplyUnits(text)) > maxSentences+2))
	if !needsStyleRewrite && !severeBudgetOverflow {
		return text
	}
	rewriteLimit := 1500 * time.Millisecond
	if vendorLeak || guardIdentityLeak || guardUnbackedOOC || replyHasHardProtocolLeak(text) || (!guardOnline && replyLooksMechanical(text)) {
		rewriteLimit = 5000 * time.Millisecond
	} else if needsStyleRewrite || severeBudgetOverflow {
		rewriteLimit = 3000 * time.Millisecond
	}
	rewriteContext, cancel := context.WithTimeout(ctx, rewriteLimit)
	defer cancel()
	budgetInstruction := ""
	if maxChars > 0 {
		budgetInstruction = "\n尽量控制在聊天纯文本范围内"
		if maxSentences > 0 {
			budgetInstruction += "，大约" + itoa(maxSentences) + "句左右"
		}
		budgetInstruction += "，不超过" + itoa(maxChars) + "字，不用公式或 Markdown。"
	}
	rewriteInstruction := naturalReplyRewriteInstruction(message, text, recent, needsStyleRewrite, overBudget)
	if guardReason != "" {
		rewriteInstruction += "（外部质检拦截：" + guardReason + "，必须改成自然真人短口吻）"
	}
	if vendorLeak || guardIdentityLeak {
		rewriteInstruction += "严禁承认自己是AI、人工智能、机器人、虚拟伙伴或聊天角色，也绝不科普聊天服务部署在服务器或会话机器位置，直接按当前角色性格轻松调侃、嘴硬反呛或自然打岔带过。"
	}
	if guardUnbackedOOC {
		rewriteInstruction += "当前并未实际发出任何图片、视频或语音附件，严禁假装已经发图/传视频/录好发送，也严禁输出中英文绘图提示词、任务ID或渲染链路状态码，请直接按当前角色人设坦诚自然接话。"
	}
	payload := map[string]any{
		"messages": []map[string]any{
			{"role": "system", "content": withNaturalReplyGuard(systemPrompt, message, recent) +
				"\n" + rewriteInstruction + budgetInstruction},
			{"role": "user", "content": message},
			{"role": "assistant", "content": text},
			{"role": "user", "content": "把上面这句回复润色成群里真人朋友随口说的话，保留原意和语气，直接输出改完后的话。"},
		},
		"stream": false,
	}
	var completion chatCompletion
	var err error
	if strings.EqualFold(strings.TrimSpace(protocol), "google_gemini") {
		modelName := ""
		if len(models) > 0 {
			idx := modelIndex
			if idx < 0 || idx >= len(models) {
				idx = 0
			}
			modelName = strings.TrimSpace(models[idx])
		}
		completion, err = a.geminiGenerateContent(rewriteContext, apiBase, apiKey, modelName, payload)
	} else {
		completion, _, err = a.chatCompletionWithFallbackKey(
			rewriteContext, providerEndpointURL(protocol, apiBase, "/chat/completions"), apiKey, payload, models, modelIndex, 0,
		)
	}
	if err == nil && len(completion.Choices) > 0 {
		rewritten := strings.TrimSpace(completion.Choices[0].Message.Content)
		guardOK := true
		if guard, ok := a.evaluateHumanReplyGuardWithContext(ctx, humanGuardContextFromContext(ctx), rewritten); ok {
			if isHumanGuardIdentityLeakForMessage(message, guard) ||
				isHumanGuardUnbackedOrOOC(guard) ||
				(guard.Label == "robotic_service_slop" && guard.Confidence >= 0.75) {
				guardOK = false
			}
		}
		if rewritten != "" &&
			guardOK &&
			!replyLeaksUnderlyingVendor(message, rewritten) &&
			!replyLeaksWrongPersonaIdentity(personaID, rewritten) &&
			!replyBreaksPersonaImmersion(personaID, message, rewritten) &&
			!replyNeedsRewrite(message, rewritten, recent) &&
			!replyExceedsBudget(rewritten, maxChars, maxSentences) {
			return rewritten
		}
	}
	if vendorLeak || guardIdentityLeak {
		return personaIdentityFallback(personaID, recent)
	}
	if identityQuestionPattern.MatchString(strings.TrimSpace(message)) || (strings.TrimSpace(personaID) != "" && isSelfInfraProbeMessage(message)) {
		if strings.TrimSpace(personaID) != "" {
			return personaIdentityFallback(personaID, recent)
		}
		return identityReplyFallback(recent)
	}
	if overBudget {
		return compactReplyToBudget(text, maxChars, maxSentences)
	}
	return text
}

// naturalReplyRewriteInstruction keeps the repair pass surgical.  The second
// model call used to receive the same broad "像客服/不诚实/重复" instruction
// for every trigger, including a simple length cap.  That encouraged it to
// rewrite an already natural joke or emotional short reply into a polished,
// generic answer.  Tell it exactly what failed and preserve the user's tone.
func naturalReplyRewriteInstruction(message, reply string, recent []string, styleRewrite, overBudget bool) string {
	reasons := make([]string, 0, 5)
	vendorLeak := replyLeaksUnderlyingVendor(message, reply)
	if vendorLeak {
		reasons = append(reasons, "暴露底层模型厂商或切成英文自我介绍")
	}
	if identityQuestionPattern.MatchString(strings.TrimSpace(message)) && identityReplyNeedsRewrite(message, reply) {
		reasons = append(reasons, "身份回答不诚实或像能力介绍")
	}
	if replyLooksMechanical(reply) {
		reasons = append(reasons, "客服/公告腔（含“你是问 A 还是想问 B？”式二选一反问、工具免责或百科科普套话，须删掉并改为当前角色在群里用 1–2 句自然大白话接茬，允许挠头、调侃或自然结束）")
	}
	if replyLooksIncomplete(reply) {
		reasons = append(reasons, "句子未收完整")
	}
	if repeatedReplySkeleton(reply, recent) || anyNearDuplicateReply(reply, recent) {
		reasons = append(reasons, "与近期回复过于相似")
	}

	if !styleRewrite && overBudget {
		return "只做最小幅度的长度整理，保留原答复的事实、情绪、玩笑、称呼、口头语和留白；不要换成客服腔，不要重新解释，不要新增追问或总结。只输出最终答复，不解释修改过程。"
	}

	instruction := "只重写最终答复，不解释修改过程。保留原答复的事实、情绪、玩笑、称呼和说话人的关系感；只修复"
	if len(reasons) == 0 {
		instruction += "当前检测到的问题"
	} else {
		instruction += strings.Join(reasons, "、")
	}
	instruction += "。不要把短答扩成说明文，不要为了显得自然而补客服式开场、结尾、反问或总结。"
	if vendorLeak {
		instruction += "必须严格以当前角色的简体中文口吻简短重写，严禁出现 ChatGPT、OpenAI、Anthropic、Google、DeepSeek 等底层厂商名称或英文身份声明。"
	}
	switch naturalReplySceneFor(message) {
	case naturalReplySceneEmotion:
		instruction += "这是情绪分享：保留原来的情绪分量，先接住具体感受；对方没求办法时不要添加方案。"
	case naturalReplySceneTask:
		instruction += "这是明确任务：保留结果和必要细节，直接交代下一步；不要用玩笑冲淡任务。"
	case naturalReplySceneQuestion:
		instruction += "这是问题：保留真实倾向或结论，只补确实缺失的关键理由，不要连续追问。"
	case naturalReplySceneIdentity:
		instruction += "这是身份追问：按当前角色性格简短嘴硬、调侃或自然糊弄带过，绝不自称AI、AI伴侣、虚拟伙伴或机器人，也绝不科普聊天服务部署在服务器或会话机器位置，也别编造现实隐私住址。"
	default:
		instruction += "这是普通闲聊：允许一句话、留白、轻微吐槽或自然结束，不要求补齐成完整解释。"
	}
	return instruction
}

func anyNearDuplicateReply(reply string, recent []string) bool {
	if len(recent) == 0 {
		return false
	}
	prepared := prepareReplyForComparison(reply)
	if prepared.normalized == "" {
		return false
	}
	for _, previous := range recent {
		if prepared.nearDuplicateOf(previous) {
			return true
		}
	}
	return false
}

func hardReplyViolation(message, reply string) bool {
	return hardReplyViolationWithoutSoftMechanical(message, reply) || replyLooksMechanical(reply)
}

func hardReplyViolationWithoutSoftMechanical(message, reply string) bool {
	return replyLeaksUnderlyingVendor(message, reply) ||
		(identityQuestionPattern.MatchString(strings.TrimSpace(message)) && identityReplyNeedsRewrite(message, reply)) ||
		replyHasHardProtocolLeak(reply) || replyLooksIncomplete(reply) || repeatsSentenceWithinReply(reply)
}

func replyNeedsRewriteWithoutSoftMechanical(message, reply string, recent []string) bool {
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return false
	}
	if replyLeaksUnderlyingVendor(message, reply) {
		return true
	}
	if identityQuestionPattern.MatchString(strings.TrimSpace(message)) && identityReplyNeedsRewrite(message, reply) {
		return true
	}
	if replyHasHardProtocolLeak(reply) || replyLooksIncomplete(reply) || repeatsSentenceWithinReply(reply) {
		return true
	}
	if anyNearDuplicateReply(reply, recent) {
		return true
	}
	return repeatedReplySkeleton(reply, recent)
}

func replyNeedsRewrite(message, reply string, recent []string) bool {
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return false
	}
	if replyNeedsRewriteWithoutSoftMechanical(message, reply, recent) {
		return true
	}
	return replyLooksMechanical(reply)
}

func identityReplyNeedsRewrite(_ string, reply string) bool {
	// Technical identity answers may be given when they stay factual; the
	// mechanical/capability and fabricated-life markers are what require a
	// rewrite.
	return officialIdentityReply(reply)
}

// stallOpeners are the filler openings that read as a tic when they repeat:
// "行，……" "马上……" "再来……". A single use is natural; the same opener showing up
// again across the recent window is the skeleton-level repetition the group
// audit flagged, even when the full sentences are not near-duplicates. A stall
// opener only counts on an exact clause boundary ("行，" yes, "行程" no).
var stallOpeners = map[string]bool{
	"行": true, "好": true, "嗯": true, "哦": true, "得嘞": true, "好的": true,
	"行吧": true, "马上": true, "来了": true, "收到": true, "没问题": true,
	"安排": true, "再来": true, "重新来": true, "知道了": true, "明白": true,
}

// replySkeletonOpener returns the reply's first clause up to the first
// punctuation or whitespace, capped at four runes. The boolean reports whether
// that clause is exactly one of the stall openers.
func replySkeletonOpener(reply string) (string, bool) {
	runes := []rune(strings.TrimSpace(reply))
	opener := make([]rune, 0, 4)
	boundary := len(runes) == 0
	for index, character := range runes {
		if !unicode.IsLetter(character) && !unicode.IsNumber(character) {
			boundary = true
			break
		}
		opener = append(opener, character)
		if len(opener) >= 4 {
			boundary = index == len(runes)-1
			break
		}
	}
	if len(opener) == len(runes) {
		boundary = true
	}
	clause := string(opener)
	return clause, boundary && stallOpeners[clause]
}

func repeatedReplySkeleton(reply string, recent []string) bool {
	opener, _ := replySkeletonOpener(reply)
	if opener == "" {
		return false
	}
	repeats := 0
	for _, previous := range recent {
		previousOpener, _ := replySkeletonOpener(previous)
		if previousOpener != "" && previousOpener == opener {
			repeats++
		}
	}
	return repeats >= 2
}

func compactReplyBudgetApplies(message string, policy runtimeMessagePolicy) bool {
	if policy.MaxReplyChars <= 0 && policy.MaxReplySentences <= 0 {
		return false
	}
	if isVoicePerformanceRequest(message) {
		return false
	}
	socialState := explicitConversationSocialState(message)
	if socialState.Mode == "listen" && !socialState.Brief {
		return false
	}
	if stableConversationEmotion(message) != "" && !socialState.Brief &&
		(socialState.Mode == "" || socialState.Mode == "listen" || socialState.Mode == "discuss") {
		return false
	}
	switch inferNativeLane(message, false, false) {
	case "code", "tools", "search", "image", "video":
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(message))
	for _, marker := range compactBudgetExcludeCues {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	return true
}

func replyExceedsBudget(reply string, maxChars, maxSentences int) bool {
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return false
	}
	if maxChars > 0 && runeCount(reply) > maxChars {
		return true
	}
	return maxSentences > 0 && len(naturalReplyUnits(reply)) > maxSentences
}

var (
	latexTextPattern      = regexp.MustCompile(`\\text\{([^{}]*)\}`)
	latexBoxPattern       = regexp.MustCompile(`\\boxed\{([^{}]*)\}`)
	latexCommandPattern   = regexp.MustCompile(`\\[A-Za-z]+`)
	markdownPrefixPattern = regexp.MustCompile(`(?m)^\s*(?:#{1,6}\s*|[-*+]\s+|\d+[.)]\s+)`)
	replyWhitespace       = regexp.MustCompile(`\s+`)
)

func compactReplyToBudget(reply string, maxChars, maxSentences int) string {
	plain := plainChatReply(reply)
	if plain == "" || !replyExceedsBudget(plain, maxChars, maxSentences) {
		return plain
	}
	conclusionStart := -1
	for _, marker := range replyConclusionMarkers {
		if index := strings.LastIndex(plain, marker); index > conclusionStart {
			conclusionStart = index
		}
	}
	if conclusionStart >= 0 {
		conclusion := strings.TrimSpace(plain[conclusionStart:])
		if units := naturalReplyUnits(conclusion); len(units) > 0 {
			conclusion = strings.TrimSpace(units[0])
		}
		if !replyExceedsBudget(conclusion, maxChars, 1) {
			return conclusion
		}
	}
	units := naturalReplyUnits(plain)
	for index := len(units) - 1; index >= 0; index-- {
		unit := strings.TrimSpace(units[index])
		if containsAnyText(unit, replyConclusionMarkers) &&
			!replyExceedsBudget(unit, maxChars, 1) {
			return unit
		}
	}
	limitSentences := maxSentences
	if limitSentences <= 0 {
		limitSentences = 1
	}
	var selectedBuilder strings.Builder
	selectedRunes := 0
	selectedUnits := 0
	selectedIncomplete := false
	truncatedEarly := false
	pickedCount := 0
	for idx, unit := range units {
		if selectedUnits >= limitSentences && (selectedUnits == 0 || !selectedIncomplete) {
			truncatedEarly = true
			pickedCount = idx
			break
		}
		trimmedUnit := strings.TrimSpace(unit)
		unitRunes := utf8.RuneCountInString(trimmedUnit)
		if maxChars > 0 && selectedRunes+unitRunes > maxChars && (selectedUnits == 0 || !selectedIncomplete) {
			truncatedEarly = true
			pickedCount = idx
			break
		}
		selectedBuilder.WriteString(trimmedUnit)
		selectedRunes += unitRunes
		selectedUnits++
		selectedIncomplete = replyLooksIncomplete(selectedBuilder.String())
		pickedCount = idx + 1
	}
	if (truncatedEarly || pickedCount < len(units)) && selectedUnits > 0 && selectedIncomplete {
		for idx := pickedCount; idx < len(units); idx++ {
			selectedBuilder.WriteString(strings.TrimSpace(units[idx]))
			if !replyLooksIncomplete(selectedBuilder.String()) {
				break
			}
		}
	}
	if selected := selectedBuilder.String(); selected != "" {
		return selected
	}
	// A character cut can turn a correct answer into the dangling fragment
	// users were seeing in QQ. If the budget cannot fit a complete sentence,
	// keep complete sentences and let the caller deliver a slightly longer reply.
	if maxSentences > 0 && len(units) > 0 {
		limit := maxSentences
		if limit > len(units) {
			limit = len(units)
		}
		for limit < len(units) && replyLooksIncomplete(units[limit-1]) {
			limit++
		}
		return strings.TrimSpace(strings.Join(units[:limit], ""))
	}
	return plain
}

func plainChatReply(value string) string {
	value = latexTextPattern.ReplaceAllString(value, "$1")
	value = latexBoxPattern.ReplaceAllString(value, "$1")
	value = markdownPrefixPattern.ReplaceAllString(value, "")
	value = plainChatMarkupReplacer.Replace(value)
	value = latexCommandPattern.ReplaceAllString(value, "")
	value = plainChatBraceReplacer.Replace(value)
	return strings.TrimSpace(replyWhitespace.ReplaceAllString(value, " "))
}

// replyHasHardProtocolLeak matches deterministic internal prompt, tool-protocol,
// or explicit AI-identity leaks that should always be rewritten even when the
// trained erdai-human-guard-v1 classifier is online.
func replyHasHardProtocolLeak(reply string) bool {
	normalized := strings.ToLower(strings.TrimSpace(reply))
	for _, marker := range hardProtocolLeakMarkers {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func replyLooksMechanical(reply string) bool {
	if replyHasHardProtocolLeak(reply) {
		return true
	}
	normalized := strings.ToLower(strings.TrimSpace(reply))
	for _, marker := range mechanicalReplyMarkers {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

var (
	trailingDanglingEnglishTagRe = regexp.MustCompile(`[\p{Han}]\s+([a-z]{4,10})$`)
	leakedPromptHeadingRe        = regexp.MustCompile(`(?i)^\s*(?:绘图提示词|生图提示词|画面提示词|正向提示词|反向提示词|image\s*prompt|negative\s*prompt)\s*[:：]`)
	leakedEnglishTagWords        = map[string]bool{
		"prompt": true, "system": true, "assistant": true, "negative": true, "positive": true,
		"watermark": true, "undefined": true, "status": true, "stdout": true, "stderr": true,
		"traceback": true, "payload": true, "reasoning": true, "thinking": true, "tsund": true,
	}
)

func hasUnclosedTrailingBracket(text string) bool {
	return strings.Count(text, "(") > strings.Count(text, ")") ||
		strings.Count(text, "（") > strings.Count(text, "）") ||
		strings.Count(text, "[") > strings.Count(text, "]") ||
		strings.Count(text, "【") > strings.Count(text, "】")
}

func hasDanglingEnglishTagSuffix(text string) bool {
	matches := trailingDanglingEnglishTagRe.FindStringSubmatch(strings.TrimSpace(text))
	if len(matches) < 2 {
		return false
	}
	return leakedEnglishTagWords[strings.ToLower(matches[1])]
}

func sanitizeDanglingOrLeakedReply(_ string, text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	if leakedPromptHeadingRe.MatchString(trimmed) {
		return ""
	}
	for _, pair := range [4][2]string{{"(", ")"}, {"（", "）"}, {"[", "]"}, {"【", "】"}} {
		if strings.Count(trimmed, pair[0]) > strings.Count(trimmed, pair[1]) {
			if idx := strings.LastIndex(trimmed, pair[0]); idx >= 0 {
				prefix := strings.TrimSpace(trimmed[:idx])
				if utf8.RuneCountInString(prefix) <= 2 {
					return ""
				}
				trimmed = prefix
			}
		}
	}
	if cut := trailingDanglingEnglishTagRe.FindStringSubmatchIndex(trimmed); len(cut) >= 4 {
		tag := strings.ToLower(trimmed[cut[2]:cut[3]])
		if leakedEnglishTagWords[tag] {
			prefix := strings.TrimSpace(trimmed[:cut[2]])
			if utf8.RuneCountInString(prefix) <= 3 {
				return ""
			}
			trimmed = prefix
		}
	}
	return strings.TrimSpace(trimmed)
}

func replyLooksIncomplete(reply string) bool {
	trimmed := strings.TrimSpace(reply)
	if trimmed == "" {
		return false
	}
	if hasUnclosedTrailingBracket(trimmed) || hasDanglingEnglishTagSuffix(trimmed) || leakedPromptHeadingRe.MatchString(trimmed) {
		return true
	}
	last, _ := utf8.DecodeLastRuneInString(trimmed)
	if strings.ContainsRune("，,：:；;、", last) {
		return true
	}
	for _, suffix := range incompleteReplySuffixes {
		if strings.HasSuffix(trimmed, suffix) {
			return true
		}
	}
	return false
}

func repeatsSentenceWithinReply(reply string) bool {
	seen := map[string]struct{}{}
	for _, unit := range naturalReplyUnits(reply) {
		normalized := normalizeReplyForComparison(unit)
		if utf8.RuneCountInString(normalized) < 4 {
			continue
		}
		if _, exists := seen[normalized]; exists {
			return true
		}
		seen[normalized] = struct{}{}
	}
	return false
}

func officialIdentityReply(reply string) bool {
	normalized := strings.ToLower(strings.TrimSpace(reply))
	for _, marker := range officialIdentityMarkers {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

type preparedReplyComparison struct {
	normalized  string
	runeLen     int
	bigrams     map[[2]rune]int
	bigramTotal int
	hasBigrams  bool
}

func prepareReplyForComparison(value string) preparedReplyComparison {
	normalized := normalizeReplyForComparison(value)
	return preparedReplyComparison{
		normalized: normalized,
		runeLen:    utf8.RuneCountInString(normalized),
	}
}

func (p *preparedReplyComparison) ensureBigrams() {
	if p.hasBigrams {
		return
	}
	p.hasBigrams = true
	p.bigrams, p.bigramTotal = replyBigramCounts(p.normalized)
}

func (p *preparedReplyComparison) nearDuplicateOf(other string) bool {
	if p.normalized == "" {
		return false
	}
	right := normalizeReplyForComparison(other)
	if right == "" {
		return false
	}
	if p.normalized == right {
		return true
	}
	rightLen := utf8.RuneCountInString(right)
	shorter, longer, shorterLen := p.normalized, right, p.runeLen
	if rightLen < shorterLen {
		shorter, longer, shorterLen = right, p.normalized, rightLen
	}
	if shorterLen >= 10 && strings.Contains(longer, shorter) {
		return true
	}
	p.ensureBigrams()
	if p.bigramTotal == 0 {
		return false
	}
	rightPairs, rightTotal := replyBigramCounts(right)
	if rightTotal == 0 {
		return false
	}
	common := 0
	for pair, leftCount := range p.bigrams {
		if rightCount := rightPairs[pair]; rightCount > 0 {
			common += min(leftCount, rightCount)
		}
	}
	return float64(2*common)/float64(p.bigramTotal+rightTotal) >= 0.72
}

func nearDuplicateReply(left, right string) bool {
	prepared := prepareReplyForComparison(left)
	return prepared.nearDuplicateOf(right)
}

func normalizeReplyForComparison(value string) string {
	var result strings.Builder
	result.Grow(len(value))
	for _, character := range value {
		if unicode.IsLetter(character) || unicode.IsNumber(character) {
			result.WriteRune(unicode.ToLower(character))
		}
	}
	return result.String()
}

func replyBigramCounts(value string) (map[[2]rune]int, int) {
	var result map[[2]rune]int
	var prev rune
	hasPrev := false
	total := 0
	for _, r := range value {
		if hasPrev {
			if result == nil {
				result = make(map[[2]rune]int, max(len(value)/3, 8))
			}
			result[[2]rune{prev, r}]++
			total++
		}
		prev = r
		hasPrev = true
	}
	return result, total
}

func identityReplyFallback(recent []string) string {
	candidates := [3]string{
		"我是线上聊天的 AI，陪你聊得来就继续。",
		"我是虚拟聊天伙伴，不是现实中的人。",
		"叫我这个名字就行，我是陪你聊天的 AI。",
	}
	available := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if !anyNearDuplicateReply(candidate, recent) {
			available = append(available, candidate)
		}
	}
	if len(available) == 0 {
		return randomMessage(candidates[:])
	}
	return randomMessage(available)
}
