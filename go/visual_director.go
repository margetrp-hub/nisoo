package main

import (
	"context"
	"hash/fnv"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	_ "time/tzdata"
)

type imageVisualDirectorPolicy struct {
	Enabled        bool
	UseTimeContext bool
	Timezone       string
	SelfieTypes    []string
}

var selfieVariationSequence atomic.Uint64

var visualPurpleNegation = regexp.MustCompile(`(?i)(不要|不是|并非|别|不想|不用|不穿|不喜欢|禁止|避免|拒绝|去掉|讨厌|非|\bno\b|\bnot\b|\bwithout\b|\bavoid\b|\bdon't\b|\bdo not\b)[^，。！？；,.!?;]{0,18}(紫色?|purple)`)

var visualDirectiveBoundary = regexp.MustCompile(`(?i)(改成|换成|改为|换为|改穿|换穿|但是|而是|但|\bbut\b|\binstead\b|\bswitch to\b|\buse\b|\bwear\b)`)
var visualNegationSuffix = regexp.MustCompile(`(?i)(不要|别|不想|不用|不|禁止|避免|拒绝|\bno|\bnot|\bwithout|\bavoid|\bdon't)\s*$`)

var defaultSelfieTypes = []string{
	"近景自拍", "半身生活照", "全身生活照", "全身穿搭照",
	"镜面穿搭自拍", "朋友视角抓拍", "坐姿生活照",
}

func defaultImageVisualDirectorPolicy() imageVisualDirectorPolicy {
	return imageVisualDirectorPolicy{
		Enabled: true, UseTimeContext: true, Timezone: "Asia/Shanghai",
		SelfieTypes: append([]string(nil), defaultSelfieTypes...),
	}
}

func (a *AgentRuntime) imageVisualDirectorPolicy(ctx context.Context) imageVisualDirectorPolicy {
	policy := defaultImageVisualDirectorPolicy()
	var stored struct {
		VisualDirectorEnabled  *bool    `json:"visualDirectorEnabled"`
		VisualVariationEnabled *bool    `json:"visualVariationEnabled"`
		UseTimeContext         *bool    `json:"visualUseTimeContext"`
		Timezone               string   `json:"visualTimezone"`
		SelfieTypes            []string `json:"selfieTypes"`
	}
	if a == nil || a.integrationConfig(ctx, "image_policy", &stored) != nil {
		return policy
	}
	if stored.VisualDirectorEnabled != nil {
		policy.Enabled = *stored.VisualDirectorEnabled
	}
	if stored.VisualVariationEnabled != nil && !*stored.VisualVariationEnabled {
		policy.Enabled = false
	}
	if stored.UseTimeContext != nil {
		policy.UseTimeContext = *stored.UseTimeContext
	}
	if value := strings.TrimSpace(stored.Timezone); value != "" {
		policy.Timezone = value
	}
	if values := normalizeSelfieTypes(stored.SelfieTypes); len(values) > 0 {
		policy.SelfieTypes = values
	}
	return policy
}

func normalizeSelfieTypes(values []string) []string {
	result := make([]string, 0, min(len(values), 20))
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || len([]rune(value)) > 24 || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
		if len(result) == 20 {
			break
		}
	}
	return result
}

func visualDirectorLocation(name string) *time.Location {
	name = strings.TrimSpace(name)
	switch name {
	case "", "Asia/Shanghai":
		return shanghaiTime
	case "UTC":
		return time.UTC
	default:
		if location, err := time.LoadLocation(name); err == nil {
			return location
		}
		return shanghaiTime
	}
}

func nextSelfieVariationSeed(prompt, personaID string, now time.Time) uint64 {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(strings.TrimSpace(personaID)))
	_, _ = hash.Write([]byte{0})
	_, _ = hash.Write([]byte(strings.TrimSpace(prompt)))
	return hash.Sum64() ^ uint64(now.UnixNano()) ^ (selfieVariationSequence.Add(1) * 0x9e3779b97f4a7c15)
}

func visualDirectorPrompt(prompt string, now time.Time, seed uint64, policy imageVisualDirectorPolicy, shortOutfit bool, outfitLength ...string) string {
	if !policy.Enabled {
		return ""
	}
	local := now.In(visualDirectorLocation(policy.Timezone))
	parts := make([]string, 0, 10)
	if policy.UseTimeContext {
		parts = append(parts,
			"时间段="+visualTimeBlock(local.Hour()),
			"季节="+visualSeason(local.Month()),
			"日期类型="+visualDayType(local.Weekday()),
		)
	}
	photoType := explicitSelfieType(prompt)
	if photoType == "" {
		values := normalizeSelfieTypes(policy.SelfieTypes)
		if len(values) == 0 {
			values = defaultSelfieTypes
		}
		photoType = values[int(seed%uint64(len(values)))]
	}
	parts = append(parts,
		"照片类型="+photoType,
		"场景="+visualScene(local.Hour(), local.Weekday(), seed/7),
		"妆容="+visualMakeup(seed/11),
		"穿搭="+visualOutfitDefault(prompt, visualOutfitForLength(local.Month(), seed/13, shortOutfit), outfitLength...),
		"情绪="+visualMood(seed/17),
		"动作="+visualAction(photoType, seed/19),
		"光线="+visualLight(local.Hour()),
		"天气=未知；除非用户明确给出天气，否则不要擅自添加雨雪或极端天气",
	)
	return "本次视觉变量向量（用户明确要求优先覆盖默认值）：" + strings.Join(parts, "；") + "。"
}

func videoDirectorPrompt(prompt string, now time.Time, seed uint64, policy imageVisualDirectorPolicy, shortOutfit bool, outfitLength ...string) string {
	if !policy.Enabled {
		return ""
	}
	normalized := normalizeVisualPrompt(prompt)
	local := now.In(visualDirectorLocation(policy.Timezone))
	parts := make([]string, 0, 8)
	if policy.UseTimeContext {
		parts = append(parts,
			"时间段="+visualTimeBlock(local.Hour()),
			"季节="+visualSeason(local.Month()),
			"日期类型="+visualDayType(local.Weekday()),
		)
	}
	videoType := "自然生活短视频"
	if videoHasAny(normalized, "韩流", "韩风", "k-pop", "kpop", "韩国风") {
		videoType = "韩流/K-pop舞蹈短视频"
	} else if videoHasAny(normalized, "跳舞", "舞蹈", "dance", "舞台") {
		videoType = "自然舞蹈短视频"
	}
	parts = append(parts,
		"视频类型="+videoType,
		"场景="+videoScene(normalized, local.Hour(), local.Weekday(), seed/7),
		"服装="+visualOutfitDefault(prompt, videoOutfitForLength(prompt, seed/13, shortOutfit), outfitLength...),
	)
	if videoPurpleRequested(prompt) {
		parts = append(parts, "颜色优先级=用户明确指定紫色，允许使用紫色但仍更换款式，不复制服装")
	} else if videoOutfitChangeRequested(normalized) {
		parts = append(parts, "换装优先级=更换颜色和款式，不得把参考图或上一条成片当作固定制服；未指定部分重新随机")
	} else {
		parts = append(parts, "服装变化=本次重新随机未指定的颜色和款式，不把主参考图的衣服当作固定制服；没有固定禁用色")
	}
	if videoHasAny(normalized, "性感", "撩人", "妩媚", "辣一点", "魅惑") {
		parts = append(parts, "性感表达=明确成年，靠合身剪裁、姿态、材质和镜头完成，保持非裸露、非色情")
	}
	return "本次视频视觉变量（用户明确要求优先覆盖默认值）：" + strings.Join(parts, "；") + "。"
}

func appearanceLibraryRequiresShortOutfit(visualDescription string) bool {
	return strings.Contains(strings.TrimSpace(visualDescription), "膝盖以上")
}

func personaPrefersShortOutfit(prompt string, persona *nativeActivePersona) bool {
	if persona == nil || visualOutfitLengthSpecified(prompt) {
		return false
	}
	if persona.OutfitLength != "" {
		return persona.OutfitLength == "short"
	}
	return appearanceLibraryRequiresShortOutfit(persona.VisualDescription)
}

func visualOutfitLengthSpecified(prompt string) bool {
	return videoHasAny(normalizeVisualPrompt(prompt), "长裙", "长裤", "短裙", "短裤", "短款", "长款", "膝上", "膝下", "过膝", "short", "long")
}

func longOutfitInstruction(prompt string, persona *nativeActivePersona) string {
	if persona != nil && persona.OutfitLength == "long" && !visualOutfitLengthSpecified(prompt) {
		return "当前外观库默认服装长度为长款，颜色或款式变化时仍使用长裙或长裤；用户明确指定长度时以用户为准。"
	}
	return ""
}

func visualOutfitSpecified(prompt string) bool {
	return videoHasAny(normalizeVisualPrompt(prompt), "裙", "裤", "上衣", "夹克", "外套", "衣服", "换装", "换套", "换一套", "换颜色", "dress", "outfit", "wear", "purple")
}

func visualOutfitDefault(prompt, fallback string, outfitLength ...string) string {
	if visualOutfitSpecified(prompt) {
		return "按用户本次明确的衣着要求执行，未指定的细节再变化；否定的颜色或款式不得出现"
	}
	if len(outfitLength) > 0 && outfitLength[0] == "long" {
		return "合身长款连衣裙或长裤，随场景变化颜色和材质"
	}
	return fallback
}

func shortOutfitInstruction() string {
	return "当前外观库的服装长度优先级：短款、膝上；用户没有指定长度时，本次变量里的裙装、裤装按膝上短款执行，不扩展成过膝长裙或宽大遮挡；用户明确指定的服装长度优先。"
}

func visualReferenceVariationInstruction(_ string) string {
	instruction := "参考图与上一张成片只锁定脸部、五官、发型和体态；彻底忽略其中的背景、墙面、家具、窗景、地面和服装，每次生成必须严格使用本次全新指定的环境背景并更换服装款式或颜色，绝不复刻参考图背景。"
	return instruction + "外观只按当前选中的外观库和参考图确定，不按角色名字推断另一套形象。服装和场景优先级：用户本次明确要求（否定约束优先） > 当前外观库偏好 > 默认视觉变量。"
}

var (
	visualPromptWSReplacer      = strings.NewReplacer(" ", "", "\t", "", "\n", "", "\r", "")
	visualCaptureMirrorReplacer = strings.NewReplacer("镜面", "", "镜子", "", "镜前", "", "抓拍", "")
)

func normalizeVisualPrompt(prompt string) string {
	return visualPromptWSReplacer.Replace(strings.ToLower(strings.TrimSpace(prompt)))
}

func videoHasAny(prompt string, markers ...string) bool {
	for _, marker := range markers {
		if strings.Contains(prompt, marker) {
			return true
		}
	}
	return false
}

func videoOutfitChangeRequested(prompt string) bool {
	return videoHasAny(prompt,
		"换套", "换一套", "换个颜色", "换颜色", "别的颜色", "换个风格", "换风格",
		"不一样", "老是紫", "老是紫色", "总是紫", "总是紫色", "一直紫", "一直都是紫色",
		"不要紫", "别用紫", "同一套", "同样的衣服", "一成不变", "同套",
	)
}

func videoPurpleRequested(prompt string) bool {
	if visualPurpleRejected(prompt) {
		return false
	}
	return videoHasAny(normalizeVisualPrompt(prompt), "换成紫色", "改成紫色", "穿紫色", "紫色衣服", "紫色裙", "紫色上衣", "purple")
}

func visualPurpleRejected(prompt string) bool {
	// Split positive replacements, but keep "不要改成紫色" and "do not use purple" intact.
	var clauses strings.Builder
	previous := 0
	for _, boundary := range visualDirectiveBoundary.FindAllStringIndex(prompt, -1) {
		clauses.WriteString(prompt[previous:boundary[0]])
		if !visualNegationSuffix.MatchString(prompt[previous:boundary[0]]) {
			clauses.WriteString("；")
		}
		clauses.WriteString(prompt[boundary[0]:boundary[1]])
		previous = boundary[1]
	}
	clauses.WriteString(prompt[previous:])
	if visualPurpleNegation.MatchString(clauses.String()) {
		return true
	}
	prompt = normalizeVisualPrompt(prompt)
	return videoHasAny(prompt, "老是紫", "总是紫", "一直紫", "一直都是紫", "怎么永远是紫", "notpurple", "nopurple", "withoutpurple", "avoidpurple", "don'twearpurple", "donotwearpurple")
}

func videoOutfit(prompt string, seed uint64) string {
	return videoOutfitForLength(prompt, seed, false)
}

func videoOutfitForLength(prompt string, seed uint64, shortOutfit bool) string {
	var values []string
	if shortOutfit {
		switch {
		case videoPurpleRequested(prompt):
			values = []string{
				"紫色短款夹克配黑色高腰短裤",
				"紫色修身短款上衣配银灰色高腰短裙",
			}
		case videoHasAny(prompt, "韩流", "韩风", "k-pop", "kpop", "韩国风"):
			values = []string{
				"黑色短款运动夹克配红色高腰短裙裤",
				"白色修身无袖上衣配银灰色高腰短裙",
				"红色短款夹克配黑色高腰短裙和长靴",
				"湖蓝色短款运动上衣配白色高腰短裙裤",
			}
		case videoHasAny(prompt, "性感", "撩人", "妩媚", "辣一点", "魅惑"):
			values = []string{
				"酒红色缎面短款吊带上衣配黑色高腰短裙和短靴",
				"黑色露肩短款上衣配银色短裙和长靴",
				"墨绿色修身短款连体衣配黑色短裙和长靴",
				"珊瑚红修身短款上衣配深灰色高腰短裙",
			}
		default:
			values = []string{
				"湖蓝色针织短款上衣配米白色高腰短裙",
				"珊瑚红短款夹克配黑色高腰短裤",
				"奶油黄色短款衬衫配深蓝色牛仔短裙",
				"墨绿色修身短款上衣配灰色高腰短裙",
			}
		}
		return values[int(seed%uint64(len(values)))]
	}
	switch {
	case videoPurpleRequested(prompt):
		values = []string{
			"紫色短款夹克配黑色高腰长裤",
			"紫色修身上衣配银灰色半裙",
		}
	case videoHasAny(prompt, "韩流", "韩风", "k-pop", "kpop", "韩国风"):
		values = []string{
			"黑色短款运动夹克配红色高腰百褶裙裤",
			"白色修身无袖上衣配银灰色高腰工装长裤",
			"红色短款夹克配黑色高腰短裙和长靴",
			"湖蓝色运动背心配白色宽腿运动裤",
		}
	case videoHasAny(prompt, "性感", "撩人", "妩媚", "辣一点", "魅惑"):
		values = []string{
			"酒红色缎面吊带上衣配黑色高腰长裤和短靴",
			"黑色露肩短款上衣配银色半裙和长靴",
			"墨绿色修身连体衣配黑色长靴",
			"珊瑚红修身上衣配深灰色高腰半裙",
		}
	default:
		values = []string{
			"湖蓝色针织上衣配米白色高腰半裙",
			"珊瑚红短款夹克配黑色长裤",
			"奶油黄色衬衫配深蓝色牛仔半裙",
			"墨绿色修身上衣配灰色阔腿裤",
		}
	}
	return values[int(seed%uint64(len(values)))]
}

func videoScene(prompt string, hour int, day time.Weekday, seed uint64) string {
	if !videoHasAny(prompt, "跳舞", "舞蹈", "dance", "舞台", "韩流", "韩风", "k-pop", "kpop", "韩国风") {
		return visualScene(hour, day, seed)
	}
	if visualTimeBlock(hour) == "夜间" {
		return []string{"灯光舞蹈练习室", "城市夜景街角", "小型演出后台"}[int(seed%3)]
	}
	if day == time.Saturday || day == time.Sunday {
		return []string{"明亮舞蹈练习室", "周末市集旁的空地", "河畔步道"}[int(seed%3)]
	}
	return []string{"自然光舞蹈练习室", "商场露台", "城市街角"}[int(seed%3)]
}

func explicitSelfieType(prompt string) string {
	prompt = strings.ToLower(strings.TrimSpace(prompt))
	switch {
	case strings.Contains(prompt, "全身") || strings.Contains(prompt, "穿搭") ||
		strings.Contains(prompt, "full body") || strings.Contains(prompt, "full-body"):
		return "全身穿搭照"
	case strings.Contains(prompt, "镜面") || strings.Contains(prompt, "镜子"):
		return "镜面穿搭自拍"
	case strings.Contains(prompt, "头像") || strings.Contains(prompt, "大头") ||
		strings.Contains(prompt, "近照") || strings.Contains(prompt, "近景") ||
		strings.Contains(prompt, "close-up") || strings.Contains(prompt, "closeup"):
		return "近景自拍"
	case strings.Contains(prompt, "半身") || strings.Contains(prompt, "half body") || strings.Contains(prompt, "half-body"):
		return "半身生活照"
	case strings.Contains(prompt, "坐着") || strings.Contains(prompt, "坐姿"):
		return "坐姿生活照"
	case strings.Contains(prompt, "抓拍") || strings.Contains(prompt, "他拍") ||
		strings.Contains(prompt, "朋友拍"):
		return "朋友视角抓拍"
	case strings.Contains(prompt, "裙子") || strings.Contains(prompt, "鞋子"):
		return "全身穿搭照"
	default:
		return ""
	}
}

func visualTimeBlock(hour int) string {
	switch {
	case hour >= 5 && hour < 9:
		return "清晨"
	case hour >= 9 && hour < 12:
		return "上午"
	case hour >= 12 && hour < 17:
		return "午后"
	case hour >= 17 && hour < 20:
		return "傍晚"
	default:
		return "夜间"
	}
}

func visualSeason(month time.Month) string {
	switch month {
	case time.March, time.April, time.May:
		return "春季"
	case time.June, time.July, time.August:
		return "夏季"
	case time.September, time.October, time.November:
		return "秋季"
	default:
		return "冬季"
	}
}

func visualDayType(day time.Weekday) string {
	if day == time.Saturday || day == time.Sunday {
		return "周末"
	}
	return "工作日"
}

func visualScene(hour int, day time.Weekday, seed uint64) string {
	var values []string
	switch visualTimeBlock(hour) {
	case "清晨", "上午":
		values = []string{
			"阳光鲜花店门口", "法式烘焙坊玻璃窗边", "清新植物园玻璃花房", "临街复古咖啡屋外摆",
			"晴朗银杏林荫小道", "社区安静街角书报亭旁", "明亮美术馆中庭长廊", "海滨微风木栈道",
			"绿意庭院露台藤椅旁", "文艺买手店门廊", "校园红砖林荫路", "干净暖色玄关镜前",
			"早餐集市热气腾腾摊位旁", "轻轨高架视野开阔人行天桥", "朝阳湖畔树影步道",
		}
	case "午后":
		values = []string{
			"独立二手书店木架旁", "日系甜品店靠窗卡座", "高层落地窗城市观景厅", "法式拱廊树影老街",
			"复古黑胶唱片店", "公园湖畔阳光草坪长椅", "现代艺术展厅光影廊道", "周末文创手作市集",
			"屋顶空中花园露台", "阳光陶艺烘焙工作室", "海边礁石观景步道", "通透明亮玻璃温室花房",
			"欧式街角石阶喷泉旁", "竹影茶室素雅窗前", "街角意式冰淇淋小店门前", "城市森林公园阳光小径",
		}
	case "傍晚":
		values = []string{
			"金色晚霞高空天台", "江畔落日余晖长廊", "橘子海夕阳海边栈道", "暖灯初上的街头花艺小店",
			"复古电车站台月台", "微风跨江大桥人行步道", "余晖洒满的红砖文艺巷", "公园草坪落日树影下",
			"露天法式咖啡外摆座位", "城市山顶木质观景平台", "广场摩天轮剪影旁", "旧书街暖黄玻璃橱窗外",
			"游艇码头晚风栈道", "文创园红砖小院门口", "晚霞倒映的城市玻璃街角", "临水餐厅浪漫露天露台",
		}
	default:
		values = []string{
			"繁华商业街暖色霓虹街头", "烟火气夜市灯笼美食巷", "深夜静谧精致甜品茶馆", "温暖台灯书香书屋角落",
			"高空落地窗城市璀璨夜景", "复古爵士清吧暖光吧台", "游乐园梦幻灯光旋转木马旁", "江边夜景璀璨灯火栏杆旁",
			"温暖明亮24小时便利店橱窗外", "灯光文创夜集市摊位前", "静谧古街青石板路灯笼下", "天台星空暖黄灯串露台",
			"港风霓虹灯牌复古骑楼街", "夜间艺术影院暖光大厅", "暖黄面包坊晚间橱窗门口", "温馨居家床边暖光落地灯旁",
		}
	}
	if day == time.Saturday || day == time.Sunday {
		values = append(values, "周末复古跳蚤市集", "植物园周末花市", "山野露营草坪天幕旁")
	}
	return values[int(seed%uint64(len(values)))]
}

func visualMakeup(seed uint64) string {
	values := []string{"清透蜜桃淡妆", "柔粉水光淡妆", "自然通勤淡妆", "清冷微醺玫瑰淡妆", "元气杏橘少女淡妆"}
	return values[int(seed%uint64(len(values)))]
}

func visualOutfitForLength(month time.Month, seed uint64, shortOutfit bool) string {
	var values []string
	switch visualSeason(month) {
	case "夏季":
		if shortOutfit {
			values = []string{"合身碎花短款连衣裙", "轻薄泡泡袖短袖上衣配高腰百褶短裙", "清爽吊带短裙外搭防晒薄开衫", "学院风海军领短袖配A字短裙"}
		} else {
			values = []string{"合身温柔碎花连衣裙", "轻薄法式短袖上衣配高腰半裙", "清爽吊带长裙外搭浅色薄开衫", "亚麻无袖背心裙"}
		}
	case "冬季":
		if shortOutfit {
			values = []string{"软糯马海毛短款针织配高腰毛呢短裙", "浅驼色羊绒短外套配格子百褶短裙", "奶白麻花针织配高腰短裙和长靴", "学院风毛呢小西装配千鸟格短裙"}
		} else {
			values = []string{"软糯针织毛衣配温柔毛呢半裙", "剪裁利落浅驼色呢大衣配连衣裙", "奶白羊绒衫配高腰阔腿长裤", "深海蓝学院风针织开衫配百褶长裙"}
		}
	default:
		if shortOutfit {
			values = []string{"柔粉细针织短款上衣配高腰百褶短裙", "法式白衬衫配浅蓝牛仔A字短裙", "学院风针织小开衫配短款连衣裙", "杏色风衣短外套配高腰短裙"}
		} else {
			values = []string{"温柔浅蓝衬衫配卡其高腰半裙", "修身细针织上衣配垂感百褶长裙", "气质风衣内搭碎花连衣裙", "奶杏色薄开衫配高腰牛仔直筒裤"}
		}
	}
	return values[int(seed%uint64(len(values)))]
}

func visualMood(seed uint64) string {
	values := []string{"眼尾微弯带着温柔笑意", "浅浅含笑神态松弛自然", "轻轻抿唇眼神清澈", "明亮灵动地看过来", "眼尾微弯带点小雀跃", "安静从容带一丝浅笑"}
	return values[int(seed%uint64(len(values)))]
}

func visualAction(photoType string, seed uint64) string {
	if strings.Contains(photoType, "全身") || strings.Contains(photoType, "穿搭") {
		values := []string{"自然站立并轻轻理顺裙摆", "迎风走动时回头看镜头", "一手挎着小包、另一只手轻拢耳侧发丝", "倚靠栏杆或门框舒展站姿"}
		return values[int(seed%uint64(len(values)))]
	}
	values := []string{"轻轻把耳边碎发别到耳后", "漫不经心拿着手边冰饮或书本看向镜头", "自然侧身回眸看过来", "轻托手边小物回头一笑", "双手自然轻搭身前松弛望向镜头"}
	return values[int(seed%uint64(len(values)))]
}

func visualLight(hour int) string {
	switch visualTimeBlock(hour) {
	case "清晨", "上午":
		return "柔和清透的晨间自然光"
	case "午后":
		return "明亮但不过曝的侧前方自然光"
	case "傍晚":
		return "暖色落日与自然环境光"
	default:
		return "真实城市环境光与柔和面部补光"
	}
}

// Capture is independent of image texture and framing: a phone photograph does
// not mean that the subject is holding the camera or standing at a mirror.
var visualCaptureMarkers = map[string][]string{
	"front_selfie":  {"前置", "手持自拍", "举手机自拍", "拿手机自拍", "front camera", "front-camera", "handheld selfie"},
	"other_person":  {"别人拍", "别人帮", "朋友拍", "朋友帮", "朋友视角", "旁人拍", "他拍", "第三人称", "第三人视角", "someone else", "taken by", "friend shot", "another person", "photographed by"},
	"timer":         {"定时", "三脚架", "支架自拍", "timer", "tripod"},
	"mirror_selfie": {"对镜", "照镜", "镜自拍", "镜拍", "镜前自拍", "镜面自拍", "镜子自拍", "镜子前自拍", "mirror selfie", "mirror shot"},
}

type visualCaptureRequest struct {
	mode           string
	forbidden      map[string]bool
	noMirror       bool
	noHoldingPhone bool
	noVisiblePhone bool
	phoneProp      bool
}

func visualCaptureIntent(prompt string) visualCaptureRequest {
	request := visualCaptureRequest{forbidden: map[string]bool{}}
	for _, clause := range visualConstraintClauses(prompt) {
		type occurrence struct {
			index int
			mode  string
		}
		matches := []occurrence{}
		for mode, markers := range visualCaptureMarkers {
			for _, marker := range markers {
				if index := strings.Index(clause, marker); index >= 0 {
					matches = append(matches, occurrence{index, mode})
				}
			}
		}
		sort.Slice(matches, func(i, j int) bool {
			if matches[i].index != matches[j].index {
				return matches[i].index < matches[j].index
			}
			return matches[i].mode < matches[j].mode
		})
		for _, match := range matches {
			if visualCaptureNegated(clause[:match.index]) {
				request.forbidden[match.mode] = true
			} else {
				request.mode = match.mode
				delete(request.forbidden, match.mode)
			}
		}
		for _, marker := range []string{"镜子", "镜面", "mirror"} {
			if index := strings.Index(clause, marker); index >= 0 && visualCaptureNegated(clause[:index]) {
				request.noMirror = true
			}
		}
		for _, marker := range []string{"拿手机", "举手机", "拿着手机", "手持手机", "刷手机", "看手机", "拿个手机", "holding a phone", "hold a phone", "holding the phone", "hold the phone", "using a phone"} {
			if index := strings.Index(clause, marker); index >= 0 {
				if visualCaptureNegated(clause[:index]) {
					request.noHoldingPhone = true
				} else {
					request.phoneProp = true
				}
			}
		}
		phoneOutOfFrame := videoHasAny(clause, "手机不要入镜", "手机不入镜", "不出现手机", "不要出现手机", "no visible phone", "no phone in frame", "phone out of frame", "phone outside the frame", "without a phone in frame")
		if phoneOutOfFrame {
			request.noVisiblePhone = true
		}
		if !phoneOutOfFrame && videoHasAny(clause, "不要手机", "no phone", "without a phone") {
			request.noHoldingPhone, request.noVisiblePhone = true, true
		}
	}
	if request.noMirror {
		request.forbidden["mirror_selfie"] = true
	}
	if request.noVisiblePhone {
		request.forbidden["mirror_selfie"] = true
	}
	if request.noHoldingPhone {
		request.forbidden["front_selfie"], request.forbidden["mirror_selfie"] = true, true
		request.phoneProp = false
	}
	return request
}

func visualCaptureNegated(prefix string) bool {
	return visualClauseNegated(prefix) || visualNegationSuffix.MatchString(prefix)
}

// Strip only shooting-method phrases before the existing framing parser runs.
// A bare "selfie" remains generic; it must not lock every request to front view.
func visualCaptureFramingText(value string) string {
	value = strings.ToLower(value)
	for _, markers := range visualCaptureMarkers {
		for _, marker := range markers {
			value = strings.ReplaceAll(value, marker, "")
		}
	}
	return visualCaptureMirrorReplacer.Replace(value)
}

func applyVisualCapture(prompt string, seed uint64, history []visualGenerationPlan, values map[string]string) {
	if len(values) == 0 {
		return
	}
	request := visualCaptureIntent(prompt)
	mode := request.mode
	if mode == "" || request.forbidden[mode] {
		choices := []string{"front_selfie", "other_person", "timer", "mirror_selfie"}
		allowed := []string{}
		for _, candidate := range choices {
			if request.forbidden[candidate] || candidate == "front_selfie" && videoHasAny(values["camera"], "全身", "穿搭", "full body", "full-body") || candidate == "mirror_selfie" && !visualCaptureMirrorCompatible(values["scene"]) {
				continue
			}
			allowed = append(allowed, candidate)
		}
		recent := []string{}
		for _, plan := range history {
			old := plan.Variables["captureMode"]
			if _, known := visualCaptureMarkers[old]; known && !slices.Contains(recent, old) {
				recent = append(recent, old)
			}
			if len(recent) == 2 {
				break
			}
		}
		for count := len(recent); count >= 0; count-- {
			alternatives := []string{}
			for _, candidate := range allowed {
				if !slices.Contains(recent[:count], candidate) {
					alternatives = append(alternatives, candidate)
				}
			}
			if len(alternatives) > 0 {
				mode = visualChoice(&seed, alternatives)
				break
			}
		}
	}
	if mode == "" || request.forbidden[mode] {
		mode = "user_allowed"
	}
	values["captureMode"] = mode
	reconcileVisualCapture(prompt, values)
}

func visualCaptureMirrorCompatible(scene string) bool {
	scene = strings.ToLower(scene)
	if videoHasAny(scene, "镜前", "镜子", "镜面", "mirror") {
		return true
	}
	if videoHasAny(scene, "室外", "户外", "步道", "街", "河", "公园", "阳台", "露台", "外摆", "楼下", "outdoor", "street", "riverside", "park", "balcony") {
		return false
	}
	return videoHasAny(scene, "室内", "家中", "家里", "卧室", "客厅", "玄关", "更衣", "衣帽", "沙发", "indoor", "bedroom", "living room", "at home")
}

// Reconcile after continuity too: old scene/action metadata may describe a
// mirror, but must not silently replace this request's selected shooting method.
func reconcileVisualCapture(prompt string, values map[string]string) {
	mode := values["captureMode"]
	if mode == "" {
		return
	}
	request := visualCaptureIntent(prompt)
	// Continuity may restore an outdoor location after an indoor default chose
	// mirror capture. Revalidate that final scene without weakening user bans.
	if mode == "mirror_selfie" && request.mode != "mirror_selfie" && !visualCaptureMirrorCompatible(values["scene"]) {
		mode = "user_allowed"
		for _, candidate := range []string{"timer", "other_person"} {
			if !request.forbidden[candidate] {
				mode = candidate
				break
			}
		}
		values["captureMode"] = mode
	}
	switch mode {
	case "front_selfie":
		values["capture"] = "拍法=前置手持自拍；按本次选定景别安排真实机位与手臂透视，不通过镜面反射拍摄，不凭空增加另一部手机。"
	case "other_person":
		values["capture"] = "拍法=朋友或旁人从画面外直接随手拍摄；人物不是拍摄者，不举手机自拍，不通过镜面取景，拍摄设备和摄影师不入镜。"
	case "timer":
		values["capture"] = "拍法=画面外固定设备定时拍摄；人物没有手持拍摄设备，不使用镜面反射，用于拍摄的手机、相机和支架都在画面外。"
	case "mirror_selfie":
		values["capture"] = "拍法=人物手持手机的镜面自拍；镜面反射和设备位置符合真实几何，手机不遮脸，机位保留选定景别。"
	default:
		values["capture"] = "拍法=仅采用本次明确允许的拍摄方式，不添加与用户禁止事项冲突的镜面或手持自拍。"
	}
	values["capture"] += "普通手机画质只描述成像质感，不自动添加举手机、照镜动作；本次拍法与用户明确要求优先于旧机位或场景暗示。"
	if request.phoneProp && (mode == "other_person" || mode == "timer") {
		values["capture"] += "保留用户明确要求的拿手机或刷手机动作，该手机仅为生活道具，不用来拍摄自己。"
	}
	if request.noHoldingPhone {
		values["capture"] += "人物双手不拿手机。"
	}
	if request.noVisiblePhone {
		values["capture"] += "手机及拍摄设备保持画面外，不出现在成片中。"
	}
	if request.noMirror {
		values["capture"] += "遵守本次要求，镜子及镜面反射不入镜。"
	}
	values["camera"] = strings.ReplaceAll(values["camera"], "镜面穿搭自拍", "全身穿搭照")
	values["camera"] = strings.ReplaceAll(values["camera"], "朋友视角抓拍", "半身生活照")
	if mode != "mirror_selfie" {
		if mode != "front_selfie" {
			values["camera"] = strings.ReplaceAll(values["camera"], "近景自拍", "近景生活照")
		}
		for _, key := range []string{"action", "activity"} {
			values[key] = strings.ReplaceAll(values[key], "完整身体、穿搭或镜面关系", "完整身体及穿搭")
			if !request.phoneProp {
				values[key] = strings.ReplaceAll(values[key], "看向手机", "看向镜头")
			}
		}
		mirrorPlace := false
		for _, clause := range visualConstraintClauses(prompt) {
			if videoHasAny(clause, "镜子前", "镜前", "镜子旁", "镜面旁", "by the mirror", "in front of a mirror") && !visualCaptureNegated(clause) {
				mirrorPlace = true
			}
		}
		if mirrorPlace {
			if values["sourceScene"] == "" {
				values["sourceScene"] = values["scene"]
			}
			values["scene"] = "用户明确的镜前地点，采用直接拍摄视角，镜子保持画面外，不从反射中拍人物"
		} else if videoHasAny(values["scene"], "镜前", "镜子", "镜面", "mirror") {
			if values["sourceScene"] == "" {
				values["sourceScene"] = values["scene"]
			}
			values["scene"] = "同一生活地点的普通角落，镜子保持画面外，不额外安排镜面自拍"
		}
	}
}

// Style is scoped to the effective persona/instance profile. It supplies only
// missing scene, wardrobe and framing choices; it never supplies identity.
func allocateStyledVisualVariables(prompt string, now time.Time, seed uint64, policy imageVisualDirectorPolicy, outfitLength string, history []visualGenerationPlan, style *visualStyleDefaults) map[string]string {
	if style == nil {
		values := allocateVisualVariables(prompt, now, seed, policy, outfitLength, history)
		applyVisualCapture(prompt, seed, history, values)
		return values
	}
	if len(style.SelfieTypes) > 0 {
		policy.SelfieTypes = style.SelfieTypes
	}
	values := allocateVisualVariables(prompt, now, seed, policy, outfitLength, history)
	if len(values) == 0 {
		return values
	}
	constraints := visualConstraintSubjects(prompt)
	previous := map[string]string{}
	if len(history) > 0 {
		previous = history[0].Variables
	}
	if len(style.Outfits) > 0 {
		if visualPlanOutfitSpecified(constraints) || visualOutfitLengthSpecified(constraints) {
			values["outfit"] = "按用户本次明确款式、长度和否定约束，不添加冲突的默认穿搭"
		} else {
			color, forbidden := explicitVisualColor(prompt)
			choices := []string{}
			for _, outfit := range style.Outfits {
				outfitColor, _ := explicitVisualColor(outfit)
				if outfitColor != "" && (forbidden[outfitColor] || color != "" && color != outfitColor) {
					continue
				}
				choices = append(choices, outfit)
			}
			if len(choices) > 0 {
				chosenOutfit := visualStyleChoice(&seed, choices, previous["outfit"])
				values["outfit"] = chosenOutfit
				if color == "" {
					if outfitColor, _ := explicitVisualColor(chosenOutfit); outfitColor != "" {
						values["primaryColor"] = outfitColor
					}
				}
			} else {
				values["outfit"] = "按本次允许的颜色自然搭配，不采用冲突的默认穿搭"
			}
		}
	}
	// A scene pool must not move the character out of an explicitly requested
	// place or introduce props that contradict an action (including exclusions).
	if len(style.Scenes) > 0 && visualStyleEnvironmentSpecified(prompt) {
		values["scene"] = "按本次地点、天气、时段及否定约束选择生活环境，不添加冲突的默认场景"
		values["light"] = "遵循本次明确的时间与天气，不添加冲突的默认照明"
		values["time"] = "本次明确时段优先"
		if !visualLifestyleActionSpecified(constraints) {
			values["action"] = "在本次允许的地点自然停留，不添加特定场地的道具或活动"
			values["activity"] = "只延续本次允许的生活情境"
		}
	} else if len(style.Scenes) > 0 && !visualSceneSpecified(constraints) && !visualLifestyleActionSpecified(constraints) {
		previousScene := previous["sourceScene"]
		if previousScene == "" {
			previousScene = previous["scene"]
		}
		values["scene"] = visualStyleChoice(&seed, style.Scenes, previousScene)
		values["activity"] = "在本次选定地点短暂停留，随手记录日常片刻，不额外安排另一项活动"
		values["light"] = "本次地点和时间的实际环境光，脸部清楚，不添加冲突的窗光、天气或棚灯"
		values["action"] = visualStylePose(&seed, values["camera"], values["scene"], previous["action"])
		if strings.Contains(values["camera"], "全身") || strings.Contains(values["camera"], "穿搭") {
			values["action"] += "；按选定构图保持头部到双脚完整入镜，留出自然边距，机位与身体比例合理"
		}
	}
	applyVisualCapture(prompt, seed, history, values)
	return values
}

func visualStylePose(seed *uint64, camera, scene, previous string) string {
	var choices []string
	switch {
	case strings.Contains(camera, "坐姿") || videoHasAny(scene, "沙发", "座位", "椅子", "长椅"):
		choices = []string{"在现场可坐的位置自然坐稳，肩膀放松", "自然坐稳后微微侧身，双手轻松放好"}
	case strings.Contains(camera, "近景"):
		choices = []string{"正面平视自然看向镜头", "轻轻侧过脸后回看镜头，神情放松", "下巴轻抬放松，平静看向镜头"}
	default:
		choices = []string{"自然站稳，双臂轻松放好", "轻轻侧身回看镜头，身体保持放松", "轻轻整理衣摆后自然停顿"}
	}
	for _, choice := range choices {
		if strings.HasPrefix(previous, choice) {
			previous = choice
			break
		}
	}
	return visualStyleChoice(seed, choices, previous) + "，不额外添加道具或另一项活动"
}

func visualStyleEnvironmentSpecified(prompt string) bool {
	for _, clause := range visualConstraintClauses(prompt) {
		clause = visualRoleLocationClause(clause)
		if videoHasAny(clause, "雨", "雪", "晴", "阴天", "白天", "夜", "日落", "黄昏", "清晨", "正午", "凌晨", "商场", "街头", "便利店", "地铁", "rain", "snow", "sunny", "night", "daylight", "sunset", "dawn") {
			return true
		}
	}
	return false
}

func visualStyleChoice(seed *uint64, choices []string, previous string) string {
	alternatives := []string{}
	for _, value := range choices {
		if value != previous {
			alternatives = append(alternatives, value)
		}
	}
	if len(alternatives) == 0 {
		alternatives = choices
	}
	return visualChoice(seed, alternatives)
}
