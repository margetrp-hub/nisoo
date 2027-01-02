package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

var nativeRouteBalanceCounter atomic.Uint64

func nextRouteBalanceSlot() uint64 {
	return uint64(time.Now().Unix()/60) + nativeRouteBalanceCounter.Add(1) - 1
}

// rebalanceEquivalentRouteCandidates rotates each healthy same-model group
// whose total scores differ by at most 3.0 so probe latency jitter does not
// pin traffic to a single key.
func rebalanceEquivalentRouteCandidates(route nativeRouteDecision, slot uint64) nativeRouteDecision {
	if route.OperatorMode == "manual" || route.Selected == nil || len(route.Fallbacks) == 0 {
		return route
	}
	all := make([]nativeRouteCandidate, 0, 1+len(route.Fallbacks))
	all = append(all, *route.Selected)
	all = append(all, route.Fallbacks...)

	type groupKey struct {
		kind   string
		model  string
		health string
	}
	groups := map[groupKey][]int{}
	var keys []groupKey
	for i, cand := range all {
		if cand.Endpoint.Health == "unhealthy" {
			continue
		}
		k := groupKey{
			kind:   cand.Endpoint.ExecutionKind,
			model:  strings.ToLower(strings.TrimSpace(cand.Endpoint.Model)),
			health: cand.Endpoint.Health,
		}
		existing := groups[k]
		if len(existing) == 0 {
			keys = append(keys, k)
			groups[k] = append(existing, i)
			continue
		}
		anchor := all[existing[0]]
		if math.Abs(anchor.Score.Total-cand.Score.Total) <= 3.0 {
			groups[k] = append(existing, i)
		}
	}
	for _, k := range keys {
		indices := groups[k]
		if len(indices) <= 1 {
			continue
		}
		offset := int(slot % uint64(len(indices)))
		if offset == 0 {
			continue
		}
		orig := make([]nativeRouteCandidate, len(indices))
		for pos, idx := range indices {
			orig[pos] = all[idx]
		}
		for pos, idx := range indices {
			all[idx] = orig[(pos+offset)%len(indices)]
		}
	}
	selected := all[0]
	route.Selected = &selected
	route.Fallbacks = all[1:]
	return route
}

type nativeRouteDecision struct {
	OperatorMode string                 `json:"operatorMode"`
	Lane         string                 `json:"lane"`
	Constraints  nativeRouteConstraints `json:"constraints"`
	Selected     *nativeRouteCandidate  `json:"selected"`
	Fallbacks    []nativeRouteCandidate `json:"fallbacks"`
	Rejected     []nativeRouteRejection `json:"rejected"`
	Explanation  string                 `json:"explanation"`
}

type nativeRouteConstraints struct {
	RequiredCapabilities         []string `json:"requiredCapabilities"`
	PreferredCapabilities        []string `json:"preferredCapabilities"`
	MinimumContextTokens         int      `json:"minimumContextTokens"`
	MaximumLatencyMS             *float64 `json:"maximumLatencyMs"`
	MaximumBlendedCostPerMillion *float64 `json:"maximumBlendedCostPerMillion"`
	MaxHealthAgeMS               *float64 `json:"maxHealthAgeMs"`
}

type nativeRouteCandidate struct {
	Endpoint nativeModelEndpoint `json:"endpoint"`
	Score    nativeRouteScore    `json:"score"`
}

type nativeRouteRejection struct {
	Endpoint nativeModelEndpoint `json:"endpoint"`
	Reasons  []string            `json:"reasons"`
}

type nativeModelEndpoint struct {
	ID                   string   `json:"id"`
	Provider             string   `json:"provider"`
	Model                string   `json:"model"`
	Capabilities         []string `json:"capabilities"`
	InputCostPerMillion  float64  `json:"inputCostPerMillion"`
	OutputCostPerMillion float64  `json:"outputCostPerMillion"`
	QualityScore         float64  `json:"qualityScore"`
	Priority             float64  `json:"priority"`
	MaxContextTokens     int      `json:"maxContextTokens"`
	ExecutionKind        string   `json:"executionKind"`
	AdapterRef           string   `json:"adapterRef"`
	Health               string   `json:"health"`
	LatencyMS            *int     `json:"latencyMs"`
	ErrorRate            *float64 `json:"errorRate"`
	HealthCheckedAt      *string  `json:"healthCheckedAt"`
}

type nativeRouteScore struct {
	Total         float64                   `json:"total"`
	Breakdown     nativeRouteScoreBreakdown `json:"breakdown"`
	PreferredHits []string                  `json:"preferredHits"`
}

type nativeRouteScoreBreakdown struct {
	Quality     float64 `json:"quality"`
	Reliability float64 `json:"reliability"`
	Latency     float64 `json:"latency"`
	Cost        float64 `json:"cost"`
	Priority    float64 `json:"priority"`
	Preference  float64 `json:"preference"`
}

type nativeWorldbookContext struct {
	Items []nativeWorldbookContextItem `json:"items"`
}

type nativeWorldbookContextItem struct {
	ID       string `json:"id"`
	Comment  string `json:"comment"`
	Position string `json:"position"`
}

type nativeRAGContext struct {
	Trusted    bool            `json:"trusted"`
	Namespace  string          `json:"namespace"`
	Namespaces []string        `json:"namespaces,omitempty"`
	Items      []nativeRAGItem `json:"items"`
}

type nativeRAGItem struct {
	ID        string         `json:"id"`
	Namespace string         `json:"namespace"`
	Title     string         `json:"title"`
	SourceURI string         `json:"sourceUri"`
	Snippet   string         `json:"snippet"`
	Rank      *float64       `json:"rank"`
	Metadata  map[string]any `json:"metadata"`
}

type nativeActivePersona struct {
	ID                    string `json:"id"`
	Namespace             string `json:"namespace"`
	Name                  string `json:"name"`
	Description           string `json:"description"`
	PreferredEngine       string `json:"preferredEngine,omitempty"`
	SourceKind            string `json:"sourceKind,omitempty"`
	MemoryScope           string `json:"memoryScope,omitempty"`
	PermissionLevel       string `json:"permissionLevel,omitempty"`
	VisualDescription     string `json:"visualDescription"`
	OutfitLength          string `json:"outfitLength,omitempty"`
	VisualPromptOverride  string `json:"visualPromptOverride,omitempty"`
	VisualReferencePrompt string `json:"visualReferencePrompt,omitempty"`
	CharacterVersion      string `json:"characterVersion"`
}

type corePreparePayload struct {
	Transport         string `json:"transport"`
	TransportInstance string `json:"transportInstance"`
	ConversationRef   string `json:"conversationRef"`
	ConversationKind  string `json:"conversationKind"`
	SenderRef         string `json:"senderRef"`
	// personaID is an internal run snapshot. The public prepare endpoint still
	// resolves the active persona from its transport binding.
	personaID         string
	projectID         string
	turnMode          TurnMode
	Message           string   `json:"message"`
	RecentMessages    []string `json:"recentMessages"`
	RelationshipStage string   `json:"relationshipStage"`
	RelationshipPulse string   `json:"relationshipPulse"`
	DetectedEmotion   string   `json:"detectedEmotion"`
	BotMood           string   `json:"botMood"`
	TimeOfDay         string   `json:"timeOfDay"`
	HasImage          bool     `json:"hasImage"`
	HasAudio          bool     `json:"hasAudio"`
	HasDocument       bool     `json:"hasDocument"`
	LegacyModel       string   `json:"legacyModel"`
	IsAdmin           bool     `json:"isAdmin"`
	// Runtime agent runs inject knowledge through rag_runtime.go so the
	// compatibility prepare path does not perform a second retrieval.
	skipKnowledgeInjection   bool
	casualChitchatMode       bool
	semanticTaskOrQA         bool
	semanticPersonaMemory    bool
	semanticVisualMedia      bool
	overrideReplyStyle       string
	relationshipMemoryPrompt string
	groupSocialExtraPrompt   string
	sceneContinuityPrompt    string
	activeIsolatedSkills     []string
	suppressImage            bool
}

var coreRuntimePrepareFields = coreFieldSet(
	"transport", "transportInstance", "conversationRef", "conversationKind", "senderRef", "message", "hasImage", "hasAudio",
	"hasDocument", "legacyModel", "isAdmin", "recentMessages", "relationshipStage", "relationshipPulse", "detectedEmotion",
	"botMood", "timeOfDay",
)

var (
	nativeVideoLanePattern              = regexp.MustCompile(`(?i)(生|生成|制作|做|来|弄|拍|录).{0,48}(视频|短片|团舞)|(视频|短片|团舞).{0,24}(生成|制作|做|弄|来|拍|录)|generate.{0,48}video`)
	nativeVideoRequestPattern           = regexp.MustCompile(`(?i)(给我|发我|发个|想看|要看|来个|来一段|来条|拍个|拍段|拍一条|录个|录段).{0,40}(视频|短片|团舞)|(视频|短片|团舞).{0,24}(发我|给我|发个|来个|来一段|来条)|(偷拍|抓拍|暗拍).{0,16}(视频|短片)`)
	nativeImageLanePattern              = regexp.MustCompile(`(?i)画一|画张|生成.*图|生图|做.*图|image|\b(draw|sketch)\b|\b(generate|create|make).{0,12}(image|picture|photo)\b|(^|[，,。！？!?；;：:\n])\s*(请|麻烦|帮我|给我|请帮我|请给我|麻烦帮我)?(生成|制作|画|做).{0,32}(照片|相片|图片|图|插图|表情包|全身照|穿搭照|生活照|团照|女团照|合照|合影|群照|打卡照)|(给我|来|拍|发|去个|去拍).{0,12}(自拍|照片|相片|图片|图|插图|全身照|穿搭照|生活照|团照|女团照|合照|合影|群照|打卡照)|(自拍|照片|相片|图片|图|插图|全身照|穿搭照|生活照|团照|女团照|合照|合影|群照|打卡照).{0,6}(来一张|拍一张|发一张)`)
	nativePhotoRequestPattern           = regexp.MustCompile(`(?i)(给我|来|拍|发|去个|去拍).{0,6}(自拍|照片|相片|图片|图|插图|团照|女团照|合照|合影|群照|打卡照)|(自拍|照片|相片|图片|图|插图|团照|女团照|合照|合影|群照|打卡照).{0,6}(来一张|拍一张|发一张)`)
	nativeColloquialPhotoRequestPattern = regexp.MustCompile(`(?i)给(我)?(个|张|一张|一个).{0,16}(自拍|照片|相片|全身照|穿搭照|生活照|团照|女团照|合照|合影|群照|打卡照)`)
	nativeEnsemblePhotoRequestPattern   = regexp.MustCompile(`(?i)(?:给个|给张|给一张|给一个|来个|来张|来一张|拍个|拍张|发个|发张|去个|去拍|拍|来|给我|帮我|发我|发|生成|制作|做|想要|要).{0,16}(?:你们|女团|ai女团|姐妹团|全员|大肥鱼|哈吉米|c妹|g妹|豆包|小助理|阿栖|小满).{0,16}(?:团照|女团照|合照|合影|群照|照片|相片|图片|图|全身照|穿搭照|生活照|打卡照)|(?:你们|ai女团|女团|姐妹团|全员).{0,12}(?:去拍|拍|来|发|生成|制作|做)?.{0,8}(?:个|张|一张)?(?:团照|女团照|合照|合影|群照|照片|相片|图片|图)`)
	// Keep the request cue and the companion cue independent. Users phrase
	// group photos in both directions ("拍张和闺蜜的照片" and "我和闺蜜拍张
	// 合照"), and the old one-way expression missed the latter as well as 与/
	// 发张/相片 variants. The image noun is part of this expression so a plain
	// social sentence such as "和朋友一起去游泳" cannot enter the image lane.
	nativeGroupPhotoRequestPattern      = regexp.MustCompile(`(?i)(拍|来|给我|帮我|发我|发|生成|制作|做).{0,32}(和|跟|与).{0,24}(你|我|我们|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,24}(合影|合照|照片|相片|图片|图|拍照|全身照|穿搭照|生活照)|(和|跟|与).{0,24}(你|我|我们|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,20}(一起)?(拍|来|给我|帮我|发我|发|生成|制作|做).{0,20}(合影|合照|照片|相片|图片|图|拍照|全身照|穿搭照|生活照)|(你|我|我们|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,24}(和|跟|与).{0,24}(你|我|我们|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,20}(一起)?(拍|来|给我|帮我|发我|发|生成|制作|做).{0,20}(合影|合照|照片|相片|图片|图|拍照|全身照|穿搭照|生活照)|(我俩|咱俩|你俩|我们俩|我们几个|大家).{0,20}(拍|来|发|生成|制作|做).{0,20}(合影|合照|照片|相片|图片|图|拍照|全身照|穿搭照|生活照)|(你|我|我们|我俩|咱俩|你俩|我们俩|我们几个|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,20}(给我|帮我|替我|让).{0,12}(拍|来|发|生成|制作|做).{0,20}(合影|合照|照片|相片|图片|图|拍照|全身照|穿搭照|生活照)`)
	nativeGroupPhotoShortRequestPattern = regexp.MustCompile(`(?i)(?:(和|跟|与).{0,24}(你|我|我们|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,20}(一起)?(拍|来|给我|帮我|发我|发|生成|制作|做).{0,8}(个|张|一张|下|一下)?照|(拍|来|给我|帮我|发我|发|生成|制作|做).{0,24}(和|跟|与).{0,24}(你|我|我们|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,8}(个|张|一张|下|一下)?照|(你|我|我们|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,20}(和|跟|与).{0,20}(你|我|我们|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,16}(拍个|拍张|拍一张|来个|来张|来一张|发个|发张|发一张).{0,8}照|(你|我|我们|我俩|咱俩|你俩|我们俩|我们几个|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,20}(给我|帮我|替我|让).{0,12}(拍|来|发|生成|制作|做).{0,8}(个|张|一张|下|一下)?照)`)
	nativeGroupPhotoDesirePattern       = regexp.MustCompile(`(?i)(^|[，,。！？!?；;：:\n])\s*(我)?(想要|要).{0,12}(一张|一组|一个|个|张).{0,12}(和|跟|与).{0,24}(你|我|我们|豆包|小满|小助理|阿栖|闺蜜|朋友|好友|姐妹|兄弟|同学|同事|室友|家人|父母|爸爸|妈妈|哥哥|姐姐|弟弟|妹妹|孩子|宝宝|男友|女友|对象|恋人|情侣|老公|老婆|伴侣|搭档|同伴|大家).{0,16}(合影|合照|照片|相片|图片|图|全身照|穿搭照|生活照)`)
	nativeSelfImageRequestPattern       = regexp.MustCompile(`(?i)自拍|你(本人|自己)?的.{0,6}(照片|相片|图片|图|插图|样子|画像|头像|全身照|穿搭照|生活照)|你.{0,4}长什么样|拍.{0,4}你|selfie|photo.{0,8}of you|picture.{0,8}of you|your.{0,4}(photo|portrait|picture)`)
	nativePeerCandidPhotoPattern        = regexp.MustCompile(`(?i)(偷拍|抓拍|暗拍|悄悄拍|拍一?下|拍个|拍张|给.{0,4}拍|来一?张|发一?张).{0,16}(豆包|大肥鱼|哈吉米|c妹|g妹|小满|小助理|阿栖)|(豆包|大肥鱼|哈吉米|c妹|g妹|小满|小助理|阿栖).{0,12}(偷拍|抓拍|暗拍|拍一?下|照片|相片|生活照|全身照|穿搭照|打卡照|背影照)`)
	structuredAspectRatioPattern        = regexp.MustCompile(`(?i)(?:纵向|横向|竖屏|横屏|竖版|横版|画幅|比例|aspect\s*ratio|--ar)\s*[:：]?\s*(?:9\s*[:：]\s*16|16\s*[:：]\s*9|3\s*[:：]\s*4|4\s*[:：]\s*3|1\s*[:：]\s*1|2\s*[:：]\s*3|3\s*[:：]\s*2)|(?m)^\s*(?:纵向|横向|竖屏|横屏)?\s*(?:9:16|16:9|3:4|4:3|1:1|2:3|3:2)\s*$`)
	structuredPromptMetaPattern         = regexp.MustCompile(`(?i)(?:负面\s*[:：]|反向提示词\s*[:：]?|正向提示词\s*[:：]?|negative\s*prompt\s*[:：]?|请注意敏感判定|(?:地面|蚂蚁|虫视|俯拍|仰拍|平视|第一人称|镜头)视角|(?:欢快|唯美|治愈|赛博|复古)的?氛围|(?:比较近|超近|中景|远景|特写)的?距离)`)
	structuredPromptTitlePattern        = regexp.MustCompile(`(?i)(?:绘图提示词|生图提示词|画面提示词)`)
	structuredNegativeOnlyPattern       = regexp.MustCompile(`(?i)(?:负面\s*[:：]|反向提示词\s*[:：]?|negative\s*prompt\s*[:：]?)`)
	nativeCodeLanePattern               = regexp.MustCompile(`(?i)代码|报错|bug|函数|接口|数据库|部署|服务器|github|git\b|api\b`)
	nativeReasonLanePattern             = regexp.MustCompile(`(?i)分析|比较|规划|为什么|推理|方案`)
	nativeKnowledgeSplitPattern         = regexp.MustCompile(`[，,。！？!?；;\n]+`)
)

// A direct @-mention can describe a group photo without saying "自拍" (for
// example, "拍张和闺蜜一起在泳池的照片"). In that context the addressed
// persona is still one of the subjects, so use its selected appearance
// library. Keep this scoped to addressed image requests: a generic request
// for a landscape or other scene must not unexpectedly bind the persona.
func personaVisualImageRequest(run runRecord, prompt string) bool {
	return personaVisualImageRequestWithStore(nil, run, prompt)
}

func detectAuthorizedEnsembleTargets(store *coreConfigStore, selfPersonaID, prompt string) []struct {
	id       string
	fallback string
} {
	if isIsolatedSoloPersonaID(selfPersonaID) {
		return nil
	}
	lower := stripAccessoryBrandMentions(strings.ToLower(strings.TrimSpace(prompt)))
	if lower == "" {
		return nil
	}
	if store == nil {
		return detectEnsembleTargets(selfPersonaID, prompt)
	}
	specs := effectiveCompanionPeerSpecsWithStore(store)
	if sharedPeers, hasShared := store.listSharedWorldbookPeerIDs("default", selfPersonaID); hasShared {
		targets := detectEnsembleTargetsWithSpecPool(selfPersonaID, lower, sharedPeers, true, specs)
		if len(targets) < 2 && isDefaultCompanionGroupPersonaID(selfPersonaID) && store.isColdStartGirlgroupSkeleton("default") {
			return detectEnsembleTargetsWithSpecPool(selfPersonaID, lower, nil, false, specs)
		}
		return targets
	}
	if isDefaultCompanionGroupPersonaID(selfPersonaID) && store.isColdStartGirlgroupSkeleton("default") {
		return detectEnsembleTargetsWithSpecPool(selfPersonaID, lower, nil, false, specs)
	}
	return nil
}

func buildAllowedPeerMatcher(store *coreConfigStore, namespace, selfPersonaID string) func(targetPersonaID string) bool {
	selfKey := canonicalPeerIDForIsolation(selfPersonaID)
	if selfKey == "" || isIsolatedSoloPersonaID(selfKey) {
		return func(string) bool { return false }
	}
	if store == nil || store.db == nil {
		return func(targetPersonaID string) bool {
			targetKey := canonicalPeerIDForIsolation(targetPersonaID)
			return targetKey != "" && targetKey != selfKey && !isIsolatedSoloPersonaID(targetKey)
		}
	}
	sharedPeers, hasShared := store.listSharedWorldbookPeerIDs(namespace, strings.TrimSpace(selfPersonaID))
	peerSet := make(map[string]struct{}, len(sharedPeers))
	for _, peer := range sharedPeers {
		if k := canonicalPeerIDForIsolation(peer); k != "" {
			peerSet[k] = struct{}{}
		}
	}
	coldStartChecked := false
	coldStart := false
	isColdStart := func() bool {
		if !coldStartChecked {
			coldStartChecked = true
			coldStart = store.isColdStartGirlgroupSkeleton(namespace)
		}
		return coldStart
	}
	selfDefault := isDefaultCompanionGroupPersonaID(selfKey)
	return func(targetPersonaID string) bool {
		targetKey := canonicalPeerIDForIsolation(targetPersonaID)
		if targetKey == "" || targetKey == selfKey || isIsolatedSoloPersonaID(targetKey) {
			return false
		}
		if hasShared {
			if _, ok := peerSet[targetKey]; ok {
				return true
			}
		}
		return selfDefault && isDefaultCompanionGroupPersonaID(targetKey) && isColdStart()
	}
}

func personaVisualImageRequestWithStore(store *coreConfigStore, run runRecord, prompt string) bool {
	if nativeSelfImageRequestPattern.MatchString(prompt) {
		return true
	}
	// Private conversations are already addressed by definition; group
	// conversations still require an explicit @-mention before a companion
	// scene can bind the bot's appearance.
	if !run.IsMentionBot && run.ConversationKind != "private" {
		return false
	}
	ensembleChecked := false
	hasEnsemble := false
	checkEnsemble := func() bool {
		if !ensembleChecked {
			ensembleChecked = true
			hasEnsemble = len(detectAuthorizedEnsembleTargets(store, run.PersonaID, prompt)) > 0
		}
		return hasEnsemble
	}
	if groupPhotoRequestMatch(prompt) {
		if store == nil || strings.TrimSpace(run.PersonaID) == "" {
			return true
		}
		if checkEnsemble() {
			return true
		}
	}
	if nativePeerCandidPhotoPattern.MatchString(prompt) {
		if _, _, isPeer := detectSinglePeerPhotoTargetWithStore(store, run.PersonaID, prompt); isPeer {
			return true
		}
	}
	if checkEnsemble() {
		return true
	}
	if structuredImagePromptIntent(prompt) {
		if _, _, isPeer := detectSinglePeerPhotoTargetWithStore(store, run.PersonaID, prompt); isPeer {
			return true
		}
		lower := strings.ToLower(strings.TrimSpace(prompt))
		if pid := strings.ToLower(strings.TrimSpace(run.PersonaID)); pid != "" && pid != "default" && strings.Contains(lower, pid) {
			return true
		}
		if store == nil || strings.TrimSpace(run.PersonaID) == "" {
			for _, kw := range []string{"大肥鱼", "哈吉米", "c妹", "g妹", "豆包", "k妹", "阿栖", "栖栖", "露娜", "小满", "小助理", "女团", "姐妹团"} {
				if strings.Contains(lower, kw) {
					return true
				}
			}
		} else {
			cleanLower := stripAccessoryBrandMentions(lower)
			allowPeer := buildAllowedPeerMatcher(store, "default", run.PersonaID)
			for _, spec := range effectiveCompanionPeerSpecsWithStore(store) {
				if !strings.EqualFold(spec.id, run.PersonaID) && !allowPeer(spec.id) {
					continue
				}
				for _, kw := range spec.keywords {
					if kw != "" && strings.Contains(cleanLower, kw) {
						return true
					}
				}
			}
		}
	}
	return false
}

func personaVisualVideoRequest(run runRecord, prompt string) bool {
	return personaVisualVideoRequestWithStore(nil, run, prompt)
}

func personaVisualVideoRequestWithStore(store *coreConfigStore, run runRecord, prompt string) bool {
	lower := strings.ToLower(strings.TrimSpace(prompt))
	if lower == "" {
		return false
	}
	if nativeSelfImageRequestPattern.MatchString(prompt) {
		return true
	}
	for _, kw := range []string{
		"自拍视频", "生活视频", "穿搭视频", "跳舞视频", "看看你动", "拍段你", "拍个你", "录段你", "你的视频",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	if !run.IsMentionBot && run.ConversationKind != "private" {
		return false
	}
	if _, _, isPeer := detectSinglePeerPhotoTargetWithStore(store, run.PersonaID, prompt); isPeer {
		return true
	}
	if len(detectAuthorizedEnsembleTargets(store, run.PersonaID, prompt)) > 0 {
		return true
	}
	for _, kw := range []string{
		"女团", "姐妹团", "全员", "团舞", "合照", "合影", "偷拍", "抓拍",
	} {
		if strings.Contains(lower, kw) {
			if store != nil && strings.TrimSpace(run.PersonaID) != "" && isIsolatedSoloPersonaID(run.PersonaID) {
				return false
			}
			return true
		}
	}
	return false
}

var (
	followUpVisualOutfitCues = []string{
		"吊带裙", "连衣裙", "短裙", "长裙", "百褶裙", "黑丝", "白丝", "丝袜", "网袜",
		"外套", "风衣", "西装", "皮衣", "卫衣", "毛衣", "针织", "衬衫", "牛仔", "大衣",
		"长靴", "高跟", "马丁靴", "运动鞋", "旗袍", "泳衣", "比基尼", "徽章", "胸针",
		"项链", "耳环", "墨镜", "帽子", "围巾", "发箍", "搭在肩上", "披在肩上", "别好", "系上",
	}
	followUpVisualContextCues = []string{
		"拍", "照", "自拍", "团照", "合照", "合影", "偷拍", "抓拍", "图", "穿搭", "造型", "镜面",
	}
	followUpVisualNegationCues = []string{
		"不要", "别拍", "别画", "不用", "不是让你", "评价", "好不好看", "好看吗", "觉得怎么样", "买哪件",
	}
)

// followUpImageGenerationPrompt detects multi-turn visual refinement messages
// right after a photo/outfit exchange (e.g. "黑色吊带裙配黑丝，藏青外套搭在肩上，金属徽章也得别好")
// and enriches them into an explicit image generation request preserving recent peer/subject cues.
func followUpImageGenerationPrompt(recentMessages []string, currentMessage string) (string, bool) {
	return followUpImageGenerationPromptWithRuntime(nil, "", recentMessages, currentMessage)
}

func followUpImageGenerationPromptWithRuntime(store *coreConfigStore, selfPersonaID string, recentMessages []string, currentMessage string) (string, bool) {
	trimmed := strings.TrimSpace(stripMobileHistoryPrefix(currentMessage))
	if trimmed == "" || utf8.RuneCountInString(trimmed) > 160 || explicitImageGenerationIntent(trimmed) || explicitVideoGenerationIntent(trimmed) {
		return "", false
	}
	lower := strings.ToLower(trimmed)
	for _, neg := range followUpVisualNegationCues {
		if strings.Contains(lower, neg) {
			return "", false
		}
	}
	if strings.ContainsAny(trimmed, "?？") {
		return "", false
	}
	cueCount := 0
	for _, cue := range followUpVisualOutfitCues {
		if strings.Contains(lower, cue) {
			cueCount++
		}
	}
	if cueCount < 2 {
		return "", false
	}
	windowStart := max(0, len(recentMessages)-4)
	recentPhotoTopic := false
	var anchorPeer string
	specs := effectiveCompanionPeerSpecsWithStore(store)
	var allowPeer func(string) bool
	if store != nil && strings.TrimSpace(selfPersonaID) != "" {
		allowPeer = buildAllowedPeerMatcher(store, "default", selfPersonaID)
	}
	for i := len(recentMessages) - 1; i >= windowStart; i-- {
		line := strings.TrimSpace(recentMessages[i])
		if line == "" {
			continue
		}
		lineLower := strings.ToLower(line)
		for _, ctxCue := range followUpVisualContextCues {
			if strings.Contains(lineLower, ctxCue) {
				recentPhotoTopic = true
				break
			}
		}
		if anchorPeer == "" {
			cleanLine := stripAccessoryBrandMentions(lineLower)
			for _, spec := range specs {
				if allowPeer != nil &&
					!strings.EqualFold(spec.id, selfPersonaID) &&
					!allowPeer(spec.id) {
					continue
				}
				for _, kw := range spec.keywords {
					if spec.id != "xiaoman" && strings.Contains(cleanLine, kw) {
						anchorPeer = spec.fallback
						break
					}
				}
				if anchorPeer != "" {
					break
				}
			}
		}
	}
	if !recentPhotoTopic {
		return "", false
	}
	if anchorPeer != "" {
		return fmt.Sprintf("接续刚才聊的拍照主题，给%s拍一张生活照（穿搭要求：%s）", anchorPeer, trimmed), true
	}
	return fmt.Sprintf("接续刚才聊的拍照主题，拍一张你的穿搭生活照（穿搭要求：%s）", trimmed), true
}

func hasVideoIntentRoot(lower string) bool {
	return strings.Contains(lower, "视频") ||
		strings.Contains(lower, "短片") ||
		strings.Contains(lower, "团舞") ||
		strings.Contains(lower, "video")
}

func hasImageIntentRoot(message string) bool {
	if strings.Contains(message, "图") ||
		strings.Contains(message, "照") ||
		strings.Contains(message, "拍") ||
		strings.Contains(message, "画") ||
		strings.Contains(message, "合影") ||
		strings.Contains(message, "相片") ||
		strings.Contains(message, "表情包") ||
		strings.Contains(message, "来一张") ||
		strings.Contains(message, "来张") ||
		strings.Contains(message, "发一张") ||
		strings.Contains(message, "发张") {
		return true
	}
	hasASCIIAlpha := false
	for i := 0; i < len(message); i++ {
		c := message[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			hasASCIIAlpha = true
			break
		}
	}
	if !hasASCIIAlpha {
		return false
	}
	lower := strings.ToLower(message)
	return strings.Contains(lower, "image") ||
		strings.Contains(lower, "photo") ||
		strings.Contains(lower, "picture") ||
		strings.Contains(lower, "draw") ||
		strings.Contains(lower, "sketch")
}

func groupPhotoRequestMatch(prompt string) bool {
	if !strings.Contains(prompt, "照") &&
		!strings.Contains(prompt, "合影") &&
		!strings.Contains(prompt, "相片") &&
		!strings.Contains(prompt, "图") {
		return false
	}
	return nativeGroupPhotoRequestPattern.MatchString(prompt) ||
		nativeGroupPhotoShortRequestPattern.MatchString(prompt) ||
		nativeGroupPhotoDesirePattern.MatchString(prompt) ||
		nativeEnsemblePhotoRequestPattern.MatchString(prompt)
}

var (
	videoExplanationMarkers = []string{
		"简称", "缩写", "意思是", "指的是", "所谓", "也就是", "不是要你", "不是让你", "不是叫你",
	}
	videoExplicitRequestMarkers = []string{
		"拍个视频", "拍一个视频", "拍段视频", "拍一段视频", "拍条视频", "拍一条视频",
		"拍个短片", "拍一个短片", "拍段短片", "拍一段短片",
		"拍个自拍视频", "拍一个自拍视频", "拍段自拍视频", "拍一段自拍视频",
	}
	imageLaneReplacer = strings.NewReplacer(
		"自拍短视频", "视频",
		"自拍视频", "视频",
		"照片视频", "视频",
		"图片视频", "视频",
	)
)

func explicitVideoGenerationIntent(message string) bool {
	message = strings.ToLower(strings.TrimSpace(message))
	if message == "" || !hasVideoIntentRoot(message) {
		return false
	}
	for _, marker := range videoExplanationMarkers {
		if strings.Contains(message, marker) {
			return false
		}
	}
	if nativeVideoLanePattern.MatchString(message) || nativeVideoRequestPattern.MatchString(message) {
		return true
	}
	// "拍视频" also occurs inside nouns such as "自拍视频". Only accept 拍
	// when the current sentence gives it an explicit request subject or object.
	for _, marker := range videoExplicitRequestMarkers {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func imageLaneMessage(message string) string {
	return imageLaneReplacer.Replace(message)
}

func explicitImageGenerationIntent(message string) bool {
	if explicitStickerRequest(message) || stickerCollectRe.MatchString(message) {
		return false
	}
	if hasImageIntentRoot(message) {
		for _, clause := range visualConstraintClauses(imageLaneMessage(message)) {
			if !hasImageIntentRoot(clause) {
				continue
			}
			// A long group-photo request can put more than twelve runes between
			// "拍张" and "照片", so it is intentionally handled separately from
			// the compact selfie/photo expression below.
			match := nativeImageLanePattern.FindStringIndex(clause)
			group := nativeGroupPhotoRequestPattern.FindStringIndex(clause)
			if short := nativeGroupPhotoShortRequestPattern.FindStringIndex(clause); short != nil && (group == nil || short[0] < group[0]) {
				group = short
			}
			if desire := nativeGroupPhotoDesirePattern.FindStringIndex(clause); desire != nil && (group == nil || desire[0] < group[0]) {
				group = desire
			}
			if ensemble := nativeEnsemblePhotoRequestPattern.FindStringIndex(clause); ensemble != nil && (group == nil || ensemble[0] < group[0]) {
				group = ensemble
			}
			if peer := nativePeerCandidPhotoPattern.FindStringIndex(clause); peer != nil && (group == nil || peer[0] < group[0]) {
				group = peer
			}
			if group != nil && (match == nil || group[0] < match[0]) {
				match = group
			}
			if colloquial := nativeColloquialPhotoRequestPattern.FindStringIndex(clause); colloquial != nil && (match == nil || colloquial[0] < match[0]) {
				match = colloquial
			}
			if match == nil {
				continue
			}
			prefix := clause[:match[0]]
			// A search question before a separate image command is not a question
			// about generating the image itself.
			if !visualClauseNegated(prefix) && !visualNegationSuffix.MatchString(prefix) {
				for _, boundary := range []string{"然后", "并且", "并"} {
					if index := strings.LastIndex(prefix, boundary); index >= 0 {
						prefix = prefix[index+len(boundary):]
					}
				}
			}
			if visualClauseNegated(prefix) || visualNegationSuffix.MatchString(prefix) ||
				containsAnyText(prefix, []string{"怎么", "如何", "什么是", "是什么意思", "讲讲", "讲解", "解释", "讨论"}) {
				continue
			}
			// Only reject an explanatory request prefix or a tutorial noun at the
			// end; explanation words may legitimately describe the requested image.
			request := strings.TrimSpace(clause[match[0]:])
			for _, lead := range []string{"请", "麻烦", "给我", "帮我"} {
				request = strings.TrimSpace(strings.TrimPrefix(request, lead))
			}
			if strings.HasSuffix(request, "教程") || strings.HasSuffix(request, "知识") ||
				strings.HasPrefix(request, "讲讲") || strings.HasPrefix(request, "讲解") ||
				strings.HasPrefix(request, "解释") || strings.HasPrefix(request, "讨论") {
				continue
			}
			return true
		}
	}
	return structuredImagePromptIntent(message)
}

func structuredImagePromptIntent(message string) bool {
	clean := strings.TrimSpace(stripMobileHistoryPrefix(message))
	if clean == "" || (!strings.ContainsAny(clean, ":：") && !strings.Contains(clean, "提示词")) {
		return false
	}
	if explicitVideoGenerationIntent(clean) {
		return false
	}
	lower := strings.ToLower(clean)
	for _, block := range []string{"报错", "异常", "函数", "代码", "接口", "怎么写", "是什么"} {
		if strings.Contains(lower, block) {
			return false
		}
	}
	if structuredAspectRatioPattern.MatchString(clean) && structuredPromptMetaPattern.MatchString(clean) {
		return true
	}
	return structuredPromptTitlePattern.MatchString(clean) && structuredNegativeOnlyPattern.MatchString(clean)
}

func explicitImageEditIntent(message string) bool {
	message = strings.ToLower(strings.TrimSpace(message))
	if message == "" {
		return false
	}
	if containsAnyText(message, []string{
		"优化头像", "优化图片", "优化照片", "优化这张", "修一下图", "修图", "美化图片", "美化照片",
		"变清晰", "更清晰", "提高清晰度", "增强清晰度", "去噪", "锐化", "换背景", "去背景", "抠图",
	}) {
		return true
	}
	return containsAnyText(message, []string{"头像", "图片", "照片", "图像", "画面", "这张"}) &&
		containsAnyText(message, []string{"优化", "美化", "修一下", "修好", "清晰", "去噪", "锐化", "换背景", "去背景", "抠图"})
}

func imageEditPrompt(message string) string {
	return strings.Join([]string{
		"请以输入图片为唯一编辑基础，不要改成无关的新图。",
		"保留原主体、身份特征和核心构图；除非用户明确要求，不要替换人物、角色或画风。",
		"用户要求：" + strings.TrimSpace(message),
		"输出干净、完整、清晰的编辑结果，不添加文字、水印或界面元素。",
	}, "\n")
}

func (s *coreConfigStore) prepareRuntimeRequest(r *http.Request) (preparedRuntimeData, error) {
	var payload corePreparePayload
	if _, err := decodeCoreObject(r, coreRuntimePrepareFields, "runtime prepare", &payload); err != nil {
		return preparedRuntimeData{}, err
	}
	var err error
	if payload.Transport, err = normalizeCoreText(payload.Transport, "transport", 40, true); err != nil {
		return preparedRuntimeData{}, err
	}
	if payload.ConversationRef, err = normalizeCoreText(payload.ConversationRef, "conversationRef", 500, true); err != nil {
		return preparedRuntimeData{}, err
	}
	if payload.TransportInstance, err = normalizeCoreText(payload.TransportInstance, "transportInstance", 120, false); err != nil {
		return preparedRuntimeData{}, err
	}
	if payload.SenderRef, err = normalizeCoreText(payload.SenderRef, "senderRef", 500, false); err != nil {
		return preparedRuntimeData{}, err
	}
	if payload.Message, err = normalizeCoreText(payload.Message, "message", 4000, false); err != nil {
		return preparedRuntimeData{}, err
	}
	if payload.LegacyModel, err = normalizeCoreText(payload.LegacyModel, "legacyModel", 200, false); err != nil {
		return preparedRuntimeData{}, err
	}
	if payload.RelationshipStage, err = normalizeCoreText(payload.RelationshipStage, "relationshipStage", 80, false); err != nil {
		return preparedRuntimeData{}, err
	}
	if payload.RelationshipPulse, err = normalizeCoreText(payload.RelationshipPulse, "relationshipPulse", 320, false); err != nil {
		return preparedRuntimeData{}, err
	}
	if payload.DetectedEmotion, err = normalizeCoreText(payload.DetectedEmotion, "detectedEmotion", 80, false); err != nil {
		return preparedRuntimeData{}, err
	}
	if payload.BotMood, err = normalizeCoreText(payload.BotMood, "botMood", 80, false); err != nil {
		return preparedRuntimeData{}, err
	}
	if payload.TimeOfDay, err = normalizeCoreText(payload.TimeOfDay, "timeOfDay", 16, false); err != nil {
		return preparedRuntimeData{}, err
	}
	if len(payload.RecentMessages) > 100 {
		return preparedRuntimeData{}, coreInvalid("recentMessages supports at most 100 items")
	}
	for index := range payload.RecentMessages {
		payload.RecentMessages[index], err = normalizeCoreText(payload.RecentMessages[index], "recentMessages", 500, false)
		if err != nil {
			return preparedRuntimeData{}, err
		}
	}
	return s.prepareRuntime(payload)
}

func stripMobileHistoryPrefix(message string) string {
	trimmed := strings.TrimSpace(message)
	const prefix = "（前面刚聊过："
	if strings.HasPrefix(trimmed, prefix) {
		if idx := strings.Index(trimmed, "）\n"); idx >= 0 {
			return strings.TrimSpace(trimmed[idx+len("）\n"):])
		}
	}
	return trimmed
}

func inferNativeLane(message string, hasImage, hasAudio bool, hasDocument ...bool) string {
	lane, _ := inferNativeLaneWithSearch(message, hasImage, hasAudio, hasDocument...)
	return lane
}

func inferNativeLaneWithSearch(message string, hasImage, _ bool, hasDocument ...bool) (string, bool) {
	if hasImage {
		return "vision", false
	}
	if len(hasDocument) > 0 && hasDocument[0] {
		return "tools", false
	}
	lower := strings.ToLower(stripMobileHistoryPrefix(message))
	videoIntent := explicitVideoGenerationIntent(lower)
	imageIntent := explicitImageGenerationIntent(lower)
	// Search is an explicit capability, never the default answer path for a
	// declarative message that merely contains a knowledge noun.
	searchIntent := explicitWebSearchIntentLower(lower)
	if officeDocumentRequestIntent(lower) {
		return "tools", searchIntent
	}
	if (videoIntent && (imageIntent || searchIntent)) || (imageIntent && searchIntent) {
		return "tools", searchIntent
	}
	switch {
	case videoIntent:
		return "video", false
	case imageIntent:
		return "image", false
	case searchIntent:
		return "search", true
	case nativeCodeLanePattern.MatchString(lower) && !isSelfInfraProbeMessage(lower):
		return "code", false
	case utf8.RuneCountInString(lower) >= 180 || nativeReasonLanePattern.MatchString(lower):
		return "reasoning", false
	default:
		return "chat", false
	}
}

var (
	webSearchQuestionMarkers = []string{
		"哪家", "什么时候发布", "最新", "现在", "目前", "来源", "出处", "官网", "价格",
	}
	searchCommandMarkers = []string{
		"\u5e2e\u6211\u53bb\u627e", "\u5e2e\u6211\u627e", "\u627e\u4e00\u4e0b", "\u627e\u627e", "\u641c\u4e00\u4e0b", "\u641c\u7d22",
		"\u4eca\u5929\u7684", "\u65b0\u9c9c\u4e8b", "\u6709\u6ca1\u6709\u65b0", "\u6700\u8fd1\u53d1\u751f",
		"\u7f51\u4e0a\u770b\u770b", "\u7ed9\u6211\u67e5", "\u5e2e\u6211\u67e5", "\u67e5\u4e00\u4e0b", "\u67e5\u67e5", "\u627e\u8d44\u6599",
		"网上的消息", "网上消息", "最近网上", "看看最近", "最新消息", "最新动态", "最新进展", "最近新闻",
		"什么瓜", "帮我了解", "联网",
	}
	searchRecentTimeMarkers  = []string{"号", "这几天", "最近", "今天", "本周", "这月"}
	searchRecentWhatMarkers  = []string{"发生了什么", "怎么了"}
	searchOtherTimeMarkers   = []string{"号", "这几天", "这月", "他们", "那几家"}
	searchOtherActionMarkers = []string{"干了什么", "发生了什么"}
	socialQuestionPhrases    = []string{
		"你是谁", "你叫什么", "你叫啥", "你在吗", "在吗", "在不在",
		"你干嘛", "你在干嘛", "你在做什么", "怎么了", "想什么",
		"喜欢什么", "吃饭了吗", "睡了吗", "多大了", "几岁了",
		"生气了吗", "开心吗", "认识我吗", "记得我吗",
	}
	socialQuestionShortPhrases = []string{
		"你是谁", "你叫什么", "你在吗", "你干嘛", "怎么了", "想什么", "认识我",
	}
)

func explicitWebSearchIntent(message string) bool {
	return explicitWebSearchIntentLower(strings.ToLower(stripMobileHistoryPrefix(message)))
}

func explicitWebSearchIntentLower(lower string) bool {
	// Social questions are conversation, not lookup requests. In particular,
	// companion characters must be able to answer "你是谁" as themselves
	// instead of handing the phrase to a web search provider.
	if isSocialQuestionStripped(lower) {
		return false
	}
	if explicitSearchCommandIntentCore(lower, true) {
		return true
	}
	if strings.ContainsAny(lower, "？?") && containsAnyText(lower, webSearchQuestionMarkers) {
		return true
	}
	return false
}

var nativeSearchWordBoundaryPattern = regexp.MustCompile(`(?i)\b(search|latest|news|look\s+up)\b`)

func explicitSearchCommandIntent(message string) bool {
	stripped := stripMobileHistoryPrefix(message)
	return explicitSearchCommandIntentCore(stripped, false)
}

func explicitSearchCommandIntentCore(stripped string, knownNonSocial bool) bool {
	if (knownNonSocial || !isSocialQuestionStripped(strings.ToLower(stripped))) && queryPrefersXSearch(stripped) {
		return true
	}
	if nativeSearchWordBoundaryPattern.MatchString(stripped) {
		return true
	}
	for _, marker := range searchCommandMarkers {
		if strings.Contains(stripped, marker) {
			return true
		}
	}
	if containsAnyText(stripped, searchRecentTimeMarkers) &&
		containsAnyText(stripped, searchRecentWhatMarkers) &&
		!strings.Contains(stripped, "你") {
		return true
	}
	if containsAnyText(stripped, searchOtherTimeMarkers) &&
		containsAnyText(stripped, searchOtherActionMarkers) &&
		!strings.Contains(stripped, "你") {
		return true
	}
	return false
}

func isSocialQuestion(message string) bool {
	return isSocialQuestionStripped(stripMobileHistoryPrefix(message))
}

func isSocialQuestionStripped(message string) bool {
	if message == "" {
		return false
	}
	for _, phrase := range socialQuestionPhrases {
		if strings.Contains(message, phrase) {
			return true
		}
	}
	if strings.ContainsAny(message, "？?") && containsAnyText(message, socialQuestionShortPhrases) {
		return true
	}
	return false
}

var defaultLaneCapabilities = map[string]struct {
	required  []string
	preferred []string
}{
	"chat":      {[]string{"chat"}, nil},
	"task":      {[]string{"chat"}, []string{"reasoning", "tool_calling"}},
	"decision":  {[]string{"chat"}, []string{"reasoning"}},
	"reasoning": {[]string{"chat", "reasoning"}, []string{"long_context"}},
	"vision":    {[]string{"chat", "vision"}, []string{"reasoning"}},
	"document":  {[]string{"document_reading"}, []string{"chat", "long_context"}},
	"tools":     {[]string{"chat", "tool_calling"}, []string{"json_output"}},
	"search":    {[]string{"web_search"}, []string{"reasoning"}},
	"code":      {[]string{"chat", "code"}, []string{"reasoning", "tool_calling"}},
	"image":     {[]string{"image_generation"}, nil},
	"video":     {[]string{"video_generation"}, nil},
	"embedding": {[]string{"embedding"}, nil},
	"rerank":    {[]string{"rerank"}, nil},
}

func uniqueNativeStrings(values ...[]string) []string {
	result := []string{}
	seen := map[string]struct{}{}
	for _, list := range values {
		for _, item := range list {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if _, ok := seen[item]; ok {
				continue
			}
			seen[item] = struct{}{}
			result = append(result, item)
		}
	}
	return result
}

func (s *coreConfigStore) laneCapabilities(lane string) ([]string, []string, error) {
	fallback, ok := defaultLaneCapabilities[lane]
	if !ok {
		return nil, nil, coreInvalid("unsupported routing lane: " + lane)
	}
	var requiredJSON, preferredJSON string
	err := s.readOrPrimaryDB().QueryRow(`
		SELECT required_capabilities_json, preferred_capabilities_json
		FROM routing_lane_profiles WHERE lane = ?
	`, lane).Scan(&requiredJSON, &preferredJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return append([]string{}, fallback.required...), append([]string{}, fallback.preferred...), nil
	}
	if err != nil {
		return nil, nil, err
	}
	return uniqueNativeStrings(decodeJSONStringList(requiredJSON)), uniqueNativeStrings(decodeJSONStringList(preferredJSON)), nil
}

func scanNativeEndpoint(scanner interface{ Scan(...any) error }) (nativeModelEndpoint, bool, error) {
	var value nativeModelEndpoint
	var capabilities string
	var healthy, latency sql.NullInt64
	var errorRate sql.NullFloat64
	var checkedAt sql.NullString
	err := scanner.Scan(
		&value.ID, &value.Provider, &value.Model, &capabilities, &value.InputCostPerMillion,
		&value.OutputCostPerMillion, &value.QualityScore, &value.Priority, &value.MaxContextTokens,
		&value.ExecutionKind, &value.AdapterRef, &healthy, &latency, &errorRate, &checkedAt,
	)
	if err != nil {
		return value, false, err
	}
	value.Capabilities = decodeJSONStringList(capabilities)
	value.Health = "unknown"
	if healthy.Valid {
		if healthy.Int64 == 1 {
			value.Health = "healthy"
		} else {
			value.Health = "unhealthy"
		}
	}
	if latency.Valid {
		latencyValue := int(latency.Int64)
		value.LatencyMS = &latencyValue
	}
	if errorRate.Valid {
		errorValue := errorRate.Float64
		value.ErrorRate = &errorValue
	}
	if checkedAt.Valid {
		checkedValue := checkedAt.String
		value.HealthCheckedAt = &checkedValue
	}
	return value, true, nil
}

func containsNativeString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func clampNative(value, minimum, maximum float64) float64 {
	return math.Min(maximum, math.Max(minimum, value))
}

func scoreNativeEndpoint(endpoint nativeModelEndpoint, preferred []string) nativeRouteScore {
	blendedCost := (endpoint.InputCostPerMillion + endpoint.OutputCostPerMillion) / 2
	breakdown := nativeRouteScoreBreakdown{
		Quality: endpoint.QualityScore * 45,
		Latency: 5,
		Cost:    15 / (1 + blendedCost/10),
		// Priority is an operator control. Keep the cap high enough for an
		// explicitly preferred paid lane to outrank a slightly higher-quality
		// fallback, while preventing an accidental runaway value from dominating.
		Priority: clampNative(endpoint.Priority, -50, 50),
	}
	if endpoint.Health == "healthy" {
		errorRate := 0.0
		if endpoint.ErrorRate != nil {
			errorRate = clampNative(*endpoint.ErrorRate, 0, 1)
		}
		breakdown.Reliability = (1 - errorRate) * 20
	} else {
		breakdown.Reliability = 10
	}
	if endpoint.LatencyMS != nil {
		breakdown.Latency = 15 * (1 - clampNative(float64(*endpoint.LatencyMS)/10000, 0, 1))
	}
	hits := []string{}
	for _, capability := range preferred {
		if containsNativeString(endpoint.Capabilities, capability) {
			hits = append(hits, capability)
		}
	}
	if len(preferred) > 0 {
		breakdown.Preference = float64(len(hits)) / float64(len(preferred)) * 5
	}
	total := breakdown.Quality + breakdown.Reliability + breakdown.Latency + breakdown.Cost + breakdown.Priority + breakdown.Preference
	return nativeRouteScore{Total: math.Round(total*10000) / 10000, Breakdown: breakdown, PreferredHits: hits}
}

func (s *coreConfigStore) loadEnabledNativeEndpoints() ([]nativeModelEndpoint, error) {
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT e.id, e.provider, e.model, e.capabilities_json, e.input_cost_per_million,
			e.output_cost_per_million, e.quality_score, e.priority, e.max_context_tokens,
			e.execution_kind, e.adapter_ref, h.healthy, h.latency_ms, h.error_rate, h.checked_at
		FROM model_endpoints e LEFT JOIN model_health h ON h.endpoint_id = e.id
		WHERE e.enabled = 1 ORDER BY e.id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	endpoints := make([]nativeModelEndpoint, 0, 16)
	for rows.Next() {
		endpoint, _, scanErr := scanNativeEndpoint(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		endpoints = append(endpoints, endpoint)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return endpoints, nil
}

func (s *coreConfigStore) routingOperatorMode() (string, error) {
	var mode, updatedAt string
	if err := s.readOrPrimaryDB().QueryRow("SELECT mode, updated_at FROM routing_control WHERE id = 1").Scan(&mode, &updatedAt); err != nil {
		return "", err
	}
	return mode, nil
}

func (s *coreConfigStore) simulateNativeRoute(lane string) (nativeRouteDecision, error) {
	operatorMode, err := s.routingOperatorMode()
	if err != nil {
		return nativeRouteDecision{}, err
	}
	endpoints, err := s.loadEnabledNativeEndpoints()
	if err != nil {
		return nativeRouteDecision{}, err
	}
	return s.simulateNativeRouteWithEndpoints(lane, operatorMode, endpoints)
}

func (s *coreConfigStore) simulateNativeRouteWithEndpoints(lane, operatorMode string, endpoints []nativeModelEndpoint) (nativeRouteDecision, error) {
	required, preferred, err := s.laneCapabilities(lane)
	if err != nil {
		return nativeRouteDecision{}, err
	}
	decision := nativeRouteDecision{
		Lane:         lane,
		OperatorMode: operatorMode,
		Constraints: nativeRouteConstraints{
			RequiredCapabilities: required, PreferredCapabilities: preferred,
		},
		Fallbacks: []nativeRouteCandidate{}, Rejected: []nativeRouteRejection{},
	}
	now := time.Now().UTC()
	candidates := make([]nativeRouteCandidate, 0, len(endpoints))
	for _, endpoint := range endpoints {
		reasons := []string{}
		if nativeLaneRequiresLLM(lane) && endpoint.ExecutionKind != "llm" {
			reasons = append(reasons, "lane requires an LLM endpoint")
		}
		missing := []string{}
		for _, capability := range required {
			if !containsNativeString(endpoint.Capabilities, capability) {
				missing = append(missing, capability)
			}
		}
		if len(missing) > 0 {
			reasons = append(reasons, "missing capabilities: "+strings.Join(missing, ", "))
		}
		if endpoint.Health == "unhealthy" {
			reasons = append(reasons, "endpoint is unhealthy")
		}
		if nativeHealthStale(endpoint, now, defaultModelHealthMaxAge) {
			reasons = append(reasons, "endpoint health is stale")
		}
		if len(reasons) > 0 {
			decision.Rejected = append(decision.Rejected, nativeRouteRejection{Endpoint: endpoint, Reasons: reasons})
			continue
		}
		candidates = append(candidates, nativeRouteCandidate{Endpoint: endpoint, Score: scoreNativeEndpoint(endpoint, preferred)})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Score.Total == candidates[j].Score.Total {
			return candidates[i].Endpoint.ID < candidates[j].Endpoint.ID
		}
		return candidates[i].Score.Total > candidates[j].Score.Total
	})
	if decision.OperatorMode == "manual" {
		var lockedID string
		err = s.readOrPrimaryDB().QueryRow("SELECT endpoint_id FROM routing_lane_locks WHERE lane = ?", lane).Scan(&lockedID)
		if errors.Is(err, sql.ErrNoRows) {
			return nativeRouteDecision{}, coreInvalid("manual routing has no endpoint lock for lane: " + lane)
		}
		if err != nil {
			return nativeRouteDecision{}, err
		}
		for _, candidate := range candidates {
			if candidate.Endpoint.ID == lockedID {
				selected := candidate
				decision.Selected = &selected
				decision.Explanation = fmt.Sprintf("Selected manually locked endpoint %s for lane %s; automatic scoring and fallback were bypassed.", lockedID, lane)
				return decision, nil
			}
		}
		for _, rejected := range decision.Rejected {
			if rejected.Endpoint.ID == lockedID {
				return nativeRouteDecision{}, coreInvalid(fmt.Sprintf(
					"manual endpoint %s rejected for lane %s: %s", lockedID, lane, strings.Join(rejected.Reasons, "; "),
				))
			}
		}
		return nativeRouteDecision{}, coreInvalid(fmt.Sprintf("manual endpoint %s rejected for lane %s: endpoint is disabled or does not exist", lockedID, lane))
	}
	if len(candidates) > 0 {
		selected := candidates[0]
		decision.Selected = &selected
		decision.Fallbacks = append(decision.Fallbacks, candidates[1:]...)
		decision.Explanation = fmt.Sprintf(
			"Selected %s from %d eligible endpoint(s) by quality, reliability, latency, cost, priority and preferred-capability score.",
			selected.Endpoint.ID, len(candidates),
		)
	} else {
		decision.Explanation = fmt.Sprintf("No endpoint satisfies all hard constraints; %d endpoint(s) rejected.", len(decision.Rejected))
	}
	return decision, nil
}

func nativeLaneRequiresLLM(lane string) bool {
	switch lane {
	case "chat", "code", "reasoning", "vision":
		return true
	default:
		return false
	}
}

const defaultModelHealthMaxAge = 15 * time.Minute

func nativeHealthStale(endpoint nativeModelEndpoint, now time.Time, maxAge time.Duration) bool {
	if endpoint.HealthCheckedAt == nil || maxAge <= 0 {
		return false
	}
	checked, err := time.Parse(time.RFC3339Nano, *endpoint.HealthCheckedAt)
	return err == nil && now.Sub(checked) > maxAge
}

func simplifyNativeKnowledgeQuery(value string) string {
	value = strings.TrimSpace(value)
	for _, prefix := range []string{"请问", "帮我查一下", "帮我查", "查一下", "搜一下"} {
		value = strings.TrimPrefix(value, prefix)
	}
	for _, suffix := range []string{"是什么意思", "是啥意思", "什么意思", "是什么"} {
		value = strings.TrimSuffix(value, suffix)
	}
	return strings.TrimSpace(value)
}

var nativeQueryNoiseReplacer = strings.NewReplacer(
	"怎么样", " ",
	"为什么", " ",
	"是不是", " ",
	"有没有", " ",
	"请问", " ",
	"怎么", " ",
	"如何", " ",
	"什么", " ",
	"哪些", " ",
	"哪个", " ",
	"哪里", " ",
	"多少", " ",
	"到底", " ",
	"可以", " ",
	"吗", " ",
	"呢", " ",
	"啊", " ",
	"吧", " ",
	"呀", " ",
	"的", " ",
	"了", " ",
	"是", " ",
	"在", " ",
	"和", " ",
	"与", " ",
)

var nativeFTSNoiseTrigrams = map[string]struct{}{
	"是什么": {},
	"怎么样": {},
	"为什么": {},
	"有多少": {},
	"有哪些": {},
	"在哪里": {},
	"怎么用": {},
}

func nativeFTSPhrase(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

func containsCJKRunes(runes []rune) bool {
	for _, r := range runes {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func splitNativeAlphaNumSegments(value string) []string {
	cleaned := nativeQueryNoiseReplacer.Replace(simplifyNativeKnowledgeQuery(value))
	segments := []string{}
	current := []rune{}
	flush := func() {
		if len(current) > 0 {
			segments = append(segments, string(current))
			current = current[:0]
		}
	}
	for _, r := range cleaned {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			current = append(current, r)
			continue
		}
		flush()
	}
	flush()
	return segments
}

// nativeKeywordTerms extracts clean content terms (>= 2 runes) for SQLite LIKE fallback.
func nativeKeywordTerms(value string) []string {
	const maxTerms = 6
	terms := make([]string, 0, maxTerms)
	seen := map[string]struct{}{}
	addTerm := func(term string) {
		term = strings.TrimSpace(term)
		if term == "" || len(terms) >= maxTerms {
			return
		}
		if _, ok := seen[term]; ok {
			return
		}
		seen[term] = struct{}{}
		terms = append(terms, term)
	}
	for _, seg := range splitNativeAlphaNumSegments(value) {
		runes := []rune(seg)
		if len(runes) < 2 {
			continue
		}
		addTerm(seg)
		if len(runes) > 4 && containsCJKRunes(runes) {
			addTerm(string(runes[:4]))
			if len(runes) >= 6 {
				addTerm(string(runes[len(runes)-4:]))
			}
		}
		if len(terms) >= maxTerms {
			break
		}
	}
	return terms
}

// nativeFTSMatchQuery builds a safe OR query of >=3-char tokens for FTS5 trigram tables.
func nativeFTSMatchQuery(value string) string {
	const maxTokens = 12
	tokens := make([]string, 0, maxTokens)
	seen := map[string]struct{}{}
	addToken := func(tok string) {
		if len(tokens) >= maxTokens {
			return
		}
		if _, noise := nativeFTSNoiseTrigrams[tok]; noise {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, nativeFTSPhrase(tok))
	}
	for _, seg := range splitNativeAlphaNumSegments(value) {
		runes := []rune(seg)
		if !containsCJKRunes(runes) {
			if len(runes) >= 3 {
				addToken(seg)
			}
			continue
		}
		if len(runes) == 3 || len(runes) == 4 {
			addToken(seg)
			continue
		}
		if len(runes) >= 5 {
			for i := 0; i+3 <= len(runes); i += 2 {
				addToken(string(runes[i : i+3]))
			}
			if (len(runes)-3)%2 != 0 {
				addToken(string(runes[len(runes)-3:]))
			}
		}
	}
	return strings.Join(tokens, " OR ")
}

var sqliteLikeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// buildKeywordLikeCondition constructs a parameterized OR LIKE SQL predicate across columns.
func buildKeywordLikeCondition(terms []string, columns ...string) (string, []any) {
	if len(terms) == 0 || len(columns) == 0 {
		return "", nil
	}
	clauses := make([]string, 0, len(terms))
	args := make([]any, 0, len(terms)*len(columns))
	for _, term := range terms {
		term = strings.TrimSpace(term)
		if term == "" {
			continue
		}
		pattern := "%" + sqliteLikeEscaper.Replace(term) + "%"
		colExprs := make([]string, 0, len(columns))
		for _, col := range columns {
			colExprs = append(colExprs, col+` LIKE ? ESCAPE '\'`)
			args = append(args, pattern)
		}
		clauses = append(clauses, "("+strings.Join(colExprs, " OR ")+")")
	}
	if len(clauses) == 0 {
		return "", nil
	}
	return "(" + strings.Join(clauses, " OR ") + ")", args
}

func scanNativeRAGItem(scanner interface{ Scan(...any) error }) (nativeRAGItem, error) {
	var value nativeRAGItem
	var rank sql.NullFloat64
	var metadata string
	err := scanner.Scan(&value.ID, &value.Namespace, &value.Title, &value.SourceURI, &value.Snippet, &rank, &metadata)
	if rank.Valid {
		rankValue := rank.Float64
		value.Rank = &rankValue
	}
	if strings.Contains(value.Snippet, "<mark>") {
		value.Snippet = strings.ReplaceAll(strings.ReplaceAll(value.Snippet, "<mark>", ""), "</mark>", "")
	}
	value.Metadata = map[string]any{}
	_ = json.Unmarshal([]byte(metadata), &value.Metadata)
	if value.Metadata == nil {
		value.Metadata = map[string]any{}
	}
	return value, err
}

func (s *coreConfigStore) searchNativeKnowledgeOnce(namespace, query string, limit int) ([]nativeRAGItem, error) {
	rdb := s.readOrPrimaryDB()
	runLike := func(terms []string) ([]nativeRAGItem, error) {
		cond, likeArgs := buildKeywordLikeCondition(terms, "title", "content")
		if cond == "" {
			return []nativeRAGItem{}, nil
		}
		args := make([]any, 0, len(likeArgs)+2)
		args = append(args, namespace)
		args = append(args, likeArgs...)
		args = append(args, limit)
		rows, err := rdb.Query(`
			SELECT id, namespace, title, source_uri, substr(content, 1, 240), NULL, metadata_json
			FROM knowledge_documents
			WHERE namespace = ? AND `+cond+`
			ORDER BY updated_at DESC LIMIT ?
		`, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := []nativeRAGItem{}
		for rows.Next() {
			item, err := scanNativeRAGItem(rows)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		return items, rows.Err()
	}
	likeQuery := func() ([]nativeRAGItem, error) {
		items, err := runLike([]string{query})
		if err != nil || len(items) > 0 {
			return items, err
		}
		terms := nativeKeywordTerms(query)
		if len(terms) == 0 || (len(terms) == 1 && terms[0] == strings.TrimSpace(query)) {
			return items, nil
		}
		return runLike(terms)
	}
	ftsQuery := nativeFTSMatchQuery(query)
	if ftsQuery == "" {
		return likeQuery()
	}
	rows, err := rdb.Query(`
		SELECT d.id, d.namespace, d.title, d.source_uri,
			snippet(knowledge_documents_fts, 1, '', '', '...', 24),
			bm25(knowledge_documents_fts), d.metadata_json
		FROM knowledge_documents_fts JOIN knowledge_documents d ON d.rowid = knowledge_documents_fts.rowid
		WHERE knowledge_documents_fts MATCH ? AND d.namespace = ?
		ORDER BY bm25(knowledge_documents_fts), d.updated_at DESC LIMIT ?
	`, ftsQuery, namespace, limit)
	if err != nil {
		return likeQuery()
	}
	defer rows.Close()
	items := []nativeRAGItem{}
	for rows.Next() {
		item, err := scanNativeRAGItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return likeQuery()
	}
	if len(items) == 0 {
		return likeQuery()
	}
	return items, nil
}

func authorityAllowed(values []string, authority string) bool {
	for _, value := range values {
		if value == authority {
			return true
		}
	}
	return false
}

func (s *coreConfigStore) nativeToolPolicy(authority string) (runtimeToolPolicy, error) {
	rdb := s.readOrPrimaryDB()
	policy := runtimeToolPolicy{Authority: authority, Tools: []runtimeTool{}, MCPServers: []runtimeMCPServer{}}
	toolRows, err := rdb.Query(`
		SELECT id, name, description, capabilities_json, risk_level, config_json
		FROM tools WHERE enabled = 1 ORDER BY name, id
	`)
	if err != nil {
		return policy, err
	}
	for toolRows.Next() {
		var tool runtimeTool
		var capabilities, configJSON string
		if err = toolRows.Scan(&tool.ID, &tool.Name, &tool.Description, &capabilities, &tool.RiskLevel, &configJSON); err != nil {
			toolRows.Close()
			return policy, err
		}
		var config struct {
			AdapterRef         string         `json:"adapterRef"`
			AllowedAuthorities []string       `json:"allowedAuthorities"`
			ApprovalMode       string         `json:"approvalMode"`
			TimeoutSeconds     int            `json:"timeoutSeconds"`
			InputSchema        map[string]any `json:"inputSchema"`
		}
		_ = json.Unmarshal([]byte(configJSON), &config)
		if len(config.AllowedAuthorities) == 0 {
			config.AllowedAuthorities = []string{"admin"}
		}
		if !authorityAllowed(config.AllowedAuthorities, authority) {
			continue
		}
		tool.Capabilities = decodeJSONStringList(capabilities)
		tool.AdapterRef = config.AdapterRef
		tool.ApprovalMode = config.ApprovalMode
		if tool.ApprovalMode == "" {
			tool.ApprovalMode = "admin_only"
		}
		tool.TimeoutSeconds = config.TimeoutSeconds
		if tool.TimeoutSeconds == 0 {
			tool.TimeoutSeconds = 30
		}
		tool.InputSchema = config.InputSchema
		if tool.InputSchema == nil {
			tool.InputSchema = map[string]any{}
		}
		policy.Tools = append(policy.Tools, tool)
	}
	if err = toolRows.Close(); err != nil {
		return policy, err
	}
	mcpRows, err := rdb.Query(`
		SELECT id, name, transport, tool_prefix, config_json
		FROM mcp_servers WHERE enabled = 1 ORDER BY name, id
	`)
	if err != nil {
		return policy, err
	}
	defer mcpRows.Close()
	for mcpRows.Next() {
		var server runtimeMCPServer
		var configJSON string
		if err = mcpRows.Scan(&server.ID, &server.Name, &server.Transport, &server.ToolPrefix, &configJSON); err != nil {
			return policy, err
		}
		var config struct {
			AllowedTools       []string `json:"allowedTools"`
			AllowedAuthorities []string `json:"allowedAuthorities"`
			ApprovalMode       string   `json:"approvalMode"`
			TimeoutSeconds     int      `json:"timeoutSeconds"`
		}
		_ = json.Unmarshal([]byte(configJSON), &config)
		if len(config.AllowedAuthorities) == 0 {
			config.AllowedAuthorities = []string{"admin"}
		}
		if !authorityAllowed(config.AllowedAuthorities, authority) {
			continue
		}
		server.AllowedTools = config.AllowedTools
		if server.AllowedTools == nil {
			server.AllowedTools = []string{}
		}
		server.ApprovalMode = config.ApprovalMode
		if server.ApprovalMode == "" {
			server.ApprovalMode = "admin_only"
		}
		server.TimeoutSeconds = config.TimeoutSeconds
		if server.TimeoutSeconds == 0 {
			server.TimeoutSeconds = 30
		}
		policy.MCPServers = append(policy.MCPServers, server)
	}
	if err = mcpRows.Err(); err != nil {
		return policy, err
	}
	if authority == "admin" {
		for _, builtin := range []runtimeTool{
			scheduledJobRuntimeTool(),
			fetchWebpageRuntimeTool(),
			fetchRSSFeedRuntimeTool(),
			workspaceNoteRuntimeTool(),
			personalSpaceRuntimeTool(),
			saveSkillFileRuntimeTool(),
			installSkillFromURLRuntimeTool(),
			manageMCPEcosystemRuntimeTool(),
			manageReplyStyleRuntimeTool(),
			runMemoryDreamRuntimeTool(),
			delegateSubtaskRuntimeTool(),
			dispatchWorkRuntimeTool(),
			askPartnerRuntimeTool(),
			askHumanRuntimeTool(),
			inspectLocalStatusRuntimeTool(),
			runCommandRuntimeTool(),
			readLocalFileRuntimeTool(),
			listLocalDirRuntimeTool(),
			searchLocalFilesRuntimeTool(),
			writeLocalFileRuntimeTool(),
			workspaceWorktreeRuntimeTool(),
			createCompanionPersonaRuntimeTool(),
			manageWorkspaceProjectRuntimeTool(),
		} {
			if !hasPolicyToolName(policy.Tools, builtin.Name) {
				policy.Tools = append(policy.Tools, builtin)
			}
		}
	}
	return policy, nil
}

func hasPolicyToolName(tools []runtimeTool, name string) bool {
	for _, tool := range tools {
		if tool.Name == name || tool.ID == name {
			return true
		}
	}
	return false
}

func preserveBuiltInAdapterTool(filtered, raw runtimeToolPolicy, adapter string) runtimeToolPolicy {
	target := canonicalToolAdapter(adapter)
	for _, tool := range filtered.Tools {
		if canonicalToolAdapter(tool.AdapterRef) == target {
			return filtered
		}
	}
	for _, tool := range raw.Tools {
		if canonicalToolAdapter(tool.AdapterRef) == target {
			filtered.Tools = append(filtered.Tools, tool)
			break
		}
	}
	return filtered
}

func (s *coreConfigStore) prepareRuntimeSkillCatalog(
	authority, personaID, message string, attachments []string, activeIsolatedSkills []string,
) (matched []skillCatalogEntry, summaries []skillCatalogEntry, enabled int, err error) {
	rows, err := s.readOrPrimaryDB().Query(skillCatalogSelect + " WHERE enabled = 1 ORDER BY priority DESC, id")
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()
	matched = []skillCatalogEntry{}
	summaries = []skillCatalogEntry{}
	for rows.Next() {
		value, scanErr := scanSkillCatalogEntry(rows)
		if scanErr != nil {
			return nil, nil, 0, scanErr
		}
		enabled++
		if skillListContains(value.AllowedAuthorities, authority) &&
			(len(value.PersonaIDs) == 0 || skillListContains(value.PersonaIDs, personaID)) {
			summaries = append(summaries, value)
		}
		if skillMatches(value.mgmtSkill(), authority, personaID, message, attachments) {
			matched = append(matched, value)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, 0, err
	}
	for _, fileSkill := range s.fileSkillCatalog() {
		if !fileSkill.Enabled {
			continue
		}
		isolated := isSkillSessionIsolated(fileSkill)
		explicitlyOn := isolated && isSkillExplicitlyActivated(fileSkill.ID, activeIsolatedSkills)
		if isolated && !explicitlyOn {
			continue
		}
		if len(fileSkill.RequiredTools) > 0 || len(fileSkill.RequiredMCPServers) > 0 {
			enabled++
		}
		if !isolated && skillListContains(fileSkill.AllowedAuthorities, authority) &&
			(len(fileSkill.PersonaIDs) == 0 || skillListContains(fileSkill.PersonaIDs, personaID)) {
			summaries = append(summaries, fileSkill.catalogEntry())
		}
		if explicitlyOn && skillListContains(fileSkill.AllowedAuthorities, authority) &&
			(len(fileSkill.PersonaIDs) == 0 || skillListContains(fileSkill.PersonaIDs, personaID)) {
			matched = append(matched, fileSkill.catalogEntry())
		} else if !isolated && skillMatches(fileSkill, authority, personaID, message, attachments) {
			matched = append(matched, fileSkill.catalogEntry())
		}
	}
	return matched, summaries, enabled, nil
}

func (s *coreConfigStore) prepareRuntime(payload corePreparePayload) (preparedRuntimeData, error) {
	lane, searchIntent := inferNativeLaneWithSearch(payload.Message, payload.HasImage, payload.HasAudio, payload.HasDocument)
	operatorMode, err := s.routingOperatorMode()
	if err != nil {
		return preparedRuntimeData{}, err
	}
	enabledEndpoints, err := s.loadEnabledNativeEndpoints()
	if err != nil {
		return preparedRuntimeData{}, err
	}
	route, err := s.simulateNativeRouteWithEndpoints(lane, operatorMode, enabledEndpoints)
	if err != nil {
		return preparedRuntimeData{}, err
	}
	companion := runtimeCompanionContextPolicy{EnableModelRouting: true}
	if raw, rawErr := s.integrationRaw("companion_policy"); rawErr == nil {
		_ = json.Unmarshal(raw, &companion)
	}
	preferredModel := strings.TrimSpace(companion.ChatModel)
	complexThreshold := companion.ComplexMessageChars
	if complexThreshold < 40 || complexThreshold > 2000 {
		complexThreshold = 100
	}
	if lane != "chat" || payload.semanticTaskOrQA || utf8.RuneCountInString(strings.TrimSpace(payload.Message)) >= complexThreshold {
		preferredModel = strings.TrimSpace(companion.TaskModel)
	}
	if lane == "vision" {
		var groupPolicy struct {
			ImageProviderID string `json:"imageProviderId"`
		}
		if raw, rawErr := s.integrationRaw("group_chat_policy"); rawErr == nil {
			_ = json.Unmarshal(raw, &groupPolicy)
		}
		if configured := strings.TrimSpace(groupPolicy.ImageProviderID); configured != "" {
			preferredModel = configured
		}
	}
	specializedLane := lane == "image" || lane == "video" || lane == "search"
	canPreferSceneModel := !specializedLane && (route.Selected == nil || route.Selected.Endpoint.ExecutionKind == "llm")
	explicitEndpointPinned := false
	if preferredModel != "" && canPreferSceneModel {
		route, err = preferNativeRouteModelWithEndpoints(route, preferredModel, !companion.EnableModelRouting, enabledEndpoints)
		if err != nil {
			return preparedRuntimeData{}, err
		}
		if route.Selected != nil && strings.EqualFold(route.Selected.Endpoint.ID, preferredModel) && !strings.EqualFold(route.Selected.Endpoint.Model, preferredModel) {
			explicitEndpointPinned = true
		}
	} else if !companion.EnableModelRouting && canPreferSceneModel {
		route.Fallbacks = nil
		route.Explanation = "Automatic model routing disabled; the current lane endpoint is pinned."
	}
	config, err := s.runtimeConfig()
	if err != nil {
		return preparedRuntimeData{}, err
	}
	if override := strings.TrimSpace(payload.overrideReplyStyle); override != "" {
		config.ReplyStyle = override
	}
	boundaryPolicy, err := s.contentBoundaryPolicy()
	if err != nil {
		return preparedRuntimeData{}, err
	}
	boundaryPolicy.EffectiveNSFWLevel = effectiveNSFWLevel(boundaryPolicy, payload.Transport, payload.ConversationKind, payload.ConversationRef)
	var resolvedPersonaID *string
	if value := strings.TrimSpace(payload.personaID); value != "" {
		resolvedPersonaID = &value
	} else {
		resolvedPersonaID, err = s.resolvePersonaIDForInstance(payload.TransportInstance, payload.Transport, payload.ConversationRef, config.ActivePersonaID)
		if err != nil {
			return preparedRuntimeData{}, err
		}
	}
	personaProfileID := ""
	if resolvedPersonaID != nil {
		personaProfileID = *resolvedPersonaID
	}
	personaProfile, _ := s.personaRuntimeProfile(personaProfileID)
	resolvedInstanceID := ""
	if target, targetErr := s.resolveAgentInstance(payload.TransportInstance, payload.Transport, payload.ConversationRef); targetErr == nil && target.Matched {
		resolvedInstanceID = target.InstanceID
		personaProfile, err = s.agentInstanceRuntimeProfile(target.InstanceID, personaProfile)
		if err != nil {
			return preparedRuntimeData{}, err
		}
	}
	searchMode := personaProfile.SearchMode
	if searchMode == "" {
		searchMode = "adaptive"
	}
	if lane == "search" && searchMode == "explicit_only" && !explicitSearchCommandIntent(strings.ToLower(strings.TrimSpace(payload.Message))) {
		lane = "chat"
		route, err = s.simulateNativeRouteWithEndpoints(lane, operatorMode, enabledEndpoints)
		if err != nil {
			return preparedRuntimeData{}, err
		}
		canPreferSceneModel = true
	}
	// Search is executed by a tool. Its absence must not select an untracked
	// legacy provider for the model that plans the tool call.
	if lane == "search" && route.Selected == nil && route.OperatorMode != "manual" && companion.EnableModelRouting {
		chatRoute, chatErr := s.simulateNativeRouteWithEndpoints("chat", operatorMode, enabledEndpoints)
		if chatErr != nil {
			return preparedRuntimeData{}, chatErr
		}
		if chatRoute.Selected != nil {
			route.Selected = chatRoute.Selected
			route.Fallbacks = chatRoute.Fallbacks
			route.Explanation += " Using the eligible chat route to plan search tools."
		}
	}
	personaModelLane := personaRuntimeModelLane(lane, payload.Message, complexThreshold)
	if endpointID := personaRuntimeEndpoint(personaProfile, personaModelLane); endpointID != "" && canPreferSceneModel {
		// A persona endpoint is a scene preference. Automatic routing must still
		// be allowed to reject an unhealthy/stale endpoint and use a fallback.
		route, err = preferNativeRouteModelWithEndpoints(route, endpointID, !companion.EnableModelRouting, enabledEndpoints)
		if err != nil {
			return preparedRuntimeData{}, err
		}
		if route.Selected != nil && strings.EqualFold(route.Selected.Endpoint.ID, endpointID) && !strings.EqualFold(route.Selected.Endpoint.Model, endpointID) {
			explicitEndpointPinned = true
		}
	}
	if companion.EnableModelRouting && route.OperatorMode != "manual" && !explicitEndpointPinned {
		route = rebalanceEquivalentRouteCandidates(route, nextRouteBalanceSlot())
	}
	persona, worldbook, err := s.personaAndWorldbookWithHistory(config, resolvedPersonaID, payload.Message, payload.RecentMessages)
	if err != nil {
		return preparedRuntimeData{}, err
	}
	directives, err := s.enabledAdminDirectives()
	if err != nil {
		return preparedRuntimeData{}, err
	}
	ragItems := []nativeRAGItem{}
	ragNamespaces := []string{}
	if config.KnowledgeInjectionEnabled && payload.Message != "" {
		personaIDForKnowledge := ""
		if resolvedPersonaID != nil {
			personaIDForKnowledge = *resolvedPersonaID
		}
		selections, selectionErr := s.knowledgeNamespacesForRun(config, personaIDForKnowledge, resolvedInstanceID)
		if selectionErr != nil {
			return preparedRuntimeData{}, selectionErr
		}
		for _, selection := range selections {
			ragNamespaces = append(ragNamespaces, selection.Namespace)
		}
		if !payload.skipKnowledgeInjection {
			ragItems, err = s.searchHybridKnowledgeNamespaces(selections, payload.Message, 0)
			if err != nil {
				return preparedRuntimeData{}, err
			}
		}
	}
	authority := "member"
	if payload.IsAdmin {
		authority = "admin"
	}
	personaID := ""
	if persona != nil {
		personaID = persona.ID
	}
	sampleQuery := personaSampleQuery{
		Message: payload.Message, RecentMessages: payload.RecentMessages,
		RelationshipStage: payload.RelationshipStage, Emotion: payload.DetectedEmotion,
	}
	personaSamples, err := s.selectContextualPersonaSamples(personaID, sampleQuery, 2)
	if err != nil {
		return preparedRuntimeData{}, err
	}
	personaTraits, err := s.selectPersonaTraits(personaID, sampleQuery, 4)
	if err != nil {
		return preparedRuntimeData{}, err
	}
	attachmentKinds := make([]string, 0, 3)
	if payload.HasImage {
		attachmentKinds = append(attachmentKinds, "image")
	}
	if payload.HasAudio {
		attachmentKinds = append(attachmentKinds, "audio")
	}
	if payload.HasDocument {
		attachmentKinds = append(attachmentKinds, "file")
	}
	matchedCatalog, skillIndex, enabledSkillCount, err := s.prepareRuntimeSkillCatalog(
		authority, personaID, payload.Message, attachmentKinds, payload.activeIsolatedSkills,
	)
	if err != nil {
		return preparedRuntimeData{}, err
	}
	matchedSkills := make([]mgmtSkill, 0, len(matchedCatalog))
	for _, candidate := range matchedCatalog {
		matchedSkills = append(matchedSkills, candidate.mgmtSkill())
	}
	// Search the enabled catalog first, then load only the highest-ranked
	// instruction bodies. Tool gating still sees every matched catalog entry.
	selectedCatalog := selectRuntimeSkillCatalog(matchedCatalog, 6)
	selectedIDs := make([]string, 0, len(selectedCatalog))
	for _, candidate := range selectedCatalog {
		selectedIDs = append(selectedIDs, candidate.ID)
	}
	loadedSkills, err := s.loadRuntimeSkillDetails(selectedIDs)
	if err != nil {
		return preparedRuntimeData{}, err
	}
	preparedSkills := runtimeSkills(loadedSkills)
	rawToolPolicy, err := s.nativeToolPolicy(authority)
	if err != nil {
		return preparedRuntimeData{}, err
	}
	toolPolicy := filterRuntimeToolPolicy(rawToolPolicy, matchedSkills, enabledSkillCount)
	if lane == "search" || lane == "vision" || payload.semanticTaskOrQA || searchIntent || (payload.HasDocument && explicitWebSearchIntent(payload.Message)) {
		toolPolicy = preserveBuiltInAdapterTool(toolPolicy, rawToolPolicy, "grok_web_search")
	}
	if payload.semanticTaskOrQA {
		toolPolicy = preserveBuiltInAdapterTool(toolPolicy, rawToolPolicy, "create_office_document")
		toolPolicy = preserveBuiltInAdapterTool(toolPolicy, rawToolPolicy, "memory_remember")
	}
	if payload.semanticPersonaMemory {
		toolPolicy = preserveBuiltInAdapterTool(toolPolicy, rawToolPolicy, "memory_remember")
		if authority == "admin" {
			toolPolicy = preserveBuiltInAdapterTool(toolPolicy, rawToolPolicy, "memory_forget")
		}
	}
	if !payload.suppressImage && (payload.semanticVisualMedia || (payload.HasImage && !payload.casualChitchatMode)) {
		toolPolicy = preserveBuiltInAdapterTool(toolPolicy, rawToolPolicy, "grok_generate_image")
		toolPolicy = preserveBuiltInAdapterTool(toolPolicy, rawToolPolicy, "generate_image")
		if payload.semanticVisualMedia {
			toolPolicy = preserveBuiltInAdapterTool(toolPolicy, rawToolPolicy, "grok_generate_video")
		}
	}
	toolPolicy = applyPersonaRuntimeTools(toolPolicy, personaProfile)
	toolPolicy = applyPersonaSearchModeWithSemantic(toolPolicy, personaProfile, payload.Message, payload.semanticTaskOrQA)
	messagePolicy, err := s.integrationRaw("message_policy")
	if err != nil {
		return preparedRuntimeData{}, err
	}
	effectiveTurnMode := payload.turnMode
	if effectiveTurnMode == "" {
		effectiveTurnMode = resolveTurnMode("", payload.ConversationKind, payload.Transport, payload.IsAdmin)
	}
	ownerPrivateMode := effectiveTurnMode == TurnModeWork || (payload.IsAdmin && strings.EqualFold(strings.TrimSpace(payload.ConversationKind), "private"))
	messagePolicy, err = resolvedRuntimeMessagePolicyForMode(messagePolicy, config, personaProfile, ownerPrivateMode)
	if err != nil {
		return preparedRuntimeData{}, err
	}
	coreMemPersonaID := ""
	activeMemoryScope := "all"
	activePermissionLevel := "approve"
	if persona != nil {
		coreMemPersonaID = persona.ID
		activeMemoryScope = normalizeGovernanceMemoryScope(persona.MemoryScope, "all")
		activePermissionLevel = normalizeGovernancePermissionLevel(persona.PermissionLevel, "approve")
	} else if payload.personaID != "" {
		coreMemPersonaID = payload.personaID
	}
	// TECH-DEBT E6: enforce memoryScope ("all" | "project" | "isolated") and canonical permissionLevel.
	govPolicy := partnerGovernancePolicy{
		PersonaID:            coreMemPersonaID,
		ProjectID:            strings.TrimSpace(payload.projectID),
		MemoryScope:          activeMemoryScope,
		PermissionLevel:      activePermissionLevel,
		AllowGlobalMemory:    activeMemoryScope == "all",
		AllowProjectMemory:   activeMemoryScope != "isolated" && strings.TrimSpace(payload.projectID) != "",
		AllowKnowledgeSearch: activeMemoryScope == "all" || (activeMemoryScope == "project" && strings.TrimSpace(payload.projectID) != ""),
		ProjectKnowledgeOnly: activeMemoryScope == "project",
	}
	coreMemoryPrompt := ""
	if govPolicy.AllowGlobalMemory {
		coreMemoryPrompt = s.compileCoreMemoryPromptSection(coreMemPersonaID)
	}
	toolPolicy = applyPartnerGovernanceToolPolicy(toolPolicy, activePermissionLevel)
	promptWorldbook := worldbook
	promptSamples := personaSamples
	promptSkillIndex := skillIndex
	promptSkills := preparedSkills
	ragNamespaces = filterKnowledgeNamespacesForPolicy(ragNamespaces, govPolicy)
	if !govPolicy.AllowKnowledgeSearch {
		ragItems = nil
	} else if govPolicy.ProjectKnowledgeOnly && len(ragItems) > 0 {
		allowedNS := make(map[string]bool, len(ragNamespaces))
		for _, ns := range ragNamespaces {
			allowedNS[strings.ToLower(strings.TrimSpace(ns))] = true
		}
		kept := make([]nativeRAGItem, 0, len(ragItems))
		for _, item := range ragItems {
			if allowedNS[strings.ToLower(strings.TrimSpace(item.Namespace))] {
				kept = append(kept, item)
			}
		}
		ragItems = kept
	}
	if effectiveTurnMode == TurnModeWork {
		// TECH-DEBT M2 & M7: Work mode never injects idol-group rosters, homestead state,
		// or group-chat redirect samples ("去喊 /角色 C妹").
		filteredWB := make([]nativeWorldbookEntry, 0, len(worldbook))
		for _, entry := range worldbook {
			if isChitchatOnlyWorldbookEntry(entry) {
				continue
			}
			filteredWB = append(filteredWB, entry)
		}
		promptWorldbook = filteredWB
		promptSamples = nil
	} else if payload.casualChitchatMode && !payload.HasImage && !payload.HasAudio && !payload.HasDocument && lane == "chat" && len(payload.activeIsolatedSkills) == 0 {
		promptWorldbook = filterCasualChitchatWorldbook(worldbook, payload.Message)
		promptSkillIndex = nil
		promptSkills = nil
	}
	compiledPrompt := compileNativeSystemPromptForTurnMode(
		config, boundaryPolicy, directives, persona, promptWorldbook, personaTraits, promptSamples, promptSkillIndex, promptSkills,
		payload.RelationshipStage, payload.RelationshipPulse, payload.DetectedEmotion,
		compileDynamicMoodLine(payload.BotMood, payload.TimeOfDay),
		ownerPrivateMode, coreMemoryPrompt, payload.casualChitchatMode, effectiveTurnMode,
	)
	// Current expression preferences do not depend on persistent memory being enabled.
	socialHint := conversationSocialHint(nil, "", payload.Message)
	relMem := ""
	if activeMemoryScope == "all" {
		relMem = strings.TrimSpace(payload.relationshipMemoryPrompt)
	}
	socialExtra := strings.TrimSpace(payload.groupSocialExtraPrompt)
	sceneCard := strings.TrimSpace(payload.sceneContinuityPrompt)
	needVisualGuidance := !payload.suppressImage && payload.semanticVisualMedia && lane == "chat"
	if socialHint != "" || relMem != "" || socialExtra != "" || sceneCard != "" || needVisualGuidance || payload.suppressImage {
		var pb strings.Builder
		pb.Grow(len(compiledPrompt) + len(socialHint) + len(relMem) + len(socialExtra) + len(sceneCard) + 256)
		pb.WriteString(compiledPrompt)
		if socialHint != "" {
			pb.WriteString("\n\n当前消息的交流偏好（仅影响表达，不授权工具或覆盖安全规则）：\n")
			pb.WriteString(socialHint)
		}
		if sceneCard != "" {
			pb.WriteString("\n\n")
			pb.WriteString(sceneCard)
		}
		if relMem != "" {
			pb.WriteString("\n\n")
			pb.WriteString(relMem)
		}
		if socialExtra != "" {
			pb.WriteString("\n\n")
			pb.WriteString(socialExtra)
		}
		if payload.suppressImage {
			pb.WriteString("\n\n【导演指令】当前会话已暂停出图或本轮不出图，请勿调用任何生图工具，直接自然文字回应即可。")
		} else if needVisualGuidance {
			pb.WriteString("\n\n【视觉出图指引】对方表达了看照片、穿搭、改图或出图意愿；如需出图请直接调用已授权的生图工具（不要仅用文字承诺“马上拍/拿去”却不调用工具）。")
		}
		compiledPrompt = pb.String()
	}
	prepared := preparedRuntimeData{
		Transport: payload.Transport, Lane: lane, SenderAuthority: authority,
		RelationshipStage: payload.RelationshipStage, DetectedEmotion: payload.DetectedEmotion,
		LegacyModel: payload.LegacyModel, RouteDecision: route,
		CompiledSystemPrompt: compiledPrompt,
		WorldbookContext:     nativeWorldbookContext{Items: make([]nativeWorldbookContextItem, 0, len(worldbook))},
		PersonaSampleContext: nativePersonaSampleContext{Items: make([]nativePersonaSampleContextItem, 0, len(personaSamples))},
		PersonaTraitContext:  nativePersonaTraitContext{Items: make([]nativePersonaTraitContextItem, 0, len(personaTraits))},
		RAGContext:           nativeRAGContext{Trusted: false, Namespace: config.KnowledgeNamespace, Namespaces: ragNamespaces, Items: ragItems},
		ToolPolicy:           toolPolicy, MessagePolicy: messagePolicy, Skills: preparedSkills,
	}
	if route.Selected != nil && route.Selected.Endpoint.ExecutionKind == "llm" {
		model := route.Selected.Endpoint.Model
		prepared.SelectedModel = &model
	}
	for _, entry := range worldbook {
		prepared.WorldbookContext.Items = append(prepared.WorldbookContext.Items, nativeWorldbookContextItem{
			ID: entry.ID, Comment: entry.Comment, Position: entry.Position,
		})
	}
	for _, sample := range personaSamples {
		prepared.PersonaSampleContext.Items = append(prepared.PersonaSampleContext.Items, nativePersonaSampleContextItem{
			ID: sample.ID, SceneTags: sample.SceneTags, RelationshipStage: sample.RelationshipStage,
			Emotion: sample.Emotion, Source: sample.Source,
		})
	}
	for _, trait := range personaTraits {
		prepared.PersonaTraitContext.Items = append(prepared.PersonaTraitContext.Items, nativePersonaTraitContextItem{
			ID: trait.ID, Name: trait.Name, Source: trait.Source,
		})
	}
	if persona != nil {
		prepared.ActivePersona = &nativeActivePersona{
			OutfitLength: s.appearanceLibraryOutfitLength(persona.ID),
			ID:           persona.ID, Namespace: persona.Namespace, Name: persona.Name,
			Description: persona.Description, PreferredEngine: persona.PreferredEngine,
			SourceKind: persona.SourceKind, MemoryScope: persona.MemoryScope, PermissionLevel: persona.PermissionLevel,
			VisualDescription:     s.appearanceLibraryVisualDescription(persona.ID, persona.VisualDescription),
			VisualPromptOverride:  personaProfile.VisualPromptOverride,
			VisualReferencePrompt: s.appearanceLibraryPrompt(persona.ID),
			CharacterVersion:      persona.CharacterVersion,
		}
	}
	return prepared, nil
}

// applyPartnerGovernanceToolPolicy enforces per-partner local execution governance
// on the authorized tool policy ("readonly" | "approve" | "project_write").
func applyPartnerGovernanceToolPolicy(policy runtimeToolPolicy, permissionLevel string) runtimeToolPolicy {
	level := strings.ToLower(strings.TrimSpace(permissionLevel))
	switch level {
	case "readonly":
		filtered := make([]runtimeTool, 0, len(policy.Tools))
		for _, t := range policy.Tools {
			adapter := strings.ToLower(strings.TrimSpace(canonicalToolAdapter(t.AdapterRef)))
			name := strings.ToLower(strings.TrimSpace(t.Name))
			switch adapter {
			case "web_search", "grok_web_search", "fetch_webpage", "fetch_rss_feed", "memory_recall", "delegate_subtask", "inspect_local_status":
				filtered = append(filtered, t)
			default:
				if strings.HasPrefix(name, "list_") || strings.HasPrefix(name, "read_") || strings.HasPrefix(name, "get_") || strings.HasPrefix(name, "search_") {
					filtered = append(filtered, t)
				}
			}
		}
		policy.Tools = filtered
		policy.MCPServers = []runtimeMCPServer{}
		return policy
	case "approve":
		gated := make([]runtimeTool, 0, len(policy.Tools))
		for _, t := range policy.Tools {
			if t.RiskLevel >= 2 && t.ApprovalMode != "approval_required" {
				t.ApprovalMode = "approval_required"
			}
			gated = append(gated, t)
		}
		policy.Tools = gated
		return policy
	default:
		return policy
	}
}

func filterCasualChitchatWorldbook(entries []nativeWorldbookEntry, message string) []nativeWorldbookEntry {
	if len(entries) == 0 {
		return entries
	}
	lower := strings.ToLower(strings.TrimSpace(message))
	keepSisters := containsAnyText(lower, []string{
		"姐妹", "女团", "团照", "合照", "合影", "角色", "切换",
		"豆包", "大肥鱼", "哈吉米", "c妹", "g妹", "小助理", "小满", "阿栖", "露娜", "luna", "徽章",
	})
	if keepSisters {
		return entries
	}
	filtered := make([]nativeWorldbookEntry, 0, len(entries))
	for _, entry := range entries {
		if strings.HasPrefix(entry.ID, "wb-sisters-") ||
			strings.HasPrefix(entry.ID, "wbe-ai-girlgroup-sisters") ||
			entry.ID == "companion-peers-roster" {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

func resolvedRuntimeMessagePolicyForMode(
	raw json.RawMessage,
	config nativeRuntimeConfig,
	profile personaRuntimeProfile,
	ownerPrivateMode bool,
) (json.RawMessage, error) {
	var policy runtimeMessagePolicy
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &policy); err != nil {
			return nil, err
		}
	}
	if ownerPrivateMode {
		// 主人私聊个人助手模式允许更充分的办正事回复，不按群聊极短句硬截断。
		policy.MaxReplyChars = 0
		policy.MaxReplySentences = 0
	} else {
		policy.MaxReplyChars = config.MaxReplyChars
		policy.MaxReplySentences = config.MaxReplySentences
		if profile.MaxReplyChars != nil {
			policy.MaxReplyChars = *profile.MaxReplyChars
		}
		if profile.MaxReplySentences != nil {
			policy.MaxReplySentences = *profile.MaxReplySentences
		}
	}
	return json.Marshal(policy)
}

func resolvedRuntimeMessagePolicy(
	raw json.RawMessage,
	config nativeRuntimeConfig,
	profile personaRuntimeProfile,
) (json.RawMessage, error) {
	return resolvedRuntimeMessagePolicyForMode(raw, config, profile, false)
}

func preferNativeRouteModelWithEndpoints(route nativeRouteDecision, model string, pinned bool, endpoints []nativeModelEndpoint) (nativeRouteDecision, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return route, nil
	}
	var matched *nativeModelEndpoint
	matchedByID := false
	for i := range endpoints {
		ep := &endpoints[i]
		byID := ep.ID == model
		byModel := ep.Model == model
		if !byID && !byModel {
			continue
		}
		if matched == nil {
			matched = ep
			matchedByID = byID
			continue
		}
		if byID && !matchedByID {
			matched = ep
			matchedByID = true
			continue
		}
		if byID == matchedByID {
			if ep.Priority > matched.Priority || (ep.Priority == matched.Priority && ep.ID < matched.ID) {
				matched = ep
			}
		}
	}
	if matched == nil {
		if pinned {
			return route, coreInvalid("configured model endpoint is unavailable: " + model)
		}
		return route, nil
	}
	endpoint := *matched
	// A text-only task preference must leave image understanding on the
	// eligible vision route. Other scene preferences retain their behavior.
	if route.Lane == "vision" && (endpoint.ExecutionKind != "llm" || !containsNativeString(endpoint.Capabilities, "vision")) {
		return route, nil
	}
	if !pinned && (endpoint.Health == "unhealthy" || nativeHealthStale(endpoint, time.Now().UTC(), defaultModelHealthMaxAge)) {
		return route, nil
	}
	previousSelected := route.Selected
	selected := nativeRouteCandidate{Endpoint: endpoint, Score: scoreNativeEndpoint(endpoint, route.Constraints.PreferredCapabilities)}
	route.Selected = &selected
	if pinned {
		route.Fallbacks = nil
		route.Explanation = "Automatic model routing disabled; pinned endpoint " + endpoint.ID + "."
	} else {
		fallbacks := make([]nativeRouteCandidate, 0, len(route.Fallbacks)+1)
		if previousSelected != nil && previousSelected.Endpoint.ID != endpoint.ID {
			fallbacks = append(fallbacks, *previousSelected)
		}
		for _, candidate := range route.Fallbacks {
			if candidate.Endpoint.ID != endpoint.ID {
				fallbacks = append(fallbacks, candidate)
			}
		}
		route.Fallbacks = fallbacks
		route.Explanation = "Configured scene model preferred: " + endpoint.ID + "."
	}
	return route, nil
}
