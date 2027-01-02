package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLockGitPushEnvBlocksRemotesWithoutDuplicatingExistingKeys(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=user.name",
		"GIT_CONFIG_VALUE_0=old",
		"HOME=/tmp/test",
	}
	got := LockGitPushEnv(base)
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "PATH=/usr/bin") || !strings.Contains(joined, "HOME=/tmp/test") {
		t.Fatalf("expected base env preserved, got %v", got)
	}
	if strings.Contains(joined, "GIT_CONFIG_KEY_0=user.name") {
		t.Fatalf("expected stale GIT_CONFIG_KEY_0 stripped, got %v", got)
	}
	for _, want := range []string{
		"GIT_CONFIG_COUNT=4",
		"GIT_CONFIG_VALUE_0=https://",
		"GIT_CONFIG_VALUE_2=ssh://",
		"GIT_CONFIG_VALUE_3=git@",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
}

func TestParseCodyncSendJSONHandlesNoisyPrefixAndCleanPayload(t *testing.T) {
	raw := "notice: waiting\n{\"botId\":\"reviewer\",\"entryId\":\"e1\",\"turn\":\"t2\",\"status\":\"completed\",\"reply\":\"LGTM, 2 tests passed\"}\n"
	parsed, ok := parseCodyncSendJSON(raw)
	if !ok {
		t.Fatal("expected parseCodyncSendJSON to succeed")
	}
	if parsed.BotID != "reviewer" || parsed.Status != "completed" || !strings.Contains(parsed.Reply, "LGTM") {
		t.Fatalf("unexpected parsed result: %+v", parsed)
	}
	if _, ok := parseCodyncSendJSON("not json at all"); ok {
		t.Fatal("expected invalid JSON to return false")
	}
}

func TestAskCodyncRejectsUnsafeBotNames(t *testing.T) {
	rec := AskCodync(t.Context(), "bad bot; rm -rf /", "hello")
	if rec.State != "invalid_arguments" {
		t.Fatalf("expected invalid_arguments, got %+v", rec)
	}
}

func TestIsGitRepoDetectsPlainDirectoryVsGitRepo(t *testing.T) {
	plain := t.TempDir()
	if IsGitRepo(plain) {
		t.Fatalf("expected plain tempdir not to be git repo: %s", plain)
	}
	// Check repo root above runner/
	repoRoot := filepath.Dir(mustGetwd(t))
	if _, err := os.Stat(filepath.Join(repoRoot, ".git")); err == nil {
		if !IsGitRepo(repoRoot) {
			t.Fatalf("expected repo root %s to be detected as git repo", repoRoot)
		}
	}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}
