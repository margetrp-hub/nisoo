//go:build production

package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// A release must boot when the executable is copied without any sidecar files.
func TestStandaloneRemoteUI(t *testing.T) {
	t.Setenv("ERDAI_DESKTOP_UI_DIR", "")
	proxy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"mode":"headless_cloud","webuiRetired":true}`)
	})
	k := &kernelManager{mode: "remote", proxy: proxy}
	h := k.handler()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	for _, path := range []string{"/", "/?desktop=1", "/chat", "/chat/session"} {
		w := get(path)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), `<div id="root">`) || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: expected uncached React entry, got %d %s %.100s", path, w.Code, w.Header().Get("Content-Type"), w.Body.String())
		}
	}
	refs := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`).FindAllStringSubmatch(get("/").Body.String(), -1)
	var js, css bool
	for _, ref := range refs {
		w := get(ref[1])
		typ := w.Header().Get("Content-Type")
		if w.Code != 200 || w.Body.Len() == 0 || strings.HasPrefix(typ, "text/html") {
			t.Errorf("missing entry asset %s: %d %s", ref[1], w.Code, typ)
		}
		js = js || strings.HasSuffix(ref[1], ".js") && strings.Contains(typ, "javascript")
		css = css || strings.HasSuffix(ref[1], ".css") && strings.HasPrefix(typ, "text/css")
	}
	if !js || !css {
		t.Error("missing production JavaScript or CSS")
	}
	for _, model := range []string{"room-shell", "room-modern-loft", "furn_wood_desk", "furn_bed", "furn_loom_rug", "decor_fairy_lights", "decor_potted_olive"} {
		w := get("/models/homestead/" + model + ".glb")
		if w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "glTF") {
			t.Errorf("invalid bundled house model %s: %d", model, w.Code)
		}
	}
	models, err := fs.Glob(embeddedUI, "models/homestead/*.glb")
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range models {
		id := strings.TrimSuffix(strings.TrimPrefix(model, "models/homestead/"), ".glb")
		if strings.HasPrefix(id, "room-") {
			continue
		}
		w := get("/models/homestead/thumbs/" + id + ".webp")
		b := w.Body.Bytes()
		if w.Code != http.StatusOK || len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
			t.Errorf("missing bundled workshop miniature %s", id)
		}
	}
	if w := get("/healthz"); w.Code != 200 || !strings.Contains(w.Body.String(), "headless_cloud") {
		t.Error("health check did not reach proxy")
	}
}

func TestStandaloneRuntime(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows release")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("ERDAI_KERNEL_BIN", "")
	if err := os.WriteFile("erdai-agent.exe", []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	bin, err := resolveKernelBinary(dir)
	payload := embeddedKernelBinary()
	if len(payload) == 0 {
		if !errors.Is(err, errKernelNotFound) || bin != "" {
			t.Fatalf("expected cloud setup, got %q, %v", bin, err)
		}
		return
	}
	if err != nil || bin != filepath.Join(dir, "runtime", "nisoo-runtime.exe") {
		t.Fatalf("unexpected runtime %q, %v", bin, err)
	}
	if err := os.WriteFile(bin, []byte("old"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveKernelBinary(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(bin); err != nil || !bytes.Equal(got, payload) {
		t.Fatal("runtime not upgraded", err)
	}
}
