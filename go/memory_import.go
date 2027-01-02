package main

// One-click memory import (入住层）: bring what another AI already knows
// about the user into nisoo's local relationship memories.
//
// POST /api/v1/memory/import {format, content, personaId?}
//   format: "chatgpt" | "claude" | "gemini" | "text"
//
// Privacy contract: parsing and rule extraction happen locally in this
// process; the imported text is never uploaded. Model refinement is only
// used when the companion model channel points at a loopback endpoint
// (a truly local brain), and even then the prompt must pass
// scanPartnerBrief first — a credential-shaped hit falls back to rules.
// A remote model channel is never used for import, by design: the whole
// point is that her memory of you stays on your machine.
//
// Extraction is deliberately conservative: only the user's own
// self-describing sentences （我是/我喜欢/记住/我的… and English
// equivalents) become memories, deduplicated against what she already
// knows, capped per import. Assistant replies are never imported as
// facts about the user.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

const memoryImportPath = "/api/v1/memory/import"

const (
	memoryImportMaxBodyBytes = 16 << 20 // exports are big; still bounded
	memoryImportMaxMemories  = 100      // per import, newest self-statements win the cap by order
	memoryImportMaxSentence  = 200      // runes
)

type memoryImportRequest struct {
	Format    string `json:"format"`
	Content   string `json:"content"`
	PersonaID string `json:"personaId,omitempty"`
}

type memoryImportItem struct {
	Title    string `json:"title"`
	Content  string `json:"content"`
	Category string `json:"category"`
}

var memoryImportSourceLabels = map[string]string{
	"chatgpt": "ChatGPT",
	"claude":  "Claude",
	"gemini":  "Gemini",
	"text":    "粘贴文本",
}

func (a *AgentRuntime) handleMemoryImport(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	if err := a.rejectPartnerCredential(r); err != nil {
		return err
	}
	if a.configStore == nil || a.configStore.db == nil {
		return errors.New("configuration store is unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, memoryImportMaxBodyBytes+1))
	if err != nil {
		return coreInvalid("cannot read memory import body")
	}
	if len(body) > memoryImportMaxBodyBytes {
		return coreInvalid("导入内容过大（上限 16MB），请拆分后再导入")
	}
	var req memoryImportRequest
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return coreInvalid("invalid memory import payload: " + err.Error())
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	sourceLabel, ok := memoryImportSourceLabels[format]
	if !ok {
		return coreInvalid("format 需为 chatgpt、claude、gemini 或 text")
	}
	if strings.TrimSpace(req.Content) == "" {
		return coreInvalid("缺少 content（导出文件文本或粘贴文本）")
	}

	userTexts, parseNote, err := parseMemoryImport(format, req.Content)
	if err != nil {
		return coreInvalid(err.Error())
	}

	personaID := strings.TrimSpace(req.PersonaID)
	if personaID == "" {
		if cfg, cfgErr := a.configStore.runtimeConfig(); cfgErr == nil && cfg.ActivePersonaID != nil {
			personaID = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}
	personaID = firstNonEmpty(personaID, "erdai")

	// Rule extraction first (always local). A loopback model channel may
	// refine the candidate set; anything else stays rules.
	candidates, ruleSkipped := extractMemoryCandidates(userTexts)
	method := "rules"
	if refined, ok := a.refineMemoryCandidatesLocally(r.Context(), userTexts); ok && len(refined) > 0 {
		candidates = refined
		method = "model"
	}

	// Dedupe against what she already knows (decrypted view) and within
	// this import. Content identity ignores the source suffix so importing
	// the same fact from two platforms does not duplicate it.
	existing, _ := a.configStore.listRelationshipMemoriesLimit(personaID, "", false, 5000)
	known := map[string]bool{}
	for _, rec := range existing {
		known[normalizeMemoryFact(rec.Content)] = true
		known[normalizeMemoryFact(rec.Title)] = true
	}

	imported := []memoryImportItem{}
	skipped := ruleSkipped
	seen := map[string]bool{}
	for _, cand := range candidates {
		key := normalizeMemoryFact(cand.sentence)
		if key == "" || seen[key] || known[key] {
			skipped++
			continue
		}
		seen[key] = true
		if len(imported) >= memoryImportMaxMemories {
			skipped++
			continue
		}
		title := memoryImportTitle(cand.sentence)
		content := cand.sentence + "（导入自 " + sourceLabel + "）"
		if _, err := a.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
			PersonaID:  personaID,
			Category:   cand.category,
			Title:      title,
			Content:    content,
			Importance: cand.importance,
		}); err != nil {
			return err
		}
		imported = append(imported, memoryImportItem{Title: title, Content: content, Category: cand.category})
	}

	greeting := "你来啦。这次没抽到能记的自述，你直接告诉我几件关于你的事，我就记住了。"
	if len(imported) > 0 {
		first := strings.TrimSuffix(imported[0].Content, "（导入自 "+sourceLabel+"）")
		greeting = "你来啦。我刚把你以前的记忆接过来了——记得你说过「" +
			truncateRunes(first, 60) + "」。以后这儿就是我们继续聊的地方。"
	}

	mgmtWriteData(w, http.StatusOK, map[string]any{
		"imported":       len(imported),
		"skipped":        skipped,
		"memories":       imported,
		"greeting":       greeting,
		"method":         method,
		"format":         format,
		"source":         sourceLabel,
		"personaId":      personaID,
		"parsedMessages": len(userTexts),
		"note":           parseNote,
	})
	return nil
}

// normalizeMemoryFact is the dedupe key: whitespace/punctuation-insensitive,
// source suffix stripped.
func normalizeMemoryFact(s string) string {
	s = strings.TrimSpace(s)
	for _, label := range []string{"ChatGPT", "Claude", "Gemini", "粘贴文本"} {
		s = strings.TrimSuffix(s, "（导入自 "+label+"）")
	}
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r == ' ' || r == '\t' || r == '\n' || r == '。' || r == '，' || r == ',' || r == '.' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// memoryImportTitle is stable per sentence (hash suffix) so re-importing
// the same fact upserts in place instead of superseding a same-titled
// different fact.
func memoryImportTitle(sentence string) string {
	sum := sha256.Sum256([]byte(normalizeMemoryFact(sentence)))
	return truncateRunes(sentence, 32) + " #" + hex.EncodeToString(sum[:4])
}

// --- parsing ---------------------------------------------------------------

// parseMemoryImport returns the user's own messages only. ChatGPT and
// Claude exports have stable documented shapes and are parsed exactly;
// Gemini exports vary by surface (Takeout MyActivity vs conversation
// JSON), so that parser is tolerant and says so in the note.
func parseMemoryImport(format, content string) ([]string, string, error) {
	switch format {
	case "text":
		return []string{content}, "", nil
	case "chatgpt":
		texts, err := parseChatGPTExport(content)
		return texts, "", err
	case "claude":
		texts, err := parseClaudeExport(content)
		return texts, "", err
	case "gemini":
		texts, err := parseGeminiExport(content)
		return texts, "Gemini 导出形状不统一，已容错解析（MyActivity/对话 JSON），可能漏抽；抽不到时可改用 text 粘贴", err
	default:
		return nil, "", errors.New("format 需为 chatgpt、claude、gemini 或 text")
	}
}

// ChatGPT conversations.json: array of conversations, each with a mapping
// tree of nodes {message:{author:{role}, create_time, content:{parts:[…]}}}.
// Also accepts a single conversation object or {conversations:[…]}.
func parseChatGPTExport(content string) ([]string, error) {
	conversations, err := importConversationList(content)
	if err != nil {
		return nil, errors.New("ChatGPT 导出解析失败：需要 conversations.json 的 JSON 文本")
	}
	type timedText struct {
		at   float64
		text string
	}
	texts := []string{}
	for _, conv := range conversations {
		mapping, _ := conv["mapping"].(map[string]any)
		if mapping == nil {
			continue
		}
		nodes := []timedText{}
		for _, rawNode := range mapping {
			node, _ := rawNode.(map[string]any)
			msg, _ := node["message"].(map[string]any)
			if msg == nil {
				continue
			}
			author, _ := msg["author"].(map[string]any)
			if role, _ := author["role"].(string); role != "user" {
				continue
			}
			text := importPartsText(msg["content"])
			if strings.TrimSpace(text) == "" {
				continue
			}
			at, _ := msg["create_time"].(float64)
			nodes = append(nodes, timedText{at: at, text: text})
		}
		sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].at < nodes[j].at })
		for _, n := range nodes {
			texts = append(texts, n.text)
		}
	}
	if len(texts) == 0 {
		return nil, errors.New("ChatGPT 导出里没找到用户消息（确认是 conversations.json 原文）")
	}
	return texts, nil
}

// Claude export: array of conversations with chat_messages
// [{sender:"human"|"assistant", text, content:[{type:"text",text}]}].
func parseClaudeExport(content string) ([]string, error) {
	conversations, err := importConversationList(content)
	if err != nil {
		return nil, errors.New("Claude 导出解析失败：需要导出 conversations 的 JSON 文本")
	}
	texts := []string{}
	for _, conv := range conversations {
		messages, _ := conv["chat_messages"].([]any)
		for _, raw := range messages {
			msg, _ := raw.(map[string]any)
			if msg == nil {
				continue
			}
			sender, _ := msg["sender"].(string)
			if sender != "human" && sender != "user" {
				continue
			}
			text, _ := msg["text"].(string)
			if strings.TrimSpace(text) == "" {
				text = importPartsText(map[string]any{"parts": msg["content"]})
			}
			if strings.TrimSpace(text) != "" {
				texts = append(texts, text)
			}
		}
	}
	if len(texts) == 0 {
		return nil, errors.New("Claude 导出里没找到用户消息（确认含 chat_messages）")
	}
	return texts, nil
}

// Gemini: tolerant. Handles (a) Takeout MyActivity items
// {header/title:"Prompted …", time}, (b) conversation JSON with
// messages/turns/contents [{role:"user", parts:[{text}]}] or
// {role, text/content}, nested under conversations/chats/history keys,
// (c) a generic recursive walk for user-role objects with text.
func parseGeminiExport(content string) ([]string, error) {
	var root any
	if err := json.Unmarshal([]byte(content), &root); err != nil {
		return nil, errors.New("Gemini 导出解析失败：需要 JSON 文本（或改用 text 粘贴）")
	}
	texts := []string{}
	seen := map[string]bool{}
	add := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" || seen[text] {
			return
		}
		seen[text] = true
		texts = append(texts, text)
	}
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 12 {
			return
		}
		switch node := v.(type) {
		case []any:
			for _, item := range node {
				walk(item, depth+1)
			}
		case map[string]any:
			// MyActivity item: title carries the prompt.
			if title, _ := node["title"].(string); title != "" {
				for _, prefix := range []string{"Prompted ", "已提示 ", "提示：", "Prompt: "} {
					if strings.HasPrefix(title, prefix) {
						add(strings.TrimPrefix(title, prefix))
					}
				}
			}
			role := ""
			for _, key := range []string{"role", "sender", "author"} {
				if s, ok := node[key].(string); ok {
					role = strings.ToLower(s)
				}
				if m, ok := node[key].(map[string]any); ok {
					if s, ok := m["role"].(string); ok {
						role = strings.ToLower(s)
					}
				}
			}
			if role == "user" || role == "human" {
				if text, _ := node["text"].(string); strings.TrimSpace(text) != "" {
					add(text)
				} else if text := importPartsText(node); strings.TrimSpace(text) != "" {
					add(text)
				} else if s, ok := node["content"].(string); ok {
					add(s)
				}
			}
			for _, child := range node {
				walk(child, depth+1)
			}
		}
	}
	walk(root, 0)
	if len(texts) == 0 {
		return nil, errors.New("Gemini 导出里没找到用户消息（形状未识别，可改用 text 粘贴）")
	}
	return texts, nil
}

// importConversationList accepts a JSON array, a single object, or an
// object wrapping the array under conversations/chats/history.
func importConversationList(content string) ([]map[string]any, error) {
	var root any
	if err := json.Unmarshal([]byte(content), &root); err != nil {
		return nil, err
	}
	switch node := root.(type) {
	case []any:
		out := []map[string]any{}
		for _, item := range node {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out, nil
	case map[string]any:
		for _, key := range []string{"conversations", "chats", "history", "data"} {
			if list, ok := node[key].([]any); ok {
				out := []map[string]any{}
				for _, item := range list {
					if m, ok := item.(map[string]any); ok {
						out = append(out, m)
					}
				}
				return out, nil
			}
		}
		return []map[string]any{node}, nil
	default:
		return nil, errors.New("unexpected export shape")
	}
}

// importPartsText flattens ChatGPT content.parts / Claude content blocks /
// Gemini parts into plain text.
func importPartsText(content any) string {
	m, _ := content.(map[string]any)
	if m == nil {
		return ""
	}
	var parts []any
	for _, key := range []string{"parts", "content"} {
		if list, ok := m[key].([]any); ok {
			parts = list
			break
		}
	}
	texts := []string{}
	for _, part := range parts {
		switch p := part.(type) {
		case string:
			texts = append(texts, p)
		case map[string]any:
			if text, _ := p["text"].(string); text != "" {
				texts = append(texts, text)
			}
		}
	}
	return strings.Join(texts, "\n")
}

// --- rule extraction ---------------------------------------------------------

type memoryCandidate struct {
	sentence   string
	category   string
	importance int
}

var (
	// Explicit "remember this" and identity statements are the strongest.
	memoryRememberPattern = regexp.MustCompile(`记住|请记下|别忘了|以后(请)?(叫我|称呼我)|remember (that|this)|don'?t forget`)
	memoryIdentityPattern = regexp.MustCompile(`我是|我叫|我的名字|我住在|我来自|我在.{1,20}(工作|上班|上学|读书)|我的(工作|职业|专业|学校|公司|家乡)|我今年.{1,6}岁|my name is|i am |i'?m |i live in|i work (at|as|in)`)
	memoryPreferPattern   = regexp.MustCompile(`我(最)?(喜欢|不喜欢|讨厌|爱吃|爱喝|偏好|习惯|通常|每天|每周|不用|只用|不能吃|对.{1,12}过敏)|我(是)?(吃素|素食)|i (like|love|prefer|hate|don'?t like|usually|always|never)`)
	memoryPossessPattern  = regexp.MustCompile(`我的(猫|狗|兔子?|家人|老婆|老公|妻子|丈夫|孩子|女儿|儿子|生日|电脑|手机|项目|团队|老板|家|车|爱好|梦想|目标).{0,30}(是|在|有|叫|名叫)|my (cat|dog|wife|husband|daughter|son|birthday|job|hobby|favorite)`)
	memoryFactPattern     = regexp.MustCompile(`我(有|养了|负责|正在做|在做|打算|计划|准备|想成为|的目标是)|i (have|own|am working on|plan to)`)
	memoryQuestionPattern = regexp.MustCompile(`[?？]\s*$|吗\s*$|呢\s*$|什么|怎么|为什么|如何|能不能|可以吗|帮我|请帮|写一|生成|翻译`)
)

// extractMemoryCandidates splits user texts into sentences and keeps the
// self-describing ones. Returns candidates plus a skipped count for
// credential-shaped sentences (never imported, never sent anywhere).
func extractMemoryCandidates(userTexts []string) ([]memoryCandidate, int) {
	candidates := []memoryCandidate{}
	skipped := 0
	seen := map[string]bool{}
	for _, text := range userTexts {
		for _, sentence := range splitMemorySentences(text) {
			cand, ok, credential := classifyMemorySentence(sentence)
			if credential {
				skipped++
				continue
			}
			if !ok {
				continue
			}
			key := normalizeMemoryFact(cand.sentence)
			if seen[key] {
				skipped++
				continue
			}
			seen[key] = true
			candidates = append(candidates, cand)
		}
	}
	return candidates, skipped
}

func splitMemorySentences(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		switch r {
		case '。', '！', '!', '？', '?', '；', ';', '\n', '\r':
			return true
		}
		return false
	})
	out := []string{}
	for _, f := range fields {
		s := strings.TrimSpace(f)
		s = strings.TrimLeft(s, "-*•·0123456789.、)） \t\"'「『")
		s = strings.TrimRight(s, "\"'」』 ")
		// English sentences end with ". " — split those too, but keep
		// decimals/domains intact by requiring a following space+capital
		// or end handled by the outer trim.
		for _, part := range regexp.MustCompile(`\.\s+`).Split(s, -1) {
			part = strings.TrimSpace(strings.TrimSuffix(part, "."))
			if part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func classifyMemorySentence(sentence string) (memoryCandidate, bool, bool) {
	s := strings.TrimSpace(sentence)
	runes := len([]rune(s))
	if runes < 4 || runes > memoryImportMaxSentence {
		return memoryCandidate{}, false, false
	}
	if strings.Contains(s, "http://") || strings.Contains(s, "https://") || strings.Contains(s, "```") {
		return memoryCandidate{}, false, false
	}
	if scanPartnerBrief(s) != "" {
		return memoryCandidate{}, false, true
	}
	lower := strings.ToLower(s)
	remember := memoryRememberPattern.MatchString(lower)
	identity := memoryIdentityPattern.MatchString(lower)
	prefer := memoryPreferPattern.MatchString(lower)
	possess := memoryPossessPattern.MatchString(lower)
	fact := memoryFactPattern.MatchString(lower)
	if !remember && !identity && !prefer && !possess && !fact {
		return memoryCandidate{}, false, false
	}
	// Questions and task requests are not facts, even in first person —
	// unless the user explicitly said "remember".
	if !remember && memoryQuestionPattern.MatchString(s) {
		return memoryCandidate{}, false, false
	}
	category := "preference"
	switch {
	case strings.Contains(s, "叫我") || strings.Contains(s, "称呼") || strings.Contains(s, "我叫") || strings.Contains(s, "我的名字"):
		category = "nickname"
	case strings.Contains(s, "每天") || strings.Contains(s, "每周") || strings.Contains(s, "通常") || strings.Contains(s, "习惯") || strings.Contains(s, "作息"):
		category = "routine"
	case strings.Contains(s, "生日") || strings.Contains(s, "结婚") || strings.Contains(s, "毕业") || strings.Contains(s, "入职"):
		category = "milestone"
	case strings.Contains(s, "最近") || strings.Contains(s, "正在") || strings.Contains(s, "打算") || strings.Contains(s, "计划"):
		category = "recent"
	}
	importance := 3
	if remember || identity {
		importance = 4
	}
	return memoryCandidate{sentence: s, category: category, importance: importance}, true, false
}

// refineMemoryCandidatesLocally optionally refines with a loopback model
// channel only. A remote channel, a credential-shaped prompt, or any
// failure returns ok=false and the caller keeps rule extraction — import
// content never leaves the machine.
func (a *AgentRuntime) refineMemoryCandidatesLocally(ctx context.Context, userTexts []string) ([]memoryCandidate, bool) {
	joined := truncateRunes(strings.Join(userTexts, "\n"), 12000)
	system := "从用户自己的发言里提炼关于用户本人的长期事实（身份、偏好、习惯、家人宠物、目标），每行一条、只写事实本身，不要解释，不要编造发言里没有的内容。没有可提炼的就回复空。"
	if scanPartnerBrief(system+"\n"+joined) != "" {
		return nil, false
	}
	targets, err := a.subagentProviderTargetsForPool(ctx, "lightweight")
	if err != nil {
		return nil, false
	}
	var picked *runtimeProviderTarget
	for i := range targets {
		t := targets[i]
		if strings.TrimSpace(t.Model) == "" || strings.TrimSpace(t.APIBase) == "" ||
			strings.EqualFold(strings.TrimSpace(t.Protocol), "google_gemini") {
			continue
		}
		if isLoopbackAPIBase(t.APIBase) {
			picked = &t
			break
		}
	}
	if picked == nil {
		return nil, false
	}
	callCtx, cancel := context.WithTimeout(ctx, partnerChatPersonaTimeout)
	defer cancel()
	payload := map[string]any{
		"model": picked.Model,
		"messages": []map[string]any{
			{"role": "system", "content": system},
			{"role": "user", "content": joined},
		},
		"temperature": 0.2,
		"max_tokens":  800,
		"stream":      false,
	}
	var completion chatCompletion
	if err := a.postProviderJSON(callCtx,
		providerEndpointURL(picked.Protocol, picked.APIBase, "/chat/completions"),
		picked.APIKey, payload, &completion); err != nil || len(completion.Choices) == 0 {
		return nil, false
	}
	candidates := []memoryCandidate{}
	seen := map[string]bool{}
	for _, line := range strings.Split(completion.Choices[0].Message.Content, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "-*•·0123456789.、)） "))
		if line == "" || len([]rune(line)) > memoryImportMaxSentence || scanPartnerBrief(line) != "" {
			continue
		}
		key := normalizeMemoryFact(line)
		if seen[key] {
			continue
		}
		seen[key] = true
		cand, ok, _ := classifyMemorySentence(line)
		if !ok {
			// Model phrasing may drop the first person; keep it as a
			// preference fact rather than discarding the refinement.
			cand = memoryCandidate{sentence: line, category: "preference", importance: 3}
		}
		candidates = append(candidates, cand)
		if len(candidates) >= memoryImportMaxMemories {
			break
		}
	}
	if len(candidates) == 0 {
		return nil, false
	}
	return candidates, true
}

// isLoopbackAPIBase reports whether a model endpoint is on this machine.
func isLoopbackAPIBase(apiBase string) bool {
	u, err := url.Parse(strings.TrimSpace(apiBase))
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
