package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestStylizedAnimeEnsembleOverridesPhotorealismAndPreservesDistinctAnchors(t *testing.T) {
	members := []ensembleVisualMember{
		{PersonaID: "dafeiyu", Name: "大肥鱼", Summary: "超高颜值成年中国真人美少女实拍摄影，绝无3D建模感或动漫感。深蓝白蕾丝双立体小鲸鱼发箍。"},
		{PersonaID: "doubao", Name: "豆包", Summary: "真实手机摄影、自然肤质和合理物理比例。齐肩深棕短发配红色细发夹。"},
		{PersonaID: "hajimi", Name: "哈吉米", Summary: "中国真人美少女，纯紫罗兰色大杏瞳配暖黄毛绒猫耳发箍。"},
		{PersonaID: "cmei", Name: "C妹", Summary: "24岁冷白瓷肌高冷清冽精英大美人，焦糖棕橘卷发。"},
		{PersonaID: "gmei", Name: "G妹", Summary: "丝滑银白长发配白玉小龙角与银白六角交织胸针。"},
		{PersonaID: "kmei", Name: "K妹", Summary: "暖栗茶棕色空气齐刘海低双马尾与银色小弯月发夹。"},
	}
	ordered := []string{"大肥鱼", "豆包", "哈吉米", "C妹", "G妹", "K妹"}
	identity := formatEnsemblePeerNotes(members, ordered)

	for _, want := range []string{
		"参考图1=大肥鱼",
		"参考图2=豆包",
		"参考图3=哈吉米",
		"【参考图1】大肥鱼",
		"【参考图2】豆包",
		"【参考图3】哈吉米",
		"短圆小脸",
		"小心形猫脸",
		"窄鹅蛋菱形脸",
	} {
		if !strings.Contains(identity, want) {
			t.Fatalf("ensemble identity missing %q:\n%s", want, identity)
		}
	}

	plan := visualGenerationPlan{
		MediaType:       "image",
		AppearanceID:    "persona-appearance-dafeiyu",
		PersonaID:       "dafeiyu",
		UserPrompt:      "来个你们二次元的合照",
		Identity:        identity,
		EnsembleMembers: ordered,
		Variables: map[string]string{
			"shotType":    "客厅沙发窝在一起居家抓拍",
			"scene":       "温暖居家客厅布艺沙发派对",
			"aspectRatio": "16:9",
		},
	}
	if visualLifestyleEnabled(plan.UserPrompt) {
		t.Fatal("visualLifestyleEnabled should be false for explicit 二次元 request")
	}

	compiled, err := compileVisualGenerationPrompt(plan, "")
	if err != nil {
		t.Fatalf("compileVisualGenerationPrompt failed: %v", err)
	}
	for _, want := range []string{
		"纯正 2D 日系二次元动漫插画风",
		"【本次合影构图与画风分镜",
		"严禁保留三次元真人照片材质",
		"参考图1=大肥鱼",
	} {
		if !strings.Contains(compiled, want) {
			t.Fatalf("compiled stylized ensemble prompt missing %q:\n%s", want, compiled)
		}
	}
	for _, forbidden := range []string{
		"真实自然生活摄影合影",
		"绝无3D建模感或动漫感",
		"实拍摄影",
		"真实合影画幅",
	} {
		if strings.Contains(compiled, forbidden) {
			t.Fatalf("compiled stylized ensemble prompt still contains photoreal conflict %q:\n%s", forbidden, compiled)
		}
	}
}

func TestStylizedAnimeSoloPortraitStripsPhotorealConflict(t *testing.T) {
	persona := &nativeActivePersona{
		ID:                "dafeiyu",
		Name:              "大肥鱼",
		VisualDescription: "19岁顶流女团门面级绝美清甜中国真人美少女，实时自拍完全自由变换日常真实生活场景。",
	}
	out := personaImagePromptAt("发一张你的二次元自拍", persona, time.Date(2026, 12, 8, 22, 0, 0, 0, time.UTC), imageVisualDirectorPolicy{}, 42)
	for _, want := range []string{"纯正 2D 日系二次元动漫插画风", "严禁回退为三次元真人照片"} {
		if !strings.Contains(out, want) {
			t.Fatalf("stylized solo prompt missing %q:\n%s", want, out)
		}
	}
	for _, forbidden := range []string{"必须是现实摄影中的自然人形象", "不要动画、二次元", "中国真人美少女"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("stylized solo prompt still contains photoreal conflict %q:\n%s", forbidden, out)
		}
	}

	// Plain photorealistic selfie still keeps photorealism intact.
	realOut := personaImagePromptAt("发一张你的自拍", persona, time.Date(2026, 12, 8, 22, 0, 0, 0, time.UTC), imageVisualDirectorPolicy{}, 42)
	if !strings.Contains(realOut, "必须是现实摄影中的自然人形象") || strings.Contains(realOut, "纯正 2D 日系二次元动漫插画风") {
		t.Fatalf("normal photoreal selfie regressed:\n%s", realOut)
	}
}

func TestRandomEnsembleArchetypeAvoidsLookbackRowUnlessRequested(t *testing.T) {
	for seedVal := uint64(1); seedVal <= 50; seedVal++ {
		seed := seedVal
		picked := pickEnsembleShotArchetype(&seed, "来个你们全员合照", nil)
		if picked.Name == "背影看风景各自左右回眸" {
			t.Fatalf("random ensemble archetype unexpectedly picked uniform lookback row on seed %d", seedVal)
		}
	}
	seed := uint64(1)
	explicit := pickEnsembleShotArchetype(&seed, "来一张你们背影回眸的合照", nil)
	if explicit.Name != "背影看风景各自左右回眸" {
		t.Fatalf("explicit lookback request did not select lookback archetype: %+v", explicit)
	}
}

func TestQueryVisualReferencePrefersAnimeStyleAnchor(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)

	_, err := rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO appearance_libraries (id, namespace, name, visual_description, enabled, created_at, updated_at) VALUES ('lib-anime-test', 'default', '测试库', '测试描述', 1, ?, ?)`,
		now, now,
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO appearance_library_references
		 (id, library_id, media_type, mime_type, original_name, storage_name, byte_size, category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at)
		 VALUES
		 ('ref-id-real', 'lib-anime-test', 'image', 'image/jpeg', 'real.jpg', 'real.jpg', 100, 'identity', '写实主图', '真人实拍', 1, 1, 1, ?, ?),
		 ('ref-style-anime', 'lib-anime-test', 'image', 'image/jpeg', 'anime.jpg', 'anime.jpg', 100, 'style', '二次元风格参考锚图', '纯正2D二次元动漫风格锁定参考底图', 0, 1, 2, ?, ?)`,
		now, now, now, now,
	)
	if err != nil {
		t.Fatal(err)
	}

	tx, err := rt.configStore.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	realStorage, _, realCat, _, err := queryVisualReferenceForLibrary(ctx, tx, "lib-anime-test", false)
	if err != nil || realStorage != "real.jpg" || realCat != "identity" {
		t.Fatalf("expected photoreal request to pick identity ref, got storage=%q cat=%q err=%v", realStorage, realCat, err)
	}

	animeStorage, _, animeCat, _, err := queryVisualReferenceForLibrary(ctx, tx, "lib-anime-test", true)
	if err != nil || animeStorage != "anime.jpg" || animeCat != "style" {
		t.Fatalf("expected stylized anime request to prefer style anchor ref, got storage=%q cat=%q err=%v", animeStorage, animeCat, err)
	}
}
