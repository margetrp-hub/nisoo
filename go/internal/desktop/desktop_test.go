package desktop

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestAcquireInstanceLockAdvisoryAndStaleReclaim(t *testing.T) {
	t.Parallel()
	lockDir := t.TempDir()

	release, already, err := AcquireInstanceLock(lockDir)
	if err != nil || already {
		t.Fatalf("first AcquireInstanceLock failed: already=%v err=%v", already, err)
	}

	// Second acquisition while held in same process reports alreadyRunning=true.
	_, secondAlready, err := AcquireInstanceLock(lockDir)
	if err != nil || !secondAlready {
		t.Fatalf("second AcquireInstanceLock should report alreadyRunning=true, got already=%v err=%v", secondAlready, err)
	}
	release()
	// Double release must be idempotent.
	release()

	// Stale unlocked lockfile left by a dead PID is atomically reclaimed.
	stalePath := filepath.Join(lockDir, "erdai-desktop.lock")
	if err := os.WriteFile(stalePath, []byte(strconv.Itoa(99999999)), 0o600); err != nil {
		t.Fatal(err)
	}
	release2, already2, err := AcquireInstanceLock(lockDir)
	if err != nil || already2 {
		t.Fatalf("stale lock reclaim failed: already=%v err=%v", already2, err)
	}
	release2()
}
