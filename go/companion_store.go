package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const partySchemaSQL = `CREATE TABLE IF NOT EXISTS companion_party_rounds (
  id INTEGER PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES companion_sessions(id) ON DELETE CASCADE,
  room TEXT NOT NULL,
  user_text TEXT NOT NULL,
  images TEXT NOT NULL,
  reply TEXT NOT NULL,
  turns TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_party_room ON companion_party_rounds(room,id);
CREATE INDEX IF NOT EXISTS idx_party_session ON companion_party_rounds(session_id);

`

const companionSchemaSQL = `
CREATE TABLE IF NOT EXISTS companion_sessions (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL,
  project_id TEXT NOT NULL DEFAULT '',
  engine_id TEXT NOT NULL DEFAULT '',
  native_thread_id TEXT NOT NULL DEFAULT '',
  is_ephemeral INTEGER NOT NULL DEFAULT 0 CHECK (is_ephemeral IN (0, 1)),
  mode TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  style_id TEXT NOT NULL DEFAULT '',
  pinned INTEGER NOT NULL DEFAULT 0 CHECK (pinned IN (0, 1)),
  bubble_mode INTEGER NOT NULL DEFAULT 1 CHECK (bubble_mode IN (0, 1)),
  auto_tts INTEGER NOT NULL DEFAULT 0 CHECK (auto_tts IN (0, 1)),
  message_count INTEGER NOT NULL DEFAULT 0 CHECK (message_count >= 0),
  last_message_preview TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_companion_sessions_order
  ON companion_sessions(pinned DESC, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_companion_sessions_persona_order
  ON companion_sessions(persona_id, pinned DESC, updated_at DESC);

CREATE TABLE IF NOT EXISTS companion_messages (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES companion_sessions(id) ON DELETE CASCADE,
  role TEXT NOT NULL,
  content TEXT NOT NULL DEFAULT '',
  mood TEXT NOT NULL DEFAULT '',
  segments_json TEXT NOT NULL DEFAULT '[]',
  images_json TEXT NOT NULL DEFAULT '[]',
  attachments_json TEXT NOT NULL DEFAULT '[]',
  audio_url TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_companion_messages_session_created
  ON companion_messages(session_id, created_at ASC);

CREATE INDEX IF NOT EXISTS idx_companion_messages_created
  ON companion_messages(created_at DESC);

CREATE TABLE IF NOT EXISTS custom_reply_styles (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  tagline TEXT NOT NULL DEFAULT '',
  best_for TEXT NOT NULL DEFAULT '',
  prompt TEXT NOT NULL,
  example_reply TEXT NOT NULL DEFAULT '',
  warmth INTEGER NOT NULL DEFAULT 70,
  brevity INTEGER NOT NULL DEFAULT 65,
  catchphrases_json TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS relationship_memories (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL DEFAULT '',
  category TEXT NOT NULL DEFAULT 'preference',
  title TEXT NOT NULL,
  content TEXT NOT NULL,
  importance INTEGER NOT NULL DEFAULT 3 CHECK (importance BETWEEN 1 AND 5),
  pinned INTEGER NOT NULL DEFAULT 0 CHECK (pinned IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_relationship_memories_lookup
  ON relationship_memories(persona_id, pinned DESC, importance DESC, updated_at DESC);

CREATE TABLE IF NOT EXISTS companion_persona_voices (
  persona_id TEXT PRIMARY KEY,
  engine TEXT NOT NULL DEFAULT 'edge',
  voice_id TEXT NOT NULL DEFAULT '',
  rate TEXT NOT NULL DEFAULT '+0%',
  pitch TEXT NOT NULL DEFAULT '+0Hz',
  style_prompt TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS companion_reminders (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL DEFAULT '',
  session_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL,
  trigger_at TEXT NOT NULL,
  repeat_rule TEXT NOT NULL DEFAULT '',
  quiet_respect INTEGER NOT NULL DEFAULT 1 CHECK (quiet_respect IN (0, 1)),
  status TEXT NOT NULL DEFAULT 'pending',
  last_fired_at TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_companion_reminders_due
  ON companion_reminders(status, trigger_at);

CREATE TABLE IF NOT EXISTS persona_stickers (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL DEFAULT '*',
  emotion TEXT NOT NULL DEFAULT 'happy',
  label TEXT NOT NULL DEFAULT '',
  tags_json TEXT NOT NULL DEFAULT '[]',
  storage_name TEXT NOT NULL,
  mime_type TEXT NOT NULL DEFAULT 'image/png',
  source TEXT NOT NULL DEFAULT 'curated',
  usage_count INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_persona_stickers_lookup
  ON persona_stickers(persona_id, emotion, enabled);

CREATE TABLE IF NOT EXISTS group_slang_lexicon (
  id TEXT PRIMARY KEY,
  group_ref TEXT NOT NULL,
  term TEXT NOT NULL,
  meaning TEXT NOT NULL,
  example TEXT NOT NULL DEFAULT '',
  hit_count INTEGER NOT NULL DEFAULT 1,
  status TEXT NOT NULL DEFAULT 'active',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_group_slang_unique
  ON group_slang_lexicon(group_ref, term);

CREATE INDEX IF NOT EXISTS idx_group_slang_lookup
  ON group_slang_lexicon(group_ref, status, hit_count DESC, updated_at DESC);

CREATE TABLE IF NOT EXISTS companion_core_blocks (
  persona_id TEXT NOT NULL DEFAULT '',
  block_key TEXT NOT NULL,
  content TEXT NOT NULL DEFAULT '',
  content_cipher BLOB,
  version INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (persona_id, block_key)
);

CREATE TABLE IF NOT EXISTS companion_reflection_logs (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL DEFAULT '',
  run_date TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  before_json TEXT NOT NULL DEFAULT '[]',
  after_json TEXT NOT NULL DEFAULT '[]',
  before_cipher BLOB,
  after_cipher BLOB,
  status TEXT NOT NULL DEFAULT 'completed',
  created_at TEXT NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_companion_reflection_date
  ON companion_reflection_logs(persona_id, run_date);

CREATE TABLE IF NOT EXISTS companion_space_settings (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  experience_mode TEXT NOT NULL DEFAULT 'companion',
  workspace_dir TEXT NOT NULL DEFAULT '',
  foreground_sense_enabled INTEGER NOT NULL DEFAULT 0 CHECK (foreground_sense_enabled IN (0, 1)),
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS persona_preset_videos (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL DEFAULT '*',
  title TEXT NOT NULL DEFAULT '',
  scene TEXT NOT NULL DEFAULT 'showcase',
  triggers_json TEXT NOT NULL DEFAULT '[]',
  tags_json TEXT NOT NULL DEFAULT '[]',
  storage_name TEXT NOT NULL,
  mime_type TEXT NOT NULL DEFAULT 'video/mp4',
  caption TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT 'curated',
  usage_count INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_persona_preset_videos_persona
  ON persona_preset_videos(persona_id, enabled, usage_count);

CREATE TABLE IF NOT EXISTS persona_preset_photos (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL DEFAULT '*',
  title TEXT NOT NULL DEFAULT '',
  scene TEXT NOT NULL DEFAULT 'portrait',
  triggers_json TEXT NOT NULL DEFAULT '[]',
  tags_json TEXT NOT NULL DEFAULT '[]',
  storage_name TEXT NOT NULL,
  mime_type TEXT NOT NULL DEFAULT 'image/jpeg',
  caption TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT 'curated',
  usage_count INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_persona_preset_photos_persona
  ON persona_preset_photos(persona_id, enabled, usage_count);

CREATE TABLE IF NOT EXISTS persona_preset_songs (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL DEFAULT '*',
  title TEXT NOT NULL DEFAULT '',
  artist TEXT NOT NULL DEFAULT '',
  style TEXT NOT NULL DEFAULT 'douyin',
  triggers_json TEXT NOT NULL DEFAULT '[]',
  tags_json TEXT NOT NULL DEFAULT '[]',
  storage_name TEXT NOT NULL,
  mime_type TEXT NOT NULL DEFAULT 'audio/mpeg',
  caption TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT 'upload',
  usage_count INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_persona_preset_songs_persona
  ON persona_preset_songs(persona_id, enabled, usage_count);
`

func ensureCompanionIndexesV2(db *sql.DB) error {
	if db == nil || isSchemaReady(db, "companion_indexes_v2") {
		return nil
	}
	if err := ensureRuntimeColumn(db, "relationship_memories", "title_hash", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "companion_reflection_logs", "before_cipher", "BLOB"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "companion_reflection_logs", "after_cipher", "BLOB"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "companion_sessions", "project_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_companion_sessions_persona_order
		  ON companion_sessions(persona_id, pinned DESC, updated_at DESC);
		CREATE INDEX IF NOT EXISTS idx_relationship_memories_persona_cat
		  ON relationship_memories(persona_id, category, valid_until, updated_at DESC);
		CREATE INDEX IF NOT EXISTS idx_relationship_memories_title_hash
		  ON relationship_memories(persona_id, category, valid_until, title_hash, updated_at DESC);
		CREATE INDEX IF NOT EXISTS idx_companion_messages_created
		  ON companion_messages(created_at DESC);
	`); err != nil {
		return err
	}
	markSchemaReady(db, "companion_indexes_v2")
	return nil
}

func ensureCompanionSessionsV3(db *sql.DB) error {
	if db == nil || isSchemaReady(db, "companion_sessions_v3") {
		return nil
	}
	for _, col := range [][2]string{
		{"project_id", "TEXT NOT NULL DEFAULT ''"},
		{"engine_id", "TEXT NOT NULL DEFAULT ''"},
		{"native_thread_id", "TEXT NOT NULL DEFAULT ''"},
		{"is_ephemeral", "INTEGER NOT NULL DEFAULT 0"},
		{"mode", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := ensureRuntimeColumn(db, "companion_sessions", col[0], col[1]); err != nil {
			return err
		}
	}
	_, _ = db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_companion_sessions_engine_order
		  ON companion_sessions(engine_id, updated_at DESC);
		CREATE INDEX IF NOT EXISTS idx_companion_sessions_project_order
		  ON companion_sessions(project_id, updated_at DESC);
	`)
	markSchemaReady(db, "companion_sessions_v3")
	return nil
}

func ensureCompanionSchema(db *sql.DB) error {
	if db == nil {
		return nil
	}
	if !isSchemaReady(db, "party_history_v1") {
		if _, err := db.Exec(partySchemaSQL); err != nil {
			return err
		}
		markSchemaReady(db, "party_history_v1")
	}
	if isSchemaReady(db, "companion_schema") {
		if !isSchemaReady(db, "companion_vault_hydrated") {
			if _, err := db.Exec(vaultSchemaSQL); err == nil {
				hydrateVaultEnvOnStartup(db, "")
				markSchemaReady(db, "companion_vault_hydrated")
			}
		}
		if err := ensureCompanionIndexesV2(db); err != nil {
			return err
		}
		if err := ensureCompanionSessionsV3(db); err != nil {
			return err
		}
		if err := ensurePersistenceExtensionsSchema(db); err != nil {
			return err
		}
		if !isSchemaReady(db, "aqi_full_migration_v2") {
			migrateLegacyPrimaryPersonaToAqi(db)
			migrateLegacyPrimaryPersonaToAqiV2(db)
			markSchemaReady(db, "aqi_full_migration_v2")
		}
		// Databases created before the aqi retirement take this early-return
		// path; the retire migration is marker-idempotent, so run it here
		// too or upgraded installs keep aqi as foreground forever.
		migrateRetireAqiKeepUserPartners(db)
		return nil
	}
	if _, err := db.Exec(companionSchemaSQL); err != nil {
		return err
	}
	if _, err := db.Exec(homesteadSchemaSQL); err != nil {
		return err
	}
	if _, err := db.Exec(vaultSchemaSQL); err != nil {
		return err
	}
	for _, col := range [][2]string{
		{"valid_from", "TEXT NOT NULL DEFAULT ''"},
		{"valid_until", "TEXT NOT NULL DEFAULT ''"},
		{"superseded_by", "TEXT NOT NULL DEFAULT ''"},
		{"entities_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"title_cipher", "BLOB"},
		{"content_cipher", "BLOB"},
		{"title_hash", "TEXT NOT NULL DEFAULT ''"},
		{"salience_score", "REAL NOT NULL DEFAULT 1.0"},
		{"last_recalled_at", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := ensureRuntimeColumn(db, "relationship_memories", col[0], col[1]); err != nil {
			return err
		}
	}
	for _, col := range [][2]string{
		{"style_prompt", "TEXT NOT NULL DEFAULT ''"},
		{"gemini_voice", "TEXT NOT NULL DEFAULT ''"},
		{"fish_voice", "TEXT NOT NULL DEFAULT ''"},
		{"grok_voice", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := ensureRuntimeColumn(db, "companion_persona_voices", col[0], col[1]); err != nil {
			return err
		}
	}
	for _, col := range [][2]string{
		{"selective_logic", "TEXT NOT NULL DEFAULT 'and_any'"},
		{"scan_depth", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := ensureRuntimeColumn(db, "worldbook_entries", col[0], col[1]); err != nil {
			return err
		}
	}
	if err := ensureRuntimeColumn(db, "companion_messages", "inner_thought", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "personas", "foreground_active", "INTEGER NOT NULL DEFAULT 1"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "personas", "lifecycle_tier", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "personas", "invited_by", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "personas", "invited_session_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "personas", "preferred_engine", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "personas", "source_kind", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "personas", "memory_scope", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "personas", "permission_level", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensureRuntimeColumn(db, "companion_messages", "tool_steps_json", "TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return err
	}
	if err := ensureCompanionIndexesV2(db); err != nil {
		return err
	}
	if err := ensureCompanionSessionsV3(db); err != nil {
		return err
	}
	if err := ensurePersistenceExtensionsSchema(db); err != nil {
		return err
	}
	migrateLegacyPrimaryPersonaToAqi(db)
	migrateLegacyPrimaryPersonaToAqiV2(db)
	migrateSingleCompanionForegroundDefault(db)
	migrateRetireAqiKeepUserPartners(db)
	hydrateVaultEnvOnStartup(db, "")
	markSchemaReady(db, "companion_vault_hydrated")
	markSchemaReady(db, "companion_schema")
	markSchemaReady(db, "aqi_full_migration_v2")
	return nil
}

// migrateSingleCompanionForegroundDefault runs once per database so fresh installs
// and upgrades default to only activating the canonical companion `aqi` (阿栖) in the
// foreground while keeping immature built-in template personas archived (zero data deleted).
func migrateSingleCompanionForegroundDefault(db *sql.DB) {
	if db == nil {
		return
	}
	const markerID = "nisoo_single_companion_foreground_v1"
	var markerCount int
	if err := db.QueryRow(`SELECT count(*) FROM integration_settings WHERE id = ?`, markerID).Scan(&markerCount); err == nil && markerCount > 0 {
		return
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)

	// Archive immature built-in seed/template personas from foreground without deleting any row, memory, voice or session.
	_, _ = db.Exec(`
		UPDATE personas
		SET foreground_active = 0
		WHERE id <> 'aqi'
		  AND lower(id) IN (
			'doubao','xiaoman','su-wan','xia-xingye','lin-zhixia','shen-qinghan',
			'chen-jianan','bai-luowei','taotaonai','zero-cyber','gu-yan','lu-yao',
			'kmei','qwen','glm','grok','cmei','gmei','hajimi','dafeiyu'
		  )
		  AND (creator IN ('erdai-curated','kingboss','') OR source_format IN ('native','archetype'))
	`)
	_, _ = db.Exec(`UPDATE personas SET foreground_active = 1 WHERE id = 'aqi'`)
	_, _ = db.Exec(`
		UPDATE runtime_config
		SET active_persona_id = 'aqi', updated_at = ?
		WHERE id = 1
		  AND EXISTS (SELECT 1 FROM personas WHERE id = 'aqi')
		  AND (active_persona_id IS NULL OR trim(active_persona_id) = '')
	`, nowISO)
	_, _ = db.Exec(
		`INSERT OR IGNORE INTO integration_settings (id, config_json, updated_at) VALUES (?, '{"applied":true}', ?)`,
		markerID, nowISO,
	)
}

// migrateRetireAqiKeepUserPartners runs once per database to retire the legacy built-in
// `aqi` (阿栖) persona from active foreground without deleting historical records.
// If the user already has a locally imported/custom partner (such as `hajimi`), it
// becomes the active primary partner automatically; otherwise active_persona_id clears
// so fresh installs start clean and invite/import their own first partner.
func migrateRetireAqiKeepUserPartners(db *sql.DB) {
	if db == nil {
		return
	}
	const markerID = "nisoo_retire_aqi_default_v1"
	var markerCount int
	if err := db.QueryRow(`SELECT count(*) FROM integration_settings WHERE id = ?`, markerID).Scan(&markerCount); err == nil && markerCount > 0 {
		// Self-heal installs where seeding re-activated aqi after the
		// retirement already ran: active points at an archived persona.
		// A user who deliberately re-selects aqi un-archives it, so this
		// condition does not fight a real choice.
		var stale int
		_ = db.QueryRow(`
			SELECT count(*) FROM runtime_config rc
			JOIN personas p ON p.id = rc.active_persona_id
			WHERE rc.id = 1 AND rc.active_persona_id = 'aqi' AND p.lifecycle_tier = 'archived'
		`).Scan(&stale)
		if stale == 0 {
			return
		}
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)

	// Retire built-in aqi from foreground (preserving any historical sessions/memories intact).
	_, _ = db.Exec(`
		UPDATE personas
		SET foreground_active = 0, lifecycle_tier = 'archived', updated_at = ?
		WHERE id = 'aqi'
		  AND (creator IN ('erdai-curated','kingboss','') OR source_format IN ('native','archetype'))
	`, nowISO)

	// Pick an existing user-owned / imported foreground partner (preferring hajimi if imported/active).
	var nextPrimary string
	_ = db.QueryRow(`
		SELECT id FROM personas
		WHERE namespace = 'default'
		  AND id <> 'aqi'
		  AND lower(id) NOT IN ('doubao','doubao-ai','qwen','glm','grok','cmei','gmei','kmei')
		  AND (
			COALESCE(foreground_active, 0) = 1
			OR source_format IN ('partner_invite','conversational_create','sillytavern','card_v2','import')
			OR lower(id) = 'hajimi'
		  )
		ORDER BY
			CASE WHEN lower(id) = 'hajimi' THEN 0 ELSE 1 END,
			CASE WHEN COALESCE(foreground_active, 0) = 1 THEN 0 ELSE 1 END,
			updated_at DESC
		LIMIT 1
	`).Scan(&nextPrimary)
	nextPrimary = strings.TrimSpace(nextPrimary)

	if nextPrimary != "" {
		_, _ = db.Exec(`
			UPDATE personas
			SET foreground_active = 1, lifecycle_tier = 'primary', updated_at = ?
			WHERE namespace = 'default' AND id = ?
		`, nowISO, nextPrimary)
		_, _ = db.Exec(`
			UPDATE runtime_config
			SET active_persona_id = ?, updated_at = ?
			WHERE id = 1 AND (active_persona_id IS NULL OR trim(active_persona_id) = '' OR active_persona_id = 'aqi')
		`, nextPrimary, nowISO)
	} else {
		_, _ = db.Exec(`
			UPDATE runtime_config
			SET active_persona_id = NULL, updated_at = ?
			WHERE id = 1 AND active_persona_id = 'aqi'
		`, nowISO)
	}

	_, _ = db.Exec(
		`INSERT OR IGNORE INTO integration_settings (id, config_json, updated_at) VALUES (?, '{"applied":true}', ?)`,
		markerID, nowISO,
	)
}

// migrateLegacyPrimaryPersonaToAqi upgrades legacy primary persona rows into the canonical `aqi` (阿栖) identity cleanly.
func migrateLegacyPrimaryPersonaToAqi(db *sql.DB) {
	if db == nil {
		return
	}
	const legacyID = "xia-" + "tingwan"
	var hasLegacy, hasLegacyBond, hasLegacyRoom int
	_ = db.QueryRow(`SELECT count(*) FROM personas WHERE id = ?`, legacyID).Scan(&hasLegacy)
	_ = db.QueryRow(`SELECT count(*) FROM companion_persona_bonds WHERE persona_id = ?`, legacyID).Scan(&hasLegacyBond)
	_ = db.QueryRow(`SELECT count(*) FROM companion_homestead_rooms WHERE persona_id = ?`, legacyID).Scan(&hasLegacyRoom)
	if hasLegacy == 0 && hasLegacyBond == 0 && hasLegacyRoom == 0 {
		return
	}

	var hasAqi int
	_ = db.QueryRow(`SELECT count(*) FROM personas WHERE id = 'aqi'`).Scan(&hasAqi)
	if hasLegacy > 0 && hasAqi == 0 {
		_, _ = db.Exec(`UPDATE personas SET id = 'aqi', name = '阿栖' WHERE id = ?`, legacyID)
	} else if hasLegacy > 0 && hasAqi > 0 {
		_, _ = db.Exec(`DELETE FROM personas WHERE id = ?`, legacyID)
	}
	_, _ = db.Exec(`UPDATE personas SET name = '阿栖', description = replace(description, '阿棠', '阿栖'), system_prompt = replace(system_prompt, '阿棠', '阿栖'), expression_prompt = replace(expression_prompt, '阿棠', '阿栖') WHERE id = 'aqi'`)

	for _, tbl := range []string{
		"persona_bindings", "persona_traits", "persona_samples", "persona_worldbook_links",
		"persona_appearance_bindings", "persona_runtime_profiles", "companion_sessions",
		"relationship_memories", "companion_persona_voices", "companion_reminders",
		"persona_stickers", "preset_photos", "preset_videos", "preset_songs",
		"memories", "relationships", "runs",
	} {
		_, _ = db.Exec(`UPDATE OR IGNORE `+tbl+` SET persona_id = 'aqi' WHERE persona_id = ?`, legacyID)
		_, _ = db.Exec(`DELETE FROM `+tbl+` WHERE persona_id = ?`, legacyID)
	}
	_, _ = db.Exec(`UPDATE OR IGNORE companion_persona_bonds SET persona_id = 'aqi' WHERE persona_id = ?`, legacyID)
	_, _ = db.Exec(`DELETE FROM companion_persona_bonds WHERE persona_id = ?`, legacyID)
	_, _ = db.Exec(`UPDATE OR IGNORE companion_homestead_rooms SET persona_id = 'aqi', room_name = replace(room_name, '阿棠', '阿栖') WHERE persona_id = ?`, legacyID)
	_, _ = db.Exec(`DELETE FROM companion_homestead_rooms WHERE persona_id = ?`, legacyID)
	_, _ = db.Exec(`UPDATE OR IGNORE companion_homestead_unlocks SET persona_id = 'aqi' WHERE persona_id = ?`, legacyID)
	_, _ = db.Exec(`DELETE FROM companion_homestead_unlocks WHERE persona_id = ?`, legacyID)
}

// migrateLegacyPrimaryPersonaToAqiV2 repairs all cross-table references left behind after renaming the primary persona to `aqi`:
// 1) voice_policy / grok_policy ttsPersonaIds whitelist so `aqi` can emit TTS speech;
// 2) appearance_libraries + appearance_library_references + persona_appearance_libraries so `aqi` retains her identity/anime reference images without altering physical storage filenames;
// 3) persona_preset_photos / videos / songs / stickers / worldbook entries / voice style prompt;
// 4) disables dead temporary Colab Quick Tunnel connections if still marked enabled.
func migrateLegacyPrimaryPersonaToAqiV2(db *sql.DB) {
	if db == nil {
		return
	}
	const legacyID = "xia-" + "tingwan"
	const legacyLibID = "persona-appearance-" + legacyID
	const newLibID = "persona-appearance-aqi"
	nowISO := time.Now().UTC().Format(time.RFC3339)

	// 1. 修复 integration_settings 中的语音角色白名单 (voice_policy / grok_policy 等)
	_, _ = db.Exec(
		`UPDATE integration_settings SET config_json = replace(config_json, ?, '"aqi"'), updated_at = ? WHERE config_json LIKE ?`,
		`"`+legacyID+`"`, nowISO, `%`+legacyID+`%`,
	)

	// 2. 修复外观库与生图参考底图绑定（保持 storage_name 磁盘物理文件名不变，防止图片 404）
	var hasLegacyLib, hasNewLib, hasAqiPersona int
	_ = db.QueryRow(`SELECT count(*) FROM appearance_libraries WHERE id = ?`, legacyLibID).Scan(&hasLegacyLib)
	_ = db.QueryRow(`SELECT count(*) FROM appearance_libraries WHERE id = ?`, newLibID).Scan(&hasNewLib)
	_ = db.QueryRow(`SELECT count(*) FROM personas WHERE id = 'aqi'`).Scan(&hasAqiPersona)

	if hasLegacyLib > 0 {
		var srcPID any
		if hasAqiPersona > 0 {
			srcPID = "aqi"
		}
		if hasNewLib == 0 {
			// 临时关闭外键约束或先复制父记录再迁移子表引用，确保 appearance_library_references 不丢
			_, _ = db.Exec(`
				INSERT INTO appearance_libraries
				  (id, namespace, name, description, visual_description, source_persona_id, enabled, created_at, updated_at, outfit_length, facial_anchor, daily_motif_anchor, video_motion_anchor)
				SELECT ?, namespace,
				       replace(replace(name, '阿棠', '阿栖'), '夏听晚', '阿栖'),
				       replace(replace(description, '夏听晚', '阿栖'), '阿棠', '阿栖'),
				       visual_description, ?, enabled, created_at, ?, outfit_length, facial_anchor, daily_motif_anchor, video_motion_anchor
				FROM appearance_libraries WHERE id = ?
			`, newLibID, srcPID, nowISO, legacyLibID)
			_, _ = db.Exec(`
				UPDATE appearance_library_references
				SET library_id = ?,
				    label = replace(replace(label, '阿棠', '阿栖'), '夏听晚', '阿栖'),
				    updated_at = ?
				WHERE library_id = ?
			`, newLibID, nowISO, legacyLibID)
			_, _ = db.Exec(`DELETE FROM appearance_libraries WHERE id = ?`, legacyLibID)
			hasNewLib = 1
		} else {
			_, _ = db.Exec(`UPDATE appearance_library_references SET library_id = ? WHERE library_id = ?`, newLibID, legacyLibID)
			_, _ = db.Exec(`DELETE FROM appearance_libraries WHERE id = ?`, legacyLibID)
		}
	}
	if hasNewLib > 0 && hasAqiPersona > 0 {
		_, _ = db.Exec(`UPDATE appearance_libraries SET source_persona_id = 'aqi' WHERE id = ? AND (source_persona_id IS NULL OR source_persona_id = '')`, newLibID)
		_, _ = db.Exec(`
			INSERT INTO persona_appearance_libraries (persona_id, library_id, updated_at)
			VALUES ('aqi', ?, ?)
			ON CONFLICT(persona_id) DO UPDATE SET library_id = excluded.library_id, updated_at = excluded.updated_at
		`, newLibID, nowISO)
	}

	// 3. 修复预置照片 / 视频 / 歌曲 / 表情包 / 音色提示词 / 世界书（保留物理 storage_name 不变）
	for _, tbl := range []string{"persona_preset_photos", "persona_preset_videos", "persona_preset_songs"} {
		_, _ = db.Exec(
			`UPDATE `+tbl+` SET persona_id = 'aqi', title = replace(replace(title, '夏听晚', '阿栖'), '阿棠', '阿栖'), tags_json = replace(replace(replace(tags_json, '夏听晚', '阿栖'), '听晚', '栖栖'), '阿棠', '阿栖') WHERE persona_id = ? OR title LIKE '%夏听晚%' OR tags_json LIKE '%夏听晚%'`,
			legacyID,
		)
	}
	_, _ = db.Exec(
		`UPDATE persona_stickers SET persona_id = CASE WHEN persona_id = ? THEN 'aqi' ELSE persona_id END, tags_json = replace(replace(tags_json, '夏听晚', '阿栖'), '阿棠', '阿栖') WHERE persona_id = ? OR tags_json LIKE '%夏听晚%' OR tags_json LIKE '%阿棠%'`,
		legacyID, legacyID,
	)
	_, _ = db.Exec(`
		UPDATE companion_persona_voices
		SET style_prompt = replace(replace(replace(style_prompt, '夏听晚', '阿栖'), '阿棠', '阿栖'), '小账本', '日记')
		WHERE persona_id = 'aqi'
	`)
	for _, wbTbl := range []string{"worldbook_book_entries", "worldbook_entries"} {
		_, _ = db.Exec(
			`UPDATE `+wbTbl+` SET content = replace(replace(replace(content, '夏听晚', '阿栖'), '阿棠', '阿栖'), ?, 'aqi') WHERE content LIKE '%夏听晚%' OR content LIKE '%阿棠%' OR content LIKE ?`,
			legacyID, `%`+legacyID+`%`,
		)
	}
	_, _ = db.Exec(`DELETE FROM persona_semantic_embeddings WHERE item_id LIKE '%tingwan%'`)

	// 4. 停用已过期的临时 Colab Quick Tunnel 连接，避免后台健康探针反复超时报错
	_, _ = db.Exec(`UPDATE provider_connections SET enabled = 0 WHERE id = 'connection-colab-v64' AND api_base LIKE '%outer-patterns-devoted-nobody.trycloudflare.com%'`)
}

func (s *coreConfigStore) sealRelationshipText(plain string) (string, []byte, error) {
	if s == nil || s.aead == nil {
		return plain, nil, nil
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", nil, err
	}
	return "", s.aead.Seal(nonce, nonce, []byte(plain), nil), nil
}

func (s *coreConfigStore) openRelationshipText(plain string, cipherBytes []byte) string {
	if len(cipherBytes) > 0 && s != nil && s.aead != nil {
		size := s.aead.NonceSize()
		if len(cipherBytes) > size {
			if decoded, err := s.aead.Open(nil, cipherBytes[:size], cipherBytes[size:], nil); err == nil {
				return string(decoded)
			}
		}
	}
	return plain
}

type companionSessionRecord struct {
	ID                 string `json:"id"`
	PersonaID          string `json:"personaId"`
	ProjectID          string `json:"projectId,omitempty"`
	EngineID           string `json:"engineId,omitempty"`
	NativeThreadID     string `json:"nativeThreadId,omitempty"`
	IsEphemeral        bool   `json:"isEphemeral"`
	Mode               string `json:"mode,omitempty"`
	Title              string `json:"title"`
	StyleID            string `json:"styleId"`
	Pinned             bool   `json:"pinned"`
	BubbleMode         bool   `json:"bubbleMode"`
	AutoTTS            bool   `json:"autoTts"`
	MessageCount       int    `json:"messageCount"`
	LastMessagePreview string `json:"lastMessagePreview"`
	CreatedAt          string `json:"createdAt"`
	UpdatedAt          string `json:"updatedAt"`
}

type companionAttachment struct {
	Kind              string `json:"kind,omitempty"`
	Name              string `json:"name,omitempty"`
	URL               string `json:"url,omitempty"`
	Path              string `json:"path,omitempty"`
	MimeType          string `json:"mimeType,omitempty"`
	AvatarCandidateID string `json:"avatarCandidateId,omitempty"`
	AvatarLabel       string `json:"avatarLabel,omitempty"`
	AvatarApplied     bool   `json:"avatarApplied,omitempty"`
	Prompt            string `json:"prompt,omitempty"`
}

type companionMessageRecord struct {
	PartyReplies []partyTurnReply      `json:"partyReplies,omitempty"`
	ID           string                `json:"id"`
	SessionID    string                `json:"sessionId"`
	Role         string                `json:"role"`
	Content      string                `json:"content"`
	Mood         string                `json:"mood,omitempty"`
	InnerThought string                `json:"innerThought,omitempty"`
	Segments     []string              `json:"segments,omitempty"`
	Images       []string              `json:"images,omitempty"`
	Attachments  []companionAttachment `json:"attachments,omitempty"`
	ToolSteps    []streamToolEvent     `json:"toolSteps,omitempty"`
	AudioURL     string                `json:"audioUrl,omitempty"`
	CreatedAt    string                `json:"createdAt"`
}

type customReplyStyleRecord struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Tagline      string   `json:"tagline"`
	BestFor      string   `json:"bestFor"`
	Prompt       string   `json:"prompt"`
	ExampleReply string   `json:"exampleReply"`
	Warmth       int      `json:"warmth"`
	Brevity      int      `json:"brevity"`
	Catchphrases []string `json:"catchphrases"`
	CreatedAt    string   `json:"createdAt"`
	UpdatedAt    string   `json:"updatedAt"`
}

type relationshipMemoryRecord struct {
	ID             string   `json:"id"`
	PersonaID      string   `json:"personaId"`
	Category       string   `json:"category"`
	Title          string   `json:"title"`
	Content        string   `json:"content"`
	Importance     int      `json:"importance"`
	Pinned         bool     `json:"pinned"`
	ValidFrom      string   `json:"validFrom,omitempty"`
	ValidUntil     string   `json:"validUntil,omitempty"`
	SupersededBy   string   `json:"supersededBy,omitempty"`
	SupersededID   string   `json:"supersededId,omitempty"`
	Entities       []string `json:"entities,omitempty"`
	SalienceScore  float64  `json:"salienceScore,omitempty"`
	LastRecalledAt string   `json:"lastRecalledAt,omitempty"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
}

type companionSearchHit struct {
	SessionID    string `json:"sessionId"`
	SessionTitle string `json:"sessionTitle"`
	PersonaID    string `json:"personaId"`
	MessageID    string `json:"messageId"`
	Role         string `json:"role"`
	Content      string `json:"content"`
	CreatedAt    string `json:"createdAt"`
}

const companionSortableTimeFormat = "2006-01-02T15:04:05.000000000Z"

func companionFormatSortableUTC(t time.Time) string {
	return t.UTC().Format(companionSortableTimeFormat)
}

func companionNowISO() string {
	return companionFormatSortableUTC(time.Now())
}

func escapeSQLLike(q string) string {
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, `%`, `\%`)
	q = strings.ReplaceAll(q, `_`, `\_`)
	return q
}

func relationshipTitleHash(title string) string {
	norm := strings.ToLower(strings.TrimSpace(title))
	if norm == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:16])
}

func normalizeRelationshipCategory(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "nickname", "preference", "routine", "milestone", "recent", "partner_chat":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "preference"
	}
}

type companionSessionCreateOptions struct {
	PersonaID      string
	ProjectID      string
	EngineID       string
	NativeThreadID string
	IsEphemeral    bool
	Title          string
	StyleID        string
	BubbleMode     bool
	AutoTTS        bool
}

func (s *coreConfigStore) createCompanionSession(personaID, title, styleID string, bubbleMode, autoTTS bool) (companionSessionRecord, error) {
	return s.createCompanionSessionWithProject(personaID, "", title, styleID, bubbleMode, autoTTS)
}

func (s *coreConfigStore) createCompanionSessionWithProject(personaID, projectID, title, styleID string, bubbleMode, autoTTS bool) (companionSessionRecord, error) {
	return s.createCompanionSessionWithOptions(companionSessionCreateOptions{
		PersonaID:  personaID,
		ProjectID:  projectID,
		Title:      title,
		StyleID:    styleID,
		BubbleMode: bubbleMode,
		AutoTTS:    autoTTS,
	})
}

func (s *coreConfigStore) createCompanionSessionWithOptions(opts companionSessionCreateOptions) (companionSessionRecord, error) {
	if s == nil || s.db == nil {
		return companionSessionRecord{}, errors.New("configuration store is unavailable")
	}
	_ = ensureCompanionSessionsV3(s.db)
	id, err := randomID("chat")
	if err != nil {
		return companionSessionRecord{}, err
	}
	personaID := strings.TrimSpace(opts.PersonaID)
	if personaID == "" {
		personaID = "erdai"
	}
	projectID := strings.TrimSpace(opts.ProjectID)
	if opts.IsEphemeral {
		projectID = ""
	}
	engineID := strings.ToLower(strings.TrimSpace(opts.EngineID))
	nativeThreadID := strings.TrimSpace(opts.NativeThreadID)
	title := truncateRunes(strings.TrimSpace(opts.Title), 60)
	if title == "" {
		if opts.IsEphemeral {
			title = "临时活"
		} else {
			title = "新对话"
		}
	}
	now := companionNowISO()
	_, err = s.db.Exec(`
		INSERT INTO companion_sessions (
			id, persona_id, project_id, engine_id, native_thread_id, is_ephemeral,
			title, style_id, pinned, bubble_mode, auto_tts,
			message_count, last_message_preview, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, 0, '', ?, ?)
	`, id, personaID, projectID, engineID, nativeThreadID, boolInt(opts.IsEphemeral),
		title, strings.TrimSpace(opts.StyleID), boolInt(opts.BubbleMode), boolInt(opts.AutoTTS), now, now)
	if err != nil {
		return companionSessionRecord{}, err
	}
	return companionSessionRecord{
		ID:             id,
		PersonaID:      personaID,
		ProjectID:      projectID,
		EngineID:       engineID,
		NativeThreadID: nativeThreadID,
		IsEphemeral:    opts.IsEphemeral,
		Title:          title,
		StyleID:        strings.TrimSpace(opts.StyleID),
		BubbleMode:     opts.BubbleMode,
		AutoTTS:        opts.AutoTTS,
		CreatedAt:      now,
		UpdatedAt:      now,
	}, nil
}

// pruneEmptyCompanionSessions deletes unpinned 0-message untouched "新对话" ghost sessions
// older than olderThan so clicking "New" without sending never clutters the sidebar.
func (s *coreConfigStore) pruneEmptyCompanionSessions(olderThan time.Duration) (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	_ = ensureCompanionSessionsV3(s.db)
	if olderThan < 0 {
		olderThan = 0
	}
	cutoff := time.Now().UTC().Add(-olderThan).Format(companionSortableTimeFormat)
	res, err := s.db.Exec(`
		DELETE FROM companion_sessions
		WHERE pinned = 0
		  AND message_count = 0
		  AND COALESCE(engine_id, '') = ''
		  AND COALESCE(is_ephemeral, 0) = 0
		  AND (title = '' OR title = '新对话')
		  AND updated_at <= ?
		  AND NOT EXISTS (SELECT 1 FROM companion_messages m WHERE m.session_id = companion_sessions.id)
		  AND NOT EXISTS (SELECT 1 FROM companion_party_rounds p WHERE p.session_id = companion_sessions.id)
	`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *coreConfigStore) listCompanionSessions(personaID, query string, limit int) ([]companionSessionRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	return s.listCompanionSessionsLimit(personaID, query, limit)
}

func (s *coreConfigStore) listCompanionSessionsForBackup(limit int) ([]companionSessionRecord, error) {
	if limit <= 0 || limit > maxBackupSessions {
		limit = maxBackupSessions
	}
	return s.listCompanionSessionsLimit("", "", limit)
}

func (s *coreConfigStore) listCompanionSessionsLimit(personaID, query string, limit int) ([]companionSessionRecord, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	_ = ensureCompanionSessionsV3(s.db)
	var conds []string
	var args []any
	if pid := strings.TrimSpace(personaID); pid != "" {
		conds = append(conds, "persona_id = ?")
		args = append(args, pid)
	}
	if q := strings.TrimSpace(query); q != "" {
		conds = append(conds, "(title LIKE ? ESCAPE '\\' OR last_message_preview LIKE ? ESCAPE '\\')")
		pat := "%" + escapeSQLLike(q) + "%"
		args = append(args, pat, pat)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, limit)
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT id, persona_id, COALESCE(project_id, ''), COALESCE(engine_id, ''), COALESCE(native_thread_id, ''), COALESCE(is_ephemeral, 0),
			COALESCE(mode, ''), title, style_id, pinned, bubble_mode, auto_tts,
			message_count, last_message_preview, created_at, updated_at
		FROM companion_sessions
		`+where+`
		ORDER BY pinned DESC, updated_at DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []companionSessionRecord{}
	for rows.Next() {
		var rec companionSessionRecord
		var pinned, bubble, autoTTS, ephemeral int
		if err := rows.Scan(
			&rec.ID, &rec.PersonaID, &rec.ProjectID, &rec.EngineID, &rec.NativeThreadID, &ephemeral,
			&rec.Mode, &rec.Title, &rec.StyleID, &pinned, &bubble, &autoTTS,
			&rec.MessageCount, &rec.LastMessagePreview, &rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		rec.IsEphemeral = ephemeral != 0
		rec.Pinned = pinned != 0
		rec.BubbleMode = bubble != 0
		rec.AutoTTS = autoTTS != 0
		items = append(items, rec)
	}
	return items, rows.Err()
}

func (s *coreConfigStore) getCompanionSessionMeta(id string) (companionSessionRecord, error) {
	if s == nil || s.db == nil {
		return companionSessionRecord{}, errors.New("configuration store is unavailable")
	}
	_ = ensureCompanionSessionsV3(s.db)
	id = strings.TrimSpace(id)
	if id == "" {
		return companionSessionRecord{}, coreInvalid("session id is required")
	}
	var rec companionSessionRecord
	var pinned, bubble, autoTTS, ephemeral int
	err := s.readOrPrimaryDB().QueryRow(`
		SELECT id, persona_id, COALESCE(project_id, ''), COALESCE(engine_id, ''), COALESCE(native_thread_id, ''), COALESCE(is_ephemeral, 0),
			COALESCE(mode, ''), title, style_id, pinned, bubble_mode, auto_tts,
			message_count, last_message_preview, created_at, updated_at
		FROM companion_sessions WHERE id = ?
	`, id).Scan(
		&rec.ID, &rec.PersonaID, &rec.ProjectID, &rec.EngineID, &rec.NativeThreadID, &ephemeral,
		&rec.Mode, &rec.Title, &rec.StyleID, &pinned, &bubble, &autoTTS,
		&rec.MessageCount, &rec.LastMessagePreview, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return companionSessionRecord{}, mgmtNotFound("chat session")
	}
	if err != nil {
		return companionSessionRecord{}, err
	}
	rec.IsEphemeral = ephemeral != 0
	rec.Pinned = pinned != 0
	rec.BubbleMode = bubble != 0
	rec.AutoTTS = autoTTS != 0
	return rec, nil
}

func (s *coreConfigStore) getCompanionSession(id string) (companionSessionRecord, []companionMessageRecord, error) {
	rec, err := s.getCompanionSessionMeta(id)
	if err != nil {
		return companionSessionRecord{}, nil, err
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT id, session_id, role, content, mood, COALESCE(inner_thought, ''), segments_json, images_json, attachments_json, COALESCE(tool_steps_json, '[]'), audio_url, created_at
		FROM companion_messages
		WHERE session_id = ?
		ORDER BY created_at ASC, rowid ASC
	`, rec.ID)
	if err != nil {
		return rec, nil, err
	}
	defer rows.Close()
	messages := []companionMessageRecord{}
	for rows.Next() {
		var msg companionMessageRecord
		var segRaw, imgRaw, attRaw, stepsRaw string
		if err := rows.Scan(
			&msg.ID, &msg.SessionID, &msg.Role, &msg.Content, &msg.Mood, &msg.InnerThought,
			&segRaw, &imgRaw, &attRaw, &stepsRaw, &msg.AudioURL, &msg.CreatedAt,
		); err != nil {
			return rec, nil, err
		}
		if segRaw != "" && segRaw != "[]" {
			_ = json.Unmarshal([]byte(segRaw), &msg.Segments)
		}
		if imgRaw != "" && imgRaw != "[]" {
			_ = json.Unmarshal([]byte(imgRaw), &msg.Images)
		}
		if attRaw != "" && attRaw != "[]" {
			_ = json.Unmarshal([]byte(attRaw), &msg.Attachments)
		}
		if stepsRaw != "" && stepsRaw != "[]" {
			_ = json.Unmarshal([]byte(stepsRaw), &msg.ToolSteps)
		}
		messages = append(messages, msg)
	}
	return rec, messages, rows.Err()
}

func (s *coreConfigStore) companionSessionExists(id string) bool {
	if s == nil || s.db == nil || strings.TrimSpace(id) == "" {
		return false
	}
	var count int
	if err := s.readOrPrimaryDB().QueryRow(`SELECT count(*) FROM companion_sessions WHERE id = ?`, strings.TrimSpace(id)).Scan(&count); err != nil {
		return false
	}
	return count > 0
}

type companionSessionPatch struct {
	Title          *string `json:"title"`
	PersonaID      *string `json:"personaId"`
	ProjectID      *string `json:"projectId"`
	EngineID       *string `json:"engineId"`
	NativeThreadID *string `json:"nativeThreadId"`
	IsEphemeral    *bool   `json:"isEphemeral"`
	Mode           *string `json:"mode"`
	StyleID        *string `json:"styleId"`
	Pinned         *bool   `json:"pinned"`
	BubbleMode     *bool   `json:"bubbleMode"`
	AutoTTS        *bool   `json:"autoTts"`
}

func (s *coreConfigStore) updateCompanionSession(id string, patch companionSessionPatch) (companionSessionRecord, error) {
	rec, err := s.getCompanionSessionMeta(id)
	if err != nil {
		return companionSessionRecord{}, err
	}
	if patch.Title != nil {
		if t := truncateRunes(strings.TrimSpace(*patch.Title), 60); t != "" {
			rec.Title = t
		}
	}
	if patch.PersonaID != nil && strings.TrimSpace(*patch.PersonaID) != "" {
		rec.PersonaID = strings.TrimSpace(*patch.PersonaID)
	}
	if patch.ProjectID != nil {
		rec.ProjectID = strings.TrimSpace(*patch.ProjectID)
	}
	if patch.EngineID != nil {
		rec.EngineID = strings.ToLower(strings.TrimSpace(*patch.EngineID))
	}
	if patch.NativeThreadID != nil {
		rec.NativeThreadID = strings.TrimSpace(*patch.NativeThreadID)
	}
	if patch.IsEphemeral != nil {
		rec.IsEphemeral = *patch.IsEphemeral
		if rec.IsEphemeral {
			rec.ProjectID = ""
		}
	}
	if patch.Mode != nil {
		rec.Mode = string(normalizeTurnMode(*patch.Mode))
	}
	if patch.StyleID != nil {
		rec.StyleID = strings.TrimSpace(*patch.StyleID)
	}
	if patch.Pinned != nil {
		rec.Pinned = *patch.Pinned
	}
	if patch.BubbleMode != nil {
		rec.BubbleMode = *patch.BubbleMode
	}
	if patch.AutoTTS != nil {
		rec.AutoTTS = *patch.AutoTTS
	}
	rec.UpdatedAt = companionNowISO()
	_, err = s.db.Exec(`
		UPDATE companion_sessions
		SET persona_id = ?, project_id = ?, engine_id = ?, native_thread_id = ?, is_ephemeral = ?, mode = ?,
			title = ?, style_id = ?, pinned = ?, bubble_mode = ?, auto_tts = ?, updated_at = ?
		WHERE id = ?
	`, rec.PersonaID, rec.ProjectID, rec.EngineID, rec.NativeThreadID, boolInt(rec.IsEphemeral), rec.Mode,
		rec.Title, rec.StyleID, boolInt(rec.Pinned), boolInt(rec.BubbleMode), boolInt(rec.AutoTTS), rec.UpdatedAt, rec.ID)
	if err != nil {
		return companionSessionRecord{}, err
	}
	return rec, nil
}

func (s *coreConfigStore) setCompanionSessionEngineThread(sessionID, engineID, nativeThreadID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	_ = ensureCompanionSessionsV3(s.db)
	engineID = strings.ToLower(strings.TrimSpace(engineID))
	nativeThreadID = strings.TrimSpace(nativeThreadID)
	if engineID == "" && nativeThreadID == "" {
		return nil
	}
	now := companionNowISO()
	if engineID != "" && nativeThreadID != "" {
		_, err := s.db.Exec(`UPDATE companion_sessions SET engine_id = ?, native_thread_id = ?, updated_at = ? WHERE id = ?`, engineID, nativeThreadID, now, sessionID)
		return err
	}
	if engineID != "" {
		_, err := s.db.Exec(`UPDATE companion_sessions SET engine_id = ?, updated_at = ? WHERE id = ?`, engineID, now, sessionID)
		return err
	}
	_, err := s.db.Exec(`UPDATE companion_sessions SET native_thread_id = ?, updated_at = ? WHERE id = ?`, nativeThreadID, now, sessionID)
	return err
}

func (s *coreConfigStore) isCompanionSessionEphemeral(sessionID string) bool {
	if s == nil || s.db == nil {
		return false
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false
	}
	_ = ensureCompanionSessionsV3(s.db)
	var v int
	if err := s.readOrPrimaryDB().QueryRow(`SELECT COALESCE(is_ephemeral, 0) FROM companion_sessions WHERE id = ?`, sessionID).Scan(&v); err != nil {
		return false
	}
	return v != 0
}

func (s *coreConfigStore) deleteCompanionSession(id string) error {
	if s == nil || s.db == nil {
		return errors.New("configuration store is unavailable")
	}
	res, err := s.db.Exec(`DELETE FROM companion_sessions WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return mgmtNotFound("chat session")
	}
	return nil
}

func (s *coreConfigStore) appendCompanionMessage(
	sessionID, role, content, mood string,
	segments, images []string,
	attachments []companionAttachment,
	audioURL string,
) (companionMessageRecord, error) {
	return s.appendCompanionMessageWithThought(sessionID, role, content, mood, "", segments, images, attachments, audioURL)
}

func (s *coreConfigStore) appendCompanionMessageWithThought(
	sessionID, role, content, mood, innerThought string,
	segments, images []string,
	attachments []companionAttachment,
	audioURL string,
) (companionMessageRecord, error) {
	return s.appendCompanionMessageFull(sessionID, role, content, mood, innerThought, segments, images, attachments, nil, audioURL)
}

func (s *coreConfigStore) appendCompanionMessageFull(
	sessionID, role, content, mood, innerThought string,
	segments, images []string,
	attachments []companionAttachment,
	toolSteps []streamToolEvent,
	audioURL string,
) (companionMessageRecord, error) {
	if s == nil || s.db == nil {
		return companionMessageRecord{}, errors.New("configuration store is unavailable")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return companionMessageRecord{}, coreInvalid("sessionId is required")
	}
	id, err := randomID("cmsg")
	if err != nil {
		return companionMessageRecord{}, err
	}
	now := companionNowISO()
	if len(segments) == 0 {
		segments = []string{}
	}
	if len(images) == 0 {
		images = []string{}
	}
	if len(attachments) == 0 {
		attachments = []companionAttachment{}
	}
	if len(toolSteps) == 0 {
		toolSteps = []streamToolEvent{}
	}
	segRaw, _ := json.Marshal(segments)
	imgRaw, _ := json.Marshal(images)
	attRaw, _ := json.Marshal(attachments)
	stepsRaw, _ := json.Marshal(toolSteps)
	cleanThought := truncateRunes(strings.TrimSpace(innerThought), 80)

	tx, err := s.db.Begin()
	if err != nil {
		return companionMessageRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`
		INSERT INTO companion_messages (
			id, session_id, role, content, mood, inner_thought, segments_json, images_json, attachments_json, tool_steps_json, audio_url, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, id, sessionID, strings.TrimSpace(role), content, strings.TrimSpace(mood), cleanThought,
		string(segRaw), string(imgRaw), string(attRaw), string(stepsRaw), strings.TrimSpace(audioURL), now)
	if err != nil {
		return companionMessageRecord{}, err
	}

	preview := truncateRunes(collapseInlineSpace(content), 72)
	if preview == "" && len(images) > 0 {
		preview = "[图片]"
	}
	// Auto-generate a readable session title from the first substantive user prompt.
	if strings.EqualFold(strings.TrimSpace(role), "user") && preview != "" {
		if _, err = tx.Exec(`
			UPDATE companion_sessions
			SET title = CASE WHEN trim(title) = '' OR title = '新对话' THEN ? ELSE title END,
			    message_count = message_count + 1,
			    last_message_preview = ?,
			    updated_at = ?
			WHERE id = ?
		`, truncateRunes(preview, 22), preview, now, sessionID); err != nil {
			return companionMessageRecord{}, err
		}
	} else {
		if _, err = tx.Exec(`
			UPDATE companion_sessions
			SET message_count = message_count + 1,
			    last_message_preview = CASE WHEN ? <> '' THEN ? ELSE last_message_preview END,
			    updated_at = ?
			WHERE id = ?
		`, preview, preview, now, sessionID); err != nil {
			return companionMessageRecord{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return companionMessageRecord{}, err
	}

	return companionMessageRecord{
		ID:           id,
		SessionID:    sessionID,
		Role:         strings.TrimSpace(role),
		Content:      content,
		Mood:         strings.TrimSpace(mood),
		InnerThought: cleanThought,
		Segments:     segments,
		Images:       images,
		Attachments:  attachments,
		AudioURL:     strings.TrimSpace(audioURL),
		CreatedAt:    now,
	}, nil
}

func (s *coreConfigStore) searchCompanionMessages(query, personaID string, limit int) ([]companionSearchHit, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []companionSearchHit{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	pat := "%" + escapeSQLLike(q) + "%"
	args := []any{pat}
	extra := ""
	if pid := strings.TrimSpace(personaID); pid != "" {
		extra = " AND s.persona_id = ?"
		args = append(args, pid)
	}
	args = append(args, limit)
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT s.id, s.title, s.persona_id, m.id, m.role, m.content, m.created_at
		FROM companion_messages m
		JOIN companion_sessions s ON s.id = m.session_id
		WHERE m.content LIKE ? ESCAPE '\'`+extra+`
		ORDER BY m.created_at DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hits := []companionSearchHit{}
	for rows.Next() {
		var h companionSearchHit
		if err := rows.Scan(&h.SessionID, &h.SessionTitle, &h.PersonaID, &h.MessageID, &h.Role, &h.Content, &h.CreatedAt); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

func (s *coreConfigStore) listCustomReplyStyles() ([]customReplyStyleRecord, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	rows, err := s.readOrPrimaryDB().Query(`
		SELECT id, name, tagline, best_for, prompt, example_reply, warmth, brevity, catchphrases_json, created_at, updated_at
		FROM custom_reply_styles
		ORDER BY updated_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []customReplyStyleRecord{}
	for rows.Next() {
		var rec customReplyStyleRecord
		var catchRaw string
		if err := rows.Scan(
			&rec.ID, &rec.Name, &rec.Tagline, &rec.BestFor, &rec.Prompt, &rec.ExampleReply,
			&rec.Warmth, &rec.Brevity, &catchRaw, &rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(catchRaw), &rec.Catchphrases)
		if rec.Catchphrases == nil {
			rec.Catchphrases = []string{}
		}
		items = append(items, rec)
	}
	return items, rows.Err()
}

func (s *coreConfigStore) getCustomReplyStyle(id string) (customReplyStyleRecord, bool, error) {
	if s == nil || s.db == nil {
		return customReplyStyleRecord{}, false, errors.New("configuration store is unavailable")
	}
	var rec customReplyStyleRecord
	var catchRaw string
	err := s.readOrPrimaryDB().QueryRow(`
		SELECT id, name, tagline, best_for, prompt, example_reply, warmth, brevity, catchphrases_json, created_at, updated_at
		FROM custom_reply_styles WHERE id = ?
	`, strings.TrimSpace(id)).Scan(
		&rec.ID, &rec.Name, &rec.Tagline, &rec.BestFor, &rec.Prompt, &rec.ExampleReply,
		&rec.Warmth, &rec.Brevity, &catchRaw, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return customReplyStyleRecord{}, false, nil
	}
	if err != nil {
		return customReplyStyleRecord{}, false, err
	}
	_ = json.Unmarshal([]byte(catchRaw), &rec.Catchphrases)
	if rec.Catchphrases == nil {
		rec.Catchphrases = []string{}
	}
	return rec, true, nil
}

func clampPercent(value, fallback int) int {
	if value <= 0 {
		return fallback
	}
	if value > 100 {
		return 100
	}
	return value
}

func clampIntRange(value, minVal, maxVal, fallback int) int {
	if value < minVal || value > maxVal {
		return fallback
	}
	return value
}

func (s *coreConfigStore) upsertCustomReplyStyle(input customReplyStyleRecord) (customReplyStyleRecord, error) {
	if s == nil || s.db == nil {
		return customReplyStyleRecord{}, errors.New("configuration store is unavailable")
	}
	name := strings.TrimSpace(input.Name)
	prompt := strings.TrimSpace(input.Prompt)
	if name == "" || prompt == "" {
		return customReplyStyleRecord{}, coreInvalid("style name and prompt are required")
	}
	id := strings.TrimSpace(input.ID)
	if id == "" {
		gen, err := randomID("cstyle")
		if err != nil {
			return customReplyStyleRecord{}, err
		}
		id = gen
	}
	now := companionNowISO()
	createdAt := strings.TrimSpace(input.CreatedAt)
	if createdAt == "" {
		if existing, found, _ := s.getCustomReplyStyle(id); found && existing.CreatedAt != "" {
			createdAt = existing.CreatedAt
		} else {
			createdAt = now
		}
	}
	rec := customReplyStyleRecord{
		ID:           id,
		Name:         truncateRunes(name, 48),
		Tagline:      truncateRunes(strings.TrimSpace(input.Tagline), 160),
		BestFor:      truncateRunes(strings.TrimSpace(input.BestFor), 160),
		Prompt:       truncateRunes(prompt, 4000),
		ExampleReply: truncateRunes(strings.TrimSpace(input.ExampleReply), 500),
		Warmth:       clampPercent(input.Warmth, 70),
		Brevity:      clampPercent(input.Brevity, 65),
		Catchphrases: normalizeStringSlice(input.Catchphrases, 8, 24),
		CreatedAt:    createdAt,
		UpdatedAt:    now,
	}
	catchRaw, _ := json.Marshal(rec.Catchphrases)
	_, err := s.db.Exec(`
		INSERT INTO custom_reply_styles (
			id, name, tagline, best_for, prompt, example_reply, warmth, brevity, catchphrases_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			tagline = excluded.tagline,
			best_for = excluded.best_for,
			prompt = excluded.prompt,
			example_reply = excluded.example_reply,
			warmth = excluded.warmth,
			brevity = excluded.brevity,
			catchphrases_json = excluded.catchphrases_json,
			updated_at = excluded.updated_at
	`, rec.ID, rec.Name, rec.Tagline, rec.BestFor, rec.Prompt, rec.ExampleReply,
		rec.Warmth, rec.Brevity, string(catchRaw), rec.CreatedAt, rec.UpdatedAt)
	if err != nil {
		return customReplyStyleRecord{}, err
	}
	return rec, nil
}

func (s *coreConfigStore) deleteCustomReplyStyle(id string) error {
	if s == nil || s.db == nil {
		return errors.New("configuration store is unavailable")
	}
	res, err := s.db.Exec(`DELETE FROM custom_reply_styles WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return mgmtNotFound("custom reply style")
	}
	return nil
}

func (s *coreConfigStore) listRelationshipMemories(personaID, category string, limit int) ([]relationshipMemoryRecord, error) {
	return s.listRelationshipMemoriesWithOptions(personaID, category, false, limit)
}

func (s *coreConfigStore) upsertRelationshipMemory(input relationshipMemoryRecord) (relationshipMemoryRecord, error) {
	if s == nil || s.db == nil {
		return relationshipMemoryRecord{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return relationshipMemoryRecord{}, err
	}
	title := strings.TrimSpace(input.Title)
	content := strings.TrimSpace(input.Content)
	if title == "" && content == "" {
		return relationshipMemoryRecord{}, coreInvalid("memory title or content is required")
	}
	if title == "" {
		title = truncateRunes(content, 24)
	}
	if content == "" {
		content = title
	}
	explicitID := strings.TrimSpace(input.ID)
	personaID := strings.TrimSpace(input.PersonaID)
	category := normalizeRelationshipCategory(input.Category)
	normTitle := truncateRunes(title, 64)
	normContent := truncateRunes(content, 500)

	importance := input.Importance
	if importance < 1 {
		importance = 3
	}
	if importance > 5 {
		importance = 5
	}
	now := companionNowISO()
	entities := extractMemoryEntities(category, normTitle, normContent)
	entitiesRaw, _ := json.Marshal(entities)

	titleHash := relationshipTitleHash(normTitle)
	id := explicitID
	supersededID := ""
	generatedNewID := false
	if id == "" {
		targetTitle := strings.ToLower(strings.TrimSpace(normTitle))
		checkRows := func(rows *sql.Rows) bool {
			defer rows.Close()
			for rows.Next() {
				var prevID, prevTitle, prevContent, prevCreated, prevValidFrom string
				var prevTitleCipher, prevContentCipher []byte
				if rows.Scan(&prevID, &prevTitle, &prevContent, &prevTitleCipher, &prevContentCipher, &prevCreated, &prevValidFrom) == nil && prevID != "" {
					decTitle := strings.ToLower(strings.TrimSpace(s.openRelationshipText(prevTitle, prevTitleCipher)))
					if decTitle != targetTitle {
						continue
					}
					decContent := strings.TrimSpace(s.openRelationshipText(prevContent, prevContentCipher))
					if decContent == strings.TrimSpace(normContent) {
						id = prevID
						if prevValidFrom == "" {
							prevValidFrom = prevCreated
						}
						input.ValidFrom = prevValidFrom
						input.CreatedAt = prevCreated
					} else {
						supersededID = prevID
					}
					return true
				}
			}
			return false
		}
		matched := false
		if titleHash != "" {
			if rows, qErr := s.readOrPrimaryDB().Query(`
				SELECT id, title, content, title_cipher, content_cipher, created_at, valid_from
				FROM relationship_memories
				WHERE persona_id = ? AND category = ? AND COALESCE(valid_until, '') = '' AND title_hash = ?
				ORDER BY updated_at DESC
				LIMIT 10
			`, personaID, category, titleHash); qErr == nil {
				matched = checkRows(rows)
			}
		}
		if !matched {
			if rows, qErr := s.readOrPrimaryDB().Query(`
				SELECT id, title, content, title_cipher, content_cipher, created_at, valid_from
				FROM relationship_memories
				WHERE persona_id = ? AND category = ? AND COALESCE(valid_until, '') = '' AND title_hash = ''
				ORDER BY updated_at DESC
				LIMIT 200
			`, personaID, category); qErr == nil {
				checkRows(rows)
			}
		}
	}
	if id == "" {
		gen, err := randomID("rmem")
		if err != nil {
			return relationshipMemoryRecord{}, err
		}
		id = gen
		generatedNewID = true
	}
	createdAt := strings.TrimSpace(input.CreatedAt)
	validFrom := strings.TrimSpace(input.ValidFrom)
	if generatedNewID {
		if createdAt == "" {
			createdAt = now
		}
		if validFrom == "" {
			validFrom = createdAt
		}
	} else {
		if createdAt == "" || validFrom == "" {
			var existingCreated, existingValidFrom string
			_ = s.readOrPrimaryDB().QueryRow(`SELECT created_at, COALESCE(valid_from, '') FROM relationship_memories WHERE id = ?`, id).Scan(&existingCreated, &existingValidFrom)
			if createdAt == "" {
				createdAt = firstNonEmpty(existingCreated, now)
			}
			if validFrom == "" {
				validFrom = firstNonEmpty(existingValidFrom, createdAt)
			}
		}
	}
	validUntil := strings.TrimSpace(input.ValidUntil)
	supersededBy := strings.TrimSpace(input.SupersededBy)

	rec := relationshipMemoryRecord{
		ID:           id,
		PersonaID:    personaID,
		Category:     category,
		Title:        normTitle,
		Content:      normContent,
		Importance:   importance,
		Pinned:       input.Pinned,
		ValidFrom:    validFrom,
		ValidUntil:   validUntil,
		SupersededBy: supersededBy,
		SupersededID: supersededID,
		Entities:     entities,
		CreatedAt:    createdAt,
		UpdatedAt:    now,
	}
	storedTitle, titleCipher, err := s.sealRelationshipText(rec.Title)
	if err != nil {
		return relationshipMemoryRecord{}, err
	}
	storedContent, contentCipher, err := s.sealRelationshipText(rec.Content)
	if err != nil {
		return relationshipMemoryRecord{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return relationshipMemoryRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.Exec(`
		INSERT INTO relationship_memories (
			id, persona_id, category, title, content, title_cipher, content_cipher, title_hash, importance, pinned,
			valid_from, valid_until, superseded_by, entities_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			persona_id = excluded.persona_id,
			category = excluded.category,
			title = excluded.title,
			content = excluded.content,
			title_cipher = excluded.title_cipher,
			content_cipher = excluded.content_cipher,
			title_hash = excluded.title_hash,
			importance = excluded.importance,
			pinned = excluded.pinned,
			valid_from = CASE WHEN relationship_memories.valid_from = '' THEN excluded.valid_from ELSE relationship_memories.valid_from END,
			valid_until = excluded.valid_until,
			superseded_by = excluded.superseded_by,
			entities_json = excluded.entities_json,
			updated_at = excluded.updated_at
	`, rec.ID, rec.PersonaID, rec.Category, storedTitle, storedContent, titleCipher, contentCipher, titleHash, rec.Importance, boolInt(rec.Pinned),
		rec.ValidFrom, rec.ValidUntil, rec.SupersededBy, string(entitiesRaw), rec.CreatedAt, rec.UpdatedAt)
	if err != nil {
		return relationshipMemoryRecord{}, err
	}
	if supersededID != "" && supersededID != rec.ID {
		if _, err = tx.Exec(`
			UPDATE relationship_memories
			SET valid_until = ?, superseded_by = ?, updated_at = ?
			WHERE id = ? AND COALESCE(valid_until, '') = ''
		`, now, rec.ID, now, supersededID); err != nil {
			return relationshipMemoryRecord{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return relationshipMemoryRecord{}, err
	}
	return rec, nil
}

func (s *coreConfigStore) deleteRelationshipMemory(id string) error {
	if s == nil || s.db == nil {
		return errors.New("configuration store is unavailable")
	}
	res, err := s.db.Exec(`DELETE FROM relationship_memories WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return mgmtNotFound("relationship memory")
	}
	return nil
}

func (s *coreConfigStore) formatRelationshipMemoryPrompt(personaID string, limit int) string {
	items, err := s.listRelationshipMemories(personaID, "", limit)
	if err != nil || len(items) == 0 {
		return ""
	}
	now := time.Now().UTC()
	var lines []string
	totalChars := 0
	for _, item := range items {
		if !item.Pinned && effectiveMemorySalience(item, now) < 0.20 {
			continue
		}
		line := fmt.Sprintf("- [%s] %s：%s", item.Category, item.Title, item.Content)
		if totalChars+utf8.RuneCountInString(line) > 650 {
			break
		}
		lines = append(lines, line)
		totalChars += utf8.RuneCountInString(line)
	}
	if len(lines) == 0 {
		return ""
	}
	return "用户长期陪伴档案（自然记在心里并在恰当时带出，不要生硬复述）：\n" + strings.Join(lines, "\n")
}

func normalizeStringSlice(items []string, maxItems, maxRunes int) []string {
	out := make([]string, 0, len(items))
	seen := map[string]struct{}{}
	for _, raw := range items {
		v := truncateRunes(strings.TrimSpace(raw), maxRunes)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
		if len(out) >= maxItems {
			break
		}
	}
	return out
}

// splitNaturalReplySegments breaks conversational replies into 1-3 natural chat
// bubbles while keeping code blocks, markdown lists/tables, and short replies intact.
func splitNaturalReplySegments(text string) []string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	if strings.Contains(trimmed, "```") || utf8.RuneCountInString(trimmed) <= 36 {
		return []string{trimmed}
	}
	for _, line := range strings.Split(trimmed, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "- ") || strings.HasPrefix(l, "* ") ||
			strings.HasPrefix(l, "1.") || strings.HasPrefix(l, "|") || strings.HasPrefix(l, "#") {
			return []string{trimmed}
		}
	}

	// First try paragraph-level split if author already broke lines naturally.
	rawParas := strings.Split(trimmed, "\n")
	var nonEmpty []string
	for _, p := range rawParas {
		if s := strings.TrimSpace(p); s != "" {
			nonEmpty = append(nonEmpty, s)
		}
	}
	if len(nonEmpty) >= 2 {
		if len(nonEmpty) <= 3 {
			return nonEmpty
		}
		return []string{nonEmpty[0], nonEmpty[1], strings.Join(nonEmpty[2:], "\n")}
	}

	// Otherwise split on natural sentence endings up to 3 bubbles.
	var sentences []string
	var cur strings.Builder
	runes := []rune(trimmed)
	for i, r := range runes {
		cur.WriteRune(r)
		if strings.ContainsRune("。！？!?~～", r) {
			// Group consecutive punctuation marks (e.g. "！！" or "？！") together.
			if i+1 < len(runes) && strings.ContainsRune("。！？!?~～", runes[i+1]) {
				continue
			}
			if seg := strings.TrimSpace(cur.String()); seg != "" {
				sentences = append(sentences, seg)
				cur.Reset()
			}
		}
	}
	if rest := strings.TrimSpace(cur.String()); rest != "" {
		sentences = append(sentences, rest)
	}
	if len(sentences) <= 1 {
		return []string{trimmed}
	}
	if len(sentences) <= 3 {
		return sentences
	}
	// Balance into 3 cohesive bubbles when more than 3 sentences exist.
	third := (len(sentences) + 2) / 3
	first := strings.Join(sentences[:third], " ")
	secondEnd := third * 2
	if secondEnd >= len(sentences) {
		secondEnd = len(sentences) - 1
	}
	second := strings.Join(sentences[third:secondEnd], " ")
	thirdStr := strings.Join(sentences[secondEnd:], " ")
	var result []string
	for _, part := range []string{first, second, thirdStr} {
		if p := strings.TrimSpace(part); p != "" {
			result = append(result, p)
		}
	}
	return result
}
