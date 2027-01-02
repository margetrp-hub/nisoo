// Package desktop provides local desktop data-dir resolution, single-instance
// locking, and ready-line signaling for the Nisoo core runtime.
package desktop

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// ReadyPrefix is printed by the Go kernel in --desktop mode once HTTP listeners
// are bound and ready for the native desktop shell to reverse-proxy.
const ReadyPrefix = "NISOO_DESKTOP_READY:"

// ReadyBanner is emitted as JSON right after ReadyPrefix on stdout.
type ReadyBanner struct {
	Ready    bool   `json:"ready"`
	AdminURL string `json:"adminUrl"`
	CoreURL  string `json:"coreUrl"`
	BootPath string `json:"bootPath"`
	DataDir  string `json:"dataDir"`
	Version  string `json:"version"`
}

// DefaultDataDir resolves the standard per-user application data directory for
// native desktop runs across Windows, macOS, and Linux.
func DefaultDataDir() string {
	switch runtime.GOOS {
	case "windows":
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			return filepath.Join(localAppData, "ErDai")
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			return filepath.Join(home, "Library", "Application Support", "ErDai")
		}
	default:
		if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
			return filepath.Join(xdg, "erdai")
		}
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			return filepath.Join(home, ".local", "share", "erdai")
		}
	}
	return "./data"
}

// ListenAddr binds a TCP listener, supporting dynamic ports such as 127.0.0.1:0,
// and returns the listener alongside the resolved host:port string.
func ListenAddr(addr string) (net.Listener, string, error) {
	ln, err := net.Listen("tcp", strings.TrimSpace(addr))
	if err != nil {
		return nil, "", err
	}
	return ln, ln.Addr().String(), nil
}

var (
	activeInstanceLocksMu sync.Mutex
	activeInstanceLocks   = map[string]struct{}{}
)

func lockMapKey(lockPath string) string {
	if abs, err := filepath.Abs(lockPath); err == nil {
		lockPath = abs
	}
	lockPath = filepath.Clean(lockPath)
	if runtime.GOOS == "windows" {
		return strings.ToLower(lockPath)
	}
	return lockPath
}

// AcquireInstanceLock acquires an OS-enforced advisory file lock inside dataDir
// to guard against duplicate desktop kernel instances sharing one SQLite database.
// Because the OS releases the lock automatically on process crash, stale lockfiles
// from dead processes are reclaimed atomically without PID-reuse races.
func AcquireInstanceLock(dataDir string) (release func(), alreadyRunning bool, err error) {
	cleanDir := filepath.Clean(strings.TrimSpace(dataDir))
	if cleanDir == "" || cleanDir == "." {
		cleanDir = "data"
	}
	if err = os.MkdirAll(cleanDir, 0o700); err != nil {
		return nil, false, fmt.Errorf("create lock directory: %w", err)
	}
	lockPath := filepath.Join(cleanDir, "nisoo.lock")
	key := lockMapKey(lockPath)

	activeInstanceLocksMu.Lock()
	if _, held := activeInstanceLocks[key]; held {
		activeInstanceLocksMu.Unlock()
		return nil, true, nil
	}
	activeInstanceLocks[key] = struct{}{}
	activeInstanceLocksMu.Unlock()

	releaseKey := func() {
		activeInstanceLocksMu.Lock()
		delete(activeInstanceLocks, key)
		activeInstanceLocksMu.Unlock()
	}

	f, openErr := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if openErr != nil {
		releaseKey()
		return nil, false, fmt.Errorf("acquire lockfile: %w", openErr)
	}
	locked, lockErr := tryLockFile(f)
	if lockErr != nil {
		_ = f.Close()
		releaseKey()
		return nil, false, fmt.Errorf("lock instance file: %w", lockErr)
	}
	if !locked {
		_ = f.Close()
		releaseKey()
		return nil, true, nil
	}

	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = f.WriteString(strconv.Itoa(os.Getpid()))

	var once sync.Once
	return func() {
		once.Do(func() {
			unlockFile(f)
			_ = f.Close()
			_ = os.Remove(lockPath)
			releaseKey()
		})
	}, false, nil
}
