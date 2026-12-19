package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"erdai-agent-core/internal/sqliteutil"
)

func TestPreMigrationOnlineSnapshotAndPrune(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "nisoo-test.sqlite3")

	// 1. Create a valid schema v87 DB, then downgrade user_version to 85 to simulate an older DB.
	store1, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatalf("seed db: %v", err)
	}
	if _, err := store1.db.Exec("PRAGMA user_version = 85"); err != nil {
		t.Fatal(err)
	}
	if err := store1.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. Reopen triggers real upgrade 85 -> 87 and must snapshot first.
	store2, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatalf("upgrade db with snapshot: %v", err)
	}
	var upgradedVer int
	if err := store2.db.QueryRow("PRAGMA user_version").Scan(&upgradedVer); err != nil || upgradedVer != nativeCoreSchemaVersion {
		t.Fatalf("upgraded version = %d (want %d), err=%v", upgradedVer, nativeCoreSchemaVersion, err)
	}
	_ = store2.Close()

	snapDir := filepath.Join(dir, "snapshots")
	entries, err := os.ReadDir(snapDir)
	if err != nil {
		t.Fatalf("read snapshots dir: %v", err)
	}
	var snapFiles []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sqlite3") {
			snapFiles = append(snapFiles, filepath.Join(snapDir, e.Name()))
		}
	}
	if len(snapFiles) != 1 {
		t.Fatalf("expected 1 pre-migration snapshot, got %d (%v)", len(snapFiles), snapFiles)
	}

	// Verify snapshot preserves pre-upgrade schema v85 and passes quick_check.
	ro, err := sqliteutil.OpenReadOnly(snapFiles[0])
	if err != nil {
		t.Fatalf("open snapshot read-only: %v", err)
	}
	var snapVer int
	var qc string
	_ = ro.QueryRow("PRAGMA user_version").Scan(&snapVer)
	_ = ro.QueryRow("PRAGMA quick_check").Scan(&qc)
	_ = ro.Close()
	if snapVer != 85 || !strings.EqualFold(qc, "ok") {
		t.Fatalf("snapshot invalid: user_version=%d quick_check=%q", snapVer, qc)
	}

	// Verify manifest JSON exists and has SHA256.
	manifestRaw, err := os.ReadFile(snapFiles[0] + ".manifest.json")
	if err != nil {
		t.Fatalf("read snapshot manifest: %v", err)
	}
	var manifest preMigrationSnapshotManifest
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatalf("parse snapshot manifest: %v", err)
	}
	if manifest.FromSchema != 85 || manifest.ToSchema != nativeCoreSchemaVersion || len(manifest.SHA256) != 64 || manifest.QuickCheck != "ok" {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}

	// 3. Reopening an already up-to-date DB must NOT create duplicate snapshots.
	store3, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatalf("reopen current db: %v", err)
	}
	_ = store3.Close()
	entriesAfter, _ := os.ReadDir(snapDir)
	sqliteCount := 0
	for _, e := range entriesAfter {
		if strings.HasSuffix(e.Name(), ".sqlite3") {
			sqliteCount++
		}
	}
	if sqliteCount != 1 {
		t.Fatalf("reopening current DB created redundant snapshots: count=%d", sqliteCount)
	}
}

func TestPreMigrationSnapshotFailsAndCleansUpWhenManifestWriteFails(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "nisoo-manifest-fail.sqlite3")

	store1, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatalf("seed db: %v", err)
	}
	if _, err := store1.db.Exec("PRAGMA user_version = 85"); err != nil {
		t.Fatal(err)
	}
	if err := store1.Close(); err != nil {
		t.Fatal(err)
	}

	origWriter := writePreMigrationSnapshotManifest
	manifestErr := errors.New("disk full writing manifest")
	writePreMigrationSnapshotManifest = func(path string, data []byte) error {
		return manifestErr
	}
	t.Cleanup(func() {
		writePreMigrationSnapshotManifest = origWriter
	})

	store2, err := openCoreConfigStore(dbPath)
	if store2 != nil {
		_ = store2.Close()
	}
	if !errors.Is(err, manifestErr) {
		t.Fatalf("expected manifest write error %v, got %v", manifestErr, err)
	}

	// Migration must not have advanced user_version when manifest write failed.
	ro, err := sqliteutil.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open db read-only: %v", err)
	}
	var currentVer int
	if err := ro.QueryRow("PRAGMA user_version").Scan(&currentVer); err != nil {
		_ = ro.Close()
		t.Fatalf("read user_version: %v", err)
	}
	_ = ro.Close()
	if currentVer != 85 {
		t.Fatalf("schema version advanced to %d despite snapshot manifest failure", currentVer)
	}

	// Partial/un-audited snapshot files must be cleaned up.
	snapDir := filepath.Join(dir, "snapshots")
	entries, err := os.ReadDir(snapDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read snapshots dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected snapshots dir to be clean after manifest failure, got %d entries", len(entries))
	}
}
