// Nisoo Core — Author: ohlao

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	coreBlockOwnerPortrait = "owner_portrait"
	coreBlockRecentArc     = "recent_arc"
	coreBlockSharedBonds   = "shared_bonds"
	maxCoreBlockRunes      = 300
	minMemorySalience      = 0.15
)

var orderedCoreBlockKeys = []string{
	coreBlockOwnerPortrait,
	coreBlockRecentArc,
	coreBlockSharedBonds,
}

type companionCoreBlock struct {
	PersonaID string `json:"personaId"`
	BlockKey  string `json:"blockKey"`
	Label     string `json:"label"`
	Content   string `json:"content"`
	Version   int    `json:"version"`
	UpdatedAt string `json:"updatedAt"`
}

type companionReflectionLog struct {
	ID           string               `json:"id"`
	PersonaID    string               `json:"personaId"`
	RunDate      string               `json:"runDate"`
	Summary      string               `json:"summary"`
	BeforeBlocks []companionCoreBlock `json:"beforeBlocks"`
	AfterBlocks  []companionCoreBlock `json:"afterBlocks"`
	Status       string               `json:"status"`
	CreatedAt    string               `json:"createdAt"`
}

type sleepReflectionReport struct {
	PersonaID         string                  `json:"personaId"`
	RunDate           string                  `json:"runDate"`
	Skipped           bool                    `json:"skipped"`
	Reason            string                  `json:"reason,omitempty"`
	ExtractedPromises []string                `json:"extractedPromises,omitempty"`
	Log               *companionReflectionLog `json:"log,omitempty"`
	Blocks            []companionCoreBlock    `json:"blocks"`
}

var promiseKeywords = []string{
	"明天要", "明天得", "明天去", "记得提醒我", "别忘了", "提醒我", "周五前", "周六前", "周日前", "下周前", "今晚得", "待办", "打算去",
}

// extractPromiseRemindersFromLines extracts up to 2 deduplicated lightweight promise items
// from recent owner messages without fabricating dates or sensitive secrets.
func extractPromiseRemindersFromLines(lines []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		matched := false
		for _, kw := range promiseKeywords {
			if strings.Contains(line, kw) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		clean := truncateRunes(line, 60)
		if _, exists := seen[clean]; exists {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
		if len(out) >= 2 {
			break
		}
	}
	return out
}

func (s *coreConfigStore) recordExtractedPromiseReminders(personaID string, promises []string, now time.Time) {
	if s == nil || s.db == nil || len(promises) == 0 {
		return
	}
	local := now.In(shanghaiLocation)
	tomorrow := time.Date(local.Year(), local.Month(), local.Day()+1, 9, 30, 0, 0, shanghaiLocation).UTC().Format(time.RFC3339Nano)
	for _, p := range promises {
		var exists int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM companion_reminders WHERE status = 'pending' AND message = ?`, p).Scan(&exists)
		if exists > 0 {
			continue
		}
		_, _ = s.createCompanionReminder(companionReminderRecord{
			PersonaID:    strings.TrimSpace(personaID),
			Title:        "夜间回顾待办提醒",
			Message:      p,
			TriggerAt:    tomorrow,
			QuietRespect: true,
		})
	}
}

func normalizeCoreBlockKey(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case coreBlockOwnerPortrait:
		return coreBlockOwnerPortrait, true
	case coreBlockRecentArc:
		return coreBlockRecentArc, true
	case coreBlockSharedBonds:
		return coreBlockSharedBonds, true
	default:
		return "", false
	}
}

func coreBlockDisplayLabel(key string) string {
	switch key {
	case coreBlockOwnerPortrait:
		return "主人侧写"
	case coreBlockRecentArc:
		return "近期近况"
	case coreBlockSharedBonds:
		return "共同默契"
	default:
		return key
	}
}

func effectiveMemorySalience(item relationshipMemoryRecord, now time.Time) float64 {
	if item.Pinned || strings.EqualFold(strings.TrimSpace(item.Category), "milestone") {
		return 1.0
	}
	combined := strings.ToLower(item.Title + " " + item.Content)
	for _, kw := range []string{"纪念日", "生日", "忌口", "过敏", "雷区", "不能吃", "不喝"} {
		if strings.Contains(combined, kw) {
			return 1.0
		}
	}
	refRaw := strings.TrimSpace(item.LastRecalledAt)
	if refRaw == "" {
		refRaw = strings.TrimSpace(item.UpdatedAt)
	}
	if refRaw == "" {
		refRaw = strings.TrimSpace(item.CreatedAt)
	}
	if refRaw == "" {
		return 1.0
	}
	refTime, err := parseStoreTime(refRaw)
	if err != nil {
		return 1.0
	}
	days := now.Sub(refTime).Hours() / 24.0
	if days <= 0 {
		return 1.0
	}
	score := math.Exp(-days / 21.0)
	if score < minMemorySalience {
		score = minMemorySalience
	}
	if score > 1.0 {
		score = 1.0
	}
	return math.Round(score*100) / 100
}

func (s *coreConfigStore) listCoreMemoryBlocks(personaID string) ([]companionCoreBlock, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	pid := strings.TrimSpace(personaID)
	rows, err := s.db.Query(`
		SELECT persona_id, block_key, content, content_cipher, version, updated_at
		FROM companion_core_blocks
		WHERE persona_id = ?
	`, pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byKey := map[string]companionCoreBlock{}
	for rows.Next() {
		var blk companionCoreBlock
		var rawContent string
		var cipherBytes []byte
		if rows.Scan(&blk.PersonaID, &blk.BlockKey, &rawContent, &cipherBytes, &blk.Version, &blk.UpdatedAt) == nil {
			blk.Content = s.openRelationshipText(rawContent, cipherBytes)
			blk.Label = coreBlockDisplayLabel(blk.BlockKey)
			byKey[blk.BlockKey] = blk
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]companionCoreBlock, 0, len(orderedCoreBlockKeys))
	for _, key := range orderedCoreBlockKeys {
		if blk, ok := byKey[key]; ok {
			out = append(out, blk)
		} else {
			out = append(out, companionCoreBlock{
				PersonaID: pid,
				BlockKey:  key,
				Label:     coreBlockDisplayLabel(key),
				Content:   "",
				Version:   0,
			})
		}
	}
	return out, nil
}

func (s *coreConfigStore) listAllCoreMemoryBlocks() ([]companionCoreBlock, error) {
	if s == nil || s.db == nil {
		return []companionCoreBlock{}, nil
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`
		SELECT persona_id, block_key, content, content_cipher, version, updated_at
		FROM companion_core_blocks
		ORDER BY persona_id, block_key
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []companionCoreBlock{}
	for rows.Next() {
		var blk companionCoreBlock
		var rawContent string
		var cipherBytes []byte
		if rows.Scan(&blk.PersonaID, &blk.BlockKey, &rawContent, &cipherBytes, &blk.Version, &blk.UpdatedAt) == nil {
			blk.Content = s.openRelationshipText(rawContent, cipherBytes)
			blk.Label = coreBlockDisplayLabel(blk.BlockKey)
			out = append(out, blk)
		}
	}
	return out, rows.Err()
}

func (s *coreConfigStore) upsertCoreMemoryBlock(personaID, blockKey, content string) (companionCoreBlock, error) {
	if s == nil || s.db == nil {
		return companionCoreBlock{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return companionCoreBlock{}, err
	}
	normKey, ok := normalizeCoreBlockKey(blockKey)
	if !ok {
		return companionCoreBlock{}, coreInvalid("invalid core block key")
	}
	pid := strings.TrimSpace(personaID)
	trimmed := truncateRunes(strings.TrimSpace(content), maxCoreBlockRunes)
	stored, cipherBytes, err := s.sealRelationshipText(trimmed)
	if err != nil {
		return companionCoreBlock{}, err
	}
	now := companionNowISO()
	var prevVersion int
	_ = s.db.QueryRow(`SELECT version FROM companion_core_blocks WHERE persona_id = ? AND block_key = ?`, pid, normKey).Scan(&prevVersion)
	nextVersion := prevVersion + 1

	_, err = s.db.Exec(`
		INSERT INTO companion_core_blocks (persona_id, block_key, content, content_cipher, version, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(persona_id, block_key) DO UPDATE SET
			content = excluded.content,
			content_cipher = excluded.content_cipher,
			version = excluded.version,
			updated_at = excluded.updated_at
	`, pid, normKey, stored, cipherBytes, nextVersion, now)
	if err != nil {
		return companionCoreBlock{}, err
	}
	return companionCoreBlock{
		PersonaID: pid,
		BlockKey:  normKey,
		Label:     coreBlockDisplayLabel(normKey),
		Content:   trimmed,
		Version:   nextVersion,
		UpdatedAt: now,
	}, nil
}

func (s *coreConfigStore) compileCoreMemoryPromptSection(personaID string) string {
	if s == nil || s.db == nil {
		return ""
	}
	blocks, err := s.listCoreMemoryBlocks(personaID)
	if err != nil || len(blocks) == 0 {
		return ""
	}
	var lines []string
	for _, blk := range blocks {
		if strings.TrimSpace(blk.Content) == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("- %s：%s", blk.Label, strings.TrimSpace(blk.Content)))
	}
	if len(lines) == 0 {
		return ""
	}
	return "核心陪伴侧写（稳定印象，自然融入心中，勿直述术语）：\n" + strings.Join(lines, "\n")
}

func mergeCoreBlockFragments(existing string, additions []string) string {
	var parts []string
	seen := map[string]struct{}{}
	appendPiece := func(raw string) {
		p := strings.TrimSpace(raw)
		if p == "" {
			return
		}
		if _, dup := seen[p]; dup {
			return
		}
		seen[p] = struct{}{}
		parts = append(parts, p)
	}
	for _, seg := range strings.Split(existing, "；") {
		appendPiece(seg)
	}
	for _, add := range additions {
		appendPiece(add)
	}
	merged := strings.Join(parts, "；")
	return truncateRunes(merged, maxCoreBlockRunes)
}

func beijingDateForReflection(now time.Time) string {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	return now.In(loc).Format("2006-01-02")
}

func (s *coreConfigStore) runSleepReflection(
	ctx context.Context,
	personaID, runDate string,
	force, dryRun bool,
) (sleepReflectionReport, error) {
	if s == nil || s.db == nil {
		return sleepReflectionReport{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return sleepReflectionReport{}, err
	}
	pid := strings.TrimSpace(personaID)
	if strings.TrimSpace(runDate) == "" {
		runDate = beijingDateForReflection(time.Now().UTC())
	} else {
		runDate = strings.TrimSpace(runDate)
	}

	blocks, err := s.listCoreMemoryBlocks(pid)
	if err != nil {
		return sleepReflectionReport{}, err
	}
	report := sleepReflectionReport{
		PersonaID: pid,
		RunDate:   runDate,
		Blocks:    blocks,
	}

	if !force {
		var existingStatus string
		qErr := s.db.QueryRowContext(ctx, `
			SELECT status FROM companion_reflection_logs
			WHERE persona_id = ? AND run_date = ?
		`, pid, runDate).Scan(&existingStatus)
		if qErr == nil && existingStatus == "completed" {
			report.Skipped = true
			report.Reason = "already_reflected_today"
			return report, nil
		}
	}

	memories, err := s.listRelationshipMemoriesWithOptions(pid, "", false, 120)
	if err != nil {
		return sleepReflectionReport{}, err
	}
	cutoff24h := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339Nano)
	var recentUserLines []string
	msgRows, msgErr := s.db.QueryContext(ctx, `
		SELECT m.content
		FROM companion_messages m
		JOIN companion_sessions s ON s.id = m.session_id
		WHERE s.persona_id = ? AND m.role = 'user' AND m.created_at >= ?
		ORDER BY m.created_at DESC
		LIMIT 12
	`, pid, cutoff24h)
	if msgErr == nil {
		defer msgRows.Close()
		for msgRows.Next() {
			var txt string
			if msgRows.Scan(&txt) == nil {
				if clean := truncateRunes(strings.TrimSpace(txt), 64); clean != "" {
					recentUserLines = append(recentUserLines, clean)
				}
			}
		}
	}

	if len(memories) == 0 && len(recentUserLines) == 0 {
		report.Skipped = true
		report.Reason = "no_new_activity"
		return report, nil
	}

	var portraitAdds, recentAdds, bondAdds []string
	for _, mem := range memories {
		sal := effectiveMemorySalience(mem, time.Now().UTC())
		if sal < 0.35 && !mem.Pinned {
			continue
		}
		snippet := strings.TrimSpace(mem.Title)
		if strings.TrimSpace(mem.Content) != "" && mem.Content != mem.Title {
			snippet += "：" + truncateRunes(strings.TrimSpace(mem.Content), 48)
		}
		switch mem.Category {
		case "nickname", "preference", "routine":
			portraitAdds = append(portraitAdds, snippet)
		case "milestone":
			bondAdds = append(bondAdds, snippet)
		default:
			recentAdds = append(recentAdds, snippet)
		}
	}
	if len(recentUserLines) > 0 {
		recentAdds = append(recentAdds, "近聊重点："+recentUserLines[0])
	}

	if len(portraitAdds) == 0 && len(recentAdds) == 0 && len(bondAdds) == 0 {
		report.Skipped = true
		report.Reason = "no_salient_updates"
		return report, nil
	}

	beforeBlocks := append([]companionCoreBlock(nil), blocks...)
	afterMap := map[string]string{}
	for _, blk := range beforeBlocks {
		afterMap[blk.BlockKey] = blk.Content
	}
	afterMap[coreBlockOwnerPortrait] = mergeCoreBlockFragments(afterMap[coreBlockOwnerPortrait], portraitAdds)
	afterMap[coreBlockRecentArc] = mergeCoreBlockFragments(afterMap[coreBlockRecentArc], recentAdds)
	afterMap[coreBlockSharedBonds] = mergeCoreBlockFragments(afterMap[coreBlockSharedBonds], bondAdds)

	promises := extractPromiseRemindersFromLines(recentUserLines)
	report.ExtractedPromises = promises

	summary := fmt.Sprintf("睡眠反思提炼：整理 %d 条有效关系记忆、%d 条近聊片段", len(memories), len(recentUserLines))
	if dryRun {
		previewAfter := make([]companionCoreBlock, 0, len(orderedCoreBlockKeys))
		for _, k := range orderedCoreBlockKeys {
			previewAfter = append(previewAfter, companionCoreBlock{
				PersonaID: pid, BlockKey: k, Label: coreBlockDisplayLabel(k), Content: afterMap[k],
			})
		}
		report.Blocks = previewAfter
		report.Reason = "dry_run"
		return report, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return sleepReflectionReport{}, err
	}
	defer tx.Rollback()

	now := companionNowISO()
	afterBlocks := make([]companionCoreBlock, 0, len(orderedCoreBlockKeys))
	for i, key := range orderedCoreBlockKeys {
		content := afterMap[key]
		stored, cipherBytes, sealErr := s.sealRelationshipText(content)
		if sealErr != nil {
			return sleepReflectionReport{}, sealErr
		}
		nextVer := beforeBlocks[i].Version + 1
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO companion_core_blocks (persona_id, block_key, content, content_cipher, version, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(persona_id, block_key) DO UPDATE SET
				content = excluded.content,
				content_cipher = excluded.content_cipher,
				version = excluded.version,
				updated_at = excluded.updated_at
		`, pid, key, stored, cipherBytes, nextVer, now); err != nil {
			return sleepReflectionReport{}, err
		}
		afterBlocks = append(afterBlocks, companionCoreBlock{
			PersonaID: pid, BlockKey: key, Label: coreBlockDisplayLabel(key),
			Content: content, Version: nextVer, UpdatedAt: now,
		})
	}

	logID, err := randomID("refl")
	if err != nil {
		return sleepReflectionReport{}, err
	}
	beforeJSON, _ := json.Marshal(beforeBlocks)
	afterJSON, _ := json.Marshal(afterBlocks)
	beforeStored, beforeCipher, sealErr := s.sealRelationshipText(string(beforeJSON))
	if sealErr != nil {
		return sleepReflectionReport{}, sealErr
	}
	afterStored, afterCipher, sealErr := s.sealRelationshipText(string(afterJSON))
	if sealErr != nil {
		return sleepReflectionReport{}, sealErr
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO companion_reflection_logs (id, persona_id, run_date, summary, before_json, after_json, before_cipher, after_cipher, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'completed', ?)
		ON CONFLICT(persona_id, run_date) DO UPDATE SET
			id = excluded.id,
			summary = excluded.summary,
			before_json = excluded.before_json,
			after_json = excluded.after_json,
			before_cipher = excluded.before_cipher,
			after_cipher = excluded.after_cipher,
			status = 'completed',
			created_at = excluded.created_at
	`, logID, pid, runDate, summary, beforeStored, afterStored, beforeCipher, afterCipher, now); err != nil {
		return sleepReflectionReport{}, err
	}
	if err := tx.Commit(); err != nil {
		return sleepReflectionReport{}, err
	}
	s.recordExtractedPromiseReminders(pid, promises, time.Now().UTC())

	logEntry := &companionReflectionLog{
		ID: logID, PersonaID: pid, RunDate: runDate, Summary: summary,
		BeforeBlocks: beforeBlocks, AfterBlocks: afterBlocks,
		Status: "completed", CreatedAt: now,
	}
	report.Log = logEntry
	report.Blocks = afterBlocks
	return report, nil
}

func (s *coreConfigStore) listSleepReflectionLogs(personaID string, limit int) ([]companionReflectionLog, error) {
	if s == nil || s.db == nil {
		return []companionReflectionLog{}, nil
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	pid := strings.TrimSpace(personaID)
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT id, persona_id, run_date, summary, before_json, after_json, before_cipher, after_cipher, status, created_at
		FROM companion_reflection_logs
		WHERE persona_id = ?
		ORDER BY run_date DESC, created_at DESC
		LIMIT ?
	`, pid, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []companionReflectionLog{}
	for rows.Next() {
		var entry companionReflectionLog
		var beforeRaw, afterRaw string
		var beforeCipher, afterCipher []byte
		if rows.Scan(&entry.ID, &entry.PersonaID, &entry.RunDate, &entry.Summary, &beforeRaw, &afterRaw, &beforeCipher, &afterCipher, &entry.Status, &entry.CreatedAt) == nil {
			beforePlain := s.openRelationshipText(beforeRaw, beforeCipher)
			afterPlain := s.openRelationshipText(afterRaw, afterCipher)
			_ = json.Unmarshal([]byte(beforePlain), &entry.BeforeBlocks)
			_ = json.Unmarshal([]byte(afterPlain), &entry.AfterBlocks)
			out = append(out, entry)
		}
	}
	return out, rows.Err()
}

func (s *coreConfigStore) rollbackSleepReflection(logID string) (companionReflectionLog, error) {
	if s == nil || s.db == nil {
		return companionReflectionLog{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return companionReflectionLog{}, err
	}
	var entry companionReflectionLog
	var beforeRaw, afterRaw string
	var beforeCipher, afterCipher []byte
	err := s.readOrPrimaryDB().QueryRow(`
		SELECT id, persona_id, run_date, summary, before_json, after_json, before_cipher, after_cipher, status, created_at
		FROM companion_reflection_logs WHERE id = ?
	`, strings.TrimSpace(logID)).Scan(&entry.ID, &entry.PersonaID, &entry.RunDate, &entry.Summary, &beforeRaw, &afterRaw, &beforeCipher, &afterCipher, &entry.Status, &entry.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return companionReflectionLog{}, mgmtNotFound("reflection log")
	}
	if err != nil {
		return companionReflectionLog{}, err
	}
	_ = json.Unmarshal([]byte(s.openRelationshipText(beforeRaw, beforeCipher)), &entry.BeforeBlocks)
	_ = json.Unmarshal([]byte(s.openRelationshipText(afterRaw, afterCipher)), &entry.AfterBlocks)

	tx, err := s.db.Begin()
	if err != nil {
		return companionReflectionLog{}, err
	}
	defer tx.Rollback()

	now := companionNowISO()
	for _, blk := range entry.BeforeBlocks {
		normKey, ok := normalizeCoreBlockKey(blk.BlockKey)
		if !ok {
			continue
		}
		stored, cipherBytes, sealErr := s.sealRelationshipText(truncateRunes(strings.TrimSpace(blk.Content), maxCoreBlockRunes))
		if sealErr != nil {
			return companionReflectionLog{}, sealErr
		}
		if _, err := tx.Exec(`
			INSERT INTO companion_core_blocks (persona_id, block_key, content, content_cipher, version, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(persona_id, block_key) DO UPDATE SET
				content = excluded.content,
				content_cipher = excluded.content_cipher,
				version = excluded.version,
				updated_at = excluded.updated_at
		`, entry.PersonaID, normKey, stored, cipherBytes, blk.Version, now); err != nil {
			return companionReflectionLog{}, err
		}
	}
	if _, err := tx.Exec(`UPDATE companion_reflection_logs SET status = 'rolled_back' WHERE id = ?`, entry.ID); err != nil {
		return companionReflectionLog{}, err
	}
	if err := tx.Commit(); err != nil {
		return companionReflectionLog{}, err
	}
	entry.Status = "rolled_back"
	return entry, nil
}

func sortRelationshipMemoriesBySalience(items []relationshipMemoryRecord, now time.Time) {
	for i := range items {
		items[i].SalienceScore = effectiveMemorySalience(items[i], now)
	}
	sort.SliceStable(items, func(i, j int) bool {
		hi := items[i].ValidUntil == ""
		hj := items[j].ValidUntil == ""
		if hi != hj {
			return hi
		}
		if items[i].Pinned != items[j].Pinned {
			return items[i].Pinned
		}
		si := math.Round(float64(items[i].Importance) * items[i].SalienceScore * 20)
		sj := math.Round(float64(items[j].Importance) * items[j].SalienceScore * 20)
		if si != sj {
			return si > sj
		}
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
}

func (a *AgentRuntime) handleRelationshipCoreBlocksAPI(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil {
		return errors.New("configuration store is unavailable")
	}
	if path == "/api/v1/relationship/core-blocks" {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
		blocks, err := a.configStore.listCoreMemoryBlocks(pid)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"items": blocks, "personaId": pid})
		return nil
	}
	key, err := mgmtPathID(path, "/api/v1/relationship/core-blocks/")
	if err != nil {
		return err
	}
	if r.Method != http.MethodPut {
		return mgmtMethodNotAllowed()
	}
	var input struct {
		PersonaID string `json:"personaId"`
		Content   string `json:"content"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("personaId", "content"), "core memory block", &input); err != nil {
		return err
	}
	saved, err := a.configStore.upsertCoreMemoryBlock(input.PersonaID, key, input.Content)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, saved)
	return nil
}

func (a *AgentRuntime) handleRelationshipReflectionsAPI(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil {
		return errors.New("configuration store is unavailable")
	}
	switch {
	case path == "/api/v1/relationship/reflections":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
		items, err := a.configStore.listSleepReflectionLogs(pid, 30)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "personaId": pid})
		return nil

	case path == "/api/v1/relationship/reflections/run":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var input struct {
			PersonaID string `json:"personaId"`
			RunDate   string `json:"runDate"`
			Force     bool   `json:"force"`
			DryRun    bool   `json:"dryRun"`
		}
		if r.Body != nil && r.ContentLength != 0 {
			if _, err := decodeCoreObject(r, coreFieldSet("personaId", "runDate", "force", "dryRun"), "sleep reflection run", &input); err != nil && !errors.Is(err, io.EOF) {
				var apiErr *coreAPIError
				if !errors.As(err, &apiErr) || !strings.Contains(strings.ToLower(apiErr.message), "empty") {
					return err
				}
			}
		}
		report, err := a.configStore.runSleepReflection(r.Context(), input.PersonaID, input.RunDate, input.Force, input.DryRun)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, report)
		return nil

	case strings.HasPrefix(path, "/api/v1/relationship/reflections/") && strings.HasSuffix(path, "/rollback"):
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		rawID := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/relationship/reflections/"), "/rollback")
		rawID = strings.TrimSpace(rawID)
		if rawID == "" || strings.Contains(rawID, "/") {
			return mgmtNotFound("reflection log")
		}
		entry, err := a.configStore.rollbackSleepReflection(rawID)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, entry)
		return nil

	default:
		return mgmtNotFound("route")
	}
}
