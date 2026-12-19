package main

import (
	"archive/zip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeModeDetectionAndEmergencyBackupExcludesEnvSecrets(t *testing.T) {
	dir := t.TempDir()
	// Create a fake database and plaintext secret env file.
	if err := os.WriteFile(filepath.Join(dir, "erdai-agent-core.sqlite3"), []byte("SQLite format 3\x00test"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lite-secrets.env"), []byte("ERDAI_ADMIN_TOKEN=topsecret"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Simulate two unfinished boots -> automatic safe mode trigger.
	recordBootAttempt(dir)
	if on, _, _ := detectSafeModeTrigger(nil, dir); on {
		t.Fatalf("single boot attempt should not trigger safe mode")
	}
	recordBootAttempt(dir)
	on, reason, attempts := detectSafeModeTrigger(nil, dir)
	if !on || reason != "repeated_unclean_boot" || attempts < 2 {
		t.Fatalf("expected repeated_unclean_boot safe mode, got on=%v reason=%q attempts=%d", on, reason, attempts)
	}

	// CLI flag also triggers safe mode even after clearing sentinel.
	clearBootAttemptSentinel(dir)
	if on, reason, _ = detectSafeModeTrigger([]string{"--safe-mode"}, dir); !on || reason != "cli_flag" {
		t.Fatalf("expected cli_flag safe mode, got on=%v reason=%q", on, reason)
	}

	// Emergency backup must export sqlite + manifest and exclude .env secrets.
	res, err := exportSafeModeBackup(dir)
	if err != nil || !res.OK || len(res.SHA256) != 64 {
		t.Fatalf("exportSafeModeBackup failed: res=%+v err=%v", res, err)
	}
	zr, err := zip.OpenReader(filepath.Join(dir, "backups", res.FileName))
	if err != nil {
		t.Fatalf("open backup zip: %v", err)
	}
	defer zr.Close()
	hasDB, hasManifest := false, false
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, ".env") {
			t.Fatalf("plaintext env file leaked into emergency backup: %s", f.Name)
		}
		if f.Name == "erdai-agent-core.sqlite3" {
			hasDB = true
		}
		if f.Name == "manifest.json" {
			hasManifest = true
		}
	}
	if !hasDB || !hasManifest {
		t.Fatalf("expected db and manifest in backup zip (db=%v manifest=%v)", hasDB, hasManifest)
	}

	// HTTP routes serve recovery HTML without needing main React bundle.
	km := &kernelManager{dataDir: dir, safeMode: true, safeModeReason: "cli_flag"}
	req := httptest.NewRequest(http.MethodGet, "/__desktop/safe-mode", nil)
	rec := httptest.NewRecorder()
	if !km.handleSafeModeRoutes(rec, req) || rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Nisoo 安全模式与紧急恢复") {
		t.Fatalf("safe mode recovery page failed: code=%d", rec.Code)
	}
	statusReq := httptest.NewRequest(http.MethodGet, "/__desktop/safe-mode/status", nil)
	statusRec := httptest.NewRecorder()
	km.handleSafeModeRoutes(statusRec, statusReq)
	var st safeModeStatus
	if err := json.Unmarshal(statusRec.Body.Bytes(), &st); err != nil || !st.SafeMode || !st.DBExists {
		t.Fatalf("unexpected safe mode status: %+v err=%v", st, err)
	}
}
