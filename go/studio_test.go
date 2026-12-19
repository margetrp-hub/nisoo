package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStudioCharacterLifecycle(t *testing.T) {
	a := newCompleteManagementRuntime(t)
	const path = "/api/v1/companion/workshop/character"
	req := httptest.NewRequest(http.MethodPost, path, nil)
	rec := httptest.NewRecorder()
	if !a.handleNativeManagement(rec, req, path) || rec.Code != 401 {
		t.Fatal("missing admin guard")
	}
	pid := "kmei"
	if _, _, err := a.configStore.installCuratedPersonaArchetype(pid); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		if err := a.configStore.db.QueryRow(`SELECT count(*) FROM persona_samples WHERE persona_id='kmei'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	base := count()
	write := func(p string, raw []byte) {
		if err := os.WriteFile(p, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	publish := func(line string) string {
		data := []byte("test clip")
		rel := studioRelease{Schema: 1, States: map[string]string{"idle": fmt.Sprintf("%x", sha256.Sum256(data))}, Pack: nisooPackDocument{Format: "nisoo-pack", FormatVersion: 1, ContentLicense: "internal-preview", Personas: []nativePersona{{ID: pid, Name: "K妹", Namespace: "default", SourceFormat: "nisoo-studio"}}, Samples: []nativePersonaSample{{ID: "studio-kmei-samples-0", PersonaID: pid, CandidateReplies: []string{line}, Context: "test", Enabled: true}}}}
		raw, _ := json.Marshal(rel)
		rev := fmt.Sprintf("%x", sha256.Sum256(raw))
		dir := filepath.Join(a.studioDir(), rev)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(dir, "idle.mp4"), data)
		write(filepath.Join(dir, "release.json"), raw)
		index, _ := json.Marshal(map[string]string{pid: rev})
		write(filepath.Join(a.studioDir(), "catalog.json"), index)
		return rev
	}
	change := func(action, rev, active string, ok bool) {
		t.Helper()
		res := nisooPackAdminRequest(t, a, "POST", path, map[string]string{"action": action, "id": pid, "revision": rev, "active": active})
		if (res.Code == 200) != ok {
			t.Fatalf("%s: %d %.160s", action, res.Code, res.Body.String())
		}
	}
	first := publish("one")
	change("install", first, "", true)
	change("install", first, "", false)
	if count() != base+1 || !strings.Contains(a.buildAvatarPackResponse(pid).States["idle"], first) {
		t.Fatal("install")
	}
	second := publish("two")
	change("install", second, first, true)
	if count() != base+1 {
		t.Fatal("duplicated")
	}
	change("rollback", first, second, true)
	write(filepath.Join(a.studioDir(), second, "idle.mp4"), []byte("broken"))
	change("install", second, first, false)
	if active, _, _ := a.studioInstalled(pid); active != first {
		t.Fatal("bad update changed installed version")
	}
	if _, err := a.readStudioRelease("cmei", first, true); err == nil {
		t.Fatal("cross-role acceptance")
	}
	if _, ok := a.studioMediaPath("_studio/kmei/" + first + "/release.json"); ok {
		t.Fatal("manifest exposed")
	}
	change("detach", "", first, true)
	if count() != base || strings.Contains(a.buildAvatarPackResponse(pid).States["idle"], first) {
		t.Fatal("failed detach")
	}
	if _, found, err := a.configStore.persona("default", pid); !found || err != nil {
		t.Fatal("lost base persona")
	}
}
