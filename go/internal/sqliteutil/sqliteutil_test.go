package sqliteutil

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenConfiguresBusyTimeoutAndHandlesSpecialPaths(t *testing.T) {
	t.Parallel()

	cases := []string{
		filepath.Join(t.TempDir(), "standard.sqlite3"),
		filepath.Join(t.TempDir(), "space # percent% & + .sqlite3"),
		":memory:",
	}
	for _, target := range cases {
		db, err := Open(target, false)
		if err != nil {
			t.Fatalf("Open(%q) failed: %v", target, err)
		}
		var busyTimeout int
		if err := db.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
			_ = db.Close()
			t.Fatalf("PRAGMA busy_timeout on %q failed: %v", target, err)
		}
		if busyTimeout != 15000 {
			_ = db.Close()
			t.Fatalf("busy_timeout on %q = %d, want 15000", target, busyTimeout)
		}
		if _, err := db.Exec("CREATE TABLE IF NOT EXISTS ping (id INTEGER PRIMARY KEY); INSERT INTO ping(id) VALUES (1);"); err != nil {
			_ = db.Close()
			t.Fatalf("write test on %q failed: %v", target, err)
		}
		_ = db.Close()
	}

	dsn := BuildDSN(filepath.Join(t.TempDir(), "x#y?.sqlite3"), false)
	if !strings.Contains(dsn, "_pragma=busy_timeout(15000)") || !strings.Contains(dsn, "_txlock=immediate") {
		t.Fatalf("unexpected BuildDSN output: %q", dsn)
	}

	// Verify read-only connection pool allows concurrent reads and rejects writes.
	dbPath := filepath.Join(t.TempDir(), "readonly.sqlite3")
	rw, err := Open(dbPath, false)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", dbPath, err)
	}
	defer rw.Close()
	if _, err := rw.Exec("CREATE TABLE items (id INTEGER PRIMARY KEY, val TEXT); INSERT INTO items(id, val) VALUES (1, 'ok');"); err != nil {
		t.Fatalf("seed write failed: %v", err)
	}
	ro, err := OpenReadOnly(dbPath)
	if err != nil || ro == nil {
		t.Fatalf("OpenReadOnly failed: ro=%v err=%v", ro, err)
	}
	defer ro.Close()
	var val string
	if err := ro.QueryRow("SELECT val FROM items WHERE id = 1").Scan(&val); err != nil || val != "ok" {
		t.Fatalf("read from ro pool = %q err=%v", val, err)
	}
	if _, err := ro.Exec("INSERT INTO items(id, val) VALUES (2, 'bad')"); err == nil {
		t.Fatal("expected write via OpenReadOnly to be rejected")
	}
	if memRO, memErr := OpenReadOnly(":memory:"); memRO != nil || memErr != nil {
		t.Fatalf("expected nil,nil for :memory: OpenReadOnly, got (%v, %v)", memRO, memErr)
	}
}
