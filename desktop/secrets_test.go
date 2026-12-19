package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDesktopRemoteTokenUsesOSProtectionAndMigratesLegacyPlaintext(t *testing.T) {
	t.Setenv("NISOO_REMOTE_TOKEN", "")
	t.Setenv("ERDAI_REMOTE_TOKEN", "")
	dataDir := t.TempDir()
	secret := "nisoo-super-secret-remote-token-9876543210"

	if err := saveDesktopRemoteToken(dataDir, secret, false); err != nil {
		t.Fatalf("saveDesktopRemoteToken failed: %v", err)
	}
	rawBytes, err := os.ReadFile(filepath.Join(dataDir, desktopSecretsFileName))
	if err != nil {
		t.Fatalf("read desktop-secrets.json: %v", err)
	}
	rawText := string(rawBytes)
	if runtime.GOOS == "windows" {
		if strings.Contains(rawText, secret) {
			t.Fatalf("desktop-secrets.json leaked plaintext token on Windows: %s", rawText)
		}
		if !strings.Contains(rawText, "dpapi:v1:") {
			t.Fatalf("desktop-secrets.json missing dpapi:v1 prefix on Windows: %s", rawText)
		}
	}
	if got := loadDesktopRemoteToken(dataDir); got != secret {
		t.Fatalf("loadDesktopRemoteToken = %q, want %q", got, secret)
	}

	// Simulate legacy plaintext desktop-secrets.json and verify automatic upgrade to DPAPI.
	legacyDir := t.TempDir()
	legacyJSON, _ := json.Marshal(map[string]string{"remoteAdminToken": secret})
	if err := os.WriteFile(filepath.Join(legacyDir, desktopSecretsFileName), legacyJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadDesktopRemoteToken(legacyDir); got != secret {
		t.Fatalf("legacy loadDesktopRemoteToken = %q, want %q", got, secret)
	}
	if runtime.GOOS == "windows" {
		migratedBytes, _ := os.ReadFile(filepath.Join(legacyDir, desktopSecretsFileName))
		if strings.Contains(string(migratedBytes), secret) || !strings.Contains(string(migratedBytes), "dpapi:v1:") {
			t.Fatalf("legacy plaintext secret was not upgraded to DPAPI: %s", string(migratedBytes))
		}
	}
}

func TestProbeRemoteServerEnforcesVersionAndCompatGate(t *testing.T) {
	// 1. Server requiring newer client version must be blocked cleanly.
	srvTooNew := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"version":"2.5.0","minClientVersion":"2.0.0","apiCompatVersion":2}`))
	}))
	defer srvTooNew.Close()

	res := probeRemoteServerWithToken(srvTooNew.URL, "")
	if res.OK || !res.VersionIncompatible || res.MinClientVersion != "2.0.0" {
		t.Fatalf("expected version gate block for minClientVersion=2.0.0, got %+v", res)
	}

	// 2. Server requiring higher API compat generation must be blocked cleanly.
	srvCompatTooNew := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"version":"1.2.3","minClientVersion":"1.2.0","apiCompatVersion":99}`))
	}))
	defer srvCompatTooNew.Close()

	res2 := probeRemoteServerWithToken(srvCompatTooNew.URL, "")
	if res2.OK || !res2.VersionIncompatible || res2.APICompatVersion != 99 {
		t.Fatalf("expected API compat gate block for apiCompatVersion=99, got %+v", res2)
	}

	// 3. Compatible server succeeds.
	srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/healthz" {
			_, _ = w.Write([]byte(`{"ok":true,"version":"1.2.3","minClientVersion":"1.2.0","apiCompatVersion":2}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srvOK.Close()

	res3 := probeRemoteServerWithToken(srvOK.URL, "")
	if !res3.OK || res3.VersionIncompatible {
		t.Fatalf("expected compatible server to pass gate, got %+v", res3)
	}
}
