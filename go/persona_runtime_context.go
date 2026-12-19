package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type runtimeMemoryPolicy struct {
	Enabled                   bool `json:"enabled"`
	AutoCapture               bool `json:"autoCapture"`
	RetrievalLimit            int  `json:"retrievalLimit"`
	MaxMemoriesPerScope       int  `json:"maxMemoriesPerScope"`
	AllowGroupSharedMemory    bool `json:"allowGroupSharedMemory"`
	SemanticRecallEnabled     bool `json:"semanticRecallEnabled"`
	RelationshipPulseEnabled  bool `json:"relationshipPulseEnabled"`
	OutputFeedbackEnabled     bool `json:"outputFeedbackEnabled"`
	MemoryResonanceEnabled    bool `json:"memoryResonanceEnabled"`
	CircadianAwarenessEnabled bool `json:"circadianAwarenessEnabled"`
	LongingEnabled            bool `json:"longingEnabled"`
	DreamMemoryIsolation      bool `json:"dreamMemoryIsolation"`
	PulseMinInteractions      int  `json:"pulseMinInteractions"`
	RhythmWindowEvents        int  `json:"rhythmWindowEvents"`
	TimezoneOffsetMinutes     int  `json:"timezoneOffsetMinutes"`
}

type runtimeCompanionContextPolicy struct {
	Enabled                  bool   `json:"enabled"`
	EnableModelRouting       bool   `json:"enableModelRouting"`
	ChatModel                string `json:"chatModel"`
	TaskModel                string `json:"taskModel"`
	ComplexMessageChars      int    `json:"complexMessageChars"`
	CollectTopicState        bool   `json:"collectTopicState"`
	ContextMessagesPerPrompt int    `json:"contextMessagesPerPrompt"`
	ContextTokenBudget       int    `json:"contextTokenBudget"`
	SummaryIntervalMessages  int    `json:"summaryIntervalMessages"`
	SummaryWindowMessages    int    `json:"summaryWindowMessages"`
	TopicTtlHours            int    `json:"topicTtlHours"`
	MaxMessagesPerGroup      int    `json:"maxMessagesPerGroup"`
	MessageRetentionHours    int    `json:"messageRetentionHours"`
	ColdRecallEnabled        bool   `json:"coldRecallEnabled"`
	ColdRecallScanMessages   int    `json:"coldRecallScanMessages"`
	ColdRecallMaxMessages    int    `json:"coldRecallMaxMessages"`
}

type conversationTurn struct {
	Role    string
	Content string
}

type personaRuntimeContext struct {
	RelationshipStage        string
	RelationshipPulse        string
	PeerImpressionHint       string
	InteractionGapHint       string
	SisterGroupContext       string
	DetectedEmotion          string
	BotMood                  string
	RecentMessages           []string
	ConversationTurns        []conversationTurn
	ConversationTurnEventIDs map[string]struct{}
}

var stableMemoryPatterns = []struct {
	expression *regexp.Regexp
	kind       string
	importance float64
}{
	{regexp.MustCompile(`(?:^|[，。！？\s])我(?:很|比较|最)?喜欢([^，。！？\n]{1,40})`), "preference", 0.75},
	{regexp.MustCompile(`(?:^|[，。！？\s])我不喜欢([^，。！？\n]{1,40})`), "preference", 0.75},
	{regexp.MustCompile(`(?:^|[，。！？\s])我(?:现在|已经)?不再喜欢([^，。！？\n]{1,40})`), "preference", 0.75},
	{regexp.MustCompile(`(?:^|[，。！？\s])我(?:平时|一般|通常)喝([^，。！？\n]{1,30})`), "preference", 0.72},
	{regexp.MustCompile(`(?:^|[，。！？\s])我(?:平时|一般|通常)用([^，。！？\n]{1,30})`), "preference", 0.72},
	{regexp.MustCompile(`(?:^|[，。！？\s])我习惯([^，。！？\n]{1,40})`), "habit", 0.72},
	{regexp.MustCompile(`(?:^|[，。！？\s])我最近在做([^，。！？\n]{1,50})`), "project", 0.68},
	{regexp.MustCompile(`(?:^|[，。！？\s])我叫([^，。！？\n]{1,20})`), "address", 0.9},
	{regexp.MustCompile(`(?:以后|下次)(?:你)?(?:就|请)?叫我([^，。！？\n]{1,20})`), "address", 0.9},
	{regexp.MustCompile(`(?:^|[，。！？\s])我是([^，。！？\n]{1,30})`), "identity", 0.65},
}

func (a *AgentRuntime) memoryPolicy(ctx context.Context) runtimeMemoryPolicy {
	policy := runtimeMemoryPolicy{
		Enabled: true, AutoCapture: true, RetrievalLimit: 12, MaxMemoriesPerScope: 5000,
		RelationshipPulseEnabled: true, OutputFeedbackEnabled: true,
		MemoryResonanceEnabled: true, CircadianAwarenessEnabled: true,
		LongingEnabled: true, DreamMemoryIsolation: true,
		PulseMinInteractions: 5, RhythmWindowEvents: 60, TimezoneOffsetMinutes: 480,
	}
	configured := policy
	if err := a.integrationConfig(ctx, "memory_policy", &configured); err != nil {
		return policy
	}
	if configured.RetrievalLimit <= 0 {
		configured.RetrievalLimit = 12
	}
	if configured.RetrievalLimit > 50 {
		configured.RetrievalLimit = 50
	}
	if configured.MaxMemoriesPerScope <= 0 {
		configured.MaxMemoriesPerScope = 5000
	}
	if configured.MaxMemoriesPerScope > 100000 {
		configured.MaxMemoriesPerScope = 100000
	}
	if configured.PulseMinInteractions < 3 || configured.PulseMinInteractions > 100 {
		configured.PulseMinInteractions = 5
	}
	if configured.RhythmWindowEvents < 10 || configured.RhythmWindowEvents > 500 {
		configured.RhythmWindowEvents = 60
	}
	if configured.TimezoneOffsetMinutes < -720 || configured.TimezoneOffsetMinutes > 840 {
		configured.TimezoneOffsetMinutes = 480
	}
	return configured
}

func (a *AgentRuntime) companionContextPolicy(ctx context.Context) runtimeCompanionContextPolicy {
	policy := runtimeCompanionContextPolicy{
		Enabled:                  true,
		EnableModelRouting:       true,
		CollectTopicState:        true,
		ContextMessagesPerPrompt: 40,
		ComplexMessageChars:      100,
		ContextTokenBudget:       6000,
		SummaryIntervalMessages:  12,
		SummaryWindowMessages:    12,
		TopicTtlHours:            6,
		MaxMessagesPerGroup:      20000,
		MessageRetentionHours:    365 * 24,
		ColdRecallEnabled:        true,
		ColdRecallScanMessages:   5000,
		ColdRecallMaxMessages:    12,
	}
	if err := a.integrationConfig(ctx, "companion_policy", &policy); err != nil {
		return policy
	}
	if policy.ContextMessagesPerPrompt < 6 || policy.ContextMessagesPerPrompt > 200 {
		policy.ContextMessagesPerPrompt = 40
	}
	if policy.ComplexMessageChars < 40 || policy.ComplexMessageChars > 2000 {
		policy.ComplexMessageChars = 100
	}
	if policy.ContextTokenBudget < 512 || policy.ContextTokenBudget > 100000 {
		policy.ContextTokenBudget = 6000
	}
	if policy.SummaryIntervalMessages < 2 || policy.SummaryIntervalMessages > 200 {
		policy.SummaryIntervalMessages = 12
	}
	if policy.SummaryWindowMessages < 2 || policy.SummaryWindowMessages > 200 {
		policy.SummaryWindowMessages = 12
	}
	if policy.TopicTtlHours < 1 || policy.TopicTtlHours > 720 {
		policy.TopicTtlHours = 6
	}
	if policy.MaxMessagesPerGroup < 100 || policy.MaxMessagesPerGroup > 100000 {
		policy.MaxMessagesPerGroup = 20000
	}
	if policy.MessageRetentionHours < 1 || policy.MessageRetentionHours > 5*365*24 {
		policy.MessageRetentionHours = 365 * 24
	}
	if policy.ColdRecallScanMessages < 100 || policy.ColdRecallScanMessages > 20000 {
		policy.ColdRecallScanMessages = 5000
	}
	if policy.ColdRecallMaxMessages < 1 || policy.ColdRecallMaxMessages > 30 {
		policy.ColdRecallMaxMessages = 12
	}
	return policy
}

func (a *AgentRuntime) personaContext(ctx context.Context, run runRecord, message string) personaRuntimeContext {
	result := personaRuntimeContext{RelationshipStage: "新群友", DetectedEmotion: detectConversationEmotion(message)}
	if a.memory == nil {
		return result
	}
	scope := runtimeScopeFromRun(run)
	memoryConversation := scope.memoryConversationRef()
	memorySender := scope.memorySenderRef()
	policy := a.memoryPolicy(ctx)
	if state, found, err := a.memory.RelationshipWithPulse(ctx, personaConversationRef(run.PersonaID, memoryConversation), memorySender, run.PersonaID, policy); err == nil && found {
		result.RelationshipStage = fmt.Sprintf("%s（亲密度 %.0f/100）", state.Stage, state.Intimacy)
		if state.Pulse != nil && state.Pulse.Ready {
			result.RelationshipPulse = relationshipPulsePrompt(*state.Pulse)
		}
		if strings.EqualFold(strings.TrimSpace(run.ConversationKind), "group") {
			result.PeerImpressionHint = compileGroupPeerImpressionHint(&state, state.Pulse)
		}
	}
	if a.moodContinuityEnabled(ctx) {
		result.BotMood = a.memory.BotMood(ctx, personaConversationRef(run.PersonaID, memoryConversation))
	}
	contextPolicy := a.companionContextPolicy(ctx)
	if strings.EqualFold(strings.TrimSpace(run.ConversationKind), "group") && strings.TrimSpace(run.PersonaID) != "" {
		if sisterEvents, sErr := a.memory.RecentGroupSisterEvents(ctx, memoryConversation, run.PersonaID, 15*time.Minute, 3); sErr == nil && len(sisterEvents) > 0 {
			sisterLines := make([]string, 0, len(sisterEvents))
			var allowPeer func(string) bool
			if a.configStore != nil {
				allowPeer = a.configStore.peerInteractionChecker("default", run.PersonaID)
			}
			for _, ev := range sisterEvents {
				if allowPeer != nil && !allowPeer(ev.PersonaID) {
					continue
				}
				label := sisterDisplayNameWithStore(a.configStore, ev.PersonaID)
				sisterLines = append(sisterLines, fmt.Sprintf("[群内姐妹·%s]: %s", label, truncateRunes(strings.TrimSpace(ev.UntrustedText), 180)))
			}
			result.SisterGroupContext = strings.Join(sisterLines, "\n")
		}
	}
	recent, err := a.memory.RecentPersonaGroupEvents(ctx, memoryConversation, run.PersonaID, contextPolicy.ContextMessagesPerPrompt+1)
	if err != nil {
		return result
	}
	now := time.Now().UTC()
	if a.memory.now != nil {
		now = a.memory.now().UTC()
	}
	result.InteractionGapHint = computeInteractionGapHint(recent, memorySender, run.EventID, now)
	recent = selectThreadContext(recent, run.EventID, contextPolicy.ContextMessagesPerPrompt)
	result.ConversationTurns, result.ConversationTurnEventIDs = buildConversationTurns(recent, run.EventID, run.ConversationKind, 10, 2200)
	for _, event := range recent {
		if event.ID == run.EventID {
			continue
		}
		text := truncateRunes(strings.TrimSpace(event.UntrustedText), 500)
		if text != "" {
			result.RecentMessages = append(result.RecentMessages, conversationEventLine(event, text))
		}
	}
	if events, err := a.memory.DialogueEventsForPrompt(ctx, dialogueEventScope(run), run.EventID, message); err == nil {
		for _, event := range events {
			if line := dialogueEventPromptLine(event); line != "" {
				result.RecentMessages = append(result.RecentMessages, line)
			}
			if len(result.RecentMessages) >= contextPolicy.ContextMessagesPerPrompt+3 {
				break
			}
		}
	}
	if len(result.RecentMessages) > contextPolicy.ContextMessagesPerPrompt {
		result.RecentMessages = result.RecentMessages[len(result.RecentMessages)-contextPolicy.ContextMessagesPerPrompt:]
	}
	return result
}

func selectThreadContext(events []RecalledGroupEvent, currentEventID string, limit int) []RecalledGroupEvent {
	if len(events) == 0 || limit <= 0 {
		return nil
	}
	currentIndex := -1
	for index := range events {
		if events[index].ID == currentEventID {
			currentIndex = index
			break
		}
	}
	if currentIndex < 0 {
		if len(events) > limit {
			return append([]RecalledGroupEvent(nil), events[len(events)-limit:]...)
		}
		return append([]RecalledGroupEvent(nil), events...)
	}
	current := events[currentIndex]
	connectedIDs := map[string]struct{}{}
	for _, value := range []string{current.MessageID, current.ReplyToMessageID, current.ThreadKey} {
		if value != "" {
			connectedIDs[value] = struct{}{}
		}
	}
	selected := make([]RecalledGroupEvent, 0, min(limit, 16))
	ambient := 0
	for index := currentIndex; index >= 0 && len(selected) < limit; index-- {
		event := events[index]
		if current.PersonaID != "" && event.PersonaID != "" && event.PersonaID != current.PersonaID {
			continue
		}
		age := current.OccurredAt.Sub(event.OccurredAt)
		if age < 0 {
			age = -age
		}
		_, messageConnected := connectedIDs[event.MessageID]
		_, replyConnected := connectedIDs[event.ReplyToMessageID]
		_, threadConnected := connectedIDs[event.ThreadKey]
		sameSpeaker := event.SenderRef != "" && event.SenderRef == current.SenderRef
		assistant := event.Role == "assistant"
		include := event.ID == current.ID || messageConnected || replyConnected || threadConnected
		include = include || (age <= 5*time.Minute && (sameSpeaker || assistant))
		if !include && age <= 2*time.Minute && ambient < 3 {
			include = true
			ambient++
		}
		if !include {
			continue
		}
		selected = append(selected, event)
		for _, value := range []string{event.MessageID, event.ReplyToMessageID, event.ThreadKey} {
			if value != "" {
				connectedIDs[value] = struct{}{}
			}
		}
	}
	for left, right := 0, len(selected)-1; left < right; left, right = left+1, right-1 {
		selected[left], selected[right] = selected[right], selected[left]
	}
	return selected
}

func conversationEventLine(event RecalledGroupEvent, text string) string {
	label := strings.TrimSpace(event.SenderDisplayName)
	if event.Role == "assistant" {
		label = "当前角色"
	} else if label == "" {
		label = strings.TrimSpace(event.SenderRef)
	}
	if label == "" {
		label = event.Role
	}
	line := label + "：" + text
	if quoted := strings.TrimSpace(event.UntrustedQuotedText); quoted != "" {
		line += "（回复：" + truncateRunes(quoted, 120) + "）"
	}
	return line
}

func shouldFilterConversationHistoryText(role, text string) bool {
	if role != "assistant" {
		return false
	}
	return containsAnyText(text, []string{
		"刚刚卡超时断线了", "这一步等超时了", "回答线路暂时连不上",
		"回答线路正忙", "回答线路的额度暂时用完了", "刚才那步没做成",
		"不过这会儿没法直接生成图片", "这会儿没法直接生成图片",
	})
}

func formatUserHistoryLine(event RecalledGroupEvent, conversationKind string) string {
	text := truncateRunes(strings.TrimSpace(event.UntrustedText), 340)
	if quoted := strings.TrimSpace(event.UntrustedQuotedText); quoted != "" {
		text += "（回复：" + truncateRunes(quoted, 100) + "）"
	}
	if strings.EqualFold(strings.TrimSpace(conversationKind), "private") {
		return text
	}
	label := strings.TrimSpace(event.SenderDisplayName)
	if label == "" {
		label = strings.TrimSpace(event.SenderRef)
	}
	if label == "" {
		label = "群友"
	}
	return label + "：" + text
}

// buildConversationTurns packs coherent recent user/assistant exchanges into
// alternating multi-turn chat messages so the LLM retains real conversational
// continuity across turns without duplicating consumed lines in system text.
func buildConversationTurns(
	events []RecalledGroupEvent,
	currentEventID, conversationKind string,
	maxTurns, maxRunes int,
) ([]conversationTurn, map[string]struct{}) {
	if maxTurns <= 0 {
		maxTurns = 10
	}
	if maxRunes <= 0 {
		maxRunes = 2200
	}
	currentIndex := len(events)
	for i := range events {
		if currentEventID != "" && events[i].ID == currentEventID {
			currentIndex = i
			break
		}
	}
	type mergedTurn struct {
		role     string
		content  string
		eventIDs []string
	}
	merged := make([]mergedTurn, 0, min(currentIndex, maxTurns))
	for i := 0; i < currentIndex; i++ {
		event := events[i]
		if event.ID == currentEventID {
			continue
		}
		if event.Role != "user" && event.Role != "assistant" {
			continue
		}
		raw := strings.TrimSpace(event.UntrustedText)
		if raw == "" || shouldFilterConversationHistoryText(event.Role, raw) {
			continue
		}
		formatted := truncateRunes(raw, 360)
		if event.Role == "user" {
			formatted = formatUserHistoryLine(event, conversationKind)
		}
		if n := len(merged); n > 0 && merged[n-1].role == event.Role {
			merged[n-1].content += "\n" + formatted
			if event.ID != "" {
				merged[n-1].eventIDs = append(merged[n-1].eventIDs, event.ID)
			}
			continue
		}
		var ids []string
		if event.ID != "" {
			ids = []string{event.ID}
		}
		merged = append(merged, mergedTurn{role: event.Role, content: formatted, eventIDs: ids})
	}
	for len(merged) > 0 && merged[0].role != "user" {
		merged = merged[1:]
	}
	for len(merged) > 0 && merged[len(merged)-1].role != "assistant" {
		merged = merged[:len(merged)-1]
	}
	if len(merged) == 0 {
		return nil, nil
	}
	if len(merged) > maxTurns {
		trim := len(merged) - maxTurns
		if trim%2 != 0 {
			trim++
		}
		if trim < len(merged) {
			merged = merged[trim:]
		} else {
			merged = merged[:0]
		}
	}
	totalRunes := 0
	for _, item := range merged {
		totalRunes += len([]rune(item.content))
	}
	for len(merged) > 2 && totalRunes > maxRunes {
		dropped := len([]rune(merged[0].content)) + len([]rune(merged[1].content))
		merged = merged[2:]
		totalRunes -= dropped
	}
	if len(merged) < 2 {
		return nil, nil
	}
	turns := make([]conversationTurn, 0, len(merged))
	consumedIDs := make(map[string]struct{}, len(merged)*2)
	for _, item := range merged {
		turns = append(turns, conversationTurn{Role: item.role, Content: item.content})
		for _, id := range item.eventIDs {
			consumedIDs[id] = struct{}{}
		}
	}
	return turns, consumedIDs
}

func detectConversationEmotion(message string) string {
	return stableConversationEmotion(message)
}

func (a *AgentRuntime) captureStableMemory(ctx context.Context, run runRecord, message string) error {
	policy := a.memoryPolicy(ctx)
	contextPolicy := a.companionContextPolicy(ctx)
	if a.memory == nil || !policy.Enabled || !policy.AutoCapture ||
		!contextPolicy.Enabled || !contextPolicy.CollectTopicState || containsSensitiveMemory(message) {
		return nil
	}
	if policy.DreamMemoryIsolation && imaginaryMemoryContext(message) {
		return nil
	}
	candidates := extractStableMemories(message)
	if len(candidates) > 0 {
		memoryScope := personaMemoryScope(run.PersonaID, "user", runtimeScopeFromRun(run).userMemoryRef())
		observedAt := relationshipObservationTime(run.CreatedAt)
		captured := 0
		for _, candidate := range candidates {
			// Project mentions are conversation context, not durable relationship memory.
			if candidate.Kind == "project" {
				continue
			}
			if err := a.memory.captureMemoryFact(ctx, memoryScope, candidate, run.EventID, observedAt); err != nil {
				return err
			}
			captured++
		}
		if captured > 0 {
			if err := a.memory.TrimScope(ctx, memoryScope, policy.MaxMemoriesPerScope); err != nil {
				return err
			}
		}
	}
	if event, ok := extractDialogueEvent(message, relationshipObservationTime(run.CreatedAt), policy.TimezoneOffsetMinutes); ok {
		memoryScope := dialogueEventScope(run)
		return a.memory.CaptureDialogueEvent(ctx, memoryScope, event, run.EventID)
	}
	return nil
}

type stableMemoryCandidate struct {
	Content    string
	Kind       string
	Importance float64
}

func extractStableMemories(message string) []stableMemoryCandidate {
	message = strings.TrimSpace(message)
	if message == "" || len([]rune(message)) > 300 || !durableMemoryStatement(message) {
		return nil
	}
	result := []stableMemoryCandidate{}
	seen := map[string]struct{}{}
	facts := map[string]int{}
	for _, clause := range socialOwnClauses(message) {
		for _, pattern := range stableMemoryPatterns {
			for _, match := range pattern.expression.FindAllStringSubmatch(clause, -1) {
				if len(match) != 2 {
					continue
				}
				content := strings.TrimSpace(strings.Trim(match[0], "，。！？ \t\r\n"))
				if pattern.kind == "address" {
					address := strings.TrimSpace(match[1])
					if address == "" || isAddressQuestion(address) {
						continue
					}
					content = "用户希望被称为" + address
				}
				if content == "" || len([]rune(content)) > 80 || containsSensitiveMemory(content) {
					continue
				}
				candidate := stableMemoryCandidate{
					Content: content, Kind: pattern.kind, Importance: pattern.importance,
				}
				key := stableMemoryFactKey(candidate)
				if index, found := facts[key]; key != "" && found {
					result[index] = candidate
					continue
				}
				if _, exists := seen[content]; exists {
					continue
				}
				seen[content] = struct{}{}
				if key != "" {
					facts[key] = len(result)
				}
				result = append(result, candidate)
			}
		}
	}
	return result
}

func isAddressQuestion(address string) bool {
	address = strings.TrimSpace(address)
	for _, prefix := range []string{"什么", "啥", "谁", "哪个", "哪一个", "哪种", "怎么"} {
		if strings.HasPrefix(address, prefix) {
			return true
		}
	}
	return false
}

func addressRecallAnswerHint(query string, memories []RecalledMemory) string {
	hasAddress := false
	for _, memory := range memories {
		if memory.Kind == "address" && strings.TrimSpace(memory.UntrustedContent) != "" {
			hasAddress = true
			break
		}
	}
	if !hasAddress {
		return ""
	}
	if addressRecallQuestion(query) {
		return "Core 回答要求：这是称呼回忆问题。直接说出已记录的称呼，不重复首次设置时的确认或接受话术。"
	}
	return ""
}

func addressRecallQuestion(query string) bool {
	query = strings.TrimSpace(query)
	for _, marker := range []string{"叫我什么", "怎么称呼我", "如何称呼我", "我的称呼"} {
		if strings.Contains(query, marker) {
			return true
		}
	}
	return false
}

func sisterDisplayNameForID(personaID string) string {
	switch canonicalCardPersonaID(personaID) {
	case "doubao":
		return "豆包"
	case "xiaoman":
		return "小满"
	case "dafeiyu":
		return "大肥鱼"
	case "hajimi":
		return "哈吉米"
	case "cmei":
		return "C妹"
	case "gmei":
		return "G妹"
	case "luna-lab":
		return "露娜"
	case "kmei":
		return "K妹"
	case "aqi":
		return "阿栖"
	default:
		if trimmed := strings.TrimSpace(personaID); trimmed != "" {
			return trimmed
		}
		return "姐妹"
	}
}

func sisterDisplayNameWithStore(store *coreConfigStore, personaID string) string {
	pid := strings.TrimSpace(personaID)
	if pid != "" && store != nil && store.db != nil {
		var name string
		if err := store.readOrPrimaryDB().QueryRow(`SELECT name FROM personas WHERE namespace = 'default' AND id = ? LIMIT 1`, pid).Scan(&name); err == nil && strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
	}
	return sisterDisplayNameForID(pid)
}

func formatInteractionGapHint(gap time.Duration) string {
	switch {
	case gap < 3*time.Minute:
		return ""
	case gap >= 3*time.Hour && gap < 14*time.Hour:
		return "你们隔了大半天刚又聊上"
	case gap >= 14*time.Hour && gap <= 72*time.Hour:
		return "隔了一两天再来冒泡"
	case gap > 72*time.Hour:
		return "好几天没见突然现身"
	default:
		return ""
	}
}

func computeInteractionGapHint(events []RecalledGroupEvent, senderRef, currentEventID string, now time.Time) string {
	if len(events) == 0 || strings.TrimSpace(senderRef) == "" {
		return ""
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		if ev.ID == currentEventID || ev.Role != "user" {
			continue
		}
		if strings.TrimSpace(ev.SenderRef) != strings.TrimSpace(senderRef) {
			continue
		}
		if ev.OccurredAt.IsZero() || ev.OccurredAt.After(now) {
			continue
		}
		return formatInteractionGapHint(now.Sub(ev.OccurredAt))
	}
	return ""
}

func relationshipObservationTime(raw string) time.Time {
	value, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Now().UTC()
	}
	return value.UTC()
}
