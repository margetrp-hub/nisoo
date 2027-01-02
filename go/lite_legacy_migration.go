package main

import (
	"database/sql"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Legacy data-file names from before the nisoo rename (v2026.1230.1 renamed
// the canonical database to nisoo.sqlite3 without migrating existing data,
// orphaning old users' memory/sessions/personas in the old file).
const (
	legacyDatabaseName = "erdai-agent-core.sqlite3"
	canonicalDBName    = "nisoo.sqlite3"
)

// migrateLegacyLiteDatabase moves a pre-rename database into place when the
// canonical database is missing or is an empty shell created by a post-rename
// boot that never saw the old data. Safety rules:
//   - If the canonical DB already holds user data, it wins; nothing is touched.
//   - The legacy file is copied (never moved/deleted), so a failed migration
//     loses nothing and the original stays as a backup.
//   - WAL sidecars are checkpointed into the copy via SQLite itself
//     (VACUUM INTO), so unmerged -wal content is not lost; if that fails we
//     fall back to copying db/-wal/-shm as a set.
//   - An empty canonical shell is renamed aside (timestamped backup), not
//     deleted, before the legacy copy takes its place.
func migrateLegacyLiteDatabase(dataDir string) error {
	legacyPath := filepath.Join(dataDir, legacyDatabaseName)
	canonicalPath := filepath.Join(dataDir, canonicalDBName)

	legacyInfo, err := os.Stat(legacyPath)
	if err != nil || legacyInfo.Size() == 0 {
		return nil // no legacy database to migrate
	}
	if !sqliteFileHasTables(legacyPath) {
		return nil // legacy file is not a real database; nothing to move
	}
	// Note: we do not require proof of user rows in the legacy file. When
	// the canonical DB is missing or holds no user data, copying the legacy
	// database over it cannot lose anything, and requiring user-row proof
	// would strand installs whose data lives in tables we did not list.

	if _, err := os.Stat(canonicalPath); err == nil {
		if sqliteFileHasUserData(canonicalPath) {
			log.Printf("nisoo: legacy database %s present but %s already holds data; leaving both untouched", legacyPath, canonicalPath)
			return nil
		}
		// Empty shell from a post-rename boot: set it (and sidecars) aside.
		stamp := time.Now().Format("20060102-150405")
		for _, suffix := range []string{"", "-wal", "-shm"} {
			src := canonicalPath + suffix
			if _, err := os.Stat(src); err != nil {
				continue
			}
			dst := canonicalPath + ".pre-migration-empty-" + stamp + suffix
			if err := os.Rename(src, dst); err != nil {
				return fmt.Errorf("set aside empty canonical database %s: %w", src, err)
			}
		}
		log.Printf("nisoo: empty %s set aside before legacy migration", canonicalPath)
	}

	if err := copySQLiteDatabase(legacyPath, canonicalPath); err != nil {
		// Never leave a partial canonical DB behind: the next boot would
		// treat it as real and skip migration forever.
		for _, suffix := range []string{"", "-wal", "-shm"} {
			_ = os.Remove(canonicalPath + suffix)
		}
		return fmt.Errorf("migrate legacy database %s -> %s: %w (legacy file left untouched)", legacyPath, canonicalPath, err)
	}
	if !sqliteFileHasTables(canonicalPath) {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			_ = os.Remove(canonicalPath + suffix)
		}
		return fmt.Errorf("migrate legacy database %s: copied database failed verification (legacy file left untouched)", legacyPath)
	}
	log.Printf("nisoo: migrated legacy database %s -> %s (legacy file kept as backup)", legacyPath, canonicalPath)
	return nil
}

// sqliteFileHasTables reports whether path is a readable SQLite database
// with at least one user table.
func sqliteFileHasTables(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return false
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return false
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&n); err != nil {
		return false
	}
	return n > 0
}

// userDataTables are tables that stay empty on a fresh boot and only fill
// through real use. A freshly bootstrapped nisoo database seeds ~35 tables
// (personas, worldbooks, samples, routing profiles, ...), so seed rows must
// not count as user data -- otherwise the empty shell created by a
// post-rename boot would block migration of the real legacy database.
var userDataTables = []string{
	"companion_messages", "companion_sessions", "companion_reminders",
	"companion_vault_items", "companion_workshop_items",
	"companion_reflection_logs", "agent_memories", "relationship_memories",
	"memory_capture_queue", "conversation_episodes", "conversation_events",
	"swarm_delegations", "runs", "agent_runs", "durable_jobs",
	"model_usage_events", "brain_oplog", "provider_connections",
	"model_endpoints", "custom_reply_styles", "persona_stickers",
	"persona_switch_history", "knowledge_candidates", "audit_events",
	"chat_messages", "chat_sessions", "memories", "partner_rooms",
}

// sqliteFileHasUserData reports whether the SQLite file at path holds real
// user data (see userDataTables). Unreadable files report true so we never
// overwrite data we cannot inspect. A database with none of the known
// tables (foreign/test schema) counts as having data if any table has rows.
func sqliteFileHasUserData(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return false
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return true
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return true
	}
	present := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil {
			present[strings.ToLower(name)] = true
		}
	}
	_ = rows.Close()
	if len(present) == 0 {
		return false
	}
	known := 0
	for _, table := range userDataTables {
		if !present[table] {
			continue
		}
		known++
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM "` + table + `"`).Scan(&n); err == nil && n > 0 {
			return true
		}
	}
	if known > 0 {
		return false
	}
	for name := range present {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM "` + strings.ReplaceAll(name, `"`, `""`) + `"`).Scan(&n); err == nil && n > 0 {
			return true
		}
	}
	return false
}

// copySQLiteDatabase copies src to dst, checkpointing WAL content into the
// copy. VACUUM INTO produces a single consistent file; if it fails (e.g.
// exotic schema), fall back to copying the db/-wal/-shm set byte for byte.
func copySQLiteDatabase(src, dst string) error {
	tmp := dst + ".migrating"
	_ = os.Remove(tmp)
	db, err := sql.Open("sqlite", "file:"+src+"?mode=ro")
	if err == nil {
		db.SetMaxOpenConns(1)
		_, vacErr := db.Exec(`VACUUM INTO '` + strings.ReplaceAll(tmp, `'`, `''`) + `'`)
		_ = db.Close()
		if vacErr == nil {
			if err := os.Chmod(tmp, 0o600); err != nil {
				_ = os.Remove(tmp)
				return err
			}
			return os.Rename(tmp, dst)
		}
		_ = os.Remove(tmp)
		log.Printf("nisoo: VACUUM INTO failed for %s (%v); falling back to file-set copy", src, vacErr)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := copyFilePreserve(src+suffix, dst+suffix); err != nil {
			if suffix == "" {
				return err
			}
			// Missing sidecars are fine; other errors are not.
			if !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

func copyFilePreserve(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".migrating"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
