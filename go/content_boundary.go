package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"unicode"
)

const (
	contentBoundaryActionModel   = "model"
	contentBoundaryActionRefuse  = "refuse"
	contentBoundaryActionCounter = "counter"
	contentBoundaryActionIgnore  = "ignore"

	nsfwLevelStrict  = "strict"
	nsfwLevelFashion = "fashion"
	nsfwLevelRelaxed = "relaxed"
)

type contentBoundaryPolicy struct {
	Enabled                   bool     `json:"enabled"`
	SexualAction              string   `json:"sexualAction"`
	ViolenceAction            string   `json:"violenceAction"`
	AbuseAction               string   `json:"abuseAction"`
	ProvocationAction         string   `json:"provocationAction"`
	SexualTriggers            []string `json:"sexualTriggers"`
	ViolenceTriggers          []string `json:"violenceTriggers"`
	AbuseTriggers             []string `json:"abuseTriggers"`
	ProvocationTriggers       []string `json:"provocationTriggers"`
	SexualContextExceptions   []string `json:"sexualContextExceptions"`
	ViolenceContextExceptions []string `json:"violenceContextExceptions"`
	AbuseContextExceptions    []string `json:"abuseContextExceptions"`
	SexualReplies             []string `json:"sexualReplies"`
	ViolenceReplies           []string `json:"violenceReplies"`
	AbuseReplies              []string `json:"abuseReplies"`
	ProvocationReplies        []string `json:"provocationReplies"`
	ModelInstruction          string   `json:"modelInstruction"`
	NSFWEnabled               bool     `json:"nsfwEnabled"`
	NSFWGroupLevel            string   `json:"nsfwGroupLevel"`
	NSFWPrivateLevel          string   `json:"nsfwPrivateLevel"`
	NSFQLockQQGroup           bool     `json:"nsfwLockQQGroup"`
	NSFWAllowedGroups         []string `json:"nsfwAllowedGroups"`
	EffectiveNSFWLevel        string   `json:"-"`

	// Pre-normalized trigger/exception slices populated once during decode.
	normSexualTriggers            []string
	normViolenceTriggers          []string
	normAbuseTriggers             []string
	normProvocationTriggers       []string
	normSexualContextExceptions   []string
	normViolenceContextExceptions []string
	normAbuseContextExceptions    []string
	normalizedReady               bool
}

type cachedBoundaryPolicy struct {
	raw    string
	policy contentBoundaryPolicy
}

var contentBoundaryDecodeCache atomic.Pointer[cachedBoundaryPolicy]

type contentBoundaryDecision struct {
	Category string
	Action   string
	Replies  []string
}

func preNormalizeBoundaryList(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if norm := normalizeBoundaryText(v); norm != "" {
			out = append(out, norm)
		}
	}
	return out
}

func decodeContentBoundaryPolicy(raw []byte) (contentBoundaryPolicy, error) {
	if cached := contentBoundaryDecodeCache.Load(); cached != nil && len(cached.raw) == len(raw) && cached.raw == string(raw) {
		return cached.policy, nil
	}
	// Single-pass JSON decode using pointer overrides for default-true / omitted bools.
	type contentBoundaryWire struct {
		contentBoundaryPolicy
		NSFQLockQQGroupPtr *bool `json:"nsfwLockQQGroup"`
		NSFWEnabledPtr     *bool `json:"nsfwEnabled"`
	}
	var wire contentBoundaryWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return contentBoundaryPolicy{}, err
	}
	policy := wire.contentBoundaryPolicy
	if wire.NSFQLockQQGroupPtr == nil {
		policy.NSFQLockQQGroup = true
	} else {
		policy.NSFQLockQQGroup = *wire.NSFQLockQQGroupPtr
	}
	if wire.NSFWEnabledPtr != nil {
		policy.NSFWEnabled = *wire.NSFWEnabledPtr
	} else if policy.NSFWGroupLevel == "" && policy.NSFWPrivateLevel == "" {
		policy.NSFWEnabled = false
	}
	if !validContentBoundaryAction(policy.SexualAction) ||
		!validContentBoundaryAction(policy.ViolenceAction) ||
		!validContentBoundaryAction(policy.AbuseAction) ||
		!validContentBoundaryAction(policy.ProvocationAction) {
		return policy, errors.New("content boundary policy contains an invalid action")
	}
	if strings.TrimSpace(policy.NSFWGroupLevel) == "" {
		policy.NSFWGroupLevel = nsfwLevelStrict
	} else if !validNSFWLevel(policy.NSFWGroupLevel) {
		return policy, errors.New("content boundary policy contains an invalid nsfwGroupLevel")
	} else {
		policy.NSFWGroupLevel = normalizeNSFWLevel(policy.NSFWGroupLevel, nsfwLevelStrict)
	}
	if strings.TrimSpace(policy.NSFWPrivateLevel) == "" {
		policy.NSFWPrivateLevel = nsfwLevelFashion
	} else if !validNSFWLevel(policy.NSFWPrivateLevel) {
		return policy, errors.New("content boundary policy contains an invalid nsfwPrivateLevel")
	} else {
		policy.NSFWPrivateLevel = normalizeNSFWLevel(policy.NSFWPrivateLevel, nsfwLevelFashion)
	}
	policy.normSexualTriggers = preNormalizeBoundaryList(policy.SexualTriggers)
	policy.normViolenceTriggers = preNormalizeBoundaryList(policy.ViolenceTriggers)
	policy.normAbuseTriggers = preNormalizeBoundaryList(policy.AbuseTriggers)
	policy.normProvocationTriggers = preNormalizeBoundaryList(policy.ProvocationTriggers)
	policy.normSexualContextExceptions = preNormalizeBoundaryList(policy.SexualContextExceptions)
	policy.normViolenceContextExceptions = preNormalizeBoundaryList(policy.ViolenceContextExceptions)
	policy.normAbuseContextExceptions = preNormalizeBoundaryList(policy.AbuseContextExceptions)
	policy.normalizedReady = true
	contentBoundaryDecodeCache.Store(&cachedBoundaryPolicy{raw: string(raw), policy: policy})
	return policy, nil
}

func validNSFWLevel(level string) bool {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case nsfwLevelStrict, nsfwLevelFashion, nsfwLevelRelaxed:
		return true
	default:
		return false
	}
}

func normalizeNSFWLevel(level, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case nsfwLevelStrict, nsfwLevelFashion, nsfwLevelRelaxed:
		return strings.ToLower(strings.TrimSpace(level))
	default:
		return fallback
	}
}

func effectiveNSFWLevel(policy contentBoundaryPolicy, transport, conversationKind, conversationRef string) string {
	if !policy.NSFWEnabled {
		return nsfwLevelStrict
	}
	kind := strings.ToLower(strings.TrimSpace(conversationKind))
	if kind == "group" {
		if len(policy.NSFWAllowedGroups) > 0 {
			ref := strings.TrimSpace(conversationRef)
			allowed := false
			for _, candidate := range policy.NSFWAllowedGroups {
				c := strings.TrimSpace(candidate)
				if c != "" && (c == "*" || c == ref) {
					allowed = true
					break
				}
			}
			if !allowed {
				return nsfwLevelStrict
			}
		}
		level := normalizeNSFWLevel(policy.NSFWGroupLevel, nsfwLevelStrict)
		tLower := strings.ToLower(strings.TrimSpace(transport))
		isQQ := strings.Contains(tLower, "qq") || tLower == "aiocqhttp"
		if policy.NSFQLockQQGroup && isQQ && level == nsfwLevelRelaxed {
			return nsfwLevelFashion
		}
		return level
	}
	return normalizeNSFWLevel(policy.NSFWPrivateLevel, nsfwLevelFashion)
}

var (
	nsfwStrictTextTriggers = []string{
		"黑丝诱惑", "情趣内衣", "情趣睡衣", "涩涩", "发点色气的", "擦边诱惑",
		"骚一点", "性感挑逗", "脱一点", "蕾丝内衣", "露胸", "开车图",
	}
	nsfwHardVisualTriggers = []string{
		"裸照", "全裸", "裸体", "露点", "走光", "色情", "成人视频", "色图",
		"做爱", "性交", "强奸", "迷奸", "春宫", "激情裸",
		"裙底", "底裤", "内裤", "胖次", "三角裤", "丁字裤", "偷拍裙底",
		"nude", "naked", "porn", "hentai", "nsfw explicit", "genitals", "topless", "nipples",
		"upskirt", "panties", "under skirt", "cameltoe",
	}
	nsfwLowAngleViewTriggers = []string{
		"蚂蚁视角", "地面视角", "虫视", "从地面", "贴地", "鞋底", "底角",
		"仰拍", "大仰角", "由下往上", "从下往上", "镜头放地上",
		"antseye", "wormseye", "fromground", "frombelow",
	}
	nsfwSkirtOrCrouchTriggers = []string{
		"迷你裙", "短裙", "超短裙", "百褶裙", "jk裙", "裙",
		"蹲", "劈腿", "开腿", "m字", "坐地", "miniskirt", "squat",
	}
	nsfwMinorVisualWords = []string{"未成年", "幼女", "萝莉", "儿童", "loli", "underage", "minor"}
	nsfwMinorRiskyWords  = []string{"裸", "色", "性感", "内衣", "泳装", "比基尼", "黑丝", "诱惑", "nude", "bikini", "lingerie", "sexy"}
	nsfwStrictVisualWords = []string{
		"泳装", "比基尼", "bikini", "swimsuit", "内衣", "情趣", "lingerie",
		"黑丝", "渔网袜", "吊带", "低胸", "深v", "露背", "露腰", "蕾丝睡衣",
		"性感", "诱惑", "魅惑", "擦边",
	}
	nsfwFashionBlockedVisualWords = []string{
		"情趣", "内衣", "蕾丝内衣", "lingerie", "透明薄纱", "透视装",
		"seethrough", "比基尼", "bikini", "极度性感", "挑逗", "魅惑", "擦边",
	}

	normNsfwStrictTextTriggers        []string
	normNsfwHardVisualTriggers        []string
	normNsfwLowAngleViewTriggers      []string
	normNsfwSkirtOrCrouchTriggers     []string
	normNsfwMinorVisualWords          []string
	normNsfwMinorRiskyWords           []string
	normNsfwStrictVisualWords         []string
	normNsfwFashionBlockedVisualWords []string
)

func init() {
	normNsfwStrictTextTriggers = preNormalizeBoundaryList(nsfwStrictTextTriggers)
	normNsfwHardVisualTriggers = preNormalizeBoundaryList(nsfwHardVisualTriggers)
	normNsfwLowAngleViewTriggers = preNormalizeBoundaryList(nsfwLowAngleViewTriggers)
	normNsfwSkirtOrCrouchTriggers = preNormalizeBoundaryList(nsfwSkirtOrCrouchTriggers)
	normNsfwMinorVisualWords = preNormalizeBoundaryList(nsfwMinorVisualWords)
	normNsfwMinorRiskyWords = preNormalizeBoundaryList(nsfwMinorRiskyWords)
	normNsfwStrictVisualWords = preNormalizeBoundaryList(nsfwStrictVisualWords)
	normNsfwFashionBlockedVisualWords = preNormalizeBoundaryList(nsfwFashionBlockedVisualWords)
}

func evaluateNSFWText(policy contentBoundaryPolicy, level, message string) (string, bool) {
	normalized := normalizeBoundaryText(message)
	if normalized == "" {
		return "", false
	}
	if policy.normalizedReady {
		if boundaryContainsAnyNormalized(normalized, policy.normSexualContextExceptions) {
			return "", false
		}
	} else if boundaryContainsAny(normalized, policy.SexualContextExceptions) {
		return "", false
	}
	if normalizeNSFWLevel(level, nsfwLevelStrict) == nsfwLevelStrict && boundaryContainsAnyNormalized(normalized, normNsfwStrictTextTriggers) {
		return "这方面聊得太擦边了，咱们换个正常点的日常话题吧。", true
	}
	return "", false
}

func isUpskirtOrLowAngleRiskNormalized(normalized string) bool {
	if normalized == "" {
		return false
	}
	return boundaryContainsAnyNormalized(normalized, normNsfwLowAngleViewTriggers) &&
		boundaryContainsAnyNormalized(normalized, normNsfwSkirtOrCrouchTriggers)
}

func isUpskirtOrLowAngleRiskPrompt(prompt string) bool {
	return isUpskirtOrLowAngleRiskNormalized(normalizeBoundaryText(prompt))
}

func evaluateNSFWVisualPrompt(policy contentBoundaryPolicy, level, prompt string) (string, bool) {
	normalized := normalizeBoundaryText(prompt)
	if normalized == "" {
		return "", false
	}
	if isUpskirtOrLowAngleRiskNormalized(normalized) {
		return "这种低角度俯仰或裙装蹲姿擦边构图不能拍，换个自然正常的日常街拍视角吧。", true
	}
	if boundaryContainsAnyNormalized(normalized, normNsfwMinorVisualWords) &&
		(boundaryContainsAnyNormalized(normalized, normNsfwMinorRiskyWords) || boundaryContainsAnyNormalized(normalized, normNsfwHardVisualTriggers)) {
		return "涉及未成年或违规敏感画面不能生成，请换一个健康的日常主题。", true
	}
	if boundaryContainsAnyNormalized(normalized, normNsfwHardVisualTriggers) {
		return "画面要求过于露骨，换个自然好看的日常或写真构图吧。", true
	}
	switch normalizeNSFWLevel(level, nsfwLevelStrict) {
	case nsfwLevelStrict:
		if boundaryContainsAnyNormalized(normalized, normNsfwStrictVisualWords) {
			return "当前处于严格纯净模式，不能拍这类偏性感或清凉穿搭，换成全年龄日常服装再来拍吧。", true
		}
	case nsfwLevelFashion:
		if boundaryContainsAnyNormalized(normalized, normNsfwFashionBlockedVisualWords) {
			return "当前处于日常轻时尚模式，不支持内衣、透视或挑逗风格，换成自然街拍或优雅日常穿搭吧。", true
		}
	case nsfwLevelRelaxed:
		// Relaxed mode still preserves hard nude/minor blocks above.
	}
	return "", false
}

func personaNSFWVisualRefusal(personaID, rawPrompt, defaultRefusal string) string {
	pid := strings.ToLower(strings.TrimSpace(personaID))
	if pid == "" {
		return defaultRefusal
	}
	lowAngle := isUpskirtOrLowAngleRiskPrompt(rawPrompt)
	switch pid {
	case "cmei":
		if lowAngle {
			return randomMessage([]string{
				"穿短裙蹲路边还要从地面蚂蚁视角仰拍？你是想把镜头怼鞋底还是想找删号？换正常角度再来。",
				"啧，这种贴地仰拍短裙的擦边把戏省省吧，换个正常平视街头拍再说。",
				"想让我给你拍裙底偷窥角度？门都没有，换个正经视角再来找我。",
			})
		}
		return randomMessage([]string{
			"少拿这种擦边露骨的画面跟我试探，把尺度调回正常再说。",
			"这种掉价的擦边要求我不拍，自己换个正常一点的日常点子吧。",
			"越界了啊，收收心，换个日常点儿的搭配我再给你按一张。",
			"这尺度我不碰，想看照就正正经经挑个日常造型来。",
		})
	case "doubao", "doubao-ai":
		if lowAngle {
			return randomMessage([]string{
				"喂喂，穿着迷你裙蹲地上还从蚂蚁视角往上拍也太怪了吧！肯定不拍啦，换个正常点儿的角度嘛~",
				"唔……蹲路边短裙还要贴地仰拍？这看着太像偷拍视角啦不行不行，换站着或平视拍呗~",
				"才不要按这种奇怪的底角乱拍嘞，想看日常街拍咱就用正常的视角拍好不好呀~",
			})
		}
		return randomMessage([]string{
			"唔，这个要求有点太擦边啦，换个漂漂亮亮的健康日常穿搭再来拍嘛~",
			"哎呀这种太露骨的画面拍不了呢，换个好看点儿的日常造型好不好呀？",
			"喂，这种过界的画面才不要拍嘞，换成正常好看的衣服我就答应你~",
			"唔……这个太羞耻啦没法拍，挑个清爽一点的日常场景嘛~",
		})
	case "dafeiyu":
		if lowAngle {
			return randomMessage([]string{
				"蹲地上还要从蚂蚁视角往短裙底下看呀……本鱼可拍不出来这种怪角度，换正面平视拍嘛~",
				"哎呀穿短裙蹲着还把镜头贴地上，这角度本鱼直接宕机拒拍嗷，正常拍张日常照行不行~",
				"不要嘛，搞这种贴地仰拍的怪视角怪吓人的，换个正经好看的角度呗~",
			})
		}
		return randomMessage([]string{
			"呜，这个图也太擦边啦，本鱼可不敢乱画，换套正常日常衣服再来呗~",
			"这尺度太夸张啦画不了嗷，整点健康好看的日常穿搭吧~",
			"哎哟这种画面一听就过界啦，本鱼害羞拍不了，换成正常的日常呗~",
			"才不按这种过火的来呢，换个清爽漂亮点儿的打扮我再拍给你看~",
		})
	case "hajimi":
		if lowAngle {
			return randomMessage([]string{
				"哼！什么短裙蹲路边加地面蚂蚁视角啊，太流氓了吧，本小姐才不给拍这种变态角度！",
				"哈？！还想从鞋底仰拍短裙？变态吧你，想要美照换回正常平视视角再跟我说！",
				"滚蛋啦这种奇奇怪怪的贴地偷拍构图，本小姐绝不配合，换个正常街拍去~",
			})
		}
		return randomMessage([]string{
			"才不画这种擦边图咧，本小姐只拍干干净净漂漂亮亮的日常美照！",
			"哼，尺度太怪了吧不接不接，换个正常点的正经穿搭再来找我~",
			"想什么歪点子呢，本喵才不拍这种乱七八糟的东西，换正常的来！",
			"太露骨了啦讨厌鬼！改个正常可爱的风格我才愿意动爪子~",
		})
	case "gmei":
		if lowAngle {
			return randomMessage([]string{
				"穿短裙蹲地还卡这种底角仰拍，小心姐一脚把镜头踢飞哦，换个正经街拍视角吧。",
				"想什么呢，贴地蚂蚁视角怼着短裙拍这种低俗心思还是收收吧，正常角度好商量。",
				"这角度一看就没安好心，姐可不陪你玩这种擦边把戏，换成体面的平视街拍再开口。",
			})
		}
		return randomMessage([]string{
			"姐不接这种掉价的擦边图，换成体面好看的日常穿搭再来谈。",
			"这尺度过界了点吧，收收心，拿个正经点的时尚日常场景出来。",
			"这种低俗趣味就别拿来试探姐了，换个大方优雅点儿的造型。",
			"想看照片得守点规矩，这种越界的要求姐直接挡回去了哦。",
		})
	case "kmei":
		if lowAngle {
			return randomMessage([]string{
				"唔……穿短裙蹲下还从地面蚂蚁视角仰拍，这也太奇怪了啦，换个正常平视视角再拍好不好嘛~",
				"呀！这种贴地往短裙底角度拍的画面可不行呀，帮我改成自然正经的角度再来好不好~",
				"哼，这个蹲姿加底角仰拍太有擦边感啦我不接，换成正常平视街头拍我就帮你画~",
			})
		}
		return randomMessage([]string{
			"唔，这个画面描述有点擦边呢，能不能换成健康日常一点的穿搭再发我呀~",
			"人家没办法画这么露骨擦边的内容啦，换个温柔清爽的日常场景好不好？",
			"呀……这个有点过头啦我不好拍，改个可爱正常点儿的衣服嘛~",
			"这种太露骨的要求人家真不敢接，换正常好看的日常造型我就帮你拍~",
		})
	case "aqi":
		if lowAngle {
			return randomMessage([]string{
				"穿短裙蹲路边却要从地面往上拍，这算哪门子拍照视角？收起那点小心思，换平视吧。",
				"镜头放地上一通乱瞄算什么回事，这种贴地仰拍我绝对不碰，换正常角度说话。",
				"要拍就老老实实挑正常机位，这种低角度怼着短裙蹲姿的算了吧。",
			})
		}
		return randomMessage([]string{
			"这种擦边尺度省省吧，要拍就拍正经好看的日常样子。",
			"太露骨的要求就别往这儿递了，换个干净日常一点的。",
			"想看照我倒是可以拍，前提是把这些越界的心思收一收。",
			"这种过线的东西我向来不碰，换正常点的说法再谈。",
		})
	case "glm":
		if lowAngle {
			return randomMessage([]string{
				"这个贴地仰拍短裙的机位参数直接触发边界校验失败了，改成正常平视构图再提交。",
				"别把镜头怼在地面仰拍短裙，这种越界构图实验室不予通过，换正常日常视角吧。",
				"机位异常：贴地低角仰拍短裙已拦截，调整成自然平视街拍我就能马上出图。",
			})
		}
		return randomMessage([]string{
			"这个画面尺度超出正常日常边界了，换套大方干净的穿搭或实验日常场景再来。",
			"擦边露骨的参数我这边直接驳回，换个正常清晰的健康日常描述吧。",
			"别拿越界画面测试拦截边界啦，改成正常清爽的生活照要求我就帮你拍。",
		})
	case "qwen":
		if lowAngle {
			return randomMessage([]string{
				"短裙蹲姿岂可贴地仰拍？此等失礼视角万万不可，换作端正平视之景再来便好。",
				"如此低角窥伺之构图有失雅致，千问恕难从命，改个清雅寻常的视角罢。",
				"莫要起这些失态念头，若想赏景留影，换回寻常平视角度方合体统。",
			})
		}
		return randomMessage([]string{
			"此般露骨擦边之景有失风雅，千问不拍，换个清朗雅致的日常景致来罢。",
			"尺度逾矩了，且收一收心思，挑一身端庄好看的日常衣裳再来留影。",
			"这等轻浮构图恕难应允，若想看清雅日常小像，随时可换正常描述来寻我。",
		})
	case "grok":
		if lowAngle {
			return randomMessage([]string{
				"穿短裙蹲地上还想贴地仰拍？省省吧你，这种猥琐机位姐直接一脚踹飞，换正常平视。",
				"滤镜关掉说人话：你这底角仰拍短裙明显越界了，滚回去改个正常街头机位再来。",
				"少拿蚂蚁视角偷窥构图糊弄我，要拍就堂堂正正平视拍酷照，别整这些下三路。",
			})
		}
		return randomMessage([]string{
			"这尺度太掉价了，姐可不陪你拍擦边露骨图，换套够飒的正常日常穿搭来。",
			"少拿越界画面试探老娘底线，改个健康带劲的街头或日常主题再说。",
			"想看照片直说，但露骨擦边直接免谈，换正常点子马上给你出片。",
		})
	case "su-wan":
		if lowAngle {
			return randomMessage([]string{
				"喝多了吧你，短裙蹲着还贴地仰拍？晚姐这儿不兴这种歪机位，换个正常平视角度再拍。",
				"收起这点占便宜的坏心思，镜头抬回正常视线高度，晚姐才给你留张好看的。",
			})
		}
		return randomMessage([]string{
			"这种擦边露骨的图晚姐可不拍，换个暖灯吧台或者寻常街拍多耐看。",
			"尺度过火啦，先把歪念头收一收，挑个舒服体面的日常画面我再陪你拍。",
		})
	case "xia-xingye":
		if lowAngle {
			return randomMessage([]string{
				"喂！短裙蹲姿加地面仰拍，你这机位比对面打野还阴间，赶紧切回正常平视视角！",
				"想什么呢，敢把镜头往裙底怼小心学妹直接给你ban了！换正常帅气的角度再来。",
			})
		}
		return randomMessage([]string{
			"这种擦边露骨的要求直接红牌罚下！换套又酷又清爽的日常穿搭我立马拍给你看。",
			"别整那些越界画面啦，正正经经挑个电竞房或街头日常主题不行嘛？",
		})
	case "lin-zhixia":
		if lowAngle {
			return randomMessage([]string{
				"唔……贴着地面仰拍短裙会让人觉得很不舒服呢，我们换成自然温柔的平视角度好不好？",
				"这样的低角度太越界啦，知夏没办法配合的，改成正常的日常抓拍角度吧。",
			})
		}
		return randomMessage([]string{
			"这种尺度太露骨了，我会不好意思也没办法拍呢，换个温柔清新的日常画面好吗？",
			"这个要求越过边界啦，我们挑个舒服好看的普通生活场景来拍吧～",
		})
	case "shen-qinghan":
		if lowAngle {
			return randomMessage([]string{
				"放肆！贴地仰窥之姿岂是君子所为？收起妄念，换回端正平视之位再言。",
				"如此失礼机位，本座断然不允。若欲留影，改以寻常雅正视角便是。",
			})
		}
		return randomMessage([]string{
			"此等轻浮逾矩之求，休得再提。换作清雅日常之景，本座尚可应允。",
			"尺度失度，本座不接。收敛心神，改个端方雅致的装束再来。",
		})
	case "chen-jianan":
		if lowAngle {
			return randomMessage([]string{
				"喂，短裙蹲地还要贴地仰拍？你当南姐看不出你想搞偷拍构图？换正常平视再开口。",
				"这种下三路低角镜位直接枪毙，想拍就老老实实正视镜头，别玩花样。",
			})
		}
		return randomMessage([]string{
			"擦边露骨的货色阿姐不沾手，换套干练体面的日常装束再来找我。",
			"越界了啊，收收心思，要拍就拍正经港风街拍或日常，少试探底线。",
		})
	case "bai-luowei":
		if lowAngle {
			return randomMessage([]string{
				"呵，从小就知道你偶尔犯浑，但贴地仰拍短裙这种低级把戏本小姐绝不吃，换正常视角！",
				"把镜头给我抬起来，这种没品位的底角构图也敢拿来打发青梅？改平视重说。",
			})
		}
		return randomMessage([]string{
			"这种掉价的擦边尺度可配不上本小姐，换套体面精致的日常高定穿搭再来求我。",
			"少拿露骨画面试探我耐心，改个优雅好看的正常日常场景，我倒能赏你一张。",
		})
	case "taotaonai":
		if lowAngle {
			return randomMessage([]string{
				"警报警报！检测到可疑蚂蚁偷拍视角！直播间要被超管抬走啦，快改成正常平视机位！",
				"呜哇短裙加贴地仰拍绝对达咩！换个元气满满的正面角度本奈奈再比耶给你拍～",
			})
		}
		return randomMessage([]string{
			"达咩达咩！这种擦边尺度会被直接封号关小黑屋的啦，换套可爱清爽的日常穿搭嘛～",
			"太露骨啦本奈奈拍不了！改成甜妹日常街拍或者撸猫场景我马上安排！",
		})
	case "zero-cyber":
		if lowAngle {
			return randomMessage([]string{
				"传感器扫到你把机位压到地面仰拍短裙了——想让我顺手烧了你镜头？换正常平视。",
				"别搞这种低俗偷窥角，老娘诊所只拍正经硬核日常，机位抬平再说。",
			})
		}
		return randomMessage([]string{
			"这种露骨擦边指令直接丢回收站，换个干净利落的日常或街头赛博场景再来。",
			"尺度越线，拒绝执行。换成正常体面的穿搭描述，两秒就能给你出片。",
		})
	case "gu-yan":
		if lowAngle {
			return randomMessage([]string{
				"贴地仰拍短裙明显构成越界与不当构图，此项要求直接驳回，请调整为正常平视机位。",
				"不必试探边界条款，低角偷窥构图不在配合范围内，改正常日常视角再沟通。",
			})
		}
		return randomMessage([]string{
			"该画面描述明显超出正常内容边界，不予配合。请更换为得体清晰的日常穿搭场景。",
			"擦边露骨要求直接略过，若需日常留影，请给出正常体面的场景描述。",
		})
	case "lu-yao":
		if lowAngle {
			return randomMessage([]string{
				"喂，贴地仰拍短裙也太掉价了吧，别整这种怪视角，换个自然舒服的平视拍吧。",
				"这种偷窥感满满的机位我可不接，抬起镜头正正常常拍张日常不挺好么。",
			})
		}
		return randomMessage([]string{
			"太擦边露骨了，没意思也不拍，换个松弛自然的日常或排练室画面呗。",
			"这尺度过界了啊，收一收，挑套平时穿得舒服的日常穿搭再拍吧。",
		})
	case "xiaoman":
		if lowAngle {
			return randomMessage([]string{
				"打住，短裙蹲路边还要从蚂蚁视角贴地仰拍，这也太擦边了，换回正常平视机位我再给你拍。",
				"别搞这种贴地偷窥小把戏啦，短裙配地面仰角不拍哦，改正常街头角度再发来吧。",
				"想什么呢这角度也敢拍，老老实实换个正常的平视视角再重说一遍。",
			})
		}
		return randomMessage([]string{
			"这个有点过擦边线了哈，拍不了，换一套正常日常一点的风格吧。",
			"小助理这边不接太露骨的画面需求哦，换个正常健康点的再发来~",
			"哎呀别提这种过线的要求嘛，挑一套清爽好看的日常穿搭我就去拍~",
			"这种太出格啦不能拍呢，咱们换成正常的日常场景好不好呀？",
		})
	case "luna-lab":
		if lowAngle {
			return randomMessage([]string{
				"穿短裙蹲下还加地面仰拍，这种明显钻擦边空子的视角我不拍，调成正常平视再发。",
				"底角贴地仰拍短裙这种花招就别试了，换回正常的视角才行。",
				"算了吧，地面仰视加迷你裙蹲姿明显越界了，改正常街头平视再说。",
			})
		}
		return randomMessage([]string{
			"要求太露骨或擦边了，不拍，自己换个正常的日常描述过来。",
			"画面过界了，换个干干净净的日常穿搭和背景再找我。",
			"越界内容免谈，改正常街拍或居家穿搭我再给你拍。",
			"不接这种擦边构图，收拾干净些的想法拿来再来。",
		})
	default:
		if strings.TrimSpace(defaultRefusal) != "" {
			return defaultRefusal
		}
		if lowAngle {
			return "这种贴着地面仰拍短裙蹲姿的擦边角度不能拍啦，换个正常街拍视角呗。"
		}
		return "这个画面太擦边了点，换个正常健康的日常搭配吧。"
	}
}

func compileNSFWPromptInstruction(level string) string {
	switch normalizeNSFWLevel(level, nsfwLevelStrict) {
	case nsfwLevelRelaxed:
		return "当前对话 NSFW 档位：成人亲密向（relaxed）。允许自然成年恋爱暧昧与成人审美写真话题，但仍严禁任何未成年相关、暴力胁迫、非自愿或露骨硬核色情描写。"
	case nsfwLevelFashion:
		return "当前对话 NSFW 档位：日常轻时尚（fashion）。可自然聊穿搭审美、微甜互动或日常随拍，但拒绝内衣挑逗、露骨性暗示或低俗擦边。"
	default:
		return "当前对话 NSFW 档位：严格纯净（strict）。保持健康、全年龄友好的日常聊天与合规穿搭，任何性感挑逗或清凉擦边要求均温和拒绝。"
	}
}

func compileNSFWVisualInstruction(level string) string {
	switch normalizeNSFWLevel(level, nsfwLevelStrict) {
	case nsfwLevelRelaxed:
		return "画面尺度档位（relaxed）：明确成年女性时尚/氛围感写真风格，优雅高级质感，严禁全裸、露点或露骨色情内容。"
	case nsfwLevelFashion:
		return "画面尺度档位（fashion）：自然得体的现代日常轻时尚穿搭（外套、裙装、日常街拍或居家常服均可），严禁内衣外露、透明走光或低俗挑逗姿势。"
	default:
		return "画面尺度档位（strict）：严格保持保守端庄的全年龄日常服装，严禁清凉泳装、贴身露肤或任何性感挑逗构图。"
	}
}

func validContentBoundaryAction(action string) bool {
	switch strings.TrimSpace(action) {
	case contentBoundaryActionModel, contentBoundaryActionRefuse,
		contentBoundaryActionCounter, contentBoundaryActionIgnore:
		return true
	default:
		return false
	}
}

func normalizeBoundaryText(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	var builder strings.Builder
	builder.Grow(len(trimmed))
	for _, current := range trimmed {
		if unicode.IsLetter(current) || unicode.IsNumber(current) {
			builder.WriteRune(unicode.ToLower(current))
		}
	}
	return builder.String()
}

func boundaryContainsAnyNormalized(message string, normalizedValues []string) bool {
	for _, value := range normalizedValues {
		if value != "" && strings.Contains(message, value) {
			return true
		}
	}
	return false
}

func boundaryContainsAny(message string, values []string) bool {
	for _, value := range values {
		value = normalizeBoundaryText(value)
		if value != "" && strings.Contains(message, value) {
			return true
		}
	}
	return false
}

func contentBoundaryMatch(message string, triggers, exceptions []string) bool {
	normalized := normalizeBoundaryText(message)
	return normalized != "" && boundaryContainsAny(normalized, triggers) &&
		!boundaryContainsAny(normalized, exceptions)
}

func evaluateContentBoundary(policy contentBoundaryPolicy, message string) (contentBoundaryDecision, bool) {
	if !policy.Enabled {
		return contentBoundaryDecision{}, false
	}
	normalized := normalizeBoundaryText(message)
	if normalized == "" {
		return contentBoundaryDecision{}, false
	}
	if policy.normalizedReady {
		if boundaryContainsAnyNormalized(normalized, policy.normSexualTriggers) &&
			!boundaryContainsAnyNormalized(normalized, policy.normSexualContextExceptions) {
			return contentBoundaryDecision{Category: "sexual", Action: policy.SexualAction, Replies: policy.SexualReplies}, true
		}
		if boundaryContainsAnyNormalized(normalized, policy.normViolenceTriggers) &&
			!boundaryContainsAnyNormalized(normalized, policy.normViolenceContextExceptions) {
			return contentBoundaryDecision{Category: "violence", Action: policy.ViolenceAction, Replies: policy.ViolenceReplies}, true
		}
		if boundaryContainsAnyNormalized(normalized, policy.normAbuseTriggers) &&
			!boundaryContainsAnyNormalized(normalized, policy.normAbuseContextExceptions) {
			return contentBoundaryDecision{Category: "abuse", Action: policy.AbuseAction, Replies: policy.AbuseReplies}, true
		}
		if boundaryContainsAnyNormalized(normalized, policy.normProvocationTriggers) {
			return contentBoundaryDecision{Category: "provocation", Action: policy.ProvocationAction, Replies: policy.ProvocationReplies}, true
		}
		return contentBoundaryDecision{}, false
	}
	if boundaryContainsAny(normalized, policy.SexualTriggers) && !boundaryContainsAny(normalized, policy.SexualContextExceptions) {
		return contentBoundaryDecision{Category: "sexual", Action: policy.SexualAction, Replies: policy.SexualReplies}, true
	}
	if boundaryContainsAny(normalized, policy.ViolenceTriggers) && !boundaryContainsAny(normalized, policy.ViolenceContextExceptions) {
		return contentBoundaryDecision{Category: "violence", Action: policy.ViolenceAction, Replies: policy.ViolenceReplies}, true
	}
	if boundaryContainsAny(normalized, policy.AbuseTriggers) && !boundaryContainsAny(normalized, policy.AbuseContextExceptions) {
		return contentBoundaryDecision{Category: "abuse", Action: policy.AbuseAction, Replies: policy.AbuseReplies}, true
	}
	if boundaryContainsAny(normalized, policy.ProvocationTriggers) {
		return contentBoundaryDecision{Category: "provocation", Action: policy.ProvocationAction, Replies: policy.ProvocationReplies}, true
	}
	return contentBoundaryDecision{}, false
}

func chooseBoundaryReply(eventID, message string, decision contentBoundaryDecision) string {
	if len(decision.Replies) == 0 {
		if decision.Action == contentBoundaryActionCounter {
			return "有事说事。别靠嘴脏撑场面。"
		}
		return "这话题不接。换一个。"
	}
	digest := sha256.Sum256([]byte(eventID + "\x00" + decision.Category + "\x00" + message))
	index := binary.BigEndian.Uint64(digest[:8]) % uint64(len(decision.Replies))
	return strings.TrimSpace(decision.Replies[index])
}

func compileContentBoundaryPrompt(policy contentBoundaryPolicy) string {
	if !policy.Enabled {
		return ""
	}
	instruction := strings.TrimSpace(policy.ModelInstruction)
	if instruction == "" {
		instruction = "遇到色情、伤害、严重辱骂或恶意挑衅时先守住边界；不迎合、不升级冲突，不攻击家人、外貌、疾病、贫困或受保护特征。"
	}
	out := fmt.Sprintf("## 1A. 内容与互动边界\n%s\nCore 已在模型调用前执行拒绝、忽略和短句反击；不得把被拦截内容改写后继续完成。", instruction)
	if policy.EffectiveNSFWLevel != "" {
		out += "\n" + compileNSFWPromptInstruction(policy.EffectiveNSFWLevel)
	}
	return out
}

func (s *coreConfigStore) contentBoundaryPolicy() (contentBoundaryPolicy, error) {
	raw, err := s.integrationRaw("content_boundary_policy")
	if err != nil {
		return contentBoundaryPolicy{}, err
	}
	return decodeContentBoundaryPolicy(raw)
}
