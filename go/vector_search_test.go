package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"
	"time"
)

func insertVectorTestDocument(t *testing.T, store *coreConfigStore, id, title, content string) {
	t.Helper()
	hash := sha256.Sum256([]byte(content))
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := store.db.Exec(`
		INSERT INTO knowledge_documents (
			id, namespace, title, source_uri, content, content_hash, metadata_json,
			created_at, updated_at
		) VALUES (?, 'default', ?, '', ?, ?, '{}', ?, ?)
	`, id, title, content, hex.EncodeToString(hash[:]), now, now); err != nil {
		t.Fatal(err)
	}
}

func TestHybridKnowledgeSearchBuildsAndRefreshesVectors(t *testing.T) {
	store, err := openCoreConfigStore(t.TempDir() + "/core.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	insertVectorTestDocument(t, store, "quantum", "量子计算", "量子纠错可以降低量子比特噪声。")
	insertVectorTestDocument(t, store, "recipe", "厨房菜谱", "番茄炒蛋需要番茄和鸡蛋。")

	for _, mode := range []string{"keyword", "vector", "hybrid"} {
		setTestIntegration(t, store.db, "retrieval_policy", map[string]any{
			"enabled": true, "mode": mode, "vectorAlgorithm": "local_hash", "dimensions": 128,
			"keywordWeight": 0.15, "vectorWeight": 0.85, "minimumSimilarity": 0, "topK": 1,
		})
		items, searchErr := store.searchHybridKnowledge("default", "量子纠错", 0)
		if searchErr != nil {
			t.Fatalf("%s search: %v", mode, searchErr)
		}
		if len(items) != 1 || items[0].ID != "quantum" {
			t.Fatalf("%s search = %+v", mode, items)
		}
	}

	var vectorHash string
	var dimensions int
	if err = store.db.QueryRow(`
		SELECT content_hash, dimensions FROM knowledge_vectors WHERE document_id = 'quantum'
	`).Scan(&vectorHash, &dimensions); err != nil || dimensions != 128 {
		t.Fatalf("stored vector = hash %q dimensions %d: %v", vectorHash, dimensions, err)
	}
	newContent := "分布式数据库使用一致性协议。"
	newHash := sha256.Sum256([]byte(newContent))
	if _, err = store.db.Exec(`
		UPDATE knowledge_documents SET title = '数据库', content = ?, content_hash = ?
		WHERE id = 'quantum'
	`, newContent, hex.EncodeToString(newHash[:])); err != nil {
		t.Fatal(err)
	}
	if _, err = store.searchHybridKnowledge("default", "分布式数据库", 0); err != nil {
		t.Fatal(err)
	}
	if err = store.db.QueryRow(`
		SELECT content_hash FROM knowledge_vectors WHERE document_id = 'quantum'
	`).Scan(&vectorHash); err != nil || vectorHash != hex.EncodeToString(newHash[:]) {
		t.Fatalf("refreshed vector hash = %q: %v", vectorHash, err)
	}
}

func TestRetrievalAndDocumentPoliciesValidateAndPersist(t *testing.T) {
	path, db := newTestCoreConfig(t)
	runtime := &AgentRuntime{
		configStore: &coreConfigStore{db: db},
		adminToken:  testAdminToken, runtimeToken: testRuntimeToken,
	}
	defer runtime.configStore.Close()
	_ = path

	invalid := nativeConfigRequest(t, runtime, http.MethodPut, "/api/v1/integrations/retrieval_policy", map[string]any{
		"dimensions": 63,
	}, "admin")
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid dimensions = %d: %s", invalid.Code, invalid.Body.String())
	}
	invalid = nativeConfigRequest(t, runtime, http.MethodPut, "/api/v1/integrations/retrieval_policy", map[string]any{
		"keywordWeight": 0, "vectorWeight": 0,
	}, "admin")
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("zero weights = %d: %s", invalid.Code, invalid.Body.String())
	}
	valid := nativeConfigRequest(t, runtime, http.MethodPut, "/api/v1/integrations/retrieval_policy", map[string]any{
		"mode": "vector", "dimensions": 512, "topK": 7,
	}, "admin")
	if valid.Code != http.StatusOK {
		t.Fatalf("valid retrieval policy = %d: %s", valid.Code, valid.Body.String())
	}
	policy := runtime.configStore.retrievalPolicy()
	if policy.Mode != "vector" || policy.Dimensions != 512 || policy.TopK != 7 {
		t.Fatalf("saved retrieval policy = %+v", policy)
	}

	invalid = nativeConfigRequest(t, runtime, http.MethodPut, "/api/v1/integrations/document_policy", map[string]any{
		"maxFileMb": 101,
	}, "admin")
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid document policy = %d: %s", invalid.Code, invalid.Body.String())
	}
	valid = nativeConfigRequest(t, runtime, http.MethodPut, "/api/v1/integrations/document_policy", map[string]any{
		"allowPptx": false, "maxExtractChars": 32000,
	}, "admin")
	if valid.Code != http.StatusOK {
		t.Fatalf("valid document policy = %d: %s", valid.Code, valid.Body.String())
	}
	document := runtime.documentPolicy()
	if document.AllowPptx || document.MaxExtractChars != 32000 {
		t.Fatalf("saved document policy = %+v", document)
	}
}

func TestNativeFTSQueryAndNaturalLanguageKeywordRecall(t *testing.T) {
	store, err := openCoreConfigStore(t.TempDir() + "/core.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	insertVectorTestDocument(t, store, "quantum", "量子计算", "量子纠错可以降低量子比特噪声。")
	insertVectorTestDocument(t, store, "recipe", "厨房菜谱", "番茄炒蛋需要番茄和鸡蛋。")

	setTestIntegration(t, store.db, "retrieval_policy", map[string]any{
		"enabled": true, "mode": "keyword", "topK": 3, "candidateK": 10,
	})

	items, err := store.searchHybridKnowledge("default", "请问量子纠错到底可以降低什么噪声啊？", 0)
	if err != nil || len(items) == 0 || items[0].ID != "quantum" {
		t.Fatalf("natural language keyword search = %+v, err=%v", items, err)
	}

	items, err = store.searchHybridKnowledge("default", `量子"纠错 OR NOT * - ()`, 0)
	if err != nil || len(items) == 0 || items[0].ID != "quantum" {
		t.Fatalf("special char keyword search = %+v, err=%v", items, err)
	}

	items, err = store.searchHybridKnowledge("default", "番茄", 0)
	if err != nil || len(items) == 0 || items[0].ID != "recipe" {
		t.Fatalf("two-char keyword fallback = %+v, err=%v", items, err)
	}
}

func TestHybridSearchHonorsCandidateK(t *testing.T) {
	store, err := openCoreConfigStore(t.TempDir() + "/core.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Insert 6 documents sharing "量子" so CandidateK=10 retrieves all of them,
	// whereas TopK*2 (2) would truncate before combining scores.
	for i, suffix := range []string{"基础", "硬件", "算法", "架构", "协议", "纠错噪声"} {
		id := "doc-" + string(rune('a'+i))
		insertVectorTestDocument(t, store, id, "量子"+suffix, "量子计算专题讨论"+suffix+"细节。")
	}
	setTestIntegration(t, store.db, "retrieval_policy", map[string]any{
		"enabled": true, "mode": "hybrid", "vectorAlgorithm": "local_hash", "dimensions": 128,
		"keywordWeight": 0.15, "vectorWeight": 0.85, "minimumSimilarity": 0, "topK": 1, "candidateK": 10,
	})

	items, err := store.searchHybridKnowledge("default", "量子纠错噪声", 0)
	if err != nil || len(items) != 1 || items[0].ID != "doc-f" {
		t.Fatalf("hybrid CandidateK search = %+v, err=%v", items, err)
	}
}

func TestDefaultRetrievalPolicyMatchesBenchmarkedWeights(t *testing.T) {
	def := defaultRetrievalPolicy()
	if def.KeywordWeight != 0.15 || def.VectorWeight != 0.85 || def.CandidateK != 24 {
		t.Fatalf("defaultRetrievalPolicy() = %+v, want kw=0.15 vec=0.85 candidateK=24", def)
	}

	store, err := openCoreConfigStore(t.TempDir() + "/core.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	setTestIntegration(t, store.db, "retrieval_policy", map[string]any{
		"keywordWeight": -1, "vectorWeight": 2, "candidateK": 999,
	})
	policy := store.retrievalPolicy()
	if policy.KeywordWeight != 0.15 || policy.VectorWeight != 0.85 || policy.CandidateK != 24 {
		t.Fatalf("out-of-bounds fallback policy = %+v", policy)
	}

	setTestIntegration(t, store.db, "retrieval_policy", map[string]any{
		"keywordWeight": 0, "vectorWeight": 0,
	})
	zeroFallback := store.retrievalPolicy()
	if zeroFallback.KeywordWeight != 0.15 || zeroFallback.VectorWeight != 0.85 {
		t.Fatalf("zero-weights fallback policy = %+v", zeroFallback)
	}
}

func BenchmarkLocalHashVector(b *testing.B) {
	const sample = "量子纠错可以降低量子比特噪声，分布式数据库使用一致性协议保证多副本状态同步。"
	buf := make([]float32, 128)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(buf)
		fillLocalHashVectorFloat32(buf, sample)
	}
	if buf[0] == 999 {
		b.Fatal("unreachable")
	}
}

func BenchmarkVectorCosineFloat32(b *testing.B) {
	const dims = 256
	const rows = 1000
	query := localHashVectorFloat32("量子纠错算法与分布式缓存优化", dims)
	matrix := make([]float32, rows*dims)
	for i := 0; i < rows; i++ {
		fillLocalHashVectorFloat32(matrix[i*dims:(i+1)*dims], "分布式缓存一致性架构与量子计算噪声控制")
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for i := 0; i < b.N; i++ {
		for r := 0; r < rows; r++ {
			sink += dotUnitFloat32(query, matrix[r*dims:(r+1)*dims])
		}
	}
	if sink < -1e9 {
		b.Fatal("unreachable")
	}
}
