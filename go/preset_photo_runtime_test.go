package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeLargeTestPhotoJPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 180, G: 120, B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	return buf.Bytes()
}

func TestPresetPhotoAPIGCAndSmartSelection(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}

	photoBytes := makeLargeTestPhotoJPEG(640, 800)
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "artphoto_gmei_lounge.jpg"), photoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "artphoto_gmei_editorial.jpg"), photoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "chibiphoto_gmei_anime.jpg"), photoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	// Fake orphan file that is NOT registered, to verify GC protects registered art photos.
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "artphoto_orphan_junk.jpg"), photoBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	callPhotoAPI := func(method, path string, body any) *httptest.ResponseRecorder {
		return managementRequest(t, rt, method, path, body, "admin")
	}

	// Reject sticker_ prefix in preset photo endpoint.
	badRec := callPhotoAPI(http.MethodPost, "/api/v1/preset-photos", map[string]any{
		"id": "bad-stk-photo", "personaId": "gmei", "storageName": "sticker_gmei_happy.png",
	})
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for sticker prefix in preset photo, got %d (%s)", badRec.Code, badRec.Body.String())
	}

	for _, recPayload := range []map[string]any{
		{
			"id":          "art-gmei-lounge",
			"personaId":   "gmei",
			"title":       "高空酒廊暮色",
			"scene":       "lounge",
			"triggers":    []string{"酒廊", "夜景", "咖啡"},
			"tags":        []string{"御姐", "暮色", "大片"},
			"storageName": "artphoto_gmei_lounge.jpg",
			"caption":     "刚在高空酒廊端好咖啡，随手抓了这一张。",
		},
		{
			"id":          "art-gmei-editorial",
			"personaId":   "gmei",
			"title":       "白裙高定影棚",
			"scene":       "editorial",
			"triggers":    []string{"白裙", "杂志", "写真"},
			"tags":        []string{"高定", "高级", "艺术照"},
			"storageName": "artphoto_gmei_editorial.jpg",
			"caption":     "这版纯白高定底片挺衬今晚的灯光，收着吧。",
		},
		{
			"id":          "chibi-gmei-anime",
			"personaId":   "gmei",
			"title":       "G妹Q版卡通立绘",
			"scene":       "chibi",
			"triggers":    []string{"q版", "q版照片", "q版图", "q版立绘", "动漫版"},
			"tags":        []string{"q版", "chibi"},
			"storageName": "chibiphoto_gmei_anime.jpg",
			"caption":     "诺，本小姐的 Q 版萌照收好。",
		},
	} {
		rec := callPhotoAPI(http.MethodPost, "/api/v1/preset-photos", recPayload)
		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201 creating preset photo, got %d (%s)", rec.Code, rec.Body.String())
		}
	}

	listRec := callPhotoAPI(http.MethodGet, "/api/v1/preset-photos?personaId=gmei", nil)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), `"count":3`) {
		t.Fatalf("expected 3 preset photos for gmei, got %d (%s)", listRec.Code, listRec.Body.String())
	}

	// Media GC protection check.
	now := time.Now().UTC()
	protected, err := rt.protectedMediaFiles(now, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !protected["artphoto_gmei_lounge.jpg"]["persona_preset_photo"] || !protected["artphoto_gmei_editorial.jpg"]["persona_preset_photo"] {
		t.Fatalf("expected preset photos protected from MediaGC: %+v", protected)
	}
	if len(protected["artphoto_orphan_junk.jpg"]) != 0 {
		t.Fatalf("did not expect unregistered photo protected: %+v", protected)
	}

	run := runRecord{ID: "r-art-1", PersonaID: "gmei", ConversationRef: "grp-art-1"}

	// 1. Explicit art photo request matches scene trigger & never triggers 180px sticker shrink.
	outLounge, ok := rt.tryServePresetPhoto(context.Background(), run, "发张酒廊夜景艺术照", false)
	if !ok || len(outLounge.Attachments) != 1 || outLounge.Attachments[0].Name != "artphoto_gmei_lounge.jpg" {
		t.Fatalf("expected lounge preset photo matched, ok=%v out=%+v", ok, outLounge)
	}
	if outLounge.Attachments[0].IsSticker {
		t.Fatalf("preset art photo must NOT have IsSticker=true")
	}
	if resized, changed := prepareOutboundStickerImage(outLounge.Attachments[0], outLounge.Attachments[0].Name, photoBytes); changed || len(resized) != len(photoBytes) {
		t.Fatalf("preset art photo must NOT be downscaled as sticker")
	}

	// 2. Any "自拍" request ALWAYS bypasses presets for 100% live generation.
	for _, selfieReq := range []string{"给我张你的自拍", "发张自拍", "再拍一张自拍看看"} {
		if _, ok := rt.tryServePresetPhoto(context.Background(), run, selfieReq, false); ok {
			t.Fatalf("expected selfie request %q to bypass presets for 100%% live generation", selfieReq)
		}
	}

	// 3. Explicit art-photo or scene-matched photo rotates across unused presets.
	outSecond, ok := rt.tryServePresetPhoto(context.Background(), run, "看看你的写真", false)
	if !ok || len(outSecond.Attachments) != 1 || outSecond.Attachments[0].Name != "artphoto_gmei_editorial.jpg" {
		t.Fatalf("expected 2nd distinct preset photo for explicit art request, ok=%v out=%+v", ok, outSecond)
	}
	if outScene, ok := rt.tryServePresetPhoto(context.Background(), run, "发张你在酒廊的照片", false); !ok || outScene.Attachments[0].Name != "artphoto_gmei_lounge.jpg" {
		t.Fatalf("expected scene-matched photo without 自拍 keyword to serve lounge photo, ok=%v out=%+v", ok, outScene)
	}
	// Chibi isolation: "你的Q版照片呢，。发我一张" serves chibiphoto_* and never artphoto_*; regular photo requests never serve chibiphoto_*.
	for _, request := range []string{"来个q版视频", "换一张，来个 Q 版视频", "发个chibi短片"} {
		if _, intercepted := rt.tryServePresetPhoto(context.Background(), run, request, false); intercepted {
			t.Errorf("video request intercepted by photo library: %s", request)
		}
	}
	outChibi, ok := rt.tryServePresetPhoto(context.Background(), run, "你的Q版照片呢，。发我一张", false)
	if !ok || len(outChibi.Attachments) != 1 || outChibi.Attachments[0].Name != "chibiphoto_gmei_anime.jpg" {
		t.Fatalf("expected Q版 photo request to serve chibiphoto_gmei_anime.jpg, ok=%v out=%+v", ok, outChibi)
	}
	if _, ok := rt.tryServePresetPhoto(context.Background(), run, "发张今天拍的照片", false); ok {
		t.Fatalf("expected generic photo request without scene trigger NOT to serve preset stock")
	}

	// 4. Custom group/outfit/live photo directives MUST bypass presets for live grok_generate_image.
	for _, liveReq := range []string{
		"帮我拍一张女团全员合照",
		"穿红色礼服在海边拍张照",
		"不要发自拍",
		"怎么拍出好看的艺术照教程",
	} {
		if _, ok := rt.tryServePresetPhoto(context.Background(), run, liveReq, false); ok {
			t.Fatalf("expected custom/negated request %q NOT to serve preset stock", liveReq)
		}
	}

	// 5. DELETE cleans up entry.
	delRec := callPhotoAPI(http.MethodDelete, "/api/v1/preset-photos/art-gmei-lounge", nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on preset photo delete, got %d (%s)", delRec.Code, delRec.Body.String())
	}
	var delPayload struct {
		Data struct {
			Deleted bool `json:"deleted"`
		} `json:"data"`
	}
	if err := json.Unmarshal(delRec.Body.Bytes(), &delPayload); err != nil || !delPayload.Data.Deleted {
		t.Fatalf("unexpected delete response: %s", delRec.Body.String())
	}
}

func TestAutoCurateCapsAndPreservesManualCuratedMedia(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}

	photoBytes := makeLargeTestPhotoJPEG(320, 400)
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "artphoto_manual_keep.jpg"), photoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaPresetPhoto(personaPresetPhotoRecord{
		ID: "art-manual-keep", PersonaID: "cmei", Title: "手工精选保留", StorageName: "artphoto_manual_keep.jpg", Source: "curated-v3.4", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	for i := 1; i <= 12; i++ {
		fname := fmt.Sprintf("live_cmei_gen_%02d.jpg", i)
		if err := os.WriteFile(filepath.Join(rt.mediaDir, fname), photoBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		rt.autoCurateGeneratedPresetPhoto("cmei", "午后书房自拍", agentAttachment{
			Kind: "image", LocalPath: mediaMountRoot + "/" + fname, Name: fname, MimeType: "image/jpeg",
		}, "刚拍完的")
	}

	allPhotos, err := rt.configStore.listPersonaPresetPhotos("cmei")
	if err != nil {
		t.Fatal(err)
	}
	autoPhotoCount := 0
	manualFound := false
	for _, p := range allPhotos {
		if p.ID == "art-manual-keep" {
			manualFound = true
		}
		if p.Source == "auto_curated" {
			autoPhotoCount++
		}
	}
	if !manualFound || autoPhotoCount != maxAutoCuratedPhotosPerPersona {
		t.Fatalf("expected manual preserved (%v) and %d auto_curated photos, got %d", manualFound, maxAutoCuratedPhotosPerPersona, autoPhotoCount)
	}

	// Video cap check (retain latest 5 auto_curated, preserve manual_collect).
	videoBytes := []byte("ftypisom-mock-video-bytes")
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "pvid_manual.mp4"), videoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaPresetVideo(personaPresetVideoRecord{
		ID: "pvid-manual-keep", PersonaID: "cmei", Title: "手工收藏视频", StorageName: "pvid_manual.mp4", Source: "manual_collect", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 7; i++ {
		vname := fmt.Sprintf("live_cmei_vid_%02d.mp4", i)
		if err := os.WriteFile(filepath.Join(rt.mediaDir, vname), videoBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		rt.autoCurateGeneratedPresetVideo("cmei", "书房回眸短视频", agentAttachment{
			Kind: "video", LocalPath: mediaMountRoot + "/" + vname, Name: vname, MimeType: "video/mp4",
		}, "动起来啦")
	}
	allVideos, err := rt.configStore.listPersonaPresetVideos("cmei")
	if err != nil {
		t.Fatal(err)
	}
	autoVideoCount := 0
	manualVideoFound := false
	for _, v := range allVideos {
		if v.ID == "pvid-manual-keep" {
			manualVideoFound = true
		}
		if v.Source == "auto_curated" {
			autoVideoCount++
		}
	}
	if !manualVideoFound || autoVideoCount != maxAutoCuratedVideosPerPersona {
		t.Fatalf("expected manual video preserved (%v) and %d auto_curated videos, got %d", manualVideoFound, maxAutoCuratedVideosPerPersona, autoVideoCount)
	}
}

func TestManualCollectRecentDeliveredPhotoAndVideo(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	photoBytes := makeLargeTestPhotoJPEG(400, 500)
	videoBytes := []byte("ftypmp42-sample-video-payload")
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "recent_img.jpg"), photoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "recent_vid.mp4"), videoBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := rt.db.Exec(`INSERT INTO agent_runs (id, event_id, reply_handle, conversation_ref, sender_ref, persona_id, state, created_at, updated_at) VALUES ('run-c1', 'ev-c1', 'h-1', 'c2c-collect-1', 'owner', 'doubao', 'delivered', ?, ?)`, now, now)
	if err != nil {
		t.Fatal(err)
	}
	imgPayload, _ := json.Marshal(transportDeliveryMessage{
		Text:        "刚给你现拍了一张！",
		Attachments: []agentAttachment{{Kind: "image", LocalPath: mediaMountRoot + "/recent_img.jpg", Name: "recent_img.jpg", MimeType: "image/jpeg"}},
	})
	vidPayload, _ := json.Marshal(transportDeliveryMessage{
		Text:        "短视频做好啦！",
		Attachments: []agentAttachment{{Kind: "video", LocalPath: mediaMountRoot + "/recent_vid.mp4", Name: "recent_vid.mp4", MimeType: "video/mp4"}},
	})
	if _, err := rt.db.Exec(`INSERT INTO agent_deliveries (id, run_id, reply_handle, payload_json, phase, status, created_at, updated_at) VALUES ('del-1', 'run-c1', 'h-1', ?, 'terminal', 'delivered', ?, ?)`, string(imgPayload), now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.db.Exec(`INSERT INTO agent_deliveries (id, run_id, reply_handle, payload_json, phase, status, created_at, updated_at) VALUES ('del-2', 'run-c1', 'h-1', ?, 'terminal', 'delivered', ?, ?)`, string(vidPayload), now, now); err != nil {
		t.Fatal(err)
	}

	// Non-admin cannot collect.
	if _, handled := rt.tryCollectReusableMedia(context.Background(), runRecord{IsAdmin: false, ConversationRef: "c2c-collect-1"}, "存进艺术照"); handled {
		t.Fatalf("expected non-admin collect ignored")
	}

	// Admin collects recent delivered photo without attachment.
	pReply, pOK := rt.tryCollectReusableMedia(context.Background(), runRecord{IsAdmin: true, ConversationRef: "c2c-collect-1", PersonaID: "doubao"}, "这张不错存进艺术照")
	if !pOK || !strings.Contains(pReply.Text, "艺术照库") {
		t.Fatalf("expected manual photo collect confirmation, ok=%v reply=%+v", pOK, pReply)
	}
	photos, err := rt.configStore.listPersonaPresetPhotos("doubao")
	if err != nil || len(photos) != 1 || photos[0].Source != "manual_collect" {
		t.Fatalf("expected 1 manual_collect photo for doubao, got %+v err=%v", photos, err)
	}

	// Admin collects recent delivered video without attachment.
	vReply, vOK := rt.tryCollectReusableMedia(context.Background(), runRecord{IsAdmin: true, ConversationRef: "c2c-collect-1", PersonaID: "doubao"}, "收藏进常用视频")
	if !vOK || !strings.Contains(vReply.Text, "常用视频库") {
		t.Fatalf("expected manual video collect confirmation, ok=%v reply=%+v", vOK, vReply)
	}
	videos, err := rt.configStore.listPersonaPresetVideos("doubao")
	if err != nil || len(videos) != 1 || videos[0].Source != "manual_collect" {
		t.Fatalf("expected 1 manual_collect video for doubao, got %+v err=%v", videos, err)
	}
}

func TestPresetPhotoCosTriggerKeywordsMatchCuratedArtPhotos(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	photoBytes := makeLargeTestPhotoJPEG(480, 640)
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "cmei_cos_1.jpg"), photoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaPresetPhoto(personaPresetPhotoRecord{
		ID:          "cmei-cos-1",
		PersonaID:   "cmei",
		Title:       "C妹 COS 定妆照",
		Scene:       "COS",
		Triggers:    []string{"cos", "原皮", "定妆"},
		Tags:        []string{"cos"},
		StorageName: "cmei_cos_1.jpg",
		MimeType:    "image/jpeg",
		Caption:     "本小姐的招牌造型，收好吧。",
		Enabled:     true,
	}); err != nil {
		t.Fatal(err)
	}

	for _, msg := range []string{"来张cos照", "发个cosplay", "看看你的原皮", "给我发一张cos", "来看招牌造型"} {
		reply, matched := rt.tryServePresetPhoto(
			context.Background(),
			runRecord{ID: "run-cos-" + msg, PersonaID: "cmei", ConversationRef: "qq:cos-test", IsMentionBot: true},
			msg,
			false,
		)
		if !matched || len(reply.Attachments) != 1 || reply.Attachments[0].Kind != "image" {
			t.Fatalf("expected %q to match preset COS photo, got matched=%v reply=%+v", msg, matched, reply)
		}
	}
	if _, matched := rt.tryServePresetPhoto(
		context.Background(),
		runRecord{ID: "run-selfie-only", PersonaID: "cmei", ConversationRef: "qq:cos-test", IsMentionBot: true},
		"给我来张自拍",
		false,
	); matched {
		t.Fatalf("plain selfie request should fall through to live generation rather than preset COS photo")
	}
}
