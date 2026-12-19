package main

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

func TestNativeMediaNaturalPhotoRequestsPreserveIdentityAndLane(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		message string
		lane    string
		self    bool
	}{
		{"生成一张你本人的照片", "image", true},
		{"新任务：生成一张你本人的照片，使用当前绑定的外观形象。绿色短款上衣和白色短裙，室外公园，9:16。这次不要紫色，不要室内背景。", "image", true},
		{"生成一张你自己的照片", "image", true},
		{"生成一张你的全身照", "image", true},
		{"请生成一张你本人的相片", "image", true},
		{"帮我生成一张你自己的生活照", "image", true},
		{"豆包，生成一张你本人的穿搭照", "image", true},
		{"生成你自己的照片", "image", true},
		{"给我一张你本人的照片", "image", true},
		{"拍张和闺蜜一起在泳池戏水的照片", "image", false},
		{"来一张跟朋友一起的照片", "image", false},
		{"拍一张我和闺蜜的照片", "image", false},
		{"我和朋友拍张合照", "image", false},
		{"来张与姐妹的合影", "image", false},
		{"发张我和好友的生活照", "image", false},
		{"和朋友拍个合照", "image", false},
		{"跟闺蜜拍张照片", "image", false},
		{"和家人来张合影", "image", false},
		{"我和孩子拍张照片", "image", false},
		{"我俩拍张合照", "image", false},
		{"朋友帮我拍张照片", "image", false},
		{"给我和朋友拍照", "image", false},
		{"跟朋友一起拍张照", "image", false},
		{"和朋友一起拍照", "image", false},
		{"给我一张图片", "image", false},
		{"来张图", "image", false},
		{"发一张插图", "image", false},
		{"给我一张你的图片", "image", true},
		{"给我一张你和朋友的图片", "image", false},
		{"我要一张和朋友的照片", "image", false},
		{"想要一张和闺蜜的合影", "image", false},
		{"我和朋友一起去游泳", "chat", false},
		{"生成一张和谐的风景照片，给我看看", "image", false},
		{"我和朋友的照片很好看", "chat", false},
		{"请评价我和朋友的照片", "chat", false},
		{"我有一张和朋友的照片", "chat", false},
		{"想看我和朋友的合影", "chat", false},
		{"我和朋友的照片在相册里", "chat", false},
		{"和朋友一起合影很好看", "chat", false},
		{"不要一张和朋友的照片", "chat", false},
		{"给个自拍", "image", true},
		{"给张照片", "image", false},
		{"给一张你的生活照", "image", true},
		{"给个自拍，不要紫色", "image", true},
		{"给一张不是自拍的照片", "image", true},
		{"搜索怎么去海边并生成一张风景图", "tools", false},
		{"搜索怎么去海边，然后给张照片", "tools", false},
		{"生成一张解释光影的图", "image", false},
		{"发一张你自己的全身照", "image", true},
		{"生成一段你的自拍视频", "video", true},
		{"用你本人的照片生成一段视频", "video", true},
		{"生成一张海边风景照片", "image", false},
		{"请生成一张雪山相片", "image", false},
		{"本人今天很忙", "chat", false},
		{"照片和相片有什么区别？", "chat", false},
		{"这张照片好看吗？", "chat", false},
		{"怎么生成一张风景照片？", "chat", false},
		{"给我讲讲自拍知识", "chat", true},
		{"给个自拍教程", "chat", true},
		{"怎么拍一张生活照？", "chat", false},
		{"怎么拍我和朋友的照片？", "chat", false},
		{"不要给个自拍", "chat", true},
		{"别给张照片", "chat", false},
		{"不用给一张你的生活照", "chat", true},
		{"不要解释并生成一张图", "chat", false},
		{"你本人的照片在哪里？", "chat", true},
		{"你自己的全身照是什么风格？", "chat", true},
	} {
		t.Run(test.message, func(t *testing.T) {
			if lane := inferNativeLane(test.message, false, false); lane != test.lane {
				t.Fatalf("lane=%s want=%s", lane, test.lane)
			}
			if self := nativeSelfImageRequestPattern.MatchString(test.message); self != test.self {
				t.Fatalf("self=%v want=%v", self, test.self)
			}
		})
	}
}

func TestPersonaVisualImageRequestUsesMentionForGroupPhoto(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		prompt string
		bound  bool
	}{
		{"拍张和闺蜜一起在泳池戏水的照片", true},
		{"拍一张我和闺蜜的照片", true},
		{"我和朋友拍张合照", true},
		{"来张与姐妹的合影", true},
		{"发张我和好友的生活照", true},
		{"和朋友拍个合照", true},
		{"跟闺蜜拍张照片", true},
		{"和家人来张合影", true},
		{"我和孩子拍张照片", true},
		{"我俩拍张合照", true},
		{"朋友帮我拍张照片", true},
		{"给我和朋友拍照", true},
		{"跟朋友一起拍张照", true},
		{"和朋友一起拍照", true},
		{"给我一张图片", false},
		{"来张图", false},
		{"发一张插图", false},
		{"给我一张你和朋友的图片", true},
		{"我要一张和朋友的照片", true},
		{"想要一张和闺蜜的合影", true},
		{"生成一张猫和狗的合照", false},
		{"生成一张海边风景照片", false},
		{"生成一张和谐的风景照片，给我看看", false},
		{"我和朋友的照片很好看", false},
		{"请评价我和朋友的照片", false},
		{"我有一张和朋友的照片", false},
		{"想看我和朋友的合影", false},
		{"和朋友一起合影很好看", false},
		{"不要一张和朋友的照片", false},
	} {
		t.Run(test.prompt, func(t *testing.T) {
			if got := personaVisualImageRequest(runRecord{IsMentionBot: true}, test.prompt); got != test.bound {
				t.Fatalf("appearance binding=%v want=%v", got, test.bound)
			}
			if test.bound && personaVisualImageRequest(runRecord{}, test.prompt) {
				t.Fatal("unaddressed group image should not bind the persona appearance")
			}
			if !test.bound && personaVisualImageRequest(runRecord{IsMentionBot: false}, test.prompt) {
				t.Fatal("unaddressed/generic image should not bind the persona appearance")
			}
		})
	}
	if !personaVisualImageRequest(runRecord{ConversationKind: "private"}, "拍张和闺蜜一起的生活照") {
		t.Fatal("private companion photo should bind the selected persona appearance")
	}
}

func TestEnsemblePhotoIntentToolPermittedAndPeerAwareness(t *testing.T) {
	t.Parallel()

	for _, prompt := range []string{
		"去个你们ai女团团照",
		"去拍个你们ai女团团照",
		"拍张大肥鱼和哈吉米的合照",
	} {
		if !explicitImageGenerationIntent(prompt) {
			t.Fatalf("expected explicitImageGenerationIntent(%q) = true", prompt)
		}
		if !personaVisualImageRequest(runRecord{ConversationKind: "private"}, prompt) {
			t.Fatalf("expected private personaVisualImageRequest(%q) = true", prompt)
		}
		if !personaVisualImageRequest(runRecord{IsMentionBot: true}, prompt) {
			t.Fatalf("expected @mention personaVisualImageRequest(%q) = true", prompt)
		}
		if !toolPermitted(runtimeTool{Name: "generate_image", AdapterRef: "generate_image", ApprovalMode: "confirm", RiskLevel: 1}, false, prompt) {
			t.Fatalf("expected toolPermitted generate_image(%q) = true", prompt)
		}
	}

	rt := newIdleRuntime(t)
	defer rt.Close()
	// Verify peer awareness is omitted when namespace has <2 non-test personas and injected when peers exist.
	_, _ = rt.configStore.db.Exec(`DELETE FROM personas WHERE id != 'doubao'`)
	cfg, err := rt.configStore.runtimeConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.PersonaInjectionEnabled = true
	cfg.WorldbookInjectionEnabled = true
	_, entriesSingle, err := rt.configStore.personaAndWorldbook(cfg, &[]string{"doubao"}[0], "你好")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entriesSingle {
		if e.ID == "companion-peers-roster" {
			t.Fatal("single-persona namespace should not inject companion-peers-roster")
		}
	}

	// Add ensemble peers + appearance libraries and verify both peer prompt injection and group appearance merge.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, p := range []struct {
		id, name, personality, libID, desc string
	}{
		{"dafeiyu", "大肥鱼", "松弛打工人、爱干饭", "persona-appearance-dafeiyu", "超高颜值成年中国真人美少女实拍摄影，绝无3D建模感或动漫感。DeepSeek鲸鱼娘真人化造型：深蓝挑染长发与蓝白连衣裙。"},
		{"hajimi", "哈吉米", "活泼黏人猫娘", "persona-appearance-hajimi", "超高颜值成年中国真人美少女实拍摄影，绝无3D建模感或动漫感。Gemini娘真人化造型：紫蓝渐变柔顺长发与猫耳发夹。"},
	} {
		if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO personas (id, name, personality, namespace, created_at, updated_at) VALUES (?, ?, ?, 'default', ?, ?)`, p.id, p.name, p.personality, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO appearance_libraries (id, name, visual_description, enabled, created_at, updated_at) VALUES (?, ?, ?, 1, ?, ?)`, p.libID, p.name, p.desc, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.configStore.db.Exec(`INSERT OR REPLACE INTO persona_appearance_libraries (persona_id, library_id, updated_at) VALUES (?, ?, ?)`, p.id, p.libID, now); err != nil {
			t.Fatal(err)
		}
	}

	_, entriesMulti, err := rt.configStore.personaAndWorldbook(cfg, &[]string{"dafeiyu"}[0], "认识哈吉米吗")
	if err != nil {
		t.Fatal(err)
	}
	var foundRoster string
	for _, e := range entriesMulti {
		if e.ID == "companion-peers-roster" {
			foundRoster = e.Content
		}
	}
	if !strings.Contains(foundRoster, "哈吉米 (hajimi)") || !strings.Contains(foundRoster, "女团团照") {
		t.Fatalf("expected companion-peers-roster with hajimi and group photo guidance, got %q", foundRoster)
	}

	// Verify resolveEnsemblePeerAppearanceNotes skips boilerplate and merges peer outfits without requiring disk PNGs.
	tx, err := rt.configStore.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	notes := resolveEnsemblePeerAppearanceNotes(context.Background(), tx, "dafeiyu", "去拍个你们ai女团团照")
	if !strings.Contains(notes, "哈吉米：Gemini娘真人化造型：紫蓝渐变柔顺长发") || strings.Contains(notes, "绝无3D建模感") {
		t.Fatalf("unexpected ensemble peer appearance notes: %q", notes)
	}
}
