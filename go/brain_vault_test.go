package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrainVaultReflectMeditateRuminateAndSchedule(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	tmpVault := filepath.Join(t.TempDir(), "brain")
	t.Setenv("NISOO_BRAIN_VAULT_DIR", tmpVault)

	ctx := context.Background()

	// 1. Initial status seeds starter principles, builds bare wikilink index.md, and writes .nisoo/status.json
	stRec := doBrainReq(t, rt, http.MethodGet, brainVaultStatusPath, nil)
	if stRec.Code != http.StatusOK {
		t.Fatalf("status failed: %d %s", stRec.Code, stRec.Body.String())
	}
	var stEnv struct {
		Data brainVaultStatus `json:"data"`
	}
	if err := json.Unmarshal(stRec.Body.Bytes(), &stEnv); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if stEnv.Data.NoteCount < 6 {
		t.Fatalf("expected >= 6 starter principles, got %d", stEnv.Data.NoteCount)
	}
	if !strings.Contains(stEnv.Data.IndexMarkdown, "- [[principles/encode-lessons-in-structure]]") {
		t.Fatalf("index.md missing bare wikilink: %s", stEnv.Data.IndexMarkdown)
	}
	if _, err := os.Stat(stEnv.Data.StatusFilePath); err != nil {
		t.Fatalf("expected .nisoo/status.json to exist: %v", err)
	}

	// 2. Reflect writes a note, flags structural escalation when lint/test mentioned, and updates index.md
	refRec := doBrainReq(t, rt, http.MethodPost, brainVaultReflectPath, map[string]any{
		"title":         "禁止新增旧版 Wails 依赖",
		"category":      "codebase",
		"content":       "每次改动必须通过 golangci-lint 与自动化单测护栏，不留死代码。",
		"persistMemory": false,
	})
	if refRec.Code != http.StatusOK {
		t.Fatalf("reflect failed: %d %s", refRec.Code, refRec.Body.String())
	}
	var refEnv struct {
		Data brainReflectResult `json:"data"`
	}
	if err := json.Unmarshal(refRec.Body.Bytes(), &refEnv); err != nil {
		t.Fatalf("decode reflect: %v", err)
	}
	if !refEnv.Data.StructuralCandidate {
		t.Fatalf("expected structural escalation hint for lint/test lesson")
	}
	if !strings.HasPrefix(refEnv.Data.RelPath, "codebase/") {
		t.Fatalf("unexpected relPath: %s", refEnv.Data.RelPath)
	}

	// 3. CLI prompt block injects bare brain index cleanly
	promptBlock := rt.buildBrainIndexPromptBlock(ctx)
	if !strings.Contains(promptBlock, "共享大脑索引") || !strings.Contains(promptBlock, refEnv.Data.Wikilink) {
		t.Fatalf("CLI prompt block missing newly reflected wikilink: %s", promptBlock)
	}

	// 4. Meditate detects & prunes exact duplicate and empty stub
	_ = os.WriteFile(filepath.Join(tmpVault, "preferences", "empty-stub.md"), []byte("# stub"), 0o600)
	_ = os.WriteFile(filepath.Join(tmpVault, "codebase", "dup-copy.md"), []byte("# 重复测试\n\n重复内容测试至少二十个字用来检验冥想自动去重能力。"), 0o600)
	_ = os.WriteFile(filepath.Join(tmpVault, "codebase", "dup-copy-2.md"), []byte("# 重复测试\n\n重复内容测试至少二十个字用来检验冥想自动去重能力。"), 0o600)

	medRec := doBrainReq(t, rt, http.MethodPost, brainVaultMeditatePath, map[string]any{"dryRun": false})
	if medRec.Code != http.StatusOK {
		t.Fatalf("meditate failed: %d %s", medRec.Code, medRec.Body.String())
	}
	var medEnv struct {
		Data brainMeditateReport `json:"data"`
	}
	if err := json.Unmarshal(medRec.Body.Bytes(), &medEnv); err != nil {
		t.Fatalf("decode meditate: %v", err)
	}
	if medEnv.Data.PrunedNotes < 2 {
		t.Fatalf("expected >= 2 pruned notes (stub + duplicate), got %d (findings=%+v)", medEnv.Data.PrunedNotes, medEnv.Data.Findings)
	}

	// 5. Ruminate mines repeated user corrections from Nisoo companion_messages
	rumSess, err := rt.configStore.createCompanionSession("default", "反刍测试会话", "", true, false)
	if err != nil {
		t.Fatalf("create ruminate session: %v", err)
	}
	if _, err := rt.configStore.appendCompanionMessage(rumSess.ID, "user", "以后都统一用中文简洁回复，不要再堆砌长篇废话。", "", nil, nil, nil, ""); err != nil {
		t.Fatalf("seed msg 1: %v", err)
	}
	if _, err := rt.configStore.appendCompanionMessage(rumSess.ID, "user", "以后都统一用中文简洁回复，不要再堆砌长篇废话。", "", nil, nil, nil, ""); err != nil {
		t.Fatalf("seed msg 2: %v", err)
	}
	rumRec := doBrainReq(t, rt, http.MethodPost, brainVaultRuminatePath, map[string]any{
		"days":             7,
		"includeLocalCLIs": false,
		"writeReport":      true,
	})
	if rumRec.Code != http.StatusOK {
		t.Fatalf("ruminate failed: %d %s", rumRec.Code, rumRec.Body.String())
	}
	var rumEnv struct {
		Data brainRuminateReport `json:"data"`
	}
	if err := json.Unmarshal(rumRec.Body.Bytes(), &rumEnv); err != nil {
		t.Fatalf("decode ruminate: %v", err)
	}
	if len(rumEnv.Data.Candidates) == 0 || rumEnv.Data.Candidates[0].Occurrences < 2 {
		t.Fatalf("expected repeated correction candidate, got %+v", rumEnv.Data.Candidates)
	}
	if rumEnv.Data.ReportRelPath == "" {
		t.Fatalf("expected rumination report file written")
	}

	// 6. SKILL.md schedule: frontmatter parsing
	sk := parseSkillMarkdown("weekly-ruminate", "---\nname: 每周反刍\nschedule: \"0 9 * * 1\"\ntriggers: [反刍]\n---\n执行每周反刍扫描。", "2026-12-30T00:00:00Z")
	if sk.Schedule != "0 9 * * 1" {
		t.Fatalf("expected SKILL.md schedule parsed, got %q", sk.Schedule)
	}

	// Sanity check unauthorized request is rejected
	unauth := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, brainVaultStatusPath, bytes.NewReader(nil))
	rt.handleNativeManagement(unauth, req, brainVaultStatusPath)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin token, got %d", unauth.Code)
	}
}
