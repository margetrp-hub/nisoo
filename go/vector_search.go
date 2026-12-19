package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

type retrievalPolicy struct {
	Enabled                      bool    `json:"enabled"`
	Mode                         string  `json:"mode"`
	VectorAlgorithm              string  `json:"vectorAlgorithm"`
	Dimensions                   int     `json:"dimensions"`
	KeywordWeight                float64 `json:"keywordWeight"`
	VectorWeight                 float64 `json:"vectorWeight"`
	MinimumSimilarity            float64 `json:"minimumSimilarity"`
	PersonaSemanticEnabled       bool    `json:"personaSemanticEnabled"`
	PersonaSemanticMinSimilarity float64 `json:"personaSemanticMinSimilarity"`
	TopK                         int     `json:"topK"`
	CandidateK                   int     `json:"candidateK"`
	ChunkSize                    int     `json:"chunkSize"`
	ChunkOverlap                 int     `json:"chunkOverlap"`
	EmbeddingEndpoint            string  `json:"embeddingEndpointId"`
	RerankEndpoint               string  `json:"rerankEndpointId"`
}

func defaultRetrievalPolicy() retrievalPolicy {
	return retrievalPolicy{
		Enabled: true, Mode: "hybrid", VectorAlgorithm: "remote_embedding", Dimensions: 256,
		KeywordWeight: 0.15, VectorWeight: 0.85, MinimumSimilarity: 0.08,
		PersonaSemanticEnabled: true, PersonaSemanticMinSimilarity: 0.62,
		TopK: 5, CandidateK: 24, ChunkSize: 900, ChunkOverlap: 140,
	}
}

func (s *coreConfigStore) retrievalPolicy() retrievalPolicy {
	policy := defaultRetrievalPolicy()
	raw, err := s.integrationRaw("retrieval_policy")
	if err == nil {
		_ = json.Unmarshal(raw, &policy)
	}
	if policy.Mode != "keyword" && policy.Mode != "vector" && policy.Mode != "hybrid" {
		policy.Mode = "hybrid"
	}
	if policy.VectorAlgorithm != "local_hash" && policy.VectorAlgorithm != "remote_embedding" {
		policy.VectorAlgorithm = "remote_embedding"
	}
	if policy.Dimensions < 64 || policy.Dimensions > 2048 {
		policy.Dimensions = 256
	}
	if policy.TopK < 1 || policy.TopK > 20 {
		policy.TopK = 5
	}
	if policy.CandidateK < policy.TopK || policy.CandidateK > 100 {
		policy.CandidateK = 24
	}
	if policy.ChunkSize < 200 || policy.ChunkSize > 4000 {
		policy.ChunkSize = 900
	}
	if policy.ChunkOverlap < 0 || policy.ChunkOverlap >= policy.ChunkSize/2 {
		policy.ChunkOverlap = 140
	}
	policy.EmbeddingEndpoint = strings.TrimSpace(policy.EmbeddingEndpoint)
	policy.RerankEndpoint = strings.TrimSpace(policy.RerankEndpoint)
	if policy.KeywordWeight < 0 || policy.KeywordWeight > 1 {
		policy.KeywordWeight = 0.15
	}
	if policy.VectorWeight < 0 || policy.VectorWeight > 1 {
		policy.VectorWeight = 0.85
	}
	if policy.KeywordWeight+policy.VectorWeight == 0 {
		policy.KeywordWeight, policy.VectorWeight = 0.15, 0.85
	}
	if policy.MinimumSimilarity < 0 || policy.MinimumSimilarity > 1 {
		policy.MinimumSimilarity = 0.08
	}
	if policy.PersonaSemanticMinSimilarity < 0.1 || policy.PersonaSemanticMinSimilarity > 0.99 {
		policy.PersonaSemanticMinSimilarity = 0.62
	}
	return policy
}

const (
	fnv1aOffset64 uint64 = 14695981039346656037
	fnv1aPrime64  uint64 = 1099511628211
)

func foldLocalHashSegment32(vector []float32, segment []rune, dimensions uint64) {
	n := len(segment)
	if n == 0 {
		return
	}
	var enc [utf8.UTFMax * 3]byte
	for size := 1; size <= 3 && size <= n; size++ {
		var weight float32 = 1.0
		if size == 2 {
			weight = 1.4
		} else if size == 3 {
			weight = 1.8
		}
		for index := 0; index+size <= n; index++ {
			pos := 0
			for k := 0; k < size; k++ {
				pos += utf8.EncodeRune(enc[pos:], segment[index+k])
			}
			sum := fnv1aOffset64
			for b := 0; b < pos; b++ {
				sum ^= uint64(enc[b])
				sum *= fnv1aPrime64
			}
			w := weight
			if sum&(1<<63) != 0 {
				w = -w
			}
			vector[int(sum%dimensions)] += w
		}
	}
}

// localHashVectorFloat32 builds a unit-normalized float32 n-gram hash vector
// with zero per-n-gram heap allocations (inline FNV-1a over stack UTF-8 bytes).
func localHashVectorFloat32(value string, dimensions int) []float32 {
	if dimensions <= 0 {
		return nil
	}
	vector := make([]float32, dimensions)
	fillLocalHashVectorFloat32(vector, value)
	return vector
}

func fillLocalHashVectorFloat32(vector []float32, value string) {
	dimensions := uint64(len(vector))
	if dimensions == 0 {
		return
	}
	var segBuf [64]rune
	segment := segBuf[:0]
	for _, r := range value {
		char := unicode.ToLower(r)
		if unicode.IsLetter(char) || unicode.IsNumber(char) {
			segment = append(segment, char)
			continue
		}
		if len(segment) > 0 {
			foldLocalHashSegment32(vector, segment, dimensions)
			segment = segment[:0]
		}
	}
	if len(segment) > 0 {
		foldLocalHashSegment32(vector, segment, dimensions)
	}
	var norm float64
	for _, item := range vector {
		v := float64(item)
		norm += v * v
	}
	if norm == 0 {
		return
	}
	invNorm := float32(1.0 / math.Sqrt(norm))
	for index := range vector {
		vector[index] *= invNorm
	}
}

func localHashVector(value string, dimensions int) []float64 {
	if dimensions <= 0 {
		return nil
	}
	v32 := localHashVectorFloat32(value, dimensions)
	vector := make([]float64, dimensions)
	for i, v := range v32 {
		vector[i] = float64(v)
	}
	return vector
}

// normalizeToUnitFloat32 validates and L2-normalizes a float64 embedding vector
// into a compact unit-length float32 slice for fast dot-product scoring.
func normalizeToUnitFloat32(src []float64) ([]float32, bool) {
	if len(src) == 0 {
		return nil, false
	}
	var norm float64
	for _, v := range src {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, false
		}
		norm += v * v
	}
	if norm == 0 || math.IsInf(norm, 0) {
		return nil, false
	}
	invNorm := 1.0 / math.Sqrt(norm)
	out := make([]float32, len(src))
	for i, v := range src {
		out[i] = float32(v * invNorm)
	}
	return out, true
}

func encodeFloat32Blob(vec []float32) []byte {
	if len(vec) == 0 {
		return nil
	}
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf
}

func decodeFloat32Blob(blob []byte, expectedDims int) ([]float32, bool) {
	if len(blob) == 0 || len(blob)%4 != 0 {
		return nil, false
	}
	dims := len(blob) / 4
	if expectedDims > 0 && dims != expectedDims {
		return nil, false
	}
	out := make([]float32, dims)
	var norm float64
	for i := 0; i < dims; i++ {
		v := math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:]))
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return nil, false
		}
		out[i] = v
		norm += float64(v) * float64(v)
	}
	if norm == 0 || math.IsInf(norm, 0) {
		return nil, false
	}
	return out, true
}

// dotUnitFloat32 computes cosine similarity for pre-normalized unit float32 vectors,
// clamped to [0, 1] to match vectorCosine semantics.
func dotUnitFloat32(left, right []float32) float64 {
	n := len(left)
	if n == 0 || n != len(right) {
		return 0
	}
	_ = right[n-1]
	var s0, s1, s2, s3 float32
	i := 0
	for ; i+3 < n; i += 4 {
		s0 += left[i] * right[i]
		s1 += left[i+1] * right[i+1]
		s2 += left[i+2] * right[i+2]
		s3 += left[i+3] * right[i+3]
	}
	score := float64(s0+s1) + float64(s2+s3)
	for ; i < n; i++ {
		score += float64(left[i] * right[i])
	}
	if score < 0 {
		return 0
	}
	if score > 1 {
		return 1
	}
	return score
}

// vectorCosine is true cosine similarity. Remote embedding providers do not
// guarantee unit vectors; a plain dot product would clamp every un-normalized
// pair to 1.0 and silently collapse the ranking to insertion order.
func vectorCosine(left, right []float64) float64 {
	if len(left) == 0 || len(left) != len(right) {
		return 0
	}
	score, leftNorm, rightNorm := 0.0, 0.0, 0.0
	for index := range left {
		score += left[index] * right[index]
		leftNorm += left[index] * left[index]
		rightNorm += right[index] * right[index]
	}
	if leftNorm == 0 || rightNorm == 0 {
		return 0
	}
	score /= math.Sqrt(leftNorm) * math.Sqrt(rightNorm)
	if score < 0 {
		return 0
	}
	if score > 1 {
		return 1
	}
	return score
}

type docVectorCacheKey struct {
	db         *sql.DB
	namespace  string
	dimensions int
}

type docVectorPartition struct {
	fingerprint [32]byte
	dims        int
	docIDs      []string
	matrix      []float32
}

var (
	docVectorCacheMu sync.RWMutex
	docVectorCache   = map[docVectorCacheKey]*docVectorPartition{}
)

const maxDocVectorCachePartitions = 64

func (s *coreConfigStore) knowledgeDocsFingerprint(namespace string) ([32]byte, int, error) {
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT id, content_hash FROM knowledge_documents WHERE namespace = ? ORDER BY id
	`, namespace)
	if err != nil {
		return [32]byte{}, 0, err
	}
	defer rows.Close()
	h := sha256.New()
	count := 0
	for rows.Next() {
		var id, hash string
		if err = rows.Scan(&id, &hash); err != nil {
			return [32]byte{}, 0, err
		}
		_, _ = h.Write([]byte(id))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(hash))
		_, _ = h.Write([]byte{0})
		count++
	}
	if err = rows.Err(); err != nil {
		return [32]byte{}, 0, err
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum, count, nil
}

func (s *coreConfigStore) ensureKnowledgeVectors(namespace string, policy retrievalPolicy) error {
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT d.id, d.title, d.content, d.content_hash
		FROM knowledge_documents d
		LEFT JOIN knowledge_vectors v ON v.document_id = d.id
		WHERE d.namespace = ?
		  AND (v.document_id IS NULL OR v.content_hash <> d.content_hash OR v.dimensions <> ? OR v.vector_blob IS NULL)
	`, namespace, policy.Dimensions)
	if err != nil {
		return err
	}
	type pendingVector struct{ id, title, content, hash string }
	pending := []pendingVector{}
	for rows.Next() {
		var item pendingVector
		if err = rows.Scan(&item.id, &item.title, &item.content, &item.hash); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, item)
	}
	if err = rows.Close(); err != nil || len(pending) == 0 {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := mgmtNow()
	for _, item := range pending {
		vec32 := localHashVectorFloat32(item.title+"\n"+item.content, policy.Dimensions)
		encoded, marshalErr := json.Marshal(vec32)
		if marshalErr != nil {
			return marshalErr
		}
		blob := encodeFloat32Blob(vec32)
		if _, err = tx.Exec(`
			INSERT INTO knowledge_vectors (document_id, content_hash, dimensions, vector_json, vector_blob, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(document_id) DO UPDATE SET content_hash = excluded.content_hash,
				dimensions = excluded.dimensions, vector_json = excluded.vector_json,
				vector_blob = excluded.vector_blob, updated_at = excluded.updated_at
		`, item.id, item.hash, policy.Dimensions, string(encoded), blob, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *coreConfigStore) loadDocVectorPartition(namespace string, policy retrievalPolicy) (*docVectorPartition, error) {
	if err := s.ensureKnowledgeVectors(namespace, policy); err != nil {
		return nil, err
	}
	fp, count, err := s.knowledgeDocsFingerprint(namespace)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return &docVectorPartition{fingerprint: fp, dims: policy.Dimensions}, nil
	}
	key := docVectorCacheKey{db: s.db, namespace: namespace, dimensions: policy.Dimensions}
	docVectorCacheMu.RLock()
	cached := docVectorCache[key]
	docVectorCacheMu.RUnlock()
	if cached != nil && cached.fingerprint == fp && len(cached.docIDs) == count {
		return cached, nil
	}

	rows, err := s.readOrPrimaryDB().Query(`
		SELECT d.id, v.vector_blob, v.vector_json
		FROM knowledge_vectors v JOIN knowledge_documents d ON d.id = v.document_id
		WHERE d.namespace = ? AND v.dimensions = ?
		ORDER BY d.id
	`, namespace, policy.Dimensions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	docIDs := make([]string, 0, count)
	matrix := make([]float32, 0, count*policy.Dimensions)
	for rows.Next() {
		var id, vectorJSON string
		var vectorBlob []byte
		if err = rows.Scan(&id, &vectorBlob, &vectorJSON); err != nil {
			return nil, err
		}
		vec32, ok := decodeFloat32Blob(vectorBlob, policy.Dimensions)
		if !ok {
			var vec64 []float64
			if json.Unmarshal([]byte(vectorJSON), &vec64) != nil || len(vec64) != policy.Dimensions {
				continue
			}
			vec32, ok = normalizeToUnitFloat32(vec64)
			if !ok {
				continue
			}
		}
		docIDs = append(docIDs, id)
		matrix = append(matrix, vec32...)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	partition := &docVectorPartition{
		fingerprint: fp,
		dims:        policy.Dimensions,
		docIDs:      docIDs,
		matrix:      matrix,
	}
	docVectorCacheMu.Lock()
	if len(docVectorCache) >= maxDocVectorCachePartitions {
		for k := range docVectorCache {
			delete(docVectorCache, k)
			break
		}
	}
	docVectorCache[key] = partition
	docVectorCacheMu.Unlock()
	return partition, nil
}

func (s *coreConfigStore) vectorKnowledge(namespace, query string, limit int, policy retrievalPolicy) ([]nativeRAGItem, error) {
	return s.vectorKnowledgeWithQueryVec(namespace, query, limit, policy, nil)
}

func (s *coreConfigStore) vectorKnowledgeWithQueryVec(namespace, query string, limit int, policy retrievalPolicy, precomputedQuery []float32) ([]nativeRAGItem, error) {
	partition, err := s.loadDocVectorPartition(namespace, policy)
	if err != nil || len(partition.docIDs) == 0 {
		return []nativeRAGItem{}, err
	}
	queryVector := precomputedQuery
	if len(queryVector) != policy.Dimensions {
		queryVector = localHashVectorFloat32(query, policy.Dimensions)
	}
	type scoredID struct {
		id    string
		score float64
	}
	values := make([]scoredID, 0, min(len(partition.docIDs), max(limit, 8)))
	dims := partition.dims
	for i, id := range partition.docIDs {
		row := partition.matrix[i*dims : (i+1)*dims]
		score := dotUnitFloat32(queryVector, row)
		if score < policy.MinimumSimilarity {
			continue
		}
		values = append(values, scoredID{id: id, score: score})
	}
	if len(values) == 0 {
		return []nativeRAGItem{}, nil
	}
	sort.SliceStable(values, func(left, right int) bool { return values[left].score > values[right].score })
	if limit > 0 && len(values) > limit {
		values = values[:limit]
	}
	placeholders := make([]string, len(values))
	args := make([]any, 0, len(values)+1)
	args = append(args, namespace)
	for i, v := range values {
		placeholders[i] = "?"
		args = append(args, v.id)
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT id, namespace, title, source_uri, substr(content, 1, 240), metadata_json
		FROM knowledge_documents
		WHERE namespace = ? AND id IN (`+strings.Join(placeholders, ",")+`)
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := make(map[string]nativeRAGItem, len(values))
	for rows.Next() {
		var item nativeRAGItem
		var metadataJSON string
		if err = rows.Scan(&item.ID, &item.Namespace, &item.Title, &item.SourceURI, &item.Snippet, &metadataJSON); err != nil {
			return nil, err
		}
		item.Metadata = mgmtJSONObject(metadataJSON)
		byID[item.ID] = item
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	items := make([]nativeRAGItem, 0, len(values))
	for _, value := range values {
		item, ok := byID[value.id]
		if !ok {
			continue
		}
		score := value.score
		item.Rank = &score
		items = append(items, item)
	}
	return items, nil
}

func (s *coreConfigStore) searchHybridKnowledge(namespace, message string, requestedLimit int) ([]nativeRAGItem, error) {
	policy := s.retrievalPolicy()
	return s.searchHybridKnowledgeWithPolicy(namespace, message, requestedLimit, policy, nil, nil)
}

func buildHybridKeywordQueries(message string) []string {
	const maxClauseQueries = 6
	queries := make([]string, 0, maxClauseQueries)
	seen := make(map[string]struct{}, maxClauseQueries)
	add := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" || len(queries) >= maxClauseQueries {
			return
		}
		if _, found := seen[q]; found {
			return
		}
		seen[q] = struct{}{}
		queries = append(queries, q)
	}
	add(message)
	for _, clause := range nativeKnowledgeSplitPattern.Split(message, -1) {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		add(clause)
		add(simplifyNativeKnowledgeQuery(clause))
		if len(queries) >= maxClauseQueries {
			break
		}
	}
	return queries
}

func (s *coreConfigStore) searchHybridKnowledgeWithPolicy(namespace, message string, requestedLimit int, policy retrievalPolicy, precomputedQueries []string, precomputedQueryVec []float32) ([]nativeRAGItem, error) {
	if requestedLimit > 0 && requestedLimit < policy.TopK {
		policy.TopK = requestedLimit
	}
	if !policy.Enabled {
		policy.Mode = "keyword"
	}
	type combined struct {
		item  nativeRAGItem
		score float64
	}
	values := map[string]combined{}
	if policy.Mode != "vector" {
		queries := precomputedQueries
		if queries == nil {
			queries = buildHybridKeywordQueries(message)
		}
		for _, query := range queries {
			hits, err := s.searchNativeKnowledgeOnce(namespace, query, policy.CandidateK)
			if err != nil {
				return nil, err
			}
			for index, hit := range hits {
				score := policy.KeywordWeight / float64(index+1)
				current := values[hit.ID]
				if current.item.ID == "" {
					current.item = hit
				}
				if score > current.score {
					current.score = score
				}
				values[hit.ID] = current
			}
		}
	}
	if policy.Mode != "keyword" {
		hits, err := s.vectorKnowledgeWithQueryVec(namespace, message, policy.CandidateK, policy, precomputedQueryVec)
		if err != nil {
			return nil, err
		}
		for _, hit := range hits {
			similarity := 0.0
			if hit.Rank != nil {
				similarity = *hit.Rank
			}
			current := values[hit.ID]
			if current.item.ID == "" {
				current.item = hit
			}
			current.score += policy.VectorWeight * similarity
			values[hit.ID] = current
		}
	}
	ranked := make([]combined, 0, len(values))
	for _, value := range values {
		ranked = append(ranked, value)
	}
	sort.SliceStable(ranked, func(left, right int) bool { return ranked[left].score > ranked[right].score })
	if len(ranked) > policy.TopK {
		ranked = ranked[:policy.TopK]
	}
	items := make([]nativeRAGItem, 0, len(ranked))
	for _, value := range ranked {
		score := value.score
		value.item.Rank = &score
		items = append(items, value.item)
	}
	return items, nil
}
