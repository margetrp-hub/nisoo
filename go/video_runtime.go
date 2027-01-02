package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	videoUnavailableReply                = "视频通道暂时没额度。"
	defaultVideoPollInterval             = 4 * time.Second
	defaultVideoPollMaxTransientFailures = 15
	defaultVideoCreateMaxAttempts        = 3
	defaultVideoCreateRetryDelay         = 250 * time.Millisecond
	maxVideoGenerationDuration           = 45 * time.Minute
	maxVideoBytes                        = 256 * 1024 * 1024
	// Grok Console rejects prompts over 4096 bytes. Keep a little headroom for
	// provider-side normalization while preserving both the character profile
	// and the user's requested scene.
	maxVideoPromptBytes = 4000
)

func videoUnavailableReplyOptions() []string {
	return []string{
		videoUnavailableReply,
		"这会儿手头不太方便举手机录呀，先文字聊吧~",
		"房间灯光有点暗，今天先不录了，改天补给你。",
		"手机电量见底正在边上充电呢，动态视频先欠着咯~",
	}
}

func imageUnavailableReplyOptions() []string {
	return []string{
		"手机刚放边上充电去了，这会儿懒得起身拿，晚点再拍给你~",
		"刚洗完脸素颜待着呢不好意思拍，等收拾好了再说嘛！",
		"这会儿房间光线暗暗的不好看，先聊会儿天，改天补给你~",
		"大家各忙各的没凑一块呢，先陪我唠两句嘛。",
	}
}

var transientVideoStatuses = map[int]bool{
	http.StatusNotFound:            true,
	http.StatusRequestTimeout:      true,
	http.StatusConflict:            true,
	http.StatusTooEarly:            true,
	http.StatusTooManyRequests:     true,
	http.StatusInternalServerError: true,
	http.StatusBadGateway:          true,
	http.StatusServiceUnavailable:  true,
	http.StatusGatewayTimeout:      true,
}

type videoHTTPError struct {
	StatusCode int
}

func (e *videoHTTPError) Error() string {
	return fmt.Sprintf("video provider returned HTTP %d", e.StatusCode)
}

type videoTask struct {
	ID     string
	Status string
	URL    string
}

type videoGenerationOptions struct {
	AspectRatio string
	Resolution  string
	Duration    int
}

var videoAspectRatioToken = regexp.MustCompile(`(?i)21\s*:\s*9|16\s*:\s*9|9\s*:\s*16|1\s*:\s*1|4\s*:\s*3|3\s*:\s*4|横屏|横版|竖屏|竖版|正方形|方形|\b(?:landscape|horizontal|widescreen|portrait|vertical|square)\b`)

func videoAspectRatioForPrompt(prompt string) string {
	prompt = strings.ReplaceAll(prompt, "\uff1a", ":")
	positive := []string{}
	forbidden := map[string]bool{}
	for _, clause := range visualConstraintClauses(prompt) {
		previousEnd, previousNegated := 0, false
		matches := videoAspectRatioToken.FindAllStringIndex(clause, -1)
		for index, match := range matches {
			prefix := strings.TrimSpace(clause[previousEnd:match[0]])
			negated := visualClauseNegated(prefix) || visualNegationSuffix.MatchString(prefix) || strings.HasSuffix(prefix, "instead of")
			if previousNegated && (prefix == "" || videoAspectRatioConjunction(prefix)) {
				negated = true
			}
			if index == len(matches)-1 {
				suffix := strings.TrimSpace(clause[match[1]:])
				if suffix == "不要" || suffix == "不要了" || suffix == "不用" || suffix == "not wanted" {
					negated = true
				}
			}
			token := strings.Join(strings.Fields(clause[match[0]:match[1]]), "")
			ratio := token
			switch token {
			case "横屏", "横版", "landscape", "horizontal", "widescreen":
				ratio = "16:9"
			case "竖屏", "竖版", "portrait", "vertical":
				ratio = "9:16"
			case "正方形", "方形", "square":
				ratio = "1:1"
			}
			if negated {
				forbidden[ratio] = true
			} else {
				positive = append(positive, ratio)
				delete(forbidden, ratio)
			}
			previousEnd, previousNegated = match[1], negated
		}
	}
	for index := len(positive) - 1; index >= 0; index-- {
		if !forbidden[positive[index]] {
			return positive[index]
		}
	}
	defaults := []string{"16:9", "9:16", "1:1", "4:3", "3:4"}
	if len(detectEnsembleTargets("", prompt)) < 2 {
		_, _, isSinglePeer := detectSinglePeerPhotoTarget("", prompt)
		lowerPrompt := strings.ToLower(strings.TrimSpace(prompt))
		isPersonalLifeVideo := false
		for _, cue := range []string{"生活视频", "日常视频", "穿搭视频", "跳舞视频", "随拍视频", "看看你动", "拍段你", "录段你"} {
			if strings.Contains(lowerPrompt, cue) {
				isPersonalLifeVideo = true
				break
			}
		}
		if nativeSelfImageRequestPattern.MatchString(prompt) || isSinglePeer || isPersonalLifeVideo {
			defaults[0], defaults[1] = defaults[1], defaults[0]
		}
	}
	for _, ratio := range defaults {
		if !forbidden[ratio] {
			return ratio
		}
	}
	return ""
}

func videoAspectRatioConjunction(value string) bool {
	switch value {
	case "或", "或者", "和", "与", "及", "、", "/", "or", "and", "nor", "and/or":
		return true
	}
	return false
}

func videoGenerationOptionsForPrompt(prompt string) videoGenerationOptions {
	return videoGenerationOptionsForPromptAndModel(prompt, "")
}

func videoGenerationOptionsForPromptAndModel(prompt, model string) videoGenerationOptions {
	normalized := strings.ToLower(strings.TrimSpace(prompt))
	normalized = strings.ReplaceAll(normalized, "\uff1a", ":")
	normalized = strings.ReplaceAll(normalized, " ", "")
	options := videoGenerationOptions{
		AspectRatio: videoAspectRatioForPrompt(prompt),
		Resolution:  "720p",
		Duration:    6,
	}
	switch {
	case strings.Contains(normalized, "1080p"):
		options.Resolution = "1080p"
	case strings.Contains(normalized, "480p"):
		options.Resolution = "480p"
	case strings.Contains(normalized, "720p"):
		options.Resolution = "720p"
	}
	if duration := parseExplicitVideoDurationSecondsForModel(prompt, model); duration > 0 {
		options.Duration = duration
	}
	return options
}

var (
	videoDurationDigitPattern = regexp.MustCompile(`(?i)(?:^|[^0-9a-z.])(\d{1,2})\s*(?:秒钟|秒|seconds?|secs?|s\b)`)
	videoDurationCNTokens     = []struct {
		token   string
		seconds int
	}{
		{"三十秒", 30}, {"二十秒", 20}, {"十五秒", 15}, {"十二秒", 12},
		{"十秒", 10}, {"九秒", 9}, {"八秒", 8}, {"七秒", 7}, {"六秒", 6}, {"五秒", 5}, {"四秒", 4}, {"三秒", 4},
	}
)

func parseExplicitVideoDurationSecondsForModel(prompt, model string) int {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return 0
	}
	maxSec := videoMaxDurationForModel(model)
	clampMax := maxSec
	if !isMuseVideoModel(model) {
		clampMax = 15
	}
	matches := videoDurationDigitPattern.FindAllStringSubmatch(trimmed, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		if len(matches[i]) < 2 {
			continue
		}
		sec, err := strconv.Atoi(matches[i][1])
		if err != nil || sec <= 0 {
			continue
		}
		if sec < 4 {
			return 4
		}
		if sec > maxSec {
			if sec <= clampMax {
				return maxSec
			}
			continue
		}
		return sec
	}
	for _, item := range videoDurationCNTokens {
		if strings.Contains(trimmed, item.token) {
			if item.seconds > maxSec {
				return maxSec
			}
			return item.seconds
		}
	}
	return 0
}

func applyVideoGenerationOptions(
	request map[string]any,
	prompt string,
	model string,
) error {
	options := videoGenerationOptionsForPromptAndModel(prompt, model)
	if options.AspectRatio == "" {
		return errors.New("no supported video aspect ratio satisfies the requested exclusions")
	}
	if options.Resolution == "1080p" &&
		isGrokVideoModel(model) &&
		!strings.Contains(strings.ToLower(strings.TrimSpace(model)), "1.5") {
		return errors.New("1080p requires a Grok video 1.5 model; use 720p or switch the video model")
	}
	request["aspect_ratio"] = options.AspectRatio
	request["resolution"] = options.Resolution
	request["duration"] = options.Duration
	return nil
}

func (a *AgentRuntime) generateVideo(ctx context.Context, run runRecord, prompt string) (toolResult, error) {
	if strings.TrimSpace(prompt) == "" {
		return toolResult{}, errors.New("video prompt is required")
	}
	var enabled struct {
		Enabled bool `json:"enabled"`
	}
	if err := a.integrationConfig(ctx, "image_policy", &enabled); err != nil || !enabled.Enabled {
		return toolResult{}, errors.New("media generation is disabled")
	}
	if mediaPolicy, mediaErr := a.loadMediaPolicy(ctx); mediaErr != nil || !mediaPolicy.Enabled {
		return toolResult{}, errors.New("Grok video generation is disabled")
	}
	var err error
	prompt, err = a.effectiveMediaTaskPrompt(ctx, run, prompt)
	if err != nil {
		return toolResult{}, err
	}
	plan, err := a.prepareVisualGeneration(ctx, run, prompt, "video", 0)
	if err != nil {
		return toolResult{}, err
	}
	result, err := a.executeMediaQuality(ctx, run, mediaQualityRequest{MediaType: "video", Prompt: plan.UserPrompt,
		Reference: plan.Reference, OperationID: plan.OperationID}, func(attemptCtx context.Context, attempt int, correction string) (toolResult, error) {
		attemptPlan := plan
		if attempt > 0 {
			var err error
			attemptPlan, err = a.prepareVisualGeneration(attemptCtx, run, prompt, "video", attempt)
			if err != nil {
				return toolResult{}, err
			}
			if err := a.validateVisualGeneration(attemptCtx, run, attemptPlan); err != nil {
				return toolResult{}, err
			}
		} else {
			if err := a.validateVisualGeneration(attemptCtx, run, plan); err != nil {
				return toolResult{}, err
			}
		}
		promptBudget := a.primaryVideoPromptBudget(attemptCtx)
		compiled, err := compileVisualGenerationPromptForBudget(attemptPlan, correction, promptBudget)
		if err != nil {
			return toolResult{}, err
		}
		return a.generateVideoAttempt(attemptCtx, run, compiled, attemptPlan.UserPrompt, attemptPlan.Reference, attemptPlan.OperationID, attempt)
	})
	if err != nil {
		return toolResult{}, err
	}
	if result.PreserveUserMessage && len(result.Attachments) == 0 {
		return result, nil
	}
	if err := a.validateVisualGeneration(ctx, run, plan); err != nil {
		return toolResult{}, err
	}
	if run.PersonaID != "" && (strings.Contains(result.UserMessage, "质量核验仍未通过") || strings.Contains(result.UserMessage, "这次没能完成画面检查")) {
		result.UserMessage = ""
		result.PreserveUserMessage = false
	}
	if result.QualityPassed && plan.Reference != "" && len(plan.EnsembleMembers) < 2 && len(result.Attachments) > 0 {
		curatePID := firstNonEmpty(strings.TrimSpace(plan.SubjectPersonaID), strings.TrimSpace(run.PersonaID))
		a.autoCurateGeneratedPresetVideo(curatePID, plan.UserPrompt, result.Attachments[0], result.UserMessage)
	}
	return result, nil
}

var errVideoAsyncHandedOff = errors.New("video generation handed off to durable background job")

type videoGenerationReceipt struct {
	RequestID string      `json:"requestId"`
	Phase     string      `json:"phase"`
	Base      string      `json:"base"`
	Model     string      `json:"model"`
	Task      videoTask   `json:"task"`
	Result    *toolResult `json:"result,omitempty"`
}

func (a *AgentRuntime) generateVideoAttempt(ctx context.Context, run runRecord, prompt, userPrompt, reference, operationID string, attempt int) (toolResult, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return toolResult{}, errors.New("video prompt is required")
	}
	var imagePolicy struct {
		Enabled bool `json:"enabled"`
	}
	if err := a.integrationConfig(ctx, "image_policy", &imagePolicy); err != nil || !imagePolicy.Enabled {
		return toolResult{}, errors.New("media generation is disabled")
	}
	policy, policyErr := a.loadMediaPolicy(ctx)
	if policyErr != nil || !policy.Enabled {
		return toolResult{}, errors.New("Grok video generation is disabled")
	}
	type videoTarget struct {
		base, credential, model, provider, protocol string
	}
	targets := make([]videoTarget, 0, 2)
	candidates, candidatesErr := a.mediaProviderCandidates(ctx, policy.MediaConnectionIDs, "video_generation")
	if candidatesErr == nil {
		for _, candidate := range candidates {
			if credential := a.resolveCredential(candidate.Connection.CredentialRef, ""); credential != "" {
				base, baseErr := secureServiceBase(candidate.Connection.APIBase)
				if baseErr == nil {
					base = normalizeProviderAPIBase(candidate.Connection.Protocol, base)
					targets = append(targets, videoTarget{
						base:       base,
						credential: credential,
						model:      candidate.Model,
						provider:   candidate.Connection.Provider,
						protocol:   candidate.Connection.Protocol,
					})
				}
			}
		}
	}
	if len(targets) == 0 {
		credential := a.grokCredential(policy.CredentialRef)
		base, err := secureServiceBase(policy.APIBase)
		if err != nil {
			return toolResult{}, err
		}
		base = normalizeProviderAPIBase("openai_compatible", base)
		if credential == "" || strings.TrimSpace(policy.VideoModel) == "" {
			return toolResult{}, errors.New("Grok video generation is not configured")
		}
		targets = append(targets, videoTarget{base: base, credential: credential, model: policy.VideoModel, protocol: "openai_compatible"})
	}
	timeout := time.Duration(policy.VideoTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Minute
	}
	if timeout > maxVideoGenerationDuration {
		timeout = maxVideoGenerationDuration
	}
	videoContext, timeoutCancel := context.WithTimeout(ctx, timeout)
	videoContext, lifecycleCancel := a.trackVideoContext(videoContext)
	defer func() {
		lifecycleCancel()
		timeoutCancel()
	}()

	requestID := stableVideoAttemptRequestID(run, operationID, attempt)
	receipt := videoGenerationReceipt{RequestID: requestID, Phase: "pending"}
	var receiptID string
	if a.db != nil && a.taskGraphRunExists(run.ID) {
		input := map[string]any{"requestId": requestID, "attempt": attempt}
		encoded, _ := json.Marshal(input)
		receiptID = taskStepID(run.ID, "tool", attempt, "media_generation:video", string(encoded))
		found, err := a.loadMediaReceipt(videoContext, receiptID, &receipt)
		if err != nil {
			return toolResult{}, err
		}
		if !found {
			receiptID, err = a.beginTaskStep(run.ID, "", "tool", "media_generation:video", attempt, input)
			if err != nil {
				return toolResult{}, err
			}
		}
	}
	if receipt.Result != nil {
		return *receipt.Result, nil
	}
	if receipt.Phase == "creating" && receipt.Task.ID == "" {
		return toolResult{}, errors.New("video creation outcome is uncertain; automatic resubmission is disabled")
	}
	if receipt.Phase == "failed" {
		return toolResult{}, errors.New("video provider reported failure")
	}
	var base, credential string
	var task videoTask
	var lastErr error
	var payload map[string]any
	var err error
	if receipt.Task.ID != "" {
		for _, target := range targets {
			if target.base == receipt.Base && target.model == receipt.Model {
				base, credential, task = target.base, target.credential, receipt.Task
				break
			}
		}
		if base == "" {
			return toolResult{}, errors.New("accepted video provider route is no longer enabled")
		}
	}
	for _, target := range targets {
		if task.ID != "" {
			break
		}
		isMuseTarget := isMuseMediaTarget(target.provider, target.protocol, target.model)
		candidateRequest := map[string]any{
			"model":  target.model,
			"prompt": fitVideoProviderPromptForModel(prompt, target.model),
		}
		if reference != "" {
			if isMuseTarget {
				candidateRequest["images"] = buildMuseReferenceImages(reference, nil)
			} else {
				candidateRequest["reference_images"] = []map[string]string{{"url": reference}}
			}
		}
		if optionsErr := applyVideoGenerationOptions(candidateRequest, userPrompt, target.model); optionsErr != nil {
			lastErr = optionsErr
			continue
		}
		receipt.Phase, receipt.Base, receipt.Model = "creating", target.base, target.model
		if err = a.saveMediaReceipt(videoContext, receiptID, "running", receipt); err != nil {
			return toolResult{}, err
		}
		endpoints := museVideoCreateEndpoints(target.base, isMuseTarget)
		var createErr error
		for idx, endpoint := range endpoints {
			if isMuseTarget && idx > 0 && reference != "" {
				candidateRequest["reference_images"] = []map[string]string{{"url": reference}}
			}
			payload, createErr = a.createVideoTask(videoContext, endpoint, candidateRequest, requestID, target.credential)
			if createErr == nil {
				break
			}
			if idx+1 < len(endpoints) && isVideoRouteNotSupported(createErr) {
				continue
			}
			break
		}
		if createErr != nil {
			lastErr = createErr
			if uncertainVideoCreateError(createErr) {
				return toolResult{}, createErr
			}
			receipt.Phase = "rejected"
			if err = a.saveMediaReceipt(videoContext, receiptID, "running", receipt); err != nil {
				return toolResult{}, err
			}
			continue
		}
		task = normalizeVideoTask(payload)
		if task.ID == "" {
			return toolResult{}, errors.New("video provider returned no task ID; outcome is uncertain")
		}
		base, credential = target.base, target.credential
		receipt.Phase, receipt.Task = "accepted", task
		if err = a.saveMediaReceipt(videoContext, receiptID, "running", receipt); err != nil {
			return toolResult{}, err
		}
		break
	}
	if task.ID == "" && lastErr != nil {
		return toolResult{}, lastErr
	}
	if task.ID == "" {
		return toolResult{}, errors.New("video provider returned no task ID")
	}
	// Progress is announced only now, after the provider accepted the task and
	// returned a real task ID. Announcing before this point is an unbacked
	// promise: creation failures would leave a "马上给你看" with nothing behind it.
	a.emitMediaTaskProgress(ctx, run, "grok_generate_video", prompt)
	_ = a.recordRunStage(run.ID, "media_task_created", time.Now(), map[string]any{
		"kind": "video", "taskId": task.ID,
	})

	pollStarted := time.Now()
	pollInterval := a.videoPollInterval
	if pollInterval <= 0 {
		pollInterval = defaultVideoPollInterval
	}
	maxTransientFailures := a.videoPollMaxTransientFailures
	if maxTransientFailures <= 0 {
		maxTransientFailures = defaultVideoPollMaxTransientFailures
	}
	transientFailures := 0
	handoffAfter := a.effectiveVideoAsyncHandoffAfter()
	for task.Status != "completed" && task.Status != "failed" {
		if handoffAfter > 0 && time.Since(pollStarted) >= handoffAfter &&
			task.ID != "" && strings.TrimSpace(run.ID) != "" && a.taskGraphRunExists(run.ID) {
			if handoffErr := a.handoffVideoPollToDurableJob(ctx, run, receiptID, base, receipt.Model, requestID, task, time.Now().UTC().Add(timeout)); handoffErr == nil {
				return toolResult{}, errVideoAsyncHandedOff
			}
		}
		if err := waitVideoPoll(videoContext, pollInterval); err != nil {
			return toolResult{}, err
		}
		payload, err = a.videoJSON(
			videoContext,
			http.MethodGet,
			base+"/videos/"+url.PathEscape(task.ID),
			nil,
			requestID,
			credential,
		)
		if err != nil {
			var statusError *videoHTTPError
			if errors.As(err, &statusError) && transientVideoStatuses[statusError.StatusCode] {
				transientFailures++
				if transientFailures <= maxTransientFailures {
					continue
				}
			}
			return toolResult{}, err
		}
		transientFailures = 0
		next := normalizeVideoTask(payload)
		if next.ID == "" {
			next.ID = task.ID
		}
		changed := next != task
		if next.Status != task.Status {
			_ = a.recordRunStage(run.ID, "media_poll", time.Now(), map[string]any{
				"kind": "video", "taskId": next.ID, "status": next.Status,
			})
		}
		task = next
		receipt.Task = task
		if changed {
			if err = a.saveMediaReceipt(videoContext, receiptID, "running", receipt); err != nil {
				return toolResult{}, err
			}
		}
	}
	if task.Status == "failed" {
		receipt.Phase = "failed"
		if err = a.saveMediaReceipt(videoContext, receiptID, "running", receipt); err != nil {
			return toolResult{}, err
		}
		return toolResult{}, errors.New("video provider reported failure")
	}

	assetURL := task.URL
	if assetURL == "" {
		assetURL = base + "/videos/" + url.PathEscape(task.ID) + "/content"
	}
	attachment, err := a.downloadAndStoreVideoWithKey(videoContext, base, assetURL, requestID, credential)
	// Some compatible video gateways return a loopback or container-local
	// asset URL. Keep the SSRF guard, but use the provider's authenticated
	// content route when the task ID is trusted and the returned URL is not.
	if err != nil && task.ID != "" && assetURL != base+"/videos/"+url.PathEscape(task.ID)+"/content" {
		fallbackURL := base + "/videos/" + url.PathEscape(task.ID) + "/content"
		attachment, err = a.downloadAndStoreVideoWithKey(videoContext, base, fallbackURL, requestID, credential)
	}
	if err != nil {
		return toolResult{}, err
	}
	_ = a.recordRunStage(run.ID, "media_download_completed", time.Now(), map[string]any{
		"kind": "video", "taskId": task.ID, "name": attachment.Name,
	})
	encoded, _ := json.Marshal(map[string]any{"ok": true, "result": "video_generated"})
	result := toolResult{Content: string(encoded), Attachments: []agentAttachment{attachment}}
	receipt.Phase, receipt.Result = "completed", &result
	if err = a.saveMediaReceipt(videoContext, receiptID, "succeeded", receipt); err != nil {
		return toolResult{}, err
	}
	return result, nil
}

// emitMediaTaskProgress announces a media task exactly once per run, and only
// once the provider actually accepted the task. enqueueDelivery deduplicates
// progress rows, so a second announcement from another path is a no-op.
func (a *AgentRuntime) emitMediaTaskProgress(ctx context.Context, run runRecord, toolName, message string) {
	var messagePolicy runtimeMessagePolicy
	if err := a.integrationConfig(ctx, "message_policy", &messagePolicy); err != nil {
		return
	}
	call := chatToolCall{}
	call.Function.Name = toolName
	progress := a.progressMessageForRun(ctx, run, messagePolicy, []chatToolCall{call}, message)
	if progress == "" {
		return
	}
	_ = a.enqueueDelivery(run, agentReply{Text: progress}, "progress", "")
}

func fitVideoProviderPrompt(prompt string) string {
	prompt = strings.TrimSpace(prompt)
	if len([]byte(prompt)) <= maxVideoPromptBytes {
		return prompt
	}
	const tailBytes = 1500
	const separator = "\n"
	headBytes := maxVideoPromptBytes - tailBytes - len(separator)
	if headBytes < 1 {
		headBytes = maxVideoPromptBytes / 2
	}
	head := utf8Prefix(prompt, headBytes)
	tail := utf8Suffix(prompt, tailBytes)
	return strings.TrimSpace(head) + separator + strings.TrimSpace(tail)
}

func (a *AgentRuntime) createVideoTask(
	ctx context.Context,
	endpoint string,
	payload any,
	requestID string,
	credential string,
) (map[string]any, error) {
	var lastErr error
	for attempt := 0; attempt < defaultVideoCreateMaxAttempts; attempt++ {
		result, err := a.videoJSON(ctx, http.MethodPost, endpoint, payload, requestID, credential)
		if err == nil {
			return result, nil
		}
		lastErr = err
		if !retryableVideoCreateError(err) || attempt+1 == defaultVideoCreateMaxAttempts {
			return nil, err
		}
		delay := defaultVideoCreateRetryDelay * time.Duration(1<<attempt)
		if err := waitVideoPoll(ctx, delay); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func retryableVideoCreateError(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var statusError *videoHTTPError
	if errors.As(err, &statusError) {
		return statusError.StatusCode == http.StatusTooManyRequests
	}
	return false
}

func uncertainVideoCreateError(err error) bool {
	var response *videoHTTPError
	if errors.As(err, &response) {
		return response.StatusCode >= 500 || response.StatusCode == http.StatusRequestTimeout ||
			response.StatusCode == http.StatusConflict || response.StatusCode == http.StatusTooEarly
	}
	return true
}

func (a *AgentRuntime) activePersonaVideoPrompt(ctx context.Context, prompt string) string {
	prompt = strings.TrimSpace(prompt)
	if a == nil || a.configStore == nil || prompt == "" {
		return prompt
	}
	config, err := a.configStore.runtimeConfig()
	if err != nil {
		return prompt
	}
	persona, _, err := a.configStore.activePersonaAndWorldbook(config, prompt)
	if err != nil || persona == nil || strings.TrimSpace(persona.VisualDescription) == "" {
		return prompt
	}
	visualReferencePrompt := a.configStore.appearanceLibraryPrompt(persona.ID)
	profile, _ := a.configStore.personaRuntimeProfile(persona.ID)
	now := time.Now()
	return personaVideoPromptAt(prompt, &nativeActivePersona{
		OutfitLength:          a.configStore.appearanceLibraryOutfitLength(persona.ID),
		ID:                    persona.ID,
		Namespace:             persona.Namespace,
		Name:                  persona.Name,
		Description:           persona.Description,
		VisualDescription:     a.configStore.appearanceLibraryVisualDescription(persona.ID, persona.VisualDescription),
		VisualPromptOverride:  profile.VisualPromptOverride,
		VisualReferencePrompt: visualReferencePrompt,
		CharacterVersion:      persona.CharacterVersion,
	}, now, a.imageVisualDirectorPolicy(ctx), nextSelfieVariationSeed(prompt, persona.ID, now))
}

func (a *AgentRuntime) personaVideoPromptForRun(ctx context.Context, run runRecord, prompt string) string {
	persona := a.personaForRun(run, prompt)
	if persona == nil {
		return strings.TrimSpace(prompt)
	}
	now := time.Now()
	return personaVideoPromptAt(prompt, persona, now, a.imageVisualDirectorPolicy(ctx), nextSelfieVariationSeed(prompt, personaID(persona), now))
}

func personaVideoPromptAt(
	prompt string,
	persona *nativeActivePersona,
	now time.Time,
	policy imageVisualDirectorPolicy,
	variationSeed uint64,
) string {
	if persona == nil || strings.TrimSpace(persona.VisualDescription) == "" {
		return strings.TrimSpace(prompt)
	}
	parts := []string{
		"保持当前角色卡是同一位人物，固定脸型、眼睛、发型、发色、年龄感和体态，不要换脸。",
		"主脸身份以当前角色的主参考图为准；参考视频只借鉴动作、镜头、光线、服装和氛围，不复制参考视频中的脸部、身份、声音或具体场景。",
		"角色外观基准：" + strings.TrimSpace(persona.VisualDescription),
	}
	shortOutfit := personaPrefersShortOutfit(prompt, persona)
	if shortOutfit {
		parts = append(parts, shortOutfitInstruction())
	}
	if instruction := longOutfitInstruction(prompt, persona); instruction != "" {
		parts = append(parts, instruction)
	}
	if value := strings.TrimSpace(persona.VisualPromptOverride); value != "" {
		parts = append(parts, "当前角色视觉覆盖："+value)
	}
	if value := strings.TrimSpace(persona.VisualReferencePrompt); value != "" {
		parts = append(parts, "角色参考资料："+value)
	}
	parts = append(parts,
		"一次视频只安排一个主要动作和一组细微表情，动作之间保留自然停顿，避免夸张网红表演和无意义连续舞蹈。",
		"视频场景必须符合现实世界的季节、天气、地点、光线、服装和物理动作。",
		visualReferenceVariationInstruction(persona.ID),
	)
	if variation := videoDirectorPrompt(prompt, now, variationSeed, policy, shortOutfit, persona.OutfitLength); variation != "" {
		parts = append(parts, variation)
	}
	parts = append(parts, "用户场景要求："+strings.TrimSpace(prompt))
	return strings.Join(parts, "\n")
}

func (a *AgentRuntime) trackVideoContext(ctx context.Context) (context.Context, context.CancelFunc) {
	tracked, cancel := context.WithCancel(ctx)
	if a == nil {
		return tracked, cancel
	}
	a.videoMu.Lock()
	if a.videoCancels == nil {
		a.videoCancels = make(map[uint64]context.CancelFunc)
	}
	a.videoCancelID++
	cancelID := a.videoCancelID
	a.videoCancels[cancelID] = cancel
	a.videoMu.Unlock()
	return tracked, func() {
		cancel()
		a.videoMu.Lock()
		delete(a.videoCancels, cancelID)
		a.videoMu.Unlock()
	}
}

func stableVideoRequestID(run runRecord) string {
	identity := strings.TrimSpace(run.EventID)
	if identity == "" {
		identity = strings.TrimSpace(run.ID)
	}
	sum := sha256.Sum256([]byte("erdai-video-v1:" + identity))
	return "erdai-" + hex.EncodeToString(sum[:12])
}

func stableVideoAttemptRequestID(run runRecord, operationID string, attempt int) string {
	identity := stableVideoRequestID(run) + ":" + operationID + fmt.Sprintf(":%d", attempt)
	sum := sha256.Sum256([]byte(identity))
	return "erdai-" + hex.EncodeToString(sum[:12])
}

func (a *AgentRuntime) videoJSON(
	ctx context.Context,
	method string,
	endpoint string,
	payload any,
	requestID string,
	credential string,
) (map[string]any, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+credential)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-Client-Request-ID", requestID)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := a.doVideoRequest(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, &videoHTTPError{StatusCode: response.StatusCode}
	}
	var result map[string]any
	if err := json.NewDecoder(io.LimitReader(response.Body, maxToolBody)).Decode(&result); err != nil {
		return nil, err
	}
	return result, nil
}

func (a *AgentRuntime) doVideoRequest(request *http.Request) (*http.Response, error) {
	var client http.Client
	if a != nil && a.client != nil {
		client = *a.client
	} else {
		client = http.Client{Timeout: 30 * time.Second}
	}
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return client.Do(request)
}

func normalizeVideoTask(payload map[string]any) videoTask {
	source := payload
	if data, ok := payload["data"].(map[string]any); ok {
		source = data
	}
	var dataItem map[string]any
	if items, ok := payload["data"].([]any); ok {
		for _, item := range items {
			candidate, _ := item.(map[string]any)
			if firstVideoString(candidate, "url", "video_url", "videoUrl") != "" || objectValue(candidate, "video") != nil {
				dataItem = candidate
				break
			}
		}
	}
	video := objectValue(source, "video")
	if video == nil {
		video = objectValue(payload, "video")
	}
	if video == nil && dataItem != nil {
		video = objectValue(dataItem, "video")
	}
	outputObj := objectValue(source, "output")
	if outputObj == nil {
		outputObj = objectValue(source, "result")
	}
	id := firstVideoString(source, "request_id", "requestId", "task_id", "taskId", "id", "video_id", "videoId")
	assetURL := firstVideoString(source, "url", "video_url", "videoUrl", "output_url", "outputUrl", "result_url", "resultUrl")
	if assetURL == "" {
		assetURL = firstVideoString(video, "url", "video_url", "videoUrl")
	}
	if assetURL == "" {
		assetURL = firstVideoString(outputObj, "url", "video_url", "videoUrl", "output_url", "outputUrl")
	}
	if assetURL == "" {
		assetURL = firstVideoString(dataItem, "url", "video_url", "videoUrl")
	}
	status := normalizeVideoStatus(firstVideoString(source, "status"))
	if status == "queued" && assetURL != "" {
		status = "completed"
	}
	return videoTask{ID: id, Status: status, URL: assetURL}
}

func objectValue(source map[string]any, key string) map[string]any {
	if source == nil {
		return nil
	}
	value, _ := source[key].(map[string]any)
	return value
}

func firstVideoString(source map[string]any, keys ...string) string {
	if source == nil {
		return ""
	}
	for _, key := range keys {
		if value, ok := source[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func normalizeVideoStatus(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "completed", "succeeded", "success", "done", "finished":
		return "completed"
	case "failed", "fail", "error", "expired", "canceled", "cancelled":
		return "failed"
	case "processing", "running", "generating", "in_progress", "in-progress":
		return "in_progress"
	default:
		return "queued"
	}
}

func waitVideoPoll(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (a *AgentRuntime) downloadAndStoreVideo(
	ctx context.Context,
	providerBase string,
	rawURL string,
	requestID string,
) (agentAttachment, error) {
	return a.downloadAndStoreVideoWithKey(ctx, providerBase, rawURL, requestID, a.grokAPIKey)
}

func (a *AgentRuntime) downloadAndStoreVideoWithKey(
	ctx context.Context,
	providerBase string,
	rawURL string,
	requestID string,
	credential string,
) (agentAttachment, error) {
	assetURL, err := resolveVideoAssetURL(providerBase, rawURL)
	if err != nil {
		return agentAttachment{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL.String(), nil)
	if err != nil {
		return agentAttachment{}, err
	}
	baseURL, _ := url.Parse(providerBase)
	if sameOrigin(baseURL, assetURL) {
		request.Header.Set("Authorization", "Bearer "+credential)
		request.Header.Set("X-Client-Request-ID", requestID)
	}
	request.Header.Set("Accept", "video/mp4, application/octet-stream;q=0.9")
	response, err := a.doVideoRequest(request)
	if err != nil {
		return agentAttachment{}, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return agentAttachment{}, &videoHTTPError{StatusCode: response.StatusCode}
	}
	if response.ContentLength > maxVideoBytes {
		return agentAttachment{}, errors.New("video asset exceeds the size limit")
	}
	contentType := strings.TrimSpace(response.Header.Get("Content-Type"))
	if contentType != "" {
		mediaType, _, parseErr := mime.ParseMediaType(contentType)
		if parseErr != nil || mediaType != "video/mp4" && mediaType != "application/octet-stream" {
			return agentAttachment{}, errors.New("video asset content type is unsupported")
		}
	}
	if strings.TrimSpace(a.mediaDir) == "" {
		return agentAttachment{}, errors.New("video media directory is not configured")
	}
	if err := os.MkdirAll(a.mediaDir, 0o700); err != nil {
		return agentAttachment{}, err
	}
	id, err := randomID("video")
	if err != nil {
		return agentAttachment{}, err
	}
	name := id + ".mp4"
	temporary, err := os.CreateTemp(a.mediaDir, ".video-*.tmp")
	if err != nil {
		return agentAttachment{}, err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err = temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return agentAttachment{}, err
	}

	limited := io.LimitReader(response.Body, maxVideoBytes+1)
	prefix := make([]byte, 12)
	if _, err = io.ReadFull(limited, prefix); err == nil && !bytes.Equal(prefix[4:8], []byte("ftyp")) {
		err = errors.New("video asset is not an MP4 file")
	}
	if err == nil {
		_, err = temporary.Write(prefix)
	}
	var copied int64
	if err == nil {
		copied, err = io.Copy(temporary, limited)
	}
	if err == nil && int64(len(prefix))+copied > maxVideoBytes {
		err = errors.New("video asset exceeds the size limit")
	}
	if err == nil {
		err = temporary.Sync()
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return agentAttachment{}, err
	}
	destination := filepath.Join(a.mediaDir, name)
	if err := os.Rename(temporaryName, destination); err != nil {
		return agentAttachment{}, err
	}
	return agentAttachment{
		Kind: "video", LocalPath: mediaMountRoot + "/" + name, Name: name, MimeType: "video/mp4",
	}, nil
}

func resolveVideoAssetURL(providerBase string, raw string) (*url.URL, error) {
	base, err := url.Parse(providerBase)
	if err != nil {
		return nil, errors.New("video provider URL is invalid")
	}
	reference, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || reference.User != nil || reference.Fragment != "" {
		return nil, errors.New("video asset URL is invalid")
	}
	resolved := base.ResolveReference(reference)
	privateHTTP := resolved.Scheme == "http" && base.Scheme == "http" &&
		mgmtPrivateHost(base.Hostname()) && sameOrigin(base, resolved)
	if resolved.Host == "" || resolved.User != nil || (resolved.Scheme != "https" && !privateHTTP) {
		return nil, errors.New("video asset URL must use HTTPS or the configured private provider origin")
	}
	if resolved.Scheme == "https" && mgmtPrivateHost(resolved.Hostname()) && !sameOrigin(base, resolved) {
		return nil, errors.New("video asset URL cannot target a different private host")
	}
	return resolved, nil
}

func sameOrigin(left *url.URL, right *url.URL) bool {
	return left != nil && right != nil && strings.EqualFold(left.Scheme, right.Scheme) && strings.EqualFold(left.Host, right.Host)
}

func (a *AgentRuntime) resolveVideoCredentialForRoute(ctx context.Context, targetBase, targetModel string) string {
	policy, err := a.loadMediaPolicy(ctx)
	if err == nil {
		if candidates, cErr := a.mediaProviderCandidates(ctx, policy.MediaConnectionIDs, "video_generation"); cErr == nil {
			for _, candidate := range candidates {
				if base, bErr := secureServiceBase(candidate.Connection.APIBase); bErr == nil {
					base = normalizeProviderAPIBase(candidate.Connection.Protocol, base)
					if base == targetBase && (candidate.Model == targetModel || targetModel == "") {
						if cred := a.resolveCredential(candidate.Connection.CredentialRef, ""); cred != "" {
							return cred
						}
					}
				}
			}
		}
		if cred := a.grokCredential(policy.CredentialRef); cred != "" {
			return cred
		}
	}
	return a.grokAPIKey
}

func (a *AgentRuntime) handoffVideoPollToDurableJob(
	ctx context.Context,
	run runRecord,
	receiptID, base, model, requestID string,
	task videoTask,
	deadline time.Time,
) error {
	if a == nil || a.durableJobsDatabase() == nil {
		return errors.New("durable jobs unavailable")
	}
	nextRun := time.Now().UTC().Add(8 * time.Second).Format(time.RFC3339Nano)
	plan := map[string]any{
		"kind":        "video_poll",
		"notify":      true,
		"runId":       run.ID,
		"personaId":   strings.TrimSpace(run.PersonaID),
		"replyHandle": run.ReplyHandle,
		"receiptId":   receiptID,
		"taskId":      task.ID,
		"base":        base,
		"model":       model,
		"requestId":   requestID,
		"deadlineAt":  deadline.UTC().Format(time.RFC3339Nano),
	}
	title := "视频生成续跑: " + task.ID
	_, _, err := a.createDurableJob(ctx, durableJobCreatePayload{
		OwnerID:               firstNonEmpty(strings.TrimSpace(run.SenderRef), "system"),
		WorkspaceID:           firstNonEmpty(strings.TrimSpace(run.MemoryNamespace), "default"),
		BotID:                 firstNonEmpty(strings.TrimSpace(run.AgentInstanceID), legacyAgentInstanceID),
		SourceTransport:       run.Transport,
		SourceConversationRef: run.ConversationRef,
		SourceMessageID:       run.MessageID,
		Title:                 title,
		Goal:                  "继续追踪视频生成任务并在完成后回传成片",
		Plan:                  plan,
		NextRunAt:             nextRun,
		MaxAttempts:           100,
		IdempotencyKey:        "video_poll:" + requestID,
		StartImmediately:      boolPtr(false),
	})
	if err == nil {
		logRuntimeEvent("info", "video_async_handoff", "runId", run.ID, "taskId", task.ID, "model", model)
	}
	return err
}

func (a *AgentRuntime) executeDurableVideoPoll(ctx context.Context, job durableJobRecord) (agentReply, error) {
	started := time.Now().UTC()
	sourceRunID, _ := job.Plan["runId"].(string)
	receiptID, _ := job.Plan["receiptId"].(string)
	taskID, _ := job.Plan["taskId"].(string)
	base, _ := job.Plan["base"].(string)
	model, _ := job.Plan["model"].(string)
	requestID, _ := job.Plan["requestId"].(string)
	deadlineStr, _ := job.Plan["deadlineAt"].(string)
	if strings.TrimSpace(taskID) == "" || strings.TrimSpace(base) == "" {
		return agentReply{}, errors.New("durable video poll metadata is incomplete")
	}
	if deadlineStr != "" {
		if deadline, parseErr := time.Parse(time.RFC3339Nano, deadlineStr); parseErr == nil && time.Now().UTC().After(deadline) {
			err := errors.New("video background polling timed out")
			a.recordMediaTaskOutcome(sourceRunID, mediaKindVideo, started, toolResult{}, err)
			return agentReply{}, err
		}
	}
	credential := a.resolveVideoCredentialForRoute(ctx, base, model)
	if credential == "" {
		err := errors.New("video provider credential is unavailable")
		a.recordMediaTaskOutcome(sourceRunID, mediaKindVideo, started, toolResult{}, err)
		return agentReply{}, err
	}
	payload, err := a.videoJSON(ctx, http.MethodGet, base+"/videos/"+url.PathEscape(taskID), nil, requestID, credential)
	if err != nil {
		var statusError *videoHTTPError
		if errors.As(err, &statusError) && transientVideoStatuses[statusError.StatusCode] {
			return agentReply{}, errDurableVideoStillPending
		}
		a.recordMediaTaskOutcome(sourceRunID, mediaKindVideo, started, toolResult{}, err)
		return agentReply{}, err
	}
	task := normalizeVideoTask(payload)
	if task.ID == "" {
		task.ID = taskID
	}
	if task.Status == "failed" {
		err := errors.New("video provider reported failure")
		if receiptID != "" {
			_ = a.saveMediaReceipt(ctx, receiptID, "running", videoGenerationReceipt{
				RequestID: requestID, Phase: "failed", Base: base, Model: model, Task: task,
			})
		}
		a.recordMediaTaskOutcome(sourceRunID, mediaKindVideo, started, toolResult{}, err)
		return agentReply{}, err
	}
	if task.Status != "completed" {
		return agentReply{}, errDurableVideoStillPending
	}
	assetURL := task.URL
	if assetURL == "" {
		assetURL = base + "/videos/" + url.PathEscape(task.ID) + "/content"
	}
	attachment, err := a.downloadAndStoreVideoWithKey(ctx, base, assetURL, requestID, credential)
	if err != nil && task.ID != "" && assetURL != base+"/videos/"+url.PathEscape(task.ID)+"/content" {
		fallbackURL := base + "/videos/" + url.PathEscape(task.ID) + "/content"
		attachment, err = a.downloadAndStoreVideoWithKey(ctx, base, fallbackURL, requestID, credential)
	}
	if err != nil {
		a.recordMediaTaskOutcome(sourceRunID, mediaKindVideo, started, toolResult{}, err)
		return agentReply{}, err
	}
	encoded, _ := json.Marshal(map[string]any{"ok": true, "result": "video_generated"})
	tRes := toolResult{Content: string(encoded), Attachments: []agentAttachment{attachment}}
	if sourceRunID != "" && a != nil && a.db != nil {
		if artID, idErr := randomID("art"); idErr == nil {
			_, _ = a.db.ExecContext(ctx, `
				INSERT OR IGNORE INTO agent_task_artifacts (id, run_id, step_id, kind, name, local_path, mime_type, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			`, artID, sourceRunID, receiptID, attachment.Kind, attachment.Name, attachment.LocalPath, attachment.MimeType, time.Now().UTC().Format(time.RFC3339Nano))
		}
	}
	if receiptID != "" {
		_ = a.saveMediaReceipt(ctx, receiptID, "succeeded", videoGenerationReceipt{
			RequestID: requestID, Phase: "completed", Base: base, Model: model, Task: task, Result: &tRes,
		})
	}
	a.recordMediaTaskOutcome(sourceRunID, mediaKindVideo, started, tRes, nil)
	personaID, _ := job.Plan["personaId"].(string)
	pollRun := runRecord{
		ID:              sourceRunID,
		PersonaID:       strings.TrimSpace(personaID),
		AgentInstanceID: strings.TrimSpace(job.BotID),
		Transport:       strings.TrimSpace(job.SourceTransport),
		ConversationRef: strings.TrimSpace(job.SourceConversationRef),
	}
	if pollRun.PersonaID == "" && a != nil && a.db != nil && strings.TrimSpace(sourceRunID) != "" {
		_ = a.db.QueryRowContext(
			ctx,
			`SELECT persona_id, agent_instance_id, transport, conversation_ref FROM agent_runs WHERE id = ? LIMIT 1`,
			sourceRunID,
		).Scan(&pollRun.PersonaID, &pollRun.AgentInstanceID, &pollRun.Transport, &pollRun.ConversationRef)
	}
	var msgPolicy runtimeMessagePolicy
	if a != nil {
		_ = a.integrationConfig(ctx, "message_policy", &msgPolicy)
	}
	fallback := append([]string{"久等了，你要的视频已经生成好了。"}, videoCompletionOptions(msgPolicy)...)
	replyText := "久等了，你要的视频已经生成好了。"
	if a != nil {
		replyText = a.personaFixedReply(ctx, pollRun, "video-completion", fallback)
	}
	return agentReply{
		Text:        replyText,
		Attachments: []agentAttachment{attachment},
	}, nil
}
