package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// Private connection bindings live outside the portable character profile.
const transcriptionRoutePath = "/api/v1/voice/transcription-route"
const synthesisRoutePath = "/api/v1/voice/synthesis-route"
const voiceConnectionSQL = ` FROM provider_connections WHERE id=? AND enabled=1 AND protocol IN ('openai_chat_completion','openai_compatible')`

type voiceModelRoute struct {
	Connection string `json:"connection"`
	Model      string `json:"model"`
	Language   string `json:"language"`
	Voice      string `json:"voice"`
	Revision   int    `json:"revision"`
}

type voiceRouteTarget struct {
	APIBase, APIKey, Model, Language string
	TimeoutSeconds                   int
}

type voiceRouteView struct {
	Default   voiceModelRoute `json:"default"`
	Persona   voiceModelRoute `json:"persona"`
	Effective voiceModelRoute `json:"effective"`
	Source    string          `json:"source"`
	Ready     bool            `json:"ready"`
	Version   string          `json:"version"`
}

func (a *AgentRuntime) voiceRoute(ctx context.Context, slot, persona string) (voiceRouteView, voiceRouteTarget, error) {
	var v voiceRouteView
	var cfg voiceRouteTarget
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
	rows, err := db.QueryContext(ctx, `SELECT scope,connection_id,model,language,voice,revision FROM voice_model_routes WHERE slot=? AND (scope='' OR scope=?)`, slot, persona)
	if err != nil {
		return v, cfg, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var row voiceModelRoute
		if err := rows.Scan(&key, &row.Connection, &row.Model, &row.Language, &row.Voice, &row.Revision); err != nil {
			return v, cfg, err
		}
		if key == "" {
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
	if v.Persona.Connection != "" || v.Persona.Model != "" || v.Persona.Language != "" || v.Persona.Voice != "" {
		v.Source = "persona"
		if v.Persona.Connection != "" {
			v.Effective.Connection = v.Persona.Connection
		}
		if v.Persona.Model != "" {
			v.Effective.Model = v.Persona.Model
		}
		if v.Persona.Voice != "" {
			v.Effective.Voice = v.Persona.Voice
		}
		if v.Persona.Language != "" {
			v.Effective.Language = v.Persona.Language
		}
	}
	ref := ""
	switch v.Effective.Connection {
	case "":
		if v.Source == "default" {
			v.Source = "legacy"
		}
		if slot == "tts" {
			v.Source = "legacy"
			return v, cfg, nil
		}
		_, cfg.APIBase, cfg.APIKey, _, cfg.Language, cfg.TimeoutSeconds = a.resolveCompanionVoiceTarget(ctx, "openai")
	case "off":
		// Keep overrides so re-enabling the default restores them.
	default:
		err = db.QueryRowContext(ctx, `SELECT api_base,credential_ref,timeout_seconds`+voiceConnectionSQL, v.Effective.Connection).Scan(&cfg.APIBase, &ref, &cfg.TimeoutSeconds)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return v, cfg, err
		}
		if err == nil {
			cfg.APIKey = a.providerCredential(ref)
		}
	}
	if slot == "stt" && v.Effective.Model == "" {
		v.Effective.Model = "whisper-1"
	}
	cfg.Model = v.Effective.Model
	if v.Effective.Language != "" {
		cfg.Language = v.Effective.Language
	}
	if cfg.Language == "auto" {
		cfg.Language = ""
	}
	v.Effective.Language = cfg.Language
	v.Ready = cfg.APIKey != "" && strings.TrimSpace(cfg.APIBase) != ""
	if slot == "tts" {
		v.Ready = v.Ready && v.Effective.Voice != "" && cfg.Model != ""
	}
	v.Version = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%q:%q:%q:%q:%q:%q:%q:%d:%d", slot, v.Effective.Voice, persona, v.Effective.Connection, cfg.APIBase, ref, cfg.Model, cfg.Language, v.Default.Revision, v.Persona.Revision))))
	return v, cfg, nil
}

var voiceModelName = regexp.MustCompile(`^[a-zA-Z0-9_./:-]{1,120}$`)
var transcriptionLanguage = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,8})?$`)

func (a *AgentRuntime) handleVoiceRoute(w http.ResponseWriter, r *http.Request, slot string) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	persona := strings.TrimSpace(r.URL.Query().Get("personaId"))
	db := a.configStore.db
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var edit voiceModelRoute
		fields, err := decodeCoreObject(r, coreFieldSet("connection", "model", "language", "voice", "revision"), "voice route", &edit)
		if err != nil {
			return err
		}
		if fields["revision"] == nil || fields["connection"] == nil || edit.Revision < 0 || string(fields["connection"]) == "null" || string(fields["revision"]) == "null" {
			return coreInvalid("请先读取语音设置。")
		}
		edit.Connection = strings.TrimSpace(edit.Connection)
		edit.Model = strings.TrimSpace(edit.Model)
		edit.Language = strings.ToLower(strings.TrimSpace(edit.Language))
		if edit.Connection == "off" || (persona == "" && edit.Connection == "") {
			edit.Model, edit.Language, edit.Voice = "", "", ""
		}
		edit.Voice = strings.TrimSpace(edit.Voice)
		if slot == "tts" {
			if edit.Language != "" || (edit.Voice != "" && (!voiceModelName.MatchString(edit.Voice) || sensitiveWorkText(edit.Voice))) {
				return coreInvalid("请检查音色 ID。")
			}
			if edit.Connection != "" && edit.Connection != "off" && (edit.Model == "" || edit.Voice == "") {
				return coreInvalid("切换朗读连接时请同时指定兼容的模型和音色。")
			}
		} else if edit.Voice != "" {
			return coreInvalid("转写不使用音色。")
		}
		if (edit.Model != "" && (!voiceModelName.MatchString(edit.Model) || sensitiveWorkText(edit.Model))) || (edit.Language != "" && edit.Language != "auto" && !transcriptionLanguage.MatchString(edit.Language)) {
			return coreInvalid("请检查模型名称或语言代码。")
		}
		if edit.Connection != "" && edit.Connection != "off" {
			var enabled bool
			if err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1`+voiceConnectionSQL+`)`, edit.Connection).Scan(&enabled); err != nil {
				return err
			}
			if !enabled {
				return coreInvalid("请先启用兼容的语音连接。")
			}
		}
		// Keep the empty row as a revision tombstone after restoring inheritance.
		res, err := db.ExecContext(ctx, `INSERT INTO voice_model_routes(slot,scope,connection_id,model,language,voice,revision)
 SELECT ?,?,?,?,?,?,1 WHERE (?='' OR EXISTS(SELECT 1 FROM personas WHERE id=?))
 AND (?=0 OR EXISTS(SELECT 1 FROM voice_model_routes WHERE slot=? AND scope=? AND revision=?))
 ON CONFLICT(slot,scope) DO UPDATE SET connection_id=excluded.connection_id,model=excluded.model,
 language=excluded.language,voice=excluded.voice,revision=revision+1 WHERE revision=?`,
			slot, persona, edit.Connection, edit.Model, edit.Language, edit.Voice, persona, persona, edit.Revision, slot, persona, edit.Revision, edit.Revision)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return routingConflict("语音设置已变化，请重新读取。")
		}
	default:
		return mgmtMethodNotAllowed()
	}
	v, _, err := a.voiceRoute(ctx, slot, persona)
	if err != nil {
		return err
	}
	mgmtWriteData(w, 200, v)
	return nil
}
