// Package sqliteutil centralizes SQLite connection pragmas, lock contention
// retries, and read/write pool setup for the Nisoo core runtime.
package sqliteutil

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

// ApplyPragmas configures WAL, busy timeout, foreign keys, memory temp store,
// page cache size and WAL autocheckpoint on a SQLite connection.
func ApplyPragmas(db *sql.DB, fastMode bool) error {
	synchronous := "NORMAL"
	cacheSize := "-32000"
	if fastMode {
		synchronous = "OFF"
		cacheSize = "-16000"
	}
	_, err := db.Exec(`
		PRAGMA journal_mode = WAL;
		PRAGMA synchronous = ` + synchronous + `;
		PRAGMA busy_timeout = 15000;
		PRAGMA foreign_keys = ON;
		PRAGMA temp_store = MEMORY;
		PRAGMA cache_size = ` + cacheSize + `;
		PRAGMA wal_autocheckpoint = 1000;
	`)
	return err
}

// BuildDSN returns a modernc.org/sqlite DSN with connection-level PRAGMAs
// and immediate write transaction locking so busy_timeout survives pool
// reconnects and avoids DEFERRED read-to-write lock upgrade failures.
func BuildDSN(path string, fastMode bool) string {
	trimmed := strings.TrimSpace(path)
	if isMemoryOrURIPath(trimmed) {
		return trimmed
	}
	absolute, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return trimmed
	}
	uriPath := filepath.ToSlash(absolute)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	syncMode := "NORMAL"
	cacheSize := "-32000"
	if fastMode {
		syncMode = "OFF"
		cacheSize = "-16000"
	}
	query := strings.Join([]string{
		"_pragma=busy_timeout(15000)",
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(" + syncMode + ")",
		"_pragma=foreign_keys(1)",
		"_pragma=temp_store(MEMORY)",
		"_pragma=cache_size(" + cacheSize + ")",
		"_pragma=wal_autocheckpoint(1000)",
		"_txlock=immediate",
	}, "&")
	return (&url.URL{
		Scheme:   "file",
		Path:     uriPath,
		RawQuery: query,
	}).String()
}

// BuildReadOnlyDSN returns a read-only WAL-friendly DSN for concurrent read pools.
func BuildReadOnlyDSN(path string) string {
	trimmed := strings.TrimSpace(path)
	if isMemoryOrURIPath(trimmed) {
		return ""
	}
	absolute, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return ""
	}
	uriPath := filepath.ToSlash(absolute)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	query := strings.Join([]string{
		"mode=ro",
		"_pragma=query_only(1)",
		"_pragma=busy_timeout(15000)",
		"_pragma=temp_store(MEMORY)",
		"_pragma=cache_size(-16000)",
	}, "&")
	return (&url.URL{
		Scheme:   "file",
		Path:     uriPath,
		RawQuery: query,
	}).String()
}

// Open opens a single-writer SQLite connection pool configured with WAL,
// connection-scoped PRAGMAs, immediate transaction locking and busy_timeout.
func Open(path string, fastMode bool) (*sql.DB, error) {
	dsn := BuildDSN(path, fastMode)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if !isMemoryOrURIPath(path) && strings.Contains(dsn, "_pragma=busy_timeout") {
		if err = db.Ping(); err != nil {
			_ = db.Close()
			return nil, err
		}
		return db, nil
	}
	if err = ApplyPragmas(db, fastMode); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// OpenReadOnly opens a concurrent read-only SQLite connection pool against an existing
// WAL database file. Returns (nil, nil) for in-memory or URI paths so callers fall back safely.
func OpenReadOnly(path string) (*sql.DB, error) {
	dsn := BuildReadOnlyDSN(path)
	if dsn == "" {
		return nil, nil
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	poolSize := runtime.GOMAXPROCS(0)
	if poolSize < 4 {
		poolSize = 4
	}
	if poolSize > 8 {
		poolSize = 8
	}
	db.SetMaxOpenConns(poolSize)
	db.SetMaxIdleConns(poolSize)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// TemplateSnapshot caches an initialized clean SQLite database file in memory
// so repeated test databases can clone template bytes instead of re-running
// full schema migrations and seed scripts every time.
type TemplateSnapshot struct {
	mu    sync.Mutex
	bytes []byte
	ready bool
}

// NewTemplateSnapshot returns a reusable SQLite template snapshot cache.
func NewTemplateSnapshot() *TemplateSnapshot {
	return &TemplateSnapshot{}
}

func isMemoryOrURIPath(path string) bool {
	lower := strings.ToLower(strings.TrimSpace(path))
	return lower == "" || lower == ":memory:" || strings.HasPrefix(lower, "file:")
}

// CloneIfFresh writes a cached clean SQLite database into targetPath when
// canUseTemplate is true and targetPath does not yet exist on disk.
func (t *TemplateSnapshot) CloneIfFresh(targetPath string, canUseTemplate bool, buildFn func(tmpPath string) error) (bool, error) {
	if t == nil || !canUseTemplate || isMemoryOrURIPath(targetPath) {
		return false, nil
	}
	if _, err := os.Stat(targetPath); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}

	t.mu.Lock()
	if !t.ready {
		tmpDir, err := os.MkdirTemp("", "erdai-sqlite-tmpl-*")
		if err != nil {
			t.mu.Unlock()
			return false, fmt.Errorf("create template temp dir: %w", err)
		}
		tmpDB := filepath.Join(tmpDir, "template.sqlite3")
		if err := buildFn(tmpDB); err != nil {
			_ = os.RemoveAll(tmpDir)
			t.mu.Unlock()
			return false, err
		}
		// Switch out of WAL and truncate journal before capturing clean bytes.
		if db, openErr := sql.Open("sqlite", tmpDB); openErr == nil {
			_, _ = db.Exec("PRAGMA journal_mode = DELETE; PRAGMA wal_checkpoint(TRUNCATE);")
			_ = db.Close()
		}
		raw, readErr := os.ReadFile(tmpDB)
		_ = os.RemoveAll(tmpDir)
		if readErr != nil {
			t.mu.Unlock()
			return false, fmt.Errorf("read template sqlite bytes: %w", readErr)
		}
		t.bytes = raw
		t.ready = true
	}
	snapshot := t.bytes
	t.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
		return false, fmt.Errorf("create target db dir: %w", err)
	}
	if err := os.WriteFile(targetPath, snapshot, 0o600); err != nil {
		return false, fmt.Errorf("write cloned sqlite file: %w", err)
	}
	return true, nil
}
