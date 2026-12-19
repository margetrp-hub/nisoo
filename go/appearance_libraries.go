package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxPersonaReferenceImageBytes = 12 * 1024 * 1024
	maxPersonaReferenceVideoBytes = 64 * 1024 * 1024
	maxRefDataURICacheEntries     = 64
	maxRefDataURICacheBytes       = 64 << 20
)

type refDataURICacheKey struct {
	dir      string
	name     string
	mimeType string
	size     int64
	modTime  int64
}

type refDataURICacheEntry struct {
	dataURI  string
	digest   string
	lastUsed int64
}

var (
	refDataURICacheMu    sync.Mutex
	refDataURICacheMap   = map[refDataURICacheKey]refDataURICacheEntry{}
	refDataURICacheBytes int
	refDataURICacheSeq   int64
)

var personaVisualReferenceCategories = map[string]struct{}{
	"identity": {}, "style": {}, "expression": {}, "makeup": {}, "outfit": {}, "scene": {}, "motion": {},
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

type personaVisualReference struct {
	ID           string `json:"id"`
	PersonaID    string `json:"personaId"`
	MediaType    string `json:"mediaType"`
	MimeType     string `json:"mimeType"`
	OriginalName string `json:"originalName"`
	ByteSize     int64  `json:"byteSize"`
	Category     string `json:"category"`
	Label        string `json:"label"`
	PromptNotes  string `json:"promptNotes"`
	IsPrimary    bool   `json:"isPrimary"`
	Enabled      bool   `json:"enabled"`
	SortOrder    int    `json:"sortOrder"`
	ContentURL   string `json:"contentUrl"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

type personaVisualReferencePayload struct {
	Category    *string `json:"category"`
	Label       *string `json:"label"`
	PromptNotes *string `json:"promptNotes"`
	IsPrimary   *bool   `json:"isPrimary"`
	Enabled     *bool   `json:"enabled"`
	SortOrder   *int    `json:"sortOrder"`
}

var personaVisualReferenceFields = coreFieldSet("category", "label", "promptNotes", "isPrimary", "enabled", "sortOrder")

func normalizePersonaVisualReferenceMeta(payload personaVisualReferencePayload, current personaVisualReference) (personaVisualReference, error) {
	var err error
	if payload.Category != nil {
		current.Category, err = normalizeCoreText(*payload.Category, "category", 40, true)
		if err != nil {
			return current, err
		}
		if _, ok := personaVisualReferenceCategories[current.Category]; !ok {
			return current, coreInvalid("category must be identity, style, expression, makeup, outfit, scene, or motion")
		}
	}
	if payload.Label != nil {
		current.Label, err = normalizeCoreText(*payload.Label, "label", 120, false)
		if err != nil {
			return current, err
		}
	}
	if payload.PromptNotes != nil {
		current.PromptNotes, err = normalizeCoreText(*payload.PromptNotes, "promptNotes", 2000, false)
		if err != nil {
			return current, err
		}
	}
	if payload.IsPrimary != nil {
		current.IsPrimary = *payload.IsPrimary
	}
	if payload.Enabled != nil {
		current.Enabled = *payload.Enabled
	}
	if payload.SortOrder != nil {
		if *payload.SortOrder < 0 || *payload.SortOrder > 100000 {
			return current, coreInvalid("sortOrder must be between 0 and 100000")
		}
		current.SortOrder = *payload.SortOrder
	}
	return current, nil
}

func sanitizePersonaReferenceName(value string) string {
	value = filepath.Base(strings.TrimSpace(value))
	if value == "." || value == "" {
		return "reference"
	}
	if len([]rune(value)) > 120 {
		value = string([]rune(value)[:120])
	}
	return value
}

func personaVisualReferenceMediaType(headerMime, detected, extension string, peek []byte) (string, string) {
	_ = headerMime
	_ = extension
	switch detected {
	case "image/png":
		return "image", ".png"
	case "image/jpeg":
		return "image", ".jpg"
	case "image/webp":
		return "image", ".webp"
	}
	if len(peek) >= 12 && string(peek[4:8]) == "ftyp" {
		return "video", ".mp4"
	}
	if len(peek) >= 4 && string(peek[:4]) == "\x1a\x45\xdf\xa3" {
		return "video", ".webm"
	}
	return "", ""
}

func mimeTypeForReference(headerMime, detected, mediaType string) string {
	_ = headerMime
	if mediaType == "image" {
		switch detected {
		case "image/png", "image/webp", "image/jpeg":
			return detected
		default:
			return "image/jpeg"
		}
	}
	if detected == "video/webm" {
		return "video/webm"
	}
	return "video/mp4"
}

type appearanceLibrary struct {
	ID                string `json:"id"`
	Namespace         string `json:"namespace"`
	Name              string `json:"name"`
	Description       string `json:"description"`
	VisualDescription string `json:"visualDescription"`
	FacialAnchor      string `json:"facialAnchor"`
	DailyMotifAnchor  string `json:"dailyMotifAnchor"`
	VideoMotionAnchor string `json:"videoMotionAnchor"`
	OutfitLength      string `json:"outfitLength"`
	SourcePersonaID   string `json:"sourcePersonaId,omitempty"`
	Enabled           bool   `json:"enabled"`
	ReferenceCount    int    `json:"referenceCount"`
	PersonaCount      int    `json:"personaCount"`
	PreviewURL        string `json:"previewUrl,omitempty"`
	CreatedAt         string `json:"createdAt"`
	UpdatedAt         string `json:"updatedAt"`
}

type appearanceLibraryReference struct {
	ID              string `json:"id"`
	LibraryID       string `json:"libraryId"`
	MediaType       string `json:"mediaType"`
	MimeType        string `json:"mimeType"`
	OriginalName    string `json:"originalName"`
	ByteSize        int64  `json:"byteSize"`
	Category        string `json:"category"`
	Label           string `json:"label"`
	PromptNotes     string `json:"promptNotes"`
	IsPrimary       bool   `json:"isPrimary"`
	Enabled         bool   `json:"enabled"`
	SortOrder       int    `json:"sortOrder"`
	ContentURL      string `json:"contentUrl"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
	sourcePersonaID string
	owned           bool
}

type appearanceLibraryPayload struct {
	Name              *string `json:"name"`
	Description       *string `json:"description"`
	VisualDescription *string `json:"visualDescription"`
	FacialAnchor      *string `json:"facialAnchor"`
	DailyMotifAnchor  *string `json:"dailyMotifAnchor"`
	VideoMotionAnchor *string `json:"videoMotionAnchor"`
	OutfitLength      *string `json:"outfitLength"`
	SourcePersonaID   *string `json:"sourcePersonaId"`
	Enabled           *bool   `json:"enabled"`
}

var appearanceLibraryFields = coreFieldSet("name", "description", "visualDescription", "facialAnchor", "dailyMotifAnchor", "videoMotionAnchor", "outfitLength", "sourcePersonaId", "enabled")

func (s *coreConfigStore) handleAppearanceLibraryRequest(w http.ResponseWriter, r *http.Request, path string) error {
	parts := strings.Split(strings.TrimPrefix(path, "/api/v1/appearance-libraries"), "/")
	if len(parts) > 0 && parts[0] == "" {
		parts = parts[1:]
	}
	namespace, err := normalizeCoreNamespace(r.URL.Query().Get("namespace"))
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		switch r.Method {
		case http.MethodGet:
			items, err := s.listAppearanceLibraries(namespace)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": items, "total": len(items)}})
			return nil
		case http.MethodPost:
			var payload appearanceLibraryPayload
			if _, err := decodeCoreObject(r, appearanceLibraryFields, "appearance library", &payload); err != nil {
				return err
			}
			item, err := s.createAppearanceLibrary(namespace, payload)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusCreated, map[string]any{"data": item})
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}
	libraryID, err := parseCorePathID(parts[0])
	if err != nil {
		return err
	}
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			item, found, err := s.appearanceLibrary(namespace, libraryID)
			if err != nil {
				return err
			}
			if !found {
				return coreNotFound("appearance library not found")
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": item})
		case http.MethodPut:
			var payload appearanceLibraryPayload
			fields, err := decodeCoreObject(r, appearanceLibraryFields, "appearance library", &payload)
			if err != nil {
				return err
			}
			item, found, err := s.updateAppearanceLibrary(namespace, libraryID, payload, fields)
			if err != nil {
				return err
			}
			if !found {
				return coreNotFound("appearance library not found")
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": item})
		case http.MethodDelete:
			deleted, err := s.deleteAppearanceLibrary(namespace, libraryID)
			if err != nil {
				return err
			}
			if !deleted {
				return coreNotFound("appearance library not found")
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"id": libraryID, "deleted": true}})
		default:
			return mgmtMethodNotAllowed()
		}
		return nil
	}
	if parts[1] != "references" {
		return coreNotFound("appearance library route not found")
	}
	if len(parts) == 2 {
		switch r.Method {
		case http.MethodGet:
			items, err := s.listAppearanceLibraryReferences(namespace, libraryID)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": items, "total": len(items)}})
		case http.MethodPost:
			item, err := s.uploadAppearanceLibraryReference(w, r, namespace, libraryID)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusCreated, map[string]any{"data": item})
		default:
			return mgmtMethodNotAllowed()
		}
		return nil
	}
	referenceID, err := parseCorePathID(parts[2])
	if err != nil {
		return err
	}
	if len(parts) == 4 && parts[3] == "content" {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		return s.serveAppearanceLibraryReference(w, r, namespace, libraryID, referenceID)
	}
	if len(parts) != 3 {
		return coreNotFound("appearance reference route not found")
	}
	switch r.Method {
	case http.MethodGet:
		item, found, err := s.appearanceLibraryReference(namespace, libraryID, referenceID)
		if err != nil {
			return err
		}
		if !found {
			return coreNotFound("appearance reference not found")
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": item})
	case http.MethodPut:
		var payload personaVisualReferencePayload
		fields, err := decodeCoreObject(r, personaVisualReferenceFields, "appearance reference", &payload)
		if err != nil {
			return err
		}
		item, found, err := s.updateAppearanceLibraryReference(namespace, libraryID, referenceID, payload, fields)
		if err != nil {
			return err
		}
		if !found {
			return coreNotFound("appearance reference not found")
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": item})
	case http.MethodDelete:
		deleted, err := s.deleteAppearanceLibraryReference(namespace, libraryID, referenceID)
		if err != nil {
			return err
		}
		if !deleted {
			return coreNotFound("appearance reference not found")
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"id": referenceID, "deleted": true}})
	default:
		return mgmtMethodNotAllowed()
	}
	return nil
}

func coreNotFound(message string) error {
	return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: message}
}

func appearanceReferenceContentURL(namespace, libraryID, referenceID string) string {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	return "/api/v1/appearance-libraries/" + libraryID + "/references/" + referenceID + "/content?namespace=" + url.QueryEscape(ns)
}

func (s *coreConfigStore) listAppearanceLibraries(namespace string) ([]appearanceLibrary, error) {
	rows, err := s.readOrPrimaryDB().Query(`SELECT l.id, l.namespace, l.name, l.description, l.visual_description,
		COALESCE(l.facial_anchor, ''), COALESCE(l.daily_motif_anchor, ''), COALESCE(l.video_motion_anchor, ''),
		COALESCE(l.source_persona_id, ''), l.enabled, l.created_at, l.updated_at, l.outfit_length,
		(SELECT count(*) FROM appearance_library_references r WHERE r.library_id = l.id),
		(SELECT count(*) FROM persona_appearance_libraries p WHERE p.library_id = l.id),
		COALESCE((SELECT r2.id FROM appearance_library_references r2
			WHERE r2.library_id = l.id AND r2.enabled = 1 AND r2.media_type = 'image' AND r2.category = 'identity'
			ORDER BY r2.is_primary DESC, r2.sort_order, r2.created_at LIMIT 1), '')
		FROM appearance_libraries l WHERE l.namespace = ? ORDER BY l.updated_at DESC, l.id`, namespace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]appearanceLibrary, 0)
	for rows.Next() {
		var item appearanceLibrary
		var enabled int
		var previewRefID string
		if err := rows.Scan(&item.ID, &item.Namespace, &item.Name, &item.Description, &item.VisualDescription,
			&item.FacialAnchor, &item.DailyMotifAnchor, &item.VideoMotionAnchor,
			&item.SourcePersonaID, &enabled, &item.CreatedAt, &item.UpdatedAt, &item.OutfitLength, &item.ReferenceCount, &item.PersonaCount, &previewRefID); err != nil {
			return nil, err
		}
		item.Enabled = enabled != 0
		if strings.TrimSpace(previewRefID) != "" {
			item.PreviewURL = appearanceReferenceContentURL(item.Namespace, item.ID, previewRefID)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *coreConfigStore) appearanceLibrary(namespace, id string) (appearanceLibrary, bool, error) {
	var item appearanceLibrary
	var enabled int
	var previewRefID string
	err := s.readOrPrimaryDB().QueryRow(`SELECT l.id, l.namespace, l.name, l.description, l.visual_description,
		COALESCE(l.facial_anchor, ''), COALESCE(l.daily_motif_anchor, ''), COALESCE(l.video_motion_anchor, ''),
		COALESCE(l.source_persona_id, ''), l.enabled, l.created_at, l.updated_at, l.outfit_length,
		(SELECT count(*) FROM appearance_library_references r WHERE r.library_id = l.id),
		(SELECT count(*) FROM persona_appearance_libraries p WHERE p.library_id = l.id),
		COALESCE((SELECT r2.id FROM appearance_library_references r2
			WHERE r2.library_id = l.id AND r2.enabled = 1 AND r2.media_type = 'image' AND r2.category = 'identity'
			ORDER BY r2.is_primary DESC, r2.sort_order, r2.created_at LIMIT 1), '')
		FROM appearance_libraries l WHERE l.namespace = ? AND l.id = ?`, namespace, id).Scan(
		&item.ID, &item.Namespace, &item.Name, &item.Description, &item.VisualDescription,
		&item.FacialAnchor, &item.DailyMotifAnchor, &item.VideoMotionAnchor,
		&item.SourcePersonaID, &enabled, &item.CreatedAt, &item.UpdatedAt, &item.OutfitLength, &item.ReferenceCount, &item.PersonaCount, &previewRefID)
	if errors.Is(err, sql.ErrNoRows) {
		return appearanceLibrary{}, false, nil
	}
	item.Enabled = enabled != 0
	if strings.TrimSpace(previewRefID) != "" {
		item.PreviewURL = appearanceReferenceContentURL(item.Namespace, item.ID, previewRefID)
	}
	return item, err == nil, err
}

func (s *coreConfigStore) personaAppearanceAnchors(personaID string) (facial, dailyMotif, videoMotion string) {
	if s == nil || s.db == nil || strings.TrimSpace(personaID) == "" {
		return "", "", ""
	}
	_ = s.readOrPrimaryDB().QueryRow(`
		SELECT COALESCE(l.facial_anchor, ''), COALESCE(l.daily_motif_anchor, ''), COALESCE(l.video_motion_anchor, '')
		FROM persona_appearance_libraries pal
		JOIN appearance_libraries l ON l.id = pal.library_id
		WHERE pal.persona_id = ? AND l.enabled = 1
		LIMIT 1
	`, strings.TrimSpace(personaID)).Scan(&facial, &dailyMotif, &videoMotion)
	return strings.TrimSpace(facial), strings.TrimSpace(dailyMotif), strings.TrimSpace(videoMotion)
}

func (s *coreConfigStore) appearanceLibraryPreviewURL(libraryID, namespace string) string {
	var referenceID string
	err := s.readOrPrimaryDB().QueryRow(`SELECT id FROM appearance_library_references
		WHERE library_id = ? AND enabled = 1 AND media_type = 'image' AND category = 'identity'
		ORDER BY is_primary DESC, sort_order, created_at LIMIT 1`, libraryID).Scan(&referenceID)
	if err != nil || strings.TrimSpace(referenceID) == "" {
		return ""
	}
	return appearanceReferenceContentURL(namespace, libraryID, referenceID)
}

func (s *coreConfigStore) createAppearanceLibrary(namespace string, payload appearanceLibraryPayload) (appearanceLibrary, error) {
	name := ""
	description := ""
	visualDescription := ""
	facialAnchor := ""
	dailyMotifAnchor := ""
	videoMotionAnchor := ""
	sourcePersonaID := ""
	if payload.Name != nil {
		name = strings.TrimSpace(*payload.Name)
	}
	if payload.Description != nil {
		description = strings.TrimSpace(*payload.Description)
	}
	if payload.VisualDescription != nil {
		visualDescription = strings.TrimSpace(*payload.VisualDescription)
	}
	if payload.FacialAnchor != nil {
		facialAnchor = strings.TrimSpace(*payload.FacialAnchor)
	}
	if payload.DailyMotifAnchor != nil {
		dailyMotifAnchor = strings.TrimSpace(*payload.DailyMotifAnchor)
	}
	if payload.VideoMotionAnchor != nil {
		videoMotionAnchor = strings.TrimSpace(*payload.VideoMotionAnchor)
	}
	if payload.SourcePersonaID != nil {
		sourcePersonaID = strings.TrimSpace(*payload.SourcePersonaID)
	}
	var err error
	if name, err = normalizeCoreText(name, "name", 120, true); err != nil {
		return appearanceLibrary{}, err
	}
	if description, err = normalizeCoreText(description, "description", 1000, false); err != nil {
		return appearanceLibrary{}, err
	}
	if visualDescription, err = normalizeCoreText(visualDescription, "visualDescription", 4000, false); err != nil {
		return appearanceLibrary{}, err
	}
	if facialAnchor, err = normalizeCoreText(facialAnchor, "facialAnchor", 1500, false); err != nil {
		return appearanceLibrary{}, err
	}
	if dailyMotifAnchor, err = normalizeCoreText(dailyMotifAnchor, "dailyMotifAnchor", 1500, false); err != nil {
		return appearanceLibrary{}, err
	}
	if videoMotionAnchor, err = normalizeCoreText(videoMotionAnchor, "videoMotionAnchor", 1500, false); err != nil {
		return appearanceLibrary{}, err
	}
	if sourcePersonaID != "" {
		if _, found, err := s.persona(namespace, sourcePersonaID); err != nil {
			return appearanceLibrary{}, err
		} else if !found {
			return appearanceLibrary{}, coreInvalid("source persona not found in this namespace")
		}
	}
	id, err := newCoreUUID()
	if err != nil {
		return appearanceLibrary{}, err
	}
	outfitLength, err := normalizeOutfitLength(payload.OutfitLength)
	if err != nil {
		return appearanceLibrary{}, err
	}
	enabledVal := 1
	if payload.Enabled != nil && !*payload.Enabled {
		enabledVal = 0
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = s.db.Exec(`INSERT INTO appearance_libraries
		(id, namespace, name, description, visual_description, facial_anchor, daily_motif_anchor, video_motion_anchor, source_persona_id, enabled, created_at, updated_at, outfit_length)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?)`, id, namespace, name, description, visualDescription, facialAnchor, dailyMotifAnchor, videoMotionAnchor, sourcePersonaID, enabledVal, now, now, outfitLength); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return appearanceLibrary{}, coreInvalid("appearance library name already exists")
		}
		return appearanceLibrary{}, err
	}
	item, _, err := s.appearanceLibrary(namespace, id)
	return item, err
}

func (s *coreConfigStore) updateAppearanceLibrary(namespace, id string, payload appearanceLibraryPayload, fields map[string]json.RawMessage) (appearanceLibrary, bool, error) {
	current, found, err := s.appearanceLibrary(namespace, id)
	if err != nil || !found {
		return current, found, err
	}
	if payload.Name != nil {
		if current.Name, err = normalizeCoreText(*payload.Name, "name", 120, true); err != nil {
			return current, false, err
		}
	}
	if payload.Description != nil {
		if current.Description, err = normalizeCoreText(*payload.Description, "description", 1000, false); err != nil {
			return current, false, err
		}
	}
	if payload.VisualDescription != nil {
		if current.VisualDescription, err = normalizeCoreText(*payload.VisualDescription, "visualDescription", 4000, false); err != nil {
			return current, false, err
		}
	}
	if payload.FacialAnchor != nil {
		if current.FacialAnchor, err = normalizeCoreText(*payload.FacialAnchor, "facialAnchor", 1500, false); err != nil {
			return current, false, err
		}
	}
	if payload.DailyMotifAnchor != nil {
		if current.DailyMotifAnchor, err = normalizeCoreText(*payload.DailyMotifAnchor, "dailyMotifAnchor", 1500, false); err != nil {
			return current, false, err
		}
	}
	if payload.VideoMotionAnchor != nil {
		if current.VideoMotionAnchor, err = normalizeCoreText(*payload.VideoMotionAnchor, "videoMotionAnchor", 1500, false); err != nil {
			return current, false, err
		}
	}
	if payload.Enabled != nil {
		current.Enabled = *payload.Enabled
	}
	if payload.OutfitLength != nil {
		if current.OutfitLength, err = normalizeOutfitLength(payload.OutfitLength); err != nil {
			return current, false, err
		}
	}
	if payload.SourcePersonaID != nil {
		return current, false, coreInvalid("source persona cannot be changed after library creation")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.Exec(`UPDATE appearance_libraries SET name = ?, description = ?, visual_description = ?, facial_anchor = ?, daily_motif_anchor = ?, video_motion_anchor = ?, enabled = ?, updated_at = ?, outfit_length = ?
		WHERE namespace = ? AND id = ?`, current.Name, current.Description, current.VisualDescription, current.FacialAnchor, current.DailyMotifAnchor, current.VideoMotionAnchor, boolInt(current.Enabled), now, current.OutfitLength, namespace, id)
	if err != nil {
		return current, false, err
	}
	_ = fields
	current.UpdatedAt = now
	return current, true, nil
}

func (s *coreConfigStore) deleteAppearanceLibrary(namespace, id string) (bool, error) {
	var bound int
	if err := s.db.QueryRow("SELECT count(*) FROM persona_appearance_libraries WHERE library_id = ?", id).Scan(&bound); err != nil {
		return false, err
	}
	if bound > 0 {
		return false, coreInvalid("appearance library is still assigned to a persona")
	}
	var storageNames []string
	rows, err := s.db.Query(`SELECT r.storage_name FROM appearance_library_references r
		JOIN appearance_libraries l ON l.id = r.library_id WHERE l.namespace = ? AND l.id = ?`, namespace, id)
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return false, err
		}
		storageNames = append(storageNames, name)
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	result, err := s.db.Exec("DELETE FROM appearance_libraries WHERE namespace = ? AND id = ?", namespace, id)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if count == 1 && strings.TrimSpace(s.mediaDir) != "" {
		for _, name := range storageNames {
			_ = os.Remove(filepath.Join(s.mediaDir, filepath.Base(name)))
		}
	}
	return count == 1, err
}

func (s *coreConfigStore) listAppearanceLibraryReferences(namespace, libraryID string) ([]appearanceLibraryReference, error) {
	_, found, err := s.appearanceLibrary(namespace, libraryID)
	if err != nil || !found {
		if err != nil {
			return nil, err
		}
		return nil, coreNotFound("appearance library not found")
	}
	return s.listOwnedAppearanceLibraryReferencesInNamespace(namespace, libraryID)
}

func (s *coreConfigStore) listOwnedAppearanceLibraryReferences(libraryID string) ([]appearanceLibraryReference, error) {
	return s.listOwnedAppearanceLibraryReferencesInNamespace("default", libraryID)
}

func (s *coreConfigStore) listOwnedAppearanceLibraryReferencesInNamespace(namespace, libraryID string) ([]appearanceLibraryReference, error) {
	rows, err := s.readOrPrimaryDB().Query(`SELECT id, media_type, mime_type, original_name, byte_size,
		category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at
		FROM appearance_library_references WHERE library_id = ?
		ORDER BY is_primary DESC, sort_order, created_at`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]appearanceLibraryReference, 0)
	for rows.Next() {
		item, err := scanAppearanceLibraryReference(rows, namespace, libraryID, "", true)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func scanAppearanceLibraryReference(scanner interface{ Scan(...any) error }, namespace, libraryID, sourcePersonaID string, owned bool) (appearanceLibraryReference, error) {
	var item appearanceLibraryReference
	var primary, enabled int
	err := scanner.Scan(&item.ID, &item.MediaType, &item.MimeType, &item.OriginalName, &item.ByteSize,
		&item.Category, &item.Label, &item.PromptNotes, &primary, &enabled, &item.SortOrder, &item.CreatedAt, &item.UpdatedAt)
	item.LibraryID = libraryID
	item.sourcePersonaID = sourcePersonaID
	item.owned = owned
	item.IsPrimary = primary != 0
	item.Enabled = enabled != 0
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	item.ContentURL = "/api/v1/appearance-libraries/" + libraryID + "/references/" + item.ID + "/content?namespace=" + ns
	return item, err
}

func (s *coreConfigStore) appearanceLibraryReference(namespace, libraryID, referenceID string) (appearanceLibraryReference, bool, error) {
	if _, found, err := s.appearanceLibrary(namespace, libraryID); err != nil || !found {
		return appearanceLibraryReference{}, found, err
	} else if owned, err := s.listOwnedAppearanceLibraryReferencesInNamespace(namespace, libraryID); err != nil {
		return appearanceLibraryReference{}, false, err
	} else {
		for _, item := range owned {
			if item.ID == referenceID {
				return item, true, nil
			}
		}
	}
	return appearanceLibraryReference{}, false, nil
}

func (s *coreConfigStore) updateAppearanceLibraryReference(namespace, libraryID, referenceID string, payload personaVisualReferencePayload, fields map[string]json.RawMessage) (appearanceLibraryReference, bool, error) {
	_ = fields
	item, found, err := s.appearanceLibraryReference(namespace, libraryID, referenceID)
	if err != nil || !found {
		return item, found, err
	}
	current := personaVisualReference{ID: item.ID, PersonaID: item.sourcePersonaID, MediaType: item.MediaType, MimeType: item.MimeType,
		OriginalName: item.OriginalName, ByteSize: item.ByteSize, Category: item.Category, Label: item.Label, PromptNotes: item.PromptNotes,
		IsPrimary: item.IsPrimary, Enabled: item.Enabled, SortOrder: item.SortOrder, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt}
	current, err = normalizePersonaVisualReferenceMeta(payload, current)
	if err != nil {
		return item, false, err
	}
	if current.IsPrimary && (current.MediaType != "image" || current.Category != "identity") {
		return item, false, coreInvalid("primary reference must be an identity image")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.Begin()
	if err != nil {
		return item, false, err
	}
	defer tx.Rollback()
	if current.IsPrimary {
		if _, err = tx.Exec("UPDATE appearance_library_references SET is_primary = 0, updated_at = ? WHERE library_id = ?", now, libraryID); err != nil {
			return item, false, err
		}
	}
	if _, err = tx.Exec(`UPDATE appearance_library_references SET category = ?, label = ?, prompt_notes = ?,
		is_primary = ?, enabled = ?, sort_order = ?, updated_at = ? WHERE library_id = ? AND id = ?`, current.Category,
		current.Label, current.PromptNotes, boolInt(current.IsPrimary), boolInt(current.Enabled), current.SortOrder, now, libraryID, referenceID); err != nil {
		return item, false, err
	}
	if err = tx.Commit(); err != nil {
		return item, false, err
	}
	current.UpdatedAt = now
	return appearanceLibraryReferenceFromPersona(current, namespace, libraryID, ""), true, nil
}

func appearanceLibraryReferenceFromPersona(item personaVisualReference, namespace, libraryID, sourcePersonaID string) appearanceLibraryReference {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	return appearanceLibraryReference{ID: item.ID, LibraryID: libraryID, MediaType: item.MediaType, MimeType: item.MimeType,
		OriginalName: item.OriginalName, ByteSize: item.ByteSize, Category: item.Category, Label: item.Label, PromptNotes: item.PromptNotes,
		IsPrimary: item.IsPrimary, Enabled: item.Enabled, SortOrder: item.SortOrder, ContentURL: "/api/v1/appearance-libraries/" + libraryID + "/references/" + item.ID + "/content?namespace=" + ns,
		CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt, sourcePersonaID: sourcePersonaID, owned: sourcePersonaID == ""}
}

func (s *coreConfigStore) deleteAppearanceLibraryReference(namespace, libraryID, referenceID string) (bool, error) {
	_, found, err := s.appearanceLibraryReference(namespace, libraryID, referenceID)
	if err != nil || !found {
		return found, err
	}
	var storageName string
	if err := s.db.QueryRow("SELECT storage_name FROM appearance_library_references WHERE library_id = ? AND id = ?", libraryID, referenceID).Scan(&storageName); err != nil {
		return false, err
	}
	result, err := s.db.Exec("DELETE FROM appearance_library_references WHERE library_id = ? AND id = ?", libraryID, referenceID)
	if err != nil {
		return false, err
	}
	deleted, _ := result.RowsAffected()
	if deleted == 1 && strings.TrimSpace(s.mediaDir) != "" {
		_ = os.Remove(filepath.Join(s.mediaDir, filepath.Base(storageName)))
	}
	return deleted == 1, nil
}

func (s *coreConfigStore) uploadAppearanceLibraryReference(w http.ResponseWriter, r *http.Request, namespace, libraryID string) (appearanceLibraryReference, error) {
	if strings.TrimSpace(s.mediaDir) == "" {
		return appearanceLibraryReference{}, coreInvalid("media storage is not configured")
	}
	if _, found, err := s.appearanceLibrary(namespace, libraryID); err != nil {
		return appearanceLibraryReference{}, err
	} else if !found {
		return appearanceLibraryReference{}, coreNotFound("appearance library not found")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPersonaReferenceVideoBytes+1024)
	if err := r.ParseMultipartForm(2 * 1024 * 1024); err != nil {
		return appearanceLibraryReference{}, coreInvalid("multipart form is invalid or too large")
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		return appearanceLibraryReference{}, coreInvalid("file is required")
	}
	defer file.Close()
	if header.Size <= 0 || header.Size > maxPersonaReferenceVideoBytes {
		return appearanceLibraryReference{}, coreInvalid("reference file is empty or exceeds 64 MiB")
	}
	peek := make([]byte, 512)
	read, err := io.ReadFull(file, peek)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return appearanceLibraryReference{}, coreInvalid("reference file cannot be read")
	}
	peek = peek[:read]
	headerMime := strings.ToLower(strings.TrimSpace(header.Header.Get("Content-Type")))
	detected := strings.ToLower(http.DetectContentType(peek))
	mediaType, ext := personaVisualReferenceMediaType(headerMime, detected, filepath.Ext(header.Filename), peek)
	if mediaType == "" {
		return appearanceLibraryReference{}, coreInvalid("only PNG, JPEG, WebP, MP4, or WebM references are supported")
	}
	if mediaType == "image" && header.Size > maxPersonaReferenceImageBytes {
		return appearanceLibraryReference{}, coreInvalid("image reference exceeds 12 MiB")
	}
	category := strings.TrimSpace(r.FormValue("category"))
	if category == "" {
		category = "identity"
	}
	label := strings.TrimSpace(r.FormValue("label"))
	notes := strings.TrimSpace(r.FormValue("promptNotes"))
	primary := strings.EqualFold(r.FormValue("isPrimary"), "true") || strings.EqualFold(r.FormValue("isPrimary"), "on")
	if mediaType == "video" {
		primary = false
	}
	if category, err = normalizeCoreText(category, "category", 40, true); err != nil {
		return appearanceLibraryReference{}, err
	}
	if _, ok := personaVisualReferenceCategories[category]; !ok {
		return appearanceLibraryReference{}, coreInvalid("category must be identity, style, expression, makeup, outfit, scene, or motion")
	}
	if label, err = normalizeCoreText(label, "label", 120, false); err != nil {
		return appearanceLibraryReference{}, err
	}
	if notes, err = normalizeCoreText(notes, "promptNotes", 2000, false); err != nil {
		return appearanceLibraryReference{}, err
	}
	if primary && category != "identity" {
		return appearanceLibraryReference{}, coreInvalid("primary reference must be an identity image")
	}
	if mediaType == "image" && category == "identity" && !primary {
		var imageCount int
		if err = s.db.QueryRow(`SELECT count(*) FROM appearance_library_references
			WHERE library_id = ? AND media_type = 'image' AND category = 'identity'`, libraryID).Scan(&imageCount); err != nil {
			return appearanceLibraryReference{}, err
		}
		primary = imageCount == 0
	}
	sortOrder := 0
	if raw := strings.TrimSpace(r.FormValue("sortOrder")); raw != "" {
		sortOrder, err = strconv.Atoi(raw)
		if err != nil || sortOrder < 0 || sortOrder > 100000 {
			return appearanceLibraryReference{}, coreInvalid("sortOrder must be between 0 and 100000")
		}
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return appearanceLibraryReference{}, err
	}
	id, err := randomID("appearance-ref")
	if err != nil {
		return appearanceLibraryReference{}, err
	}
	storageName := id + ext
	if err = os.MkdirAll(s.mediaDir, 0o700); err != nil {
		return appearanceLibraryReference{}, err
	}
	tmp, err := os.CreateTemp(s.mediaDir, ".appearance-ref-*.tmp")
	if err != nil {
		return appearanceLibraryReference{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err = io.CopyN(tmp, file, header.Size); err != nil && err != io.EOF {
		tmp.Close()
		return appearanceLibraryReference{}, err
	}
	if err = tmp.Chmod(0o600); err == nil {
		err = tmp.Close()
	} else {
		_ = tmp.Close()
	}
	if err != nil {
		return appearanceLibraryReference{}, err
	}
	destination := filepath.Join(s.mediaDir, storageName)
	if err = os.Rename(tmpName, destination); err != nil {
		return appearanceLibraryReference{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(destination)
		}
	}()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.Begin()
	if err != nil {
		return appearanceLibraryReference{}, err
	}
	defer tx.Rollback()
	if primary {
		if _, err = tx.Exec("UPDATE appearance_library_references SET is_primary = 0, updated_at = ? WHERE library_id = ?", now, libraryID); err != nil {
			return appearanceLibraryReference{}, err
		}
	}
	_, err = tx.Exec(`INSERT INTO appearance_library_references
		(id, library_id, media_type, mime_type, original_name, storage_name, byte_size,
		 category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`, id, libraryID, mediaType,
		mimeTypeForReference(headerMime, detected, mediaType), sanitizePersonaReferenceName(header.Filename), storageName,
		header.Size, category, label, notes, boolInt(primary), sortOrder, now, now)
	if err != nil {
		return appearanceLibraryReference{}, err
	}
	if err = tx.Commit(); err != nil {
		return appearanceLibraryReference{}, err
	}
	committed = true
	item, found, err := s.appearanceLibraryReference(namespace, libraryID, id)
	if err != nil || !found {
		return item, err
	}
	return item, nil
}

func (s *coreConfigStore) serveAppearanceLibraryReference(w http.ResponseWriter, r *http.Request, namespace, libraryID, referenceID string) error {
	if strings.TrimSpace(s.mediaDir) == "" {
		return coreNotFound("appearance reference content unavailable")
	}
	var storageName, mimeType string
	err := s.readOrPrimaryDB().QueryRow(`
		SELECT r.storage_name, r.mime_type
		FROM appearance_library_references r
		JOIN appearance_libraries l ON l.id = r.library_id
		WHERE l.namespace = ? AND r.library_id = ? AND r.id = ?
	`, namespace, libraryID, referenceID).Scan(&storageName, &mimeType)
	if errors.Is(err, sql.ErrNoRows) {
		return coreNotFound("appearance reference not found")
	}
	if err != nil {
		return err
	}
	name := filepath.Base(storageName)
	if name == "." || name == "" || name != storageName {
		return coreNotFound("appearance reference content unavailable")
	}
	root, err := os.OpenRoot(s.mediaDir)
	if err != nil {
		return coreNotFound("appearance reference content unavailable")
	}
	defer root.Close()
	file, err := root.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return coreNotFound("appearance reference content missing")
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return coreNotFound("appearance reference content unavailable")
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("ETag", fmt.Sprintf("\"%x-%x\"", info.Size(), info.ModTime().UnixNano()))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, name, info.ModTime(), file)
	return nil
}

func (s *coreConfigStore) personaAppearanceLibrary(namespace, personaID string) (appearanceLibrary, bool, error) {
	var libraryID string
	err := s.db.QueryRow(`SELECT pal.library_id FROM persona_appearance_libraries pal
		JOIN personas p ON p.id = pal.persona_id
		WHERE p.namespace = ? AND pal.persona_id = ?`, namespace, personaID).Scan(&libraryID)
	if errors.Is(err, sql.ErrNoRows) {
		return appearanceLibrary{}, false, nil
	}
	if err != nil {
		return appearanceLibrary{}, false, err
	}
	return s.appearanceLibrary(namespace, libraryID)
}

func (s *coreConfigStore) handlePersonaAppearanceLibrary(w http.ResponseWriter, r *http.Request, namespace, personaID string) error {
	if _, found, err := s.persona(namespace, personaID); err != nil {
		return err
	} else if !found {
		return coreNotFound("persona not found")
	}
	switch r.Method {
	case http.MethodGet:
		library, found, err := s.personaAppearanceLibrary(namespace, personaID)
		if err != nil {
			return err
		}
		data := map[string]any{"personaId": personaID, "libraryId": "", "library": nil}
		if found {
			data["libraryId"] = library.ID
			data["library"] = library
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": data})
		return nil
	case http.MethodPut:
		var payload struct {
			LibraryID string `json:"libraryId"`
		}
		if err := decodeJSONBody(r, &payload); err != nil {
			return err
		}
		libraryID, err := normalizeCoreText(payload.LibraryID, "libraryId", 120, true)
		if err != nil {
			return err
		}
		library, found, err := s.appearanceLibrary(namespace, libraryID)
		if err != nil {
			return err
		}
		if !found || !library.Enabled {
			return coreInvalid("appearance library is not available")
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		_, err = s.db.Exec(`INSERT INTO persona_appearance_libraries (persona_id, library_id, updated_at)
			VALUES (?, ?, ?) ON CONFLICT(persona_id) DO UPDATE SET library_id = excluded.library_id, updated_at = excluded.updated_at`, personaID, libraryID, now)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"personaId": personaID, "libraryId": library.ID, "library": library}})
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}

func (s *coreConfigStore) ensurePersonaAppearanceLibrary(namespace, personaID, personaName, visualDescription string) error {
	libraryID := "persona-appearance-" + personaID
	name := strings.TrimSpace(personaName)
	if name == "" {
		name = personaID
	}
	libraryName := name + " 默认外观库"
	var nameExists int
	if err := s.db.QueryRow(`SELECT count(*) FROM appearance_libraries WHERE namespace = ? AND name = ? AND id <> ?`, namespace, libraryName, libraryID).Scan(&nameExists); err != nil {
		return err
	}
	if nameExists > 0 {
		libraryName += " · " + personaID
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO appearance_libraries
		(id, namespace, name, description, visual_description, source_persona_id, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)`, libraryID, namespace, libraryName, "沿用角色卡已有视觉素材；可被多个角色共用。", visualDescription, personaID, now, now); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO persona_appearance_libraries (persona_id, library_id, updated_at)
		VALUES (?, ?, ?)`, personaID, libraryID, now)
	return err
}

func (s *coreConfigStore) appearanceLibraryPrimaryDataURI(personaID string) (string, error) {
	var libraryID string
	err := s.db.QueryRow(`SELECT pal.library_id FROM persona_appearance_libraries pal
		JOIN appearance_libraries l ON l.id = pal.library_id
		WHERE pal.persona_id = ? AND l.enabled = 1`, personaID).Scan(&libraryID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return s.primaryAppearanceLibraryDataURI(libraryID)
}

func (s *coreConfigStore) primaryAppearanceLibraryDataURI(libraryID string) (string, error) {
	var storageName, mimeType string
	err := s.db.QueryRow(`SELECT storage_name, mime_type FROM appearance_library_references
		WHERE library_id = ? AND enabled = 1 AND media_type = 'image' AND category = 'identity'
		ORDER BY is_primary DESC, sort_order, created_at LIMIT 1`, libraryID).Scan(&storageName, &mimeType)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return s.readReferenceDataURI(storageName, mimeType)
}

func (s *coreConfigStore) readReferenceDataURI(storageName, mimeType string) (string, error) {
	uri, _, err := s.readReferenceDataURIWithDigest(storageName, mimeType)
	return uri, err
}

func (s *coreConfigStore) readReferenceDataURIWithDigest(storageName, mimeType string) (string, string, error) {
	name := filepath.Base(storageName)
	if name == "." || name == "" || name != storageName {
		return "", "", nil
	}
	cleanDir := filepath.Clean(s.mediaDir)
	fullPath := filepath.Join(cleanDir, name)
	info, err := os.Stat(fullPath)
	if err != nil {
		return "", "", err
	}
	if !info.Mode().IsRegular() {
		return "", "", coreInvalid("primary image reference is not a regular file")
	}
	if info.Size() > maxPersonaReferenceImageBytes {
		return "", "", coreInvalid("primary image reference exceeds 12 MiB")
	}
	cacheKey := refDataURICacheKey{
		dir:      cleanDir,
		name:     name,
		mimeType: mimeType,
		size:     info.Size(),
		modTime:  info.ModTime().UnixNano(),
	}
	refDataURICacheMu.Lock()
	if cached, ok := refDataURICacheMap[cacheKey]; ok {
		refDataURICacheSeq++
		cached.lastUsed = refDataURICacheSeq
		refDataURICacheMap[cacheKey] = cached
		refDataURICacheMu.Unlock()
		return cached.dataURI, cached.digest, nil
	}
	refDataURICacheMu.Unlock()

	data, err := os.ReadFile(fullPath)
	if err != nil {
		return "", "", err
	}
	if len(data) > maxPersonaReferenceImageBytes {
		return "", "", coreInvalid("primary image reference exceeds 12 MiB")
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	uri := encodeBase64DataURI(mimeType, data)

	if len(uri) <= maxRefDataURICacheBytes/2 {
		refDataURICacheMu.Lock()
		for len(refDataURICacheMap) >= maxRefDataURICacheEntries || (refDataURICacheBytes+len(uri) > maxRefDataURICacheBytes && len(refDataURICacheMap) > 0) {
			var oldestKey refDataURICacheKey
			var oldestSeq int64
			first := true
			for k, v := range refDataURICacheMap {
				if first || v.lastUsed < oldestSeq {
					oldestKey = k
					oldestSeq = v.lastUsed
					first = false
				}
			}
			refDataURICacheBytes -= len(refDataURICacheMap[oldestKey].dataURI)
			delete(refDataURICacheMap, oldestKey)
		}
		refDataURICacheSeq++
		refDataURICacheMap[cacheKey] = refDataURICacheEntry{
			dataURI:  uri,
			digest:   digest,
			lastUsed: refDataURICacheSeq,
		}
		refDataURICacheBytes += len(uri)
		refDataURICacheMu.Unlock()
	}
	return uri, digest, nil
}

type appearanceLibrarySummary struct {
	libraryID         string
	visualDescription string
	outfitLength      string
}

func (s *coreConfigStore) resolveAppearanceSummary(personaID string) (appearanceLibrarySummary, bool) {
	var out appearanceLibrarySummary
	if s == nil || s.db == nil || strings.TrimSpace(personaID) == "" {
		return out, false
	}
	err := s.readOrPrimaryDB().QueryRow(`SELECT l.id, COALESCE(l.visual_description, ''), COALESCE(l.outfit_length, '')
		FROM persona_appearance_libraries pal
		JOIN appearance_libraries l ON l.id = pal.library_id
		WHERE pal.persona_id = ? AND l.enabled = 1
		LIMIT 1`, personaID).Scan(&out.libraryID, &out.visualDescription, &out.outfitLength)
	if err != nil {
		return out, false
	}
	return out, true
}

func (s *coreConfigStore) appearanceLibraryPrompt(personaID string) string {
	if summary, ok := s.resolveAppearanceSummary(personaID); ok && summary.libraryID != "" {
		if rows, err := s.listAppearanceLibraryReferencesForPrompt(summary.libraryID); err == nil {
			return joinAppearancePrompt(rows)
		}
	}
	return ""
}

func (s *coreConfigStore) appearanceLibraryVisualDescription(personaID, fallback string) string {
	if summary, ok := s.resolveAppearanceSummary(personaID); ok {
		return strings.TrimSpace(summary.visualDescription)
	}
	return strings.TrimSpace(fallback)
}

func (s *coreConfigStore) personaHasAppearanceLibrary(personaID string) bool {
	_, ok := s.resolveAppearanceSummary(personaID)
	return ok
}

func normalizeOutfitLength(value *string) (string, error) {
	if value == nil {
		return "auto", nil
	}
	switch *value {
	case "auto", "short", "long":
		return *value, nil
	default:
		return "", coreInvalid("outfitLength must be auto, short or long")
	}
}

func (s *coreConfigStore) appearanceLibraryOutfitLength(personaID string) string {
	if summary, ok := s.resolveAppearanceSummary(personaID); ok {
		return summary.outfitLength
	}
	return ""
}

func (s *coreConfigStore) listAppearanceLibraryReferencesForPrompt(libraryID string) ([]appearanceLibraryReference, error) {
	return s.listOwnedAppearanceLibraryReferences(libraryID)
}

func joinAppearancePrompt(items []appearanceLibraryReference) string {
	parts := make([]string, 0, 6)
	seen := make(map[string]struct{}, 6)
	for _, item := range items {
		if !item.Enabled || strings.TrimSpace(item.PromptNotes) == "" {
			continue
		}
		prefix := "身份参考"
		if item.Category == "style" || item.MediaType == "video" {
			prefix = "参考风格（仅提取动作、镜头、光线、服装和氛围，不复制人物脸部或身份）"
		}
		line := strings.TrimSpace(prefix + " / " + item.Label + ": " + item.PromptNotes)
		key := prefix + "\x00" + strings.TrimSpace(item.PromptNotes)
		if line == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		parts = append(parts, line)
		if len(parts) >= 6 {
			break
		}
	}
	return strings.Join(parts, "；")
}
