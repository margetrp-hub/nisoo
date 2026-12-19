package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestUnifiedDatabaseSharedPoolPreventsSQLiteBusy(t *testing.T) {
	unifiedPath := filepath.Join(t.TempDir(), "erdai-unified.sqlite3")
	rt, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       unifiedPath,
		ConfigDatabasePath: unifiedPath,
		AdminToken:         "12345678901234567890123456789012",
		RuntimeToken:       "12345678901234567890123456789012",
		EncryptionKey:      "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	})
	if err != nil {
		t.Fatalf("NewAgentRuntime(unified) failed: %v", err)
	}
	defer rt.Close()

	if rt.configStore == nil || !rt.configStore.sharedDB || rt.db != rt.configStore.db {
		t.Fatalf("expected unified database to share single *sql.DB instance (sharedDB=%v samePtr=%v)",
			rt.configStore != nil && rt.configStore.sharedDB, rt.configStore != nil && rt.db == rt.configStore.db)
	}

	var busyTimeout int
	if err := rt.db.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil || busyTimeout != 15000 {
		t.Fatalf("busy_timeout = %d (err=%v), want 15000", busyTimeout, err)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for i := 0; i < 4; i++ {
		ep := fmt.Sprintf("ep-%d", i)
		if _, err := rt.configStore.db.Exec(
			`INSERT INTO model_endpoints (id, provider, model, enabled, capabilities_json, created_at, updated_at) VALUES (?, 'test', ?, 1, '["chat"]', ?, ?)`,
			ep, "m-"+ep, now, now,
		); err != nil {
			t.Fatalf("seed endpoint %s: %v", ep, err)
		}
	}

	// Hammer concurrent health writes, sample pruning and runtime table queries.
	const workers = 16
	const iters = 15
	var wg sync.WaitGroup
	errs := make(chan error, workers*iters)

	for w := 0; w < workers; w++ {
		workerID := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			for i := 0; i < iters; i++ {
				ep := fmt.Sprintf("ep-%d", workerID%4)
				if err := rt.recordProviderHealth(ep, i%2 == 0, 50+i, ""); err != nil {
					errs <- fmt.Errorf("recordProviderHealth(%s): %w", ep, err)
					return
				}
				if i%5 == 0 {
					if err := rt.configStore.pruneProviderHealthSamples(ctx, time.Now().UTC()); err != nil {
						errs <- fmt.Errorf("pruneProviderHealthSamples: %w", err)
						return
					}
				}
				var count int
				if err := rt.db.QueryRow("SELECT count(*) FROM model_health_samples").Scan(&count); err != nil {
					errs <- fmt.Errorf("count model_health_samples: %w", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}
