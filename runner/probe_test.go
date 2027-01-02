package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestInitialize(t *testing.T) {
	for _, tc := range []struct {
		id, reply string
		ok        bool
	}{
		{"codex", `{"id":1,"result":{"userAgent":"fixture","codexHome":"/private","platformFamily":"unix","platformOs":"linux"}}`, true},
		{"codex", `{"id":1,"result":{"userAgent":"fixture"}}`, false},
		{"codex", `{"id":2,"method":"newPermission"}`, false},
		{"codex", `{"id":1,"error":{"message":"secret"}}`, false},
		{"dsh", `{"id":1,"jsonrpc":"2.0","result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{},"secret":{}}}}}`, true},
		{"dsh", `{"id":1,"jsonrpc":"2.0","result":{"protocolVersion":2,"agentCapabilities":{}}}`, false},
		{"dsh", `{"id":1,"result":{"protocolVersion":1}}`, false},
		{"dsh", `{"id":2,"jsonrpc":"2.0","result":{"protocolVersion":1,"agentCapabilities":{}}}`, false},
		{"dsh", `bad-json`, false},
	} {
		var sent bytes.Buffer
		features, ok := initialize(tc.id, strings.NewReader(tc.reply), &sent)
		if ok != tc.ok {
			t.Errorf("%s: %v", tc.reply, ok)
		}
		if ok && tc.id == "dsh" && strings.Join(features, ",") != "resume" {
			t.Errorf("features %v", features)
		}
		want := 1
		if tc.id == "codex" && ok {
			want = 2
		}
		if bytes.Count(sent.Bytes(), []byte("\n")) != want || strings.Contains(sent.String(), "private") {
			t.Errorf("unexpected request %s", sent.String())
		}
	}
}
func TestPreview(t *testing.T) {
	p := newPreview(120)
	for _, chunk := range []string{"首行\r", "\n10%\r", "50%\r100%\r\n", "结尾"} {
		p.Write([]byte(chunk))
	}
	if p.String() != "首行\n100%\n结尾" {
		t.Fatal(p.String())
	}
	p = newPreview(90)
	p.Write([]byte(strings.Repeat("log\n", 100) + "01%\r02%\r100%\r\n"))
	if strings.Contains(p.String(), "01%") || !strings.HasSuffix(p.String(), "100%") {
		t.Fatal(p.String())
	}
	for n := 40; n < 80; n++ {
		p = newPreview(n)
		p.Write([]byte("报错" + strings.Repeat("字", 1<<16) + "退出"))
		s := p.String()
		if !strings.HasPrefix(s, "报错") || !strings.HasSuffix(s, "退出") || !utf8.ValidString(s) || strings.Contains(s, "�") || !strings.Contains(s, "省略") {
			t.Fatalf("limit %d: %s", n, s)
		}
	}
}
func TestProbeIsolation(t *testing.T) {
	t.Setenv("ERDAI_ADMIN_TOKEN", "do-not-inherit")
	x := executable{path: "/fixture"}
	cmd := x.isolatedCommand(t.Context(), t.TempDir(), "--version")
	if strings.Contains(strings.Join(cmd.Env, " "), "do-not-inherit") {
		t.Fatal("token inherited")
	}
	if inspect(t.Context(), adapters[0], executable{}, true, "").Status != "missing" {
		t.Fatal("missing executable")
	}
	if inspect(t.Context(), adapters[0], x, false, "").Status != "detected" {
		t.Fatal("discovery tried to launch")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if inspect(ctx, adapters[0], x, true, "").Status != "timeout" {
		t.Fatal("cancellation")
	}
}
func TestInstalledAssistants(t *testing.T) {
	if os.Getenv("NISOO_TEST_NATIVE") != "1" {
		t.Skip("opt in to isolated CLI handshake")
	}
	for _, a := range Inspect(t.Context(), true, t.TempDir()) {
		b, _ := json.Marshal(a)
		t.Log(string(b))
		if a.Status != "initialized" {
			t.Fail()
		}
	}
}

// Reuse the test executable so Windows and Unix exercise the same child lifecycle.
func TestProbeChild(t *testing.T) {
	for i, arg := range os.Args {
		if arg != "--" {
			continue
		}
		switch os.Args[i+1] {
		case "unverified":
			fmt.Println("codex-cli 0.0.1")
		case "timeout":
			time.Sleep(30 * time.Second)
		case "broken":
			fmt.Println("secret /private/path")
		case "failed":
			fmt.Print("started")
			fmt.Fprint(os.Stderr, "stopped")
			os.Exit(7)
		}
		os.Exit(0)
	}
}

func TestProbeFailureRecovery(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, k := range []string{"TEMP", "TMP", "TMPDIR"} {
		t.Setenv(k, filepath.Join(root, "missing"))
	}
	for _, tc := range []struct{ mode, want string }{{"timeout", "timeout"}, {"broken", "failed"}, {"unverified", "unverified"}} {
		ctx := t.Context()
		if tc.mode == "timeout" {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
		}
		a := inspect(ctx, adapters[0], executable{path, []string{"-test.run=^TestProbeChild$", "--", tc.mode}}, true, root)
		if a.Status != tc.want || strings.Contains(a.Version, "secret") {
			t.Fatalf("%s: %+v", tc.mode, a)
		}
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 0 {
			t.Fatalf("probe directory not cleaned up: %v %v", entries, err)
		}
	}
	res, err := Run(t.Context(), path, root, "-test.run=^TestProbeChild$", "--", "failed")
	if err == nil || res.ExitCode != 7 || res.Summary != "started\n[stderr]\nstopped" {
		t.Fatal(res, err)
	}
}

func TestVersionSatisfiesAndNpmCmdShim(t *testing.T) {
	if !versionSatisfies("0.178.0-alpha.5", ">=0.1.0") {
		t.Fatal("expected 0.178.0-alpha.5 >= 0.1.0")
	}
	if !versionSatisfies("1.2.3", ">=0.1.0") {
		t.Fatal("expected 1.2.3 >= 0.1.0")
	}
	if versionSatisfies("0.0.9", ">=0.1.0") {
		t.Fatal("expected 0.0.9 < 0.1.0")
	}

	dir := t.TempDir()
	nodeExe := filepath.Join(dir, "node.exe")
	if err := os.WriteFile(nodeExe, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	scriptDir := filepath.Join(dir, "node_modules", "@openai", "codex", "bin")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(scriptDir, "codex.js")
	if err := os.WriteFile(scriptPath, []byte("console.log('ok')"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmdPath := filepath.Join(dir, "codex.cmd")
	shimContent := "@ECHO off\r\n\"%dp0%\\node.exe\"  \"%dp0%\\node_modules\\@openai\\codex\\bin\\codex.js\" %*\r\n"
	if err := os.WriteFile(cmdPath, []byte(shimContent), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := resolveNpmCmdShim(cmdPath)
	if !ok {
		t.Fatal("expected resolveNpmCmdShim to unwrap valid npm .cmd shim")
	}
	if got.path != nodeExe || len(got.prefix) != 1 || got.prefix[0] != scriptPath {
		t.Fatalf("unexpected unwrapped shim: %+v", got)
	}
	// Traversal outside shim directory must be rejected.
	badCmd := filepath.Join(dir, "evil.cmd")
	if err := os.WriteFile(badCmd, []byte("\"%dp0%\\..\\outside.js\"\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := resolveNpmCmdShim(badCmd); ok {
		t.Fatal("expected directory traversal .cmd shim to be rejected")
	}
}
