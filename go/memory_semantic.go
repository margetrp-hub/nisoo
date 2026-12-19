package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"
)

type memorySearchCandidate struct {
	memory  RecalledMemory
	score   float64
	matched bool
}

func validMemoryVector(vector []float64) bool {
	if len(vector) == 0 || len(vector) > 8192 {
		return false
	}
	norm := 0.0
	for _, value := range vector {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
		norm += value * value
	}
	return norm > 0 && !math.IsInf(norm, 0)
}

func (s *MemoryGroupStore) getCachedMemoryVector(cacheKey string, contentDigest []byte) ([]float32, bool) {
	if s.vecCache == nil || len(contentDigest) != sha256.Size {
		return nil, false
	}
	s.vecCache.mu.RLock()
	entry, ok := s.vecCache.entries[cacheKey]
	s.vecCache.mu.RUnlock()
	if !ok || subtle.ConstantTimeCompare(entry.contentDigest[:], contentDigest) != 1 || len(entry.vector) == 0 {
		return nil, false
	}
	return entry.vector, true
}

func (s *MemoryGroupStore) putCachedMemoryVector(cacheKey string, contentDigest []byte, vec []float32) {
	if s.vecCache == nil || len(contentDigest) != sha256.Size || len(vec) == 0 {
		return
	}
	var entry memoryVectorCacheEntry
	copy(entry.contentDigest[:], contentDigest)
	entry.vector = vec
	s.vecCache.mu.Lock()
	if len(s.vecCache.entries) >= maxMemoryVectorCacheEntries {
		for k := range s.vecCache.entries {
			delete(s.vecCache.entries, k)
			break
		}
	}
	s.vecCache.entries[cacheKey] = entry
	s.vecCache.mu.Unlock()
}

// Personal memory is opt-in separately from knowledge retrieval. Reuse only
// its explicitly configured endpoint, with one bounded embedding request.
func (s *MemoryGroupStore) semanticMemoryScores(ctx context.Context, scope, query string, candidates []memorySearchCandidate) (map[string]float64, bool) {
	scores := map[string]float64{}
	a := s.runtime
	if query == "" || len(candidates) == 0 || a.configStore == nil || containsSensitiveMemory(query) {
		return scores, false
	}
	memoryPolicy := a.memoryPolicy(ctx)
	if !memoryPolicy.Enabled || !memoryPolicy.SemanticRecallEnabled {
		return scores, false
	}
	policy := a.configStore.retrievalPolicy()
	if !policy.Enabled || policy.Mode == "keyword" || policy.VectorAlgorithm != "remote_embedding" || policy.EmbeddingEndpoint == "" {
		return scores, false
	}
	endpoint, err := a.semanticEndpoint(policy.EmbeddingEndpoint, "embedding")
	if err != nil {
		return scores, false
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	// A bounded candidate window keeps a cold cache from embedding the user's
	// entire history on one message. Exact keyword matches remain independent.
	now := s.now().UTC()
	type rankedCandidate struct {
		candidate memorySearchCandidate
		base      float64
		rankScore float64
	}
	ranked := make([]rankedCandidate, len(candidates))
	for i, c := range candidates {
		base := memoryBaseRelevanceScore(c.memory, now)
		ranked[i] = rankedCandidate{candidate: c, base: base, rankScore: math.Max(base, c.score)}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		return ranked[i].rankScore > ranked[j].rankScore
	})
	if len(ranked) > 32 {
		ranked = ranked[:32]
	}

	scopeDigest := s.digest("scope", scope)
	endpointDigest := s.digest("memory-embedding-endpoint", endpoint.ID+"\x00"+endpoint.Model+"\x00"+endpoint.APIBase)
	endpointHex := hex.EncodeToString(endpointDigest)

	type candidateDigest struct {
		memory        RecalledMemory
		base          float64
		contentDigest []byte
		cacheKey      string
	}
	eligible := make([]candidateDigest, 0, len(ranked))
	vectors := make(map[string][]float32, len(ranked))
	needDB := make([]candidateDigest, 0, len(ranked))
	for _, rc := range ranked {
		memory := rc.candidate.memory
		if containsSensitiveMemory(memory.UntrustedContent) {
			continue
		}
		contentDigest := s.digestBytes("memory", scopeDigest, []byte(memory.UntrustedContent))
		cacheKey := memory.ID + "\x00" + endpointHex
		item := candidateDigest{memory: memory, base: rc.base, contentDigest: contentDigest, cacheKey: cacheKey}
		eligible = append(eligible, item)
		if cachedVec, ok := s.getCachedMemoryVector(cacheKey, contentDigest); ok {
			vectors[memory.ID] = cachedVec
			continue
		}
		needDB = append(needDB, item)
	}

	if len(needDB) > 0 {
		needByID := make(map[string]candidateDigest, len(needDB))
		placeholders := make([]string, len(needDB))
		args := make([]any, 0, len(needDB)+1)
		args = append(args, endpointDigest)
		for i, item := range needDB {
			needByID[item.memory.ID] = item
			placeholders[i] = "?"
			args = append(args, item.memory.ID)
		}
		rows, queryErr := a.readOrPrimaryDB().QueryContext(ctx, `SELECT memory_id, content_digest, vector_cipher
			FROM agent_memory_embeddings WHERE endpoint_digest=? AND memory_id IN (`+strings.Join(placeholders, ",")+`)`, args...)
		if queryErr == nil {
			for rows.Next() {
				var memID string
				var storedDigest, ciphertext []byte
				if rows.Scan(&memID, &storedDigest, &ciphertext) != nil {
					continue
				}
				item, exists := needByID[memID]
				if !exists || subtle.ConstantTimeCompare(item.contentDigest, storedDigest) != 1 {
					continue
				}
				plain, decryptErr := a.decrypt(ciphertext)
				var vector []float64
				if decryptErr == nil && json.Unmarshal(plain, &vector) == nil && validMemoryVector(vector) {
					if norm32, ok := normalizeToUnitFloat32(vector); ok {
						vectors[memID] = norm32
						s.putCachedMemoryVector(item.cacheKey, item.contentDigest, norm32)
					}
				}
			}
			_ = rows.Close()
		}
	}

	missing := make([]candidateDigest, 0, len(needDB))
	inputs := make([]string, 1, 1+len(needDB))
	inputs[0] = truncateRunes(query, 1000)
	for _, item := range eligible {
		if _, found := vectors[item.memory.ID]; found {
			continue
		}
		missing = append(missing, item)
		inputs = append(inputs, truncateRunes(item.memory.UntrustedContent, 1000))
	}
	if len(vectors) == 0 && len(missing) == 0 {
		return scores, false
	}
	batch, err := a.remoteEmbeddings(ctx, endpoint, inputs)
	if err != nil || len(batch) != len(inputs) {
		return scores, true
	}
	for _, vector := range batch {
		if !validMemoryVector(vector) {
			return scores, true
		}
	}
	queryVec32, ok := normalizeToUnitFloat32(batch[0])
	if !ok {
		return scores, true
	}

	if len(missing) > 0 {
		nowText := formatStoreTime(s.now().UTC())
		tx, txErr := a.db.BeginTx(ctx, nil)
		for index, item := range missing {
			vector := batch[index+1]
			norm32, normOK := normalizeToUnitFloat32(vector)
			if !normOK {
				continue
			}
			encoded, marshalErr := json.Marshal(vector)
			if marshalErr != nil {
				continue
			}
			cipher, encryptErr := a.encrypt(encoded)
			if encryptErr != nil {
				continue
			}
			// INSERT SELECT prevents a concurrent forget/update from repopulating
			// cached personal data after its source record is gone or changed.
			execQuery := `INSERT INTO agent_memory_embeddings
				(memory_id,endpoint_digest,content_digest,vector_cipher,updated_at)
				SELECT id,?,?,?,? FROM agent_memories WHERE id=? AND scope_digest=? AND content_digest=?
				AND (expires_at IS NULL OR expires_at>?)
				ON CONFLICT(memory_id,endpoint_digest) DO UPDATE SET content_digest=excluded.content_digest,
				vector_cipher=excluded.vector_cipher,updated_at=excluded.updated_at`
			execArgs := []any{endpointDigest, item.contentDigest, cipher, nowText, item.memory.ID, scopeDigest, item.contentDigest, nowText}
			if txErr == nil {
				_, _ = tx.ExecContext(ctx, execQuery, execArgs...)
			} else {
				_, _ = a.db.ExecContext(ctx, execQuery, execArgs...)
			}
			vectors[item.memory.ID] = norm32
			s.putCachedMemoryVector(item.cacheKey, item.contentDigest, norm32)
		}
		if txErr == nil {
			_ = tx.Commit()
		}
	}

	minSim := math.Max(0.65, policy.MinimumSimilarity)
	for _, item := range eligible {
		vector := vectors[item.memory.ID]
		if len(vector) != len(queryVec32) {
			continue
		}
		similarity := dotUnitFloat32(queryVec32, vector)
		if similarity < minSim {
			continue
		}
		scores[item.memory.ID] = item.base + similarity*0.75
	}
	return scores, true
}

func (s *MemoryGroupStore) memoryStillCurrent(ctx context.Context, scope string, memory RecalledMemory) bool {
	var exists int
	scopeDigest := s.digest("scope", scope)
	digest := s.digestBytes("memory", scopeDigest, []byte(memory.UntrustedContent))
	err := s.runtime.db.QueryRowContext(ctx, `SELECT 1 FROM agent_memories
		WHERE id=? AND scope_digest=? AND content_digest=? AND (expires_at IS NULL OR expires_at>?)`,
		strings.TrimSpace(memory.ID), scopeDigest, digest, formatStoreTime(s.now().UTC())).Scan(&exists)
	return err == nil && exists == 1
}
