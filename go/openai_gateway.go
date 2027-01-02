package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const mobileOwnerSenderRef = "mobile-owner"

type streamEventSinkKey struct{}

// streamEventSink carries real-time streaming token deltas and tool status
// updates from inner provider/tool loops back to HTTP/SSE gateways.
type streamEventSink struct {
	OnDelta  func(delta string)
	OnStatus func(status string)
	OnTool   func(evt streamToolEvent)
}

func withStreamEventSink(ctx context.Context, sink *streamEventSink) context.Context {
	if sink == nil {
		return withoutStreamEventSink(ctx)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, streamEventSinkKey{}, sink)
}

func withoutStreamEventSink(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, streamEventSinkKey{}, (*streamEventSink)(nil))
}

func streamEventSinkFromContext(ctx context.Context) *streamEventSink {
	if ctx == nil {
		return nil
	}
	sink, _ := ctx.Value(streamEventSinkKey{}).(*streamEventSink)
	return sink
}

// streamingThinkFilter strips <think>/<thought>/<thinking> blocks incrementally
// during live SSE streaming without leaking partial tag prefixes.
type streamingThinkFilter struct {
	buf        strings.Builder
	inThink    bool
	closingTag string
}

var thinkTagPairs = []struct {
	open  string
	close string
}{
	{"<thinking>", "</thinking>"},
	{"<thought>", "</thought>"},
	{"<think>", "</think>"},
	{"[thought:", "]"},
	{"[thought：", "]"},
	{"[inner:", "]"},
	{"[心声:", "]"},
	{"[心声：", "]"},
	{"【心声：", "】"},
	{"【心声:", "】"},
}

// asciiToLower lowercases ASCII A-Z without allocating when no uppercase bytes
// are present and without ever changing byte length (immune to Unicode İ drift).
func asciiToLower(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := make([]byte, len(s))
			copy(b, s[:i])
			for j := i; j < len(s); j++ {
				c := s[j]
				if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
				}
				b[j] = c
			}
			return string(b)
		}
	}
	return s
}

func indexCaseInsensitive(haystack, needle string) int {
	if needle == "" || len(haystack) < len(needle) {
		return -1
	}
	return strings.Index(asciiToLower(haystack), needle)
}

func trailingTagPrefixCut(s, lowerS string) int {
	best := len(s)
	for _, startMarker := range []string{"<", "[", "【"} {
		lastIdx := strings.LastIndex(s, startMarker)
		if lastIdx < 0 || lastIdx >= best {
			continue
		}
		tail := lowerS[lastIdx:]
		if len(tail) > 16 {
			continue
		}
		for _, pair := range thinkTagPairs {
			if strings.HasPrefix(pair.open, tail) {
				best = lastIdx
				break
			}
		}
	}
	return best
}

func (f *streamingThinkFilter) Push(chunk string) string {
	if chunk == "" {
		return ""
	}
	// Zero-allocation fast-path for ordinary streamed tokens when not inside a
	// thinking block and no partial buffer or tag-opener character is present.
	if !f.inThink && f.buf.Len() == 0 && !strings.ContainsAny(chunk, "<[【") {
		return chunk
	}
	f.buf.WriteString(chunk)
	var out strings.Builder
	for {
		cur := f.buf.String()
		if cur == "" {
			break
		}
		if f.inThink {
			idx := indexCaseInsensitive(cur, f.closingTag)
			if idx >= 0 {
				rest := cur[idx+len(f.closingTag):]
				f.buf.Reset()
				f.buf.WriteString(rest)
				f.inThink = false
				f.closingTag = ""
				continue
			}
			// Keep only from the last tag-close prefix onward so split closing tags are caught
			// without holding arbitrary multibyte text inside thinking state.
			if len(f.closingTag) > 1 {
				if lastOpen := strings.LastIndexByte(cur, f.closingTag[0]); lastOpen >= 0 && len(cur)-lastOpen < len(f.closingTag) {
					f.buf.Reset()
					f.buf.WriteString(cur[lastOpen:])
				} else {
					f.buf.Reset()
				}
			} else {
				f.buf.Reset()
			}
			break
		}

		if !strings.ContainsAny(cur, "<[【") {
			out.WriteString(cur)
			f.buf.Reset()
			break
		}
		lowerCur := asciiToLower(cur)
		earliestIdx := -1
		matchedOpen := ""
		matchedClose := ""
		for _, pair := range thinkTagPairs {
			if len(lowerCur) < len(pair.open) {
				continue
			}
			if idx := strings.Index(lowerCur, pair.open); idx >= 0 && (earliestIdx < 0 || idx < earliestIdx) {
				earliestIdx = idx
				matchedOpen = pair.open
				matchedClose = pair.close
			}
		}
		if earliestIdx >= 0 {
			if earliestIdx > 0 {
				out.WriteString(cur[:earliestIdx])
			}
			rest := cur[earliestIdx+len(matchedOpen):]
			f.buf.Reset()
			f.buf.WriteString(rest)
			f.inThink = true
			f.closingTag = matchedClose
			continue
		}

		cut := trailingTagPrefixCut(cur, lowerCur)
		if cut > 0 {
			out.WriteString(cur[:cut])
		}
		rest := cur[cut:]
		f.buf.Reset()
		f.buf.WriteString(rest)
		break
	}
	return out.String()
}

func (f *streamingThinkFilter) Flush() string {
	cur := f.buf.String()
	f.buf.Reset()
	if f.inThink || cur == "" {
		f.inThink = false
		f.closingTag = ""
		return ""
	}
	return cur
}

const (
	minMobileGatewayTokenLen = 16
	maxMobileGatewayBody     = 4 * 1024 * 1024
)

func mobileAPIToken() string {
	return strings.TrimSpace(nisooEnv("MOBILE_API_TOKEN"))
}

func setOpenAICORSHeaders(w http.ResponseWriter, r *http.Request) {
	allowedRaw := nisooEnv("OPENAI_CORS_ORIGINS")
	origin := ""
	if r != nil {
		origin = strings.TrimSpace(r.Header.Get("Origin"))
	}
	if allowedRaw == "*" {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	} else if allowedRaw != "" && origin != "" {
		for _, item := range strings.Split(allowedRaw, ",") {
			if strings.TrimSpace(item) == origin {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Add("Vary", "Origin")
				break
			}
		}
	}
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Nisoo-Admin-Token, X-Erdai-Admin-Token")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
}

func (a *AgentRuntime) openAIRequestHasAdminToken(r *http.Request) bool {
	if a == nil || r == nil || strings.TrimSpace(a.adminToken) == "" {
		return false
	}
	return tokenMatches(requestAdminToken(r), a.adminToken)
}

func (a *AgentRuntime) handleOpenAIGateway(w http.ResponseWriter, r *http.Request) bool {
	path := cleanPath(r.URL.Path)
	if path != "/v1/models" && path != "/v1/chat/completions" {
		return false
	}
	setOpenAICORSHeaders(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return true
	}

	expectedToken := mobileAPIToken()
	if len(expectedToken) < minMobileGatewayTokenLen {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": map[string]any{
				"code":    "mobile_gateway_disabled",
				"message": "ERDAI_MOBILE_API_TOKEN (>= 16 chars) is required to enable /v1 OpenAI-compatible gateway",
				"type":    "service_unavailable",
			},
		})
		return true
	}

	provided := extractOpenAIBearerToken(r.Header.Get("Authorization"))
	if !tokenMatches(provided, expectedToken) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]any{
				"code":    "invalid_api_key",
				"message": "invalid or missing bearer token",
				"type":    "authentication_error",
			},
		})
		return true
	}

	switch path {
	case "/v1/models":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": map[string]string{"message": "method not allowed"}})
			return true
		}
		a.handleOpenAIModels(w)
	case "/v1/chat/completions":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": map[string]string{"message": "method not allowed"}})
			return true
		}
		a.handleOpenAIChatCompletions(w, r)
	}
	return true
}

func (a *AgentRuntime) handleOpenAIModels(w http.ResponseWriter) {
	now := time.Now().Unix()
	models := []map[string]any{
		{
			"id":         "nisoo",
			"object":     "model",
			"created":    now,
			"owned_by":   "nisoo-core",
			"permission": []any{},
		},
	}
	if a != nil && a.configStore != nil {
		if personas, err := a.configStore.listPersonaIDsAndNames("default", 50); err == nil {
			for _, persona := range personas {
				if strings.TrimSpace(persona.ID) == "" {
					continue
				}
				models = append(models, map[string]any{
					"id":       "nisoo/" + persona.ID,
					"object":   "model",
					"created":  now,
					"owned_by": "nisoo-core",
					"name":     persona.Name,
				})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   models,
	})
}

type openAIChatCompletionRequest struct {
	Model    string               `json:"model"`
	Messages []openAIChatMsgInput `json:"messages"`
	Stream   bool                 `json:"stream"`
	User     string               `json:"user"`
}

type openAIChatMsgInput struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func (a *AgentRuntime) handleOpenAIChatCompletions(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxMobileGatewayBody+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"message": "failed to read request body"}})
		return
	}
	if len(body) > maxMobileGatewayBody {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": map[string]string{"message": "request body too large"}})
		return
	}
	var req openAIChatCompletionRequest
	if err = json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"message": "invalid JSON payload: " + err.Error()}})
		return
	}
	if len(req.Messages) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"message": "messages must be non-empty"}})
		return
	}

	isAdmin := a.openAIRequestHasAdminToken(r)
	if !req.Stream {
		reply, resolvedModel, err := a.executeMobileAssistantMessagesWithAuthority(r.Context(), req.Model, req.User, req.Messages, isAdmin)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error": map[string]any{
					"code":    "assistant_execution_failed",
					"message": err.Error(),
					"type":    "server_error",
				},
			})
			return
		}
		completionID := "chatcmpl-" + randomHexID(12)
		created := time.Now().Unix()
		writeJSON(w, http.StatusOK, map[string]any{
			"id":      completionID,
			"object":  "chat.completion",
			"created": created,
			"model":   resolvedModel,
			"choices": []any{
				map[string]any{
					"index":         0,
					"finish_reason": "stop",
					"message": map[string]any{
						"role":    "assistant",
						"content": reply.Text,
					},
				},
			},
			"usage": map[string]int{
				"prompt_tokens":     0,
				"completion_tokens": 0,
				"total_tokens":      0,
			},
		})
		return
	}

	completionID := "chatcmpl-" + randomHexID(12)
	created := time.Now().Unix()
	resolvedModel := "nisoo"
	if pid := parseMobileModelPersonaID(req.Model); pid != "" {
		resolvedModel = "nisoo/" + pid
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)

	var writeMu sync.Mutex
	var streamedCount atomic.Int64
	// Role chunk first (standard OpenAI delta stream)
	writeOpenAISSEChunk(w, completionID, created, resolvedModel, map[string]any{"role": "assistant"}, nil)
	if flusher != nil {
		flusher.Flush()
	}

	sink := &streamEventSink{
		OnDelta: func(delta string) {
			if delta == "" {
				return
			}
			streamedCount.Add(int64(utf8.RuneCountInString(delta)))
			writeMu.Lock()
			writeOpenAISSEContentChunk(w, completionID, created, resolvedModel, delta)
			if flusher != nil {
				flusher.Flush()
			}
			writeMu.Unlock()
		},
	}

	reply, resolvedModel, execErr := a.executeMobileAssistantMessagesWithAuthority(withStreamEventSink(r.Context(), sink), req.Model, req.User, req.Messages, isAdmin)
	if execErr != nil {
		writeMu.Lock()
		errChunk, _ := json.Marshal(map[string]any{"error": map[string]any{"code": "assistant_execution_failed", "message": execErr.Error()}})
		_, _ = io.WriteString(w, "data: "+string(errChunk)+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		writeMu.Unlock()
		return
	}

	// If upstream fell back to a non-streaming provider (e.g. native Gemini or tool userMessage),
	// emit the reply incrementally so clients still receive complete content.
	if streamedCount.Load() == 0 {
		runes := []rune(reply.Text)
		if len(runes) == 0 {
			writeOpenAISSEChunk(w, completionID, created, resolvedModel, map[string]any{"content": ""}, nil)
		} else {
			const chunkSize = 24
			for i := 0; i < len(runes); i += chunkSize {
				end := i + chunkSize
				if end > len(runes) {
					end = len(runes)
				}
				writeOpenAISSEChunk(w, completionID, created, resolvedModel, map[string]any{"content": string(runes[i:end])}, nil)
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	}
	stopReason := "stop"
	writeOpenAISSEChunk(w, completionID, created, resolvedModel, map[string]any{}, &stopReason)
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

type openAISSEDelta struct {
	Role    string `json:"role,omitempty"`
	Content string `json:"content,omitempty"`
}

type openAISSEChoice struct {
	Index        int            `json:"index"`
	Delta        openAISSEDelta `json:"delta"`
	FinishReason *string        `json:"finish_reason"`
}

type openAISSEChunkPayload struct {
	ID      string             `json:"id"`
	Object  string             `json:"object"`
	Created int64              `json:"created"`
	Model   string             `json:"model"`
	Choices [1]openAISSEChoice `json:"choices"`
}

var openAISSEBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 256))
	},
}

func writeOpenAISSEContentChunk(w http.ResponseWriter, id string, created int64, model, content string) {
	buf := openAISSEBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	buf.WriteString("data: ")
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(openAISSEChunkPayload{
		ID:      id,
		Object:  "chat.completion.chunk",
		Created: created,
		Model:   model,
		Choices: [1]openAISSEChoice{{
			Index: 0,
			Delta: openAISSEDelta{Content: content},
		}},
	})
	buf.WriteByte('\n')
	_, _ = w.Write(buf.Bytes())
	if buf.Cap() <= 16*1024 {
		openAISSEBufPool.Put(buf)
	}
}

func writeOpenAISSEChunk(w http.ResponseWriter, id string, created int64, model string, delta map[string]any, finishReason *string) {
	payload := map[string]any{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": created,
		"model":   model,
		"choices": []any{
			map[string]any{
				"index":         0,
				"delta":         delta,
				"finish_reason": finishReason,
			},
		},
	}
	encoded, _ := json.Marshal(payload)
	_, _ = io.WriteString(w, "data: "+string(encoded)+"\n\n")
}

func (a *AgentRuntime) handleMobileChatAPI(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxMobileGatewayBody+1))
	if err != nil {
		return coreInvalid("failed to read mobile chat payload")
	}
	if len(body) > maxMobileGatewayBody {
		return coreInvalid("mobile chat payload too large")
	}
	var payload struct {
		PersonaID   string               `json:"personaId"`
		SessionID   string               `json:"sessionId"`
		AutoWebRead *bool                `json:"autoWebRead"`
		Message     string               `json:"message"`
		Messages    []openAIChatMsgInput `json:"messages"`
		Images      []string             `json:"images"`
	}
	if err = json.Unmarshal(body, &payload); err != nil {
		return coreInvalid("invalid mobile chat JSON: " + err.Error())
	}

	messages := payload.Messages
	if len(messages) == 0 && (strings.TrimSpace(payload.Message) != "" || len(payload.Images) > 0) {
		var parts []any
		if strings.TrimSpace(payload.Message) != "" {
			parts = append(parts, map[string]any{"type": "text", "text": strings.TrimSpace(payload.Message)})
		}
		for _, img := range payload.Images {
			if strings.TrimSpace(img) != "" {
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": strings.TrimSpace(img)},
				})
			}
		}
		rawParts, _ := json.Marshal(parts)
		messages = []openAIChatMsgInput{{Role: "user", Content: rawParts}}
	}
	if len(messages) == 0 {
		return coreInvalid("message or messages is required")
	}

	var latestMobileUserText string
	for i := len(messages) - 1; i >= 0; i-- {
		if strings.EqualFold(strings.TrimSpace(messages[i].Role), "user") {
			latestMobileUserText, _ = extractOpenAIMessageContent(messages[i].Content)
			break
		}
	}
	modelName := "nisoo"
	if strings.TrimSpace(payload.PersonaID) != "" {
		modelName = "nisoo/" + strings.TrimSpace(payload.PersonaID)
	}
	var autoCaptured *companionAutoCapture
	if strings.TrimSpace(latestMobileUserText) != "" {
		autoCaptured = a.captureCompanionChatIntents(strings.TrimSpace(payload.PersonaID), strings.TrimSpace(payload.SessionID), latestMobileUserText, time.Now().UTC())
	}
	var webReadMeta map[string]any
	if (payload.AutoWebRead == nil || *payload.AutoWebRead) && strings.TrimSpace(latestMobileUserText) != "" {
		messages, webReadMeta = a.enrichMobileMessagesWithWebReader(r.Context(), messages, latestMobileUserText, nil)
	}
	reply, resolvedModel, execErr := a.executeMobileAssistantMessages(r.Context(), modelName, payload.SessionID, messages)
	if execErr != nil {
		return &coreAPIError{status: http.StatusBadGateway, code: "mobile_chat_failed", message: execErr.Error()}
	}
	activeStyleID := ""
	if id, _, _, err := a.replyStylePresetsSnapshot(); err == nil {
		activeStyleID = id
	}
	respData := map[string]any{
		"reply":         reply.Text,
		"attachments":   reply.Attachments,
		"model":         resolvedModel,
		"personaId":     parseMobileModelPersonaID(resolvedModel),
		"activeStyleId": activeStyleID,
	}
	if autoCaptured != nil {
		respData["autoCaptured"] = autoCaptured
	}
	if webReadMeta != nil {
		respData["webRead"] = webReadMeta
	}
	mgmtWriteData(w, http.StatusOK, respData)
	return nil
}

func writeNamedSSEEvent(w http.ResponseWriter, flusher http.Flusher, event string, payload any) {
	encoded, _ := json.Marshal(payload)
	_, _ = io.WriteString(w, "event: "+event+"\ndata: "+string(encoded)+"\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func (a *AgentRuntime) handleMobileChatStreamAPI(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxMobileGatewayBody+1))
	if err != nil {
		return coreInvalid("failed to read mobile chat payload")
	}
	if len(body) > maxMobileGatewayBody {
		return coreInvalid("mobile chat payload too large")
	}
	var payload struct {
		PersonaID        string               `json:"personaId"`
		SessionID        string               `json:"sessionId"`
		ProjectID        string               `json:"projectId"`
		Mode             string               `json:"mode"`
		AutonomyMode     string               `json:"autonomyMode"`
		StyleID          string               `json:"styleId"`
		StylePresetID    string               `json:"stylePresetId"`
		Persist          *bool                `json:"persist"`
		EphemeralPreview bool                 `json:"ephemeralPreview"`
		BubbleMode       *bool                `json:"bubbleMode"`
		AutoWebRead      *bool                `json:"autoWebRead"`
		PartyPersonaIds  []string             `json:"partyPersonaIds"`
		Message          string               `json:"message"`
		Messages         []openAIChatMsgInput `json:"messages"`
		Images           []string             `json:"images"`
	}
	if err = json.Unmarshal(body, &payload); err != nil {
		return coreInvalid("invalid mobile chat JSON: " + err.Error())
	}
	if strings.TrimSpace(payload.StyleID) == "" && strings.TrimSpace(payload.StylePresetID) != "" {
		payload.StyleID = strings.TrimSpace(payload.StylePresetID)
	}

	messages := payload.Messages
	if len(messages) == 0 && (strings.TrimSpace(payload.Message) != "" || len(payload.Images) > 0) {
		var parts []any
		if strings.TrimSpace(payload.Message) != "" {
			parts = append(parts, map[string]any{"type": "text", "text": strings.TrimSpace(payload.Message)})
		}
		for _, img := range payload.Images {
			if strings.TrimSpace(img) != "" {
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": strings.TrimSpace(img)},
				})
			}
		}
		rawParts, _ := json.Marshal(parts)
		messages = []openAIChatMsgInput{{Role: "user", Content: rawParts}}
	}
	if len(messages) == 0 {
		return coreInvalid("message or messages is required")
	}

	sessionID := strings.TrimSpace(payload.SessionID)
	explicitMode := strings.TrimSpace(payload.Mode)
	if explicitMode == "" && sessionID != "" && a.configStore != nil {
		if sessMeta, sErr := a.configStore.getCompanionSessionMeta(sessionID); sErr == nil && strings.TrimSpace(sessMeta.Mode) != "" {
			explicitMode = sessMeta.Mode
		}
	}
	var turnMode TurnMode
	if len(payload.PartyPersonaIds) >= 2 && normalizeTurnMode(explicitMode) == "" {
		turnMode = TurnModeChitchat
	} else {
		turnMode = resolveTurnMode(explicitMode, "private", webchatTransport, true)
	}

	execCtx := withTurnMode(r.Context(), turnMode)
	execCtx = withAutonomyMode(execCtx, normalizeAutonomyMode(payload.AutonomyMode))
	if strings.TrimSpace(payload.ProjectID) != "" {
		execCtx = withProjectIDContext(execCtx, payload.ProjectID)
	}
	stylePromptParts := []string{}
	if styleID := strings.TrimSpace(payload.StyleID); styleID != "" {
		if preset, ok := a.findAnyReplyStylePreset(styleID); ok && strings.TrimSpace(preset.Prompt) != "" {
			stylePromptParts = append(stylePromptParts, strings.TrimSpace(preset.Prompt))
		}
	}
	// TECH-DEBT M7: Inner-thought tag hint is chitchat-only; never pollute work mode replies.
	if turnMode == TurnModeChitchat && len(payload.PartyPersonaIds) < 2 {
		stylePromptParts = append(stylePromptParts, companionInnerThoughtPromptHint)
	}
	if len(stylePromptParts) > 0 {
		execCtx = withStyleOverrideContext(execCtx, strings.Join(stylePromptParts, "\n"))
	}

	// Capture latest user input before streaming for optional server-side persistence.
	var latestUserText string
	var latestUserImages []string
	for i := len(messages) - 1; i >= 0; i-- {
		if strings.EqualFold(strings.TrimSpace(messages[i].Role), "user") {
			latestUserText, latestUserImages = extractOpenAIMessageContent(messages[i].Content)
			break
		}
	}
	shouldPersist := (payload.Persist == nil || *payload.Persist) && !payload.EphemeralPreview
	if strings.TrimSpace(payload.PersonaID) == "__direct__" {
		payload.PersonaID = ""
		stylePromptParts = append(stylePromptParts, "当前处于无角色直聊模式：请使用清晰、客观、直接的中立助手语气回答，不要扮演虚拟角色或添加角色口癖。")
		execCtx = withStyleOverrideContext(execCtx, strings.Join(stylePromptParts, "\n"))
	}
	canPersistSession := shouldPersist && sessionID != "" && a.configStore != nil && a.configStore.companionSessionExists(sessionID)
	partyRoom := ""
	if payload.PartyPersonaIds != nil {
		partyRoom, err = partyRoomID(sessionID, payload.PersonaID, payload.PartyPersonaIds)
		if err != nil {
			return err
		}
		messages, err = a.configStore.partyContext(sessionID, partyRoom, messages, canPersistSession)
		if err != nil {
			return err
		}
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)

	var writeMu sync.Mutex
	var streamedCount atomic.Int64
	var collectedToolSteps []streamToolEvent
	sink := &streamEventSink{
		OnStatus: func(status string) {
			if strings.TrimSpace(status) == "" {
				return
			}
			writeMu.Lock()
			writeNamedSSEEvent(w, flusher, "status", map[string]string{"status": status, "message": status})
			writeMu.Unlock()
		},
		OnDelta: func(delta string) {
			if delta == "" {
				return
			}
			streamedCount.Add(int64(len([]rune(delta))))
			writeMu.Lock()
			writeNamedSSEEvent(w, flusher, "delta", map[string]string{"delta": delta})
			writeMu.Unlock()
		},
		OnTool: func(evt streamToolEvent) {
			writeMu.Lock()
			found := false
			for i := range collectedToolSteps {
				if collectedToolSteps[i].ID == evt.ID {
					collectedToolSteps[i] = evt
					found = true
					break
				}
			}
			if !found {
				collectedToolSteps = append(collectedToolSteps, evt)
			}
			writeNamedSSEEvent(w, flusher, "tool", evt)
			writeMu.Unlock()
		},
	}

	modelName := "nisoo"
	if strings.TrimSpace(payload.PersonaID) != "" {
		modelName = "nisoo/" + strings.TrimSpace(payload.PersonaID)
	}
	// Evaluate out-of-character [...] director commands before persisting or running LLM.
	directorState, _ := a.configStore.loadCompanionDirectorState(sessionID, strings.TrimSpace(payload.PersonaID))
	oocParsed := parseOOCDirectorDirectives(latestUserText)
	var oocNotice string
	var turnSuppressImage, turnSuppressVoice bool
	if oocParsed.HasDirectives && partyRoom == "" {
		oocApplied, oocErr := a.applyOOCDirectorDirectives(sessionID, strings.TrimSpace(payload.PersonaID), oocParsed.Directives)
		if oocErr == nil {
			directorState = oocApplied.State
			turnSuppressImage = oocApplied.TurnSuppressImage
			turnSuppressVoice = oocApplied.TurnSuppressVoice
			if len(oocApplied.Confirmations) > 0 {
				oocNotice = strings.Join(oocApplied.Confirmations, "；")
			}
			// Handle pure-OOC messages or [暂停剧情] or [重出这张图] cleanly without polluting dialogue/memory!
			if oocParsed.RemainingText == "" && len(latestUserImages) == 0 || oocApplied.PauseStory {
				replyText := oocNotice
				if oocApplied.ReadOnlyReport != "" {
					if replyText != "" {
						replyText = replyText + "\n\n" + oocApplied.ReadOnlyReport
					} else {
						replyText = oocApplied.ReadOnlyReport
					}
				}
				var oocImages []string
				var oocAttachments []agentAttachment
				if oocApplied.RedrawRequested {
					redrawPrompt := strings.TrimSpace(directorState.LastImagePrompt)
					if oocApplied.RedrawTweak != "" {
						if redrawPrompt != "" {
							redrawPrompt = redrawPrompt + "\n【本次重绘微调要求】" + oocApplied.RedrawTweak
						} else {
							redrawPrompt = oocApplied.RedrawTweak
						}
					}
					if redrawPrompt == "" {
						replyText = "当前会话还没有可重绘的上一张图片，先生成一张图片或在 `[重出这张图：描述]` 中写明画面要求吧。"
					} else {
						redrawCtx := withDirectorTurnContext(execCtx, directorTurnContext{State: directorState})
						ref := ""
						if pid := strings.TrimSpace(payload.PersonaID); pid != "" {
							if snap, sErr := a.resolveVisualAppearance(redrawCtx, runRecord{PersonaID: pid}, redrawPrompt, "image"); sErr == nil && snap.Reference != "" {
								ref = snap.Reference
							}
						}
						res, rErr := a.generateImageOnce(redrawCtx, redrawPrompt, true, ref)
						if rErr != nil {
							replyText = "重绘未完成：" + rErr.Error()
						} else if len(res.Attachments) > 0 {
							att := res.Attachments[0]
							if att.URL == "" {
								base := filepath.Base(firstNonEmpty(strings.TrimSpace(att.LocalPath), strings.TrimSpace(att.Name)))
								if base != "" && base != "." && base != ".." {
									att.URL = "/api/v1/companion/media/" + base
								}
							}
							if att.Prompt == "" {
								att.Prompt = redrawPrompt
							}
							a.recordLastSessionImage(sessionID, strings.TrimSpace(payload.PersonaID), att.Prompt, att.URL)
							directorState.LastImagePrompt = att.Prompt
							directorState.LastImageURL = att.URL
							oocAttachments = append(oocAttachments, att)
							if att.URL != "" {
								oocImages = append(oocImages, att.URL)
							}
							if oocApplied.RedrawTweak != "" {
								replyText = "已按「" + truncateRunes(oocApplied.RedrawTweak, 36) + "」微调重绘好啦～"
							} else {
								replyText = "已为你重新绘制好这张图啦～"
							}
						}
					}
				}
				if replyText == "" {
					replyText = "已收到系统指令并更新会话设定。"
				}
				writeMu.Lock()
				writeNamedSSEEvent(w, flusher, "delta", map[string]string{"delta": replyText})
				writeNamedSSEEvent(w, flusher, "done", map[string]any{
					"reply":         replyText,
					"segments":      []string{replyText},
					"mood":          "neutral",
					"moodLabel":     "系统指令",
					"ooc":           true,
					"oocNotice":     oocNotice,
					"suppressVoice": true,
					"directorState": directorState,
					"images":        oocImages,
					"attachments":   oocAttachments,
					"model":         modelName,
					"personaId":     strings.TrimSpace(payload.PersonaID),
					"sessionId":     sessionID,
					"activeStyleId": strings.TrimSpace(payload.StyleID),
				})
				writeMu.Unlock()
				return nil
			}
			// Hybrid message: strip [...] directive from user text so memories and story stay pure.
			latestUserText = oocParsed.RemainingText
			for i := len(messages) - 1; i >= 0; i-- {
				if strings.EqualFold(strings.TrimSpace(messages[i].Role), "user") {
					if len(latestUserImages) == 0 {
						rawText, _ := json.Marshal(latestUserText)
						messages[i].Content = rawText
					} else {
						parts := make([]any, 0, len(latestUserImages)+1)
						if latestUserText != "" {
							parts = append(parts, map[string]any{"type": "text", "text": latestUserText})
						}
						for _, img := range latestUserImages {
							parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": img}})
						}
						rawParts, _ := json.Marshal(parts)
						messages[i].Content = rawParts
					}
					break
				}
			}
		}
	}

	// Determine whether any active session-isolated skill mandates memory sandboxing.
	isolateMemory := false
	if len(directorState.ActiveIsolatedSkills) > 0 && a.configStore != nil {
		for _, fSkill := range a.configStore.fileSkillCatalog() {
			if fSkill.Enabled && fSkill.IsolateMemory && isSkillExplicitlyActivated(fSkill.ID, directorState.ActiveIsolatedSkills) {
				isolateMemory = true
				break
			}
		}
	}
	execCtx = withDirectorTurnContext(execCtx, directorTurnContext{
		State:         directorState,
		SuppressImage: turnSuppressImage || directorState.ImageMode == "paused",
		SuppressVoice: turnSuppressVoice || directorState.VoiceMode == "text",
		IsolateMemory: isolateMemory,
	})

	if partyRoom == "" && canPersistSession && (strings.TrimSpace(latestUserText) != "" || len(latestUserImages) > 0) {
		if userMsg, mErr := a.configStore.appendCompanionMessage(sessionID, "user", strings.TrimSpace(latestUserText), "", nil, latestUserImages, nil, ""); mErr == nil {
			a.captureTurnCheckpoint(execCtx, sessionID, userMsg.ID)
		}
	}
	var autoCaptured *companionAutoCapture
	if partyRoom == "" && shouldPersist && !isolateMemory && strings.TrimSpace(latestUserText) != "" {
		autoCaptured = a.captureCompanionChatIntents(strings.TrimSpace(payload.PersonaID), sessionID, latestUserText, time.Now().UTC())
	}

	var webReadMeta map[string]any
	if (payload.AutoWebRead == nil || *payload.AutoWebRead) && strings.TrimSpace(latestUserText) != "" {
		messages, webReadMeta = a.enrichMobileMessagesWithWebReader(execCtx, messages, latestUserText, sink)
	}

	resolvedPersonaID := strings.TrimSpace(payload.PersonaID)
	resolvedModel := modelName
	activeStyleID := strings.TrimSpace(payload.StyleID)
	if activeStyleID == "" {
		if id, _, _, err := a.replyStylePresetsSnapshot(); err == nil {
			activeStyleID = id
		}
	}

	// Check if Multi-Persona Party mode is requested (>= 2 unique persona IDs).
	if len(payload.PartyPersonaIds) >= 2 {
		turns, combinedReply, partyErr := a.executePartyChatRound(
			execCtx,
			payload.PartyPersonaIds,
			resolvedPersonaID,
			partyRoom,
			messages,
			latestUserText,
			sink,
			func(turn partyTurnReply) {
				writeMu.Lock()
				writeNamedSSEEvent(w, flusher, "party_turn", turn)
				writeMu.Unlock()
			},
		)
		if partyErr != nil {
			writeMu.Lock()
			writeNamedSSEEvent(w, flusher, "error", map[string]string{"message": partyErr.Error()})
			writeMu.Unlock()
			return nil
		}
		if canPersistSession && strings.TrimSpace(combinedReply) != "" {
			if saveErr := a.configStore.savePartyRound(sessionID, partyRoom, latestUserText, latestUserImages, combinedReply, turns); saveErr != nil {
				writeMu.Lock()
				writeNamedSSEEvent(w, flusher, "error", map[string]string{"message": "圆桌回复已生成，但保存失败。请先核对历史。"})
				writeMu.Unlock()
				return nil
			}
		}
		donePayload := map[string]any{
			"reply":         combinedReply,
			"partyReplies":  turns,
			"mood":          "cheerful",
			"moodLabel":     "圆桌热聊",
			"timeOfDay":     timeOfDayLabel(time.Now()),
			"model":         resolvedModel,
			"personaId":     resolvedPersonaID,
			"sessionId":     sessionID,
			"activeStyleId": activeStyleID,
		}
		if autoCaptured != nil {
			donePayload["autoCaptured"] = autoCaptured
		}
		if webReadMeta != nil {
			donePayload["webRead"] = webReadMeta
		}
		writeMu.Lock()
		writeNamedSSEEvent(w, flusher, "done", donePayload)
		writeMu.Unlock()
		return nil
	}

	reply, resolvedModel, execErr := a.executeMobileAssistantMessages(withStreamEventSink(execCtx, sink), modelName, sessionID, messages)
	if execErr != nil {
		writeMu.Lock()
		writeNamedSSEEvent(w, flusher, "error", map[string]string{"message": execErr.Error()})
		writeMu.Unlock()
		return nil
	}
	if streamedCount.Load() == 0 && reply.Text != "" {
		runes := []rune(reply.Text)
		const chunkSize = 24
		for i := 0; i < len(runes); i += chunkSize {
			end := i + chunkSize
			if end > len(runes) {
				end = len(runes)
			}
			writeMu.Lock()
			writeNamedSSEEvent(w, flusher, "delta", map[string]string{"delta": string(runes[i:end])})
			writeMu.Unlock()
		}
	}

	resolvedPersonaID = parseMobileModelPersonaID(resolvedModel)
	mood, moodLabel := a.currentCompanionMood(r.Context(), resolvedPersonaID, sessionID)
	innerThought := ""
	if cleanedThought, extractedThought := extractCompanionInnerThought(reply.Text); extractedThought != "" {
		reply.Text = cleanedThought
		innerThought = extractedThought
	}
	if cleaned, tagCode, tagLabel := extractCompanionMoodTag(reply.Text); tagCode != "" {
		reply.Text = cleaned
		mood = tagCode
		if tagLabel != "" {
			moodLabel = tagLabel
		}
	}
	segments := reply.Segments
	if len(segments) > 0 {
		cleanedSegs := make([]string, 0, len(segments))
		for _, seg := range segments {
			if c := stripCompanionControlTags(seg); c != "" {
				cleanedSegs = append(cleanedSegs, c)
			}
		}
		segments = cleanedSegs
	}
	if len(segments) == 0 && strings.TrimSpace(reply.Text) != "" {
		segments = splitNaturalReplySegments(reply.Text)
	}

	var assistantImages []string
	for i := range reply.Attachments {
		att := &reply.Attachments[i]
		if att.URL == "" {
			base := filepath.Base(firstNonEmpty(strings.TrimSpace(att.LocalPath), strings.TrimSpace(att.Name)))
			if base != "" && base != "." && base != ".." {
				att.URL = "/api/v1/companion/media/" + base
			}
		}
		if strings.EqualFold(strings.TrimSpace(att.Kind), "image") && att.URL != "" {
			assistantImages = append(assistantImages, att.URL)
			a.recordLastSessionImage(sessionID, resolvedPersonaID, att.Prompt, att.URL)
			directorState.LastImageURL = att.URL
			if strings.TrimSpace(att.Prompt) != "" {
				directorState.LastImagePrompt = strings.TrimSpace(att.Prompt)
			}
		}
	}

	if canPersistSession && (strings.TrimSpace(reply.Text) != "" || len(reply.Attachments) > 0) {
		atts := make([]companionAttachment, 0, len(reply.Attachments))
		for _, att := range reply.Attachments {
			atts = append(atts, companionAttachment{
				Kind:              att.Kind,
				Name:              att.Name,
				URL:               att.URL,
				Path:              att.LocalPath,
				MimeType:          att.MimeType,
				AvatarCandidateID: att.AvatarCandidateID,
				AvatarLabel:       att.AvatarLabel,
				AvatarApplied:     att.AvatarApplied,
				Prompt:            att.Prompt,
			})
		}
		writeMu.Lock()
		savedSteps := append([]streamToolEvent(nil), collectedToolSteps...)
		writeMu.Unlock()
		_, _ = a.configStore.appendCompanionMessageFull(sessionID, "assistant", reply.Text, moodLabel, innerThought, segments, assistantImages, atts, savedSteps, "")
		a.configStore.recordHomesteadChatAffinity(resolvedPersonaID, time.Now())
	}

	usedMemories := a.collectUsedMemorySummaries(r.Context(), resolvedPersonaID, mobileOwnerSenderRef, latestUserText, 5)
	donePayload := map[string]any{
		"reply":         reply.Text,
		"innerThought":  innerThought,
		"segments":      segments,
		"mood":          mood,
		"moodLabel":     moodLabel,
		"timeOfDay":     timeOfDayLabel(time.Now()),
		"images":        assistantImages,
		"attachments":   reply.Attachments,
		"usedMemories":  usedMemories,
		"model":         resolvedModel,
		"personaId":     resolvedPersonaID,
		"sessionId":     sessionID,
		"turnMode":      string(turnMode),
		"activeStyleId": activeStyleID,
		"directorState": directorState,
	}
	if len(reply.DegradedTools) > 0 {
		donePayload["degradedTools"] = reply.DegradedTools
	}
	if oocNotice != "" {
		donePayload["oocNotice"] = oocNotice
	}
	if turnSuppressVoice || directorState.VoiceMode == "text" {
		donePayload["suppressVoice"] = true
	} else if directorState.VoiceMode == "voice" {
		donePayload["preferVoice"] = true
	}
	if autoCaptured != nil {
		donePayload["autoCaptured"] = autoCaptured
	}
	if webReadMeta != nil {
		donePayload["webRead"] = webReadMeta
	}
	writeMu.Lock()
	writeNamedSSEEvent(w, flusher, "done", donePayload)
	writeMu.Unlock()
	return nil
}

func (a *AgentRuntime) executeMobileAssistantMessages(
	ctx context.Context,
	requestedModel string,
	userSession string,
	messages []openAIChatMsgInput,
) (agentReply, string, error) {
	return a.executeMobileAssistantMessagesWithAuthority(ctx, requestedModel, userSession, messages, true)
}

func (a *AgentRuntime) executeMobileAssistantMessagesWithAuthority(
	ctx context.Context,
	requestedModel string,
	userSession string,
	messages []openAIChatMsgInput,
	isAdmin bool,
) (agentReply, string, error) {
	if a == nil || a.configStore == nil {
		return agentReply{}, "", errors.New("runtime configuration is unavailable")
	}

	personaID := parseMobileModelPersonaID(requestedModel)
	if personaID == "" {
		if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
			personaID = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}
	resolvedModel := "nisoo"
	if personaID != "" {
		resolvedModel = "nisoo/" + personaID
	}

	// Extract latest user turn + any images, plus recent prior turns as lightweight context if provided.
	var latestUserText string
	var latestImages []string
	var historyLines []string
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if strings.EqualFold(strings.TrimSpace(messages[i].Role), "user") {
			lastUserIdx = i
			break
		}
	}
	if lastUserIdx < 0 {
		return agentReply{}, resolvedModel, errors.New("at least one user message is required")
	}

	latestUserText, latestImages = extractOpenAIMessageContent(messages[lastUserIdx].Content)
	startHistory := 0
	if lastUserIdx > 6 {
		startHistory = lastUserIdx - 6
	}
	for i := startHistory; i < lastUserIdx; i++ {
		role := strings.ToLower(strings.TrimSpace(messages[i].Role))
		if role != "user" && role != "assistant" {
			continue
		}
		txt, _ := extractOpenAIMessageContent(messages[i].Content)
		txt = collapseInlineSpace(txt)
		if txt == "" {
			continue
		}
		label := "用户"
		if role == "assistant" {
			label = "我"
		}
		historyLines = append(historyLines, label+"："+truncateRunes(txt, 240))
	}

	var attachments []transportAttachment
	for idx, rawImg := range latestImages {
		att, ok := a.stageMobileImageAttachment(rawImg, idx)
		if ok {
			attachments = append(attachments, att)
		}
	}

	effectiveMessage := strings.TrimSpace(latestUserText)
	if effectiveMessage == "" && len(attachments) > 0 {
		effectiveMessage = nativeAttachmentOnlyPrompt(attachments)
	}
	if effectiveMessage == "" {
		return agentReply{}, resolvedModel, errors.New("user message text is empty")
	}
	if len(historyLines) > 0 {
		effectiveMessage = "（前面刚聊过：" + strings.Join(historyLines, " | ") + "）\n" + effectiveMessage
	}

	sessionKey := strings.TrimSpace(userSession)
	if sessionKey == "" {
		sessionKey = "owner"
	}
	runID := "mob_" + randomHexID(12)
	runTurnMode := turnModeFromContext(ctx)
	if runTurnMode == "" {
		runTurnMode = resolveTurnMode("", "private", webchatTransport, isAdmin)
	}
	run := runRecord{
		ID:                runID,
		EventID:           runID,
		MessageID:         runID,
		Transport:         webchatTransport,
		TransportInstance: "mobile-gateway",
		ConversationRef:   "mobile:" + sessionKey,
		ConversationKind:  "private",
		SenderRef:         mobileOwnerSenderRef,
		PersonaID:         personaID,
		TurnMode:          runTurnMode,
		IsAdmin:           isAdmin,
		IsWake:            true,
		Attachments:       attachments,
		CreatedAt:         time.Now().UTC().Format(time.RFC3339Nano),
	}

	if collectedReply, collected := a.tryCollectInboundSticker(ctx, run, latestUserText); collected {
		return collectedReply, resolvedModel, nil
	}
	if reusableReply, collected := a.tryCollectReusableMedia(ctx, run, latestUserText); collected {
		return reusableReply, resolvedModel, nil
	}
	if directSticker, ok := a.tryDirectPersonaStickerReply(ctx, run, latestUserText, false); ok {
		return directSticker, resolvedModel, nil
	}
	if presetPhoto, ok := a.tryServePresetPhoto(ctx, run, latestUserText, false); ok {
		return presetPhoto, resolvedModel, nil
	}
	if presetSong, ok := a.tryServePresetSong(ctx, run, latestUserText); ok {
		return presetSong, resolvedModel, nil
	}
	if voiceModeReply, ok := a.tryHandleVoiceModeCommand(ctx, run, latestUserText); ok {
		return voiceModeReply, resolvedModel, nil
	}
	if applyAvatarReply, ok := a.tryHandleAvatarApplyCommand(ctx, run, latestUserText); ok {
		return applyAvatarReply, resolvedModel, nil
	}
	if tryOnReply, ok := a.tryHandleAvatarTryOnCommand(ctx, run, latestUserText); ok {
		return tryOnReply, resolvedModel, nil
	}
	reply, err := a.generate(ctx, run, effectiveMessage)
	if err != nil {
		return agentReply{}, resolvedModel, err
	}
	reply = a.maybeAttachPersonaSticker(ctx, run, latestUserText, reply)
	return reply, resolvedModel, nil
}

func parseMobileModelPersonaID(model string) string {
	trimmed := strings.TrimSpace(model)
	low := strings.ToLower(trimmed)
	if trimmed == "" || low == "nisoo" || low == "erdai" || low == "default" {
		return ""
	}
	if strings.HasPrefix(low, "nisoo/") {
		return strings.TrimSpace(trimmed[len("nisoo/"):])
	}
	if strings.HasPrefix(low, "erdai/") {
		return strings.TrimSpace(trimmed[len("erdai/"):])
	}
	return trimmed
}

func extractOpenAIMessageContent(raw json.RawMessage) (string, []string) {
	if len(raw) == 0 {
		return "", nil
	}
	var asString string
	if json.Unmarshal(raw, &asString) == nil {
		return strings.TrimSpace(asString), nil
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL *struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return "", nil
	}
	var texts []string
	var images []string
	for _, part := range parts {
		switch strings.ToLower(strings.TrimSpace(part.Type)) {
		case "text":
			if t := strings.TrimSpace(part.Text); t != "" {
				texts = append(texts, t)
			}
		case "image_url":
			if part.ImageURL != nil && strings.TrimSpace(part.ImageURL.URL) != "" {
				images = append(images, strings.TrimSpace(part.ImageURL.URL))
			}
		}
	}
	return strings.Join(texts, "\n"), images
}

func (a *AgentRuntime) stageMobileImageAttachment(rawURL string, idx int) (transportAttachment, bool) {
	id := fmt.Sprintf("mob-img-%d", idx)
	if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") {
		return transportAttachment{
			ID:        id,
			Kind:      "image",
			SourceURL: rawURL,
			Name:      fmt.Sprintf("image-%d.jpg", idx+1),
		}, true
	}
	if strings.HasPrefix(rawURL, "data:image/") && a.mediaDir != "" {
		comma := strings.IndexByte(rawURL, ',')
		if comma <= 0 {
			return transportAttachment{}, false
		}
		meta := strings.ToLower(rawURL[:comma])
		if !strings.Contains(meta, ";base64") {
			return transportAttachment{}, false
		}
		ext := ".png"
		mime := "image/png"
		if strings.Contains(meta, "image/jpeg") || strings.Contains(meta, "image/jpg") {
			ext = ".jpg"
			mime = "image/jpeg"
		} else if strings.Contains(meta, "image/webp") {
			ext = ".webp"
			mime = "image/webp"
		}
		rawB64 := rawURL[comma+1:]
		if base64.StdEncoding.DecodedLen(len(rawB64)) > maxImageBytes+3 {
			return transportAttachment{}, false
		}
		decoded, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil || len(decoded) == 0 || len(decoded) > maxImageBytes {
			return transportAttachment{}, false
		}
		detected := strings.ToLower(strings.TrimSpace(http.DetectContentType(decoded)))
		if !strings.HasPrefix(detected, "image/") {
			return transportAttachment{}, false
		}
		mobileDir := filepath.Join(a.mediaDir, "mobile-uploads")
		if err = os.MkdirAll(mobileDir, 0o750); err != nil {
			return transportAttachment{}, false
		}
		filename := "mob_" + randomHexID(8) + ext
		target := filepath.Join(mobileDir, filename)
		if err = os.WriteFile(target, decoded, 0o600); err != nil {
			return transportAttachment{}, false
		}
		return transportAttachment{
			ID:        id,
			Kind:      "image",
			Name:      filename,
			MimeType:  mime,
			LocalPath: target,
		}, true
	}
	return transportAttachment{}, false
}

func extractOpenAIBearerToken(header string) string {
	trimmed := strings.TrimSpace(header)
	if len(trimmed) < len("Bearer ") || !strings.EqualFold(trimmed[:len("Bearer ")], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(trimmed[len("Bearer "):])
}

func randomHexID(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
