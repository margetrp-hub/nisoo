package textguard

import (
	"strings"
	"testing"
)

func TestMaskSecretsRedactsSensitivePatterns(t *testing.T) {
	t.Parallel()
	raw := "Authorization: Bearer supersecret_token_12345 api_key=sk-abcdefghijklm password: mypassword99"
	got := MaskSecrets(raw)
	for _, leak := range []string{"supersecret_token_12345", "sk-abcdefghijklm", "mypassword99"} {
		if strings.Contains(got, leak) {
			t.Fatalf("leaked %q in %q", leak, got)
		}
	}
}

func TestSanitizeCommandReceiptTruncatesHeadOneThirdTailTwoThirds(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("H", 40)
	mid := strings.Repeat("M", 200)
	tail := strings.Repeat("T", 80)
	cmd, out, truncated := SanitizeCommandReceipt("curl -H 'Bearer tok_abcdef123456'", head+mid+tail, 90)
	if !truncated {
		t.Fatal("expected truncation")
	}
	if strings.Contains(cmd, "tok_abcdef123456") {
		t.Fatalf("command leaked secret: %q", cmd)
	}
	if !strings.HasPrefix(out, strings.Repeat("H", 30)) {
		t.Fatalf("expected 1/3 head preserved, got prefix %q", out[:30])
	}
	if !strings.HasSuffix(out, strings.Repeat("T", 60)) {
		t.Fatalf("expected 2/3 tail preserved, got suffix %q", out[len(out)-60:])
	}
}
