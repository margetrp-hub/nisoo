package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strings"
	"time"
)

// TECH-DEBT E8: Node-local durable KV store for security-critical runtime state
// (swarmguard anti-loop/budget state & partner dispatch idempotency records).
// Strictly execution-layer local — NEVER added to brainSyncTables.
const runtimeSecurityKVSchema = `CREATE TABLE IF NOT EXISTS runtime_security_kv (
	namespace TEXT NOT NULL,
	key TEXT NOT NULL,
	value_json TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (namespace, key)
);
CREATE INDEX IF NOT EXISTS idx_runtime_security_kv_ns_updated ON runtime_security_kv(namespace, updated_at);`

const (
	securityNSStationSwarmGuard  = "swarm_guard"
	securityNSPartnerIdempotency = "partner_idempotency"
	securityKeySwarmGuardState   = "state"
	maxPartnerIdempotencyRows    = 1000
)

func ensureRuntimeSecurityKVTable(db *sql.DB) error {
	if db == nil {
		return nil
	}
	_, err := db.Exec(runtimeSecurityKVSchema)
	return err
}

func (a *AgentRuntime) loadRuntimeSecurityKV(ctx context.Context, namespace, key string) ([]byte, bool) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil, false
	}
	if err := ensureRuntimeSecurityKVTable(a.configStore.db); err != nil {
		return nil, false
	}
	var raw string
	err := a.configStore.readOrPrimaryDB().QueryRowContext(
		ctx,
		`SELECT value_json FROM runtime_security_kv WHERE namespace = ? AND key = ?`,
		namespace, key,
	).Scan(&raw)
	if err != nil {
		return nil, false
	}
	return []byte(raw), true
}

func (a *AgentRuntime) saveRuntimeSecurityKV(ctx context.Context, namespace, key string, payload []byte) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil
	}
	if err := ensureRuntimeSecurityKVTable(a.configStore.db); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := a.configStore.db.ExecContext(
		ctx,
		`INSERT INTO runtime_security_kv (namespace, key, value_json, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(namespace, key) DO UPDATE SET
		   value_json = excluded.value_json,
		   updated_at = excluded.updated_at`,
		namespace, key, string(payload), now,
	)
	return err
}

func (a *AgentRuntime) prunePartnerIdempotencyKV(ctx context.Context) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return
	}
	cutoff := time.Now().UTC().Add(-7 * 24 * time.Hour).Format(time.RFC3339Nano)
	_, _ = a.configStore.db.ExecContext(
		ctx,
		`DELETE FROM runtime_security_kv WHERE namespace = ? AND updated_at < ?`,
		securityNSPartnerIdempotency, cutoff,
	)
	_, _ = a.configStore.db.ExecContext(
		ctx,
		`DELETE FROM runtime_security_kv
		 WHERE namespace = ? AND key NOT IN (
		   SELECT key FROM runtime_security_kv
		   WHERE namespace = ?
		   ORDER BY updated_at DESC
		   LIMIT ?
		 )`,
		securityNSPartnerIdempotency, securityNSPartnerIdempotency, maxPartnerIdempotencyRows,
	)
}

// dispatchIdempotentPersistent guarantees partner dispatch deduplication both
// across concurrent in-flight requests AND across process restarts (TECH-DEBT E8).
func (a *AgentRuntime) dispatchIdempotentPersistent(ctx context.Context, key string, fn func() partnerDispatchResult) partnerDispatchResult {
	cleanKey := strings.TrimSpace(key)
	if cleanKey == "" {
		return fn()
	}
	// Fast-path: check durable SQLite cache before taking in-flight slot.
	if raw, ok := a.loadRuntimeSecurityKV(ctx, securityNSPartnerIdempotency, cleanKey); ok {
		var cached partnerDispatchResult
		if err := json.Unmarshal(raw, &cached); err == nil && strings.TrimSpace(cached.State) != "" {
			return cached
		}
	}
	return dispatchIdempotent(cleanKey, func() partnerDispatchResult {
		// Re-check SQLite inside singleflight in case another restart already stored it.
		if raw, ok := a.loadRuntimeSecurityKV(ctx, securityNSPartnerIdempotency, cleanKey); ok {
			var cached partnerDispatchResult
			if err := json.Unmarshal(raw, &cached); err == nil && strings.TrimSpace(cached.State) != "" {
				return cached
			}
		}
		res := fn()
		if encoded, err := json.Marshal(res); err == nil {
			if saveErr := a.saveRuntimeSecurityKV(context.Background(), securityNSPartnerIdempotency, cleanKey, encoded); saveErr != nil {
				log.Printf("[nisoo:security] persist partner idempotency key=%s failed: %v", cleanKey, saveErr)
			} else {
				a.prunePartnerIdempotencyKV(context.Background())
			}
		}
		return res
	})
}
