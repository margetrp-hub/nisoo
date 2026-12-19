package main

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPresetVideoCRUDUploadMatchDedupeAndMediaGC(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir

	// 1. Multipart upload via POST /api/v1/preset-videos.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("id", "demo-cyber-clip")
	_ = mw.WriteField("personaId", "luna-lab")
	_ = mw.WriteField("title", "赛博变装大片")
	_ = mw.WriteField("scene", "transform")
	_ = mw.WriteField("triggers", "赛博变装,变装大片,常用视频")
	_ = mw.WriteField("tags", "赛博,变装,1080p")
	_ = mw.WriteField("caption", "给你看这段刚剪好的赛博变装。")
	fw, err := mw.CreateFormFile("file", "demo_clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("fake-mp4-binary-payload-for-test"))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/preset-videos", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	if err := rt.handlePresetVideosAPI(rec, req, "/api/v1/preset-videos"); err != nil {
		t.Fatalf("upload preset video failed: %v", err)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Reject invalid traversal storageName in JSON registration.
	badBody := strings.NewReader(`{"personaId":"luna-lab","storageName":"../escape.mp4"}`)
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/preset-videos", badBody)
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	if err := rt.handlePresetVideosAPI(badRec, badReq, "/api/v1/preset-videos"); err == nil {
		t.Fatalf("expected path traversal rejection")
	}

	// 3. Direct match serves preset video in 0s with video attachment.
	run := runRecord{
		ID:              "run-pvid-1",
		PersonaID:       "luna-lab",
		ConversationRef: "qq:group:1001",
		IsMentionBot:    true,
	}
	reply, ok := rt.tryServePresetVideo(context.Background(), run, "发条赛博变装大片看看", false)
	if !ok {
		t.Fatalf("expected preset video match")
	}
	if len(reply.Attachments) != 1 || reply.Attachments[0].Kind != "video" || reply.Attachments[0].Name != "demo-cyber-clip.mp4" {
		t.Fatalf("unexpected preset video attachment: %+v", reply.Attachments)
	}
	if reply.Text != "给你看这段刚剪好的赛博变装。" {
		t.Fatalf("unexpected caption: %q", reply.Text)
	}

	// 4. Unmatched custom new shoot request should NOT hijack live generation.
	if _, matched := rt.tryServePresetVideo(context.Background(), run, "帮我拍一条宇航员在火星吃火锅的视频", false); matched {
		t.Fatalf("unrelated custom video shoot should not be hijacked by preset videos")
	}

	// 5. Fallback mode when live video lane is offline should deliver preset video.
	fallbackReply, ok := rt.tryServePresetVideo(context.Background(), run, "拍一段视频给我看看", true)
	if !ok || len(fallbackReply.Attachments) != 1 {
		t.Fatalf("expected fallback preset video delivery, got ok=%v reply=%+v", ok, fallbackReply)
	}

	// 6. Verify second preset video rotates before recently used one.
	if err := os.WriteFile(filepath.Join(mediaDir, "second_clip.mp4"), []byte("second-mp4"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaPresetVideo(personaPresetVideoRecord{
		ID:          "demo-second-clip",
		PersonaID:   "luna-lab",
		Title:       "第二段日常视频",
		Triggers:    []string{"常用视频"},
		StorageName: "second_clip.mp4",
		Caption:     "第二段来了。",
		Enabled:     true,
	}); err != nil {
		t.Fatal(err)
	}
	rotated, ok := rt.tryServePresetVideo(context.Background(), run, "看看常用视频", false)
	if !ok || rotated.Attachments[0].Name != "second_clip.mp4" {
		t.Fatalf("expected dedupe rotation to second_clip.mp4, got %+v", rotated.Attachments)
	}

	// 7. Verify media_gc protects enabled preset videos.
	now := time.Now().UTC()
	protected, err := rt.protectedMediaFiles(now, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := protected["demo-cyber-clip.mp4"]; !kept {
		t.Fatalf("expected demo-cyber-clip.mp4 protected from media GC")
	}
	if _, kept := protected["second_clip.mp4"]; !kept {
		t.Fatalf("expected second_clip.mp4 protected from media GC")
	}

	// 8. List & Delete API.
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/preset-videos?personaId=luna-lab", nil)
	listRec := httptest.NewRecorder()
	if err := rt.handlePresetVideosAPI(listRec, listReq, "/api/v1/preset-videos"); err != nil {
		t.Fatal(err)
	}
	var listResp struct {
		Data struct {
			Count int `json:"count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil || listResp.Data.Count != 2 {
		t.Fatalf("unexpected list response: %s (err=%v)", listRec.Body.String(), err)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/preset-videos/demo-cyber-clip", nil)
	delRec := httptest.NewRecorder()
	if err := rt.handlePresetVideosAPI(delRec, delReq, "/api/v1/preset-videos/demo-cyber-clip"); err != nil {
		t.Fatalf("delete preset video failed: %v", err)
	}
}
