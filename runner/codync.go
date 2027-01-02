package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var safeCodyncBotRe = regexp.MustCompile(`^[a-zA-Z0-9._:@-]{1,64}$`)

// CodyncSendResult matches the JSON emitted by `codync-host send --bot <name> --wait --json`.
type CodyncSendResult struct {
	BotID                    string   `json:"botId"`
	EntryID                  string   `json:"entryId"`
	EntrySeq                 int64    `json:"entrySeq"`
	Turn                     string   `json:"turn"`
	Status                   string   `json:"status"`
	StopReason               string   `json:"stopReason,omitempty"`
	Reply                    string   `json:"reply,omitempty"`
	ReplyID                  string   `json:"replyId,omitempty"`
	Notices                  []string `json:"notices,omitempty"`
	ElapsedSeconds           float64  `json:"elapsedSeconds,omitempty"`
	WaitedForApprovalSeconds float64  `json:"waitedForApprovalSeconds,omitempty"`
}

func locateCodyncHost() string {
	if runtime.GOOS == "windows" {
		return FindExecutable("", "codync-host.exe", "codync-host.cmd")
	}
	return FindExecutable("", "codync-host")
}

// InspectCodync checks whether `codync-host` is installed on the host machine.
// When handshake is true, it invokes `codync-host status` read-only.
func InspectCodync(ctx context.Context, handshake bool) Assistant {
	out := Assistant{
		ID:        "codync",
		Protocol:  "Codync CLI",
		Candidate: ">=0.1.0",
		Status:    "missing",
	}
	bin := locateCodyncHost()
	if !filepath.IsAbs(bin) {
		return out
	}
	out.Status = "detected"
	if !handshake {
		return out
	}
	tctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	res, err := Run(tctx, bin, "", "status")
	if err != nil {
		if tctx.Err() != nil {
			out.Status = "timeout"
		} else {
			out.Status = "failed"
		}
		return out
	}
	low := strings.ToLower(res.Stdout + "\n" + res.Stderr)
	if strings.Contains(low, "running") || strings.Contains(low, "ok") || res.ExitCode == 0 {
		out.Status = "initialized"
		out.Features = []string{"acp_bridge", "multi_bot", "worktree_threads"}
	}
	return out
}

func parseCodyncSendJSON(raw string) (CodyncSendResult, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return CodyncSendResult{}, false
	}
	var parsed CodyncSendResult
	if json.Unmarshal([]byte(trimmed), &parsed) == nil && (parsed.Status != "" || parsed.Reply != "" || parsed.BotID != "") {
		return parsed, true
	}
	// Fallback: scan lines from bottom for final JSON object.
	lines := strings.Split(trimmed, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		if json.Unmarshal([]byte(line), &parsed) == nil && (parsed.Status != "" || parsed.Reply != "" || parsed.BotID != "") {
			return parsed, true
		}
	}
	return CodyncSendResult{}, false
}

// AskCodync delegates a single scoped work brief to a named bot running on the
// user's local `codync-host` daemon via `codync-host send --bot <bot> --wait --json`.
// It never reads or forwards credentials and respects context cancellation.
func AskCodync(ctx context.Context, botName, prompt string) AssistantReceipt {
	bot := strings.TrimSpace(botName)
	text := strings.TrimSpace(prompt)
	if bot == "" || !safeCodyncBotRe.MatchString(bot) || text == "" {
		return AssistantReceipt{State: "invalid_arguments"}
	}
	bin := locateCodyncHost()
	if !filepath.IsAbs(bin) {
		return AssistantReceipt{State: "unavailable"}
	}
	return askCodyncWithBinary(ctx, bin, bot, text)
}

func askCodyncWithBinary(ctx context.Context, bin, bot, prompt string) AssistantReceipt {
	tctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	cmd := command(tctx, bin, "", "send", "--bot", bot, "--wait", "--json", "--file", "-")
	cmd.Stdin = strings.NewReader(prompt)
	cmd.Env = LockGitPushEnv(os.Environ())
	outBuf, errBuf := newPreview(32000), newPreview(4000)
	cmd.Stdout, cmd.Stderr = outBuf, errBuf

	err := cmd.Run()
	parsed, ok := parseCodyncSendJSON(outBuf.String())
	if ok {
		state := strings.ToLower(strings.TrimSpace(parsed.Status))
		if state == "" {
			if err == nil {
				state = "completed"
			} else {
				state = "failed"
			}
		}
		reply := strings.TrimSpace(parsed.Reply)
		if reply == "" && len(parsed.Notices) > 0 {
			reply = strings.Join(parsed.Notices, "\n")
		}
		return AssistantReceipt{
			Thread: parsed.BotID,
			Turn:   parsed.Turn,
			State:  state,
			Reply:  reply,
		}
	}
	if tctx.Err() != nil {
		return AssistantReceipt{State: "timeout"}
	}
	if err != nil {
		return AssistantReceipt{State: "failed", Reply: strings.TrimSpace(errBuf.String())}
	}
	return AssistantReceipt{State: "completed", Reply: strings.TrimSpace(outBuf.String())}
}
