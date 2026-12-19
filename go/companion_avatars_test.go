package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var (
	testWebMHeader = append([]byte{0x1a, 0x45, 0xdf, 0xa3}, []byte("FAKE-WEBM-BINARY")...)
	testMP4Header  = append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, []byte("FAKE-MP4-INTRO")...)
	testMOVHeader  = append([]byte{0x00, 0x00, 0x00, 0x14, 'f', 't', 'y', 'p', 'q', 't', ' ', ' '}, []byte("FAKE-MOV-CLIP")...)
	testPNGHeader  = append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("PNGDATA")...)
)

func sendMultipartAdminRequest(t *testing.T, rt *AgentRuntime, targetPath string, buildForm func(*multipart.Writer)) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	buildForm(writer)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, targetPath, &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-ErDai-Admin-Token", rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.Handle(rec, req) {
		t.Fatalf("runtime did not handle multipart path %s", targetPath)
	}
	return rec
}

func TestCompanionAvatarPackStateAndLive2DFlow(t *testing.T) {
	t.Parallel()
	rt := newManagementRuntime(t)
	rt.mediaDir = t.TempDir()

	// 1. Default avatar pack should be builtin.
	getRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-pack?personaId=erdai", nil, "admin")
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), `"mode":"builtin"`) {
		t.Fatalf("default avatar pack = %d: %s", getRec.Code, getRec.Body.String())
	}

	// 2. Upload a WebM idle state video -> automatically activates states mode & serves content.
	stateRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/state", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "erdai")
		_ = w.WriteField("slot", "idle")
		part, _ := w.CreateFormFile("file", "idle-loop.webm")
		_, _ = part.Write(testWebMHeader)
	})
	if stateRec.Code != http.StatusOK {
		t.Fatalf("state upload failed = %d: %s", stateRec.Code, stateRec.Body.String())
	}
	var stateResp struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(stateRec.Body.Bytes(), &stateResp); err != nil {
		t.Fatal(err)
	}
	if stateResp.Data.Mode != avatarModeStates || stateResp.Data.States["idle"] == "" {
		t.Fatalf("unexpected state upload response: %+v", stateResp.Data)
	}

	serveStateRec := managementRequest(t, rt, http.MethodGet, stateResp.Data.States["idle"], nil, "admin")
	if serveStateRec.Code != http.StatusOK || !bytes.Equal(serveStateRec.Body.Bytes(), testWebMHeader) || !strings.Contains(serveStateRec.Header().Get("Content-Type"), "video/webm") {
		t.Fatalf("serve state media = %d ct=%q body=%q", serveStateRec.Code, serveStateRec.Header().Get("Content-Type"), serveStateRec.Body.String())
	}

	// 3. Reject dangerous path traversal or HTML script upload.
	badRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/live2d", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "erdai")
		_ = w.WriteField("paths", "../../evil.html")
		part, _ := w.CreateFormFile("files", "evil.html")
		_, _ = part.Write([]byte("<script>alert(1)</script>"))
	})
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsafe live2d upload, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// 4. Reject arbitrary JS file not named live2dcubismcore.min.js.
	badJSRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/live2d", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "erdai")
		_ = w.WriteField("paths", "myModel/evil.js")
		part, _ := w.CreateFormFile("files", "evil.js")
		_, _ = part.Write([]byte("console.log(1)"))
	})
	if badJSRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for arbitrary js upload, got %d: %s", badJSRec.Code, badJSRec.Body.String())
	}

	// 5. Upload a valid Live2D folder + live2dcubismcore.min.js.
	l2dRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/live2d", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "erdai")
		_ = w.WriteField("paths", "Hiyori/Hiyori.model3.json")
		p1, _ := w.CreateFormFile("files", "Hiyori.model3.json")
		_, _ = p1.Write([]byte(`{"Version":3,"FileReferences":{"Moc":"Hiyori.moc3","Textures":["Hiyori.2048/texture_00.png"]}}`))

		_ = w.WriteField("paths", "Hiyori/Hiyori.moc3")
		p2, _ := w.CreateFormFile("files", "Hiyori.moc3")
		_, _ = p2.Write([]byte("MOC3DATA"))

		_ = w.WriteField("paths", "Hiyori/Hiyori.2048/texture_00.png")
		p3, _ := w.CreateFormFile("files", "texture_00.png")
		_, _ = p3.Write([]byte("PNGDATA"))

		_ = w.WriteField("paths", "Hiyori/live2dcubismcore.min.js")
		p4, _ := w.CreateFormFile("files", "live2dcubismcore.min.js")
		_, _ = p4.Write([]byte("/* cubism core */"))
	})
	if l2dRec.Code != http.StatusOK {
		t.Fatalf("live2d upload failed = %d: %s", l2dRec.Code, l2dRec.Body.String())
	}
	var l2dResp struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(l2dRec.Body.Bytes(), &l2dResp); err != nil {
		t.Fatal(err)
	}
	if l2dResp.Data.Mode != avatarModeLive2D || !l2dResp.Data.Live2D.HasCubismCore || !strings.Contains(l2dResp.Data.Live2D.ModelJSONURL, "Hiyori.model3.json") || l2dResp.Data.Live2D.FileCount != 3 {
		t.Fatalf("unexpected live2d response: %+v", l2dResp.Data)
	}

	serveCoreRec := managementRequest(t, rt, http.MethodGet, l2dResp.Data.Live2D.CubismCoreURL, nil, "admin")
	if serveCoreRec.Code != http.StatusOK || !strings.Contains(serveCoreRec.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("serve cubism core = %d ct=%q", serveCoreRec.Code, serveCoreRec.Header().Get("Content-Type"))
	}

	// 6. Startup & Wallpaper uploads should NOT overwrite builtin/live2d mode, and skin settings should clamp & persist.
	startupRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/state", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "erdai")
		_ = w.WriteField("slot", "startup")
		part, _ := w.CreateFormFile("file", "intro.mp4")
		_, _ = part.Write(testMP4Header)
	})
	if startupRec.Code != http.StatusOK {
		t.Fatalf("startup upload failed = %d: %s", startupRec.Code, startupRec.Body.String())
	}
	var startupResp struct {
		Data avatarPackResponse `json:"data"`
	}
	_ = json.Unmarshal(startupRec.Body.Bytes(), &startupResp)
	if startupResp.Data.Mode != avatarModeLive2D || startupResp.Data.States["startup"] == "" {
		t.Fatalf("startup upload must preserve live2d mode and populate startup url: %+v", startupResp.Data)
	}

	skinEnabled := true
	skinRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/skin", map[string]any{
		"personaId": "erdai",
		"skin": map[string]any{
			"presetId":         "kinetic-nebula",
			"accentColor":      "#38bdf8",
			"backdropKind":     "fluid",
			"wallpaperOpacity": 1.8,
			"wallpaperBlur":    99,
			"startupEnabled":   skinEnabled,
			"startupMaxSec":    30,
		},
	}, "admin")
	if skinRec.Code != http.StatusOK {
		t.Fatalf("skin save failed = %d: %s", skinRec.Code, skinRec.Body.String())
	}
	var skinResp struct {
		Data avatarPackResponse `json:"data"`
	}
	_ = json.Unmarshal(skinRec.Body.Bytes(), &skinResp)
	if skinResp.Data.Skin.PresetID != "kinetic-nebula" || skinResp.Data.Skin.BackdropKind != "fluid" || skinResp.Data.Skin.WallpaperOpacity != 1 || skinResp.Data.Skin.WallpaperBlur != 32 || skinResp.Data.Skin.StartupMaxSec != 15 {
		t.Fatalf("skin clamping/persistence unexpected: %+v", skinResp.Data.Skin)
	}

	invalidBackdropRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/skin", map[string]any{
		"personaId": "erdai",
		"skin": map[string]any{
			"presetId":     "kinetic-nebula",
			"backdropKind": "unknown-shader",
		},
	}, "admin")
	if invalidBackdropRec.Code != http.StatusOK {
		t.Fatalf("invalid backdrop skin save failed = %d: %s", invalidBackdropRec.Code, invalidBackdropRec.Body.String())
	}
	var invalidBackdropResp struct {
		Data avatarPackResponse `json:"data"`
	}
	_ = json.Unmarshal(invalidBackdropRec.Body.Bytes(), &invalidBackdropResp)
	if invalidBackdropResp.Data.Skin.BackdropKind != "" {
		t.Fatalf("expected invalid backdropKind stripped, got %q", invalidBackdropResp.Data.Skin.BackdropKind)
	}

	delRec := managementRequest(t, rt, http.MethodDelete, "/api/v1/companion/avatar-pack/state?personaId=erdai&slot=startup", nil, "admin")
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete startup slot = %d: %s", delRec.Code, delRec.Body.String())
	}
	var delResp struct {
		Data avatarPackResponse `json:"data"`
	}
	_ = json.Unmarshal(delRec.Body.Bytes(), &delResp)
	if delResp.Data.States["startup"] != "" {
		t.Fatalf("expected startup state deleted, got %+v", delResp.Data.States)
	}

	// 7. Reset back to builtin removes uploaded states and live2d directory.
	resetRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/mode", map[string]any{
		"personaId": "erdai",
		"reset":     true,
	}, "admin")
	if resetRec.Code != http.StatusOK {
		t.Fatalf("reset avatar pack = %d: %s", resetRec.Code, resetRec.Body.String())
	}
	var resetResp struct {
		Data avatarPackResponse `json:"data"`
	}
	_ = json.Unmarshal(resetRec.Body.Bytes(), &resetResp)
	if resetResp.Data.Mode != avatarModeBuiltin || len(resetResp.Data.States) != 0 || resetResp.Data.Live2D.FileCount != 0 {
		t.Fatalf("expected clean reset state, got %+v", resetResp.Data)
	}
}

func TestCompanionAvatarPackSecurityConcurrencyAndEdgeCases(t *testing.T) {
	t.Parallel()
	rt := newManagementRuntime(t)
	rt.mediaDir = t.TempDir()

	// 1. Unauthorized requests must be rejected with 401.
	unauthRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-pack?personaId=erdai", nil, "")
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated avatar pack read, got %d", unauthRec.Code)
	}
	unauthRemRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/reminders", nil, "")
	if unauthRemRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated reminders read, got %d", unauthRemRec.Code)
	}

	// 2. Reject invalid personaId and invalid slot.
	badPersonaRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-pack?personaId=../evil", nil, "admin")
	if badPersonaRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal personaId, got %d", badPersonaRec.Code)
	}
	badSlotRec := managementRequest(t, rt, http.MethodDelete, "/api/v1/companion/avatar-pack/state?personaId=erdai&slot=unknown", nil, "admin")
	if badSlotRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid slot, got %d", badSlotRec.Code)
	}

	// 3. Reject disguised HTML uploaded with .png extension.
	spoofRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/state", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "erdai")
		_ = w.WriteField("slot", "idle")
		part, _ := w.CreateFormFile("file", "spoof.png")
		_, _ = part.Write([]byte("<html><script>alert(1)</script></html>"))
	})
	if spoofRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disguised png magic header, got %d: %s", spoofRec.Code, spoofRec.Body.String())
	}

	// 4. Reject disguised HTML uploaded as live2dcubismcore.min.js.
	spoofCoreRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/live2d", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "erdai")
		_ = w.WriteField("paths", "live2dcubismcore.min.js")
		part, _ := w.CreateFormFile("files", "live2dcubismcore.min.js")
		_, _ = part.Write([]byte("<!DOCTYPE html><html>404</html>"))
	})
	if spoofCoreRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for HTML cubism core upload, got %d: %s", spoofCoreRec.Code, spoofCoreRec.Body.String())
	}

	// 5. Reject CSS-injection accentColor and sanitize skin config.
	badSkinRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/skin", map[string]any{
		"personaId": "erdai",
		"skin": map[string]any{
			"presetId":    "custom",
			"accentColor": "red; background:url(x)",
		},
	}, "admin")
	if badSkinRec.Code != http.StatusOK {
		t.Fatalf("skin save failed = %d: %s", badSkinRec.Code, badSkinRec.Body.String())
	}
	var badSkinResp struct {
		Data avatarPackResponse `json:"data"`
	}
	_ = json.Unmarshal(badSkinRec.Body.Bytes(), &badSkinResp)
	if badSkinResp.Data.Skin.AccentColor != "" {
		t.Fatalf("expected non-hex accentColor stripped, got %q", badSkinResp.Data.Skin.AccentColor)
	}

	// 6. Wallpaper upload preserves builtin mode and deletes cleanly.
	wpRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/state", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "erdai")
		_ = w.WriteField("slot", "wallpaper")
		part, _ := w.CreateFormFile("file", "bg.png")
		_, _ = part.Write(testPNGHeader)
	})
	if wpRec.Code != http.StatusOK {
		t.Fatalf("wallpaper upload failed = %d: %s", wpRec.Code, wpRec.Body.String())
	}
	var wpResp struct {
		Data avatarPackResponse `json:"data"`
	}
	_ = json.Unmarshal(wpRec.Body.Bytes(), &wpResp)
	if wpResp.Data.Mode != avatarModeBuiltin || wpResp.Data.States["wallpaper"] == "" {
		t.Fatalf("wallpaper must preserve builtin mode, got %+v", wpResp.Data)
	}

	// 7. Uploading sole character state activates states mode; deleting it reverts mode back to builtin.
	idleRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/state", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "erdai")
		_ = w.WriteField("slot", "idle")
		part, _ := w.CreateFormFile("file", "idle.png")
		_, _ = part.Write(testPNGHeader)
	})
	if idleRec.Code != http.StatusOK {
		t.Fatalf("idle upload failed = %d: %s", idleRec.Code, idleRec.Body.String())
	}
	delIdleRec := managementRequest(t, rt, http.MethodDelete, "/api/v1/companion/avatar-pack/state?personaId=erdai&slot=idle", nil, "admin")
	if delIdleRec.Code != http.StatusOK {
		t.Fatalf("delete idle failed = %d: %s", delIdleRec.Code, delIdleRec.Body.String())
	}
	var delIdleResp struct {
		Data avatarPackResponse `json:"data"`
	}
	_ = json.Unmarshal(delIdleRec.Body.Bytes(), &delIdleResp)
	if delIdleResp.Data.Mode != avatarModeBuiltin || delIdleResp.Data.States["wallpaper"] == "" {
		t.Fatalf("deleting last character state should fallback to builtin while keeping wallpaper, got %+v", delIdleResp.Data)
	}

	// 8. Concurrent state uploads + skin update must not corrupt manifest.json or lose updates.
	slots := []string{"idle", "listening", "thinking", "talking", "working", "happy"}
	var wg sync.WaitGroup
	errCh := make(chan error, len(slots)+1)
	for _, sl := range slots {
		slot := sl
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/state", func(w *multipart.Writer) {
				_ = w.WriteField("personaId", "erdai-race")
				_ = w.WriteField("slot", slot)
				part, _ := w.CreateFormFile("file", slot+".png")
				_, _ = part.Write(testPNGHeader)
			})
			if rec.Code != http.StatusOK {
				errCh <- fmt.Errorf("slot %s status=%d body=%s", slot, rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		rec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/skin", map[string]any{
			"personaId": "erdai-race",
			"skin": map[string]any{
				"presetId":    "muse-pure",
				"accentColor": "#0ea5e9",
			},
		}, "admin")
		if rec.Code != http.StatusOK {
			errCh <- fmt.Errorf("skin status=%d body=%s", rec.Code, rec.Body.String())
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	finalRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-pack?personaId=erdai-race", nil, "admin")
	var finalResp struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(finalRec.Body.Bytes(), &finalResp); err != nil {
		t.Fatal(err)
	}
	if finalResp.Data.Mode != avatarModeStates || finalResp.Data.Skin.AccentColor != "#0ea5e9" || len(finalResp.Data.States) != len(slots) {
		t.Fatalf("concurrent pack state mismatch: mode=%s skin=%+v states=%d", finalResp.Data.Mode, finalResp.Data.Skin, len(finalResp.Data.States))
	}
}

func TestCompanionAvatarChibiAutoDiscoveryPriorityAndMovValidation(t *testing.T) {
	t.Parallel()
	rt := newManagementRuntime(t)
	rt.mediaDir = t.TempDir()

	// 1. Drop chibi animations directly into media/chibi/<persona> and avatars/_chibi/<persona> without manifest.json.
	mediaChibiDir := filepath.Join(rt.mediaDir, "chibi", "doubao")
	if err := os.MkdirAll(mediaChibiDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaChibiDir, "doubao_chibi_talking.mp4"), testMP4Header, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaChibiDir, "idle.png"), testPNGHeader, 0o600); err != nil {
		t.Fatal(err)
	}
	// Higher-priority WebM in same dir should beat PNG for idle slot.
	if err := os.WriteFile(filepath.Join(mediaChibiDir, "idle.webm"), testWebMHeader, 0o600); err != nil {
		t.Fatal(err)
	}

	presetChibiDir := filepath.Join(rt.resolveAvatarRootDir(), "_chibi", "doubao")
	if err := os.MkdirAll(presetChibiDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(presetChibiDir, "happy_smile.mov"), testMOVHeader, 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. GET avatar-pack auto-activates states mode when manifest.json does not exist yet.
	getRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-pack?personaId=doubao", nil, "admin")
	if getRec.Code != http.StatusOK {
		t.Fatalf("get avatar pack failed = %d: %s", getRec.Code, getRec.Body.String())
	}
	var packResp struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &packResp); err != nil {
		t.Fatal(err)
	}
	if packResp.Data.Mode != avatarModeStates || packResp.Data.AvailableCharacterStates != 3 {
		t.Fatalf("expected auto-activated states mode with 3 states, got %+v", packResp.Data)
	}
	if !strings.Contains(packResp.Data.States["idle"], "idle.webm") {
		t.Fatalf("expected webm prioritized over png for idle, got %q", packResp.Data.States["idle"])
	}
	if !strings.Contains(packResp.Data.States["talking"], "_media_chibi/doubao/doubao_chibi_talking.mp4") {
		t.Fatalf("expected talking slot from media/chibi, got %q", packResp.Data.States["talking"])
	}
	if !strings.Contains(packResp.Data.States["happy"], "_chibi/doubao/happy_smile.mov") {
		t.Fatalf("expected happy slot from _chibi preset, got %q", packResp.Data.States["happy"])
	}

	// 3. Verify served files from _media_chibi and _chibi + traversal guard.
	serveTalking := managementRequest(t, rt, http.MethodGet, packResp.Data.States["talking"], nil, "admin")
	if serveTalking.Code != http.StatusOK || !bytes.Equal(serveTalking.Body.Bytes(), testMP4Header) {
		t.Fatalf("serve _media_chibi talking failed = %d", serveTalking.Code)
	}
	serveHappy := managementRequest(t, rt, http.MethodGet, packResp.Data.States["happy"], nil, "admin")
	if serveHappy.Code != http.StatusOK || !strings.Contains(serveHappy.Header().Get("Content-Type"), "video/quicktime") {
		t.Fatalf("serve _chibi happy mov failed = %d ct=%q", serveHappy.Code, serveHappy.Header().Get("Content-Type"))
	}
	travRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-files/_media_chibi/../../secret.txt", nil, "admin")
	if travRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for _media_chibi traversal, got %d", travRec.Code)
	}

	// 4. Explicit switch back to builtin must be respected as user fallback preference.
	modeRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/mode", map[string]any{
		"personaId": "doubao",
		"mode":      "builtin",
	}, "admin")
	if modeRec.Code != http.StatusOK {
		t.Fatalf("mode switch to builtin failed = %d: %s", modeRec.Code, modeRec.Body.String())
	}
	var modeResp struct {
		Data avatarPackResponse `json:"data"`
	}
	_ = json.Unmarshal(modeRec.Body.Bytes(), &modeResp)
	if modeResp.Data.Mode != avatarModeBuiltin {
		t.Fatalf("expected explicit builtin mode respected, got %s", modeResp.Data.Mode)
	}

	// 5. Reject disguised HTML uploaded as .mov and accept valid .mov upload.
	badMovRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/state", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "doubao")
		_ = w.WriteField("slot", "thinking")
		part, _ := w.CreateFormFile("file", "fake.mov")
		_, _ = part.Write([]byte("<html>evil</html>"))
	})
	if badMovRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disguised mov upload, got %d", badMovRec.Code)
	}
	goodMovRec := sendMultipartAdminRequest(t, rt, "/api/v1/companion/avatar-pack/state", func(w *multipart.Writer) {
		_ = w.WriteField("personaId", "doubao")
		_ = w.WriteField("slot", "thinking")
		part, _ := w.CreateFormFile("file", "think.mov")
		_, _ = part.Write(testMOVHeader)
	})
	if goodMovRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid mov upload, got %d: %s", goodMovRec.Code, goodMovRec.Body.String())
	}
}

func TestCompanionAvatarSlotMappingAndAnimationOverStaticPriority(t *testing.T) {
	t.Parallel()

	cases := []struct {
		filename string
		wantSlot string
		wantTier int
	}{
		{"xiaoman-scene-home.webp", "idle", 2},
		{"xiaoman-scene-cat.webp", "idle", 2},
		{"dafeiyu-scene-tail.webp", "idle", 2},
		{"cmei-scene-tea.webp", "idle", 2},
		{"gmei-scene-tea.webp", "idle", 2},
		{"doubao-q-version.jpg", "idle", 1},
		{"doubao-scene-wave.webp", "talking", 2},
		{"dafeiyu-scene-singing.webp", "talking", 2},
		{"doubao-scene-phone.webp", "listening", 2},
		{"gmei-scene-lookback.webp", "listening", 2},
		{"xiaoman-scene-patrol.webp", "thinking", 2},
		{"doubao-scene-sorry.webp", "thinking", 2},
		{"dafeiyu-scene-mistake.webp", "thinking", 2},
		{"cmei-scene-library.webp", "thinking", 2},
		{"luna-lab-scene-datastream.webp", "thinking", 2},
		{"xiaoman-scene-desk.webp", "working", 2},
		{"hajimi-scene-pounce.webp", "working", 2},
		{"cmei-scene-notes.webp", "working", 2},
		{"gmei-scene-guide.webp", "working", 2},
		{"luna-lab-scene-monitors.webp", "working", 2},
		{"xiaoman-scene-coffee.webp", "happy", 2},
		{"xiaoman-scene-morning.webp", "happy", 2},
		{"doubao-scene-snacks.webp", "happy", 2},
		{"dafeiyu-scene-eating.webp", "happy", 2},
		{"hajimi-scene-fish.webp", "happy", 2},
		{"gmei-scene-smile.webp", "happy", 2},
		{"luna-lab-scene-smirk.webp", "happy", 2},
		{"hajimi-scene-smug.webp", "approval", 2},
		{"cmei-scene-glasses.webp", "approval", 2},
		{"luna-lab-scene-shield.webp", "approval", 2},
		{"xiaoman-scene-late-night.webp", "sleeping", 2},
		{"hajimi-scene-nap.webp", "sleeping", 2},
		{"豆包_待机休闲.mp4", "idle", 2},
		{"小满_挥手说话.webm", "talking", 2},
		{"小满_倾听.mp4", "listening", 2},
		{"c妹_思考.mov", "thinking", 2},
		{"g妹_办公工作.mp4", "working", 2},
		{"大肥鱼_开心点赞.gif", "happy", 2},
		{"哈吉米_睡觉晚安.mp4", "sleeping", 2},
		{"kmei-idle-avatar.mp4", "idle", 2},
		{"kmei-waking-avatar.mp4", "startup", 2},
		{"kmei-waiting-avatar.mp4", "listening", 2},
		{"kmei-connecting-avatar.mp4", "thinking", 2},
		{"kmei-making-avatar.mp4", "talking", 2},
		{"kmei-working-avatar.mp4", "working", 2},
		{"kmei-levelup-avatar.mp4", "happy", 2},
		{"aqi-anime.webp", "idle", 1},
	}
	for _, tc := range cases {
		gotSlot, gotTier := inferAvatarSlotFromFilename(tc.filename)
		if gotSlot != tc.wantSlot || gotTier != tc.wantTier {
			t.Fatalf("inferAvatarSlotFromFilename(%q) = (%q, %d), want (%q, %d)", tc.filename, gotSlot, gotTier, tc.wantSlot, tc.wantTier)
		}
	}

	// Verify animation extension always beats static exact slot, and scene beats q-version fallback.
	rt := newManagementRuntime(t)
	rt.mediaDir = t.TempDir()
	statesDir := filepath.Join(rt.resolveAvatarRootDir(), "xiaoman", "states")
	chibiDir := filepath.Join(rt.resolveAvatarRootDir(), "xiaoman", "chibi")
	if err := os.MkdirAll(statesDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(chibiDir, 0o750); err != nil {
		t.Fatal(err)
	}

	// Exact static idle.png in states/ must lose to animated scene video in chibi/.
	if err := os.WriteFile(filepath.Join(statesDir, "idle.png"), testPNGHeader, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chibiDir, "xiaoman-scene-home.mp4"), testMP4Header, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chibiDir, "xiaoman-scene-wave.gif"), []byte("GIF89aDATA"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chibiDir, "xiaoman-scene-wave.webm"), testWebMHeader, 0o600); err != nil {
		t.Fatal(err)
	}
	// Static scene working.webp beats working.jpg, and q-version fallback does not override scene.
	if err := os.WriteFile(filepath.Join(chibiDir, "xiaoman-scene-desk.jpg"), []byte{0xff, 0xd8, 0xff, 0xe0}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chibiDir, "xiaoman-scene-desk.webp"), []byte("RIFF\x00\x00\x00\x00WEBP"), 0o600); err != nil {
		t.Fatal(err)
	}

	resp := rt.buildAvatarPackResponse("xiaoman")
	if resp.Mode != avatarModeStates {
		t.Fatalf("expected states mode, got %s", resp.Mode)
	}
	if !strings.Contains(resp.States["idle"], "xiaoman-scene-home.mp4") {
		t.Fatalf("expected animated mp4 to beat exact static png for idle, got %q", resp.States["idle"])
	}
	if !strings.Contains(resp.States["talking"], "xiaoman-scene-wave.webm") {
		t.Fatalf("expected webm to beat gif for talking, got %q", resp.States["talking"])
	}
	if !strings.Contains(resp.States["working"], "xiaoman-scene-desk.webp") {
		t.Fatalf("expected webp to beat jpg for working, got %q", resp.States["working"])
	}
}
