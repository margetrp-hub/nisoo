package textguard

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{10,}\b`),
	regexp.MustCompile(`(?i)(api[_-]?key|token|secret|password)\s*[:=]\s*[^\s"']{6,}`),
}

// MaskSecrets redacts bearer tokens, API keys, and inline secret assignments.
func MaskSecrets(input string) string {
	out := input
	for _, re := range secretPatterns {
		out = re.ReplaceAllString(out, "[REDACTED]")
	}
	return out
}

// SanitizeCommandReceipt masks secrets and applies bounded head 1/3 + tail 2/3 truncation.
func SanitizeCommandReceipt(cmd, output string, maxBytes int) (redactedCmd string, boundedOutput string, truncated bool) {
	redactedCmd = MaskSecrets(strings.TrimSpace(cmd))
	cleanOut := MaskSecrets(output)
	if maxBytes <= 0 || len(cleanOut) <= maxBytes {
		return redactedCmd, cleanOut, false
	}
	headLen := maxBytes / 3
	tailLen := maxBytes - headLen
	for headLen > 0 && headLen < len(cleanOut) && !utf8.RuneStart(cleanOut[headLen]) {
		headLen--
	}
	tailStart := len(cleanOut) - tailLen
	if tailStart < headLen {
		tailStart = headLen
	}
	for tailStart < len(cleanOut) && !utf8.RuneStart(cleanOut[tailStart]) {
		tailStart++
	}
	marker := fmt.Sprintf("\n... [已按 1/3 头 + 2/3 尾截断，原始 %d 字节] ...\n", len(cleanOut))
	return redactedCmd, cleanOut[:headLen] + marker + cleanOut[tailStart:], true
}
