// Nisoo Core — Author: ohlao

package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

const companionLookbookSchemaSQL = `
CREATE TABLE IF NOT EXISTS companion_persona_lookbook (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL,
  title TEXT NOT NULL,
  category TEXT NOT NULL DEFAULT '日常',
  outfit_summary TEXT NOT NULL DEFAULT '',
  image_url TEXT NOT NULL,
  prompt TEXT NOT NULL DEFAULT '',
  is_current_wearing INTEGER NOT NULL DEFAULT 0 CHECK (is_current_wearing IN (0, 1)),
  anchor_verified INTEGER NOT NULL DEFAULT 1 CHECK (anchor_verified IN (0, 1)),
  source_message_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_lookbook_persona_current
  ON companion_persona_lookbook(persona_id, is_current_wearing DESC, created_at DESC);
`

type personaLookbookEntry struct {
	ID               string `json:"id"`
	PersonaID        string `json:"personaId"`
	Title            string `json:"title"`
	Category         string `json:"category"`
	OutfitSummary    string `json:"outfitSummary"`
	ImageURL         string `json:"imageUrl"`
	Prompt           string `json:"prompt,omitempty"`
	IsCurrentWearing bool   `json:"isCurrentWearing"`
	AnchorVerified   bool   `json:"anchorVerified"`
	SourceMessageID  string `json:"sourceMessageId,omitempty"`
	CreatedAt        string `json:"createdAt"`
	UpdatedAt        string `json:"updatedAt"`
}

func normalizeLookbookCategory(raw string) string {
	switch strings.TrimSpace(raw) {
	case "日常", "居家", "职场", "礼服", "季节", "主题":
		return strings.TrimSpace(raw)
	default:
		return "日常"
	}
}

func isSafeLookbookMediaURL(raw string) bool {
	u := strings.TrimSpace(raw)
	if u == "" || strings.Contains(u, "..") || strings.ContainsAny(u, "\r\n") {
		return false
	}
	return strings.HasPrefix(u, "/api/v1/companion/media/") ||
		strings.HasPrefix(u, "/api/v1/companion/avatar-files/") ||
		strings.HasPrefix(u, "/avatars/")
}

func (s *coreConfigStore) ensureCompanionLookbookTable() error {
	if s == nil || s.db == nil {
		return errors.New("configuration store is unavailable")
	}
	_, err := s.db.Exec(companionLookbookSchemaSQL)
	return err
}

func (s *coreConfigStore) listLookbookEntries(personaID, category string, limit int) ([]personaLookbookEntry, error) {
	if err := s.ensureCompanionLookbookTable(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 60
	}
	var args []any
	var where []string
	if pid := strings.TrimSpace(personaID); pid != "" {
		where = append(where, "persona_id = ?")
		args = append(args, pid)
	}
	if cat := strings.TrimSpace(category); cat != "" && cat != "全部" {
		where = append(where, "category = ?")
		args = append(args, cat)
	}
	q := `SELECT id, persona_id, title, category, outfit_summary, image_url, prompt,
	             is_current_wearing, anchor_verified, source_message_id, created_at, updated_at
	      FROM companion_persona_lookbook`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY is_current_wearing DESC, created_at DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []personaLookbookEntry{}
	for rows.Next() {
		var it personaLookbookEntry
		var cur, verified int
		if err := rows.Scan(
			&it.ID, &it.PersonaID, &it.Title, &it.Category, &it.OutfitSummary,
			&it.ImageURL, &it.Prompt, &cur, &verified, &it.SourceMessageID,
			&it.CreatedAt, &it.UpdatedAt,
		); err != nil {
			return nil, err
		}
		it.IsCurrentWearing = cur == 1
		it.AnchorVerified = verified == 1
		items = append(items, it)
	}
	return items, rows.Err()
}

func (s *coreConfigStore) createLookbookEntry(entry personaLookbookEntry, sessionID string) (personaLookbookEntry, error) {
	if err := s.ensureCompanionLookbookTable(); err != nil {
		return entry, err
	}
	entry.PersonaID = strings.TrimSpace(entry.PersonaID)
	if entry.PersonaID == "" {
		return entry, coreInvalid("personaId is required")
	}
	if !isSafeLookbookMediaURL(entry.ImageURL) {
		return entry, coreInvalid("imageUrl must be a valid local Nisoo media or avatar URL")
	}
	entry.Title = truncateRunes(firstNonEmpty(strings.TrimSpace(entry.Title), "穿搭收录"), 60)
	entry.Category = normalizeLookbookCategory(entry.Category)
	entry.OutfitSummary = truncateRunes(strings.TrimSpace(entry.OutfitSummary), 220)
	entry.Prompt = truncateRunes(strings.TrimSpace(entry.Prompt), 4000)
	entry.SourceMessageID = strings.TrimSpace(entry.SourceMessageID)
	id, err := randomID("lbk")
	if err != nil {
		return entry, err
	}
	now := companionNowISO()
	entry.ID = id
	entry.CreatedAt = now
	entry.UpdatedAt = now
	if !entry.AnchorVerified {
		entry.AnchorVerified = true
	}

	if entry.IsCurrentWearing {
		_, _ = s.db.Exec(`UPDATE companion_persona_lookbook SET is_current_wearing = 0 WHERE persona_id = ?`, entry.PersonaID)
	}
	_, err = s.db.Exec(`
		INSERT INTO companion_persona_lookbook (
			id, persona_id, title, category, outfit_summary, image_url, prompt,
			is_current_wearing, anchor_verified, source_message_id, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		entry.ID, entry.PersonaID, entry.Title, entry.Category, entry.OutfitSummary,
		entry.ImageURL, entry.Prompt, boolInt(entry.IsCurrentWearing), boolInt(entry.AnchorVerified),
		entry.SourceMessageID, entry.CreatedAt, entry.UpdatedAt,
	)
	if err != nil {
		return entry, err
	}
	if entry.IsCurrentWearing {
		s.syncCurrentWearingToDirector(sessionID, entry.PersonaID, firstNonEmpty(entry.OutfitSummary, entry.Title))
	}
	return entry, nil
}

func (s *coreConfigStore) syncCurrentWearingToDirector(sessionID, personaID, outfit string) {
	outfit = strings.TrimSpace(outfit)
	if outfit == "" {
		return
	}
	st, err := s.loadCompanionDirectorState(sessionID, personaID)
	if err != nil {
		return
	}
	st.CurrentOutfit = outfit
	_, _ = s.saveCompanionDirectorState(st)
}

func (s *coreConfigStore) updateLookbookEntry(id string, title, category, outfitSummary *string, isCurrentWearing *bool, sessionID string) (personaLookbookEntry, error) {
	if err := s.ensureCompanionLookbookTable(); err != nil {
		return personaLookbookEntry{}, err
	}
	var it personaLookbookEntry
	var cur, verified int
	err := s.db.QueryRow(`
		SELECT id, persona_id, title, category, outfit_summary, image_url, prompt,
		       is_current_wearing, anchor_verified, source_message_id, created_at, updated_at
		FROM companion_persona_lookbook WHERE id = ?
	`, strings.TrimSpace(id)).Scan(
		&it.ID, &it.PersonaID, &it.Title, &it.Category, &it.OutfitSummary,
		&it.ImageURL, &it.Prompt, &cur, &verified, &it.SourceMessageID,
		&it.CreatedAt, &it.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return it, mgmtNotFound("lookbook entry")
	}
	if err != nil {
		return it, err
	}
	it.IsCurrentWearing = cur == 1
	it.AnchorVerified = verified == 1
	if title != nil && strings.TrimSpace(*title) != "" {
		it.Title = truncateRunes(strings.TrimSpace(*title), 60)
	}
	if category != nil {
		it.Category = normalizeLookbookCategory(*category)
	}
	if outfitSummary != nil {
		it.OutfitSummary = truncateRunes(strings.TrimSpace(*outfitSummary), 220)
	}
	if isCurrentWearing != nil {
		it.IsCurrentWearing = *isCurrentWearing
		if it.IsCurrentWearing {
			_, _ = s.db.Exec(`UPDATE companion_persona_lookbook SET is_current_wearing = 0 WHERE persona_id = ?`, it.PersonaID)
		}
	}
	it.UpdatedAt = companionNowISO()
	_, err = s.db.Exec(`
		UPDATE companion_persona_lookbook
		SET title = ?, category = ?, outfit_summary = ?, is_current_wearing = ?, updated_at = ?
		WHERE id = ?
	`, it.Title, it.Category, it.OutfitSummary, boolInt(it.IsCurrentWearing), it.UpdatedAt, it.ID)
	if err != nil {
		return it, err
	}
	if it.IsCurrentWearing {
		s.syncCurrentWearingToDirector(sessionID, it.PersonaID, firstNonEmpty(it.OutfitSummary, it.Title))
	}
	return it, nil
}

func (s *coreConfigStore) deleteLookbookEntry(id string) error {
	if err := s.ensureCompanionLookbookTable(); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM companion_persona_lookbook WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return mgmtNotFound("lookbook entry")
	}
	return nil
}

func (a *AgentRuntime) handleCompanionLookbookAPI(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil {
		return coreInvalid("runtime store is unavailable")
	}
	if path == "/api/v1/companion/lookbook" {
		switch r.Method {
		case http.MethodGet:
			pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
			cat := strings.TrimSpace(r.URL.Query().Get("category"))
			limit := 60
			if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
				if parsed, err := strconv.Atoi(rawLim); err == nil && parsed > 0 {
					limit = parsed
				}
			}
			items, err := a.configStore.listLookbookEntries(pid, cat, limit)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
			return nil
		case http.MethodPost:
			var input struct {
				PersonaID        string `json:"personaId"`
				SessionID        string `json:"sessionId"`
				Title            string `json:"title"`
				Category         string `json:"category"`
				OutfitSummary    string `json:"outfitSummary"`
				ImageURL         string `json:"imageUrl"`
				Prompt           string `json:"prompt"`
				IsCurrentWearing bool   `json:"isCurrentWearing"`
				AnchorVerified   *bool  `json:"anchorVerified"`
				SourceMessageID  string `json:"sourceMessageId"`
			}
			if err := decodeJSONBody(r, &input); err != nil {
				return coreInvalid("invalid lookbook JSON")
			}
			verified := true
			if input.AnchorVerified != nil {
				verified = *input.AnchorVerified
			}
			created, err := a.configStore.createLookbookEntry(personaLookbookEntry{
				PersonaID:        input.PersonaID,
				Title:            input.Title,
				Category:         input.Category,
				OutfitSummary:    input.OutfitSummary,
				ImageURL:         input.ImageURL,
				Prompt:           input.Prompt,
				IsCurrentWearing: input.IsCurrentWearing,
				AnchorVerified:   verified,
				SourceMessageID:  input.SourceMessageID,
			}, input.SessionID)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusCreated, created)
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}
	id := strings.TrimPrefix(path, "/api/v1/companion/lookbook/")
	id, err := parseCorePathID(id)
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodPatch, http.MethodPut:
		var patch struct {
			Title            *string `json:"title"`
			Category         *string `json:"category"`
			OutfitSummary    *string `json:"outfitSummary"`
			IsCurrentWearing *bool   `json:"isCurrentWearing"`
			SessionID        string  `json:"sessionId"`
		}
		if err := decodeJSONBody(r, &patch); err != nil {
			return coreInvalid("invalid lookbook patch JSON")
		}
		updated, err := a.configStore.updateLookbookEntry(id, patch.Title, patch.Category, patch.OutfitSummary, patch.IsCurrentWearing, patch.SessionID)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, updated)
		return nil
	case http.MethodDelete:
		if err := a.configStore.deleteLookbookEntry(id); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}
