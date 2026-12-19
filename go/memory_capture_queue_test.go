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
