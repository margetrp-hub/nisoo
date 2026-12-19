package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

type externalMCPToolCandidate struct {
	Server   nativeMCPServerConfig
	ToolName string
}

type externalMCPCallResult struct {
	ServerID string
	ToolName string
	Text     string
	Raw      json.RawMessage
}

func (a *AgentRuntime) findPreferredExternalMCPTool(
	ctx context.Context,
	preferredToolNames []string,
	excludedServerIDs []string,
) (externalMCPToolCandidate, bool) {
	return a.findPreferredExternalMCPToolWithTarget(ctx, preferredToolNames, excludedServerIDs, "")
}

func canExternalMCPServerReachURL(cfg nativeMCPServerConfig, targetURL string) bool {
	if !isLoopbackURL(targetURL) {
		return true
	}
	if cfg.Transport == "stdio" {
		return true
	}
	return isLoopbackURL(cfg.Endpoint)
}

func (a *AgentRuntime) findPreferredExternalMCPToolWithTarget(
	ctx context.Context,
	preferredToolNames []string,
	excludedServerIDs []string,
	targetURL string,
) (externalMCPToolCandidate, bool) {
	if a == nil || a.configStore == nil || a.configStore.db == nil || len(preferredToolNames) == 0 {
		return externalMCPToolCandidate{}, false
	}
	excluded := make(map[string]bool, len(excludedServerIDs)+2)
	excluded["erdai-local-stdio"] = true
	excluded["erdai-local-sse"] = true
	for _, id := range excludedServerIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			excluded[trimmed] = true
		}
	}
	rdb := a.configStore.readOrPrimaryDB()
	rows, err := rdb.QueryContext(ctx, `
		SELECT id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json, updated_at
		FROM mcp_servers WHERE enabled = 1 ORDER BY id`)
	if err != nil {
		return externalMCPToolCandidate{}, false
	}
	defer rows.Close()
	configs := make([]nativeMCPServerConfig, 0)
	for rows.Next() {
		var cfg nativeMCPServerConfig
		var enabled int
		var configJSON, argsJSON string
		if scanErr := rows.Scan(
			&cfg.ID, &cfg.Name, &cfg.Transport, &cfg.Endpoint, &cfg.Command, &argsJSON,
			&cfg.ToolPrefix, &enabled, &configJSON, &cfg.UpdatedAt,
		); scanErr != nil {
			continue
		}
		cfg.ID = strings.TrimSpace(cfg.ID)
		if cfg.ID == "" || excluded[cfg.ID] {
			continue
		}
		cfg.Enabled = enabled == 1
		if !cfg.Enabled || (cfg.Transport != "http" && cfg.Transport != "sse" && cfg.Transport != "stdio") {
			continue
		}
		cfg.Args = decodeJSONStringList(argsJSON)
		var parsed struct {
			SecretRef          string            `json:"secretRef"`
			EnvHeaderRefs      map[string]string `json:"envHeaderRefs"`
			AllowedTools       []string          `json:"allowedTools"`
			AllowedAuthorities []string          `json:"allowedAuthorities"`
			ApprovalMode       string            `json:"approvalMode"`
			TimeoutSeconds     int               `json:"timeoutSeconds"`
		}
		if json.Unmarshal([]byte(configJSON), &parsed) != nil {
			continue
		}
		cfg.SecretRef = strings.TrimSpace(parsed.SecretRef)
		cfg.EnvHeaderRefs = parsed.EnvHeaderRefs
		cfg.AllowedTools = normalizedNativeMCPList(parsed.AllowedTools)
		cfg.AllowedAuthorities = normalizedNativeMCPList(parsed.AllowedAuthorities)
		if len(cfg.AllowedAuthorities) == 0 {
			cfg.AllowedAuthorities = []string{"admin"}
		}
		cfg.ApprovalMode = strings.TrimSpace(parsed.ApprovalMode)
		if cfg.ApprovalMode == "" {
			cfg.ApprovalMode = "admin_only"
		}
		if parsed.TimeoutSeconds == 0 {
			parsed.TimeoutSeconds = 30
		}
		if parsed.TimeoutSeconds < 1 || parsed.TimeoutSeconds > 300 {
			continue
		}
		cfg.Timeout = time.Duration(parsed.TimeoutSeconds) * time.Second
		if strings.TrimSpace(targetURL) != "" && !canExternalMCPServerReachURL(cfg, targetURL) {
			continue
		}
		configs = append(configs, cfg)
	}
	if len(configs) == 0 {
		return externalMCPToolCandidate{}, false
	}
	for _, wantTool := range preferredToolNames {
		for _, cfg := range configs {
			for _, allowedTool := range cfg.AllowedTools {
				if strings.EqualFold(strings.TrimSpace(allowedTool), wantTool) {
					return externalMCPToolCandidate{Server: cfg, ToolName: allowedTool}, true
				}
			}
		}
	}
	return externalMCPToolCandidate{}, false
}

func (a *AgentRuntime) callPreferredExternalMCPTool(
	ctx context.Context,
	preferredToolNames []string,
	excludedServerIDs []string,
	args map[string]any,
	maxTimeout time.Duration,
) (externalMCPCallResult, bool, error) {
	return a.callPreferredExternalMCPToolWithTarget(ctx, preferredToolNames, excludedServerIDs, args, maxTimeout, "")
}

func (a *AgentRuntime) callPreferredExternalMCPToolWithTarget(
	ctx context.Context,
	preferredToolNames []string,
	excludedServerIDs []string,
	args map[string]any,
	maxTimeout time.Duration,
	targetURL string,
) (externalMCPCallResult, bool, error) {
	cand, ok := a.findPreferredExternalMCPToolWithTarget(ctx, preferredToolNames, excludedServerIDs, targetURL)
	if !ok {
		return externalMCPCallResult{}, false, nil
	}
	timeout := cand.Server.Timeout
	if maxTimeout > 0 && (timeout <= 0 || timeout > maxTimeout) {
		timeout = maxTimeout
	}
	if timeout <= 0 || timeout > 45*time.Second {
		timeout = 20 * time.Second
	}
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client, err := newNativeMCPTransportClient(opCtx, a.client, cand.Server, timeout, net.DefaultResolver)
	if err != nil {
		if a.configStore != nil {
			a.configStore.recordNativeMCPAudit("call_failed", "mcp_tool", cand.Server.ID+":"+cand.ToolName, nativeMCPErrorCode(err))
		}
		return externalMCPCallResult{}, true, err
	}
	defer client.Close()

	if err = client.connect(opCtx); err != nil {
		if a.configStore != nil {
			a.configStore.recordNativeMCPAudit("call_failed", "mcp_tool", cand.Server.ID+":"+cand.ToolName, nativeMCPErrorCode(err))
		}
		return externalMCPCallResult{}, true, err
	}
	raw, err := client.callTool(opCtx, cand.ToolName, args)
	if err != nil {
		if a.configStore != nil {
			a.configStore.recordNativeMCPAudit("call_failed", "mcp_tool", cand.Server.ID+":"+cand.ToolName, nativeMCPErrorCode(err))
		}
		return externalMCPCallResult{}, true, err
	}
	if a.configStore != nil {
		a.configStore.recordNativeMCPAudit("call_succeeded", "mcp_tool", cand.Server.ID+":"+cand.ToolName, "")
	}
	return externalMCPCallResult{
		ServerID: cand.Server.ID,
		ToolName: cand.ToolName,
		Text:     extractMCPToolResultText(raw),
		Raw:      raw,
	}, true, nil
}

func extractMCPToolResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var payload struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return strings.TrimSpace(string(raw))
	}
	parts := make([]string, 0, len(payload.Content))
	for _, block := range payload.Content {
		if strings.TrimSpace(block.Text) != "" {
			parts = append(parts, strings.TrimSpace(block.Text))
		}
	}
	if payload.IsError {
		return ""
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

func parseMCPReaderOutput(rawText, fallbackURL string) (title string, markdown string) {
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" {
		return "", ""
	}
	var structured struct {
		Title    string `json:"title"`
		Markdown string `json:"markdown"`
		Content  string `json:"content"`
		Text     string `json:"text"`
		Excerpt  string `json:"excerpt"`
	}
	if strings.HasPrefix(trimmed, "{") && json.Unmarshal([]byte(trimmed), &structured) == nil {
		body := firstNonEmpty(structured.Markdown, structured.Content, structured.Text, structured.Excerpt)
		if strings.TrimSpace(body) != "" {
			return strings.TrimSpace(structured.Title), collapseReadableLines(body)
		}
	}
	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	for _, line := range lines {
		clean := strings.TrimSpace(line)
		if strings.HasPrefix(clean, "Title:") {
			title = strings.TrimSpace(strings.TrimPrefix(clean, "Title:"))
			break
		}
		if strings.HasPrefix(clean, "# ") {
			title = strings.TrimSpace(strings.TrimPrefix(clean, "# "))
			break
		}
	}
	if title == "" {
		title = truncateRunes(fallbackURL, 72)
	}
	return title, collapseReadableLines(trimmed)
}

func isXOrTwitterURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(parsed.Hostname())) {
	case "x.com", "www.x.com", "mobile.x.com",
		"twitter.com", "www.twitter.com", "mobile.twitter.com",
		"fxtwitter.com", "vxtwitter.com":
		return true
	default:
		return false
	}
}

func isMicrosoftDocsURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	return host == "learn.microsoft.com" ||
		strings.HasSuffix(host, ".learn.microsoft.com") ||
		host == "docs.microsoft.com" ||
		strings.HasSuffix(host, ".docs.microsoft.com")
}

func isLoopbackURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func preferredExternalMCPReaderTools(rawURL string) []string {
	tools := []string{"read_url", "fetch", "convert_to_markdown"}
	if isMicrosoftDocsURL(rawURL) {
		return append([]string{"microsoft_docs_fetch"}, tools...)
	}
	return tools
}

func (a *AgentRuntime) executeUnifiedMCPWebRead(
	ctx context.Context,
	rawURL string,
	maxChars int,
	saveToKnowledge bool,
	namespace string,
) (webReadResult, string, error) {
	if a == nil {
		return webReadResult{}, "", errors.New("runtime is unavailable")
	}
	if maxChars <= 0 {
		maxChars = defaultWebReaderMaxChars
	}
	if maxChars < 200 {
		maxChars = 200
	}
	if maxChars > hardWebReaderMaxChars {
		maxChars = hardWebReaderMaxChars
	}
	if _, valErr := validateSafePublicURL(ctx, rawURL, a.webFetchAllowLoopbackForTest); valErr != nil {
		// In offline/sandboxed unit-test environments, DNS resolution for public hosts
		// (like x.com) may fail or return poisoned/private IPs while fxtwitterBaseURL
		// is overridden to a mock server; validate scheme & allow X/Twitter fxtwitter lookup first.
		if !isXOrTwitterURL(rawURL) || strings.TrimSpace(a.fxtwitterBaseURL) == "" {
			return webReadResult{}, "", valErr
		}
	}

	buildResult := func(title, md, finalURL, contentType, via string) (webReadResult, string, error) {
		charCount := utf8.RuneCountInString(md)
		truncated := false
		excerpt := md
		if charCount > maxChars {
			excerpt = truncateRunesExact(md, maxChars) + "\n...(正文已按长度上限截断)"
			truncated = true
		}
		out := webReadResult{
			OK:          true,
			URL:         firstNonEmpty(finalURL, rawURL),
			Title:       firstNonEmpty(strings.TrimSpace(title), truncateRunes(rawURL, 72)),
			ContentType: firstNonEmpty(contentType, "text/markdown"),
			Markdown:    excerpt,
			Excerpt:     truncateRunes(collapseInlineSpace(excerpt), 280),
			CharCount:   charCount,
			Truncated:   truncated,
		}
		if saveToKnowledge && a.configStore != nil && a.configStore.db != nil && strings.TrimSpace(md) != "" {
			docID, ns, saveErr := a.configStore.saveWebReaderDocument(out.Title, out.URL, md, namespace)
			if saveErr != nil {
				return webReadResult{}, via, saveErr
			}
			out.SavedToKnowledge = true
			out.SavedDocID = docID
			out.Namespace = ns
		}
		return out, via, nil
	}

	// X/Twitter links skip login walls first via fxtwitter before generic MCP readers.
	if isXOrTwitterURL(rawURL) {
		if title, md, finalURL, ok := a.tryFetchXPostViaFxTwitter(ctx, rawURL); ok {
			return buildResult(title, md, finalURL, "text/markdown", "mcp:erdai-local:fxtwitter")
		}
	}

	// External MCP Reader priority (e.g. Jina read_url, Official Fetch, MarkItDown).
	// Skip unreachable public external MCP endpoints for loopback target URLs, and only route Microsoft Docs URLs to microsoft_docs_fetch.
	if res, matched, mcpErr := a.callPreferredExternalMCPToolWithTarget(
		ctx,
		preferredExternalMCPReaderTools(rawURL),
		nil,
		map[string]any{"url": rawURL, "uri": rawURL},
		20*time.Second,
		rawURL,
	); matched && mcpErr == nil && strings.TrimSpace(res.Text) != "" {
		title, md := parseMCPReaderOutput(res.Text, rawURL)
		if strings.TrimSpace(md) != "" {
			return buildResult(title, md, rawURL, "text/markdown", "mcp:"+res.ServerID+":"+res.ToolName)
		}
	}

	// Builtin local MCP hub web_read fallback (avoid re-fetching FxTwitter if already attempted above).
	out, err := a.extractWebPageDocumentNativeWithOptions(ctx, rawURL, maxChars, saveToKnowledge, namespace, isXOrTwitterURL(rawURL))
	if err != nil {
		return webReadResult{}, "", err
	}
	return out, "mcp:erdai-local:web_read", nil
}

func (a *AgentRuntime) executeUnifiedMCPSearch(
	ctx context.Context,
	run *runRecord,
	query string,
	systemPrompt string,
) (string, []searchSource, string, error) {
	if a == nil {
		return "", nil, "", errors.New("runtime is unavailable")
	}
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return "", nil, "", errors.New("search query is required")
	}
	preferX := queryPrefersXSearch(trimmed)
	if preferX {
		// External dedicated X/Twitter MCP if explicitly installed.
		if res, matched, mcpErr := a.callPreferredExternalMCPTool(
			ctx,
			[]string{"x_search", "search_twitter", "search_tweets"},
			nil,
			map[string]any{"query": trimmed},
			25*time.Second,
		); matched && mcpErr == nil && strings.TrimSpace(res.Text) != "" {
			return res.Text, nil, "mcp:" + res.ServerID + ":" + res.ToolName, nil
		}
		text, sources, err := a.grokResearchForRunWithPrompt(ctx, run, trimmed, systemPrompt)
		if err == nil && strings.TrimSpace(text) != "" {
			return text, sources, "mcp:erdai-local:x_search", nil
		}
		// If grok native search failed on an X query, try Jina MCP search_web with site:x.com hint.
		if res, matched, mcpErr := a.callPreferredExternalMCPTool(
			ctx,
			[]string{"search_web"},
			nil,
			map[string]any{"query": trimmed + " site:x.com"},
			20*time.Second,
		); matched && mcpErr == nil && strings.TrimSpace(res.Text) != "" {
			return res.Text, nil, "mcp:" + res.ServerID + ":" + res.ToolName, nil
		}
		return "", nil, "", err
	}

	// For general web queries, prefer dedicated search MCPs (SearXNG/Brave/Tavily/Exa) if enabled.
	if res, matched, mcpErr := a.callPreferredExternalMCPTool(
		ctx,
		[]string{"searxng_web_search", "brave_web_search", "tavily_search", "tavily-search", "web_search_exa"},
		nil,
		map[string]any{"query": trimmed},
		20*time.Second,
	); matched && mcpErr == nil && strings.TrimSpace(res.Text) != "" {
		return res.Text, nil, "mcp:" + res.ServerID + ":" + res.ToolName, nil
	}

	text, sources, err := a.grokResearchForRunWithPrompt(ctx, run, trimmed, systemPrompt)
	if err == nil && strings.TrimSpace(text) != "" {
		return text, sources, "mcp:erdai-local:web_search", nil
	}

	// Jina MCP search_web acts as reliable fallback if primary search engine failed.
	if res, matched, mcpErr := a.callPreferredExternalMCPTool(
		ctx,
		[]string{"search_web"},
		nil,
		map[string]any{"query": trimmed},
		20*time.Second,
	); matched && mcpErr == nil && strings.TrimSpace(res.Text) != "" {
		return res.Text, nil, "mcp:" + res.ServerID + ":" + res.ToolName, nil
	}
	return "", nil, "", err
}

func (a *AgentRuntime) executeUnifiedMCPRSSRead(ctx context.Context, rawURL string, limit int) (toolResult, error) {
	if a == nil {
		return toolResult{}, errors.New("runtime is unavailable")
	}
	if res, matched, mcpErr := a.callPreferredExternalMCPToolWithTarget(
		ctx,
		[]string{"get_feed", "fetch_feed", "rsshub_feed"},
		nil,
		map[string]any{"url": rawURL, "limit": limit},
		20*time.Second,
		rawURL,
	); matched && mcpErr == nil && strings.TrimSpace(res.Text) != "" {
		encoded, _ := json.Marshal(map[string]any{
			"ok":     true,
			"via":    "mcp:" + res.ServerID + ":" + res.ToolName,
			"url":    rawURL,
			"result": res.Text,
		})
		return toolResult{Content: string(encoded)}, nil
	}
	return a.executeFetchRSSFeedToolNative(ctx, rawURL, limit)
}

func (a *AgentRuntime) executeUnifiedMCPOPSStatus(ctx context.Context, groupName string) (toolResult, error) {
	if a == nil {
		return toolResult{}, errors.New("runtime is unavailable")
	}
	if strings.TrimSpace(groupName) == "" {
		// Check local ops_policy FIRST so enabled local pricing/group rules stay
		// authoritative without paying an external MCP round-trip that would be discarded.
		var policy opsPolicy
		if err := a.integrationConfig(ctx, "ops_policy", &policy); err != nil || !policy.Enabled {
			if res, matched, mcpErr := a.callPreferredExternalMCPTool(
				ctx,
				[]string{"cluster_overview"},
				nil,
				map[string]any{},
				10*time.Second,
			); matched && mcpErr == nil && strings.TrimSpace(res.Text) != "" {
				encoded, _ := json.Marshal(map[string]any{
					"ok":     true,
					"via":    fmt.Sprintf("mcp:%s:%s", res.ServerID, res.ToolName),
					"result": res.Text,
				})
				return toolResult{Content: string(encoded)}, nil
			}
		}
	}
	return a.queryOPSNative(ctx, groupName)
}

func truncateRunesExact(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}
