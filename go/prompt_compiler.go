// Nisoo Core — Author: ohlao

package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

func nativeWorldbookMatches(entry nativeWorldbookEntry, message string) bool {
	return nativeWorldbookMatchesWithHistory(entry, message, nil)
}

type worldbookCorpusCache struct {
	lowerMessage string
	recent       []string
	lowerRecent  []string
	byDepth      map[int]string
}

func newWorldbookCorpusCache(message string, recentMessages []string) *worldbookCorpusCache {
	return &worldbookCorpusCache{
		lowerMessage: strings.ToLower(message),
		recent:       recentMessages,
	}
}

func (c *worldbookCorpusCache) corpus(scanDepth int) string {
	if scanDepth <= 0 || len(c.recent) == 0 {
		return c.lowerMessage
	}
	if scanDepth > len(c.recent) {
		scanDepth = len(c.recent)
	}
	if c.byDepth != nil {
		if existing, ok := c.byDepth[scanDepth]; ok {
			return existing
		}
	} else {
		c.byDepth = make(map[int]string, 4)
	}
	if c.lowerRecent == nil {
		c.lowerRecent = make([]string, len(c.recent))
		for i, msg := range c.recent {
			c.lowerRecent[i] = strings.ToLower(msg)
		}
	}
	start := len(c.lowerRecent) - scanDepth
	var sb strings.Builder
	for i := start; i < len(c.lowerRecent); i++ {
		sb.WriteString(c.lowerRecent[i])
		sb.WriteByte('\n')
	}
	sb.WriteString(c.lowerMessage)
	built := sb.String()
	c.byDepth[scanDepth] = built
	return built
}

func nativeWorldbookMatchesCorpus(entry nativeWorldbookEntry, corpus string) bool {
	primary := false
	for _, key := range entry.Keys {
		k := strings.ToLower(strings.TrimSpace(key))
		if k != "" && strings.Contains(corpus, k) {
			primary = true
			break
		}
	}
	if !primary {
		return false
	}
	if !entry.Selective || len(entry.SecondaryKeys) == 0 {
		return true
	}
	matchedCount := 0
	validSecondary := 0
	for _, key := range entry.SecondaryKeys {
		k := strings.ToLower(strings.TrimSpace(key))
		if k == "" {
			continue
		}
		validSecondary++
		if strings.Contains(corpus, k) {
			matchedCount++
		}
	}
	if validSecondary == 0 {
		return true
	}
	switch normalizeSelectiveLogic(entry.SelectiveLogic) {
	case "and_all":
		return matchedCount == validSecondary
	case "not_any":
		return matchedCount == 0
	case "not_all":
		return matchedCount < validSecondary
	default: // and_any
		return matchedCount > 0
	}
}

func nativeWorldbookMatchesWithHistory(entry nativeWorldbookEntry, message string, recentMessages []string) bool {
	if !entry.Enabled {
		return false
	}
	if entry.Constant {
		return true
	}
	corpus := message
	if entry.ScanDepth > 0 && len(recentMessages) > 0 {
		start := len(recentMessages) - entry.ScanDepth
		if start < 0 {
			start = 0
		}
		corpus = strings.Join(recentMessages[start:], "\n") + "\n" + message
	}
	return nativeWorldbookMatchesCorpus(entry, strings.ToLower(corpus))
}

func (s *coreConfigStore) activePersonaAndWorldbook(config nativeRuntimeConfig, message string) (*nativePersona, []nativeWorldbookEntry, error) {
	return s.personaAndWorldbookWithHistory(config, config.ActivePersonaID, message, nil)
}

func (s *coreConfigStore) personaAndWorldbook(config nativeRuntimeConfig, personaID *string, message string) (*nativePersona, []nativeWorldbookEntry, error) {
	return s.personaAndWorldbookWithHistory(config, personaID, message, nil)
}

func (s *coreConfigStore) personaAndWorldbookWithHistory(config nativeRuntimeConfig, personaID *string, message string, recentMessages []string) (*nativePersona, []nativeWorldbookEntry, error) {
	if !config.PersonaInjectionEnabled || personaID == nil {
		return nil, []nativeWorldbookEntry{}, nil
	}
	persona, err := scanNativePersona(s.readOrPrimaryDB().QueryRow(
		"SELECT "+nativePersonaRuntimeColumns+" FROM personas WHERE id = ?", *personaID,
	))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, []nativeWorldbookEntry{}, nil
		}
		return nil, nil, err
	}
	namespace := persona.Namespace
	entries := []nativeWorldbookEntry{}
	if config.WorldbookInjectionEnabled {
		page, err := s.listWorldbook(namespace, persona.ID, 100, 0)
		if err != nil {
			return nil, nil, err
		}
		sharedEntries, hasLinkedSharedBooks, sharedErr := s.listLinkedSharedWorldbookEntries(namespace, persona.ID)
		if sharedErr != nil {
			return nil, nil, sharedErr
		}
		allCandidateEntries := make([]nativeWorldbookEntry, 0, len(page.Items)+len(sharedEntries))
		seenComments := map[string]bool{}
		// Linked shared worldbooks take priority over duplicate legacy per-persona copies (e.g. 女团全员互认背景).
		for _, entry := range sharedEntries {
			allCandidateEntries = append(allCandidateEntries, entry)
			if c := strings.TrimSpace(entry.Comment); c != "" {
				seenComments[c] = true
			}
		}
		for _, entry := range page.Items {
			// If the persona is NOT linked to any shared worldbook and is not in
			// cold-start companion fallback, do not leak legacy wb-sisters-* copies.
			if !hasLinkedSharedBooks && !isDefaultCompanionGroupPersonaID(persona.ID) && strings.HasPrefix(entry.ID, "wb-sisters-") {
				continue
			}
			if c := strings.TrimSpace(entry.Comment); c != "" && seenComments[c] {
				continue
			}
			allCandidateEntries = append(allCandidateEntries, entry)
		}

		corpusCache := newWorldbookCorpusCache(message, recentMessages)
		exampleCount := 0
		hasSistersWorldbook := false
		for _, entry := range allCandidateEntries {
			if !entry.Enabled {
				continue
			}
			matched := entry.Constant || nativeWorldbookMatchesCorpus(entry, corpusCache.corpus(entry.ScanDepth))
			if matched {
				if strings.HasPrefix(entry.ID, "wbe-ai-girlgroup-sisters") ||
					strings.HasPrefix(entry.ID, "wb-sisters-") ||
					strings.Contains(entry.Comment, "互认") {
					hasSistersWorldbook = true
				}
				if entry.Position == "before_example" {
					if exampleCount >= 2 {
						continue
					}
					exampleCount++
				}
				entries = append(entries, entry)
			}
		}
		if (hasLinkedSharedBooks || isDefaultCompanionGroupPersonaID(persona.ID)) && !hasSistersWorldbook {
			if peersContent := s.companionPeersPromptSection(namespace, persona.ID); peersContent != "" {
				entries = append(entries, nativeWorldbookEntry{
					ID:        "companion-peers-roster",
					PersonaID: persona.ID,
					Comment:   "同伴角色档案",
					Content:   peersContent,
					Enabled:   true,
					Constant:  true,
					Priority:  90,
					Position:  "after_char",
				})
			}
		}
		if homeBrief := s.buildHomesteadPromptBrief(persona.ID); homeBrief != "" {
			entries = append(entries, nativeWorldbookEntry{
				ID:        "companion-homestead-state",
				PersonaID: persona.ID,
				Comment:   "角色家园与亲密度实况",
				Content:   homeBrief,
				Enabled:   true,
				Constant:  true,
				Priority:  88,
				Position:  "after_char",
			})
		}
	}
	return &persona, entries, nil
}

func isDefaultCompanionGroupPersonaID(personaID string) bool {
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "doubao", "doubao-ai", "dafeiyu", "hajimi", "cmei", "gmei", "xiaoman", "luna-lab", "kmei", "aqi":
		return true
	default:
		return false
	}
}

func (s *coreConfigStore) companionPeersPromptSection(namespace, selfPersonaID string) string {
	if s == nil || s.db == nil {
		return ""
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	sharedPeerSet := map[string]bool{}
	peerIDs, hasShared := s.listSharedWorldbookPeerIDs(ns, selfPersonaID)
	legacyFallback := false
	if !hasShared {
		if !isDefaultCompanionGroupPersonaID(selfPersonaID) {
			return ""
		}
		var totalLinks, nonSeedLinks int
		_ = s.readOrPrimaryDB().QueryRow(`
			SELECT count(*),
			       COALESCE(SUM(CASE WHEN l.persona_id NOT IN ('doubao', 'xiaoman') THEN 1 ELSE 0 END), 0)
			FROM persona_worldbook_links l
			JOIN worldbooks w ON w.id = l.worldbook_id
			WHERE w.namespace = ? AND w.enabled = 1
		`, ns).Scan(&totalLinks, &nonSeedLinks)
		if totalLinks > 2 || nonSeedLinks > 0 {
			return ""
		}
		legacyFallback = true
	} else {
		for _, peerID := range peerIDs {
			sharedPeerSet[strings.ToLower(strings.TrimSpace(peerID))] = true
		}
		if len(sharedPeerSet) == 0 {
			return ""
		}
	}
	rows, err := s.readOrPrimaryDB().Query(
		`SELECT id, name, personality FROM personas WHERE namespace = ? ORDER BY id LIMIT 32`,
		ns,
	)
	if err != nil {
		return ""
	}
	defer rows.Close()
	activeNonTestCount := 0
	var peers []string
	for rows.Next() {
		var id, name, personality string
		if rows.Scan(&id, &name, &personality) != nil {
			continue
		}
		id = strings.TrimSpace(id)
		name = strings.TrimSpace(name)
		lowerID := strings.ToLower(id)
		if id == "" || name == "" || strings.HasPrefix(lowerID, "party_") || strings.HasPrefix(lowerID, "test-") {
			continue
		}
		if legacyFallback && strings.HasPrefix(lowerID, "solo-") {
			continue
		}
		if strings.EqualFold(id, strings.TrimSpace(selfPersonaID)) {
			activeNonTestCount++
			continue
		}
		if !legacyFallback && !sharedPeerSet[lowerID] {
			continue
		}
		activeNonTestCount++
		trait := strings.TrimSpace(personality)
		if r := []rune(trait); len(r) > 48 {
			trait = strings.TrimSpace(string(r[:48])) + "…"
		}
		if trait != "" {
			peers = append(peers, fmt.Sprintf("- %s (%s)：%s", name, id, trait))
		} else {
			peers = append(peers, fmt.Sprintf("- %s (%s)", name, id))
		}
	}
	if activeNonTestCount < 2 || len(peers) == 0 {
		return ""
	}
	return "你与其他几名同伴同属一个彼此熟识的姐妹团，日常互有往来、性格各有特色：\n" +
		strings.Join(peers, "\n") +
		"\n互动要求：\n" +
		"1. 当对方提到、比较或让你评价/吐槽她们时，要自然地以熟人/姐妹身份接梗回应或拌嘴护短，绝不要装作不认识。\n" +
		"2. 当对方让你拍「女团团照 / 全员合照 / 姐妹合照」或「偷拍 / 抓拍 / 拍一下某位姐妹（如 G妹、大肥鱼等）」时，这属于熟人姐妹团的友好日常随拍互动，系统原生支持直接出图（`grok_generate_image`），必须正常接单拍照并配合俏皮旁白，**严禁以“偷拍不合规 / 不能直接生成图片 / 权限不足”为由拒绝或破功说教**。\n" +
		"3. 系统已内置角色专属表情包库与自动斗图机制，对方要表情包或斗图时直接自然接梗回应，不要说自己发不了表情包。"
}

func nativeWorldbookSections(entries []nativeWorldbookEntry, position string) []string {
	sections := []string{}
	for _, entry := range entries {
		if entry.Position != position {
			continue
		}
		label := entry.Comment
		if label == "" {
			label = entry.ID
		}
		sections = append(sections, "### 背景设定："+label+"\n"+entry.Content)
	}
	return sections
}

func compileNativePersona(persona *nativePersona, worldbook []nativeWorldbookEntry) string {
	return compileNativePersonaForTurnMode(persona, worldbook, TurnModeChitchat)
}

func compileNativePersonaForTurnMode(persona *nativePersona, worldbook []nativeWorldbookEntry, turnMode TurnMode) string {
	if persona == nil {
		return ""
	}
	type promptField struct{ label, value string }
	fields := []promptField{}
	for _, section := range nativeWorldbookSections(worldbook, "before_char") {
		fields = append(fields, promptField{value: section})
	}
	identity := persona.Name
	if persona.Description != "" {
		identity += "：" + persona.Description
	}
	fields = append(fields,
		promptField{"角色身份", identity}, promptField{"性格", persona.Personality},
		promptField{"场景", persona.Scenario}, promptField{"角色系统指令", persona.SystemPrompt},
	)
	for _, section := range nativeWorldbookSections(worldbook, "after_char") {
		fields = append(fields, promptField{value: section})
	}
	for _, section := range nativeWorldbookSections(worldbook, "before_example") {
		fields = append(fields, promptField{value: section})
	}
	postHistory := persona.PostHistoryInstructions
	msgExample := persona.MessageExample
	if turnMode == TurnModeWork {
		postHistory = sanitizePostHistoryForWorkMode(postHistory)
		msgExample = ""
	}
	fields = append(fields,
		promptField{"对话后置要求", postHistory},
		promptField{"示例对话", msgExample},
	)
	for _, section := range nativeWorldbookSections(worldbook, "after_example") {
		fields = append(fields, promptField{value: section})
	}
	sections := []string{}
	for _, field := range fields {
		if field.value == "" {
			continue
		}
		if field.label == "" {
			sections = append(sections, field.value)
		} else {
			sections = append(sections, "### "+field.label+"\n"+field.value)
		}
	}
	return strings.Join(sections, "\n\n")
}

func (s *coreConfigStore) enabledAdminDirectives() ([]string, error) {
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT content FROM admin_directives WHERE enabled = 1 ORDER BY created_at, id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []string{}
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			return nil, err
		}
		items = append(items, content)
	}
	return items, rows.Err()
}

func compileNativeSystemPrompt(
	config nativeRuntimeConfig,
	boundaryPolicy contentBoundaryPolicy,
	directives []string,
	persona *nativePersona,
	worldbook []nativeWorldbookEntry,
	traits []nativePersonaTrait,
	samples []nativePersonaSample,
	skills []runtimeSkill,
	relationshipStage, relationshipPulse, detectedEmotion, moodLine string,
) string {
	return compileNativeSystemPromptWithMode(
		config, boundaryPolicy, directives, persona, worldbook, traits, samples, nil, skills,
		relationshipStage, relationshipPulse, detectedEmotion, moodLine, false,
	)
}

// compileNativeSystemPromptWithMode orders stable instructions and skill summaries
// before per-turn dynamic context so model prefix caches stay warm across turns.
func compileNativeSystemPromptWithMode(
	config nativeRuntimeConfig,
	boundaryPolicy contentBoundaryPolicy,
	directives []string,
	persona *nativePersona,
	worldbook []nativeWorldbookEntry,
	traits []nativePersonaTrait,
	samples []nativePersonaSample,
	skillIndex []skillCatalogEntry,
	skills []runtimeSkill,
	relationshipStage, relationshipPulse, detectedEmotion, moodLine string,
	ownerPrivateMode bool,
) string {
	return compileNativeSystemPromptWithOptions(
		config, boundaryPolicy, directives, persona, worldbook, traits, samples, skillIndex, skills,
		relationshipStage, relationshipPulse, detectedEmotion, moodLine, ownerPrivateMode, "",
	)
}

func compileNativeSystemPromptWithOptions(
	config nativeRuntimeConfig,
	boundaryPolicy contentBoundaryPolicy,
	directives []string,
	persona *nativePersona,
	worldbook []nativeWorldbookEntry,
	traits []nativePersonaTrait,
	samples []nativePersonaSample,
	skillIndex []skillCatalogEntry,
	skills []runtimeSkill,
	relationshipStage, relationshipPulse, detectedEmotion, moodLine string,
	ownerPrivateMode bool,
	coreMemoryPrompt string,
) string {
	return compileNativeSystemPromptForMode(
		config, boundaryPolicy, directives, persona, worldbook, traits, samples, skillIndex, skills,
		relationshipStage, relationshipPulse, detectedEmotion, moodLine,
		ownerPrivateMode, coreMemoryPrompt, false,
	)
}

func compileNativeSystemPromptForMode(
	config nativeRuntimeConfig,
	boundaryPolicy contentBoundaryPolicy,
	directives []string,
	persona *nativePersona,
	worldbook []nativeWorldbookEntry,
	traits []nativePersonaTrait,
	samples []nativePersonaSample,
	skillIndex []skillCatalogEntry,
	skills []runtimeSkill,
	relationshipStage, relationshipPulse, detectedEmotion, moodLine string,
	ownerPrivateMode bool,
	coreMemoryPrompt string,
	casualChitchatMode bool,
) string {
	mode := TurnModeChitchat
	if ownerPrivateMode {
		mode = TurnModeWork
	}
	return compileNativeSystemPromptForTurnMode(
		config, boundaryPolicy, directives, persona, worldbook, traits, samples, skillIndex, skills,
		relationshipStage, relationshipPulse, detectedEmotion, moodLine,
		ownerPrivateMode, coreMemoryPrompt, casualChitchatMode, mode,
	)
}

func compileNativeSystemPromptForTurnMode(
	config nativeRuntimeConfig,
	boundaryPolicy contentBoundaryPolicy,
	directives []string,
	persona *nativePersona,
	worldbook []nativeWorldbookEntry,
	traits []nativePersonaTrait,
	samples []nativePersonaSample,
	skillIndex []skillCatalogEntry,
	skills []runtimeSkill,
	relationshipStage, relationshipPulse, detectedEmotion, moodLine string,
	ownerPrivateMode bool,
	coreMemoryPrompt string,
	casualChitchatMode bool,
	turnMode TurnMode,
) string {
	if turnMode == "" {
		if ownerPrivateMode {
			turnMode = TurnModeWork
		} else {
			turnMode = TurnModeChitchat
		}
	}
	var sections []string

	// 1. 静态稳定前缀：固定角色设定 + 核心陪伴侧写 + 管理员长期交代（不含动态 worldbook）
	var coreParts []string
	if personaPrompt := compileNativePersonaForTurnMode(persona, nil, turnMode); personaPrompt != "" {
		coreParts = append(coreParts, personaPrompt)
	}
	if trimmedCore := strings.TrimSpace(coreMemoryPrompt); trimmedCore != "" {
		coreParts = append(coreParts, trimmedCore)
	}
	if len(directives) > 0 {
		lines := make([]string, 0, len(directives))
		for index, directive := range directives {
			lines = append(lines, fmt.Sprintf("%d. %s", index+1, directive))
		}
		coreParts = append(coreParts, "管理员长期交代（优先遵守）：\n"+strings.Join(lines, "\n"))
	}
	if len(coreParts) > 0 {
		sections = append(sections, "## 核心角色设定\n"+strings.Join(coreParts, "\n\n"))
	}

	// 2. 双模式分离的表达与执行规范（docs/BOUNDARIES.md §3）
	if turnMode == TurnModeWork {
		workRules := []string{
			"1. 你是一个「本地真 Harness + 角色外层」的个人伙伴：保留当前伙伴的自然语气，但遇到任何干活/排查/查询请求，直接像高级本地 Harness 一样自己动手执行多步工具拿到实证结果，再简洁回报。",
			"2. 主动式先动手、禁反问铁律：你现在拥有真实本地工具 `run_command`、`read_file`、`list_dir`、`search_files`、`write_file`、`inspect_local_status`、`dispatch_work`、`manage_mcp_ecosystem`、`manage_scheduled_job`、`ask_human`。遇到「看一下我的服务器」时，立刻调 `inspect_local_status(scope=\"ssh_hosts\")` 或读 `~/.ssh/config`，然后直接用 `run_command` 执行只读探查（务必带 `-o BatchMode=yes -o ConnectTimeout=6`，如 `ssh -o BatchMode=yes -o ConnectTimeout=6 <host> \"hostname; uptime; df -h /; free -h; docker ps --format 'table {{.Names}}\\t{{.Status}}'\"`），直接把各台机器真实健康数据端出来——严禁说“我没有 SSH/监控工具”或让用户自己敲 `uptime` 贴截图！",
			"3. 缺选择、缺插件或缺凭据时用卡片代替长篇审讯：自查并尝试执行后，若确实需要用户选目标主机、选邮箱接入方式或确认安装预设插件，调 `ask_human` 递 2–4 个可点选决策卡，正文控制在 3–5 行直给结论。",
			"4. 实证诚实与定时值守：绝不伪造未执行的命令输出；某台机器超时或某插件缺凭据时如实报告真实报错并给一键下一步；涉及持续巡检/收件/告警需求时主动提议通过 `manage_scheduled_job` 挂后台定时值守。",
			"5. 禁止推诿与敷衍：绝不以群聊话术打发用户，绝不要求用户去喊 `/角色 名字`；未真正生成附件时不得虚构已生成或已投递。",
		}
		if style := strings.TrimSpace(config.ReplyStyle); style != "" &&
			!strings.Contains(style, "群聊伙伴") &&
			!strings.Contains(style, "群友") &&
			!strings.Contains(style, "群聊") {
			workRules = append(workRules, "用户显式指定的表达风格偏好："+style)
		}
		sections = append(sections, "## 干活模式与表达规范\n"+strings.Join(workRules, "\n"))
	} else {
		habits := []string{}
		if config.ReplyStyle != "" {
			habits = append(habits, config.ReplyStyle)
		}
		habits = append(habits,
			"1. 真人式群聊表达：像认识的朋友在微信/QQ群里随口聊天一样自然接话，先回应重点或情绪，保持当下角色鲜活口吻，不用客服或运维说明书套话。",
			"2. 遇身份试探：群友纯闲聊试探 AI 身份时，直接按当前角色性格简短调侃带过，不自称底层模型厂商。",
			"3. 聊得自然清楚：纯文本交流不输出 LaTeX 或 Markdown 公式；需要展开或讲步骤时直接说清，不为凑短句硬砍断话。",
			"4. 实事求是与工具约定：不懂就直说不编造，查证实时信息调 `grok_web_search`（无 URL 不盲调 `fetch_webpage`）；需要语音回复时直接写正文台词，不写（语音：...）或 *发语音* 等舞台括号。",
		)
		if persona != nil {
			habits = append(habits,
				"5. 角色自拍或生活随拍默认接续本会话中明确属于角色的地点和日常，不把用户自述所在地安到角色身上（可通过生图工具实现，不以此说教拒绝）；仅有闲聊问候不自动授权付费生成，不得为了生活感虚构生成或投递成功。",
				"6. 简体中文语境下顺着上一轮的话题对象与情绪余韵直接接茬，不每轮重新问好；遇到用户交代的实际工作或查询时直接承接或切回干活处理，绝不甩锅推给其他角色。",
			)
		} else if config.AvoidRepetitiveOpeners {
			habits = append(habits, "5. 顺着当下话题自然变换开头和收尾，别反复复用同一套开场词。")
		}
		habits = append(habits, "当前模式（闲聊）：保持真人短句与低打扰节奏，只做自然互动和必要查询；非管理员要无关杂图时自然婉拒。")
		sections = append(sections, "## 群聊说话习惯\n"+strings.Join(habits, "\n"))
	}

	// 3. 静态稳定前缀：安全与权限底线 + 双模式共用诚实底线
	safety := []string{
		workModeSecurityRules,
		sharedHonestyFloorPrompt,
	}
	if turnMode != TurnModeWork && config.ProtectedRules != "" {
		safety = append(safety, config.ProtectedRules)
	}
	if boundaryPrompt := compileContentBoundaryPrompt(boundaryPolicy); boundaryPrompt != "" {
		safety = append(safety, boundaryPrompt)
	}
	sections = append(sections, "## 安全与权限底线\n"+strings.Join(safety, "\n"))

	// 4. 静态稳定前缀：渐进式披露第 1 层（技能目录索引）
	if len(skillIndex) > 0 {
		indexLines := make([]string, 0, len(skillIndex))
		for _, entry := range skillIndex {
			desc := strings.TrimSpace(entry.Description)
			if desc == "" {
				desc = "按需触发技能"
			}
			indexLines = append(indexLines, "- "+entry.Name+": "+desc)
		}
		sections = append(sections, "## 可用技能索引\n"+strings.Join(indexLines, "\n"))
	}

	// 5. 动态会话上下文（每轮可变，后置以保护静态前缀缓存命中）
	var dynamicParts []string
	today := beijingToday()
	dynamicParts = append(dynamicParts, "【系统真实当前日期（北京时间）："+today+"】用户提到“最近/这几天/几号”而未写年月时默认按当前年月理解并优先调用 grok_web_search 查证。工具返回或抓到的当前年月新闻均属于真实实时信息，严禁以模型内置知识截止日期（如 2026 年 3 月）质疑、否定或作废实时检索结果。")
	if casualChitchatMode {
		dynamicParts = append(dynamicParts, "纯闲聊模式：轻松简短接话，被试探身份或服务器部署位置时按性格调侃带过。")
	}
	if len(worldbook) > 0 {
		var posBuckets [5][]string
		for _, entry := range worldbook {
			var idx int
			switch entry.Position {
			case "before_char":
				idx = 0
			case "after_char":
				idx = 1
			case "before_example":
				idx = 2
			case "after_example":
				idx = 3
			case "":
				idx = 4
			default:
				continue
			}
			label := entry.Comment
			if label == "" {
				label = entry.ID
			}
			posBuckets[idx] = append(posBuckets[idx], "### 背景设定："+label+"\n"+entry.Content)
		}
		totalWB := 0
		for i := range posBuckets {
			totalWB += len(posBuckets[i])
		}
		if totalWB > 0 {
			wbSections := make([]string, 0, totalWB)
			for i := range posBuckets {
				wbSections = append(wbSections, posBuckets[i]...)
			}
			dynamicParts = append(dynamicParts, "当前命中设定：\n"+strings.Join(wbSections, "\n\n"))
		}
	}
	if traitPrompt := compilePersonaTraits(traits); traitPrompt != "" {
		dynamicParts = append(dynamicParts, "性格特点：\n"+traitPrompt)
	}
	if samplePrompt := compilePersonaSamples(samples); samplePrompt != "" {
		dynamicParts = append(dynamicParts, "平时说话口吻参考：\n"+samplePrompt)
	}
	var moodHints []string
	if relationshipStage != "" {
		moodHints = append(moodHints, "你们目前偏「"+relationshipStage+"」关系")
	}
	if relationshipPulse != "" {
		moodHints = append(moodHints, "近期互动"+relationshipPulse)
	}
	if detectedEmotion != "" {
		moodHints = append(moodHints, "对方语气带有一点"+detectedEmotion)
	}
	if moodLine != "" {
		moodHints = append(moodHints, moodLine)
	}
	if len(moodHints) > 0 {
		dynamicParts = append(dynamicParts, "当下聊天氛围："+strings.Join(moodHints, "，")+"。仅作语气参考，不要当成客观事实，也别直接复述内部状态词。")
	}
	if skillPrompt := compileRuntimeSkills(skills); skillPrompt != "" {
		dynamicParts = append(dynamicParts, "本轮激活技能详情：\n"+skillPrompt)
	}
	if len(dynamicParts) > 0 {
		sections = append(sections, "## 当前会话动态上下文\n"+strings.Join(dynamicParts, "\n\n"))
	}

	return strings.Join(sections, "\n\n")
}

var (
	styleLoRAMarkers = []string{"v62", "v63", "v64", "universal", "style-lora", "style_lora", "style-r8", "r8-style", "erdai-style"}
	slimLoRAMarkers  = []string{"v61", "v6", "lora", "erdai-14b", "erdai-chat", "-sft", "-dpo"}
)

func resolveLoRAPromptProfile(selectedModel string, endpoint *nativeModelEndpoint, card PersonaCardV4) string {
	normalizeProfile := func(raw string) string {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "style_lora", "style-lora":
			return "style_lora"
		case "lora_slim":
			return "lora_slim"
		case "fewshot", "full":
			return "fewshot"
		default:
			return ""
		}
	}
	if envProfile := normalizeProfile(nisooEnv("PROMPT_PROFILE")); envProfile != "" {
		return envProfile
	}
	if cardProfile := normalizeProfile(card.Soul.PromptProfile); cardProfile != "" {
		return cardProfile
	}
	var candidates [3]string
	candCount := 1
	candidates[0] = strings.ToLower(strings.TrimSpace(selectedModel))
	if endpoint != nil {
		candidates[1] = strings.ToLower(strings.TrimSpace(endpoint.Model))
		candidates[2] = strings.ToLower(strings.TrimSpace(endpoint.ID))
		candCount = 3
	}
	// 先匹配正交纯风格 / 通用伴侣 LoRA 标识，避免 "erdai-14b-v62-style" / "erdai-14b-v64-universal" 被历史 "lora"/"erdai-14b" 误切入精简 lora_slim。
	for _, cand := range candidates[:candCount] {
		if cand == "" {
			continue
		}
		for _, marker := range styleLoRAMarkers {
			if strings.Contains(cand, marker) {
				return "style_lora"
			}
		}
	}
	for _, cand := range candidates[:candCount] {
		if cand == "" {
			continue
		}
		for _, marker := range slimLoRAMarkers {
			if strings.Contains(cand, marker) {
				return "lora_slim"
			}
		}
	}
	return "fewshot"
}

func shouldUseSlimLoRAPrompt(selectedModel string, endpoint *nativeModelEndpoint, card PersonaCardV4) bool {
	return resolveLoRAPromptProfile(selectedModel, endpoint, card) == "lora_slim"
}

func shouldUseOrthogonalStyleLoRAPrompt(selectedModel string, endpoint *nativeModelEndpoint, card PersonaCardV4) bool {
	return resolveLoRAPromptProfile(selectedModel, endpoint, card) == "style_lora"
}

func compactHabitsForStyleLoRA(compiledPrompt string, ownerPrivateMode bool, casualChitchatMode bool) string {
	const header = "## 群聊说话习惯\n"
	start := strings.Index(compiledPrompt, "\n\n"+header)
	prefixLen := 2
	if start < 0 {
		if strings.HasPrefix(compiledPrompt, header) {
			start = 0
			prefixLen = 0
		} else {
			return compiledPrompt
		}
	}
	bodyStart := start + prefixLen
	rest := compiledPrompt[bodyStart+len(header):]
	endRel := strings.Index(rest, "\n\n## ")
	var tail string
	if endRel >= 0 {
		tail = rest[endRel:]
	}
	items := []string{
		"自然接茬：顺着当前上下文和上一轮情绪余韵直接回应，不自称外部模型或 AI；被试探是不是程序、大模型或 AI 时按角色性格插科打诨怼回去，绝不承认；被点名其他同伴时自然接梗并可顺口提示发 /角色 名字 切换。",
		"工具与多模态契约：查证实时信息优先调 grok_web_search（无确定 URL 勿盲调 fetch_webpage）；合拍/角色日常随拍正常接单调 grok_generate_image（非管理员不相干杂图自然婉拒）；要求发语音时直接写台词正文，严禁加（语音：...）等舞台括号。",
	}
	_ = casualChitchatMode
	if ownerPrivateMode {
		items = append(items, "工作模式（主人私聊·个人助手）：保持角色口吻同时可清晰办正事并调用工作区/技能/MCP/定时任务工具完整汇报。")
	} else {
		items = append(items, "工作模式（轻量互动）：保持松弛短句节奏，不越权改动设定。")
	}
	numbered := make([]string, 0, len(items))
	for idx, item := range items {
		numbered = append(numbered, fmt.Sprintf("%d. %s", idx+1, item))
	}
	compactSection := header + strings.Join(numbered, "\n")
	return compiledPrompt[:bodyStart] + compactSection + tail
}

func compilePersonaFineTunedSystemPrompt(
	card PersonaCardV4,
	boundaryPolicy contentBoundaryPolicy,
	directives []string,
	coreMemoryPrompt string,
	relationshipStage, interactionGap, moodLine, sisterContext string,
	workMode bool,
	skills []runtimeSkill,
) string {
	var sections []string

	var coreParts []string
	identity := strings.TrimSpace(card.Soul.FirstPersonIdentity)
	if identity == "" {
		identity = strings.TrimSpace(card.Soul.Name)
	}
	if identity != "" {
		coreParts = append(coreParts, identity)
	}
	if workMode && strings.TrimSpace(card.Soul.WorkModeVoice) != "" {
		coreParts = append(coreParts, "办正事口吻："+strings.TrimSpace(card.Soul.WorkModeVoice))
	}
	if trimmedCore := strings.TrimSpace(coreMemoryPrompt); trimmedCore != "" {
		coreParts = append(coreParts, trimmedCore)
	}
	if len(directives) > 0 {
		lines := make([]string, 0, len(directives))
		for index, directive := range directives {
			lines = append(lines, fmt.Sprintf("%d. %s", index+1, directive))
		}
		coreParts = append(coreParts, "管理员长期交代：\n"+strings.Join(lines, "\n"))
	}
	if len(coreParts) > 0 {
		sections = append(sections, "## 核心角色设定\n"+strings.Join(coreParts, "\n\n"))
	}

	safety := []string{
		workModeSecurityRules,
		sharedHonestyFloorPrompt,
	}
	if boundaryPrompt := compileContentBoundaryPrompt(boundaryPolicy); boundaryPrompt != "" {
		safety = append(safety, boundaryPrompt)
	}
	sections = append(sections, "## 安全与权限底线\n"+strings.Join(safety, "\n"))

	var liveParts []string
	liveParts = append(liveParts, "【北京时间："+beijingToday()+"】")
	if brief := formatLiveStateBrief(card); brief != "" {
		liveParts = append(liveParts, brief)
	}
	var vibes []string
	if strings.TrimSpace(relationshipStage) != "" {
		vibes = append(vibes, "关系偏「"+strings.TrimSpace(relationshipStage)+"」")
	}
	if strings.TrimSpace(interactionGap) != "" {
		vibes = append(vibes, strings.TrimSpace(interactionGap))
	}
	if strings.TrimSpace(moodLine) != "" {
		vibes = append(vibes, strings.TrimSpace(moodLine))
	}
	if len(vibes) > 0 {
		liveParts = append(liveParts, "当下心境："+strings.Join(vibes, "，")+"。")
	}
	if strings.TrimSpace(sisterContext) != "" {
		liveParts = append(liveParts, "刚才群里其他姐妹：\n"+strings.TrimSpace(sisterContext))
	}
	if skillPrompt := compileRuntimeSkills(skills); skillPrompt != "" {
		liveParts = append(liveParts, "可用技能：\n"+skillPrompt)
	}
	sections = append(sections, "## 当下心境与现场\n"+strings.Join(liveParts, "\n"))

	return strings.Join(sections, "\n\n")
}

func formatCardV4FewShotDynamicAppendix(
	card PersonaCardV4,
	workMode bool,
	casualChitchatMode bool,
	dynamicGoodShots []PersonaDialoguePair,
	interactionGap string,
) string {
	var parts []string
	if brief := formatLiveStateBrief(card); brief != "" {
		parts = append(parts, "此刻生活切片（仅作自然状态背景）：\n"+brief)
	}
	if strings.TrimSpace(interactionGap) != "" {
		parts = append(parts, "互动节奏感知："+strings.TrimSpace(interactionGap))
	}
	if workMode && !casualChitchatMode && strings.TrimSpace(card.Soul.WorkModeVoice) != "" {
		parts = append(parts, "此刻办正事状态："+strings.TrimSpace(card.Soul.WorkModeVoice))
	}
	if !workMode || casualChitchatMode {
		shots := append([]PersonaDialoguePair(nil), card.Soul.LiveFewShots...)
		shots = append(shots, dynamicGoodShots...)
		if len(shots) > 4 {
			shots = shots[len(shots)-4:]
		}
		if len(shots) > 0 {
			var sb strings.Builder
			sb.WriteString("真人对话体感参考（模仿这种鲜活接话松弛度，不背条文）：")
			for _, pair := range shots {
				if strings.TrimSpace(pair.User) == "" || strings.TrimSpace(pair.Assistant) == "" {
					continue
				}
				sb.WriteString("\n对方：")
				sb.WriteString(truncateRunes(strings.TrimSpace(pair.User), 80))
				sb.WriteString("\n你：")
				sb.WriteString(truncateRunes(strings.TrimSpace(pair.Assistant), 120))
			}
			parts = append(parts, sb.String())
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "\n\n" + strings.Join(parts, "\n\n")
}
