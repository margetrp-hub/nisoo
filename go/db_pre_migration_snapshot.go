package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"erdai-agent-core/internal/sqliteutil"
)

const maxRetainedPreMigrationSnapshots = 5

var writePreMigrationSnapshotManifest = func(path string, data []byte) error {
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

type preMigrationSnapshotManifest struct {
	SourcePath     string `json:"sourcePath"`
	SnapshotFile   string `json:"snapshotFile"`
	FromSchema     int    `json:"fromSchema"`
	ToSchema       int    `json:"toSchema"`
	RuntimeVersion string `json:"runtimeVersion"`
	SHA256         string `json:"sha256"`
	SizeBytes      int64  `json:"sizeBytes"`
	QuickCheck     string `json:"quickCheck"`
	CreatedAt      string `json:"createdAt"`
}

// maybeSnapshotBeforeSchemaUpgrade creates an atomic SQLite online snapshot via
// VACUUM INTO before a real schema upgrade (0 < current < targetSchema),
// verifies the snapshot with PRAGMA quick_check, writes a manifest, and prunes
// older pre-migration snapshots beyond maxRetainedPreMigrationSnapshots.
func maybeSnapshotBeforeSchemaUpgrade(db *sql.DB, dbPath string, targetSchema int) (string, error) {
	if db == nil {
		return "", nil
	}
	trimmedPath := strings.TrimSpace(dbPath)
	if trimmedPath == "" || trimmedPath == ":memory:" || strings.HasPrefix(strings.ToLower(trimmedPath), "file::memory:") {
		return "", nil
	}
	var current int
	if err := db.QueryRow("PRAGMA user_version").Scan(&current); err != nil {
		return "", fmt.Errorf("read current schema version before snapshot: %w", err)
	}
	if current <= 0 || current >= targetSchema {
		return "", nil
	}
	if _, err := os.Stat(trimmedPath); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}

	snapDir := filepath.Join(filepath.Dir(trimmedPath), "snapshots")
	if err := os.MkdirAll(snapDir, 0o700); err != nil {
		return "", fmt.Errorf("create snapshot directory: %w", err)
	}

	baseName := strings.TrimSuffix(filepath.Base(trimmedPath), filepath.Ext(trimmedPath))
	if baseName == "" {
		baseName = "nisoo"
	}
	stamp := time.Now().UTC().Format("20060102T150405.000Z")
	snapName := fmt.Sprintf("%s.pre-v%d-to-v%d-%s.sqlite3", baseName, current, targetSchema, stamp)
	snapPath := filepath.Join(snapDir, snapName)

	// Escape single quotes for SQLite VACUUM INTO literal path.
	escaped := strings.ReplaceAll(filepath.ToSlash(snapPath), "'", "''")
	if _, err := db.Exec("VACUUM INTO '" + escaped + "'"); err != nil {
		_ = os.Remove(snapPath)
		return "", fmt.Errorf("create pre-migration SQLite snapshot: %w", err)
	}

	// Verify snapshot integrity with PRAGMA quick_check before allowing migration.
	checkDB, err := sqliteutil.OpenReadOnly(snapPath)
	if err != nil {
		_ = os.Remove(snapPath)
		return "", fmt.Errorf("open pre-migration snapshot for verification: %w", err)
	}
	var quickResult string
	checkErr := checkDB.QueryRow("PRAGMA quick_check").Scan(&quickResult)
	_ = checkDB.Close()
	if checkErr != nil || !strings.EqualFold(strings.TrimSpace(quickResult), "ok") {
		_ = os.Remove(snapPath)
		return "", fmt.Errorf("pre-migration snapshot integrity check failed (result=%q, err=%v)", quickResult, checkErr)
	}

	digest, sizeBytes, err := fileSHA256AndSize(snapPath)
	if err != nil {
		_ = os.Remove(snapPath)
		return "", fmt.Errorf("hash pre-migration snapshot: %w", err)
	}
	manifest := preMigrationSnapshotManifest{
		SourcePath:     trimmedPath,
		SnapshotFile:   snapName,
		FromSchema:     current,
		ToSchema:       targetSchema,
		RuntimeVersion: erdaiRuntimeVersion,
		SHA256:         digest,
		SizeBytes:      sizeBytes,
		QuickCheck:     "ok",
		CreatedAt:      time.Now().UTC().Format(time.RFC3339Nano),
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = os.Remove(snapPath)
		return "", fmt.Errorf("marshal pre-migration snapshot manifest: %w", err)
	}
	manifestPath := snapPath + ".manifest.json"
	if err := writePreMigrationSnapshotManifest(manifestPath, manifestBytes); err != nil {
		_ = os.Remove(manifestPath)
		_ = os.Remove(snapPath)
		return "", fmt.Errorf("write pre-migration snapshot manifest: %w", err)
	}
	pruneOldPreMigrationSnapshots(snapDir, baseName+".pre-", maxRetainedPreMigrationSnapshots)
	return snapPath, nil
}

func fileSHA256AndSize(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func pruneOldPreMigrationSnapshots(snapDir, prefix string, keep int) {
	if keep <= 0 {
		return
	}
	entries, err := os.ReadDir(snapDir)
	if err != nil {
		return
	}
	type snapItem struct {
		name    string
		modTime time.Time
	}
	var snaps []snapItem
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".sqlite3") {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		snaps = append(snaps, snapItem{name: name, modTime: info.ModTime()})
	}
	if len(snaps) <= keep {
		return
	}
	sort.Slice(snaps, func(i, j int) bool {
		if snaps[i].modTime.Equal(snaps[j].modTime) {
			return snaps[i].name > snaps[j].name
		}
		return snaps[i].modTime.After(snaps[j].modTime)
	})
	for _, old := range snaps[keep:] {
		p := filepath.Join(snapDir, old.name)
		_ = os.Remove(p)
		_ = os.Remove(p + ".manifest.json")
	}
}
