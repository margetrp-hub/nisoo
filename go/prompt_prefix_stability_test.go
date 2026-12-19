package main

import (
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
