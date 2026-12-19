package main

import (
	"testing"
	"time"
)

func TestSanitizeForegroundWindowPrivacyBlacklist(t *testing.T) {
	cases := []struct {
		title string
		proc  string
	}{
		{"1Password — Personal Vault", `C:\Apps\1Password.exe`},
		{"Bitwarden Password Manager", `C:\Program Files\Bitwarden\Bitwarden.exe`},
		{"支付宝 - 收银台 - Google Chrome", `C:\Program Files\Google\Chrome\Application\chrome.exe`},
		{"新 InPrivate 窗口 - Microsoft Edge", `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`},
		{"Sign in to GitHub - Chrome", `chrome.exe`},
		{"MetaMask Wallet Seed Phrase", `chrome.exe`},
	}
	for _, tc := range cases {
		snap := SanitizeForegroundWindow(tc.title, tc.proc)
		if !snap.Blocked || snap.Category != "privacy_shielded" || snap.SafeTitle != "[隐私已屏蔽]" {
			t.Fatalf("expected privacy block for (%q, %q), got %+v", tc.title, tc.proc, snap)
		}
	}

	safe := SanitizeForegroundWindow("assistant-chat.tsx - doubao-agent-core - Visual Studio Code", `C:\VSCode\Code.exe`)
	if safe.Blocked || safe.Category != "coding" || safe.AppName != "VS Code" {
		t.Fatalf("expected safe coding classification, got %+v", safe)
	}
}

func TestLateNightCareNudgeDeduplication(t *testing.T) {
	snap := ForegroundSnapshot{Enabled: true, Blocked: false, Category: "coding", AppName: "VS Code"}
	night := time.Date(2026, 12, 1, 23, 45, 0, 0, time.Local)
	should, key := ShouldCareNudgeLateNight(night, "", snap)
	if !should || key == "" {
		t.Fatalf("expected first late-night nudge, got should=%v key=%q", should, key)
	}
	afterMidnight := time.Date(2026, 12, 2, 1, 15, 0, 0, time.Local)
	should2, _ := ShouldCareNudgeLateNight(afterMidnight, key, snap)
	if should2 {
		t.Fatal("expected midnight in same night session not to trigger duplicate nudge")
	}
	blockedSnap := ForegroundSnapshot{Enabled: true, Blocked: true, Category: "privacy_shielded"}
	if s3, _ := ShouldCareNudgeLateNight(night, "", blockedSnap); s3 {
		t.Fatal("privacy_shielded window must not trigger nudge")
	}
}
