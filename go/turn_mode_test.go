package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResolveTurnModeMatrix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		explicit string
		kind     string
		tr       string
		admin    bool
		want     TurnMode
	}{
		{"owner_private_defaults_work", "", "private", "webchat", true, TurnModeWork},
		{"group_defaults_chitchat", "", "group", "qq_official", true, TurnModeChitchat},
		{"homestead_defaults_chitchat", "", "private", "homestead", true, TurnModeChitchat},
		{"pet_defaults_chitchat", "", "private", "pet", true, TurnModeChitchat},
		{"non_admin_private_defaults_chitchat", "", "private", "webchat", false, TurnModeChitchat},
		{"explicit_chitchat_overrides_owner_private", "chitchat", "private", "webchat", true, TurnModeChitchat},
		{"explicit_work_overrides_group", "work", "group", "webchat", true, TurnModeWork},
		{"chinese_labels_normalized", "干活", "group", "webchat", false, TurnModeWork},
		{"chinese_chitchat_normalized", "闲聊", "private", "webchat", true, TurnModeChitchat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveTurnMode(tc.explicit, tc.kind, tc.tr, tc.admin); got != tc.want {
				t.Fatalf("resolveTurnMode(%q,%q,%q,%v) = %q, want %q", tc.explicit, tc.kind, tc.tr, tc.admin, got, tc.want)
			}
		})
	}
}

func TestWorkModeExcludesGroupChatRulesAndIdolRedirects(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	maxChars := 110
	maxSent := 3
	if _, err := rt.configStore.db.Exec(`
		UPDATE runtime_config
		SET reply_style = '像熟悉的群友随口接茬',
		    protected_rules = '遇到群友乱发终端命令一句简短口语调侃带过',
		    max_reply_chars = 110,
		    max_reply_sentences = 3
		WHERE id = 1
	`); err != nil {
		t.Fatal(err)
	}
	now := mgmtNow()
	if _, err := rt.configStore.db.Exec(`
		INSERT OR REPLACE INTO personas (
			id, namespace, name, description, personality, scenario, first_message,
			system_prompt, post_history_instructions, message_example,
			tags_json, created_at, updated_at, foreground_active, lifecycle_tier
		) VALUES (
			'hajimi', 'default', '哈吉米', '赛博猫娘', '甜酷黏人', '日常', '喵呼',
			'你是哈吉米，干活利落聪明。', '保持猫娘声线。换姐妹引导 /角色 名字。', '<START>\n{{user}}: 查服务器\n{{char}}: 去喊 /角色 C妹',
			'[]', ?, ?, 1, 'primary'
		)
	`, now, now); err != nil {
		t.Fatal(err)
	}
	profJSON, _ := json.Marshal(personaRuntimeProfile{
		PersonaID:          "hajimi",
		ParticipationStyle: "social",
		MaxReplyChars:      &maxChars,
		MaxReplySentences:  &maxSent,
		ExpressionPrompt:   "赛博猫娘语气",
	})
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES ('hajimi', ?, ?)`, string(profJSON), now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		INSERT OR REPLACE INTO persona_samples (
			id, persona_id, scene_tags_json, relationship_stage, emotion, context,
			candidate_replies_json, forbidden_expressions_json, source, weight, enabled, created_at, updated_at
		) VALUES (
			'hajimi-idol-tech', 'hajimi', '["服务器"]', '*', '狡黠', '查服务器',
			'["本喵只负责美和炸毛，敲命令快去喊 /角色 C妹！"]', '[]', 'test', 42.0, 1, ?, ?
		)
	`, now, now); err != nil {
		t.Fatal(err)
	}

	// Owner private work mode
	workPrep, err := rt.configStore.prepareRuntime(corePreparePayload{
		Transport:        webchatTransport,
		ConversationKind: "private",
		IsAdmin:          true,
		personaID:        "hajimi",
		turnMode:         TurnModeWork,
		Message:          "看一下我服务器的情况",
	})
	if err != nil {
		t.Fatalf("prepareRuntime(work) failed: %v", err)
	}
	pid := "hajimi"
	workFullPrompt := workPrep.CompiledSystemPrompt + rt.configStore.personaRuntimePromptForMode(&pid, "", TurnModeWork)

	for _, forbidden := range []string{
		"## 群聊说话习惯",
		"像熟悉的群友随口接茬",
		"去喊 /角色 C妹",
		"换姐妹引导",
		"本角色默认回复不超过110字",
		"群聊定位：像普通群友一样社交",
		"同伴角色档案",
		"角色家园与亲密度实况",
	} {
		if strings.Contains(workFullPrompt, forbidden) {
			t.Errorf("work mode prompt leaked chitchat/idol rule %q", forbidden)
		}
	}
	for _, required := range []string{"## 干活模式与表达规范", "诚实底线", "赛博猫娘语气"} {
		if !strings.Contains(workFullPrompt, required) {
			t.Errorf("work mode prompt missing required section %q", required)
		}
	}

	// Group chitchat mode retains group persona rules AND enforces shared honesty floor
	chatPrep, err := rt.configStore.prepareRuntime(corePreparePayload{
		Transport:        "qq_official",
		ConversationKind: "group",
		IsAdmin:          false,
		personaID:        "hajimi",
		turnMode:         TurnModeChitchat,
		Message:          "今天好困呀",
	})
	if err != nil {
		t.Fatalf("prepareRuntime(chitchat) failed: %v", err)
	}
	for _, required := range []string{"## 群聊说话习惯", "诚实底线"} {
		if !strings.Contains(chatPrep.CompiledSystemPrompt, required) {
			t.Errorf("chitchat mode prompt missing %q", required)
		}
	}
}

func TestSlimLoRAIncludesHonestyFloor(t *testing.T) {
	t.Parallel()
	prompt := compilePersonaFineTunedSystemPrompt(
		PersonaCardV4{Soul: PersonaSoulLayer{Name: "哈吉米", FirstPersonIdentity: "你是哈吉米"}},
		contentBoundaryPolicy{},
		nil, "", "", "", "", "", true, nil,
	)
	if !strings.Contains(prompt, "诚实底线") {
		t.Fatalf("slimLoRA prompt must include shared honesty floor, got:\n%s", prompt)
	}
}

func TestWorkModeDoesNotRewriteHonestToolAbsence(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	honestReply := "我这边目前无法连接服务器监控 MCP（ohlao-watch），缺少凭据变量，请到「设置 → 集成 → 密钥」补齐后再查。"
	ctx := withTurnMode(context.Background(), TurnModeWork)
	out := rt.finalizeAgentReplyForPersona(
		ctx, "hajimi", "看一下我服务器的情况", "", "", "", "",
		nil, 0, nil,
		runtimeMessagePolicy{MaxReplyChars: 110, MaxReplySentences: 3},
		agentReply{Text: honestReply},
		true,
	)
	if out.Text != honestReply {
		t.Fatalf("work mode modified honest capability reply:\ngot:  %q\nwant: %q", out.Text, honestReply)
	}
}

func TestWorkModeSurfacesMCPDiscoveryFailuresAndBypassesKeywordGates(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	// Point a test MCP server at a closed local port to force deterministic discovery failure.
	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	deadURL := deadSrv.URL
	deadSrv.Close()

	now := mgmtNow()
	if _, err := rt.configStore.db.Exec(`
		INSERT OR REPLACE INTO mcp_servers (id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json, created_at, updated_at)
		VALUES ('ohlao-watch', '基础设施监控', 'http', ?, '', '[]', 'watch_', 1, '{"allowedAuthorities":["admin"],"approvalMode":"auto","timeoutSeconds":5}', ?, ?)
	`, deadURL, now, now); err != nil {
		t.Fatal(err)
	}

	policy := runtimeToolPolicy{
		Authority: "admin",
		Tools: []runtimeTool{
			{
				ID:           "workspace-note",
				Name:         "workspace_note",
				AdapterRef:   "core:workspace_note",
				ApprovalMode: "admin_only",
				RiskLevel:    1,
				InputSchema:  map[string]any{"type": "object"},
			},
		},
		MCPServers: []runtimeMCPServer{
			{
				ID:             "ohlao-watch",
				Name:           "基础设施监控",
				Transport:      "http",
				ToolPrefix:     "watch_",
				ApprovalMode:   "auto",
				TimeoutSeconds: 5,
			},
		},
	}

	// 1. M6: In owner work mode, workspace_note is permitted without magic keywords ("笔记"/"备忘").
	defs := authorizedToolDefinitionsForTurnMode(
		policy, true, "private", "看一下我服务器的情况",
		false, false, false, false, patchSidecarClassification{}, false, TurnModeWork,
	)
	if len(defs) != 1 {
		t.Fatalf("expected work mode to permit admin tool without keyword whitelist, got %d tools", len(defs))
	}

	// 2. M4: MCP discovery failure is returned explicitly instead of swallowed.
	_, _, failures := rt.discoverCoreMCPToolsDetailed(context.Background(), policy, true, "private", "看一下我服务器的情况")
	if len(failures) != 1 || failures[0].ServerID != "ohlao-watch" || strings.TrimSpace(failures[0].Reason) == "" {
		t.Fatalf("expected explicit MCP discovery failure for ohlao-watch, got %+v", failures)
	}
}
