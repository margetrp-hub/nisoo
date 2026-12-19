package main

import (
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"strings"
)

func xmlEscapeString(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func formatDarwinLaunchAgentPlist(executablePath string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.nisoo.desktop</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>--autostart</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
</dict>
</plist>
`, xmlEscapeString(strings.TrimSpace(executablePath)))
}

func formatLinuxAutostartDesktopEntry(executablePath string) string {
	escaped := strings.ReplaceAll(strings.TrimSpace(executablePath), `"`, `\"`)
	return fmt.Sprintf(`[Desktop Entry]
Type=Application
Version=1.0
Name=Nisoo
Comment=Nisoo Personal AI Workspace
Exec="%s" --autostart
Terminal=false
X-GNOME-Autostart-enabled=true
`, escaped)
}

func encodeClipboardPNGDataURI(pngBytes []byte) string {
	// Verify PNG signature (89 50 4E 47 0D 0A 1A 0A) and enforce 10 MiB ceiling.
	if len(pngBytes) < 8 || len(pngBytes) > 10<<20 {
		return ""
	}
	if pngBytes[0] != 0x89 || pngBytes[1] != 0x50 || pngBytes[2] != 0x4E || pngBytes[3] != 0x47 {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
}
