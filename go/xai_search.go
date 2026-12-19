package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

// xaiResponsesResponse is intentionally tolerant of the Responses API output
// shape. Gateways have emitted both message-level and content-level text blocks.
type xaiResponsesResponse struct {
	Output []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Content []struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Annotations []struct {
				Type  string `json:"type"`
				URL   string `json:"url"`
				Title string `json:"title"`
			} `json:"annotations"`
		} `json:"content"`
	} `json:"output"`
	Usage         chatUsage      `json:"usage"`
	StreamText    string         `json:"-"`
	StreamSources []searchSource `json:"-"`
}

type xaiSearchConnection struct {
	providerConnectionConfig
	Model string
}

const (
	nativeSearchAttemptLimit  = 12 * time.Second
	searchSummaryAttemptLimit = 20 * time.Second
	searchTaskLimit           = 90 * time.Second
)

var xSearchCuePattern = regexp.MustCompile(`(?i)(?:看|刷|查|搜|去|上|逛|翻|扒|蹲|接入)\s*x(?:\b|上|里|的|平|热|动|消|推|帖|贴|社|博|主|号|友|实|新|[，。？！、\s]|$)|(?:^|[\s，。？！、@"'“‘（(])x\s*(?:上|里|的|平台|推|热搜|热榜|贴|帖|社区|动态|消息|实时|新闻|最新)|x\.com|twitter\.com|\btwitter\b|推特|推文|发推|推上|马斯克|elon\s*musk|羊毛|白嫖|免费额度|reddit|热帖|最新动态`)

func queryPrefersXSearch(query string) bool {
	return xSearchCuePattern.MatchString(strings.TrimSpace(query))
}

func isGrokSearchConnection(conn xaiSearchConnection) bool {
	combined := strings.ToLower(conn.ID + " " + conn.Provider + " " + conn.Model)
	return strings.Contains(combined, "grok") || strings.Contains(combined, "xai")
}

func reorderConnectionsForXSearch(connections []xaiSearchConnection) []xaiSearchConnection {
	if len(connections) <= 1 {
		return connections
	}
	grokFirst := make([]xaiSearchConnection, 0, len(connections))
	others := make([]xaiSearchConnection, 0, len(connections))
	for _, conn := range connections {
		if isGrokSearchConnection(conn) {
			grokFirst = append(grokFirst, conn)
		} else {
			others = append(others, conn)
		}
	}
	if len(grokFirst) == 0 {
		return connections
	}
	return append(grokFirst, others...)
}

func looksLikeUnverifiedSearchSummary(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || looksLikeSearchUnavailable(trimmed) {
		return true
	}
	lower := strings.ToLower(trimmed)
	for _, cue := range []string{
		"没找到能核实", "没有找到能核实", "未找到能核实",
		"无法访问 x", "无法访问x", "无法直接访问 x", "无法访问推特",
		"打不开 x", "打不开x", "无法使用任何搜索工具", "无法实时获取",
		"没有实时访问", "未检索到可核实", "没搜到能核实",
	} {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func isUnsupportedXSearchToolError(err error) bool {
	if err == nil {
		return false
	}
	var httpErr *providerHTTPError
	if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusBadRequest || httpErr.StatusCode == http.StatusUnprocessableEntity) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "x_search") || (strings.Contains(lower, "tool") && (strings.Contains(lower, "unsupported") || strings.Contains(lower, "invalid")))
}

func nativeSearchAttemptTimeout(connection xaiSearchConnection, remaining time.Duration) time.Duration {
	// The in-network Grok adapter is useful when healthy but should fail fast;
	// HTTPS connections honor configured TimeoutSeconds (capped at 60s) or 10s default.
	limit := nativeSearchAttemptLimit
	base := strings.ToLower(strings.TrimSpace(connection.APIBase))
	if strings.HasPrefix(base, "http://") || strings.Contains(strings.ToLower(connection.ID), "local") {
		limit = 4 * time.Second
		if connection.TimeoutSeconds > 0 && time.Duration(connection.TimeoutSeconds)*time.Second < limit {
			limit = time.Duration(connection.TimeoutSeconds) * time.Second
		}
	} else if connection.TimeoutSeconds > 0 {
		limit = time.Duration(connection.TimeoutSeconds) * time.Second
		if limit > 60*time.Second {
			limit = 60 * time.Second
		}
	} else if limit > 10*time.Second {
		limit = 10 * time.Second
	}
	if remaining > 0 && remaining < limit {
		limit = remaining
	}
	if limit < time.Second {
		return time.Second
	}
	return limit
}

func (a *AgentRuntime) xaiSearchConnection(ctx context.Context, searchConnectionID, policyAPIBase, policyCredentialRef, searchModel string) (xaiSearchConnection, error) {
	if a == nil || a.configStore == nil {
		return xaiSearchConnection{}, errors.New("search provider is unavailable")
	}
	var value xaiSearchConnection
	var err error
	if id := strings.TrimSpace(searchConnectionID); id != "" {
		err = a.configStore.db.QueryRowContext(ctx, `SELECT id, provider, protocol, api_base, credential_ref, timeout_seconds
			FROM provider_connections WHERE id = ? AND enabled = 1`, id).
			Scan(&value.ID, &value.Provider, &value.Protocol, &value.APIBase, &value.CredentialRef, &value.TimeoutSeconds)
	} else {
		err = a.configStore.db.QueryRowContext(ctx, `SELECT id, provider, protocol, api_base, credential_ref, timeout_seconds
			FROM provider_connections WHERE protocol = 'xai_responses' AND enabled = 1 ORDER BY id LIMIT 1`).
			Scan(&value.ID, &value.Provider, &value.Protocol, &value.APIBase, &value.CredentialRef, &value.TimeoutSeconds)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return xaiSearchConnection{}, errors.New("no enabled xai_responses provider connection")
	}
	if err != nil {
		return xaiSearchConnection{}, err
	}
	if value.Protocol != "xai_responses" {
		return xaiSearchConnection{}, errors.New("search provider connection must use xai_responses")
	}
	if strings.TrimSpace(value.CredentialRef) == "" {
		value.CredentialRef = policyCredentialRef
	}
	value.APIBase = strings.TrimRight(strings.TrimSpace(value.APIBase), "/")
	if value.APIBase == "" {
		value.APIBase = strings.TrimRight(strings.TrimSpace(policyAPIBase), "/")
	}
	if value.APIBase == "" || value.CredentialRef == "" {
		return xaiSearchConnection{}, errors.New("search provider is not configured")
	}
	value.Model = strings.TrimSpace(searchModel)
	if value.Model == "" {
		value.Model = "grok-4.5"
	}
	return value, nil
}

func (a *AgentRuntime) xaiSearchConnections(ctx context.Context, preferred []string, policyAPIBase, policyCredentialRef, searchModel string) ([]xaiSearchConnection, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil, errors.New("search configuration store is unavailable")
	}
	rdb := a.configStore.readOrPrimaryDB()
	rows, err := rdb.QueryContext(ctx, `SELECT id, provider, protocol, api_base, credential_ref, timeout_seconds
		FROM provider_connections WHERE protocol = 'xai_responses' AND enabled = 1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := make(map[string]xaiSearchConnection)
	orderedIDs := make([]string, 0)
	model := strings.TrimSpace(searchModel)
	if model == "" {
		model = "grok-4.5"
	}
	for rows.Next() {
		var value xaiSearchConnection
		if scanErr := rows.Scan(&value.ID, &value.Provider, &value.Protocol, &value.APIBase, &value.CredentialRef, &value.TimeoutSeconds); scanErr != nil {
			return nil, scanErr
		}
		if strings.TrimSpace(value.CredentialRef) == "" {
			value.CredentialRef = policyCredentialRef
		}
		value.APIBase = strings.TrimRight(strings.TrimSpace(value.APIBase), "/")
		if value.APIBase == "" {
			value.APIBase = strings.TrimRight(strings.TrimSpace(policyAPIBase), "/")
		}
		if value.APIBase == "" || value.CredentialRef == "" {
			continue
		}
		value.Model = model
		byID[value.ID] = value
		orderedIDs = append(orderedIDs, value.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(orderedIDs))
	values := make([]xaiSearchConnection, 0, len(orderedIDs))
	for _, id := range preferred {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		if value, ok := byID[id]; ok {
			seen[id] = true
			values = append(values, value)
		}
	}
	for _, id := range orderedIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		values = append(values, byID[id])
	}
	if len(values) == 0 {
		return nil, errors.New("no enabled xai_responses provider connection")
	}
	return values, nil
}

func (a *AgentRuntime) grokNativeResearchForRun(ctx context.Context, run *runRecord, originalQuery string, systemPrompt string) (string, []searchSource, bool, error) {
	policy, err := a.loadSearchPolicy(ctx)
	if err != nil || !policy.Enabled {
		return "", nil, false, err
	}
	preferred := append([]string{}, policy.SearchConnectionIDs...)
	if strings.TrimSpace(policy.SearchConnectionID) != "" {
		preferred = append([]string{policy.SearchConnectionID}, preferred...)
	}
	connections, err := a.xaiSearchConnections(ctx, preferred, policy.APIBase, policy.CredentialRef, policy.SearchModel)
	if err != nil {
		return "", nil, true, err
	}
	preferX := queryPrefersXSearch(originalQuery)
	if preferX {
		for idx := range connections {
			if customModel := strings.TrimSpace(policy.SearchConnectionModels[connections[idx].ID]); customModel != "" {
				connections[idx].Model = customModel
			}
		}
		connections = reorderConnectionsForXSearch(connections)
	}
	maxChars := policy.SearchSummaryMaxChars
	if maxChars < 40 || maxChars > 1200 {
		maxChars = 500
	}
	maxSources := 3
	if policy.SearchMaxSources != nil && *policy.SearchMaxSources >= 0 && *policy.SearchMaxSources <= 3 {
		maxSources = *policy.SearchMaxSources
	}
	includeLinks := searchQueryRequestsSources(originalQuery)
	if policy.SearchIncludeLinks != nil {
		includeLinks = includeLinks || *policy.SearchIncludeLinks
	}
	query := a.expandSearchQuery(run, originalQuery)
	today := beijingToday()
	var prompt string
	if personaPrompt := compactSearchSystemPrompt(systemPrompt); personaPrompt != "" {
		prompt = personaPrompt + fmt.Sprintf("\n当前日期：%s。涉及‘最近/今天/几号’时优先检索近期最新事件，不要拿几个月前的旧闻凑数。只用 3 到 5 条简短中文要点直接总结（每条保留准确日期、主体与关键事实，总字数最多 %d 字），不要写长篇大论，不要写搜索前说明，不要堆砌原始网址。", today, maxChars)
	} else {
		prompt = fmt.Sprintf("你是客观事实检索助手。当前日期：%s。涉及‘最近/今天/几号’时优先检索近期最新事件，不要拿几个月前的旧闻凑数。只用 3 到 5 条客观中文要点直接列出检索到的真实事件（每条必须保留准确日期、主体和关键事实，总字数最多 %d 字），不寒暄、不扮演角色、不写搜索前说明、不堆砌原始网址。", today, maxChars)
	}
	var lastErr error
	for connIdx, connection := range connections {
		if customModel := strings.TrimSpace(policy.SearchConnectionModels[connection.ID]); customModel != "" {
			connection.Model = customModel
		}
		key := a.providerCredential(connection.CredentialRef)
		if key == "" {
			lastErr = errors.New("search provider credential is not configured")
			continue
		}
		useXTool := preferX && isGrokSearchConnection(connection)
		tools := []map[string]string{{"type": "web_search"}}
		if useXTool {
			tools = []map[string]string{{"type": "web_search"}, {"type": "x_search"}}
		}
		attemptSystemPrompt := prompt
		if useXTool {
			attemptSystemPrompt += "\n检索 X (Twitter) 实时动态时，请优先使用 x_search 工具获取具体推文日期、作者（@账号）与核心摘要，禁止声称无法打开或无法访问 X。"
		}
		maxOutTokens := min(max(maxChars+250, 550), 800)
		if isGrokSearchConnection(connection) {
			// Grok-4.6 reasoning + x_search tool loops frequently burn 900+ reasoning tokens before final text.
			maxOutTokens = 4096
		}
		payload := map[string]any{
			"model": connection.Model,
			"input": []map[string]string{{"role": "system", "content": attemptSystemPrompt}, {"role": "user", "content": query}},
			"tools": tools, "stream": true,
			"max_output_tokens": maxOutTokens,
		}
		remaining := time.Duration(0)
		if deadline, ok := ctx.Deadline(); ok {
			remaining = time.Until(deadline)
		}
		attemptTimeout := nativeSearchAttemptTimeout(connection, remaining)
		if useXTool && connection.TimeoutSeconds <= 0 && attemptTimeout < 45*time.Second {
			attemptTimeout = 45 * time.Second
			if remaining > 0 && remaining < attemptTimeout {
				attemptTimeout = max(remaining, time.Second)
			}
		}
		safeBase, baseErr := secureServiceBase(connection.APIBase)
		if baseErr != nil {
			lastErr = fmt.Errorf("native web search via %s: %w", connection.ID, baseErr)
			continue
		}
		requestCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		var response xaiResponsesResponse
		responsesURL := providerEndpointURL(connection.Protocol, safeBase, "/responses")
		err = a.postProviderJSON(requestCtx, responsesURL, key, payload, &response)
		cancel()
		if err != nil && useXTool && isUnsupportedXSearchToolError(err) && ctx.Err() == nil {
			payload["tools"] = []map[string]string{{"type": "web_search"}}
			if deadline, ok := ctx.Deadline(); ok {
				remaining = time.Until(deadline)
			}
			retryCtx, retryCancel := context.WithTimeout(ctx, nativeSearchAttemptTimeout(connection, remaining))
			response = xaiResponsesResponse{}
			err = a.postProviderJSON(retryCtx, responsesURL, key, payload, &response)
			retryCancel()
		}
		if err != nil {
			lastErr = fmt.Errorf("native web search via %s: %w", connection.ID, err)
			continue
		}
		text, sources := parseXAIResponses(response)
		if strings.TrimSpace(text) == "" {
			lastErr = errors.New("native web search returned no summary")
			continue
		}
		if looksLikeUnverifiedSearchSummary(text) && connIdx+1 < len(connections) {
			lastErr = errors.New("native web search returned unverified summary")
			continue
		}
		if !searchResultRelevant(query, text, sources) {
			lastErr = errors.New("native web search result was not relevant")
			continue
		}
		text = finalizeSearchSummary(text, sources, maxChars, maxSources, includeLinks)
		if run != nil {
			a.recordSearchEntity(*run, originalQuery, sources)
			target := runtimeProviderTarget{EndpointID: connection.ID, Provider: connection.Provider, Model: connection.Model, APIBase: connection.APIBase, APIKey: key, TimeoutSeconds: connection.TimeoutSeconds}
			a.recordProviderUsage(run.ID, target, response.Usage)
		}
		return text, sources, true, nil
	}
	if lastErr == nil {
		lastErr = errors.New("native web search failed")
	}
	return "", nil, true, lastErr
}

func decodeXAIResponsesStream(body io.Reader, response *xaiResponsesResponse) error {
	type streamEvent struct {
		Type       string `json:"type"`
		Delta      string `json:"delta"`
		Annotation struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"annotation"`
		Response xaiResponsesResponse `json:"response"`
		Error    struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	scanner := bufio.NewScanner(io.LimitReader(body, maxToolBody))
	bufPtr := sseScannerBufPool.Get().(*[]byte)
	scanner.Buffer(*bufPtr, maxToolBody)
	defer sseScannerBufPool.Put(bufPtr)
	var text strings.Builder
	sources := []searchSource{}
	var completed *xaiResponsesResponse
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var event streamEvent
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return err
		}
		switch event.Type {
		case "response.output_text.delta":
			text.WriteString(event.Delta)
		case "response.output_text.annotation.added":
			if strings.TrimSpace(event.Annotation.URL) != "" {
				sources = append(sources, searchSource{URL: event.Annotation.URL, Title: event.Annotation.Title})
			}
		case "response.completed":
			value := event.Response
			completed = &value
		case "response.failed", "error":
			if message := strings.TrimSpace(event.Error.Message); message != "" {
				return errors.New(message)
			}
			return errors.New("native web search stream failed")
		}
	}
	if completed != nil {
		*response = *completed
	}
	response.StreamText = strings.TrimSpace(text.String())
	response.StreamSources = sources
	if err := scanner.Err(); err != nil {
		if sentence := completeSearchStreamSentence(response.StreamText); sentence != "" {
			response.StreamText = sentence
			return nil
		}
		return err
	}
	if response.StreamText == "" {
		text, _ := parseXAIResponses(*response)
		if text == "" {
			return errors.New("native web search stream returned no summary")
		}
	}
	return nil
}

func completeSearchStreamSentence(text string) string {
	runes := []rune(strings.TrimSpace(text))
	last := -1
	for index, character := range runes {
		if strings.ContainsRune("。！？.!?", character) {
			last = index + 1
		}
	}
	if last < 12 {
		return ""
	}
	return strings.TrimSpace(string(runes[:last]))
}

func compactSearchSystemPrompt(systemPrompt string) string {
	const maxRunes = 1800
	runes := []rune(strings.TrimSpace(systemPrompt))
	if len(runes) > maxRunes {
		runes = runes[len(runes)-maxRunes:]
	}
	return strings.TrimSpace(string(runes))
}

func parseXAIResponses(response xaiResponsesResponse) (string, []searchSource) {
	var parts []string
	var sources []searchSource
	seen := map[string]struct{}{}
	for _, source := range response.StreamSources {
		if strings.TrimSpace(source.URL) == "" {
			continue
		}
		if _, ok := seen[source.URL]; ok {
			continue
		}
		seen[source.URL] = struct{}{}
		sources = append(sources, source)
	}
	lastSearchIdx := -1
	for idx, item := range response.Output {
		itemType := strings.TrimSpace(item.Type)
		if itemType == "web_search_call" || itemType == "x_search_call" {
			lastSearchIdx = idx
		}
		for _, content := range item.Content {
			for _, annotation := range content.Annotations {
				if strings.TrimSpace(annotation.URL) == "" {
					continue
				}
				if _, ok := seen[annotation.URL]; ok {
					continue
				}
				seen[annotation.URL] = struct{}{}
				sources = append(sources, searchSource{Title: strings.TrimSpace(annotation.Title), URL: strings.TrimSpace(annotation.URL)})
			}
		}
	}
	collectParts := func(startIdx int) []string {
		collected := []string{}
		for idx, item := range response.Output {
			if idx < startIdx {
				continue
			}
			if value := strings.TrimSpace(item.Text); value != "" {
				collected = append(collected, value)
			}
			for _, content := range item.Content {
				if value := strings.TrimSpace(content.Text); value != "" {
					collected = append(collected, value)
				}
			}
		}
		return collected
	}
	if lastSearchIdx >= 0 {
		parts = collectParts(lastSearchIdx + 1)
	}
	if len(parts) == 0 {
		parts = collectParts(0)
	}
	if len(parts) == 0 {
		if value := strings.TrimSpace(response.StreamText); value != "" {
			parts = append(parts, value)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n")), sources
}

// filterRelevantSearchSources keeps only sources that share at least one
// query term, ordered by how many terms they hit. One on-topic source must not
// drag two unrelated RSS items into the summary with it.
func filterRelevantSearchSources(query string, sources []searchSource) []searchSource {
	terms := searchTerms(query)
	if len(terms) == 0 || len(sources) == 0 {
		return sources
	}
	type scored struct {
		source searchSource
		hits   int
	}
	kept := make([]scored, 0, len(sources))
	for _, source := range sources {
		haystack := strings.ToLower(source.Title + " " + source.Snippet + " " + source.Content)
		hits := 0
		for _, term := range terms {
			if strings.Contains(haystack, term) {
				hits++
			}
		}
		if hits > 0 {
			kept = append(kept, scored{source: source, hits: hits})
		}
	}
	if len(kept) == 0 {
		return nil
	}
	sort.SliceStable(kept, func(left, right int) bool { return kept[left].hits > kept[right].hits })
	result := make([]searchSource, 0, len(kept))
	for _, entry := range kept {
		result = append(result, entry.source)
	}
	return result
}

func searchResultRelevant(query, text string, sources []searchSource) bool {
	terms := searchTerms(query)
	if len(terms) == 0 {
		return true
	}
	joined := strings.ToLower(text)
	for _, source := range sources {
		joined += " " + strings.ToLower(source.Title+" "+source.Snippet+" "+source.Content)
	}
	hits := 0
	for _, term := range terms {
		if strings.Contains(joined, term) {
			hits++
		}
	}
	return hits > 0
}

func searchTerms(value string) []string {
	value = strings.ToLower(strings.TrimSpace(value))
	terms := []string{}
	for _, token := range strings.FieldsFunc(value, func(r rune) bool {
		return strings.ContainsRune(" ，。！？?,.!:：；;、\n\t", r)
	}) {
		runes := []rune(token)
		if len(runes) >= 2 {
			terms = append(terms, token)
		}
		if len(runes) >= 4 {
			for index := 0; index+1 < len(runes) && len(terms) < 64; index++ {
				pair := string(runes[index : index+2])
				if !containsAnyText(pair, []string{"帮我", "一下", "什么", "今天", "最近", "目前", "现在", "请问"}) {
					terms = append(terms, pair)
				}
			}
		}
	}
	return terms
}
