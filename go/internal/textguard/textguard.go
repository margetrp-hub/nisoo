// Package textguard redacts secrets and applies bounded head/tail truncation to
// command receipts and execution logs.
package textguard

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{10,}\b`),
	regexp.MustCompile(`(?i)(api[_-]?key|token|secret|password)\s*[:=]\s*[^\s"']{6,}`),
}

var forgedDelimiterTagPattern = regexp.MustCompile(`(?i)<\s*(/?)\s*(trigger_message|system|system_instruction|tool_result|approval_decision|decision_answer|internal_context)\b[^>]*>`)

var mentionTokenPattern = regexp.MustCompile(`(?:^|[\s,，。！？!?:：;；(（\[【])@([A-Za-z0-9_\-\p{Han}]{1,32})`)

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

// StripControlAndBidi removes ASCII/Unicode C0/C1 control characters (except \n, \r, \t)
// as well as Unicode bidirectional override / directional isolate characters and zero-width
// spoofing characters so untrusted input cannot visually disguise mentions or tags.
func StripControlAndBidi(input string) string {
	if input == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(input))
	for _, r := range input {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteRune(r)
		case r >= 0x202A && r <= 0x202E: // LRE, RLE, PDF, LRO, RLO
			continue
		case r >= 0x2066 && r <= 0x2069: // LRI, RLI, FSI, PDI
			continue
		case r == 0x200B || r == 0x200C || r == 0x200D || r == 0x200E || r == 0x200F || r == 0x061C || r == 0xFEFF:
			continue
		case unicode.IsControl(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// NeutralizeControlTags escapes forged runtime XML/system envelope tags in user-supplied text.
func NeutralizeControlTags(input string) string {
	if input == "" {
		return ""
	}
	clean := StripControlAndBidi(input)
	return forgedDelimiterTagPattern.ReplaceAllStringFunc(clean, func(match string) string {
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(match, "<"), ">"))
		return "[escaped-tag:" + inner + "]"
	})
}

// MaskNonMentionText replaces fenced code blocks, inline code spans, Markdown blockquotes,
// and paired quotes ("...", '...', “...”, ‘...’, 「...」, 『...』) with spaces so downstream
// @mention routers never trigger on quoted examples or source code snippets.
func MaskNonMentionText(input string) string {
	clean := StripControlAndBidi(input)
	if clean == "" {
		return ""
	}
	lines := strings.Split(clean, "\n")
	maskedLines := make([]string, len(lines))
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0

	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			ch := trimmed[0]
			runLen := 0
			for runLen < len(trimmed) && trimmed[runLen] == ch {
				runLen++
			}
			if runLen >= 3 {
				if !inFence {
					inFence = true
					fenceChar = ch
					fenceLen = runLen
					maskedLines[i] = ""
					continue
				}
				if ch == fenceChar && runLen >= fenceLen && strings.TrimSpace(trimmed[runLen:]) == "" {
					inFence = false
					fenceChar = 0
					fenceLen = 0
					maskedLines[i] = ""
					continue
				}
			}
		}
		if inFence {
			maskedLines[i] = ""
			continue
		}
		if strings.HasPrefix(trimmed, ">") {
			maskedLines[i] = ""
			continue
		}
		maskedLines[i] = maskInlineCodeAndQuotes(line)
	}
	return strings.Join(maskedLines, "\n")
}

func maskInlineCodeAndQuotes(line string) string {
	runes := []rune(line)
	out := make([]rune, 0, len(runes))
	for i := 0; i < len(runes); {
		r := runes[i]
		// Inline backtick span (handles multi-backtick fences like ``foo``).
		if r == '`' {
			ticks := 0
			for i+ticks < len(runes) && runes[i+ticks] == '`' {
				ticks++
			}
			end := findClosingRunes(runes, i+ticks, '`', ticks)
			if end >= 0 {
				out = append(out, ' ')
				i = end + ticks
				continue
			}
		}
		// Paired quotes: ASCII and CJK smart quotes.
		if closer, isQuote := pairedQuoteCloser(r); isQuote {
			// Avoid treating apostrophes inside English contractions (e.g., don't @bot) as quotes.
			if r == '\'' && i > 0 && unicode.IsLetter(runes[i-1]) {
				out = append(out, r)
				i++
				continue
			}
			end := findClosingQuote(runes, i+1, closer)
			if end >= 0 {
				out = append(out, ' ')
				i = end + 1
				continue
			}
		}
		out = append(out, r)
		i++
	}
	return string(out)
}

func pairedQuoteCloser(r rune) (rune, bool) {
	switch r {
	case '"':
		return '"', true
	case '\'':
		return '\'', true
	case '“':
		return '”', true
	case '‘':
		return '’', true
	case '「':
		return '」', true
	case '『':
		return '』', true
	default:
		return 0, false
	}
}

func findClosingRunes(runes []rune, start int, target rune, count int) int {
	for i := start; i+count <= len(runes); i++ {
		matched := true
		for k := 0; k < count; k++ {
			if runes[i+k] != target {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

func findClosingQuote(runes []rune, start int, closer rune) int {
	for i := start; i < len(runes); i++ {
		if runes[i] == '\\' && i+1 < len(runes) {
			i++
			continue
		}
		if runes[i] == closer {
			return i
		}
	}
	return -1
}

// ExtractSafeMentions returns unique lowercase @handle targets outside code blocks,
// blockquotes, and paired quotes, preserving order of first appearance.
func ExtractSafeMentions(input string) []string {
	masked := MaskNonMentionText(input)
	if masked == "" {
		return nil
	}
	matches := mentionTokenPattern.FindAllStringSubmatch(masked, -1)
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		handle := strings.ToLower(strings.TrimSpace(m[1]))
		if handle == "" || seen[handle] {
			continue
		}
		seen[handle] = true
		out = append(out, handle)
	}
	return out
}
