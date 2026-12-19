package main

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type companionAutoCapture struct {
	Reminder *companionReminderRecord  `json:"reminder,omitempty"`
	Memory   *relationshipMemoryRecord `json:"memory,omitempty"`
}

var (
	companionAutoCaptureSem = make(chan struct{}, 4)
	reReminderActionTrim    = regexp.MustCompile(`^(?:(?:每天|今天|明天|今晚|稍后|待会|一会|\d+\s*(?:分钟|分|小时|钟头|hrs?|hours?|mins?|minutes?)\s*后?|半小时后?)\s*)*(?:请|帮我|麻烦)?\s*(?:定时)?(?:提醒我|叫我|催我|喊我|别让我忘(?:记|了)?|记得(?:叫|提醒)我)[：:，,\s]*`)
	reExplicitRemember   = regexp.MustCompile(`^(?:请|帮我|麻烦)?(?:记住|记一下|记下来|别忘了)[：:，,\s]*(.{2,140})$`)
	reExplicitNickname   = regexp.MustCompile(`(?:以后|今后)(?:请)?(?:叫我|称呼我)[：:，,\s]*([^\s，。！？,.!?]{1,20})`)
)

func hasReminderDirective(text string) bool {
	for _, kw := range []string{"提醒我", "叫我", "催我", "喊我", "设个闹钟", "定个闹钟", "别让我忘", "记得叫", "记得提醒"} {
		if strings.Contains(text, kw) {
			return true
		}
	}
	return false
}

func isInterrogativeMessage(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	hasQuestionMark := strings.HasSuffix(trimmed, "?") || strings.HasSuffix(trimmed, "？")
	if !hasQuestionMark {
		return false
	}
	// Imperative reminder/memory sentences like "20分钟后提醒我喝水？" shouldn't be skipped if clear directive,
	// whereas "怎么设置提醒？" / "你会记得我吗？" should not trigger.
	for _, q := range []string{"怎么", "如何", "为什么", "为何", "吗", "呢", "有没有", "能不能", "可不可以", "是不是"} {
		if strings.Contains(trimmed, q) {
			return true
		}
	}
	return false
}

func (a *AgentRuntime) captureCompanionChatIntents(personaID, sessionID, userText string, now time.Time) *companionAutoCapture {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil
	}
	trimmed := strings.TrimSpace(userText)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > 240 || strings.Contains(trimmed, "```") {
		return nil
	}
	if isInterrogativeMessage(trimmed) {
		return nil
	}
	pid := strings.TrimSpace(personaID)
	sid := strings.TrimSpace(sessionID)
	out := &companionAutoCapture{}

	if hasReminderDirective(trimmed) {
		if triggerAt, repeatRule, ok := parseNaturalReminder(trimmed, now); ok {
			action := strings.TrimSpace(reReminderActionTrim.ReplaceAllString(trimmed, ""))
			action = strings.Trim(action, "。.!！?？")
			if action == "" {
				action = trimmed
			}
			rec, err := a.configStore.createCompanionReminder(companionReminderRecord{
				PersonaID:    pid,
				SessionID:    sid,
				Title:        "对话自动提醒",
				Message:      action,
				TriggerAt:    triggerAt.Format(time.RFC3339Nano),
				RepeatRule:   repeatRule,
				QuietRespect: true,
			})
			if err == nil {
				out.Reminder = &rec
			}
		}
	}

	var memContent, memCategory, memTitle string
	if m := reExplicitNickname.FindStringSubmatch(trimmed); len(m) == 2 {
		nick := strings.TrimSpace(m[1])
		if nick != "" {
			memCategory = "nickname"
			memTitle = "用户的称呼偏好"
			memContent = "希望被称为「" + nick + "」"
		}
	} else if m := reExplicitRemember.FindStringSubmatch(trimmed); len(m) == 2 {
		fact := strings.Trim(strings.TrimSpace(m[1]), "。.!！?？")
		if utf8.RuneCountInString(fact) >= 2 && !containsSensitiveMemory(trimmed) {
			memCategory = "preference"
			memTitle = truncateRunes(fact, 24)
			memContent = fact
		}
	}

	if memContent != "" {
		existing, err := a.configStore.listRelationshipMemories(pid, "", 50)
		dup := false
		if err == nil {
			for _, item := range existing {
				if strings.EqualFold(strings.TrimSpace(item.Content), memContent) {
					dup = true
					break
				}
			}
		}
		if !dup {
			saved, err := a.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
				PersonaID:  pid,
				Category:   memCategory,
				Title:      memTitle,
				Content:    memContent,
				Importance: 4,
				Pinned:     false,
			})
			if err == nil {
				out.Memory = &saved
			}
		}
	}

	if out.Reminder == nil && out.Memory == nil {
		return nil
	}
	return out
}

// asyncCaptureSemanticMemory runs a lightweight non-blocking background JSON
// extraction when erdai-router classifies a message as persona_memory so
// implicit user preferences (e.g., "其实我喝不了纯牛奶") are silently recorded
// and superseding preferences cleanly update older conflicting entries.
func (a *AgentRuntime) asyncCaptureSemanticMemory(run runRecord, message string, targets []runtimeProviderTarget) {
	if a == nil || a.configStore == nil || a.configStore.db == nil || len(targets) == 0 {
		return
	}
	trimmed := strings.TrimSpace(stripMobileHistoryPrefix(message))
	if trimmed == "" || utf8.RuneCountInString(trimmed) < 4 || utf8.RuneCountInString(trimmed) > 240 ||
		strings.Contains(trimmed, "```") || isInterrogativeMessage(trimmed) || containsSensitiveMemory(trimmed) {
		return
	}
	// If literal regex already captured it, skip duplicate LLM extraction.
	if reExplicitRemember.MatchString(trimmed) || reExplicitNickname.MatchString(trimmed) {
		return
	}
	policy := a.memoryPolicy(context.Background())
	if !policy.Enabled || !policy.AutoCapture {
		return
	}
	pid := strings.TrimSpace(run.PersonaID)
	if pid == "" {
		return
	}
	// Pick the cheapest/fastest available OpenAI-compatible target.
	var picked *runtimeProviderTarget
	for i := len(targets) - 1; i >= 0; i-- {
		t := targets[i]
		if strings.TrimSpace(t.Model) != "" && strings.TrimSpace(t.APIBase) != "" &&
			!strings.EqualFold(strings.TrimSpace(t.Protocol), "google_gemini") {
			copyTarget := t
			picked = &copyTarget
			break
		}
	}
	if picked == nil {
		return
	}

	select {
	case companionAutoCaptureSem <- struct{}{}:
	default:
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer func() { <-companionAutoCaptureSem }()
		defer func() { _ = recover() }()
		bgCtx, cancel := context.WithTimeout(withoutStreamEventSink(context.Background()), 6*time.Second)
		defer cancel()
		payload := map[string]any{
			"model": picked.Model,
			"messages": []map[string]any{
				{
					"role": "system",
					"content": `你是静默记忆抽取器。判断用户这句话是否包含值得长期记住的个人稳定事实（偏好、忌口/过敏、作息、职业、常驻城市、称呼变化、养宠、重要目标）。
纯闲聊、提问或一次性临时情绪一律输出 {"should_save":false}。
如果值得保存，仅返回严格 JSON：{"should_save":true,"category":"preference|routine|nickname|milestone|recent","title":"12字内短标题","content":"简洁客观描述","supersedes":"若推翻旧偏好填旧关键词否则空串"}`,
				},
				{"role": "user", "content": trimmed},
			},
			"temperature": 0,
			"max_tokens":  160,
			"stream":      false,
		}
		var completion chatCompletion
		if err := a.postProviderJSON(
			bgCtx,
			providerEndpointURL(picked.Protocol, picked.APIBase, "/chat/completions"),
			picked.APIKey,
			payload,
			&completion,
		); err != nil || len(completion.Choices) == 0 {
			return
		}
		rawText := strings.TrimSpace(completion.Choices[0].Message.Content)
		start := strings.Index(rawText, "{")
		end := strings.LastIndex(rawText, "}")
		if start < 0 || end <= start {
			return
		}
		var parsed struct {
			ShouldSave bool   `json:"should_save"`
			Category   string `json:"category"`
			Title      string `json:"title"`
			Content    string `json:"content"`
			Supersedes string `json:"supersedes"`
		}
		if json.Unmarshal([]byte(rawText[start:end+1]), &parsed) != nil || !parsed.ShouldSave {
			return
		}
		content := strings.TrimSpace(parsed.Content)
		if utf8.RuneCountInString(content) < 2 || containsSensitiveMemory(content) {
			return
		}
		rawCat := strings.ToLower(strings.TrimSpace(parsed.Category))
		if rawCat == "habit" {
			rawCat = "routine"
		}
		cat := normalizeRelationshipCategory(rawCat)
		title := truncateRunes(strings.TrimSpace(parsed.Title), 24)
		if title == "" {
			title = truncateRunes(content, 24)
		}
		existing, err := a.configStore.listRelationshipMemories(pid, "", 60)
		if err == nil {
			sup := strings.ToLower(strings.TrimSpace(parsed.Supersedes))
			for _, item := range existing {
				if strings.EqualFold(strings.TrimSpace(item.Content), content) {
					return
				}
				if sup != "" && strings.EqualFold(item.Category, cat) &&
					strings.Contains(strings.ToLower(item.Content+" "+item.Title), sup) {
					// Supersede conflicting older memory in-place to keep bi-temporal preferences clean.
					item.Title = title
					item.Content = content
					if item.Importance < 4 {
						item.Importance = 4
					}
					_, _ = a.configStore.upsertRelationshipMemory(item)
					return
				}
			}
		}
		_, _ = a.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
			PersonaID:  pid,
			Category:   cat,
			Title:      title,
			Content:    content,
			Importance: 4,
			Pinned:     false,
		})
	}()
}
