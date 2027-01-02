package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type providerHTTPError struct {
	StatusCode int
	Message    string
}

const (
	defaultGrokImageAttemptTimeout = 120 * time.Second
	defaultImageAttemptTimeout     = 90 * time.Second
)

func (e *providerHTTPError) Error() string {
	return fmt.Sprintf("provider returned HTTP %d", e.StatusCode)
}

func retryableProviderError(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var responseError *providerHTTPError
	if errors.As(err, &responseError) {
		return responseError.StatusCode == http.StatusNotFound ||
			responseError.StatusCode == http.StatusRequestTimeout ||
			responseError.StatusCode == http.StatusConflict ||
			responseError.StatusCode == http.StatusTooEarly ||
			responseError.StatusCode == http.StatusTooManyRequests ||
			responseError.StatusCode >= http.StatusInternalServerError
	}
	var networkError net.Error
	return errors.As(err, &networkError)
}

func (a *AgentRuntime) chatCompletionWithFallbackKey(
	ctx context.Context,
	endpoint, apiKey string,
	payload map[string]any,
	models []string,
	startIndex, providerRetries int,
) (chatCompletion, int, error) {
	if len(models) == 0 {
		return chatCompletion{}, 0, errors.New("provider model is not configured")
	}
	if startIndex < 0 || startIndex >= len(models) {
		startIndex = 0
	}
	if providerRetries < 0 {
		providerRetries = 0
	} else if providerRetries > 4 {
		providerRetries = 4
	}
	attempts := providerRetries + 1
	var lastErr error
	lastModel := startIndex
	for attempt := 0; attempt < attempts; attempt++ {
		modelIndex := (startIndex + attempt) % len(models)
		lastModel = modelIndex
		payload["model"] = models[modelIndex]
		var completion chatCompletion
		compatPayload := sanitizeOpenAICompatPayload(payload)
		lastErr = a.postProviderJSON(ctx, endpoint, apiKey, compatPayload, &completion)
		var httpErr *providerHTTPError
		if lastErr != nil && errors.As(lastErr, &httpErr) && httpErr.StatusCode == http.StatusBadRequest && ctx.Err() == nil {
			if stripped, changed := stripReasoningContentFromPayload(compatPayload); changed {
				completion = chatCompletion{}
				lastErr = a.postProviderJSON(ctx, endpoint, apiKey, stripped, &completion)
			}
		}
		if lastErr == nil && usableChatCompletion(completion) {
			return completion, modelIndex, nil
		}
		if lastErr == nil {
			lastErr = errors.New("provider returned empty content")
			continue
		}
		if !retryableProviderError(lastErr) {
			return chatCompletion{}, modelIndex, lastErr
		}
	}
	return chatCompletion{}, lastModel, fmt.Errorf("provider attempts exhausted: %w", lastErr)
}

func (a *AgentRuntime) chatCompletionWithTargets(
	ctx context.Context,
	payload map[string]any,
	targets []runtimeProviderTarget,
	startIndex int,
	onAttempt func(runtimeProviderTarget, time.Duration, error),
) (chatCompletion, int, error) {
	if len(targets) == 0 {
		return chatCompletion{}, 0, errors.New("provider model is not configured")
	}
	if startIndex < 0 || startIndex >= len(targets) {
		startIndex = 0
	}
	lastTarget := startIndex
	var lastErr error
	totalAttempts := len(targets)
	if retries := targets[startIndex].ProviderRetries + 1; retries > totalAttempts {
		totalAttempts = retries
	}
	if totalAttempts > len(targets)+4 {
		totalAttempts = len(targets) + 4
	}
	// 401/403 is a credential/permission fault: retrying the same credential is
	// pointless, and a run must not walk every fallback burning wall-clock. One
	// hop to a target with a different credential pair is allowed; a second
	// rejected credential ends the request immediately.
	rejectedCredentials := map[string]bool{}
	degradedBases := map[string]bool{}
	triedIndices := make([]bool, len(targets))
	attempted := false
	for attempt := 0; attempt < totalAttempts; attempt++ {
		targetIndex := selectNextProviderTarget(targets, startIndex, attempt, triedIndices, rejectedCredentials, degradedBases)
		if targetIndex < 0 {
			break
		}
		triedIndices[targetIndex] = true
		target := targets[targetIndex]
		if attempted {
			if remaining, bounded := providerDeadlineRemaining(ctx); bounded && remaining < 2*time.Second {
				break
			}
		}
		lastTarget = targetIndex
		payload["model"] = target.Model
		requestContext := ctx
		cancel := func() {}
		effectiveTimeoutSeconds := target.TimeoutSeconds
		if effectiveTimeoutSeconds <= 0 {
			effectiveTimeoutSeconds = int(a.effectiveModelTimeout().Seconds())
		}
		timeout := providerAttemptTimeout(ctx, effectiveTimeoutSeconds)
		if !attempted && hasAlternateAPIBase(targets, normalizedTargetAPIBase(target)) {
			if remaining, bounded := providerDeadlineRemaining(ctx); bounded && remaining <= plainChatProviderBudget+5*time.Second {
				fairShare := max(8*time.Second, remaining/2)
				if hasHealthyAlternateAPIBase(targets, normalizedTargetAPIBase(target)) {
					fairShare = min(6*time.Second, max(4*time.Second, remaining/2))
				}
				if timeout <= 0 || timeout > fairShare {
					timeout = fairShare
				}
			}
		}
		if timeout > 0 {
			requestContext, cancel = context.WithTimeout(ctx, timeout)
		}
		attemptStarted := time.Now()
		attempted = true
		var completion chatCompletion
		emptyContent := false
		if target.Protocol == "google_gemini" {
			completion, lastErr = a.geminiGenerateContent(requestContext, target.APIBase, target.APIKey, target.Model, payload)
		} else {
			compatPayload := sanitizeOpenAICompatPayload(payload)
			endpointURL := providerEndpointURL(target.Protocol, target.APIBase, "/chat/completions")
			lastErr = a.postProviderJSON(requestContext, endpointURL, target.APIKey, compatPayload, &completion)
			var badReqErr *providerHTTPError
			if lastErr != nil && errors.As(lastErr, &badReqErr) && badReqErr.StatusCode == http.StatusBadRequest && requestContext.Err() == nil {
				if stripped, changed := stripReasoningContentFromPayload(compatPayload); changed {
					completion = chatCompletion{}
					lastErr = a.postProviderJSON(requestContext, endpointURL, target.APIKey, stripped, &completion)
				}
			}
		}
		cancel()
		if lastErr == nil && !usableChatCompletion(completion) {
			emptyContent = true
			lastErr = errors.New("provider returned empty content")
		}
		if onAttempt != nil {
			onAttempt(target, time.Since(attemptStarted), lastErr)
		}
		if lastErr == nil {
			clearEndpointDegraded(target.EndpointID)
			if target.EndpointID != "" {
				_ = a.recordProviderHealth(target.EndpointID, true, int(time.Since(attemptStarted).Milliseconds()), "")
			}
			return completion, targetIndex, nil
		}
		var httpErr *providerHTTPError
		if target.EndpointID != "" && errors.As(lastErr, &httpErr) {
			msgLower := strings.ToLower(httpErr.Message)
			if httpErr.StatusCode == http.StatusUnauthorized ||
				httpErr.StatusCode == http.StatusForbidden ||
				httpErr.StatusCode == http.StatusNotFound ||
				(httpErr.StatusCode == http.StatusTooManyRequests && (strings.Contains(msgLower, "insufficient_quota") || strings.Contains(msgLower, "insufficient account balance"))) {
				_ = a.recordProviderHealth(target.EndpointID, false, int(time.Since(attemptStarted).Milliseconds()), lastErr.Error())
			}
		}
		isPerKeyLimitOrAuth := providerAuthorizationError(lastErr) ||
			(errors.As(lastErr, &httpErr) && httpErr.StatusCode == http.StatusTooManyRequests)
		if !isPerKeyLimitOrAuth {
			if base := normalizedTargetAPIBase(target); base != "" {
				degradedBases[base] = true
			}
		}
		if errors.Is(lastErr, context.DeadlineExceeded) && ctx.Err() == nil {
			markEndpointDegraded(target.EndpointID, defaultEndpointCooldownTTL)
			continue
		}
		if emptyContent {
			continue
		}
		if providerAuthorizationError(lastErr) {
			rejectedCredentials[providerCredentialPair(target)] = true
			if len(rejectedCredentials) >= 2 || !hasAlternateCredential(targets, rejectedCredentials) {
				return chatCompletion{}, targetIndex, lastErr
			}
			continue
		}
		if !retryableProviderError(lastErr) {
			return chatCompletion{}, targetIndex, lastErr
		}
		if !errors.As(lastErr, &httpErr) || httpErr.StatusCode == http.StatusTooManyRequests || httpErr.StatusCode >= http.StatusInternalServerError {
			markEndpointDegraded(target.EndpointID, defaultEndpointCooldownTTL)
		}
		if errors.As(lastErr, &httpErr) && (httpErr.StatusCode == http.StatusTooManyRequests || httpErr.StatusCode >= http.StatusInternalServerError) && attempt+1 < totalAttempts {
			backoff := time.Duration(400*(attempt+1)) * time.Millisecond
			if backoff > 1500*time.Millisecond {
				backoff = 1500 * time.Millisecond
			}
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return chatCompletion{}, targetIndex, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return chatCompletion{}, lastTarget, fmt.Errorf("provider targets exhausted: %w", lastErr)
}

func providerCredentialPair(target runtimeProviderTarget) string {
	return strings.TrimRight(target.APIBase, "/") + "\x00" + target.APIKey
}

func normalizedTargetAPIBase(target runtimeProviderTarget) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(target.APIBase), "/"))
}

func hasAlternateAPIBase(targets []runtimeProviderTarget, currentBase string) bool {
	if currentBase == "" {
		return false
	}
	for _, target := range targets {
		if base := normalizedTargetAPIBase(target); base != "" && base != currentBase {
			return true
		}
	}
	return false
}

func hasHealthyAlternateAPIBase(targets []runtimeProviderTarget, currentBase string) bool {
	if currentBase == "" {
		return false
	}
	for _, target := range targets {
		base := normalizedTargetAPIBase(target)
		if base != "" && base != currentBase && !isEndpointDegraded(target.EndpointID) {
			return true
		}
	}
	return false
}

// selectNextProviderTarget prefers untried endpoints on a healthy distinct
// APIBase when the current host fails or times out, before retrying same-host models.
func selectNextProviderTarget(
	targets []runtimeProviderTarget,
	startIndex, attempt int,
	triedIndices []bool,
	rejectedCredentials, degradedBases map[string]bool,
) int {
	n := len(targets)
	if n == 0 {
		return -1
	}
	if attempt == 0 {
		idx := startIndex % n
		if idx < 0 {
			idx += n
		}
		if !rejectedCredentials[providerCredentialPair(targets[idx])] &&
			(!isEndpointDegraded(targets[idx].EndpointID) || !hasHealthyAlternateAPIBase(targets, normalizedTargetAPIBase(targets[idx]))) {
			return idx
		}
	}
	for offset := 1; offset <= n; offset++ {
		idx := (startIndex + offset) % n
		if triedIndices[idx] || rejectedCredentials[providerCredentialPair(targets[idx])] {
			continue
		}
		if !degradedBases[normalizedTargetAPIBase(targets[idx])] && !isEndpointDegraded(targets[idx].EndpointID) {
			return idx
		}
	}
	for offset := 1; offset <= n; offset++ {
		idx := (startIndex + offset) % n
		if triedIndices[idx] || rejectedCredentials[providerCredentialPair(targets[idx])] {
			continue
		}
		if !degradedBases[normalizedTargetAPIBase(targets[idx])] {
			return idx
		}
	}
	for offset := 1; offset <= n; offset++ {
		idx := (startIndex + offset) % n
		if !triedIndices[idx] && !rejectedCredentials[providerCredentialPair(targets[idx])] {
			return idx
		}
	}
	for offset := 0; offset < n; offset++ {
		idx := (startIndex + attempt + offset) % n
		if !rejectedCredentials[providerCredentialPair(targets[idx])] {
			return idx
		}
	}
	return -1
}

func hasAlternateCredential(targets []runtimeProviderTarget, rejected map[string]bool) bool {
	for _, target := range targets {
		if !rejected[providerCredentialPair(target)] {
			return true
		}
	}
	return false
}

// providerDeadlineRemaining reports how much of the caller's deadline is left,
// so a fallback chain never starts an attempt it cannot finish.
func providerDeadlineRemaining(ctx context.Context) (time.Duration, bool) {
	deadline, bounded := ctx.Deadline()
	if !bounded {
		return 0, false
	}
	return time.Until(deadline), true
}

// providerAttemptTimeout clips one attempt to the remaining request deadline
// so a single slow endpoint cannot consume the entire fallback budget.
func providerAttemptTimeout(ctx context.Context, timeoutSeconds int) time.Duration {
	timeout := time.Duration(timeoutSeconds) * time.Second
	remaining, bounded := providerDeadlineRemaining(ctx)
	if !bounded {
		if timeout <= 0 {
			return 0
		}
		return timeout
	}
	if timeout <= 0 || timeout > remaining {
		return max(remaining, time.Millisecond)
	}
	return timeout
}

func providerAuthorizationError(err error) bool {
	var responseError *providerHTTPError
	return errors.As(err, &responseError) &&
		(responseError.StatusCode == http.StatusUnauthorized || responseError.StatusCode == http.StatusForbidden)
}

const (
	failureClassCredential        = "credential"
	failureClassQuota             = "quota_exhausted"
	failureClassRateLimit         = "rate_limit"
	failureClassTimeout           = "timeout"
	failureClassContent           = "content"
	failureClassUpstreamDown      = "upstream_down"
	failureClassAppearanceMissing = "appearance_missing"
	failureClassNotConfigured     = "not_configured"
	failureClassUnknown           = "unknown"
)

// classifyProviderFailure maps a provider error onto one of six operational
// classes. Each class carries its own fallback policy and user phrasing, and
// the class is persisted per run for aggregated statistics.
func classifyProviderFailure(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return failureClassTimeout
	}
	var responseError *providerHTTPError
	if errors.As(err, &responseError) {
		message := strings.ToLower(strings.TrimSpace(responseError.Message))
		if strings.Contains(message, "subscription:free-usage-exhausted") ||
			strings.Contains(message, "free usage quota exceeded") ||
			strings.Contains(message, "usage quota exceeded") ||
			strings.Contains(message, "quota exhausted") {
			return failureClassQuota
		}
		switch {
		case responseError.StatusCode == http.StatusUnauthorized || responseError.StatusCode == http.StatusForbidden:
			return failureClassCredential
		case responseError.StatusCode == http.StatusTooManyRequests:
			return failureClassRateLimit
		case responseError.StatusCode == http.StatusBadRequest || responseError.StatusCode == http.StatusUnprocessableEntity:
			return failureClassContent
		case responseError.StatusCode >= http.StatusInternalServerError:
			return failureClassUpstreamDown
		}
	}
	var videoError *videoHTTPError
	if errors.As(err, &videoError) {
		switch {
		case videoError.StatusCode == http.StatusUnauthorized || videoError.StatusCode == http.StatusForbidden:
			return failureClassCredential
		case videoError.StatusCode == http.StatusTooManyRequests:
			return failureClassRateLimit
		case videoError.StatusCode >= http.StatusInternalServerError:
			return failureClassUpstreamDown
		}
	}
	var networkError net.Error
	if errors.As(err, &networkError) {
		if networkError.Timeout() {
			return failureClassTimeout
		}
		return failureClassUpstreamDown
	}
	lowerMsg := strings.ToLower(strings.TrimSpace(err.Error()))
	switch {
	case strings.Contains(lowerMsg, "appearance library") ||
		strings.Contains(lowerMsg, "identity reference") ||
		strings.Contains(lowerMsg, "appearance reference"):
		return failureClassAppearanceMissing
	case strings.Contains(lowerMsg, "not configured") ||
		strings.Contains(lowerMsg, "is disabled"):
		return failureClassNotConfigured
	}
	return failureClassUnknown
}

func providerAttemptOutcome(err error) string {
	if err == nil {
		return "succeeded"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	var responseError *providerHTTPError
	if errors.As(err, &responseError) {
		return fmt.Sprintf("http_%d", responseError.StatusCode)
	}
	if strings.Contains(strings.ToLower(err.Error()), "empty content") {
		return "empty_content"
	}
	var networkError net.Error
	if errors.As(err, &networkError) {
		return "network_error"
	}
	return "provider_error"
}

func usableChatCompletion(completion chatCompletion) bool {
	if len(completion.Choices) == 0 {
		return false
	}
	message := completion.Choices[0].Message
	return strings.TrimSpace(message.Content) != "" || len(message.ToolCalls) > 0
}

var thinkingOpenTagPattern = regexp.MustCompile(`(?i)<(think|thought|thinking)>`)

// indexASCIIFold finds the first index of ASCII lowercase needle in s without
// allocating or suffering UTF-8 byte-length drift (e.g. Turkish 'İ' -> "i\u0307").
func indexASCIIFold(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return 0
	}
	if len(s) < n {
		return -1
	}
	first := lowerNeedle[0]
	firstUpper := first
	if first >= 'a' && first <= 'z' {
		firstUpper = first - ('a' - 'A')
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		b := s[i]
		if b != first && b != firstUpper {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

// stripThinkingTags separates inline <think>/<thought>/<thinking> blocks from
// user-visible reply text across all provider drivers, including truncated tails.
func stripThinkingTags(content string) (cleaned string, extracted string) {
	if content == "" || !strings.Contains(content, "<") {
		return content, ""
	}
	var out strings.Builder
	var thoughts []string
	cursor := 0
	for cursor < len(content) {
		loc := thinkingOpenTagPattern.FindStringSubmatchIndex(content[cursor:])
		if loc == nil {
			out.WriteString(content[cursor:])
			break
		}
		openStart := cursor + loc[0]
		openEnd := cursor + loc[1]
		tagName := strings.ToLower(content[cursor+loc[2] : cursor+loc[3]])
		closeTag := "</" + tagName + ">"
		closeRel := indexASCIIFold(content[openEnd:], closeTag)
		if closeRel >= 0 {
			out.WriteString(content[cursor:openStart])
			inner := strings.TrimSpace(content[openEnd : openEnd+closeRel])
			if inner != "" {
				thoughts = append(thoughts, inner)
			}
			cursor = openEnd + closeRel + len(closeTag)
			continue
		}
		// Handle max_tokens truncation inside an opening thinking block when no
		// visible text preceded it.
		if strings.TrimSpace(out.String()) == "" && strings.TrimSpace(content[cursor:openStart]) == "" {
			if tail := strings.TrimSpace(content[openEnd:]); tail != "" {
				thoughts = append(thoughts, tail)
			}
			break
		}
		out.WriteString(content[cursor:openEnd])
		cursor = openEnd
	}
	if len(thoughts) == 0 {
		return content, ""
	}
	return strings.TrimSpace(out.String()), strings.Join(thoughts, "\n")
}

// normalizeChatCompletion unifies thinking fields across OpenAI-compatible,
// reasoning, and Gemini adapters before downstream routing or JSON parsing.
func normalizeChatCompletion(completion *chatCompletion) {
	if completion == nil {
		return
	}
	for i := range completion.Choices {
		msg := &completion.Choices[i].Message
		if strings.TrimSpace(msg.ReasoningContent) == "" && strings.TrimSpace(msg.Reasoning) != "" {
			msg.ReasoningContent = strings.TrimSpace(msg.Reasoning)
		}
		msg.Reasoning = ""
		cleaned, extracted := stripThinkingTags(msg.Content)
		msg.Content = cleaned
		if extracted != "" && strings.TrimSpace(msg.ReasoningContent) == "" {
			msg.ReasoningContent = extracted
		}
	}
}

// sanitizeOpenAICompatPayload strips Gemini-native top-level thought_signature
// fields if a fallback routes a Gemini-generated tool turn into an OpenAI-compat
// endpoint, preserves standard reasoning_content and extra_content by default,
// and ensures tool_calls[].type defaults to "function".
func sanitizeOpenAICompatPayload(payload map[string]any) map[string]any {
	if payload == nil {
		return nil
	}
	rawMessages, ok := payload["messages"].([]map[string]any)
	if !ok {
		return payload
	}
	needsCopy := false
	for _, msg := range rawMessages {
		if _, exists := msg["thought_signature"]; exists {
			needsCopy = true
			break
		}
		if calls, ok := msg["tool_calls"].([]chatToolCall); ok {
			for _, call := range calls {
				if call.ThoughtSignature != "" || strings.TrimSpace(call.Type) == "" {
					needsCopy = true
					break
				}
			}
		}
		if needsCopy {
			break
		}
	}
	if !needsCopy {
		return payload
	}
	clonedPayload := make(map[string]any, len(payload))
	for k, v := range payload {
		clonedPayload[k] = v
	}
	clonedMsgs := make([]map[string]any, len(rawMessages))
	for i, msg := range rawMessages {
		clonedMsg := make(map[string]any, len(msg))
		for k, v := range msg {
			if k == "thought_signature" {
				continue
			}
			if k == "tool_calls" {
				if calls, ok := v.([]chatToolCall); ok {
					cleanCalls := make([]chatToolCall, len(calls))
					for j, call := range calls {
						call.ThoughtSignature = ""
						if strings.TrimSpace(call.Type) == "" {
							call.Type = "function"
						}
						cleanCalls[j] = call
					}
					clonedMsg[k] = cleanCalls
					continue
				}
			}
			clonedMsg[k] = v
		}
		clonedMsgs[i] = clonedMsg
	}
	clonedPayload["messages"] = clonedMsgs
	return clonedPayload
}

// stripReasoningContentFromPayload removes assistant reasoning_content fields on
// HTTP 400 retry for OpenAI-compatible gateways that reject non-standard history keys.
func stripReasoningContentFromPayload(payload map[string]any) (map[string]any, bool) {
	if payload == nil {
		return nil, false
	}
	rawMessages, ok := payload["messages"].([]map[string]any)
	if !ok {
		return payload, false
	}
	hasReasoning := false
	for _, msg := range rawMessages {
		if _, exists := msg["reasoning_content"]; exists {
			hasReasoning = true
			break
		}
	}
	if !hasReasoning {
		return payload, false
	}
	clonedPayload := make(map[string]any, len(payload))
	for k, v := range payload {
		clonedPayload[k] = v
	}
	clonedMsgs := make([]map[string]any, len(rawMessages))
	for i, msg := range rawMessages {
		clonedMsg := make(map[string]any, len(msg))
		for k, v := range msg {
			if k == "reasoning_content" {
				continue
			}
			clonedMsg[k] = v
		}
		clonedMsgs[i] = clonedMsg
	}
	clonedPayload["messages"] = clonedMsgs
	return clonedPayload, true
}

func (a *AgentRuntime) multimodalUserContent(ctx context.Context, message string, attachments []transportAttachment, policy documentPolicy) any {
	if len(attachments) == 0 {
		return message
	}
	parts := []map[string]any{{"type": "text", "text": message}}
	for _, attachment := range attachments {
		if attachment.Kind == "image" && policy.ImageUnderstandingEnabled && (strings.TrimSpace(attachment.SourceURL) != "" || strings.TrimSpace(attachment.LocalPath) != "") {
			imageURL := attachment.SourceURL
			if data, mimeType, err := a.readLocalMedia(attachment.LocalPath, maxImageBytes); err == nil {
				imageURL = "data:" + firstNonEmpty(attachment.MimeType, mimeType) + ";base64," + base64.StdEncoding.EncodeToString(data)
			}
			if strings.TrimSpace(imageURL) == "" {
				continue
			}
			// QQ/CDN attachment URLs are often short-lived or inaccessible to the
			// upstream model. Inline a bounded copy when Core can fetch it safely.
			if !strings.HasPrefix(imageURL, "data:") {
				if dataURL, err := a.inboundImageDataURL(ctx, imageURL, policy); err == nil {
					imageURL = dataURL
				}
			}
			parts = append(parts, map[string]any{
				"type": "image_url",
				"image_url": map[string]string{
					"url": imageURL, "detail": "auto",
				},
			})
			continue
		}
		if attachment.Kind == "file" && policy.Enabled && documentAllowed(documentExtension(attachment.Name), policy) {
			parts = append(parts, map[string]any{"type": "text", "text": fmt.Sprintf(
				"当前消息包含附件 %s（%s）。需要读取内容时调用 read_document，attachmentId 使用 %s。",
				attachment.Name, documentExtension(attachment.Name), attachment.ID,
			)})
		}
	}
	if len(parts) == 1 {
		return message
	}
	return parts
}

func (a *AgentRuntime) readLocalMedia(localPath string, limit int64) ([]byte, string, error) {
	if a == nil || strings.TrimSpace(a.mediaDir) == "" || limit <= 0 {
		return nil, "", errors.New("local media path is invalid")
	}
	trimmed := strings.TrimSpace(localPath)
	if trimmed == "" {
		return nil, "", errors.New("local media path is invalid")
	}
	var rel string
	slashPath := filepath.ToSlash(trimmed)
	switch {
	case strings.HasPrefix(slashPath, mediaMountRoot+"/"):
		rel = filepath.Clean(filepath.FromSlash(strings.TrimPrefix(slashPath, mediaMountRoot+"/")))
	case !strings.ContainsAny(trimmed, "/\\"):
		rel = filepath.Clean(trimmed)
	default:
		absMedia, err1 := filepath.Abs(a.mediaDir)
		absLocal, err2 := filepath.Abs(trimmed)
		if err1 != nil || err2 != nil {
			return nil, "", errors.New("local media path is invalid")
		}
		relVal, err := filepath.Rel(absMedia, absLocal)
		if err != nil {
			return nil, "", errors.New("local media path is invalid")
		}
		rel = relVal
	}
	if rel == "" || rel == "." || !filepath.IsLocal(rel) {
		return nil, "", errors.New("local media path is invalid")
	}
	root, err := os.OpenRoot(a.mediaDir)
	if err != nil {
		return nil, "", errors.New("local media is unavailable")
	}
	defer root.Close()
	file, err := root.Open(rel)
	if err != nil {
		return nil, "", errors.New("local media is unavailable")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, "", errors.New("local media is unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) == 0 || int64(len(data)) > limit {
		return nil, "", errors.New("local media is unavailable")
	}
	mimeType := http.DetectContentType(data)
	return data, mimeType, nil
}

func (a *AgentRuntime) inboundRunImageReference(ctx context.Context, run runRecord) (string, error) {
	policy := a.documentPolicy()
	for _, attachment := range run.Attachments {
		if strings.ToLower(strings.TrimSpace(attachment.Kind)) != "image" {
			continue
		}
		if data, detectedMime, err := a.readLocalMedia(attachment.LocalPath, maxImageBytes); err == nil {
			mimeType := firstNonEmpty(strings.TrimSpace(attachment.MimeType), detectedMime)
			return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
		}
		if sourceURL := strings.TrimSpace(attachment.SourceURL); sourceURL != "" {
			if dataURL, err := a.inboundImageDataURL(ctx, sourceURL, policy); err == nil {
				return dataURL, nil
			}
		}
	}
	return "", errors.New("inbound image is unavailable")
}

func (a *AgentRuntime) inboundImageDataURL(ctx context.Context, rawURL string, policy documentPolicy) (string, error) {
	allowLoopback := a != nil && a.webFetchAllowLoopbackForTest
	endpoint, err := validateSafePublicURLSyntax(rawURL, allowLoopback)
	if err != nil {
		return "", err
	}
	if a != nil && a.client != nil && a.client.Transport != nil {
		if _, ok := a.client.Transport.(*http.Transport); !ok {
			if _, err := validateSafePublicURL(ctx, endpoint.String(), allowLoopback); err != nil {
				return "", err
			}
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return "", err
	}
	timeout := 20 * time.Second
	if a != nil && a.client != nil && a.client.Timeout > 0 {
		timeout = a.client.Timeout
	}
	client := a.safePublicHTTPClient(timeout)
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("inbound image download returned HTTP %d", response.StatusCode)
	}
	limit := int64(maxImageBytes)
	if policy.MaxFileMB > 0 && int64(policy.MaxFileMB)*1024*1024 < limit {
		limit = int64(policy.MaxFileMB) * 1024 * 1024
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(data) == 0 || int64(len(data)) > limit {
		return "", errors.New("inbound image is empty or too large")
	}
	mimeType := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
	if !strings.HasPrefix(mimeType, "image/") {
		mimeType = http.DetectContentType(data)
	}
	if !strings.HasPrefix(mimeType, "image/") {
		return "", errors.New("inbound attachment is not an image")
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func hasReadableDocumentAttachment(attachments []transportAttachment, policy documentPolicy) bool {
	for _, attachment := range attachments {
		if attachment.Kind == "file" && documentAllowed(documentExtension(attachment.Name), policy) {
			return true
		}
	}
	return false
}
