package main

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	memoryQuotedEntityPattern  = regexp.MustCompile(`[“"《]([^”"》\n]{1,24})[”"》]`)
	memoryCuePhrasePattern     = regexp.MustCompile(`(?:喜欢|爱喝|爱吃|忌口|讨厌|不喝|不吃|叫我|习惯|纪念日|生日|住在|工作|宠物)[：:\s是]?([^\s，。！？、；,;,.]{1,18})`)
	relationshipCategoryNames  = map[string]string{
		"nickname":      "称呼关系",
		"preference":    "喜好忌口",
		"routine":       "作息习惯",
		"milestone":     "纪念大事",
		"recent":        "近期近况",
		"shared_moment": "温暖瞬间",
	}
)

func extractMemoryEntities(category, title, content string) []string {
	var out []string
	seen := map[string]struct{}{}
	push := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		trimmed = strings.Trim(trimmed, "：:，。！？、；;,.（）()[]【】\"'“”")
		if trimmed == "" {
			return
		}
		runes := []rune(trimmed)
		if len(runes) < 2 || len(runes) > 18 {
			return
		}
		key := strings.ToLower(trimmed)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}

	if titleClean := strings.TrimSpace(title); titleClean != "" {
		for _, part := range strings.FieldsFunc(titleClean, func(r rune) bool {
			return r == ' ' || r == '/' || r == '｜' || r == '|' || r == '：' || r == ':' || r == '·'
		}) {
			push(part)
			if len(out) >= 6 {
				return out
			}
		}
	}
	for _, match := range memoryQuotedEntityPattern.FindAllStringSubmatch(content, -1) {
		if len(match) > 1 {
			push(match[1])
			if len(out) >= 6 {
				return out
			}
		}
	}
	for _, match := range memoryCuePhrasePattern.FindAllStringSubmatch(content, -1) {
		if len(match) > 1 {
			push(match[1])
			if len(out) >= 6 {
				return out
			}
		}
	}
	if len(out) == 0 && category != "" {
		if label, ok := relationshipCategoryNames[normalizeRelationshipCategory(category)]; ok {
			push(label)
		}
	}
	return out
}

func (s *coreConfigStore) listRelationshipMemoriesWithOptions(
	personaID, category string,
	includeHistory bool,
	limit int,
) ([]relationshipMemoryRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	return s.listRelationshipMemoriesLimit(personaID, category, includeHistory, limit)
}

func (s *coreConfigStore) listRelationshipMemoriesForBackup(limit int) ([]relationshipMemoryRecord, error) {
	if limit <= 0 || limit > maxBackupMemories {
		limit = maxBackupMemories
	}
	return s.listRelationshipMemoriesLimit("", "", true, limit)
}

func (s *coreConfigStore) listRelationshipMemoriesLimit(
	personaID, category string,
	includeHistory bool,
	limit int,
) ([]relationshipMemoryRecord, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	var conds []string
	var args []any
	if pid := strings.TrimSpace(personaID); pid != "" {
		conds = append(conds, "(persona_id = ? OR persona_id = '')")
		args = append(args, pid)
	}
	if cat := strings.TrimSpace(category); cat != "" {
		conds = append(conds, "category = ?")
		args = append(args, normalizeRelationshipCategory(cat))
	}
	if !includeHistory {
		conds = append(conds, "COALESCE(valid_until, '') = ''")
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, limit)
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT id, persona_id, category, title, content, title_cipher, content_cipher, importance, pinned,
			COALESCE(valid_from, ''), COALESCE(valid_until, ''), COALESCE(superseded_by, ''),
			COALESCE(entities_json, '[]'), COALESCE(salience_score, 1.0), COALESCE(last_recalled_at, ''),
			created_at, updated_at
		FROM relationship_memories
		`+where+`
		ORDER BY CASE WHEN COALESCE(valid_until, '') = '' THEN 0 ELSE 1 END ASC,
			pinned DESC, importance DESC, updated_at DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []relationshipMemoryRecord{}
	for rows.Next() {
		var rec relationshipMemoryRecord
		var pinned int
		var entitiesRaw string
		var rawTitle, rawContent string
		var titleCipher, contentCipher []byte
		if err := rows.Scan(
			&rec.ID, &rec.PersonaID, &rec.Category, &rawTitle, &rawContent, &titleCipher, &contentCipher,
			&rec.Importance, &pinned, &rec.ValidFrom, &rec.ValidUntil, &rec.SupersededBy,
			&entitiesRaw, &rec.SalienceScore, &rec.LastRecalledAt, &rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		rec.Title = s.openRelationshipText(rawTitle, titleCipher)
		rec.Content = s.openRelationshipText(rawContent, contentCipher)
		rec.Pinned = pinned != 0
		if rec.ValidFrom == "" {
			rec.ValidFrom = rec.CreatedAt
		}
		_ = json.Unmarshal([]byte(entitiesRaw), &rec.Entities)
		if len(rec.Entities) == 0 {
			rec.Entities = extractMemoryEntities(rec.Category, rec.Title, rec.Content)
		}
		items = append(items, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sortRelationshipMemoriesBySalience(items, time.Now().UTC())
	return items, nil
}

type memoryGraphNode struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Label      string   `json:"label"`
	Category   string   `json:"category,omitempty"`
	Detail     string   `json:"detail,omitempty"`
	ValidFrom  string   `json:"validFrom,omitempty"`
	ValidUntil string   `json:"validUntil,omitempty"`
	Active     bool     `json:"active"`
	Weight     int      `json:"weight"`
	Entities   []string `json:"entities,omitempty"`
}

type memoryGraphEdge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Kind   string `json:"kind"`
	Active bool   `json:"active"`
}

func (s *coreConfigStore) buildRelationshipMemoryGraph(personaID string) (map[string]any, error) {
	items, err := s.listRelationshipMemoriesWithOptions(personaID, "", true, 100)
	if err != nil {
		return nil, err
	}
	centerLabel := "我与阿栖"
	if pid := strings.TrimSpace(personaID); pid != "" {
		var pName string
		if qErr := s.db.QueryRow(`SELECT name FROM personas WHERE id = ?`, pid).Scan(&pName); qErr == nil && strings.TrimSpace(pName) != "" {
			centerLabel = "我与" + strings.TrimSpace(pName)
		}
	}

	nodes := []memoryGraphNode{
		{
			ID:     "core:companion",
			Kind:   "core",
			Label:  centerLabel,
			Active: true,
			Weight: 6,
		},
	}
	edges := []memoryGraphEdge{}
	seenNode := map[string]bool{"core:companion": true}
	seenEdge := map[string]bool{}
	categoryCounts := map[string]int{}
	activeCount := 0
	historyCount := 0
	entityCount := 0

	addEdge := func(from, to, kind string, active bool) {
		key := from + "->" + to + ":" + kind
		if seenEdge[key] {
			return
		}
		seenEdge[key] = true
		edges = append(edges, memoryGraphEdge{From: from, To: to, Kind: kind, Active: active})
	}

	for _, item := range items {
		isActive := strings.TrimSpace(item.ValidUntil) == ""
		if isActive {
			activeCount++
		} else {
			historyCount++
		}
		cat := normalizeRelationshipCategory(item.Category)
		categoryCounts[cat]++
		catID := "cat:" + cat
		if !seenNode[catID] {
			seenNode[catID] = true
			catLabel := relationshipCategoryNames[cat]
			if catLabel == "" {
				catLabel = cat
			}
			nodes = append(nodes, memoryGraphNode{
				ID:       catID,
				Kind:     "category",
				Label:    catLabel,
				Category: cat,
				Active:   true,
				Weight:   4,
			})
			addEdge("core:companion", catID, "has_category", true)
		}

		memNodeID := "mem:" + item.ID
		nodes = append(nodes, memoryGraphNode{
			ID:         memNodeID,
			Kind:       "memory",
			Label:      item.Title,
			Category:   cat,
			Detail:     item.Content,
			ValidFrom:  item.ValidFrom,
			ValidUntil: item.ValidUntil,
			Active:     isActive,
			Weight:     item.Importance,
			Entities:   item.Entities,
		})
		seenNode[memNodeID] = true
		addEdge(catID, memNodeID, "contains", isActive)

		if item.SupersededBy != "" {
			addEdge(memNodeID, "mem:"+item.SupersededBy, "superseded_by", false)
		}

		for _, entity := range item.Entities {
			norm := strings.ToLower(strings.TrimSpace(entity))
			if norm == "" || norm == strings.ToLower(strings.TrimSpace(item.Title)) {
				continue
			}
			entID := "ent:" + norm
			if !seenNode[entID] {
				seenNode[entID] = true
				entityCount++
				nodes = append(nodes, memoryGraphNode{
					ID:     entID,
					Kind:   "entity",
					Label:  entity,
					Active: isActive,
					Weight: 2,
				})
			}
			addEdge(memNodeID, entID, "mentions", isActive)
		}
	}

	return map[string]any{
		"personaId": strings.TrimSpace(personaID),
		"center": map[string]string{
			"id":    "core:companion",
			"label": centerLabel,
		},
		"nodes": nodes,
		"edges": edges,
		"stats": map[string]any{
			"activeCount":    activeCount,
			"historyCount":   historyCount,
			"entityCount":    entityCount,
			"categoryCounts": categoryCounts,
		},
	}, nil
}
