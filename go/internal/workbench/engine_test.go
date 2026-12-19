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
	ov, err := eng.Overview("companion", true)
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
		Title:   "每日灵感",
		Content: "今晚把新点子落库。",
		Bucket:  "../../etc",
		FileName: "daily-idea",
	})
	if err != nil {
		t.Fatalf("SaveNote failed: %v", err)
	}
	if !strings.HasPrefix(saved.Path, "notes/") {
		t.Fatalf("expected unsafe bucket to fall back into notes/, got %q", saved.Path)
	}
}
