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
	"sync/atomic"
	"testing"
	"time"
)

func TestPresetSongIntentMatching(t *testing.T) {
	shouldMatch := []string{
		"语音来唱个歌",
		"唱首歌听听",
		"唱一首小美满",
		"唱个起风了吧",
		"给我唱告白气球听听",
		"来一首稻香",
		"来首小美满呀",
		"再唱一首",
		"换一首歌",
		"清唱两句",
		"点首歌吧",
	}
	for _, msg := range shouldMatch {
		if !isSongRequestMessage(msg) {
			t.Fatalf("expected isSongRequestMessage(%q) = true", msg)
		}
	}

	if got := extractRequestedSongName("唱一首小美满吧"); got != "小美满" {
		t.Fatalf("extractRequestedSongName(唱一首小美满吧) = %q, want 小美满", got)
	}
	if got := extractRequestedSongName("给我唱起风了听听"); got != "起风了" {
		t.Fatalf("extractRequestedSongName(给我唱起风了听听) = %q, want 起风了", got)
	}
	if got := extractRequestedSongName("来一首告白气球吗"); got != "告白气球" {
		t.Fatalf("extractRequestedSongName(来一首告白气球吗) = %q, want 告白气球", got)
	}

	shouldNotMatch := []string{
		"别唱了",
		"不要发语音",
		"你老跟我唱反调",
		"别唱衰这个项目",
		"讲个睡前故事",
		"念首诗听听",
		"来一首打油诗",
		"晚风告白的原唱是谁",
		"推荐几首抖音热歌歌单",
		"这首歌歌词全文是什么",
		"今天吃什么",
	}
	for _, msg := range shouldNotMatch {
		if isSongRequestMessage(msg) {
			t.Fatalf("expected isSongRequestMessage(%q) = false", msg)
		}
	}
}

func TestPresetSongLifecycleDouyinRotationSoloIsolationAndSilkPreserve(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir

	// 1. Multipart upload a Douyin hot song for dafeiyu + a sweet lullaby song for dafeiyu + a global song.
	uploadSong := func(personaID, title, artist, style, triggers, tags, caption, filename string, content []byte) personaPresetSongRecord {
		t.Helper()
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		_ = w.WriteField("personaId", personaID)
		_ = w.WriteField("title", title)
		_ = w.WriteField("artist", artist)
		_ = w.WriteField("style", style)
		_ = w.WriteField("triggers", triggers)
		_ = w.WriteField("tags", tags)
		_ = w.WriteField("caption", caption)
		fw, err := w.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write(content)
		_ = w.Close()

		req := httptest.NewRequest(http.MethodPost, "/api/v1/preset-songs", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		rec := httptest.NewRecorder()
		if err := rt.handlePresetSongsAPI(rec, req, "/api/v1/preset-songs"); err != nil {
			t.Fatalf("upload %s failed: %v", title, err)
		}
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload %s status=%d body=%s", title, rec.Code, rec.Body.String())
		}
		var env struct {
			Data personaPresetSongRecord `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Data.ID == "" || !strings.HasPrefix(env.Data.ContentURL, "/api/v1/companion/media/") {
			t.Fatalf("unexpected uploaded song record: %+v", env.Data)
		}
		return env.Data
	}

	douyinSong := uploadSong("dafeiyu", "小美满", "抖音热歌翻唱", "douyin", "小美满, 抖音热门", "抖音, 甜美", "", "xiaomeiman.mp3", []byte("ID3-DOUYIN-SONG"))
	lullabySong := uploadSong("dafeiyu", "晚安月亮", "温柔哄睡", "lullaby", "晚安歌, 哄睡歌", "晚安, 轻柔", "轻轻唱首晚安月亮哄你睡嗷。", "lullaby.m4a", []byte("M4A-LULLABY-SONG"))
	globalSong := uploadSong("*", "星河万里", "公共热歌", "douyin", "星河万里", "抖音, 公共", "", "global.mp3", []byte("ID3-GLOBAL-SONG"))

	// 2. Verify /api/v1/companion/media serves .m4a cleanly.
	mediaReq := httptest.NewRequest(http.MethodGet, lullabySong.ContentURL, nil)
	mediaRec := httptest.NewRecorder()
	if err := rt.handleCompanionAudioMedia(mediaRec, mediaReq, lullabySong.ContentURL); err != nil {
		t.Fatalf("handleCompanionAudioMedia(.m4a) failed: %v", err)
	}
	if ct := mediaRec.Header().Get("Content-Type"); ct != "audio/mp4" {
		t.Fatalf("expected audio/mp4 for .m4a, got %q", ct)
	}

	// 3. Requesting Douyin hot song for dafeiyu hits douyinSong directly.
	run := runRecord{
		ID:               "run-song-1",
		PersonaID:        "dafeiyu",
		Transport:        webchatTransport,
		ConversationRef:  "web:owner",
		ConversationKind: "private",
		IsAdmin:          true,
	}
	reply1, ok := rt.tryServePresetSong(context.Background(), run, "语音来唱首抖音热门歌")
	if !ok || len(reply1.Attachments) != 1 || reply1.Attachments[0].Name != douyinSong.StorageName {
		t.Fatalf("expected douyin song %s, ok=%v reply=%+v", douyinSong.StorageName, ok, reply1)
	}

	// 4. Asking again ("再唱一首") rotates to lullabySong instead of repeating douyinSong.
	reply2, ok := rt.tryServePresetSong(context.Background(), run, "再唱一首")
	if !ok || len(reply2.Attachments) != 1 || reply2.Attachments[0].Name != lullabySong.StorageName {
		t.Fatalf("expected rotation to %s, ok=%v reply=%+v", lullabySong.StorageName, ok, reply2)
	}
	if reply2.Text != "轻轻唱首晚安月亮哄你睡嗷。" {
		t.Fatalf("expected custom song caption, got %q", reply2.Text)
	}

	// 5. Asking for a specific missing song lets the dialogue model respond naturally instead of forcing a mismatched song.
	reply3, ok := rt.tryServePresetSong(context.Background(), run, "唱一首从未录过的冷门歌")
	if ok || len(reply3.Attachments) != 0 {
		t.Fatalf("expected missing named song to pass through without forcing mismatched song, ok=%v reply=%+v", ok, reply3)
	}

	// 5b. Asking directly by colloquial name ("唱一首小美满") matches douyinSong directly.
	replyNamed, ok := rt.tryServePresetSong(context.Background(), run, "唱一首小美满听听")
	if !ok || len(replyNamed.Attachments) != 1 || replyNamed.Attachments[0].Name != douyinSong.StorageName {
		t.Fatalf("expected colloquial '唱一首小美满听听' to hit %s, ok=%v reply=%+v", douyinSong.StorageName, ok, replyNamed)
	}

	// 6. Isolated solo persona must NOT pull wildcard '*' global song.
	soloRun := runRecord{
		ID:               "run-song-solo",
		PersonaID:        "solo-custom-idol",
		Transport:        webchatTransport,
		ConversationRef:  "web:solo",
		ConversationKind: "private",
	}
	if _, matched := rt.tryServePresetSong(context.Background(), soloRun, "语音来唱个歌"); matched {
		t.Fatalf("isolated solo persona must not inherit wildcard '*' preset song")
	}

	// 7. QQ official transport converts to .silk via media-check WITHOUT deleting the preset song file,
	//    and uploading with media-check online trims to a 20s MP3 clip automatically.
	trimCalled := false
	mediaCheckSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/encode-silk" {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("\x02#!SILK_V3_MOCK_SONG_DATA"))
			return
		}
		if r.URL.Path == "/trim-audio" {
			var reqBody map[string]any
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			if reqBody["durationSec"] == float64(20) {
				trimCalled = true
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("X-Audio-Duration", "20.00")
			_, _ = w.Write(bytes.Repeat([]byte("MP3TRIM"), 60))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mediaCheckSrv.Close()
	t.Setenv("ERDAI_MEDIA_CHECK_URL", mediaCheckSrv.URL)

	trimmedSong := uploadSong("dafeiyu", "起风了", "", "pop", "起风了", "", "", "qifengle.wav", bytes.Repeat([]byte("WAVRAW"), 80))
	if !trimCalled || !strings.HasSuffix(trimmedSong.StorageName, ".mp3") || trimmedSong.MimeType != "audio/mpeg" {
		t.Fatalf("expected 20s auto-trim to convert wav -> mp3, trimCalled=%v song=%+v", trimCalled, trimmedSong)
	}

	qqRun := runRecord{
		ID:               "run-song-qq",
		PersonaID:        "dafeiyu",
		Transport:        qqOfficialTransport,
		ConversationRef:  "qq:owner",
		ConversationKind: "private",
	}
	qqReply, ok := rt.tryServePresetSong(context.Background(), qqRun, "唱一首小美满")
	if !ok || len(qqReply.Attachments) != 1 || qqReply.Attachments[0].MimeType != "audio/silk" {
		t.Fatalf("expected QQ silk attachment, ok=%v reply=%+v", ok, qqReply)
	}
	if _, statErr := os.Stat(filepath.Join(mediaDir, douyinSong.StorageName)); statErr != nil {
		t.Fatalf("QQ silk transcode must preserve original preset song file %s: %v", douyinSong.StorageName, statErr)
	}

	// 8. Media GC must protect active preset song files.
	now := time.Now().UTC()
	protected, err := rt.protectedMediaFiles(now, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := protected[douyinSong.StorageName]; !ok {
		t.Fatalf("expected media GC to protect %s", douyinSong.StorageName)
	}

	// 9. PATCH updates metadata & DELETE removes record + file cleanly.
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/v1/preset-songs/"+globalSong.ID, strings.NewReader(`{"title":"星河万里DJ版","style":"dj"}`))
	patchRec := httptest.NewRecorder()
	if err := rt.handlePresetSongsAPI(patchRec, patchReq, "/api/v1/preset-songs/"+globalSong.ID); err != nil {
		t.Fatalf("patch failed: %v", err)
	}
	if patchRec.Code != http.StatusOK || !strings.Contains(patchRec.Body.String(), "星河万里DJ版") {
		t.Fatalf("unexpected patch response: code=%d body=%s", patchRec.Code, patchRec.Body.String())
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/preset-songs/"+globalSong.ID, nil)
	delRec := httptest.NewRecorder()
	if err := rt.handlePresetSongsAPI(delRec, delReq, "/api/v1/preset-songs/"+globalSong.ID); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(mediaDir, globalSong.StorageName)); !os.IsNotExist(statErr) {
		t.Fatalf("expected deleted psong file removed from mediaDir, statErr=%v", statErr)
	}
}

func TestPresetSongSilkCacheHit(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir

	var encodeHits atomic.Int32
	mediaCheckSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/encode-silk" {
			encodeHits.Add(1)
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("\x02#!SILK_V3_CACHED_SONG"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mediaCheckSrv.Close()
	t.Setenv("ERDAI_MEDIA_CHECK_URL", mediaCheckSrv.URL)

	// Upload a preset song directly via multipart API (skipping trim by keeping <=20s / 404 trim).
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("personaId", "doubao")
	_ = mw.WriteField("title", "测试缓存小调")
	_ = mw.WriteField("triggers", "测试缓存小调")
	fw, err := mw.CreateFormFile("file", "cache_song.mp3")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(bytes.Repeat([]byte("ID3MP3"), 64))
	_ = mw.Close()

	upReq := httptest.NewRequest(http.MethodPost, "/api/v1/preset-songs", &buf)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upRec := httptest.NewRecorder()
	if err := rt.handlePresetSongsAPI(upRec, upReq, "/api/v1/preset-songs"); err != nil {
		t.Fatalf("upload preset song: %v", err)
	}

	qqRun := runRecord{
		ID:               "run-song-silk-cache",
		PersonaID:        "doubao",
		Transport:        qqOfficialTransport,
		ConversationRef:  "qq:owner",
		ConversationKind: "private",
	}
	r1, ok1 := rt.tryServePresetSong(context.Background(), qqRun, "唱一首测试缓存小调")
	r2, ok2 := rt.tryServePresetSong(context.Background(), qqRun, "唱一首测试缓存小调")
	if !ok1 || !ok2 || len(r1.Attachments) != 1 || len(r2.Attachments) != 1 {
		t.Fatalf("expected both QQ song serves to succeed: ok1=%v ok2=%v", ok1, ok2)
	}
	if r1.Attachments[0].Name != r2.Attachments[0].Name {
		t.Fatalf("expected deterministic SILK cache filename reuse: %q vs %q", r1.Attachments[0].Name, r2.Attachments[0].Name)
	}
	if encodeHits.Load() != 1 {
		t.Fatalf("expected /encode-silk called exactly once across two serves, got %d", encodeHits.Load())
	}
}
