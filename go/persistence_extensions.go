package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"nisoo-core/internal/sqliteutil"
)

const (
	workspaceGoalsPath             = "/api/v1/goals"
	workspaceGoalsPrefix           = "/api/v1/goals/"
	companionSideChatsPath         = "/api/v1/companion/side-chats"
	companionSideChatsPrefix       = "/api/v1/companion/side-chats/"
	companionUIPreferencesPath     = "/api/v1/companion/ui-preferences"
	companionPartialMessagePath    = "/api/v1/companion/partial-message"
	notificationsPath              = "/api/v1/notifications"
	notificationsReadPath          = "/api/v1/notifications/read"
	systemBackupsPath              = "/api/v1/system/backups"
	systemBackupsRestorePath       = "/api/v1/system/backups/restore"
	systemBackupsPrefix            = "/api/v1/system/backups/"
	uiPreferencesIntegrationID     = "ui_preferences"
	maxRetainedAutoRollingBackups  = 5
	rollingDailyBackupInterval     = 24 * time.Hour
	maxSideChatMessagesPerBranch   = 80
	maxNotificationInboxReturnRows = 100
)

const persistenceExtensionsSchemaSQL = `
CREATE TABLE IF NOT EXISTS workspace_goals (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	category TEXT NOT NULL DEFAULT 'custom',
	note TEXT NOT NULL DEFAULT '',
	done INTEGER NOT NULL DEFAULT 0,
	persona_id TEXT NOT NULL DEFAULT '',
	reminder_id TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_workspace_goals_done_updated
	ON workspace_goals(done, updated_at DESC);

CREATE TABLE IF NOT EXISTS companion_side_chats (
	id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL DEFAULT '',
	anchor_message_id TEXT NOT NULL DEFAULT '',
	anchor_role TEXT NOT NULL DEFAULT 'assistant',
	anchor_text TEXT NOT NULL DEFAULT '',
	session_title TEXT NOT NULL DEFAULT '',
	persona_id TEXT NOT NULL DEFAULT '',
	messages_json TEXT NOT NULL DEFAULT '[]',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_companion_side_chats_session_updated
	ON companion_side_chats(session_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS notification_inbox (
	id TEXT PRIMARY KEY,
	event_type TEXT NOT NULL,
	title TEXT NOT NULL DEFAULT '',
	body TEXT NOT NULL DEFAULT '',
	severity TEXT NOT NULL DEFAULT 'info',
	persona_id TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL DEFAULT '',
	data_json TEXT NOT NULL DEFAULT '{}',
	read_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_notification_inbox_created
	ON notification_inbox(created_at DESC);
`

func ensurePersistenceExtensionsSchema(db *sql.DB) error {
	if db == nil {
		return nil
	}
	if isSchemaReady(db, "persistence_extensions_v1") {
		return nil
	}
	if _, err := db.Exec(persistenceExtensionsSchemaSQL); err != nil {
		return fmt.Errorf("ensure persistence extensions schema: %w", err)
	}
	markSchemaReady(db, "persistence_extensions_v1")
	return nil
}

func randomShortID(prefix string) string {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UTC().UnixNano())
	}
	return fmt.Sprintf("%s_%d_%s", prefix, time.Now().UTC().UnixMilli(), hex.EncodeToString(raw[:]))
}

// ---------------------------------------------------------------------------
// 1. Workspace Goals (SQLite + brain_sync Brain Layer)
// ---------------------------------------------------------------------------

type workspaceGoalRecord struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Category   string `json:"category"`
	Note       string `json:"note,omitempty"`
	Done       bool   `json:"done"`
	PersonaID  string `json:"personaId,omitempty"`
	ReminderID string `json:"reminderId,omitempty"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

func normalizeGoalCategory(raw string) string {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case "health", "learning", "relationship", "finance", "career", "custom":
		return strings.TrimSpace(strings.ToLower(raw))
	default:
		return "custom"
	}
}

func (a *AgentRuntime) handleWorkspaceGoals(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return coreInvalid("database is unavailable")
	}
	db := a.configStore.db
	if err := ensurePersistenceExtensionsSchema(db); err != nil {
		return err
	}

	if path == workspaceGoalsPath {
		switch r.Method {
		case http.MethodGet:
			rows, err := db.Query(`
				SELECT id, title, category, note, done, persona_id, reminder_id, created_at, updated_at
				FROM workspace_goals
				ORDER BY done ASC, updated_at DESC
				LIMIT 500
			`)
			if err != nil {
				return err
			}
			defer rows.Close()
			items := make([]workspaceGoalRecord, 0, 16)
			for rows.Next() {
				var rec workspaceGoalRecord
				var doneInt int
				if err := rows.Scan(
					&rec.ID, &rec.Title, &rec.Category, &rec.Note, &doneInt,
					&rec.PersonaID, &rec.ReminderID, &rec.CreatedAt, &rec.UpdatedAt,
				); err != nil {
					return err
				}
				rec.Done = doneInt != 0
				items = append(items, rec)
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": items}})
			return nil

		case http.MethodPost:
			var body struct {
				ID         string                `json:"id"`
				Title      string                `json:"title"`
				Category   string                `json:"category"`
				Note       string                `json:"note"`
				Done       bool                  `json:"done"`
				PersonaID  string                `json:"personaId"`
				ReminderID string                `json:"reminderId"`
				CreatedAt  string                `json:"createdAt"`
				Items      []workspaceGoalRecord `json:"items"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
				return coreInvalid("invalid goal payload")
			}
			nowISO := time.Now().UTC().Format(time.RFC3339Nano)
			toUpsert := body.Items
			if len(toUpsert) == 0 {
				title := strings.TrimSpace(body.Title)
				if title == "" {
					return coreInvalid("goal title is required")
				}
				toUpsert = []workspaceGoalRecord{{
					ID:         strings.TrimSpace(body.ID),
					Title:      title,
					Category:   body.Category,
					Note:       body.Note,
					Done:       body.Done,
					PersonaID:  body.PersonaID,
					ReminderID: body.ReminderID,
					CreatedAt:  body.CreatedAt,
				}}
			}
			saved := make([]workspaceGoalRecord, 0, len(toUpsert))
			for _, item := range toUpsert {
				title := strings.TrimSpace(item.Title)
				if title == "" {
					continue
				}
				id := strings.TrimSpace(item.ID)
				if id == "" {
					id = randomShortID("goal")
				}
				created := strings.TrimSpace(item.CreatedAt)
				if created == "" {
					created = nowISO
				}
				cat := normalizeGoalCategory(item.Category)
				doneInt := 0
				if item.Done {
					doneInt = 1
				}
				_, err := db.Exec(`
					INSERT INTO workspace_goals (id, title, category, note, done, persona_id, reminder_id, created_at, updated_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(id) DO UPDATE SET
						title = excluded.title,
						category = excluded.category,
						note = excluded.note,
						done = excluded.done,
						persona_id = excluded.persona_id,
						reminder_id = excluded.reminder_id,
						updated_at = excluded.updated_at
				`, id, title, cat, strings.TrimSpace(item.Note), doneInt,
					strings.TrimSpace(item.PersonaID), strings.TrimSpace(item.ReminderID), created, nowISO)
				if err != nil {
					return err
				}
				saved = append(saved, workspaceGoalRecord{
					ID:         id,
					Title:      title,
					Category:   cat,
					Note:       strings.TrimSpace(item.Note),
					Done:       item.Done,
					PersonaID:  strings.TrimSpace(item.PersonaID),
					ReminderID: strings.TrimSpace(item.ReminderID),
					CreatedAt:  created,
					UpdatedAt:  nowISO,
				})
			}
			if len(body.Items) > 0 {
				writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": saved, "count": len(saved)}})
			} else if len(saved) > 0 {
				writeJSON(w, http.StatusOK, map[string]any{"data": saved[0]})
			} else {
				return coreInvalid("no valid goal provided")
			}
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}

	goalID, err := url.PathUnescape(strings.TrimPrefix(path, workspaceGoalsPrefix))
	if err != nil || strings.TrimSpace(goalID) == "" || strings.Contains(goalID, "/") {
		return mgmtNotFound("goal")
	}
	goalID = strings.TrimSpace(goalID)

	switch r.Method {
	case http.MethodPut, http.MethodPatch:
		var patch struct {
			Title    *string `json:"title"`
			Category *string `json:"category"`
			Note     *string `json:"note"`
			Done     *bool   `json:"done"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&patch); err != nil {
			return coreInvalid("invalid goal update payload")
		}
		var cur workspaceGoalRecord
		var doneInt int
		err := db.QueryRow(`
			SELECT id, title, category, note, done, persona_id, reminder_id, created_at, updated_at
			FROM workspace_goals WHERE id = ?
		`, goalID).Scan(
			&cur.ID, &cur.Title, &cur.Category, &cur.Note, &doneInt,
			&cur.PersonaID, &cur.ReminderID, &cur.CreatedAt, &cur.UpdatedAt,
		)
		if errors.Is(err, sql.ErrNoRows) {
			return mgmtNotFound("goal")
		}
		if err != nil {
			return err
		}
		cur.Done = doneInt != 0
		if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
			cur.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Category != nil {
			cur.Category = normalizeGoalCategory(*patch.Category)
		}
		if patch.Note != nil {
			cur.Note = strings.TrimSpace(*patch.Note)
		}
		if patch.Done != nil {
			cur.Done = *patch.Done
		}
		cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		nextDone := 0
		if cur.Done {
			nextDone = 1
		}
		if _, err := db.Exec(`
			UPDATE workspace_goals SET title = ?, category = ?, note = ?, done = ?, updated_at = ? WHERE id = ?
		`, cur.Title, cur.Category, cur.Note, nextDone, cur.UpdatedAt, goalID); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": cur})
		return nil

	case http.MethodDelete:
		if _, err := db.Exec(`DELETE FROM workspace_goals WHERE id = ?`, goalID); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"ok": true, "id": goalID}})
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

// ---------------------------------------------------------------------------
// 2. Companion Side Chats (SQLite + brain_sync Brain Layer)
// ---------------------------------------------------------------------------

type sideChatMessageItem struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	Text string `json:"text"`
}

type companionSideChatRecord struct {
	ID              string                `json:"id"`
	SessionID       string                `json:"sessionId"`
	AnchorMessageID string                `json:"anchorMessageId"`
	AnchorRole      string                `json:"anchorRole"`
	AnchorText      string                `json:"anchorText"`
	SessionTitle    string                `json:"sessionTitle"`
	PersonaID       string                `json:"personaId"`
	Messages        []sideChatMessageItem `json:"messages"`
	CreatedAt       string                `json:"createdAt"`
	UpdatedAt       string                `json:"updatedAt"`
}

func (a *AgentRuntime) handleCompanionSideChats(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return coreInvalid("database is unavailable")
	}
	db := a.configStore.db
	if err := ensurePersistenceExtensionsSchema(db); err != nil {
		return err
	}

	if path == companionSideChatsPath {
		switch r.Method {
		case http.MethodGet:
			sessionFilter := strings.TrimSpace(r.URL.Query().Get("sessionId"))
			var rows *sql.Rows
			var err error
			if sessionFilter != "" {
				rows, err = db.Query(`
					SELECT id, session_id, anchor_message_id, anchor_role, anchor_text, session_title, persona_id, messages_json, created_at, updated_at
					FROM companion_side_chats
					WHERE session_id = ?
					ORDER BY updated_at DESC
					LIMIT 60
				`, sessionFilter)
			} else {
				rows, err = db.Query(`
					SELECT id, session_id, anchor_message_id, anchor_role, anchor_text, session_title, persona_id, messages_json, created_at, updated_at
					FROM companion_side_chats
					ORDER BY updated_at DESC
					LIMIT 60
				`)
			}
			if err != nil {
				return err
			}
			defer rows.Close()
			items := make([]companionSideChatRecord, 0, 12)
			for rows.Next() {
				var rec companionSideChatRecord
				var msgJSON string
				if err := rows.Scan(
					&rec.ID, &rec.SessionID, &rec.AnchorMessageID, &rec.AnchorRole, &rec.AnchorText,
					&rec.SessionTitle, &rec.PersonaID, &msgJSON, &rec.CreatedAt, &rec.UpdatedAt,
				); err != nil {
					return err
				}
				_ = json.Unmarshal([]byte(msgJSON), &rec.Messages)
				if rec.Messages == nil {
					rec.Messages = []sideChatMessageItem{}
				}
				items = append(items, rec)
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": items}})
			return nil

		case http.MethodPost:
			return a.upsertCompanionSideChat(w, r, "")
		default:
			return mgmtMethodNotAllowed()
		}
	}

	chatID, err := url.PathUnescape(strings.TrimPrefix(path, companionSideChatsPrefix))
	if err != nil || strings.TrimSpace(chatID) == "" || strings.Contains(chatID, "/") {
		return mgmtNotFound("side-chat")
	}
	chatID = strings.TrimSpace(chatID)

	switch r.Method {
	case http.MethodGet:
		var rec companionSideChatRecord
		var msgJSON string
		err := db.QueryRow(`
			SELECT id, session_id, anchor_message_id, anchor_role, anchor_text, session_title, persona_id, messages_json, created_at, updated_at
			FROM companion_side_chats WHERE id = ?
		`, chatID).Scan(
			&rec.ID, &rec.SessionID, &rec.AnchorMessageID, &rec.AnchorRole, &rec.AnchorText,
			&rec.SessionTitle, &rec.PersonaID, &msgJSON, &rec.CreatedAt, &rec.UpdatedAt,
		)
		if errors.Is(err, sql.ErrNoRows) {
			return mgmtNotFound("side-chat")
		}
		if err != nil {
			return err
		}
		_ = json.Unmarshal([]byte(msgJSON), &rec.Messages)
		if rec.Messages == nil {
			rec.Messages = []sideChatMessageItem{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": rec})
		return nil

	case http.MethodPut, http.MethodPatch:
		return a.upsertCompanionSideChat(w, r, chatID)

	case http.MethodDelete:
		if _, err := db.Exec(`DELETE FROM companion_side_chats WHERE id = ?`, chatID); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"ok": true, "id": chatID}})
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) upsertCompanionSideChat(w http.ResponseWriter, r *http.Request, forcedID string) error {
	var body companionSideChatRecord
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&body); err != nil {
		return coreInvalid("invalid side-chat payload")
	}
	id := strings.TrimSpace(forcedID)
	if id == "" {
		id = strings.TrimSpace(body.ID)
	}
	if id == "" {
		id = randomShortID("side")
	}
	anchorRole := strings.TrimSpace(body.AnchorRole)
	if anchorRole != "user" && anchorRole != "assistant" {
		anchorRole = "assistant"
	}
	msgs := body.Messages
	if msgs == nil {
		msgs = []sideChatMessageItem{}
	}
	if len(msgs) > maxSideChatMessagesPerBranch {
		msgs = msgs[len(msgs)-maxSideChatMessagesPerBranch:]
	}
	msgBytes, err := json.Marshal(msgs)
	if err != nil {
		return err
	}
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	created := strings.TrimSpace(body.CreatedAt)
	if created == "" {
		created = nowISO
	}
	_, err = a.configStore.db.Exec(`
		INSERT INTO companion_side_chats (
			id, session_id, anchor_message_id, anchor_role, anchor_text,
			session_title, persona_id, messages_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			session_id = CASE WHEN excluded.session_id <> '' THEN excluded.session_id ELSE companion_side_chats.session_id END,
			anchor_message_id = CASE WHEN excluded.anchor_message_id <> '' THEN excluded.anchor_message_id ELSE companion_side_chats.anchor_message_id END,
			anchor_role = excluded.anchor_role,
			anchor_text = CASE WHEN excluded.anchor_text <> '' THEN excluded.anchor_text ELSE companion_side_chats.anchor_text END,
			session_title = CASE WHEN excluded.session_title <> '' THEN excluded.session_title ELSE companion_side_chats.session_title END,
			persona_id = CASE WHEN excluded.persona_id <> '' THEN excluded.persona_id ELSE companion_side_chats.persona_id END,
			messages_json = excluded.messages_json,
			updated_at = excluded.updated_at
	`, id, strings.TrimSpace(body.SessionID), strings.TrimSpace(body.AnchorMessageID), anchorRole,
		strings.TrimSpace(body.AnchorText), strings.TrimSpace(body.SessionTitle), strings.TrimSpace(body.PersonaID),
		string(msgBytes), created, nowISO)
	if err != nil {
		return err
	}
	body.ID = id
	body.AnchorRole = anchorRole
	body.Messages = msgs
	body.CreatedAt = created
	body.UpdatedAt = nowISO
	writeJSON(w, http.StatusOK, map[string]any{"data": body})
	return nil
}

// ---------------------------------------------------------------------------
// 3. UI Preferences Sync (stored in integration_settings['ui_preferences'])
// ---------------------------------------------------------------------------

func (a *AgentRuntime) handleCompanionUIPreferences(w http.ResponseWriter, r *http.Request) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return coreInvalid("database is unavailable")
	}
	db := a.configStore.db
	switch r.Method {
	case http.MethodGet:
		var raw, updatedAt string
		err := db.QueryRow(`SELECT config_json, updated_at FROM integration_settings WHERE id = ?`, uiPreferencesIntegrationID).Scan(&raw, &updatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"preferences": map[string]any{}, "updatedAt": ""}})
			return nil
		}
		if err != nil {
			return err
		}
		prefs := map[string]any{}
		_ = json.Unmarshal([]byte(raw), &prefs)
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"preferences": prefs, "updatedAt": updatedAt}})
		return nil

	case http.MethodPut, http.MethodPatch, http.MethodPost:
		var incoming map[string]any
		if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&incoming); err != nil {
			return coreInvalid("invalid ui preferences payload")
		}
		if nested, ok := incoming["preferences"].(map[string]any); ok {
			incoming = nested
		}
		// Whitelist non-secret UI presentation preferences only.
		allowedKeys := map[string]bool{
			"mode": true, "pack": true, "design": true, "palette": true,
			"font": true, "fontSize": true, "density": true,
			"glassVariant": true, "transparency": true, "layoutPreset": true, "motion": true,
			"bubbleAccent": true, "shellMode": true, "workAutonomyMode": true,
			"firstLaunchDismissed": true,
		}
		current := map[string]any{}
		var prevRaw string
		if err := db.QueryRow(`SELECT config_json FROM integration_settings WHERE id = ?`, uiPreferencesIntegrationID).Scan(&prevRaw); err == nil {
			_ = json.Unmarshal([]byte(prevRaw), &current)
		}
		for k, v := range incoming {
			if allowedKeys[k] {
				current[k] = v
			}
		}
		encoded, err := json.Marshal(current)
		if err != nil {
			return err
		}
		nowISO := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := db.Exec(`
			INSERT INTO integration_settings (id, config_json, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET config_json = excluded.config_json, updated_at = excluded.updated_at
		`, uiPreferencesIntegrationID, string(encoded), nowISO); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"preferences": current, "updatedAt": nowISO}})
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

// ---------------------------------------------------------------------------
// 4. Streaming Interruption Partial Message Persistence
// ---------------------------------------------------------------------------

func (a *AgentRuntime) handleCompanionPartialMessage(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return coreInvalid("database is unavailable")
	}
	var body struct {
		SessionID string `json:"sessionId"`
		PersonaID string `json:"personaId"`
		Text      string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 512<<10)).Decode(&body); err != nil {
		return coreInvalid("invalid partial message payload")
	}
	sessionID := strings.TrimSpace(body.SessionID)
	text := strings.TrimSpace(body.Text)
	if sessionID == "" || text == "" {
		return coreInvalid("sessionId and text are required")
	}
	msg, err := a.configStore.appendCompanionMessage(sessionID, "assistant", text, "interrupted", nil, nil, nil, "")
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": msg})
	return nil
}

// ---------------------------------------------------------------------------
// 5. Notification Inbox (Node-Local SQLite, 30-day retention)
// ---------------------------------------------------------------------------

type notificationInboxItem struct {
	ID        string         `json:"id"`
	EventType string         `json:"eventType"`
	Title     string         `json:"title,omitempty"`
	Body      string         `json:"body,omitempty"`
	Severity  string         `json:"severity"`
	PersonaID string         `json:"personaId,omitempty"`
	SessionID string         `json:"sessionId,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
	ReadAt    string         `json:"readAt,omitempty"`
	CreatedAt string         `json:"createdAt"`
}

func shouldPersistNotificationEvent(evt companionEvent) bool {
	switch strings.TrimSpace(evt.Type) {
	case "approval_required", "bridge_approval", "work_updated", "job_completed",
		"proactive_message", "reminder", "dev_bridge_failed", "tool_degraded",
		"rag_degraded", "memory_degraded", "error":
		return true
	default:
		return strings.EqualFold(strings.TrimSpace(evt.Severity), "warn") ||
			strings.EqualFold(strings.TrimSpace(evt.Severity), "error")
	}
}

func (a *AgentRuntime) recordNotificationInbox(evt companionEvent) {
	if a == nil || a.configStore == nil || a.configStore.db == nil || !shouldPersistNotificationEvent(evt) {
		return
	}
	db := a.configStore.db
	if err := ensurePersistenceExtensionsSchema(db); err != nil {
		return
	}
	id := strings.TrimSpace(evt.ID)
	if id == "" {
		id = randomShortID("ntf")
	}
	created := strings.TrimSpace(evt.CreatedAt)
	if created == "" {
		created = time.Now().UTC().Format(time.RFC3339Nano)
	}
	severity := strings.TrimSpace(evt.Severity)
	if severity == "" {
		severity = "info"
	}
	dataJSON := "{}"
	if len(evt.Data) > 0 {
		if b, err := json.Marshal(evt.Data); err == nil {
			dataJSON = string(b)
		}
	}
	_, _ = db.Exec(`
		INSERT OR IGNORE INTO notification_inbox (
			id, event_type, title, body, severity, persona_id, session_id, data_json, read_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, '', ?)
	`, id, strings.TrimSpace(evt.Type), strings.TrimSpace(evt.Title), strings.TrimSpace(evt.Text),
		severity, strings.TrimSpace(evt.PersonaID), strings.TrimSpace(evt.SessionID), dataJSON, created)
}

func (a *AgentRuntime) handleNotifications(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return coreInvalid("database is unavailable")
	}
	db := a.configStore.db
	if err := ensurePersistenceExtensionsSchema(db); err != nil {
		return err
	}

	if path == notificationsReadPath {
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			ID  string `json:"id"`
			All bool   `json:"all"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body)
		nowISO := time.Now().UTC().Format(time.RFC3339Nano)
		if body.All || strings.TrimSpace(body.ID) == "" {
			if _, err := db.Exec(`UPDATE notification_inbox SET read_at = ? WHERE read_at = ''`, nowISO); err != nil {
				return err
			}
		} else {
			if _, err := db.Exec(`UPDATE notification_inbox SET read_at = ? WHERE id = ? AND read_at = ''`, nowISO, strings.TrimSpace(body.ID)); err != nil {
				return err
			}
		}
		var unread int
		_ = db.QueryRow(`SELECT count(*) FROM notification_inbox WHERE read_at = ''`).Scan(&unread)
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"ok": true, "unreadCount": unread}})
		return nil
	}

	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	unreadOnly := strings.TrimSpace(r.URL.Query().Get("unreadOnly")) == "1"
	limit := 40
	if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > maxNotificationInboxReturnRows {
		limit = maxNotificationInboxReturnRows
	}
	query := `
		SELECT id, event_type, title, body, severity, persona_id, session_id, data_json, read_at, created_at
		FROM notification_inbox
	`
	if unreadOnly {
		query += ` WHERE read_at = ''`
	}
	query += ` ORDER BY created_at DESC LIMIT ?`
	rows, err := db.Query(query, limit)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := make([]notificationInboxItem, 0, 16)
	for rows.Next() {
		var item notificationInboxItem
		var dataRaw string
		if err := rows.Scan(
			&item.ID, &item.EventType, &item.Title, &item.Body, &item.Severity,
			&item.PersonaID, &item.SessionID, &dataRaw, &item.ReadAt, &item.CreatedAt,
		); err != nil {
			return err
		}
		if strings.TrimSpace(dataRaw) != "" && dataRaw != "{}" {
			_ = json.Unmarshal([]byte(dataRaw), &item.Data)
		}
		items = append(items, item)
	}
	var unread int
	_ = db.QueryRow(`SELECT count(*) FROM notification_inbox WHERE read_at = ''`).Scan(&unread)
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": items, "unreadCount": unread}})
	return nil
}

// ---------------------------------------------------------------------------
// 6. Daily Rolling SQLite VACUUM INTO Backups + Safe Pre-Open Restore
// ---------------------------------------------------------------------------

type sqliteBackupEntry struct {
	Filename  string `json:"filename"`
	Kind      string `json:"kind"` // auto | manual | pre-restore | pre-migration
	SizeBytes int64  `json:"sizeBytes"`
	SHA256    string `json:"sha256,omitempty"`
	CreatedAt string `json:"createdAt"`
}

func isValidBackupFilename(name string) bool {
	if name == "" || name != filepath.Base(name) {
		return false
	}
	if strings.ContainsAny(name, `/\:*?"<>|`) || strings.Contains(name, "..") {
		return false
	}
	return strings.HasSuffix(strings.ToLower(name), ".sqlite3")
}

func backupDirForDB(dbPath string) string {
	return filepath.Join(filepath.Dir(strings.TrimSpace(dbPath)), "backups")
}

func pendingRestorePathForDB(dbPath string) string {
	return strings.TrimSpace(dbPath) + ".pending-restore"
}

func classifyBackupKind(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasPrefix(lower, "nisoo-auto-"):
		return "auto"
	case strings.HasPrefix(lower, "nisoo-manual-"):
		return "manual"
	case strings.HasPrefix(lower, "nisoo-pre-restore-"):
		return "pre-restore"
	default:
		return "pre-migration"
	}
}

func verifySQLiteQuickCheck(path string) error {
	checkDB, err := sqliteutil.OpenReadOnly(path)
	if err != nil {
		return fmt.Errorf("open backup for verification: %w", err)
	}
	var quickResult string
	checkErr := checkDB.QueryRow("PRAGMA quick_check").Scan(&quickResult)
	_ = checkDB.Close()
	if checkErr != nil || !strings.EqualFold(strings.TrimSpace(quickResult), "ok") {
		return fmt.Errorf("backup quick_check failed (result=%q, err=%v)", quickResult, checkErr)
	}
	return nil
}

func createSQLiteBackupSnapshot(db *sql.DB, dbPath, prefix string, now time.Time) (sqliteBackupEntry, error) {
	if db == nil {
		return sqliteBackupEntry{}, coreInvalid("database is unavailable")
	}
	trimmed := strings.TrimSpace(dbPath)
	if trimmed == "" || trimmed == ":memory:" || strings.HasPrefix(strings.ToLower(trimmed), "file::memory:") {
		return sqliteBackupEntry{}, coreInvalid("in-memory database does not support file snapshots")
	}
	dir := backupDirForDB(trimmed)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return sqliteBackupEntry{}, fmt.Errorf("create backups directory: %w", err)
	}
	stamp := now.UTC().Format("20060102T150405.000Z")
	filename := fmt.Sprintf("%s-%s.sqlite3", prefix, stamp)
	targetPath := filepath.Join(dir, filename)
	escaped := strings.ReplaceAll(filepath.ToSlash(targetPath), "'", "''")
	if _, err := db.Exec("VACUUM INTO '" + escaped + "'"); err != nil {
		_ = os.Remove(targetPath)
		return sqliteBackupEntry{}, fmt.Errorf("create SQLite backup snapshot: %w", err)
	}
	if err := verifySQLiteQuickCheck(targetPath); err != nil {
		_ = os.Remove(targetPath)
		return sqliteBackupEntry{}, err
	}
	digest, sizeBytes, err := fileSHA256AndSize(targetPath)
	if err != nil {
		return sqliteBackupEntry{}, err
	}
	return sqliteBackupEntry{
		Filename:  filename,
		Kind:      classifyBackupKind(filename),
		SizeBytes: sizeBytes,
		SHA256:    digest,
		CreatedAt: now.UTC().Format(time.RFC3339),
	}, nil
}

func listSQLiteBackups(dbPath string) ([]sqliteBackupEntry, error) {
	trimmed := strings.TrimSpace(dbPath)
	if trimmed == "" || trimmed == ":memory:" {
		return []sqliteBackupEntry{}, nil
	}
	dirs := []string{
		backupDirForDB(trimmed),
		filepath.Join(filepath.Dir(trimmed), "snapshots"),
	}
	seen := map[string]bool{}
	items := make([]sqliteBackupEntry, 0, 12)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !isValidBackupFilename(entry.Name()) || seen[entry.Name()] {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			seen[entry.Name()] = true
			items = append(items, sqliteBackupEntry{
				Filename:  entry.Name(),
				Kind:      classifyBackupKind(entry.Name()),
				SizeBytes: info.Size(),
				CreatedAt: info.ModTime().UTC().Format(time.RFC3339),
			})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].CreatedAt > items[j].CreatedAt
	})
	return items, nil
}

func resolveBackupFilePath(dbPath, filename string) (string, error) {
	if !isValidBackupFilename(filename) {
		return "", coreInvalid("invalid backup filename")
	}
	for _, dir := range []string{backupDirForDB(dbPath), filepath.Join(filepath.Dir(dbPath), "snapshots")} {
		candidate := filepath.Join(dir, filename)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", mgmtNotFound("backup")
}

func pruneAutoRollingBackups(dir string, retain int) {
	if retain <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		path string
		mod  time.Time
	}
	autos := make([]item, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(strings.ToLower(e.Name()), "nisoo-auto-") || !strings.HasSuffix(strings.ToLower(e.Name()), ".sqlite3") {
			continue
		}
		if info, err := e.Info(); err == nil {
			autos = append(autos, item{path: filepath.Join(dir, e.Name()), mod: info.ModTime()})
		}
	}
	if len(autos) <= retain {
		return
	}
	sort.Slice(autos, func(i, j int) bool { return autos[i].mod.After(autos[j].mod) })
	for _, stale := range autos[retain:] {
		_ = os.Remove(stale.path)
	}
}

func ensureRollingDailyBackupAt(db *sql.DB, dbPath string, now time.Time, force bool) (string, error) {
	if db == nil {
		return "", nil
	}
	trimmed := strings.TrimSpace(dbPath)
	if trimmed == "" || trimmed == ":memory:" || strings.HasPrefix(strings.ToLower(trimmed), "file::memory:") {
		return "", nil
	}
	if _, err := os.Stat(trimmed); err != nil {
		return "", nil
	}
	dir := backupDirForDB(trimmed)
	if !force {
		if entries, err := os.ReadDir(dir); err == nil {
			var newest time.Time
			for _, e := range entries {
				if e.IsDir() || !strings.HasPrefix(strings.ToLower(e.Name()), "nisoo-auto-") || !strings.HasSuffix(strings.ToLower(e.Name()), ".sqlite3") {
					continue
				}
				if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
					newest = info.ModTime()
				}
			}
			if !newest.IsZero() && now.Sub(newest) < rollingDailyBackupInterval {
				return "", nil
			}
		}
	}
	snap, err := createSQLiteBackupSnapshot(db, trimmed, "nisoo-auto", now)
	if err != nil {
		return "", err
	}
	pruneAutoRollingBackups(dir, maxRetainedAutoRollingBackups)
	return filepath.Join(dir, snap.Filename), nil
}

func (a *AgentRuntime) maybeRunRollingDailyBackup(now time.Time) {
	if a == nil || sqliteTestFastMode || a.db == nil || a.configStore == nil {
		return
	}
	dbPath := strings.TrimSpace(a.configStore.dbPath)
	if dbPath == "" {
		return
	}
	if snapPath, err := ensureRollingDailyBackupAt(a.db, dbPath, now, false); err != nil {
		log.Printf("rolling daily backup failed: %v", err)
	} else if snapPath != "" {
		log.Printf("rolling daily SQLite backup created: %s", filepath.Base(snapPath))
	}
}

func copyFileStrict(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// maybeApplyPendingBackupRestore safely applies a staged SQLite backup BEFORE
// opening any database handles (eliminates Windows WAL file-lock errors and
// always preserves a pre-restore copy of the outgoing database).
func maybeApplyPendingBackupRestore(dbPath string) error {
	trimmed := strings.TrimSpace(dbPath)
	if trimmed == "" || trimmed == ":memory:" || strings.HasPrefix(strings.ToLower(trimmed), "file::memory:") {
		return nil
	}
	staged := pendingRestorePathForDB(trimmed)
	if _, err := os.Stat(staged); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := verifySQLiteQuickCheck(staged); err != nil {
		_ = os.Remove(staged)
		return fmt.Errorf("staged restore failed integrity check: %w", err)
	}
	if _, err := os.Stat(trimmed); err == nil {
		dir := backupDirForDB(trimmed)
		_ = os.MkdirAll(dir, 0o700)
		safety := filepath.Join(dir, fmt.Sprintf("nisoo-pre-restore-%s.sqlite3", time.Now().UTC().Format("20060102T150405.000Z")))
		if cpErr := copyFileStrict(trimmed, safety); cpErr != nil {
			return fmt.Errorf("backup current DB before restore: %w", cpErr)
		}
	}
	_ = os.Remove(trimmed + "-wal")
	_ = os.Remove(trimmed + "-shm")
	if err := os.Rename(staged, trimmed); err != nil {
		return fmt.Errorf("apply staged restore: %w", err)
	}
	_ = os.Remove(staged + ".json")
	log.Printf("nisoo: applied staged SQLite backup restore cleanly -> %s", filepath.Base(trimmed))
	return nil
}

func (a *AgentRuntime) handleSystemBackups(w http.ResponseWriter, r *http.Request, path string) error {
	if a == nil || a.db == nil {
		return coreInvalid("database is unavailable")
	}
	dbPath := ""
	if a.configStore != nil {
		dbPath = strings.TrimSpace(a.configStore.dbPath)
	}
	if dbPath == "" || dbPath == ":memory:" {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": []sqliteBackupEntry{}, "pendingRestore": false}})
		return nil
	}

	if path == systemBackupsPath {
		switch r.Method {
		case http.MethodGet:
			items, err := listSQLiteBackups(dbPath)
			if err != nil {
				return err
			}
			_, pendingErr := os.Stat(pendingRestorePathForDB(dbPath))
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
				"items":          items,
				"backupDir":      backupDirForDB(dbPath),
				"pendingRestore": pendingErr == nil,
				"retainAuto":     maxRetainedAutoRollingBackups,
			}})
			return nil

		case http.MethodPost:
			snap, err := createSQLiteBackupSnapshot(a.db, dbPath, "nisoo-manual", time.Now())
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": snap})
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}

	if path == systemBackupsRestorePath {
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			Filename string `json:"filename"`
			Confirm  bool   `json:"confirm"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			return coreInvalid("invalid restore payload")
		}
		if !body.Confirm {
			return coreInvalid("restore requires explicit confirm=true")
		}
		srcPath, err := resolveBackupFilePath(dbPath, strings.TrimSpace(body.Filename))
		if err != nil {
			return err
		}
		if err := verifySQLiteQuickCheck(srcPath); err != nil {
			return coreInvalid(fmt.Sprintf("备份文件校验未通过：%v", err))
		}
		// Immediately take a live pre-restore safety snapshot before staging.
		safety, err := createSQLiteBackupSnapshot(a.db, dbPath, "nisoo-pre-restore", time.Now())
		if err != nil {
			return fmt.Errorf("create pre-restore safety snapshot: %w", err)
		}
		staged := pendingRestorePathForDB(dbPath)
		if err := copyFileStrict(srcPath, staged); err != nil {
			return fmt.Errorf("stage restore snapshot: %w", err)
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"ok":              true,
			"stagedFilename":  filepath.Base(srcPath),
			"safetySnapshot":  safety.Filename,
			"requiresRestart": true,
		}})
		return nil
	}

	filename, err := url.PathUnescape(strings.TrimPrefix(path, systemBackupsPrefix))
	if err != nil || !isValidBackupFilename(strings.TrimSpace(filename)) {
		return mgmtNotFound("backup")
	}
	if r.Method != http.MethodDelete {
		return mgmtMethodNotAllowed()
	}
	target, err := resolveBackupFilePath(dbPath, strings.TrimSpace(filename))
	if err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"ok": true, "filename": strings.TrimSpace(filename)}})
	return nil
}
