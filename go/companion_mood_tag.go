package main

import (
	"regexp"
	"strings"
)

var moodTagSuffixPattern = regexp.MustCompile(`(?i)\s*\[mood:(happy|shy|pout|surprised|sleepy|calm)\]\s*`)

var innerThoughtTagPattern = regexp.MustCompile(`(?is)\s*(?:\[(?:thought|inner|心声)\s*[:：]\s*([^\]]+?)\]|【(?:心声|内心独白|悄悄想)\s*[:：]\s*([^】]+?)】)\s*`)

const companionInnerThoughtPromptHint = "【角色心声规则】每次回复正文后，可在最末尾另附 1 句 10~28 字的角色真实内心独白，格式严格为 [thought:这里写你嘴上没说出口的悄悄话]（用于表现外冷内热、嘴硬心软、悄悄关心或暗自得意等反差感；严禁出现任何AI/模型/系统/步骤分析词）。"

var moodTagLabels = map[string]string{
	"happy":     "心情很好",
	"shy":       "有点害羞",
	"pout":      "带点小傲娇",
	"surprised": "有点惊讶",
	"sleepy":    "有点犯困",
	"calm":      "平静在线",
}

// extractCompanionInnerThought extracts optional inline [thought:...] or 【心声：...】
// inner monologue emitted by a companion persona and returns clean display/TTS text.
func extractCompanionInnerThought(raw string) (cleanText string, thought string) {
	if strings.TrimSpace(raw) == "" {
		return raw, ""
	}
	matches := innerThoughtTagPattern.FindAllStringSubmatch(raw, -1)
	if len(matches) == 0 {
		return raw, ""
	}
	last := matches[len(matches)-1]
	picked := strings.TrimSpace(last[1])
	if picked == "" && len(last) > 2 {
		picked = strings.TrimSpace(last[2])
	}
	picked = strings.Trim(picked, "\"'“”‘’()（） ")
	lowerPicked := strings.ToLower(picked)
	for _, banned := range []string{"作为ai", "大语言模型", "系统提示词", "system prompt", "<think", "思维链", "分析用户"} {
		if strings.Contains(lowerPicked, banned) {
			picked = ""
			break
		}
	}
	if picked != "" {
		picked = truncateRunes(picked, 72)
	}
	stripped := strings.TrimSpace(innerThoughtTagPattern.ReplaceAllString(raw, " "))
	return stripped, picked
}

func stripCompanionControlTags(raw string) string {
	clean, _ := extractCompanionInnerThought(raw)
	clean, _, _ = extractCompanionMoodTag(clean)
	return strings.TrimSpace(clean)
}

// extractCompanionMoodTag extracts optional inline [mood:...] tags emitted by a
// persona and returns clean display/TTS text alongside normalized mood metadata.
func extractCompanionMoodTag(raw string) (cleanText string, moodCode string, moodLabel string) {
	if strings.TrimSpace(raw) == "" {
		return raw, "", ""
	}
	matches := moodTagSuffixPattern.FindAllStringSubmatch(raw, -1)
	if len(matches) == 0 {
		return raw, "", ""
	}
	code := strings.ToLower(strings.TrimSpace(matches[len(matches)-1][1]))
	stripped := strings.TrimSpace(moodTagSuffixPattern.ReplaceAllString(raw, " "))
	return stripped, code, moodTagLabels[code]
}
