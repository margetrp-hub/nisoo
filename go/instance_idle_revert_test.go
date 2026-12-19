package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestAgentInstanceIdleAutoRevert(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "idle-revert.sqlite3")
	store, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatalf("openCoreConfigStore: %v", err)
	}
	defer store.Close()

	rt := &AgentRuntime{
		db:          store.db,
		configStore: store,
	}
	if _, err := store.db.Exec(`CREATE TABLE IF NOT EXISTS agent_runs (
		id TEXT PRIMARY KEY,
		agent_instance_id TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("create agent_runs: %v", err)
	}

	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	ts := func(d time.Duration) string {
		return now.Add(d).Format(time.RFC3339Nano)
	}

	// Ensure two personas exist (xiaoman + dafeiyu).
	for _, p := range [][2]string{{"xiaoman", "小助理"}, {"dafeiyu", "大肥鱼"}} {
		if _, err := store.db.Exec(`INSERT OR IGNORE INTO personas(
			id, name, namespace, description, personality, scenario, first_message,
			system_prompt, post_history_instructions, message_example, alternate_greetings_json,
			tags_json, creator, character_version, source_format, source_version, created_at, updated_at
		) VALUES (?, ?, 'default', '', '', '', '', '', '', '', '[]', '[]', '', '1', 'native', '1', ?, ?)`,
			p[0], p[1], ts(-2*time.Hour), ts(-2*time.Hour)); err != nil {
			t.Fatalf("seed persona %s: %v", p[0], err)
		}
	}

	// Instance 1: doubao-qq with defaultPersonaId=xiaoman, idleRevertMinutes=30, currently switched to dafeiyu 40m ago.
	if _, err := store.db.Exec(`INSERT OR REPLACE INTO agent_instances(
		id, display_name, persona_id, policy_template_id, memory_namespace, overrides_json, enabled, created_at, updated_at
	) VALUES (?, ?, ?, NULL, ?, ?, 1, ?, ?)`,
		"doubao-qq", "小助理bot", "dafeiyu", "legacy-default",
		`{"defaultPersonaId":"xiaoman","idleRevertMinutes":30}`,
		ts(-2*time.Hour), ts(-40*time.Minute),
	); err != nil {
		t.Fatalf("insert doubao-qq: %v", err)
	}

	// Instance 2: qq-personal-chat with no auto-revert, switched to dafeiyu 2h ago.
	if _, err := store.db.Exec(`INSERT OR REPLACE INTO agent_instances(
		id, display_name, persona_id, policy_template_id, memory_namespace, overrides_json, enabled, created_at, updated_at
	) VALUES (?, ?, ?, NULL, ?, ?, 1, ?, ?)`,
		"qq-personal-chat", "QQ 私聊", "dafeiyu", "qq-personal-chat",
		`{}`,
		ts(-3*time.Hour), ts(-2*time.Hour),
	); err != nil {
		t.Fatalf("insert qq-personal-chat: %v", err)
	}

	ctx := context.Background()

	// 1. If there was a recent run 10 minutes ago, it must NOT revert yet (still actively chatting).
	if _, err := store.db.Exec(`INSERT INTO agent_runs(id, agent_instance_id, created_at) VALUES ('run-recent', 'doubao-qq', ?)`, ts(-10*time.Minute)); err != nil {
		t.Fatalf("insert recent run: %v", err)
	}
	if target, reverted, err := rt.maybeRevertIdleInstance(ctx, "doubao-qq", now); err != nil || reverted || target != "" {
		t.Fatalf("expected no revert during active chat, got target=%q reverted=%v err=%v", target, reverted, err)
	}

	// 2. Move the latest run to 35 minutes ago (> 30m idle) -> should auto-revert to xiaoman.
	if _, err := store.db.Exec(`UPDATE agent_runs SET created_at = ? WHERE id = 'run-recent'`, ts(-35*time.Minute)); err != nil {
		t.Fatalf("age run: %v", err)
	}
	target, reverted, err := rt.maybeRevertIdleInstance(ctx, "doubao-qq", now)
	if err != nil {
		t.Fatalf("maybeRevertIdleInstance error: %v", err)
	}
	if !reverted || target != "xiaoman" {
		t.Fatalf("expected auto-revert to xiaoman, got target=%q reverted=%v", target, reverted)
	}

	var gotPersona string
	if err := store.db.QueryRow(`SELECT persona_id FROM agent_instances WHERE id = 'doubao-qq'`).Scan(&gotPersona); err != nil || gotPersona != "xiaoman" {
		t.Fatalf("doubao-qq persona_id = %q, err=%v", gotPersona, err)
	}
	var historyCount int
	if err := store.db.QueryRow(`SELECT count(*) FROM persona_switch_history WHERE source = 'idle_auto_revert:agent_instance:doubao-qq' AND old_persona_id = 'dafeiyu' AND new_persona_id = 'xiaoman'`).Scan(&historyCount); err != nil || historyCount != 1 {
		t.Fatalf("expected 1 switch history row, got %d (err=%v)", historyCount, err)
	}

	// 3. Instance without idleRevertMinutes must stay untouched.
	rt.revertAllIdleInstances(ctx, now.Add(2*time.Hour))
	if err := store.db.QueryRow(`SELECT persona_id FROM agent_instances WHERE id = 'qq-personal-chat'`).Scan(&gotPersona); err != nil || gotPersona != "dafeiyu" {
		t.Fatalf("qq-personal-chat persona_id changed unexpectedly: %q (err=%v)", gotPersona, err)
	}
}

func TestActivePersonaIDForInstancePrefersAgentInstance(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "active-instance-persona.sqlite3")
	store, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatalf("openCoreConfigStore: %v", err)
	}
	defer store.Close()

	rt := &AgentRuntime{
		db:          store.db,
		configStore: store,
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, p := range [][2]string{{"xiaoman", "小助理"}, {"dafeiyu", "大肥鱼"}, {"hajimi", "哈吉米"}} {
		if _, err := store.db.Exec(`INSERT OR IGNORE INTO personas(
			id, name, namespace, description, personality, scenario, first_message,
			system_prompt, post_history_instructions, message_example, alternate_greetings_json,
			tags_json, creator, character_version, source_format, source_version, created_at, updated_at
		) VALUES (?, ?, 'default', '', '', '', '', '', '', '', '[]', '[]', '', '1', 'native', '1', ?, ?)`,
			p[0], p[1], now, now); err != nil {
			t.Fatalf("seed persona %s: %v", p[0], err)
		}
	}
	// Global fallback points to xiaoman, while agent instances have switched personas.
	if _, err := store.db.Exec(`UPDATE runtime_config SET active_persona_id = 'xiaoman', updated_at = ? WHERE id = 1`, now); err != nil {
		t.Fatalf("update runtime_config: %v", err)
	}
	if _, err := store.db.Exec(`INSERT OR REPLACE INTO agent_instances(id, display_name, persona_id, policy_template_id, memory_namespace, overrides_json, enabled, created_at, updated_at)
		VALUES ('doubao-qq', '小助理bot', 'dafeiyu', NULL, 'legacy-default', '{}', 1, ?, ?),
		       ('qq-personal-chat', 'QQ 私聊', 'hajimi', NULL, 'qq-personal-chat', '{}', 1, ?, ?)`, now, now, now, now); err != nil {
		t.Fatalf("seed instances: %v", err)
	}
	if _, err := store.db.Exec(`INSERT OR REPLACE INTO agent_instance_connectors(instance_id, connector_id, enabled, priority, created_at, updated_at)
		VALUES ('doubao-qq', 'qq_official', 1, 100, ?, ?),
		       ('qq-personal-chat', 'qq_official', 1, 100, ?, ?)`, now, now, now, now); err != nil {
		t.Fatalf("seed connectors: %v", err)
	}
	if _, err := store.db.Exec(`INSERT OR REPLACE INTO agent_instance_routes(id, instance_id, connector_id, transport, conversation_ref, priority, enabled, created_at, updated_at)
		VALUES ('doubao-qq-default', 'doubao-qq', 'qq_official', 'qq_official', '*', 100, 1, ?, ?),
		       ('qq-personal-private', 'qq-personal-chat', 'qq_official', 'qq_official', 'conv-private', 200, 1, ?, ?)`, now, now, now, now); err != nil {
		t.Fatalf("seed routes: %v", err)
	}

	gotGroup, err := rt.activePersonaIDForInstance("qq_official", "qq_official", "conv-group-main")
	if err != nil || gotGroup != "dafeiyu" {
		t.Fatalf("group active persona = %q (err=%v), want dafeiyu from doubao-qq instance", gotGroup, err)
	}
	gotPrivate, err := rt.activePersonaIDForInstance("qq_official", "qq_official", "conv-private")
	if err != nil || gotPrivate != "hajimi" {
		t.Fatalf("private active persona = %q (err=%v), want hajimi from qq-personal-chat instance", gotPrivate, err)
	}
	gotUnmatched, err := rt.activePersonaIDForInstance("other-connector", "discord", "channel-1")
	if err != nil || gotUnmatched != "xiaoman" {
		t.Fatalf("unmatched fallback persona = %q (err=%v), want xiaoman from runtime_config", gotUnmatched, err)
	}
}
