package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivacyAndTraversalGuards(t *testing.T) {
	root := t.TempDir()

	// Create sensitive files, ignored files, local_only note, and normal notes.
	if err := os.WriteFile(filepath.Join(root, ".env.production"), []byte("API_KEY=secret123"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".erdaiignore"), []byte("private-drafts/\n*.tmp.md\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "private-drafts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "private-drafts", "secret-plan.md"), []byte("# 秘密\n不该出现"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "bank-pin.md"), []byte("---\ntitle: 银行密码本\nprivacy: local_only\n---\n\nPIN 998877\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "erdai-plan.md"), []byte("---\ntitle: 阿栖工作计划\n---\n\n- [ ] 完成星图联动\n- [x] 建立隐私墙\n\n相关笔记 [[companion-log]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "companion-log.md"), []byte("# 陪伴记录\n今天一起完善了工作空间 [[erdai-plan]]。\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "reading.md"), []byte("---\ntitle: 设计观察\nsource_url: https://example.com\n---\n\n剪藏正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(root)

	// 1. Sensitive path & traversal rejection.
	if _, _, err := SafeResolveReadPath(root, "../outside.md"); err == nil {
		t.Fatal("expected traversal path error")
	}
	if _, _, err := SafeResolveReadPath(root, ".env.production"); err == nil {
		t.Fatal("expected .env file denial")
	}
	if _, _, err := SafeResolveReadPath(root, "private-drafts/secret-plan.md"); err == nil {
		t.Fatal("expected .erdaiignore exclusion")
	}

	// 2. AI Search & Read must block local_only note while UI allows it.
	aiHits, err := eng.Search("", "all", false, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range aiHits {
		if h.LocalOnly || strings.Contains(h.Path, "bank-pin") || strings.Contains(h.Path, "secret-plan") {
			t.Fatalf("sensitive or local_only note leaked to AI search: %+v", h)
		}
	}
	if _, err := eng.ReadNote("notes/bank-pin.md", false); err == nil {
		t.Fatal("expected ReadNote with allowLocalOnly=false to refuse local_only note")
	}
	detail, err := eng.ReadNote("notes/bank-pin.md", true)
	if err != nil || !detail.LocalOnly {
		t.Fatalf("expected UI ReadNote with allowLocalOnly=true to succeed, err=%v", err)
	}

	// 3. Overview organic facets & graph readiness (>=3 AI-safe notes).
	ov, err := eng.Overview("companion", true, true)
	if err != nil {
		t.Fatal(err)
	}
	if !ov.Facets.Graph || !ov.Facets.Goals || ov.OpenGoals != 1 || ov.DoneGoals != 1 {
		t.Fatalf("unexpected overview facets/goals: %+v", ov)
	}
	if ov.Facets.Assets {
		t.Fatal("assets facet must stay hidden in companion mode without .erdai-assets.json")
	}
	graph, err := eng.Graph(false, 100)
	if err != nil || len(graph.Edges) == 0 {
		t.Fatalf("expected resolved graph links, got edges=%d err=%v", len(graph.Edges), err)
	}

	// 4. Write sandbox confines writes strictly into notes/ or inbox/.
	saved, err := eng.SaveNote(SaveNoteInput{
		Title:    "每日灵感",
		Content:  "今晚把新点子落库。",
		Bucket:   "../../etc",
		FileName: "daily-idea",
	})
	if err != nil {
		t.Fatalf("SaveNote failed: %v", err)
	}
	if !strings.HasPrefix(saved.Path, "notes/") {
		t.Fatalf("expected unsafe bucket to fall back into notes/, got %q", saved.Path)
	}
}

func TestWorkbenchRejectsSymlinkAndAssetsJSONEgress(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	outsideSecret := filepath.Join(outside, "host-secret.md")
	if err := os.WriteFile(outsideSecret, []byte("# Host Secret\nTOP_SECRET_DATA\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "secrets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".erdai-assets.json"), []byte(`[{"host":"prod-db","ip":"10.0.0.9"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "config.json"), []byte(`{"token":"abc"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secrets", "prod.md"), []byte("# Prod\nnever expose\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "public.md"), []byte("# Public\n- [ ] public task\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Hardened frontmatter cases: UTF-8 BOM, trailing whitespace on ---, inline YAML comment, EOF --- without newline.
	bomNote := "\uFEFF---  \ntitle: BOM 私密\nprivacy: local_only # keep strictly local\n---"
	if err := os.WriteFile(filepath.Join(root, "notes", "bom-private.md"), []byte(bomNote), 0o600); err != nil {
		t.Fatal(err)
	}
	eofNote := "---\nprivacy: local_only # inline\n---\n\n- [ ] private goal\n"
	if err := os.WriteFile(filepath.Join(root, "notes", "local-goal.md"), []byte(eofNote), 0o600); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(root)

	// 1. .erdai-assets.json and non-.md files must be rejected on ReadNote (both AI and UI paths).
	if _, err := eng.ReadNote(".erdai-assets.json", false); err == nil {
		t.Fatal("expected ReadNote(.erdai-assets.json, false) to fail")
	}
	if _, err := eng.ReadNote(".erdai-assets.json", true); err == nil {
		t.Fatal("expected ReadNote(.erdai-assets.json, true) to fail")
	}
	if _, err := eng.ReadNote("notes/config.json", false); err == nil {
		t.Fatal("expected ReadNote on non-.md file to fail")
	}

	// 2. Sensitive parent directory segment must be rejected across all path segments.
	if _, err := eng.ReadNote("secrets/prod.md", false); err == nil {
		t.Fatal("expected ReadNote(secrets/prod.md) to fail")
	}

	// 3. Hardened frontmatter (BOM, trailing space, inline comment, EOF ---) blocks AI reads, search, overview counts, and AI append.
	if _, err := eng.ReadNote("notes/bom-private.md", false); err == nil {
		t.Fatal("expected BOM + EOF local_only note to be blocked for AI")
	}
	if detail, err := eng.ReadNote("notes/bom-private.md", true); err != nil || !detail.LocalOnly {
		t.Fatalf("expected UI ReadNote on BOM local_only note to succeed with LocalOnly=true, got detail=%+v err=%v", detail, err)
	}
	if _, err := eng.SaveNote(SaveNoteInput{
		Title:          "append attempt",
		Content:        "injected",
		Bucket:         "notes",
		FileName:       "local-goal.md",
		Append:         true,
		AllowLocalOnly: false,
	}); err == nil {
		t.Fatal("expected SaveNote(Append: true, AllowLocalOnly: false) on local_only note to fail")
	}
	ovAI, err := eng.Overview("geek", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if ovAI.TotalNotes != 1 || ovAI.OpenGoals != 1 || ovAI.Assets.Configured || len(ovAI.Assets.Items) != 0 {
		t.Fatalf("AI Overview leaked local_only counts or assets: %+v", ovAI)
	}
	ovUI, err := eng.Overview("geek", true, true)
	if err != nil {
		t.Fatal(err)
	}
	if ovUI.TotalNotes != 3 || ovUI.OpenGoals != 2 || !ovUI.Assets.Configured || len(ovUI.Assets.Items) != 1 {
		t.Fatalf("UI Overview missing expected notes/goals/assets: %+v", ovUI)
	}

	// 4. Symlink escaping workspace root and internal symlink to .erdai-assets.json must both be rejected.
	escapeLink := filepath.Join(root, "notes", "escape.md")
	if err := os.Symlink(outsideSecret, escapeLink); err == nil {
		if _, rErr := eng.ReadNote("notes/escape.md", true); rErr == nil {
			t.Fatal("expected ReadNote to reject symlink escaping workspace root")
		}
		if _, sErr := eng.SaveNote(SaveNoteInput{
			Title:          "overwrite escape",
			Content:        "pwned",
			Bucket:         "notes",
			FileName:       "escape.md",
			AllowLocalOnly: true,
		}); sErr == nil {
			t.Fatal("expected SaveNote to reject writing through escaping symlink")
		}
	}
	internalLink := filepath.Join(root, "notes", "assets-link.md")
	if err := os.Symlink(filepath.Join(root, ".erdai-assets.json"), internalLink); err == nil {
		if _, rErr := eng.ReadNote("notes/assets-link.md", false); rErr == nil {
			t.Fatal("expected ReadNote to reject internal symlink targeting .erdai-assets.json")
		}
	}
}
