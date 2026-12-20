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

func TestStudioStaticPortraitPackLifecycle(t *testing.T) {
	a := newCompleteManagementRuntime(t)
	const path = "/api/v1/companion/workshop/character"
	pid := "glm"
	webpData := append([]byte{'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P'}, []byte("VP8 STUDIOGLM")...)
	rel := studioRelease{
		Schema: 1,
		States: map[string]string{"idle": fmt.Sprintf("%x", sha256.Sum256(webpData))},
		Pack: nisooPackDocument{
			Format:         "nisoo-pack",
			FormatVersion:  1,
			ContentLicense: "internal-preview",
			Personas:       []nativePersona{{ID: pid, Name: "G小谱", Namespace: "default", SourceFormat: "nisoo-studio"}},
			Samples:        []nativePersonaSample{{ID: "studio-glm-samples-0", PersonaID: pid, CandidateReplies: []string{"实验室跑绿了"}, Context: "test", Enabled: true}},
			Voices:         []personaVoiceRecord{{PersonaID: pid, Engine: "edge", VoiceID: "zh-CN-XiaoyiNeural", Rate: "+3%", Pitch: "+1Hz"}},
		},
	}
	raw, _ := json.Marshal(rel)
	rev := fmt.Sprintf("%x", sha256.Sum256(raw))
	dir := filepath.Join(a.studioDir(), rev)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "idle.webp"), webpData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "release.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	index, _ := json.Marshal(map[string]string{pid: rev})
	if err := os.WriteFile(filepath.Join(a.studioDir(), "catalog.json"), index, 0600); err != nil {
		t.Fatal(err)
	}

	// Catalog preview must point to idle.webp rather than hardcoded idle.mp4 and preserve archetype emblem metadata.
	items, skipped := a.addStudioItems(nil)
	if skipped != 0 || len(items) != 1 || items[0].Studio == nil || !strings.HasSuffix(items[0].Studio.Preview, "/idle.webp?v=1") {
		t.Fatalf("unexpected static studio catalog item: skipped=%d items=%+v", skipped, items)
	}
	if items[0].AvatarURL != "/avatars/ensemble/glm.webp" || items[0].Emblem != "电光蓝 Z-棱镜立方" || items[0].Specialty != "Agent 实验极客" || items[0].AccentColor != "#2563eb" {
		t.Fatalf("studio overlay dropped archetype visual metadata: %+v", items[0])
	}
	if items[0].AvatarVariants["2d"] != "/avatars/ensemble/glm.webp" || items[0].AvatarVariants["3d"] != "/avatars/ensemble-3d/glm.webp" || items[0].AvatarVariants["realistic"] != "/avatars/ensemble-real/glm.webp" {
		t.Fatalf("studio overlay dropped avatarVariants: %+v", items[0].AvatarVariants)
	}
	if _, ok := a.studioMediaPath("_studio/glm/" + rev + "/idle.webp"); !ok {
		t.Fatal("expected studioMediaPath to allow idle.webp")
	}
	if _, ok := a.studioMediaPath("_studio/glm/" + rev + "/release.json"); ok {
		t.Fatal("manifest must stay blocked")
	}

	res := nisooPackAdminRequest(t, a, http.MethodPost, path, map[string]string{"action": "install", "id": pid, "revision": rev, "active": ""})
	if res.Code != http.StatusOK {
		t.Fatalf("install static portrait pack failed: %d %s", res.Code, res.Body.String())
	}
	pack := a.buildAvatarPackResponse(pid)
	if !strings.Contains(pack.States["idle"], rev+"/idle.webp") {
		t.Fatalf("expected buildAvatarPackResponse idle to serve studio idle.webp, got %+v", pack.States)
	}

	// Corrupting idle.webp must fail SHA-256 verification.
	if err := os.WriteFile(filepath.Join(dir, "idle.webp"), []byte("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.readStudioRelease(pid, rev, true); err == nil {
		t.Fatal("expected corrupted idle.webp to fail SHA-256 verification")
	}

	detach := nisooPackAdminRequest(t, a, http.MethodPost, path, map[string]string{"action": "detach", "id": pid, "revision": "", "active": rev})
	if detach.Code != http.StatusOK {
		t.Fatalf("detach failed: %d %s", detach.Code, detach.Body.String())
	}
}
