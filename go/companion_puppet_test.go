package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testWebPHeader = append([]byte{'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P'}, []byte("VP8 FAKEWEBP")...)

func TestCompanionPuppetAuthAndPrompts(t *testing.T) {
	t.Parallel()
	rt := newManagementRuntime(t)
	rt.mediaDir = t.TempDir()

	// Unauthenticated requests must be rejected with 401.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/companion/puppet-prompts"},
		{http.MethodPost, "/api/v1/companion/avatar-pack/puppet"},
		{http.MethodDelete, "/api/v1/companion/avatar-pack/puppet?personaId=aqi"},
		{http.MethodPost, "/api/v1/companion/avatar-pack/puppet/decompose"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		if !rt.Handle(rec, req) || rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unauth %s %s, got %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// Wrong HTTP methods must be rejected with 405.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/companion/puppet-prompts"},
		{http.MethodGet, "/api/v1/companion/avatar-pack/puppet"},
		{http.MethodGet, "/api/v1/companion/avatar-pack/puppet/decompose"},
	} {
		rec := managementRequest(t, rt, tc.method, tc.path, nil, "admin")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405 for %s %s, got %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// Authenticated GET /api/v1/companion/puppet-prompts returns all 13 curated part specs.
	rec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/puppet-prompts", nil, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET puppet-prompts = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			MasterPromptTemplate string                 `json:"masterPromptTemplate"`
			Parts                []puppetPartPromptSpec `json:"parts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode puppet-prompts: %v", err)
	}
	if strings.TrimSpace(resp.Data.MasterPromptTemplate) == "" {
		t.Fatal("expected non-empty masterPromptTemplate")
	}
	wantParts := []string{
		"back_hair", "body", "face_base", "eye_whites", "irises", "lashes",
		"eyes_closed", "eyes_happy", "brows", "mouth_X", "mouth_A", "mouth_O", "front_hair", "accessory",
	}
	if len(resp.Data.Parts) != len(wantParts) {
		t.Fatalf("expected %d puppet parts, got %d", len(wantParts), len(resp.Data.Parts))
	}
	seen := map[string]bool{}
	for _, p := range resp.Data.Parts {
		if p.ID == "" || p.Label == "" || p.Role == "" || p.Group == "" || p.Prompt == "" {
			t.Fatalf("incomplete puppet prompt spec: %+v", p)
		}
		seen[p.ID] = true
	}
	for _, id := range wantParts {
		if !seen[id] {
			t.Fatalf("missing puppet part prompt %q", id)
		}
	}
}

func TestCompanionPuppetUploadServeSwitchDeleteAndReset(t *testing.T) {
	t.Parallel()
	rt := newManagementRuntime(t)
	rt.mediaDir = t.TempDir()

	// 1. Upload portrait-mesh puppet with manifest JSON string + custom-named master portrait.
	meshManifest := map[string]any{
		"version": 1,
		"name":    "G小谱 Portrait",
		"rigMode": "portrait-mesh",
		"width":   720,
		"height":  1080,
		"master":  "original-name.webp",
	}
	meshManifestJSON, _ := json.Marshal(meshManifest)
	upRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/puppet", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "glm")
		_ = w.WriteField("manifest", string(meshManifestJSON))
		part, _ := w.CreateFormFile("master", "original-name.webp")
		_, _ = part.Write(testWebPHeader)
	})
	if upRec.Code != http.StatusOK {
		t.Fatalf("portrait-mesh puppet upload failed = %d: %s", upRec.Code, upRec.Body.String())
	}
	var upResp struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(upRec.Body.Bytes(), &upResp); err != nil {
		t.Fatal(err)
	}
	if upResp.Data.Mode != avatarModePuppet || upResp.Data.Puppet == nil {
		t.Fatalf("expected puppet mode and puppet info, got %+v", upResp.Data)
	}
	if upResp.Data.Puppet.RigMode != puppetRigModePortraitMesh || upResp.Data.Puppet.HasLayeredParts || upResp.Data.Puppet.FileCount != 2 {
		t.Fatalf("unexpected portrait-mesh puppet info: %+v", upResp.Data.Puppet)
	}

	// Serve puppet.json and confirm master field was normalized to master.webp.
	serveManifest := managementRequest(t, rt, http.MethodGet, upResp.Data.Puppet.ManifestURL, nil, "admin")
	if serveManifest.Code != http.StatusOK || !strings.Contains(serveManifest.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("serve puppet.json = %d ct=%q body=%s", serveManifest.Code, serveManifest.Header().Get("Content-Type"), serveManifest.Body.String())
	}
	if !strings.Contains(serveManifest.Body.String(), `"master": "master.webp"`) {
		t.Fatalf("expected manifest master normalized to master.webp, got %s", serveManifest.Body.String())
	}
	serveMaster := managementRequest(t, rt, http.MethodGet, upResp.Data.Puppet.MasterURL, nil, "admin")
	if serveMaster.Code != http.StatusOK || !bytes.Equal(serveMaster.Body.Bytes(), testWebPHeader) || !strings.Contains(serveMaster.Header().Get("Content-Type"), "image/webp") {
		t.Fatalf("serve puppet master = %d ct=%q", serveMaster.Code, serveMaster.Header().Get("Content-Type"))
	}

	// 2. Upload layered rig pack with rig/*.png + master.png -> atomic swap replaces old puppet.
	layerRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/puppet", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "glm")
		mp, _ := w.CreateFormFile("master", "master.png")
		_, _ = mp.Write(testPNGHeader)

		_ = w.WriteField("paths", "rig/face_base.png")
		p1, _ := w.CreateFormFile("files", "face_base.png")
		_, _ = p1.Write(testPNGHeader)

		_ = w.WriteField("paths", "rig/front_hair.png")
		p2, _ := w.CreateFormFile("files", "front_hair.png")
		_, _ = p2.Write(testPNGHeader)
	})
	if layerRec.Code != http.StatusOK {
		t.Fatalf("layered puppet upload failed = %d: %s", layerRec.Code, layerRec.Body.String())
	}
	var layerResp struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(layerRec.Body.Bytes(), &layerResp); err != nil {
		t.Fatal(err)
	}
	if layerResp.Data.Puppet == nil || !layerResp.Data.Puppet.HasLayeredParts || layerResp.Data.Puppet.RigMode != puppetRigModeLayered || layerResp.Data.Puppet.PartCount != 2 || layerResp.Data.Puppet.FileCount != 4 {
		t.Fatalf("unexpected layered puppet info: %+v", layerResp.Data.Puppet)
	}
	rigFaceRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-files/glm/puppet/rig/face_base.png", nil, "admin")
	if rigFaceRec.Code != http.StatusOK || !bytes.Equal(rigFaceRec.Body.Bytes(), testPNGHeader) {
		t.Fatalf("serve rig/face_base.png failed = %d", rigFaceRec.Code)
	}

	// 3. Reject unsafe paths, disallowed extensions, and spoofed image headers.
	badCases := []struct {
		name  string
		build func(*multipart.Writer)
	}{
		{
			name: "path-traversal",
			build: func(w *multipart.Writer) {
				_ = w.WriteField("personaId", "glm")
				_ = w.WriteField("paths", "../../evil.png")
				p, _ := w.CreateFormFile("files", "evil.png")
				_, _ = p.Write(testPNGHeader)
			},
		},
		{
			name: "disallowed-html",
			build: func(w *multipart.Writer) {
				_ = w.WriteField("personaId", "glm")
				_ = w.WriteField("paths", "rig/evil.html")
				p, _ := w.CreateFormFile("files", "evil.html")
				_, _ = p.Write([]byte("<script>alert(1)</script>"))
			},
		},
		{
			name: "spoofed-png-header",
			build: func(w *multipart.Writer) {
				_ = w.WriteField("personaId", "glm")
				p, _ := w.CreateFormFile("master", "fake.png")
				_, _ = p.Write([]byte("NOT_A_PNG_FILE"))
			},
		},
	}
	for _, bc := range badCases {
		badRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/puppet", bc.build)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("%s expected 400, got %d: %s", bc.name, badRec.Code, badRec.Body.String())
		}
	}

	// 4. Mode switch between builtin and puppet works cleanly.
	toBuiltin := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/mode", map[string]any{
		"personaId": "glm", "mode": avatarModeBuiltin,
	}, "admin")
	if toBuiltin.Code != http.StatusOK || !strings.Contains(toBuiltin.Body.String(), `"mode":"builtin"`) {
		t.Fatalf("switch to builtin failed = %d: %s", toBuiltin.Code, toBuiltin.Body.String())
	}
	toPuppet := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/mode", map[string]any{
		"personaId": "glm", "mode": avatarModePuppet,
	}, "admin")
	if toPuppet.Code != http.StatusOK || !strings.Contains(toPuppet.Body.String(), `"mode":"puppet"`) {
		t.Fatalf("switch back to puppet failed = %d: %s", toPuppet.Code, toPuppet.Body.String())
	}

	// 5. DELETE falls back to builtin when no character state assets exist.
	delRec := managementRequest(t, rt, http.MethodDelete, "/api/v1/companion/avatar-pack/puppet?personaId=glm", nil, "admin")
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete puppet failed = %d: %s", delRec.Code, delRec.Body.String())
	}
	var delResp struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(delRec.Body.Bytes(), &delResp); err != nil {
		t.Fatal(err)
	}
	if delResp.Data.Mode != avatarModeBuiltin || delResp.Data.Puppet != nil {
		t.Fatalf("expected fallback to builtin with nil puppet, got %+v", delResp.Data)
	}

	// 6. Upload an idle state, then upload puppet, then DELETE -> falls back to states mode.
	stateRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/state", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "glm")
		_ = w.WriteField("slot", "idle")
		p, _ := w.CreateFormFile("file", "idle.webp")
		_, _ = p.Write(testWebPHeader)
	})
	if stateRec.Code != http.StatusOK {
		t.Fatalf("upload state failed = %d: %s", stateRec.Code, stateRec.Body.String())
	}
	reUp := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/puppet", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "glm")
		p, _ := w.CreateFormFile("master", "master.webp")
		_, _ = p.Write(testWebPHeader)
	})
	if reUp.Code != http.StatusOK {
		t.Fatalf("re-upload puppet failed = %d", reUp.Code)
	}
	delToStates := managementRequest(t, rt, http.MethodDelete, "/api/v1/companion/avatar-pack/puppet?personaId=glm", nil, "admin")
	if delToStates.Code != http.StatusOK || !strings.Contains(delToStates.Body.String(), `"mode":"states"`) {
		t.Fatalf("expected fallback to states mode after puppet delete, got %d: %s", delToStates.Code, delToStates.Body.String())
	}

	// 7. Reset clears puppet directory as well.
	_ = sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/puppet", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "glm")
		p, _ := w.CreateFormFile("master", "master.webp")
		_, _ = p.Write(testWebPHeader)
	})
	resetRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/mode", map[string]any{
		"personaId": "glm", "reset": true,
	}, "admin")
	if resetRec.Code != http.StatusOK || !strings.Contains(resetRec.Body.String(), `"mode":"builtin"`) {
		t.Fatalf("reset failed = %d: %s", resetRec.Code, resetRec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(rt.resolveAvatarRootDir(), "glm", "puppet")); !os.IsNotExist(err) {
		t.Fatalf("expected puppet dir deleted on reset, stat err=%v", err)
	}
}

func TestCompanionPuppetDecomposeGracefulOfflineFallback(t *testing.T) {
	t.Parallel()
	rt := newManagementRuntime(t)
	rt.mediaDir = t.TempDir()

	// Invalid imageDataUri returns 400.
	badRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/puppet/decompose", map[string]any{
		"personaId":    "qwen",
		"imageDataUri": "not-a-data-uri",
	}, "admin")
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid imageDataUri, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// Valid PNG data URI with unconfigured image_policy gracefully returns 200 portrait-mesh fallback.
	pngURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNGHeader)
	okRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/puppet/decompose", map[string]any{
		"personaId":    "qwen",
		"imageDataUri": pngURI,
		"parts":        []string{"face_base", "front_hair", "mouth_A"},
	}, "admin")
	if okRec.Code != http.StatusOK {
		t.Fatalf("decompose offline fallback expected 200, got %d: %s", okRec.Code, okRec.Body.String())
	}
	var resp struct {
		Data struct {
			OK                     bool                   `json:"ok"`
			Mode                   string                 `json:"mode"`
			FallbackToPortraitMesh bool                   `json:"fallbackToPortraitMesh"`
			Notice                 string                 `json:"notice"`
			SuggestedManifest      map[string]any         `json:"suggestedManifest"`
			Prompts                []puppetPartPromptSpec `json:"prompts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(okRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode decompose response: %v", err)
	}
	if !resp.Data.OK || resp.Data.Mode != puppetRigModePortraitMesh || !resp.Data.FallbackToPortraitMesh || strings.TrimSpace(resp.Data.Notice) == "" {
		t.Fatalf("unexpected fallback decompose response: %+v", resp.Data)
	}
	if resp.Data.SuggestedManifest == nil || resp.Data.SuggestedManifest["rigMode"] != puppetRigModePortraitMesh {
		t.Fatalf("unexpected suggestedManifest: %+v", resp.Data.SuggestedManifest)
	}
	if len(resp.Data.Prompts) != 3 {
		t.Fatalf("expected 3 filtered prompts, got %d", len(resp.Data.Prompts))
	}
}
