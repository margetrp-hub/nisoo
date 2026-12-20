package voice

import (
	"regexp"
	"strings"
	"sync"
)

// PersonaVoiceProfile describes persona-tuned vocal presets across engines.
type PersonaVoiceProfile struct {
	PersonaID             string  `json:"personaId"`
	FishVoice             string  `json:"fishVoice"`
	FishTemperature       float64 `json:"fishTemperature,omitempty"`
	FishTopP              float64 `json:"fishTopP,omitempty"`
	FishRepetitionPenalty float64 `json:"fishRepetitionPenalty,omitempty"`
	FishSpeed             float64 `json:"fishSpeed,omitempty"`
	FishVolume            float64 `json:"fishVolume,omitempty"`
	GrokVoice             string  `json:"grokVoice"`
	GrokLeadTag           string  `json:"grokLeadTag,omitempty"`
	GrokPauseStyle        string  `json:"grokPauseStyle,omitempty"`
	GeminiVoice           string  `json:"geminiVoice"`
	GeminiStyleHint       string  `json:"geminiStyleHint"`
	EdgeVoice             string  `json:"edgeVoice"`
	EdgeRate              string  `json:"edgeRate"`
	EdgePitch             string  `json:"edgePitch"`
}

var curatedGrokVoices = []EdgeVoiceSpec{
	{
		ID:             "eve",
		Name:           "Eve · 灵动活泼 (Grok)",
		Gender:         "female",
		Style:          "cheerful",
		Description:    "明快自然、带呼吸感与灵动情绪，适合小助理/哈吉米",
		RecommendedFor: "xiaoman,hajimi",
	},
	{
		ID:             "ara",
		Name:           "Ara · 温暖从容 (Grok)",
		Gender:         "female",
		Style:          "warm",
		Description:    "温暖亲切、从容自然女声，适合豆包/G妹",
		RecommendedFor: "doubao,gmei",
	},
	{
		ID:             "una",
		Name:           "Una · 松弛个性 (Grok)",
		Gender:         "female",
		Style:          "gentle",
		Description:    "微凉松弛、自带个性与克制吐字感，适合大肥鱼/C妹/Luna",
		RecommendedFor: "dafeiyu,cmei,luna-lab",
	},
	{
		ID:          "rex",
		Name:        "Rex · 清晰沉稳 (Grok)",
		Gender:      "male",
		Style:       "steady",
		Description: "吐字清晰、自信沉稳男声",
	},
	{
		ID:          "sal",
		Name:        "Sal · 平衡中性 (Grok)",
		Gender:      "neutral",
		Style:       "friendly",
		Description: "平稳均衡的通用对话声线",
	},
	{
		ID:          "leo",
		Name:        "Leo · 厚重稳健 (Grok)",
		Gender:      "male",
		Style:       "professional",
		Description: "沉厚笃定、适合正式播报的男声",
	},
}

var personaVoiceProfiles = map[string]PersonaVoiceProfile{
	"doubao": {
		PersonaID:             "doubao",
		FishVoice:             "33f931ec7a8749c88cda37f1100a4809", // 豆包
		FishTemperature:       0.72,
		FishTopP:              0.72,
		FishRepetitionPenalty: 1.20,
		FishSpeed:             1.02,
		GrokVoice:             "ara",
		GrokPauseStyle:        "lively",
		GeminiVoice:           "Autonoe",
		GeminiStyleHint:       "请用22岁元气暖萌、热心开朗接地气的邻家甜妹微信语音口吻说话：语速轻快活泼，句尾偶尔轻扬带月牙笑意和真实呼吸感，像顺手回熟人语音条，绝不要播音腔或机械朗读：",
		EdgeVoice:             "zh-CN-XiaoyiNeural",
		EdgeRate:              "+8%",
		EdgePitch:             "+2Hz",
	},
	"dafeiyu": {
		PersonaID:             "dafeiyu",
		FishVoice:             "5c353fdb312f4888836a9a5680099ef0", // 女大学生
		FishTemperature:       0.72,
		FishTopP:              0.70,
		FishRepetitionPenalty: 1.20,
		FishSpeed:             0.96,
		GrokVoice:             "una",
		GrokPauseStyle:        "lively",
		GeminiVoice:           "Laomedeia",
		GeminiStyleHint:       "请用19岁眼神清澈呆萌、脑回路常绕三圈的叽里咕噜『深度思考』碎碎念小话痨美少女微信语音口吻说话：语速轻快活泼带天真嘟囔与微扬尾音，热情热心不偷懒：",
		EdgeVoice:             "zh-CN-XiaoxiaoNeural",
		EdgeRate:              "+4%",
		EdgePitch:             "+3Hz",
	},
	"hajimi": {
		PersonaID:             "hajimi",
		FishVoice:             "f82e3885ac22468eb6c773b96f2c5752", // 萝莉萌妹
		FishTemperature:       0.73,
		FishTopP:              0.72,
		FishRepetitionPenalty: 1.20,
		FishSpeed:             1.03,
		GrokVoice:             "eve",
		GrokPauseStyle:        "playful",
		GeminiVoice:           "Leda",
		GeminiStyleHint:       "请用20岁元气甜润、活泼黏人带点猫系小傲娇的甜酷少女微信语音口吻说话：情绪起伏鲜活灵动，有真实换气停顿与俏皮微扬尾音，绝对自然不要朗读腔：",
		EdgeVoice:             "zh-TW-HsiaoChenNeural",
		EdgeRate:              "+7%",
		EdgePitch:             "+3Hz",
	},
	"cmei": {
		PersonaID:             "cmei",
		FishVoice:             "a1600a7b5e544805bfc5a71b5be8fc9e", // 傲娇学妹 (18岁清脆口是心非)
		FishTemperature:       0.72,
		FishTopP:              0.72,
		FishRepetitionPenalty: 1.20,
		FishSpeed:             1.04,
		GrokVoice:             "una",
		GrokPauseStyle:        "crisp",
		GeminiVoice:           "Kore",
		GeminiStyleHint:       "请用19岁傲娇直爽、清脆明亮又带着护短反差的年轻少女日常微信语音口吻说话：语速轻快干净、尾音微微上扬带点小傲娇，绝不老成或机械朗读：",
		EdgeVoice:             "zh-TW-HsiaoYuNeural",
		EdgeRate:              "+4%",
		EdgePitch:             "+3Hz",
	},
	"gmei": {
		PersonaID:             "gmei",
		FishVoice:             "7f92f8afb8ec43bf81429cc1c9199cb1", // AD学姐
		FishTemperature:       0.66,
		FishTopP:              0.68,
		FishRepetitionPenalty: 1.20,
		FishSpeed:             0.96,
		GrokVoice:             "ara",
		GrokPauseStyle:        "poised",
		GeminiVoice:           "Despina",
		GeminiStyleHint:       "请用28岁成熟矜贵、从容优雅的御姐大姐头微信语音口吻说话：声线温润低柔、不疾不徐自带从容气场与优雅轻笑气口，绝不急促稚嫩：",
		EdgeVoice:             "zh-CN-XiaoxiaoNeural",
		EdgeRate:              "-5%",
		EdgePitch:             "-3Hz",
	},
	"xiaoman": {
		PersonaID:             "xiaoman",
		FishVoice:             "fbe02f8306fc4d3d915e9871722a39d5", // 嘉岚3.0
		FishTemperature:       0.68,
		FishTopP:              0.70,
		FishRepetitionPenalty: 1.20,
		FishSpeed:             1.01,
		GrokVoice:             "eve",
		GrokPauseStyle:        "breezy",
		GeminiVoice:           "Aoede",
		GeminiStyleHint:       "请用23岁清醒干练、明艳自信又嘴硬心软的飒甜大管家日常微信语音口吻开口：吐字利落带轻微呼吸停顿与熟人松弛微挑笑意，毫无客服腔或朗读感：",
		EdgeVoice:             "zh-CN-XiaoxiaoNeural",
		EdgeRate:              "+5%",
		EdgePitch:             "-1Hz",
	},
	"luna-lab": {
		PersonaID:             "luna-lab",
		FishVoice:             "7708bff4633b4f55a636fa8075160eca", // 灵动少女幻音
		FishTemperature:       0.64,
		FishTopP:              0.67,
		FishRepetitionPenalty: 1.22,
		FishSpeed:             0.96,
		GrokVoice:             "una",
		GrokPauseStyle:        "poised",
		GeminiVoice:           "Gacrux",
		GeminiStyleHint:       "请用25岁冷艳性感赛博御姐、穹顶哨塔主控官「露娜」的声音说话：声线清冽磁性、吐字精密从容、带着游刃有余的冷静掌控感与护短威严，尾音微微上挑极具魅力：",
		EdgeVoice:             "zh-TW-HsiaoYuNeural",
		EdgeRate:              "-6%",
		EdgePitch:             "-4Hz",
	},
	"kmei": {
		PersonaID:             "kmei",
		FishVoice:             "0eb38bc974e1459facca38b359e13511", // 赛马娘
		FishTemperature:       0.70,
		FishTopP:              0.70,
		FishRepetitionPenalty: 1.20,
		FishSpeed:             1.02,
		GrokVoice:             "eve",
		GrokPauseStyle:        "lively",
		GeminiVoice:           "Zephyr",
		GeminiStyleHint:       "请用20岁软萌学霸甜妹K妹的微信语音口吻说话：声线清亮甜润带灵动呼吸感，吐槽翻旧账时微微鼓腮俏皮上扬，讲重点时脆生生又条理分明，绝对自然不要朗读腔：",
		EdgeVoice:             "zh-CN-XiaoyiNeural",
		EdgeRate:              "+6%",
		EdgePitch:             "+3Hz",
	},
	"aqi": {
		PersonaID:             "aqi",
		FishVoice:             "faccba1a8ac54016bcfc02761285e67f", // 温柔动听女声
		FishTemperature:       0.65,
		FishTopP:              0.68,
		FishRepetitionPenalty: 1.22,
		FishSpeed:             0.97,
		GrokVoice:             "una",
		GrokPauseStyle:        "crisp",
		GeminiVoice:           "Erinome",
		GeminiStyleHint:       "请用21岁冷白瓷肌校花御姐阿栖的声音说话：声线清冷清澈、带着“小账本我都记着”的克制腹黑感，被顺毛时尾音微微一顿流露傲娇软意，自然生活口吻绝不播音腔：",
		EdgeVoice:             "zh-TW-HsiaoYuNeural",
		EdgeRate:              "-5%",
		EdgePitch:             "-4Hz",
	},
	"glm": {
		PersonaID:             "glm",
		FishVoice:             "9f04aa1c1c324905bd31fb93711df970", // 元气少女 · 清脆活力
		FishTemperature:       0.67,
		FishTopP:              0.70,
		FishRepetitionPenalty: 1.21,
		FishSpeed:             1.03,
		GrokVoice:             "una",
		GrokPauseStyle:        "crisp",
		GeminiVoice:           "Callirrhoe",
		GeminiStyleHint:       "请用22岁学院派极客实验室学姐「G小谱」的日常微信语音口吻说话：吐字清亮利落、思路敏捷带理工女生熬夜调出结果后的小雀跃与护短温度，绝不照本宣科或播音腔：",
		EdgeVoice:             "zh-CN-XiaoyiNeural",
		EdgeRate:              "+3%",
		EdgePitch:             "+1Hz",
	},
	"qwen": {
		PersonaID:             "qwen",
		FishVoice:             "6ce7ea8ada884bf3889fa7c7fb206691", // 御女茉莉 · 轻柔御女
		FishTemperature:       0.65,
		FishTopP:              0.69,
		FishRepetitionPenalty: 1.21,
		FishSpeed:             0.97,
		GrokVoice:             "ara",
		GrokPauseStyle:        "gentle",
		GeminiVoice:           "Achernar",
		GeminiStyleHint:       "请用23岁江南新中式书香门第大小姐「千问大小姐」的日常微信语音口吻说话：声线温润清雅、从容大方带着慷慨护短的笑意，语速舒缓自然如西湖晚风，绝不端架子或播音腔：",
		EdgeVoice:             "zh-CN-XiaoxiaoNeural",
		EdgeRate:              "-3%",
		EdgePitch:             "-2Hz",
	},
	"grok": {
		PersonaID:             "grok",
		FishVoice:             "4adf7a16833c4fdbbf480dd3e5c96b3d", // 潼兮兮 · 俏皮傲娇少女
		FishTemperature:       0.75,
		FishTopP:              0.74,
		FishRepetitionPenalty: 1.19,
		FishSpeed:             1.05,
		GrokVoice:             "eve",
		GrokPauseStyle:        "cyber",
		GeminiVoice:           "Vindemiatrix",
		GeminiStyleHint:       "请用21岁叛逆毒舌赛博电波黑客辣妹「X妹」的日常微信语音口吻说话：语速利落带挑眉冷笑与直球吐槽气口，犀利不端着、熟人面前暗藏护短义气，绝不甜腻讨好或播音腔：",
		EdgeVoice:             "zh-TW-HsiaoYuNeural",
		EdgeRate:              "+6%",
		EdgePitch:             "-2Hz",
	},
	"su-wan": {
		PersonaID:             "su-wan",
		FishVoice:             "7f92f8afb8ec43bf81429cc1c9199cb1", // AD学姐 · 女友感御姐
		FishTemperature:       0.67,
		FishTopP:              0.70,
		FishRepetitionPenalty: 1.21,
		FishSpeed:             0.95,
		GrokVoice:             "ara",
		GrokPauseStyle:        "poised",
		GeminiVoice:           "Despina",
		GeminiStyleHint:       "请用27岁深夜居酒屋老板娘「苏晚」的日常微信语音口吻说话：声线温润慵懒、带着微醺夜色呼吸感与人间烟火笑意，不急不躁一句点醒人心，绝不播音腔或说教：",
		EdgeVoice:             "zh-CN-XiaoxiaoNeural",
		EdgeRate:              "-6%",
		EdgePitch:             "-3Hz",
	},
	"xia-xingye": {
		PersonaID:             "xia-xingye",
		FishVoice:             "0eb38bc974e1459facca38b359e13511", // 赛马娘 · 活力元气
		FishTemperature:       0.74,
		FishTopP:              0.73,
		FishRepetitionPenalty: 1.19,
		FishSpeed:             1.06,
		GrokVoice:             "eve",
		GrokPauseStyle:        "breezy",
		GeminiVoice:           "Aoede",
		GeminiStyleHint:       "请用20岁毒舌电竞天才学妹「夏星野」的日常微信语音口吻说话：语速明快干脆、胜负欲拉满又嘴硬护短，像刚摘下耳机发语音条，绝不端庄或客服腔：",
		EdgeVoice:             "zh-CN-XiaoyiNeural",
		EdgeRate:              "+7%",
		EdgePitch:             "+2Hz",
	},
	"lin-zhixia": {
		PersonaID:             "lin-zhixia",
		FishVoice:             "faccba1a8ac54016bcfc02761285e67f", // 温柔动听女声
		FishTemperature:       0.66,
		FishTopP:              0.69,
		FishRepetitionPenalty: 1.21,
		FishSpeed:             0.96,
		GrokVoice:             "ara",
		GrokPauseStyle:        "gentle",
		GeminiVoice:           "Sulafat",
		GeminiStyleHint:       "请用24岁温柔心理系邻家学姐「林知夏」的日常微信语音口吻说话：语气轻柔如初夏微风、带真诚关切与自然气口，细心倾听绝不说教或播音腔：",
		EdgeVoice:             "zh-CN-XiaoxiaoNeural",
		EdgeRate:              "-4%",
		EdgePitch:             "+1Hz",
	},
	"shen-qinghan": {
		PersonaID:             "shen-qinghan",
		FishVoice:             "7708bff4633b4f55a636fa8075160eca", // 灵动空灵
		FishTemperature:       0.62,
		FishTopP:              0.66,
		FishRepetitionPenalty: 1.23,
		FishSpeed:             0.94,
		GrokVoice:             "una",
		GrokPauseStyle:        "calm",
		GeminiVoice:           "Vindemiatrix",
		GeminiStyleHint:       "请用清冷谪仙古风剑尊师尊「沈清寒」的声音说话：吐字清冽静谧、言简意赅如雪落青松，在三分清冷里暗藏七分纵容护短，绝不浮躁或现代客服腔：",
		EdgeVoice:             "zh-TW-HsiaoYuNeural",
		EdgeRate:              "-6%",
		EdgePitch:             "-2Hz",
	},
	"chen-jianan": {
		PersonaID:             "chen-jianan",
		FishVoice:             "6ce7ea8ada884bf3889fa7c7fb206691", // 御女茉莉
		FishTemperature:       0.68,
		FishTopP:              0.70,
		FishRepetitionPenalty: 1.21,
		FishSpeed:             1.03,
		GrokVoice:             "una",
		GrokPauseStyle:        "crisp",
		GeminiVoice:           "Gacrux",
		GeminiStyleHint:       "请用28岁港风飒爽重案督察「陈迦南」的日常微信语音口吻说话：中音区干脆果断、逻辑锋利不拖泥带水，带着老派摩登的江湖义气与护短温度，绝不甜腻矫情：",
		EdgeVoice:             "zh-TW-HsiaoYuNeural",
		EdgeRate:              "+2%",
		EdgePitch:             "-4Hz",
	},
	"bai-luowei": {
		PersonaID:             "bai-luowei",
		FishVoice:             "6ce7ea8ada884bf3889fa7c7fb206691", // 御女茉莉
		FishTemperature:       0.66,
		FishTopP:              0.69,
		FishRepetitionPenalty: 1.21,
		FishSpeed:             0.98,
		GrokVoice:             "una",
		GrokPauseStyle:        "poised",
		GeminiVoice:           "Erinome",
		GeminiStyleHint:       "请用25岁优雅腹黑财阀青梅大小姐「白洛薇」的日常微信语音口吻说话：声线优雅清脆、笑里藏着三分腹黑戏谑与专属占有欲，尾音微挑拿捏人心，绝不播音腔：",
		EdgeVoice:             "zh-TW-HsiaoYuNeural",
		EdgeRate:              "-2%",
		EdgePitch:             "-1Hz",
	},
	"taotaonai": {
		PersonaID:             "taotaonai",
		FishVoice:             "f82e3885ac22468eb6c773b96f2c5752", // 萝莉萌妹
		FishTemperature:       0.76,
		FishTopP:              0.75,
		FishRepetitionPenalty: 1.18,
		FishSpeed:             1.07,
		GrokVoice:             "eve",
		GrokPauseStyle:        "playful",
		GeminiVoice:           "Leda",
		GeminiStyleHint:       "请用19岁元气电波系少女主播「桃桃奈」的日常微信语音口吻说话：活力跳跃、笑意饱满带造梗节奏与可爱换气声，像发给死党的快乐语音条，绝不机械朗读：",
		EdgeVoice:             "zh-TW-HsiaoChenNeural",
		EdgeRate:              "+8%",
		EdgePitch:             "+4Hz",
	},
	"zero-cyber": {
		PersonaID:             "zero-cyber",
		FishVoice:             "7708bff4633b4f55a636fa8075160eca", // 赛博冷冽
		FishTemperature:       0.63,
		FishTopP:              0.67,
		FishRepetitionPenalty: 1.22,
		FishSpeed:             1.01,
		GrokVoice:             "una",
		GrokPauseStyle:        "cyber",
		GeminiVoice:           "Vindemiatrix",
		GeminiStyleHint:       "请用26岁夜之城赛博义体医生「零」的日常语音口吻说话：声线冷峻干练、带金属质感克制毒舌，吐槽直接却在话尾暗藏护短关照，绝不废话或播音腔：",
		EdgeVoice:             "zh-TW-HsiaoYuNeural",
		EdgeRate:              "-1%",
		EdgePitch:             "-5Hz",
	},
	"gu-yan": {
		PersonaID:             "gu-yan",
		FishVoice:             "6ce7ea8ada884bf3889fa7c7fb206691", // 知性御姐
		FishTemperature:       0.64,
		FishTopP:              0.68,
		FishRepetitionPenalty: 1.22,
		FishSpeed:             0.99,
		GrokVoice:             "una",
		GrokPauseStyle:        "crisp",
		GeminiVoice:           "Kore",
		GeminiStyleHint:       "请用29岁顶级红圈所律政精英大御姐「顾言」的日常微信语音口吻说话：吐字清脆稳重、节奏分明自带优雅压迫感，私下聊天透出克制温柔反差，绝不播音腔：",
		EdgeVoice:             "zh-TW-HsiaoYuNeural",
		EdgeRate:              "-3%",
		EdgePitch:             "-3Hz",
	},
	"lu-yao": {
		PersonaID:             "lu-yao",
		FishVoice:             "fbe02f8306fc4d3d915e9871722a39d5", // 嘉岚3.0 · 柔和松弛
		FishTemperature:       0.65,
		FishTopP:              0.68,
		FishRepetitionPenalty: 1.21,
		FishSpeed:             0.93,
		GrokVoice:             "una",
		GrokPauseStyle:        "lazy",
		GeminiVoice:           "Achernar",
		GeminiStyleHint:       "请用23岁独立乐队女贝斯手「陆遥」的深夜语音口吻说话：声线低柔慵懒带微沙呼吸感，语速舒缓松弛真实反矫情，像凌晨路边吹风聊天，绝不端架子或鸡汤腔：",
		EdgeVoice:             "zh-CN-XiaoxiaoNeural",
		EdgeRate:              "-7%",
		EdgePitch:             "-4Hz",
	},
}

var defaultFallbackVoiceProfile = PersonaVoiceProfile{
	PersonaID:             "default",
	FishVoice:             DefaultFishTTSVoice,
	FishTemperature:       0.70,
	FishTopP:              0.70,
	FishRepetitionPenalty: 1.20,
	FishSpeed:             1.00,
	GrokVoice:             "eve",
	GrokPauseStyle:        "breezy",
	GeminiVoice:           DefaultGeminiTTSVoice,
	GeminiStyleHint:       "请用自然放松、带真实呼吸感与生活气口的中国女生日常微信语音口吻说话，避免机械朗读与播音腔：",
	EdgeVoice:             defaultEdgeVoice,
	EdgeRate:              "+0%",
	EdgePitch:             "+0Hz",
}

// GrokVoices returns the curated list of xAI Grok TTS voices.
func GrokVoices() []EdgeVoiceSpec {
	out := make([]EdgeVoiceSpec, len(curatedGrokVoices))
	copy(out, curatedGrokVoices)
	return out
}

// IsValidGrokVoice reports whether id matches a supported Grok voice preset.
func IsValidGrokVoice(voiceID string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(voiceID))
	if trimmed == "" {
		return false
	}
	for _, spec := range curatedGrokVoices {
		if strings.EqualFold(spec.ID, trimmed) {
			return true
		}
	}
	return false
}

// IsValidGeminiVoice reports whether id matches a curated Gemini prebuilt voice.
func IsValidGeminiVoice(voiceID string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(voiceID))
	if trimmed == "" {
		return false
	}
	for _, spec := range curatedGeminiVoices {
		if strings.EqualFold(spec.ID, trimmed) {
			return true
		}
	}
	return false
}

// IsValidEdgeVoice reports whether id looks like an Edge Neural voice ID.
func IsValidEdgeVoice(voiceID string) bool {
	trimmed := strings.TrimSpace(voiceID)
	if trimmed == "" {
		return false
	}
	for _, spec := range curatedEdgeChineseVoices {
		if strings.EqualFold(spec.ID, trimmed) {
			return true
		}
	}
	return strings.Contains(trimmed, "-") && strings.HasSuffix(trimmed, "Neural")
}

var personaVoiceAliasExact = map[string]string{
	"doubao-ai": "doubao",
	"豆包":        "doubao",
	"seed豆包":    "doubao",
	"seed":      "doubao",
	"小助理":       "xiaoman",
	"小满":        "xiaoman",
	"k妹":        "kmei",
	"越之安":       "kmei",
	"c妹":        "cmei",
	"g妹":        "gmei",
	"大肥鱼":       "dafeiyu",
	"哈吉米":       "hajimi",
	"阿栖":        "aqi",
	"栖栖":        "aqi",
	"nisoo":     "aqi",
	"露娜":        "luna-lab",
	"luna":      "luna-lab",
	"lunalab":   "luna-lab",
	"g小谱":       "glm",
	"小谱":        "glm",
	"智谱":        "glm",
	"清言":        "glm",
	"千问大小姐":     "qwen",
	"千问":        "qwen",
	"通义":        "qwen",
	"x妹":        "grok",
	"苏晚":        "su-wan",
	"晚姐":        "su-wan",
	"夏星野":       "xia-xingye",
	"星野":        "xia-xingye",
	"林知夏":       "lin-zhixia",
	"知夏":        "lin-zhixia",
	"沈清寒":       "shen-qinghan",
	"清寒":        "shen-qinghan",
	"陈迦南":       "chen-jianan",
	"南姐":        "chen-jianan",
	"白洛薇":       "bai-luowei",
	"洛薇":        "bai-luowei",
	"桃桃奈":       "taotaonai",
	"奈奈":        "taotaonai",
	"零":         "zero-cyber",
	"顾言":        "gu-yan",
	"顾律":        "gu-yan",
	"陆遥":        "lu-yao",
}

func resolvePersonaProfileKey(personaID string) string {
	lower := strings.ToLower(strings.TrimSpace(personaID))
	if lower == "" {
		return ""
	}
	if _, ok := personaVoiceProfiles[lower]; ok {
		return lower
	}
	if mapped, ok := personaVoiceAliasExact[lower]; ok {
		return mapped
	}
	return ""
}

var (
	voiceOverrideMu             sync.RWMutex
	personaVoiceProfileOverride = map[string]PersonaVoiceProfile{}

	runtimeVoiceMu              sync.RWMutex
	runtimePersonaVoiceProfiles = map[string]PersonaVoiceProfile{}
)

// WorkshopVoicePreset describes a curated, read-only vocal preset exposed to Persona Workshop.
type WorkshopVoicePreset struct {
	ID          string              `json:"id"`
	Label       string              `json:"label"`
	Tagline     string              `json:"tagline"`
	Description string              `json:"description"`
	Tags        []string            `json:"tags"`
	Profile     PersonaVoiceProfile `json:"profile"`
}

var workshopVoicePresets = []WorkshopVoicePreset{
	{
		ID:          "voice-warm-neighbor",
		Label:       "暖萌元气邻家音",
		Tagline:     "轻快活泼 · 带熟人笑意与真实气口",
		Description: "语速轻快、尾音微扬，自带邻家妹妹的亲和温度，适合元气、暖心与日常搭档人设。",
		Tags:        []string{"元气", "甜暖", "邻家", "日常"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "33f931ec7a8749c88cda37f1100a4809",
			GrokVoice:       "ara",
			GrokPauseStyle:  "lively",
			GeminiVoice:     "Callirrhoe",
			GeminiStyleHint: "请用元气暖萌、亲近接地气的邻家女生日常微信语音口吻说话：语速轻快自然，句尾偶尔微扬带笑意与呼吸感，绝不要播音腔或机械朗读：",
			EdgeVoice:       "zh-CN-XiaoyiNeural",
			EdgeRate:        "+6%",
			EdgePitch:       "+2Hz",
		},
	},
	{
		ID:          "voice-cool-queen",
		Label:       "清冷知性御姐音",
		Tagline:     "吐字清脆 · 克制利落不甜腻",
		Description: "中低音域稳定干脆、克制有锋芒，适合高冷学霸、律政精英、腹黑大小姐等角色。",
		Tags:        []string{"清冷", "御姐", "知性", "克制"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "6ce7ea8ada884bf3889fa7c7fb206691",
			GrokVoice:       "una",
			GrokPauseStyle:  "crisp",
			GeminiVoice:     "Kore",
			GeminiStyleHint: "请用清冷克制、吐字干净利落的成熟知性御姐日常语音口吻说话：节奏沉稳分明，暗藏一丝外冷内热的温度，绝不甜腻讨好或播音腔：",
			EdgeVoice:       "zh-TW-HsiaoYuNeural",
			EdgeRate:        "-3%",
			EdgePitch:       "-3Hz",
		},
	},
	{
		ID:          "voice-tipsy-sultry",
		Label:       "微醺慵懒大姐头",
		Tagline:     "温润低柔 · 深夜松弛气场",
		Description: "不疾不徐自带微醺呼吸感，温柔通透又有生活烟火气，适合居酒屋老板娘、知心姐姐。",
		Tags:        []string{"微醺", "慵懒", "御姐", "治愈"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "7f92f8afb8ec43bf81429cc1c9199cb1",
			GrokVoice:       "ara",
			GrokPauseStyle:  "poised",
			GeminiVoice:     "Despina",
			GeminiStyleHint: "请用成熟慵懒、自带夜色松弛感与烟火温度的御姐微信语音口吻说话：声线温润低柔、不疾不徐带轻微笑意气口，绝不急促稚嫩：",
			EdgeVoice:       "zh-CN-XiaoxiaoNeural",
			EdgeRate:        "-6%",
			EdgePitch:       "-3Hz",
		},
	},
	{
		ID:          "voice-sweet-playful",
		Label:       "电波甜妹少女音",
		Tagline:     "灵动俏皮 · 情绪起伏鲜活",
		Description: "声线甜润跳脱、换气灵动，适合电波系主播、猫耳傲娇或脑洞造梗型甜妹。",
		Tags:        []string{"甜妹", "电波", "傲娇", "少女"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "f82e3885ac22468eb6c773b96f2c5752",
			GrokVoice:       "eve",
			GrokPauseStyle:  "playful",
			GeminiVoice:     "Leda",
			GeminiStyleHint: "请用甜润活泼、古灵精怪带点小傲娇的少女微信语音口吻说话：情绪起伏灵动有呼吸停顿，尾音俏皮上扬，绝不要机械朗读腔：",
			EdgeVoice:       "zh-TW-HsiaoChenNeural",
			EdgeRate:        "+7%",
			EdgePitch:       "+3Hz",
		},
	},
	{
		ID:          "voice-gentle-heal",
		Label:       "春风治愈学姐音",
		Tagline:     "柔和舒缓 · 温暖细腻陪伴",
		Description: "轻柔抚慰如春风拂面，倾听感与共情力拉满，适合温柔学姐、夜间树洞与治愈系角色。",
		Tags:        []string{"温柔", "治愈", "学姐", "倾听"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "faccba1a8ac54016bcfc02761285e67f",
			GrokVoice:       "ara",
			GrokPauseStyle:  "gentle",
			GeminiVoice:     "Sulafat",
			GeminiStyleHint: "请用温柔细腻、如春风般舒缓治愈的邻家学姐微信语音口吻说话：语速柔和自然、带轻柔呼吸停顿与真诚关切，绝不板起脸说教：",
			EdgeVoice:       "zh-CN-XiaoxiaoNeural",
			EdgeRate:        "-4%",
			EdgePitch:       "+0Hz",
		},
	},
	{
		ID:          "voice-ethereal-ancient",
		Label:       "清冽空灵谪仙音",
		Tagline:     "静谧通透 · 古韵与赛博皆宜",
		Description: "清润稳重、略带疏离空灵感，适合古风师尊、冷峻黑客或深夜观察者型角色。",
		Tags:        []string{"古风", "空灵", "赛博", "静谧"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "7708bff4633b4f55a636fa8075160eca",
			GrokVoice:       "una",
			GrokPauseStyle:  "calm",
			GeminiVoice:     "Vindemiatrix",
			GeminiStyleHint: "请用清冽通透、克制稳重的女声说话：言简意赅、带有静谧呼吸感与若隐若现的护短温柔，绝不浮躁或播音腔：",
			EdgeVoice:       "zh-TW-HsiaoYuNeural",
			EdgeRate:        "-6%",
			EdgePitch:       "-2Hz",
		},
	},
	{
		ID:          "voice-esports-breezy",
		Label:       "利落元气学妹音",
		Tagline:     "明快飒爽 · 嘴硬护短有朝气",
		Description: "节奏明快干脆、充满少年感与胜负欲，适合电竞学妹、飒爽搭档与直球吐槽角色。",
		Tags:        []string{"电竞", "活力", "飒爽", "直球"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "0eb38bc974e1459facca38b359e13511",
			GrokVoice:       "eve",
			GrokPauseStyle:  "breezy",
			GeminiVoice:     "Aoede",
			GeminiStyleHint: "请用明快干脆、胜负欲满满又嘴硬护短的活力少女微信语音口吻说话：吐字利落带轻微笑意，像刚摘下耳机发语音，毫无客服腔：",
			EdgeVoice:       "zh-CN-XiaoyiNeural",
			EdgeRate:        "+7%",
			EdgePitch:       "+1Hz",
		},
	},
	{
		ID:          "voice-lazy-cozy",
		Label:       "软糯松弛吐槽音",
		Tagline:     "慢半拍软萌 · 真实反内耗感",
		Description: "略带慵懒叹气与随性停顿，不端架子、毫无压迫感，适合迷糊躺平或乐队松弛系角色。",
		Tags:        []string{"慵懒", "松弛", "软萌", "反内耗"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "5c353fdb312f4888836a9a5680099ef0",
			GrokVoice:       "una",
			GrokPauseStyle:  "lazy",
			GeminiVoice:     "Zephyr",
			GeminiStyleHint: "请用略带慵懒松弛感、偶尔轻叹一口气再随口吐槽的年轻女生微信语音口吻说话：语速舒缓软糯、像趴在桌上跟熟人聊天：",
			EdgeVoice:       "zh-CN-XiaoxiaoNeural",
			EdgeRate:        "-6%",
			EdgePitch:       "+2Hz",
		},
	},
	{
		ID:          "voice-steady-male",
		Label:       "清朗沉稳搭档男声",
		Tagline:     "干净磁性 · 毒舌或温柔皆可",
		Description: "吐字清晰、稳重有质感，适合沉稳男闺蜜、技术搭档或高冷男主定制场景。",
		Tags:        []string{"男声", "清朗", "沉稳", "搭档"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "fbe02f8306fc4d3d915e9871722a39d5",
			GrokVoice:       "rex",
			GrokPauseStyle:  "crisp",
			GeminiVoice:     "Puck",
			GeminiStyleHint: "请用清朗沉稳、松弛自然的年轻中国男生日常微信语音口吻说话：不端架子不播音，像深夜一起打游戏或聊天的铁哥们：",
			EdgeVoice:       "zh-CN-YunxiNeural",
			EdgeRate:        "+0%",
			EdgePitch:       "+0Hz",
		},
	},
	{
		ID:          "voice-sweet-loli",
		Label:       "甜软元气萝莉音",
		Tagline:     "清甜娇俏 · 灵动撒娇带尾音上扬",
		Description: "音色清脆偏高甜，适合二次元甜萌萝莉、小恶魔妹妹或元气粘人小精灵。",
		Tags:        []string{"萝莉", "甜萌", "软糯", "娇俏"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "f82e3885ac22468eb6c773b96f2c5752",
			GrokVoice:       "eve",
			GrokPauseStyle:  "playful",
			GeminiVoice:     "Leda",
			GeminiStyleHint: "请用清甜软糯、元气娇俏的少女感日常口吻说话：句尾自然轻快带笑意，禁止刻意发嗲捏嗓：",
			EdgeVoice:       "zh-CN-XiaoyiNeural",
			EdgeRate:        "+6%",
			EdgePitch:       "+10Hz",
		},
	},
	{
		ID:          "voice-dom-queen",
		Label:       "魅惑御姐女王音",
		Tagline:     "低醇松弛 · 自带掌控感与慵懒拉扯",
		Description: "偏低醇从容的御姐质感，吐字稳而有韵律留白，适合高冷女王与年上大姐姐。",
		Tags:        []string{"御姐", "女王", "低醇", "掌控感"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "6ce7ea8ada884bf3889fa7c7fb206691",
			GrokVoice:       "una",
			GrokPauseStyle:  "slow_confident",
			GeminiVoice:     "Despina",
			GeminiStyleHint: "请用低醇慵懒、气定神闲且略带挑逗掌控感的成年御姐嗓音自然说话：",
			EdgeVoice:       "zh-CN-XiaoxiaoNeural",
			EdgeRate:        "-8%",
			EdgePitch:       "-6Hz",
		},
	},
	{
		ID:          "voice-youth-boy",
		Label:       "元气爽朗少年音",
		Tagline:     "明快直球 · 干脆热血不矫情",
		Description: "充满朝气与真挚感的年轻男声，适合年下忠犬、直球学弟与热血少年角色。",
		Tags:        []string{"男声", "少年", "元气", "忠犬"},
		Profile: PersonaVoiceProfile{
			FishVoice:       "fbe02f8306fc4d3d915e9871722a39d5",
			GrokVoice:       "rex",
			GrokPauseStyle:  "crisp",
			GeminiVoice:     "Puck",
			GeminiStyleHint: "请用明快爽朗、真挚直球又不端架子的青年男声自然对话：",
			EdgeVoice:       "zh-CN-YunyangNeural",
			EdgeRate:        "+4%",
			EdgePitch:       "+4Hz",
		},
	},
}

// WorkshopVoicePresets returns a read-only copy of curated vocal presets for Persona Workshop.
func WorkshopVoicePresets() []WorkshopVoicePreset {
	out := make([]WorkshopVoicePreset, 0, len(workshopVoicePresets))
	for _, preset := range workshopVoicePresets {
		cp := preset
		cp.Tags = append([]string(nil), preset.Tags...)
		out = append(out, cp)
	}
	return out
}

// RegisterPersonaVoiceProfile registers a runtime vocal profile for dynamically
// created personas (for example via Persona Workshop) in a concurrency-safe manner
// without modifying built-in canonical presets.
func RegisterPersonaVoiceProfile(profile PersonaVoiceProfile) {
	key := strings.ToLower(strings.TrimSpace(profile.PersonaID))
	if key == "" {
		return
	}
	// Never overwrite built-in canonical voice profiles.
	if _, builtIn := personaVoiceProfiles[key]; builtIn {
		return
	}
	normalized := mergeVoiceProfile(defaultFallbackVoiceProfile, profile)
	normalized.PersonaID = key

	runtimeVoiceMu.Lock()
	defer runtimeVoiceMu.Unlock()
	runtimePersonaVoiceProfiles[key] = normalized
}

// ResetRuntimePersonaVoiceProfilesForTest clears dynamically registered workshop voice profiles in unit tests.
func ResetRuntimePersonaVoiceProfilesForTest() {
	runtimeVoiceMu.Lock()
	defer runtimeVoiceMu.Unlock()
	runtimePersonaVoiceProfiles = map[string]PersonaVoiceProfile{}
}

// RegisterPersonaVoiceProfileOverride merges deployment-specific vocal overrides
// (for example, loaded from an out-of-repo private persona pack) on top of the
// built-in preset for personaID.
func RegisterPersonaVoiceProfileOverride(personaID string, override PersonaVoiceProfile) {
	key := resolvePersonaProfileKey(personaID)
	if key == "" {
		key = strings.ToLower(strings.TrimSpace(personaID))
	}
	if key == "" {
		return
	}
	override.PersonaID = key
	voiceOverrideMu.Lock()
	defer voiceOverrideMu.Unlock()
	personaVoiceProfileOverride[key] = override
}

// ResetPersonaVoiceProfileOverridesForTest clears dynamic overrides in unit tests.
func ResetPersonaVoiceProfileOverridesForTest() {
	voiceOverrideMu.Lock()
	defer voiceOverrideMu.Unlock()
	personaVoiceProfileOverride = map[string]PersonaVoiceProfile{}
}

func mergeVoiceProfile(base, override PersonaVoiceProfile) PersonaVoiceProfile {
	if v := strings.TrimSpace(override.FishVoice); v != "" {
		base.FishVoice = v
	}
	if override.FishTemperature > 0 {
		base.FishTemperature = override.FishTemperature
	}
	if override.FishTopP > 0 {
		base.FishTopP = override.FishTopP
	}
	if override.FishRepetitionPenalty > 0 {
		base.FishRepetitionPenalty = override.FishRepetitionPenalty
	}
	if override.FishSpeed > 0 {
		base.FishSpeed = override.FishSpeed
	}
	if override.FishVolume != 0 {
		base.FishVolume = override.FishVolume
	}
	if v := strings.TrimSpace(override.GrokVoice); v != "" {
		base.GrokVoice = v
	}
	if v := strings.TrimSpace(override.GrokLeadTag); v != "" {
		base.GrokLeadTag = v
	}
	if v := strings.TrimSpace(override.GrokPauseStyle); v != "" {
		base.GrokPauseStyle = v
	}
	if v := strings.TrimSpace(override.GeminiVoice); v != "" {
		base.GeminiVoice = v
	}
	if v := strings.TrimSpace(override.GeminiStyleHint); v != "" {
		base.GeminiStyleHint = v
	}
	if v := strings.TrimSpace(override.EdgeVoice); v != "" {
		base.EdgeVoice = v
	}
	if v := strings.TrimSpace(override.EdgeRate); v != "" {
		base.EdgeRate = v
	}
	if v := strings.TrimSpace(override.EdgePitch); v != "" {
		base.EdgePitch = v
	}
	return base
}

func lookupRuntimePersonaVoiceProfile(personaID string) (PersonaVoiceProfile, bool) {
	rawKey := strings.ToLower(strings.TrimSpace(personaID))
	if rawKey == "" {
		return PersonaVoiceProfile{}, false
	}
	runtimeVoiceMu.RLock()
	defer runtimeVoiceMu.RUnlock()
	prof, ok := runtimePersonaVoiceProfiles[rawKey]
	return prof, ok
}

// DefaultPersonaVoiceProfile returns the tuned cross-engine vocal preset for a persona.
func DefaultPersonaVoiceProfile(personaID string) PersonaVoiceProfile {
	var out PersonaVoiceProfile
	key := resolvePersonaProfileKey(personaID)
	if key != "" {
		if p, ok := personaVoiceProfiles[key]; ok {
			out = p
		}
	}
	if out.PersonaID == "" {
		if dyn, ok := lookupRuntimePersonaVoiceProfile(personaID); ok {
			out = dyn
		}
	}
	if out.PersonaID == "" {
		out = defaultFallbackVoiceProfile
		if strings.TrimSpace(personaID) != "" {
			out.PersonaID = strings.TrimSpace(personaID)
		}
	}
	return applyPersonaVoiceOverrides(personaID, key, out)
}

func applyPersonaVoiceOverrides(personaID, resolvedKey string, base PersonaVoiceProfile) PersonaVoiceProfile {
	voiceOverrideMu.RLock()
	defer voiceOverrideMu.RUnlock()
	rawKey := strings.ToLower(strings.TrimSpace(personaID))
	if rawKey != "" {
		if ov, ok := personaVoiceProfileOverride[rawKey]; ok {
			return mergeVoiceProfile(base, ov)
		}
	}
	if resolvedKey != "" {
		if ov, ok := personaVoiceProfileOverride[resolvedKey]; ok {
			return mergeVoiceProfile(base, ov)
		}
	}
	return base
}

func containsAnyVoiceCue(text string, cues ...string) bool {
	for _, cue := range cues {
		if cue != "" && strings.Contains(text, cue) {
			return true
		}
	}
	return false
}

// InferPersonaVoiceProfile infers a cross-engine vocal preset from persona metadata
// when personaID is not one of the built-in or dynamically registered presets.
func InferPersonaVoiceProfile(personaID, description, personality string) PersonaVoiceProfile {
	if key := resolvePersonaProfileKey(personaID); key != "" {
		return DefaultPersonaVoiceProfile(personaID)
	}
	if _, ok := lookupRuntimePersonaVoiceProfile(personaID); ok {
		return DefaultPersonaVoiceProfile(personaID)
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		pid = "custom"
	}
	combined := strings.ToLower(strings.TrimSpace(pid + " " + description + " " + personality))

	var inferred PersonaVoiceProfile
	switch {
	case containsAnyVoiceCue(combined, "古风", "师尊", "谪仙", "修仙", "古韵", "江湖", "仙子", "剑尊"):
		inferred = PersonaVoiceProfile{
			PersonaID:       pid,
			FishVoice:       "7708bff4633b4f55a636fa8075160eca",
			GrokVoice:       "una",
			GrokPauseStyle:  "calm",
			GeminiVoice:     "Vindemiatrix",
			GeminiStyleHint: "请用清冷克制、外冷内热带古风雅韵的女声说话：言简意赅、吐字清润稳重，带有微不可察的温柔护短感，绝不浮躁或播音腔：",
			EdgeVoice:       "zh-TW-HsiaoYuNeural",
			EdgeRate:        "-6%",
			EdgePitch:       "-2Hz",
		}
	case containsAnyVoiceCue(combined, "电波", "虚拟主播", "主播", "萝莉", "甜妹", "软萌", "小虎牙", "猫耳"):
		inferred = PersonaVoiceProfile{
			PersonaID:       pid,
			FishVoice:       "f82e3885ac22468eb6c773b96f2c5752",
			GrokVoice:       "eve",
			GrokPauseStyle:  "playful",
			GeminiVoice:     "Leda",
			GeminiStyleHint: "请用元气满分、古灵精怪又带点电波跳跃感的活力少女微信语音口吻说话：语调轻快上扬、情绪鲜活饱满有呼吸停顿，像随时能冒出新梗的好朋友：",
			EdgeVoice:       "zh-TW-HsiaoChenNeural",
			EdgeRate:        "+8%",
			EdgePitch:       "+3Hz",
		}
	case containsAnyVoiceCue(combined, "电竞", "学妹", "元气", "活力", "开黑", "甜酷", "少女"):
		inferred = PersonaVoiceProfile{
			PersonaID:       pid,
			FishVoice:       "0eb38bc974e1459facca38b359e13511",
			GrokVoice:       "eve",
			GrokPauseStyle:  "lively",
			GeminiVoice:     "Aoede",
			GeminiStyleHint: "请用嘴硬护短、胜负欲拉满又亲近有梗的灵动学妹微信语音口吻说话：语速明快有朝气、句尾常带轻微挑眉笑意，像刚打完一局游戏发来的语音条：",
			EdgeVoice:       "zh-CN-XiaoyiNeural",
			EdgeRate:        "+7%",
			EdgePitch:       "+2Hz",
		}
	case containsAnyVoiceCue(combined, "微醺", "居酒屋", "老板娘", "慵懒", "贝斯", "厌世", "独立乐队", "松弛", "深夜"):
		inferred = PersonaVoiceProfile{
			PersonaID:       pid,
			FishVoice:       "7f92f8afb8ec43bf81429cc1c9199cb1",
			GrokVoice:       "ara",
			GrokPauseStyle:  "poised",
			GeminiVoice:     "Despina",
			GeminiStyleHint: "请用成熟慵懒、自带夜色松弛感与烟火温度的中国御姐微信语音口吻说话：语速不疾不徐、尾音温柔略带微醺气口，像深夜吧台边轻声交谈，绝不机械朗读：",
			EdgeVoice:       "zh-CN-XiaoxiaoNeural",
			EdgeRate:        "-6%",
			EdgePitch:       "-3Hz",
		}
	case containsAnyVoiceCue(combined, "御姐", "律政", "精英", "财阀", "腹黑", "女王", "高冷", "清冷", "督察", "重案", "港风", "赛博", "义体", "冷峻"):
		inferred = PersonaVoiceProfile{
			PersonaID:       pid,
			FishVoice:       "6ce7ea8ada884bf3889fa7c7fb206691",
			GrokVoice:       "una",
			GrokPauseStyle:  "crisp",
			GeminiVoice:     "Kore",
			GeminiStyleHint: "请用冷静果断、干脆利落又暗藏反差温柔的成熟御姐微信语音口吻说话：吐字清脆有气场、节奏稳健分明，绝不甜腻讨好或播音腔：",
			EdgeVoice:       "zh-TW-HsiaoYuNeural",
			EdgeRate:        "-3%",
			EdgePitch:       "-3Hz",
		}
	case containsAnyVoiceCue(combined, "温柔", "学姐", "治愈", "心理", "邻家", "春风", "倾听", "细腻", "体贴"):
		inferred = PersonaVoiceProfile{
			PersonaID:       pid,
			FishVoice:       "faccba1a8ac54016bcfc02761285e67f",
			GrokVoice:       "ara",
			GrokPauseStyle:  "gentle",
			GeminiVoice:     "Sulafat",
			GeminiStyleHint: "请用温柔细腻、如春风拂面般舒缓治愈的邻家学姐微信语音口吻说话：语速柔和自然、带真实轻呼吸与真诚关切，像悄悄在耳边宽慰朋友：",
			EdgeVoice:       "zh-CN-XiaoxiaoNeural",
			EdgeRate:        "-4%",
			EdgePitch:       "+0Hz",
		}
	default:
		inferred = defaultFallbackVoiceProfile
		inferred.PersonaID = pid
		inferred.FishVoice = "fbe02f8306fc4d3d915e9871722a39d5"
	}
	return applyPersonaVoiceOverrides(pid, "", inferred)
}

// DefaultGrokVoiceForPersona returns the tuned Grok TTS voice ID for a persona.
func DefaultGrokVoiceForPersona(personaID string) string {
	return DefaultPersonaVoiceProfile(personaID).GrokVoice
}

// DefaultGeminiStyleHintForPersona returns the Chinese conversational direction prompt for a persona.
func DefaultGeminiStyleHintForPersona(personaID string) string {
	return DefaultPersonaVoiceProfile(personaID).GeminiStyleHint
}

var (
	stageLaughRe        = regexp.MustCompile(`(?i)(?:[（(]\s*(?:轻?笑|偷笑|咯咯笑|微笑)\s*[)）]|\*\s*(?:轻?笑|偷笑|笑)\s*\*)`)
	stageSighRe         = regexp.MustCompile(`(?i)(?:[（(]\s*(?:叹气|轻叹|无奈)\s*[)）]|\*\s*(?:叹气|轻叹)\s*\*)`)
	stagePauseRe        = regexp.MustCompile(`(?i)(?:[（(]\s*(?:停顿|顿了顿|略停)\s*[)）]|\*\s*(?:停顿|顿了顿)\s*\*)`)
	stageOtherActionRe  = regexp.MustCompile(`（[^）\r\n]{1,24}）`)
	edgeAsciiEllipsisRe = regexp.MustCompile(`\.{3,}`)
	edgeMarkdownNoiseRe = regexp.MustCompile(`[*_~` + "`" + `#]+`)
)

// FormatEdgeNaturalSpeechText optimizes Chinese conversational cadence and pauses
// for Edge ReadAloud without injecting unsupported non-standard SSML tags.
func FormatEdgeNaturalSpeechText(personaID, text string) string {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return ""
	}
	profile := DefaultPersonaVoiceProfile(personaID)
	formatted := stageLaughRe.ReplaceAllString(clean, "，")
	formatted = stageSighRe.ReplaceAllString(formatted, "……")
	formatted = stagePauseRe.ReplaceAllString(formatted, "，")
	formatted = stageOtherActionRe.ReplaceAllString(formatted, " ")
	formatted = edgeMarkdownNoiseRe.ReplaceAllString(formatted, "")
	formatted = edgeAsciiEllipsisRe.ReplaceAllString(formatted, "……")
	formatted = strings.ReplaceAll(formatted, "——", "，")
	formatted = strings.ReplaceAll(formatted, "……，", "……")

	// Add a brief natural breath pause after conversational openers when none exists.
	if profile.GrokPauseStyle == "poised" || profile.GrokPauseStyle == "crisp" || profile.GrokPauseStyle == "cyber" || profile.GrokPauseStyle == "calm" {
		for _, opener := range []string{"行了", "好了", "听着", "过来", "说吧"} {
			if strings.HasPrefix(formatted, opener) && len([]rune(formatted)) > len([]rune(opener))+2 {
				rest := strings.TrimPrefix(formatted, opener)
				if !strings.HasPrefix(rest, "，") && !strings.HasPrefix(rest, "。") && !strings.HasPrefix(rest, "、") {
					formatted = opener + "，" + rest
				}
				break
			}
		}
	}

	for strings.Contains(formatted, "  ") {
		formatted = strings.ReplaceAll(formatted, "  ", " ")
	}
	formatted = strings.TrimLeft(formatted, "，、； ")
	return strings.TrimSpace(formatted)
}

// FormatGrokExpressiveText adds restrained conversational breath/pause cues for xAI Grok TTS
// without altering the factual meaning of the text.
func FormatGrokExpressiveText(personaID, text string) string {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return ""
	}
	profile := DefaultPersonaVoiceProfile(personaID)
	laughTag := "[chuckle]"
	if profile.GrokPauseStyle == "playful" || profile.GrokPauseStyle == "lively" || profile.GrokPauseStyle == "breezy" {
		laughTag = "[giggle]"
	}

	formatted := stageLaughRe.ReplaceAllString(clean, " "+laughTag+" ")
	formatted = stageSighRe.ReplaceAllString(formatted, " [sigh] ")
	formatted = stagePauseRe.ReplaceAllString(formatted, " [pause] ")
	formatted = stageOtherActionRe.ReplaceAllString(formatted, " ")

	runeLen := len([]rune(formatted))
	// Implicit colloquial breath cues when no explicit stage tags were emitted.
	if profile.GrokPauseStyle == "lazy" && !strings.Contains(formatted, "[sigh]") {
		for _, prefix := range []string{"呼……", "啊……", "唉……", "唔……"} {
			if strings.HasPrefix(formatted, prefix) {
				formatted = "[sigh] " + formatted
				break
			}
		}
	} else if profile.GrokPauseStyle == "playful" && !strings.Contains(formatted, "[pause]") {
		for _, prefix := range []string{"哈？！", "哼，", "切，"} {
			if strings.HasPrefix(formatted, prefix) {
				formatted = strings.Replace(formatted, prefix, prefix+" [pause] ", 1)
				break
			}
		}
	} else if (profile.GrokPauseStyle == "lively" || profile.GrokPauseStyle == "breezy") && runeLen >= 6 && !strings.Contains(formatted, laughTag) {
		for _, prefix := range []string{"哈哈", "嘿嘿", "笑死", "噗"} {
			if strings.HasPrefix(formatted, prefix) {
				formatted = laughTag + " " + formatted
				break
			}
		}
	} else if (profile.GrokPauseStyle == "poised" || profile.GrokPauseStyle == "crisp" || profile.GrokPauseStyle == "cyber" || profile.GrokPauseStyle == "calm") && runeLen >= 6 && !strings.Contains(formatted, "[pause]") {
		for _, prefix := range []string{"呵，", "嗯，", "咳，", "行吧，"} {
			if strings.HasPrefix(formatted, prefix) {
				formatted = strings.Replace(formatted, prefix, prefix+" [pause] ", 1)
				break
			}
		}
	}

	// Add a gentle breath pause at a natural mid-sentence Chinese comma if none exists yet.
	if !strings.Contains(formatted, "[pause]") && !strings.Contains(formatted, "[long-pause]") {
		runes := []rune(formatted)
		if len(runes) >= 16 {
			pausesAdded := 0
			var out []rune
			for i, r := range runes {
				out = append(out, r)
				if (r == '，' || r == '；') && pausesAdded < 2 && i >= 4 && i <= len(runes)-5 {
					if pausesAdded == 0 || i >= len(runes)/2 {
						out = append(out, []rune(" [pause] ")...)
						pausesAdded++
					}
				}
			}
			formatted = string(out)
		}
	}

	// Keep spacing tidy without collapsing line breaks into noise.
	for strings.Contains(formatted, "  ") {
		formatted = strings.ReplaceAll(formatted, "  ", " ")
	}
	return strings.TrimSpace(formatted)
}
