package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const geminiDefaultModelPrefix = "models/"

// geminiEndpointURL builds the native v1beta generateContent URL for a model.
// It accepts both standard Google bases (.../v1beta) and custom reverse proxies.
func geminiEndpointURL(apiBase, model string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(apiBase), "/")
	if base == "" {
		return "", errors.New("Gemini API base is empty")
	}
	if !strings.Contains(base, ":generateContent") {
		base = normalizeProviderAPIBase("google_gemini", base)
	}
	modelName := strings.TrimPrefix(strings.TrimSpace(model), geminiDefaultModelPrefix)
	if modelName == "" {
		return "", errors.New("Gemini model name is empty")
	}
	if strings.Contains(modelName, "/") || strings.Contains(modelName, "?") || strings.Contains(modelName, "#") {
		return "", errors.New("Gemini model name is invalid")
	}
	escapedModel := url.PathEscape(modelName)
	if strings.Contains(base, ":generateContent") {
		return base, nil
	}
	return base + "/models/" + escapedModel + ":generateContent", nil
}

// geminiModelsURL builds the GET /models probe URL without placing credentials in query parameters.
func geminiModelsURL(apiBase string) string {
	base := normalizeProviderAPIBase("google_gemini", apiBase)
	if strings.HasSuffix(base, "/models") {
		return base
	}
	return base + "/models"
}

type geminiPart struct {
	Text             string                  `json:"text,omitempty"`
	Thought          bool                    `json:"thought,omitempty"`
	ThoughtSignature string                  `json:"thoughtSignature,omitempty"`
	InlineData       *geminiInlineData       `json:"inlineData,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

type geminiInlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type geminiFunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

type geminiFunctionResponse struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiResponse struct {
	Candidates []struct {
		Content struct {
			Role  string       `json:"role"`
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int64 `json:"promptTokenCount"`
		CandidatesTokenCount int64 `json:"candidatesTokenCount"`
		TotalTokenCount      int64 `json:"totalTokenCount"`
	} `json:"usageMetadata"`
}

func (a *AgentRuntime) geminiGenerateContent(
	ctx context.Context,
	apiBase, apiKey, model string,
	payload map[string]any,
) (chatCompletion, error) {
	endpoint, err := geminiEndpointURL(apiBase, model)
	if err != nil {
		return chatCompletion{}, err
	}
	requestBody, err := buildGeminiRequestForModel(model, payload)
	if err != nil {
		return chatCompletion{}, err
	}
	rawBody, err := json.Marshal(requestBody)
	if err != nil {
		return chatCompletion{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return chatCompletion{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("x-goog-api-key", strings.TrimSpace(apiKey))

	var response geminiResponse
	if err := a.doProviderRequest(request, &response, maxToolBody); err != nil {
		return chatCompletion{}, err
	}
	mapped := mapGeminiResponse(response)
	normalizeChatCompletion(&mapped)
	return mapped, nil
}

func buildGeminiRequest(payload map[string]any) (map[string]any, error) {
	return buildGeminiRequestForModel("", payload)
}

func buildGeminiRequestForModel(model string, payload map[string]any) (map[string]any, error) {
	rawMessages := normalizeMapSlice(payload["messages"])
	if len(rawMessages) == 0 {
		return nil, errors.New("messages are required")
	}

	var systemParts []geminiPart
	var contents []geminiContent
	toolNamesByID := map[string]string{}

	for _, message := range rawMessages {
		role, _ := message["role"].(string)
		switch role {
		case "system":
			if text := extractMessageText(message["content"]); text != "" {
				systemParts = append(systemParts, geminiPart{Text: text})
			}
		case "user":
			parts := convertContentToGeminiParts(message["content"])
			if len(parts) > 0 {
				contents = append(contents, geminiContent{Role: "user", Parts: parts})
			}
		case "assistant":
			var parts []geminiPart
			msgSig, _ := message["thought_signature"].(string)
			msgSig = strings.TrimSpace(msgSig)
			if text := extractMessageText(message["content"]); text != "" {
				parts = append(parts, geminiPart{Text: text})
			}
			for _, call := range extractChatToolCalls(message["tool_calls"]) {
				if call.ID != "" && call.Function.Name != "" {
					toolNamesByID[call.ID] = call.Function.Name
				}
				args := map[string]any{}
				if strings.TrimSpace(call.Function.Arguments) != "" {
					if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
						args = map[string]any{"raw": call.Function.Arguments}
					}
				}
				parts = append(parts, geminiPart{
					ThoughtSignature: extractToolCallThoughtSignature(call),
					FunctionCall:     &geminiFunctionCall{Name: call.Function.Name, Args: args},
				})
			}
			if msgSig != "" && len(parts) > 0 {
				attached := false
				for i := range parts {
					if parts[i].FunctionCall != nil && parts[i].ThoughtSignature == "" {
						parts[i].ThoughtSignature = msgSig
						attached = true
						break
					}
				}
				if !attached && parts[0].ThoughtSignature == "" {
					parts[0].ThoughtSignature = msgSig
				}
			}
			if len(parts) > 0 {
				contents = append(contents, geminiContent{Role: "model", Parts: parts})
			}
		case "tool":
			callID, _ := message["tool_call_id"].(string)
			name := toolNamesByID[callID]
			if name == "" {
				if explicit, ok := message["name"].(string); ok && explicit != "" {
					name = explicit
				} else {
					name = "tool_result"
				}
			}
			text := extractMessageText(message["content"])
			var parsed map[string]any
			if err := json.Unmarshal([]byte(text), &parsed); err != nil || parsed == nil {
				parsed = map[string]any{"result": text}
			}
			contents = append(contents, geminiContent{
				Role: "user",
				Parts: []geminiPart{{
					FunctionResponse: &geminiFunctionResponse{
						Name:     name,
						Response: parsed,
					},
				}},
			})
		}
	}

	if len(contents) == 0 {
		contents = append(contents, geminiContent{
			Role:  "user",
			Parts: []geminiPart{{Text: "继续"}},
		})
	}

	body := map[string]any{
		"contents": contents,
	}
	if len(systemParts) > 0 {
		body["systemInstruction"] = map[string]any{
			"parts": systemParts,
		}
	}

	genConfig := map[string]any{}
	if maxTokens, ok := payload["max_tokens"]; ok {
		if effectiveMax, valid := geminiEffectiveMaxOutputTokens(model, maxTokens); valid {
			genConfig["maxOutputTokens"] = effectiveMax
		}
	}
	if temperature, ok := payload["temperature"]; ok {
		genConfig["temperature"] = temperature
	}
	if len(genConfig) > 0 {
		body["generationConfig"] = genConfig
	}

	if tools := convertToolsToGemini(payload["tools"]); len(tools) > 0 {
		body["tools"] = []map[string]any{{"functionDeclarations": tools}}
		if toolConfig := convertToolChoiceToGemini(payload["tool_choice"]); toolConfig != nil {
			body["toolConfig"] = toolConfig
		}
	}

	return body, nil
}

const geminiThinkingMinMaxOutputTokens = 1280

func isGeminiThinkingCapableModel(model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	return lower == "" || strings.Contains(lower, "gemini-2.5") || strings.Contains(lower, "gemini-3")
}

func geminiEffectiveMaxOutputTokens(model string, raw any) (any, bool) {
	if raw == nil {
		return nil, false
	}
	var requested int
	parsed := false
	switch v := raw.(type) {
	case int:
		requested, parsed = v, true
	case int64:
		requested, parsed = int(v), true
	case float64:
		requested, parsed = int(v), true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			requested, parsed = int(n), true
		}
	}
	if !parsed {
		return raw, true
	}
	if requested <= 0 {
		return nil, false
	}
	if isGeminiThinkingCapableModel(model) && requested < geminiThinkingMinMaxOutputTokens {
		return geminiThinkingMinMaxOutputTokens, true
	}
	return requested, true
}

func normalizeMapSlice(raw any) []map[string]any {
	switch items := raw.(type) {
	case []map[string]any:
		return items
	case []map[string]string:
		out := make([]map[string]any, 0, len(items))
		for _, item := range items {
			m := make(map[string]any, len(item))
			for k, v := range item {
				m[k] = v
			}
			out = append(out, m)
		}
		return out
	case []any:
		out := make([]map[string]any, 0, len(items))
		for _, rawItem := range items {
			switch typed := rawItem.(type) {
			case map[string]any:
				out = append(out, typed)
			case map[string]string:
				m := make(map[string]any, len(typed))
				for k, v := range typed {
					m[k] = v
				}
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func extractMessageText(content any) string {
	if value, ok := content.(string); ok {
		return strings.TrimSpace(value)
	}
	items := normalizeMapSlice(content)
	if len(items) == 0 {
		return ""
	}
	var parts []string
	for _, item := range items {
		if t, _ := item["type"].(string); t == "text" {
			if text, _ := item["text"].(string); strings.TrimSpace(text) != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func convertContentToGeminiParts(content any) []geminiPart {
	if value, ok := content.(string); ok {
		if strings.TrimSpace(value) == "" {
			return nil
		}
		return []geminiPart{{Text: value}}
	}
	return convertSliceItemsToGeminiParts(normalizeMapSlice(content))
}

func convertSliceItemsToGeminiParts(items []map[string]any) []geminiPart {
	parts := make([]geminiPart, 0, len(items))
	for _, item := range items {
		itemType, _ := item["type"].(string)
		switch itemType {
		case "text":
			if text, _ := item["text"].(string); strings.TrimSpace(text) != "" {
				parts = append(parts, geminiPart{Text: text})
			}
		case "image_url":
			imageURL := ""
			switch imgObj := item["image_url"].(type) {
			case map[string]any:
				imageURL, _ = imgObj["url"].(string)
			case map[string]string:
				imageURL = imgObj["url"]
			case string:
				imageURL = imgObj
			}
			if mimeType, data, ok := parseDataURL(imageURL); ok {
				parts = append(parts, geminiPart{
					InlineData: &geminiInlineData{MimeType: mimeType, Data: data},
				})
			}
		}
	}
	return parts
}

func parseDataURL(value string) (mimeType, base64Data string, ok bool) {
	if !strings.HasPrefix(value, "data:") {
		return "", "", false
	}
	rest := strings.TrimPrefix(value, "data:")
	comma := strings.IndexByte(rest, ',')
	if comma <= 0 {
		return "", "", false
	}
	header := rest[:comma]
	data := rest[comma+1:]
	if !strings.HasSuffix(header, ";base64") {
		return "", "", false
	}
	mimeType = strings.TrimSuffix(header, ";base64")
	if mimeType == "" || data == "" {
		return "", "", false
	}
	return mimeType, data, true
}

func extractChatToolCalls(raw any) []chatToolCall {
	switch value := raw.(type) {
	case []chatToolCall:
		return value
	case []any:
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil
		}
		var calls []chatToolCall
		if json.Unmarshal(encoded, &calls) == nil {
			return calls
		}
	}
	return nil
}

func convertToolMapToGeminiDecl(entry map[string]any) (map[string]any, bool) {
	fn, _ := entry["function"].(map[string]any)
	if fn == nil {
		return nil, false
	}
	name, _ := fn["name"].(string)
	if name == "" {
		return nil, false
	}
	desc, _ := fn["description"].(string)
	decl := map[string]any{
		"name":        name,
		"description": desc,
	}
	if params, ok := fn["parameters"].(map[string]any); ok && len(params) > 0 {
		decl["parameters"] = sanitizeGeminiSchema(params)
	}
	return decl, true
}

func convertToolsToGemini(raw any) []map[string]any {
	if raw == nil {
		return nil
	}
	switch tools := raw.(type) {
	case []map[string]any:
		declarations := make([]map[string]any, 0, len(tools))
		for _, entry := range tools {
			if decl, ok := convertToolMapToGeminiDecl(entry); ok {
				declarations = append(declarations, decl)
			}
		}
		return declarations
	case []any:
		declarations := make([]map[string]any, 0, len(tools))
		for _, rawEntry := range tools {
			if entry, ok := rawEntry.(map[string]any); ok {
				if decl, ok := convertToolMapToGeminiDecl(entry); ok {
					declarations = append(declarations, decl)
				}
			}
		}
		return declarations
	}
	encoded, err := json.Marshal(raw)
	if err != nil || len(encoded) == 0 || string(encoded) == "null" {
		return nil
	}
	var openAITools []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			Parameters  map[string]any `json:"parameters"`
		} `json:"function"`
	}
	if err := json.Unmarshal(encoded, &openAITools); err != nil {
		return nil
	}
	declarations := make([]map[string]any, 0, len(openAITools))
	for _, tool := range openAITools {
		if tool.Function.Name == "" {
			continue
		}
		decl := map[string]any{
			"name":        tool.Function.Name,
			"description": tool.Function.Description,
		}
		if len(tool.Function.Parameters) > 0 {
			decl["parameters"] = sanitizeGeminiSchema(tool.Function.Parameters)
		}
		declarations = append(declarations, decl)
	}
	return declarations
}

// sanitizeGeminiSchema removes JSON Schema keywords rejected by Gemini FunctionDeclaration.
func sanitizeGeminiSchema(schema map[string]any) map[string]any {
	cleaned := make(map[string]any, len(schema))
	for k, v := range schema {
		switch k {
		case "$schema", "additionalProperties", "default":
			continue
		case "properties":
			if props, ok := v.(map[string]any); ok {
				nextProps := make(map[string]any, len(props))
				for pk, pv := range props {
					if child, ok := pv.(map[string]any); ok {
						nextProps[pk] = sanitizeGeminiSchema(child)
					} else {
						nextProps[pk] = pv
					}
				}
				cleaned[k] = nextProps
				continue
			}
		case "items":
			if child, ok := v.(map[string]any); ok {
				cleaned[k] = sanitizeGeminiSchema(child)
				continue
			}
		}
		cleaned[k] = v
	}
	return cleaned
}

func convertToolChoiceToGemini(raw any) map[string]any {
	switch value := raw.(type) {
	case string:
		switch value {
		case "auto":
			return map[string]any{"functionCallingConfig": map[string]any{"mode": "AUTO"}}
		case "none":
			return map[string]any{"functionCallingConfig": map[string]any{"mode": "NONE"}}
		case "required":
			return map[string]any{"functionCallingConfig": map[string]any{"mode": "ANY"}}
		}
	case map[string]any:
		if fn, ok := value["function"].(map[string]string); ok && fn["name"] != "" {
			return map[string]any{
				"functionCallingConfig": map[string]any{
					"mode":                 "ANY",
					"allowedFunctionNames": []string{fn["name"]},
				},
			}
		}
		if fn, ok := value["function"].(map[string]any); ok {
			if name, _ := fn["name"].(string); name != "" {
				return map[string]any{
					"functionCallingConfig": map[string]any{
						"mode":                 "ANY",
						"allowedFunctionNames": []string{name},
					},
				}
			}
		}
	}
	return nil
}

func extractToolCallThoughtSignature(call chatToolCall) string {
	if sig := strings.TrimSpace(call.ThoughtSignature); sig != "" {
		return sig
	}
	if len(call.ExtraContent) > 0 {
		if googleMeta, ok := call.ExtraContent["google"].(map[string]any); ok {
			if sig, _ := googleMeta["thought_signature"].(string); strings.TrimSpace(sig) != "" {
				return strings.TrimSpace(sig)
			}
		}
	}
	return ""
}

func mapGeminiResponse(resp geminiResponse) chatCompletion {
	out := chatCompletion{
		Usage: chatUsage{
			PromptTokens:     resp.UsageMetadata.PromptTokenCount,
			CompletionTokens: resp.UsageMetadata.CandidatesTokenCount,
			TotalTokens:      resp.UsageMetadata.TotalTokenCount,
		},
	}
	if len(resp.Candidates) == 0 {
		return out
	}
	var textParts []string
	var thoughtParts []string
	msgThoughtSignature := ""
	var toolCalls []chatToolCall
	for idx, part := range resp.Candidates[0].Content.Parts {
		if part.Thought {
			if strings.TrimSpace(part.Text) != "" {
				thoughtParts = append(thoughtParts, strings.TrimSpace(part.Text))
			}
			if sig := strings.TrimSpace(part.ThoughtSignature); sig != "" && msgThoughtSignature == "" {
				msgThoughtSignature = sig
			}
			continue
		}
		if part.Text != "" {
			textParts = append(textParts, part.Text)
			if sig := strings.TrimSpace(part.ThoughtSignature); sig != "" {
				msgThoughtSignature = sig
			}
		}
		if part.FunctionCall != nil && strings.TrimSpace(part.FunctionCall.Name) != "" {
			argsJSON, _ := json.Marshal(part.FunctionCall.Args)
			if len(argsJSON) == 0 || string(argsJSON) == "null" {
				argsJSON = []byte("{}")
			}
			sig := strings.TrimSpace(part.ThoughtSignature)
			var call chatToolCall
			call.ID = fmt.Sprintf("gemini_call_%d", idx+1)
			call.Type = "function"
			call.ThoughtSignature = sig
			if sig != "" {
				call.ExtraContent = map[string]any{
					"google": map[string]any{"thought_signature": sig},
				}
			}
			call.Function.Name = part.FunctionCall.Name
			call.Function.Arguments = string(argsJSON)
			toolCalls = append(toolCalls, call)
		}
	}
	out.Choices = append(out.Choices, chatChoice{
		Message: chatMessage{
			Role:             "assistant",
			Content:          strings.Join(textParts, ""),
			ReasoningContent: strings.Join(thoughtParts, "\n"),
			ThoughtSignature: msgThoughtSignature,
			ToolCalls:        toolCalls,
		},
	})
	return out
}
