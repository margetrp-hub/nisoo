// Nisoo Core — Author: ohlao

package main

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
)

const (
	maxGroupSlangPerGroup    = 60
	maxGroupSlangPromptRunes = 180
)

type groupSlangEntry struct {
	ID        string `json:"id"`
	GroupRef  string `json:"groupRef"`
	Term      string `json:"term"`
	Meaning   string `json:"meaning"`
	Example   string `json:"example"`
	HitCount  int    `json:"hitCount"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

var explicitGroupSlangPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:记住|记一下)?(?:群梗|黑话)[:：]\s*([^\s=＝:：]{1,24})\s*(?:就是|意思是|指的是|=|＝|:|：)\s*(.{2,80})`),
	regexp.MustCompile(`(?i)以后(?:群里)?叫\s*([^\s=＝:：]{1,20})\s*(?:就是|意思是|指的是)\s*(.{2,80})`),
	regexp.MustCompile(`(?i)([^\s=＝:：]{2,20})\s*(?:这个梗|这词)(?:的意思是|就是|是指)\s*(.{2,80})`),
}

func (s *coreConfigStore) listGroupSlang(groupRef string, limit int) ([]groupSlangEntry, error) {
	if s == nil || s.db == nil {
		return []groupSlangEntry{}, nil
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	query := `SELECT id, group_ref, term, meaning, example, hit_count, status, created_at, updated_at
		FROM group_slang_lexicon WHERE 1=1`
	var args []any
	if ref := strings.TrimSpace(groupRef); ref != "" {
		query += ` AND group_ref = ?`
		args = append(args, ref)
	}
	query += ` ORDER BY hit_count DESC, updated_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.readOrPrimaryDB().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []groupSlangEntry{}
	for rows.Next() {
		var entry groupSlangEntry
		if rows.Scan(&entry.ID, &entry.GroupRef, &entry.Term, &entry.Meaning, &entry.Example,
			&entry.HitCount, &entry.Status, &entry.CreatedAt, &entry.UpdatedAt) == nil {
			items = append(items, entry)
		}
	}
	return items, rows.Err()
}

func (s *coreConfigStore) upsertGroupSlang(input groupSlangEntry) (groupSlangEntry, error) {
	if s == nil || s.db == nil {
		return groupSlangEntry{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return groupSlangEntry{}, err
	}
	groupRef := strings.TrimSpace(input.GroupRef)
	if groupRef == "" {
		return groupSlangEntry{}, coreInvalid("groupRef is required")
	}
	term := truncateRunes(strings.TrimSpace(input.Term), 32)
	meaning := truncateRunes(strings.TrimSpace(input.Meaning), 120)
	if term == "" || meaning == "" {
		return groupSlangEntry{}, coreInvalid("term and meaning are required")
	}
	example := truncateRunes(strings.TrimSpace(input.Example), 120)
	status := strings.ToLower(strings.TrimSpace(input.Status))
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "muted" {
		return groupSlangEntry{}, coreInvalid("invalid slang status")
	}
	now := companionNowISO()
	id := strings.TrimSpace(input.ID)
	hitCount := input.HitCount
	if hitCount < 1 {
		hitCount = 1
	}

	tx, err := s.db.Begin()
	if err != nil {
		return groupSlangEntry{}, err
	}
	defer tx.Rollback()

	createdAt := firstNonEmpty(strings.TrimSpace(input.CreatedAt), now)
	updatedExistingByID := false
	if id != "" {
		res, updateErr := tx.Exec(`
			UPDATE group_slang_lexicon
			SET group_ref = ?, term = ?, meaning = ?, example = ?, hit_count = ?, status = ?, updated_at = ?
			WHERE id = ?
		`, groupRef, term, meaning, example, hitCount, status, now, id)
		if updateErr == nil {
			if affected, _ := res.RowsAffected(); affected > 0 {
				updatedExistingByID = true
				_ = tx.QueryRow(`SELECT created_at FROM group_slang_lexicon WHERE id = ?`, id).Scan(&createdAt)
			}
		}
	}
	if !updatedExistingByID {
		if id == "" {
			gen, genErr := randomID("slang")
			if genErr != nil {
				return groupSlangEntry{}, genErr
			}
			id = gen
		}
		if err = tx.QueryRow(`
			INSERT INTO group_slang_lexicon (id, group_ref, term, meaning, example, hit_count, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(group_ref, term) DO UPDATE SET
				meaning = excluded.meaning,
				example = excluded.example,
				hit_count = CASE
					WHEN excluded.hit_count <= 1 THEN group_slang_lexicon.hit_count + 1
					ELSE excluded.hit_count
				END,
				status = excluded.status,
				updated_at = excluded.updated_at
			RETURNING id, hit_count, created_at
		`, id, groupRef, term, meaning, example, hitCount, status, createdAt, now).Scan(&id, &hitCount, &createdAt); err != nil {
			return groupSlangEntry{}, err
		}
	}
	// Enforce hard per-group cap (60) by evicting lowest-hit / oldest entries.
	if _, err = tx.Exec(`
		DELETE FROM group_slang_lexicon
		WHERE group_ref = ? AND id NOT IN (
			SELECT id FROM group_slang_lexicon
			WHERE group_ref = ?
			ORDER BY CASE WHEN status = 'active' THEN 0 ELSE 1 END ASC, hit_count DESC, updated_at DESC
			LIMIT ?
		)
	`, groupRef, groupRef, maxGroupSlangPerGroup); err != nil {
		return groupSlangEntry{}, err
	}
	if err = tx.Commit(); err != nil {
		return groupSlangEntry{}, err
	}

	return groupSlangEntry{
		ID: id, GroupRef: groupRef, Term: term, Meaning: meaning, Example: example,
		HitCount: hitCount, Status: status, CreatedAt: createdAt, UpdatedAt: now,
	}, nil
}

func (s *coreConfigStore) deleteGroupSlang(id string) error {
	if s == nil || s.db == nil {
		return errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM group_slang_lexicon WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return mgmtNotFound("group slang")
	}
	return nil
}

func extractExplicitGroupSlang(message string) (term, meaning string, ok bool) {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" || len([]rune(trimmed)) > 180 {
		return "", "", false
	}
	for _, pattern := range explicitGroupSlangPatterns {
		matches := pattern.FindStringSubmatch(trimmed)
		if len(matches) == 3 {
			t := strings.Trim(strings.TrimSpace(matches[1]), "「」『』\"'“”` ")
			m := strings.Trim(strings.TrimSpace(matches[2]), "。.!！?？ ")
			if t != "" && m != "" && len([]rune(t)) >= 2 {
				return t, m, true
			}
		}
	}
	return "", "", false
}

func (s *coreConfigStore) detectAndCaptureGroupSlang(groupRef, message string) {
	if s == nil || s.db == nil || strings.TrimSpace(groupRef) == "" {
		return
	}
	if term, meaning, ok := extractExplicitGroupSlang(message); ok {
		_, _ = s.upsertGroupSlang(groupSlangEntry{
			GroupRef: groupRef,
			Term:     term,
			Meaning:  meaning,
			Example:  truncateRunes(strings.TrimSpace(message), 100),
			HitCount: 2,
			Status:   "active",
		})
	}
}

func (s *coreConfigStore) compileGroupSlangPromptSection(groupRef, message string) string {
	if s == nil || s.db == nil || strings.TrimSpace(groupRef) == "" {
		return ""
	}
	entries, err := s.listGroupSlang(groupRef, maxGroupSlangPerGroup)
	if err != nil || len(entries) == 0 {
		return ""
	}
	lowerMsg := strings.ToLower(strings.TrimSpace(message))
	var matched []groupSlangEntry
	var matchedIDs []string
	var popular []groupSlangEntry
	for _, entry := range entries {
		if entry.Status != "active" {
			continue
		}
		if lowerMsg != "" && strings.Contains(lowerMsg, strings.ToLower(entry.Term)) {
			matched = append(matched, entry)
			matchedIDs = append(matchedIDs, entry.ID)
		} else if entry.HitCount >= 2 {
			popular = append(popular, entry)
		}
	}
	if len(matchedIDs) > 0 {
		placeholders := strings.Repeat("?,", len(matchedIDs))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, 0, len(matchedIDs)+1)
		args = append(args, companionNowISO())
		for _, id := range matchedIDs {
			args = append(args, id)
		}
		_, _ = s.db.Exec(
			`UPDATE group_slang_lexicon SET hit_count = hit_count + 1, updated_at = ? WHERE id IN (`+placeholders+`)`,
			args...,
		)
	}
	chosen := append(matched, popular...)
	if len(chosen) == 0 {
		return ""
	}
	var parts []string
	totalRunes := 0
	for _, item := range chosen {
		piece := item.Term + "（" + item.Meaning + "）"
		pieceRunes := len([]rune(piece))
		if totalRunes > 0 && totalRunes+pieceRunes+1 > maxGroupSlangPromptRunes-28 {
			break
		}
		parts = append(parts, piece)
		totalRunes += pieceRunes + 1
		if len(parts) >= 4 {
			break
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return truncateRunes("群内常用梗参考（仅助于理解群友话茬，别硬刷）："+strings.Join(parts, "；"), maxGroupSlangPromptRunes)
}

func (a *AgentRuntime) handleGroupSlangAPI(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil {
		return errors.New("configuration store is unavailable")
	}
	if path == "/api/v1/group-slang" {
		switch r.Method {
		case http.MethodGet:
			items, err := a.configStore.listGroupSlang(r.URL.Query().Get("groupRef"), 100)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": items})
			return nil
		case http.MethodPost:
			var input groupSlangEntry
			if _, err := decodeCoreObject(r, coreFieldSet("id", "groupRef", "term", "meaning", "example", "hitCount", "status"), "group slang", &input); err != nil {
				return err
			}
			saved, err := a.configStore.upsertGroupSlang(input)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, saved)
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}
	if strings.HasPrefix(path, "/api/v1/group-slang/") {
		id, err := mgmtPathID(path, "/api/v1/group-slang/")
		if err != nil {
			return err
		}
		if r.Method != http.MethodDelete {
			return mgmtMethodNotAllowed()
		}
		if err := a.configStore.deleteGroupSlang(id); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
		return nil
	}
	return mgmtNotFound("route")
}
