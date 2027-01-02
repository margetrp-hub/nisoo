package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const gitCmdTimeout = 30 * time.Second

func CreateIsolatedWorktree(repoRoot, worktreeRoot, branchName, jobID string) (string, error) {
	if err := os.MkdirAll(worktreeRoot, 0o755); err != nil {
		return "", err
	}
	wtPath := filepath.Join(worktreeRoot, jobID)
	ctx, cancel := context.WithTimeout(context.Background(), gitCmdTimeout)
	defer cancel()
	cmd := command(ctx, "git", "", "-C", repoRoot, "worktree", "add", "-b", branchName, wtPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git worktree add failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return wtPath, nil
}

func RemoveIsolatedWorktree(repoRoot, wtPath, branchName string) {
	if strings.TrimSpace(wtPath) == "" || strings.TrimSpace(repoRoot) == "" {
		return
	}
	removed := false
	for attempt := 0; attempt < 3; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), gitCmdTimeout)
		err := command(ctx, "git", "", "-C", repoRoot, "worktree", "remove", "--force", wtPath).Run()
		cancel()
		if err == nil {
			removed = true
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !removed {
		_ = os.RemoveAll(wtPath)
		ctx, cancel := context.WithTimeout(context.Background(), gitCmdTimeout)
		_ = command(ctx, "git", "", "-C", repoRoot, "worktree", "prune").Run()
		cancel()
	}
	if strings.TrimSpace(branchName) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), gitCmdTimeout)
		_ = command(ctx, "git", "", "-C", repoRoot, "branch", "-D", branchName).Run()
		cancel()
	}
}

func parseGitStatusPorcelainFiles(raw string) []string {
	var changedFiles []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 4 {
			continue
		}
		pathPart := strings.TrimSpace(line[3:])
		if idx := strings.LastIndex(pathPart, " -> "); idx >= 0 {
			pathPart = strings.TrimSpace(pathPart[idx+4:])
		}
		if pathPart != "" {
			changedFiles = append(changedFiles, pathPart)
		}
	}
	return changedFiles
}

func CollectGitSummary(dir string) (statusText string, diffStat string, changedFiles []string) {
	ctx1, cancel1 := context.WithTimeout(context.Background(), gitCmdTimeout)
	statusOut, err := command(ctx1, "git", "", "-C", dir, "status", "--porcelain=v1").Output()
	cancel1()
	if err == nil {
		raw := string(statusOut)
		statusText = strings.TrimSpace(raw)
		changedFiles = parseGitStatusPorcelainFiles(raw)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), gitCmdTimeout)
	diffOut, err := command(ctx2, "git", "", "-C", dir, "diff", "--stat").Output()
	cancel2()
	if err == nil {
		diffStat = strings.TrimSpace(string(diffOut))
	}
	return statusText, diffStat, changedFiles
}

// IsGitRepo reports whether dir lives inside a valid Git working tree.
func IsGitRepo(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := command(ctx, "git", "", "-C", dir, "rev-parse", "--is-inside-work-tree").Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// LockGitPushEnv appends OpenFactory-style Git push-lock environment overrides so
// autonomous worker agents can fetch, diff, and branch freely while accidental
// `git push` to remote HTTPS/SSH origins fails closed without touching repo config.
func LockGitPushEnv(env []string) []string {
	out := make([]string, 0, len(env)+10)
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_CONFIG_COUNT=") ||
			strings.HasPrefix(kv, "GIT_CONFIG_KEY_") ||
			strings.HasPrefix(kv, "GIT_CONFIG_VALUE_") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out,
		"GIT_CONFIG_COUNT=4",
		"GIT_CONFIG_KEY_0=url.nisoo-push-locked://blocked/.pushInsteadOf",
		"GIT_CONFIG_VALUE_0=https://",
		"GIT_CONFIG_KEY_1=url.nisoo-push-locked://blocked/.pushInsteadOf",
		"GIT_CONFIG_VALUE_1=http://",
		"GIT_CONFIG_KEY_2=url.nisoo-push-locked://blocked/.pushInsteadOf",
		"GIT_CONFIG_VALUE_2=ssh://",
		"GIT_CONFIG_KEY_3=url.nisoo-push-locked://blocked/.pushInsteadOf",
		"GIT_CONFIG_VALUE_3=git@",
	)
	return out
}
