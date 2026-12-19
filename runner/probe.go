package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// A successful initialize is diagnostic only. No session, tool, login or turn is started.
type Assistant struct {
	ID        string   `json:"id"`
	Protocol  string   `json:"protocol"`
	Candidate string   `json:"candidate"`
	Version   string   `json:"version,omitempty"`
	Status    string   `json:"status"`
	Features  []string `json:"features,omitempty"`
}

type adapter struct {
	id, binary, protocol, version string
	args                          []string
	acpGeneric                    bool
}

var adapters = []adapter{
	{id: "codex", binary: "codex", protocol: "App Server", version: "0.178.0-alpha.5", args: []string{"app-server", "--listen", "stdio://"}},
	{id: "dsh", binary: "dsh", protocol: "ACP 1", version: "0.2.2-rc.5", args: []string{"--profile", "acp"}},
	{id: "antigravity", binary: "agy", protocol: "ACP 1", version: ">=0.1.0", args: []string{"acp"}, acpGeneric: true},
	{id: "workbuddy", binary: "buddy", protocol: "ACP 1", version: ">=5.0.0", args: []string{"--acp"}, acpGeneric: true},
	{id: "claude", binary: "claude", protocol: "ACP 1", version: ">=1.0.0", args: []string{"--acp"}, acpGeneric: true},
	{id: "gemini", binary: "gemini", protocol: "ACP 1", version: ">=0.1.0", args: []string{"--experimental-acp"}, acpGeneric: true},
}

type executable struct {
	path   string
	prefix []string
}

func locate(id string) executable {
	binary := id
	for _, spec := range adapters {
		if spec.id == id && spec.binary != "" {
			binary = spec.binary
			break
		}
	}
	return locateBinary(id, binary)
}

func locateBinary(id, binary string) executable {
	if runtime.GOOS == "windows" {
		if id == "dsh" {
			// The Windows DSH NEXT shim is an Electron launcher. Start the bundled CLI
			// directly, without a shell, so cancellation owns the actual child process.
			if app := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(app) {
				base := filepath.Join(app, "Programs", "DSH NEXT")
				exe := FindExecutable(filepath.Join(base, "DSH NEXT.exe"))
				archive := FindExecutable(filepath.Join(base, "resources", "app.asar"))
				if exe != "" && archive != "" {
					return executable{exe, []string{filepath.Join(archive, "lib", "desktop-cli.js")}}
				}
			}
		}
		path := FindExecutable("", binary+".exe", binary+".cmd")
		if !filepath.IsAbs(path) {
			return executable{}
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".exe" {
			return executable{path: path}
		}
		if ext == ".cmd" && id != "codex" && id != "dsh" {
			return executable{path: path}
		}
		return executable{}
	}
	path := FindExecutable("", binary)
	if !filepath.IsAbs(path) {
		return executable{}
	}
	return executable{path: path}
}

func Inspect(ctx context.Context, handshake bool, fallbackDir string) []Assistant {
	rows := make([]Assistant, len(adapters))
	var wg sync.WaitGroup
	for i, spec := range adapters {
		wg.Go(func() { rows[i] = inspect(ctx, spec, locate(spec.id), handshake, fallbackDir) })
	}
	wg.Wait()
	return rows
}

func (x executable) isolatedCommand(ctx context.Context, home string, args ...string) *exec.Cmd {
	cmd := command(ctx, x.path, home, append(x.prefix, args...)...)
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "CODEX_HOME=" + home, "DSH_HOME=" + home, "LOCALAPPDATA=" + home, "APPDATA=" + home, "TMP=" + home, "TEMP=" + home, "TMPDIR=" + home}
	for _, key := range []string{"PATH", "SYSTEMROOT", "COMSPEC"} {
		if v := os.Getenv(key); v != "" {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	if len(x.prefix) > 0 {
		cmd.Env = append(cmd.Env, "ELECTRON_RUN_AS_NODE=1")
	}
	return cmd
}

var versionPattern = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}(-[a-z]{1,12}(\.[0-9]{1,5})?)?$`)
var embeddedSemverPattern = regexp.MustCompile(`[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}(?:-[a-zA-Z0-9.-]{1,20})?`)

func extractVersionToken(spec adapter, raw string) string {
	v := strings.TrimSpace(raw)
	if spec.id == "codex" {
		if !strings.HasPrefix(v, "codex-cli ") {
			return ""
		}
		v = strings.TrimPrefix(v, "codex-cli ")
		if !versionPattern.MatchString(v) {
			return ""
		}
		return v
	}
	if !spec.acpGeneric {
		if !versionPattern.MatchString(v) {
			return ""
		}
		return v
	}
	return embeddedSemverPattern.FindString(v)
}

func inspect(ctx context.Context, spec adapter, x executable, handshake bool, fallbackDir string) (a Assistant) {
	a = Assistant{ID: spec.id, Protocol: spec.protocol, Candidate: spec.version, Status: "missing"}
	if x.path == "" {
		return
	}
	a.Status = "detected"
	if !handshake {
		return
	}
	timeout := 20 * time.Second
	// DSH NEXT cold-starts its Electron CLI twice (version and ACP).
	if spec.id == "dsh" && len(x.prefix) > 0 {
		timeout = 40 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() {
		if ctx.Err() != nil {
			a.Status = "timeout"
			a.Features = nil
		}
	}()
	a.Status = "failed"
	home, err := os.MkdirTemp("", "nisoo-probe-")
	if err != nil && filepath.IsAbs(fallbackDir) {
		home, err = os.MkdirTemp(fallbackDir, ".nisoo-probe-")
	}
	if err != nil {
		return
	}
	defer os.RemoveAll(home)
	cmd := x.isolatedCommand(ctx, home, "--version")
	version := newPreview(128)
	cmd.Stdout = version
	if cmd.Run() != nil {
		return
	}
	v := extractVersionToken(spec, version.String())
	if v == "" {
		return
	}
	a.Version = v
	if !spec.acpGeneric {
		if v != spec.version {
			a.Status = "unverified"
			return
		}
	} else if spec.version != "" && !strings.HasPrefix(spec.version, ">=") && v != spec.version {
		a.Status = "unverified"
		return
	}
	cmd = x.isolatedCommand(ctx, home, spec.args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if cmd.Start() != nil {
		return
	}
	features, ok := initialize(spec.id, out, in)
	in.Close()
	if !ok {
		cancelChild(cmd)
		a.Status = "incompatible"
		return
	}
	// Do not treat a crash immediately after the response as a good handshake.
	if cmd.Wait() != nil {
		return
	}
	a.Features = features
	a.Status = "initialized"
	return
}
func cancelChild(cmd *exec.Cmd) { _ = cmd.Process.Kill(); _ = cmd.Wait() }

func initialize(id string, out io.Reader, in io.Writer) ([]string, bool) {
	client := map[string]string{"name": "nisoo_probe", "version": "0.1.0"}
	params := map[string]any{"clientInfo": client}
	request := map[string]any{"id": 1, "method": "initialize", "params": params}
	if id != "codex" {
		request["jsonrpc"] = "2.0"
		params["protocolVersion"] = 1
		params["clientCapabilities"] = struct{}{}
	}
	enc := json.NewEncoder(in)
	if enc.Encode(request) != nil {
		return nil, false
	}
	lines := bufio.NewScanner(io.LimitReader(out, 256<<10))
	for lines.Scan() {
		var frame struct {
			ID      *int            `json:"id"`
			JSONRPC string          `json:"jsonrpc"`
			Method  string          `json:"method"`
			Error   json.RawMessage `json:"error"`
			Result  struct {
				UserAgent, PlatformFamily, PlatformOs, CodexHome string
				ProtocolVersion                                  int
				AgentCapabilities                                *struct{ SessionCapabilities map[string]map[string]any }
			}
		}
		if json.Unmarshal(lines.Bytes(), &frame) != nil || frame.Error != nil {
			return nil, false
		}
		if frame.ID == nil && frame.Method != "" {
			continue
		}
		if frame.ID == nil || *frame.ID != 1 || frame.Method != "" {
			return nil, false
		}
		res := frame.Result
		if id == "codex" {
			if res.UserAgent == "" || res.PlatformFamily == "" || res.PlatformOs == "" || res.CodexHome == "" {
				return nil, false
			}
			return nil, enc.Encode(map[string]any{"method": "initialized", "params": struct{}{}}) == nil
		}
		if frame.JSONRPC != "2.0" || res.ProtocolVersion != 1 || res.AgentCapabilities == nil {
			return nil, false
		}
		var features []string
		for _, name := range []string{"list", "resume", "close"} {
			if res.AgentCapabilities.SessionCapabilities[name] != nil {
				features = append(features, name)
			}
		}
		return features, true
	}
	return nil, false
}
