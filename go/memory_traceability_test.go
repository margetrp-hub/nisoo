package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"path/filepath"
	"testing"
)

func TestMemoryDeletionTombstoneBlocksAutoReplayResurrection(t *testing.T) {
	rt, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       filepath.Join(t.TempDir(), "runtime.sqlite3"),
		ConfigDatabasePath: newTestCoreConfigPath(t),
		AdminToken:         "admin-test-token-abcdefghijklmnopqrstuvwxyz",
		RuntimeToken:       testRuntimeToken,
		EncryptionKey:      base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	rt.cancel()
	rt.workers.Wait()

	ctx := context.Background()
	// Real web-chat runs write/recall under mobileOwnerSenderRef; using any
	// other ref here would mask a scope mismatch in production.
	scope := personaMemoryScope("doubao", "user", mobileOwnerSenderRef)

	mem, created, err := rt.memory.AddMemoryWithMetadata(ctx, scope, "用户偏好无糖美式咖啡", MemoryMetadata{
		Source: "auto_capture", Kind: "preference", Confidence: 0.9, Importance: 0.8,
	})
	if err != nil || !created {
		t.Fatalf("add memory failed: created=%v err=%v", created, err)
	}

	usedBefore := rt.collectUsedMemorySummaries(ctx, "doubao", mobileOwnerSenderRef, "美式咖啡", 5)
	if len(usedBefore) == 0 || usedBefore[0].ID != mem.ID {
		t.Fatalf("expected recalled memory summary before delete, got %+v", usedBefore)
	}

	deleted, err := rt.memory.deleteMemoryVersion(ctx, scope, mem.ID, formatStoreTime(mem.UpdatedAt))
	if err != nil || !deleted {
		t.Fatalf("delete memory failed: deleted=%v err=%v", deleted, err)
	}

	// Automated capture replay of the exact same deleted memory must be suppressed by tombstone.
	_, resurrected, err := rt.memory.AddMemoryWithMetadata(ctx, scope, "用户偏好无糖美式咖啡", MemoryMetadata{
		Source: "auto_capture", Kind: "preference", Confidence: 0.9, Importance: 0.8,
	})
	if err != nil || resurrected {
		t.Fatalf("deleted memory resurrected on replay: resurrected=%v err=%v", resurrected, err)
	}

	usedAfter := rt.collectUsedMemorySummaries(ctx, "doubao", mobileOwnerSenderRef, "美式咖啡", 5)
	if len(usedAfter) != 0 {
		t.Fatalf("deleted memory still recalled after deletion: %+v", usedAfter)
	}
}
