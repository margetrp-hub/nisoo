package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func makeSolidTestPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestCompanionExpressionsUploadCropServeAndDelete(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	rt.mediaDir = t.TempDir()

	// 1. Initial GET returns 10 canonical emotion specs and 0 items.
	getReq := httptest.NewRequest(http.MethodGet, companionExpressionsPath+"?personaId=aqi", nil)
	getReq.Header.Set(adminTokenHeader, rt.adminToken)
	getRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(getRec, getReq, companionExpressionsPath) || getRec.Code != http.StatusOK {
		t.Fatalf("GET expressions failed: %d %s", getRec.Code, getRec.Body.String())
	}
	if !strings.Contains(getRec.Body.String(), `"total":10`) || !strings.Contains(getRec.Body.String(), `"sleepy"`) {
		t.Fatalf("expected 10 canonical emotions, got %s", getRec.Body.String())
	}

	// 2. Upload neutral with square crop box -> pure Go crops & resizes to 512x512 PNG.
	srcPNG := makeSolidTestPNG(t, 800, 600, color.NRGBA{R: 120, G: 180, B: 210, A: 255})
	upBody, _ := json.Marshal(map[string]any{
		"personaId": "aqi",
		"emotion":   "neutral",
		"dataUri":   "data:image/png;base64," + base64.StdEncoding.EncodeToString(srcPNG),
		"box":       map[string]int{"x": 100, "y": 50, "size": 400},
	})
	upReq := httptest.NewRequest(http.MethodPost, companionExpressionsUploadPath, bytes.NewReader(upBody))
	upReq.Header.Set(adminTokenHeader, rt.adminToken)
	upRec := httptest.NewRecorder()
	rt.handleNativeManagement(upRec, upReq, companionExpressionsUploadPath)
	if upRec.Code != http.StatusOK {
		t.Fatalf("upload expression failed: %d %s", upRec.Code, upRec.Body.String())
	}
	var upEnv struct {
		Data struct {
			URL    string            `json:"url"`
			Width  int               `json:"width"`
			Height int               `json:"height"`
			Items  map[string]string `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(upRec.Body.Bytes(), &upEnv)
	if upEnv.Data.Width != 512 || upEnv.Data.Height != 512 || !strings.HasPrefix(upEnv.Data.URL, companionExpressionsFilePrefix+"aqi/neutral.png") {
		t.Fatalf("unexpected upload response: %+v", upEnv.Data)
	}

	// 3. Serve stored expression image safely and decode dimensions = 512x512.
	servePath := strings.Split(upEnv.Data.URL, "?")[0]
	serveReq := httptest.NewRequest(http.MethodGet, servePath, nil)
	serveReq.Header.Set(adminTokenHeader, rt.adminToken)
	serveRec := httptest.NewRecorder()
	rt.handleNativeManagement(serveRec, serveReq, servePath)
	if serveRec.Code != http.StatusOK || serveRec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("serve expression failed: %d ct=%s", serveRec.Code, serveRec.Header().Get("Content-Type"))
	}
	decoded, err := png.Decode(bytes.NewReader(serveRec.Body.Bytes()))
	if err != nil || decoded.Bounds().Dx() != 512 || decoded.Bounds().Dy() != 512 {
		t.Fatalf("expected 512x512 served PNG, err=%v bounds=%v", err, decoded.Bounds())
	}

	// 4. Reject path traversal & unknown emotion.
	badReq := httptest.NewRequest(http.MethodGet, companionExpressionsFilePrefix+"aqi/..%2Fsecret.png", nil)
	badReq.Header.Set(adminTokenHeader, rt.adminToken)
	badRec := httptest.NewRecorder()
	rt.handleNativeManagement(badRec, badReq, companionExpressionsFilePrefix+"aqi/../secret.png")
	if badRec.Code == http.StatusOK {
		t.Fatalf("path traversal should not return 200")
	}

	// 5. Delete single emotion.
	delReq := httptest.NewRequest(http.MethodDelete, companionExpressionsPath+"?personaId=aqi&emotion=neutral", nil)
	delReq.Header.Set(adminTokenHeader, rt.adminToken)
	delRec := httptest.NewRecorder()
	rt.handleNativeManagement(delRec, delReq, companionExpressionsPath)
	if delRec.Code != http.StatusOK || !strings.Contains(delRec.Body.String(), `"count":0`) {
		t.Fatalf("delete expression failed: %d %s", delRec.Code, delRec.Body.String())
	}
}
