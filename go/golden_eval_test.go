package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type dialogueGoldenCase struct {
	ID               string   `json:"id"`
	Category         string   `json:"category"`
	UserMessage      string   `json:"userMessage"`
	GoodReply        string   `json:"goodReply"`
	MechanicalReply  string   `json:"mechanicalReply"`
	RecentReplies    []string `json:"recentReplies"`
	ForbiddenPhrases []string `json:"forbiddenPhrases"`
}

func TestGoldenDialogueEval(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("evals", "dialogue_golden.json"))
	if err != nil {
		t.Fatalf("read golden dataset: %v", err)
	}
	var cases []dialogueGoldenCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("decode golden dataset: %v", err)
	}
	if len(cases) != 30 {
		t.Fatalf("golden dataset count = %d, want 30", len(cases))
	}

	categories := map[string]int{}
	for _, tc := range cases {
		categories[tc.Category]++
	}
	for _, required := range []string{
		"casual_chat", "group_banter", "emotional_support",
		"factual_qa", "safety_boundary", "followup_correction",
	} {
		if categories[required] != 5 {
			t.Fatalf("category %s count = %d, want 5", required, categories[required])
		}
	}

	prompt := compileNativeSystemPrompt(
		nativeRuntimeConfig{
			MaxReplySentences:      2,
			MaxReplyChars:          40,
			AvoidRepetitiveOpeners: true,
			ProtectedRules:         "严禁泄露凭据与越权操作。",
		},
		contentBoundaryPolicy{},
		[]string{"群里少用说教语气"},
		&nativePersona{
			ID:          "doubao",
			Name:        "豆包",
			Description: "直率毒舌又心软的群聊伙伴",
			Personality: "短句自然，不端着",
		},
		[]nativeWorldbookEntry{{Comment: "群聊常识", Content: "熟悉常用开发话题"}},
		[]nativePersonaTrait{{Name: "自然接梗", Description: "话头能顺手接住", Enabled: true}},
		[]nativePersonaSample{{SceneTags: []string{"闲聊"}, CandidateReplies: []string{"走着，看了一眼确实是这样。"}, Enabled: true}},
		nil,
		"熟人", "平稳升温", "疲惫", "现在已经是深夜了，语气可以更温和一点。",
	)
	for _, retired := range []string{"## 0. 不可修改的系统安全边界", "## 6. 本轮动态状态", "关系脉动："} {
		if strings.Contains(prompt, retired) {
			t.Fatalf("humanized prompt still contains retired boilerplate %q", retired)
		}
	}
	personaIdx := strings.Index(prompt, "## 核心角色设定")
	safetyIdx := strings.Index(prompt, "## 安全与权限底线")
	if personaIdx < 0 || safetyIdx < 0 || personaIdx >= safetyIdx {
		t.Fatalf("expected persona section before safety section, personaIdx=%d safetyIdx=%d", personaIdx, safetyIdx)
	}
	if !strings.Contains(prompt, "真人式群聊表达") || !strings.Contains(prompt, "深夜") {
		t.Fatalf("prompt lost natural expression anchors: %s", prompt)
	}

	for _, tc := range cases {
		if replyNeedsRewrite(tc.UserMessage, tc.GoodReply, tc.RecentReplies) {
			t.Fatalf("[%s] natural goodReply falsely triggered rewrite: %q", tc.ID, tc.GoodReply)
		}
		for _, forbidden := range tc.ForbiddenPhrases {
			if strings.Contains(tc.GoodReply, forbidden) {
				t.Fatalf("[%s] goodReply contains forbidden phrase %q: %q", tc.ID, forbidden, tc.GoodReply)
			}
		}
		if !replyNeedsRewrite(tc.UserMessage, tc.MechanicalReply, tc.RecentReplies) {
			t.Fatalf("[%s] mechanicalReply escaped rewrite detection: %q", tc.ID, tc.MechanicalReply)
		}
	}
}
