package main

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

const maxPersonaVectorCacheEntries = 4096

func (a *AgentRuntime) personaVectorCacheKey(endpoint semanticEndpoint, kind, id, contentHash string) string {
	return endpoint.ID + "\x00" + endpoint.Model + "\x00" + kind + "\x00" + id + "\x00" + contentHash
}

func (a *AgentRuntime) getCachedPersonaVector(key string) ([]float64, bool) {
	if a == nil {
		return nil, false
	}
	a.personaVecMu.RLock()
	defer a.personaVecMu.RUnlock()
	if a.personaVectors == nil {
		return nil, false
	}
	vec, ok := a.personaVectors[key]
	return vec, ok
}

func (a *AgentRuntime) setCachedPersonaVector(key string, vec []float64) {
	if a == nil || len(vec) == 0 {
		return
	}
	a.personaVecMu.Lock()
	defer a.personaVecMu.Unlock()
	if a.personaVectors == nil {
		a.personaVectors = make(map[string][]float64)
	}
	if _, exists := a.personaVectors[key]; !exists && len(a.personaVectors) >= maxPersonaVectorCacheEntries {
		// Evict a bounded batch to prevent unbounded heap growth without leaking pointers.
		evict := maxPersonaVectorCacheEntries / 8
		for k := range a.personaVectors {
			delete(a.personaVectors, k)
			evict--
			if evict <= 0 {
				break
			}
		}
	}
	a.personaVectors[key] = vec
}

func (a *AgentRuntime) loadPersistedPersonaVector(ctx context.Context, endpoint semanticEndpoint, kind, id, contentHash string) ([]float64, bool) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil, false
	}
	var encoded, hash, model string
	var dimensions int
	err := a.configStore.readOrPrimaryDB().QueryRowContext(ctx, `SELECT vector_json, content_hash, model, dimensions
		FROM persona_semantic_embeddings WHERE item_kind = ? AND item_id = ? AND endpoint_id = ?`,
		kind, id, endpoint.ID).Scan(&encoded, &hash, &model, &dimensions)
	if err != nil || hash != contentHash || model != endpoint.Model || dimensions <= 0 {
		return nil, false
	}
	var vec []float64
	if json.Unmarshal([]byte(encoded), &vec) != nil || len(vec) != dimensions {
		return nil, false
	}
	a.setCachedPersonaVector(a.personaVectorCacheKey(endpoint, kind, id, contentHash), vec)
	return vec, true
}

type personaVectorPersistEntry struct {
	kind        string
	id          string
	contentHash string
	vec         []float64
}

func (a *AgentRuntime) loadPersistedPersonaVectorsBatch(
	ctx context.Context,
	endpoint semanticEndpoint,
	kind string,
	idToHash map[string]string,
	expectedDim int,
) map[string][]float64 {
	out := make(map[string][]float64, len(idToHash))
	if a == nil || a.configStore == nil || a.configStore.db == nil || len(idToHash) == 0 {
		return out
	}
	ids := make([]string, 0, len(idToHash))
	for id := range idToHash {
		ids = append(ids, id)
	}
	db := a.configStore.readOrPrimaryDB()
	const chunkSize = 200
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, 0, len(chunk)+2)
		args = append(args, endpoint.ID, kind)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := db.QueryContext(ctx,
			`SELECT item_id, vector_json, content_hash, model, dimensions
			 FROM persona_semantic_embeddings
			 WHERE endpoint_id = ? AND item_kind = ? AND item_id IN (`+placeholders+`)`,
			args...,
		)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id, encoded, hash, model string
			var dimensions int
			if rows.Scan(&id, &encoded, &hash, &model, &dimensions) != nil {
				continue
			}
			wantHash := idToHash[id]
			if hash != wantHash || model != endpoint.Model || dimensions <= 0 {
				continue
			}
			if expectedDim > 0 && dimensions != expectedDim {
				continue
			}
			var vec []float64
			if json.Unmarshal([]byte(encoded), &vec) != nil || len(vec) != dimensions {
				continue
			}
			out[id] = vec
			a.setCachedPersonaVector(a.personaVectorCacheKey(endpoint, kind, id, wantHash), vec)
		}
		_ = rows.Close()
	}
	return out
}

func (a *AgentRuntime) savePersistedPersonaVector(ctx context.Context, endpoint semanticEndpoint, kind, id, contentHash string, vec []float64) {
	if a == nil || a.configStore == nil || a.configStore.db == nil || len(vec) == 0 {
		return
	}
	encoded, err := json.Marshal(vec)
	if err != nil {
		return
	}
	_, _ = a.configStore.db.ExecContext(ctx, `INSERT INTO persona_semantic_embeddings
		(item_kind, item_id, endpoint_id, model, content_hash, dimensions, vector_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(item_kind, item_id, endpoint_id) DO UPDATE SET model=excluded.model,
		content_hash=excluded.content_hash, dimensions=excluded.dimensions,
		vector_json=excluded.vector_json, updated_at=excluded.updated_at`,
		kind, id, endpoint.ID, endpoint.Model, contentHash, len(vec), string(encoded), mgmtNow())
}

func (a *AgentRuntime) savePersistedPersonaVectorsBatch(ctx context.Context, endpoint semanticEndpoint, entries []personaVectorPersistEntry) {
	if a == nil || a.configStore == nil || a.configStore.db == nil || len(entries) == 0 {
		return
	}
	if len(entries) == 1 {
		e := entries[0]
		a.savePersistedPersonaVector(ctx, endpoint, e.kind, e.id, e.contentHash, e.vec)
		return
	}
	tx, err := a.configStore.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO persona_semantic_embeddings
		(item_kind, item_id, endpoint_id, model, content_hash, dimensions, vector_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(item_kind, item_id, endpoint_id) DO UPDATE SET model=excluded.model,
		content_hash=excluded.content_hash, dimensions=excluded.dimensions,
		vector_json=excluded.vector_json, updated_at=excluded.updated_at`)
	if err != nil {
		return
	}
	defer stmt.Close()
	now := mgmtNow()
	for _, e := range entries {
		if len(e.vec) == 0 {
			continue
		}
		encoded, mErr := json.Marshal(e.vec)
		if mErr != nil {
			continue
		}
		if _, execErr := stmt.ExecContext(ctx, e.kind, e.id, endpoint.ID, endpoint.Model, e.contentHash, len(e.vec), string(encoded), now); execErr != nil {
			return
		}
	}
	_ = tx.Commit()
}

func (a *AgentRuntime) embedQueryWithEndpoint(ctx context.Context, policy retrievalPolicy, query string) (semanticEndpoint, []float64, bool) {
	if a == nil || strings.TrimSpace(query) == "" || strings.TrimSpace(policy.EmbeddingEndpoint) == "" {
		return semanticEndpoint{}, nil, false
	}
	endpoint, err := a.semanticEndpoint(policy.EmbeddingEndpoint, "embedding")
	if err != nil {
		return semanticEndpoint{}, nil, false
	}
	vectors, err := a.remoteEmbeddings(ctx, endpoint, []string{query})
	if err != nil || len(vectors) == 0 || len(vectors[0]) == 0 {
		return endpoint, nil, false
	}
	return endpoint, vectors[0], true
}

func personaSampleSemanticText(sample nativePersonaSample) string {
	return strings.TrimSpace(
		strings.Join(sample.SceneTags, " ") + " " + sample.Context + " " + strings.Join(sample.CandidateReplies, " "),
	)
}

func worldbookSemanticText(entry nativeWorldbookEntry) string {
	return strings.TrimSpace(
		entry.Comment + " " + strings.Join(entry.Keys, " ") + " " + entry.Content,
	)
}

func skillSemanticText(skill skillCatalogEntry) string {
	parts := make([]string, 0, 3)
	if name := strings.TrimSpace(skill.Name); name != "" {
		parts = append(parts, name)
	}
	if desc := strings.TrimSpace(skill.Description); desc != "" {
		parts = append(parts, desc)
	}
	if len(skill.Triggers) > 0 {
		parts = append(parts, strings.Join(skill.Triggers, " "))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func stickerSemanticText(label, emotion string, tags []string) string {
	parts := make([]string, 0, 3)
	if l := strings.TrimSpace(label); l != "" {
		parts = append(parts, l)
	}
	if e := strings.TrimSpace(emotion); e != "" {
		parts = append(parts, e)
	}
	if len(tags) > 0 {
		parts = append(parts, strings.Join(tags, " "))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func skillAttachmentSatisfied(requiredKinds, presentKinds []string) bool {
	if len(requiredKinds) == 0 {
		return true
	}
	for _, kind := range requiredKinds {
		if skillListContains(presentKinds, kind) {
			return true
		}
	}
	return false
}

func mergeRuntimeToolPolicyForSkills(current, raw runtimeToolPolicy, skills []mgmtSkill) runtimeToolPolicy {
	if len(skills) == 0 {
		return current
	}
	existingTools := make(map[string]bool, len(current.Tools)*2)
	for _, tool := range current.Tools {
		if tool.ID != "" {
			existingTools[tool.ID] = true
		}
		if tool.Name != "" {
			existingTools[tool.Name] = true
		}
		if c := canonicalToolAdapter(tool.AdapterRef); c != "" {
			existingTools[c] = true
		}
	}
	existingMCP := make(map[string]bool, len(current.MCPServers)*2)
	for _, server := range current.MCPServers {
		if server.ID != "" {
			existingMCP[server.ID] = true
		}
		if server.Name != "" {
			existingMCP[server.Name] = true
		}
	}
	wantTools := map[string]bool{}
	wantMCP := map[string]bool{}
	for _, skill := range skills {
		for _, value := range skill.RequiredTools {
			wantTools[value] = true
			if c := canonicalToolAdapter(value); c != "" {
				wantTools[c] = true
			}
		}
		for _, value := range skill.RequiredMCPServers {
			wantMCP[value] = true
		}
	}
	for _, tool := range raw.Tools {
		canonical := canonicalToolAdapter(tool.AdapterRef)
		if !(wantTools[tool.ID] || wantTools[tool.Name] || wantTools[canonicalToolAdapter(tool.Name)] || wantTools[canonical]) {
			continue
		}
		if existingTools[tool.ID] || existingTools[tool.Name] || (canonical != "" && existingTools[canonical]) {
			continue
		}
		current.Tools = append(current.Tools, tool)
		existingTools[tool.ID] = true
		existingTools[tool.Name] = true
		if canonical != "" {
			existingTools[canonical] = true
		}
	}
	for _, server := range raw.MCPServers {
		if !(wantMCP[server.ID] || wantMCP[server.Name]) {
			continue
		}
		if existingMCP[server.ID] || existingMCP[server.Name] {
			continue
		}
		current.MCPServers = append(current.MCPServers, server)
		existingMCP[server.ID] = true
		existingMCP[server.Name] = true
	}
	return current
}

// enrichPreparedSkillsWithSemantics recalls relevant skills using dense vector
// similarity (and optional reranker refinement) when literal trigger keywords
// did not fire, dynamically enabling their required tools and MCP servers.
func (a *AgentRuntime) enrichPreparedSkillsWithSemantics(
	ctx context.Context,
	runID string,
	authority string,
	personaID string,
	instanceID string,
	message string,
	attachmentKinds []string,
	queryVector []float64,
	prepared *preparedRuntimeData,
) []float64 {
	if a == nil || a.configStore == nil || prepared == nil {
		return queryVector
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return queryVector
	}
	policy := a.configStore.retrievalPolicy()
	if !policy.Enabled || policy.VectorAlgorithm != "remote_embedding" || strings.TrimSpace(policy.EmbeddingEndpoint) == "" {
		return queryVector
	}
	endpoint, epErr := a.semanticEndpoint(policy.EmbeddingEndpoint, "embedding")
	if epErr != nil {
		return queryVector
	}
	started := time.Now()
	allSkills, err := a.configStore.allEnabledSkillSummaries(authority, personaID)
	if err != nil || len(allSkills) == 0 {
		return queryVector
	}
	existingSkillIDs := make(map[string]struct{}, len(prepared.Skills))
	for _, skill := range prepared.Skills {
		existingSkillIDs[skill.ID] = struct{}{}
	}
	type skillSemanticCandidate struct {
		entry    skillCatalogEntry
		cacheKey string
		text     string
		hash     string
	}
	candidates := make([]skillSemanticCandidate, 0, len(allSkills))
	for _, entry := range allSkills {
		if !entry.Enabled || entry.ActivationMode == "always" || entry.ActivationMode == "all" {
			continue
		}
		if _, exists := existingSkillIDs[entry.ID]; exists {
			continue
		}
		if !skillAttachmentSatisfied(entry.AttachmentKinds, attachmentKinds) {
			continue
		}
		text := skillSemanticText(entry)
		if text == "" {
			continue
		}
		hash := knowledgeChunkHash(text)
		candidates = append(candidates, skillSemanticCandidate{
			entry:    entry,
			cacheKey: a.personaVectorCacheKey(endpoint, "skill", entry.ID, hash),
			text:     text,
			hash:     hash,
		})
	}
	if len(candidates) == 0 {
		return queryVector
	}
	embCtx, embCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer embCancel()
	if len(queryVector) == 0 {
		vectors, embErr := a.remoteEmbeddings(embCtx, endpoint, []string{message})
		if embErr != nil || len(vectors) == 0 || len(vectors[0]) == 0 {
			return queryVector
		}
		queryVector = vectors[0]
	}

	vectors := make([][]float64, len(candidates))
	dbLookupHashes := make(map[string]string)
	dbLookupIdx := make(map[string][]int)
	for idx, cand := range candidates {
		if vec, cached := a.getCachedPersonaVector(cand.cacheKey); cached && len(vec) == len(queryVector) {
			vectors[idx] = vec
			continue
		}
		dbLookupHashes[cand.entry.ID] = cand.hash
		dbLookupIdx[cand.entry.ID] = append(dbLookupIdx[cand.entry.ID], idx)
	}
	if len(dbLookupHashes) > 0 {
		persisted := a.loadPersistedPersonaVectorsBatch(embCtx, endpoint, "skill", dbLookupHashes, len(queryVector))
		for id, vec := range persisted {
			for _, idx := range dbLookupIdx[id] {
				vectors[idx] = vec
			}
		}
	}
	var missingTexts []string
	var missingIndices []int
	for idx, cand := range candidates {
		if len(vectors[idx]) == 0 {
			missingTexts = append(missingTexts, cand.text)
			missingIndices = append(missingIndices, idx)
		}
	}
	const embedBatchSize = 64
	var toPersist []personaVectorPersistEntry
	for offset := 0; offset < len(missingTexts); offset += embedBatchSize {
		end := offset + embedBatchSize
		if end > len(missingTexts) {
			end = len(missingTexts)
		}
		computed, embErr := a.remoteEmbeddings(embCtx, endpoint, missingTexts[offset:end])
		if embErr != nil {
			break
		}
		for i, vec := range computed {
			if offset+i >= len(missingIndices) {
				break
			}
			if len(vec) != len(queryVector) {
				continue
			}
			targetIdx := missingIndices[offset+i]
			vectors[targetIdx] = vec
			a.setCachedPersonaVector(candidates[targetIdx].cacheKey, vec)
			toPersist = append(toPersist, personaVectorPersistEntry{
				kind:        "skill",
				id:          candidates[targetIdx].entry.ID,
				contentHash: candidates[targetIdx].hash,
				vec:         vec,
			})
		}
	}
	if len(toPersist) > 0 {
		a.savePersistedPersonaVectorsBatch(ctx, endpoint, toPersist)
	}

	minSim := 0.58
	if policy.PersonaSemanticMinSimilarity > minSim {
		minSim = policy.PersonaSemanticMinSimilarity
	}
	type scoredSkill struct {
		cand  skillSemanticCandidate
		score float64
	}
	scored := make([]scoredSkill, 0, len(candidates))
	for idx, cand := range candidates {
		if len(vectors[idx]) == 0 {
			continue
		}
		sim := vectorCosine(queryVector, vectors[idx])
		if sim >= minSim {
			scored = append(scored, scoredSkill{cand: cand, score: sim})
		}
	}
	if len(scored) == 0 {
		return queryVector
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score == scored[j].score {
			if scored[i].cand.entry.Priority != scored[j].cand.entry.Priority {
				return scored[i].cand.entry.Priority > scored[j].cand.entry.Priority
			}
			return scored[i].cand.entry.ID < scored[j].cand.entry.ID
		}
		return scored[i].score > scored[j].score
	})
	if len(scored) > 6 {
		scored = scored[:6]
	}

	rerankUsed := false
	if strings.TrimSpace(policy.RerankEndpoint) != "" {
		if rerankEp, rrErr := a.semanticEndpoint(policy.RerankEndpoint, "rerank"); rrErr == nil {
			chunks := make([]knowledgeChunk, len(scored))
			for idx, item := range scored {
				chunks[idx] = knowledgeChunk{
					ID:      item.cand.entry.ID,
					Title:   item.cand.entry.Name,
					Content: item.cand.text,
				}
			}
			rrCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			rrScores, scoreErr := a.rerankKnowledge(rrCtx, rerankEp, message, chunks)
			cancel()
			if scoreErr == nil && len(rrScores) > 0 {
				rerankUsed = true
				refined := make([]scoredSkill, 0, len(scored))
				for _, item := range scored {
					if rScore, ok := rrScores[item.cand.entry.ID]; ok && rScore >= 0.40 {
						item.score = rScore
						refined = append(refined, item)
					}
				}
				sort.SliceStable(refined, func(i, j int) bool {
					if refined[i].score == refined[j].score {
						return refined[i].cand.entry.ID < refined[j].cand.entry.ID
					}
					return refined[i].score > refined[j].score
				})
				scored = refined
			}
		}
	}
	if len(scored) == 0 {
		return queryVector
	}
	const maxSemanticSkills = 2
	if len(scored) > maxSemanticSkills {
		scored = scored[:maxSemanticSkills]
	}
	topIDs := make([]string, len(scored))
	for i, item := range scored {
		topIDs[i] = item.cand.entry.ID
	}
	loaded, loadErr := a.configStore.loadRuntimeSkillDetails(topIDs)
	if loadErr != nil || len(loaded) == 0 {
		return queryVector
	}
	addedRuntime := runtimeSkills(loaded)
	prepared.Skills = append(prepared.Skills, addedRuntime...)
	if compiled := compileRuntimeSkills(addedRuntime); compiled != "" {
		prepared.CompiledSystemPrompt += "\n\n语义召回技能指令：\n" + compiled
	}
	if rawPolicy, policyErr := a.configStore.nativeToolPolicy(authority); policyErr == nil {
		merged := mergeRuntimeToolPolicyForSkills(prepared.ToolPolicy, rawPolicy, loaded)
		if personaID != "" {
			if profile, profErr := a.configStore.effectivePersonaRuntimeProfile(personaID, instanceID); profErr == nil {
				merged = applyPersonaRuntimeTools(merged, profile)
			}
		}
		prepared.ToolPolicy = merged
	}
	_ = a.recordRunStage(runID, "skill_semantic_enrich", started, map[string]any{
		"candidateCount": len(candidates),
		"addedSkills":    len(loaded),
		"skillIds":       topIDs,
		"rerankUsed":     rerankUsed,
		"minSimilarity":  minSim,
	})
	return queryVector
}

type stickerSemanticInput struct {
	ID      string
	Label   string
	Emotion string
	Tags    []string
}

type semanticCatalogScoreInput struct {
	ID   string
	Text string
}

func (a *AgentRuntime) scoreCatalogItemsWithEmbeddings(
	ctx context.Context,
	itemKind string,
	queryText string,
	candidates []semanticCatalogScoreInput,
) (map[string]float64, bool) {
	if a == nil || a.configStore == nil || len(candidates) == 0 {
		return nil, false
	}
	queryText = strings.TrimSpace(queryText)
	itemKind = strings.TrimSpace(itemKind)
	if queryText == "" || itemKind == "" {
		return nil, false
	}
	policy := a.configStore.retrievalPolicy()
	if !policy.Enabled || policy.VectorAlgorithm != "remote_embedding" || strings.TrimSpace(policy.EmbeddingEndpoint) == "" {
		return nil, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	embCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	endpoint, queryVec, ok := a.embedQueryWithEndpoint(embCtx, policy, queryText)
	if !ok || len(queryVec) == 0 {
		return nil, false
	}

	type preparedItemVec struct {
		id       string
		text     string
		hash     string
		cacheKey string
	}
	items := make([]preparedItemVec, 0, len(candidates))
	for _, cand := range candidates {
		text := strings.TrimSpace(cand.Text)
		if cand.ID == "" || text == "" {
			continue
		}
		hash := knowledgeChunkHash(text)
		items = append(items, preparedItemVec{
			id:       cand.ID,
			text:     text,
			hash:     hash,
			cacheKey: a.personaVectorCacheKey(endpoint, itemKind, cand.ID, hash),
		})
	}
	if len(items) == 0 {
		return nil, false
	}

	vectors := make([][]float64, len(items))
	dbLookupHashes := make(map[string]string)
	dbLookupIdx := make(map[string][]int)
	for idx, item := range items {
		if vec, cached := a.getCachedPersonaVector(item.cacheKey); cached && len(vec) == len(queryVec) {
			vectors[idx] = vec
			continue
		}
		dbLookupHashes[item.id] = item.hash
		dbLookupIdx[item.id] = append(dbLookupIdx[item.id], idx)
	}
	if len(dbLookupHashes) > 0 {
		persisted := a.loadPersistedPersonaVectorsBatch(embCtx, endpoint, itemKind, dbLookupHashes, len(queryVec))
		for id, vec := range persisted {
			for _, idx := range dbLookupIdx[id] {
				vectors[idx] = vec
			}
		}
	}
	var missingTexts []string
	var missingIndices []int
	for idx, item := range items {
		if len(vectors[idx]) == 0 {
			missingTexts = append(missingTexts, item.text)
			missingIndices = append(missingIndices, idx)
		}
	}
	if len(missingTexts) > 0 {
		const embedBatchSize = 64
		var toPersist []personaVectorPersistEntry
		for offset := 0; offset < len(missingTexts); offset += embedBatchSize {
			end := offset + embedBatchSize
			if end > len(missingTexts) {
				end = len(missingTexts)
			}
			computed, embErr := a.remoteEmbeddings(embCtx, endpoint, missingTexts[offset:end])
			if embErr != nil {
				break
			}
			for i, vec := range computed {
				if offset+i >= len(missingIndices) {
					break
				}
				if len(vec) != len(queryVec) {
					continue
				}
				targetIdx := missingIndices[offset+i]
				vectors[targetIdx] = vec
				a.setCachedPersonaVector(items[targetIdx].cacheKey, vec)
				toPersist = append(toPersist, personaVectorPersistEntry{
					kind:        itemKind,
					id:          items[targetIdx].id,
					contentHash: items[targetIdx].hash,
					vec:         vec,
				})
			}
		}
		if len(toPersist) > 0 {
			a.savePersistedPersonaVectorsBatch(embCtx, endpoint, toPersist)
		}
	}
	scores := make(map[string]float64, len(items))
	for idx, item := range items {
		if len(vectors[idx]) == 0 {
			continue
		}
		scores[item.id] = vectorCosine(queryVec, vectors[idx])
	}
	return scores, len(scores) > 0
}

func (a *AgentRuntime) scoreStickerCandidatesWithEmbeddings(
	ctx context.Context,
	queryText string,
	candidates []stickerSemanticInput,
) (map[string]float64, bool) {
	items := make([]semanticCatalogScoreInput, 0, len(candidates))
	for _, cand := range candidates {
		if text := stickerSemanticText(cand.Label, cand.Emotion, cand.Tags); text != "" {
			items = append(items, semanticCatalogScoreInput{ID: cand.ID, Text: text})
		}
	}
	return a.scoreCatalogItemsWithEmbeddings(ctx, "sticker", queryText, items)
}

// enrichPreparedPersonaWithSemantics supplements keyword-matched samples and
// conditional worldbook entries with dense semantic recall, returning the query
// embedding vector so the subsequent knowledge RAG stage can reuse it.
func (a *AgentRuntime) enrichPreparedPersonaWithSemantics(
	ctx context.Context,
	runID string,
	personaID string,
	message string,
	prepared *preparedRuntimeData,
) []float64 {
	if a == nil || a.configStore == nil || prepared == nil {
		return nil
	}
	personaID = strings.TrimSpace(personaID)
	message = strings.TrimSpace(message)
	if personaID == "" || message == "" {
		return nil
	}
	policy := a.configStore.retrievalPolicy()
	if !policy.Enabled || !policy.PersonaSemanticEnabled ||
		policy.VectorAlgorithm != "remote_embedding" || strings.TrimSpace(policy.EmbeddingEndpoint) == "" {
		return nil
	}

	started := time.Now()
	namespace := "default"
	if prepared.ActivePersona != nil && strings.TrimSpace(prepared.ActivePersona.Namespace) != "" {
		namespace = strings.TrimSpace(prepared.ActivePersona.Namespace)
	}

	samplePage, sampleErr := a.configStore.listPersonaSamples(namespace, personaID, 200, 0)
	wbPage, wbErr := a.configStore.listWorldbook(namespace, personaID, 200, 0)
	sharedWBEntries, hasSharedWB, sharedWBErr := a.configStore.listLinkedSharedWorldbookEntries(namespace, personaID)
	if sampleErr != nil && wbErr != nil && (sharedWBErr != nil || !hasSharedWB) {
		return nil
	}

	existingSampleIDs := make(map[string]struct{}, len(prepared.PersonaSampleContext.Items))
	for _, item := range prepared.PersonaSampleContext.Items {
		existingSampleIDs[item.ID] = struct{}{}
	}
	existingWBIDs := make(map[string]struct{}, len(prepared.WorldbookContext.Items))
	for _, item := range prepared.WorldbookContext.Items {
		existingWBIDs[item.ID] = struct{}{}
	}

	type semanticCandidate struct {
		kind      string // "sample" or "worldbook"
		id        string
		cacheKey  string
		text      string
		hash      string
		sample    *nativePersonaSample
		worldbook *nativeWorldbookEntry
	}

	embCtx, embCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer embCancel()
	endpoint, queryVector, ok := a.embedQueryWithEndpoint(embCtx, policy, message)
	if !ok {
		return nil
	}

	var candidates []semanticCandidate
	if sampleErr == nil {
		for index := range samplePage.Items {
			sample := samplePage.Items[index]
			if !sample.Enabled {
				continue
			}
			if _, exists := existingSampleIDs[sample.ID]; exists {
				continue
			}
			text := personaSampleSemanticText(sample)
			if text == "" {
				continue
			}
			hash := knowledgeChunkHash(text)
			candidates = append(candidates, semanticCandidate{
				kind:     "sample",
				id:       sample.ID,
				cacheKey: a.personaVectorCacheKey(endpoint, "sample", sample.ID, hash),
				text:     text,
				hash:     hash,
				sample:   &samplePage.Items[index],
			})
		}
	}
	seenCandidateWBIDs := make(map[string]struct{})
	if wbErr == nil {
		for index := range wbPage.Items {
			entry := wbPage.Items[index]
			if !entry.Enabled || entry.Constant {
				continue
			}
			if _, exists := existingWBIDs[entry.ID]; exists {
				continue
			}
			text := worldbookSemanticText(entry)
			if text == "" {
				continue
			}
			seenCandidateWBIDs[entry.ID] = struct{}{}
			hash := knowledgeChunkHash(text)
			candidates = append(candidates, semanticCandidate{
				kind:      "worldbook",
				id:        entry.ID,
				cacheKey:  a.personaVectorCacheKey(endpoint, "worldbook", entry.ID, hash),
				text:      text,
				hash:      hash,
				worldbook: &wbPage.Items[index],
			})
		}
	}
	if sharedWBErr == nil && hasSharedWB {
		for index := range sharedWBEntries {
			entry := sharedWBEntries[index]
			if !entry.Enabled || entry.Constant {
				continue
			}
			if _, exists := existingWBIDs[entry.ID]; exists {
				continue
			}
			if _, dup := seenCandidateWBIDs[entry.ID]; dup {
				continue
			}
			text := worldbookSemanticText(entry)
			if text == "" {
				continue
			}
			seenCandidateWBIDs[entry.ID] = struct{}{}
			hash := knowledgeChunkHash(text)
			candidates = append(candidates, semanticCandidate{
				kind:      "worldbook",
				id:        entry.ID,
				cacheKey:  a.personaVectorCacheKey(endpoint, "worldbook", entry.ID, hash),
				text:      text,
				hash:      hash,
				worldbook: &sharedWBEntries[index],
			})
		}
	}
	if len(candidates) == 0 {
		return queryVector
	}

	vectors := make([][]float64, len(candidates))
	sampleHashes := make(map[string]string)
	sampleIdxs := make(map[string][]int)
	wbHashes := make(map[string]string)
	wbIdxs := make(map[string][]int)
	for index, candidate := range candidates {
		if vec, cached := a.getCachedPersonaVector(candidate.cacheKey); cached && len(vec) == len(queryVector) {
			vectors[index] = vec
			continue
		}
		if candidate.kind == "sample" {
			sampleHashes[candidate.id] = candidate.hash
			sampleIdxs[candidate.id] = append(sampleIdxs[candidate.id], index)
		} else {
			wbHashes[candidate.id] = candidate.hash
			wbIdxs[candidate.id] = append(wbIdxs[candidate.id], index)
		}
	}
	if len(sampleHashes) > 0 {
		persisted := a.loadPersistedPersonaVectorsBatch(embCtx, endpoint, "sample", sampleHashes, len(queryVector))
		for id, vec := range persisted {
			for _, idx := range sampleIdxs[id] {
				vectors[idx] = vec
			}
		}
	}
	if len(wbHashes) > 0 {
		persisted := a.loadPersistedPersonaVectorsBatch(embCtx, endpoint, "worldbook", wbHashes, len(queryVector))
		for id, vec := range persisted {
			for _, idx := range wbIdxs[id] {
				vectors[idx] = vec
			}
		}
	}
	var missingTexts []string
	var missingIndices []int
	for index, candidate := range candidates {
		if len(vectors[index]) == 0 {
			missingTexts = append(missingTexts, candidate.text)
			missingIndices = append(missingIndices, index)
		}
	}

	const embedBatchSize = 64
	var toPersist []personaVectorPersistEntry
	for offset := 0; offset < len(missingTexts); offset += embedBatchSize {
		end := offset + embedBatchSize
		if end > len(missingTexts) {
			end = len(missingTexts)
		}
		computed, err := a.remoteEmbeddings(embCtx, endpoint, missingTexts[offset:end])
		if err != nil {
			// 远程批量补算失败时降级：已命中的缓存仍可参与打分，未命中者跳过，不影响聊天主流程
			break
		}
		for i, vec := range computed {
			if offset+i >= len(missingIndices) {
				break
			}
			if len(vec) != len(queryVector) {
				continue
			}
			targetIdx := missingIndices[offset+i]
			vectors[targetIdx] = vec
			a.setCachedPersonaVector(candidates[targetIdx].cacheKey, vec)
			toPersist = append(toPersist, personaVectorPersistEntry{
				kind:        candidates[targetIdx].kind,
				id:          candidates[targetIdx].id,
				contentHash: candidates[targetIdx].hash,
				vec:         vec,
			})
		}
	}
	if len(toPersist) > 0 {
		a.savePersistedPersonaVectorsBatch(ctx, endpoint, toPersist)
	}

	type scoredCandidate struct {
		candidate semanticCandidate
		score     float64
	}
	var scoredSamples []scoredCandidate
	var scoredWorldbooks []scoredCandidate
	minSim := policy.PersonaSemanticMinSimilarity
	for index, candidate := range candidates {
		if len(vectors[index]) == 0 {
			continue
		}
		score := vectorCosine(queryVector, vectors[index])
		if score < minSim {
			continue
		}
		if candidate.kind == "sample" {
			scoredSamples = append(scoredSamples, scoredCandidate{candidate: candidate, score: score})
		} else {
			scoredWorldbooks = append(scoredWorldbooks, scoredCandidate{candidate: candidate, score: score})
		}
	}

	sort.SliceStable(scoredSamples, func(i, j int) bool {
		if scoredSamples[i].score == scoredSamples[j].score {
			return scoredSamples[i].candidate.id < scoredSamples[j].candidate.id
		}
		return scoredSamples[i].score > scoredSamples[j].score
	})
	sort.SliceStable(scoredWorldbooks, func(i, j int) bool {
		if scoredWorldbooks[i].score == scoredWorldbooks[j].score {
			return scoredWorldbooks[i].candidate.id < scoredWorldbooks[j].candidate.id
		}
		return scoredWorldbooks[i].score > scoredWorldbooks[j].score
	})

	var addedSamples []nativePersonaSample
	existingSampleCount := len(prepared.PersonaSampleContext.Items)
	if existingSampleCount < 3 {
		sampleBudget := 2 - existingSampleCount
		highFitThreshold := minSim
		if sampleBudget <= 0 {
			sampleBudget = 1
			highFitThreshold = minSim + 0.08
			if highFitThreshold < 0.72 {
				highFitThreshold = 0.72
			}
		}
		for _, item := range scoredSamples {
			if len(addedSamples) >= sampleBudget {
				break
			}
			if item.score < highFitThreshold {
				continue
			}
			addedSamples = append(addedSamples, *item.candidate.sample)
		}
	}

	var addedWorldbooks []nativeWorldbookEntry
	for _, item := range scoredWorldbooks {
		if len(addedWorldbooks) >= 2 {
			break
		}
		addedWorldbooks = append(addedWorldbooks, *item.candidate.worldbook)
	}

	if len(addedWorldbooks) > 0 {
		var wbLines []string
		for _, entry := range addedWorldbooks {
			label := entry.Comment
			if label == "" {
				label = entry.ID
			}
			wbLines = append(wbLines, "### 背景设定："+label+"\n"+entry.Content)
			prepared.WorldbookContext.Items = append(prepared.WorldbookContext.Items, nativeWorldbookContextItem{
				ID: entry.ID, Comment: entry.Comment, Position: entry.Position,
			})
		}
		prepared.CompiledSystemPrompt += "\n\n语义补充命中设定：\n" + strings.Join(wbLines, "\n\n")
	}

	if len(addedSamples) > 0 {
		if compiled := compilePersonaSamples(addedSamples); compiled != "" {
			prepared.CompiledSystemPrompt += "\n\n语义补充口吻参考：\n" + compiled
		}
		for _, sample := range addedSamples {
			prepared.PersonaSampleContext.Items = append(prepared.PersonaSampleContext.Items, nativePersonaSampleContextItem{
				ID:                sample.ID,
				SceneTags:         sample.SceneTags,
				RelationshipStage: sample.RelationshipStage,
				Emotion:           sample.Emotion,
				Source:            sample.Source,
			})
		}
	}

	_ = a.recordRunStage(runID, "persona_semantic_enrich", started, map[string]any{
		"personaId":        personaID,
		"candidateCount":   len(candidates),
		"addedSamples":     len(addedSamples),
		"addedWorldbooks":  len(addedWorldbooks),
		"minSimilarity":    minSim,
		"embeddingSuccess": true,
	})
	return queryVector
}

// WarmupSemanticVectorsAsync warms up the in-memory persona semantic vector cache and
// persistent knowledge chunk embeddings in the background after startup.
func (a *AgentRuntime) WarmupSemanticVectorsAsync(ctx context.Context) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer func() { _ = recover() }()
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return
		}
		warmCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
		defer cancel()

		policy := a.configStore.retrievalPolicy()
		if !policy.Enabled || policy.VectorAlgorithm != "remote_embedding" || strings.TrimSpace(policy.EmbeddingEndpoint) == "" {
			return
		}
		endpoint, epErr := a.semanticEndpoint(policy.EmbeddingEndpoint, "embedding")
		if epErr != nil {
			return
		}

		if policy.PersonaSemanticEnabled {
			type personaKey struct{ namespace, id string }
			personas := make([]personaKey, 0, 8)
			seenPersonas := map[personaKey]bool{}
			addPersona := func(ns, id string) {
				ns = strings.TrimSpace(ns)
				if ns == "" {
					ns = "default"
				}
				id = strings.TrimSpace(id)
				k := personaKey{namespace: ns, id: id}
				if id != "" && !seenPersonas[k] {
					seenPersonas[k] = true
					personas = append(personas, k)
				}
			}
			if config, err := a.configStore.runtimeConfig(); err == nil && config.ActivePersonaID != nil {
				addPersona("default", *config.ActivePersonaID)
			}
			if rows, err := a.configStore.readOrPrimaryDB().QueryContext(warmCtx, `SELECT namespace, id FROM personas ORDER BY namespace, id`); err == nil {
				for rows.Next() {
					var ns, pid string
					if rows.Scan(&ns, &pid) == nil {
						addPersona(ns, pid)
					}
				}
				_ = rows.Close()
			}
			type warmCandidate struct {
				kind     string
				id       string
				text     string
				hash     string
				cacheKey string
			}
			var allMissing []warmCandidate
			sampleHashes := make(map[string]string)
			wbHashes := make(map[string]string)
			var allCands []warmCandidate
			seenCand := make(map[string]struct{})
			appendCand := func(kind, id, text string) {
				if id == "" || text == "" {
					return
				}
				dedupKey := kind + "\x00" + id
				if _, dup := seenCand[dedupKey]; dup {
					return
				}
				seenCand[dedupKey] = struct{}{}
				hash := knowledgeChunkHash(text)
				ck := a.personaVectorCacheKey(endpoint, kind, id, hash)
				if _, cached := a.getCachedPersonaVector(ck); cached {
					return
				}
				allCands = append(allCands, warmCandidate{kind: kind, id: id, text: text, hash: hash, cacheKey: ck})
				if kind == "sample" {
					sampleHashes[id] = hash
				} else {
					wbHashes[id] = hash
				}
			}
			for _, pk := range personas {
				if warmCtx.Err() != nil {
					break
				}
				if sp, sErr := a.configStore.listPersonaSamples(pk.namespace, pk.id, 200, 0); sErr == nil {
					for _, s := range sp.Items {
						if s.Enabled {
							appendCand("sample", s.ID, personaSampleSemanticText(s))
						}
					}
				}
				if wp, wErr := a.configStore.listWorldbook(pk.namespace, pk.id, 200, 0); wErr == nil {
					for _, e := range wp.Items {
						if e.Enabled && !e.Constant {
							appendCand("worldbook", e.ID, worldbookSemanticText(e))
						}
					}
				}
				if sharedEntries, hasShared, swErr := a.configStore.listLinkedSharedWorldbookEntries(pk.namespace, pk.id); swErr == nil && hasShared {
					for _, e := range sharedEntries {
						if e.Enabled && !e.Constant {
							appendCand("worldbook", e.ID, worldbookSemanticText(e))
						}
					}
				}
			}
			persistedSamples := a.loadPersistedPersonaVectorsBatch(warmCtx, endpoint, "sample", sampleHashes, 0)
			persistedWBs := a.loadPersistedPersonaVectorsBatch(warmCtx, endpoint, "worldbook", wbHashes, 0)
			for _, c := range allCands {
				if c.kind == "sample" {
					if _, ok := persistedSamples[c.id]; ok {
						continue
					}
				} else {
					if _, ok := persistedWBs[c.id]; ok {
						continue
					}
				}
				allMissing = append(allMissing, c)
			}
			const embedBatchSize = 64
			var toPersist []personaVectorPersistEntry
			for offset := 0; offset < len(allMissing) && warmCtx.Err() == nil; offset += embedBatchSize {
				end := offset + embedBatchSize
				if end > len(allMissing) {
					end = len(allMissing)
				}
				texts := make([]string, end-offset)
				for i := range texts {
					texts[i] = allMissing[offset+i].text
				}
				computed, embErr := a.remoteEmbeddings(warmCtx, endpoint, texts)
				if embErr != nil {
					break
				}
				for i, vec := range computed {
					if offset+i >= end || len(vec) == 0 {
						continue
					}
					c := allMissing[offset+i]
					a.setCachedPersonaVector(c.cacheKey, vec)
					toPersist = append(toPersist, personaVectorPersistEntry{
						kind:        c.kind,
						id:          c.id,
						contentHash: c.hash,
						vec:         vec,
					})
				}
			}
			if len(toPersist) > 0 {
				a.savePersistedPersonaVectorsBatch(warmCtx, endpoint, toPersist)
			}
		}

		namespaces := []string{"default"}
		if rows, err := a.configStore.readOrPrimaryDB().QueryContext(warmCtx, `SELECT DISTINCT namespace FROM knowledge_documents WHERE trim(namespace) != ''`); err == nil {
			for rows.Next() {
				var ns string
				if rows.Scan(&ns) == nil && strings.TrimSpace(ns) != "" {
					namespaces = append(namespaces, strings.TrimSpace(ns))
				}
			}
			_ = rows.Close()
		}
		namespaces = normalizeKnowledgeNamespaces(namespaces)
		if len(namespaces) == 0 {
			return
		}
		_ = a.syncKnowledgeChunksForNamespaces(warmCtx, namespaces, policy)
		chunks, err := a.loadKnowledgeChunksForNamespaces(warmCtx, namespaces)
		if err != nil || len(chunks) == 0 {
			return
		}
		_, _ = a.ensureRemoteChunkEmbeddings(warmCtx, endpoint, chunks)
	}()
}
