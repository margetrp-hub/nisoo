package main

import (
	"context"
	"database/sql"
	"time"
)

const storageRetentionBatchLimit = 1000

func deleteBoundedRows(ctx context.Context, db *sql.DB, query string, args ...any) (int64, error) {
	if db == nil {
		return 0, nil
	}
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, nil
	}
	return affected, nil
}

// pruneHistoricalRuntimeTables bounds unbounded operational and transport log tables
// in small batches to protect SQLite size and write latency. Long-term memories and
// current relationship states are never deleted.
func (a *AgentRuntime) pruneHistoricalRuntimeTables(ctx context.Context, now time.Time) (map[string]int64, error) {
	deleted := map[string]int64{}
	if a == nil {
		return deleted, nil
	}
	nowUTC := now.UTC()
	cutoff14d := nowUTC.Add(-14 * 24 * time.Hour).Format(time.RFC3339Nano)
	cutoff30d := nowUTC.Add(-30 * 24 * time.Hour).Format(time.RFC3339Nano)
	cutoff60d := nowUTC.Add(-60 * 24 * time.Hour).Format(time.RFC3339Nano)
	cutoff90d := nowUTC.Add(-90 * 24 * time.Hour).Format(time.RFC3339Nano)

	var totalDeleted int64
	if a.db != nil {
		runtimeSteps := []struct {
			table string
			query string
			args  []any
		}{
			{
				table: "agent_transport_events",
				query: `DELETE FROM agent_transport_events WHERE event_id IN (
					SELECT event_id FROM agent_transport_events WHERE created_at < ? ORDER BY created_at LIMIT ?
				)`,
				args: []any{cutoff14d, storageRetentionBatchLimit},
			},
			{
				table: "run_stage_events",
				query: `DELETE FROM run_stage_events WHERE id IN (
					SELECT e.id FROM run_stage_events e
					LEFT JOIN agent_runs r ON r.id = e.run_id
					WHERE e.started_at < ? AND (r.id IS NULL OR r.state IN ('delivered','failed','cancelled'))
					ORDER BY e.id LIMIT ?
				)`,
				args: []any{cutoff14d, storageRetentionBatchLimit},
			},
			{
				table: "conversation_events",
				query: `DELETE FROM conversation_events WHERE id IN (
					SELECT id FROM conversation_events WHERE occurred_at < ? ORDER BY occurred_at LIMIT ?
				)`,
				args: []any{cutoff30d, storageRetentionBatchLimit},
			},
			{
				table: "relationship_events",
				query: `DELETE FROM relationship_events WHERE event_id IN (
					SELECT event_id FROM relationship_events WHERE occurred_at < ? ORDER BY occurred_at LIMIT ?
				)`,
				args: []any{cutoff60d, storageRetentionBatchLimit},
			},
			{
				table: "platform_sent_deliveries",
				query: `DELETE FROM platform_sent_deliveries WHERE delivery_id IN (
					SELECT delivery_id FROM platform_sent_deliveries WHERE sent_at < ? ORDER BY sent_at LIMIT ?
				)`,
				args: []any{cutoff30d, storageRetentionBatchLimit},
			},
			{
				table: "platform_reply_routes",
				query: `DELETE FROM platform_reply_routes WHERE reply_handle IN (
					SELECT reply_handle FROM platform_reply_routes WHERE updated_at < ? ORDER BY updated_at LIMIT ?
				)`,
				args: []any{cutoff30d, storageRetentionBatchLimit},
			},
			{
				// Delete terminal deliveries before terminal runs because agent_deliveries has an FK without ON DELETE CASCADE.
				table: "agent_deliveries",
				query: `DELETE FROM agent_deliveries WHERE id IN (
					SELECT d.id FROM agent_deliveries d
					JOIN agent_runs r ON r.id = d.run_id
					WHERE d.updated_at < ? AND d.status IN ('delivered','failed','dead_letter','cancelled')
					  AND r.state IN ('delivered','failed','cancelled')
					ORDER BY d.updated_at LIMIT ?
				)`,
				args: []any{cutoff30d, storageRetentionBatchLimit},
			},
			{
				table: "agent_runs",
				query: `DELETE FROM agent_runs WHERE id IN (
					SELECT r.id FROM agent_runs r
					WHERE r.updated_at < ? AND r.state IN ('delivered','failed','cancelled')
					  AND NOT EXISTS (SELECT 1 FROM agent_deliveries d WHERE d.run_id = r.id)
					ORDER BY r.updated_at LIMIT ?
				)`,
				args: []any{cutoff30d, storageRetentionBatchLimit},
			},
		}
		for _, step := range runtimeSteps {
			n, err := deleteBoundedRows(ctx, a.db, step.query, step.args...)
			if err != nil {
				return deleted, err
			}
			if n > 0 {
				deleted[step.table] = n
				totalDeleted += n
			}
		}
	}

	if a.configStore != nil && a.configStore.db != nil {
		configSteps := []struct {
			table string
			query string
			args  []any
		}{
			{
				table: "audit_events",
				query: `DELETE FROM audit_events WHERE id IN (
					SELECT id FROM audit_events WHERE created_at < ? ORDER BY id LIMIT ?
				)`,
				args: []any{cutoff90d, storageRetentionBatchLimit},
			},
			{
				table: "model_usage_events",
				query: `DELETE FROM model_usage_events WHERE id IN (
					SELECT id FROM model_usage_events WHERE created_at < ? ORDER BY created_at LIMIT ?
				)`,
				args: []any{cutoff90d, storageRetentionBatchLimit},
			},
			{
				table: "knowledge_candidates",
				query: `DELETE FROM knowledge_candidates WHERE id IN (
					SELECT id FROM knowledge_candidates
					WHERE status != 'pending' AND coalesce(reviewed_at, created_at) < ?
					ORDER BY created_at LIMIT ?
				)`,
				args: []any{cutoff30d, storageRetentionBatchLimit},
			},
			{
				table: "notification_inbox",
				query: `DELETE FROM notification_inbox WHERE id IN (
					SELECT id FROM notification_inbox WHERE created_at < ? ORDER BY created_at LIMIT ?
				)`,
				args: []any{cutoff30d, storageRetentionBatchLimit},
			},
		}
		for _, step := range configSteps {
			n, err := deleteBoundedRows(ctx, a.configStore.db, step.query, step.args...)
			if err != nil {
				return deleted, err
			}
			if n > 0 {
				deleted[step.table] = n
				totalDeleted += n
			}
		}
	}

	if totalDeleted > 0 {
		pragma := "PRAGMA wal_checkpoint(PASSIVE)"
		if totalDeleted >= 500 {
			pragma = "PRAGMA wal_checkpoint(TRUNCATE)"
		}
		if a.db != nil {
			_, _ = a.db.ExecContext(ctx, pragma)
			_, _ = a.db.ExecContext(ctx, "PRAGMA optimize")
		}
		if a.configStore != nil && a.configStore.db != nil && (a.db == nil || a.configStore.db != a.db) {
			_, _ = a.configStore.db.ExecContext(ctx, pragma)
			_, _ = a.configStore.db.ExecContext(ctx, "PRAGMA optimize")
		}
		logRuntimeEvent("info", "storage_retention_pruned", "totalDeleted", totalDeleted, "tables", deleted)
	}
	return deleted, nil
}
