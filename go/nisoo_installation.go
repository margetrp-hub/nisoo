package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Journal only rows actually written by the pack, including shared assets. The
// triggers live on this transaction's connection and disappear before commit.
var packTables = []string{"personas", "persona_runtime_profiles", "appearance_libraries", "persona_appearance_libraries", "companion_persona_voices", "persona_traits", "persona_samples", "worldbook_entries", "worldbooks", "worldbook_book_entries", "persona_worldbook_links", "skills"}

const packJournalSchema = `CREATE TABLE IF NOT EXISTS nisoo_installations(id TEXT PRIMARY KEY, installed TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS nisoo_install_rows(installation TEXT NOT NULL REFERENCES nisoo_installations(id) ON DELETE CASCADE, entity TEXT NOT NULL, prior TEXT, applied TEXT);
CREATE INDEX IF NOT EXISTS idx_nisoo_install_rows_installation ON nisoo_install_rows(installation);`

func packColumns(tx *sql.Tx, table string) ([]string, error) {
	rows, err := tx.Query(`SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		columns = append(columns, `"`+strings.ReplaceAll(name, `"`, `""`)+`"`)
	}
	if len(columns) == 0 {
		return nil, errors.New("missing installation table")
	}
	return columns, rows.Err()
}
func packRow(cols []string, prefix string) string {
	return `json_array(` + prefix + strings.Join(cols, ","+prefix) + `)`
}
func beginPackJournal(tx *sql.Tx) (string, error) {
	if _, err := tx.Exec(packJournalSchema); err != nil {
		return "", err
	}
	id, err := randomID("install")
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(`INSERT INTO nisoo_installations VALUES(?,?)`, id, mgmtNow()); err != nil {
		return "", err
	}
	for _, table := range packTables {
		cols, err := packColumns(tx, table)
		if err != nil {
			return "", err
		}
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			old, newRow := packRow(cols, "OLD."), packRow(cols, "NEW.")
			if op == "INSERT" {
				old = "NULL"
			}
			if op == "DELETE" {
				newRow = "NULL"
			}
			// id is generated locally (base64url), table and operation are constants.
			stmt := fmt.Sprintf(`CREATE TEMP TRIGGER journal_%s_%s AFTER %s ON main.%s BEGIN INSERT INTO nisoo_install_rows VALUES('%s','%s',%s,%s); END`, table, op, op, table, id, table, old, newRow)
			if _, err = tx.Exec(stmt); err != nil {
				return "", err
			}
		}
	}
	return id, nil
}
func finishPackJournal(tx *sql.Tx, id string) (string, error) {
	for _, table := range packTables {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			if _, err := tx.Exec(`DROP TRIGGER temp.journal_` + table + `_` + op); err != nil {
				return "", err
			}
		}
	}
	// A merge that did not change anything must not evict an older undo point.
	var changed bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM nisoo_install_rows WHERE installation=?)`, id).Scan(&changed); err != nil {
		return "", err
	}
	if !changed {
		_, err := tx.Exec(`DELETE FROM nisoo_installations WHERE id=?`, id)
		return "", err
	}
	if _, err := tx.Exec(`DELETE FROM nisoo_installations WHERE rowid NOT IN (SELECT rowid FROM nisoo_installations ORDER BY rowid DESC LIMIT ?)`, nisooPackRollbackKeep); err != nil {
		return "", err
	}
	// Also support databases with foreign key cascades disabled.
	_, err := tx.Exec(`DELETE FROM nisoo_install_rows WHERE installation NOT IN (SELECT id FROM nisoo_installations)`)
	return id, err
}
func packChanged() error {
	return &coreAPIError{status: 409, code: "installation_changed", message: "安装内容已有改动，无法安全撤销。请先导出当前版本。"}
}
func (a *AgentRuntime) undoInstallation(id string) (map[string]any, error) {
	s := a.configStore
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(packJournalSchema); err != nil {
		return nil, err
	}
	var installed string
	err = tx.QueryRow(`SELECT installed FROM nisoo_installations WHERE id=?`, id).Scan(&installed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, mgmtNotFound("installation")
	}
	if err != nil {
		return nil, err
	}
	type change struct {
		table         string
		before, after sql.NullString
	}
	rows, err := tx.Query(`SELECT entity,prior,applied FROM nisoo_install_rows WHERE installation=? ORDER BY rowid DESC`, id)
	if err != nil {
		return nil, err
	}
	var changes []change
	for rows.Next() {
		var c change
		if err = rows.Scan(&c.table, &c.before, &c.after); err != nil {
			rows.Close()
			return nil, err
		}
		changes = append(changes, c)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	allowed := map[string]bool{}
	for _, table := range packTables {
		allowed[table] = true
	}
	counts := map[string]int{}
	colsByTable := map[string][]string{}
	removed := 0
	for _, c := range changes {
		if !allowed[c.table] {
			return nil, packChanged()
		}
		cols, ok := colsByTable[c.table]
		if !ok {
			cols, err = packColumns(tx, c.table)
			if err != nil {
				return nil, err
			}
			colsByTable[c.table] = cols
		}
		var before int64
		if err = tx.QueryRow(`SELECT total_changes()`).Scan(&before); err != nil {
			return nil, err
		}
		var q string
		var args []any
		if c.before.Valid {
			var n int
			if err = tx.QueryRow(`SELECT json_array_length(?)`, c.before.String).Scan(&n); err != nil || n != len(cols) {
				return nil, packChanged()
			}
			vals := make([]string, len(cols))
			for i := range cols {
				vals[i] = fmt.Sprintf(`json_extract(?1,'$[%d]')`, i)
			}
			q = `INSERT INTO ` + c.table + ` (` + strings.Join(cols, ",") + `) VALUES (` + strings.Join(vals, ",") + `)`
			args = append(args, c.before.String)
			counts[c.table]++
			if c.after.Valid {
				q = `UPDATE ` + c.table + ` SET (` + strings.Join(cols, ",") + `)=(` + strings.Join(vals, ",") + `)`
			}
		} else {
			q = `DELETE FROM ` + c.table
			if c.table == "personas" {
				removed++
			}
		}
		if c.after.Valid {
			q += ` WHERE ` + packRow(cols, "") + `=?`
			args = append(args, c.after.String)
		}
		if _, err = tx.Exec(q, args...); err != nil {
			return nil, packChanged()
		}
		// A missing row or an additional cascade means another edit depends on this install.
		var after int64
		if err = tx.QueryRow(`SELECT total_changes()`).Scan(&after); err != nil {
			return nil, err
		}
		if after-before != 1 {
			return nil, packChanged()
		}
	}
	if _, err = tx.Exec(`DELETE FROM nisoo_install_rows WHERE installation=?`, id); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(`DELETE FROM nisoo_installations WHERE id=?`, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.hydrateDynamicPersonaVoices()
	_ = s.mgmtAudit("nisoo_pack_rollback", "nisoo_pack", id, []string{fmt.Sprintf("removed:%d", removed)})
	return map[string]any{"ok": true, "removedPersonas": removed, "restored": counts, "rollbackId": id, "restoredFromTime": installed}, nil
}
