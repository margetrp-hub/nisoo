package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMediaGCFailsClosedOnCuratedTableErrorAndBatches(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir

	now := time.Now().UTC()
	oldMod := now.Add(-72 * time.Hour)

	// Seed a curated sticker file + 250 expired unreferenced files (>200 batch threshold).
	curatedName := "sticker_curated_keep.png"
	curatedPath := filepath.Join(mediaDir, curatedName)
	if err := os.WriteFile(curatedPath, []byte("curated-sticker"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(curatedPath, oldMod, oldMod); err != nil {
		t.Fatal(err)
	}

	const expiredCount = 250
	for i := range expiredCount {
		p := filepath.Join(mediaDir, fmt.Sprintf("expired_orphan_%03d.bin", i))
		if err := os.WriteFile(p, []byte("orphan"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, oldMod, oldMod); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Replace persona_stickers with a broken schema missing storage_name -> GC MUST fail closed & delete 0 files.
	if _, err := rt.configStore.db.Exec(`DROP TABLE IF EXISTS persona_stickers`); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`CREATE TABLE persona_stickers (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	policy := documentPolicy{MediaRetentionHours: 24, MediaGCIntervalMinutes: 60}
	reportErr, err := rt.runMediaGCAudited(now, policy, false)
	if err == nil {
		t.Fatalf("expected media GC to fail closed on curated table query error, got report=%+v", reportErr)
	}
	if reportErr.DeletedFiles != 0 {
		t.Fatalf("expected 0 deletions when curated table fails, got %d", reportErr.DeletedFiles)
	}
	if _, statErr := os.Stat(curatedPath); statErr != nil {
		t.Fatalf("curated file was deleted despite fail-closed error: %v", statErr)
	}

	// 2. Restore valid persona_stickers table containing curatedName -> GC must protect curatedName and batch-delete all 250 orphans.
	if _, err := rt.configStore.db.Exec(`DROP TABLE persona_stickers`); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(`
		CREATE TABLE persona_stickers (
			id TEXT PRIMARY KEY,
			persona_id TEXT NOT NULL,
			storage_name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1
		)
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(
		`INSERT INTO persona_stickers (id, persona_id, storage_name, enabled) VALUES ('stk-keep', 'doubao', ?, 1)`,
		curatedName,
	); err != nil {
		t.Fatal(err)
	}

	reportOK, err := rt.runMediaGCAudited(now, policy, false)
	if err != nil {
		t.Fatalf("expected media GC to succeed once table restored, got %v", err)
	}
	if reportOK.DeletedFiles != expiredCount {
		t.Fatalf("expected %d expired files deleted across batches, got %d (report=%+v)", expiredCount, reportOK.DeletedFiles, reportOK)
	}
	if reportOK.ProtectedFiles < 1 {
		t.Fatalf("expected curated sticker protected, report=%+v", reportOK)
	}
	if _, statErr := os.Stat(curatedPath); statErr != nil {
		t.Fatalf("curated sticker must remain on disk after GC: %v", statErr)
	}
}
