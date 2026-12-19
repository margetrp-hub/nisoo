package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var tinyValidPNG = []byte{
	0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
	0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4,
	0x89, 0x00, 0x00, 0x00, 0x0A, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE,
	0x42, 0x60, 0x82,
}

func TestStickerRequestVsImageGenerationSplit(t *testing.T) {
	t.Parallel()

	for _, msg := range []string{
		"发个表情包", "来个表情包", "斗图", "来张贴图", "发个梗图",
		"发一张你的专属Q版表情包", "来个大肥鱼Q版表情包", "看看你的表情包",
	} {
		if !explicitStickerRequest(msg) {
			t.Fatalf("expected explicitStickerRequest(%q) = true", msg)
		}
		if explicitImageGenerationIntent(msg) {
			t.Fatalf("explicitImageGenerationIntent(%q) must stay false so cached stickers send instantly", msg)
		}
	}
	for _, msg := range []string{"画一个大肥鱼表情包", "生成一个哈吉米表情包"} {
		if explicitStickerRequest(msg) {
			t.Fatalf("explicitStickerRequest(%q) must be false for creation requests", msg)
		}
		if !explicitImageGenerationIntent(msg) {
			t.Fatalf("expected explicitImageGenerationIntent(%q) = true", msg)
		}
	}
}

func TestStickerSelectionRotationMediaGCProtectionAndAPIs(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// 1. Register two stickers via POST /api/v1/stickers (dataUri + existing file).
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyValidPNG)
	create1 := managementRequest(t, rt, http.MethodPost, "/api/v1/stickers", map[string]any{
		"id":        "stk-dafeiyu-lazy-1",
		"personaId": "dafeiyu",
		"emotion":   "lazy",
		"label":     "先去干饭了",
		"tags":      []string{"干饭", "摸鱼"},
		"dataUri":   dataURI,
	}, "admin")
	if create1.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/stickers failed: %d %s", create1.Code, create1.Body.String())
	}
	create2 := managementRequest(t, rt, http.MethodPost, "/api/v1/stickers", map[string]any{
		"id":        "stk-dafeiyu-angry-1",
		"personaId": "dafeiyu",
		"emotion":   "angry",
		"label":     "那是算力储备！",
		"dataUri":   dataURI,
	}, "admin")
	if create2.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/stickers angry failed: %d %s", create2.Code, create2.Body.String())
	}

	// Verify GET filtering.
	listRes := managementRequest(t, rt, http.MethodGet, "/api/v1/stickers?personaId=dafeiyu&emotion=lazy", nil, "admin")
	if listRes.Code != http.StatusOK || !strings.Contains(listRes.Body.String(), "stk-dafeiyu-lazy-1") || strings.Contains(listRes.Body.String(), "stk-dafeiyu-angry-1") {
		t.Fatalf("GET /api/v1/stickers filter failed: %d %s", listRes.Code, listRes.Body.String())
	}

	// 2. Verify maybeAttachPersonaSticker selects matching emotion, increments usage, and skips if reply already has attachments.
	replyLazy := rt.maybeAttachPersonaSticker(
		context.Background(),
		runRecord{ID: "r-stk-1", EventID: "e-stk-1", PersonaID: "dafeiyu", ConversationRef: "grp-1"},
		"好累，发个表情包",
		agentReply{Text: "测完喊我，先去干饭了！"},
	)
	if len(replyLazy.Attachments) != 1 || !strings.Contains(replyLazy.Attachments[0].Name, "stk-dafeiyu-lazy-1") {
		t.Fatalf("expected lazy sticker attachment, got %+v", replyLazy.Attachments)
	}
	// Existing audio/image attachment must never be overwritten or double-attached.
	withExisting := rt.maybeAttachPersonaSticker(
		context.Background(),
		runRecord{ID: "r-stk-2", EventID: "e-stk-2", PersonaID: "dafeiyu"},
		"发个表情包",
		agentReply{Text: "语音来啦", Attachments: []agentAttachment{{Kind: "audio", Name: "voice.mp3"}}},
	)
	if len(withExisting.Attachments) != 1 || withExisting.Attachments[0].Kind != "audio" {
		t.Fatalf("existing attachment modified: %+v", withExisting.Attachments)
	}

	// 3. Verify media_gc protects persona_stickers even when aged > 48h.
	stickerFile := filepath.Join(rt.mediaDir, "stk-dafeiyu-lazy-1.png")
	oldTime := time.Now().UTC().Add(-72 * time.Hour)
	if err := os.Chtimes(stickerFile, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	expiredTrash := filepath.Join(rt.mediaDir, "expired-non-sticker.png")
	if err := os.WriteFile(expiredTrash, tinyValidPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(expiredTrash, oldTime, oldTime)

	report, gcErr := rt.runMediaGCAudited(time.Now().UTC(), documentPolicy{MediaRetentionHours: 24}, false)
	if gcErr != nil {
		t.Fatalf("runMediaGCAudited failed: %v (report=%+v)", gcErr, report)
	}
	if report.DeletedFiles != 1 {
		t.Fatalf("expected 1 trash deleted, got %d (report=%+v)", report.DeletedFiles, report)
	}
	if _, err := os.Stat(stickerFile); err != nil {
		t.Fatalf("protected sticker file was deleted by GC: %v", err)
	}

	// 4. Verify admin inbound sticker collection command ("存表情包").
	collectSrcName := "inbound_collect_src.png"
	if _, err := rt.writeAtomicMediaFile(collectSrcName, tinyValidPNG); err != nil {
		t.Fatal(err)
	}
	collectReply, collected := rt.tryCollectInboundSticker(
		context.Background(),
		runRecord{
			ID:        "r-collect-1",
			PersonaID: "dafeiyu",
			IsAdmin:   true,
			Attachments: []transportAttachment{{
				Kind:      "image",
				LocalPath: mediaMountRoot + "/" + collectSrcName,
				Name:      collectSrcName,
				MimeType:  "image/png",
			}},
		},
		"把这张图存表情包给哈吉米，好可爱贴贴",
	)
	if !collected || !strings.Contains(collectReply.Text, "hajimi") || !strings.Contains(collectReply.Text, "love") {
		t.Fatalf("inbound sticker collect failed: collected=%v reply=%+v", collected, collectReply)
	}

	// 5. Verify DELETE /api/v1/stickers/{id} removes row.
	var listed struct {
		Data struct {
			Items []personaStickerRecord `json:"items"`
		} `json:"data"`
	}
	allRes := managementRequest(t, rt, http.MethodGet, "/api/v1/stickers", nil, "admin")
	if err := json.Unmarshal(allRes.Body.Bytes(), &listed); err != nil || len(listed.Data.Items) < 3 {
		t.Fatalf("expected >=3 stickers before delete, got %d (%s)", len(listed.Data.Items), allRes.Body.String())
	}
	delRes := managementRequest(t, rt, http.MethodDelete, "/api/v1/stickers/stk-dafeiyu-angry-1", nil, "admin")
	if delRes.Code != http.StatusOK || !bytes.Contains(delRes.Body.Bytes(), []byte(`"deleted":true`)) {
		t.Fatalf("DELETE sticker failed: %d %s", delRes.Code, delRes.Body.String())
	}
}

func TestStickerPersonaIsolationAndUsageRotation(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyValidPNG)
	seeds := []struct {
		id, persona, emotion, label string
	}{
		{"stk-dfy-1", "dafeiyu", "lazy", "先去干饭了"},
		{"stk-dfy-2", "dafeiyu", "happy", "现在是大肥鱼了"},
		{"stk-hjm-1", "hajimi", "love", "贴贴摸摸头"},
		{"stk-hjm-2", "hajimi", "angry", "哈气不理你"},
	}
	for _, s := range seeds {
		res := managementRequest(t, rt, http.MethodPost, "/api/v1/stickers", map[string]any{
			"id": s.id, "personaId": s.persona, "emotion": s.emotion, "label": s.label, "dataUri": dataURI,
		}, "admin")
		if res.Code != http.StatusCreated {
			t.Fatalf("seed %s failed: %d %s", s.id, res.Code, res.Body.String())
		}
	}

	// dafeiyu must never receive hajimi's sticker, and subsequent neutral requests rotate by usage_count.
	seenDafeiyu := map[string]bool{}
	for i := 0; i < 2; i++ {
		out := rt.maybeAttachPersonaSticker(
			context.Background(),
			runRecord{ID: "r-dfy-" + itoa(i), EventID: "e-dfy-" + itoa(i), PersonaID: "dafeiyu", ConversationRef: "grp-iso"},
			"发一张你的专属Q版表情包",
			agentReply{Text: "接着~"},
		)
		if len(out.Attachments) != 1 {
			t.Fatalf("dafeiyu turn %d expected 1 sticker, got %+v", i, out.Attachments)
		}
		name := out.Attachments[0].Name
		if !strings.HasPrefix(name, "stk-dfy-") {
			t.Fatalf("dafeiyu got non-dafeiyu sticker: %s", name)
		}
		seenDafeiyu[name] = true
	}
	if len(seenDafeiyu) != 2 {
		t.Fatalf("expected usage_count rotation across 2 dafeiyu stickers, got %v", seenDafeiyu)
	}

	// hajimi must strictly receive hajimi's sticker.
	outH := rt.maybeAttachPersonaSticker(
		context.Background(),
		runRecord{ID: "r-hjm-1", EventID: "e-hjm-1", PersonaID: "hajimi", ConversationRef: "grp-iso"},
		"发一张你的专属Q版表情包",
		agentReply{Text: "哼，给你！"},
	)
	if len(outH.Attachments) != 1 || !strings.HasPrefix(outH.Attachments[0].Name, "stk-hjm-") {
		t.Fatalf("hajimi isolation failed: %+v", outH.Attachments)
	}
}

func TestStickerCommonMemeComplementAndExplicitRequest(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyValidPNG)
	seeds := []struct {
		id, persona, emotion, label string
	}{
		{"stk-dfy-lazy", "dafeiyu", "lazy", "先去干饭了"},
		{"stk-dfy-happy", "dafeiyu", "happy", "现在是大肥鱼了"},
		{"stk-cmn-shocked", "*", "shocked", "离大谱！"},
		{"stk-cmn-happy", "*", "happy", "笑不活了"},
	}
	for _, s := range seeds {
		res := managementRequest(t, rt, http.MethodPost, "/api/v1/stickers", map[string]any{
			"id": s.id, "personaId": s.persona, "emotion": s.emotion, "label": s.label, "dataUri": dataURI,
		}, "admin")
		if res.Code != http.StatusCreated {
			t.Fatalf("seed %s failed: %d %s", s.id, res.Code, res.Body.String())
		}
	}

	// 1. dafeiyu lacks shocked -> complements with common meme stk-cmn-shocked.
	outShocked := rt.maybeAttachPersonaSticker(
		context.Background(),
		runRecord{ID: "r-cmn-1", EventID: "e-cmn-1", PersonaID: "dafeiyu", ConversationRef: "grp-cmn"},
		"离大谱，前排吃瓜，发个表情包",
		agentReply{Text: "确实离谱"},
	)
	if len(outShocked.Attachments) != 1 || !strings.Contains(outShocked.Attachments[0].Name, "stk-cmn-shocked") {
		t.Fatalf("expected common shocked complement, got %+v", outShocked.Attachments)
	}

	// 2. dafeiyu has lazy -> still prefers persona's own专属 chibi.
	outLazy := rt.maybeAttachPersonaSticker(
		context.Background(),
		runRecord{ID: "r-cmn-2", EventID: "e-cmn-2", PersonaID: "dafeiyu", ConversationRef: "grp-cmn"},
		"好累去干饭，发个表情包",
		agentReply{Text: "先去干饭了"},
	)
	if len(outLazy.Attachments) != 1 || !strings.Contains(outLazy.Attachments[0].Name, "stk-dfy-lazy") {
		t.Fatalf("expected persona own lazy sticker, got %+v", outLazy.Attachments)
	}

	// 3. Neutral request ("发一张你的专属Q版表情包") -> prefers dafeiyu own sticker.
	outExclusive := rt.maybeAttachPersonaSticker(
		context.Background(),
		runRecord{ID: "r-cmn-3", EventID: "e-cmn-3", PersonaID: "dafeiyu", ConversationRef: "grp-cmn"},
		"发一张你的专属Q版表情包",
		agentReply{Text: "给你"},
	)
	if len(outExclusive.Attachments) != 1 || !strings.HasPrefix(outExclusive.Attachments[0].Name, "stk-dfy-") {
		t.Fatalf("expected exclusive persona sticker, got %+v", outExclusive.Attachments)
	}

	// 4. Explicit common meme request ("发个热梗搞笑表情包") -> prefers common "*".
	outCommon := rt.maybeAttachPersonaSticker(
		context.Background(),
		runRecord{ID: "r-cmn-4", EventID: "e-cmn-4", PersonaID: "dafeiyu", ConversationRef: "grp-cmn"},
		"发个热梗搞笑表情包",
		agentReply{Text: "接梗！"},
	)
	if len(outCommon.Attachments) != 1 || !strings.HasPrefix(outCommon.Attachments[0].Name, "stk-cmn-") {
		t.Fatalf("expected explicit common meme sticker, got %+v", outCommon.Attachments)
	}
}

func TestOutboundStickerResizesToCompactDimensionWithoutTouchingPhotos(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	for y := 64; y < 448; y++ {
		for x := 64; x < 448; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 230, G: 75, B: 90, A: 255})
		}
	}
	var rawBuf bytes.Buffer
	if err := png.Encode(&rawBuf, img); err != nil {
		t.Fatal(err)
	}
	raw512 := rawBuf.Bytes()

	// 1. Default max dim (180x180) via IsSticker=true and filename prefix.
	resized, changed := prepareOutboundStickerImage(
		agentAttachment{Kind: "image", LocalPath: "/app/data/media/love.png", Name: "love.png", MimeType: "image/png", IsSticker: true},
		"love.png",
		raw512,
	)
	if !changed {
		t.Fatalf("expected 512x512 sticker with IsSticker=true to resize")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(resized))
	if err != nil || cfg.Width != 180 || cfg.Height != 180 {
		t.Fatalf("expected resized 180x180 PNG, got %dx%d err=%v", cfg.Width, cfg.Height, err)
	}

	resizedByName, changedByName := prepareOutboundStickerImage(
		agentAttachment{Kind: "image", LocalPath: "/app/data/media/sticker_doubao_love.png", Name: "sticker_doubao_love.png", MimeType: "image/png"},
		"sticker_doubao_love.png",
		raw512,
	)
	if !changedByName {
		t.Fatalf("expected sticker_ prefixed attachment to resize")
	}
	cfg2, err2 := png.DecodeConfig(bytes.NewReader(resizedByName))
	if err2 != nil || cfg2.Width != 180 || cfg2.Height != 180 {
		t.Fatalf("expected prefix-matched sticker 180x180 PNG, got %dx%d err=%v", cfg2.Width, cfg2.Height, err2)
	}

	// 2. Configurable ERDAI_STICKER_MAX_DIM override.
	t.Setenv("ERDAI_STICKER_MAX_DIM", "144")
	resized144, changed144 := prepareOutboundStickerImage(
		agentAttachment{Kind: "image", LocalPath: "/app/data/media/sticker_doubao_love.png", Name: "sticker_doubao_love.png", MimeType: "image/png", IsSticker: true},
		"sticker_doubao_love.png",
		raw512,
	)
	if !changed144 {
		t.Fatalf("expected ERDAI_STICKER_MAX_DIM=144 to resize")
	}
	cfg144, err144 := png.DecodeConfig(bytes.NewReader(resized144))
	if err144 != nil || cfg144.Width != 144 || cfg144.Height != 144 {
		t.Fatalf("expected resized 144x144 PNG, got %dx%d err=%v", cfg144.Width, cfg144.Height, err144)
	}

	// 3. Regular photo / selfie must NOT be touched.
	photoOut, photoChanged := prepareOutboundStickerImage(
		agentAttachment{Kind: "image", LocalPath: "/app/data/media/selfie_20261203.png", Name: "selfie_20261203.png", MimeType: "image/png"},
		"selfie_20261203.png",
		raw512,
	)
	if photoChanged || !bytes.Equal(photoOut, raw512) {
		t.Fatalf("expected non-sticker photo not to be modified")
	}

	// 4. GIF animated sticker must pass through untouched.
	gifMock := append([]byte("GIF89a\x00\x02\x00\x02\x80\x00\x00"), make([]byte, 32)...)
	gifOut, gifChanged := prepareOutboundStickerImage(
		agentAttachment{Kind: "image", LocalPath: "/app/data/media/sticker_anim.gif", Name: "sticker_anim.gif", MimeType: "image/gif", IsSticker: true},
		"sticker_anim.gif",
		gifMock,
	)
	if gifChanged || !bytes.Equal(gifOut, gifMock) {
		t.Fatalf("expected GIF animated sticker to pass through untouched")
	}

	// 5. pickStickerAttachmentWithContext marks IsSticker=true.
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "sticker_test_love.png"), raw512, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaSticker(personaStickerRecord{
		ID: "stk-test-love", PersonaID: "doubao", Emotion: "love", Label: "爱你", StorageName: "sticker_test_love.png", MimeType: "image/png", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	picked, _, ok := rt.pickStickerAttachmentWithContext("doubao", "love", "c2c-1", "发个表情包", "爱你", false)
	if !ok || !picked.IsSticker {
		t.Fatalf("expected picked sticker attachment to have IsSticker=true, ok=%v att=%+v", ok, picked)
	}
}

func TestPureStickerRequestDirectReplySkipsLLM(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.mediaDir = filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(rt.mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "sticker_doubao_happy.png"), tinyValidPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt.mediaDir, "sticker_common_haha.png"), tinyValidPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaSticker(personaStickerRecord{
		ID: "stk-db-happy", PersonaID: "doubao", Emotion: "happy", Label: "开心", StorageName: "sticker_doubao_happy.png", MimeType: "image/png", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertPersonaSticker(personaStickerRecord{
		ID: "stk-cmn-haha", PersonaID: "*", Emotion: "happy", Label: "笑死", StorageName: "sticker_common_haha.png", MimeType: "image/png", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	for _, msg := range []string{"发个表情包", "来个表情包", "斗图", "发个搞笑表情包", "给我发个表情包！"} {
		out, ok := rt.tryDirectPersonaStickerReply(
			context.Background(),
			runRecord{ID: "r-direct", EventID: "e-direct", PersonaID: "doubao", ConversationRef: "c2c-u1"},
			msg,
			false,
		)
		if !ok || len(out.Attachments) != 1 || !out.Attachments[0].IsSticker || out.Text != "" {
			t.Fatalf("expected %q to trigger direct sticker reply without LLM, ok=%v out=%+v", msg, ok, out)
		}
	}

	for _, nonPure := range []string{
		"帮我画一个表情包",
		"收藏这个表情包",
		"为什么发个表情包这么慢？",
		"今天心情超级好顺便给我发个表情包聊聊吧哈哈",
	} {
		if _, ok := rt.tryDirectPersonaStickerReply(
			context.Background(),
			runRecord{ID: "r-nonpure", EventID: "e-nonpure", PersonaID: "doubao", ConversationRef: "c2c-u1"},
			nonPure,
			false,
		); ok {
			t.Fatalf("expected %q NOT to trigger pure direct sticker bypass", nonPure)
		}
	}

	// Non-pure explicit sticker request falls back to direct sticker if LLM fails.
	fallbackOut, ok := rt.tryDirectPersonaStickerReply(
		context.Background(),
		runRecord{ID: "r-fb", EventID: "e-fb", PersonaID: "doubao", ConversationRef: "c2c-u1"},
		"今天心情超级好顺便给我发个表情包聊聊吧哈哈",
		true,
	)
	if !ok || len(fallbackOut.Attachments) != 1 {
		t.Fatalf("expected allowNonPureFallback=true to recover sticker, ok=%v out=%+v", ok, fallbackOut)
	}
}
