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
	"testing"
	"time"
)

func TestBridgeServiceRequiresToken(t *testing.T) {
	if os.Getenv("NISOO_TEST_BRIDGE_START") == "1" {
		os.Args = []string{"bridge", "--listen=127.0.0.1:0", "--repos=."}
		if os.Getenv("NISOO_TEST_DOCTOR") == "1" {
			os.Args = append(os.Args, "--doctor")
		}
		main()
		return
	}
	for _, tc := range []struct{ name, token string }{{"missing", ""}, {"empty", ""}, {"spaces", "  \t"}, {"doctor", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBridgeServiceRequiresToken$")
			cmd.Env = []string{"NISOO_TEST_BRIDGE_START=1", "PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot")}
			if tc.name != "missing" {
				cmd.Env = append(cmd.Env, "BRIDGE_AUTH_TOKEN="+tc.token)
			}
			if tc.name == "doctor" {
				cmd.Env = append(cmd.Env, "NISOO_TEST_DOCTOR=1")
			}
			output, err := cmd.CombinedOutput()
			if tc.name == "doctor" {
				if err != nil || !bytes.Contains(output, []byte(`"runners"`)) {
					t.Fatalf("doctor failed: %v %s", err, output)
				}
			} else if err == nil || ctx.Err() != nil || !bytes.Contains(output, []byte("BRIDGE_AUTH_TOKEN")) || bytes.Contains(output, []byte("listening")) {
				t.Fatalf("expected refusal before bind: %v %s", err, output)
			}
		})
	}
}

func TestDeniedSubmitCreatesNoTasks(t *testing.T) {
	repo := initTempGitRepo(t)
	whitelist, err := NewRepoWhitelist([]string{repo})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewBridgeManager(whitelist, t.TempDir(), "", RunnerConfig{EnableMock: true}, nil, "")
	submit, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "dev_task_submit", "arguments": map[string]any{"runner": "mock", "repo": filepath.Base(repo), "goal": "test", "mode": "readonly"}}})
	for _, tc := range []struct{ token, header string }{{"", ""}, {" \t", "Bearer test"}, {"bridge-secret", ""}, {"bridge-secret", "Bearer wrong"}, {"bridge-secret", "Basic bridge-secret"}} {
		handler := (&MCPHTTPServer{Manager: mgr, AuthToken: tc.token}).Handler()
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(submit))
		req.Header.Set("Authorization", tc.header)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || len(mgr.ListTasks()) != 0 {
			t.Fatalf("denied submit: status=%d jobs=%d", rec.Code, len(mgr.ListTasks()))
		}
	}
}

func TestRejectedPlanCannotExecuteOrBeReapproved(t *testing.T) {
	repo := initTempGitRepo(t)
	whitelist, err := NewRepoWhitelist([]string{repo})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewBridgeManager(whitelist, t.TempDir(), "", RunnerConfig{EnableMock: true}, nil, "")
	job, err := mgr.SubmitTask(t.Context(), "mock", filepath.Base(repo), "test", "edit")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for job.Status != JobAwaitingApproval && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
		job, err = mgr.GetTask(job.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	if job.Status != JobAwaitingApproval {
		t.Fatalf("expected plan, got %s", job.Status)
	}
	assertClean := func(path string) {
		t.Helper()
		out, err := exec.Command("git", "-C", path, "status", "--porcelain").CombinedOutput()
		if err != nil || len(out) != 0 {
			t.Fatalf("expected clean checkout: %v %s", err, out)
		}
	}
	assertClean(job.WorkDir)
	result, err := mgr.ApproveTask(job.ID, false, "rejected")
	if err != nil || result.Status != JobCancelled {
		t.Fatalf("expected cancellation: %v", err)
	}
	if _, err := mgr.ApproveTask(job.ID, true, "late approval"); err == nil {
		t.Fatal("rejected plan was reactivated")
	}
	if _, err := os.Stat(job.WorkDir); !os.IsNotExist(err) {
		t.Fatal("rejected worktree was not removed")
	}
	assertClean(repo)
}
