package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found in PATH")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	run("init")
	run("config", "user.email", "test@nisoo.local")
	run("config", "user.name", "Nisoo Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	run("add", "README.md")
	run("commit", "-m", "init")
	return dir
}

func TestWorkspaceWorktreeLifecycleAndSafetyGates(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := context.Background()
	repoDir := initTempGitRepo(t)

	// Bind temp repo as workspace project root_path.
	if _, err := rt.configStore.db.ExecContext(ctx,
		`UPDATE workspace_projects SET root_path=? WHERE id='default'`, repoDir); err != nil {
		t.Fatalf("set project root_path: %v", err)
	}

	adminRun := runRecord{ID: "run-wt", IsAdmin: true, PersonaID: "aqi"}

	// 1. Without grant -> blocked.
	if _, err := rt.executeWorkspaceWorktreeTool(ctx, adminRun, map[string]any{
		"projectId": "default", "clientId": "codex", "action": "create", "name": "wt-1",
	}); err == nil || !strings.Contains(err.Error(), "project_write_grant_required") {
		t.Fatalf("expected project_write_grant_required without grant, got %v", err)
	}

	// 2. Grant readonly -> list allowed, create blocked.
	grantReadonly, _ := json.Marshal(map[string]any{
		"clientId": "codex", "clientName": "Codex", "accessMode": "readonly",
	})
	reqRO := httptest.NewRequest(http.MethodPost, workspaceProjectsPath+"/default/grants", bytes.NewReader(grantReadonly))
	reqRO.Header.Set(adminTokenHeader, rt.adminToken)
	wRO := httptest.NewRecorder()
	rt.handleNativeManagement(wRO, reqRO, reqRO.URL.Path)
	if wRO.Code != http.StatusOK {
		t.Fatalf("grant readonly failed: %d %s", wRO.Code, wRO.Body.String())
	}
	if _, err := rt.executeWorkspaceWorktreeTool(ctx, adminRun, map[string]any{
		"projectId": "default", "clientId": "codex", "action": "list",
	}); err != nil {
		t.Fatalf("expected list allowed with readonly grant, got %v", err)
	}
	if _, err := rt.executeWorkspaceWorktreeTool(ctx, adminRun, map[string]any{
		"projectId": "default", "clientId": "codex", "action": "create", "name": "wt-1",
	}); err == nil {
		t.Fatal("expected create rejected with readonly grant")
	}

	// 3. Upgrade to candidate_write -> path traversal still rejected.
	grantWrite, _ := json.Marshal(map[string]any{
		"clientId": "codex", "clientName": "Codex", "accessMode": "candidate_write",
	})
	reqW := httptest.NewRequest(http.MethodPost, workspaceProjectsPath+"/default/grants", bytes.NewReader(grantWrite))
	reqW.Header.Set(adminTokenHeader, rt.adminToken)
	wW := httptest.NewRecorder()
	rt.handleNativeManagement(wW, reqW, reqW.URL.Path)
	if wW.Code != http.StatusOK {
		t.Fatalf("grant candidate_write failed: %d %s", wW.Code, wW.Body.String())
	}
	if _, err := rt.executeWorkspaceWorktreeTool(ctx, adminRun, map[string]any{
		"projectId": "default", "clientId": "codex", "action": "create", "name": "../escape",
	}); err == nil {
		t.Fatal("expected path traversal worktree name rejected")
	}

	// 4. Create managed worktree, dirty it -> remove blocked; clean it -> remove succeeds.
	resCreate, err := rt.executeWorkspaceWorktreeTool(ctx, adminRun, map[string]any{
		"projectId": "default", "clientId": "codex", "action": "create", "name": "feat-swarm",
	})
	if err != nil || !strings.Contains(resCreate.Content, `"ok":true`) {
		t.Fatalf("create worktree failed: %v (%s)", err, resCreate.Content)
	}
	wtPath := filepath.Join(repoDir, managedWorktreeDirName, "feat-swarm")
	dirtyFile := filepath.Join(wtPath, "uncommitted.txt")
	if err := os.WriteFile(dirtyFile, []byte("wip"), 0o644); err != nil {
		t.Fatalf("write dirty file: %v", err)
	}
	if _, err := rt.executeWorkspaceWorktreeTool(ctx, adminRun, map[string]any{
		"projectId": "default", "clientId": "codex", "action": "remove", "name": "feat-swarm",
	}); err == nil || !strings.Contains(err.Error(), "dirty_worktree_blocked") {
		t.Fatalf("expected dirty_worktree_blocked, got %v", err)
	}
	if err := os.Remove(dirtyFile); err != nil {
		t.Fatalf("clean dirty file: %v", err)
	}
	resRemove, err := rt.executeWorkspaceWorktreeTool(ctx, adminRun, map[string]any{
		"projectId": "default", "clientId": "codex", "action": "remove", "name": "feat-swarm",
	})
	if err != nil || !strings.Contains(resRemove.Content, `"ok":true`) {
		t.Fatalf("clean remove worktree failed: %v (%s)", err, resRemove.Content)
	}
}
