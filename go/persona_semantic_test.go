package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func setupSemanticPersonaFixture(t *testing.T, dbPath string, apiBase string, minSim float64, returnServerError bool, callCount *atomic.Int32) (*coreConfigStore, *AgentRuntime, func()) {
	t.Helper()
	var server *httptest.Server
	if apiBase == "" {
		server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			callCount.Add(1)
			if returnServerError {
				http.Error(w, "upstream overloaded", http.StatusInternalServerError)
				return
			}
			var payload struct {
				Input []string `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			data := make([]map[string]any, len(payload.Input))
			for idx, text := range payload.Input {
				vec := []float64{0, 1}
				if strings.Contains(text, "小学数学") || strings.Contains(text, "自信算偏") || strings.Contains(text, "红围巾暗号") {
					vec = []float64{1, 0}
				}
				data[idx] = map[string]any{"index": idx, "embedding": vec}
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": data})
		}))
		apiBase = server.URL
	}

	t.Setenv("ERDAI_TEST_SEMANTIC_KEY", "test-semantic-secret")
	store, err := openCoreConfigStore(dbPath)
	if err != nil {
		if server != nil {
			server.Close()
		}
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = store.db.Exec(`
		DELETE FROM persona_samples WHERE persona_id = 'doubao';
		DELETE FROM worldbook_entries WHERE persona_id = 'doubao';
		INSERT INTO persona_samples (
			id, persona_id, scene_tags_json, relationship_stage, emotion, context,
			candidate_replies_json, forbidden_expressions_json, source, weight, enabled,
			created_at, updated_at
		) VALUES (
			'sem-sample-math', 'doubao', '["算错账"]', '熟人', '元气', '自信算偏后哈哈糊弄过去',
			'["三十四！哎不对三十五？哈哈不管了"]', '["请问需要什么帮助"]', 'test://semantic', 15, 1,
			?, ?
		), (
			'sem-sample-other', 'doubao', '["下雨天"]', '熟人', '平静', '撑伞出门买热豆浆',
			'["下雨天窝被窝最舒服了"]', '[]', 'test://semantic', 10, 1,
			?, ?
		);
		INSERT INTO worldbook_entries (
			id, persona_id, keys_json, secondary_keys_json, comment, content,
			enabled, constant, selective, priority, position, insertion_order, token_budget, created_at, updated_at
		) VALUES (
			'sem-wb-scarf', 'doubao', '["围巾"]', '[]', '红围巾暗号', '红围巾是豆包抢前排时的标志动作，被提及时会原地甩圈。',
			1, 0, 0, 10, 'after_char', 0, NULL, ?, ?
		), (
			'sem-wb-const', 'doubao', '[]', '[]', '常驻设定', '常驻红围巾底设。',
			1, 1, 0, 20, 'after_char', 1, NULL, ?, ?
		);
	`, now, now, now, now, now, now, now, now)
	if err != nil {
		store.Close()
		if server != nil {
			server.Close()
		}
		t.Fatal(err)
	}

	_, err = store.db.Exec(`
		INSERT INTO provider_connections
			(id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES ('sem-conn', 'sem-provider', 'openai_embeddings', ?, 'ERDAI_TEST_SEMANTIC_KEY', 5, 1, ?, ?);
		INSERT INTO model_endpoints
			(id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million,
			 quality_score, priority, max_context_tokens, execution_kind, adapter_ref, created_at, updated_at)
		VALUES ('sem-embed', 'sem-provider', 'bge-small-test', 1, '["embedding"]', 0, 0, 1, 1, 2048, 'llm', '', ?, ?);
		INSERT INTO model_endpoint_connections (endpoint_id, connection_id, updated_at) VALUES ('sem-embed', 'sem-conn', ?);
	`, apiBase, now, now, now, now, now)
	if err != nil {
		store.Close()
		if server != nil {
			server.Close()
		}
		t.Fatal(err)
	}

	setTestIntegration(t, store.db, "retrieval_policy", map[string]any{
		"enabled": true, "mode": "hybrid", "vectorAlgorithm": "remote_embedding",
		"embeddingEndpointId": "sem-embed", "dimensions": 2,
		"keywordWeight": 0.15, "vectorWeight": 0.85,
		"minimumSimilarity": 0.08,
		"personaSemanticEnabled": true, "personaSemanticMinSimilarity": minSim,
		"topK": 5, "candidateK": 24,
	})

	var httpClient *http.Client
	if server != nil {
		httpClient = server.Client()
	}
	rt := &AgentRuntime{configStore: store, client: httpClient}
	cleanup := func() {
		store.Close()
		if server != nil {
			server.Close()
		}
	}
	return store, rt, cleanup
}

func TestPersonaSemanticEnrichesUnmatchedSamplesAndWorldbookAndCaches(t *testing.T) {
	var calls atomic.Int32
	_, rt, cleanup := setupSemanticPersonaFixture(t, t.TempDir()+"/core.sqlite3", "", 0.62, false, &calls)
	defer cleanup()

	// 查询完全不含 "算错账"/"围巾" 关键词，纯靠向量语义余弦=1.0 命中
	query := "这小学数学是体育老师教的吧"
	prepared := preparedRuntimeData{
		CompiledSystemPrompt: "BASE_PROMPT",
		ActivePersona:        &nativeActivePersona{ID: "doubao", Namespace: "default", Name: "豆包"},
		WorldbookContext: nativeWorldbookContext{Items: []nativeWorldbookContextItem{
			{ID: "sem-wb-const", Comment: "常驻设定", Position: "after_char"},
		}},
		PersonaSampleContext: nativePersonaSampleContext{Items: []nativePersonaSampleContextItem{}},
	}

	qVec := rt.enrichPreparedPersonaWithSemantics(t.Context(), "", "doubao", query, &prepared)
	if len(qVec) != 2 {
		t.Fatalf("expected reused query vector len=2, got %v", qVec)
	}
	if !strings.Contains(prepared.CompiledSystemPrompt, "语义补充命中设定") ||
		!strings.Contains(prepared.CompiledSystemPrompt, "红围巾暗号") {
		t.Fatalf("expected semantic worldbook in prompt, got:\n%s", prepared.CompiledSystemPrompt)
	}
	if !strings.Contains(prepared.CompiledSystemPrompt, "语义补充口吻参考") ||
		!strings.Contains(prepared.CompiledSystemPrompt, "三十四！哎不对三十五") {
		t.Fatalf("expected semantic sample in prompt, got:\n%s", prepared.CompiledSystemPrompt)
	}
	if strings.Contains(prepared.CompiledSystemPrompt, "下雨天窝被窝最舒服了") {
		t.Fatalf("unexpected low-similarity sample in prompt")
	}
	if len(prepared.PersonaSampleContext.Items) != 1 || prepared.PersonaSampleContext.Items[0].ID != "sem-sample-math" {
		t.Fatalf("unexpected PersonaSampleContext items: %#v", prepared.PersonaSampleContext.Items)
	}
	if len(prepared.WorldbookContext.Items) != 2 || prepared.WorldbookContext.Items[1].ID != "sem-wb-scarf" {
		t.Fatalf("unexpected WorldbookContext items: %#v", prepared.WorldbookContext.Items)
	}
	firstCalls := calls.Load()
	if firstCalls != 2 {
		t.Fatalf("expected 2 embedding calls on cold run (1 query + 1 batch candidates), got %d", firstCalls)
	}

	// 第二轮热缓存：不应再请求候选条目的 embedding，只发 1 次 query embedding
	prepared2 := preparedRuntimeData{
		CompiledSystemPrompt: "BASE_PROMPT",
		ActivePersona:        &nativeActivePersona{ID: "doubao", Namespace: "default", Name: "豆包"},
		WorldbookContext: nativeWorldbookContext{Items: []nativeWorldbookContextItem{
			{ID: "sem-wb-const", Comment: "常驻设定", Position: "after_char"},
		}},
		PersonaSampleContext: nativePersonaSampleContext{Items: []nativePersonaSampleContextItem{}},
	}
	_ = rt.enrichPreparedPersonaWithSemantics(t.Context(), "", "doubao", query, &prepared2)
	if calls.Load() != firstCalls+1 {
		t.Fatalf("expected candidate vectors to be cached; calls went %d -> %d", firstCalls, calls.Load())
	}
}

func TestPersonaSemanticRespectsMinSimilarityThreshold(t *testing.T) {
	var calls atomic.Int32
	_, rt, cleanup := setupSemanticPersonaFixture(t, t.TempDir()+"/core.sqlite3", "", 0.85, false, &calls)
	defer cleanup()

	// 与 [1,0] 的候选完全正交（cosine=0），且与 [0,1] 候选正交或设低阈值？这里查询向量是 [0,1]，只有 sem-sample-other 是 [0,1]，
	// 改查包含"无关"且把候选改成不同正交维度更清晰，或查 "你好啊今天天气不错" 测阈值过滤：
	// 注意在 mock 中 "下雨天" 的样本也是 [0,1]，所以用更高阈值测或只测低于 minSim 的条目不会被误召回。
	prepared := preparedRuntimeData{
		CompiledSystemPrompt: "BASE_PROMPT",
		ActivePersona:        &nativeActivePersona{ID: "doubao", Namespace: "default", Name: "豆包"},
	}
	_ = rt.enrichPreparedPersonaWithSemantics(t.Context(), "", "doubao", "今天去买了一箱苹果", &prepared)
	if strings.Contains(prepared.CompiledSystemPrompt, "红围巾暗号") ||
		strings.Contains(prepared.CompiledSystemPrompt, "自信算偏") {
		t.Fatalf("orthogonal candidates should not be triggered below threshold:\n%s", prepared.CompiledSystemPrompt)
	}
}

func TestPersonaSemanticDegradesGracefullyOnProviderError(t *testing.T) {
	var calls atomic.Int32
	_, rt, cleanup := setupSemanticPersonaFixture(t, t.TempDir()+"/core.sqlite3", "", 0.62, true, &calls)
	defer cleanup()

	prepared := preparedRuntimeData{
		CompiledSystemPrompt: "BASE_PROMPT",
		ActivePersona:        &nativeActivePersona{ID: "doubao", Namespace: "default", Name: "豆包"},
	}
	qVec := rt.enrichPreparedPersonaWithSemantics(t.Context(), "", "doubao", "小学数学", &prepared)
	if qVec != nil {
		t.Fatalf("expected nil query vec on error, got %v", qVec)
	}
	if prepared.CompiledSystemPrompt != "BASE_PROMPT" {
		t.Fatalf("prompt should remain untouched on error, got %q", prepared.CompiledSystemPrompt)
	}
}

func TestHybridKnowledgeRespectsMinimumSimilarityNoiseFloor(t *testing.T) {
	var calls atomic.Int32
	store, rt, cleanup := setupSemanticPersonaFixture(t, t.TempDir()+"/core.sqlite3", "", 0.62, false, &calls)
	defer cleanup()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	content := "这是无关苹果的水果保存说明书。"
	hash := sha256.Sum256([]byte(content))
	if _, err := store.db.Exec(`INSERT INTO knowledge_documents
		(id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at)
		VALUES ('doc-noise', 'default', '水果说明书', '', ?, ?, '{}', ?, ?)`,
		content, hex.EncodeToString(hash[:]), now, now); err != nil {
		t.Fatal(err)
	}
	// 抬高 minimumSimilarity 到 0.50，模拟严格过滤纯闲聊噪声
	setTestIntegration(t, store.db, "retrieval_policy", map[string]any{
		"enabled": true, "mode": "hybrid", "vectorAlgorithm": "remote_embedding",
		"embeddingEndpointId": "sem-embed", "dimensions": 2,
		"keywordWeight": 0.15, "vectorWeight": 0.85,
		"minimumSimilarity": 0.50,
		"topK": 5, "candidateK": 24,
	})
	// 查询命中单个字 "水果"，关键词分最高 0.15 * 1.0 = 0.15，但与 [1,0] query 正交向量分 = 0，总分 0.15 < 0.50，必须被拦截
	items, err := rt.searchRuntimeKnowledge(t.Context(), "default", "小学数学水果")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("expected low-similarity hybrid hit to be filtered by minimumSimilarity, got %#v", items)
	}
}
