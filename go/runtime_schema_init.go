package main

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

type schemaCacheKey struct {
	db   *sql.DB
	name string
}

var (
	runtimeSchemaReadyCache sync.Map
	runtimeSchemaReadyCount atomic.Int64
)

func isSchemaReady(db *sql.DB, name string) bool {
	if db == nil {
		return false
	}
	_, ok := runtimeSchemaReadyCache.Load(schemaCacheKey{db: db, name: name})
	return ok
}

func markSchemaReady(db *sql.DB, name string) {
	if db == nil {
		return
	}
	key := schemaCacheKey{db: db, name: name}
	if _, loaded := runtimeSchemaReadyCache.LoadOrStore(key, struct{}{}); !loaded {
		if runtimeSchemaReadyCount.Add(1) > 4096 {
			// Bound cache growth across many ephemeral test databases.
			runtimeSchemaReadyCache.Range(func(k, _ any) bool {
				runtimeSchemaReadyCache.Delete(k)
				return true
			})
			runtimeSchemaReadyCount.Store(0)
			runtimeSchemaReadyCache.Store(key, struct{}{})
			runtimeSchemaReadyCount.Store(1)
		}
	}
}

func forgetSchemaDB(db *sql.DB) {
	if db == nil {
		return
	}
	runtimeSchemaReadyCache.Range(func(k, _ any) bool {
		if ck, ok := k.(schemaCacheKey); ok && ck.db == db {
			runtimeSchemaReadyCache.Delete(k)
			runtimeSchemaReadyCount.Add(-1)
		}
		return true
	})
}

func initRuntimeCoreSchema(db *sql.DB) error {
	var err error
	if _, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS agent_runs (
			id TEXT PRIMARY KEY,
			event_id TEXT NOT NULL UNIQUE,
			message_id TEXT NOT NULL DEFAULT '',
			reply_to_message_id TEXT NOT NULL DEFAULT '',
			thread_key TEXT NOT NULL DEFAULT '',
			transport TEXT NOT NULL DEFAULT 'qq_official',
			transport_instance TEXT NOT NULL DEFAULT '',
			reply_handle TEXT NOT NULL,
			conversation_ref TEXT NOT NULL,
			conversation_kind TEXT NOT NULL DEFAULT '',
			sender_ref TEXT NOT NULL,
			agent_instance_id TEXT NOT NULL DEFAULT 'legacy-default',
			memory_namespace TEXT NOT NULL DEFAULT 'legacy-default',
			persona_id TEXT NOT NULL DEFAULT '',
			input_cipher BLOB,
			attachments_cipher BLOB,
			is_admin INTEGER NOT NULL DEFAULT 0,
			is_wake INTEGER NOT NULL DEFAULT 0,
			is_mention_bot INTEGER NOT NULL DEFAULT 0,
			ownership_reason TEXT NOT NULL DEFAULT '',
			selected_endpoint_id TEXT NOT NULL DEFAULT '',
			selected_model TEXT NOT NULL DEFAULT '',
			route_reason TEXT NOT NULL DEFAULT '',
			provider_calls INTEGER NOT NULL DEFAULT 0,
			total_duration_ms INTEGER NOT NULL DEFAULT 0,
			state TEXT NOT NULL,
			error_code TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS agent_deliveries (
			id TEXT PRIMARY KEY,
			run_id TEXT NOT NULL,
			reply_handle TEXT NOT NULL,
			payload_json TEXT NOT NULL,
			phase TEXT NOT NULL DEFAULT 'terminal',
			status TEXT NOT NULL,
			attempts INTEGER NOT NULL DEFAULT 0,
			lease_owner TEXT,
			lease_expires_at TEXT,
			next_attempt_at TEXT,
			last_error TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			FOREIGN KEY(run_id) REFERENCES agent_runs(id)
		);
		CREATE INDEX IF NOT EXISTS agent_deliveries_status_idx
			ON agent_deliveries(status, created_at);
		CREATE INDEX IF NOT EXISTS agent_runs_conversation_state_idx
			ON agent_runs(conversation_ref, state, created_at);
		CREATE TABLE IF NOT EXISTS platform_reply_routes (
			reply_handle TEXT PRIMARY KEY,
			event_id TEXT NOT NULL UNIQUE,
			route_cipher BLOB NOT NULL,
			next_sequence INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS platform_sent_deliveries (
			delivery_id TEXT PRIMARY KEY,
			sent_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS platform_sent_delivery_parts (
			delivery_id TEXT NOT NULL,
			part_key TEXT NOT NULL,
			sent_at TEXT NOT NULL,
			PRIMARY KEY (delivery_id, part_key),
			FOREIGN KEY (delivery_id) REFERENCES agent_deliveries(id) ON DELETE CASCADE
		);
		CREATE TABLE IF NOT EXISTS agent_recent_attachments (
			agent_instance_id TEXT NOT NULL DEFAULT 'legacy-default',
			transport TEXT NOT NULL,
			transport_instance TEXT NOT NULL DEFAULT 'legacy-default',
			conversation_ref TEXT NOT NULL,
			attachments_cipher BLOB NOT NULL,
			expires_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (agent_instance_id, transport, transport_instance, conversation_ref)
		);
		CREATE TABLE IF NOT EXISTS run_stage_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			run_id TEXT NOT NULL,
			stage TEXT NOT NULL,
			started_at TEXT NOT NULL,
			completed_at TEXT NOT NULL,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			details_json TEXT NOT NULL DEFAULT '{}',
			FOREIGN KEY(run_id) REFERENCES agent_runs(id) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS agent_recent_attachments_expiry
			ON agent_recent_attachments(expires_at);
		CREATE INDEX IF NOT EXISTS run_stage_events_run_idx
			ON run_stage_events(run_id, id);
		CREATE TABLE IF NOT EXISTS agent_task_steps (
			id TEXT PRIMARY KEY,
			run_id TEXT NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
			parent_step_id TEXT REFERENCES agent_task_steps(id) ON DELETE SET NULL,
			step_index INTEGER NOT NULL,
			kind TEXT NOT NULL CHECK (kind IN ('model', 'tool', 'delivery')),
			name TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'cancelled')),
			input_cipher BLOB,
			output_cipher BLOB,
			attempts INTEGER NOT NULL DEFAULT 0,
			error_code TEXT NOT NULL DEFAULT '',
			started_at TEXT,
			finished_at TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS agent_task_steps_run_idx
			ON agent_task_steps(run_id, step_index, kind);
		CREATE TABLE IF NOT EXISTS agent_task_artifacts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			run_id TEXT NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
			step_id TEXT NOT NULL REFERENCES agent_task_steps(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			local_path TEXT NOT NULL,
			mime_type TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			UNIQUE(step_id, local_path)
		);
		CREATE TABLE IF NOT EXISTS media_task_health (
			media_kind TEXT PRIMARY KEY CHECK(media_kind IN ('image', 'video')),
			success_count INTEGER NOT NULL DEFAULT 0 CHECK(success_count >= 0),
			failure_count INTEGER NOT NULL DEFAULT 0 CHECK(failure_count >= 0),
			consecutive_failures INTEGER NOT NULL DEFAULT 0 CHECK(consecutive_failures >= 0),
			last_started_at TEXT NOT NULL,
			last_success_at TEXT,
			last_failure_at TEXT,
			last_failure_class TEXT NOT NULL DEFAULT '',
			last_endpoint_id TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS agent_media_gc_runs (
			id TEXT PRIMARY KEY,
			dry_run INTEGER NOT NULL DEFAULT 1,
			started_at TEXT NOT NULL,
			finished_at TEXT NOT NULL,
			retention_hours INTEGER NOT NULL,
			scanned_files INTEGER NOT NULL DEFAULT 0,
			candidate_files INTEGER NOT NULL DEFAULT 0,
			candidate_bytes INTEGER NOT NULL DEFAULT 0,
			protected_files INTEGER NOT NULL DEFAULT 0,
			deleted_files INTEGER NOT NULL DEFAULT 0,
			deleted_bytes INTEGER NOT NULL DEFAULT 0,
			failed_files INTEGER NOT NULL DEFAULT 0,
			report_json TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS agent_media_gc_runs_started_idx
			ON agent_media_gc_runs(started_at DESC);
		CREATE TABLE IF NOT EXISTS agent_ops_status_samples (
			group_name TEXT NOT NULL,
			status TEXT NOT NULL,
			checked_at TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT 'ops_timeline',
			PRIMARY KEY (group_name, checked_at)
		);
		CREATE INDEX IF NOT EXISTS agent_ops_status_samples_checked_idx
			ON agent_ops_status_samples(checked_at DESC);
		CREATE TABLE IF NOT EXISTS agent_affiliate_bindings (
			transport TEXT NOT NULL,
			transport_instance TEXT NOT NULL,
			sender_ref TEXT NOT NULL,
			affiliate_code TEXT NOT NULL,
			bound_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (transport, transport_instance, sender_ref)
		);
		CREATE INDEX IF NOT EXISTS agent_affiliate_bindings_code_idx
			ON agent_affiliate_bindings(affiliate_code);
		CREATE TABLE IF NOT EXISTS agent_points_ledger (
			id TEXT PRIMARY KEY,
			transport TEXT NOT NULL,
			transport_instance TEXT NOT NULL,
			sender_ref TEXT NOT NULL,
			entry_type TEXT NOT NULL CHECK (entry_type IN ('check_in', 'redemption', 'adjustment')),
			points INTEGER NOT NULL CHECK (points <> 0),
			reference_key TEXT NOT NULL,
			note TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			UNIQUE (transport, transport_instance, sender_ref, reference_key)
		);
		CREATE INDEX IF NOT EXISTS agent_points_ledger_scope_idx
			ON agent_points_ledger(transport, transport_instance, sender_ref, created_at DESC);
		CREATE TABLE IF NOT EXISTS agent_points_catalog (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			cost_points INTEGER NOT NULL CHECK (cost_points > 0),
			stock INTEGER NOT NULL DEFAULT -1 CHECK (stock >= -1),
			enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS agent_search_entities (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			agent_instance_id TEXT NOT NULL DEFAULT 'legacy-default',
			transport TEXT NOT NULL DEFAULT 'legacy',
			transport_instance TEXT NOT NULL DEFAULT 'legacy-default',
			conversation_ref TEXT NOT NULL,
			sender_ref TEXT NOT NULL,
			thread_key TEXT NOT NULL DEFAULT '',
			entity_hint TEXT NOT NULL,
			query TEXT NOT NULL,
			sources_json TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS agent_search_entities_scope_idx
			ON agent_search_entities(agent_instance_id, transport, transport_instance, conversation_ref, sender_ref, thread_key, created_at DESC);
		CREATE TABLE IF NOT EXISTS agent_search_runs (
			run_id TEXT PRIMARY KEY,
			query_hash TEXT NOT NULL,
			status TEXT NOT NULL,
			result_cipher BLOB,
			sources_cipher BLOB,
			error_message TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			FOREIGN KEY(run_id) REFERENCES agent_runs(id) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS agent_search_runs_status_idx
			ON agent_search_runs(status, updated_at DESC);
		CREATE TABLE IF NOT EXISTS agent_search_queries (
			run_id TEXT NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
			query_hash TEXT NOT NULL,
			status TEXT NOT NULL,
			result_cipher BLOB,
			sources_cipher BLOB,
			error_message TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (run_id, query_hash)
		);
		CREATE INDEX IF NOT EXISTS agent_deliveries_run_status_idx ON agent_deliveries(run_id, status, created_at);
		CREATE TABLE IF NOT EXISTS agent_affiliate_owners (
			affiliate_code TEXT PRIMARY KEY COLLATE NOCASE,
			transport TEXT NOT NULL, transport_instance TEXT NOT NULL, sender_ref TEXT NOT NULL,
			verified_at TEXT NOT NULL, evidence TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS agent_transport_events (
			event_id TEXT PRIMARY KEY,
			idempotency_key TEXT NOT NULL,
			run_id TEXT NOT NULL DEFAULT '',
			agent_instance_id TEXT NOT NULL DEFAULT 'legacy-default',
			transport TEXT NOT NULL DEFAULT '',
			transport_instance TEXT NOT NULL DEFAULT '',
			conversation_ref TEXT NOT NULL DEFAULT '',
			conversation_kind TEXT NOT NULL DEFAULT '',
			sender_ref TEXT NOT NULL DEFAULT '',
			message_id TEXT NOT NULL DEFAULT '',
			reply_to_message_id TEXT NOT NULL DEFAULT '',
			thread_key TEXT NOT NULL DEFAULT '',
			is_wake INTEGER NOT NULL DEFAULT 0,
			is_mention_bot INTEGER NOT NULL DEFAULT 0,
			accepted INTEGER NOT NULL DEFAULT 0,
			disposition TEXT NOT NULL DEFAULT '',
			state TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			occurred_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS agent_transport_events_scope_idx
			ON agent_transport_events(conversation_ref, thread_key, created_at DESC);
	`); err != nil {
		return err
	}
	if err = ensureDurableJobsSchema(db); err != nil {
		return fmt.Errorf("migrate durable jobs schema: %w", err)
	}
	if err = ensureRuntimeColumn(db, "agent_runs", "is_admin", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err = ensureRuntimeColumn(db, "agent_runs", "transport", "TEXT NOT NULL DEFAULT 'qq_official'"); err != nil {
		return err
	}
	if err = ensureRuntimeColumn(db, "agent_runs", "transport_instance", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err = db.Exec(`CREATE INDEX IF NOT EXISTS agent_runs_delivery_scope_idx ON agent_runs(transport, transport_instance, conversation_ref)`); err != nil {
		return err
	}
	if err = ensureRuntimeColumn(db, "agent_runs", "attachments_cipher", "BLOB"); err != nil {
		return err
	}
	for _, column := range []struct{ name, definition string }{
		{"message_id", "TEXT NOT NULL DEFAULT ''"},
		{"reply_to_message_id", "TEXT NOT NULL DEFAULT ''"},
		{"thread_key", "TEXT NOT NULL DEFAULT ''"},
		{"conversation_kind", "TEXT NOT NULL DEFAULT ''"},
		{"is_wake", "INTEGER NOT NULL DEFAULT 0"},
		{"is_mention_bot", "INTEGER NOT NULL DEFAULT 0"},
		{"ownership_reason", "TEXT NOT NULL DEFAULT ''"},
		{"failure_class", "TEXT NOT NULL DEFAULT ''"},
		{"first_response_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"task_id", "TEXT NOT NULL DEFAULT ''"},
		{"task_revision", "INTEGER NOT NULL DEFAULT 0"},
		{"task_scope_key", "TEXT NOT NULL DEFAULT ''"},
		{"task_action", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err = ensureRuntimeColumn(db, "agent_runs", column.name, column.definition); err != nil {
			return err
		}
	}
	if err = ensureRuntimeColumn(db, "agent_runs", "persona_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err = db.Exec(`CREATE INDEX IF NOT EXISTS agent_runs_task_revision_idx ON agent_runs(task_scope_key, task_id, task_revision)`); err != nil {
		return err
	}
	if err = ensureRuntimeColumn(db, "agent_runs", "agent_instance_id", "TEXT NOT NULL DEFAULT 'legacy-default'"); err != nil {
		return err
	}
	if err = ensureRuntimeColumn(db, "agent_runs", "memory_namespace", "TEXT NOT NULL DEFAULT 'legacy-default'"); err != nil {
		return err
	}
	if _, err = db.Exec("UPDATE agent_runs SET memory_namespace = ? WHERE trim(memory_namespace) = ''", legacyAgentInstanceID); err != nil {
		return err
	}
	// Rows created before instance routing have an empty value. Backfill them
	// into the explicit compatibility scope so scoped reads do not silently
	// omit historical runs after the schema upgrade.
	if _, err = db.Exec("UPDATE agent_runs SET agent_instance_id = ? WHERE trim(agent_instance_id) = ''", legacyAgentInstanceID); err != nil {
		return err
	}
	if err = migrateRecentAttachmentScopes(db); err != nil {
		return err
	}
	for _, column := range []struct{ name, definition string }{
		{"agent_instance_id", "TEXT NOT NULL DEFAULT 'legacy-default'"},
		{"transport", "TEXT NOT NULL DEFAULT 'legacy'"},
		{"transport_instance", "TEXT NOT NULL DEFAULT 'legacy-default'"},
		{"persona_id", "TEXT NOT NULL DEFAULT ''"},
		{"entity_cipher", "BLOB"}, {"query_cipher", "BLOB"},
		{"sources_cipher", "BLOB"}, {"expires_at", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err = ensureRuntimeColumn(db, "agent_search_entities", column.name, column.definition); err != nil {
			return err
		}
	}
	if _, err = db.Exec("DROP INDEX IF EXISTS agent_search_entities_scope_idx"); err != nil {
		return err
	}
	if _, err = db.Exec(`CREATE INDEX IF NOT EXISTS agent_search_entities_scope_idx
		ON agent_search_entities(agent_instance_id, transport, transport_instance, conversation_ref, sender_ref, thread_key, created_at DESC)`); err != nil {
		return err
	}
	if _, err = db.Exec("DROP INDEX IF EXISTS agent_search_entities_expiry_idx"); err != nil {
		return err
	}
	if _, err = db.Exec(`CREATE INDEX IF NOT EXISTS agent_search_entities_expiry_idx
		ON agent_search_entities(agent_instance_id, transport, transport_instance, persona_id, conversation_ref, sender_ref, thread_key, expires_at DESC)`); err != nil {
		return err
	}
	for _, column := range []struct{ name, definition string }{
		{"selected_endpoint_id", "TEXT NOT NULL DEFAULT ''"}, {"selected_model", "TEXT NOT NULL DEFAULT ''"},
		{"route_reason", "TEXT NOT NULL DEFAULT ''"}, {"provider_calls", "INTEGER NOT NULL DEFAULT 0"},
		{"total_duration_ms", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err = ensureRuntimeColumn(db, "agent_runs", column.name, column.definition); err != nil {
			return err
		}
	}
	if err = ensureRuntimeColumn(db, "agent_deliveries", "phase", "TEXT NOT NULL DEFAULT 'terminal'"); err != nil {
		return err
	}
	if err = ensureRuntimeColumn(db, "platform_sent_delivery_parts", "message_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err = db.Exec(`CREATE INDEX IF NOT EXISTS platform_sent_message_idx ON platform_sent_delivery_parts(message_id) WHERE message_id<>''`); err != nil {
		return err
	}
	if err = ensureRuntimeColumn(db, "agent_transport_events", "agent_instance_id", "TEXT NOT NULL DEFAULT 'legacy-default'"); err != nil {
		return err
	}
	if _, err = db.Exec("UPDATE agent_transport_events SET agent_instance_id = ? WHERE trim(agent_instance_id) = ''", legacyAgentInstanceID); err != nil {
		return err
	}
	return nil
}

func migrateRecentAttachmentScopes(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query("PRAGMA table_info(agent_recent_attachments)")
	if err != nil {
		return err
	}
	hasInstance, hasTransportInstance := false, false
	for rows.Next() {
		var index, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err = rows.Scan(&index, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		switch name {
		case "agent_instance_id":
			hasInstance = true
		case "transport_instance":
			hasTransportInstance = true
		}
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if hasInstance && hasTransportInstance {
		return tx.Commit()
	}
	if _, err = tx.Exec("DROP INDEX IF EXISTS agent_recent_attachments_expiry"); err != nil {
		return err
	}
	if _, err = tx.Exec("ALTER TABLE agent_recent_attachments RENAME TO agent_recent_attachments_legacy"); err != nil {
		return err
	}
	if _, err = tx.Exec(`CREATE TABLE agent_recent_attachments (
		agent_instance_id TEXT NOT NULL DEFAULT 'legacy-default',
		transport TEXT NOT NULL,
		transport_instance TEXT NOT NULL DEFAULT 'legacy-default',
		conversation_ref TEXT NOT NULL,
		attachments_cipher BLOB NOT NULL,
		expires_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		PRIMARY KEY (agent_instance_id, transport, transport_instance, conversation_ref)
	)`); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO agent_recent_attachments
		(agent_instance_id, transport, transport_instance, conversation_ref, attachments_cipher, expires_at, updated_at)
		SELECT 'legacy-default', transport, 'legacy-default', conversation_ref, attachments_cipher, expires_at, updated_at
		FROM agent_recent_attachments_legacy`); err != nil {
		return err
	}
	if _, err = tx.Exec("DROP TABLE agent_recent_attachments_legacy"); err != nil {
		return err
	}
	if _, err = tx.Exec("CREATE INDEX agent_recent_attachments_expiry ON agent_recent_attachments(expires_at)"); err != nil {
		return err
	}
	return tx.Commit()
}

func recoverInterruptedRuntime(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO agent_search_queries
		(run_id, query_hash, status, result_cipher, sources_cipher, error_message, created_at, updated_at)
		SELECT run_id, query_hash, status, result_cipher, sources_cipher, error_message, created_at, updated_at
		FROM agent_search_runs`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM agent_search_runs`); err != nil {
		return err
	}
	// Completed caches and failures remain deduplicated within an attempt.
	// Only an explicit task retry may clear a completed failure.
	if _, err = tx.ExecContext(ctx, `DELETE FROM agent_search_queries WHERE status = 'running'`); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.ExecContext(ctx, `UPDATE agent_runs SET state = 'queued', updated_at = ?
		WHERE state = 'running' AND input_cipher IS NOT NULL`, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE agent_task_steps SET status = 'pending', updated_at = ?
		WHERE status = 'running' AND name NOT IN ('generate_image','grok_generate_image','grok_generate_video')
		AND name NOT LIKE 'media_quality:%' AND name NOT LIKE 'media_generation:%'`, now); err != nil {
		return err
	}
	return tx.Commit()
}
