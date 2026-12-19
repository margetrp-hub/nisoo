package main

import (
	"context"
	"strings"
	"testing"
)

func TestNovelRandomMessageAvoidsRecentNearDuplicates(t *testing.T) {
	candidates := []string{"弄好了，给你看看。", "成品到了。", "成品到了。"}
	for range 20 {
		if got := novelRandomMessage(candidates, []string{"弄好了，给你看看。"}); got != "成品到了。" {
			t.Fatalf("novel reply = %q", got)
		}
	}
}

func TestPersonaFixedReplyUsesPersonaSample(t *testing.T) {
	path, db := newTestCoreConfig(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := openCoreConfigStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	runtime := &AgentRuntime{configStore: store}
	for _, test := range []struct {
		persona string
		want    map[string]bool
	}{
		{"doubao", map[string]bool{"给你，刚做好。": true, "这张还算顺眼。": true, "好了，自己看。": true, "成品到了。": true, "我挑了这版。": true, "弄完了，看图。": true, "这回没糊弄你。": true, "收好，别挑太狠。": true}},
		{"xiaoman", map[string]bool{"好啦，给你看。": true, "这张我挺满意。": true, "给你，刚拍好的。": true, "这回状态还行吧。": true, "我选了这张。": true, "看，今天还不错吧。": true, "刚弄好，别挑太细。": true, "喏，自己看。": true}},
	} {
		got := runtime.personaFixedReply(context.Background(), runRecord{PersonaID: test.persona}, "image-completion", []string{"fallback"})
		if !test.want[got] {
			t.Fatalf("%s image completion = %q", test.persona, got)
		}
	}
}

func TestRuntimePersonaReplySamplesAreEditableRecords(t *testing.T) {
	path, db := newTestCoreConfig(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := openCoreConfigStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, persona := range []string{"doubao", "xiaoman"} {
		var count int
		if err := store.db.QueryRow(`SELECT count(*) FROM persona_samples
			WHERE persona_id = ? AND scene_tags_json LIKE '%runtime:%' AND enabled = 1`, persona).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count < 21 {
			t.Fatalf("%s runtime sample count = %d", persona, count)
		}
	}
}

func TestDeletedRuntimePersonaReplyDoesNotReturnAfterRestart(t *testing.T) {
	path, db := newTestCoreConfig(t)
	if _, err := db.Exec(`DELETE FROM persona_samples WHERE id = 'doubao-runtime-image-completion'`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := openCoreConfigStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var count int
	if err = store.db.QueryRow(`SELECT count(*) FROM persona_samples
		WHERE id = 'doubao-runtime-image-completion'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("deleted runtime reply sample was seeded again")
	}
}

func TestPersonaFixedReplyCooldownAndExpandedDiversity(t *testing.T) {
	path, db := newTestCoreConfig(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := openCoreConfigStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	rt := &AgentRuntime{configStore: store}
	for _, pid := range []string{"cmei", "doubao", "gmei"} {
		for _, scene := range []string{"image-quality-soft", "photo-progress", "photo-completion"} {
			seen := map[string]bool{}
			run := runRecord{ConversationRef: "qq:grp-diversity-" + pid, PersonaID: pid}
			rounds := 6
			if scene == "photo-progress" && (pid == "doubao" || pid == "gmei") {
				rounds = 7
			}
			for i := 0; i < rounds; i++ {
				got := rt.personaFixedReply(context.Background(), run, scene, []string{"fallback-" + scene})
				if got == "" {
					t.Fatalf("%s scene %s round %d returned empty", pid, scene, i)
				}
				for _, bad := range []string{"平时验收的标准", "交付这一版", "成品已出"} {
					if strings.Contains(got, bad) {
						t.Fatalf("%s scene %s leaked stiff vendor reply %q", pid, scene, got)
					}
				}
				if pid == "gmei" && (strings.Contains(got, "星芒") || strings.Contains(got, "G字母")) {
					t.Fatalf("gmei scene %s leaked outdated motif %q", scene, got)
				}
				if seen[got] {
					t.Fatalf("%s scene %s repeated %q within 15m cooldown at round %d (seen=%v)", pid, scene, got, i, seen)
				}
				seen[got] = true
			}
		}
	}

	unverified := rt.humanizedMediaResultText(
		context.Background(),
		runRecord{ConversationRef: "qq:grp-unverified", PersonaID: "cmei"},
		runtimeMessagePolicy{},
		"photo-completion",
		toolResult{
			UserMessage: "图片已生成，但这次没能完成画面检查。",
			Attachments: []agentAttachment{{Kind: "image"}},
		},
	)
	if strings.Contains(unverified, "没能完成画面检查") || strings.Contains(unverified, "光线散了") || strings.Contains(unverified, "偏暗") || strings.Contains(unverified, "焦点") || strings.Contains(unverified, "毛糙") {
		t.Fatalf("expected unverified photo to use photo-completion instead of quality-soft fallback, got %q", unverified)
	}
}
