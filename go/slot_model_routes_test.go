package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMemorySlotRouteInheritanceAndMultiCredentialFailover(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	now := mgmtNow()
	_, err := rt.configStore.db.Exec(`INSERT INTO provider_connections(id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		VALUES('conn-mem-a', 'mem-provider-a', 'openai_compatible', 'https://api.example.test/v1', 'OPENAI_MISSING_PRIMARY_KEY', 60, 1, ?, ?)`, now, now)
	if err != nil {
		t.Fatalf("insert provider_connections: %v", err)
	}

	// Add two standby credentials via API; primary is unset so highest-priority standby should win.
	t.Setenv("OPENAI_BACKUP_KEY_1", "sk-backup-key-1")
	t.Setenv("OPENAI_BACKUP_KEY_2", "sk-backup-key-2")

	for _, item := range []map[string]any{
		{"label": "备用 1", "credentialRef": "OPENAI_BACKUP_KEY_1", "priority": 10},
		{"label": "备用 2", "credentialRef": "OPENAI_BACKUP_KEY_2", "priority": 5},
	} {
		raw, _ := json.Marshal(item)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/provider-connections/conn-mem-a/credentials", bytes.NewReader(raw))
		req.Header.Set(adminTokenHeader, rt.adminToken)
		rec := httptest.NewRecorder()
		if !rt.handleNativeManagement(rec, req, req.URL.Path) || rec.Code != http.StatusCreated {
			t.Fatalf("create standby credential failed: %d %s", rec.Code, rec.Body.String())
		}
	}

	if got := rt.providerCredentialForConnection("conn-mem-a", "OPENAI_MISSING_PRIMARY_KEY"); got != "sk-backup-key-1" {
		t.Fatalf("expected standby key 1, got %q", got)
	}
	// Cooldown standby key 1 -> automatically switches to standby key 2.
	rt.markProviderCredentialCooldown(context.Background(), "conn-mem-a", "OPENAI_BACKUP_KEY_1", "429 rate limit", 5*time.Minute)
	if got := rt.providerCredentialForConnection("conn-mem-a", "OPENAI_MISSING_PRIMARY_KEY"); got != "sk-backup-key-2" {
		t.Fatalf("expected automatic failover to standby key 2, got %q", got)
	}

	// Save default memory route.
	putBody, _ := json.Marshal(map[string]any{"connection": "conn-mem-a", "model": "gpt-4.1-mini", "revision": 0})
	req := httptest.NewRequest(http.MethodPut, memoryRoutePath, bytes.NewReader(putBody))
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, memoryRoutePath) || rec.Code != http.StatusOK {
		t.Fatalf("put memory route failed: %d %s", rec.Code, rec.Body.String())
	}
	view, target, err := rt.slotModelRoute(context.Background(), "memory", "")
	if err != nil || !view.Ready || target.Model != "gpt-4.1-mini" || target.APIKey != "sk-backup-key-2" {
		t.Fatalf("unexpected memory slot view=%+v target=%+v err=%v", view, target, err)
	}

	// Stale revision must be rejected with 409.
	staleReq := httptest.NewRequest(http.MethodPut, memoryRoutePath, bytes.NewReader(putBody))
	staleReq.Header.Set(adminTokenHeader, rt.adminToken)
	staleRec := httptest.NewRecorder()
	rt.handleNativeManagement(staleRec, staleReq, memoryRoutePath)
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on stale revision, got %d", staleRec.Code)
	}
}
