package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "erdai-bridge-repo-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil {
				_ = os.Chmod(path, 0o777)
			}
			return nil
		})
		_ = os.RemoveAll(dir)
	})
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "bridge-test@example.com")
	runGit("config", "user.name", "Bridge Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Test Repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init")
	return dir
}

func TestResolveRunnerStrictExplicitNoFallback(t *testing.T) {
	t.Parallel()
	cfg := RunnerConfig{EnableMock: true, CodexBin: filepath.Join(t.TempDir(), "missing-codex")}

	// Missing requested runner MUST fail with runner_unavailable, never fall back to mock.
	_, err := ResolveRunner("codex", "mock", cfg)
	if err == nil {
		t.Fatal("expected error when requested runner codex is unavailable")
	}
	var rErr *RunnerError
	if !asRunnerErr(err, &rErr) || rErr.Code != "runner_unavailable" {
		t.Fatalf("expected runner_unavailable, got %v", err)
	}

	// Missing runner & empty defaultRunner must return runner_required.
	_, errReq := ResolveRunner("", "", cfg)
	if !asRunnerErr(errReq, &rErr) || rErr.Code != "runner_required" {
		t.Fatalf("expected runner_required, got %v", errReq)
	}

	// Alias resolution works for explicit mock / agy.
	st, errOK := ResolveRunner("mock", "", cfg)
	if errOK != nil || st.ID != RunnerMock {
		t.Fatalf("expected mock resolved, got %+v err=%v", st, errOK)
	}
}

func TestBridgeMCPServerWorktreePlanFirstAndCallback(t *testing.T) {
	repoDir := initTempGitRepo(t)
	wtRoot, err := os.MkdirTemp("", "erdai-bridge-wt-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(wtRoot, func(path string, d fs.DirEntry, err error) error {
			if err == nil {
				_ = os.Chmod(path, 0o777)
			}
			return nil
		})
		_ = os.RemoveAll(wtRoot)
	})

	var mu sync.Mutex
	var events []map[string]any
	cbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if json.NewDecoder(r.Body).Decode(&payload) == nil {
			mu.Lock()
			events = append(events, payload)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer cbSrv.Close()

	whitelist, err := NewRepoWhitelist([]string{repoDir})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewBridgeManager(whitelist, wtRoot, "", RunnerConfig{EnableMock: true}, NewEventCallback(cbSrv.URL, "cb-tok"), "")
	mcp := &MCPHTTPServer{Manager: mgr, AuthToken: "bridge-secret"}
	srv := httptest.NewServer(mcp.Handler())
	defer srv.Close()

	rpcCall := func(id int, method string, params any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer bridge-secret")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var decoded map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
			t.Fatal(err)
		}
		return decoded
	}

	// Unauthorized blocked
	rawUnauth, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	respUnauth, err := http.Post(srv.URL+"/mcp", "application/json", bytes.NewReader(rawUnauth))
	if err != nil || respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthorized, got %v %v", respUnauth, err)
	}
	_ = respUnauth.Body.Close()

	// Initialize & listTools
	initResp := rpcCall(1, "initialize", map[string]any{"protocolVersion": mcpProtocolVersion})
	resObj, _ := initResp["result"].(map[string]any)
	if resObj["protocolVersion"] != mcpProtocolVersion {
		t.Fatalf("unexpected initialize: %+v", initResp)
	}
	toolsResp := rpcCall(2, "tools/list", map[string]any{})
	toolsArr := toolsResp["result"].(map[string]any)["tools"].([]any)
	if len(toolsArr) != 8 {
		t.Fatalf("expected 8 bridge tools, got %d", len(toolsArr))
	}

	// Whitelist path traversal denied
	badRepoResp := rpcCall(3, "tools/call", map[string]any{
		"name": "dev_task_submit",
		"arguments": map[string]any{
			"runner": "mock", "repo": "../outside", "goal": "test", "mode": "readonly",
		},
	})
	if !badRepoResp["result"].(map[string]any)["isError"].(bool) {
		t.Fatalf("expected path traversal blocked, got %+v", badRepoResp)
	}

	// Submit edit job via explicit mock runner -> enters awaiting_approval
	subResp := rpcCall(4, "tools/call", map[string]any{
		"name": "dev_task_submit",
		"arguments": map[string]any{
			"runner": "mock", "repo": filepath.Base(repoDir), "goal": "新增任务笔记", "mode": "edit",
		},
	})
	subText := subResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var subPayload struct {
		OK  bool   `json:"ok"`
		Job DevJob `json:"job"`
	}
	if err := json.Unmarshal([]byte(subText), &subPayload); err != nil || !subPayload.OK || subPayload.Job.ID == "" {
		t.Fatalf("submit failed: %s", subText)
	}
	jobID := subPayload.Job.ID

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, err := mgr.GetTask(jobID)
		if err == nil && j.Status == JobAwaitingApproval {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	j, _ := mgr.GetTask(jobID)
	if j.Status != JobAwaitingApproval {
		t.Fatalf("expected awaiting_approval, got %s", j.Status)
	}

	// Approve -> executes in isolated worktree while main repo stays clean
	appResp := rpcCall(5, "tools/call", map[string]any{
		"name":      "dev_task_approve",
		"arguments": map[string]any{"job_id": jobID, "allow": true, "note": "批准执行"},
	})
	if appResp["result"].(map[string]any)["isError"].(bool) {
		t.Fatalf("approve failed: %+v", appResp)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, _ = mgr.GetTask(jobID)
		if j.Status == JobCompleted {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if j.Status != JobCompleted || len(j.ChangedFiles) == 0 {
		t.Fatalf("expected completed with changed files, got %+v", j)
	}

	// Main repository must remain untouched (no BRIDGE_TASK_NOTE.md in repoDir)
	if _, err := os.Stat(filepath.Join(repoDir, "BRIDGE_TASK_NOTE.md")); !os.IsNotExist(err) {
		t.Fatal("main repository was mutated outside isolated worktree")
	}

	// IDE context diff_summary check
	ideResp := rpcCall(6, "tools/call", map[string]any{
		"name":      "dev_ide_context",
		"arguments": map[string]any{"action": "diff_summary", "job_id": jobID},
	})
	ideText := ideResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(ideText, "BRIDGE_TASK_NOTE.md") {
		t.Fatalf("expected BRIDGE_TASK_NOTE.md in diff_summary, got %s", ideText)
	}

	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	evCount := len(events)
	mu.Unlock()
	if evCount < 2 {
		t.Fatalf("expected >= 2 callback notifications (plan + completion), got %d", evCount)
	}
}

func TestPipelineExplicitRunnerAndRecipes(t *testing.T) {
	repoDir := initTempGitRepo(t)
	wtRoot, err := os.MkdirTemp("", "erdai-pipeline-wt-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(wtRoot, func(path string, d fs.DirEntry, err error) error {
			if err == nil {
				_ = os.Chmod(path, 0o777)
			}
			return nil
		})
		_ = os.RemoveAll(wtRoot)
	})

	var mu sync.Mutex
	var events []map[string]any
	cbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if json.NewDecoder(r.Body).Decode(&payload) == nil {
			mu.Lock()
			events = append(events, payload)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer cbSrv.Close()

	whitelist, err := NewRepoWhitelist([]string{repoDir})
	if err != nil {
		t.Fatal(err)
	}
	cfg := RunnerConfig{EnableMock: true, CodexBin: filepath.Join(t.TempDir(), "missing-codex")}
	mgr := NewBridgeManager(whitelist, wtRoot, "mock", cfg, NewEventCallback(cbSrv.URL, "cb-tok"), "")

	// 1. Missing runner in step 2 -> must fail with runner_required (never borrow DefaultRunner).
	_, reqErr := mgr.SubmitPipeline(PipelineRequest{
		Steps: []PipelineStep{
			{Runner: "mock", Goal: "step 1", Mode: "readonly"},
			{Runner: "", Goal: "step 2", Mode: "readonly"},
		},
	})
	var rErr *RunnerError
	if !asRunnerErr(reqErr, &rErr) || rErr.Code != "runner_required" {
		t.Fatalf("expected runner_required when pipeline step omits runner, got %v", reqErr)
	}

	// 2. Unavailable runner in step 2 (codex not installed) -> must return runner_unavailable.
	_, unavailErr := mgr.SubmitPipeline(PipelineRequest{
		Steps: []PipelineStep{
			{Runner: "mock", Goal: "step 1", Mode: "edit"},
			{Runner: "codex", Goal: "step 2", Mode: "readonly"},
		},
	})
	if !asRunnerErr(unavailErr, &rErr) || rErr.Code != "runner_unavailable" {
		t.Fatalf("expected runner_unavailable for unconfigured codex, got %v", unavailErr)
	}

	// 3. Explicit multi-step mock pipeline succeeds in shared isolated worktree & emits structured job_completed.
	job, err := mgr.SubmitPipeline(PipelineRequest{
		Steps: []PipelineStep{
			{Runner: "mock", Goal: "写一个文件", Mode: "edit"},
			{Runner: "mock", Goal: "复查刚才的修改", Mode: "readonly"},
		},
	})
	if err != nil || job.Mode != "pipeline" {
		t.Fatalf("SubmitPipeline failed: %v %+v", err, job)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur, gErr := mgr.GetTask(job.ID)
		if gErr == nil && cur.Status == JobCompleted {
			job = cur
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if job.Status != JobCompleted || !strings.Contains(job.Summary, "Step 1") || !strings.Contains(job.Summary, "Step 2") {
		t.Fatalf("expected completed 2-step summary, got %+v", job)
	}

	if len(ListBridgeRecipes()) < 3 {
		t.Fatalf("expected built-in bridge recipes")
	}

	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(events) == 0 || events[len(events)-1]["type"] != "job_completed" {
		t.Fatalf("expected structured job_completed callback event, got %+v", events)
	}
}

func TestBridgeCancelCleansWorktreeAndShutdown(t *testing.T) {
	repoDir := initTempGitRepo(t)
	wtRoot, err := os.MkdirTemp("", "erdai-cancel-wt-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(wtRoot, func(path string, d fs.DirEntry, err error) error {
			if err == nil {
				_ = os.Chmod(path, 0o777)
			}
			return nil
		})
		_ = os.RemoveAll(wtRoot)
	})

	whitelist, err := NewRepoWhitelist([]string{repoDir})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewBridgeManager(whitelist, wtRoot, "", RunnerConfig{EnableMock: true}, nil, "")
	defer mgr.Shutdown()

	job, err := mgr.SubmitTask(context.Background(), "mock", filepath.Base(repoDir), "测试取消清理工作树", "edit")
	if err != nil {
		t.Fatalf("SubmitTask failed: %v", err)
	}
	wtDir := job.WorkDir

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur, gErr := mgr.GetTask(job.ID)
		if gErr == nil && cur.Status == JobAwaitingApproval {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancelled, err := mgr.CancelTask(job.ID)
	if err != nil || cancelled.Status != JobCancelled {
		t.Fatalf("expected cancelled job, got %+v err=%v", cancelled, err)
	}

	// Wait for background worktree cleanup goroutine to finish.
	mgr.Shutdown()
	if _, statErr := os.Stat(wtDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected worktree %q removed after CancelTask, statErr=%v", wtDir, statErr)
	}
	after, _ := mgr.GetTask(job.ID)
	if after.Status != JobCancelled {
		t.Fatalf("cancelled job must stay cancelled, got %s", after.Status)
	}
}

func TestEventCallbackRetriesOn503AndDrainsBody(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("temporary overload"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	cb := NewEventCallback(srv.URL, "tok")
	cb.BaseBackoff = 10 * time.Millisecond
	cb.Notify(context.Background(), "test_event", "title", "msg")
	cb.Close()

	if got := attempts.Load(); got != 3 {
		t.Fatalf("expected 3 attempts (2 retries on 503), got %d", got)
	}
}

func TestMergeBridgeFileConfigListenAndRepoTraversal(t *testing.T) {
	t.Parallel()
	base := BridgeFileConfig{Listen: "127.0.0.1:6390"}
	file := BridgeFileConfig{Listen: "127.0.0.1:7777", Token: "secret"}

	mergedDefault := mergeBridgeFileConfig(base, file, false)
	if mergedDefault.Listen != "127.0.0.1:7777" || mergedDefault.Token != "secret" {
		t.Fatalf("expected fileCfg.Listen applied when flag not explicit, got %+v", mergedDefault)
	}
	mergedExplicit := mergeBridgeFileConfig(BridgeFileConfig{Listen: "127.0.0.1:9999"}, file, true)
	if mergedExplicit.Listen != "127.0.0.1:9999" {
		t.Fatalf("expected explicit listen preserved, got %+v", mergedExplicit)
	}

	tmp := t.TempDir()
	dottedRepo := filepath.Join(tmp, "repo..v2")
	if err := os.MkdirAll(dottedRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	wl, err := NewRepoWhitelist([]string{dottedRepo})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wl.Resolve("repo..v2"); err != nil {
		t.Fatalf("expected benign repo..v2 allowed, got %v", err)
	}
	if _, err := wl.Resolve("../repo..v2"); err == nil {
		t.Fatalf("expected parent traversal rejected")
	}
}

func TestBridgeJobsPersistAcrossRestart(t *testing.T) {
	t.Parallel()
	wtRoot := t.TempDir()
	wl, err := NewRepoWhitelist([]string{wtRoot})
	if err != nil {
		t.Fatal(err)
	}
	mgr1 := NewBridgeManager(wl, wtRoot, "", RunnerConfig{EnableMock: true}, nil, "")
	mgr1.mu.Lock()
	mgr1.jobs["job-done"] = &DevJob{
		ID:        "job-done",
		Runner:    RunnerMock,
		RepoRoot:  wtRoot,
		WorkDir:   wtRoot,
		Mode:      "plan",
		Goal:      "completed task",
		Status:    JobCompleted,
		Summary:   "ok",
		CreatedAt: "2027-01-01T00:00:00Z",
		UpdatedAt: "2027-01-01T00:00:01Z",
	}
	mgr1.jobs["job-inflight"] = &DevJob{
		ID:        "job-inflight",
		Runner:    RunnerMock,
		RepoRoot:  wtRoot,
		WorkDir:   wtRoot,
		Mode:      "edit",
		Goal:      "interrupted task",
		Status:    JobRunning,
		CreatedAt: "2027-01-01T00:00:02Z",
		UpdatedAt: "2027-01-01T00:00:02Z",
	}
	mgr1.persistJobsLocked()
	mgr1.mu.Unlock()

	mgr2 := NewBridgeManager(wl, wtRoot, "", RunnerConfig{EnableMock: true}, nil, "")
	doneJob, err := mgr2.GetTask("job-done")
	if err != nil || doneJob.Status != JobCompleted || doneJob.Summary != "ok" {
		t.Fatalf("expected persisted completed job, got err=%v job=%+v", err, doneJob)
	}
	interruptedJob, err := mgr2.GetTask("job-inflight")
	if err != nil || interruptedJob.Status != JobFailed || !strings.Contains(interruptedJob.ErrorText, "restarted") {
		t.Fatalf("expected in-flight job marked failed after restart, got err=%v job=%+v", err, interruptedJob)
	}
}
