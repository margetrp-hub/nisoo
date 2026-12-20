package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeTestGLBBytes(payload []byte) []byte {
	total := uint32(glbMinHeaderBytes + len(payload))
	buf := make([]byte, total)
	binary.LittleEndian.PutUint32(buf[0:4], glbBinaryMagic)
	binary.LittleEndian.PutUint32(buf[4:8], glbBinaryVersion)
	binary.LittleEndian.PutUint32(buf[8:12], total)
	copy(buf[12:], payload)
	return buf
}

func TestCompanion3DAuthAndMethodGuards(t *testing.T) {
	rt := newManagementRuntime(t)
	rt.mediaDir = t.TempDir()

	// Unauthenticated requests MUST be rejected with 401.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/companion/avatar-pack/3d"},
		{http.MethodDelete, "/api/v1/companion/avatar-pack/3d?personaId=aqi"},
		{http.MethodGet, "/api/v1/companion/avatar-files/aqi/3d/model.glb"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		if !rt.Handle(rec, req) || rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unauth %s %s, got %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// Disallowed HTTP method on /api/v1/companion/avatar-pack/3d returns 405.
	rec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-pack/3d?personaId=aqi", nil, "admin")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET avatar-pack/3d, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestCompanion3DBuiltinModeUploadServeDeleteAndReset(t *testing.T) {
	rt := newManagementRuntime(t)
	rt.mediaDir = t.TempDir()

	// 1. Directly switch to mode="3d" without uploading a custom model -> uses builtin-3d cleanly.
	modeBody := map[string]any{"personaId": "aqi", "mode": "3d"}
	modeRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/mode", modeBody, "admin")
	if modeRec.Code != http.StatusOK {
		t.Fatalf("switch to mode 3d failed = %d: %s", modeRec.Code, modeRec.Body.String())
	}
	var packResp struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(modeRec.Body.Bytes(), &packResp); err != nil {
		t.Fatal(err)
	}
	if packResp.Data.Mode != avatarMode3D || packResp.Data.Model3D == nil || packResp.Data.Model3D.Format != avatar3DFormatBuiltin || packResp.Data.Model3D.ModelURL != "" {
		t.Fatalf("expected builtin-3d mode response, got %+v (model3d=%+v)", packResp.Data, packResp.Data.Model3D)
	}

	// GET avatar-pack confirms persisted mode="3d" and builtin-3d.
	getRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-pack?personaId=aqi", nil, "admin")
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET avatar-pack failed = %d: %s", getRec.Code, getRec.Body.String())
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &packResp); err != nil {
		t.Fatal(err)
	}
	if packResp.Data.Mode != avatarMode3D || packResp.Data.Model3D == nil || packResp.Data.Model3D.Format != avatar3DFormatBuiltin {
		t.Fatalf("persisted mode=3d mismatch: %+v", packResp.Data)
	}

	// 2. Upload valid .glb binary -> sets mode="3d", serves as model/gltf-binary.
	glbBytes := makeTestGLBBytes([]byte(`{"asset":{"version":"2.0"}}`))
	upGLB := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/3d", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "aqi")
		part, _ := w.CreateFormFile("file", "my-character.GLB")
		_, _ = part.Write(glbBytes)
	})
	if upGLB.Code != http.StatusOK {
		t.Fatalf("upload .glb failed = %d: %s", upGLB.Code, upGLB.Body.String())
	}
	if err := json.Unmarshal(upGLB.Body.Bytes(), &packResp); err != nil {
		t.Fatal(err)
	}
	if packResp.Data.Mode != avatarMode3D || packResp.Data.Model3D == nil ||
		packResp.Data.Model3D.Format != "glb" ||
		packResp.Data.Model3D.FileName != "model.glb" ||
		packResp.Data.Model3D.FileSize != int64(len(glbBytes)) ||
		!strings.HasPrefix(packResp.Data.Model3D.ModelURL, "/api/v1/companion/avatar-files/aqi/3d/model.glb") {
		t.Fatalf("unexpected .glb upload response: %+v (model3d=%+v)", packResp.Data, packResp.Data.Model3D)
	}

	serveGLB := managementRequest(t, rt, http.MethodGet, packResp.Data.Model3D.ModelURL, nil, "admin")
	if serveGLB.Code != http.StatusOK ||
		serveGLB.Header().Get("Content-Type") != "model/gltf-binary" ||
		serveGLB.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!bytes.Equal(serveGLB.Body.Bytes(), glbBytes) {
		t.Fatalf("serve .glb failed: code=%d ct=%q len=%d", serveGLB.Code, serveGLB.Header().Get("Content-Type"), serveGLB.Body.Len())
	}

	// 3. Upload valid .vrm binary -> replaces stale model.glb on disk and serves as model/gltf-binary.
	vrmBytes := makeTestGLBBytes([]byte(`{"asset":{"version":"2.0"},"extensions":{"VRM":{}}}`))
	upVRM := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/3d", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "aqi")
		part, _ := w.CreateFormFile("file", "avatar.vrm")
		_, _ = part.Write(vrmBytes)
	})
	if upVRM.Code != http.StatusOK {
		t.Fatalf("upload .vrm failed = %d: %s", upVRM.Code, upVRM.Body.String())
	}
	if err := json.Unmarshal(upVRM.Body.Bytes(), &packResp); err != nil {
		t.Fatal(err)
	}
	if packResp.Data.Model3D == nil || packResp.Data.Model3D.Format != "vrm" || packResp.Data.Model3D.FileName != "model.vrm" {
		t.Fatalf("unexpected .vrm upload response: %+v", packResp.Data.Model3D)
	}
	staleGLBPath := filepath.Join(rt.resolveAvatarRootDir(), "aqi", "3d", "model.glb")
	if _, err := os.Stat(staleGLBPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale model.glb deleted after .vrm upload, stat err=%v", err)
	}
	serveVRM := managementRequest(t, rt, http.MethodGet, packResp.Data.Model3D.ModelURL, nil, "admin")
	if serveVRM.Code != http.StatusOK || serveVRM.Header().Get("Content-Type") != "model/gltf-binary" || !bytes.Equal(serveVRM.Body.Bytes(), vrmBytes) {
		t.Fatalf("serve .vrm failed: code=%d ct=%q", serveVRM.Code, serveVRM.Header().Get("Content-Type"))
	}

	// Path traversal attempt on avatar-files must return 404.
	travRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-files/aqi/3d/../../manifest.json", nil, "admin")
	if travRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for traversal path, got %d", travRec.Code)
	}

	// 4. DELETE /api/v1/companion/avatar-pack/3d removes custom model while keeping mode="3d" -> builtin-3d.
	delRec := managementRequest(t, rt, http.MethodDelete, "/api/v1/companion/avatar-pack/3d?personaId=aqi", nil, "admin")
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE avatar-pack/3d failed = %d: %s", delRec.Code, delRec.Body.String())
	}
	var delResp struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(delRec.Body.Bytes(), &delResp); err != nil {
		t.Fatal(err)
	}
	if delResp.Data.Mode != avatarMode3D || delResp.Data.Model3D == nil || delResp.Data.Model3D.Format != avatar3DFormatBuiltin || delResp.Data.Model3D.ModelURL != "" {
		t.Fatalf("expected builtin-3d after DELETE, got %+v (model3d=%+v)", delResp.Data, delResp.Data.Model3D)
	}
	afterDelServe := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-files/aqi/3d/model.vrm", nil, "admin")
	if afterDelServe.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for deleted .vrm, got %d", afterDelServe.Code)
	}

	// 5. Re-upload then reset clears 3d directory and restores builtin mode.
	_ = sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/3d", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "aqi")
		part, _ := w.CreateFormFile("file", "model.glb")
		_, _ = part.Write(glbBytes)
	})
	resetRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/mode", map[string]any{"personaId": "aqi", "reset": true}, "admin")
	if resetRec.Code != http.StatusOK {
		t.Fatalf("reset mode failed = %d: %s", resetRec.Code, resetRec.Body.String())
	}
	var resetResp struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(resetRec.Body.Bytes(), &resetResp); err != nil {
		t.Fatal(err)
	}
	if resetResp.Data.Mode != avatarModeBuiltin || resetResp.Data.Model3D == nil || resetResp.Data.Model3D.Format != avatar3DFormatBuiltin || resetResp.Data.Model3D.ModelURL != "" {
		t.Fatalf("expected builtin mode after reset, got %+v (model3d=%+v)", resetResp.Data, resetResp.Data.Model3D)
	}
}

func TestCompanion3DRejectsInvalidMagicExtensionsAndOversizedFiles(t *testing.T) {
	rt := newManagementRuntime(t)
	rt.mediaDir = t.TempDir()

	// Bad magic header (spoofed text file with .glb extension)
	badMagic := []byte("NOT_GLTF_HEADER_DATA")
	// Version 1 instead of 2
	badVersion := make([]byte, 16)
	binary.LittleEndian.PutUint32(badVersion[0:4], glbBinaryMagic)
	binary.LittleEndian.PutUint32(badVersion[4:8], 1)
	binary.LittleEndian.PutUint32(badVersion[8:12], 16)
	// Truncated header (< 12 bytes)
	shortHeader := []byte("glTF\x02\x00")
	// Valid GLB bytes for bad extension & bad personaId tests
	validGLB := makeTestGLBBytes([]byte("{}"))

	for _, tc := range []struct {
		name      string
		personaID string
		fileName  string
		payload   []byte
	}{
		{"bad-magic", "aqi", "spoof.glb", badMagic},
		{"bad-version", "aqi", "old.glb", badVersion},
		{"short-header", "aqi", "tiny.vrm", shortHeader},
		{"bad-ext-gltf", "aqi", "scene.gltf", validGLB},
		{"bad-ext-exe", "aqi", "evil.exe", validGLB},
		{"bad-persona-id", "../evil", "ok.glb", validGLB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/3d", func(w *multipart.Writer) {
				_ = w.WriteField("personaId", tc.personaID)
				part, _ := w.CreateFormFile("file", tc.fileName)
				_, _ = part.Write(tc.payload)
			})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("case %s: expected 400, got %d %s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// Oversized file (> maxAvatar3DModelBytesOverride) must be rejected with 400.
	maxAvatar3DModelBytesOverride.Store(1024)
	t.Cleanup(func() { maxAvatar3DModelBytesOverride.Store(0) })

	oversized := makeTestGLBBytes(bytes.Repeat([]byte("A"), 2048))
	rec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/3d", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "aqi")
		part, _ := w.CreateFormFile("file", "huge.glb")
		_, _ = part.Write(oversized)
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized 3D upload, got %d %s", rec.Code, rec.Body.String())
	}
}
