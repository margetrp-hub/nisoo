package main

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Production builds register the shared React bundle. A source checkout can
// still run desktop tests without building the frontend first.
var embeddedUI fs.FS

func localBundledUIHandler() http.Handler {
	if dir := strings.TrimSpace(os.Getenv("ERDAI_DESKTOP_UI_DIR")); dir != "" {
		if h := desktopUIHandler(os.DirFS(dir)); h != nil {
			return h
		}
	}
	if embeddedUI != nil {
		return desktopUIHandler(embeddedUI)
	}
	if exe, err := os.Executable(); err == nil {
		return desktopUIHandler(os.DirFS(filepath.Join(filepath.Dir(exe), "webui_dist")))
	}
	return nil
}

func desktopUIHandler(bundle fs.FS) http.Handler {
	if info, err := fs.Stat(bundle, "index.html"); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil
	}
	files := http.FS(bundle)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" || name == "chat" || strings.HasPrefix(name, "chat/") ||
			name == "control" || strings.HasPrefix(name, "control/") {
			name = "index.html"
		}
		if !fs.ValidPath(name) || strings.Contains(name, `\`) {
			http.NotFound(w, r)
			return
		}
		file, err := files.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		switch filepath.Ext(name) {
		case ".html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
		case ".js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		}
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeContent(w, r, name, info.ModTime(), file)
	})
}

func isBackendAPIPath(path string) bool {
	if path == "/healthz" || path == "/artifact-sandbox" {
		return true
	}
	for _, prefix := range []string{"/api/", "/auth/", "/v1/", "/mcp", "/__desktop/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}
