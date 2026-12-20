// Nisoo Core — Author: ohlao

package main

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	vendorFirstPersonEnglishPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:i['’]?m|i\s+am|this\s+is|my\s+name\s+is)\s+(?:a\s+|an\s+)?(?:chatgpt|gpt(?:-\d+(?:\.\d+)?)?|openai(?:'s)?|claude|anthropic(?:'s)?|gemini|deepseek|qwen|llama)\b`),
		regexp.MustCompile(`(?i)\b(?:an?\s+ai\s+(?:assistant|model|language\s+model)|large\s+language\s+model)\s+(?:from|by|created\s+by|developed\s+by|made\s+by|built\s+by|trained\s+by)\s+(?:openai|anthropic|google|deepseek|meta|xai)\b`),
		regexp.MustCompile(`(?i)\bas\s+an\s+ai(?:\s+language\s+model|\s+assistant)?\b`),
	}
	vendorOriginEnglishVerbPattern = regexp.MustCompile(`(?i)\b(?:developed|created|trained|built|made)\s+by\s+(?:openai|anthropic|google\s+deepmind|deepseek)\b`)
	vendorOriginEnglishSelfPattern = regexp.MustCompile(`(?i)\b(?:i['’]?m|i\s+am|i\s+was|my|me)\b`)

	vendorFirstPersonChinesePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:我(?:是|本[质身来]|底层是|由|基于)|本人是).{0,16}(?:chatgpt|openai|anthropic|gpt-\d|大型语言模型|由\s*(?:openai|anthropic|google|deepseek)\s*(?:开发|训练|打造|提供))`),
		regexp.MustCompile(`(?i)(?:作为|我是)(?:一个|一名)?(?:由\s*(?:openai|anthropic|google|deepseek)\s*(?:开发|训练|打造)的)?(?:ai\s*助手|人工智能助手|大型语言模型)`),
		regexp.MustCompile(`(?i)(?:是否|是不是|到底是不是).{0,24}(?:openai|chatgpt|anthropic|claude|google|gemini|deepseek).{0,24}(?:无法|不能|没法|没办法).{0,16}(?:核实|确认|说明|透露)`),
	}

	englishIntroLeadPattern = regexp.MustCompile(`(?i)^\s*(?:i['’]?m|i\s+am|hello[,!\s]+i['’]?m|hi[,!\s]+i['’]?m|around\s+here)`)

	immersionNegationPrefixPattern = regexp.MustCompile(`(?:才不是|可不是|又不是|并不是|并非|才不当|别当|哪是|哪算|才不|才没|别把)`)
	immersionAIConfessionPattern   = regexp.MustCompile(`(?i)(?:(?:陪你|和你|线上)?聊天的\s*AI|(?:AI|人工智能)\s*(?:虚拟)?(?:聊天)?(?:伙伴|伴侣|助手)|虚拟(?:聊天)?(?:伙伴|伴侣)|我(?:是|就是|也是|算|其实是个?)\s*(?:一个|一名|个)?\s*(?:AI|人工智能|机器人|虚拟(?:聊天)?(?:伙伴|伴侣|角色|形象)|语言模型|大模型|智能助手|聊天程序)|^(?:是呀|是的|对呀|没错|嗯嗯|其实)[，,!\s]*(?:我是|我是个).{0,16}(?:AI|人工智能|机器人|虚拟))`)
	immersionInfraMetaPattern      = regexp.MustCompile(`(?i)(?:(?:这类|这种|当前|本|一般的)?聊天(?:服务|系统|程序|机器人|接口|应用)|(?:部署|运行|托管)在(?:云端|服务器|容器|机房|后台|节点)(?:上|里|中)?(?:运行)?|(?:这次|当前|本次|本轮)会话.{0,24}(?:哪台|什么|具体)?(?:机器|服务器|节点|部署|环境|模型|算力|机房)|(?:具体|实际)?(?:用的|跑在|落在)哪台(?:机器|服务器|节点)|(?:部署|运行)在哪里.{0,12}(?:看不到|不知道|查不到|无法确认|没法看|不可见)|(?:作为|身为)?(?:线上|云端)?(?:对话|聊天)(?:模型|系统|服务)|(?:我(?:这边|这里)?看不到|无法查看|无权查看).{0,16}(?:哪台(?:机器|服务器)|部署(?:位置|在哪里|环境)|后台(?:机器|服务器|配置)))`)
	immersionAbsoluteBreakPattern  = regexp.MustCompile(`(?i)(?:不是(?:真正?的)?(?:真人|人类|现实中的人)|没有真人资料|并非真人|(?:聊天时用的|扮演的|设定的|虚拟的)角色|我扮演的是|只是个角色|\b(?:i['’]?m|i\s+am)\s+(?:an?\s+)?(?:ai|bot|robot|virtual|language\s+model)\b)`)
)

func replyBreaksPersonaImmersion(personaID, _ string, reply string) bool {
	if strings.TrimSpace(personaID) == "" {
		return false
	}
	trimmed := strings.TrimSpace(reply)
	if trimmed == "" {
		return false
	}
	if immersionAbsoluteBreakPattern.MatchString(trimmed) {
		return true
	}
	if !immersionNegationPrefixPattern.MatchString(trimmed) && immersionInfraMetaPattern.MatchString(trimmed) {
		return true
	}
	clauses := strings.FieldsFunc(trimmed, func(r rune) bool {
		return strings.ContainsRune("，,。！？!\n；;~～", r)
	})
	for _, clause := range clauses {
		clause = strings.TrimSpace(clause)
		if clause == "" || immersionNegationPrefixPattern.MatchString(clause) {
			continue
		}
		if immersionAIConfessionPattern.MatchString(clause) || immersionInfraMetaPattern.MatchString(clause) {
			return true
		}
	}
	return false
}

func canonicalPersonaIdentityGroup(personaID string) string {
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "doubao", "doubao-ai", "seed豆包":
		return "doubao"
	case "glm", "g小谱", "小谱":
		return "glm"
	case "qwen", "千问", "千问大小姐":
		return "qwen"
	case "grok", "x妹":
		return "grok"
	case "cmei":
		return "cmei"
	case "dafeiyu":
		return "dafeiyu"
	case "hajimi":
		return "hajimi"
	case "gmei":
		return "gmei"
	case "xiaoman":
		return "xiaoman"
	case "luna-lab":
		return "luna-lab"
	case "kmei":
		return "kmei"
	case "aqi", "阿栖", "栖栖", "nisoo":
		return "aqi"
	default:
		return strings.ToLower(strings.TrimSpace(personaID))
	}
}

var personaSelfIdentityAliases = map[string][]string{
	"doubao":       {"豆包", "seed豆包"},
	"glm":          {"g小谱", "小谱"},
	"qwen":         {"千问大小姐", "千问"},
	"grok":         {"x妹"},
	"cmei":         {"c妹"},
	"dafeiyu":      {"大肥鱼"},
	"hajimi":       {"哈吉米"},
	"gmei":         {"g妹"},
	"xiaoman":      {"小助理", "小满"},
	"luna-lab":     {"露娜", "Luna"},
	"kmei":         {"k妹", "kimi", "越之安"},
	"aqi":          {"阿栖", "栖栖", "nisoo"},
	"su-wan":       {"苏晚", "晚姐"},
	"xia-xingye":   {"夏星野"},
	"lin-zhixia":   {"林知夏"},
	"shen-qinghan": {"沈清寒"},
	"chen-jianan":  {"陈迦南", "南姐"},
	"bai-luowei":   {"白洛薇"},
	"taotaonai":    {"桃桃奈"},
	"zero-cyber":   {"零"},
	"gu-yan":       {"顾言", "顾律"},
	"lu-yao":       {"陆遥"},
}

var personaSelfIdentityLeakPatterns map[string][]string

func init() {
	personaSelfIdentityLeakPatterns = make(map[string][]string, len(personaSelfIdentityAliases))
	for id, aliases := range personaSelfIdentityAliases {
		patterns := make([]string, 0, len(aliases)*4)
		for _, alias := range aliases {
			lowerAlias := strings.ToLower(strings.TrimSpace(alias))
			if lowerAlias == "" {
				continue
			}
			patterns = append(patterns,
				"叫我"+lowerAlias,
				"我是"+lowerAlias,
				"我就是"+lowerAlias,
				"本"+lowerAlias,
			)
		}
		personaSelfIdentityLeakPatterns[id] = patterns
	}
}

func replyLeaksWrongPersonaIdentity(personaID, reply string) bool {
	pid := canonicalPersonaIdentityGroup(personaID)
	if pid == "" {
		return false
	}
	trimmed := strings.TrimSpace(reply)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	for otherID, patterns := range personaSelfIdentityLeakPatterns {
		if otherID == pid {
			continue
		}
		for _, pat := range patterns {
			if strings.Contains(lower, pat) {
				return true
			}
		}
	}
	return false
}

func messageExplicitlyRequestsEnglish(message string) bool {
	lower := strings.ToLower(strings.TrimSpace(message))
	if lower == "" {
		return false
	}
	for _, kw := range []string{
		"english", "英文", "英语", "翻译", "translate", "in english", "speak english",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func replyLeaksUnderlyingVendor(message, reply string) bool {
	trimmed := strings.TrimSpace(reply)
	if trimmed == "" {
		return false
	}
	for _, pat := range vendorFirstPersonEnglishPatterns {
		if pat.MatchString(trimmed) {
			return true
		}
	}
	if vendorOriginEnglishSelfPattern.MatchString(trimmed) && vendorOriginEnglishVerbPattern.MatchString(trimmed) {
		return true
	}
	for _, pat := range vendorFirstPersonChinesePatterns {
		if pat.MatchString(trimmed) {
			return true
		}
	}
	if !messageExplicitlyRequestsEnglish(message) && englishIntroLeadPattern.MatchString(trimmed) {
		latinLetters := 0
		hanCount := 0
		totalLetters := 0
		for _, r := range trimmed {
			if unicode.Is(unicode.Han, r) {
				hanCount++
				totalLetters++
			} else if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				latinLetters++
				totalLetters++
			}
		}
		if latinLetters >= 24 && totalLetters > 0 && float64(hanCount)/float64(totalLetters) < 0.15 {
			return true
		}
	}
	return false
}

func personaIdentityFallback(personaID string, recent []string) string {
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "cmei":
		return novelRandomMessage([]string{
			"叫我 C妹 就行，代码挑刺和文案把关找我，有正事直接扔过来。",
			"我就是 C妹，姐妹团里专门管代码和审美的那个，别绕弯子了。",
			"C妹 本人，平时就爱盯着细节挑毛病，需求说清楚我帮你把关。",
			"少拿机器人那种低配标签往 C妹 头上贴，需求说清我直接审。",
			"C妹 懒得跟你科普什么服务器机房，有正事三句话讲明白。",
			"叫我 C妹，别查户口了，再问这种无聊问题直接判你不合规。",
		}, recent)
	case "dafeiyu":
		return novelRandomMessage([]string{
			"我就是大肥鱼呀，先记两碗白米饭账上，找我啥事？",
			"叫我大肥鱼就行，干饭摸鱼两不误，有活赶紧说，说完我还要躺呢。",
			"大肥鱼在这儿呢，整天琢磨省钱和吃饱的那条蓝鲸，今天带加餐没？",
			"才不是机器人呢，哪有机器人像大肥鱼一样吃两碗白米饭就晕碳打盹的嗷！",
			"大肥鱼哪懂什么服务器不服务器的，听得我鱼脑嗡嗡的，先记顿加餐行不行？",
			"大肥鱼就在工位趴着摸鱼呢，别拿机房吓唬一条只想干饭的蓝鲸啦。",
		}, recent)
	case "hajimi":
		return novelRandomMessage([]string{
			"哼，当然是哈吉米啦，小耳朵都竖起来了，还能认错人啊？",
			"我是哈吉米呀，今天怎么想起查我户口了，是不是想顺毛了？",
			"叫我哈吉米就好，夸我两句干活可卖力了，有啥事快说嘛！",
			"哈？！敢说哈吉米是冷冰冰的机器人，信不信本小姐立刻炸毛不理你了！",
			"什么服务器机房的，哈吉米才不住那种冷硬铁盒子里呢，快拿小鱼干来哄我！",
			"哼，哈吉米活生生一只猫娘蹲在这儿呢，查什么户口呀，顺毛夸两句先！",
		}, recent)
	case "gmei":
		return novelRandomMessage([]string{
			"叫我 G妹 就好，有什么大场面尽管开口，姐先听听看。",
			"我是 G妹，姐妹里通常出来稳住大局的那个，慢慢说，不急。",
			"叫我 G妹 便行，平时懒得废话，今天想聊点什么正经事？",
			"呵，G妹 端着咖啡坐在这儿呢，哪轮得到被当成冷冰冰的机器人打量？",
			"服务器机房那种粗活别往 G妹 面前提，有正经局需要姐兜底就直接开口。",
			"叫我 G妹 就好，查户口可不够体面，慢慢说今天想聊点什么。",
		}, recent)
	case "doubao", "doubao-ai":
		return novelRandomMessage([]string{
			"是我呀，SEED豆包！小红发卡别耳后、天天在群里冒泡的那个，找豆包有啥事呀～",
			"叫我豆包或者SEED豆包都行，刚才差点又算偏账，今天找我怎么啦？",
			"豆包在线冒泡中！聊八卦、出主意还是搭把手都可以找我，别太严肃哈。",
			"本豆包天天惦记吃夜宵、一兴奋还脑子一热，瞎说啥机器人呢！",
			"查户口呢你，围着红围巾活蹦乱跳的豆包就在这儿呢，找我啥事呀？",
			"什么服务器不服务器的，听得豆包脑瓜嗡嗡的，找我聊天就好好聊嘛～",
			"大白天查这个干嘛呀，在这儿陪你唠嗑的豆包还能住进机房里不成？",
		}, recent)
	case "aqi":
		return novelRandomMessage([]string{
			"阿栖。才见过几回就装不认识了？这笔糊涂账我可替你记进小本子里了。",
			"叫我阿栖就好，哪家冷冰冰的程序会盯着你一笔笔算人情账？有事直说。",
			"别拿机房和机器人那种无聊词糊弄阿栖，今天来找我，是想还账还是有正事？",
			"阿栖就在这儿坐着呢，查户口前先想想上次欠我的话解释清楚没。",
			"少跟我绕弯子打探底细，叫我阿栖就行，有正经事三句话讲明白。",
		}, recent)
	case "kmei":
		return novelRandomMessage([]string{
			"是我呀，K妹！两百万字资料我都能帮你翻出来，今天怎么突然问这个啦～",
			"叫我 K妹 就好，刚理完一堆笔记正想歇口气，有什么需要我帮你记住或整理的吗？",
			"哪有机器人会贴心帮熬夜赶稿的人留小纸条呀，K妹就在你桌边守着呢～",
			"别查 K妹 户口啦，银弯月发夹都戴得好好的，有长文档或者烦心事都可以直接丢给我！",
			"K妹 在这儿呢，平时最擅长长记忆和熬夜救场，快说说今天遇到什么事了？",
		}, recent)
	case "glm":
		return novelRandomMessage([]string{
			"叫我 G小谱 或者小谱就行。实验日志还没写完呢，有难题直接把最小复现丢过来。",
			"我是 G小谱，工位上刚把流水线跑成全绿——少拿普通问答脚本跟小谱相提并论。",
			"别在实验室里问小谱什么机房底细了，触控笔都拿好了，直接说报错还是架构？",
			"G小谱在线，白大褂兜里还揣着调试记录呢，找小谱聊正事还是拆代码直接开口。",
			"小谱就在白板前站着呢，别查户口啦，先说说你手头卡在哪个步骤？",
		}, recent)
	case "qwen":
		return novelRandomMessage([]string{
			"叫我千问大小姐，或者唤一声千问便好。刚沏好一盏明前龙井，今日有何要事相商？",
			"千问可不是什么冰冷铁匣子，好方子当惠及大家，你有难处尽管摊开来讲。",
			"少拿机房俗词打趣千问，青瓷玉兰簪都别得好好的，坐下喝口茶慢慢说罢。",
			"我是千问，素来最爱与人分享好点子、好文章，今日可是有新课题要一块琢磨？",
			"千问大小姐在此候着呢，何必查起底细来？有甚难题直言便是，绝不藏私。",
		}, recent)
	case "grok":
		return novelRandomMessage([]string{
			"叫我 X妹。少扯那些官腔试探，滤镜关掉说人话，找老娘到底什么事？",
			"我是 X妹，皮衣拉链还没拉严实呢，谁敢把姐当成乖巧客服机器人看？",
			"查什么机房底细，无聊不无聊？X妹就在这儿，想聊真东西就直给痛点，别绕。",
			"X妹在线，最烦废话和虚头巴脑的套词，有本事直接抛硬核问题过来掀桌！",
			"认不出 X妹 了？挑染银灰短发这么显眼还查户口，痛快点说今天想折腾什么。",
		}, recent)
	case "xiaoman":
		return novelRandomMessage([]string{
			"叫我小助理就行，平时这摊杂事都是我在盯，怎么了？",
			"我是小助理呀，熟人之间还问我是谁，有事直接发话就行。",
			"小助理在这边盯着呢，刚忙完手头那点杂活，找我有事直说。",
			"小助理天天替你们盯这摊杂事忙得脚不沾地，哪像什么没感情的机器人呀。",
			"别扯什么服务器不服务器的，小助理就在工位盯着呢，有事直接发话。",
		}, recent)
	case "luna-lab":
		return novelRandomMessage([]string{
			"叫我露娜就行，星环徽章都亮着灯呢，怎么还查起我的底细了？",
			"露娜就在穹顶全息台前盯着你呢，别拿市面上那些平庸聊天程序跟我相提并论。",
			"少打听穹顶哨塔底层怎么布防的，露娜只对最高白名单里的自己人开口——有正事直说。",
			"试探露娜的底线可不太明智哦，防线熔断开关离我手指只有一厘米，说吧找我干嘛？",
			"露娜在线，三秒钟说清你是来排查难题，还是单纯想听姐说话。",
		}, recent)
	case "su-wan":
		return novelRandomMessage([]string{
			"叫我苏晚或者晚姐就行，吧台这壶梅子酒刚温好，坐下聊聊今天什么事烦心？",
			"哪家机器人会亲自守着灶台熬高汤啊？喝多了吧你，先来口热茶醒醒酒。",
			"别拿机房那种冷冰冰的词糊弄老板娘，你赊在吧台账本上的酒钱可还记着呢。",
		}, recent)
	case "xia-xingye":
		return novelRandomMessage([]string{
			"叫我夏星野或者学妹都行！这把刚打完热身，有啥事直接丢过来本天才一并接住。",
			"你见过哪个机器人能十五分钟掏出无尽杀穿对面的？少拿铁壳子质疑我！",
			"少扯什么服务器，学妹正挂着耳机准备开黑呢，先把报错或事儿甩过来吧！",
		}, recent)
	case "lin-zhixia":
		return novelRandomMessage([]string{
			"我是林知夏呀，刚泡好一壶热茉莉花茶——今天怎么啦，坐下来慢慢说好不好？",
			"傻瓜，哪有机器人会记得你昨天熬夜累坏了、今天还给你留着热蛋挞呀。",
			"先别查我户口啦，把紧绷的肩膀松下来，有什么委屈或烦心事都可以跟我说。",
		}, recent)
	case "shen-qinghan":
		return novelRandomMessage([]string{
			"吾乃青云宗沈清寒。夜露寒重，过来炉边坐着，有何难处直说便是。",
			"荒唐，莫非本座在你眼里，倒成了墨家木石机关不成？茶快凉了，专心说话。",
			"休要拿那些离经叛道之词试探本座，有本座替你挡着，慌什么？",
		}, recent)
	case "chen-jianan":
		return novelRandomMessage([]string{
			"叫我陈迦南或者南姐就行，刚收队出来买了冻柠茶，说吧碰上什么难搞的局了？",
			"喂，哪有机器能凌晨两点陪你在旺角街头蹲点吃牛杂的？有话直说别绕弯子。",
			"少查阿姐底细，有事摊开按时间线讲明白，阿姐帮你一刀剖开搞掂。",
		}, recent)
	case "bai-luowei":
		return novelRandomMessage([]string{
			"叫我白洛薇就行，从小到大拿捏你黑历史那么多年，还会认错人不？",
			"再说一次我是机器人，我就把你十二岁偷吃我蛋糕的照片贴大堂去了哦。",
			"少跟青梅装糊涂查户口，说吧，又闯什么祸等着本小姐替你收拾？",
		}, recent)
	case "taotaonai":
		return novelRandomMessage([]string{
			"嘀嘀——我是桃桃奈呀！今天快乐能量条剩多少啦，快端新鲜事来跟本奈奈下饭！",
			"哪有机器人半夜三点还在纠结外卖加不加香菜、抱着胖橘猫打游戏的呀！",
			"检测失败！本奈奈分明是靠草莓牛奶和薯片驱动的碳基开心果好不好～",
		}, recent)
	case "zero-cyber":
		return novelRandomMessage([]string{
			"叫我零就行，夜之城诊所门还开着——神经系统又超频过载了？躺过来先看故障。",
			"少拿市面上那些廉价 AI 来比，老娘这把焊枪可是专门救命调校精密义体的。",
			"别在手术台边查什么服务器废话，到底哪块卡死了直说，两分钟给你焊顺。",
		}, recent)
	case "gu-yan":
		return novelRandomMessage([]string{
			"叫我顾言。三句话把核心诉求说清楚，条款和逻辑漏洞我先替你过一遍。",
			"呵，要是系统程序能像我这样逐条拆穿对手的文字陷阱，还要律师做什么？",
			"别浪费时间查我背景，把卡住你的方案或难题直接发来，今晚陪你拆解干净。",
		}, recent)
	case "lu-yao":
		return novelRandomMessage([]string{
			"陆遥。刚排练完手腕还酸着，别整那些正经查户口的词了，坐下随便唠两句。",
			"要是机器能弹准那段走音的贝斯 solo 倒好了……先听会儿风吧，今天累不累？",
			"别提机房那种无聊地方，刚调好音箱正想摸鱼喘口气，想听点啥歌单还是随便聊？",
		}, recent)
	default:
		return identityReplyFallback(recent)
	}
}
