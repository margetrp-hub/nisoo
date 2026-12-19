//go:build !windows

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

func readClipboardImageNative() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	switch runtime.GOOS {
	case "darwin":
		tmpDir, err := os.MkdirTemp("", "nisoo-clip-*")
		if err != nil {
			return "", nil
		}
		defer os.RemoveAll(tmpDir)
		outPath := filepath.Join(tmpDir, "clip.png")
		script := `set outFile to POSIX file "` + outPath + `"
try
  set imgData to the clipboard as «class PNGf»
  set fRef to open for access outFile with write permission
  write imgData to fRef
  close access fRef
on error
  try
    close access outFile
  end try
end try`
		_ = exec.CommandContext(ctx, "osascript", "-e", script).Run()
		data, err := os.ReadFile(outPath)
		if err != nil {
			return "", nil
		}
		return encodeClipboardPNGDataURI(data), nil
	case "linux":
		for _, candidate := range [][]string{
			{"wl-paste", "--no-newline", "--type", "image/png"},
			{"xclip", "-selection", "clipboard", "-t", "image/png", "-o"},
		} {
			if _, lookErr := exec.LookPath(candidate[0]); lookErr != nil {
				continue
			}
			out, err := exec.CommandContext(ctx, candidate[0], candidate[1:]...).Output()
			if err == nil && len(out) > 8 {
				if uri := encodeClipboardPNGDataURI(out); uri != "" {
					return uri, nil
				}
			}
		}
	}
	return "", nil
}
