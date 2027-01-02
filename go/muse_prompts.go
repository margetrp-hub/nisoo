package main

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

//go:embed muse_prompts_catalog.json.gz
var embeddedMusePromptsGzip []byte

const (
	maxMuseVideoPromptBytes = 16000
	maxMuseImagePromptBytes = 12000
)

type musePromptCounts struct {
	Topics  int `json:"topics"`
	Prompts int `json:"prompts"`
	Videos  int `json:"videos"`
	Images  int `json:"images"`
}

type musePromptTopic struct {
	Slug          string `json:"slug"`
	TitleZh       string `json:"titleZh"`
	TitleEn       string `json:"titleEn"`
	DescriptionZh string `json:"descriptionZh"`
	DescriptionEn string `json:"descriptionEn"`
	Count         int    `json:"count"`
}

type musePromptItem struct {
	Slug                 string   `json:"slug"`
	TopicSlug            string   `json:"topicSlug"`
	Kind                 string   `json:"kind"`
	ModelID              string   `json:"modelId"`
	Ratio                string   `json:"ratio"`
	TitleZh              string   `json:"titleZh"`
	TitleEn              string   `json:"titleEn"`
	TagsZh               []string `json:"tagsZh"`
	TagsEn               []string `json:"tagsEn"`
	PromptZh             string   `json:"promptZh"`
	PromptEn             string   `json:"promptEn"`
	SourceURL            string   `json:"sourceUrl"`
	GalleryURL           string   `json:"galleryUrl"`
	UpdatedAt            string   `json:"updatedAt"`
	HasReferenceAnchor   bool     `json:"hasReferenceAnchor"`
	HasStoryboard        bool     `json:"hasStoryboard"`
	HasAudioDirection    bool     `json:"hasAudioDirection"`
	HasNegativeGuard     bool     `json:"hasNegativeGuard"`
	EstimatedDurationSec int      `json:"estimatedDurationSec"`
}

type musePromptCatalog struct {
	SourceRepo  string            `json:"sourceRepo"`
	SiteURL     string            `json:"siteUrl"`
	License     string            `json:"license"`
	Copyright   string            `json:"copyright"`
	GeneratedAt string            `json:"generatedAt"`
	Counts      musePromptCounts  `json:"counts"`
	Topics      []musePromptTopic `json:"topics"`
	Prompts     []musePromptItem  `json:"prompts"`
}

type musePromptSummary struct {
	Slug                 string   `json:"slug"`
	TopicSlug            string   `json:"topicSlug"`
	Kind                 string   `json:"kind"`
	ModelID              string   `json:"modelId"`
	Ratio                string   `json:"ratio"`
	TitleZh              string   `json:"titleZh"`
	TitleEn              string   `json:"titleEn"`
	TagsZh               []string `json:"tagsZh"`
	TagsEn               []string `json:"tagsEn"`
	PromptPreviewZh      string   `json:"promptPreviewZh"`
	PromptPreviewEn      string   `json:"promptPreviewEn"`
	PromptZhBytes        int      `json:"promptZhBytes"`
	PromptEnBytes        int      `json:"promptEnBytes"`
	SourceURL            string   `json:"sourceUrl"`
	GalleryURL           string   `json:"galleryUrl"`
	UpdatedAt            string   `json:"updatedAt"`
	HasReferenceAnchor   bool     `json:"hasReferenceAnchor"`
	HasStoryboard        bool     `json:"hasStoryboard"`
	HasAudioDirection    bool     `json:"hasAudioDirection"`
	HasNegativeGuard     bool     `json:"hasNegativeGuard"`
	EstimatedDurationSec int      `json:"estimatedDurationSec"`
}

type musePromptCompileRequest struct {
	PersonaID       string `json:"personaId"`
	UserPrompt      string `json:"userPrompt"`
	Lang            string `json:"lang"`
	TargetModel     string `json:"targetModel"`
	AspectRatio     string `json:"aspectRatio"`
	DurationSeconds int    `json:"durationSeconds"`
}

type musePersonaCompileContext struct {
	PersonaID         string
	PersonaName       string
	Identity          string
	OutfitLength      string
	StylePrompt       string
	DailyMotifAnchor  string
	VideoMotionAnchor string
	NSFWLevel         string
}

type musePromptCompileResult struct {
	Slug              string `json:"slug"`
	TitleZh           string `json:"titleZh"`
	TitleEn           string `json:"titleEn"`
	Kind              string `json:"kind"`
	RecommendedModel  string `json:"recommendedModel"`
	TargetModel       string `json:"targetModel"`
	AspectRatio       string `json:"aspectRatio"`
	DurationSeconds   int    `json:"durationSeconds,omitempty"`
	Resolution        string `json:"resolution,omitempty"`
	Prompt            string `json:"prompt"`
	PromptBytes       int    `json:"promptBytes"`
	PromptBudgetBytes int    `json:"promptBudgetBytes"`
	Truncated         bool   `json:"truncated"`
	PersonaID         string `json:"personaId,omitempty"`
	PersonaName       string `json:"personaName,omitempty"`
	HasIdentityAnchor bool   `json:"hasIdentityAnchor"`
	License           string `json:"license"`
	SourceRepo        string `json:"sourceRepo"`
	SourceURL         string `json:"sourceUrl,omitempty"`
}

type musePromptImportSceneRequest struct {
	Name       string   `json:"name"`
	Category   string   `json:"category"`
	PersonaIDs []string `json:"personaIds"`
	Priority   *int     `json:"priority"`
	Overwrite  bool     `json:"overwrite"`
}

var (
	museCatalogOnce    sync.Once
	museCatalogLoaded  musePromptCatalog
	museCatalogBySlug  map[string]musePromptItem
	museCatalogTopicZh map[string]string
	museCatalogLoadErr error

	explicitMuseSlugPattern = regexp.MustCompile(`(?i)(?:\[\s*muse\s*:\s*([a-z0-9][a-z0-9_-]{1,96})\s*\]|(?:^|[\s，。；：:,])(?:muse模板|muse)\s*[:：]\s*([a-z0-9][a-z0-9_-]{1,96}))`)
	museSectionSplitRe      = regexp.MustCompile(`[\r\n]+`)
)

func loadMusePromptCatalog() (musePromptCatalog, error) {
	museCatalogOnce.Do(func() {
		reader, err := gzip.NewReader(bytes.NewReader(embeddedMusePromptsGzip))
		if err != nil {
			museCatalogLoadErr = fmt.Errorf("open embedded muse prompts catalog: %w", err)
			return
		}
		defer reader.Close()
		var cat musePromptCatalog
		if err := json.NewDecoder(reader).Decode(&cat); err != nil {
			museCatalogLoadErr = fmt.Errorf("decode embedded muse prompts catalog: %w", err)
			return
		}
		bySlug := make(map[string]musePromptItem, len(cat.Prompts))
		for _, item := range cat.Prompts {
			slug := strings.ToLower(strings.TrimSpace(item.Slug))
			if slug != "" {
				bySlug[slug] = item
			}
		}
		topicZh := make(map[string]string, len(cat.Topics))
		for _, topic := range cat.Topics {
			if topic.Slug != "" {
				topicZh[topic.Slug] = firstNonEmpty(strings.TrimSpace(topic.TitleZh), topic.TitleEn, topic.Slug)
			}
		}
		museCatalogLoaded = cat
		museCatalogBySlug = bySlug
		museCatalogTopicZh = topicZh
	})
	return museCatalogLoaded, museCatalogLoadErr
}

func lookupMusePromptBySlug(slug string) (musePromptItem, bool) {
	if _, err := loadMusePromptCatalog(); err != nil {
		return musePromptItem{}, false
	}
	item, ok := museCatalogBySlug[strings.ToLower(strings.TrimSpace(slug))]
	return item, ok
}

// parseExplicitMusePromptSlug extracts an explicit [muse:<slug>] or muse:<slug>
// directive from a user media prompt without altering ordinary natural chat.
func parseExplicitMusePromptSlug(raw string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	loc := explicitMuseSlugPattern.FindStringSubmatchIndex(trimmed)
	if len(loc) < 6 {
		return "", trimmed
	}
	slug := ""
	if loc[2] >= 0 && loc[3] > loc[2] {
		slug = strings.ToLower(strings.TrimSpace(trimmed[loc[2]:loc[3]]))
	} else if loc[4] >= 0 && loc[5] > loc[4] {
		slug = strings.ToLower(strings.TrimSpace(trimmed[loc[4]:loc[5]]))
	}
	if slug == "" {
		return "", trimmed
	}
	if _, ok := lookupMusePromptBySlug(slug); !ok {
		return "", trimmed
	}
	rest := strings.TrimSpace(trimmed[:loc[0]] + " " + trimmed[loc[1]:])
	return slug, rest
}

func musePromptBudgetForTarget(kind, targetModel string) int {
	cleanKind := strings.ToLower(strings.TrimSpace(kind))
	if cleanKind == "video" {
		return videoPromptByteLimitForModel(targetModel)
	}
	return imagePromptByteLimitForModel(targetModel)
}

func musePromptPreviewText(raw string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	return truncateRunes(cleaned, maxRunes)
}

func toMusePromptSummary(item musePromptItem) musePromptSummary {
	return musePromptSummary{
		Slug:                 item.Slug,
		TopicSlug:            item.TopicSlug,
		Kind:                 item.Kind,
		ModelID:              item.ModelID,
		Ratio:                item.Ratio,
		TitleZh:              item.TitleZh,
		TitleEn:              item.TitleEn,
		TagsZh:               item.TagsZh,
		TagsEn:               item.TagsEn,
		PromptPreviewZh:      musePromptPreviewText(item.PromptZh, 140),
		PromptPreviewEn:      musePromptPreviewText(item.PromptEn, 160),
		PromptZhBytes:        len([]byte(item.PromptZh)),
		PromptEnBytes:        len([]byte(item.PromptEn)),
		SourceURL:            item.SourceURL,
		GalleryURL:           item.GalleryURL,
		UpdatedAt:            item.UpdatedAt,
		HasReferenceAnchor:   item.HasReferenceAnchor,
		HasStoryboard:        item.HasStoryboard,
		HasAudioDirection:    item.HasAudioDirection,
		HasNegativeGuard:     item.HasNegativeGuard,
		EstimatedDurationSec: item.EstimatedDurationSec,
	}
}

func compileMuseTemplateForPersona(item musePromptItem, persona *musePersonaCompileContext, req musePromptCompileRequest) musePromptCompileResult {
	cat, _ := loadMusePromptCatalog()
	lang := strings.ToLower(strings.TrimSpace(req.Lang))
	if lang != "en" {
		lang = "zh"
	}
	recommendedModel := firstNonEmpty(strings.TrimSpace(item.ModelID), "muse-video")
	if item.Kind == "image" && recommendedModel == "" {
		recommendedModel = "muse-image"
	}
	targetModel := firstNonEmpty(strings.TrimSpace(req.TargetModel), recommendedModel)
	budget := musePromptBudgetForTarget(item.Kind, targetModel)

	aspectRatio := strings.TrimSpace(req.AspectRatio)
	if aspectRatio == "" {
		aspectRatio = firstNonEmpty(strings.TrimSpace(item.Ratio), "9:16")
	}
	duration := req.DurationSeconds
	if item.Kind == "video" {
		if duration <= 0 {
			duration = item.EstimatedDurationSec
			if duration <= 0 {
				duration = 10
			}
		}
		maxDur := videoMaxDurationForModel(targetModel)
		if duration < 4 {
			duration = 4
		} else if duration > maxDur {
			duration = maxDur
		}
	} else {
		duration = 0
	}

	rawTemplate := strings.TrimSpace(item.PromptZh)
	if lang == "en" && strings.TrimSpace(item.PromptEn) != "" {
		rawTemplate = strings.TrimSpace(item.PromptEn)
	} else if rawTemplate == "" {
		rawTemplate = strings.TrimSpace(item.PromptEn)
	}

	headerParts := make([]string, 0, 8)
	hasIdentity := false
	personaID := ""
	personaName := ""
	if persona != nil && (strings.TrimSpace(persona.Identity) != "" || strings.TrimSpace(persona.PersonaID) != "") {
		personaID = strings.TrimSpace(persona.PersonaID)
		personaName = firstNonEmpty(strings.TrimSpace(persona.PersonaName), personaID)
		if strings.TrimSpace(persona.Identity) != "" {
			hasIdentity = true
			headerParts = append(headerParts,
				fmt.Sprintf("【Nisoo 角色身份最高优先级锁定｜%s】严格以当前角色外观库主参考图与下方身份锚点作为唯一人物脸型、五官、发色、发型、年龄感与体态依据；下方 Muse 模板仅复用镜头语言、构图比例、光线氛围、分镜时间轴、声音层与防崩坏约束，严禁照搬模板中原人物五官、陌生发色或冲突设定。\n身份锚点：%s",
					personaName, strings.TrimSpace(persona.Identity)),
			)
		}
		if motif := strings.TrimSpace(persona.DailyMotifAnchor); motif != "" {
			headerParts = append(headerParts, "角色标志视觉元素参考："+motif)
		}
		if item.Kind == "video" && strings.TrimSpace(persona.VideoMotionAnchor) != "" {
			headerParts = append(headerParts, "角色动态锚点："+strings.TrimSpace(persona.VideoMotionAnchor))
		}
		if strings.TrimSpace(persona.StylePrompt) != "" {
			headerParts = append(headerParts, "角色默认视觉风格："+strings.TrimSpace(persona.StylePrompt))
		}
		if strings.TrimSpace(persona.NSFWLevel) != "" {
			headerParts = append(headerParts, compileNSFWVisualInstruction(persona.NSFWLevel))
		}
	}
	if extra := strings.TrimSpace(req.UserPrompt); extra != "" {
		headerParts = append(headerParts, "用户本次补充要求（优先覆盖模板默认项）：\n"+extra)
	}

	specLine := fmt.Sprintf("【Muse 模板规格｜%s】类型=%s；画幅=%s", firstNonEmpty(item.TitleZh, item.TitleEn, item.Slug), item.Kind, aspectRatio)
	if duration > 0 {
		specLine += fmt.Sprintf("；目标时长=%ds", duration)
	}
	headerParts = append(headerParts, specLine)

	header := strings.Join(headerParts, "\n")
	templateSection := "【Muse 导演与分镜模板（MIT / awesome-muse-prompts）】\n" + rawTemplate
	full := header + "\n" + templateSection

	truncated := false
	compiled := full
	if len([]byte(compiled)) > budget {
		truncated = true
		compiled = fitCompiledMusePrompt(header, templateSection, budget)
	}

	resolution := ""
	if item.Kind == "video" {
		resolution = "720p"
	}

	return musePromptCompileResult{
		Slug:              item.Slug,
		TitleZh:           item.TitleZh,
		TitleEn:           item.TitleEn,
		Kind:              item.Kind,
		RecommendedModel:  recommendedModel,
		TargetModel:       targetModel,
		AspectRatio:       aspectRatio,
		DurationSeconds:   duration,
		Resolution:        resolution,
		Prompt:            compiled,
		PromptBytes:       len([]byte(compiled)),
		PromptBudgetBytes: budget,
		Truncated:         truncated,
		PersonaID:         personaID,
		PersonaName:       personaName,
		HasIdentityAnchor: hasIdentity,
		License:           firstNonEmpty(cat.License, "MIT"),
		SourceRepo:        firstNonEmpty(cat.SourceRepo, "https://github.com/museaigen/awesome-muse-prompts"),
		SourceURL:         item.SourceURL,
	}
}

func fitCompiledMusePrompt(header, templateSection string, budget int) string {
	if budget <= 0 {
		return ""
	}
	header = strings.TrimSpace(header)
	templateSection = strings.TrimSpace(templateSection)
	if len([]byte(header))+1+len([]byte(templateSection)) <= budget {
		return header + "\n" + templateSection
	}
	if len([]byte(header)) >= budget-64 {
		return fitPromptToByteBudget(header+"\n"+templateSection, budget)
	}
	remaining := budget - len([]byte(header)) - 1
	// Keep both the opening storyboard/setup and the closing audio/negative guards.
	return header + "\n" + fitPromptToByteBudget(templateSection, remaining)
}

func fitPromptToByteBudget(prompt string, maxBytes int) string {
	prompt = strings.TrimSpace(prompt)
	if maxBytes <= 0 || len([]byte(prompt)) <= maxBytes {
		return prompt
	}
	const separator = "\n"
	tailBytes := min(maxBytes/3, 1800)
	if tailBytes < 200 && maxBytes > 400 {
		tailBytes = 200
	}
	headBytes := maxBytes - tailBytes - len(separator)
	if headBytes < 1 {
		return strings.TrimSpace(utf8Prefix(prompt, maxBytes))
	}
	head := strings.TrimSpace(utf8Prefix(prompt, headBytes))
	tail := strings.TrimSpace(utf8Suffix(prompt, tailBytes))
	if tail == "" {
		return head
	}
	return head + separator + tail
}

func distillMuseSceneFields(item musePromptItem) (scenePrompt, lightingHint, actionHint, cameraHint, moodHint string) {
	source := strings.TrimSpace(item.PromptZh)
	if source == "" {
		source = strings.TrimSpace(item.PromptEn)
	}
	lines := museSectionSplitRe.Split(source, -1)
	cleanedLines := make([]string, 0, len(lines))
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t != "" {
			cleanedLines = append(cleanedLines, t)
		}
	}

	pickByKeywords := func(keywords ...string) string {
		for _, line := range cleanedLines {
			lower := strings.ToLower(line)
			for _, kw := range keywords {
				if strings.Contains(lower, kw) {
					return truncateRunes(line, 180)
				}
			}
		}
		return ""
	}

	lightingHint = pickByKeywords("光线", "灯光", "日光", "逆光", "暖光", "夕阳", "霓虹", "烛光", "lighting", "daylight", "golden hour")
	cameraHint = pickByKeywords("机位", "镜头", "构图", "视角", "手持", "特写", "竖屏", "横屏", "camera", "close-up", "handheld", "pov")
	actionHint = pickByKeywords("0–", "0-", "0—", "0.00", "00.00", "动作", "分镜", "第一段", "shot 1", "眨眼", "微笑", "回头")
	moodHint = firstNonEmpty(strings.Join(item.TagsZh[:min(len(item.TagsZh), 3)], " · "), "自然写实")

	if cameraHint == "" {
		cameraHint = fmt.Sprintf("Muse %s 模板参考构图（%s），真实手持摄影透视", item.Kind, firstNonEmpty(item.Ratio, "9:16"))
	}
	if lightingHint == "" {
		lightingHint = "与环境共享自然色温与真实漫射光，禁止独立面部补光与塑料磨皮"
	}
	if actionHint == "" {
		actionHint = "单镜头连贯完成自然微动作与眼神交流，发丝与衣褶遵循重力惯性"
	}

	summary := musePromptPreviewText(source, 340)
	scenePrompt = fmt.Sprintf("【Muse %s 模板·%s】仅复用环境氛围、镜头节奏与光影结构（严格保留当前角色外观库身份）：%s",
		item.Ratio, firstNonEmpty(item.TitleZh, item.TitleEn, item.Slug), summary)
	return scenePrompt, lightingHint, actionHint, cameraHint, moodHint
}

func buildVisualSceneFromMusePrompt(item musePromptItem, req musePromptImportSceneRequest) visualScenePayload {
	_, _ = loadMusePromptCatalog()
	scenePrompt, lightingHint, actionHint, cameraHint, moodHint := distillMuseSceneFields(item)
	id := "scene-muse-" + item.Slug
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Muse · " + firstNonEmpty(item.TitleZh, item.TitleEn, item.Slug)
	}
	category := strings.ToLower(strings.TrimSpace(req.Category))
	if category == "" {
		category = "solo"
	}
	priority := 88
	if req.Priority != nil {
		priority = *req.Priority
	}
	tags := []string{"Muse"}
	if item.Kind == "video" {
		tags = append(tags, "MuseVideo")
	} else {
		tags = append(tags, "MuseImage")
	}
	if item.Ratio != "" {
		tags = append(tags, item.Ratio)
	}
	if topicLabel := museCatalogTopicZh[item.TopicSlug]; topicLabel != "" {
		tags = append(tags, topicLabel)
	}
	for _, tag := range item.TagsZh {
		tag = strings.TrimSpace(tag)
		if tag != "" && !slices.Contains(tags, tag) && len(tags) < 12 {
			tags = append(tags, tag)
		}
	}
	personaIDs := append([]string(nil), req.PersonaIDs...)
	enabledVal := true
	return visualScenePayload{
		ID:           &id,
		Name:         &name,
		Category:     &category,
		ScenePrompt:  &scenePrompt,
		LightingHint: &lightingHint,
		ActionHint:   &actionHint,
		CameraHint:   &cameraHint,
		MoodHint:     &moodHint,
		Tags:         &tags,
		PersonaIDs:   &personaIDs,
		Enabled:      &enabledVal,
		Priority:     &priority,
	}
}

func (a *AgentRuntime) resolveMusePersonaCompileContext(personaID string) *musePersonaCompileContext {
	if a == nil || a.configStore == nil {
		return nil
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
			pid = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}
	if pid == "" {
		return nil
	}
	ctx := &musePersonaCompileContext{PersonaID: pid}
	if p, found, err := a.configStore.persona("default", pid); err == nil && found {
		ctx.PersonaName = strings.TrimSpace(p.Name)
		ctx.Identity = normalizeBuiltinVisualIdentity(a.configStore.appearanceLibraryVisualDescription(pid, p.VisualDescription))
	} else {
		ctx.Identity = normalizeBuiltinVisualIdentity(a.configStore.appearanceLibraryVisualDescription(pid, ""))
	}
	ctx.OutfitLength = a.configStore.appearanceLibraryOutfitLength(pid)
	if profile, err := a.configStore.personaRuntimeProfile(pid); err == nil {
		ctx.StylePrompt = strings.TrimSpace(profile.VisualPromptOverride)
	}
	_, ctx.DailyMotifAnchor, ctx.VideoMotionAnchor = personaAppearanceAnchorsResolved(a.configStore, pid)
	if boundary, err := a.configStore.contentBoundaryPolicy(); err == nil {
		ctx.NSFWLevel = effectiveNSFWLevel(boundary, "webchat", "private", "")
	}
	return ctx
}

func (a *AgentRuntime) handleMusePromptsRequest(w http.ResponseWriter, r *http.Request, path string) error {
	catalog, err := loadMusePromptCatalog()
	if err != nil {
		return err
	}
	if path == "/api/v1/muse-prompts" {
		if r.Method != http.MethodGet {
			return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
		}
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		topic := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("topic")))
		kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
		ratio := strings.TrimSpace(r.URL.Query().Get("ratio"))
		limit := 60
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			if parsed, convErr := strconv.Atoi(rawLimit); convErr == nil && parsed > 0 {
				limit = min(parsed, 200)
			}
		}
		offset := 0
		if rawOffset := strings.TrimSpace(r.URL.Query().Get("offset")); rawOffset != "" {
			if parsed, convErr := strconv.Atoi(rawOffset); convErr == nil && parsed >= 0 {
				offset = parsed
			}
		}

		matched := make([]musePromptSummary, 0, len(catalog.Prompts))
		for _, item := range catalog.Prompts {
			if topic != "" {
				if topic == "uncategorized" {
					if item.TopicSlug != "" {
						continue
					}
				} else if !strings.EqualFold(item.TopicSlug, topic) {
					continue
				}
			}
			if kind != "" && !strings.EqualFold(item.Kind, kind) {
				continue
			}
			if ratio != "" && !strings.EqualFold(item.Ratio, ratio) {
				continue
			}
			if q != "" {
				hay := strings.ToLower(strings.Join([]string{
					item.Slug, item.TitleZh, item.TitleEn, item.TopicSlug,
					strings.Join(item.TagsZh, " "), strings.Join(item.TagsEn, " "),
					item.PromptZh, item.PromptEn,
				}, "\n"))
				if !strings.Contains(hay, q) {
					continue
				}
			}
			matched = append(matched, toMusePromptSummary(item))
		}
		total := len(matched)
		if offset > total {
			offset = total
		}
		end := min(offset+limit, total)
		writeJSON(w, http.StatusOK, map[string]any{
			"data": map[string]any{
				"items":       matched[offset:end],
				"total":       total,
				"offset":      offset,
				"limit":       limit,
				"hasMore":     end < total,
				"topics":      catalog.Topics,
				"counts":      catalog.Counts,
				"license":     catalog.License,
				"copyright":   catalog.Copyright,
				"sourceRepo":  catalog.SourceRepo,
				"generatedAt": catalog.GeneratedAt,
			},
		})
		return nil
	}

	rest := strings.TrimPrefix(path, "/api/v1/muse-prompts/")
	if strings.HasSuffix(rest, "/compile") {
		if r.Method != http.MethodPost {
			return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
		}
		slug, slugErr := parseCorePathID(strings.TrimSuffix(rest, "/compile"))
		if slugErr != nil {
			return slugErr
		}
		item, ok := lookupMusePromptBySlug(slug)
		if !ok {
			return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "muse prompt not found"}
		}
		var req musePromptCompileRequest
		if r.Body != nil {
			if decErr := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); decErr != nil && !errors.Is(decErr, http.ErrBodyReadAfterClose) && decErr.Error() != "EOF" {
				return coreInvalid("invalid compile payload")
			}
		}
		var personaCtx *musePersonaCompileContext
		if strings.TrimSpace(req.PersonaID) != "none" {
			personaCtx = a.resolveMusePersonaCompileContext(req.PersonaID)
		}
		compiled := compileMuseTemplateForPersona(item, personaCtx, req)
		writeJSON(w, http.StatusOK, map[string]any{"data": compiled})
		return nil
	}

	if strings.HasSuffix(rest, "/import-scene") {
		if r.Method != http.MethodPost {
			return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
		}
		slug, slugErr := parseCorePathID(strings.TrimSuffix(rest, "/import-scene"))
		if slugErr != nil {
			return slugErr
		}
		item, ok := lookupMusePromptBySlug(slug)
		if !ok {
			return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "muse prompt not found"}
		}
		namespace, nsErr := normalizeCoreNamespace(r.URL.Query().Get("namespace"))
		if nsErr != nil {
			return nsErr
		}
		var req musePromptImportSceneRequest
		if r.Body != nil {
			if decErr := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); decErr != nil && decErr.Error() != "EOF" {
				return coreInvalid("invalid import scene payload")
			}
		}
		payload := buildVisualSceneFromMusePrompt(item, req)
		sceneID := *payload.ID
		if existing, found, findErr := a.configStore.visualSceneByID(namespace, sceneID); findErr != nil {
			return findErr
		} else if found {
			if !req.Overwrite {
				writeJSON(w, http.StatusOK, map[string]any{"data": existing, "alreadyImported": true})
				return nil
			}
			updated, _, updErr := a.configStore.updateVisualScene(namespace, sceneID, payload)
			if updErr != nil {
				return updErr
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": updated, "updated": true})
			return nil
		}
		created, createErr := a.configStore.createVisualScene(namespace, payload)
		if createErr != nil {
			return createErr
		}
		writeJSON(w, http.StatusCreated, map[string]any{"data": created})
		return nil
	}

	if r.Method != http.MethodGet {
		return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
	}
	slug, slugErr := parseCorePathID(rest)
	if slugErr != nil {
		return slugErr
	}
	item, ok := lookupMusePromptBySlug(slug)
	if !ok {
		return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "muse prompt not found"}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"item":       item,
			"license":    catalog.License,
			"copyright":  catalog.Copyright,
			"sourceRepo": catalog.SourceRepo,
		},
	})
	return nil
}
