package main

import (
	"strings"
	"time"
)

// ForegroundSnapshot represents sanitized, non-screenshot foreground activity context.
type ForegroundSnapshot struct {
	Enabled     bool   `json:"enabled"`
	PausedUntil string `json:"pausedUntil,omitempty"`
	Category    string `json:"category"` // coding | writing | browsing | media | idle | privacy_shielded | disabled
	AppName     string `json:"appName,omitempty"`
	SafeTitle   string `json:"safeTitle,omitempty"`
	Blocked     bool   `json:"blocked"`
	UpdatedAt   string `json:"updatedAt"`
}

var foregroundPrivacyKeywords = []string{
	"1password", "bitwarden", "keepass", "lastpass", "dashlane", "enpass", "nordpass",
	"authenticator", "authy",
	"inprivate", "incognito", "private browsing", "无痕", "隐私浏览", "隐身窗口",
	"alipay", "支付宝", "wechat pay", "微信支付", "网银", "银行", "paypal", "stripe checkout",
	"checkout", "付款", "支付", "收银台",
	"login", "sign in", "log in", "登录", "密码", "password", "passkey", "otp", "验证码",
	"metamask", "ledger live", "trezor", "seed phrase", "助记词", "私钥", "private key",
	"keychain", "credential manager", "凭据管理器", "windows 安全中心",
}

// SanitizeForegroundWindow strips sensitive titles and classifies safe foreground context.
func SanitizeForegroundWindow(rawTitle, procPath string) ForegroundSnapshot {
	snap := ForegroundSnapshot{
		Enabled:   true,
		UpdatedAt: time.Now().Format(time.RFC3339),
	}
	title := strings.TrimSpace(rawTitle)
	trimmedProc := strings.TrimSpace(procPath)
	baseExe := trimmedProc
	if idx := strings.LastIndexAny(trimmedProc, `/\`); idx >= 0 {
		baseExe = trimmedProc[idx+1:]
	}
	baseExe = strings.TrimSpace(baseExe)
	if baseExe == "." || baseExe == "/" || baseExe == `\` {
		baseExe = ""
	}
	combinedLower := strings.ToLower(title + " " + baseExe)
	for _, kw := range foregroundPrivacyKeywords {
		if strings.Contains(combinedLower, kw) {
			snap.Blocked = true
			snap.Category = "privacy_shielded"
			snap.AppName = "隐私受保护窗口"
			snap.SafeTitle = "[隐私已屏蔽]"
			return snap
		}
	}

	if title == "" && baseExe == "" {
		snap.Category = "idle"
		return snap
	}

	appLower := strings.ToLower(baseExe)
	titleLower := strings.ToLower(title)
	switch {
	case strings.Contains(appLower, "code") || strings.Contains(appLower, "cursor") ||
		strings.Contains(appLower, "goland") || strings.Contains(appLower, "idea") ||
		strings.Contains(appLower, "pycharm") || strings.Contains(appLower, "wt.exe") ||
		strings.Contains(appLower, "powershell") || strings.Contains(appLower, "windowsterminal") ||
		strings.Contains(titleLower, ".go") || strings.Contains(titleLower, ".ts") || strings.Contains(titleLower, ".tsx"):
		snap.Category = "coding"
	case strings.Contains(appLower, "obsidian") || strings.Contains(appLower, "notion") ||
		strings.Contains(appLower, "winword") || strings.Contains(appLower, "typora") ||
		strings.Contains(titleLower, ".md"):
		snap.Category = "writing"
	case strings.Contains(appLower, "vlc") || strings.Contains(appLower, "potplayer") ||
		strings.Contains(appLower, "spotify") || strings.Contains(appLower, "cloudmusic") ||
		strings.Contains(titleLower, "bilibili") || strings.Contains(titleLower, "youtube"):
		snap.Category = "media"
	default:
		snap.Category = "browsing"
	}

	snap.AppName = friendlyAppName(baseExe)
	runes := []rune(title)
	if len(runes) > 64 {
		title = string(runes[:64]) + "…"
	}
	snap.SafeTitle = title
	return snap
}

func friendlyAppName(baseExe string) string {
	lower := strings.ToLower(strings.TrimSuffix(baseExe, ".exe"))
	switch lower {
	case "code":
		return "VS Code"
	case "windowsterminal", "wt":
		return "Terminal"
	case "msedge":
		return "Edge"
	case "chrome":
		return "Chrome"
	case "wechat", "weixin":
		return "微信"
	case "qq":
		return "QQ"
	case "obsidian":
		return "Obsidian"
	case "":
		return "桌面应用"
	default:
		return strings.TrimSuffix(baseExe, ".exe")
	}
}

// ShouldCareNudgeLateNight returns true at most once per night during 23:30-04:30 when actively working.
func ShouldCareNudgeLateNight(now time.Time, lastNudgeDate string, snap ForegroundSnapshot) (bool, string) {
	if !snap.Enabled || snap.Blocked || snap.Category == "idle" || snap.Category == "disabled" {
		return false, lastNudgeDate
	}
	minOfDay := now.Hour()*60 + now.Minute()
	lateNight := minOfDay >= 23*60+30 || minOfDay < 4*60+30
	if !lateNight {
		return false, lastNudgeDate
	}
	// Group 00:00-04:30 with the evening night date so one late session gets at most 1 nudge.
	nightKey := now.Format("2006-01-02")
	if minOfDay < 4*60+30 {
		nightKey = now.Add(-12 * time.Hour).Format("2006-01-02")
	}
	if lastNudgeDate == nightKey {
		return false, lastNudgeDate
	}
	return true, nightKey
}
