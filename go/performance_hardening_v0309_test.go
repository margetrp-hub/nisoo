package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"erdai-agent-core/internal/sqliteutil"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeliveryWakeSignaledOnProgressAndImmediateTerminal(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	drain := func() {
		for {
			select {
			case <-rt.deliveryWake:
			default:
				return
			}
		}
	}

	now := time.Now().UTC()
	run := insertHonestyTestRun(t, rt, "run-wake-test", "conv-wake", "sender-w", "group", "running", now)

	drain()
	if err := rt.enqueueDelivery(run, agentReply{Text: "接单啦，马上去拍！"}, "progress", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-rt.deliveryWake:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected immediate deliveryWake after progress enqueue")
	}

	drain()
	if err := rt.enqueueDelivery(run, agentReply{Text: "图好了。"}, "terminal", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-rt.deliveryWake:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected immediate deliveryWake after zero-delay terminal enqueue")
	}
}

func TestMCPToolDiscoveryUsesTTLCacheAndInvalidatesOnUpdate(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	cfgJSON, _ := json.Marshal(map[string]any{
		"allowedTools":       []string{"search_docs"},
		"allowedAuthorities": []string{"member", "admin"},
		"approvalMode":       "auto",
		"timeoutSeconds":     3,
	})
	if _, err := rt.configStore.db.Exec(
		`INSERT INTO mcp_servers (id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json, created_at, updated_at)
		 VALUES ('srv-cache', 'Cache Docs', 'http', 'https://127.0.0.1:1/mcp', '', '[]', 'docs_', 1, ?, ?, ?)`,
		string(cfgJSON), now, now,
	); err != nil {
		t.Fatal(err)
	}

	policy := runtimeMCPServer{
		ID:             "srv-cache",
		Name:           "Cache Docs",
		Transport:      "http",
		ApprovalMode:   "auto",
		AllowedTools:   []string{"search_docs"},
		TimeoutSeconds: 3,
	}
	cacheKey := "srv-cache|" + now + "|admin|search_docs"
	rt.mcpDiscoverMu.Lock()
	rt.mcpDiscoverCache[cacheKey] = mcpDiscoverCacheEntry{
		expiresAt: time.Now().Add(time.Minute),
		tools: []nativeMCPTool{{
			Name:        "search_docs",
			Description: "cached search docs",
			InputSchema: map[string]any{"type": "object"},
		}},
	}
	rt.mcpDiscoverMu.Unlock()

	got, err := rt.discoverNativeMCPTools(context.Background(), policy, "admin", true)
	if err != nil {
		t.Fatalf("expected cached MCP discovery without dialing blocked endpoint, got err=%v", err)
	}
	if len(got) != 1 || got[0].Name != "search_docs" {
		t.Fatalf("unexpected cached MCP tools: %+v", got)
	}
	// Mutating returned schema must not corrupt cached copy.
	got[0].InputSchema["mutated"] = true
	gotAgain, err := rt.discoverNativeMCPTools(context.Background(), policy, "admin", true)
	if err != nil || gotAgain[0].InputSchema["mutated"] != nil {
		t.Fatalf("expected deep-cloned cached MCP schema, err=%v got=%+v", err, gotAgain)
	}

	// Bumping mcp_servers.updated_at invalidates cache key and falls through to transport dial.
	later := time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`UPDATE mcp_servers SET updated_at = ? WHERE id = 'srv-cache'`, later); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.discoverNativeMCPTools(context.Background(), policy, "admin", true); err == nil {
		t.Fatalf("expected cache miss after updated_at bump to hit blocked loopback check")
	}
}

func TestAllReadOnlyToolCallsRecognizesReadOnlyMCPTools(t *testing.T) {
	makeCalls := func(names ...string) []chatToolCall {
		calls := make([]chatToolCall, len(names))
		for i, name := range names {
			calls[i].Function.Name = name
		}
		return calls
	}
	if !allReadOnlyToolCalls(makeCalls("cloudflare_search_docs", "docs_get_library_docs", "watch_query_status")) {
		t.Fatalf("expected read-only MCP query tools to allow parallel execution")
	}
	if allReadOnlyToolCalls(makeCalls("cloudflare_search_docs", "github_create_issue")) {
		t.Fatalf("expected mutating MCP tool to disable read-only parallel batch")
	}
	if allReadOnlyToolCalls(makeCalls("local_run_command")) {
		t.Fatalf("expected run_ tool to be treated as non-read-only")
	}
}

func explainQueryPlanLines(t *testing.T, db *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed for %q: %v", query, err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("scan EXPLAIN QUERY PLAN: %v", err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows.Err: %v", err)
	}
	return lines
}

func TestSQLiteStage2AExplainQueryPlans(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	monthStart := time.Now().UTC().Format("2006-01") + "-01T00:00:00Z"

	cases := []struct {
		name           string
		db             *sql.DB
		query          string
		args           []any
		wantSubstrings []string
		forbidSubstr   []string
	}{
		{
			name:           "processNext_empty_check",
			db:             rt.readOrPrimaryDB(),
			query:          `SELECT EXISTS(SELECT 1 FROM agent_runs WHERE state = 'queued' ORDER BY created_at LIMIT 1)`,
			wantSubstrings: []string{"agent_runs_queued_idx"},
			forbidSubstr:   []string{"SCAN agent_runs", "USE TEMP B-TREE"},
		},
		{
			name: "processNext_claim_subquery",
			db:   rt.db,
			query: `SELECT id FROM agent_runs
				WHERE state = 'queued'
				  AND NOT EXISTS (
					SELECT 1 FROM agent_runs busy
					WHERE busy.conversation_ref = agent_runs.conversation_ref
					  AND busy.transport = agent_runs.transport
					  AND busy.transport_instance = agent_runs.transport_instance
					  AND busy.state = 'running'
					  AND busy.id <> agent_runs.id
					  AND busy.updated_at >= ?
					  AND NOT EXISTS (
						SELECT 1 FROM agent_deliveries progress
						WHERE progress.run_id = busy.id AND progress.phase = 'progress'
						  AND progress.status <> 'cancelled'
					  )
				  )
				ORDER BY created_at, rowid LIMIT 1`,
			args:           []any{now},
			wantSubstrings: []string{"agent_runs_queued_idx", "agent_runs_running_scope_idx", "agent_deliveries_run_phase_status_idx"},
			forbidSubstr:   []string{"SCAN agent_runs", "SCAN agent_deliveries", "USE TEMP B-TREE"},
		},
		{
			name: "leaseTransportDeliveries_empty_check",
			db:   rt.readOrPrimaryDB(),
			query: `SELECT CASE
				WHEN EXISTS(SELECT 1 FROM agent_deliveries WHERE status = 'pending')
				  OR EXISTS(SELECT 1 FROM agent_deliveries WHERE status = 'sending')
				THEN 1 ELSE 0 END`,
			wantSubstrings: []string{"agent_deliveries_pending_idx", "agent_deliveries_sending_idx"},
			forbidSubstr:   []string{"SCAN agent_deliveries", "USE TEMP B-TREE"},
		},
		{
			name: "leaseTransportDeliveries_fifo_and_earlier_multi_index_or",
			db:   rt.db,
			query: `SELECT d.id FROM agent_deliveries d JOIN agent_runs r ON r.id = d.run_id
				WHERE d.status = 'pending' AND (d.next_attempt_at IS NULL OR julianday(d.next_attempt_at) <= julianday(?))
				AND NOT EXISTS (
					SELECT 1 FROM agent_deliveries earlier JOIN agent_runs er ON er.id = earlier.run_id
					WHERE (earlier.status = 'sending' OR (earlier.status = 'pending' AND earlier.rowid < d.rowid))
					AND earlier.id <> d.id
					AND er.transport = r.transport AND er.transport_instance = r.transport_instance
					AND er.conversation_ref = r.conversation_ref
				)
				ORDER BY d.rowid LIMIT 10`,
			args:           []any{now},
			wantSubstrings: []string{"agent_deliveries_pending_idx", "agent_deliveries_sending_idx"},
			forbidSubstr:   []string{"SCAN agent_deliveries", "USE TEMP B-TREE"},
		},
		{
			name:           "leaseTransportDeliveries_stale_reclaim",
			db:             rt.db,
			query:          `SELECT id FROM agent_deliveries WHERE status = 'sending' AND julianday(lease_expires_at) <= julianday(?)`,
			args:           []any{now},
			wantSubstrings: []string{"agent_deliveries_sending_idx"},
			forbidSubstr:   []string{"SCAN agent_deliveries"},
		},
		{
			name:           "budget_guard_workspace_monthly_spend",
			db:             rt.configStore.readOrPrimaryDB(),
			query:          `SELECT COALESCE(SUM(estimated_cost), 0) FROM model_usage_events WHERE created_at >= ?`,
			args:           []any{monthStart},
			wantSubstrings: []string{"COVERING INDEX idx_model_usage_created_cost"},
			forbidSubstr:   []string{"SCAN model_usage_events"},
		},
		{
			name:           "budget_guard_project_monthly_spend",
			db:             rt.configStore.readOrPrimaryDB(),
			query:          `SELECT COALESCE(SUM(estimated_cost), 0) FROM model_usage_events WHERE project_id = ? AND created_at >= ?`,
			args:           []any{"proj-1", monthStart},
			wantSubstrings: []string{"COVERING INDEX idx_model_usage_project_created_cost"},
			forbidSubstr:   []string{"SCAN model_usage_events"},
		},
		{
			name:           "run_timeline_stats_range",
			db:             rt.readOrPrimaryDB(),
			query:          `SELECT state, COALESCE(error_code, ''), failure_class, first_response_ms FROM agent_runs WHERE created_at >= ?`,
			args:           []any{now},
			wantSubstrings: []string{"agent_runs_created_idx"},
			forbidSubstr:   []string{"SCAN agent_runs"},
		},
		{
			name:           "run_timeline_transport_dispositions",
			db:             rt.readOrPrimaryDB(),
			query:          `SELECT disposition || ':' || reason, count(*) FROM agent_transport_events WHERE created_at >= ? GROUP BY disposition, reason`,
			args:           []any{now},
			wantSubstrings: []string{"agent_transport_events_created_idx"},
			forbidSubstr:   []string{"SCAN agent_transport_events"},
		},
		{
			name:           "execution_receipts_by_session",
			db:             rt.configStore.readOrPrimaryDB(),
			query:          `SELECT id FROM execution_receipts WHERE session_id = ? ORDER BY created_at DESC LIMIT 20`,
			args:           []any{"sess-1"},
			wantSubstrings: []string{"idx_execution_receipts_session_created"},
			forbidSubstr:   []string{"SCAN execution_receipts", "USE TEMP B-TREE"},
		},
		{
			name:           "execution_receipts_by_work",
			db:             rt.configStore.readOrPrimaryDB(),
			query:          `SELECT id FROM execution_receipts WHERE work_id = ? ORDER BY created_at DESC LIMIT 20`,
			args:           []any{"work-1"},
			wantSubstrings: []string{"idx_execution_receipts_work_created"},
			forbidSubstr:   []string{"SCAN execution_receipts", "USE TEMP B-TREE"},
		},
		{
			name:           "knowledge_chunks_namespace_scan",
			db:             rt.configStore.readOrPrimaryDB(),
			query:          `SELECT id FROM knowledge_chunks WHERE namespace = ? ORDER BY document_id, ordinal`,
			args:           []any{"default"},
			wantSubstrings: []string{"idx_knowledge_chunks_ns_doc"},
			forbidSubstr:   []string{"SCAN knowledge_chunks", "USE TEMP B-TREE"},
		},
		{
			name:           "agent_task_artifacts_fk_cascade",
			db:             rt.readOrPrimaryDB(),
			query:          `SELECT kind, local_path FROM agent_task_artifacts WHERE run_id = ?`,
			args:           []any{"run-1"},
			wantSubstrings: []string{"agent_task_artifacts_run_idx"},
			forbidSubstr:   []string{"SCAN agent_task_artifacts"},
		},
		{
			name:           "run_stage_events_observability",
			db:             rt.readOrPrimaryDB(),
			query:          `SELECT count(*), max(completed_at) FROM run_stage_events WHERE stage = 'retrieval_query' AND completed_at >= ?`,
			args:           []any{now},
			wantSubstrings: []string{"run_stage_events_stage_completed_idx"},
			forbidSubstr:   []string{"SCAN run_stage_events"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lines := explainQueryPlanLines(t, tc.db, tc.query, tc.args...)
			joined := strings.Join(lines, "\n")
			for _, want := range tc.wantSubstrings {
				if !strings.Contains(joined, want) {
					t.Errorf("plan missing %q:\n%s", want, joined)
				}
			}
			for _, forbid := range tc.forbidSubstr {
				if strings.Contains(joined, forbid) {
					t.Errorf("plan contains forbidden %q:\n%s", forbid, joined)
				}
			}
		})
	}

	// Verify knowledge_chunks_fts triggers use rowid = old.rowid and keep FTS5 synchronized.
	var adSQL string
	if err := rt.configStore.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='trigger' AND name='knowledge_chunks_ad'`).Scan(&adSQL); err != nil {
		t.Fatalf("query knowledge_chunks_ad trigger: %v", err)
	}
	if !strings.Contains(adSQL, "WHERE rowid = old.rowid") {
		t.Fatalf("knowledge_chunks_ad trigger does not use rowid lookup: %s", adSQL)
	}
	if _, err := rt.configStore.db.Exec(`INSERT INTO knowledge_documents (id, namespace, title, source_uri, content, content_hash, metadata_json, created_at, updated_at) VALUES ('doc-fts-rowid', 'default', 'Rowid Test', '', 'hello trigram fts5', 'hash-fts-rowid', '{}', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`INSERT INTO knowledge_chunks (id, document_id, namespace, ordinal, title, content, content_hash, token_estimate, created_at, updated_at) VALUES ('chk-fts-rowid', 'doc-fts-rowid', 'default', 0, 'Rowid Test', 'uniqueftsrowidtoken', 'chkhash1', 3, ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	var cnt int
	if err := rt.configStore.db.QueryRow(`SELECT COUNT(*) FROM knowledge_chunks_fts WHERE knowledge_chunks_fts MATCH 'uniqueftsrowidtoken'`).Scan(&cnt); err != nil || cnt != 1 {
		t.Fatalf("FTS5 insert sync count=%d err=%v", cnt, err)
	}
	if _, err := rt.configStore.db.Exec(`DELETE FROM knowledge_chunks WHERE id = 'chk-fts-rowid'`); err != nil {
		t.Fatal(err)
	}
	if err := rt.configStore.db.QueryRow(`SELECT COUNT(*) FROM knowledge_chunks_fts WHERE knowledge_chunks_fts MATCH 'uniqueftsrowidtoken'`).Scan(&cnt); err != nil || cnt != 0 {
		t.Fatalf("FTS5 delete via rowid count=%d err=%v", cnt, err)
	}
}

func newBenchRuntime(b *testing.B) *AgentRuntime {
	b.Helper()
	dbPath := filepath.Join(b.TempDir(), "bench-runtime.sqlite3")
	db, err := sqliteutil.Open(dbPath, true)
	if err != nil {
		b.Fatal(err)
	}
	if err := initRuntimeCoreSchema(db); err != nil {
		_ = db.Close()
		b.Fatal(err)
	}
	ro, err := sqliteutil.OpenReadOnly(dbPath)
	if err != nil {
		_ = db.Close()
		b.Fatal(err)
	}
	return &AgentRuntime{db: db, readDB: ro, ownsReadDB: true}
}

func BenchmarkProcessNextEmptyQueue(b *testing.B) {
	rt := newBenchRuntime(b)
	defer rt.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := rt.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO agent_runs (id, event_id, reply_handle, conversation_ref, sender_ref, state, created_at, updated_at) VALUES (?, ?, 'rh', 'conv-1', 'u1', 'delivered', ?, ?)`)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 10000; i++ {
		id := fmt.Sprintf("hist-run-%d", i)
		if _, err := stmt.Exec(id, "evt-"+id, now, now); err != nil {
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if rt.processNext(ctx) {
			b.Fatal("expected empty queue")
		}
	}
}

func BenchmarkLeaseTransportDeliveriesEmpty(b *testing.B) {
	rt := newBenchRuntime(b)
	defer rt.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := rt.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO agent_runs (id, event_id, reply_handle, conversation_ref, sender_ref, state, created_at, updated_at) VALUES ('run-hist-0', 'evt-hist-0', 'rh', 'conv-1', 'u1', 'delivered', ?, ?)`, now, now); err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO agent_deliveries (id, run_id, reply_handle, payload_json, phase, status, attempts, created_at, updated_at) VALUES (?, 'run-hist-0', 'rh', '{"text":"ok"}', 'terminal', 'delivered', 1, ?, ?)`)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 10000; i++ {
		if _, err := stmt.Exec(fmt.Sprintf("del-hist-%d", i), now, now); err != nil {
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items, err := rt.leaseTransportDeliveries(ctx, "bench-consumer", 10, 30)
		if err != nil || len(items) != 0 {
			b.Fatalf("unexpected lease result: len=%d err=%v", len(items), err)
		}
	}
}

func BenchmarkWarmReopenCoreConfig(b *testing.B) {
	path := filepath.Join(b.TempDir(), "warm-core.sqlite3")
	store, err := openCoreConfigStore(path)
	if err != nil {
		b.Fatal(err)
	}
	_ = store.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, err := openCoreConfigStore(path)
		if err != nil {
			b.Fatal(err)
		}
		_ = s.Close()
	}
}

func BenchmarkEvaluateContentBoundary(b *testing.B) {
	policy, err := decodeContentBoundaryPolicy([]byte(nativeContentBoundaryPolicyDefaults))
	if err != nil {
		b.Fatal(err)
	}
	msg := "今天下午我们一起去咖啡店写代码，顺便聊聊周末安排吧"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = evaluateContentBoundary(policy, msg)
	}
}

func BenchmarkStreamingThinkFilterPush(b *testing.B) {
	var f streamingThinkFilter
	token := "今天天气挺不错的，我们继续推进下一步计划。"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := f.Push(token)
		if out == "" {
			b.Fatal("empty token")
		}
	}
}

func BenchmarkDerivePasswordKey(b *testing.B) {
	salt := []byte("0123456789abcdef")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		key := derivePasswordKey("benchmark-admin-password-123", salt, 120000)
		if len(key) != 32 {
			b.Fatalf("unexpected key len %d", len(key))
		}
	}
}
