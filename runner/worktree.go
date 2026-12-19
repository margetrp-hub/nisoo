package runner

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func CreateIsolatedWorktree(repoRoot, worktreeRoot, branchName, jobID string) (string, error) {
	if err := os.MkdirAll(worktreeRoot, 0o755); err != nil {
		return "", err
	}
	wtPath := filepath.Join(worktreeRoot, jobID)
	cmd := exec.Command("git", "-C", repoRoot, "worktree", "add", "-b", branchName, wtPath)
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
	_ = exec.Command("git", "-C", repoRoot, "worktree", "remove", "--force", wtPath).Run()
	if strings.TrimSpace(branchName) != "" {
		_ = exec.Command("git", "-C", repoRoot, "branch", "-D", branchName).Run()
	}
}

func CollectGitSummary(dir string) (statusText string, diffStat string, changedFiles []string) {
	statusOut, err := exec.Command("git", "-C", dir, "status", "--short").Output()
	if err == nil {
		statusText = strings.TrimSpace(string(statusOut))
		for _, line := range strings.Split(statusText, "\n") {
			line = strings.TrimSpace(line)
			if len(line) > 3 {
				changedFiles = append(changedFiles, strings.TrimSpace(line[2:]))
			}
		}
	}
	diffOut, err := exec.Command("git", "-C", dir, "diff", "--stat").Output()
	if err == nil {
		diffStat = strings.TrimSpace(string(diffOut))
	}
	return statusText, diffStat, changedFiles
}
