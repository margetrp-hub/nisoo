package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAdminPrivateOnlyMCPEnforcement(t *testing.T) {
	t.Parallel()
	server := runtimeMCPServer{
		ID: "dev-bridge", Name: "ErDai Dev Bridge", ToolPrefix: "dev_",
		AllowedTools: []string{"dev_task_submit"}, ApprovalMode: "admin_private_only",
	}
	if approved, allowed := mcpServerPermittedInConversation(server, true, "group", "用 dev_task_submit"); approved || allowed {
		t.Fatal("admin_private_only must never be exposed in group conversations even for admin")
	}
	if approved, allowed := mcpServerPermittedInConversation(server, false, "private", "用 dev_task_submit"); approved || allowed {
		t.Fatal("admin_private_only must never be exposed to non-admin members")
	}
	if approved, allowed := mcpServerPermittedInConversation(server, true, "private", "用 dev_task_submit"); !approved || !allowed {
		t.Fatal("expected admin_private_only permitted for admin in private chat")
	}

	cfg := nativeMCPServerConfig{
		ID: "dev-bridge", Enabled: true, Transport: "http",
		ApprovalMode: "admin_private_only", AllowedAuthorities: []string{"admin"},
		AllowedTools: []string{"dev_task_submit"},
	}
	if err := authorizeNativeMCPInConversation(cfg, "admin", "group", true, "dev_task_submit"); err == nil {
		t.Fatal("expected group conversation blocked by authorizeNativeMCPInConversation")
	}
	if err := authorizeNativeMCPInConversation(cfg, "member", "private", true, "dev_task_submit"); err == nil {
		t.Fatal("expected member blocked by authorizeNativeMCPInConversation")
	}
	if err := authorizeNativeMCPInConversation(cfg, "admin", "private", true, "dev_task_submit"); err != nil {
		t.Fatalf("expected admin private authorized, got %v", err)
	}
}

func TestErDaiToDevBridgeEndToEndWithRealProcess(t *testing.T) {
	// Ensure bridge binary can be built and connected end-to-end by ErDai's real nativeMCPClient.
	bridgeDir := filepath.Join("..", "bridge")
	if _, err := os.Stat(filepath.Join(bridgeDir, "go.mod")); err != nil {
		t.Skipf("skipping bridge E2E in isolated module build (missing %s): %v", bridgeDir, err)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("skipping bridge E2E without git binary: %v", err)
	}
	bridgeExe := filepath.Join(t.TempDir(), "erdai-dev-bridge.exe")
	buildCmd := exec.Command("go", "build", "-o", bridgeExe, ".")
	buildCmd.Dir = bridgeDir
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build bridge failed: %v\n%s", err, string(out))
	}

	// Create temp git repo
	repoDir, err := os.MkdirTemp("", "erdai-e2e-repo-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(repoDir, func(path string, _ fs.DirEntry, err error) error {
			if err == nil {
				_ = os.Chmod(path, 0o777)
			}
			return nil
		})
		_ = os.RemoveAll(repoDir)
	})
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		if out, gErr := cmd.CombinedOutput(); gErr != nil {
			t.Fatalf("git %v: %v (%s)", args, gErr, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "e2e@example.com")
	runGit("config", "user.name", "E2E")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# E2E\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	wtRoot, err := os.MkdirTemp("", "erdai-e2e-wt-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(wtRoot, func(path string, _ fs.DirEntry, err error) error {
			if err == nil {
				_ = os.Chmod(path, 0o777)
			}
			return nil
		})
		_ = os.RemoveAll(wtRoot)
	})

	// Spin up ErDai runtime + companion events endpoint to receive Bridge callbacks
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	erdaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !rt.handleNativeManagement(w, r, r.URL.Path) {
			http.NotFound(w, r)
		}
	}))
	defer erdaiSrv.Close()

	// Pick free port on 127.0.0.1 for bridge
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	bridgeAddr := ln.Addr().String()
	_ = ln.Close()

	t.Setenv("ERDAI_DEV_BRIDGE_TOKEN", "e2e-bridge-token")
	t.Setenv("ERDAI_MCP_ALLOWED_HOSTS", "127.0.0.1")

	ctx, cancelBridge := context.WithCancel(context.Background())
	defer cancelBridge()
	proc := exec.CommandContext(ctx, bridgeExe,
		"--listen", bridgeAddr,
		"--token", "e2e-bridge-token",
		"--repos", repoDir,
		"--worktree-root", wtRoot,
		"--enable-mock",
		"--codex-bin", filepath.Join(t.TempDir(), "missing-codex"), // Never detect or run an installed CLI in this negative test.
		"--callback-url", erdaiSrv.URL+"/api/v1/companion/events/publish",
		"--callback-token", managementAdminToken,
	)
	if err := proc.Start(); err != nil {
		t.Fatalf("start bridge process: %v", err)
	}
	defer func() {
		cancelBridge()
		_ = proc.Wait()
	}()

	// Wait for /healthz
	healthURL := "http://" + bridgeAddr + "/healthz"
	ready := false
	for i := 0; i < 40; i++ {
		resp, gErr := http.Get(healthURL)
		if gErr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("bridge did not become healthy in time")
	}

	// Register bridge MCP server in ErDai configStore with admin_private_only
	allTools := []string{"dev_runners_list", "dev_task_submit", "dev_task_status", "dev_task_approve", "dev_task_cancel", "dev_ide_context", "dev_recipes_list", "dev_pipeline_submit"}
	cfgJSON, _ := json.Marshal(map[string]any{
		"secretRef":          "ERDAI_DEV_BRIDGE_TOKEN",
		"allowedTools":       allTools,
		"allowedAuthorities": []string{"admin"},
		"approvalMode":       "admin_private_only",
		"timeoutSeconds":     15,
	})
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO mcp_servers (id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json, created_at, updated_at)
		VALUES ('erdai-dev-bridge', 'ErDai Dev Bridge', 'http', ?, '', '[]', 'dev_', 1, ?, ?, ?)
	`, "http://"+bridgeAddr+"/mcp", string(cfgJSON), now, now); err != nil {
		t.Fatal(err)
	}

	policy := runtimeToolPolicy{
		Authority: "admin",
		MCPServers: []runtimeMCPServer{{
			ID: "erdai-dev-bridge", Name: "ErDai Dev Bridge", Transport: "http",
			ToolPrefix: "dev_", AllowedTools: allTools, ApprovalMode: "admin_private_only", TimeoutSeconds: 15,
		}},
	}

	// 1. Group chat must expose 0 dev tools even for admin
	defsGroup, _ := rt.discoverCoreMCPToolsWithKind(context.Background(), policy, true, "group", "让 mock 改一下代码")
	if len(defsGroup) != 0 {
		t.Fatalf("expected 0 tools in group chat, got %d", len(defsGroup))
	}

	// 2. Owner private chat discovers all 8 dev_* tools without duplicate prefix
	defsPriv, routesPriv := rt.discoverCoreMCPToolsWithKind(context.Background(), policy, true, "private", "让 mock 改一下代码")
	if len(defsPriv) != 8 {
		t.Fatalf("expected 8 dev_* tools in private chat, got %d (%+v)", len(defsPriv), defsPriv)
	}
	if _, ok := routesPriv["dev_task_submit"]; !ok {
		t.Fatalf("expected route dev_task_submit, got keys %+v", routesPriv)
	}

	// 3. Requesting unavailable codex runner fails explicitly without fallback
	unavailRes := rt.callCoreMCP(context.Background(), routesPriv["dev_task_submit"], `{"runner":"codex","goal":"check","mode":"readonly"}`)
	if !strings.Contains(unavailRes.Content, "runner_unavailable") {
		t.Fatalf("expected runner_unavailable when codex is missing, got %s", unavailRes.Content)
	}

	// 4. Explicit mock edit job goes through Plan-First -> callback -> Approve -> Completed -> isolated worktree diff
	subRes := rt.callCoreMCP(context.Background(), routesPriv["dev_task_submit"], `{"runner":"mock","goal":"生成联调记录","mode":"edit"}`)
	var outer struct {
		OK     bool `json:"ok"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(subRes.Content), &outer); err != nil || !outer.OK || len(outer.Result.Content) == 0 {
		t.Fatalf("decode submit result failed: %s", subRes.Content)
	}
	var submitPayload struct {
		OK  bool `json:"ok"`
		Job struct {
			ID string `json:"jobId"`
		} `json:"job"`
	}
	if err := json.Unmarshal([]byte(outer.Result.Content[0].Text), &submitPayload); err != nil || !submitPayload.OK {
		t.Fatalf("decode submit payload failed: %s", outer.Result.Content[0].Text)
	}
	jobID := submitPayload.Job.ID

	// Wait until awaiting_approval
	awaiting := false
	for i := 0; i < 40; i++ {
		stRes := rt.callCoreMCP(context.Background(), routesPriv["dev_task_status"], `{"job_id":"`+jobID+`"}`)
		if strings.Contains(stRes.Content, "awaiting_approval") {
			awaiting = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !awaiting {
		t.Fatalf("job %s did not enter awaiting_approval", jobID)
	}

	// Approve execution
	appRes := rt.callCoreMCP(context.Background(), routesPriv["dev_task_approve"], `{"job_id":"`+jobID+`","allow":true,"note":"ok"}`)
	if !strings.Contains(appRes.Content, `"ok":true`) {
		t.Fatalf("approve failed: %s", appRes.Content)
	}

	// Wait until completed
	completed := false
	var lastStatus string
	for i := 0; i < 60; i++ {
		stRes := rt.callCoreMCP(context.Background(), routesPriv["dev_task_status"], `{"job_id":"`+jobID+`"}`)
		lastStatus = stRes.Content
		if strings.Contains(stRes.Content, "completed") {
			completed = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !completed {
		t.Fatalf("job %s did not complete: %s", jobID, lastStatus)
	}

	// Check diff summary & main repo untouched
	ideRes := rt.callCoreMCP(context.Background(), routesPriv["dev_ide_context"], `{"action":"diff_summary","job_id":"`+jobID+`"}`)
	if !strings.Contains(ideRes.Content, "BRIDGE_TASK_NOTE.md") {
		t.Fatalf("expected BRIDGE_TASK_NOTE.md in diff_summary, got %s", ideRes.Content)
	}
	if _, err := os.Stat(filepath.Join(repoDir, "BRIDGE_TASK_NOTE.md")); !os.IsNotExist(err) {
		t.Fatal("main repo was mutated instead of isolated worktree")
	}

	// Verify ErDai companionEventHub received callback events with valid text from Bridge
	time.Sleep(200 * time.Millisecond)
	recentEvents := rt.eventHub().Recent()
	if len(recentEvents) < 2 {
		t.Fatalf("expected >= 2 callback events in ErDai event hub, got %d", len(recentEvents))
	}
	hasBridgeText := false
	for _, ev := range recentEvents {
		if strings.Contains(ev.Text, "[mock]") && strings.Contains(ev.Type, "dev_bridge_mock") {
			hasBridgeText = true
			break
		}
	}
	if !hasBridgeText {
		t.Fatalf("expected Bridge callback payload with [mock] text, got %+v", recentEvents)
	}
}
