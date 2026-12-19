package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

func (a *AgentRuntime) grokSearchForRun(ctx context.Context, run runRecord, query string) (toolResult, error) {
	text, sources, via, err := a.executeUnifiedMCPSearch(ctx, &run, query, "")
	if err != nil {
		return toolResult{}, err
	}
	body := map[string]any{"ok": true, "via": via, "result": text}
	if len(sources) > 0 {
		compactSources := make([]map[string]string, 0, min(len(sources), 5))
		for _, source := range sources {
			item := map[string]string{
				"title": strings.TrimSpace(source.Title),
				"url":   strings.TrimSpace(source.URL),
			}
			if pub := strings.TrimSpace(source.Published); pub != "" {
				item["published"] = pub
			}
			if snip := truncateRunes(cleanSearchText(firstNonEmpty(source.Snippet, source.Content)), 200); snip != "" {
				item["snippet"] = snip
			}
			compactSources = append(compactSources, item)
			if len(compactSources) == 5 {
				break
			}
		}
		body["sources"] = compactSources
	}
	encoded, _ := json.Marshal(body)
	return toolResult{Content: string(encoded)}, nil
}

func (a *AgentRuntime) endpointModelByID(ctx context.Context, endpointID string) string {
	endpointID = strings.TrimSpace(endpointID)
	if endpointID == "" || a == nil || a.configStore == nil || a.configStore.db == nil {
		return ""
	}
	var model string
	if err := a.configStore.db.QueryRowContext(ctx, `SELECT model FROM model_endpoints WHERE id = ? AND enabled = 1 LIMIT 1`, endpointID).Scan(&model); err != nil {
		return ""
	}
	return strings.TrimSpace(model)
}

func (a *AgentRuntime) grokSearchForRunWithPrompt(ctx context.Context, run runRecord, query, systemPrompt string) (toolResult, error) {
	text, _, via, err := a.executeUnifiedMCPSearch(ctx, &run, query, systemPrompt)
	if err != nil {
		return toolResult{}, err
	}
	encoded, _ := json.Marshal(map[string]any{"ok": true, "via": via, "result": text})
	return toolResult{Content: string(encoded)}, nil
}

func (a *AgentRuntime) grokResearch(ctx context.Context, query string) (string, []searchSource, error) {
	return a.grokResearchForRun(ctx, nil, query)
}

func (a *AgentRuntime) grokResearchForRun(ctx context.Context, run *runRecord, query string) (string, []searchSource, error) {
	return a.grokResearchForRunWithPrompt(ctx, run, query, "")
}

func (a *AgentRuntime) searchRunPersisted(run *runRecord) bool {
	if a == nil || a.db == nil || run == nil || strings.TrimSpace(run.ID) == "" {
		return false
	}
	var exists int
	return a.db.QueryRow(`SELECT 1 FROM agent_runs WHERE id = ? LIMIT 1`, run.ID).Scan(&exists) == nil
}

type ephemeralSearchCacheRecord struct {
	Text    string         `json:"text"`
	Sources []searchSource `json:"sources,omitempty"`
}

func (a *AgentRuntime) reserveEphemeralSearch(runID, query string) (string, []searchSource, bool, error) {
	if a == nil || strings.TrimSpace(runID) == "" {
		return "", nil, false, nil
	}
	hash := searchQueryHash(query)
	a.ephemeralSearchMu.Lock()
	defer a.ephemeralSearchMu.Unlock()
	if a.ephemeralSearchQueries == nil {
		a.ephemeralSearchQueries = make(map[string][]string)
	}
	for len(a.ephemeralSearchQueries) >= 256 {
		for k := range a.ephemeralSearchQueries {
			if k != runID {
				delete(a.ephemeralSearchQueries, k)
				break
			}
		}
		if len(a.ephemeralSearchQueries) >= 256 {
			break
		}
	}
	seen := a.ephemeralSearchQueries[runID]
	for _, h := range seen {
		if h == hash {
			if raw, ok := a.ephemeralSearchCache[runID+"\x00"+hash]; ok {
				var rec ephemeralSearchCacheRecord
				if strings.HasPrefix(raw, "{") && json.Unmarshal([]byte(raw), &rec) == nil && rec.Text != "" {
					return rec.Text, rec.Sources, true, nil
				}
				return raw, nil, true, nil
			}
			return "", nil, true, errors.New("search query already attempted in this run")
		}
	}
	if len(seen) >= maxSearchQueriesPerRun {
		return "", nil, true, errors.New("search query budget exhausted; summarize available sources or ask the user to narrow the request")
	}
	a.ephemeralSearchQueries[runID] = append(seen, hash)
	return "", nil, false, nil
}

func (a *AgentRuntime) finishEphemeralSearch(runID, query, text string, sources []searchSource, err error) {
	if a == nil || strings.TrimSpace(runID) == "" || err != nil || strings.TrimSpace(text) == "" {
		return
	}
	hash := searchQueryHash(query)
	key := runID + "\x00" + hash
	encoded, encErr := json.Marshal(ephemeralSearchCacheRecord{Text: text, Sources: sources})
	val := text
	if encErr == nil {
		val = string(encoded)
	}
	a.ephemeralSearchMu.Lock()
	defer a.ephemeralSearchMu.Unlock()
	if a.ephemeralSearchCache == nil {
		a.ephemeralSearchCache = make(map[string]string)
	}
	for len(a.ephemeralSearchCache) >= 256 {
		for k := range a.ephemeralSearchCache {
			if k != key {
				delete(a.ephemeralSearchCache, k)
				break
			}
		}
		if len(a.ephemeralSearchCache) >= 256 {
			break
		}
	}
	a.ephemeralSearchCache[key] = val
}

func (a *AgentRuntime) grokResearchForRunWithPrompt(ctx context.Context, run *runRecord, query, systemPrompt string) (text string, sources []searchSource, err error) {
	if query == "" {
		return "", nil, errors.New("Grok search query is required")
	}
	originalQuery := strings.TrimSpace(query)
	if run != nil {
		if a.searchRunPersisted(run) {
			cachedText, cachedSources, handled, cacheErr := a.beginSearchRun(run, originalQuery)
			if handled {
				return cachedText, cachedSources, cacheErr
			}
			defer func() {
				if err != nil {
					if persistErr := a.finishSearchRunFailure(run.ID, originalQuery, err); persistErr != nil {
						err = errors.Join(err, persistErr)
					}
					return
				}
				if persistErr := a.finishSearchRunSuccess(run.ID, originalQuery, text, sources); persistErr != nil {
					err = persistErr
				}
			}()
		} else if strings.TrimSpace(run.ID) != "" {
			cachedText, cachedSources, handled, cacheErr := a.reserveEphemeralSearch(run.ID, originalQuery)
			if handled {
				return cachedText, cachedSources, cacheErr
			}
			defer func() {
				a.finishEphemeralSearch(run.ID, originalQuery, text, sources, err)
			}()
		}
	}
	if nativeText, nativeSources, handled, nativeErr := a.grokNativeResearchForRun(ctx, run, originalQuery, systemPrompt); handled && nativeErr == nil {
		return nativeText, nativeSources, nil
	} else if handled && ctx.Err() != nil {
		return "", nil, ctx.Err()
	}
	query = a.expandSearchQuery(run, query)
	policy, err := a.loadSearchPolicy(ctx)
	if err != nil || !policy.Enabled {
		return "", nil, errors.New("Grok search is disabled")
	}
	summaryModel := strings.TrimSpace(policy.SearchModel)
	summaryConnection := providerConnectionConfig{}
	if connection, ok, connectionErr := a.providerConnectionForEndpoint(policy.SearchSummaryEndpointID, ""); connectionErr != nil {
		return "", nil, connectionErr
	} else if ok {
		summaryConnection = connection
		if endpointModel := a.endpointModelByID(ctx, policy.SearchSummaryEndpointID); endpointModel != "" {
			summaryModel = endpointModel
		}
	} else if connection, ok, connectionErr := a.providerConnectionByID(ctx, policy.SearchConnectionID); connectionErr != nil {
		return "", nil, connectionErr
	} else if ok {
		summaryConnection = connection
	}
	if summaryConnection.ID != "" {
		policy.APIBase = summaryConnection.APIBase
		policy.CredentialRef = summaryConnection.CredentialRef
	}
	isGeminiSummary := summaryConnection.Protocol == "google_gemini"
	var geminiCandidates []geminiSummaryCandidate
	var credential, base string
	if isGeminiSummary {
		geminiCandidates = a.resolveGeminiSummaryCandidates(summaryConnection)
		if len(geminiCandidates) == 0 {
			return "", nil, errors.New("Grok search is not configured")
		}
	} else {
		credential = a.grokCredential(policy.CredentialRef)
		if credential == "" {
			return "", nil, errors.New("Grok search is not configured")
		}
		base, err = secureServiceBase(policy.APIBase)
		if err != nil {
			return "", nil, err
		}
	}
	maxChars := policy.SearchSummaryMaxChars
	if maxChars < 120 || maxChars > 1200 {
		maxChars = 450
	}
	maxSources := 3
	if policy.SearchMaxSources != nil {
		maxSources = *policy.SearchMaxSources
	}
	if maxSources < 0 || maxSources > 3 {
		maxSources = 3
	}
	includeSourceLinks := false
	if policy.SearchIncludeLinks != nil {
		includeSourceLinks = *policy.SearchIncludeLinks
	}
	includeSourceLinks = includeSourceLinks || searchQueryRequestsSources(originalQuery)
	retrievalQuery := searchRetrievalQuery(query)
	sources, err = a.searchRSS(ctx, retrievalQuery)
	if err != nil || len(sources) == 0 {
		return "", nil, errors.New("web search returned no sources")
	}
	// Drop off-topic RSS items before they reach the summary model. A short
	// honest "没搜到" beats a confident answer built on unrelated sources.
	sources = filterRelevantSearchSources(retrievalQuery, sources)
	if len(sources) == 0 || !searchResultRelevant(retrievalQuery, "", sources) {
		return "", nil, errors.New("web search results were not relevant")
	}
	var sourceText strings.Builder
	for index, source := range sources {
		content := strings.TrimSpace(firstNonEmpty(source.Content, source.Snippet))
		if len([]rune(content)) > 1800 {
			content = truncateRunes(content, 1800)
		}
		if pub := strings.TrimSpace(source.Published); pub != "" {
			fmt.Fprintf(&sourceText, "%d. %s [%s]\n%s\n%s\n", index+1, source.Title, pub, content, source.URL)
		} else {
			fmt.Fprintf(&sourceText, "%d. %s\n%s\n%s\n", index+1, source.Title, content, source.URL)
		}
	}
	summaryPrompt := searchSummaryInstruction(maxChars, maxSources)
	if personaPrompt := compactSearchSystemPrompt(systemPrompt); personaPrompt != "" {
		summaryPrompt += "\n保持下面角色的表达节奏，但不要改变检索事实：\n" + personaPrompt
		summaryPrompt += "\n搜索结果只作内部参考。不要输出‘目前能确认的是’、‘资料显示’、‘百度百科’、来源清单或搜索过程；直接按当前角色像聊天一样回答。陪伴型角色先接话，再简短说结论。"
	} else {
		summaryPrompt += "\n只客观列出核实到的事件要点（每条保留准确日期、主体与核心事实），不寒暄、不扮演角色，不输出‘目前能确认的是’、‘资料显示’或搜索过程。"
	}
	payload := map[string]any{
		"model": summaryModel,
		"messages": []map[string]any{
			{"role": "system", "content": summaryPrompt},
			{"role": "user", "content": query + "\n\n搜索结果：\n" + sourceText.String()},
		},
		"stream": false, "temperature": 0.2, "max_tokens": min(max(maxChars*2, 600), 1200),
	}
	var (
		completion      chatCompletion
		summaryErr      error
		usedSummaryConn = summaryConnection
		usedSummaryBase = policy.APIBase
		usedSummaryKey  = credential
	)
	if isGeminiSummary {
		seed := originalQuery
		if run != nil && strings.TrimSpace(run.ID) != "" {
			seed = run.ID + ":" + originalQuery
		}
		startIdx := deterministicCandidateStartIndex(seed, len(geminiCandidates))
		for i := 0; i < len(geminiCandidates); i++ {
			cand := geminiCandidates[(startIdx+i)%len(geminiCandidates)]
			summaryContext, cancelSummary := context.WithTimeout(ctx, searchSummaryAttemptLimit)
			completion, summaryErr = a.geminiGenerateContent(summaryContext, cand.apiBase, cand.apiKey, summaryModel, payload)
			cancelSummary()
			if summaryErr == nil && len(completion.Choices) > 0 && strings.TrimSpace(completion.Choices[0].Message.Content) != "" {
				usedSummaryConn = cand.conn
				usedSummaryBase = cand.apiBase
				usedSummaryKey = cand.apiKey
				break
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				return "", nil, ctx.Err()
			}
		}
	} else {
		summaryContext, cancelSummary := context.WithTimeout(ctx, searchSummaryAttemptLimit)
		summaryErr = a.postProviderJSON(summaryContext, providerEndpointURL(summaryConnection.Protocol, base, "/chat/completions"), credential, payload, &completion)
		cancelSummary()
	}
	if summaryErr != nil && errors.Is(ctx.Err(), context.Canceled) {
		return "", nil, ctx.Err()
	}
	text = ""
	if summaryErr == nil && len(completion.Choices) > 0 {
		text = strings.TrimSpace(completion.Choices[0].Message.Content)
		if run != nil {
			a.recordProviderUsage(run.ID, runtimeProviderTarget{
				EndpointID: usedSummaryConn.ID, Provider: usedSummaryConn.Provider,
				Model: summaryModel, APIBase: usedSummaryBase, APIKey: usedSummaryKey,
				TimeoutSeconds: int(searchSummaryAttemptLimit / time.Second),
			}, completion.Usage)
		}
	}
	if searchSummaryNeedsRetry(text, maxChars, maxSources) {
		text = compactSearchFallback(sources, maxChars)
	}
	if !searchResultRelevant(retrievalQuery, text, sources) {
		return "", nil, errors.New("web search summary was not relevant")
	}
	text = finalizeSearchSummary(text, sources, maxChars, maxSources, includeSourceLinks)
	if run != nil {
		a.recordSearchEntity(*run, originalQuery, sources)
	}
	return text, sources, nil
}

type geminiSummaryCandidate struct {
	conn    providerConnectionConfig
	apiBase string
	apiKey  string
}

func (a *AgentRuntime) resolveGeminiSummaryCandidates(primary providerConnectionConfig) []geminiSummaryCandidate {
	var candidates []geminiSummaryCandidate
	seen := map[string]bool{}
	appendConn := func(conn providerConnectionConfig) {
		key := strings.TrimSpace(a.providerCredential(conn.CredentialRef))
		if key == "" {
			return
		}
		base, err := secureServiceBase(conn.APIBase)
		if err != nil {
			return
		}
		dedupKey := base + "\x00" + key
		if seen[dedupKey] {
			return
		}
		seen[dedupKey] = true
		candidates = append(candidates, geminiSummaryCandidate{conn: conn, apiBase: base, apiKey: key})
	}
	if primary.Protocol == "google_gemini" {
		appendConn(primary)
	}
	if a != nil && a.configStore != nil && a.configStore.db != nil {
		rows, err := a.configStore.db.Query(`
			SELECT id, provider, protocol, api_base, credential_ref, timeout_seconds
			FROM provider_connections
			WHERE enabled = 1 AND protocol = 'google_gemini'
			ORDER BY id LIMIT 8
		`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var conn providerConnectionConfig
				if rows.Scan(&conn.ID, &conn.Provider, &conn.Protocol, &conn.APIBase, &conn.CredentialRef, &conn.TimeoutSeconds) == nil {
					appendConn(conn)
				}
			}
		}
	}
	return candidates
}

var searchRetrievalReplacer = strings.NewReplacer(
	"帮我搜索一下", " ", "帮我搜索", " ", "搜索一下", " ",
	"帮我搜一下", " ", "帮我搜", " ", "帮我查一下", " ", "帮我查", " ", "查一下", " ",
	"联网看看", " ", "网上看看", " ", "给我找一下", " ", "找一下", " ",
	"并用一句话总结", " ", "用一句话总结", " ", "一句话总结", " ",
	"简单总结", " ", "总结一下", " ", "今天的", " ", "今天", " ",
	"的最新消息", " 最新消息", "，", " ", "。", " ", "？", " ", "！", " ",
)

func searchRetrievalQuery(query string) string {
	original := strings.TrimSpace(query)
	query = strings.Join(strings.Fields(searchRetrievalReplacer.Replace(original)), " ")
	if query == "" {
		return original
	}
	return query
}

const maxSearchQueriesPerRun = 5

func searchQueryHash(query string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(strings.Join(strings.Fields(query), " ")))))
}

// Each distinct query has its own receipt. The atomic insert also bounds
// concurrent callers; repeated queries do not consume additional budget.
func (a *AgentRuntime) beginSearchRun(run *runRecord, query string) (string, []searchSource, bool, error) {
	if a == nil || a.db == nil || run == nil || strings.TrimSpace(run.ID) == "" {
		return "", nil, false, nil
	}
	hash := searchQueryHash(query)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := a.db.Exec(`INSERT OR IGNORE INTO agent_search_queries
		(run_id, query_hash, status, created_at, updated_at) SELECT ?, ?, 'running', ?, ?
		WHERE (SELECT count(*) FROM agent_search_queries WHERE run_id = ?) < ?`,
		run.ID, hash, now, now, run.ID, maxSearchQueriesPerRun)
	if err != nil {
		return "", nil, true, fmt.Errorf("search state persist failed: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return "", nil, true, fmt.Errorf("search reservation count failed: %w", err)
	}
	if changed == 1 {
		return "", nil, false, nil
	}
	var status, errorMessage string
	var resultCipher, sourcesCipher []byte
	err = a.db.QueryRow(`SELECT status, result_cipher, sources_cipher, error_message
		FROM agent_search_queries WHERE run_id = ? AND query_hash = ?`, run.ID, hash).
		Scan(&status, &resultCipher, &sourcesCipher, &errorMessage)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, true, errors.New("search query budget exhausted; summarize available sources or ask the user to narrow the request")
	}
	if err != nil {
		return "", nil, true, fmt.Errorf("search state read failed: %w", err)
	}
	switch status {
	case "succeeded":
		text, sources, decodeErr := a.decodeSearchCache(resultCipher, sourcesCipher)
		return text, sources, true, decodeErr
	case "failed":
		if strings.TrimSpace(errorMessage) == "" {
			errorMessage = "web search failed"
		}
		return "", nil, true, errors.New(errorMessage)
	default:
		return "", nil, true, errors.New("web search already attempted for this message")
	}
}

func (a *AgentRuntime) finishSearchRunSuccess(runID, query, text string, sources []searchSource) error {
	if a == nil || a.db == nil || strings.TrimSpace(runID) == "" {
		return nil
	}
	resultCipher, err := a.encrypt([]byte(text))
	if err != nil {
		return err
	}
	sourcesJSON, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	sourcesCipher, err := a.encrypt(sourcesJSON)
	if err != nil {
		return err
	}
	result, err := a.db.Exec(`UPDATE agent_search_queries SET status = 'succeeded', result_cipher = ?,
		sources_cipher = ?, error_message = '', updated_at = ? WHERE run_id = ? AND query_hash = ? AND status = 'running'`,
		resultCipher, sourcesCipher, time.Now().UTC().Format(time.RFC3339Nano), runID, searchQueryHash(query))
	return checkSearchReceiptUpdate(result, err)
}

func (a *AgentRuntime) finishSearchRunFailure(runID, query string, searchErr error) error {
	if a == nil || a.db == nil || strings.TrimSpace(runID) == "" {
		return nil
	}
	message := "web search failed"
	if searchErr != nil && strings.TrimSpace(searchErr.Error()) != "" {
		message = searchErr.Error()
	}
	if len(message) > 500 {
		message = utf8Prefix(message, 500)
	}
	result, err := a.db.Exec(`UPDATE agent_search_queries SET status = 'failed', error_message = ?,
		updated_at = ? WHERE run_id = ? AND query_hash = ? AND status = 'running'`, message, time.Now().UTC().Format(time.RFC3339Nano), runID, searchQueryHash(query))
	return checkSearchReceiptUpdate(result, err)
}

func checkSearchReceiptUpdate(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return errors.New("search reservation is no longer running")
	}
	return nil
}

func (a *AgentRuntime) decodeSearchCache(resultCipher, sourcesCipher []byte) (string, []searchSource, error) {
	if len(resultCipher) == 0 || len(sourcesCipher) == 0 {
		return "", nil, errors.New("cached web search result is incomplete")
	}
	result, err := a.decrypt(resultCipher)
	if err != nil {
		return "", nil, err
	}
	sourcesJSON, err := a.decrypt(sourcesCipher)
	if err != nil {
		return "", nil, err
	}
	var sources []searchSource
	if err := json.Unmarshal(sourcesJSON, &sources); err != nil {
		return "", nil, err
	}
	return string(result), sources, nil
}

func searchQueryRequestsSources(query string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	return containsAnyText(query, []string{
		"来源", "出处", "原文", "链接", "网址", "url", "source", "link",
	})
}

type searchSource struct {
	Title     string
	URL       string
	Snippet   string
	Content   string
	Published string
}

func (a *AgentRuntime) searchRSS(ctx context.Context, query string) ([]searchSource, error) {
	endpoint, err := secureSearchBase(a.effectiveSearchBaseURL())
	if err != nil {
		return nil, err
	}
	parameters := endpoint.Query()
	parameters.Set("q", query)
	endpoint.RawQuery = parameters.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/rss+xml, application/xml;q=0.9")
	request.Header.Set("User-Agent", "Mozilla/5.0")
	response, err := a.httpClient().Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("search returned HTTP %d", response.StatusCode)
	}
	var feed struct {
		Channel struct {
			Items []struct {
				Title       string `xml:"title"`
				Link        string `xml:"link"`
				Description string `xml:"description"`
				Published   string `xml:"pubDate"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.NewDecoder(io.LimitReader(response.Body, maxToolBody)).Decode(&feed); err != nil {
		return nil, err
	}
	sources := make([]searchSource, 0, 6)
	fetchIndices := make([]int, 0, 3)
	for _, item := range feed.Channel.Items {
		title := strings.TrimSpace(item.Title)
		link, err := url.Parse(strings.TrimSpace(item.Link))
		if err != nil || title == "" || link.Scheme != "https" || link.Host == "" {
			continue
		}
		source := searchSource{Title: title, URL: link.String(), Snippet: cleanSearchText(item.Description), Published: strings.TrimSpace(item.Published)}
		idx := len(sources)
		sources = append(sources, source)
		if idx < 3 && !strings.EqualFold(link.Host, "news.google.com") {
			fetchIndices = append(fetchIndices, idx)
		}
		if len(sources) == 6 {
			break
		}
	}
	if len(fetchIndices) > 0 {
		var wg sync.WaitGroup
		for _, idx := range fetchIndices {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				fetchCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				defer cancel()
				content, _ := a.fetchSearchContent(fetchCtx, sources[i].URL)
				sources[i].Content = content
			}(idx)
		}
		wg.Wait()
	}
	for i := range sources {
		if sources[i].Content == "" {
			sources[i].Content = sources[i].Snippet
		}
	}
	return sources, nil
}

var (
	searchScriptStylePattern = regexp.MustCompile(`(?is)<(script|style|noscript)[^>]*>.*?</(script|style|noscript)>`)
	searchHTMLTagPattern     = regexp.MustCompile(`<[^>]+>`)
)

func cleanSearchText(value string) string {
	value = searchScriptStylePattern.ReplaceAllString(value, " ")
	value = html.UnescapeString(searchHTMLTagPattern.ReplaceAllString(value, " "))
	return strings.Join(strings.Fields(value), " ")
}

func (a *AgentRuntime) fetchSearchContent(ctx context.Context, rawURL string) (string, error) {
	allowLoopback := a != nil && a.webFetchAllowLoopbackForTest
	endpoint, err := validateSafePublicURLSyntax(rawURL, allowLoopback)
	if err != nil {
		return "", err
	}
	if a != nil && a.client != nil && a.client.Transport != nil {
		if _, ok := a.client.Transport.(*http.Transport); !ok {
			if _, err := validateSafePublicURL(ctx, endpoint.String(), allowLoopback); err != nil {
				return "", err
			}
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Accept", "text/html, text/plain;q=0.8")
	request.Header.Set("User-Agent", "Mozilla/5.0")
	fetchClient := a.safePublicHTTPClient(5 * time.Second)
	response, err := fetchClient.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("source returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 128*1024))
	if err != nil {
		return "", err
	}
	return truncateRunes(cleanSearchText(string(data)), 4000), nil
}

var (
	searchURLPattern      = regexp.MustCompile(`https?://[^\s\]\[()<>，。]+`)
	searchMarkdownPattern = regexp.MustCompile(`\[([^\]]+)]\(https?://[^)]+\)`)
	searchCitationPattern = regexp.MustCompile(`(?:\[\[\d+\]\]|\[\d+\]|【\d+】)(?:\([^)]*\))?`)
	searchListPrefix      = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)、])\s*`)
)

func searchSummaryInstruction(maxChars, maxSources int) string {
	return fmt.Sprintf(
		"只根据给定资料直接回答问题。先归纳结论，不要逐条复述标题、摘要或搜索结果，不要写成资料清单。正文最多%d个中文字符，通常2到4句；最多引用%d个来源。资料不足就明确说不足，不得编造，也不得声称还要搜索。",
		maxChars, maxSources,
	)
}

func searchSummaryNeedsRetry(text string, _ int, _ int) bool {
	text = strings.TrimSpace(text)
	if text == "" || looksLikeSearchUnavailable(text) {
		return true
	}
	return searchSummaryBody(text) == ""
}

func finalizeSearchSummary(text string, sources []searchSource, maxChars, maxSources int, includeLinks bool) string {
	body := searchSummaryBody(text)
	if len([]rune(body)) > maxChars {
		body = truncateSearchSentence(body, maxChars)
	}
	// Search answers are conclusions by default. Sources are an explicit opt-in,
	// otherwise even host names make the reply read like a search results page.
	if !includeLinks || maxSources == 0 || len(sources) == 0 {
		return body
	}
	references := make([]string, 0, maxSources)
	seen := map[string]struct{}{}
	for _, source := range sources {
		parsed, err := url.Parse(strings.TrimSpace(source.URL))
		if err != nil || parsed.Host == "" {
			continue
		}
		reference := source.URL
		if _, ok := seen[reference]; ok {
			continue
		}
		seen[reference] = struct{}{}
		references = append(references, reference)
		if len(references) == maxSources {
			break
		}
	}
	if len(references) == 0 {
		return body
	}
	return strings.TrimSpace(body) + "\n参考：" + strings.Join(references, "、")
}

func searchSummaryBody(text string) string {
	text = searchCitationPattern.ReplaceAllString(text, "")
	text = searchMarkdownPattern.ReplaceAllString(text, "$1")
	text = searchURLPattern.ReplaceAllString(text, "")
	parts := make([]string, 0, 4)
	seen := map[string]struct{}{}
	for _, line := range nonEmptyLines(text) {
		line = strings.TrimSpace(searchListPrefix.ReplaceAllString(line, ""))
		lower := strings.ToLower(line)
		if line == "" || strings.HasPrefix(lower, "来源") || strings.HasPrefix(lower, "参考") ||
			strings.HasPrefix(lower, "sources") || strings.HasPrefix(lower, "references") ||
			strings.TrimSuffix(line, "：") == "搜索结果" {
			continue
		}
		key := normalizeReplyForComparison(line)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		parts = append(parts, line)
	}
	return strings.Join(parts, "\n")
}

func nonEmptyLines(text string) []string {
	lines := make([]string, 0, 8)
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func truncateSearchSentence(text string, maxChars int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= maxChars {
		return string(runes)
	}
	boundary := -1
	for index, character := range runes[:maxChars] {
		if strings.ContainsRune("。！？!?；;\n", character) {
			boundary = index + 1
		}
	}
	if boundary >= maxChars/2 {
		return strings.TrimSpace(string(runes[:boundary]))
	}
	return strings.TrimSpace(string(runes[:maxChars-1])) + "…"
}

func compactSearchFallback(sources []searchSource, maxChars int) string {
	parts := make([]string, 0, 3)
	for _, source := range sources {
		title := cleanSearchText(source.Title)
		snippet := cleanSearchText(source.Snippet)
		entry := firstNonEmpty(title, snippet)
		if entry == "" {
			continue
		}
		if pub := strings.TrimSpace(source.Published); pub != "" && len([]rune(entry)) < 70 {
			entry = fmt.Sprintf("%s（%s）", entry, truncateRunes(pub, 25))
		}
		parts = append(parts, truncateRunes(entry, 85))
		if len(parts) == 3 {
			break
		}
	}
	if len(parts) > 0 {
		return truncateSearchSentence(strings.Join(parts, "；"), maxChars)
	}
	return "这次搜到的资料太散，我先不乱下结论。"
}

func humanizeSearchReply(text string) string {
	text = searchSummaryBody(text)
	for _, prefix := range []string{
		"目前能确认的是：", "目前能确认的是:", "资料显示：", "资料显示:",
		"搜索结果显示：", "搜索结果显示:", "根据搜索结果，", "根据搜索结果,",
		"根据百度百科，", "根据百度百科,",
	} {
		text = strings.TrimSpace(strings.TrimPrefix(text, prefix))
	}
	text = strings.TrimSpace(strings.TrimSuffix(text, "_百度百科"))
	text = strings.TrimSpace(strings.TrimSuffix(text, "- 百度百科"))
	return text
}

func (a *AgentRuntime) expandSearchQuery(run *runRecord, query string) string {
	query = strings.TrimSpace(query)
	if run == nil || len(run.Attachments) > 0 || !searchFollowUpIntent(query) {
		return query
	}
	var hint string
	var encrypted []byte
	var expiresAt string
	_ = a.db.QueryRow(`SELECT persona_id, entity_cipher, entity_hint, expires_at FROM agent_search_entities
		WHERE agent_instance_id = ? AND transport = ? AND transport_instance = ?
		AND conversation_ref = ? AND sender_ref = ? AND thread_key = ?
		AND persona_id = ? AND (expires_at = '' OR expires_at > ?)
		ORDER BY created_at DESC LIMIT 1`, runtimeInstanceScopeID(*run), run.Transport,
		runtimeTransportInstanceScopeID(*run), run.ConversationRef, run.SenderRef, run.ThreadKey,
		run.PersonaID, time.Now().UTC().Format(time.RFC3339Nano)).Scan(new(string), &encrypted, &hint, &expiresAt)
	if len(encrypted) > 0 {
		if plain, err := a.decrypt(encrypted); err == nil {
			hint = string(plain)
		}
	}
	if strings.TrimSpace(hint) == "" {
		return query
	}
	return hint + " " + query
}

func searchFollowUpIntent(query string) bool {
	query = strings.TrimSpace(query)
	for _, marker := range []string{"这是谁", "这个人", "他是谁", "她是谁", "它是谁", "原型", "出处", "来源"} {
		if strings.Contains(query, marker) {
			return true
		}
	}
	return false
}

func (a *AgentRuntime) recordSearchEntity(run runRecord, query string, sources []searchSource) {
	query = strings.TrimSpace(query)
	if query == "" || len([]rune(query)) > 500 {
		return
	}
	entityHint := deriveSearchEntityHint(query, sources)
	if entityHint == "" {
		return
	}
	urls := make([]string, 0, len(sources))
	for _, source := range sources {
		urls = append(urls, source.URL)
	}
	encoded, _ := json.Marshal(urls)
	entityCipher, err := a.encrypt([]byte(entityHint))
	if err != nil {
		return
	}
	queryCipher, err := a.encrypt([]byte(query))
	if err != nil {
		return
	}
	sourcesCipher, err := a.encrypt(encoded)
	if err != nil {
		return
	}
	expiresAt := time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339Nano)
	_, _ = a.db.Exec(`INSERT INTO agent_search_entities
		(agent_instance_id, transport, transport_instance, conversation_ref, sender_ref, thread_key, persona_id, entity_hint, query, sources_json,
		 entity_cipher, query_cipher, sources_cipher, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, '', '', '[]', ?, ?, ?, ?, ?)`, runtimeInstanceScopeID(run), run.Transport,
		runtimeTransportInstanceScopeID(run), run.ConversationRef, run.SenderRef, run.ThreadKey, run.PersonaID,
		entityCipher, queryCipher, sourcesCipher, expiresAt, time.Now().UTC().Format(time.RFC3339Nano))
}

func deriveSearchEntityHint(query string, sources []searchSource) string {
	value := strings.TrimSpace(query)
	for _, prefix := range []string{
		"\u5e2e\u6211\u641c\u7d22", "\u5e2e\u6211\u67e5\u4e00\u4e0b", "\u5e2e\u6211\u627e\u4e00\u4e0b", "\u67e5\u4e00\u4e0b", "\u641c\u7d22",
		"\u544a\u8bc9\u6211", "please search", "search for", "look up",
	} {
		value = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(value), strings.ToLower(prefix)))
	}
	for _, suffix := range []string{
		"\u662f\u8c01", "\u662f\u4ec0\u4e48", "\u7684\u539f\u578b\u662f\u8c01", "\u51fa\u81ea\u54ea\u91cc", "\u662f\u4ec0\u4e48\u4f5c\u54c1",
		"who is it", "what is it",
	} {
		value = strings.TrimSpace(strings.TrimSuffix(strings.ToLower(value), strings.ToLower(suffix)))
	}
	value = strings.Trim(value, " \t\r\n,.;:!?\u3002\uff0c\uff1b\uff1a\uff01\uff1f")
	if len([]rune(value)) >= 2 && len([]rune(value)) <= 80 {
		return value
	}
	for _, source := range sources {
		if title := strings.TrimSpace(source.Title); title != "" {
			return truncateRunes(title, 80)
		}
	}
	return ""
}

func secureSearchBase(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return nil, errors.New("ERDAI_SEARCH_BASE_URL must be an HTTPS URL without credentials or fragment")
	}
	return parsed, nil
}

func looksLikeSearchPromise(text string) bool {
	for _, marker := range []string{"我将搜索", "准备搜索", "先进行搜索", "先进行网络搜索", "I will search"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func looksLikeSearchUnavailable(text string) bool {
	if looksLikeSearchPromise(text) {
		return true
	}
	text = strings.ToLower(strings.TrimSpace(text))
	for _, marker := range []string{
		"\u6ca1\u8054\u7f51", "\u6ca1\u6709\u8054\u7f51", "\u4e0d\u80fd\u8054\u7f51", "\u65e0\u6cd5\u8054\u7f51", "\u6ca1\u6709\u8054\u7f51\u68c0\u7d22",
		"\u4e0d\u80fd\u641c\u7d22", "\u65e0\u6cd5\u641c\u7d22", "\u628a\u94fe\u63a5\u53d1\u6765", "\u628a\u622a\u56fe\u53d1\u6765",
		"cannot browse", "can't browse", "unable to browse", "no web access",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}
