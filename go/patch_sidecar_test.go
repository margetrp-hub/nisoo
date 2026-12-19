package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPatchSidecarClassifyAndFailOpen(t *testing.T) {
	t.Setenv("ERDAI_PATCH_SIDECAR_URL", "")
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "")
	var rt *AgentRuntime
	if _, ok := rt.classifyMessageRoute(context.Background(), "在吗"); ok {
		t.Fatalf("expected disabled sidecar when ERDAI_PATCH_SIDECAR_URL is empty")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch r.URL.Path {
		case "/v1/route":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"label":      "chitchat_noise",
				"confidence": 0.96,
				"scores":     map[string]float64{"chitchat_noise": 0.96},
			})
		case "/v1/guard":
			if req.Text == "timeout" {
				time.Sleep(450 * time.Millisecond)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"label":      "robotic_service_slop",
				"confidence": 0.88,
				"scores":     map[string]float64{"robotic_service_slop": 0.88},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("ERDAI_PATCH_SIDECAR_URL", srv.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "secret-key")

	route, ok := rt.classifyMessageRoute(context.Background(), "在吗吃了吗")
	if !ok || route.Label != "chitchat_noise" || route.Confidence < 0.9 {
		t.Fatalf("unexpected route result: ok=%v route=%+v", ok, route)
	}

	guard, ok := rt.evaluateHumanReplyGuard(context.Background(), "建议您：1.多喝水")
	if !ok || guard.Label != "robotic_service_slop" || guard.Confidence < 0.8 {
		t.Fatalf("unexpected guard result: ok=%v guard=%+v", ok, guard)
	}

	if _, ok := rt.evaluateHumanReplyGuard(context.Background(), "timeout"); ok {
		t.Fatalf("expected fail-open false when sidecar exceeds timeout")
	}
}

func TestPatchSidecarRouteShortCircuitRerankFilterAndGuardRewrite(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	ctx := context.Background()

	var rewriteCount int
	var rewriteSystemPrompt string
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/route":
			var req struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if strings.Contains(req.Text, "在吗") {
				_ = json.NewEncoder(w).Encode(map[string]any{"label": "chitchat_noise", "confidence": 0.96})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"label": "persona_memory", "confidence": 0.91})
		case "/v1/rerank":
			var req struct {
				Documents []string `json:"documents"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			results := make([]map[string]any, 0, len(req.Documents))
			for idx, doc := range req.Documents {
				score := 0.12
				if strings.Contains(doc, "拌面") {
					score = 0.92
				}
				results = append(results, map[string]any{"index": idx, "relevance_score": score})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
		case "/v1/guard":
			var req struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if strings.Contains(req.Text, "多喝温水") {
				_ = json.NewEncoder(w).Encode(map[string]any{"label": "robotic_service_slop", "confidence": 0.89})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"label": "human_natural", "confidence": 0.97})
		default:
			http.NotFound(w, r)
		}
	}))
	defer sidecar.Close()

	llm := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rewriteCount++
		var payload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if len(payload.Messages) > 0 {
			rewriteSystemPrompt = payload.Messages[0].Content
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]string{
					"role":    "assistant",
					"content": "行了快去躺平歇着，明天再说！",
				},
			}},
		})
	}))
	defer llm.Close()
	rt.client = llm.Client()

	t.Setenv("ERDAI_PATCH_SIDECAR_URL", sidecar.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO provider_connections
		(id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-rerank-test', 'local-rerank', 'cohere_rerank', ?, 'ERDAI_LOCAL_SEMANTIC_KEY', 5, 1, ?, ?)`,
		sidecar.URL+"/v1", now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoints
		(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million,
		 quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('ep-rerank-test', 'local-rerank', 'erdai-reranker-v1', 1, '["rerank"]', 0, 0, 1, 1, 512, 'llm', '', ?, ?)`,
		now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoint_connections
		(endpoint_id, connection_id, updated_at) VALUES ('ep-rerank-test', 'conn-rerank-test', ?)`, now); err != nil {
		t.Fatal(err)
	}
	setTestIntegration(t, rt.configStore.db, "retrieval_policy", map[string]any{
		"enabled":           true,
		"mode":              "keyword",
		"vectorAlgorithm":   "local_hash",
		"minimumSimilarity": 0.0,
		"topK":              5,
		"candidateK":        10,
		"rerankEndpointId":  "ep-rerank-test",
	})

	insertDoc := func(id, title, content string) {
		h := sha256.Sum256([]byte(content))
		if _, err := rt.configStore.db.Exec(`INSERT INTO knowledge_documents
			(id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at)
			VALUES (?, 'ns-patch', ?, 'test://doc', ?, ?, '{}', ?, ?)`,
			id, title, content, hex.EncodeToString(h[:]), now, now); err != nil {
			t.Fatal(err)
		}
	}
	insertDoc("doc-1", "夜宵", "夜宵摊拌面加煎蛋真香")
	insertDoc("doc-2", "无关", "夜宵摊旁边有个无关公告")

	// 1. Chitchat route short-circuits retrieval
	items, err := rt.searchRuntimeKnowledge(ctx, "ns-patch", "在吗夜宵")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("expected chitchat_noise route short-circuit to return 0 items, got %d", len(items))
	}

	// 2. Non-chitchat runs keyword + rerank filter (<0.35 dropped)
	items, err = rt.searchRuntimeKnowledge(ctx, "ns-patch", "夜宵摊")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !strings.Contains(items[0].Snippet, "拌面") {
		t.Fatalf("expected rerank filter to keep only high-score item, got %+v", items)
	}

	// 3. Guard triggers rewrite on subtle slop
	rewritten := rt.ensureNaturalChatReplyForPersona(
		ctx,
		"doubao",
		"好累",
		"你是豆包。",
		"记得今天多喝温水早点休息呀。",
		llm.URL,
		"k",
		"openai",
		[]string{"m1"},
		0,
		nil,
		80,
		2,
	)
	if rewriteCount != 1 || !strings.Contains(rewriteSystemPrompt, "客服说教清单腔") || !strings.Contains(rewritten, "躺平歇着") {
		t.Fatalf("expected guard rewrite to trigger, count=%d prompt=%q out=%q", rewriteCount, rewriteSystemPrompt, rewritten)
	}
}

func TestPatchSidecarRerankCandidateCap6(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	ctx := context.Background()

	gotDocs := -1
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/route":
			writeJSON(w, http.StatusOK, map[string]any{"label": "knowledge_query", "confidence": 0.99})
		case "/v1/rerank":
			var req struct {
				Documents []string `json:"documents"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotDocs = len(req.Documents)
			results := make([]map[string]any, 0, len(req.Documents))
			for idx := range req.Documents {
				results = append(results, map[string]any{
					"index":           idx,
					"relevance_score": 0.9 - float64(idx)*0.05,
				})
			}
			writeJSON(w, http.StatusOK, map[string]any{"results": results})
		default:
			http.NotFound(w, r)
		}
	}))
	defer sidecar.Close()
	t.Setenv("ERDAI_PATCH_SIDECAR_URL", sidecar.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO provider_connections
		(id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('conn-rerank-cap', 'local-rerank', 'cohere_rerank', ?, 'ERDAI_LOCAL_SEMANTIC_KEY', 5, 1, ?, ?)`,
		sidecar.URL+"/v1", now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoints
		(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million,
		 quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('ep-rerank-cap', 'local-rerank', 'erdai-reranker-v1', 1, '["rerank"]', 0, 0, 1, 1, 512, 'llm', '', ?, ?)`,
		now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoint_connections
		(endpoint_id, connection_id, updated_at) VALUES ('ep-rerank-cap', 'conn-rerank-cap', ?)`, now); err != nil {
		t.Fatal(err)
	}
	setTestIntegration(t, rt.configStore.db, "retrieval_policy", map[string]any{
		"enabled":           true,
		"mode":              "keyword",
		"vectorAlgorithm":   "local_hash",
		"minimumSimilarity": 0.0,
		"topK":              5,
		"candidateK":        15,
		"rerankEndpointId":  "ep-rerank-cap",
	})

	for i := 0; i < 10; i++ {
		content := fmt.Sprintf("夜宵摊档口-%d-热干面与拌面配方", i)
		h := sha256.Sum256([]byte(content))
		if _, err := rt.configStore.db.Exec(`INSERT INTO knowledge_documents
			(id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at)
			VALUES (?, 'ns-cap', ?, 'test://doc', ?, ?, '{}', ?, ?)`,
			fmt.Sprintf("doc-%d", i), fmt.Sprintf("夜宵-%d", i), content, hex.EncodeToString(h[:]), now, now); err != nil {
			t.Fatal(err)
		}
	}

	items, err := rt.searchRuntimeKnowledge(ctx, "ns-cap", "夜宵摊")
	if err != nil {
		t.Fatal(err)
	}
	if gotDocs != 6 {
		t.Fatalf("expected rerank input capped at 6 candidates, got %d", gotDocs)
	}
	if len(items) == 0 {
		t.Fatalf("expected non-empty reranked items")
	}
}

func TestPatchSidecarRouteSkippedContextDedupesRouteCall(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	routeCalls := 0
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/route" {
			routeCalls++
			writeJSON(w, http.StatusOK, map[string]any{"label": "chitchat_noise", "confidence": 0.99})
			return
		}
		http.NotFound(w, r)
	}))
	defer sidecar.Close()
	t.Setenv("ERDAI_PATCH_SIDECAR_URL", sidecar.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")

	setTestIntegration(t, rt.configStore.db, "retrieval_policy", map[string]any{
		"enabled":           true,
		"mode":              "keyword",
		"vectorAlgorithm":   "local_hash",
		"minimumSimilarity": 0.0,
		"topK":              3,
	})

	if _, err := rt.searchRuntimeKnowledgeForRunNamespacesWithQueryVector(
		withPatchRouteSkippedCheck(context.Background()),
		"run-dedupe",
		[]string{"ns-dedupe"},
		"你好在吗",
		nil,
	); err != nil {
		t.Fatal(err)
	}
	if routeCalls != 0 {
		t.Fatalf("expected withPatchRouteSkippedCheck to skip duplicate /v1/route call, got %d calls", routeCalls)
	}
}

func TestPatchSidecarIdentityLeakBypassesPreserveFormattingAndFallsBack(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	llmFail := false
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/guard" {
			var req struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if strings.Contains(req.Text, "整理日常备忘") {
				writeJSON(w, http.StatusOK, map[string]any{"label": "ai_identity_leak", "confidence": 0.95})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"label": "human_natural", "confidence": 0.96})
			return
		}
		http.NotFound(w, r)
	}))
	defer sidecar.Close()
	t.Setenv("ERDAI_PATCH_SIDECAR_URL", sidecar.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")

	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if llmFail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]string{
					"role":    "assistant",
					"content": "哎呀别搞那么见外，咱直接先把这两件小事办了呗！",
				},
			}},
		})
	}))
	defer llm.Close()
	rt.client = llm.Client()

	formalLeak := "我可以为你做这些事情：\n1. 整理日常备忘\n2. 提供生活建议\n请问今天需要什么帮助？"
	policy := runtimeMessagePolicy{MaxReplyChars: 0, MaxReplySentences: 0}

	repaired := rt.finalizeAgentReplyForPersona(
		context.Background(),
		"doubao",
		"帮我整理一下今天的事",
		"你是豆包。",
		llm.URL,
		"k",
		"openai",
		[]string{"m1"},
		0,
		nil,
		policy,
		agentReply{Text: formalLeak},
		true,
	)
	if !strings.Contains(repaired.Text, "两件小事") {
		t.Fatalf("expected ai_identity_leak to bypass preserveFormatting and rewrite, got %q", repaired.Text)
	}

	llmFail = true
	fallback := rt.finalizeAgentReplyForPersona(
		context.Background(),
		"doubao",
		"帮我整理一下今天的事",
		"你是豆包。",
		llm.URL,
		"k",
		"openai",
		[]string{"m1"},
		0,
		nil,
		policy,
		agentReply{Text: formalLeak},
		true,
	)
	if strings.Contains(fallback.Text, "1. 整理日常备忘") {
		t.Fatalf("expected ai_identity_leak rewrite failure to fall back safely instead of leaking original, got %q", fallback.Text)
	}
}

func TestPatchSidecarChitchatRouteThreshold(t *testing.T) {
	if !isPatchRouteChitchat(patchSidecarClassification{
		Label:      "chitchat_noise",
		Confidence: 0.783171,
		Scores:     map[string]float64{"chitchat_noise": 0.783171, "general_qa_tech": 0.094208, "writing_task": 0.02109},
	}) {
		t.Fatalf("expected '你是谁' (0.783) to match chitchat threshold")
	}
	if !isPatchRouteChitchat(patchSidecarClassification{
		Label:      "chitchat_noise",
		Confidence: 0.560525,
		Scores:     map[string]float64{"chitchat_noise": 0.560525, "general_qa_tech": 0.282487, "writing_task": 0.038713},
	}) {
		t.Fatalf("expected soft chitchat (0.561 with qa<0.30 & writing<0.20) to match")
	}
	if isPatchRouteChitchat(patchSidecarClassification{
		Label:      "general_qa_tech",
		Confidence: 0.586794,
		Scores:     map[string]float64{"general_qa_tech": 0.586794, "chitchat_noise": 0.239039},
	}) {
		t.Fatalf("expected non-chitchat label not to match chitchat threshold")
	}
	if isPatchRouteChitchat(patchSidecarClassification{
		Label:      "chitchat_noise",
		Confidence: 0.56,
		Scores:     map[string]float64{"chitchat_noise": 0.56, "general_qa_tech": 0.35, "writing_task": 0.05},
	}) {
		t.Fatalf("expected borderline chitchat with qa>=0.30 not to trigger short-circuit")
	}
}

func TestCasualChatPrunesMCPAndBuiltInToolsWithoutFalsePositives(t *testing.T) {
	servers := []runtimeMCPServer{
		{ID: "ohlao-watch", Name: "基础设施监控", ToolPrefix: "watch", ApprovalMode: "auto", AllowedTools: []string{"cluster_overview", "host_containers"}},
		{ID: "context7-docs", Name: "Context7", ToolPrefix: "docs_", ApprovalMode: "confirm", AllowedTools: []string{"query-docs"}},
	}
	if !shouldSkipMCPForCasualChat("private", "你是谁", servers, true) {
		t.Fatalf("expected private casual chat to skip auto MCP discovery")
	}
	if shouldSkipMCPForCasualChat("private", "帮我查一下服务器状态", servers, true) {
		t.Fatalf("expected ops query in private chat to keep MCP discovery")
	}
	if shouldSkipMCPForCasualChat("private", "用 Context7 查文档", servers, true) {
		t.Fatalf("expected explicit MCP mention in private chat to keep MCP discovery")
	}
	if shouldSkipMCPForCasualChat("private", "你是谁", servers, false) {
		t.Fatalf("expected non-chitchat route to keep MCP discovery")
	}

	sampleTools := []map[string]any{
		{"type": "function", "function": map[string]any{"name": "memory_recall"}},
		{"type": "function", "function": map[string]any{"name": "grok_generate_image"}},
	}
	if pruned := filterCasualChatTools("private", "你是谁", false, true, sampleTools); len(pruned) != 0 {
		t.Fatalf("expected private chitchat to prune unused built-in tools, got %d", len(pruned))
	}
	for _, msg := range []string{"帮我画张图", "记住明天开会", "查一下容器健康状态"} {
		if kept := filterCasualChatTools("private", msg, false, true, sampleTools); len(kept) != len(sampleTools) {
			t.Fatalf("expected explicit tool cue %q to keep tools, got %d", msg, len(kept))
		}
	}
	if kept := filterCasualChatTools("private", "你是谁", true, true, sampleTools); len(kept) != len(sampleTools) {
		t.Fatalf("expected attachment message to keep tools, got %d", len(kept))
	}
	if kept := filterCasualChatTools("private", "你是谁", false, false, sampleTools); len(kept) != len(sampleTools) {
		t.Fatalf("expected routeChitchat=false to keep tools, got %d", len(kept))
	}
}

func TestPersonaImmersionBlocksAIConfessionAndFallsBack(t *testing.T) {
	if !replyBreaksPersonaImmersion("doubao", "你是机器人吗", "是呀，我是和你聊天的 AI，豆包是我聊天时用的角色。") {
		t.Fatalf("expected direct AI/role confession to trigger immersion blocker")
	}
	if !replyBreaksPersonaImmersion("doubao", "你是谁", "我是豆包，陪你聊天的 AI 虚拟伙伴，红围巾就是我的招牌呀～") {
		t.Fatalf("expected AI virtual partner confession to trigger immersion blocker")
	}
	if !replyBreaksPersonaImmersion("doubao", "你是机器人吗", "我是个AI，不是真人。") {
		t.Fatalf("expected explicit AI/non-human confession to trigger immersion blocker")
	}
	if replyBreaksPersonaImmersion("doubao", "你是机器人吗", "我才不是机器人呢，哪有机器人天天惦记吃夜宵的！") {
		t.Fatalf("expected playful denial not to false-trigger immersion blocker")
	}
	if replyBreaksPersonaImmersion("", "你是机器人吗", "我是个AI，不是真人。") {
		t.Fatalf("expected empty personaID not to break persona-less compatibility tests")
	}

	if !isHumanGuardIdentityLeak(patchSidecarClassification{Label: "ai_identity_leak", Confidence: 0.586}) {
		t.Fatalf("expected calibrated guard threshold >= 0.50 to catch 0.586 leak")
	}
	if !isHumanGuardIdentityLeakForMessage("你是机器人吗", patchSidecarClassification{
		Label:      "human_natural",
		Confidence: 0.552,
		Scores:     map[string]float64{"human_natural": 0.552, "ai_identity_leak": 0.4418},
	}) {
		t.Fatalf("expected identity question with leak score >= 0.35 to be intercepted")
	}

	rt := newIdleRuntime(t)
	defer rt.Close()
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/guard" {
			writeJSON(w, http.StatusOK, map[string]any{"label": "ai_identity_leak", "confidence": 0.586})
			return
		}
		http.NotFound(w, r)
	}))
	defer sidecar.Close()
	t.Setenv("ERDAI_PATCH_SIDECAR_URL", sidecar.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")

	llmFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer llmFail.Close()
	rt.client = llmFail.Client()

	out := rt.finalizeAgentReplyForPersona(
		context.Background(),
		"doubao",
		"你是机器人吗",
		"你是豆包。",
		llmFail.URL,
		"k",
		"openai",
		[]string{"m1"},
		0,
		nil,
		runtimeMessagePolicy{MaxReplyChars: 80, MaxReplySentences: 2},
		agentReply{Text: "是呀，我是和你聊天的 AI，豆包是我聊天时用的角色。"},
		true,
	)
	if strings.Contains(out.Text, "AI") || strings.Contains(out.Text, "聊天时用的角色") {
		t.Fatalf("expected immersion leak to fall back to doubao persona line, got %q", out.Text)
	}
}

func TestPatchChitchatLightModelRouteAndFallbackOrder(t *testing.T) {
	selectedModel := "gpt-6.1-sol"
	decision := nativeRouteDecision{
		Lane: "chat",
		Selected: &nativeRouteCandidate{
			Endpoint: nativeModelEndpoint{
				ID: "ohlao-gpt-6.1-sol", Model: "gpt-6.1-sol", ExecutionKind: "llm",
				InputCostPerMillion: 2.0, OutputCostPerMillion: 8.0, Health: "healthy",
			},
		},
		Fallbacks: []nativeRouteCandidate{
			{
				Endpoint: nativeModelEndpoint{
					ID: "smallice-gpt-6.1-sol", Model: "gpt-6.1-sol", ExecutionKind: "llm",
					InputCostPerMillion: 2.0, OutputCostPerMillion: 10.0, Health: "healthy",
				},
			},
			{
				Endpoint: nativeModelEndpoint{
					ID: "ohlao-gpt-5.6-sol", Model: "gpt-5.6-sol", ExecutionKind: "llm",
					InputCostPerMillion: 1.25, OutputCostPerMillion: 5.0, Health: "healthy",
				},
			},
		},
		Explanation: "primary chat route",
	}

	modelPtr := &selectedModel
	switched, fromID, toID := applyPatchChitchatLightModelRoute(&decision, &modelPtr, "")
	if !switched || fromID != "ohlao-gpt-6.1-sol" || toID != "ohlao-gpt-5.6-sol" {
		t.Fatalf("unexpected auto light switch: switched=%v from=%s to=%s", switched, fromID, toID)
	}
	if decision.Selected == nil || decision.Selected.Endpoint.ID != "ohlao-gpt-5.6-sol" || *modelPtr != "gpt-5.6-sol" {
		t.Fatalf("expected ohlao-gpt-5.6-sol selected, got %+v model=%q", decision.Selected, *modelPtr)
	}
	if len(decision.Fallbacks) < 2 || decision.Fallbacks[0].Endpoint.ID != "ohlao-gpt-6.1-sol" {
		t.Fatalf("expected original flagship moved to Fallbacks[0], got %+v", decision.Fallbacks)
	}

	// Non-chat lane must not switch
	visionDecision := decision
	visionDecision.Lane = "vision"
	if s, _, _ := applyPatchChitchatLightModelRoute(&visionDecision, &modelPtr, ""); s {
		t.Fatalf("expected non-chat lane not to switch light model")
	}

	// Explicit preferredEndpointID overrides cost comparison
	s, _, toID2 := applyPatchChitchatLightModelRoute(&decision, &modelPtr, "smallice-gpt-6.1-sol")
	if !s || toID2 != "smallice-gpt-6.1-sol" {
		t.Fatalf("expected explicit preferredEndpointID to take precedence, switched=%v to=%s", s, toID2)
	}
}

func TestCasualChitchatPromptPrunesSkillsAndSistersWB(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)

	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO worldbook_entries
		(id, persona_id, keys_json, secondary_keys_json, comment, content, enabled, constant, selective, priority, position, insertion_order, token_budget, created_at, updated_at)
		VALUES
		('wb-sisters-doubao', 'doubao', '[]', '[]', '女团互认背景', '姐妹互认：豆包、大肥鱼、哈吉米七人阵容', 1, 1, 0, 90, 'after_char', 0, 360, ?, ?),
		('doubao-tone', 'doubao', '[]', '[]', '红围巾口吻', '平时戴着红围巾哈哈傻乐', 1, 1, 0, 80, 'after_char', 0, 180, ?, ?)`,
		now, now, now, now,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO skills
		(id, name, description, instructions, enabled, activation_mode, triggers_json, attachment_kinds_json, required_tools_json, required_mcp_servers_json, allowed_authorities_json, persona_ids_json, priority, created_at, updated_at)
		VALUES ('sk-test', 'test-skill', '测试技能索引条目', '详细步骤', 1, 'any', '[]', '[]', '[]', '[]', '["member","admin"]', '[]', 10, ?, ?)`,
		now, now,
	); err != nil {
		t.Fatal(err)
	}

	casualPrepared, err := rt.configStore.prepareRuntime(corePreparePayload{
		Transport: "qq_official", ConversationKind: "private", SenderRef: "u1",
		Message: "你是机器人吗", personaID: "doubao", skipKnowledgeInjection: true,
		casualChitchatMode: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(casualPrepared.CompiledSystemPrompt, "可用技能索引") ||
		strings.Contains(casualPrepared.CompiledSystemPrompt, "七人阵容") {
		t.Fatalf("expected casual chitchat prompt to prune skills index and unrelated wb-sisters-*, got:\n%s", casualPrepared.CompiledSystemPrompt)
	}
	if !strings.Contains(casualPrepared.CompiledSystemPrompt, "平时戴着红围巾哈哈傻乐") {
		t.Fatalf("expected normal persona worldbook retained in casual chitchat prompt")
	}

	sisterMentionPrepared, err := rt.configStore.prepareRuntime(corePreparePayload{
		Transport: "qq_official", ConversationKind: "private", SenderRef: "u1",
		Message: "大肥鱼今天摸鱼了吗", personaID: "doubao", skipKnowledgeInjection: true,
		casualChitchatMode: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sisterMentionPrepared.CompiledSystemPrompt, "七人阵容") {
		t.Fatalf("expected mentioning sister name to retain wb-sisters-* entry")
	}
}

func TestPersonaSemanticEmbeddingsPersistedInSQLite(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	ctx := context.Background()

	ep := semanticEndpoint{ID: "ep-emb-persist", Model: "bge-v3-test"}
	vec := []float64{0.1, 0.2, 0.3, 0.4}
	rt.savePersistedPersonaVector(ctx, ep, "sample", "smp-1", "hash-v1", vec)

	rt.personaVecMu.Lock()
	rt.personaVectors = nil
	rt.personaVecMu.Unlock()

	got, ok := rt.loadPersistedPersonaVector(ctx, ep, "sample", "smp-1", "hash-v1")
	if !ok || len(got) != 4 || got[0] != 0.1 || got[3] != 0.4 {
		t.Fatalf("expected persisted persona vector loaded from SQLite, ok=%v got=%+v", ok, got)
	}
	if _, cached := rt.getCachedPersonaVector(rt.personaVectorCacheKey(ep, "sample", "smp-1", "hash-v1")); !cached {
		t.Fatalf("expected loadPersistedPersonaVector to warm in-memory personaVectors cache")
	}
	if _, staleOK := rt.loadPersistedPersonaVector(ctx, ep, "sample", "smp-1", "hash-v2"); staleOK {
		t.Fatalf("expected mismatched contentHash not to hit persisted vector")
	}
}

func TestMediaProviderCandidatesDoesNotDeadlockSingleConnPool(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.configStore.db.SetMaxOpenConns(1)

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for i, spec := range []struct {
		connID, provider, epID, model string
		priority                      float64
	}{
		{"conn-img-pref-1", "p-img-1", "ep-img-1", "m-img-1", 25},
		{"conn-img-pref-2", "p-img-2", "ep-img-2", "m-img-2", 20},
		{"conn-img-extra-3", "p-img-3", "ep-img-3", "m-img-3", 30},
	} {
		_ = i
		if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO provider_connections
			(id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
			VALUES (?, ?, 'openai_compatible', 'https://example.com/v1', 'ERDAI_IMAGE_API_KEY', 60, 1, ?, ?)`,
			spec.connID, spec.provider, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoints
			(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million,
			 quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
			VALUES (?, ?, ?, 1, '["image_generation"]', 0, 0, 1, ?, 4096, 'media', 'grok_generate_image', ?, ?)`,
			spec.epID, spec.provider, spec.model, spec.priority, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO model_endpoint_connections
			(endpoint_id, connection_id, updated_at) VALUES (?, ?, ?)`, spec.epID, spec.connID, now); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cands, err := rt.mediaProviderCandidates(ctx, []string{"conn-img-pref-1", "conn-img-pref-2"}, "image_generation")
	if err != nil {
		t.Fatalf("mediaProviderCandidates failed: %v", err)
	}
	if len(cands) != 3 {
		t.Fatalf("expected 3 image candidates without deadlock, got %d (%+v)", len(cands), cands)
	}
	if cands[0].Connection.ID != "conn-img-pref-1" || cands[1].Connection.ID != "conn-img-pref-2" || cands[2].Connection.ID != "conn-img-extra-3" {
		t.Fatalf("unexpected candidate ordering: %+v", cands)
	}
}

func TestPersonaImmersionBlocksServerDeploymentMetaTalk(t *testing.T) {
	rawMetaReply := "一般来说，这类聊天服务是部署在服务器上运行的；不过这次会话具体用的哪台机器、部署在哪里，我看不到。"
	if !replyBreaksPersonaImmersion("doubao", "你部署在服务器吗", rawMetaReply) {
		t.Fatalf("expected server deployment meta-talk to trigger immersion blocker")
	}
	if replyBreaksPersonaImmersion("", "你部署在服务器吗", rawMetaReply) {
		t.Fatalf("expected empty personaID not to break persona-less compatibility tests")
	}
	if replyBreaksPersonaImmersion("doubao", "你部署在服务器吗", "我才不是什么聊天服务，围着红围巾天天在这儿跟你唠嗑呢！") {
		t.Fatalf("expected playful denial with negation prefix not to false-trigger immersion blocker")
	}

	if lane := inferNativeLane("你部署在服务器吗", false, false); lane != "chat" {
		t.Fatalf("expected self infra probe lane=chat, got %q", lane)
	}
	if casualChatMessageNeedsTools("你部署在服务器吗") {
		t.Fatalf("expected self infra probe not to require tools")
	}
	if scene := naturalReplySceneFor("你部署在服务器吗"); scene != naturalReplySceneIdentity {
		t.Fatalf("expected self infra probe scene=identity, got %q", scene)
	}
	if lane := inferNativeLane("帮我查一下服务器状态", false, false); lane == "chat" {
		t.Fatalf("expected real ops query not to fall back to chat lane, got %q", lane)
	}
	if !casualChatMessageNeedsTools("帮我查一下服务器状态") {
		t.Fatalf("expected real ops query to require tools")
	}
	if lane := inferNativeLane("服务器接口和数据库有点问题", false, false); lane != "code" {
		t.Fatalf("expected server/db tech query lane=code, got %q", lane)
	}
	if lane := inferNativeLane("帮我部署一下服务", false, false); lane != "code" {
		t.Fatalf("expected deployment task lane=code, got %q", lane)
	}
	if lane := inferNativeLane("服务器报错502怎么排查", false, false); lane != "code" {
		t.Fatalf("expected troubleshooting query lane=code, got %q", lane)
	}

	rt := newIdleRuntime(t)
	defer rt.Close()
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/guard" {
			writeJSON(w, http.StatusOK, map[string]any{
				"label":      "human_natural",
				"confidence": 0.9795,
				"scores":     map[string]float64{"human_natural": 0.9795, "ai_identity_leak": 0.0132},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer sidecar.Close()
	t.Setenv("ERDAI_PATCH_SIDECAR_URL", sidecar.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")

	llmFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer llmFail.Close()
	rt.client = llmFail.Client()

	out := rt.finalizeAgentReplyForPersona(
		context.Background(),
		"doubao",
		"你部署在服务器吗",
		"你是豆包。",
		llmFail.URL,
		"k",
		"openai",
		[]string{"m1"},
		0,
		nil,
		runtimeMessagePolicy{MaxReplyChars: 80, MaxReplySentences: 2},
		agentReply{Text: rawMetaReply},
		true,
	)
	if strings.Contains(out.Text, "聊天服务") || strings.Contains(out.Text, "哪台机器") || strings.Contains(out.Text, "部署在哪里") {
		t.Fatalf("expected server deployment meta-talk to fall back to doubao persona line, got %q", out.Text)
	}
}

func TestEndpointCooldownSkipsDegradedLightModelAndSeedsV10(t *testing.T) {
	resetEndpointCooldownsForTest()
	defer resetEndpointCooldownsForTest()

	markEndpointDegraded("ep-cd-ohlao-56", 90*time.Second)
	if !isEndpointDegraded("ep-cd-ohlao-56") {
		t.Fatalf("expected ep-cd-ohlao-56 in cooldown")
	}

	selectedModel := "gpt-6.1-sol"
	decision := nativeRouteDecision{
		Lane: "chat",
		Selected: &nativeRouteCandidate{
			Endpoint: nativeModelEndpoint{
				ID: "ep-cd-ohlao-61", Model: "gpt-6.1-sol", ExecutionKind: "llm",
				InputCostPerMillion: 2.0, OutputCostPerMillion: 8.0, Health: "healthy",
			},
		},
		Fallbacks: []nativeRouteCandidate{
			{
				Endpoint: nativeModelEndpoint{
					ID: "ep-cd-ohlao-56", Model: "gpt-5.6-sol", ExecutionKind: "llm",
					InputCostPerMillion: 1.25, OutputCostPerMillion: 5.0, Health: "healthy",
				},
			},
			{
				Endpoint: nativeModelEndpoint{
					ID: "ep-cd-smallice-62", Model: "gpt-6.2-sol", ExecutionKind: "llm",
					InputCostPerMillion: 1.0, OutputCostPerMillion: 4.0, Health: "healthy",
				},
			},
		},
	}
	modelPtr := &selectedModel
	switched, _, toID := applyPatchChitchatLightModelRoute(&decision, &modelPtr, "")
	if !switched || toID != "ep-cd-smallice-62" {
		t.Fatalf("expected degraded ep-cd-ohlao-56 skipped and ep-cd-smallice-62 chosen, switched=%v toID=%q", switched, toID)
	}

	// Verify seedIdolPersonaTuningV10 enriches samples & cleans Red Queen Luna residue idempotently.
	rt := newIdleRuntime(t)
	defer rt.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, spec := range []struct{ id, name, sys string }{
		{"doubao", "豆包", "豆包"},
		{"xiaoman", "小助理", "小助理"},
		{"dafeiyu", "大肥鱼", "大肥鱼"},
		{"hajimi", "哈吉米", "哈吉米"},
		{"cmei", "C妹", "C妹"},
		{"gmei", "G妹", "G妹"},
		{"luna-lab", "露娜", "你是穹顶主控AI「露娜」"},
	} {
		_, _ = rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO personas (id, namespace, name, system_prompt, created_at, updated_at) VALUES (?, 'default', ?, ?, ?, ?)`,
			spec.id, spec.name, spec.sys, now, now,
		)
	}
	_, _ = rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES ('luna-lab', '{"personaId":"luna-lab","catchphrases":["冰美式还没凉","夜深好想事"],"expressionPrompt":"穹顶主控AI露娜"}', ?)`,
		now,
	)
	_, _ = rt.configStore.db.Exec(`DELETE FROM integration_settings WHERE id = ?`, idolPersonaTuningV10MarkerID)

	tx, err := rt.configStore.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := seedIdolPersonaTuningV10(tx, now); err != nil {
		_ = tx.Rollback()
		t.Fatalf("seedIdolPersonaTuningV10 failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var countLunaSamples int
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM persona_samples WHERE persona_id = 'luna-lab' AND source = 'erdai-agent | idol-tuning-v10'`).Scan(&countLunaSamples)
	if countLunaSamples != 18 {
		t.Fatalf("expected 18 v10 samples for luna-lab, got %d", countLunaSamples)
	}
	var sysPrompt string
	_ = rt.configStore.db.QueryRow(`SELECT system_prompt FROM personas WHERE id = 'luna-lab'`).Scan(&sysPrompt)
	if strings.Contains(sysPrompt, "主控AI") {
		t.Fatalf("expected 主控AI replaced in luna-lab system_prompt, got %q", sysPrompt)
	}
	prof, pErr := rt.configStore.personaRuntimeProfile("luna-lab")
	if pErr != nil || len(prof.Catchphrases) == 0 || prof.Catchphrases[0] != "穹顶在线" || strings.Contains(prof.ExpressionPrompt, "主控AI") {
		t.Fatalf("expected luna-lab catchphrases & expressionPrompt updated for Luna, got %+v err=%v", prof, pErr)
	}
}

func TestPatchSidecarRouterV5MemoryWorthAndGuardV3Context(t *testing.T) {
	var seenGuardContext string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text    string `json:"text"`
			Context string `json:"context"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch r.URL.Path {
		case "/v1/route":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"label":                   "persona_memory",
				"confidence":              0.92,
				"scores":                  map[string]float64{"persona_memory": 0.92},
				"emotion":                 "neutral",
				"emotion_confidence":      0.88,
				"social":                  "normal",
				"social_confidence":       0.91,
				"memory_worth":            "skip",
				"memory_worth_confidence": 0.94,
			})
		case "/v1/guard":
			seenGuardContext = req.Context
			if strings.Contains(req.Context, "附件=无") && strings.Contains(req.Text, "发给你啦") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"label":      "unbacked_or_ooc",
					"confidence": 0.96,
					"scores":     map[string]float64{"unbacked_or_ooc": 0.96},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"label":      "human_natural",
				"confidence": 0.95,
				"scores":     map[string]float64{"human_natural": 0.95},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("ERDAI_PATCH_SIDECAR_URL", srv.URL)
	t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", "test-semantic-key")
	var rt *AgentRuntime

	route, ok := rt.classifyMessageRoute(context.Background(), "考考你还记得我忌口什么吗")
	if !ok || route.MemoryWorth != "skip" {
		t.Fatalf("expected memory_worth=skip from router-v5, got ok=%v route=%+v", ok, route)
	}
	if isPatchRouteMemoryWorthSave(route) {
		t.Fatalf("expected memory_worth=skip to prevent false auto-capture")
	}
	if !isPatchRouteMemoryWorthSave(patchSidecarClassification{Label: "persona_memory", Confidence: 0.9, MemoryWorth: "save", MemoryWorthConfidence: 0.88}) {
		t.Fatalf("expected memory_worth=save to allow auto-capture")
	}
	if !isPatchRouteMemoryWorthSave(patchSidecarClassification{Label: "persona_memory", Confidence: 0.9}) {
		t.Fatalf("expected backward-compat v4 persona_memory fallback to still allow auto-capture")
	}

	ctxNoAtt := buildHumanGuardContext("dafeiyu", nil, "来个你们二次元的合照")
	if !strings.Contains(ctxNoAtt, "角色=大肥鱼") || !strings.Contains(ctxNoAtt, "附件=无") {
		t.Fatalf("unexpected no-attachment guard context: %q", ctxNoAtt)
	}
	gUnbacked, ok := rt.evaluateHumanReplyGuardWithContext(context.Background(), ctxNoAtt, "二次元合照刚拍好发给你啦！")
	if !ok || !isHumanGuardUnbackedOrOOC(gUnbacked) || seenGuardContext != ctxNoAtt {
		t.Fatalf("expected unbacked_or_ooc when 附件=无, got ok=%v guard=%+v seenCtx=%q", ok, gUnbacked, seenGuardContext)
	}

	ctxWithImg := buildHumanGuardContext("xiaoman", []agentAttachment{{Kind: "image"}}, "来张自拍")
	if !strings.Contains(ctxWithImg, "角色=小助理") || !strings.Contains(ctxWithImg, "附件=图片") {
		t.Fatalf("expected xiaoman mapped to 小助理 and 附件=图片, got %q", ctxWithImg)
	}
	gOK, ok := rt.evaluateHumanReplyGuardWithContext(context.Background(), ctxWithImg, "自拍刚拍好发给你啦！")
	if !ok || gOK.Label != "human_natural" {
		t.Fatalf("expected human_natural when 附件=图片, got ok=%v guard=%+v", ok, gOK)
	}
}

func TestPatchSidecarKeyRequiredBeforeNetworkAndCache(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"label":"normal"}`)
	}))
	defer srv.Close()
	t.Setenv("ERDAI_PATCH_SIDECAR_URL", srv.URL)
	var rt *AgentRuntime
	for _, tc := range []struct {
		key   string
		ok    bool
		count int32
	}{{"", false, 0}, {"test-key", true, 1}, {" \t", false, 1}, {"wrong", false, 2}, {"test-key", true, 2}} {
		t.Setenv("ERDAI_LOCAL_SEMANTIC_KEY", tc.key)
		_, ok := rt.classifyMessageRoute(context.Background(), "sample")
		if ok != tc.ok || calls.Load() != tc.count {
			t.Fatalf("got ok=%v calls=%d, expected ok=%v calls=%d", ok, calls.Load(), tc.ok, tc.count)
		}
	}
}
