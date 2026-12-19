package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeminiGenerateContentMapsTextMultimodalToolsAndUsage(t *testing.T) {
	var capturedPath string
	var capturedKey string
	var capturedAuth string
	var capturedBody map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedKey = r.Header.Get("x-goog-api-key")
		capturedAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&capturedBody); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"candidates": [{
				"content": {
					"role": "model",
					"parts": [
						{"text": "帮我看看这张图。"},
						{"functionCall": {"name": "search_web", "args": {"query": "今天天气"}}}
					]
				},
				"finishReason": "STOP"
			}],
			"usageMetadata": {
				"promptTokenCount": 42,
				"candidatesTokenCount": 18,
				"totalTokenCount": 60
			}
		}`))
	}))
	defer server.Close()

	runtime := &AgentRuntime{client: server.Client()}
	payload := map[string]any{
		"messages": []map[string]any{
			{"role": "system", "content": "你是豆包"},
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": "这是啥"},
					{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,iVBORw0KGgo="}},
				},
			},
		},
		"tools": []map[string]any{{
			"type": "function",
			"function": map[string]any{
				"name":        "search_web",
				"description": "联网搜索",
				"parameters": map[string]any{
					"$schema":              "http://json-schema.org/draft-07/schema#",
					"additionalProperties": false,
					"type":                 "object",
					"properties": map[string]any{
						"query": map[string]any{"type": "string", "default": ""},
					},
					"required": []string{"query"},
				},
			},
		}},
		"tool_choice": "auto",
		"max_tokens":  128,
	}

	completion, err := runtime.geminiGenerateContent(
		context.Background(), server.URL+"/v1beta", "AIza-test-key", "gemini-2.5-flash", payload,
	)
	if err != nil {
		t.Fatalf("geminiGenerateContent failed: %v", err)
	}
	if capturedPath != "/v1beta/models/gemini-2.5-flash:generateContent" {
		t.Fatalf("unexpected path: %s", capturedPath)
	}
	if capturedKey != "AIza-test-key" || capturedAuth != "" {
		t.Fatalf("unexpected auth headers: x-goog-api-key=%q Authorization=%q", capturedKey, capturedAuth)
	}
	sysInst, _ := capturedBody["systemInstruction"].(map[string]any)
	if sysInst == nil {
		t.Fatalf("expected systemInstruction in Gemini request")
	}
	contents, _ := capturedBody["contents"].([]any)
	if len(contents) != 1 {
		t.Fatalf("expected 1 user content turn, got %d", len(contents))
	}
	if len(completion.Choices) != 1 || completion.Choices[0].Message.Content != "帮我看看这张图。" {
		t.Fatalf("unexpected mapped content: %+v", completion)
	}
	if len(completion.Choices[0].Message.ToolCalls) != 1 || completion.Choices[0].Message.ToolCalls[0].Function.Name != "search_web" {
		t.Fatalf("unexpected mapped tool calls: %+v", completion.Choices[0].Message.ToolCalls)
	}
	if in, out, total := completion.Usage.normalized(); in != 42 || out != 18 || total != 60 {
		t.Fatalf("unexpected usage: in=%d out=%d total=%d", in, out, total)
	}
}

func TestCheckOneProviderSupportsGoogleGeminiHealthProbe(t *testing.T) {
	var seenKey string
	var seenQuery string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenKey = r.Header.Get("x-goog-api-key")
		seenQuery = r.URL.RawQuery
		if r.URL.Path != "/v1beta/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-flash"}]}`))
	}))
	defer server.Close()

	runtime := newDormantRuntime(t)
	defer runtime.Close()
	runtime.client = server.Client()
	t.Setenv("ERDAI_GEMINI_TEST_KEY", "AIza-health-key")
	if _, err := runtime.configStore.db.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('gemini-conn', 'google', 'google_gemini', ?, 'ERDAI_GEMINI_TEST_KEY', 5, 1, '2026-11-28T00:00:00Z', '2026-11-28T00:00:00Z')
	`, server.URL+"/v1beta"); err != nil {
		t.Fatalf("insert connection: %v", err)
	}
	if _, err := runtime.configStore.db.Exec(`
		INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('gemini-flash', 'google', 'gemini-2.5-flash', 1, '["chat","vision"]', 0, 0, 0.8, 10, 1000000, 'llm', '', '2026-11-28T00:00:00Z', '2026-11-28T00:00:00Z')
	`); err != nil {
		t.Fatalf("insert endpoint: %v", err)
	}
	if _, err := runtime.configStore.db.Exec(`
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		VALUES ('gemini-flash', 'gemini-conn', '2026-11-28T00:00:00Z')
	`); err != nil {
		t.Fatalf("bind connection: %v", err)
	}

	if err := runtime.checkOneProvider(context.Background(), "gemini-flash", "google", "gemini-2.5-flash", "llm", `["chat","vision"]`); err != nil {
		t.Fatalf("checkOneProvider failed: %v", err)
	}
	if seenKey != "AIza-health-key" || strings.Contains(seenQuery, "key=") {
		t.Fatalf("expected header auth without query secret, key=%q query=%q", seenKey, seenQuery)
	}
	var healthy int
	var statusMessage string
	if err := runtime.configStore.db.QueryRow(`SELECT healthy, status_message FROM model_health WHERE endpoint_id = 'gemini-flash'`).Scan(&healthy, &statusMessage); err != nil {
		t.Fatalf("read model_health: %v", err)
	}
	if healthy != 1 || statusMessage != "" {
		t.Fatalf("expected healthy=1 empty status, got healthy=%d msg=%q", healthy, statusMessage)
	}
}

func TestGeminiRewriteRoutesThroughNativeGenerateContent(t *testing.T) {
	var paths []string
	var apiKey string
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		apiKey = r.Header.Get("x-goog-api-key")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []any{map[string]any{
				"content": map[string]any{
					"role":  "model",
					"parts": []any{map[string]any{"text": "我就是个 AI 小助手，陪你聊聊天。"}},
				},
			}},
		})
	}))
	defer provider.Close()

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.client = provider.Client()

	out := runtime.finalizeAgentReplyWithProtocol(
		context.Background(),
		"查到了吗",
		"你是阿栖，说话自然随性。",
		provider.URL+"/v1beta",
		"AIza-rewrite-key",
		"google_gemini",
		[]string{"gemini-2.5-flash"},
		0,
		nil,
		runtimeMessagePolicy{},
		agentReply{Text: "根据查询结果，目前尚无明确结论。"},
		true,
	)
	if apiKey != "AIza-rewrite-key" {
		t.Fatalf("expected x-goog-api-key header, got %q", apiKey)
	}
	if len(paths) != 1 || paths[0] != "/v1beta/models/gemini-2.5-flash:generateContent" {
		t.Fatalf("expected native gemini rewrite path, got %v", paths)
	}
	if strings.Contains(out.Text, "根据查询结果") {
		t.Fatalf("expected rewritten natural text, got %q", out.Text)
	}
}

func TestGeminiFiltersThoughtPartsAndRoundTripsThoughtSignature(t *testing.T) {
	var round2Body map[string]any
	turn := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn++
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode turn %d request: %v", turn, err)
		}
		if turn == 2 {
			round2Body = req
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"candidates": [{
				"content": {
					"role": "model",
					"parts": [
						{"text": "先思考一下要不要查天气", "thought": true, "thoughtSignature": "sig-thought-1"},
						{"text": "我帮你查一下。", "thoughtSignature": "sig-text-1"},
						{"functionCall": {"name": "search_web", "args": {"query": "北京天气"}}, "thoughtSignature": "sig-call-1"}
					]
				},
				"finishReason": "STOP"
			}]
		}`))
	}))
	defer server.Close()

	runtime := &AgentRuntime{client: server.Client()}
	payload := map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "查一下北京天气"},
		},
	}

	completion, err := runtime.geminiGenerateContent(
		context.Background(), server.URL+"/v1beta", "AIza-test-key", "gemini-3-flash-preview", payload,
	)
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if len(completion.Choices) != 1 {
		t.Fatalf("expected 1 choice, got %d", len(completion.Choices))
	}
	msg := completion.Choices[0].Message
	if strings.Contains(msg.Content, "先思考一下") || msg.Content != "我帮你查一下。" {
		t.Fatalf("thought part leaked or visible text mismatch: %q", msg.Content)
	}
	if !strings.Contains(msg.ReasoningContent, "先思考一下要不要查天气") {
		t.Fatalf("expected thought text in ReasoningContent, got %q", msg.ReasoningContent)
	}
	if len(msg.ToolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %+v", msg.ToolCalls)
	}
	if msg.ToolCalls[0].ThoughtSignature != "sig-call-1" {
		t.Fatalf("expected tool call thoughtSignature, got %q", msg.ToolCalls[0].ThoughtSignature)
	}
	googleMeta, _ := msg.ToolCalls[0].ExtraContent["google"].(map[string]any)
	if googleMeta == nil || googleMeta["thought_signature"] != "sig-call-1" {
		t.Fatalf("expected extra_content.google.thought_signature, got %+v", msg.ToolCalls[0].ExtraContent)
	}

	// Turn 2: feed assistant tool turn back into buildGeminiRequest / geminiGenerateContent
	payloadTurn2 := map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "查一下北京天气"},
			{
				"role":              "assistant",
				"content":           msg.Content,
				"reasoning_content": msg.ReasoningContent,
				"thought_signature": msg.ThoughtSignature,
				"tool_calls":        msg.ToolCalls,
			},
			{
				"role":         "tool",
				"tool_call_id": msg.ToolCalls[0].ID,
				"name":         msg.ToolCalls[0].Function.Name,
				"content":      `{"weather":"晴，15度"}`,
			},
		},
	}
	if _, err := runtime.geminiGenerateContent(
		context.Background(), server.URL+"/v1beta", "AIza-test-key", "gemini-3-flash-preview", payloadTurn2,
	); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	contents, _ := round2Body["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("expected 3 content turns in round 2, got %d", len(contents))
	}
	modelTurn, _ := contents[1].(map[string]any)
	parts, _ := modelTurn["parts"].([]any)
	if len(parts) != 2 {
		t.Fatalf("expected 2 parts in assistant turn, got %+v", parts)
	}
	for _, rawPart := range parts {
		partMap, _ := rawPart.(map[string]any)
		if text, _ := partMap["text"].(string); strings.Contains(text, "先思考一下") {
			t.Fatalf("reasoning_content must not be sent back as plain text: %q", text)
		}
	}
	callPart, _ := parts[1].(map[string]any)
	if callPart["thoughtSignature"] != "sig-call-1" {
		t.Fatalf("expected round-tripped thoughtSignature on functionCall part, got %+v", callPart)
	}
}

func TestGeminiGenerateContentHandlesMapStringStringImageAndMessages(t *testing.T) {
	var captured []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		captured = append(captured, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"看见图片了。"}]},"finishReason":"STOP"}]}`))
	}))
	defer server.Close()

	rt := &AgentRuntime{client: server.Client()}

	// 1. provider_client.go / media_quality.go style: image_url is map[string]string
	payloadImg := map[string]any{
		"messages": []map[string]any{
			{"role": "system", "content": "看图说话"},
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": "这是什么颜色？"},
					{"type": "image_url", "image_url": map[string]string{"url": "data:image/png;base64,iVBORw0KGgo=", "detail": "auto"}},
					{"type": "image_url", "image_url": "data:image/jpeg;base64,/9j/4AAQ"},
				},
			},
		},
	}
	if _, err := rt.geminiGenerateContent(context.Background(), server.URL+"/v1beta", "AIza-test", "gemini-3.5-flash", payloadImg); err != nil {
		t.Fatalf("geminiGenerateContent with map[string]string image_url failed: %v", err)
	}
	contents, _ := captured[0]["contents"].([]any)
	if len(contents) != 1 {
		t.Fatalf("expected 1 user content, got %+v", captured[0])
	}
	userTurn, _ := contents[0].(map[string]any)
	parts, _ := userTurn["parts"].([]any)
	if len(parts) != 3 {
		t.Fatalf("expected 1 text + 2 inlineData parts, got %+v", parts)
	}
	inline1, _ := parts[1].(map[string]any)["inlineData"].(map[string]any)
	inline2, _ := parts[2].(map[string]any)["inlineData"].(map[string]any)
	if inline1 == nil || inline1["mimeType"] != "image/png" || inline1["data"] != "iVBORw0KGgo=" {
		t.Fatalf("missing/invalid png inlineData from map[string]string: %+v", parts[1])
	}
	if inline2 == nil || inline2["mimeType"] != "image/jpeg" || inline2["data"] != "/9j/4AAQ" {
		t.Fatalf("missing/invalid jpeg inlineData from string: %+v", parts[2])
	}

	// 2. []map[string]string messages & []any containing map[string]string
	payloadStrMsgs := map[string]any{
		"messages": []map[string]string{
			{"role": "system", "content": "系统设定"},
			{"role": "user", "content": "你好"},
		},
	}
	if _, err := rt.geminiGenerateContent(context.Background(), server.URL+"/v1beta", "AIza-test", "gemini-3.5-flash", payloadStrMsgs); err != nil {
		t.Fatalf("geminiGenerateContent with []map[string]string failed: %v", err)
	}
	if captured[1]["systemInstruction"] == nil || len(captured[1]["contents"].([]any)) != 1 {
		t.Fatalf("[]map[string]string not mapped properly: %+v", captured[1])
	}

	payloadMixedSlice := map[string]any{
		"messages": []any{
			map[string]string{"role": "user", "content": "混合切片消息"},
		},
	}
	if _, err := rt.geminiGenerateContent(context.Background(), server.URL+"/v1beta", "AIza-test", "gemini-3.5-flash", payloadMixedSlice); err != nil {
		t.Fatalf("geminiGenerateContent with []any(map[string]string) failed: %v", err)
	}
	if len(captured[2]["contents"].([]any)) != 1 {
		t.Fatalf("[]any(map[string]string) not mapped properly: %+v", captured[2])
	}
}

func TestMobileImageUploadReadLocalMediaAndGeminiInlineData(t *testing.T) {
	// 1x1 PNG bytes
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xde, 0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41,
		0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d,
		0xb0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e,
		0x44, 0xae, 0x42, 0x60, 0x82,
	}
	pngB64 := base64.StdEncoding.EncodeToString(pngBytes)

	var capturedBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&capturedBody); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"是一张红色小图。"}]},"finishReason":"STOP"}]}`))
	}))
	defer server.Close()

	parentDir := t.TempDir()
	mediaDir := filepath.Join(parentDir, "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt := &AgentRuntime{client: server.Client(), mediaDir: mediaDir}

	// (a) stageMobileImageAttachment -> mobile-uploads/mob_*.png -> multimodalUserContent -> geminiGenerateContent
	att, ok := rt.stageMobileImageAttachment("data:image/png;base64,"+pngB64, 0)
	if !ok || !strings.Contains(filepath.ToSlash(att.LocalPath), "/mobile-uploads/mob_") {
		t.Fatalf("stageMobileImageAttachment failed or unexpected LocalPath: ok=%v att=%+v", ok, att)
	}
	userContent := rt.multimodalUserContent(
		context.Background(),
		"这张图是什么颜色？",
		[]transportAttachment{att},
		documentPolicy{ImageUnderstandingEnabled: true},
	)
	if _, err := rt.geminiGenerateContent(context.Background(), server.URL+"/v1beta", "AIza-test", "gemini-3.5-flash", map[string]any{
		"messages": []map[string]any{{"role": "user", "content": userContent}},
	}); err != nil {
		t.Fatalf("geminiGenerateContent failed: %v", err)
	}
	contents, _ := capturedBody["contents"].([]any)
	if len(contents) != 1 {
		t.Fatalf("expected 1 content turn, got %+v", capturedBody)
	}
	parts, _ := contents[0].(map[string]any)["parts"].([]any)
	if len(parts) != 2 {
		t.Fatalf("expected 1 text + 1 inlineData part from mobile-uploads, got %+v", parts)
	}
	inlineData, _ := parts[1].(map[string]any)["inlineData"].(map[string]any)
	if inlineData == nil || inlineData["mimeType"] != "image/png" || inlineData["data"] != pngB64 {
		t.Fatalf("inlineData mismatch: %+v", parts[1])
	}

	// (b) "/erdai-media/foo.png" and "foo.png" remain readable
	fooPath := filepath.Join(mediaDir, "foo.png")
	if err := os.WriteFile(fooPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/erdai-media/foo.png", "foo.png", "/erdai-media/mobile-uploads/" + att.Name} {
		data, mimeType, err := rt.readLocalMedia(p, maxImageBytes)
		if err != nil || !bytes.Equal(data, pngBytes) || mimeType != "image/png" {
			t.Fatalf("readLocalMedia(%q) failed: mime=%q len=%d err=%v", p, mimeType, len(data), err)
		}
	}

	// (c) traversal and outside-root paths must be strictly rejected
	secretPath := filepath.Join(parentDir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../secret.txt", "/erdai-media/../../etc/passwd", "/etc/hosts", ".", "..", "", secretPath} {
		if data, _, err := rt.readLocalMedia(bad, maxImageBytes); err == nil || len(data) != 0 {
			t.Fatalf("traversal or outside path %q was unexpectedly allowed: len=%d", bad, len(data))
		}
	}
}
