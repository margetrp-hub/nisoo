package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	patchSidecarRequestTimeout  = 300 * time.Millisecond
	defaultEndpointCooldownTTL  = 90 * time.Second
)

var (
	endpointCooldownMu    sync.RWMutex
	endpointCooldownUntil = map[string]time.Time{}

	patchRouteMicroCacheMu sync.RWMutex
	patchRouteMicroCache   = map[string]patchRouteCacheEntry{}
)

type patchRouteCacheEntry struct {
	result    patchSidecarClassification
	expiresAt time.Time
}

const patchRouteMicroCacheTTL = 6 * time.Second

func lookupPatchRouteMicroCache(key string) (patchSidecarClassification, bool) {
	now := time.Now()
	patchRouteMicroCacheMu.RLock()
	entry, ok := patchRouteMicroCache[key]
	patchRouteMicroCacheMu.RUnlock()
	if !ok || now.After(entry.expiresAt) {
		return patchSidecarClassification{}, false
	}
	return entry.result, true
}

func storePatchRouteMicroCache(key string, res patchSidecarClassification) {
	now := time.Now()
	patchRouteMicroCacheMu.Lock()
	if len(patchRouteMicroCache) >= 128 {
		for k, v := range patchRouteMicroCache {
			if now.After(v.expiresAt) {
				delete(patchRouteMicroCache, k)
			}
		}
		if len(patchRouteMicroCache) >= 128 {
			var oldestKey string
			var oldestExp time.Time
			for k, v := range patchRouteMicroCache {
				if oldestKey == "" || v.expiresAt.Before(oldestExp) {
					oldestKey = k
					oldestExp = v.expiresAt
				}
			}
			if oldestKey != "" {
				delete(patchRouteMicroCache, oldestKey)
			}
		}
	}
	patchRouteMicroCache[key] = patchRouteCacheEntry{result: res, expiresAt: now.Add(patchRouteMicroCacheTTL)}
	patchRouteMicroCacheMu.Unlock()
}

func markEndpointDegraded(endpointID string, ttl time.Duration) {
	id := strings.TrimSpace(endpointID)
	if id == "" || ttl <= 0 {
		return
	}
	endpointCooldownMu.Lock()
	endpointCooldownUntil[id] = time.Now().Add(ttl)
	endpointCooldownMu.Unlock()
}

func clearEndpointDegraded(endpointID string) {
	id := strings.TrimSpace(endpointID)
	if id == "" {
		return
	}
	endpointCooldownMu.Lock()
	delete(endpointCooldownUntil, id)
	endpointCooldownMu.Unlock()
}

func isEndpointDegraded(endpointID string) bool {
	id := strings.TrimSpace(endpointID)
	if id == "" {
		return false
	}
	endpointCooldownMu.RLock()
	until, ok := endpointCooldownUntil[id]
	endpointCooldownMu.RUnlock()
	if !ok {
		return false
	}
	if time.Now().After(until) {
		clearEndpointDegraded(id)
		return false
	}
	return true
}

func resetEndpointCooldownsForTest() {
	endpointCooldownMu.Lock()
	endpointCooldownUntil = map[string]time.Time{}
	endpointCooldownMu.Unlock()
}

var patchSidecarHTTPClient = &http.Client{
	Timeout: 500 * time.Millisecond,
	Transport: &http.Transport{
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     90 * time.Second,
	},
}

type patchSidecarRequest struct {
	Text    string `json:"text"`
	Context string `json:"context,omitempty"`
}

type patchSidecarClassification struct {
	Label                 string             `json:"label"`
	Confidence            float64            `json:"confidence"`
	Scores                map[string]float64 `json:"scores"`
	Emotion               string             `json:"emotion,omitempty"`
	EmotionConfidence     float64            `json:"emotion_confidence,omitempty"`
	EmotionScores         map[string]float64 `json:"emotion_scores,omitempty"`
	Social                string             `json:"social,omitempty"`
	SocialConfidence      float64            `json:"social_confidence,omitempty"`
	SocialScores          map[string]float64 `json:"social_scores,omitempty"`
	MemoryWorth           string             `json:"memory_worth,omitempty"`
	MemoryWorthConfidence float64            `json:"memory_worth_confidence,omitempty"`
	MemoryWorthScores     map[string]float64 `json:"memory_worth_scores,omitempty"`
}

func patchSidecarBaseURL() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("ERDAI_PATCH_SIDECAR_URL")), "/")
}

func (a *AgentRuntime) callPatchSidecarClassify(ctx context.Context, path, text string) (patchSidecarClassification, bool) {
	return a.callPatchSidecarClassifyWithContext(ctx, path, text, "")
}

func (a *AgentRuntime) callPatchSidecarClassifyWithContext(ctx context.Context, path, text, prevContext string) (patchSidecarClassification, bool) {
	baseURL := patchSidecarBaseURL()
	text = strings.TrimSpace(text)
	key := strings.TrimSpace(os.Getenv("ERDAI_LOCAL_SEMANTIC_KEY"))
	if baseURL == "" || text == "" || key == "" {
		return patchSidecarClassification{}, false
	}
	prev := strings.TrimSpace(prevContext)
	cacheKey := ""
	if path == "/v1/route" {
		keyHash := sha256.Sum256([]byte(key))
		cacheKey = string(keyHash[:]) + baseURL + "\x00" + prev + "\x00" + text
		if cached, ok := lookupPatchRouteMicroCache(cacheKey); ok {
			return cached, true
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, patchSidecarRequestTimeout)
	defer cancel()

	body, err := json.Marshal(patchSidecarRequest{Text: text, Context: prev})
	if err != nil {
		return patchSidecarClassification{}, false
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+path, bytes.NewReader(body))
	if err != nil {
		return patchSidecarClassification{}, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := patchSidecarHTTPClient.Do(req)
	if err != nil {
		return patchSidecarClassification{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return patchSidecarClassification{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return patchSidecarClassification{}, false
	}
	var out patchSidecarClassification
	if err := json.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.Label) == "" {
		return patchSidecarClassification{}, false
	}
	if cacheKey != "" {
		storePatchRouteMicroCache(cacheKey, out)
	}
	return out, true
}

func (a *AgentRuntime) classifyMessageRoute(ctx context.Context, text string) (patchSidecarClassification, bool) {
	return a.callPatchSidecarClassify(ctx, "/v1/route", text)
}

func (a *AgentRuntime) classifyMessageRouteWithContext(ctx context.Context, prevContext, text string) (patchSidecarClassification, bool) {
	return a.callPatchSidecarClassifyWithContext(ctx, "/v1/route", text, prevContext)
}

func (a *AgentRuntime) evaluateHumanReplyGuard(ctx context.Context, reply string) (patchSidecarClassification, bool) {
	return a.callPatchSidecarClassify(ctx, "/v1/guard", reply)
}

func (a *AgentRuntime) evaluateHumanReplyGuardWithContext(ctx context.Context, guardContext, reply string) (patchSidecarClassification, bool) {
	return a.callPatchSidecarClassifyWithContext(ctx, "/v1/guard", reply, guardContext)
}

type humanGuardContextKey struct{}

func withHumanGuardContext(ctx context.Context, guardContext string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, humanGuardContextKey{}, strings.TrimSpace(guardContext))
}

func humanGuardContextFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(humanGuardContextKey{}).(string)
	return strings.TrimSpace(v)
}

func guardPersonaDisplayName(personaID string) string {
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "xiaoman":
		return "小助理"
	case "doubao", "doubao-ai":
		return "豆包"
	case "dafeiyu":
		return "大肥鱼"
	case "hajimi":
		return "哈吉米"
	case "cmei":
		return "C妹"
	case "gmei":
		return "G妹"
	case "kmei":
		return "K妹"
	case "aqi":
		return "阿栖"
	case "luna-lab":
		return "露娜"
	default:
		trimmed := strings.TrimSpace(personaID)
		if trimmed == "" {
			return "小助理"
		}
		return trimmed
	}
}

func buildHumanGuardContext(personaID string, attachments []agentAttachment, userMessage string) string {
	attFlag := "无"
	toolFlag := "无"
	for _, att := range attachments {
		switch strings.ToLower(strings.TrimSpace(att.Kind)) {
		case "video":
			attFlag = "视频"
			toolFlag = "generate_video"
		case "audio":
			if attFlag == "无" {
				attFlag = "语音"
				toolFlag = "voice_tts"
			}
		case "image":
			if attFlag == "无" {
				attFlag = "图片"
				toolFlag = "generate_image"
			}
		}
	}
	userSnippet := truncateRunes(strings.TrimSpace(strings.ReplaceAll(userMessage, "\n", " ")), 72)
	return "角色=" + guardPersonaDisplayName(personaID) + " | 附件=" + attFlag + " | 工具=" + toolFlag + " | 用户=" + userSnippet
}

type patchRouteCheckedContextKey struct{}

func withPatchRouteSkippedCheck(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, patchRouteCheckedContextKey{}, true)
}

func isPatchRouteChecked(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	checked, _ := ctx.Value(patchRouteCheckedContextKey{}).(bool)
	return checked
}

func isHumanGuardIdentityLeak(guard patchSidecarClassification) bool {
	return guard.Label == "ai_identity_leak" && guard.Confidence >= 0.50
}

func isHumanGuardIdentityLeakForMessage(message string, guard patchSidecarClassification) bool {
	if isHumanGuardIdentityLeak(guard) {
		return true
	}
	trimmed := strings.TrimSpace(message)
	return (identityQuestionPattern.MatchString(trimmed) || isSelfInfraProbeMessage(trimmed)) &&
		guard.Scores["ai_identity_leak"] >= 0.35
}

func isHumanGuardSlop(guard patchSidecarClassification) bool {
	return guard.Label == "robotic_service_slop" && guard.Confidence >= 0.75
}

func isHumanGuardUnbackedOrOOC(guard patchSidecarClassification) bool {
	return guard.Label == "unbacked_or_ooc" && guard.Confidence >= 0.72
}

func patchRouteDetectedEmotion(route patchSidecarClassification) string {
	if route.EmotionConfidence < 0.60 {
		return ""
	}
	switch strings.TrimSpace(route.Emotion) {
	case "happy", "sad_tired", "annoyed_anxious", "playful_tease":
		return strings.TrimSpace(route.Emotion)
	default:
		return ""
	}
}

func isPatchRouteGroupEngage(route patchSidecarClassification) bool {
	return route.Social == "group_engage" && route.SocialConfidence >= 0.62
}

func isPatchRouteCorrection(route patchSidecarClassification) bool {
	return route.Social == "correction" && route.SocialConfidence >= 0.62
}

func isPatchRouteMemoryWorthSave(route patchSidecarClassification) bool {
	if strings.TrimSpace(route.MemoryWorth) != "" {
		return route.MemoryWorth == "save" && route.MemoryWorthConfidence >= 0.55
	}
	return isPatchRoutePersonaMemory(route) && route.Confidence >= 0.65
}

type patchRunIDContextKey struct{}

func withPatchRunID(ctx context.Context, runID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, patchRunIDContextKey{}, strings.TrimSpace(runID))
}

func patchRunIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	runID, _ := ctx.Value(patchRunIDContextKey{}).(string)
	return strings.TrimSpace(runID)
}

func applyPatchChitchatLightModelRoute(
	decision *nativeRouteDecision,
	selectedModel **string,
	preferredEndpointID string,
) (bool, string, string) {
	if decision == nil || decision.Selected == nil || decision.Lane != "chat" || decision.Selected.Endpoint.ExecutionKind != "llm" {
		return false, "", ""
	}
	current := *decision.Selected
	currentCost := current.Endpoint.InputCostPerMillion*3 + current.Endpoint.OutputCostPerMillion
	preferred := strings.TrimSpace(preferredEndpointID)
	pickIdx := -1
	if preferred != "" {
		if preferred == current.Endpoint.ID {
			return false, "", ""
		}
		for idx, fb := range decision.Fallbacks {
			if fb.Endpoint.ID == preferred && fb.Endpoint.ExecutionKind == "llm" && fb.Endpoint.Health != "unhealthy" && !isEndpointDegraded(fb.Endpoint.ID) {
				pickIdx = idx
				break
			}
		}
	}
	if pickIdx < 0 {
		bestCost := currentCost
		for idx, fb := range decision.Fallbacks {
			if fb.Endpoint.ExecutionKind != "llm" || fb.Endpoint.Health == "unhealthy" || isEndpointDegraded(fb.Endpoint.ID) {
				continue
			}
			fbCost := fb.Endpoint.InputCostPerMillion*3 + fb.Endpoint.OutputCostPerMillion
			if fbCost < bestCost {
				bestCost = fbCost
				pickIdx = idx
			}
		}
	}
	if pickIdx < 0 {
		return false, "", ""
	}
	picked := decision.Fallbacks[pickIdx]
	newFallbacks := make([]nativeRouteCandidate, 0, len(decision.Fallbacks))
	newFallbacks = append(newFallbacks, current)
	for idx, fb := range decision.Fallbacks {
		if idx != pickIdx {
			newFallbacks = append(newFallbacks, fb)
		}
	}
	decision.Selected = &picked
	decision.Fallbacks = newFallbacks
	decision.Explanation = strings.TrimSpace(decision.Explanation + " [patch_chitchat_light_model]")
	if selectedModel != nil {
		newModel := picked.Endpoint.Model
		*selectedModel = &newModel
	}
	return true, current.Endpoint.ID, picked.Endpoint.ID
}

func isPatchRouteChitchat(route patchSidecarClassification) bool {
	if route.Label != "chitchat_noise" {
		return false
	}
	if route.Confidence >= 0.70 {
		return true
	}
	return route.Confidence >= 0.55 &&
		route.Scores["general_qa_tech"] < 0.30 &&
		route.Scores["writing_task"] < 0.20
}

func isPatchRouteTaskOrQA(route patchSidecarClassification) bool {
	if isPatchRouteChitchat(route) {
		return false
	}
	if (route.Label == "general_qa_tech" || route.Label == "writing_task") && route.Confidence >= 0.45 {
		return true
	}
	return route.Scores["general_qa_tech"]+route.Scores["writing_task"] >= 0.50
}

func isPatchRoutePersonaMemory(route patchSidecarClassification) bool {
	if isPatchRouteChitchat(route) {
		return false
	}
	if route.Label == "persona_memory" && route.Confidence >= 0.45 {
		return true
	}
	return route.Scores["persona_memory"] >= 0.50
}

func isPatchRouteVisualMedia(route patchSidecarClassification) bool {
	if isPatchRouteChitchat(route) {
		return false
	}
	if route.Label == "visual_create_media" && route.Confidence >= 0.50 {
		return true
	}
	return route.Scores["visual_create_media"] >= 0.55
}

func isPatchRouteVoicePerformance(route patchSidecarClassification) bool {
	if isPatchRouteChitchat(route) {
		return false
	}
	if route.Label == "voice_performance" && route.Confidence >= 0.50 {
		return true
	}
	return route.Scores["voice_performance"] >= 0.55
}

func isPatchRoutePersonaMemoryContext(ctx context.Context) bool {
	route, ok := patchRouteClassificationFromContext(ctx)
	return ok && isPatchRoutePersonaMemory(route)
}

func isPatchRouteVisualMediaContext(ctx context.Context) bool {
	route, ok := patchRouteClassificationFromContext(ctx)
	return ok && isPatchRouteVisualMedia(route)
}

func isPatchRouteVoicePerformanceContext(ctx context.Context) bool {
	route, ok := patchRouteClassificationFromContext(ctx)
	return ok && isPatchRouteVoicePerformance(route)
}

type cachedRunRouteEntry struct {
	route     patchSidecarClassification
	expiresAt time.Time
}

var (
	runRouteCacheMu sync.RWMutex
	runRouteCache   = map[string]cachedRunRouteEntry{}
)

func cacheRunPatchRoute(runID string, route patchSidecarClassification) {
	id := strings.TrimSpace(runID)
	if id == "" || strings.TrimSpace(route.Label) == "" {
		return
	}
	now := time.Now()
	runRouteCacheMu.Lock()
	if len(runRouteCache) >= 256 {
		for k, v := range runRouteCache {
			if now.After(v.expiresAt) {
				delete(runRouteCache, k)
			}
		}
		if len(runRouteCache) >= 256 {
			var oldestKey string
			var oldestExp time.Time
			for k, v := range runRouteCache {
				if oldestKey == "" || v.expiresAt.Before(oldestExp) {
					oldestKey = k
					oldestExp = v.expiresAt
				}
			}
			if oldestKey != "" {
				delete(runRouteCache, oldestKey)
			}
		}
	}
	runRouteCache[id] = cachedRunRouteEntry{
		route:     route,
		expiresAt: now.Add(5 * time.Minute),
	}
	runRouteCacheMu.Unlock()
}

func lookupRunPatchRoute(runID string) (patchSidecarClassification, bool) {
	id := strings.TrimSpace(runID)
	if id == "" {
		return patchSidecarClassification{}, false
	}
	runRouteCacheMu.RLock()
	entry, ok := runRouteCache[id]
	runRouteCacheMu.RUnlock()
	if !ok || time.Now().After(entry.expiresAt) {
		return patchSidecarClassification{}, false
	}
	return entry.route, true
}

func patchRouteForContextOrRun(ctx context.Context, runID string) (patchSidecarClassification, bool) {
	if route, ok := patchRouteClassificationFromContext(ctx); ok {
		return route, true
	}
	return lookupRunPatchRoute(runID)
}

type patchRouteChitchatContextKey struct{}

type patchRouteClassificationContextKey struct{}

type patchRouteState struct {
	Route patchSidecarClassification
	OK    bool
}

func withPatchRouteClassification(ctx context.Context, route patchSidecarClassification, ok bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, patchRouteClassificationContextKey{}, patchRouteState{Route: route, OK: ok})
}

func patchRouteClassificationFromContext(ctx context.Context) (patchSidecarClassification, bool) {
	if ctx == nil {
		return patchSidecarClassification{}, false
	}
	state, ok := ctx.Value(patchRouteClassificationContextKey{}).(patchRouteState)
	if !ok || !state.OK {
		return patchSidecarClassification{}, false
	}
	return state.Route, true
}

func withPatchRouteChitchat(ctx context.Context, chitchat bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, patchRouteChitchatContextKey{}, chitchat)
}

func isPatchRouteChitchatContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	chitchat, _ := ctx.Value(patchRouteChitchatContextKey{}).(bool)
	return chitchat
}
