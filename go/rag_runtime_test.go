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

func TestSyncKnowledgeChunksRebuildsWhenPolicyChangesButCountMatches(t *testing.T) {
	store, err := openCoreConfigStore(t.TempDir() + "/core.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	content := strings.Repeat("甲", 590) + "。" + strings.Repeat("乙", 62)
	hash := sha256.Sum256([]byte(content))
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = store.db.Exec(`INSERT INTO knowledge_documents
		(id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at)
		VALUES ('chunk-policy', 'default', '策略切换', '', ?, ?, '{}', ?, ?)`,
		content, hex.EncodeToString(hash[:]), now, now); err != nil {
		t.Fatal(err)
	}
	runtime := &AgentRuntime{configStore: store}
	first := defaultRetrievalPolicy()
	first.ChunkSize, first.ChunkOverlap = 600, 100
	if err = runtime.syncKnowledgeChunks(context.Background(), "default", first); err != nil {
		t.Fatal(err)
	}
	var firstLength, firstCount int
	if err = store.db.QueryRow(`SELECT length(content),
		(SELECT count(*) FROM knowledge_chunks WHERE document_id = 'chunk-policy')
		FROM knowledge_chunks WHERE document_id = 'chunk-policy' AND ordinal = 0`).Scan(&firstLength, &firstCount); err != nil {
		t.Fatal(err)
	}
	second := first
	second.ChunkSize, second.ChunkOverlap = 360, 60
	if err = runtime.syncKnowledgeChunks(context.Background(), "default", second); err != nil {
		t.Fatal(err)
	}
	var secondLength, secondCount int
	if err = store.db.QueryRow(`SELECT length(content),
		(SELECT count(*) FROM knowledge_chunks WHERE document_id = 'chunk-policy')
		FROM knowledge_chunks WHERE document_id = 'chunk-policy' AND ordinal = 0`).Scan(&secondLength, &secondCount); err != nil {
		t.Fatal(err)
	}
	if firstCount != secondCount || firstCount != 2 {
		t.Fatalf("chunk counts = %d -> %d, want the same two chunks", firstCount, secondCount)
	}
	if firstLength == secondLength || secondLength > second.ChunkSize {
		t.Fatalf("first chunk length = %d -> %d, want rebuilt at <= %d", firstLength, secondLength, second.ChunkSize)
	}
}

func TestSyncKnowledgeChunksRefreshesMetadataWithUnchangedContent(t *testing.T) {
	store, err := openCoreConfigStore(t.TempDir() + "/core.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	content := "同一正文保持不变。"
	hash := sha256.Sum256([]byte(content))
	if _, err = store.db.Exec(`INSERT INTO knowledge_documents (id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at) VALUES ('metadata-refresh', 'old-ns', '旧标题', '', ?, ?, '{}', '', '')`, content, hex.EncodeToString(hash[:])); err != nil {
		t.Fatal(err)
	}
	runtime := &AgentRuntime{configStore: store}
	policy := defaultRetrievalPolicy()
	if err = runtime.syncKnowledgeChunks(context.Background(), "old-ns", policy); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec(`UPDATE knowledge_documents SET namespace = 'new-ns', title = '新标题' WHERE id = 'metadata-refresh'`); err != nil {
		t.Fatal(err)
	}
	if err = runtime.syncKnowledgeChunks(context.Background(), "new-ns", policy); err != nil {
		t.Fatal(err)
	}
	var namespace, title string
	if err = store.db.QueryRow(`SELECT namespace, title FROM knowledge_chunks WHERE document_id = 'metadata-refresh'`).Scan(&namespace, &title); err != nil {
		t.Fatal(err)
	}
	if namespace != "new-ns" || title != "新标题" {
		t.Fatalf("chunk metadata = %q / %q", namespace, title)
	}
}

func TestSplitKnowledgeContentHonorsBoundariesAndOverlap(t *testing.T) {
	parts := splitKnowledgeContent("甲乙丙丁。戊己庚辛！壬癸子丑？寅卯辰巳。", 8, 2)
	if len(parts) < 3 {
		t.Fatalf("chunks = %#v", parts)
	}
	for index, part := range parts {
		if len([]rune(part)) > 8 {
			t.Fatalf("chunk %d exceeds size: %q", index, part)
		}
	}
	previous := []rune(parts[0])
	if len(previous) < 2 || !strings.Contains(parts[1], string(previous[len(previous)-2:])) {
		t.Fatalf("overlap was not retained: %#v", parts)
	}
}

func TestRuntimeKnowledgeUsesRemoteEmbeddingRerankAndCache(t *testing.T) {
	var embeddingCalls atomic.Int32
	var rerankCalls atomic.Int32
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/embeddings":
			embeddingCalls.Add(1)
			var payload struct {
				Input []string `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			data := make([]map[string]any, len(payload.Input))
			for index, input := range payload.Input {
				vector := []float64{0, 1}
				if strings.Contains(input, "alpha") {
					vector = []float64{1, 0}
				}
				data[index] = map[string]any{"index": index, "embedding": vector}
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": data})
		case "/rerank":
			rerankCalls.Add(1)
			var payload struct {
				Documents []string `json:"documents"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			results := make([]map[string]any, len(payload.Documents))
			for index := range payload.Documents {
				results[index] = map[string]any{"index": index, "relevance_score": float64(len(payload.Documents) - index)}
			}
			writeJSON(w, http.StatusOK, map[string]any{"results": results})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	t.Setenv("ERDAI_RAG_EMBED_KEY", "embedding-secret")
	t.Setenv("ERDAI_RAG_RERANK_KEY", "rerank-secret")
	store, err := openCoreConfigStore(t.TempDir() + "/core.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	content := "alpha knowledge is authoritative. beta context is secondary. gamma context remains available."
	hash := sha256.Sum256([]byte(content))
	if _, err = store.db.Exec(`INSERT INTO knowledge_documents
		(id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at)
		VALUES ('doc-rag', 'default', 'alpha guide', 'https://source.example/alpha', ?, ?, '{}', ?, ?)`,
		content, hex.EncodeToString(hash[:]), now, now); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ id, provider, protocol, model, capability, key string }{
		{"embed-endpoint", "embed-provider", "openai_embeddings", "embed-model", "embedding", "ERDAI_RAG_EMBED_KEY"},
		{"rerank-endpoint", "rerank-provider", "cohere_rerank", "rerank-model", "rerank", "ERDAI_RAG_RERANK_KEY"},
	} {
		connectionID := item.id + "-connection"
		if _, err = store.db.Exec(`INSERT INTO provider_connections
			(id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 5, 1, ?, ?)`, connectionID, item.provider, item.protocol,
			provider.URL, item.key, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err = store.db.Exec(`INSERT INTO model_endpoints
			(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million,
			 quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
			VALUES (?, ?, ?, 1, ?, 0, 0, 1, 1, 1000, 'llm', '', ?, ?)`, item.id, item.provider,
			item.model, "[\""+item.capability+"\"]", now, now); err != nil {
			t.Fatal(err)
		}
		if _, err = store.db.Exec(`INSERT INTO model_endpoint_connections
			(endpoint_id, connection_id, updated_at) VALUES (?, ?, ?)`, item.id, connectionID, now); err != nil {
			t.Fatal(err)
		}
	}
	setTestIntegration(t, store.db, "retrieval_policy", map[string]any{
		"enabled": true, "mode": "hybrid", "vectorAlgorithm": "remote_embedding",
		"embeddingEndpointId": "embed-endpoint", "rerankEndpointId": "rerank-endpoint",
		"dimensions": 2, "minimumSimilarity": 0, "topK": 1, "candidateK": 10,
		"chunkSize": 32, "chunkOverlap": 4,
	})
	runtime := &AgentRuntime{configStore: store, client: provider.Client()}
	items, err := runtime.searchRuntimeKnowledge(t.Context(), "default", "alpha")
	if err != nil || len(items) != 1 || items[0].ID == "" {
		t.Fatalf("remote RAG = %#v, err=%v", items, err)
	}
	firstEmbeddings, firstReranks := embeddingCalls.Load(), rerankCalls.Load()
	if firstEmbeddings < 2 || firstReranks != 1 {
		t.Fatalf("remote calls = embeddings:%d rerank:%d", firstEmbeddings, firstReranks)
	}
	if _, err = runtime.searchRuntimeKnowledge(t.Context(), "default", "alpha"); err != nil {
		t.Fatal(err)
	}
	if embeddingCalls.Load() != firstEmbeddings+1 {
		t.Fatalf("cached chunk embeddings were recomputed: %d -> %d", firstEmbeddings, embeddingCalls.Load())
	}
}

func TestKeywordChunkScoresHandlesNaturalChineseAndFallback(t *testing.T) {
	store, err := openCoreConfigStore(t.TempDir() + "/core.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	insertVectorTestDocument(t, store, "doc-q", "量子计算", "量子纠错可以降低量子比特噪声。")
	insertVectorTestDocument(t, store, "doc-f", "厨房菜谱", "番茄炒蛋需要番茄和鸡蛋。")

	runtime := &AgentRuntime{configStore: store}
	policy := defaultRetrievalPolicy()
	if err := runtime.syncKnowledgeChunks(t.Context(), "default", policy); err != nil {
		t.Fatal(err)
	}
	chunks, err := runtime.loadKnowledgeChunksForNamespaces(t.Context(), []string{"default"})
	if err != nil {
		t.Fatal(err)
	}
	chunkDoc := map[string]string{}
	for _, c := range chunks {
		chunkDoc[c.ID] = c.DocumentID
	}

	for _, query := range []string{
		"请问量子纠错到底可以降低什么噪声啊？",
		`量子"纠错 OR NOT * - ()`,
		"噪声",
	} {
		scores := runtime.keywordChunkScoresForNamespaces(t.Context(), []string{"default"}, query, 10)
		hitQuantum := false
		for id, score := range scores {
			if chunkDoc[id] == "doc-q" && score > 0 {
				hitQuantum = true
			}
		}
		if !hitQuantum {
			t.Fatalf("query %q missed quantum chunk: scores=%v", query, scores)
		}
	}

	twoChar := runtime.keywordChunkScoresForNamespaces(t.Context(), []string{"default"}, "番茄", 10)
	hitFood := false
	for id, score := range twoChar {
		if chunkDoc[id] == "doc-f" && score > 0 {
			hitFood = true
		}
	}
	if !hitFood {
		t.Fatalf("two-char chunk query missed food chunk: scores=%v", twoChar)
	}
}

func TestRerankKnowledgeWithChatSendsStringContent(t *testing.T) {
	var seenUserContentType string
	var seenUserContentStr string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		messages, _ := body["messages"].([]any)
		if len(messages) >= 2 {
			msg1, _ := messages[1].(map[string]any)
			switch v := msg1["content"].(type) {
			case string:
				seenUserContentType = "string"
				seenUserContentStr = v
			default:
				seenUserContentType = fmt.Sprintf("%T", v)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"results\":[{\"index\":0,\"relevance_score\":0.25},{\"index\":1,\"relevance_score\":0.92}]}"}}]}`))
	}))
	defer server.Close()

	runtime := &AgentRuntime{client: server.Client()}
	endpoint := semanticEndpoint{
		ID:       "chat-rerank",
		Protocol: "openai_chat_rerank",
		APIBase:  server.URL + "/v1",
		Model:    "rerank-chat-test",
	}
	chunks := []knowledgeChunk{
		{ID: "chunk-a", Title: "菜谱", Content: "番茄炒蛋步骤"},
		{ID: "chunk-b", Title: "量子计算", Content: "量子纠错降低噪声"},
	}
	scores, err := runtime.rerankKnowledgeWithChat(t.Context(), endpoint, "量子纠错", chunks)
	if err != nil {
		t.Fatalf("rerankKnowledgeWithChat failed: %v", err)
	}
	if seenUserContentType != "string" {
		t.Fatalf("messages[1].content type = %q, want string", seenUserContentType)
	}
	var decoded struct {
		Query     string           `json:"query"`
		Documents []map[string]any `json:"documents"`
	}
	if err := json.Unmarshal([]byte(seenUserContentStr), &decoded); err != nil {
		t.Fatalf("messages[1].content is not valid JSON string: %v (raw=%q)", err, seenUserContentStr)
	}
	if decoded.Query != "量子纠错" || len(decoded.Documents) != 2 {
		t.Fatalf("decoded rerank payload = %+v", decoded)
	}
	if scores["chunk-b"] <= scores["chunk-a"] || scores["chunk-b"] < 0.9 {
		t.Fatalf("unexpected rerank scores = %+v", scores)
	}
}

func seedBenchmarkRAGCorpus(b *testing.B, count int) *coreConfigStore {
	b.Helper()
	store, err := openCoreConfigStore(b.TempDir() + "/rag_bench.sqlite3")
	if err != nil {
		b.Fatal(err)
	}
	tx, err := store.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	stmt, err := tx.Prepare(`
		INSERT INTO knowledge_documents (
			id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at
		) VALUES (?, 'default', ?, '', ?, ?, '{}', ?, ?)
	`)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < count; i++ {
		title := fmt.Sprintf("技术主题文档-%04d", i)
		content := fmt.Sprintf("第 %d 篇关于分布式系统缓存一致性和性能优化的架构说明。", i)
		if i == count/2 {
			title = "量子纠错算法优化"
			content = "量子纠错编码通过表面码显著降低量子比特噪声和逻辑门错误率。"
		}
		h := sha256.Sum256([]byte(content))
		if _, err = stmt.Exec(fmt.Sprintf("doc-%04d", i), title, content, hex.EncodeToString(h[:]), now, now); err != nil {
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return store
}

func BenchmarkRAGSearchFlatMatrix(b *testing.B) {
	store := seedBenchmarkRAGCorpus(b, 500)
	defer store.Close()
	runtime := &AgentRuntime{configStore: store}
	ctx := context.Background()
	if _, err := runtime.searchRuntimeKnowledge(ctx, "default", "量子纠错算法优化"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items, err := runtime.searchRuntimeKnowledge(ctx, "default", "量子纠错算法优化")
		if err != nil || len(items) == 0 {
			b.Fatalf("searchRuntimeKnowledge: items=%d err=%v", len(items), err)
		}
	}
}

func BenchmarkRAGHybridLocalHash(b *testing.B) {
	store := seedBenchmarkRAGCorpus(b, 500)
	defer store.Close()
	if _, err := store.searchHybridKnowledge("default", "量子纠错算法优化", 0); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items, err := store.searchHybridKnowledge("default", "量子纠错算法优化", 0)
		if err != nil || len(items) == 0 {
			b.Fatalf("searchHybridKnowledge: items=%d err=%v", len(items), err)
		}
	}
}

func BenchmarkRAGRemoteCached(b *testing.B) {
	store := seedBenchmarkRAGCorpus(b, 100)
	defer store.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i, text := range req.Input {
			vec := localHashVector(text, 64)
			data[i] = map[string]any{"index": i, "embedding": vec}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer server.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	b.Setenv("ERDAI_BENCH_EMBED_KEY", "bench-secret")
	if _, err := store.db.Exec(`INSERT INTO provider_connections
		(id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('bench-embed-conn', 'bench', 'openai_embeddings', ?, 'ERDAI_BENCH_EMBED_KEY', 5, 1, ?, ?)`,
		server.URL, now, now); err != nil {
		b.Fatal(err)
	}
	if _, err := store.db.Exec(`INSERT INTO model_endpoints
		(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million,
		 quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('bench-embed', 'bench', 'bench-embed-v1', 1, '["embedding"]', 0, 0, 1, 1, 8192, 'llm', '', ?, ?)`,
		now, now); err != nil {
		b.Fatal(err)
	}
	if _, err := store.db.Exec(`INSERT INTO model_endpoint_connections
		(endpoint_id, connection_id, updated_at) VALUES ('bench-embed', 'bench-embed-conn', ?)`, now); err != nil {
		b.Fatal(err)
	}
	rawPolicy, _ := json.Marshal(map[string]any{
		"enabled": true, "mode": "hybrid", "vectorAlgorithm": "remote_embedding",
		"embeddingEndpointId": "bench-embed", "dimensions": 64, "minimumSimilarity": 0, "topK": 4, "candidateK": 16,
	})
	if _, err := store.db.Exec(`
		INSERT INTO integration_settings (id, config_json, updated_at) VALUES ('retrieval_policy', ?, ?)
		ON CONFLICT(id) DO UPDATE SET config_json = excluded.config_json, updated_at = excluded.updated_at
	`, string(rawPolicy), now); err != nil {
		b.Fatal(err)
	}

	runtime := &AgentRuntime{configStore: store, client: server.Client()}
	ctx := context.Background()
	if _, err := runtime.searchRuntimeKnowledge(ctx, "default", "量子纠错算法优化"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items, err := runtime.searchRuntimeKnowledge(ctx, "default", "量子纠错算法优化")
		if err != nil || len(items) == 0 {
			b.Fatalf("searchRuntimeKnowledge(remote): items=%d err=%v", len(items), err)
		}
	}
}
