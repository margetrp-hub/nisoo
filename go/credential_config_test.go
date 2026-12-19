package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestManagedEnvFileWritesBackupAndEscapesValue(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "runtime.env")
	original := "# keep this comment\nERDAI_MODEL_API_KEY=old-value\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := updateManagedEnvFile(path, "ERDAI_MODEL_API_KEY", "value with spaces'and$symbols"); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updated), "ERDAI_MODEL_API_KEY='value with spaces\\'and$symbols'") || !strings.Contains(string(updated), "# keep this comment") {
		t.Fatalf("updated runtime.env = %q", string(updated))
	}
	backup, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != original {
		t.Fatalf("backup = %q", string(backup))
	}
}

func TestManagedCredentialNameRejectsRuntimeBoundaries(t *testing.T) {
	for _, name := range []string{"ERDAI_ADMIN_TOKEN", "ERDAI_RUN_ENCRYPTION_KEY", "ERDAI_CONFIG_DATABASE", "ERDAI_RUNTIME_ENV_PATH"} {
		if managedCredentialNameAllowed(name) {
			t.Fatalf("dangerous credential name accepted: %s", name)
		}
	}
	for _, name := range []string{"ERDAI_QQ_SECRET", "ERDAI_MODEL_API_KEY", "ERDAI_BOT_TOKEN"} {
		if !managedCredentialNameAllowed(name) {
			t.Fatalf("managed credential name rejected: %s", name)
		}
	}
}

func TestLoadManagedCredentialsFileAppliesQuotedValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "managed-credentials.env")
	if err := os.WriteFile(path, []byte("ERDAI_QQ_SECRET='value with spaces\\'and$symbols'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ERDAI_QQ_SECRET", "")
	if err := loadManagedCredentialsFile(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("ERDAI_QQ_SECRET"); got != "value with spaces'and$symbols" {
		t.Fatalf("loaded managed credential = %q", got)
	}
}

func TestRequiredManagedCredentialCannotBeCleared(t *testing.T) {
	if !managedCredentialRequired("ERDAI_MODEL_API_KEY") || managedCredentialRequired("ERDAI_QQ_SECRET") {
		t.Fatal("required credential classification is incorrect")
	}
}

func TestCollectManagedCredentialRefsFromPlatformConfig(t *testing.T) {
	names := map[string]struct{}{}
	collectManagedCredentialRefs(map[string]any{
		"token":  "ERDAI_BOT_TOKEN",
		"nested": []any{"ERDAI_QQ_SECRET", "not-a-secret"},
	}, names)
	want := map[string]struct{}{"ERDAI_BOT_TOKEN": {}, "ERDAI_QQ_SECRET": {}}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("credential refs = %#v, want %#v", names, want)
	}
}

func TestCredentialUpdateConcurrentWithAuthorize(t *testing.T) {
	t.Setenv("ERDAI_RUNTIME_TOKEN", "")
	t.Setenv("ERDAI_MODEL_API_KEY", "")
	rt := &AgentRuntime{
		runtimeToken: "initial-runtime-token-1234567890123456",
		modelAPIKey:  "initial-model-key",
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			if i%2 == 0 {
				rt.applyManagedCredential("ERDAI_RUNTIME_TOKEN", "rotated-runtime-token-1234567890123456")
				rt.applyManagedCredential("ERDAI_MODEL_API_KEY", "rotated-model-key")
			} else {
				rt.applyManagedCredential("ERDAI_RUNTIME_TOKEN", "initial-runtime-token-1234567890123456")
				rt.applyManagedCredential("ERDAI_MODEL_API_KEY", "initial-model-key")
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			req := httptest.NewRequest("GET", "/api/v1/transport/events", nil)
			req.Header.Set("Authorization", "Bearer rotated-runtime-token-1234567890123456")
			_ = rt.authorized(req)
			_ = rt.getModelAPIKey()
		}
	}()
	wg.Wait()
	if got := rt.getRuntimeToken(); got != "initial-runtime-token-1234567890123456" {
		t.Fatalf("final runtime token = %q", got)
	}
}
