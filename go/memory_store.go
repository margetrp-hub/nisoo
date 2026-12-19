package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
)

func (s *MemoryGroupStore) AddMemory(ctx context.Context, scope, content string) (RecalledMemory, bool, error) {
	return s.AddMemoryWithMetadata(ctx, scope, content, MemoryMetadata{
		Source: "manual", Kind: "fact", Confidence: 1, Importance: 0.7,
	})
}

func (s *MemoryGroupStore) AddMemoryWithMetadata(
	ctx context.Context,
	scope, content string,
	metadata MemoryMetadata,
) (RecalledMemory, bool, error) {
	return s.addMemory(ctx, scope, content, "", "", metadata)
}

func (s *MemoryGroupStore) addMemory(
	ctx context.Context,
	scope, content, legacySource, legacyID string,
	metadata MemoryMetadata,
) (RecalledMemory, bool, error) {
	if strings.TrimSpace(scope) == "" || strings.TrimSpace(content) == "" {
		return RecalledMemory{}, false, errors.New("memory scope and content are required")
	}
	metadata = normalizeMemoryMetadata(metadata)
	personaID, scopeKind, scopeReference := parsePersonaMemoryScope(scope)
	var scopeReferenceCipher []byte
	if scopeReference != "" {
		var encryptErr error
		scopeReferenceCipher, encryptErr = s.runtime.encrypt([]byte(scopeReference))
		if encryptErr != nil {
			return RecalledMemory{}, false, encryptErr
		}
	}
	scopeDigest := s.digest("scope", scope)
	contentDigest := s.digestBytes("memory", scopeDigest, []byte(content))

	// Never resurrect a previously deleted/revoked memory during automated capture or replay.
	if metadata.Source != "manual" && metadata.Source != "admin_correction" {
		var revoked int
		if s.runtime.db.QueryRowContext(ctx, `SELECT 1 FROM memory_revocations WHERE scope=? AND content=? LIMIT 1`, scopeDigest, contentDigest).Scan(&revoked) == nil {
			return RecalledMemory{}, false, nil
		}
	}

	if legacySource != "" {
		existing, found, err := s.memoryByLegacyID(ctx, legacySource, legacyID)
		if err != nil {
			return RecalledMemory{}, false, err
		}
		if found {
			if subtle.ConstantTimeCompare(existing.scopeDigest, scopeDigest) != 1 {
				return RecalledMemory{}, false, errors.New("legacy memory belongs to another scope")
			}
			return existing.memory, false, nil
		}
	}

	ciphertext, err := s.runtime.encrypt([]byte(content))
	if err != nil {
		return RecalledMemory{}, false, err
	}
	id, err := secureRecordID("mem")
	if err != nil {
		return RecalledMemory{}, false, err
	}
	now := s.now().UTC()
	var sourceArg, legacyIDArg any
	if legacySource != "" {
		sourceArg = legacySource
		legacyIDArg = legacyID
	}
	result, err := s.runtime.db.ExecContext(ctx, `
		INSERT INTO agent_memories (
			id, scope_digest, content_cipher, content_digest,
			legacy_source, legacy_id, source, kind, confidence, importance, expires_at,
			persona_id, scope_kind, scope_ref_cipher, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING
	`, id, scopeDigest, ciphertext, contentDigest, sourceArg, legacyIDArg,
		metadata.Source, metadata.Kind, metadata.Confidence, metadata.Importance,
		formatOptionalStoreTime(metadata.ExpiresAt), nullableString(personaID), nullableString(scopeKind),
		nullableBytes(scopeReferenceCipher), formatStoreTime(now), formatStoreTime(now))
	if err != nil {
		return RecalledMemory{}, false, err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return RecalledMemory{}, false, err
	}
	if inserted == 1 {
		return RecalledMemory{
			ID: id, PersonaID: personaID, ScopeKind: scopeKind, ScopeReference: scopeReference,
			UntrustedContent: content, Source: metadata.Source, Kind: metadata.Kind,
			Confidence: metadata.Confidence, Importance: metadata.Importance,
			ExpiresAt: metadata.ExpiresAt, CreatedAt: now, UpdatedAt: now,
		}, true, nil
	}

	memory, found, err := s.memoryByDigest(ctx, scopeDigest, contentDigest)
	if err != nil {
		return RecalledMemory{}, false, err
	}
	if !found && legacySource != "" {
		legacy, legacyFound, legacyErr := s.memoryByLegacyID(ctx, legacySource, legacyID)
		if legacyErr != nil {
			return RecalledMemory{}, false, legacyErr
		}
		if legacyFound && subtle.ConstantTimeCompare(legacy.scopeDigest, scopeDigest) == 1 {
			return legacy.memory, false, nil
		}
	}
	if !found {
		return RecalledMemory{}, false, errors.New("memory insert conflict could not be resolved")
	}
	return memory, false, nil
}

func parsePersonaMemoryScope(scope string) (string, string, string) {
	const prefix = "persona:"
	if !strings.HasPrefix(scope, prefix) {
		return "", "", ""
	}
	remainder := strings.TrimPrefix(scope, prefix)
	separator := strings.IndexByte(remainder, ':')
	if separator < 1 {
		return "", "", ""
	}
	personaID := strings.TrimSpace(remainder[:separator])
	remainder = remainder[separator+1:]
	separator = strings.IndexByte(remainder, ':')
	if separator < 1 {
		return "", "", ""
	}
	scopeKind := strings.TrimSpace(remainder[:separator])
	scopeReference := strings.TrimSpace(remainder[separator+1:])
	if personaID == "" || scopeKind == "" || scopeReference == "" {
		return "", "", ""
	}
	return personaID, scopeKind, scopeReference
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableBytes(value []byte) any {
	if len(value) == 0 {
		return nil
	}
	return value
}

func (s *MemoryGroupStore) ListMemories(ctx context.Context, scope string, limit int) ([]RecalledMemory, error) {
	return s.searchMemories(ctx, scope, "", limit, false)
}

func (s *MemoryGroupStore) SearchMemories(ctx context.Context, scope, query string, limit int) ([]RecalledMemory, error) {
	return s.searchMemories(ctx, scope, strings.ToLower(strings.TrimSpace(query)), limit, true)
}

func (s *MemoryGroupStore) SearchMemoriesKeyword(ctx context.Context, scope, query string, limit int) ([]RecalledMemory, error) {
	return s.searchMemories(ctx, scope, strings.ToLower(strings.TrimSpace(query)), limit, false)
}

func (s *MemoryGroupStore) searchMemories(ctx context.Context, scope, normalizedQuery string, limit int, semantic bool) ([]RecalledMemory, error) {
	if strings.TrimSpace(scope) == "" {
		return nil, errors.New("memory scope is required")
	}
	limit = normalizeStoreLimit(limit)
	rows, err := s.runtime.db.QueryContext(ctx, `
		SELECT id, content_cipher, source, kind, confidence, importance, access_count,
			last_accessed_at, expires_at, created_at, updated_at
		FROM agent_memories
		WHERE scope_digest = ? AND (expires_at IS NULL OR expires_at > ?)
		ORDER BY updated_at DESC, id DESC
	`, s.digest("scope", scope), formatStoreTime(s.now().UTC()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	candidates := make([]memorySearchCandidate, 0, limit)
	for rows.Next() {
		memory, err := s.scanMemory(rows)
		if err != nil {
			return nil, err
		}
		score, matched := memoryRelevanceScore(memory, normalizedQuery, s.now().UTC())
		candidates = append(candidates, memorySearchCandidate{memory: memory, score: score, matched: matched})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	var semanticScores map[string]float64
	if semantic {
		semanticScores = s.semanticMemoryScores(ctx, scope, normalizedQuery, candidates)
	}
	scored := make([]memorySearchCandidate, 0, len(candidates))
	for _, item := range candidates {
		if score, found := semanticScores[item.memory.ID]; found {
			item.score = math.Max(item.score, score)
			item.matched = true
		}
		if item.matched {
			scored = append(scored, item)
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score == scored[j].score {
			return scored[i].memory.UpdatedAt.After(scored[j].memory.UpdatedAt)
		}
		return scored[i].score > scored[j].score
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}
	memories := make([]RecalledMemory, 0, len(scored))
	accessedAt := formatStoreTime(s.now().UTC())
	for _, item := range scored {
		// Embedding runs outside the DB read. Do not return a memory that was
		// forgotten, edited or superseded while that request was in flight.
		if !s.memoryStillCurrent(ctx, scope, item.memory) {
			continue
		}
		memories = append(memories, item.memory)
		_, _ = s.runtime.db.ExecContext(ctx, `
			UPDATE agent_memories SET access_count = access_count + 1, last_accessed_at = ? WHERE id = ?
		`, accessedAt, item.memory.ID)
	}
	return memories, nil
}

func normalizeMemoryMetadata(value MemoryMetadata) MemoryMetadata {
	value.Source = strings.TrimSpace(value.Source)
	if value.Source == "" {
		value.Source = "manual"
	}
	value.Kind = strings.TrimSpace(value.Kind)
	if value.Kind == "" {
		value.Kind = "fact"
	}
	value.Confidence = clampProbability(value.Confidence)
	if value.Confidence == 0 {
		value.Confidence = 0.5
	}
	value.Importance = clampProbability(value.Importance)
	if value.Importance == 0 {
		value.Importance = 0.5
	}
	if value.ExpiresAt != nil {
		expires := value.ExpiresAt.UTC()
		value.ExpiresAt = &expires
	}
	return value
}

func memoryRelevanceScore(memory RecalledMemory, query string, now time.Time) (float64, bool) {
	recency := math.Exp(-math.Max(0, now.Sub(memory.UpdatedAt).Hours()) / (24 * 90))
	base := memory.Confidence*0.12 + memory.Importance*0.18 + recency*0.10
	if query == "" {
		return base, true
	}
	content := strings.ToLower(strings.TrimSpace(memory.UntrustedContent))
	if content == "" {
		return 0, false
	}
	if memory.Kind == "address" && addressRecallQuestion(query) {
		return base + 1, true
	}
	queryTokens := memorySearchTokens(query)
	contentTokens := memorySearchTokens(content)
	intersection := 0
	for token := range queryTokens {
		if _, ok := contentTokens[token]; ok {
			intersection++
		}
	}
	contains := strings.Contains(content, query) || strings.Contains(query, content)
	if intersection == 0 && !contains {
		return 0, false
	}
	queryCoverage := float64(intersection) / float64(maxInt(1, len(queryTokens)))
	contentCoverage := float64(intersection) / float64(maxInt(1, len(contentTokens)))
	score := base + queryCoverage*0.38 + contentCoverage*0.17
	if contains {
		score += 0.25
	}
	return score, true
}

func memorySearchTokens(value string) map[string]struct{} {
	result := map[string]struct{}{}
	var ascii strings.Builder
	flushASCII := func() {
		if token := ascii.String(); len(token) >= 2 {
			result[token] = struct{}{}
		}
		ascii.Reset()
	}
	cjk := []rune{}
	flushCJK := func() {
		for index := range cjk {
			if index+1 < len(cjk) {
				result[string(cjk[index:index+2])] = struct{}{}
			}
		}
		cjk = cjk[:0]
	}
	for _, valueRune := range []rune(strings.ToLower(value)) {
		switch {
		case valueRune <= unicode.MaxASCII && (unicode.IsLetter(valueRune) || unicode.IsDigit(valueRune)):
			flushCJK()
			ascii.WriteRune(valueRune)
		case unicode.In(valueRune, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			flushASCII()
			cjk = append(cjk, valueRune)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return result
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}

func (s *MemoryGroupStore) ForgetMemory(ctx context.Context, scope, id string) (bool, error) {
	if strings.TrimSpace(scope) == "" || strings.TrimSpace(id) == "" {
		return false, errors.New("memory scope and id are required")
	}
	return s.deleteMemoryVersion(ctx, scope, id, "")
}

// Save only keyed digests. The edit and its replay guard must commit together.
func (s *MemoryGroupStore) guardMemory(ctx context.Context, tx *sql.Tx, scope, id, expected string) (bool, error) {
	var updated string
	digest := s.digest("scope", scope)
	err := tx.QueryRowContext(ctx, `SELECT updated_at FROM agent_memories WHERE scope_digest=? AND id=?`, digest, id).Scan(&updated)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if expected != "" && updated != expected {
		return false, &coreAPIError{status: 409, code: "memory_changed", message: "记忆已被其他设备更改，请刷新后核对。"}
	}
	_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO memory_revocations(scope,content,event,fact,revoked)
    SELECT scope_digest,content_digest,source_event_digest,fact_key_digest,? FROM agent_memories WHERE scope_digest=? AND id=?`, formatStoreTime(s.now()), digest, id)
	return true, err
}
func (s *MemoryGroupStore) deleteMemoryVersion(ctx context.Context, scope, id, expected string) (bool, error) {
	tx, err := s.runtime.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if ok, err := s.guardMemory(ctx, tx, scope, id, expected); !ok || err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM agent_memories WHERE id=? AND scope_digest=?`, id, s.digest("scope", scope)); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *MemoryGroupStore) ListPersonaMemories(
	ctx context.Context,
	personaID, scopeKind string,
	limit, offset int,
) ([]RecalledMemory, int, error) {
	personaID = strings.TrimSpace(personaID)
	scopeKind = strings.TrimSpace(scopeKind)
	if personaID == "" {
		return nil, 0, errors.New("persona is required")
	}
	if scopeKind != "" && scopeKind != "user" && scopeKind != "group" {
		return nil, 0, errors.New("scope kind is invalid")
	}
	limit = normalizeStoreLimit(limit)
	if offset < 0 {
		offset = 0
	}
	where := "persona_id = ? AND (expires_at IS NULL OR expires_at > ?)"
	args := []any{personaID, formatStoreTime(s.now().UTC())}
	if scopeKind != "" {
		where += " AND scope_kind = ?"
		args = append(args, scopeKind)
	}
	var total int
	if err := s.runtime.db.QueryRowContext(ctx, "SELECT count(*) FROM agent_memories WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.runtime.db.QueryContext(ctx, `
		SELECT id, content_cipher, source, kind, confidence, importance, access_count,
			last_accessed_at, expires_at, created_at, updated_at,
			persona_id, scope_kind, scope_ref_cipher
		FROM agent_memories WHERE `+where+`
		ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?
	`, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]RecalledMemory, 0, limit)
	for rows.Next() {
		memory, scanErr := s.scanManagedMemory(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		items = append(items, memory)
	}
	return items, total, rows.Err()
}

func (s *MemoryGroupStore) UpdateMemory(
	ctx context.Context,
	scope, id, content string,
	metadata MemoryMetadata,
) (RecalledMemory, bool, error) {
	return s.updateMemoryVersion(ctx, scope, id, content, metadata, "")
}
func (s *MemoryGroupStore) updateMemoryVersion(ctx context.Context, scope, id, content string, metadata MemoryMetadata, expected string) (RecalledMemory, bool, error) {
	scope = strings.TrimSpace(scope)
	id = strings.TrimSpace(id)
	content = strings.TrimSpace(content)
	if scope == "" || id == "" || content == "" {
		return RecalledMemory{}, false, errors.New("memory scope, id and content are required")
	}
	metadata = normalizeMemoryMetadata(metadata)
	scopeDigest := s.digest("scope", scope)
	contentDigest := s.digestBytes("memory", scopeDigest, []byte(content))
	ciphertext, err := s.runtime.encrypt([]byte(content))
	if err != nil {
		return RecalledMemory{}, false, err
	}
	now := s.now().UTC()
	tx, err := s.runtime.db.BeginTx(ctx, nil)
	if err != nil {
		return RecalledMemory{}, false, err
	}
	defer tx.Rollback()
	if metadata.Source != "auto_event" {
		if ok, err := s.guardMemory(ctx, tx, scope, id, expected); !ok || err != nil {
			return RecalledMemory{}, false, err
		}
	}
	result, err := tx.ExecContext(ctx, `
        UPDATE agent_memories SET content_cipher = ?, content_digest = ?, source = ?, kind = ?,
			confidence = ?, importance = ?, expires_at = ?, updated_at = ?,
			fact_key_digest = NULL, source_event_digest = NULL, observed_at = NULL
		WHERE id = ? AND scope_digest = ?
	`, ciphertext, contentDigest, metadata.Source, metadata.Kind, metadata.Confidence,
		metadata.Importance, formatOptionalStoreTime(metadata.ExpiresAt), formatStoreTime(now), id, scopeDigest)
	if err != nil {
		return RecalledMemory{}, false, err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return RecalledMemory{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return RecalledMemory{}, false, err
	}
	personaID, scopeKind, scopeReference := parsePersonaMemoryScope(scope)
	return RecalledMemory{
		ID: id, PersonaID: personaID, ScopeKind: scopeKind, ScopeReference: scopeReference,
		UntrustedContent: content, Source: metadata.Source, Kind: metadata.Kind,
		Confidence: metadata.Confidence, Importance: metadata.Importance,
		ExpiresAt: metadata.ExpiresAt, UpdatedAt: now,
	}, true, nil
}
