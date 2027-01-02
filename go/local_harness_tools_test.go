package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassifyLocalCommandRiskLevels(t *testing.T) {
	t.Parallel()
	cases := []struct {
		cmd  string
		want localCommandRisk
	}{
		{`ssh -o BatchMode=yes jp-tokyo "uptime && df -h / && free -h && docker ps --format 'table {{.Names}}\t{{.Status}}'"`, cmdRiskReadOnly},
		{`ssh -o BatchMode=yes -o ConnectTimeout=6 sg "hostname; uptime; echo '---DISK---'; df -h /; (docker ps --format '{{.Names}} {{.Status}}' 2>/dev/null || echo NO_DOCKER)"`, cmdRiskReadOnly},
		{`ssh -o BatchMode=yes -o ConnectTimeout=6 -o StrictHostKeyChecking=accept-new sjc01 'echo HOST=$(hostname); df -h / 2>/dev/null | awk "$5+0 > 80"; command -v docker >/dev/null 2>&1 && docker ps'`, cmdRiskReadOnly},
		{`ssh -o BatchMode=yes sg "echo bad > /tmp/x"`, cmdRiskWrite},
		{`git status --short`, cmdRiskReadOnly},
		{`docker ps --format "{{.Names}}"`, cmdRiskReadOnly},
		{`format C: /fs:NTFS`, cmdRiskDestructive},
		{`curl -sS https://example.com/healthz`, cmdRiskReadOnly},
		{`ssh jp-tokyo "docker restart erdai"`, cmdRiskWrite},
		{`git commit -m "test"`, cmdRiskWrite},
		{`rm -rf /tmp/something`, cmdRiskDestructive},
		{`git push --force origin main`, cmdRiskDestructive},
		{`cat ~/.ssh/id_ed25519`, cmdRiskDestructive},
	}
	for _, tc := range cases {
		got := classifyLocalCommand(tc.cmd)
		if got != tc.want {
			t.Fatalf("classifyLocalCommand(%q) = %s, want %s", tc.cmd, got, tc.want)
		}
	}
}

func TestLocalHarnessReadListSearchAndRunCommand(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	tmp := t.TempDir()
	sampleFile := filepath.Join(tmp, "server-notes.md")
	if err := os.WriteFile(sampleFile, []byte("host: jp-tokyo\nstatus: ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(tmp, "managed-credentials.env")
	if err := os.WriteFile(secretFile, []byte("API_KEY=super-secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	adminRun := runRecord{IsAdmin: true, ConversationKind: "private"}
	ctx := withAutonomyMode(context.Background(), AutonomySolo)

	// 1. read_file reads normal files cleanly
	readRes, err := rt.executeReadLocalFileTool(ctx, adminRun, map[string]any{"path": sampleFile})
	if err != nil || !strings.Contains(readRes.Content, "jp-tokyo") {
		t.Fatalf("read_file failed: err=%v content=%s", err, readRes.Content)
	}

	// 2. read_file blocks secret files
	secRes, err := rt.executeReadLocalFileTool(ctx, adminRun, map[string]any{"path": secretFile})
	if err != nil || !strings.Contains(secRes.Content, "protected_secret_file") || strings.Contains(secRes.Content, "super-secret-value") {
		t.Fatalf("expected secret file blocked, got err=%v content=%s", err, secRes.Content)
	}

	// 3. list_dir + search_files work and skip secret files
	listRes, err := rt.executeListLocalDirTool(ctx, adminRun, map[string]any{"path": tmp})
	if err != nil || !strings.Contains(listRes.Content, "server-notes.md") {
		t.Fatalf("list_dir failed: err=%v content=%s", err, listRes.Content)
	}
	searchRes, err := rt.executeSearchLocalFilesTool(ctx, adminRun, map[string]any{"path": tmp, "pattern": "jp-tokyo|super-secret"})
	if err != nil || !strings.Contains(searchRes.Content, "jp-tokyo") || strings.Contains(searchRes.Content, "super-secret-value") {
		t.Fatalf("search_files failed or leaked secret: err=%v content=%s", err, searchRes.Content)
	}

	// 4. run_command executes read-only echo cleanly even under approve mode
	approveCtx := withAutonomyMode(context.Background(), AutonomyApprove)
	cmdRes, err := rt.executeRunCommandTool(approveCtx, adminRun, map[string]any{
		"command": "echo nisoo-harness-alive",
		"cwd":     tmp,
	})
	if err != nil {
		t.Fatalf("run_command err: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(cmdRes.Content), &parsed); err != nil {
		t.Fatalf("decode run_command output: %v (%s)", err, cmdRes.Content)
	}
	if parsed["ok"] != true || !strings.Contains(parsed["stdout"].(string), "nisoo-harness-alive") {
		t.Fatalf("unexpected run_command output: %+v", parsed)
	}
}

func TestLocalHarnessToolsAuthorizedOnlyForOwnerPrivate(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	adminPolicy, err := rt.configStore.nativeToolPolicy("admin")
	if err != nil {
		t.Fatalf("nativeToolPolicy(admin): %v", err)
	}
	memberPolicy, err := rt.configStore.nativeToolPolicy("member")
	if err != nil {
		t.Fatalf("nativeToolPolicy(member): %v", err)
	}

	hasTool := func(defs []map[string]any, name string) bool {
		for _, d := range defs {
			if fn, ok := d["function"].(map[string]any); ok && fn["name"] == name {
				return true
			}
		}
		return false
	}

	privateDefs := authorizedToolDefinitionsForTurnMode(
		adminPolicy, true, "private", "看一下我的服务器", false, false, false, true, patchSidecarClassification{}, false, TurnModeWork,
	)
	for _, want := range []string{"run_command", "read_file", "list_dir", "search_files", "write_file", "inspect_local_status"} {
		if !hasTool(privateDefs, want) {
			t.Fatalf("expected owner private work mode to expose %s", want)
		}
	}

	groupDefs := authorizedToolDefinitionsForTurnMode(
		adminPolicy, true, "group", "看一下我的服务器", false, false, false, true, patchSidecarClassification{}, false, TurnModeWork,
	)
	for _, forbidden := range []string{"run_command", "read_file", "write_file"} {
		if hasTool(groupDefs, forbidden) {
			t.Fatalf("group chat must NOT expose local harness tool %s", forbidden)
		}
	}

	memberDefs := authorizedToolDefinitionsForTurnMode(
		memberPolicy, false, "private", "看一下我的服务器", false, false, false, true, patchSidecarClassification{}, false, TurnModeWork,
	)
	for _, forbidden := range []string{"run_command", "read_file", "write_file"} {
		if hasTool(memberDefs, forbidden) {
			t.Fatalf("non-admin member must NOT expose local harness tool %s", forbidden)
		}
	}
}

func TestLocalHarnessToolsSurviveSkillFilteringAndApproveGovernance(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	rawPolicy, err := rt.configStore.nativeToolPolicy("admin")
	if err != nil {
		t.Fatalf("nativeToolPolicy(admin): %v", err)
	}
	// Simulate an existing DB with enabled skills installed (enabledSkills > 0)
	// and default partner governance level ("approve").
	filtered := filterRuntimeToolPolicy(rawPolicy, nil, 6)
	governed := applyPartnerGovernanceToolPolicy(filtered, "approve")
	defs := authorizedToolDefinitionsForTurnMode(
		governed, true, "private", "看一下我的服务器", false, false, false, true, patchSidecarClassification{}, false, TurnModeWork,
	)
	seen := map[string]bool{}
	for _, d := range defs {
		if fn, ok := d["function"].(map[string]any); ok {
			if name, ok := fn["name"].(string); ok {
				seen[name] = true
			}
		}
	}
	for _, want := range []string{"inspect_local_status", "run_command", "read_file", "list_dir", "search_files", "write_file", "dispatch_work"} {
		if !seen[want] {
			t.Fatalf("expected %s to survive filterRuntimeToolPolicy(enabledSkills=6) + approve governance", want)
		}
	}
}

func TestSplitPOSIXShellArgsPreservesRemoteSSHCommand(t *testing.T) {
	t.Parallel()
	raw := `ssh -o BatchMode=yes -o ConnectTimeout=6 sg "hostname; uptime; echo '---DISK---'; df -h /; (docker ps --format '{{.Names}} {{.Status}}' 2>/dev/null || echo NO_DOCKER)"`
	argv, ok := splitPOSIXShellArgs(raw)
	if !ok {
		t.Fatalf("expected splitPOSIXShellArgs to parse ssh command")
	}
	if len(argv) != 7 || argv[0] != "ssh" || argv[5] != "sg" {
		t.Fatalf("unexpected argv: %#v", argv)
	}
	if !strings.Contains(argv[6], "2>/dev/null || echo NO_DOCKER") {
		t.Fatalf("remote command truncated or mangled: %q", argv[6])
	}
}

func TestAllReadOnlyToolCallsParallelizesReadOnlySSHOnly(t *testing.T) {
	t.Parallel()
	mkCall := func(id, name, args string) chatToolCall {
		c := chatToolCall{ID: id}
		c.Function.Name = name
		c.Function.Arguments = args
		return c
	}
	readBatch := []chatToolCall{
		mkCall("c1", "run_command", `{"command":"ssh -o BatchMode=yes sg \"uptime; df -h /\""}`),
		mkCall("c2", "run_command", `{"command":"ssh -o BatchMode=yes sjc01 \"uptime; free -h\""}`),
		mkCall("c3", "read_file", `{"path":"~/.ssh/config"}`),
	}
	if !allReadOnlyToolCalls(readBatch) {
		t.Fatal("expected batch of read-only SSH + read_file calls to run in parallel")
	}
	mixedBatch := []chatToolCall{
		mkCall("c1", "run_command", `{"command":"ssh sg \"uptime\""}`),
		mkCall("c2", "run_command", `{"command":"ssh sg \"docker restart erdai\""}`),
	}
	if allReadOnlyToolCalls(mixedBatch) {
		t.Fatal("write SSH command must NOT be parallelized as read-only")
	}
}

func TestToolStepsPersistAcrossSessionReloadAndMobilePrefixLookup(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	sess, err := rt.configStore.createCompanionSession("hajimi", "测试工具步持久化", "work", false, false)
	if err != nil {
		t.Fatalf("createCompanionSession: %v", err)
	}
	steps := []streamToolEvent{
		{ID: "step-1", Name: "run_command", Label: "执行命令", Summary: "git status -sb", Status: "done", Output: "## main", DurationMs: 42},
	}
	if _, err := rt.configStore.appendCompanionMessageFull(sess.ID, "assistant", "工作区干净", "", "", nil, nil, nil, steps, ""); err != nil {
		t.Fatalf("appendCompanionMessageFull: %v", err)
	}
	// Verify mobile: prefixed session lookup succeeds cleanly without 404
	rec := managementRequest(t, rt, "GET", "/api/v1/chat/sessions/mobile:"+sess.ID, nil, "admin")
	if rec.Code != 200 {
		t.Fatalf("expected 200 for mobile:-prefixed session GET, got %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"git status -sb"`) || !strings.Contains(rec.Body.String(), `"toolSteps"`) {
		t.Fatalf("expected persisted toolSteps in reloaded session response: %s", rec.Body.String())
	}
}
