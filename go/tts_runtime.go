// Nisoo Core — Author: ohlao

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"erdai-agent-core/internal/voice"
)

const (
	defaultTTSTimeoutSeconds  = 60
	defaultTTSMaxChars        = 260
	maxTTSAudioBytes          = 12 * 1024 * 1024
	maxTTSSilkBytes           = 8 * 1024 * 1024
	defaultTTSVoiceID         = "eve"
	defaultTTSLanguage        = "zh"
	defaultGroupTTSProb       = 0.12
	defaultGroupTTSCooldown   = 1800
	defaultVoiceModeTTL       = 30 * time.Minute
)

var defaultTTSTriggerKeywords = []string{
	"语音",
	"发语音",
	"用语音",
	"语音回复",
	"语音说说",
	"语音回我",
	"语音互动",
	"语音模式",
	"语音聊",
	"语音陪我",
	"念一下",
	"听听声音",
	"读一下",
	"说句话",
	"讲两句",
	"开口说",
	"给我听听",
	"语音哄",
	"用声音",
	"唱歌",
	"唱个歌",
	"唱首歌",
	"唱两句",
	"哼歌",
	"哼个歌",
	"哼两句",
	"清唱",
	"来首歌",
	"来一首",
	"唱一首",
	"唱几句",
	"唱一段",
	"再唱",
	"哄我睡",
	"讲个故事",
	"睡前故事",
	"念首诗",
	"tts",
}

var (
	voicePerformanceRequestRe = regexp.MustCompile(`(?i)(?:唱歌|唱(?:个|首|一首|两句|几句|段|一段|支)?(?:歌|曲|小调|摇篮曲)?|再唱(?:一首|两句|几句|一段)?|换(?:一首|首歌)|来(?:首|一首)歌|清唱|哼(?:歌|个歌|首歌|两句|几句|一段|小调)|唱首[^\s，。！？,.!?]{1,14}|哄我睡|语音哄|讲(?:个|一个)?(?:睡前)?故事|睡前故事|念首诗|背首诗)`)
	ttsNegatedRe              = regexp.MustCompile(`(?i)(?:(?:不要|别|不用|停止|关闭|退出|取消|关掉|别再|暂停)[^，。！？,.!?\r\n]{0,5}(?:发语音|用语音|语音互动|语音模式|语音回复|语音聊|语音|用声音|念一下|读一下)|^(?:切回打字|换成打字|打字聊吧?|文字聊吧?)[！!。.~～]*$)`)
	voiceModeEnableRe    = regexp.MustCompile(`(?i)^(?:请|帮我|给我|把|现在|咱们|我们来|可以|能|能不能|麻烦)?(?:开启|打开|进入|切到|切换到|启动|开始)(?:一下)?(?:语音互动模式|语音互动|语音模式|语音聊天模式|语音陪聊|持续语音)[！!。.~～吗呀呢吧]*$|^/语音(?:模式|互动)?(?:\s+(?:开|开启|on))?$|^(?:以后|接下来|下面|待会)(?:都)?(?:用语音|发语音)(?:聊|聊天|回复|回我|陪我|互动)[！!。.~～吧呀]*$`)
	voiceModeDisableRe   = regexp.MustCompile(`(?i)^(?:请|帮我|把|现在)?(?:关闭|退出|停止|取消|关掉|结束)(?:一下)?(?:语音互动模式|语音互动|语音模式|语音聊天模式|语音聊天|语音回复|持续语音)[！!。.~～吧呀]*$|^/语音(?:模式|互动)?\s+(?:关|关闭|off)$|^(?:切回打字|换成打字|打字聊吧?|文字聊吧?|别发语音了|不用发语音了)[！!。.~～]*$`)
	ttsCodeBlockRe       = regexp.MustCompile("(?s)```.*?```")
	ttsURLRe             = regexp.MustCompile(`https?://\S+`)
	ttsVoiceStageLabelRe = regexp.MustCompile(`(?i)[（(\[]\s*(?:语音|声音|音频|voice)\s*[:：]\s*([^）)\]]+?)\s*[）)\]]`)
	ttsVoiceMarkerRe     = regexp.MustCompile(`(?i)(?:[\[（(]\s*(?:语音|声音|音频|发语音|语音回复|voice)\s*[\]）)]|\*\s*(?:发语音|语音|语音回复)\s*\*)`)
	ttsMarkdownRe        = regexp.MustCompile("[*_`#>~～]+")
	ttsEmojiRe           = regexp.MustCompile("[\U0001F300-\U0001FAFF\u2600-\u27BF\uFE00-\uFE0F\u200D]+")
	ttsASCIIEmoticonRe   = regexp.MustCompile(`(?i)\b(?:qwq|qaq|owo|uwu)\b|>_<|T_T|QQ\s*|[（(][￣▽ωдﾟ^><\-\s\\/oO*•̀•́]+[)）]`)
	ttsRoleSlashCmdRe    = regexp.MustCompile(`/(?:切换角色|角色)\s+`)
	ttsOtherActionCueRe  = regexp.MustCompile(`（[^）\r\n]{1,24}）|\([\p{Han}，、。\s]{1,16}\)`)
	ttsVocalCueParenRe   = regexp.MustCompile(`(?i)[（(]\s*(?:轻?笑|偷笑|咯咯笑|微笑|叹气|轻叹|无奈|停顿|顿了顿|略停|sigh|laugh|chuckle|giggle|pause)\s*[)）]`)
	ttsEllipsisRe        = regexp.MustCompile(`\.{4,}|…{2,}`)
	ttsWhitespaceRe      = regexp.MustCompile(`\s+`)
	ttsMusicNoteRe       = regexp.MustCompile(`[♪♫♬♩🎙️🎵🎶]+`)
	ttsFishLaughCueRe    = regexp.MustCompile(`(?i)[（(]\s*(?:轻?笑|偷笑|咯咯笑|噗嗤|笑|chuckle|giggle|laugh)\s*[)）]`)
	ttsFishSighCueRe     = regexp.MustCompile(`(?i)[（(]\s*(?:叹气|轻叹|叹了口气|sigh)\s*[)）]`)
	ttsGeminiPauseCueRe  = regexp.MustCompile(`(?i)[（(]\s*(?:停顿|顿了顿|略停|pause|short pause)\s*[)）]`)
)

var (
	geminiTTSQuarantine     sync.Map
	spokenBodyStageActionRe = regexp.MustCompile(`[（(](?:翻白眼|小声|嘀咕|摊手|托腮|点头|摇头|眨眼|托脸)[）)]`)
)

func isVoicePerformanceRequest(message string) bool {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" || ttsNegatedRe.MatchString(trimmed) {
		return false
	}
	return voicePerformanceRequestRe.MatchString(trimmed)
}

func isVoicePerformanceForContext(ctx context.Context, runID, message string) bool {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" || ttsNegatedRe.MatchString(trimmed) {
		return false
	}
	if voicePerformanceRequestRe.MatchString(trimmed) {
		return true
	}
	if route, ok := patchRouteForContextOrRun(ctx, runID); ok && isPatchRouteVoicePerformance(route) {
		return true
	}
	return false
}

type grokTTSPolicy struct {
	Enabled                bool     `json:"ttsEnabled"`
	Engine                 string   `json:"ttsEngine"`
	Model                  string   `json:"ttsModel"`
	APIBase                string   `json:"ttsApiBase"`
	CredentialRef          string   `json:"ttsCredentialRef"`
	VoiceID                string   `json:"ttsVoiceId"`
	Language               string   `json:"ttsLanguage"`
	PersonaIDs             []string `json:"ttsPersonaIds"`
	Always                 bool     `json:"ttsAlways"`
	TriggerKeywords        []string `json:"ttsTriggerKeywords"`
	MaxChars               int      `json:"ttsMaxChars"`
	TimeoutSeconds         int      `json:"ttsTimeoutSeconds"`
	GroupCasualEnabled     *bool    `json:"ttsGroupCasualEnabled"`
	GroupCasualProbability float64  `json:"ttsGroupCasualProbability"`
	GroupCooldownSeconds   int      `json:"ttsGroupCooldownSeconds"`
}

func ttsRequested(message string, policy grokTTSPolicy) bool {
	trimmed := strings.TrimSpace(message)
	if trimmed != "" && ttsNegatedRe.MatchString(trimmed) {
		return false
	}
	if policy.Always {
		return true
	}
	if isVoicePerformanceRequest(trimmed) {
		return true
	}
	message = strings.ToLower(trimmed)
	if message == "" {
		return false
	}
	keywords := policy.TriggerKeywords
	if len(keywords) == 0 {
		keywords = defaultTTSTriggerKeywords
	}
	for _, keyword := range keywords {
		if value := strings.ToLower(strings.TrimSpace(keyword)); value != "" &&
			strings.Contains(message, value) {
			return true
		}
	}
	return false
}

func ttsPersonaAllowed(personaID string, policy grokTTSPolicy) bool {
	personaID = strings.TrimSpace(personaID)
	if personaID == "" {
		return false
	}
	if strings.EqualFold(personaID, "doubao-ai") {
		personaID = "doubao"
	}
	personas := policy.PersonaIDs
	if len(personas) == 0 {
		return true
	}
	for _, candidate := range personas {
		c := strings.TrimSpace(candidate)
		if c == "*" || strings.EqualFold(personaID, c) {
			return true
		}
	}
	return false
}

func stripVoiceStageAnnotations(raw string) string {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return ""
	}
	if !ttsVoiceStageLabelRe.MatchString(cleaned) && !ttsVoiceMarkerRe.MatchString(cleaned) {
		return raw
	}
	if match := ttsVoiceStageLabelRe.FindStringSubmatch(cleaned); len(match) == 2 {
		withoutStage := ttsVoiceStageLabelRe.ReplaceAllString(cleaned, " ")
		withoutStageClean := strings.TrimSpace(ttsVoiceMarkerRe.ReplaceAllString(withoutStage, " "))
		meaningful := strings.Trim(ttsWhitespaceRe.ReplaceAllString(ttsMarkdownRe.ReplaceAllString(withoutStageClean, ""), ""), " \t\r\n，。！？、；：,.!?;~～")
		if len([]rune(meaningful)) >= 4 {
			cleaned = withoutStageClean
		} else {
			cleaned = strings.TrimSpace(match[1])
		}
	}
	cleaned = ttsVoiceMarkerRe.ReplaceAllString(cleaned, " ")
	for strings.Contains(cleaned, "  ") {
		cleaned = strings.ReplaceAll(cleaned, "  ", " ")
	}
	return strings.TrimSpace(cleaned)
}

func stripPhysicalStageActionsForTTS(raw string) string {
	return ttsOtherActionCueRe.ReplaceAllStringFunc(raw, func(match string) string {
		if ttsVocalCueParenRe.MatchString(match) {
			return match
		}
		return " "
	})
}

func stripAllVocalStageCuesForPlainTTS(raw string) string {
	cleaned := ttsVocalCueParenRe.ReplaceAllString(raw, " ")
	cleaned = ttsOtherActionCueRe.ReplaceAllString(cleaned, " ")
	cleaned = ttsWhitespaceRe.ReplaceAllString(cleaned, " ")
	return strings.TrimSpace(cleaned)
}

func cleanTextForTTS(raw string, maxChars int) string {
	cleaned := ttsCodeBlockRe.ReplaceAllString(raw, " ")
	cleaned = ttsURLRe.ReplaceAllString(cleaned, " ")
	cleaned = stripVoiceStageAnnotations(cleaned)
	cleaned = stripPhysicalStageActionsForTTS(cleaned)
	cleaned = ttsRoleSlashCmdRe.ReplaceAllString(cleaned, "切换角色 ")
	cleaned = ttsMusicNoteRe.ReplaceAllString(cleaned, "，")
	cleaned = ttsMarkdownRe.ReplaceAllString(cleaned, "")
	cleaned = ttsEmojiRe.ReplaceAllString(cleaned, " ")
	cleaned = ttsASCIIEmoticonRe.ReplaceAllString(cleaned, " ")
	cleaned = ttsEllipsisRe.ReplaceAllString(cleaned, "…")
	cleaned = ttsWhitespaceRe.ReplaceAllString(cleaned, " ")
	cleaned = strings.TrimSpace(cleaned)
	return truncateTTSText(cleaned, maxChars)
}

var (
	spokenHaHaRe         = regexp.MustCompile(`哈{3,}`)
	spoken233Re          = regexp.MustCompile(`(?i)\b(?:233+|666+|www+)\b`)
	spokenQMarkRe        = regexp.MustCompile(`[？?]{2,}`)
	spokenExclRe         = regexp.MustCompile(`[！!]{2,}`)
	spokenStageRe        = regexp.MustCompile(`[（(](?:笑|轻笑|偷笑|噗嗤|翻白眼|叹气|叹了口气|小声|嘀咕|摊手|托腮|点头|摇头|眨眼|托脸)[）)]`)
	spokenPhraseReplacer = strings.NewReplacer(
		"综上所述，", "说白了就是",
		"需要注意的是，", "不过得留意一下，",
		"因此，", "所以嘛，",
		"此外，", "还有就是，",
		"略略略", "",
	)
)

func humanizeTextForSpokenTTS(personaID, raw string, maxChars int) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	text = spokenStageRe.ReplaceAllString(text, "，")
	text = spokenHaHaRe.ReplaceAllString(text, "哈哈，")
	text = spoken233Re.ReplaceAllString(text, "哈，")
	text = spokenQMarkRe.ReplaceAllString(text, "？")
	text = spokenExclRe.ReplaceAllString(text, "！")
	text = spokenPhraseReplacer.Replace(text)
	_ = personaID
	return cleanTextForTTS(text, maxChars)
}

func humanizeTextWithVocalCuesForTTS(raw string, maxChars int) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	text = spokenBodyStageActionRe.ReplaceAllString(text, "，")
	text = spokenHaHaRe.ReplaceAllString(text, "哈哈，")
	text = spoken233Re.ReplaceAllString(text, "哈，")
	text = spokenQMarkRe.ReplaceAllString(text, "？")
	text = spokenExclRe.ReplaceAllString(text, "！")
	text = spokenPhraseReplacer.Replace(text)
	return cleanTextForTTS(text, maxChars)
}

func ttsVoiceScopeKey(run runRecord) string {
	conv := strings.TrimSpace(runtimeScopeFromRun(run).memoryConversationRef())
	if conv == "" {
		conv = strings.TrimSpace(run.ConversationRef)
	}
	return conv
}

func deterministicGroupSpeechRoll(run runRecord) float64 {
	seed := strings.TrimSpace(run.EventID) + ":" + strings.TrimSpace(run.ID)
	sum := sha256.Sum256([]byte("erdai-group-tts-v1:" + seed))
	val := binary.BigEndian.Uint64(sum[:8])
	return float64(val) / float64(^uint64(0))
}

func (a *AgentRuntime) allowGroupCasualCooldown(conversationRef string, cooldown time.Duration, now time.Time) bool {
	key := strings.TrimSpace(conversationRef)
	if key == "" {
		key = "_default_group"
	}
	a.groupTTSMu.Lock()
	defer a.groupTTSMu.Unlock()
	if a.groupTTSLastAt == nil {
		a.groupTTSLastAt = map[string]time.Time{}
	}
	if last, ok := a.groupTTSLastAt[key]; ok && now.Sub(last) < cooldown {
		return false
	}
	if len(a.groupTTSLastAt) > 256 {
		cutoff := now.Add(-cooldown * 2)
		for k, ts := range a.groupTTSLastAt {
			if ts.Before(cutoff) {
				delete(a.groupTTSLastAt, k)
			}
		}
	}
	a.groupTTSLastAt[key] = now
	return true
}

func casualSpeechBlockedByContent(message, replyText string) bool {
	msgLower := strings.ToLower(strings.TrimSpace(message))
	for _, exact := range []string{"ls", "pwd", "id", "top", "ps"} {
		if msgLower == exact {
			return true
		}
	}
	for _, cmd := range []string{
		"ip addr", "ifconfig", "sudo ", "chmod ", "chown ", "rm -", "ls -",
		"curl ", "wget ", "ping ", "netstat", "ss -", "docker ", "systemctl",
		"cat /", "ssh ", "bash ", "sh -", "whoami", "uname ", "git ",
		"apt ", "apt-get", "yum ", "dnf ", "pip ", "npm ", "brew ", "install ",
	} {
		if strings.Contains(msgLower, cmd) {
			return true
		}
	}
	replyLower := strings.ToLower(strings.TrimSpace(replyText))
	for _, kw := range []string{
		"终端", "命令行", "网卡", "执行工具", "没有权限", "仅限管理员", "管理员",
		"报错", "错误码", "接口状态", "配额", "限流", "无法执行", "暂不支持",
		"目标机器", "ip addr", "sudo", "安装软件", "系统环境", "服务器上", "不执行",
	} {
		if strings.Contains(replyLower, kw) {
			return true
		}
	}
	nonSpace := 0
	asciiAlphaNum := 0
	for _, r := range replyText {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		nonSpace++
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			asciiAlphaNum++
		}
	}
	return nonSpace >= 6 && asciiAlphaNum*4 > nonSpace
}

func (a *AgentRuntime) shouldAttachPersonaSpeech(
	run runRecord,
	message string,
	replyText string,
	policy grokTTSPolicy,
) (bool, bool) {
	return a.shouldAttachPersonaSpeechWithContext(context.Background(), run, message, replyText, policy)
}

func (a *AgentRuntime) shouldAttachPersonaSpeechWithContext(
	ctx context.Context,
	run runRecord,
	message string,
	replyText string,
	policy grokTTSPolicy,
) (bool, bool) {
	if !policy.Enabled || !ttsPersonaAllowed(run.PersonaID, policy) {
		return false, false
	}
	maxChars := policy.MaxChars
	if maxChars <= 0 || maxChars > 2000 {
		maxChars = defaultTTSMaxChars
	}
	if cleanTextForTTS(replyText, maxChars) == "" {
		return false, false
	}
	if ttsNegatedRe.MatchString(strings.TrimSpace(message)) {
		return false, false
	}
	if ttsRequested(message, policy) || isVoicePerformanceForContext(ctx, run.ID, message) {
		return true, false
	}
	if a != nil && a.touchConversationVoiceMode(ttsVoiceScopeKey(run)) {
		if !strings.Contains(replyText, "```") && !strings.Contains(replyText, "http://") && !strings.Contains(replyText, "https://") {
			trimmed := strings.TrimSpace(replyText)
			blocked := false
			for _, errPrefix := range []string{"刚才", "这一步", "没找到", "这个命令", "这个管理指令", "这个系统指令"} {
				if strings.HasPrefix(trimmed, errPrefix) {
					blocked = true
					break
				}
			}
			if !blocked {
				return true, false
			}
		}
	}
	if !strings.EqualFold(strings.TrimSpace(run.ConversationKind), "group") {
		return false, false
	}
	if policy.GroupCasualEnabled != nil && !*policy.GroupCasualEnabled {
		return false, false
	}
	if strings.Contains(replyText, "```") || strings.Contains(replyText, "http://") || strings.Contains(replyText, "https://") {
		return false, false
	}
	trimmedReply := strings.TrimSpace(replyText)
	for _, errPrefix := range []string{"刚才", "这一步", "没找到", "这个命令", "这个管理指令", "这个系统指令"} {
		if strings.HasPrefix(trimmedReply, errPrefix) {
			return false, false
		}
	}
	if casualSpeechBlockedByContent(message, replyText) {
		return false, false
	}
	if explicitVideoGenerationIntent(message) || explicitImageGenerationIntent(message) {
		return false, false
	}
	if route, ok := patchRouteForContextOrRun(ctx, run.ID); ok && isPatchRouteVisualMedia(route) {
		return false, false
	}
	spokenLen := len([]rune(cleanTextForTTS(replyText, maxChars)))
	if spokenLen < 10 || spokenLen > 48 {
		return false, false
	}
	prob := policy.GroupCasualProbability
	if prob <= 0 {
		prob = defaultGroupTTSProb
	}
	if prob > 0.5 {
		prob = 0.5
	}
	if deterministicGroupSpeechRoll(run) >= prob {
		return false, false
	}
	cooldownSec := policy.GroupCooldownSeconds
	if cooldownSec <= 0 {
		cooldownSec = defaultGroupTTSCooldown
	}
	if !a.allowGroupCasualCooldown(ttsVoiceScopeKey(run), time.Duration(cooldownSec)*time.Second, time.Now().UTC()) {
		return false, false
	}
	return true, true
}

func shouldDeliverVoiceOnly(run runRecord, cleanReply string, policy grokTTSPolicy) bool {
	tr := strings.ToLower(strings.TrimSpace(run.Transport))
	if tr == "" || tr == webchatTransport {
		return false
	}
	if strings.Contains(cleanReply, "```") || strings.Contains(cleanReply, "http://") || strings.Contains(cleanReply, "https://") {
		return false
	}
	maxChars := policy.MaxChars
	if maxChars <= 0 || maxChars > 2000 {
		maxChars = defaultTTSMaxChars
	}
	return len([]rune(strings.TrimSpace(cleanReply))) <= maxChars
}

func (a *AgentRuntime) maybeAttachPersonaSpeech(
	ctx context.Context,
	run runRecord,
	message string,
	reply agentReply,
) agentReply {
	if a == nil || a.configStore == nil || strings.TrimSpace(reply.Text) == "" {
		return reply
	}
	if sanitized := stripVoiceStageAnnotations(reply.Text); sanitized != "" {
		reply.Text = sanitized
	}
	policy, policyErr := a.loadVoicePolicy(ctx)
	if policyErr != nil {
		return reply
	}
	maxChars := policy.MaxChars
	if maxChars <= 0 || maxChars > 2000 {
		maxChars = defaultTTSMaxChars
	}
	if isVoicePerformanceForContext(ctx, run.ID, message) {
		cleanedCheck := stripAllVocalStageCuesForPlainTTS(cleanTextForTTS(reply.Text, maxChars))
		hanCount := 0
		for _, r := range cleanedCheck {
			if unicode.Is(unicode.Han, r) {
				hanCount++
			}
		}
		if hanCount < 3 {
			reply.Text = personaVoicePerformanceFallback(run.PersonaID)
		}
	}
	shouldSpeak, _ := a.shouldAttachPersonaSpeechWithContext(ctx, run, message, reply.Text, policy)
	if !shouldSpeak {
		return reply
	}
	for _, attachment := range reply.Attachments {
		if strings.EqualFold(strings.TrimSpace(attachment.Kind), "audio") {
			if shouldDeliverVoiceOnly(run, reply.Text, policy) {
				reply.Text = ""
				reply.Segments = nil
			}
			return reply
		}
	}
	text := humanizeTextForSpokenTTS(run.PersonaID, reply.Text, maxChars)
	if text == "" {
		return reply
	}
	var (
		expressiveReady bool
		expressiveVal   string
	)
	getExpressiveText := func() string {
		if !expressiveReady {
			expressiveReady = true
			expressiveVal = humanizeTextWithVocalCuesForTTS(reply.Text, maxChars)
			if expressiveVal == "" {
				expressiveVal = text
			}
		}
		return expressiveVal
	}
	timeoutSeconds := policy.TimeoutSeconds
	if timeoutSeconds <= 0 || timeoutSeconds > 180 {
		timeoutSeconds = defaultTTSTimeoutSeconds
	}
	// 剥离父 ctx 剩余超时，同时绑定生命周期与总上限（35s），防止无界挂起；
	// 并为每次引擎尝试（Fish / Gemini / Grok / Edge）分配独立子超时，确保兜底引擎不被主引擎超时连坐。
	parentTTSCtx := context.WithoutCancel(ctx)
	if a.lifecycle != nil {
		parentTTSCtx = a.lifecycle
	}
	baseTTSCtx, cancelOverallTTS := context.WithTimeout(parentTTSCtx, 35*time.Second)
	defer cancelOverallTTS()
	primaryBudget := time.Duration(timeoutSeconds) * time.Second
	if primaryBudget > 25*time.Second {
		primaryBudget = 25 * time.Second
	}
	fallbackBudget := 20 * time.Second
	edgeBudget := 15 * time.Second
	runTTSAttempt := func(budget time.Duration, fn func(context.Context) (agentAttachment, error)) (agentAttachment, error) {
		attemptCtx, cancelAttempt := context.WithTimeout(baseTTSCtx, budget)
		defer cancelAttempt()
		return fn(attemptCtx)
	}

	engine := strings.ToLower(strings.TrimSpace(policy.Engine))
	_, fishKeyOnce := a.resolveFishTTSCredential(policy)
	hasFish := fishKeyOnce != ""
	geminiCandsOnce := a.resolveGeminiTTSCandidates(policy)
	hasGemini := len(geminiCandsOnce) > 0
	lowerBase := strings.ToLower(strings.TrimSpace(policy.APIBase))
	hasGrok := lowerBase != "" && !strings.Contains(lowerBase, "generativelanguage") && !strings.Contains(lowerBase, "fish.audio") && a.grokCredential(policy.CredentialRef) != ""
	if pid := strings.TrimSpace(run.PersonaID); pid != "" {
		if saved, found := a.lookupPersonaVoiceSetting(pid); found {
			savedEngine := strings.ToLower(strings.TrimSpace(saved.Engine))
			if savedEngine != "" && savedEngine != "browser" && savedEngine != "auto" {
				switch savedEngine {
				case "edge":
					engine = "edge"
				case "fish":
					if hasFish {
						engine = "fish"
					} else {
						log.Printf("persona %s prefers fish tts but fish credential missing, falling back", pid)
					}
				case "gemini":
					if hasGemini {
						engine = "gemini"
					} else {
						log.Printf("persona %s prefers gemini tts but gemini credential missing, falling back", pid)
					}
				case "grok", "openai":
					if hasGrok {
						engine = savedEngine
					} else {
						log.Printf("persona %s prefers %s tts but credential missing, falling back", pid, savedEngine)
					}
				default:
					if engine == "" || engine == "auto" {
						engine = savedEngine
					}
				}
			}
		}
	}
	if engine == "" {
		switch {
		case hasFish:
			engine = "fish"
		case hasGemini:
			engine = "gemini"
		case hasGrok:
			engine = "grok"
		default:
			engine = "edge"
		}
	}

	var (
		attachment agentAttachment
		err        error
	)
	switch engine {
	case "fish":
		attachment, err = runTTSAttempt(primaryBudget, func(c context.Context) (agentAttachment, error) {
			return a.synthesizePersonaFishTTS(c, run, message, getExpressiveText(), policy)
		})
		if err != nil && hasGemini {
			log.Printf("fish tts fallback to gemini for run %s: %v", run.ID, err)
			attachment, err = runTTSAttempt(fallbackBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizePersonaGeminiTTS(c, run, message, getExpressiveText(), policy)
			})
		}
		if err != nil && hasGrok {
			log.Printf("fish tts fallback to grok for run %s: %v", run.ID, err)
			attachment, err = runTTSAttempt(fallbackBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizeGrokTTS(c, run, text, policy)
			})
		}
		if err != nil {
			log.Printf("fish tts fallback to edge for run %s: %v", run.ID, err)
			attachment, err = runTTSAttempt(edgeBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizePersonaEdgeTTS(c, run, text)
			})
		}
	case "gemini":
		attachment, err = runTTSAttempt(primaryBudget, func(c context.Context) (agentAttachment, error) {
			return a.synthesizePersonaGeminiTTS(c, run, message, getExpressiveText(), policy)
		})
		if err != nil && hasFish {
			log.Printf("gemini tts fallback to fish for run %s: %v", run.ID, err)
			attachment, err = runTTSAttempt(fallbackBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizePersonaFishTTS(c, run, message, getExpressiveText(), policy)
			})
		}
		if err != nil && hasGrok {
			log.Printf("gemini tts fallback to grok for run %s: %v", run.ID, err)
			attachment, err = runTTSAttempt(fallbackBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizeGrokTTS(c, run, text, policy)
			})
		}
		if err != nil {
			log.Printf("gemini tts fallback to edge for run %s: %v", run.ID, err)
			attachment, err = runTTSAttempt(edgeBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizePersonaEdgeTTS(c, run, text)
			})
		}
	case "grok":
		attachment, err = runTTSAttempt(primaryBudget, func(c context.Context) (agentAttachment, error) {
			return a.synthesizeGrokTTS(c, run, text, policy)
		})
		if err != nil {
			log.Printf("grok tts fallback to edge for run %s: %v", run.ID, err)
			attachment, err = runTTSAttempt(edgeBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizePersonaEdgeTTS(c, run, text)
			})
		}
	case "auto":
		err = errors.New("no voice engine attempted")
		if hasFish {
			attachment, err = runTTSAttempt(primaryBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizePersonaFishTTS(c, run, message, getExpressiveText(), policy)
			})
		}
		if err != nil && hasGemini {
			attachment, err = runTTSAttempt(fallbackBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizePersonaGeminiTTS(c, run, message, getExpressiveText(), policy)
			})
		}
		if err != nil && hasGrok {
			attachment, err = runTTSAttempt(fallbackBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizeGrokTTS(c, run, text, policy)
			})
		}
		if err != nil {
			attachment, err = runTTSAttempt(edgeBudget, func(c context.Context) (agentAttachment, error) {
				return a.synthesizePersonaEdgeTTS(c, run, text)
			})
		}
	default:
		attachment, err = runTTSAttempt(edgeBudget, func(c context.Context) (agentAttachment, error) {
			return a.synthesizePersonaEdgeTTS(c, run, text)
		})
	}
	if err != nil {
		log.Printf("tts skipped for run %s: %v", run.ID, err)
		return reply
	}
	reply.Attachments = append(reply.Attachments, attachment)
	if shouldDeliverVoiceOnly(run, reply.Text, policy) {
		reply.Text = ""
		reply.Segments = nil
	}
	return reply
}

func personaVoicePerformanceFallback(personaID string) string {
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "cmei":
		return "少听你起哄，就唱两句算数。街灯晃过晚风的拐角，夜色把吵闹轻轻收好，你把烦恼先搁在门外，剩下的慢拍我来唱完。"
	case "dafeiyu":
		return "那我晃着尾巴轻声哼两句嗷，小鱼吐泡泡飘过夜空，云朵软绵绵像热乎白米饭，今天忙完就安心闭上眼睛，梦里什么加餐都会有的。"
	case "hajimi":
		return "耳朵竖起来，本小姐这就给你清唱一段啦。橘色星光落到窗台旁边，心跳跟着晚风轻轻打拍子，不许嫌弃跑调哦，这可是独家现场。"
	case "gmei":
		return "行，姐起个温柔调子给你听。晚霞慢慢收起城市喧嚣，一杯温茶刚好暖到手心，别总把弦绷得那么紧，今晚就跟着旋律歇一歇。"
	case "kmei":
		return "嗯，合上笔记本给你轻哼几句。长长的字句化成晚风里的韵脚，灯火一盏一盏温柔亮起，复杂的念头先放一放，静静听完这段慢歌。"
	case "aqi":
		return "好呀，把窗外的晚风揉进调子里唱给你。旧唱片转着淡淡的夏夜微光，脚步踩过石板路轻轻回响，愿你今晚的梦也像海风一样澄澈温柔。"
	case "xiaoman":
		return "收到，小助理开嗓清唱一段。咖啡凉了记得添一口温水，手头没完的事明天再接着赶，此刻只留四句轻快的调子陪你喘口气。"
	case "luna-lab":
		return "声学模式就位，为你清唱四句舒缓旋律。数据流在深夜悄然归于平静，城市霓虹映着安静的玻璃窗，放下戒备听完这一段，愿此刻节奏平稳舒畅。"
	default:
		return "啦，那我清唱几句给你听呀。晚风穿过街角树梢轻轻吹过，路灯把今晚的影子拉得温温柔柔，累了一天先把心事放在一边，听完这段歌就好好歇会儿吧。"
	}
}

func truncateTTSText(value string, maxChars int) string {
	value = strings.TrimSpace(value)
	if maxChars <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= maxChars {
		return value
	}
	return strings.TrimSpace(string(runes[:maxChars]))
}

func ttsEndpoint(raw string) (string, error) {
	base, err := secureServiceBase(raw)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(strings.ToLower(base), "/v1") {
		return base + "/tts", nil
	}
	return base + "/v1/tts", nil
}

func stableTTSRequestID(run runRecord) string {
	identity := strings.TrimSpace(run.EventID)
	if identity == "" {
		identity = strings.TrimSpace(run.ID)
	}
	sum := sha256.Sum256([]byte("erdai-tts-v1:" + identity))
	return "erdai-" + hex.EncodeToString(sum[:12])
}

func isQQOfficialTransport(transport string) bool {
	tr := strings.ToLower(strings.TrimSpace(transport))
	return tr == qqOfficialTransport || tr == "qq_official_webhook"
}

func isOneBotTransport(transport string) bool {
	tr := strings.ToLower(strings.TrimSpace(transport))
	return tr == oneBotTransport || tr == "aiocqhttp"
}

func (a *AgentRuntime) lookupPersonaVoiceSetting(personaID string) (personaVoiceRecord, bool) {
	if a == nil || a.configStore == nil {
		return personaVoiceRecord{}, false
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		return personaVoiceRecord{}, false
	}
	if saved, found, err := a.configStore.getPersonaVoiceSetting(pid); err == nil && found {
		return saved, true
	}
	if strings.EqualFold(pid, "doubao-ai") {
		if saved, found, err := a.configStore.getPersonaVoiceSetting("doubao"); err == nil && found {
			return saved, true
		}
	} else if strings.EqualFold(pid, "doubao") {
		if saved, found, err := a.configStore.getPersonaVoiceSetting("doubao-ai"); err == nil && found {
			return saved, true
		}
	}
	return personaVoiceRecord{}, false
}

func (a *AgentRuntime) finalizeTTSAttachment(
	ctx context.Context,
	run runRecord,
	id, rawName, rawDest, rawMime string,
) (agentAttachment, error) {
	if isQQOfficialTransport(run.Transport) {
		silkBytes, silkErr := a.encodeSilkViaMediaCheck(ctx, rawName)
		_ = os.Remove(rawDest)
		if silkErr != nil {
			return agentAttachment{}, silkErr
		}
		silkName := id + ".silk"
		if _, err := a.writeAtomicMediaFile(silkName, silkBytes); err != nil {
			return agentAttachment{}, err
		}
		return agentAttachment{
			Kind: "audio", LocalPath: mediaMountRoot + "/" + silkName,
			Name: silkName, MimeType: "audio/silk",
		}, nil
	}
	if isOneBotTransport(run.Transport) && strings.TrimSpace(a.effectiveMediaCheckURL()) != "" {
		silkBytes, silkErr := a.encodeSilkViaMediaCheck(ctx, rawName)
		if silkErr == nil {
			_ = os.Remove(rawDest)
			silkName := id + ".silk"
			if _, err := a.writeAtomicMediaFile(silkName, silkBytes); err != nil {
				return agentAttachment{}, err
			}
			return agentAttachment{
				Kind: "audio", LocalPath: mediaMountRoot + "/" + silkName,
				Name: silkName, MimeType: "audio/silk",
			}, nil
		}
		log.Printf("onebot silk transcode fallback to raw audio for run %s: %v", run.ID, silkErr)
	}
	return agentAttachment{
		Kind: "audio", LocalPath: mediaMountRoot + "/" + rawName,
		Name: rawName, MimeType: rawMime,
	}, nil
}

func normalizeVoiceModeKey(conversationRef string) string {
	return strings.TrimSpace(conversationRef)
}

func (a *AgentRuntime) setConversationVoiceMode(conversationRef string, enabled bool) time.Time {
	key := normalizeVoiceModeKey(conversationRef)
	if a == nil || key == "" {
		return time.Time{}
	}
	a.voiceModeMu.Lock()
	defer a.voiceModeMu.Unlock()
	if a.voiceModeSessions == nil {
		a.voiceModeSessions = make(map[string]time.Time)
	}
	now := time.Now().UTC()
	for k, exp := range a.voiceModeSessions {
		if now.After(exp) {
			delete(a.voiceModeSessions, k)
		}
	}
	if !enabled {
		delete(a.voiceModeSessions, key)
		return time.Time{}
	}
	expiresAt := now.Add(defaultVoiceModeTTL)
	a.voiceModeSessions[key] = expiresAt
	return expiresAt
}

func (a *AgentRuntime) isConversationVoiceModeActive(conversationRef string) bool {
	key := normalizeVoiceModeKey(conversationRef)
	if a == nil || key == "" {
		return false
	}
	a.voiceModeMu.RLock()
	exp, ok := a.voiceModeSessions[key]
	a.voiceModeMu.RUnlock()
	return ok && time.Now().UTC().Before(exp)
}

func (a *AgentRuntime) touchConversationVoiceMode(conversationRef string) bool {
	key := normalizeVoiceModeKey(conversationRef)
	if a == nil || key == "" {
		return false
	}
	now := time.Now().UTC()
	a.voiceModeMu.Lock()
	defer a.voiceModeMu.Unlock()
	exp, ok := a.voiceModeSessions[key]
	if !ok || now.After(exp) {
		if ok {
			delete(a.voiceModeSessions, key)
		}
		return false
	}
	a.voiceModeSessions[key] = now.Add(defaultVoiceModeTTL)
	return true
}

func personaVoiceModeReply(personaID string, enabled bool) string {
	pid := strings.ToLower(strings.TrimSpace(personaID))
	if pid == "doubao-ai" {
		pid = "doubao"
	}
	if enabled {
		switch pid {
		case "xiaoman":
			return "语音互动已经给你开好啦，接下来我都直接用声音回你，想切回打字随时吱一声。"
		case "dafeiyu":
			return "行吧行吧，清了清嗓子，语音模式开好咯，接下来直接开口陪你唠～"
		case "hajimi":
			return "好耶！语音互动模式启动啦，本喵接下来都用声音陪你聊，不许嫌我黏人哦～"
		case "cmei":
			return "语音互动模式已开启。接下来我会直接用语音回你，需要切回文字随时说一声。"
		case "gmei":
			return "语音模式开好了，耳机戴稳，接下来姐直接用声音陪你聊。"
		case "luna-lab":
			return "穹顶语音链路已接通，接下来就让你直接听我的声音吧。"
		default:
			return "好呀，语音互动模式已经开啦！接下来我都直接发语音陪你聊，想换回打字随时跟我说一声就行～"
		}
	}
	switch pid {
	case "xiaoman":
		return "妥，语音互动先关掉啦，恢复打字回你。"
	case "dafeiyu":
		return "好嘞，嗓子歇会儿，切回打字慢慢聊～"
	case "hajimi":
		return "收到啦，先切回打字模式，想听我声音再喊我开语音哦～"
	case "cmei":
		return "好的，已退出语音互动模式，恢复文字交流。"
	case "gmei":
		return "行，语音先收起来，切回文字跟你说。"
	case "luna-lab":
		return "语音信道已挂断，切回文字模式。"
	default:
		return "好哒，语音互动模式先关掉啦，切回打字陪你聊～"
	}
}

func (a *AgentRuntime) tryHandleVoiceModeCommand(_ context.Context, run runRecord, message string) (agentReply, bool) {
	if a == nil {
		return agentReply{}, false
	}
	trimmed := strings.TrimSpace(message)
	if trimmed == "" || len([]rune(trimmed)) > 36 {
		return agentReply{}, false
	}
	enableMatch := voiceModeEnableRe.MatchString(trimmed)
	disableMatch := !enableMatch && voiceModeDisableRe.MatchString(trimmed)
	if !enableMatch && !disableMatch {
		return agentReply{}, false
	}
	personaID := strings.TrimSpace(run.PersonaID)
	if personaID == "" && a.configStore != nil {
		if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
			personaID = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}
	if personaID == "" {
		personaID = "doubao"
	}
	convRef := strings.TrimSpace(run.ConversationRef)
	expiresAt := a.setConversationVoiceMode(ttsVoiceScopeKey(run), enableMatch)
	sessionID := strings.TrimPrefix(convRef, "mobile:")
	if strings.HasPrefix(convRef, "mobile:") && sessionID != "" && a.configStore != nil && a.configStore.companionSessionExists(sessionID) {
		enabledCopy := enableMatch
		_, _ = a.configStore.updateCompanionSession(sessionID, companionSessionPatch{AutoTTS: &enabledCopy})
	}
	evtData := map[string]any{
		"enabled":         enableMatch,
		"conversationRef": convRef,
		"persist":         false,
	}
	if !expiresAt.IsZero() {
		evtData["expiresAt"] = expiresAt.Format(time.RFC3339)
	}
	if enableMatch {
		a.recordCompanionActivity(personaID, "voice_mode", "开启语音互动", "已开启持续语音陪伴模式", "")
	}
	a.publishCompanionEvent(companionEvent{
		Type:      "voice_mode_changed",
		PersonaID: personaID,
		SessionID: sessionID,
		Data:      evtData,
	})
	return agentReply{Text: personaVoiceModeReply(personaID, enableMatch)}, true
}

type cachedTTSAudioResult struct {
	FileName string
	MimeType string
}

var ttsSynthFlight inFlightGroup[cachedTTSAudioResult]

func ttsContentHashHex(parts ...string) string {
	h := sha256.New()
	for i, part := range parts {
		if i > 0 {
			h.Write([]byte{0})
		}
		h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func ttsMimeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".wav":
		return "audio/wav"
	case ".ogg":
		return "audio/ogg"
	default:
		return "audio/mpeg"
	}
}

func ttsExtForMime(mimeType string) string {
	lower := strings.ToLower(strings.TrimSpace(mimeType))
	switch {
	case strings.Contains(lower, "wav"):
		return ".wav"
	case strings.Contains(lower, "ogg"):
		return ".ogg"
	default:
		return ".mp3"
	}
}

func (a *AgentRuntime) lookupCachedTTSFile(prefix, hashHex string, exts []string) (string, string, bool) {
	if a == nil || strings.TrimSpace(a.mediaDir) == "" {
		return "", "", false
	}
	root, err := os.OpenRoot(a.mediaDir)
	if err != nil {
		return "", "", false
	}
	defer root.Close()
	for _, ext := range exts {
		name := prefix + "_" + hashHex + ext
		if info, statErr := root.Stat(name); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return name, ttsMimeForExt(ext), true
		}
	}
	return "", "", false
}

func (a *AgentRuntime) lookupOrSynthesizeCachedTTS(
	prefix, hashHex string,
	exts []string,
	synthesize func() ([]byte, string, error),
) (string, string, error) {
	if name, mimeType, ok := a.lookupCachedTTSFile(prefix, hashHex, exts); ok {
		return name, mimeType, nil
	}
	flightKey := filepath.Clean(a.mediaDir) + "\x00" + prefix + "_" + hashHex
	res, err := ttsSynthFlight.Do(flightKey, func() (cachedTTSAudioResult, error) {
		if name, mimeType, ok := a.lookupCachedTTSFile(prefix, hashHex, exts); ok {
			return cachedTTSAudioResult{FileName: name, MimeType: mimeType}, nil
		}
		audioData, mimeType, synErr := synthesize()
		if synErr != nil {
			return cachedTTSAudioResult{}, synErr
		}
		if len(audioData) == 0 || len(audioData) > maxTTSAudioBytes {
			return cachedTTSAudioResult{}, errors.New("tts returned invalid audio size")
		}
		ext := ttsExtForMime(mimeType)
		if strings.TrimSpace(mimeType) == "" {
			mimeType = ttsMimeForExt(ext)
		}
		fileName := prefix + "_" + hashHex + ext
		if _, wErr := a.writeAtomicMediaFile(fileName, audioData); wErr != nil {
			return cachedTTSAudioResult{}, wErr
		}
		return cachedTTSAudioResult{FileName: fileName, MimeType: mimeType}, nil
	})
	if err != nil {
		return "", "", err
	}
	return res.FileName, res.MimeType, nil
}

func (a *AgentRuntime) finalizeCachedTTSAttachment(
	ctx context.Context,
	run runRecord,
	prefix, hashHex, rawName, rawMime string,
) (agentAttachment, error) {
	silkName := prefix + "_" + hashHex + ".silk"
	if isQQOfficialTransport(run.Transport) {
		if _, _, ok := a.lookupCachedTTSFile(prefix, hashHex, []string{".silk"}); ok {
			return agentAttachment{Kind: "audio", LocalPath: mediaMountRoot + "/" + silkName, Name: silkName, MimeType: "audio/silk"}, nil
		}
		silkBytes, silkErr := a.encodeSilkViaMediaCheck(ctx, rawName)
		if silkErr != nil {
			return agentAttachment{}, silkErr
		}
		if _, err := a.writeAtomicMediaFile(silkName, silkBytes); err != nil {
			return agentAttachment{}, err
		}
		return agentAttachment{Kind: "audio", LocalPath: mediaMountRoot + "/" + silkName, Name: silkName, MimeType: "audio/silk"}, nil
	}
	if isOneBotTransport(run.Transport) && strings.TrimSpace(a.effectiveMediaCheckURL()) != "" {
		if _, _, ok := a.lookupCachedTTSFile(prefix, hashHex, []string{".silk"}); ok {
			return agentAttachment{Kind: "audio", LocalPath: mediaMountRoot + "/" + silkName, Name: silkName, MimeType: "audio/silk"}, nil
		}
		silkBytes, silkErr := a.encodeSilkViaMediaCheck(ctx, rawName)
		if silkErr == nil {
			if _, err := a.writeAtomicMediaFile(silkName, silkBytes); err != nil {
				return agentAttachment{}, err
			}
			return agentAttachment{Kind: "audio", LocalPath: mediaMountRoot + "/" + silkName, Name: silkName, MimeType: "audio/silk"}, nil
		}
		log.Printf("onebot silk transcode fallback to raw audio for run %s: %v", run.ID, silkErr)
	}
	return agentAttachment{Kind: "audio", LocalPath: mediaMountRoot + "/" + rawName, Name: rawName, MimeType: rawMime}, nil
}

func (a *AgentRuntime) writeAtomicMediaFile(name string, data []byte) (string, error) {
	if strings.TrimSpace(a.mediaDir) == "" {
		return "", errors.New("tts media directory is not configured")
	}
	if err := os.MkdirAll(a.mediaDir, 0o700); err != nil {
		return "", err
	}
	temporary, err := os.CreateTemp(a.mediaDir, ".voice-*.tmp")
	if err != nil {
		return "", err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err = temporary.Chmod(0o600); err == nil {
		_, err = temporary.Write(data)
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	destination := filepath.Join(a.mediaDir, name)
	if err := os.Rename(temporaryName, destination); err != nil {
		return "", err
	}
	return destination, nil
}

func (a *AgentRuntime) encodeSilkViaMediaCheck(ctx context.Context, mp3Name string) ([]byte, error) {
	endpoint := strings.TrimSpace(a.effectiveMediaCheckURL())
	if endpoint == "" {
		return nil, errors.New("silk transcoder is not configured")
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (!mgmtPrivateHost(parsed.Hostname()) && parsed.Hostname() != "erdai-media-check") {
		return nil, errors.New("silk transcoder must use a configured private HTTP origin")
	}
	encoded, _ := json.Marshal(map[string]string{"name": mp3Name})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+"/encode-silk", bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(os.Getenv("ERDAI_MEDIA_CHECK_TOKEN")))
	client := http.DefaultClient
	if a.client != nil {
		c := *a.client
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &c
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("silk transcoder returned HTTP %d", resp.StatusCode)
	}
	silkBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxTTSSilkBytes+1))
	if err != nil {
		return nil, err
	}
	if len(silkBytes) > maxTTSSilkBytes || !bytes.HasPrefix(silkBytes, []byte("\x02#!SILK_V3")) {
		return nil, errors.New("silk transcoder returned invalid silk stream")
	}
	return silkBytes, nil
}

func (a *AgentRuntime) synthesizePersonaEdgeTTS(
	ctx context.Context,
	run runRecord,
	text string,
) (agentAttachment, error) {
	pid := strings.TrimSpace(run.PersonaID)
	text = truncateTTSText(voice.FormatEdgeNaturalSpeechText(pid, stripAllVocalStageCuesForPlainTTS(text)), 1500)
	if text == "" {
		return agentAttachment{}, errors.New("tts text is empty")
	}
	if strings.TrimSpace(a.mediaDir) == "" {
		return agentAttachment{}, errors.New("tts media directory is not configured")
	}
	profile := voice.DefaultPersonaVoiceProfile(pid)
	chosenVoice := profile.EdgeVoice
	chosenRate, chosenPitch := profile.EdgeRate, profile.EdgePitch
	if pid != "" {
		if saved, found := a.lookupPersonaVoiceSetting(pid); found {
			if voice.IsValidEdgeVoice(saved.VoiceID) {
				chosenVoice = strings.TrimSpace(saved.VoiceID)
			}
			if r := strings.TrimSpace(saved.Rate); r != "" && r != "+0%" {
				chosenRate = r
			}
			if p := strings.TrimSpace(saved.Pitch); p != "" && p != "+0Hz" {
				chosenPitch = p
			}
		}
	}
	hashHex := ttsContentHashHex("edge", chosenVoice, chosenRate, chosenPitch, text)
	fileName, mimeType, err := a.lookupOrSynthesizeCachedTTS("cvoice", hashHex, []string{".mp3", ".wav", ".ogg"}, func() ([]byte, string, error) {
		reqSum := sha256.Sum256([]byte("edge:" + pid + ":" + chosenVoice + ":" + stableTTSRequestID(run)))
		edgeCfg := voice.EdgeTTSConfig{
			EndpointURL: strings.TrimSpace(os.Getenv("ERDAI_EDGE_TTS_WSS_URL")),
			HTTPProxy:   strings.TrimSpace(a.effectiveEdgeTTSProxy()),
			GECVersion:  strings.TrimSpace(os.Getenv("ERDAI_EDGE_TTS_GEC_VERSION")),
			Voice:       chosenVoice,
			Rate:        chosenRate,
			Pitch:       chosenPitch,
			RequestID:   hex.EncodeToString(reqSum[:16]),
		}
		audioData, mt, synErr := voice.SynthesizeEdge(ctx, edgeCfg, text)
		if synErr != nil && voice.IsEdgeUnsupportedVoiceError(synErr) && !strings.EqualFold(chosenVoice, voice.FallbackEdgeVoice) {
			log.Printf("edge tts voice %s unsupported for persona %s, retrying with fallback %s", chosenVoice, pid, voice.FallbackEdgeVoice)
			fallbackSum := sha256.Sum256([]byte("edge:" + pid + ":" + voice.FallbackEdgeVoice + ":" + stableTTSRequestID(run)))
			edgeCfg.Voice = voice.FallbackEdgeVoice
			edgeCfg.RequestID = hex.EncodeToString(fallbackSum[:16])
			audioData, mt, synErr = voice.SynthesizeEdge(ctx, edgeCfg, text)
		}
		if mt == "" {
			mt = "audio/mpeg"
		}
		return audioData, mt, synErr
	})
	if err != nil {
		return agentAttachment{}, err
	}
	return a.finalizeCachedTTSAttachment(ctx, run, "cvoice", hashHex, fileName, mimeType)
}

func (a *AgentRuntime) saveTTSAudioAttachment(
	ctx context.Context,
	run runRecord,
	audioData []byte,
	ext, mimeType string,
) (agentAttachment, error) {
	id, err := randomID("voice")
	if err != nil {
		return agentAttachment{}, err
	}
	rawName := id + ext
	rawDest, err := a.writeAtomicMediaFile(rawName, audioData)
	if err != nil {
		return agentAttachment{}, err
	}
	return a.finalizeTTSAttachment(ctx, run, id, rawName, rawDest, mimeType)
}

func (a *AgentRuntime) resolveFishTTSCredential(policy grokTTSPolicy) (string, string) {
	if a == nil {
		return voice.DefaultFishTTSBase, ""
	}
	apiBase := strings.TrimSpace(policy.APIBase)
	lowerBase := strings.ToLower(apiBase)
	if strings.Contains(lowerBase, "generativelanguage") || strings.Contains(lowerBase, "/v1beta") ||
		(!strings.Contains(lowerBase, "fish.audio") &&
			!strings.HasPrefix(lowerBase, "http://127.0.0.1") &&
			!strings.HasPrefix(lowerBase, "http://localhost") &&
			!strings.HasPrefix(lowerBase, "https://127.0.0.1") &&
			!strings.HasPrefix(lowerBase, "https://localhost")) {
		apiBase = ""
	}
	var key string
	if ref := strings.TrimSpace(policy.CredentialRef); ref != "" && strings.Contains(strings.ToUpper(ref), "FISH") {
		key = a.providerCredential(ref)
	}
	if key == "" {
		key = a.providerCredential("ERDAI_FISH_API_KEY")
	}
	if key == "" {
		key = a.providerCredential("FISH_API_KEY")
	}
	if a.configStore != nil && a.configStore.db != nil && (apiBase == "" || key == "") {
		var dbBase, dbRef string
		if a.configStore.db.QueryRow(`SELECT api_base, credential_ref FROM provider_connections WHERE enabled = 1 AND provider = 'fish' ORDER BY id LIMIT 1`).Scan(&dbBase, &dbRef) == nil {
			if apiBase == "" && strings.TrimSpace(dbBase) != "" {
				apiBase = strings.TrimSpace(dbBase)
			}
			if key == "" {
				key = a.providerCredential(dbRef)
			}
		}
	}
	if apiBase == "" {
		apiBase = voice.DefaultFishTTSBase
	}
	return apiBase, key
}

func convertVocalCuesForFishModel(raw, model string) string {
	const (
		laughToken = "__FISH_CHUCKLING_TAG__"
		sighToken  = "__FISH_SIGHING_TAG__"
	)
	out := ttsFishLaughCueRe.ReplaceAllString(raw, " "+laughToken+" ")
	out = ttsFishSighCueRe.ReplaceAllString(out, " "+sighToken+" ")
	out = ttsVocalCueParenRe.ReplaceAllString(out, " ")
	out = ttsOtherActionCueRe.ReplaceAllString(out, " ")
	if strings.EqualFold(strings.TrimSpace(model), "s1") {
		out = strings.ReplaceAll(out, laughToken, "(chuckling)")
		out = strings.ReplaceAll(out, sighToken, "(sighing)")
	} else {
		// S3 Pro / S2.1 Pro / Drama-3 use square bracket cue syntax instead of legacy S1 parens.
		out = strings.ReplaceAll(out, laughToken, "[laugh]")
		out = strings.ReplaceAll(out, sighToken, "[sigh]")
	}
	out = ttsWhitespaceRe.ReplaceAllString(out, " ")
	return strings.TrimSpace(out)
}

func convertVocalCuesForFishTTS(raw string) string {
	return convertVocalCuesForFishModel(raw, voice.PreferredFishTTSProModel)
}

func isValidExplicitFishModel(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "s3-pro", "s3-pro-free", "s2.1-pro", "s2.1-pro-free", "s2-pro", "drama-3", "s1":
		return true
	default:
		return false
	}
}

func fishProsodySpeedForPersona(personaID string) float64 {
	pid := strings.ToLower(strings.TrimSpace(personaID))
	if pid == "doubao-ai" {
		pid = "doubao"
	}
	switch pid {
	case "dafeiyu":
		return 0.96
	case "gmei", "luna-lab":
		return 0.96
	case "aqi":
		return 0.97
	case "cmei":
		return 0.98
	case "xiaoman":
		return 1.01
	case "doubao", "kmei":
		return 1.02
	case "hajimi":
		return 1.03
	default:
		return 1.0
	}
}

func resolveFishAcousticParams(pid string, prof voice.PersonaVoiceProfile, message string) (chunkLen int, temp, topP, repPenalty, speed, vol float64) {
	temp = prof.FishTemperature
	if temp <= 0 {
		temp = 0.70
	}
	topP = prof.FishTopP
	if topP <= 0 {
		topP = 0.70
	}
	repPenalty = prof.FishRepetitionPenalty
	if repPenalty <= 0 {
		repPenalty = 1.20
	}
	speed = prof.FishSpeed
	if speed <= 0 {
		speed = fishProsodySpeedForPersona(pid)
	}
	vol = prof.FishVolume
	chunkLen = 200
	if isVoicePerformanceRequest(message) {
		chunkLen = 260
		speed = speed * 0.93
		repPenalty = 1.15
	}
	return chunkLen, temp, topP, repPenalty, speed, vol
}

func resolveFishAcousticParamsForContext(ctx context.Context, runID, pid string, prof voice.PersonaVoiceProfile, message string) (chunkLen int, temp, topP, repPenalty, speed, vol float64) {
	chunkLen, temp, topP, repPenalty, speed, vol = resolveFishAcousticParams(pid, prof, message)
	voicePerf := isVoicePerformanceForContext(ctx, runID, message)
	if voicePerf && !isVoicePerformanceRequest(message) {
		chunkLen = 260
		speed = speed * 0.93
		repPenalty = 1.15
	}
	if route, ok := patchRouteForContextOrRun(ctx, runID); ok {
		switch patchRouteDetectedEmotion(route) {
		case "sad_tired":
			if !voicePerf {
				speed = speed * 0.95
			}
		case "playful_tease":
			if !voicePerf {
				speed = speed * 1.04
			}
		case "happy":
			if !voicePerf {
				speed = speed * 1.02
			}
		}
	}
	return chunkLen, temp, topP, repPenalty, speed, vol
}

func (a *AgentRuntime) synthesizePersonaFishTTS(
	ctx context.Context,
	run runRecord,
	message string,
	text string,
	policy grokTTSPolicy,
) (agentAttachment, error) {
	fishModel := strings.TrimSpace(policy.Model)
	if !isValidExplicitFishModel(fishModel) {
		fishModel = voice.PreferredFishTTSProModel
	}
	text = truncateTTSText(convertVocalCuesForFishModel(text, fishModel), 1500)
	if text == "" {
		return agentAttachment{}, errors.New("tts text is empty")
	}
	if isSongRequestMessage(message) && !strings.EqualFold(fishModel, "s1") && !strings.Contains(text, "[singing]") {
		text = "[singing] " + text
	}
	if strings.TrimSpace(a.mediaDir) == "" {
		return agentAttachment{}, errors.New("tts media directory is not configured")
	}
	apiBase, apiKey := a.resolveFishTTSCredential(policy)
	if apiKey == "" {
		return agentAttachment{}, errors.New("fish tts credential is not configured")
	}
	pid := strings.TrimSpace(run.PersonaID)
	profile := voice.DefaultPersonaVoiceProfile(pid)
	chosenVoice := strings.TrimSpace(profile.FishVoice)
	if chosenVoice == "" && voice.IsValidFishVoice(policy.VoiceID) {
		chosenVoice = strings.TrimSpace(policy.VoiceID)
	}
	if pid != "" {
		if saved, found := a.lookupPersonaVoiceSetting(pid); found {
			if voice.IsValidFishVoice(saved.FishVoice) {
				chosenVoice = strings.TrimSpace(saved.FishVoice)
			} else if voice.IsValidFishVoice(saved.VoiceID) {
				chosenVoice = strings.TrimSpace(saved.VoiceID)
			}
		}
	}
	lang := strings.TrimSpace(policy.Language)
	if lang == "" {
		lang = defaultTTSLanguage
	}
	chunkLen, temp, topP, repPenalty, speed, vol := resolveFishAcousticParamsForContext(ctx, run.ID, pid, profile, message)
	hashHex := ttsContentHashHex("fish", apiBase, fishModel, chosenVoice, lang, text)
	fileName, mimeType, err := a.lookupOrSynthesizeCachedTTS("cvoice", hashHex, []string{".mp3", ".wav", ".ogg"}, func() ([]byte, string, error) {
		return voice.SynthesizeFish(ctx, a.client, voice.FishTTSConfig{
			APIBase:                   apiBase,
			APIKey:                    apiKey,
			Model:                     fishModel,
			ReferenceID:               chosenVoice,
			Language:                  lang,
			Format:                    "mp3",
			Latency:                   "normal",
			ChunkLength:               chunkLen,
			Temperature:               temp,
			TopP:                      topP,
			RepetitionPenalty:         repPenalty,
			MaxNewTokens:              1024,
			ProsodySpeed:              speed,
			ProsodyVolume:             vol,
			SampleRate:                44100,
			PreferProWithFreeFallback: strings.EqualFold(fishModel, voice.PreferredFishTTSProModel),
			TimeoutSeconds:            policy.TimeoutSeconds,
		}, text)
	})
	if err != nil {
		return agentAttachment{}, err
	}
	return a.finalizeCachedTTSAttachment(ctx, run, "cvoice", hashHex, fileName, mimeType)
}

type geminiTTSCandidate struct {
	APIBase string
	APIKey  string
}

func geminiTTSExplicitBase(policy grokTTSPolicy) string {
	apiBase := strings.TrimRight(strings.TrimSpace(policy.APIBase), "/")
	lower := strings.ToLower(apiBase)
	if !strings.Contains(lower, "generativelanguage") && !strings.Contains(lower, "v1beta") {
		return ""
	}
	return apiBase
}

func geminiTTSDefaultBase(policy grokTTSPolicy) string {
	if explicit := geminiTTSExplicitBase(policy); explicit != "" {
		return explicit
	}
	return voice.DefaultGeminiTTSBase
}

func deterministicCandidateStartIndex(seed string, count int) int {
	if count <= 1 {
		return 0
	}
	sum := sha256.Sum256([]byte(seed))
	return int(binary.BigEndian.Uint64(sum[:8]) % uint64(count))
}

func geminiTTSKeyDigest(apiKey string) [32]byte {
	return sha256.Sum256([]byte(apiKey))
}

func isGeminiTTSKeyQuarantined(apiKey string, now time.Time) bool {
	if apiKey == "" {
		return false
	}
	k := geminiTTSKeyDigest(apiKey)
	if val, ok := geminiTTSQuarantine.Load(k); ok {
		if exp, ok := val.(time.Time); ok && now.Before(exp) {
			return true
		}
		geminiTTSQuarantine.Delete(k)
	}
	return false
}

func quarantineGeminiTTSKey(apiKey string, ttl time.Duration) {
	if apiKey == "" || ttl <= 0 {
		return
	}
	geminiTTSQuarantine.Store(geminiTTSKeyDigest(apiKey), time.Now().UTC().Add(ttl))
}

func convertVocalCuesForGeminiTTS(raw string) string {
	const (
		laughToken = "__GEMINI_LAUGH_TAG__"
		sighToken  = "__GEMINI_SIGH_TAG__"
		pauseToken = "__GEMINI_PAUSE_TAG__"
	)
	out := ttsFishLaughCueRe.ReplaceAllString(raw, " "+laughToken+" ")
	out = ttsFishSighCueRe.ReplaceAllString(out, " "+sighToken+" ")
	out = ttsGeminiPauseCueRe.ReplaceAllString(out, " "+pauseToken+" ")
	out = ttsVocalCueParenRe.ReplaceAllString(out, " ")
	out = ttsOtherActionCueRe.ReplaceAllString(out, " ")
	out = strings.ReplaceAll(out, laughToken, "<laugh>")
	out = strings.ReplaceAll(out, sighToken, "<sigh>")
	out = strings.ReplaceAll(out, pauseToken, "<short pause>")
	out = ttsWhitespaceRe.ReplaceAllString(out, " ")
	return strings.TrimSpace(out)
}

func buildGeminiDynamicStyleHint(baseHint, userMessage, spokenText string) string {
	hint := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(baseHint), "：:"))
	if isVoicePerformanceRequest(userMessage) {
		if hint != "" {
			hint += "；"
		}
		hint += "当前正在轻柔清唱哼歌，请带温和旋律起伏、放慢节奏舒展韵尾，保留真实换气呼吸感"
	} else if strings.Contains(spokenText, "？") && !strings.Contains(hint, "尾音") {
		if hint != "" {
			hint += "；"
		}
		hint += "句尾带自然轻盈的熟人询问语调"
	}
	return hint
}

func buildGeminiDynamicStyleHintForContext(ctx context.Context, runID, baseHint, userMessage, spokenText string) string {
	voicePerf := isVoicePerformanceForContext(ctx, runID, userMessage)
	hint := buildGeminiDynamicStyleHint(baseHint, userMessage, spokenText)
	if voicePerf && !isVoicePerformanceRequest(userMessage) {
		if hint != "" {
			hint += "；"
		}
		hint += "当前正在轻柔清唱哼歌或哄睡演绎，请带温和旋律起伏、放慢节奏舒展韵尾，保留真实换气呼吸感"
	}
	if route, ok := patchRouteForContextOrRun(ctx, runID); ok {
		var emoHint string
		switch patchRouteDetectedEmotion(route) {
		case "sad_tired":
			emoHint = "对方现在有点累或低落，声音更轻柔温暖、语速稍缓带陪伴感"
		case "annoyed_anxious":
			emoHint = "对方有点烦躁着急，语气温和稳重、真诚安抚不敷衍"
		case "playful_tease":
			emoHint = "带一点俏皮笑意和熟人互怼的轻快灵动感"
		case "happy":
			emoHint = "语气明亮愉悦、自然带点开心笑意"
		}
		if emoHint != "" && !strings.Contains(hint, emoHint) {
			if hint != "" {
				hint += "；"
			}
			hint += emoHint
		}
	}
	return hint
}

func (a *AgentRuntime) resolveGeminiTTSCandidates(policy grokTTSPolicy) []geminiTTSCandidate {
	explicitBase := geminiTTSExplicitBase(policy)
	defaultBase := explicitBase
	if defaultBase == "" {
		defaultBase = voice.DefaultGeminiTTSBase
	}
	if a == nil {
		return nil
	}
	var candidates []geminiTTSCandidate
	seen := map[string]bool{}
	seenKeys := map[string]bool{}
	now := time.Now().UTC()
	appendCandidate := func(rawBase, rawKey string) {
		key := strings.TrimSpace(rawKey)
		if key == "" || isGeminiTTSKeyQuarantined(key, now) {
			return
		}
		base := strings.TrimRight(strings.TrimSpace(rawBase), "/")
		if base == "" {
			base = defaultBase
		}
		dedupKey := base + "\x00" + key
		if seen[dedupKey] {
			return
		}
		seen[dedupKey] = true
		seenKeys[key] = true
		candidates = append(candidates, geminiTTSCandidate{APIBase: base, APIKey: key})
	}
	appendFromDB := func() {
		if a.configStore == nil || a.configStore.db == nil {
			return
		}
		rows, err := a.configStore.db.Query(`
			SELECT api_base, credential_ref FROM provider_connections
			WHERE enabled = 1 AND (protocol = 'google_gemini' OR provider LIKE 'google%' OR provider LIKE 'gemini%')
			ORDER BY id LIMIT 8
		`)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var dbBase, dbRef string
			if rows.Scan(&dbBase, &dbRef) != nil {
				continue
			}
			appendCandidate(dbBase, a.providerCredential(dbRef))
		}
	}
	appendPolicyCredentialFirst := func() {
		if ref := strings.TrimSpace(policy.CredentialRef); ref != "" && (strings.Contains(strings.ToUpper(ref), "GEMINI") || strings.Contains(strings.ToUpper(ref), "GOOGLE")) {
			if k := strings.TrimSpace(a.providerCredential(ref)); k != "" {
				appendCandidate(defaultBase, k)
			}
		}
	}
	appendFromEnv := func(skipIfKeyPresent bool) {
		for _, envName := range []string{"GEMINI_API_KEY_1", "GEMINI_API_KEY_2", "GEMINI_API_KEY_3", "GEMINI_API_KEY_4", "ERDAI_GEMINI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"} {
			if k := strings.TrimSpace(a.providerCredential(envName)); k != "" && (!skipIfKeyPresent || !seenKeys[k]) {
				appendCandidate(defaultBase, k)
			}
		}
	}
	appendPolicyCredentialFirst()
	if explicitBase != "" {
		appendFromEnv(false)
		appendFromDB()
	} else {
		appendFromDB()
		appendFromEnv(true)
	}
	return candidates
}

func (a *AgentRuntime) resolveGeminiTTSCredential(policy grokTTSPolicy) (string, string) {
	candidates := a.resolveGeminiTTSCandidates(policy)
	if len(candidates) > 0 {
		return candidates[0].APIBase, candidates[0].APIKey
	}
	return geminiTTSDefaultBase(policy), ""
}

func (a *AgentRuntime) synthesizeGeminiWithFailover(
	ctx context.Context,
	policy grokTTSPolicy,
	seed, model, chosenVoice, styleHint, text string,
) ([]byte, string, error) {
	candidates := a.resolveGeminiTTSCandidates(policy)
	return a.synthesizeGeminiWithCandidates(ctx, policy, candidates, seed, model, chosenVoice, styleHint, text)
}

func (a *AgentRuntime) synthesizeGeminiWithCandidates(
	ctx context.Context,
	policy grokTTSPolicy,
	candidates []geminiTTSCandidate,
	seed, model, chosenVoice, styleHint, text string,
) ([]byte, string, error) {
	if len(candidates) == 0 {
		return nil, "", errors.New("gemini tts credential is not configured")
	}
	primaryModel := voice.NormalizeGeminiTTSModel(model)
	startIdx := deterministicCandidateStartIndex(seed, len(candidates))

	tryModelAcrossPool := func(targetModel string, pool []geminiTTSCandidate) ([]byte, string, bool, error) {
		var lastErr error
		sawTransientOverload := false
		for i := 0; i < len(pool); i++ {
			cand := pool[(startIdx+i)%len(pool)]
			if isGeminiTTSKeyQuarantined(cand.APIKey, time.Now().UTC()) {
				continue
			}
			audioData, mimeType, err := voice.SynthesizeGemini(ctx, a.client, voice.GeminiTTSConfig{
				APIBase:        cand.APIBase,
				APIKey:         cand.APIKey,
				Model:          targetModel,
				Voice:          chosenVoice,
				StyleHint:      styleHint,
				TimeoutSeconds: policy.TimeoutSeconds,
			}, text)
			if err == nil {
				return audioData, mimeType, false, nil
			}
			lastErr = err
			errMsg := err.Error()
			switch {
			case strings.Contains(errMsg, "HTTP 403"):
				quarantineGeminiTTSKey(cand.APIKey, 6*time.Hour)
			case strings.Contains(errMsg, "HTTP 401"):
				quarantineGeminiTTSKey(cand.APIKey, 1*time.Hour)
			case strings.Contains(errMsg, "HTTP 429"):
				quarantineGeminiTTSKey(cand.APIKey, 45*time.Second)
				sawTransientOverload = true
			case strings.Contains(errMsg, "HTTP 503") || errors.Is(err, context.DeadlineExceeded):
				sawTransientOverload = true
			}
			if ctx.Err() != nil {
				return nil, "", false, ctx.Err()
			}
			if len(pool) > 1 {
				log.Printf("gemini tts (%s) candidate %d/%d (%s) failed, trying next key: %v", targetModel, i+1, len(pool), cand.APIBase, err)
			}
		}
		if lastErr == nil {
			lastErr = errors.New("no healthy gemini tts candidate available")
		}
		return nil, "", sawTransientOverload, lastErr
	}

	audioData, mimeType, sawOverload, err := tryModelAcrossPool(primaryModel, candidates)
	if err == nil {
		return audioData, mimeType, nil
	}
	if sawOverload && strings.EqualFold(primaryModel, voice.DefaultGeminiTTSModel) && ctx.Err() == nil {
		now := time.Now().UTC()
		healthyPool := make([]geminiTTSCandidate, 0, len(candidates))
		for _, c := range candidates {
			if !isGeminiTTSKeyQuarantined(c.APIKey, now) {
				healthyPool = append(healthyPool, c)
			}
		}
		if len(healthyPool) > 0 {
			log.Printf("gemini tts %s overloaded, falling back to %s across %d healthy key(s)", primaryModel, voice.FallbackGeminiTTSLiteModel, len(healthyPool))
			if liteAudio, liteMime, _, liteErr := tryModelAcrossPool(voice.FallbackGeminiTTSLiteModel, healthyPool); liteErr == nil {
				return liteAudio, liteMime, nil
			}
		}
	}
	return nil, "", err
}

func (a *AgentRuntime) synthesizePersonaGeminiTTS(
	ctx context.Context,
	run runRecord,
	message string,
	text string,
	policy grokTTSPolicy,
) (agentAttachment, error) {
	text = truncateTTSText(convertVocalCuesForGeminiTTS(text), 1500)
	if text == "" {
		return agentAttachment{}, errors.New("tts text is empty")
	}
	if strings.TrimSpace(a.mediaDir) == "" {
		return agentAttachment{}, errors.New("tts media directory is not configured")
	}
	pid := strings.TrimSpace(run.PersonaID)
	profile := voice.DefaultPersonaVoiceProfile(pid)
	chosenVoice := profile.GeminiVoice
	styleHint := profile.GeminiStyleHint
	if pid != "" {
		if saved, found := a.lookupPersonaVoiceSetting(pid); found {
			if voice.IsValidGeminiVoice(saved.GeminiVoice) {
				chosenVoice = strings.TrimSpace(saved.GeminiVoice)
			} else if voice.IsValidGeminiVoice(saved.VoiceID) {
				chosenVoice = strings.TrimSpace(saved.VoiceID)
			}
			if sp := strings.TrimSpace(saved.StylePrompt); sp != "" {
				styleHint = sp
			}
		}
	}
	tunedStyle := buildGeminiDynamicStyleHintForContext(ctx, run.ID, styleHint, message, text)
	hashHex := ttsContentHashHex("gemini", policy.Model, chosenVoice, tunedStyle, text)
	fileName, mimeType, err := a.lookupOrSynthesizeCachedTTS("cvoice", hashHex, []string{".wav", ".mp3", ".ogg"}, func() ([]byte, string, error) {
		seed := run.ID + ":" + chosenVoice + ":" + text
		return a.synthesizeGeminiWithFailover(ctx, policy, seed, policy.Model, chosenVoice, tunedStyle, text)
	})
	if err != nil {
		return agentAttachment{}, err
	}
	return a.finalizeCachedTTSAttachment(ctx, run, "cvoice", hashHex, fileName, mimeType)
}

func (a *AgentRuntime) synthesizeGrokTTS(
	ctx context.Context,
	run runRecord,
	text string,
	policy grokTTSPolicy,
) (agentAttachment, error) {
	text = truncateTTSText(text, 2000)
	if text == "" {
		return agentAttachment{}, errors.New("tts text is empty")
	}
	if strings.TrimSpace(a.mediaDir) == "" {
		return agentAttachment{}, errors.New("tts media directory is not configured")
	}
	key := a.grokCredential(policy.CredentialRef)
	if key == "" {
		return agentAttachment{}, errors.New("tts credential is not configured")
	}
	apiBase := strings.TrimSpace(policy.APIBase)
	if apiBase == "" {
		apiBase = "https://api.x.ai/v1"
	}
	if _, err := ttsEndpoint(apiBase); err != nil {
		return agentAttachment{}, err
	}
	pid := strings.TrimSpace(run.PersonaID)
	voiceID := ""
	if pid != "" {
		if saved, found := a.lookupPersonaVoiceSetting(pid); found {
			if voice.IsValidGrokVoice(saved.GrokVoice) {
				voiceID = strings.TrimSpace(saved.GrokVoice)
			} else if voice.IsValidGrokVoice(saved.VoiceID) {
				voiceID = strings.TrimSpace(saved.VoiceID)
			}
		}
	}
	if voiceID == "" && pid != "" {
		voiceID = voice.DefaultGrokVoiceForPersona(pid)
	}
	if voiceID == "" {
		voiceID = strings.TrimSpace(policy.VoiceID)
	}
	if voiceID == "" {
		voiceID = defaultTTSVoiceID
	}
	language := strings.TrimSpace(policy.Language)
	if language == "" {
		language = defaultTTSLanguage
	}
	timeoutSec := policy.TimeoutSeconds
	if timeoutSec <= 0 || timeoutSec > 180 {
		timeoutSec = defaultTTSTimeoutSeconds
	}
	spokenText := voice.FormatGrokExpressiveText(pid, text)
	data, _, err := voice.Synthesize(ctx, a.client, voice.TTSConfig{
		Engine:         "grok",
		APIBase:        apiBase,
		APIKey:         key,
		Voice:          voiceID,
		Language:       language,
		TimeoutSeconds: timeoutSec,
		RequestID:      stableTTSRequestID(run),
	}, spokenText)
	if err != nil {
		return agentAttachment{}, err
	}
	if len(data) == 0 || len(data) > maxTTSAudioBytes {
		return agentAttachment{}, errors.New("tts returned invalid audio size")
	}
	id, err := randomID("voice")
	if err != nil {
		return agentAttachment{}, err
	}
	name := id + ".mp3"
	mp3Dest, err := a.writeAtomicMediaFile(name, data)
	if err != nil {
		return agentAttachment{}, err
	}
	return a.finalizeTTSAttachment(ctx, run, id, name, mp3Dest, "audio/mpeg")
}
