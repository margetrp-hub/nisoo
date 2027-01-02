package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func writeTestDB(t *testing.T, path string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}
}

func readMarker(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v string
	if err := db.QueryRow(`SELECT value FROM companion_messages LIMIT 1`).Scan(&v); err != nil {
		t.Fatalf("read marker from %s: %v", path, err)
	}
	return v
}

func TestMigrateLegacyDatabaseWhenCanonicalMissing(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, legacyDatabaseName)
	writeTestDB(t, legacy,
		`CREATE TABLE companion_messages (value TEXT)`,
		`INSERT INTO companion_messages VALUES ('old-user-data')`,
	)
	if err := migrateLegacyLiteDatabase(dir); err != nil {
		t.Fatal(err)
	}
	if got := readMarker(t, filepath.Join(dir, canonicalDBName)); got != "old-user-data" {
		t.Fatalf("migrated marker = %q", got)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("legacy file must be kept as backup: %v", err)
	}
}

func TestMigrateLegacyDatabaseReplacesEmptyShell(t *testing.T) {
	dir := t.TempDir()
	writeTestDB(t, filepath.Join(dir, legacyDatabaseName),
		`CREATE TABLE companion_messages (value TEXT)`,
		`INSERT INTO companion_messages VALUES ('old-user-data')`,
	)
	// Post-rename boot shell: seeded tables only, no user rows.
	writeTestDB(t, filepath.Join(dir, canonicalDBName),
		`CREATE TABLE companion_messages (value TEXT)`,
		`CREATE TABLE personas (id TEXT)`,
		`INSERT INTO personas VALUES ('seed')`,
	)
	if err := migrateLegacyLiteDatabase(dir); err != nil {
		t.Fatal(err)
	}
	if got := readMarker(t, filepath.Join(dir, canonicalDBName)); got != "old-user-data" {
		t.Fatalf("migrated marker = %q", got)
	}
	backups, _ := filepath.Glob(filepath.Join(dir, canonicalDBName+".pre-migration-empty-*"))
	if len(backups) != 1 {
		t.Fatalf("empty shell backup count = %d, want 1", len(backups))
	}
}

func TestMigrateLegacyDatabaseNeverOverwritesUserData(t *testing.T) {
	dir := t.TempDir()
	writeTestDB(t, filepath.Join(dir, legacyDatabaseName),
		`CREATE TABLE companion_messages (value TEXT)`,
		`INSERT INTO companion_messages VALUES ('old-user-data')`,
	)
	writeTestDB(t, filepath.Join(dir, canonicalDBName),
		`CREATE TABLE companion_messages (value TEXT)`,
		`INSERT INTO companion_messages VALUES ('new-user-data')`,
	)
	if err := migrateLegacyLiteDatabase(dir); err != nil {
		t.Fatal(err)
	}
	if got := readMarker(t, filepath.Join(dir, canonicalDBName)); got != "new-user-data" {
		t.Fatalf("canonical data overwritten: %q", got)
	}
}

func TestMigrateLegacyDatabaseNoLegacyNoop(t *testing.T) {
	dir := t.TempDir()
	if err := migrateLegacyLiteDatabase(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, canonicalDBName)); !os.IsNotExist(err) {
		t.Fatalf("canonical DB should not be created without legacy data, stat err=%v", err)
	}
}

func TestMigrateLegacyDatabaseIncludesWALContent(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, legacyDatabaseName)
	db, err := sql.Open("sqlite", legacy)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		`PRAGMA journal_mode=WAL`,
		`CREATE TABLE companion_messages (value TEXT)`,
		`INSERT INTO companion_messages VALUES ('wal-only-data')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	// Keep the connection open so the row lives only in the -wal sidecar.
	defer db.Close()
	if err := migrateLegacyLiteDatabase(dir); err != nil {
		t.Fatal(err)
	}
	if got := readMarker(t, filepath.Join(dir, canonicalDBName)); got != "wal-only-data" {
		t.Fatalf("WAL content lost in migration: %q", got)
	}
}
