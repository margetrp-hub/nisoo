package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const sharedWorldbooksSeedMarkerKey = "shared_worldbooks_seeded_v1"

type sharedWorldbookRecord struct {
	ID          string                `json:"id"`
	Namespace   string                `json:"namespace"`
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Enabled     bool                  `json:"enabled"`
	Priority    int                   `json:"priority"`
	PersonaIDs  []string              `json:"personaIds"`
	EntryCount  int                   `json:"entryCount"`
	Entries     []nativeWorldbookEntry `json:"entries,omitempty"`
	CreatedAt   string                `json:"createdAt"`
	UpdatedAt   string                `json:"updatedAt"`
}

type sharedWorldbookPayload struct {
	ID          *string   `json:"id"`
	Name        *string   `json:"name"`
	Description *string   `json:"description"`
	Enabled     *bool     `json:"enabled"`
	Priority    *int      `json:"priority"`
	PersonaIDs  *[]string `json:"personaIds"`
}

type personaWorldbookLinksPayload struct {
	WorldbookIDs *[]string `json:"worldbookIds"`
}

var coreSharedWorldbookCreateFields = coreFieldSet("id", "name", "description", "enabled", "priority", "personaIds")
var coreSharedWorldbookUpdateFields = coreFieldSet("name", "description", "enabled", "priority", "personaIds")
var corePersonaWorldbookLinksFields = coreFieldSet("worldbookIds")

const sharedWorldbookEntryColumns = `
	e.id, e.book_id, e.keys_json, e.secondary_keys_json, e.comment, e.content,
	e.enabled, e.constant, e.selective, COALESCE(e.selective_logic, 'and_any'),
	e.priority, e.position, e.insertion_order, COALESCE(e.scan_depth, 0),
	e.token_budget, e.created_at, e.updated_at
`

func (s *coreConfigStore) listWorldbookLinkedPersonaIDs(bookID string) ([]string, error) {
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT persona_id FROM persona_worldbook_links
		WHERE worldbook_id = ?
		ORDER BY persona_id
	`, bookID)
	if err != nil {
		return []string{}, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var pid string
		if rows.Scan(&pid) == nil && strings.TrimSpace(pid) != "" {
			ids = append(ids, strings.TrimSpace(pid))
		}
	}
	return ids, rows.Err()
}

func (s *coreConfigStore) listPersonaLinkedWorldbookIDs(personaID string) ([]string, error) {
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT worldbook_id FROM persona_worldbook_links
		WHERE persona_id = ?
		ORDER BY worldbook_id
	`, strings.TrimSpace(personaID))
	if err != nil {
		return []string{}, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var wid string
		if rows.Scan(&wid) == nil && strings.TrimSpace(wid) != "" {
			ids = append(ids, strings.TrimSpace(wid))
		}
	}
	return ids, rows.Err()
}

func (s *coreConfigStore) listSharedWorldbookEntriesByBook(bookID string) ([]nativeWorldbookEntry, error) {
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT `+sharedWorldbookEntryColumns+` FROM worldbook_book_entries e
		WHERE e.book_id = ?
		ORDER BY e.priority DESC, e.insertion_order, e.id
	`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []nativeWorldbookEntry{}
	for rows.Next() {
		entry, scanErr := scanNativeWorldbook(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, entry)
	}
	return items, rows.Err()
}

func (s *coreConfigStore) getSharedWorldbookEntry(namespace, bookID, entryID string) (nativeWorldbookEntry, bool, error) {
	if _, found, err := s.sharedWorldbookByID(namespace, bookID, false); err != nil {
		return nativeWorldbookEntry{}, false, err
	} else if !found {
		return nativeWorldbookEntry{}, false, nil
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT `+sharedWorldbookEntryColumns+` FROM worldbook_book_entries e
		WHERE e.book_id = ? AND e.id = ?
		LIMIT 1
	`, bookID, entryID)
	if err != nil {
		return nativeWorldbookEntry{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nativeWorldbookEntry{}, false, rows.Err()
	}
	entry, scanErr := scanNativeWorldbook(rows)
	if scanErr != nil {
		return nativeWorldbookEntry{}, false, scanErr
	}
	return entry, true, nil
}

func (s *coreConfigStore) listSharedWorldbooks(namespace string, includeEntries bool) ([]sharedWorldbookRecord, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return nil, err
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT w.id, w.namespace, w.name, w.description, w.enabled, w.priority, w.created_at, w.updated_at,
		       (SELECT count(*) FROM worldbook_book_entries e WHERE e.book_id = w.id) AS entry_count
		FROM worldbooks w
		WHERE w.namespace = ?
		ORDER BY w.priority DESC, w.updated_at DESC, w.id
	`, ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []sharedWorldbookRecord{}
	for rows.Next() {
		var item sharedWorldbookRecord
		var enabledInt int
		if scanErr := rows.Scan(&item.ID, &item.Namespace, &item.Name, &item.Description, &enabledInt, &item.Priority, &item.CreatedAt, &item.UpdatedAt, &item.EntryCount); scanErr != nil {
			return nil, scanErr
		}
		item.Enabled = enabledInt != 0
		item.PersonaIDs = []string{}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return items, nil
	}
	db := s.readOrPrimaryDB()
	if linkRows, linkErr := db.Query(`
		SELECT l.worldbook_id, l.persona_id
		FROM persona_worldbook_links l
		JOIN worldbooks w ON w.id = l.worldbook_id
		WHERE w.namespace = ?
		ORDER BY l.worldbook_id, l.persona_id
	`, ns); linkErr == nil {
		linksByBook := make(map[string][]string, len(items))
		for linkRows.Next() {
			var wid, pid string
			if linkRows.Scan(&wid, &pid) == nil && strings.TrimSpace(pid) != "" {
				linksByBook[wid] = append(linksByBook[wid], strings.TrimSpace(pid))
			}
		}
		_ = linkRows.Close()
		for i := range items {
			if pids := linksByBook[items[i].ID]; len(pids) > 0 {
				items[i].PersonaIDs = pids
			}
		}
	}
	if includeEntries {
		if entRows, entErr := db.Query(`
			SELECT `+sharedWorldbookEntryColumns+`
			FROM worldbook_book_entries e
			JOIN worldbooks w ON w.id = e.book_id
			WHERE w.namespace = ?
			ORDER BY e.book_id, e.priority DESC, e.insertion_order, e.id
		`, ns); entErr == nil {
			entriesByBook := make(map[string][]nativeWorldbookEntry, len(items))
			for entRows.Next() {
				entry, scanErr := scanNativeWorldbook(entRows)
				if scanErr == nil {
					entriesByBook[entry.PersonaID] = append(entriesByBook[entry.PersonaID], entry)
				}
			}
			_ = entRows.Close()
			for i := range items {
				if entries := entriesByBook[items[i].ID]; len(entries) > 0 {
					items[i].Entries = entries
				} else {
					items[i].Entries = []nativeWorldbookEntry{}
				}
			}
		}
	}
	return items, nil
}

func (s *coreConfigStore) sharedWorldbookByID(namespace, bookID string, includeEntries bool) (sharedWorldbookRecord, bool, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return sharedWorldbookRecord{}, false, err
	}
	var item sharedWorldbookRecord
	var enabledInt int
	err = s.readOrPrimaryDB().QueryRow(`
		SELECT w.id, w.namespace, w.name, w.description, w.enabled, w.priority, w.created_at, w.updated_at,
		       (SELECT count(*) FROM worldbook_book_entries e WHERE e.book_id = w.id) AS entry_count
		FROM worldbooks w
		WHERE w.namespace = ? AND w.id = ?
	`, ns, bookID).Scan(&item.ID, &item.Namespace, &item.Name, &item.Description, &enabledInt, &item.Priority, &item.CreatedAt, &item.UpdatedAt, &item.EntryCount)
	if errors.Is(err, sql.ErrNoRows) {
		return sharedWorldbookRecord{}, false, nil
	}
	if err != nil {
		return sharedWorldbookRecord{}, false, err
	}
	item.Enabled = enabledInt != 0
	item.PersonaIDs, _ = s.listWorldbookLinkedPersonaIDs(item.ID)
	if includeEntries {
		item.Entries, _ = s.listSharedWorldbookEntriesByBook(item.ID)
	}
	return item, true, nil
}

func (s *coreConfigStore) setWorldbookLinkedPersonasTx(tx *sql.Tx, namespace, bookID string, personaIDs []string, now string) error {
	if _, err := tx.Exec(`DELETE FROM persona_worldbook_links WHERE worldbook_id = ?`, bookID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, rawPID := range personaIDs {
		pid := strings.TrimSpace(rawPID)
		if pid == "" || seen[pid] {
			continue
		}
		var exists int
		if err := tx.QueryRow(`SELECT count(*) FROM personas WHERE namespace = ? AND id = ?`, namespace, pid).Scan(&exists); err != nil || exists == 0 {
			continue
		}
		seen[pid] = true
		if _, err := tx.Exec(
			`INSERT OR REPLACE INTO persona_worldbook_links (persona_id, worldbook_id, updated_at) VALUES (?, ?, ?)`,
			pid, bookID, now,
		); err != nil {
			return err
		}
	}
	return nil
}

func (s *coreConfigStore) setPersonaWorldbookLinks(namespace, personaID string, worldbookIDs []string) ([]string, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return nil, err
	}
	pid := strings.TrimSpace(personaID)
	var pExists int
	if err := s.db.QueryRow(`SELECT count(*) FROM personas WHERE namespace = ? AND id = ?`, ns, pid).Scan(&pExists); err != nil {
		return nil, err
	}
	if pExists == 0 {
		return nil, &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "persona not found"}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM persona_worldbook_links WHERE persona_id = ?`, pid); err != nil {
		return nil, err
	}
	linked := []string{}
	seen := map[string]bool{}
	for _, rawWID := range worldbookIDs {
		wid := strings.TrimSpace(rawWID)
		if wid == "" || seen[wid] {
			continue
		}
		var wExists int
		if err := tx.QueryRow(`SELECT count(*) FROM worldbooks WHERE namespace = ? AND id = ?`, ns, wid).Scan(&wExists); err != nil || wExists == 0 {
			continue
		}
		seen[wid] = true
		if _, err := tx.Exec(
			`INSERT OR REPLACE INTO persona_worldbook_links (persona_id, worldbook_id, updated_at) VALUES (?, ?, ?)`,
			pid, wid, now,
		); err != nil {
			return nil, err
		}
		linked = append(linked, wid)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return linked, nil
}

func (s *coreConfigStore) createSharedWorldbook(namespace string, payload sharedWorldbookPayload) (sharedWorldbookRecord, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return sharedWorldbookRecord{}, err
	}
	id := ""
	if payload.ID != nil {
		id = strings.TrimSpace(*payload.ID)
	}
	if id == "" {
		var idErr error
		id, idErr = randomID("wb-book")
		if idErr != nil {
			return sharedWorldbookRecord{}, idErr
		}
	}
	if _, found, err := s.sharedWorldbookByID(ns, id, false); err != nil {
		return sharedWorldbookRecord{}, err
	} else if found {
		return sharedWorldbookRecord{}, &coreAPIError{status: http.StatusConflict, code: "conflict", message: "worldbook id already exists"}
	}
	name := ""
	if payload.Name != nil {
		name = strings.TrimSpace(*payload.Name)
	}
	if name == "" {
		return sharedWorldbookRecord{}, coreInvalid("worldbook name is required")
	}
	desc := ""
	if payload.Description != nil {
		desc = strings.TrimSpace(*payload.Description)
	}
	enabled := true
	if payload.Enabled != nil {
		enabled = *payload.Enabled
	}
	priority := 50
	if payload.Priority != nil {
		priority = *payload.Priority
	}
	personaIDs, err := coreStringListValue(payload.PersonaIDs, []string{}, "personaIds", 64, 120)
	if err != nil {
		return sharedWorldbookRecord{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}
	tx, err := s.db.Begin()
	if err != nil {
		return sharedWorldbookRecord{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		INSERT INTO worldbooks (id, namespace, name, description, enabled, priority, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, id, ns, name, desc, enabledInt, priority, now, now); err != nil {
		return sharedWorldbookRecord{}, err
	}
	if err := s.setWorldbookLinkedPersonasTx(tx, ns, id, personaIDs, now); err != nil {
		return sharedWorldbookRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return sharedWorldbookRecord{}, err
	}
	created, _, err := s.sharedWorldbookByID(ns, id, true)
	return created, err
}

func (s *coreConfigStore) updateSharedWorldbook(namespace, bookID string, payload sharedWorldbookPayload) (sharedWorldbookRecord, bool, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return sharedWorldbookRecord{}, false, err
	}
	current, found, err := s.sharedWorldbookByID(ns, bookID, false)
	if err != nil || !found {
		return sharedWorldbookRecord{}, found, err
	}
	if payload.Name != nil {
		current.Name = strings.TrimSpace(*payload.Name)
	}
	if current.Name == "" {
		return sharedWorldbookRecord{}, true, coreInvalid("worldbook name is required")
	}
	if payload.Description != nil {
		current.Description = strings.TrimSpace(*payload.Description)
	}
	if payload.Enabled != nil {
		current.Enabled = *payload.Enabled
	}
	if payload.Priority != nil {
		current.Priority = *payload.Priority
	}
	updatePersonas := payload.PersonaIDs != nil
	var nextPersonaIDs []string
	if updatePersonas {
		nextPersonaIDs, err = coreStringListValue(payload.PersonaIDs, current.PersonaIDs, "personaIds", 64, 120)
		if err != nil {
			return sharedWorldbookRecord{}, true, err
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	enabledInt := 0
	if current.Enabled {
		enabledInt = 1
	}
	tx, err := s.db.Begin()
	if err != nil {
		return sharedWorldbookRecord{}, true, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		UPDATE worldbooks SET name = ?, description = ?, enabled = ?, priority = ?, updated_at = ?
		WHERE namespace = ? AND id = ?
	`, current.Name, current.Description, enabledInt, current.Priority, now, ns, bookID); err != nil {
		return sharedWorldbookRecord{}, true, err
	}
	if updatePersonas {
		if err := s.setWorldbookLinkedPersonasTx(tx, ns, bookID, nextPersonaIDs, now); err != nil {
			return sharedWorldbookRecord{}, true, err
		}
	}
	if err := tx.Commit(); err != nil {
		return sharedWorldbookRecord{}, true, err
	}
	updated, _, err := s.sharedWorldbookByID(ns, bookID, true)
	return updated, true, err
}

func (s *coreConfigStore) deleteSharedWorldbook(namespace, bookID string) (bool, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return false, err
	}
	res, err := s.db.Exec(`DELETE FROM worldbooks WHERE namespace = ? AND id = ?`, ns, bookID)
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	return affected > 0, nil
}

func (s *coreConfigStore) createSharedWorldbookEntry(namespace, bookID string, payload coreWorldbookPayload, fields map[string]json.RawMessage) (nativeWorldbookEntry, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return nativeWorldbookEntry{}, err
	}
	if _, found, err := s.sharedWorldbookByID(ns, bookID, false); err != nil {
		return nativeWorldbookEntry{}, err
	} else if !found {
		return nativeWorldbookEntry{}, &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "worldbook not found"}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	id := ""
	if payload.ID != nil {
		id = strings.TrimSpace(*payload.ID)
	}
	if id == "" {
		var idErr error
		id, idErr = randomID("wbe")
		if idErr != nil {
			return nativeWorldbookEntry{}, idErr
		}
	}
	var exists int
	if err := s.db.QueryRow(`SELECT count(*) FROM worldbook_book_entries WHERE id = ?`, id).Scan(&exists); err != nil {
		return nativeWorldbookEntry{}, err
	}
	if exists > 0 {
		return nativeWorldbookEntry{}, &coreAPIError{status: http.StatusConflict, code: "conflict", message: "worldbook entry id already exists"}
	}
	entry, err := worldbookPayloadValues(payload, fields, nativeWorldbookEntry{
		ID:             id,
		PersonaID:      bookID,
		Keys:           []string{},
		SecondaryKeys:  []string{},
		Enabled:        true,
		SelectiveLogic: "and_any",
		Position:       "after_char",
		CreatedAt:      now,
		UpdatedAt:      now,
	})
	if err != nil {
		return nativeWorldbookEntry{}, err
	}
	keysJSON, _ := json.Marshal(entry.Keys)
	secJSON, _ := json.Marshal(entry.SecondaryKeys)
	enabledInt, constantInt, selectiveInt := boolToInt(entry.Enabled), boolToInt(entry.Constant), boolToInt(entry.Selective)
	_, err = s.db.Exec(`
		INSERT INTO worldbook_book_entries (
			id, book_id, keys_json, secondary_keys_json, comment, content,
			enabled, constant, selective, selective_logic, priority, position,
			insertion_order, scan_depth, token_budget, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, entry.ID, bookID, string(keysJSON), string(secJSON), entry.Comment, entry.Content,
		enabledInt, constantInt, selectiveInt, entry.SelectiveLogic, entry.Priority, entry.Position,
		entry.InsertionOrder, entry.ScanDepth, entry.TokenBudget, entry.CreatedAt, entry.UpdatedAt)
	if err != nil {
		return nativeWorldbookEntry{}, err
	}
	return entry, nil
}

func (s *coreConfigStore) updateSharedWorldbookEntry(namespace, bookID, entryID string, payload coreWorldbookPayload, fields map[string]json.RawMessage) (nativeWorldbookEntry, bool, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return nativeWorldbookEntry{}, false, err
	}
	if _, found, err := s.sharedWorldbookByID(ns, bookID, false); err != nil {
		return nativeWorldbookEntry{}, false, err
	} else if !found {
		return nativeWorldbookEntry{}, false, nil
	}
	current, err := scanNativeWorldbook(s.readOrPrimaryDB().QueryRow(`
		SELECT `+sharedWorldbookEntryColumns+` FROM worldbook_book_entries e
		WHERE e.book_id = ? AND e.id = ?
	`, bookID, entryID))
	if errors.Is(err, sql.ErrNoRows) {
		return nativeWorldbookEntry{}, false, nil
	}
	if err != nil {
		return nativeWorldbookEntry{}, false, err
	}
	current.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	updated, err := worldbookPayloadValues(payload, fields, current)
	if err != nil {
		return nativeWorldbookEntry{}, true, err
	}
	keysJSON, _ := json.Marshal(updated.Keys)
	secJSON, _ := json.Marshal(updated.SecondaryKeys)
	_, err = s.db.Exec(`
		UPDATE worldbook_book_entries SET
			keys_json = ?, secondary_keys_json = ?, comment = ?, content = ?,
			enabled = ?, constant = ?, selective = ?, selective_logic = ?,
			priority = ?, position = ?, insertion_order = ?, scan_depth = ?,
			token_budget = ?, updated_at = ?
		WHERE book_id = ? AND id = ?
	`, string(keysJSON), string(secJSON), updated.Comment, updated.Content,
		boolToInt(updated.Enabled), boolToInt(updated.Constant), boolToInt(updated.Selective), updated.SelectiveLogic,
		updated.Priority, updated.Position, updated.InsertionOrder, updated.ScanDepth,
		updated.TokenBudget, updated.UpdatedAt, bookID, entryID)
	return updated, err == nil, err
}

func (s *coreConfigStore) deleteSharedWorldbookEntry(namespace, bookID, entryID string) (bool, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return false, err
	}
	if _, found, err := s.sharedWorldbookByID(ns, bookID, false); err != nil || !found {
		return false, err
	}
	res, err := s.db.Exec(`DELETE FROM worldbook_book_entries WHERE book_id = ? AND id = ?`, bookID, entryID)
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	return affected > 0, nil
}

func (s *coreConfigStore) listLinkedSharedWorldbookEntries(namespace, personaID string) ([]nativeWorldbookEntry, bool, error) {
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return nil, false, err
	}
	var linkedBookCount int
	if err := s.readOrPrimaryDB().QueryRow(`
		SELECT count(*) FROM persona_worldbook_links l
		JOIN worldbooks w ON w.id = l.worldbook_id
		WHERE l.persona_id = ? AND w.namespace = ? AND w.enabled = 1
	`, strings.TrimSpace(personaID), ns).Scan(&linkedBookCount); err != nil {
		return nil, false, err
	}
	if linkedBookCount == 0 {
		return []nativeWorldbookEntry{}, false, nil
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT `+sharedWorldbookEntryColumns+`
		FROM worldbook_book_entries e
		JOIN worldbooks w ON w.id = e.book_id
		JOIN persona_worldbook_links l ON l.worldbook_id = w.id
		WHERE l.persona_id = ? AND w.namespace = ? AND w.enabled = 1 AND e.enabled = 1
		ORDER BY w.priority DESC, e.priority DESC, e.insertion_order, e.id
	`, strings.TrimSpace(personaID), ns)
	if err != nil {
		return nil, true, err
	}
	defer rows.Close()
	out := []nativeWorldbookEntry{}
	for rows.Next() {
		item, scanErr := scanNativeWorldbook(rows)
		if scanErr != nil {
			return nil, true, scanErr
		}
		out = append(out, item)
	}
	return out, true, rows.Err()
}

// listSharedWorldbookPeerIDs returns IDs of other personas linked to the same
// enabled shared worldbook(s) as personaID, and whether personaID belongs to any.
func (s *coreConfigStore) listSharedWorldbookPeerIDs(namespace, personaID string) ([]string, bool) {
	if s == nil || s.db == nil {
		return nil, false
	}
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		return nil, false
	}
	pid := strings.TrimSpace(personaID)
	var selfLinkedCount int
	if err := s.readOrPrimaryDB().QueryRow(`
		SELECT count(*) FROM persona_worldbook_links l
		JOIN worldbooks w ON w.id = l.worldbook_id
		WHERE l.persona_id = ? AND w.namespace = ? AND w.enabled = 1
	`, pid, ns).Scan(&selfLinkedCount); err != nil || selfLinkedCount == 0 {
		return nil, false
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT DISTINCT other.persona_id
		FROM persona_worldbook_links self
		JOIN worldbooks w ON w.id = self.worldbook_id
		JOIN persona_worldbook_links other ON other.worldbook_id = w.id
		WHERE self.persona_id = ? AND w.namespace = ? AND w.enabled = 1 AND other.persona_id <> ?
		ORDER BY other.persona_id
	`, pid, ns, pid)
	if err != nil {
		return nil, true
	}
	defer rows.Close()
	peers := []string{}
	for rows.Next() {
		var otherID string
		if rows.Scan(&otherID) == nil && strings.TrimSpace(otherID) != "" {
			peers = append(peers, strings.TrimSpace(otherID))
		}
	}
	return peers, true
}

func canonicalPeerIDForIsolation(raw string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	if low == "doubao-ai" {
		return "doubao"
	}
	return low
}

func isIsolatedSoloPersonaID(raw string) bool {
	low := canonicalPeerIDForIsolation(raw)
	return strings.HasPrefix(low, "solo-") || strings.HasPrefix(low, "solo_")
}

func (s *coreConfigStore) isColdStartGirlgroupSkeleton(namespace string) bool {
	if s == nil || s.db == nil {
		return false
	}
	ns, err := normalizeCoreNamespace(namespace)
	if err != nil {
		ns = "default"
	}
	var totalLinks, nonSeedLinks int
	if qErr := s.readOrPrimaryDB().QueryRow(`
		SELECT count(*),
		       COALESCE(SUM(CASE WHEN l.persona_id NOT IN ('doubao', 'xiaoman', 'aqi') THEN 1 ELSE 0 END), 0)
		FROM persona_worldbook_links l
		JOIN worldbooks w ON w.id = l.worldbook_id
		WHERE w.namespace = ? AND w.enabled = 1
	`, ns).Scan(&totalLinks, &nonSeedLinks); qErr != nil {
		return false
	}
	return totalLinks <= 3 && nonSeedLinks == 0
}

func (s *coreConfigStore) peerInteractionChecker(namespace, selfPersonaID string) func(targetPersonaID string) bool {
	selfKey := canonicalPeerIDForIsolation(selfPersonaID)
	if selfKey == "" || isIsolatedSoloPersonaID(selfKey) {
		return func(string) bool { return false }
	}
	if s == nil || s.db == nil {
		return func(targetPersonaID string) bool {
			targetKey := canonicalPeerIDForIsolation(targetPersonaID)
			return targetKey != "" && targetKey != selfKey && !isIsolatedSoloPersonaID(targetKey)
		}
	}
	sharedPeers, hasShared := s.listSharedWorldbookPeerIDs(namespace, strings.TrimSpace(selfPersonaID))
	peerSet := make(map[string]struct{}, len(sharedPeers))
	for _, peer := range sharedPeers {
		if k := canonicalPeerIDForIsolation(peer); k != "" {
			peerSet[k] = struct{}{}
		}
	}
	coldStartChecked := false
	coldStartValue := false
	isColdStart := func() bool {
		if !coldStartChecked {
			coldStartValue = s.isColdStartGirlgroupSkeleton(namespace)
			coldStartChecked = true
		}
		return coldStartValue
	}
	selfDefaultGroup := isDefaultCompanionGroupPersonaID(selfKey)
	return func(targetPersonaID string) bool {
		targetKey := canonicalPeerIDForIsolation(targetPersonaID)
		if targetKey == "" || targetKey == selfKey || isIsolatedSoloPersonaID(targetKey) {
			return false
		}
		if hasShared {
			if _, ok := peerSet[targetKey]; ok {
				return true
			}
			return selfDefaultGroup && isDefaultCompanionGroupPersonaID(targetKey) && isColdStart()
		}
		if !selfDefaultGroup || !isDefaultCompanionGroupPersonaID(targetKey) {
			return false
		}
		return isColdStart()
	}
}

func (s *coreConfigStore) canPersonasInteractAsPeers(namespace, selfPersonaID, targetPersonaID string) bool {
	return s.peerInteractionChecker(namespace, selfPersonaID)(targetPersonaID)
}

func (s *coreConfigStore) handleSharedWorldbookRequest(w http.ResponseWriter, r *http.Request, path string) error {
	namespace, err := normalizeCoreNamespace(r.URL.Query().Get("namespace"))
	if err != nil {
		return err
	}
	if path == "/api/v1/worldbooks" {
		switch r.Method {
		case http.MethodGet:
			items, err := s.listSharedWorldbooks(namespace, true)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": items, "total": len(items)}})
			return nil
		case http.MethodPost:
			var payload sharedWorldbookPayload
			if _, err := decodeCoreObject(r, coreSharedWorldbookCreateFields, "shared worldbook", &payload); err != nil {
				return err
			}
			created, err := s.createSharedWorldbook(namespace, payload)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusCreated, map[string]any{"data": created})
			return nil
		default:
			return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
		}
	}
	remainder := strings.TrimPrefix(path, "/api/v1/worldbooks/")
	parts := strings.Split(remainder, "/")
	if len(parts) < 1 || len(parts) > 3 {
		return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "route not found"}
	}
	bookID, err := parseCorePathID(parts[0])
	if err != nil {
		return err
	}
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			item, found, err := s.sharedWorldbookByID(namespace, bookID, true)
			if err != nil {
				return err
			}
			if !found {
				return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "worldbook not found"}
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": item})
		case http.MethodPut:
			var payload sharedWorldbookPayload
			if _, err := decodeCoreObject(r, coreSharedWorldbookUpdateFields, "shared worldbook", &payload); err != nil {
				return err
			}
			updated, found, err := s.updateSharedWorldbook(namespace, bookID, payload)
			if err != nil {
				return err
			}
			if !found {
				return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "worldbook not found"}
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": updated})
		case http.MethodDelete:
			deleted, err := s.deleteSharedWorldbook(namespace, bookID)
			if err != nil {
				return err
			}
			if !deleted {
				return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "worldbook not found"}
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"id": bookID, "deleted": true}})
		default:
			return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
		}
		return nil
	}
	if parts[1] != "entries" {
		return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "route not found"}
	}
	if len(parts) == 2 {
		switch r.Method {
		case http.MethodGet:
			if _, found, err := s.sharedWorldbookByID(namespace, bookID, false); err != nil {
				return err
			} else if !found {
				return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "worldbook not found"}
			}
			items, err := s.listSharedWorldbookEntriesByBook(bookID)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": items, "total": len(items)}})
		case http.MethodPost:
			var payload coreWorldbookPayload
			fields, err := decodeCoreObject(r, coreWorldbookCreateFields, "worldbook entry", &payload)
			if err != nil {
				return err
			}
			created, err := s.createSharedWorldbookEntry(namespace, bookID, payload, fields)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusCreated, map[string]any{"data": created})
		default:
			return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
		}
		return nil
	}
	entryID, err := parseCorePathID(parts[2])
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodGet:
		entry, found, err := s.getSharedWorldbookEntry(namespace, bookID, entryID)
		if err != nil {
			return err
		}
		if !found {
			return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "worldbook entry not found"}
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": entry})
	case http.MethodPut:
		var payload coreWorldbookPayload
		fields, err := decodeCoreObject(r, coreWorldbookUpdateFields, "worldbook entry", &payload)
		if err != nil {
			return err
		}
		updated, found, err := s.updateSharedWorldbookEntry(namespace, bookID, entryID, payload, fields)
		if err != nil {
			return err
		}
		if !found {
			return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "worldbook entry not found"}
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": updated})
	case http.MethodDelete:
		deleted, err := s.deleteSharedWorldbookEntry(namespace, bookID, entryID)
		if err != nil {
			return err
		}
		if !deleted {
			return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "worldbook entry not found"}
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"id": entryID, "deleted": true}})
	default:
		return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
	}
	return nil
}

func (s *coreConfigStore) handlePersonaWorldbookLinks(w http.ResponseWriter, r *http.Request, namespace, personaID string) error {
	switch r.Method {
	case http.MethodGet:
		ids, err := s.listPersonaLinkedWorldbookIDs(personaID)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"personaId": personaID, "worldbookIds": ids}})
	case http.MethodPut:
		var payload personaWorldbookLinksPayload
		if _, err := decodeCoreObject(r, corePersonaWorldbookLinksFields, "persona worldbooks", &payload); err != nil {
			return err
		}
		ids, err := coreStringListValue(payload.WorldbookIDs, []string{}, "worldbookIds", 64, 120)
		if err != nil {
			return err
		}
		linked, err := s.setPersonaWorldbookLinks(namespace, personaID, ids)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"personaId": personaID, "worldbookIds": linked}})
	default:
		return &coreAPIError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "method not allowed"}
	}
	return nil
}

const canonicalGirlgroupSistersContent = `女团与 Ohlao 大管家互认背景（完整阵容 · 日常互怼护短）：
1. 豆包（doubao）：21岁清甜邻家小鹅蛋脸，偏分微内扣齐肩深棕短发配鬓角精致红色细发夹，元气暖萌又暖心粘人；
2. 小助理（xiaoman）：23岁圆润心形脸大圆鹿眼，深栗棕空气齐刘海长直发，Ohlao 专属大管家，左胸佩戴深空蓝银 Ohlao 金属徽章，明艳穿搭又干练兜底；
3. 大肥鱼（dafeiyu）：19岁白皙粉嫩小V鹅蛋脸，浅银蓝渐变冰海蓝微卷长发配小呆毛和深蓝白双立体小鲸鱼发箍，晕碳干饭偷懒王；
4. 哈吉米（hajimi）：19至20岁甜萌小鹅蛋脸，双眼对称纯紫罗兰色大杏瞳，紫蓝渐变微卷长发配暖黄毛绒猫耳发箍和四色四角星发夹，傲娇粘人；
5. C妹（cmei）：24岁冷白瓷肌小V菱形脸与微挑瑞凤眼，焦糖暖棕橘长微卷发配极简淡金太阳星芒发饰，高冷洁癖毒舌护短；
6. G妹（gmei）：24岁冷白年轻御姐骨相与银灰丹凤美眸，丝滑银白长发配白玉小龙角及领口银白 OpenAI 六角涡轮交织徽章，从容优雅大姐头；
7. 露娜（luna-lab）：25岁冷艳赛博御姐，电子绯红微光瞳与极细赛博电路纹，银黑红挑染高马尾配暗黑机能服饰与发光银红星环徽章；
8. K妹（kmei）：20岁软萌学霸甜妹，暖栗茶棕色空气齐刘海低双马尾（或蓬松锁骨短发）配精致银色小弯月发夹，超爱翻旧账；
9. 阿栖（aqi）：21岁冷艳校花御姐，深墨黑大波浪微卷长发，观看者右侧眼尾下方一颗精致小泪痣，外冷内热最护短。
默契规则：全员熟识佩戴 Nisoo 徽章的「小满」与佩戴星环徽章的「露娜」，仅视作各自专属饰品；支持女团合照/同框视频及姐妹日常随拍，发 /角色 名字 可随时切换。`

func seedDefaultSharedWorldbooks(tx coreSchemaTx, nowValue string) error {
	res, err := tx.Exec(
		`INSERT OR IGNORE INTO integration_settings (id, config_json, updated_at) VALUES (?, ?, ?)`,
		sharedWorldbooksSeedMarkerKey, fmt.Sprintf(`{"seededAt":%q}`, nowValue), nowValue,
	)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return nil
	}

	const bookID = "wb-book-ai-girlgroup"
	if _, err := tx.Exec(`
		INSERT OR IGNORE INTO worldbooks (id, namespace, name, description, enabled, priority, created_at, updated_at)
		VALUES (?, 'default', 'AI 女团共享世界书', '所有勾选加入本世界书的角色共享团内成员互认、合拍与日常梗背景；未勾选的角色保持完全独立。', 1, 90, ?, ?)
	`, bookID, nowValue, nowValue); err != nil {
		return fmt.Errorf("seed shared worldbook %s: %w", bookID, err)
	}

	sistersContent := canonicalGirlgroupSistersContent
	if _, err := tx.Exec(`
		INSERT OR IGNORE INTO worldbook_book_entries (
			id, book_id, keys_json, secondary_keys_json, comment, content,
			enabled, constant, selective, selective_logic, priority, position,
			insertion_order, scan_depth, token_budget, created_at, updated_at
		) VALUES ('wbe-ai-girlgroup-sisters', ?, '[]', '[]', '女团全员互认背景', ?, 1, 1, 0, 'and_any', 90, 'after_char', 0, 0, 420, ?, ?)
	`, bookID, sistersContent, nowValue, nowValue); err != nil {
		return fmt.Errorf("seed shared worldbook entry: %w", err)
	}

	idolCandidates := []string{"doubao", "dafeiyu", "hajimi", "cmei", "gmei", "xiaoman", "luna-lab", "kmei", "aqi"}
	for _, pid := range idolCandidates {
		var exists int
		if qErr := tx.QueryRow(`SELECT count(*) FROM personas WHERE namespace = 'default' AND id = ?`, pid).Scan(&exists); qErr == nil && exists > 0 {
			if _, linkErr := tx.Exec(
				`INSERT OR IGNORE INTO persona_worldbook_links (persona_id, worldbook_id, updated_at) VALUES (?, ?, ?)`,
				pid, bookID, nowValue,
			); linkErr != nil {
				return fmt.Errorf("link persona %s to %s: %w", pid, bookID, linkErr)
			}
		}
	}
	return nil
}
