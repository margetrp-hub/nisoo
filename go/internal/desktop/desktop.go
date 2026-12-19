package desktop

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// ReadyPrefix is printed by the Go kernel in --desktop mode once HTTP listeners
// are bound and ready for the native desktop shell to reverse-proxy.
const ReadyPrefix = "ERDAI_DESKTOP_READY:"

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

// AcquireInstanceLock creates a PID lockfile inside dataDir to guard against
// duplicate desktop kernel instances sharing one SQLite database. If a previous
// lockfile belongs to a dead PID, the stale lock is cleaned and reclaimed.
func AcquireInstanceLock(dataDir string) (release func(), alreadyRunning bool, err error) {
	cleanDir := filepath.Clean(strings.TrimSpace(dataDir))
	if cleanDir == "" || cleanDir == "." {
		cleanDir = "data"
	}
	if err = os.MkdirAll(cleanDir, 0o700); err != nil {
		return nil, false, fmt.Errorf("create lock directory: %w", err)
	}
	lockPath := filepath.Join(cleanDir, "erdai-desktop.lock")
	for attempt := 0; attempt < 2; attempt++ {
		f, openErr := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if openErr == nil {
			_, _ = f.WriteString(strconv.Itoa(os.Getpid()))
			_ = f.Close()
			return func() {
				_ = os.Remove(lockPath)
			}, false, nil
		}
		if !errors.Is(openErr, os.ErrExist) {
			return nil, false, fmt.Errorf("acquire lockfile: %w", openErr)
		}
		raw, readErr := os.ReadFile(lockPath)
		if readErr == nil {
			if pid, parseErr := strconv.Atoi(strings.TrimSpace(string(raw))); parseErr == nil && pid > 0 {
				if processExists(pid) {
					return nil, true, nil
				}
			}
		}
		// Previous holder died without cleanup; remove stale lock and retry once.
		_ = os.Remove(lockPath)
	}
	return nil, false, fmt.Errorf("failed to acquire desktop instance lock at %s", lockPath)
}

func processExists(pid int) bool {
	return probeProcessAlive(pid)
}
