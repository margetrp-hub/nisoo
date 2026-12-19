package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestMemoryCaptureBatchAndRestart(t *testing.T) {
	cfg := RuntimeConfig{DatabasePath: filepath.Join(t.TempDir(), "runtime.sqlite3"), ConfigDatabasePath: newTestCoreConfigPath(t), AdminToken: "admin-test-token", RuntimeToken: testRuntimeToken, EncryptionKey: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))}
	open := func() *AgentRuntime {
		a, err := NewAgentRuntime(cfg)
		if err != nil {
			t.Fatal(err)
		}
		a.cancel()
		a.workers.Wait()
		return a
	}
	a := open()
	defer func() { a.Close() }()
	ctx := t.Context()
	run := memoryLedgerTestRun("queue", "qq")
	run.CreatedAt = formatStoreTime(time.Now().Add(-time.Minute))
	scope := personaMemoryScope(run.PersonaID, "user", runtimeScopeFromRun(run).userMemoryRef())
	enqueue := func(n int) {
		t.Helper()
		run.EventID = fmt.Sprint(n)
		if err := a.queueCapture(ctx, memoryCapture{Run: run, Message: "我喜欢咖啡", Facts: true}); err != nil {
			t.Fatal(err)
		}
	}
	count := func(want int) {
		t.Helper()
		if err := a.flushCaptures(ctx); err != nil {
			t.Fatal(err)
		}
		list, err := a.memory.ListMemories(ctx, scope, 20)
		if err != nil || len(list) != want {
			t.Fatal(list, err)
		}
	}
	enqueue(1)
	enqueue(1)
	count(0)
	var payload []byte
	if err := a.db.QueryRow(`SELECT payload FROM memory_capture_queue`).Scan(&payload); err != nil || bytes.Contains(payload, []byte("咖啡")) {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a = open()
	for i := 2; i <= 4; i++ {
		enqueue(i)
	}
	count(0)
	enqueue(5)
	count(1)
	items, _ := a.memory.ListMemories(ctx, scope, 20)
	v := items[0]
	changed, ok, err := a.memory.updateMemoryVersion(ctx, scope, v.ID, "偏好已纠正", MemoryMetadata{Source: "admin_correction"}, formatStoreTime(v.UpdatedAt))
	if !ok || err != nil {
		t.Fatal(err)
	}
	if _, err = a.memory.deleteMemoryVersion(ctx, scope, v.ID, formatStoreTime(v.UpdatedAt)); err == nil {
		t.Fatal("accepted stale version")
	}
	if err = a.captureStableMemory(ctx, run, "我喜欢咖啡"); err != nil {
		t.Fatal(err)
	}
	count(1)
	if ok, err = a.memory.deleteMemoryVersion(ctx, scope, v.ID, formatStoreTime(changed.UpdatedAt)); !ok || err != nil {
		t.Fatal(err)
	}
	enqueue(6)
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	a = open()
	a.memory.now = func() time.Time { return time.Now().Add(31 * time.Second) }
	count(0)
	var pending int
	if err = a.db.QueryRow(`SELECT count(*) FROM memory_capture_queue WHERE payload IS NOT NULL`).Scan(&pending); err != nil || pending != 0 {
		t.Fatal(pending, err)
	}
	enqueue(7)
	count(0)
	a.memory.now = func() time.Time { return time.Now().Add(62 * time.Second) }
	count(0)
}

func TestCaptureQueuePoisonRowClearedWithoutStarvation(t *testing.T) {
	cfg := RuntimeConfig{
		DatabasePath:       filepath.Join(t.TempDir(), "runtime.sqlite3"),
		ConfigDatabasePath: newTestCoreConfigPath(t),
		AdminToken:         "admin-test-token",
		RuntimeToken:       testRuntimeToken,
		EncryptionKey:      base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)),
	}
	a, err := NewAgentRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.cancel()
	a.workers.Wait()
	defer func() { _ = a.Close() }()

	ctx := t.Context()
	run := memoryLedgerTestRun("poison-queue", "qq")
	baseTime := time.Now().UTC().Add(-2 * time.Minute)
	scope := personaMemoryScope(run.PersonaID, "user", runtimeScopeFromRun(run).userMemoryRef())
	scopeDigest := a.memory.digest("scope", scope)
	// Insert two poison rows ahead of valid captures: one undecryptable ciphertext
	// and one encrypted invalid JSON payload.
	badJSONCipher, err := a.encrypt([]byte("{not-valid-json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.ExecContext(ctx,
		`INSERT INTO memory_capture_queue (event, scope, payload, queued) VALUES (?, ?, ?, ?), (?, ?, ?, ?)`,
		a.memory.digest("capture", "poison-cipher"), scopeDigest, []byte("corrupted-non-aes-bytes"), baseTime.Unix(),
		a.memory.digest("capture", "poison-json"), scopeDigest, badJSONCipher, baseTime.Add(time.Second).Unix(),
	); err != nil {
		t.Fatal(err)
	}

	run.CreatedAt = formatStoreTime(baseTime.Add(10 * time.Second))
	run.EventID = "valid-after-poison"
	if err := a.queueCapture(ctx, memoryCapture{Run: run, Message: "我喜欢拿铁咖啡", Facts: true}); err != nil {
		t.Fatal(err)
	}

	// Advance clock past queue flush wait so the single valid capture flushes immediately.
	a.memory.now = func() time.Time { return time.Now().UTC().Add(time.Minute) }
	if err := a.flushCaptures(ctx); err != nil {
		t.Fatalf("flushCaptures failed on poison rows: %v", err)
	}

	var pending int
	if err := a.db.QueryRow(`SELECT count(*) FROM memory_capture_queue WHERE payload IS NOT NULL`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("expected all poison and valid rows cleared, still pending=%d", pending)
	}

	list, err := a.memory.ListMemories(ctx, scope, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 {
		t.Fatalf("valid capture queued after poison rows was starved; memories=%+v", list)
	}
}
