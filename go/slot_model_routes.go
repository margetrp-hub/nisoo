package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	memoryRoutePath    = "/api/v1/models/memory-route"
	effectiveSlotsPath = "/api/v1/models/effective-slots"
)

type slotModelRoute struct {
	Connection string `json:"connection"`
	Model      string `json:"model"`
	Revision   int    `json:"revision"`
}

type slotRouteTarget struct {
	ConnectionID   string
	Protocol       string
	APIBase        string
	APIKey         string
	Model          string
	TimeoutSeconds int
}

type slotRouteView struct {
	Slot      string         `json:"slot"`
	Default   slotModelRoute `json:"default"`
	Persona   slotModelRoute `json:"persona"`
	Effective slotModelRoute `json:"effective"`
	Source    string         `json:"source"` // default | persona | inherited_chat | off
	Ready     bool           `json:"ready"`
	Version   string         `json:"version"`
}

type providerCredentialPoolItem struct {
	ID            string `json:"id"`
	ConnectionID  string `json:"connectionId"`
	Label         string `json:"label"`
	CredentialRef string `json:"credentialRef"`
	Priority      int    `json:"priority"`
	Enabled       bool   `json:"enabled"`
	Configured    bool   `json:"configured"`
	CooldownUntil string `json:"cooldownUntil,omitempty"`
	LastError     string `json:"lastError,omitempty"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

// providerCredentialForConnection resolves the primary credentialRef or falls back
// to the highest-priority enabled non-cooling-down entry in provider_connection_credentials.
func (a *AgentRuntime) providerCredentialForConnection(connectionID, primaryRef string) string {
	if key := strings.TrimSpace(a.providerCredential(primaryRef)); key != "" {
		return key
	}
	if a == nil || a.configStore == nil || a.configStore.db == nil || strings.TrimSpace(connectionID) == "" {
		return ""
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rows, err := a.configStore.db.Query(
		`SELECT credential_ref, cooldown_until FROM provider_connection_credentials
		 WHERE connection_id = ? AND enabled = 1 ORDER BY priority DESC, created_at ASC`,
		strings.TrimSpace(connectionID),
	)
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var ref, cooldown string
		if rows.Scan(&ref, &cooldown) != nil {
			continue
		}
		if cooldown != "" && cooldown > now {
			continue
		}
		if key := strings.TrimSpace(a.providerCredential(ref)); key != "" {
			return key
		}
	}
	return ""
}

// markProviderCredentialCooldown cools down a specific standby key after 429/401 so
// the next key in the pool is automatically selected.
func (a *AgentRuntime) markProviderCredentialCooldown(ctx context.Context, connectionID, credRef, reason string, duration time.Duration) {
	if a == nil || a.configStore == nil || a.configStore.db == nil || connectionID == "" || credRef == "" {
		return
	}
	until := time.Now().UTC().Add(duration).Format(time.RFC3339Nano)
	_, _ = a.configStore.db.ExecContext(ctx,
		`UPDATE provider_connection_credentials SET cooldown_until=?, last_error=?, updated_at=? WHERE connection_id=? AND credential_ref=?`,
		until, truncateRunes(strings.TrimSpace(reason), 180), mgmtNow(), connectionID, credRef)
}

func (a *AgentRuntime) slotModelRoute(ctx context.Context, slot, persona string) (slotRouteView, slotRouteTarget, error) {
	v := slotRouteView{Slot: slot}
	var cfg slotRouteTarget
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return v, cfg, nil
	}
	db := a.configStore.db
	if persona != "" {
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM personas WHERE id=?)`, persona).Scan(&exists); err != nil {
			return v, cfg, err
		}
		if !exists {
			return v, cfg, mgmtNotFound("persona")
		}
	}
	rows, err := db.QueryContext(ctx,
		`SELECT scope, connection_id, model, revision FROM slot_model_routes WHERE slot=? AND (scope='' OR scope=?)`,
		slot, persona)
	if err != nil {
		return v, cfg, err
	}
	defer rows.Close()
	for rows.Next() {
		var scope string
		var row slotModelRoute
		if err := rows.Scan(&scope, &row.Connection, &row.Model, &row.Revision); err != nil {
			return v, cfg, err
		}
		if scope == "" {
			v.Default = row
		} else {
			v.Persona = row
		}
	}
	if err = rows.Err(); err != nil {
		return v, cfg, err
	}
	rows.Close()

	v.Source = "default"
	v.Effective = v.Default
	if v.Persona.Connection != "" || v.Persona.Model != "" {
		v.Source = "persona"
		if v.Persona.Connection != "" {
			v.Effective.Connection = v.Persona.Connection
		}
		if v.Persona.Model != "" {
			v.Effective.Model = v.Persona.Model
		}
	}
	ref := ""
	switch v.Effective.Connection {
	case "":
		v.Source = "inherited_chat"
		v.Ready = true
	case "off":
		v.Source = "off"
		v.Ready = false
	default:
		err = db.QueryRowContext(ctx,
			`SELECT id, protocol, api_base, credential_ref, timeout_seconds FROM provider_connections WHERE id=? AND enabled=1`,
			v.Effective.Connection).Scan(&cfg.ConnectionID, &cfg.Protocol, &cfg.APIBase, &ref, &cfg.TimeoutSeconds)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return v, cfg, err
		}
		if err == nil {
			cfg.APIKey = a.providerCredentialForConnection(cfg.ConnectionID, ref)
			cfg.Model = v.Effective.Model
			v.Ready = cfg.APIKey != "" && strings.TrimSpace(cfg.APIBase) != "" && cfg.Model != ""
		}
	}
	v.Version = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%q:%q:%q:%d:%d",
		slot, persona, v.Effective.Connection, v.Effective.Model, v.Default.Revision, v.Persona.Revision))))
	return v, cfg, nil
}

func (a *AgentRuntime) handleSlotModelRoute(w http.ResponseWriter, r *http.Request, slot string) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	persona := strings.TrimSpace(r.URL.Query().Get("personaId"))
	db := a.configStore.db
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var edit slotModelRoute
		fields, err := decodeCoreObject(r, coreFieldSet("connection", "model", "revision"), "slot route", &edit)
		if err != nil {
			return err
		}
		if fields["revision"] == nil || fields["connection"] == nil || edit.Revision < 0 || string(fields["connection"]) == "null" || string(fields["revision"]) == "null" {
			return coreInvalid("请先读取模型槽位设置。")
		}
		edit.Connection = strings.TrimSpace(edit.Connection)
		edit.Model = strings.TrimSpace(edit.Model)
		if edit.Connection == "off" || (persona == "" && edit.Connection == "") {
			edit.Model = ""
		}
		if edit.Model != "" && (!voiceModelName.MatchString(edit.Model) || sensitiveWorkText(edit.Model)) {
			return coreInvalid("请检查模型名称。")
		}
		if edit.Connection != "" && edit.Connection != "off" {
			if edit.Model == "" {
				return coreInvalid("切换连接时请同时指定模型名称。")
			}
			var enabled bool
			if err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM provider_connections WHERE id=? AND enabled=1)`, edit.Connection).Scan(&enabled); err != nil {
				return err
			}
			if !enabled {
				return coreInvalid("请先启用有效的模型连接。")
			}
		}
		res, err := db.ExecContext(ctx, `INSERT INTO slot_model_routes(slot,scope,connection_id,model,revision)
			SELECT ?,?,?,?,1 WHERE (?='' OR EXISTS(SELECT 1 FROM personas WHERE id=?))
			AND (?=0 OR EXISTS(SELECT 1 FROM slot_model_routes WHERE slot=? AND scope=? AND revision=?))
			ON CONFLICT(slot,scope) DO UPDATE SET connection_id=excluded.connection_id, model=excluded.model, revision=revision+1 WHERE revision=?`,
			slot, persona, edit.Connection, edit.Model, persona, persona, edit.Revision, slot, persona, edit.Revision, edit.Revision)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return routingConflict("模型槽位设置已变化，请重新读取。")
		}
	default:
		return mgmtMethodNotAllowed()
	}
	view, _, err := a.slotModelRoute(ctx, slot, persona)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, view)
	return nil
}

func (a *AgentRuntime) handleEffectiveModelSlots(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	persona := strings.TrimSpace(r.URL.Query().Get("personaId"))
	memView, _, err := a.slotModelRoute(ctx, "memory", persona)
	if err != nil {
		return err
	}
	sttView, _, err := a.voiceRoute(ctx, "stt", persona)
	if err != nil {
		return err
	}
	ttsView, _, err := a.voiceRoute(ctx, "tts", persona)
	if err != nil {
		return err
	}
	var chatOverride string
	if persona != "" {
		if profile, pErr := a.configStore.personaRuntimeProfile(persona); pErr == nil {
			chatOverride = strings.TrimSpace(profile.ChatEndpointID)
		}
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"personaId": persona,
		"slots": map[string]any{
			"chat": map[string]any{
				"source":   map[bool]string{true: "persona", false: "default"}[chatOverride != ""],
				"override": chatOverride,
			},
			"memory": memView,
			"stt":    sttView,
			"tts":    ttsView,
		},
	})
	return nil
}

func (a *AgentRuntime) handleProviderConnectionCredentials(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	trimmed := strings.TrimPrefix(path, "/api/v1/provider-connections/")
	connID, rest, ok := strings.Cut(trimmed, "/credentials")
	if !ok || strings.TrimSpace(connID) == "" {
		return mgmtNotFound("route")
	}
	connID, err := parseCorePathID(connID)
	if err != nil {
		return err
	}
	db := a.configStore.db
	var exists bool
	if err := db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM provider_connections WHERE id=?)`, connID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return mgmtNotFound("provider connection")
	}
	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			rows, qErr := db.QueryContext(r.Context(),
				`SELECT id, connection_id, label, credential_ref, priority, enabled, cooldown_until, last_error, created_at, updated_at
				 FROM provider_connection_credentials WHERE connection_id=? ORDER BY priority DESC, created_at ASC`, connID)
			if qErr != nil {
				return qErr
			}
			defer rows.Close()
			items := []providerCredentialPoolItem{}
			for rows.Next() {
				var it providerCredentialPoolItem
				var enabled int
				if err := rows.Scan(&it.ID, &it.ConnectionID, &it.Label, &it.CredentialRef, &it.Priority, &enabled, &it.CooldownUntil, &it.LastError, &it.CreatedAt, &it.UpdatedAt); err != nil {
					return err
				}
				it.Enabled = enabled == 1
				it.Configured = strings.TrimSpace(a.providerCredential(it.CredentialRef)) != ""
				items = append(items, it)
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"connectionId": connID, "items": items})
			return nil
		case http.MethodPost:
			var body struct {
				Label         string `json:"label"`
				CredentialRef string `json:"credentialRef"`
				Priority      int    `json:"priority"`
				Enabled       *bool  `json:"enabled"`
			}
			if _, err := decodeCoreObject(r, coreFieldSet("label", "credentialRef", "priority", "enabled"), "provider credential", &body); err != nil {
				return err
			}
			body.CredentialRef = strings.TrimSpace(body.CredentialRef)
			if !validRuntimeCredentialReference(body.CredentialRef) {
				return coreInvalid("凭据引用名称无效或属于受保护系统键。")
			}
			enabled := 1
			if body.Enabled != nil && !*body.Enabled {
				enabled = 0
			}
			id, idErr := randomID("pcred")
			if idErr != nil {
				return idErr
			}
			now := mgmtNow()
			if _, err := db.ExecContext(r.Context(),
				`INSERT INTO provider_connection_credentials(id, connection_id, label, credential_ref, priority, enabled, cooldown_until, last_error, created_at, updated_at)
				 VALUES(?, ?, ?, ?, ?, ?, '', '', ?, ?)`,
				id, connID, truncateRunes(strings.TrimSpace(body.Label), 64), body.CredentialRef, body.Priority, enabled, now, now); err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusCreated, providerCredentialPoolItem{
				ID:            id,
				ConnectionID:  connID,
				Label:         truncateRunes(strings.TrimSpace(body.Label), 64),
				CredentialRef: body.CredentialRef,
				Priority:      body.Priority,
				Enabled:       enabled == 1,
				Configured:    strings.TrimSpace(a.providerCredential(body.CredentialRef)) != "",
				CreatedAt:     now,
				UpdatedAt:     now,
			})
			return nil
		default:
			return mgmtMethodNotAllowed()
		}
	}
	if strings.HasPrefix(rest, "/") && r.Method == http.MethodDelete {
		itemID, pErr := parseCorePathID(strings.TrimPrefix(rest, "/"))
		if pErr != nil {
			return pErr
		}
		res, dErr := db.ExecContext(r.Context(), `DELETE FROM provider_connection_credentials WHERE id=? AND connection_id=?`, itemID, connID)
		if dErr != nil {
			return dErr
		}
		if _, err := mgmtDeleteResult(res, "provider credential"); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"deleted": true, "id": itemID})
		return nil
	}
	return mgmtMethodNotAllowed()
}
