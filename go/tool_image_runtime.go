// Nisoo Core — Author: ohlao

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"
	"unicode/utf8"
)

const maxImageProviderResponseBytes = ((maxImageBytes + 2) / 3 * 4) + 1024*1024

func isGPTImageModel(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "gpt-image-")
}

func decodeReferenceImageDataURI(reference string) ([]byte, string, string, error) {
	// Appearance references and downloaded inbound attachments are already
	// local data URIs. Never turn an invalid reference into a text-only request.
	header, encoded, ok := strings.Cut(strings.TrimSpace(reference), ",")
	if !ok || !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
		return nil, "", "", errors.New("GPT Image edit requires a base64 image reference")
	}
	if len(encoded) > base64.StdEncoding.EncodedLen(maxImageBytes) {
		return nil, "", "", errors.New("GPT Image reference exceeds the image size limit")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data) > maxImageBytes {
		return nil, "", "", errors.New("GPT Image reference data is invalid")
	}
	extension, mimeType := imageFormat(data)
	if (mimeType != "image/png" && mimeType != "image/jpeg" && mimeType != "image/webp") || header != "data:"+mimeType+";base64" {
		return nil, "", "", errors.New("GPT Image reference must contain matching PNG, JPEG or WebP data")
	}
	return data, extension, mimeType, nil
}

func (a *AgentRuntime) postGPTImageEdit(ctx context.Context, endpoint, key, model, prompt, reference string, target any) error {
	return a.postGPTImageEditMulti(ctx, endpoint, key, model, prompt, []string{reference}, target)
}

func (a *AgentRuntime) postGPTImageEditMulti(ctx context.Context, endpoint, key, model, prompt string, references []string, target any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(references) == 0 {
		return errors.New("GPT Image edit requires at least one image reference")
	}
	type refPart struct {
		data      []byte
		extension string
		mimeType  string
	}
	parts := make([]refPart, 0, len(references))
	for _, ref := range references {
		data, extension, mimeType, err := decodeReferenceImageDataURI(ref)
		if err != nil {
			return err
		}
		parts = append(parts, refPart{data: data, extension: extension, mimeType: mimeType})
	}
	multiMode := len(parts) >= 2
	pipeReader, pipeWriter := io.Pipe()
	defer pipeReader.Close()
	tmpWriter := multipart.NewWriter(pipeWriter)
	contentType := tmpWriter.FormDataContentType()
	go func() {
		defer pipeWriter.Close()
		defer func() {
			for i := range parts {
				parts[i].data = nil
			}
		}()
		for _, field := range [][2]string{{"model", model}, {"prompt", prompt}, {"n", "1"}} {
			if writeErr := tmpWriter.WriteField(field[0], field[1]); writeErr != nil {
				_ = pipeWriter.CloseWithError(writeErr)
				return
			}
		}
		for idx, item := range parts {
			partHeader := make(textproto.MIMEHeader)
			fieldName := "image"
			fileName := "reference" + item.extension
			if multiMode {
				fieldName = "image[]"
				fileName = fmt.Sprintf("reference_%d%s", idx+1, item.extension)
			}
			partHeader.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, fileName))
			partHeader.Set("Content-Type", item.mimeType)
			part, partErr := tmpWriter.CreatePart(partHeader)
			if partErr != nil {
				_ = pipeWriter.CloseWithError(partErr)
				return
			}
			if _, partErr = part.Write(item.data); partErr != nil {
				_ = pipeWriter.CloseWithError(partErr)
				return
			}
		}
		if closeErr := tmpWriter.Close(); closeErr != nil {
			_ = pipeWriter.CloseWithError(closeErr)
		}
	}()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, pipeReader)
	if err != nil {
		_ = pipeReader.Close()
		return err
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Accept", "application/json")
	// GPT Image returns base64 in JSON by default. Accommodate one image up to
	// the existing decoded limit, plus bounded response metadata.
	return a.doProviderRequest(request, target, maxImageProviderResponseBytes)
}

func (a *AgentRuntime) generateImage(ctx context.Context, prompt string, grok bool) (toolResult, error) {
	return a.generateImageForPersona(ctx, prompt, grok, "")
}

func (a *AgentRuntime) generateImageForPersona(ctx context.Context, prompt string, grok bool, personaID string) (toolResult, error) {
	reference := ""
	if nativeSelfImageRequestPattern.MatchString(prompt) {
		snapshot, err := a.resolveVisualAppearance(ctx, runRecord{PersonaID: personaID}, prompt, "image")
		if err != nil {
			return toolResult{}, err
		}
		reference = snapshot.Reference
		if reference != "" {
			grok = true
		}
	}
	result, err := a.generateImageOnce(ctx, prompt, grok, reference)
	if err == nil || !grok || ctx.Err() != nil || reference != "" || !imageProviderRejectedWithoutExecution(err) {
		return result, err
	}
	fallback, fallbackErr := a.generateImageOnce(ctx, prompt, false, "")
	if fallbackErr == nil {
		return fallback, nil
	}
	return toolResult{}, fmt.Errorf("Grok image generation failed: %w; image fallback failed: %v", err, fallbackErr)
}

func (a *AgentRuntime) nonAdminPersonaOnlyImageEnabled() bool {
	if a == nil || a.configStore == nil {
		return false
	}
	var imgPolicy struct {
		NonAdminPersonaOnly bool `json:"nonAdminPersonaOnly"`
	}
	if a.integrationConfig(context.Background(), "image_policy", &imgPolicy) == nil && imgPolicy.NonAdminPersonaOnly {
		return true
	}
	var mediaPolicy struct {
		NonAdminPersonaOnly bool `json:"nonAdminPersonaOnly"`
	}
	if a.integrationConfig(context.Background(), "media_policy", &mediaPolicy) == nil && mediaPolicy.NonAdminPersonaOnly {
		return true
	}
	return false
}

func (a *AgentRuntime) isPersonaRelatedImageRequest(run runRecord, message, prompt string) bool {
	cleanMsg := strings.TrimSpace(stripMobileHistoryPrefix(message))
	cleanPrompt := strings.TrimSpace(prompt)
	var store *coreConfigStore
	if a != nil {
		store = a.configStore
	}
	if personaVisualImageRequestWithStore(store, run, cleanMsg) || personaVisualImageRequestWithStore(store, run, cleanPrompt) {
		return true
	}
	if nativeColloquialPhotoRequestPattern.MatchString(cleanMsg) ||
		((groupPhotoRequestMatch(cleanMsg) || groupPhotoRequestMatch(cleanPrompt)) &&
			(store == nil || strings.TrimSpace(run.PersonaID) == "" || len(detectAuthorizedEnsembleTargets(store, run.PersonaID, cleanMsg+" "+cleanPrompt)) > 0)) {
		return true
	}
	combined := strings.ToLower(strings.TrimSpace(cleanMsg + " " + cleanPrompt))
	if pid := strings.ToLower(strings.TrimSpace(run.PersonaID)); pid != "" && pid != "default" && strings.Contains(combined, pid) {
		return true
	}
	if store != nil && strings.TrimSpace(run.PersonaID) != "" {
		if p, found, err := store.persona("default", strings.TrimSpace(run.PersonaID)); err == nil && found {
			if pname := strings.ToLower(strings.TrimSpace(p.Name)); pname != "" && strings.Contains(combined, pname) {
				return true
			}
		}
	}
	for _, kw := range []string{
		"自拍", "穿搭照", "生活照", "全身照", "半身照",
		"写真", "看看你", "拍张你", "画个你",
		"画一下你", "你自己", "你本人",
	} {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	for _, spec := range effectiveCompanionPeerSpecsWithStore(store) {
		matchedKW := false
		for _, kw := range spec.keywords {
			if kw != "" && strings.Contains(combined, kw) {
				matchedKW = true
				break
			}
		}
		if !matchedKW {
			continue
		}
		if store != nil && strings.TrimSpace(run.PersonaID) != "" &&
			!strings.EqualFold(spec.id, run.PersonaID) &&
			!store.canPersonasInteractAsPeers("default", run.PersonaID, spec.id) {
			continue
		}
		return true
	}
	return false
}

func (a *AgentRuntime) nonAdminImageBlocked(run runRecord, message, prompt string) bool {
	if run.IsAdmin {
		return false
	}
	if !a.nonAdminPersonaOnlyImageEnabled() {
		return false
	}
	return !a.isPersonaRelatedImageRequest(run, message, prompt)
}

func (a *AgentRuntime) isPersonaRelatedVideoRequest(run runRecord, message, prompt string) bool {
	cleanMsg := strings.TrimSpace(stripMobileHistoryPrefix(message))
	cleanPrompt := strings.TrimSpace(prompt)
	var store *coreConfigStore
	if a != nil {
		store = a.configStore
	}
	if personaVisualVideoRequestWithStore(store, run, cleanMsg) || personaVisualVideoRequestWithStore(store, run, cleanPrompt) {
		return true
	}
	if a.isPersonaRelatedImageRequest(run, cleanMsg, cleanPrompt) {
		return true
	}
	combined := strings.ToLower(strings.TrimSpace(cleanMsg + " " + cleanPrompt))
	for _, kw := range []string{
		"自拍视频", "生活视频", "穿搭视频", "跳舞视频", "女团视频", "团舞",
		"偷拍", "抓拍", "看看你动", "拍段你", "录段你",
	} {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

func (a *AgentRuntime) nonAdminVideoBlocked(run runRecord, message, prompt string) bool {
	if run.IsAdmin {
		return false
	}
	if !a.nonAdminPersonaOnlyImageEnabled() {
		return false
	}
	return !a.isPersonaRelatedVideoRequest(run, message, prompt)
}

func (a *AgentRuntime) generateImageForRun(ctx context.Context, run runRecord, prompt string, grok bool) (toolResult, error) {
	var policy struct {
		Enabled bool `json:"enabled"`
	}
	if err := a.integrationConfig(ctx, "image_policy", &policy); err != nil || !policy.Enabled {
		return toolResult{}, errors.New("image generation is disabled")
	}
	prompt, err := a.effectiveMediaTaskPrompt(ctx, run, prompt)
	if err != nil {
		return toolResult{}, err
	}
	initial, err := a.prepareVisualGeneration(ctx, run, prompt, "image", 0)
	if err != nil {
		return toolResult{}, err
	}
	// Provider options come from the request, never the appearance or style text.
	aspectRatio := imageAspectRatioForPrompt(initial.UserPrompt)
	if aspectRatio == "" && len(initial.EnsembleMembers) >= 2 {
		aspectRatio = firstNonEmpty(strings.TrimSpace(initial.Variables["aspectRatio"]), "16:9")
	}
	ctx = context.WithValue(ctx, imageRequestAspectRatioKey{}, aspectRatio)
	result, err := a.executeMediaQuality(ctx, run, mediaQualityRequest{
		MediaType: "image", Prompt: initial.UserPrompt, Reference: initial.Reference, OperationID: initial.OperationID,
		EnsembleMembers: initial.EnsembleMembers,
	}, func(attemptContext context.Context, attempt int, correction string) (toolResult, error) {
		if err := a.validateVisualGeneration(attemptContext, run, initial); err != nil {
			return toolResult{}, err
		}
		plan := initial
		if attempt != 0 {
			var prepareErr error
			plan, prepareErr = a.prepareVisualGeneration(attemptContext, run, prompt, "image", attempt)
			if prepareErr != nil {
				return toolResult{}, prepareErr
			}
		}
		promptBudget := a.primaryImagePromptBudget(attemptContext, grok || plan.Reference != "")
		compiled, compileErr := compileVisualGenerationPromptForBudget(plan, correction, promptBudget)
		if compileErr != nil {
			return toolResult{}, compileErr
		}
		if validateErr := a.validateVisualGeneration(attemptContext, run, plan); validateErr != nil {
			return toolResult{}, validateErr
		}
		if plan.Reference != "" {
			guardedContext := context.WithValue(attemptContext, visualGenerationGuardKey{}, func() error { return a.validateVisualGeneration(attemptContext, run, plan) })
			return a.generateImageOnceWithRefs(guardedContext, compiled, true, plan.Reference, plan.EnsembleReferences)
		}
		return a.generateImageForPersona(attemptContext, compiled, grok, run.PersonaID)
	})
	if err != nil {
		return result, err
	}
	if err = a.validateVisualGeneration(ctx, run, initial); err != nil {
		return toolResult{}, err
	}
	text := result.UserMessage
	if run.PersonaID != "" && (strings.Contains(text, "这次没能完成画面检查") || strings.Contains(text, "质量核验仍未通过")) {
		// 仅是内部视觉复检提示，交由角色自然完成配文接管。
		text = ""
	}
	if strings.TrimSpace(text) == "" && initial.SubjectPersonaID != "" {
		text = peerCandidCompletionText(run.PersonaID, initial.SubjectName, initial.UserPrompt)
	}
	if result.QualityPassed && initial.Reference != "" && len(initial.EnsembleMembers) < 2 && len(result.Attachments) > 0 {
		curatePID := firstNonEmpty(strings.TrimSpace(initial.SubjectPersonaID), strings.TrimSpace(run.PersonaID))
		a.autoCurateGeneratedPresetPhoto(curatePID, initial.UserPrompt, result.Attachments[0], text)
	}
	if len(result.Attachments) > 0 {
		anchorPID := firstNonEmpty(strings.TrimSpace(initial.SubjectPersonaID), strings.TrimSpace(initial.PersonaID), strings.TrimSpace(run.PersonaID))
		scene := strings.TrimSpace(initial.Variables["scene"])
		if scene == "" {
			scene = "日常实时随拍"
		}
		outfit := strings.TrimSpace(initial.Variables["outfit"])
		a.recordRecentPhotoAnchor(run, recentPhotoAnchor{
			PersonaID:   anchorPID,
			StorageName: result.Attachments[0].Name,
			Scene:       scene,
			Outfit:      outfit,
			Caption:     text,
			IsCos:       userExplicitlyRequestsCosLook(initial.UserPrompt),
			SentAt:      time.Now().UTC(),
		})
	}
	return toolResult{Content: result.Content, UserMessage: text, Attachments: result.Attachments, QualityPassed: result.QualityPassed}, nil
}

func peerCandidCompletionText(photographerPersonaID, subjectName, prompt string) string {
	subject := firstNonEmpty(strings.TrimSpace(subjectName), "她")
	sneak := strings.Contains(prompt, "偷拍") || strings.Contains(prompt, "抓拍") || strings.Contains(prompt, "暗拍")
	switch strings.ToLower(strings.TrimSpace(photographerPersonaID)) {
	case "doubao", "doubao-ai":
		if sneak {
			return fmt.Sprintf("嘘——趁%s不注意悄悄给你按了一张，可别跟她说是我拍的哦~", subject)
		}
		return fmt.Sprintf("来咯！顺手帮你拍到%s这一张，光线还挺自然的吧~", subject)
	case "xiaoman":
		if sneak {
			return fmt.Sprintf("嘘——趁%s低头看手机赶紧偷偷咔嚓了一张，别出卖我啊。", subject)
		}
		return fmt.Sprintf("刚顺手帮你抓拍到%s这一张，状态挺自然的。", subject)
	case "dafeiyu":
		if sneak {
			return fmt.Sprintf("哇差点被%s发现……吓死本鱼了，这张先发你瞅一眼！", subject)
		}
		return fmt.Sprintf("诺，刚帮你在旁边拍到的%s~", subject)
	case "hajimi":
		if sneak {
			return fmt.Sprintf("哼，本小姐轻手轻脚偷瞄咔嚓到%s啦，快夸我！", subject)
		}
		return fmt.Sprintf("给你拍到%s啦~", subject)
	case "cmei":
		if sneak {
			return fmt.Sprintf("顺手替你抓了一张%s的侧拍，先放这儿。", subject)
		}
		return fmt.Sprintf("帮你拍到的%s。", subject)
	case "gmei":
		if sneak {
			return fmt.Sprintf("顺便帮你抓拍了%s一张，别让小家伙知道。", subject)
		}
		return fmt.Sprintf("给，刚拍到的%s。", subject)
	default:
		if sneak {
			return fmt.Sprintf("嘘，悄悄帮你拍到%s这一张啦，快看看~", subject)
		}
		return fmt.Sprintf("刚帮你拍到%s啦，先给你瞅瞅~", subject)
	}
}

type visualGenerationGuardKey struct{}
type imageRequestAspectRatioKey struct{}

func personaImagePrompt(prompt string, persona *nativeActivePersona) string {
	now := time.Now()
	return personaImagePromptAt(
		prompt, persona, now, defaultImageVisualDirectorPolicy(),
		nextSelfieVariationSeed(prompt, personaID(persona), now),
	)
}

func personaID(persona *nativeActivePersona) string {
	if persona == nil {
		return ""
	}
	return persona.ID
}

func personaImagePromptAt(
	prompt string,
	persona *nativeActivePersona,
	now time.Time,
	policy imageVisualDirectorPolicy,
	variationSeed uint64,
) string {
	prompt = strings.TrimSpace(prompt)
	if persona == nil || !nativeSelfImageRequestPattern.MatchString(prompt) {
		return prompt
	}
	stylizedKind, stylizedInstruction := detectExplicitNonPhotorealStyle(prompt)
	isStylized := stylizedKind != ""
	framing := "静态照片采用普通手机原生相机构图；"
	if isStylized {
		framing = "画面构图自然舒展；"
	}
	if ratio := imageAspectRatioForPrompt(prompt); ratio != "" {
		if isStylized {
			framing = "画面采用" + ratio + "比例；"
		} else {
			framing = "静态照片采用手机原生相机的" + ratio + "比例；"
		}
	}
	visualDesc := strings.TrimSpace(persona.VisualDescription)
	if isStylized {
		visualDesc = sanitizePhotorealIdentityForStylized(visualDesc)
	}
	var parts []string
	if isStylized {
		parts = []string{
			stylizedInstruction,
			"固定人物辨识特征（参考图与下列特征仅保留发色、发型、瞳色、气质与招牌饰品，完整转绘为用户指定的非写实画风）：" + visualDesc,
			"用户这次的画面要求：" + prompt,
			framing + "严禁回退为三次元真人照片或普通手机实拍质感。",
		}
	} else {
		parts = []string{
			"生成同一位成年女性角色本人的现实世界生活照，保持脸型、五官、发型、发色、年龄、体态和整体气质稳定；这是同一个人，不是换脸。照片像她本人或朋友用手机随手拍到的瞬间，不是为了展示商品而摆拍。",
			"固定人物外观：" + visualDesc,
			visualReferenceVariationInstruction(persona.ID),
			"用户这次的场景要求：" + prompt,
			framing + "保持普通手机视角和合理拍摄距离，允许轻微歪斜、自然留白或不完美裁切，不生成海报、壁纸或宣传图。",
			"场景必须符合现实：季节、天气、时间、地点、光线、衣着和物体相互匹配；炎热夏天穿透气的短袖或轻薄裙装，寒冷天气才穿厚外套。动作、手脚、镜面反射和透视符合真实物理。构图允许轻微歪斜、人物偏一侧、裁切不完美、自然抓拍和一点点运动感，不要每次正面居中看镜头。",
		}
	}
	shortOutfit := personaPrefersShortOutfit(prompt, persona)
	if shortOutfit {
		parts = append(parts, shortOutfitInstruction())
	}
	if instruction := longOutfitInstruction(prompt, persona); instruction != "" {
		parts = append(parts, instruction)
	}
	if override := strings.TrimSpace(persona.VisualPromptOverride); override != "" {
		parts = append(parts, "当前角色视觉覆盖："+override)
	}
	if referencePrompt := strings.TrimSpace(persona.VisualReferencePrompt); referencePrompt != "" {
		parts = append(parts, "已整理的角色参考资料（只用于稳定外观，不照抄场景）："+referencePrompt)
	}
	if variation := visualDirectorPrompt(prompt, now, variationSeed, policy, shortOutfit, persona.OutfitLength); variation != "" {
		parts = append(parts, variation)
	}
	normalized := strings.ToLower(prompt)
	switch {
	case strings.Contains(normalized, "全身") || strings.Contains(normalized, "穿搭"):
		parts = append(parts, "构图以自然站姿或生活动作展示完整穿搭，四肢完整，不要夸张模特姿势。")
	case strings.Contains(normalized, "头像") || strings.Contains(normalized, "证件照"):
		parts = append(parts, "构图以肩部以上为主，眼神自然，背景干净，但不要做成严肃商务照。")
	case strings.Contains(normalized, "睡前") || strings.Contains(normalized, "居家") || strings.Contains(normalized, "夜晚"):
		parts = append(parts, "使用温暖居家光线和放松神态，画面有生活感，不要影棚布光。")
	case strings.Contains(normalized, "开心") || strings.Contains(normalized, "笑") || strings.Contains(normalized, "可爱"):
		parts = append(parts, "表情明亮俏皮，笑容自然克制，不做幼态夸张表情。")
	default:
		parts = append(parts, "按本次选定的拍摄方式采用自然手机构图；不预设为前置自拍，避免商业人像和冷峻时尚大片。")
	}
	if !isStylized {
		parts = append(parts,
			"必须是现实摄影中的自然人形象；整体可爱、灵动、亲近，但明确成年，不幼态化。保留真实皮肤纹理、细小发丝、轻微表情不对称和普通手机镜头的自然质感。",
		)
	}
	explicitStyleOverride := isStylized || videoHasAny(normalized, "二次元", "动漫", "q版", "chibi", "3d", "卡通", "棚拍", "影棚", "写真大片", "商业大片")
	if !explicitStyleOverride {
		parts = append(parts, "避免棚拍背景、过度磨皮塑料皮肤，不要动画、二次元、3D 渲染、玩偶或文字水印。")
	}
	return strings.Join(parts, "\n")
}

func (a *AgentRuntime) personaImagePrompt(ctx context.Context, prompt string, persona *nativeActivePersona) string {
	now := time.Now()
	compiled := personaImagePromptAt(
		prompt, persona, now, a.imageVisualDirectorPolicy(ctx),
		nextSelfieVariationSeed(prompt, personaID(persona), now),
	)
	if tc, ok := directorTurnFromContext(ctx); ok {
		if hint := formatSceneVisualContinuityPrompt(tc.State, prompt); hint != "" && !strings.Contains(compiled, "【会话场景连续性锚点】") {
			compiled = compiled + "\n" + hint
		}
	}
	return compiled
}

func (a *AgentRuntime) personaImagePromptForRun(ctx context.Context, run runRecord, prompt string) string {
	persona := a.personaForRun(run, prompt)
	if persona == nil {
		return prompt
	}
	return a.personaImagePrompt(ctx, prompt, persona)
}

func (a *AgentRuntime) personaForRun(run runRecord, prompt string) *nativeActivePersona {
	if a == nil || a.configStore == nil || strings.TrimSpace(run.PersonaID) == "" {
		return nil
	}
	config, err := a.configStore.runtimeConfig()
	if err != nil {
		return nil
	}
	personaID := strings.TrimSpace(run.PersonaID)
	persona, _, err := a.configStore.personaAndWorldbook(config, &personaID, prompt)
	if err != nil || persona == nil {
		return nil
	}
	profile, _ := a.configStore.effectivePersonaRuntimeProfile(persona.ID, run.AgentInstanceID)
	return &nativeActivePersona{
		OutfitLength: a.configStore.appearanceLibraryOutfitLength(persona.ID),
		ID:           persona.ID, Namespace: persona.Namespace, Name: persona.Name,
		Description: persona.Description, VisualDescription: a.configStore.appearanceLibraryVisualDescription(persona.ID, persona.VisualDescription),
		VisualPromptOverride:  profile.VisualPromptOverride,
		VisualReferencePrompt: a.configStore.appearanceLibraryPrompt(persona.ID),
		CharacterVersion:      persona.CharacterVersion,
	}
}

func (a *AgentRuntime) personaAvatarDataURI(ctx context.Context, personaID, prompt string, selfOnly bool) string {
	prompt = strings.TrimSpace(prompt)
	if a == nil || a.configStore == nil || prompt == "" ||
		(selfOnly && !nativeSelfImageRequestPattern.MatchString(prompt)) {
		return ""
	}
	config, err := a.configStore.runtimeConfig()
	if err != nil {
		return ""
	}
	resolvedPersonaID := config.ActivePersonaID
	if value := strings.TrimSpace(personaID); value != "" {
		resolvedPersonaID = &value
	}
	persona, _, err := a.configStore.personaAndWorldbook(config, resolvedPersonaID, prompt)
	if err != nil || persona == nil {
		return ""
	}
	if reference, referenceErr := a.configStore.appearanceLibraryPrimaryDataURI(persona.ID); referenceErr == nil {
		if strings.TrimSpace(reference) != "" {
			return reference
		}
		if a.configStore.personaHasAppearanceLibrary(persona.ID) {
			return ""
		}
	} else {
		return ""
	}
	return strings.TrimSpace(a.configStore.personaAvatarDataURI(persona.ID))
}

func isGPTMultiRefUnsupportedError(err error) bool {
	var response *providerHTTPError
	if !errors.As(err, &response) {
		return false
	}
	if strings.Contains(strings.ToUpper(response.Message), "GPT_IMAGE_UPSTREAM_EMPTY_RESPONSE") {
		return false
	}
	switch response.StatusCode {
	case http.StatusBadRequest, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return true
	default:
		return false
	}
}

func (a *AgentRuntime) generateImageOnce(ctx context.Context, prompt string, grok bool, reference string) (toolResult, error) {
	return a.generateImageOnceWithRefs(ctx, prompt, grok, reference, nil)
}

func (a *AgentRuntime) generateImageOnceWithRefs(ctx context.Context, prompt string, grok bool, reference string, ensembleRefs []string) (toolResult, error) {
	if prompt == "" {
		return toolResult{}, errors.New("image prompt is required")
	}
	if tc, ok := directorTurnFromContext(ctx); ok && (tc.SuppressImage || tc.State.ImageMode == "paused") {
		return toolResult{}, errors.New("当前会话已通过导演指令暂停出图（发送 [恢复出图] 可重新开启）")
	}
	var imagePolicy struct {
		Enabled bool   `json:"enabled"`
		Model   string `json:"model"`
	}
	if err := a.integrationConfig(ctx, "image_policy", &imagePolicy); err != nil || !imagePolicy.Enabled {
		return toolResult{}, errors.New("image generation is disabled")
	}
	type imageTarget struct {
		connectionID string
		apiBase      string
		model        string
		key          string
		provider     string
		protocol     string
		timeout      time.Duration
	}
	targets := make([]imageTarget, 0, 4)
	if grok {
		policy, err := a.loadMediaPolicy(ctx)
		if err != nil || !policy.Enabled {
			return toolResult{}, errors.New("Grok image generation is disabled")
		}
		if strings.TrimSpace(policy.ImageEditModel) == "" {
			policy.ImageEditModel = "grok-imagine-image"
		}
		candidates, err := a.mediaProviderCandidates(ctx, policy.MediaConnectionIDs, "image_generation")
		if err != nil {
			return toolResult{}, err
		}
		for _, candidate := range candidates {
			isComfy := isComfyUITarget(candidate.Connection.Provider, candidate.Connection.Protocol)
			if strings.TrimSpace(reference) != "" && !referenceImageCandidate(candidate) && !isComfy {
				continue
			}
			model := candidate.Model
			isMuse := isMuseMediaTarget(candidate.Connection.Provider, candidate.Connection.Protocol, model)
			if strings.TrimSpace(reference) != "" && !isGPTImageModel(model) && !isMuse && !isComfy && strings.TrimSpace(policy.ImageEditModel) != "" {
				model = policy.ImageEditModel
			}
			key := a.resolveCredential(candidate.Connection.CredentialRef, "")
			if key != "" || isComfy {
				targets = append(targets, imageTarget{
					connectionID: candidate.Connection.ID,
					apiBase:      candidate.Connection.APIBase,
					model:        model,
					key:          key,
					provider:     candidate.Connection.Provider,
					protocol:     candidate.Connection.Protocol,
					timeout:      imageProviderAttemptTimeout(candidate.Connection.TimeoutSeconds, true),
				})
			}
		}
		if len(targets) == 0 && (len(policy.MediaConnectionIDs) == 0 || strings.TrimSpace(reference) == "") {
			model := policy.ImageModel
			if strings.TrimSpace(reference) != "" && !isMuseModel(model) && strings.TrimSpace(policy.ImageEditModel) != "" {
				model = policy.ImageEditModel
			}
			targets = append(targets, imageTarget{
				apiBase:  policy.APIBase,
				model:    model,
				key:      a.grokCredential(policy.CredentialRef),
				protocol: "openai_compatible",
				timeout:  imageProviderAttemptTimeout(0, true),
			})
		}
	} else {
		provider, err := a.providerPolicy(ctx)
		if err != nil {
			return toolResult{}, err
		}
		targets = append(targets, imageTarget{
			apiBase:  provider.APIBase,
			model:    imagePolicy.Model,
			key:      a.imageAPIKey,
			protocol: "openai_compatible",
			timeout:  imageProviderAttemptTimeout(0, false),
		})
	}
	// Apply session-level image channel routing (unified_api / unified_comfyui / by_scene).
	if tc, ok := directorTurnFromContext(ctx); ok && len(targets) > 0 {
		preferred := resolvePreferredImageChannel(tc.State, prompt)
		if preferred == "comfyui" {
			comfyFirst := make([]imageTarget, 0, len(targets))
			rest := make([]imageTarget, 0, len(targets))
			for _, t := range targets {
				if isComfyUITarget(t.provider, t.protocol) {
					comfyFirst = append(comfyFirst, t)
				} else {
					rest = append(rest, t)
				}
			}
			if len(comfyFirst) > 0 {
				targets = append(comfyFirst, rest...)
			}
		} else {
			apiFirst := make([]imageTarget, 0, len(targets))
			comfyRest := make([]imageTarget, 0, len(targets))
			for _, t := range targets {
				if isComfyUITarget(t.provider, t.protocol) {
					comfyRest = append(comfyRest, t)
				} else {
					apiFirst = append(apiFirst, t)
				}
			}
			if len(apiFirst) > 0 {
				targets = append(apiFirst, comfyRest...)
			}
		}
	}
	var lastErr error
	for _, target := range targets {
		if guard, ok := ctx.Value(visualGenerationGuardKey{}).(func() error); ok {
			if err := guard(); err != nil {
				return toolResult{}, err
			}
		}
		isComfyTarget := isComfyUITarget(target.provider, target.protocol)
		if target.key == "" && !isComfyTarget {
			lastErr = errors.New("image generation is not configured")
			continue
		}
		if isComfyTarget {
			attemptContext, cancelAttempt := context.WithTimeout(ctx, target.timeout)
			imgBytes, comfyErr := a.executeComfyUIImageGeneration(attemptContext, target.apiBase, target.key, target.connectionID, prompt)
			cancelAttempt()
			if comfyErr != nil {
				lastErr = comfyErr
				continue
			}
			attachment, storeErr := a.storeImage(imgBytes)
			if storeErr != nil {
				return toolResult{}, storeErr
			}
			attachment.Prompt = prompt
			encoded, _ := json.Marshal(map[string]any{"ok": true, "result": "image_generated", "channel": "comfyui"})
			return toolResult{Content: string(encoded), Attachments: []agentAttachment{attachment}}, nil
		}
		base, err := secureServiceBase(target.apiBase)
		if err != nil {
			lastErr = err
			continue
		}
		var response struct {
			Data []struct {
				Base64 string `json:"b64_json"`
				URL    string `json:"url"`
			} `json:"data"`
		}
		fittedPrompt := fitImageProviderPromptForModel(prompt, target.model)
		isMuseTarget := isMuseMediaTarget(target.provider, target.protocol, target.model)
		payload := map[string]any{"model": target.model, "prompt": fittedPrompt, "n": 1}
		if !isGPTImageModel(target.model) {
			payload["response_format"] = "b64_json"
			aspectRatio, fromRequest := ctx.Value(imageRequestAspectRatioKey{}).(string)
			if !fromRequest {
				aspectRatio = imageAspectRatioForPrompt(prompt)
			}
			if aspectRatio != "" {
				payload["aspect_ratio"] = aspectRatio
			}
		}
		base = normalizeProviderAPIBase(firstNonEmpty(target.protocol, "openai_compatible"), base)
		endpoint := base + "/images/generations"
		if strings.TrimSpace(reference) != "" {
			if isMuseTarget {
				payload["images"] = buildMuseReferenceImages(reference, ensembleRefs)
			} else {
				endpoint = base + "/images/edits"
				payload["image"] = map[string]string{"url": strings.TrimSpace(reference)}
			}
		}
		attemptContext, cancelAttempt := context.WithTimeout(ctx, target.timeout)
		if strings.TrimSpace(reference) != "" && isGPTImageModel(target.model) {
			if len(ensembleRefs) >= 2 {
				err = a.postGPTImageEditMulti(attemptContext, endpoint, target.key, target.model, fittedPrompt, ensembleRefs, &response)
				if err != nil && isGPTMultiRefUnsupportedError(err) {
					log.Printf("gpt image multi-ref fallback to composite sheet: %v", err)
					err = a.postGPTImageEdit(attemptContext, endpoint, target.key, target.model, fittedPrompt, reference, &response)
				}
			} else {
				err = a.postGPTImageEdit(attemptContext, endpoint, target.key, target.model, fittedPrompt, reference, &response)
			}
		} else if isMuseTarget {
			err = a.postProviderJSONWithLimit(attemptContext, endpoint, target.key, payload, &response, maxImageProviderResponseBytes)
			if err != nil && strings.TrimSpace(reference) != "" && isProviderRouteNotSupported(err) {
				editPayload := make(map[string]any, len(payload)+1)
				for k, v := range payload {
					editPayload[k] = v
				}
				editPayload["image"] = map[string]string{"url": strings.TrimSpace(reference)}
				err = a.postProviderJSONWithLimit(attemptContext, base+"/images/edits", target.key, editPayload, &response, maxImageProviderResponseBytes)
			}
		} else if isGPTImageModel(target.model) {
			err = a.postProviderJSONWithLimit(attemptContext, endpoint, target.key, payload, &response, maxImageProviderResponseBytes)
		} else {
			err = a.postProviderJSON(attemptContext, endpoint, target.key, payload, &response)
		}
		if err != nil {
			cancelAttempt()
			if !imageProviderRejectedWithoutExecution(err) {
				return toolResult{}, err
			}
			lastErr = err
			continue
		}
		if len(response.Data) == 0 {
			cancelAttempt()
			return toolResult{}, errors.New("image provider returned no image; execution status is uncertain")
		}
		var image []byte
		if response.Data[0].Base64 != "" {
			image, err = base64.StdEncoding.DecodeString(response.Data[0].Base64)
			response.Data[0].Base64 = ""
		} else {
			image, err = a.downloadImage(attemptContext, response.Data[0].URL, base)
		}
		cancelAttempt()
		if err != nil {
			return toolResult{}, err
		}
		attachment, err := a.storeImage(image)
		if err != nil {
			return toolResult{}, err
		}
		attachment.Prompt = fittedPrompt
		encoded, _ := json.Marshal(map[string]any{"ok": true, "result": "image_generated"})
		return toolResult{Content: string(encoded), Attachments: []agentAttachment{attachment}}, nil
	}
	if lastErr == nil {
		lastErr = errors.New("image generation is not configured")
	}
	return toolResult{}, lastErr
}

func referenceImageCandidate(candidate mediaProviderCandidate) bool {
	provider := strings.ToLower(strings.TrimSpace(candidate.Connection.Provider))
	model := strings.ToLower(strings.TrimSpace(candidate.Model))
	// Eligible reference-image contracts: GPT Image multipart edit, Grok JSON edit,
	// and Muse / muse2api multi-reference generation (`images: [{"url": ...}]`).
	return isGPTImageModel(model) ||
		provider == "grok2api" ||
		provider == "grok" ||
		strings.HasPrefix(model, "grok-imagine-image") ||
		isMuseMediaTarget(provider, candidate.Connection.Protocol, model)
}

func imageProviderRejectedWithoutExecution(err error) bool {
	var response *providerHTTPError
	if !errors.As(err, &response) {
		return false
	}
	switch response.StatusCode {
	case http.StatusBadRequest:
		// The image gateway uses this explicit code when GPT Image accepted the
		// request but returned no usable result. It is safe to move to the next
		// configured image candidate; other 400 responses may be content or
		// parameter refusals and must not be replayed.
		// Gateways may normalize JSON error codes to lower case while proxying
		// the response. Match this one explicit, no-result code
		// case-insensitively; do not broaden the status/body allow-list.
		return strings.Contains(strings.ToUpper(response.Message), "GPT_IMAGE_UPSTREAM_EMPTY_RESPONSE")
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusTooManyRequests:
		return true
	default:
		return false
	}
}

func imageAspectRatioForPrompt(prompt string) string {
	normalized := strings.NewReplacer("：", ":", "竖拍", "竖屏").Replace(strings.ToLower(prompt))
	positive := []string{}
	forbidden := map[string]bool{}
	for _, clause := range visualConstraintClauses(normalized) {
		matches := videoAspectRatioToken.FindAllStringIndex(clause, -1)
		previousEnd, previousNegated := 0, false
		exact, directions := []string{}, []string{}
		for index, match := range matches {
			prefix := strings.TrimSpace(clause[previousEnd:match[0]])
			negated := visualClauseNegated(prefix) || visualNegationSuffix.MatchString(prefix) || strings.HasSuffix(prefix, "instead of")
			if previousNegated && (prefix == "" || videoAspectRatioConjunction(prefix)) {
				negated = true
			}
			if index == len(matches)-1 {
				suffix := strings.TrimSpace(clause[match[1]:])
				if suffix == "不要" || suffix == "不要了" || suffix == "不用" {
					negated = true
				}
			}
			token := strings.Join(strings.Fields(clause[match[0]:match[1]]), "")
			ratio := token
			switch token {
			case "横屏", "横版", "landscape", "horizontal", "widescreen":
				ratio = "16:9"
			case "竖屏", "竖版", "竖拍", "portrait", "vertical":
				ratio = "3:4"
			case "正方形", "方形", "square":
				ratio = "1:1"
			}
			if negated {
				forbidden[ratio] = true
			} else if strings.Contains(token, ":") {
				exact = append(exact, ratio)
				delete(forbidden, ratio)
			} else {
				directions = append(directions, ratio)
				delete(forbidden, ratio)
			}
			previousEnd, previousNegated = match[1], negated
		}
		if len(exact) > 0 {
			positive = append(positive, exact...)
		} else {
			positive = append(positive, directions...)
		}
	}
	for index := len(positive) - 1; index >= 0; index-- {
		if !forbidden[positive[index]] {
			return positive[index]
		}
	}
	if (nativeSelfImageRequestPattern.MatchString(strings.TrimSpace(prompt)) || nativePeerCandidPhotoPattern.MatchString(strings.TrimSpace(prompt))) && !forbidden["3:4"] {
		return "3:4"
	}
	return ""
}

func fitImageProviderPrompt(prompt string) string {
	prompt = strings.TrimSpace(prompt)
	if len(prompt) <= maxImagePromptBytes {
		return prompt
	}
	const tailBytes = 1200
	const separator = "\n"
	head := utf8Prefix(prompt, maxImagePromptBytes-tailBytes-len(separator))
	tail := utf8Suffix(prompt, tailBytes)
	return strings.TrimSpace(head) + separator + strings.TrimSpace(tail)
}

func utf8Prefix(value string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(value) <= maxBytes {
		return value
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end]
}

func utf8Suffix(value string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(value) <= maxBytes {
		return value
	}
	start := len(value) - maxBytes
	for start < len(value) && !utf8.RuneStart(value[start]) {
		start++
	}
	return value[start:]
}

func (a *AgentRuntime) imageTaskTimeout(ctx context.Context, fallbackSeconds int) time.Duration {
	seconds := fallbackSeconds
	var policy struct {
		TimeoutSeconds int `json:"timeoutSeconds"`
	}
	if err := a.integrationConfig(ctx, "image_policy", &policy); err == nil && policy.TimeoutSeconds > 0 {
		seconds = policy.TimeoutSeconds
	}
	if seconds <= 0 {
		seconds = 600
	}
	if seconds > 900 {
		seconds = 900
	}
	return time.Duration(seconds) * time.Second
}

func imageProviderAttemptTimeout(configuredSeconds int, grok bool) time.Duration {
	limit := defaultImageAttemptTimeout
	if grok {
		limit = defaultGrokImageAttemptTimeout
	}
	configured := time.Duration(configuredSeconds) * time.Second
	if configured <= 0 || configured > limit {
		return limit
	}
	return configured
}
