package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestStorageRetentionBoundsOrphansGCHistoryAndOldModelPayloads(t *testing.T) {
	t.Parallel()
	runtime := newIdleRuntime(t)
	defer runtime.Close()
	// Stop background retention workers before seeding expired fixtures so startup cleanup cannot race with assertions.
	runtime.cancel()
	runtime.workers.Wait()
	ctx := context.Background()
	now := time.Now().UTC()

	// 1. Orphan health samples older than 24h are pruned, recent (<24h) orphan samples stay.
	if _, err := runtime.configStore.db.Exec(`INSERT INTO model_health_samples(endpoint_id, healthy, latency_ms, checked_at)
		VALUES ('deleted-endpoint', 0, 10, ?), ('recent-orphan', 0, 10, ?)`,
		now.Add(-48*time.Hour).Format(time.RFC3339Nano),
		now.Add(-2*time.Hour).Format(time.RFC3339Nano),
	); err != nil {
		t.Fatal(err)
	}
	if err := runtime.configStore.pruneProviderHealthSamples(ctx, now); err != nil {
		t.Fatal(err)
	}
	var oldOrphan, newOrphan int
	_ = runtime.configStore.db.QueryRow(`SELECT count(*) FROM model_health_samples WHERE endpoint_id='deleted-endpoint'`).Scan(&oldOrphan)
	_ = runtime.configStore.db.QueryRow(`SELECT count(*) FROM model_health_samples WHERE endpoint_id='recent-orphan'`).Scan(&newOrphan)
	if oldOrphan != 0 || newOrphan != 1 {
		t.Fatalf("orphan health retention: old=%d want 0, new=%d want 1", oldOrphan, newOrphan)
	}

	// 2. agent_media_gc_runs is bounded to the newest 200 reports.
	for i := range 205 {
		ts := now.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		if err := runtime.persistMediaGCReport(mediaGCReport{
			ID: fmt.Sprintf("gc-%03d", i), StartedAt: ts, FinishedAt: ts, DryRun: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var gcCount int
	if err := runtime.db.QueryRow(`SELECT count(*) FROM agent_media_gc_runs`).Scan(&gcCount); err != nil {
		t.Fatal(err)
	}
	if gcCount != mediaGCHistoryRetention {
		t.Fatalf("media gc report count = %d, want %d", gcCount, mediaGCHistoryRetention)
	}

	// 3. Old completed model step ciphers (>30d) are nulled out while keeping recent/active ones.
	oldTime := now.Add(-35 * 24 * time.Hour).Format(time.RFC3339Nano)
	freshTime := now.Add(-2 * time.Hour).Format(time.RFC3339Nano)
	if _, err := runtime.db.Exec(`INSERT INTO agent_runs
		(id,event_id,reply_handle,conversation_ref,sender_ref,persona_id,state,created_at,updated_at)
		VALUES
		('run-old','e1','h1','c1','s1','doubao','delivered',?,?),
		('run-fresh','e2','h2','c2','s2','doubao','delivered',?,?)`,
		oldTime, oldTime, freshTime, freshTime,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.db.Exec(`INSERT INTO agent_task_steps
		(id,run_id,step_index,kind,name,status,input_cipher,output_cipher,attempts,created_at,updated_at)
		VALUES
		('step-old','run-old',0,'model','gpt-6.1-sol','succeeded',X'0102',X'0304',1,?,?),
		('step-fresh','run-fresh',0,'model','gpt-6.1-sol','succeeded',X'0506',X'0708',1,?,?)`,
		oldTime, oldTime, freshTime, freshTime,
	); err != nil {
		t.Fatal(err)
	}
	cutoff := now.Add(-30 * 24 * time.Hour).Format(time.RFC3339Nano)
	if err := runtime.pruneCompletedModelStepPayloads(ctx, cutoff); err != nil {
		t.Fatal(err)
	}
	var oldHas, freshHas int
	_ = runtime.db.QueryRow(`SELECT (input_cipher IS NOT NULL) + (output_cipher IS NOT NULL) FROM agent_task_steps WHERE id='step-old'`).Scan(&oldHas)
	_ = runtime.db.QueryRow(`SELECT (input_cipher IS NOT NULL) + (output_cipher IS NOT NULL) FROM agent_task_steps WHERE id='step-fresh'`).Scan(&freshHas)
	if oldHas != 0 || freshHas != 2 {
		t.Fatalf("model step payload prune: oldHas=%d want 0, freshHas=%d want 2", oldHas, freshHas)
	}

	// 4. Historical runtime/config tables prune older terminal rows while preserving active/recent data.
	cutoff15d := now.Add(-15 * 24 * time.Hour).Format(time.RFC3339Nano)
	cutoff35d := oldTime
	cutoff65d := now.Add(-65 * 24 * time.Hour).Format(time.RFC3339Nano)
	cutoff95d := now.Add(-95 * 24 * time.Hour).Format(time.RFC3339Nano)
	runtimeSeeds := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO agent_transport_events(event_id, idempotency_key, created_at) VALUES ('te-old','k-old',?), ('te-new','k-new',?)`, []any{cutoff15d, freshTime}},
		{`INSERT INTO agent_runs(id,event_id,reply_handle,conversation_ref,sender_ref,persona_id,state,created_at,updated_at) VALUES ('run-running','e-run','h-run','c1','s1','doubao','running',?,?)`, []any{cutoff35d, cutoff35d}},
		{`INSERT INTO run_stage_events(run_id,stage,started_at,completed_at,duration_ms) VALUES ('run-old','s',?,?,1), ('run-running','s',?,?,1), ('run-fresh','s',?,?,1)`, []any{cutoff15d, cutoff15d, cutoff15d, cutoff15d, freshTime, freshTime}},
		{`INSERT INTO conversation_events(id,conversation_digest,sender_digest,role,text_cipher,occurred_at,expires_at) VALUES ('ce-old',X'01',X'01','user',X'01',?,?), ('ce-new',X'01',X'01','user',X'01',?,?)`, []any{cutoff35d, freshTime, freshTime, freshTime}},
		{`INSERT INTO relationship_events(event_id,conversation_digest,sender_digest,occurred_at) VALUES ('re-old',X'01',X'01',?), ('re-new',X'01',X'01',?)`, []any{cutoff65d, freshTime}},
		{`INSERT INTO platform_sent_deliveries(delivery_id,sent_at) VALUES ('psd-old',?), ('psd-new',?)`, []any{cutoff35d, freshTime}},
		{`INSERT INTO platform_reply_routes(reply_handle,event_id,route_cipher,created_at,updated_at) VALUES ('prr-old','ev-old',X'01',?,?), ('prr-new','ev-new',X'01',?,?)`, []any{cutoff35d, cutoff35d, freshTime, freshTime}},
		{`INSERT INTO agent_deliveries(id,run_id,reply_handle,payload_json,status,created_at,updated_at) VALUES ('del-old','run-old','h1','{}','delivered',?,?), ('del-new','run-fresh','h2','{}','delivered',?,?)`, []any{cutoff35d, cutoff35d, freshTime, freshTime}},
	}
	for _, seed := range runtimeSeeds {
		if _, err := runtime.db.Exec(seed.query, seed.args...); err != nil {
			t.Fatalf("seed historical runtime rows failed (%s): %v", seed.query, err)
		}
	}
	for _, seed := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO audit_events(actor,action,target_type,created_at) VALUES ('admin','old','tool',?), ('admin','new','tool',?)`, []any{cutoff95d, freshTime}},
		{`INSERT INTO model_usage_events(id,created_at) VALUES ('mu-old',?), ('mu-new',?)`, []any{cutoff95d, freshTime}},
	} {
		if _, err := runtime.configStore.db.Exec(seed.query, seed.args...); err != nil {
			t.Fatalf("seed historical config rows failed (%s): %v", seed.query, err)
		}
	}
	pruned, err := runtime.pruneHistoricalRuntimeTables(ctx, now)
	if err != nil {
		t.Fatalf("pruneHistoricalRuntimeTables failed: %v", err)
	}
	for _, tbl := range []string{
		"agent_transport_events", "run_stage_events", "conversation_events",
		"relationship_events", "platform_sent_deliveries", "platform_reply_routes",
		"agent_deliveries", "agent_runs", "audit_events", "model_usage_events",
	} {
		if pruned[tbl] < 1 {
			t.Fatalf("expected >=1 pruned row for %s, got %+v", tbl, pruned)
		}
	}
	var runningRunCount, freshRunCount int
	_ = runtime.db.QueryRow(`SELECT count(*) FROM agent_runs WHERE id='run-running'`).Scan(&runningRunCount)
	_ = runtime.db.QueryRow(`SELECT count(*) FROM agent_runs WHERE id='run-fresh'`).Scan(&freshRunCount)
	if runningRunCount != 1 || freshRunCount != 1 {
		t.Fatalf("active or recent runs should be preserved: running=%d fresh=%d", runningRunCount, freshRunCount)
	}
}
