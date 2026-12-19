package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeChatCompletionStripsThinkingTagsAcrossProviders(t *testing.T) {
	cases := []struct {
		name        string
		input       string
		wantContent string
		wantReason  string
	}{
		{
			name:        "think-tag",
			input:       "<think>\n先分析用户问题\n</think>\n晚上好，刚忙完？",
			wantContent: "晚上好，刚忙完？",
			wantReason:  "先分析用户问题",
		},
		{
			name:        "thought-and-thinking-tags-case-insensitive",
			input:       "<THOUGHT>第一段</thought><Thinking>第二段</THINKING>直接说重点。",
			wantContent: "直接说重点。",
			wantReason:  "第一段\n第二段",
		},
		{
			name:        "truncated-opening-think-tag",
			input:       "<think>模型输出还没结束就被 max_tokens 截断了",
			wantContent: "",
			wantReason:  "模型输出还没结束就被 max_tokens 截断了",
		},
		{
			name:        "plain-text-with-comparison-operator",
			input:       "如果 a < b 且 x > 0，那就不动正文。",
			wantContent: "如果 a < b 且 x > 0，那就不动正文。",
			wantReason:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			completion := chatCompletion{
				Choices: []chatChoice{{
					Message: chatMessage{Role: "assistant", Content: tc.input},
				}},
			}
			normalizeChatCompletion(&completion)
			got := completion.Choices[0].Message
			if got.Content != tc.wantContent {
				t.Fatalf("content mismatch: got %q, want %q", got.Content, tc.wantContent)
			}
			if got.ReasoningContent != tc.wantReason {
				t.Fatalf("reasoning_content mismatch: got %q, want %q", got.ReasoningContent, tc.wantReason)
			}
		})
	}
}

func TestProviderThinkingOnlyTriggersFallback(t *testing.T) {
	var called []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		model, _ := req["model"].(string)
		called = append(called, model)
		if model == "thinking-broken" {
			writeJSON(w, http.StatusOK, map[string]any{
				"choices": []any{map[string]any{
					"message": map[string]any{
						"role":              "assistant",
						"content":           "<think>只顾着内部推理，没写正文</think>",
						"reasoning_content": "内部推理",
					},
				}},
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{
					"role":    "assistant",
					"content": "我接上了。",
				},
			}},
		})
	}))
	defer server.Close()

	runtime := &AgentRuntime{client: server.Client()}
	targets := []runtimeProviderTarget{
		{EndpointID: "primary", Protocol: "openai_chat_completion", Model: "thinking-broken", APIBase: server.URL, APIKey: "k1"},
		{EndpointID: "backup", Protocol: "openai_chat_completion", Model: "healthy-backup", APIBase: server.URL, APIKey: "k2"},
	}
	completion, usedIndex, err := runtime.chatCompletionWithTargets(
		context.Background(),
		map[string]any{"messages": []map[string]any{{"role": "user", "content": "测试"}}},
		targets,
		0,
		nil,
	)
	if err != nil {
		t.Fatalf("expected fallback to succeed, got err: %v", err)
	}
	if usedIndex != 1 {
		t.Fatalf("expected fallback index 1, got %d", usedIndex)
	}
	if len(called) != 2 || called[0] != "thinking-broken" || called[1] != "healthy-backup" {
		t.Fatalf("unexpected target call sequence: %v", called)
	}
	if completion.Choices[0].Message.Content != "我接上了。" {
		t.Fatalf("unexpected fallback content: %q", completion.Choices[0].Message.Content)
	}
}

func TestStreamDecodingPreservesReasoningAndExtraContent(t *testing.T) {
	streamBody := strings.Join([]string{
		`data: {"choices":[{"delta":{"reasoning_content":"先想一想："}}]}`,
		`data: {"choices":[{"delta":{"reasoning_content":"先查资料","thought_signature":"sig-stream-1"}}]}`,
		`data: {"choices":[{"delta":{"content":"<think>内联草稿</think>稍等，"}}]}`,
		`data: {"choices":[{"delta":{"content":"正在查。","tool_calls":[{"index":0,"id":"call_1","type":"function","extra_content":{"google":{"thought_signature":"sig-tool-1"}},"function":{"name":"web_search","arguments":"{\"q\":"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"上海天气\"}"}}]}}]}`,
		`data: [DONE]`,
	}, "\n\n") + "\n"

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(streamBody))
	}))
	defer server.Close()

	runtime := &AgentRuntime{client: server.Client()}
	var completion chatCompletion
	if err := runtime.postProviderJSON(t.Context(), server.URL, "k", map[string]any{"stream": true}, &completion); err != nil {
		t.Fatalf("stream request failed: %v", err)
	}
	if len(completion.Choices) != 1 {
		t.Fatalf("expected 1 choice, got %d", len(completion.Choices))
	}
	msg := completion.Choices[0].Message
	if msg.Content != "稍等，正在查。" {
		t.Fatalf("expected cleaned visible content, got %q", msg.Content)
	}
	if msg.ReasoningContent != "先想一想：先查资料" {
		t.Fatalf("expected preserved stream reasoning_content, got %q", msg.ReasoningContent)
	}
	if msg.ThoughtSignature != "sig-stream-1" {
		t.Fatalf("expected stream thought_signature, got %q", msg.ThoughtSignature)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Function.Name != "web_search" {
		t.Fatalf("unexpected streamed tool calls: %+v", msg.ToolCalls)
	}
	googleMeta, _ := msg.ToolCalls[0].ExtraContent["google"].(map[string]any)
	if googleMeta == nil || googleMeta["thought_signature"] != "sig-tool-1" {
		t.Fatalf("expected tool call extra_content preserved, got %+v", msg.ToolCalls[0].ExtraContent)
	}
}

func TestGroupDecisionAndStructuredJSONStripThinkingTags(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{
					"role":      "assistant",
					"reasoning": "先评估上下文相关性",
					"content":   "<think>群里是在喊我，应该回应</think>\n{\"action\":\"reply\"}",
				},
			}},
		})
	}))
	defer server.Close()

	runtime := &AgentRuntime{client: server.Client()}
	var completion chatCompletion
	if err := runtime.postProviderJSON(t.Context(), server.URL, "k", map[string]any{"stream": false}, &completion); err != nil {
		t.Fatalf("postProviderJSON failed: %v", err)
	}
	if len(completion.Choices) != 1 {
		t.Fatalf("expected 1 choice")
	}
	var parsed struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal([]byte(completion.Choices[0].Message.Content), &parsed); err != nil || parsed.Action != "reply" {
		t.Fatalf("expected clean JSON after stripping think block, content=%q err=%v", completion.Choices[0].Message.Content, err)
	}
	if completion.Choices[0].Message.ReasoningContent != "先评估上下文相关性" || completion.Choices[0].Message.Reasoning != "" {
		t.Fatalf("expected reasoning field normalized, got %+v", completion.Choices[0].Message)
	}
}

func TestAgentLoopRoundTripsReasoningAndExtraContentAcrossToolTurns(t *testing.T) {
	var round2AssistantMsg map[string]any
	turn := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn++
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request turn %d: %v", turn, err)
		}
		if turn == 1 {
			writeJSON(w, http.StatusOK, map[string]any{
				"choices": []any{map[string]any{
					"message": map[string]any{
						"role":              "assistant",
						"content":           "<think>先调用一下工具查查情况</think>",
						"reasoning_content": "模型思考步骤1",
						"thought_signature": "native-only-sig",
						"tool_calls": []any{map[string]any{
							"id":                "call_thinking_1",
							"type":              "function",
							"thought_signature": "native-call-sig",
							"extra_content":     map[string]any{"google": map[string]any{"thought_signature": "compat-sig-1"}},
							"function": map[string]any{
								"name":      "unknown_probe_tool",
								"arguments": "{}",
							},
						}},
					},
				}},
			})
			return
		}
		msgs, _ := req["messages"].([]any)
		for _, raw := range msgs {
			m, _ := raw.(map[string]any)
			if m["role"] == "assistant" {
				round2AssistantMsg = m
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{
					"role":              "assistant",
					"reasoning_content": "模型思考步骤2",
					"content":           "<think>整理语气再回</think>查了一下，这边暂无异常。",
				},
			}},
		})
	}))
	defer server.Close()

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	runtime.client = server.Client()

	reply, err := runtime.runAgentLoopWithTargets(
		t.Context(),
		runRecord{},
		"帮我看看状态",
		"你是阿栖，说话自然。",
		[]runtimeProviderTarget{{EndpointID: "chat", Protocol: "openai_chat_completion", Model: "gemini-3-flash-preview", APIBase: server.URL, APIKey: "k"}},
		runtimeToolPolicy{Authority: "member"},
		runtimeMessagePolicy{},
	)
	if err != nil {
		t.Fatalf("runAgentLoopWithTargets failed: %v", err)
	}
	if strings.Contains(reply.Text, "<think>") || strings.Contains(reply.Text, "整理语气再回") {
		t.Fatalf("thinking tag leaked to final reply: %q", reply.Text)
	}
	if reply.Text != "查了一下，这边暂无异常。" {
		t.Fatalf("unexpected final reply: %q", reply.Text)
	}
	if round2AssistantMsg == nil {
		t.Fatalf("expected assistant message in round 2 request")
	}
	if round2AssistantMsg["reasoning_content"] != "模型思考步骤1" {
		t.Fatalf("expected reasoning_content preserved in round 2, got %+v", round2AssistantMsg["reasoning_content"])
	}
	if _, hasTopSig := round2AssistantMsg["thought_signature"]; hasTopSig {
		t.Fatalf("expected top-level Gemini thought_signature stripped on OpenAI-compat payload")
	}
	toolCalls, _ := round2AssistantMsg["tool_calls"].([]any)
	if len(toolCalls) != 1 {
		t.Fatalf("expected 1 tool call in round 2 assistant message, got %+v", toolCalls)
	}
	tcMap, _ := toolCalls[0].(map[string]any)
	if _, hasCallSig := tcMap["thought_signature"]; hasCallSig {
		t.Fatalf("expected top-level tool call thought_signature stripped on OpenAI-compat payload")
	}
	extra, _ := tcMap["extra_content"].(map[string]any)
	googleExtra, _ := extra["google"].(map[string]any)
	if googleExtra == nil || googleExtra["thought_signature"] != "compat-sig-1" {
		t.Fatalf("expected extra_content.google.thought_signature preserved across tool turn, got %+v", tcMap)
	}
}

func TestStripThinkingTagsAndTelegramUnicodeIotaNoPanic(t *testing.T) {
	t.Parallel()
	// Turkish dotted capital I ('İ', U+0130, 2 UTF-8 bytes) expands to "i\u0307" (3 bytes)
	// under strings.ToLower, which previously caused slice-bounds panics or index corruption.
	cleaned, extracted := stripThinkingTags("<think>İİİİİİ inner reasoning</think>visible İ reply")
	if cleaned != "visible İ reply" {
		t.Fatalf("stripThinkingTags cleaned = %q, want %q", cleaned, "visible İ reply")
	}
	if extracted != "İİİİİİ inner reasoning" {
		t.Fatalf("stripThinkingTags extracted = %q, want %q", extracted, "İİİİİİ inner reasoning")
	}
	// Multiple blocks with mixed-case closing tags and trailing Turkish I.
	cleaned2, extracted2 := stripThinkingTags("<THINK>İ</ThInK>ok<Thought>İİ</THOUGHT>!")
	if cleaned2 != "ok!" || extracted2 != "İ\nİİ" {
		t.Fatalf("stripThinkingTags multi = (%q, %q), want (%q, %q)", cleaned2, extracted2, "ok!", "İ\nİİ")
	}
	// Telegram mention stripping with leading Turkish I characters must not panic or corrupt indices.
	gotMention := strings.TrimSpace(replaceCaseInsensitive("İİİ@MyBot hello İ @mybot!", "@mybot", ""))
	if gotMention != "İİİ hello İ !" {
		t.Fatalf("replaceCaseInsensitive with Turkish I = %q, want %q", gotMention, "İİİ hello İ !")
	}
}
