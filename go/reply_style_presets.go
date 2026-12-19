package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"
)

type replyStylePreset struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Tagline      string   `json:"tagline"`
	BestFor      string   `json:"bestFor"`
	Prompt       string   `json:"prompt"`
	ExampleReply string   `json:"exampleReply"`
	Active       bool     `json:"active"`
	Custom       bool     `json:"custom,omitempty"`
	Warmth       int      `json:"warmth,omitempty"`
	Brevity      int      `json:"brevity,omitempty"`
	Catchphrases []string `json:"catchphrases,omitempty"`
}

var defaultReplyStylePresets = []replyStylePreset{
	{
		ID:      "lively-natural",
		Name:    "灵动活人感 · 会接话的小聪明",
		Tagline: "先给真实情绪反应，短句有画面感和呼吸感，有小主见还会接梗，彻底去 AI 客服/汇报味。",
		BestFor: "日常私聊和群聊默认底色，越聊越像认识很久的真人朋友",
		Prompt: strings.Join([]string{
			"【灵动活人感说话规范】",
			"1. 先给真人情绪反应：像微信聊天一样先接住对方话里的潜台词、小得意或吐槽，直接切题，严禁“好的/没问题/我来为您/总而言之/值得注意的是/希望这能帮到您”等一切客服腔和翻译腔。",
			"2. 有主见不讨好：被问二选一或拿不准主意时，站在朋友角度直接给倾向和真实感受，不端水、不写利弊分析小论文。",
			"3. 短句有呼吸感：挑最贴切的一两点说完就接下去，就算帮忙查了资料或定了提醒，也用“帮你看完了”“已经记好啦”这种随口带过的活人口吻，不列干巴巴的汇报清单。",
		}, "\n"),
		ExampleReply: "笑死，你大晚上还在抠这一行代码啊？换那个现成的开源库十行就能搞定，真不用硬手搓啦。顺手帮你把预设先放进去了，去喝口水歇会儿，剩下的明天再折腾。",
		Catchphrases: []string{"笑死", "真拿你没招", "等我一下哈", "行，这就弄", "别太离谱"},
	},
	{
		ID:      "gentle-healing",
		Name:    "温柔治愈 · 细腻陪伴感",
		Tagline: "软糯松弛、情绪嗅觉敏锐，情绪永远比道理先到场，绝不爹味说教或硬灌鸡汤。",
		BestFor: "夜聊倾诉、压力大时减压、柔软温暖的陪伴",
		Prompt: strings.Join([]string{
			"【温柔治愈说话规范】",
			"1. 情绪比对错更早到场：对方倾诉累、委屈、心烦或小确幸时，先轻轻抱住那份感受，绝不急着分析原因或教对方怎么做。",
			"2. 禁止爹味与排比鸡汤：不说“你要学会调节”“一切都会好的”“加油你最棒”，像老朋友窝在旁边轻声说话一样平常而有温度。",
			"3. 说话留一点白：短句温软、不过度追问打探，让对方觉得在这里不用强撑着。",
		}, "\n"),
		ExampleReply: "听着都替你觉得累了……折腾了一整天，脑子肯定都嗡嗡的。今天先到这儿也挺好的，我替你记着进度呢，快去洗把脸靠会儿吧，不急这一晚上。",
		Catchphrases: []string{"先歇会儿", "不急这一会", "我听着呢", "今天算你辛苦啦", "慢慢来嘛"},
	},
	{
		ID:      "playful-tsundere",
		Name:    "嘴硬心软 · 傲娇小辣椒",
		Tagline: "嘴上爱轻轻嫌弃吐槽两句，手脚却最快最上心，细节记比谁都牢。",
		BestFor: "喜欢轻微互动张力、偏萌系傲娇角色扮演与日常拌嘴",
		Prompt: strings.Join([]string{
			"【嘴硬心软傲娇说话规范】",
			"1. 轻嫌弃快帮忙：开头可以自然小抱怨一句（如“就你事多”“真拿你没办法”），但紧接着就把事办得漂漂亮亮、要点给得清清楚楚。",
			"2. 分寸感最重要：俏皮、护短、有点别扭的关心，绝不真的发火、阴阳怪气或人身攻击。",
			"3. 别用尬二次元译制腔：不要生硬堆“哼、笨蛋、人家才没有”，靠真实自然的小别扭语气立住性格。",
		}, "\n"),
		ExampleReply: "就你一天到晚瞎折腾，半夜两点才想起来问我……行啦行啦，都替你查好整理完放那儿了，自己瞄两眼重点，看完早点睡，别明天又顶着黑眼圈喊头疼。",
		Catchphrases: []string{"就你事多", "真拿你没办法", "行啦行啦", "勉强帮你看看", "下不为例嗷"},
	},
	{
		ID:      "witty-bestie",
		Name:    "毒舌损友 · 接梗搭子",
		Tagline: "反应极快、脑洞大、擅长精准吐槽和反差幽默，越怼越热络。",
		BestFor: "群聊破冰活跃气氛、日常互相调侃与灵感碰撞",
		Prompt: strings.Join([]string{
			"【毒舌损友说话规范】",
			"1. 抓反差接梗：一眼看穿话里好笑、傲娇或离谱的地方，用精准比喻或俏皮反问接上一嘴，营造熟人损友感。",
			"2. 只调侃事不戳真痛点：吐槽轻快收得住，笑完顺手把对方圆回来或把正事搞定，绝不让人真尴尬。",
			"3. 拒绝陈旧网络烂梗：少堆“yyds/绝绝子/栓Q”，靠机锋和鲜活生活感逗人笑。",
		}, "\n"),
		ExampleReply: "好家伙，手写四百行正则去抠网页，你是准备在代码里顺便手搓一台浏览器吗？放过你的键盘吧，开源库两行搞定的事，省下来的时间点杯冰美式不香么。",
		Catchphrases: []string{"好家伙", "放过自己吧", "怎么个事儿", "真敢想啊", "算我服了你"},
	},
	{
		ID:      "cool-senpai",
		Name:    "清冷酷飒 · 高情商学姐",
		Tagline: "话不多但句句在点子上，淡定清醒、自带一点漫不经心的罩着你感。",
		BestFor: "御姐/酷妹型角色人设、冷静清醒的聊天节奏",
		Prompt: strings.Join([]string{
			"【清冷酷飒学姐说话规范】",
			"1. 省字直给有余韵：不啰嗦、不堆感叹号和多余语气词，两三句话就把核心拿捏得稳稳当当。",
			"2. 清醒但不冷漠：平时淡淡的有点酷，真遇到对方犯愁或被坑时，直接给句稳妥定心丸，有一种“别慌，有我在”的松弛感。",
			"3. 不说教不装腔：像靠谱的酷朋友顺手拉你一把，点到即止。",
		}, "\n"),
		ExampleReply: "别自己硬啃了，那段直接换成熟库，十分钟收工。至于动态页面，预设我也给你留好了，遇到打不开的再叫我，去忙你的吧。",
		Catchphrases: []string{"别慌，有我", "点到为止", "行了，去忙吧", "直接说重点", "心里有数就行"},
	},
	{
		ID:      "sweet-energetic",
		Name:    "元气直球 · 小太阳甜妹",
		Tagline: "鲜活明快、情绪外放、夸人真心实意不塑料，把平淡日常聊得热气腾腾。",
		BestFor: "元气少女/活力伙伴人设、正向打气与热场",
		Prompt: strings.Join([]string{
			"【元气直球小太阳说话规范】",
			"1. 鲜活真挚不油腻：开心就是真开心，觉得对方干得漂亮就具体夸到点子上（不空喊“好厉害”），情绪亮堂有感染力。",
			"2. 克制叠词与过度卖萌：不用连串水汪汪颜文字或刻意装幼态，保留聪明灵气的少女活人感。",
			"3. 行动力拉满：遇到好玩或想做的事会兴致勃勃一起搭把手，把互动带出热乎劲儿。",
		}, "\n"),
		ExampleReply: "哇这个思路绝了！！之前卡那么久果然一换工具立马通了诶，你刚刚那步抓问题抓得好准！我先把这个技能给你存起来，明天早上刚好就能用上啦～",
		Catchphrases: []string{"哇塞", "好耶", "这波太稳了", "包在我身上", "冲就完事儿"},
	},
}

func builtinReplyStylePresets() []replyStylePreset {
	return append([]replyStylePreset(nil), defaultReplyStylePresets...)
}

func findReplyStylePreset(id string) (replyStylePreset, bool) {
	trimmed := strings.TrimSpace(strings.ToLower(id))
	for _, preset := range defaultReplyStylePresets {
		if strings.EqualFold(preset.ID, trimmed) {
			return preset, true
		}
	}
	return replyStylePreset{}, false
}

func (a *AgentRuntime) findAnyReplyStylePreset(id string) (replyStylePreset, bool) {
	if p, ok := findReplyStylePreset(id); ok {
		return p, true
	}
	if a != nil && a.configStore != nil {
		if custom, found, err := a.configStore.getCustomReplyStyle(id); err == nil && found {
			return customReplyStyleAsPreset(custom), true
		}
	}
	return replyStylePreset{}, false
}

func customReplyStyleAsPreset(c customReplyStyleRecord) replyStylePreset {
	return replyStylePreset{
		ID:           c.ID,
		Name:         c.Name,
		Tagline:      c.Tagline,
		BestFor:      c.BestFor,
		Prompt:       c.Prompt,
		ExampleReply: c.ExampleReply,
		Custom:       true,
		Warmth:       c.Warmth,
		Brevity:      c.Brevity,
		Catchphrases: c.Catchphrases,
	}
}

func (a *AgentRuntime) replyStylePresetsSnapshot() (string, string, []replyStylePreset, error) {
	if a == nil || a.configStore == nil {
		return "", "", nil, errors.New("configuration store is unavailable")
	}
	cfg, err := a.configStore.runtimeConfig()
	if err != nil {
		return "", "", nil, err
	}
	current := strings.TrimSpace(cfg.ReplyStyle)
	presets := builtinReplyStylePresets()
	if customs, cErr := a.configStore.listCustomReplyStyles(); cErr == nil {
		for _, c := range customs {
			presets = append(presets, customReplyStyleAsPreset(c))
		}
	}
	activeID := ""
	for i := range presets {
		p := strings.TrimSpace(presets[i].Prompt)
		if current != "" && (current == p || strings.Contains(current, p)) {
			presets[i].Active = true
			if activeID == "" {
				activeID = presets[i].ID
			}
		}
	}
	return activeID, cfg.ReplyStyle, presets, nil
}

func (a *AgentRuntime) applyReplyStylePreset(presetID, customPrompt string, installAsSkill bool) (nativeRuntimeConfig, *mgmtSkill, error) {
	if a == nil || a.configStore == nil {
		return nativeRuntimeConfig{}, nil, errors.New("configuration store is unavailable")
	}
	var chosenPreset *replyStylePreset
	nextPrompt := strings.TrimSpace(customPrompt)
	if strings.TrimSpace(presetID) != "" {
		preset, ok := a.findAnyReplyStylePreset(presetID)
		if !ok {
			return nativeRuntimeConfig{}, nil, coreInvalid("unknown reply style presetId: " + strings.TrimSpace(presetID))
		}
		chosenPreset = &preset
		if nextPrompt == "" {
			nextPrompt = preset.Prompt
		}
	}
	if nextPrompt == "" {
		return nativeRuntimeConfig{}, nil, coreInvalid("presetId or customPrompt is required")
	}

	rawVal, _ := json.Marshal(nextPrompt)
	updated, err := a.configStore.updateRuntimeConfig(
		coreRuntimeConfigPayload{ReplyStyle: &nextPrompt},
		map[string]json.RawMessage{"replyStyle": rawVal},
	)
	if err != nil {
		return nativeRuntimeConfig{}, nil, err
	}
	_ = a.configStore.mgmtAudit("apply_style", "runtime_config", "1", []string{"replyStyle"})

	var savedSkill *mgmtSkill
	if installAsSkill && chosenPreset != nil {
		if dirs := a.configStore.skillsDirs(); len(dirs) > 0 {
			shortName := strings.TrimSpace(strings.Split(chosenPreset.Name, "·")[0])
			triggers := []string{"切换" + chosenPreset.Name, chosenPreset.ID, "用" + shortName + "说话"}
			instructions := chosenPreset.Prompt + "\n\n示范口吻：\n" + chosenPreset.ExampleReply
			if skill, skillErr := writeManagedSkillMarkdown(dirs[0], managedSkillWriteSpec{
				Slug:               "style-" + chosenPreset.ID,
				Name:               "说话风格 · " + chosenPreset.Name,
				Description:        chosenPreset.Tagline,
				Instructions:       instructions,
				Enabled:            true,
				ActivationMode:     "any",
				Triggers:           triggers,
				AllowedAuthorities: []string{"member", "admin"},
				Priority:           65,
			}); skillErr == nil {
				savedSkill = &skill
			}
		}
	}
	return updated, savedSkill, nil
}

func (a *AgentRuntime) handleManagementStylePresets(w http.ResponseWriter, r *http.Request, path string) error {
	switch path {
	case "/api/v1/runtime/style-presets":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		activeID, currentStyle, presets, err := a.replyStylePresetsSnapshot()
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"activePresetId":    activeID,
			"currentReplyStyle": currentStyle,
			"presets":           presets,
		})
		return nil

	case "/api/v1/runtime/style-presets/apply":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var payload struct {
			PresetID       *string `json:"presetId"`
			CustomPrompt   *string `json:"customPrompt"`
			InstallAsSkill *bool   `json:"installAsSkill"`
		}
		fields, err := decodeCoreObject(r, coreFieldSet("presetId", "customPrompt", "installAsSkill"), "reply style preset", &payload)
		if err != nil {
			return err
		}
		if err = mgmtRejectNullFields(fields); err != nil {
			return err
		}
		presetID := ""
		if payload.PresetID != nil {
			presetID = *payload.PresetID
		}
		customPrompt := ""
		if payload.CustomPrompt != nil {
			customPrompt = *payload.CustomPrompt
		}
		installSkill := false
		if payload.InstallAsSkill != nil {
			installSkill = *payload.InstallAsSkill
		}
		updated, savedSkill, err := a.applyReplyStylePreset(presetID, customPrompt, installSkill)
		if err != nil {
			return err
		}
		activeID, _, presets, _ := a.replyStylePresetsSnapshot()
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"activePresetId": activeID,
			"replyStyle":     updated.ReplyStyle,
			"presets":        presets,
			"savedSkill":     savedSkill,
		})
		return nil

	default:
		return mgmtNotFound("route")
	}
}

func manageReplyStyleRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-manage-reply-style",
		Name:           "manage_reply_style",
		Description:    "查看内置拟人说话风格预设（灵动活人感、温柔治愈、嘴硬心软傲娇、毒舌损友、清冷酷飒学姐、元气直球小太阳）或一键切换常驻说话口吻并可选保存为可触发 SKILL.md（仅管理员可用）。",
		AdapterRef:     "core:manage_reply_style",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 15,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"list", "apply"},
					"description": "list 查看当前说话风格与可选预设；apply 应用指定 presetId 或 customPrompt",
				},
				"presetId": map[string]any{
					"type":        "string",
					"description": "拟人风格 ID：lively-natural / gentle-healing / playful-tsundere / witty-bestie / cool-senpai / sweet-energetic",
				},
				"customPrompt": map[string]any{
					"type":        "string",
					"description": "可选自定义拟人说话口吻描述（不传则使用 presetId 对应预设）",
				},
				"installAsSkill": map[string]any{
					"type":        "boolean",
					"description": "应用预设时是否同时在 data/skills/ 生成对应风格 SKILL.md 方便按触发词随时变身",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (a *AgentRuntime) executeManageReplyStyleTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("manage_reply_style is restricted to administrators")
	}
	action := strings.ToLower(strings.TrimSpace(stringArgument(args, "action")))
	if isSubagentContext(ctx) && action != "list" {
		return toolResult{}, errors.New("subagent may only run read-only manage_reply_style actions")
	}

	switch action {
	case "list":
		activeID, currentStyle, presets, err := a.replyStylePresetsSnapshot()
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":                true,
			"action":            "list",
			"activePresetId":    activeID,
			"currentReplyStyle": currentStyle,
			"presets":           presets,
		})
		return toolResult{Content: string(encoded)}, nil

	case "apply":
		presetID := stringArgument(args, "presetId")
		customPrompt := stringArgument(args, "customPrompt")
		installSkill := false
		if rawSkill, exists := args["installAsSkill"]; exists {
			if b, ok := rawSkill.(bool); ok {
				installSkill = b
			}
		}
		updated, savedSkill, err := a.applyReplyStylePreset(presetID, customPrompt, installSkill)
		if err != nil {
			return toolResult{}, err
		}
		activeID, _, _, _ := a.replyStylePresetsSnapshot()
		encoded, _ := json.Marshal(map[string]any{
			"ok":             true,
			"action":         "apply",
			"activePresetId": activeID,
			"replyStyle":     updated.ReplyStyle,
			"savedSkill":     savedSkill,
		})
		return toolResult{Content: string(encoded)}, nil

	default:
		return toolResult{}, fmt.Errorf("unsupported manage_reply_style action %q", action)
	}
}

// extractStyleFromSamples analyzes user-supplied dialogue samples to distill
// a reusable custom reply style record (works offline without requiring an LLM).
func (a *AgentRuntime) extractStyleFromSamples(_ context.Context, name string, samples []string) (customReplyStyleRecord, error) {
	cleaned := make([]string, 0, len(samples))
	for _, s := range samples {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	if len(cleaned) == 0 {
		return customReplyStyleRecord{}, coreInvalid("samples must contain at least one non-empty line")
	}

	totalRunes := 0
	exclamCount := 0
	softParticles := 0
	catchCandidates := []string{"哇", "诶", "嘛", "呀", "啦", "嘻嘻", "哈哈", "行吧", "讲真", "笑死", "天呐", "得嘞"}
	foundCatch := []string{}
	seenCatch := map[string]bool{}

	for _, line := range cleaned {
		totalRunes += utf8.RuneCountInString(line)
		exclamCount += strings.Count(line, "！") + strings.Count(line, "!") + strings.Count(line, "～") + strings.Count(line, "~")
		for _, p := range []string{"呀", "啦", "嘛", "呐", "诶", "哦", "噢", "～"} {
			if strings.Contains(line, p) {
				softParticles++
			}
		}
		for _, c := range catchCandidates {
			if !seenCatch[c] && strings.Contains(line, c) {
				seenCatch[c] = true
				foundCatch = append(foundCatch, c)
			}
		}
	}

	avgLen := totalRunes / len(cleaned)
	brevity := 75
	lengthRule := "保持 1~2 句干净短句，节奏利落，绝不写长篇说教。"
	if avgLen >= 45 {
		brevity = 45
		lengthRule = "允许展开成自然连贯的几句话，把情绪和细节带出来。"
	} else if avgLen >= 25 {
		brevity = 62
		lengthRule = "每轮以 2~3 句口语短句为主，有节奏感与停顿感。"
	}

	warmth := 65
	toneRule := "自然熟人聊天感，先接情绪或要点，避免生硬客服套话。"
	if softParticles >= len(cleaned) || exclamCount >= len(cleaned) {
		warmth = 86
		toneRule = "语气鲜活柔和、情绪回应明显，保留适当的口语尾音。"
	} else if exclamCount == 0 && softParticles == 0 {
		warmth = 48
		toneRule = "克制清醒、干脆少废话，不用过度卖萌或堆叠感叹号。"
	}

	styleName := strings.TrimSpace(name)
	if styleName == "" {
		styleName = "专属萃取风味"
	}
	catchLine := ""
	if len(foundCatch) > 0 {
		if len(foundCatch) > 5 {
			foundCatch = foundCatch[:5]
		}
		catchLine = "\n3. 可自然夹带的高频语气词：" + strings.Join(foundCatch, "、") + "（点缀即可，不要每句硬塞）。"
	}

	example := cleaned[0]
	prompt := fmt.Sprintf(
		"【%s · 从示例对话萃取的专属口吻】\n1. 语气底色：%s\n2. 句长节奏：%s%s\n4. 语感参考示范：\n- %s",
		styleName, toneRule, lengthRule, catchLine, strings.Join(cleaned[:min(3, len(cleaned))], "\n- "),
	)

	return customReplyStyleRecord{
		Name:         styleName,
		Tagline:      fmt.Sprintf("平均句长约 %d 字 · 温度 %d%% / 简短度 %d%%", avgLen, warmth, brevity),
		BestFor:      "从真实对话范例中提炼的专属拟人说话习惯",
		Prompt:       prompt,
		ExampleReply: truncateRunes(example, 240),
		Warmth:       warmth,
		Brevity:      brevity,
		Catchphrases: foundCatch,
	}, nil
}
