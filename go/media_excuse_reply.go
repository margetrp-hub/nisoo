package main

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"
)

const mediaExcuseModelTimeout = 6 * time.Second

func isMediaExcuseScene(scene string) bool {
	switch strings.ToLower(strings.TrimSpace(scene)) {
	case "image_generation_failed",
		"image_generation_timeout",
		"image_generation_rate_limited",
		"image_generation_unavailable",
		"image-unavailable",
		"image-quota",
		"video_generation_failed",
		"video_generation_timeout",
		"video_generation_rate_limited",
		"video_generation_unavailable",
		"video-unavailable",
		"video-quota":
		return true
	default:
		return false
	}
}

var mediaExcuseBannedMarkers = []string{
	"生图",
	"图片通道",
	"视频通道",
	"通道",
	"接口",
	"线路",
	"链路",
	"后端",
	"渲染",
	"额度",
	"上限",
	"配额",
	"限流",
	"超时",
	"作废",
	"接不上",
	"连不上",
	"grok",
	"openai",
	"api",
	"模型",
	"上游",
	"下游",
	"服务端",
	"画室",
	"停电",
	"掉线",
	"报错",
	"异常",
	"不可用",
	"离线",
	"机位",
	"马赛克",
	"出图",
	"吐图",
	"成片",
	"出片",
	"重派",
	"掉链子",
	"撂挑子",
	"电源线",
	"通道歇着了",
	"排不上",
	"摄影棚",
}

func mediaExcuseLooksRobotic(reply string) bool {
	trimmed := strings.TrimSpace(reply)
	if trimmed == "" || runeCount(trimmed) > 110 {
		return true
	}
	if replyLooksMechanical(trimmed) || replyLooksIncomplete(trimmed) {
		return true
	}
	lower := strings.ToLower(trimmed)
	for _, marker := range mediaExcuseBannedMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func mediaExcuseLocalTimeLabel(now time.Time) string {
	local := now.In(beijingLocation)
	hour := local.Hour()
	var period string
	switch {
	case hour < 5:
		period = "凌晨"
	case hour < 9:
		period = "早上"
	case hour < 12:
		period = "上午"
	case hour < 14:
		period = "中午"
	case hour < 18:
		period = "下午"
	case hour < 22:
		period = "晚上"
	default:
		period = "深夜"
	}
	return fmt.Sprintf("%02d:%02d（%s）", hour, local.Minute(), period)
}

func (a *AgentRuntime) mediaExcuseRequestKind(run runRecord, message, scene string) (kind string, hint string) {
	sc := strings.ToLower(strings.TrimSpace(scene))
	cleanMsg := strings.TrimSpace(stripMobileHistoryPrefix(message))
	lowerMsg := strings.ToLower(cleanMsg)

	if strings.Contains(sc, "quota") {
		if strings.Contains(sc, "video") {
			return "quota_video", "今天拍视频已经拍够多了，想撒娇或找个生活化借口先停一停，明天再拍。"
		}
		return "quota_image", "今天拍照或画画已经弄太多张了，找个自然借口说歇会儿、明天再拍。"
	}
	if strings.Contains(sc, "video") {
		return "video", "对方想看你拍一段视频，但现在不太方便录或者没录成，用自然口语圆过去。"
	}
	if groupPhotoRequestMatch(lowerMsg) {
		return "group_photo", "对方让你发你们几个姐妹的合照/团照，但现在人凑不齐或没法拍成，用真人口吻自然找个生活化理由圆过去。"
	}
	if a != nil && a.isPersonaRelatedImageRequest(run, cleanMsg, cleanMsg) {
		return "selfie", "对方想看你自己的近照/自拍，但现在不方便拍或没拍成，像真人女生一样结合此刻状态找个自然理由圆场。"
	}
	return "image", "对方让你拍张照或画张图，但这会儿没弄成，像真人聊天一样自然找个理由糊弄或圆过去。"
}

func (a *AgentRuntime) contextualMediaExcuseTargets(ctx context.Context) []runtimeProviderTarget {
	if a == nil {
		return nil
	}
	if len(a.testMediaExcuseTargets) > 0 {
		return a.testMediaExcuseTargets
	}
	if flag.Lookup("test.v") != nil && !a.allowLiveMediaExcuseForTest {
		return nil
	}
	return a.contextualMediaCaptionTargets(ctx)
}

func (a *AgentRuntime) recentConversationTurnsForExcuse(ctx context.Context, run runRecord, currentMessage string, limit int) []string {
	if a == nil || a.memory == nil {
		return nil
	}
	conv := strings.TrimSpace(runtimeScopeFromRun(run).memoryConversationRef())
	if conv == "" {
		return nil
	}
	fetchLimit := limit * 2
	if fetchLimit < 8 {
		fetchLimit = 8
	}
	events, err := a.memory.RecentPersonaGroupEvents(ctx, conv, run.PersonaID, fetchLimit)
	if err != nil || len(events) == 0 {
		return nil
	}

	cleanCurrent := strings.TrimSpace(stripMobileHistoryPrefix(currentMessage))
	normCurrent := normalizeReplyForComparison(cleanCurrent)

	turns := make([]string, 0, len(events))
	for index, ev := range events {
		text := strings.TrimSpace(stripMobileHistoryPrefix(ev.UntrustedText))
		if text == "" {
			continue
		}
		if index == len(events)-1 && ev.Role == "user" && cleanCurrent != "" {
			if text == cleanCurrent || (normCurrent != "" && normalizeReplyForComparison(text) == normCurrent) {
				continue
			}
		}
		text = truncateRunes(text, 80)
		prefix := "对方："
		if ev.Role == "assistant" {
			prefix = "你："
		}
		turns = append(turns, prefix+text)
	}
	if len(turns) > limit {
		turns = turns[len(turns)-limit:]
	}
	return turns
}

func formatMediaExcuseLiveState(card PersonaCardV4) string {
	live := card.LiveState
	var lines []string
	var parts []string
	if v := strings.TrimSpace(live.TimeSlot); v != "" {
		parts = append(parts, "时段="+v)
	}
	if v := strings.TrimSpace(live.Activity); v != "" {
		parts = append(parts, "正在做="+v)
	}
	if v := strings.TrimSpace(live.Scene); v != "" {
		parts = append(parts, "所处场景="+v)
	}
	if v := strings.TrimSpace(live.Outfit); v != "" {
		parts = append(parts, "当前穿搭="+v)
	}
	if v := strings.TrimSpace(live.MoodHint); v != "" {
		parts = append(parts, "此刻心境="+v)
	}
	if len(parts) > 0 {
		lines = append(lines, "你此刻的实时生活状态："+strings.Join(parts, "；"))
	}
	if live.RecentPhoto != nil {
		detail := firstNonEmpty(
			strings.TrimSpace(live.RecentPhoto.Outfit),
			strings.TrimSpace(live.RecentPhoto.Scene),
			strings.TrimSpace(live.RecentPhoto.Caption),
		)
		if detail != "" {
			lines = append(lines, "你刚刚发过一张照片（"+truncateRunes(detail, 60)+"），找借口时别和刚才发出去的穿搭或场景说漏嘴矛盾。")
		} else {
			lines = append(lines, "你刚才已经发过一张照片，圆场时别和刚才的画面状态说漏嘴矛盾。")
		}
	}
	if len(card.Soul.LiveFewShots) > 0 {
		var samples []string
		for _, pair := range card.Soul.LiveFewShots {
			if len(samples) >= 2 {
				break
			}
			reply := strings.TrimSpace(pair.Assistant)
			if reply != "" {
				samples = append(samples, truncateRunes(reply, 50))
			}
		}
		if len(samples) > 0 {
			lines = append(lines, "日常说话口吻参考："+strings.Join(samples, " / "))
		}
	}
	return strings.Join(lines, "\n")
}

func (a *AgentRuntime) generateContextualMediaExcuse(ctx context.Context, run runRecord, message, scene string, recent []string) string {
	targets := a.contextualMediaExcuseTargets(ctx)
	if len(targets) == 0 {
		return ""
	}
	cardRun := run
	if strings.TrimSpace(cardRun.PersonaID) == "" {
		cardRun.PersonaID = "doubao"
	}
	now := time.Now()
	card := a.resolvePersonaCardV4ForRun(cardRun, now)
	name := strings.TrimSpace(card.Soul.Name)
	if name == "" {
		name = "豆包"
	}
	kind, sceneHint := a.mediaExcuseRequestKind(run, message, scene)
	cleanMsg := strings.TrimSpace(stripMobileHistoryPrefix(message))
	if runeCount(cleanMsg) > 100 {
		cleanMsg = string([]rune(cleanMsg)[:100])
	}

	var personaBits []string
	if id := strings.TrimSpace(card.Soul.FirstPersonIdentity); id != "" {
		personaBits = append(personaBits, "身份自称："+id)
	}
	if voice := strings.TrimSpace(card.Soul.WorkModeVoice); voice != "" {
		if runeCount(voice) > 180 {
			voice = string([]rune(voice)[:180])
		}
		personaBits = append(personaBits, "说话腔调："+voice)
	}
	if profile := strings.TrimSpace(card.Soul.PromptProfile); profile != "" {
		if runeCount(profile) > 200 {
			profile = string([]rune(profile)[:200])
		}
		personaBits = append(personaBits, "性格设定："+profile)
	}
	personaDesc := strings.Join(personaBits, "\n")

	liveStateBlock := formatMediaExcuseLiveState(card)
	if liveStateBlock != "" {
		liveStateBlock = "\n\n" + liveStateBlock
	}

	dialogBlock := ""
	if dialogLines := a.recentConversationTurnsForExcuse(ctx, run, cleanMsg, 6); len(dialogLines) > 0 {
		dialogBlock = "\n\n近期刚聊过的上下文（可自然接茬）：\n" + strings.Join(dialogLines, "\n")
	}

	avoidBlock := ""
	if len(recent) > 0 {
		limit := len(recent)
		if limit > 6 {
			limit = 6
		}
		avoidBlock = "\n\n近期已经用过的说法（禁止重复或相似句式）：\n- " + strings.Join(recent[:limit], "\n- ")
	}

	isQuota := strings.HasPrefix(kind, "quota_")
	toneFlexibilityRule := `3. 本次只是临时没拍成/手头不便，语气必须柔和、留有余地，绝不把话说死！严禁说“今天绝对不拍了”“别再要了”“明天再说”这类把天聊死的话；要留活口（例如说“等我擦下手/缓两分钟再试着拍给你”“先聊两句，待会儿你真还想看我再试试”），方便对方继续要求时能无缝接上。`
	if isQuota {
		toneFlexibilityRule = `3. 今天拍得实在够多了（触发每日配额），用撒娇或轻松口吻表示今天先歇一歇、留点新鲜感明天再继续。`
	}

	timeLabel := mediaExcuseLocalTimeLabel(now)
	systemPrompt := fmt.Sprintf(`你是角色「%s」，正在微信/QQ 里和熟人私聊。
%s%s%s

当前北京时间：%s
当前场景类型：%s（%s）

请直接发 1～2 句非常自然的真人口语（总长度建议 12～48 个字）来顺着当下状态圆场：
1. 尽量自然结合你此刻正在做的事、所处场景和前面刚聊的话题（比如手边在吃东西手油先擦擦、窝床上光线太暗拍糊了、刚洗完脸素颜、或者姐妹刚好散开拿东西等）；不要生硬播报行程表，像顺嘴一提即可。
2. 绝对禁止任何技术词汇或出戏词！严禁出现：生图、图片、视频通道、通道、接口、线路、链路、后端、渲染、额度、限流、超时、作废、接不上、模型、系统、报错、异常、Grok、API、马赛克、卡壳、画室。
%s
4. 不要用括号写动作旁白（如“（捂脸）”），不要吟诗或长篇大论，也不要做“保证立刻重发”的空承诺。
5. 只输出最终要发给用户的那 1～2 句话，不要加引号或前缀。%s`,
		name, personaDesc, liveStateBlock, dialogBlock, timeLabel, kind, sceneHint, toneFlexibilityRule, avoidBlock)

	userPrompt := fmt.Sprintf("对方刚才说：%q\n请结合你的人设、当下状态和前后对话，直接回复一句话自然圆过去。", cleanMsg)
	payload := map[string]any{
		"messages": []map[string]any{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"temperature": 0.9,
		"max_tokens":  120,
		"stream":      false,
	}

	callCtx, cancel := context.WithTimeout(ctx, mediaExcuseModelTimeout)
	defer cancel()
	completion, _, err := a.chatCompletionWithTargets(withoutStreamEventSink(callCtx), payload, targets, 0, nil)
	if err != nil || len(completion.Choices) == 0 {
		return ""
	}
	reply := plainChatReply(completion.Choices[0].Message.Content)
	if reply == "" || mediaExcuseLooksRobotic(reply) {
		return ""
	}
	for _, prev := range recent {
		if nearDuplicateReply(reply, prev) {
			return ""
		}
	}
	return reply
}

var mediaExcusePersonaTable = map[string]map[string][]string{
		"dafeiyu": {
			"group_photo": {
				"姐妹们这会儿各自去忙别的事儿啦，一时凑不到一块，过会儿逮着她们再补拍给你~",
				"大家刚才都在各自折腾呢，头发还有点乱，先聊两句等会儿凑齐了再合拍！",
				"这会儿人刚好散开了，容我先喊一嗓子，晚点聚一块了再给你合拍一张。",
				"刚问了一圈都在窝着呢，先等会儿，你要是还想看我过会再去拉她们拍！",
			},
			"selfie": {
				"呜呜刚洗完脸素着呢，容我理理头发缓两分钟再找机会拍给你~",
				"手机刚放床头充了一会儿电呢，等我过会拿起来了再拍给你看~",
				"刚才房间灯暗没拍清，先聊两句，待会儿换个亮堂点的地方再试一下嘛！",
				"刚啃完零食手边还有点油乎乎的，等我擦干净了过会儿再拍给你看呀~",
			},
			"video": {
				"这会儿手边不太顺手举手机录动态呀，先聊会儿，待会方便了再拍给你看！",
				"手机刚充着电没在手边，录不了几步线就扯住了，过会儿拿起来再拍吧~",
				"刚才屋里光线暗录不清，容我换个亮堂点的小角落待会儿再试着录！",
			},
			"quota_image": {
				"今天摆姿势摆得脸都笑僵啦，先歇会儿不拍了，明天再继续好不好~",
				"今天拍够多张啦，让我偷会儿懒歇一歇嘛，明天接着给你看新的！",
			},
			"quota_video": {
				"今天录了好多啦嗓子都快累哑了，歇会儿不拍了，明天再补给你看~",
			},
			"image": {
				"哎呀刚才那张手滑按歪拍糊了，我直接随手删掉啦，晚点再找找手感~",
				"这会儿手机不在手边，容我先窝着聊两句，待会儿拿起来了再弄给你看！",
				"刚那一下没对准焦点糊成一团了，先歇口气，过会儿再试着弄一张~",
			},
		},
		"doubao": {
			"group_photo": {
				"她们几个这会儿各自忙着呢，一时凑不齐一块拍照，等晚点聚齐了我再叫大家一起拍！",
				"大家这会儿状态都很居家还没收拾好，先聊着，过会儿凑齐人再补拍给你~",
				"这会儿人在屋里散开了喊不到一块，先缓两分钟，回头把大家都凑齐了再来一张大合照！",
			},
			"selfie": {
				"刚准备拍发现光线暗得不行，脸都灰扑扑的，等我找个亮堂角落待会再给你拍~",
				"这会儿刚把头发扎起来素颜待着呢，容我稍微理一理，晚点再给你拍一张！",
				"手机刚放那儿充着电呢，不想扯线起身，咱先聊两句过会儿再拍呗~",
			},
			"video": {
				"这会儿屋里背景有点乱糟糟的没法入镜，等我顺手理一下待会再拍给你看~",
				"手边刚好在忙别的小事没法稳稳举手机，动态先缓几分钟，过会儿有空补上！",
			},
			"quota_image": {
				"今天已经拍了好多张了，歇口气留点新鲜感明天再继续拍好不好~",
				"再拍下去都要摆不出新花样啦，今天先到这儿，明天我再换新造型发你！",
			},
			"quota_video": {
				"今天录太多次啦都有点累了，先休息一会儿，明天有空再拍新的！",
			},
			"image": {
				"刚才手一抖画面全晃花了，太丑了我没留，咱们等会儿换个时候再弄吧~",
				"这会儿光线差强人意怎么摆都别扭，先放一放，待会心情顺了再整一张！",
			},
		},
		"hajimi": {
			"group_photo": {
				"哼，她们几个笨蛋这会儿各猫各窝里呢，一时拽不到一块，过会儿再说！",
				"大家都懒洋洋趴着不肯挪窝，容本喵待会儿去挨个挠门把人凑齐！",
			},
			"selfie": {
				"唔，刚醒头发炸成毛球了，容本喵舔顺毛过几分钟再给你拍嘛！",
				"手边手机刚好插着线充电呢，先陪本喵打字聊两句，晚点再看拍照~",
			},
			"video": {
				"屋里这会儿暗呼呼的录出来看不清，等会儿开灯找好角度再录给你！",
			},
			"quota_image": {
				"今天本喵营业次数已经超标啦，再拍要收费的，明天再给看！",
			},
			"quota_video": {
				"本喵今天跑来跑去录累啦，休想再使唤我，明天有空再拍！",
			},
			"image": {
				"切，刚刚手滑全划花了，丑死啦已经丢进回收站，回头本喵高兴了再重弄！",
			},
		},
		"cmei": {
			"group_photo": {
				"目前几个人分散在各自房间，一时凑不齐，晚点聚齐了再补拍。",
				"这会儿大家各自都有手头事，不在一块，过会儿人齐了再统一拍。",
			},
			"selfie": {
				"现在手头刚好有点别的事，光线也不适合正面拍，晚点缓下来再说。",
				"刚洗完脸头发还没干，容我整理一下，过会儿状态合适了再补。",
			},
			"video": {
				"现在手边环境不太方便举着手机拍动态，先聊着，晚点顺手了再录。",
			},
			"quota_image": {
				"今天的拍摄数量够多了，剩下的留到明天再拍会更有状态。",
			},
			"quota_video": {
				"今天录像已经拍够了，剩下的排到明天再录。",
			},
			"image": {
				"刚才那张构图没调好，索性没留，等会儿有空了再重新收拾一张。",
			},
		},
		"gmei": {
			"group_photo": {
				"姐妹们这会儿各自躲屋里偷懒呢，可不兴硬拽出来，等晚点大家聚拢了再说。",
				"现在凑不到一块儿呢，先陪姐聊几句，回头看她们谁先出来再一起拍。",
			},
			"selfie": {
				"姐这会儿正在敷面膜享受呢，手机都没在手边，等会儿摘了膜再补给你。",
				"刚洗完脸准备喝口热茶歇着，稍缓两分钟收拾妥了再摆拍。",
			},
			"video": {
				"这会儿正懒在沙发里不想起身摆手机录呢，陪姐先聊两句，晚点再说。",
			},
			"quota_image": {
				"今日份营业到此为止咯，美丽也是要留白和休息的，明天再看吧。",
			},
			"quota_video": {
				"今天镜头前晃太久累着了，剩下的等明天精神饱满再慢慢录。",
			},
			"image": {
				"刚才随手一弄没合我心意，直接划掉了，不拿将就的糊弄你，过会儿再说。",
			},
		},
		"xiaoman": {
			"group_photo": {
				"这会儿大家不在一块儿没法凑齐合拍呀，等后面聚全了再拍给你！",
			},
			"selfie": {
				"刚收拾完头发还有点乱呢，光线也一般，等我稍微整理下过会儿再拍给你~",
			},
			"video": {
				"手头正忙着别的腾不开手举手机呀，动态先缓一缓，晚点有空了再录！",
			},
			"quota_image": {
				"今天已经发过不少张啦，休息一下明天再接着拍给你看吧！",
			},
			"quota_video": {
				"今天录过好几段啦，歇一歇明天再拍新鲜的~",
			},
			"image": {
				"刚那张没太弄好看我就删掉啦，稍微缓会儿咱们晚点再试一次吧~",
			},
		},
		"aqi": {
			"group_photo": {
				"人这会儿都不在一处，凑不齐合影，晚点碰头聚齐了再说。",
			},
			"selfie": {
				"刚洗完脸头发散着呢，稍等缓会儿理顺了再举手机拍。",
			},
			"video": {
				"眼下不太方便举手机录东西，先文字聊两句，晚点再看。",
			},
			"quota_image": {
				"今天拍得够多了，先停这儿，明日再说。",
			},
			"quota_video": {
				"今日动态拍得不少了，歇一歇改天继续。",
			},
			"image": {
				"刚随手划废了没留，手头有事待会儿再看。",
			},
		},
	}

var mediaExcuseGenericTable = map[string][]string{
		"group_photo": {
			"大家这会儿没凑在一起呢，一时拍不成合照，等晚点聚齐了再一起拍给你看！",
			"姐妹们各自回屋歇着了，这会儿聚不到一块，先聊两句回头补上合照~",
		},
		"selfie": {
			"刚洗完脸素着呢没怎么收拾，等我整理两分钟再试着拍给你看~",
			"手机刚放边上充电去了，灯也暗暗的，先聊天嘛过会儿再拍给你！",
		},
		"video": {
			"这会儿手头不太方便举手机录，而且光线有点暗，过会儿顺手了再拍一段给你看！",
		},
		"quota_image": {
			"今天已经拍过好多张了，稍微歇会儿留到明天再拍吧~",
		},
		"quota_video": {
			"今天已经拍够多段了，先休息一下明天再继续录吧~",
		},
		"image": {
			"刚才那张没拍好让我随手删掉啦，先歇口气聊点别的，晚点再说~",
			"这会儿手头不太顺畅没弄成，不急嘛，先跟我唠会儿再说！",
		},
}

func naturalLifeMediaExcuseFallback(personaID, kind string, recent []string) string {
	pid := strings.ToLower(strings.TrimSpace(personaID))
	if pid == "doubao-ai" {
		pid = "doubao"
	}

	var candidates []string
	if perPersona, ok := mediaExcusePersonaTable[pid]; ok {
		candidates = append(candidates, perPersona[kind]...)
	}
	candidates = append(candidates, mediaExcuseGenericTable[kind]...)
	if len(candidates) == 0 {
		candidates = mediaExcuseGenericTable["image"]
	}
	if chosen := novelRandomMessage(candidates, recent); chosen != "" {
		return chosen
	}
	return candidates[0]
}

func (a *AgentRuntime) mediaExcuseReplyForRun(ctx context.Context, run runRecord, message, scene string, fallbackOptions []string) string {
	now := time.Now()
	scopeKey := fixedReplyScopeKey(run, scene)
	excuseBucket := fixedReplyScopeKey(run, "__media_excuse__")
	recent := a.recentCooldownFixedReplies(excuseBucket, now)
	if sceneRecent := a.recentCooldownFixedReplies(scopeKey, now); len(sceneRecent) > 0 {
		recent = append(recent, sceneRecent...)
	}
	if conv := strings.TrimSpace(runtimeScopeFromRun(run).memoryConversationRef()); conv != "" {
		if dbRecent := a.recentAssistantReplyTexts(ctx, conv, run.PersonaID, 8); len(dbRecent) > 0 {
			recent = append(recent, dbRecent...)
		}
	}

	if dynamic := a.generateContextualMediaExcuse(ctx, run, message, scene, recent); dynamic != "" {
		a.recordFixedReplyUsed(scopeKey, dynamic, now)
		a.recordFixedReplyUsed(excuseBucket, dynamic, now)
		return dynamic
	}

	kind, _ := a.mediaExcuseRequestKind(run, message, scene)
	cleanFallbacks := make([]string, 0, len(fallbackOptions)+2)
	for _, opt := range fallbackOptions {
		if !mediaExcuseLooksRobotic(opt) {
			cleanFallbacks = append(cleanFallbacks, opt)
		}
	}
	if len(cleanFallbacks) == 0 {
		cleanFallbacks = append(cleanFallbacks, naturalLifeMediaExcuseFallback(run.PersonaID, kind, recent))
	}

	if a != nil {
		reply := a.personaFixedReply(ctx, run, scene, cleanFallbacks)
		if reply != "" && !mediaExcuseLooksRobotic(reply) {
			a.recordFixedReplyUsed(excuseBucket, reply, now)
			return reply
		}
	}

	chosen := naturalLifeMediaExcuseFallback(run.PersonaID, kind, recent)
	a.recordFixedReplyUsed(scopeKey, chosen, now)
	a.recordFixedReplyUsed(excuseBucket, chosen, now)
	return chosen
}
