package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func FindExecutable(explicitPath string, candidates ...string) string {
	if p := strings.TrimSpace(explicitPath); p != "" {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
		return ""
	}
	for _, name := range candidates {
		if found, err := exec.LookPath(name); err == nil && found != "" {
			return found
		}
	}
	if runtime.GOOS == "windows" {
		appData := os.Getenv("APPDATA")
		localAppData := os.Getenv("LOCALAPPDATA")
		userProfile := os.Getenv("USERPROFILE")
		var searchDirs []string
		if appData != "" {
			searchDirs = append(searchDirs, filepath.Join(appData, "npm"))
		}
		if nodeGlobal := strings.TrimSpace(os.Getenv("NODE_GLOBAL_BIN")); nodeGlobal != "" {
			searchDirs = append(searchDirs, nodeGlobal)
		}
		if localAppData != "" {
			searchDirs = append(searchDirs,
				filepath.Join(localAppData, "Programs", "Antigravity", "bin"),
				filepath.Join(localAppData, "Programs", "antigravity"),
				filepath.Join(localAppData, "Microsoft", "WinGet", "Links"),
			)
		}
		if userProfile != "" {
			searchDirs = append(searchDirs,
				filepath.Join(userProfile, "AppData", "Local", "Programs", "Antigravity", "bin"),
				filepath.Join(userProfile, ".local", "bin"),
				filepath.Join(userProfile, ".opencode", "bin"),
			)
		}
		for _, dir := range searchDirs {
			for _, name := range candidates {
				for _, ext := range []string{"", ".exe", ".cmd", ".bat"} {
					full := filepath.Join(dir, name+ext)
					if info, err := os.Stat(full); err == nil && !info.IsDir() {
						return full
					}
				}
			}
		}
	}
	return ""
}
