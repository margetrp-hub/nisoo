package main

import (
	"strings"
	"testing"
)

func TestPromptStaticPrefixByteIdenticalAcrossTurnsAndRevocationInvalidates(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	persona, found, err := rt.configStore.persona("default", "aqi")
	if err != nil || !found {
		// Fall back to first available persona.
		page, lErr := rt.configStore.listPersonas("default", 1, 0)
		if lErr != nil || len(page.Items) == 0 {
			t.Fatalf("no seeded persona found: %v", lErr)
		}
		persona = page.Items[0]
	}
	boundary := contentBoundaryPolicy{}
	directives := []string{"保持简洁准确"}

	toolsV1 := []runtimeSkill{
		{ID: "skill-b", Name: "B", Instructions: "tool-b-schema"},
		{ID: "skill-a", Name: "A", Instructions: "tool-a-schema"},
	}
	card := PersonaCardV4{
		Soul: PersonaSoulLayer{
			Name:                persona.Name,
			FirstPersonIdentity: "我是" + persona.Name,
			WorkModeVoice:       "简洁务实",
		},
	}

	// Build two consecutive turns' static core prompt prefix (excluding dynamic timestamp/mood tail).
	buildStablePrefix := func(skills []runtimeSkill) string {
		full := compilePersonaFineTunedSystemPrompt(card, boundary, directives, "核心规则", "", "", "", "", true, skills)
		// Split before dynamic "## 当下心境与现场" tail section.
		if idx := indexOfSection(full, "\n\n## 当下心境与现场"); idx >= 0 {
			return full[:idx]
		}
		return full
	}

	prefixTurn1 := buildStablePrefix(toolsV1)
	prefixTurn2 := buildStablePrefix(toolsV1)
	if prefixTurn1 != prefixTurn2 {
		t.Fatalf("static prefix drifted between consecutive turns")
	}

	// Revoking a directive or skill immediately changes the compiled output.
	fullV1 := compilePersonaFineTunedSystemPrompt(card, boundary, directives, "核心规则", "", "", "", "", true, toolsV1)
	fullRevoked := compilePersonaFineTunedSystemPrompt(card, boundary, directives, "核心规则", "", "", "", "", true, toolsV1[:1])
	if fullV1 == fullRevoked {
		t.Fatalf("revoking a tool/skill must immediately invalidate the compiled prompt")
	}
}

func indexOfSection(s, marker string) int {
	for i := 0; i+len(marker) <= len(s); i++ {
		if s[i:i+len(marker)] == marker {
			return i
		}
	}
	return -1
}

func TestPromptStaticPrefixStableAcrossCasualAndTaskTurns(t *testing.T) {
	persona := &nativePersona{
		ID:          "doubao",
		Name:        "豆包",
		Description: "爱接梗的熟人姐妹",
		Personality: "活泼嘴硬心软",
	}
	config := nativeRuntimeConfig{
		ReplyStyle: "自然短句聊天",
	}
	boundary := contentBoundaryPolicy{}
	directives := []string{"不要自称外部模型厂商"}
	skills := []skillCatalogEntry{{ID: "sk-1", Name: "web-search", Description: "联网搜索"}}

	extractSections1To3 := func(prompt string) string {
		if idx := indexOfSection(prompt, "\n\n## 可用技能索引"); idx >= 0 {
			return prompt[:idx]
		}
		if idx := indexOfSection(prompt, "\n\n## 当前会话动态上下文"); idx >= 0 {
			return prompt[:idx]
		}
		return prompt
	}

	for _, ownerPrivate := range []bool{false, true} {
		casual := compileNativeSystemPromptForMode(
			config, boundary, directives, persona, nil, nil, nil, nil, nil,
			"熟人", "", "", "轻松", ownerPrivate, "核心记忆段落", true,
		)
		task := compileNativeSystemPromptForMode(
			config, boundary, directives, persona, nil, nil, nil, skills, nil,
			"熟人", "", "", "专注", ownerPrivate, "核心记忆段落", false,
		)
		casualPrefix := extractSections1To3(casual)
		taskPrefix := extractSections1To3(task)
		if casualPrefix != taskPrefix {
			t.Fatalf("Sections 1-3 static prefix drifted between casualChitchatMode=true and false (ownerPrivate=%v)\ncasual:\n%s\ntask:\n%s", ownerPrivate, casualPrefix, taskPrefix)
		}
		if !strings.Contains(casual[len(casualPrefix):], "纯闲聊模式") {
			t.Fatalf("expected casual pacing nudge inside dynamic Section 5, got:\n%s", casual[len(casualPrefix):])
		}
		compactCasual := extractSections1To3(compactHabitsForStyleLoRA(casual, ownerPrivate, true))
		compactTask := extractSections1To3(compactHabitsForStyleLoRA(task, ownerPrivate, false))
		if compactCasual != compactTask {
			t.Fatalf("compactHabitsForStyleLoRA Sections 1-3 drifted across casualChitchatMode (ownerPrivate=%v)", ownerPrivate)
		}
	}
}
