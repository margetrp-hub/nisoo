package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"erdai-agent-core/internal/netguard"
	"erdai-agent-core/internal/webreader"
)

const (
	maxWebFetchBodyBytes    = 1536 * 1024
	defaultWebpageMaxChars  = 3200
	hardMaxWebpageChars     = 6000
	defaultRSSFeedLimit     = 8
	hardMaxRSSFeedLimit     = 20
	maxWebFetchRedirectHops = 4
)

func fetchWebpageRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-fetch-webpage",
		Name:           "fetch_webpage",
		Description:    "抓取并提取指定公开网页（http/https）的可读 Markdown 正文与标题（使用 Readability 算法去噪，自带内网 SSRF 防护）。仅在用户已给出明确 URL 或搜索结果已返回具体链接时调用；查实时新闻、热点或未提供链接时请优先调用 grok_web_search，不要凭空猜测网址。",
		AdapterRef:     "core:fetch_webpage",
		ApprovalMode:   "auto",
		RiskLevel:      0,
		TimeoutSeconds: 20,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "要抓取的公开 http 或 https 网页完整 URL",
				},
				"maxChars": map[string]any{
					"type":        "integer",
					"description": "返回正文最大字数，默认 3200，上限 6000",
				},
			},
			"required": []string{"url"},
		},
	}
}

func fetchRSSFeedRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-fetch-rss-feed",
		Name:           "fetch_rss_feed",
		Description:    "解析公开 RSS、Atom 或 JSON Feed（含 GitHub Releases .atom 与 RSSHub）订阅源，返回最新条目标题、时间、链接与摘要。",
		AdapterRef:     "core:fetch_rss_feed",
		ApprovalMode:   "auto",
		RiskLevel:      0,
		TimeoutSeconds: 20,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "RSS、Atom 或 JSON Feed 订阅源 URL",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "返回条目数量，默认 8，上限 20",
				},
			},
			"required": []string{"url"},
		},
	}
}

func validateSafePublicURL(ctx context.Context, rawURL string, allowLoopbackForTest bool) (*url.URL, error) {
	return netguard.ValidateSafePublicURL(ctx, rawURL, allowLoopbackForTest)
}

func isBlockedWebFetchAddr(addr netip.Addr, allowLoopbackForTest bool) bool {
	return netguard.IsBlockedAddr(addr, allowLoopbackForTest)
}

func safePublicDialContext(allowLoopbackForTest bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return netguard.SafePublicDialContext(allowLoopbackForTest, func(host, reason string) {
		logRuntimeEvent("warn", "ssrf_blocked", "host", host, "reason", reason)
	})
}

func newSafePublicHTTPClient(timeout time.Duration, allowLoopbackForTest bool, existing *http.Client) *http.Client {
	return netguard.NewSafeHTTPClient(timeout, maxWebFetchRedirectHops, allowLoopbackForTest, existing, func(host, reason string) {
		logRuntimeEvent("warn", "ssrf_blocked", "host", host, "reason", reason)
	})
}

func (a *AgentRuntime) safeFetchURL(ctx context.Context, rawURL string) (string, string, []byte, error) {
	allowLoopback := a != nil && a.webFetchAllowLoopbackForTest
	if _, err := validateSafePublicURL(ctx, rawURL, allowLoopback); err != nil {
		return "", "", nil, err
	}
	var existingClient *http.Client
	if a != nil {
		existingClient = a.client
	}
	client := newSafePublicHTTPClient(15*time.Second, allowLoopback, existingClient)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", nil, err
	}
	req.Header.Set("User-Agent", "Nisoo-Reader/"+erdaiRuntimeVersion)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml,application/rss+xml,application/atom+xml,text/plain,application/json;q=0.9,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", nil, fmt.Errorf("upstream returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWebFetchBodyBytes))
	if err != nil {
		return "", "", nil, err
	}
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return finalURL, resp.Header.Get("Content-Type"), body, nil
}

func (a *AgentRuntime) tryFetchXPostViaFxTwitter(ctx context.Context, rawURL string) (string, string, string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed == nil {
		return "", "", "", false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	switch host {
	case "x.com", "www.x.com", "mobile.x.com", "twitter.com", "www.twitter.com", "mobile.twitter.com", "fxtwitter.com", "vxtwitter.com":
	default:
		return "", "", "", false
	}
	trimmedPath := strings.Trim(parsed.Path, "/")
	parts := []string{}
	if trimmedPath != "" {
		parts = strings.Split(trimmedPath, "/")
	}
	apiPath := ""
	switch {
	case len(parts) >= 3 && strings.EqualFold(parts[1], "status"):
		apiPath = "/" + parts[0] + "/status/" + parts[2]
	case len(parts) >= 4 && strings.EqualFold(parts[0], "i") && strings.EqualFold(parts[1], "web") && strings.EqualFold(parts[2], "status"):
		apiPath = "/i/status/" + parts[3]
	case len(parts) == 1 && parts[0] != "" && !containsAnyText(strings.ToLower(parts[0]), []string{"search", "explore", "home", "i", "intent", "hashtag", "notifications", "messages", "settings"}):
		apiPath = "/" + parts[0]
	default:
		hint := "X (Twitter) 动态流或搜索页需要登录，静态网页抓取器无法直接展开页面。查某博主或实时推文请直接调用 `grok_web_search`（在 query 中带上 `x.com`、博主 `@账号` 或关键词）即可实时获取，无需告知用户打不开 X。"
		return "X 平台实时检索指引", hint, rawURL, true
	}
	base := strings.TrimRight(strings.TrimSpace(a.fxtwitterBaseURL), "/")
	if base == "" {
		base = "https://api.fxtwitter.com"
	}
	_, _, body, fetchErr := a.safeFetchURL(ctx, base+apiPath)
	if fetchErr != nil {
		return "", "", "", false
	}
	var fxResp struct {
		Code  int `json:"code"`
		Tweet *struct {
			URL       string `json:"url"`
			CreatedAt string `json:"created_at"`
			Text      string `json:"text"`
			Likes     int    `json:"likes"`
			Retweets  int    `json:"retweets"`
			Replies   int    `json:"replies"`
			Views     int    `json:"views"`
			Author    struct {
				Name       string `json:"name"`
				ScreenName string `json:"screen_name"`
			} `json:"author"`
			Quote *struct {
				Text   string `json:"text"`
				Author struct {
					ScreenName string `json:"screen_name"`
				} `json:"author"`
			} `json:"quote"`
		} `json:"tweet"`
		User *struct {
			Name        string `json:"name"`
			ScreenName  string `json:"screen_name"`
			Description string `json:"description"`
			Followers   int    `json:"followers"`
			Tweets      int    `json:"tweets"`
			URL         string `json:"url"`
		} `json:"user"`
	}
	if json.Unmarshal(body, &fxResp) != nil || fxResp.Code != 200 {
		return "", "", "", false
	}
	if fxResp.Tweet != nil {
		t := fxResp.Tweet
		title := fmt.Sprintf("@%s (%s) 的 X 推文", t.Author.ScreenName, t.Author.Name)
		var md strings.Builder
		md.WriteString(fmt.Sprintf("**作者**：%s (@%s)\n", t.Author.Name, t.Author.ScreenName))
		if strings.TrimSpace(t.CreatedAt) != "" {
			md.WriteString(fmt.Sprintf("**发布时间**：%s\n", t.CreatedAt))
		}
		md.WriteString(fmt.Sprintf("**互动**：👍 %d · 🔁 %d · 💬 %d · 👁 %d\n\n", t.Likes, t.Retweets, t.Replies, t.Views))
		md.WriteString(strings.TrimSpace(t.Text))
		if t.Quote != nil && strings.TrimSpace(t.Quote.Text) != "" {
			md.WriteString(fmt.Sprintf("\n\n> **引用 @%s**：%s", t.Quote.Author.ScreenName, strings.TrimSpace(t.Quote.Text)))
		}
		outURL := firstNonEmpty(strings.TrimSpace(t.URL), rawURL)
		return title, md.String(), outURL, true
	}
	if fxResp.User != nil {
		u := fxResp.User
		title := fmt.Sprintf("@%s (%s) X 主页简介", u.ScreenName, u.Name)
		md := fmt.Sprintf("**账号**：%s (@%s)\n**粉丝**：%d · **发帖**：%d\n**简介**：%s\n\n（如需看该博主的最新推文内容，请同时调用 `grok_web_search` 检索 `@%s` 在 X 的最新推文。）",
			u.Name, u.ScreenName, u.Followers, u.Tweets, strings.TrimSpace(u.Description), u.ScreenName)
		return title, md, firstNonEmpty(strings.TrimSpace(u.URL), rawURL), true
	}
	return "", "", "", false
}

func (a *AgentRuntime) executeFetchWebpageTool(ctx context.Context, args map[string]any) (toolResult, error) {
	rawURL := stringArgument(args, "url")
	maxChars := intArgument(args, "maxChars", defaultWebpageMaxChars)
	if maxChars < 200 {
		maxChars = 200
	}
	if maxChars > hardMaxWebpageChars {
		maxChars = hardMaxWebpageChars
	}
	res, via, err := a.executeUnifiedMCPWebRead(ctx, rawURL, maxChars, false, "")
	if err != nil {
		return toolResult{}, err
	}
	encoded, _ := json.Marshal(map[string]any{
		"ok":          true,
		"via":         via,
		"url":         res.URL,
		"title":       res.Title,
		"contentType": res.ContentType,
		"excerpt":     res.Markdown,
		"truncated":   res.Truncated,
	})
	return toolResult{Content: string(encoded)}, nil
}

func (a *AgentRuntime) executeFetchRSSFeedTool(ctx context.Context, args map[string]any) (toolResult, error) {
	rawURL := stringArgument(args, "url")
	limit := intArgument(args, "limit", defaultRSSFeedLimit)
	if limit < 1 {
		limit = 1
	}
	if limit > hardMaxRSSFeedLimit {
		limit = hardMaxRSSFeedLimit
	}
	return a.executeUnifiedMCPRSSRead(ctx, rawURL, limit)
}

func (a *AgentRuntime) executeFetchRSSFeedToolNative(ctx context.Context, rawURL string, limit int) (toolResult, error) {
	finalURL, _, body, err := a.safeFetchURL(ctx, rawURL)
	if err != nil {
		return toolResult{}, err
	}
	feedTitle, format, items, err := parseFeedXML(body, limit)
	if err != nil {
		return toolResult{}, err
	}
	encoded, _ := json.Marshal(map[string]any{
		"ok":        true,
		"url":       finalURL,
		"feedTitle": feedTitle,
		"format":    format,
		"count":     len(items),
		"items":     items,
	})
	return toolResult{Content: string(encoded)}, nil
}

func extractReadableWebpage(rawHTML, rawURL string) (string, string) {
	return webreader.ExtractReadableWebpage(rawHTML, rawURL)
}

func sanitizeHTMLDocument(rawHTML string) (string, string) {
	return webreader.SanitizeHTMLDocument(rawHTML)
}

func extractPlainTextFromHTML(raw string) string {
	return webreader.ExtractPlainTextFromHTML(raw)
}

func collapseInlineSpace(s string) string {
	return webreader.CollapseInlineSpace(s)
}

func collapseReadableLines(s string) string {
	return webreader.CollapseReadableLines(s)
}

type parsedFeedItem = webreader.ParsedFeedItem

func parseFeedXML(body []byte, limit int) (string, string, []parsedFeedItem, error) {
	return webreader.ParseFeedXML(body, limit)
}

func intArgument(args map[string]any, key string, fallback int) int {
	raw, exists := args[key]
	if !exists || raw == nil {
		return fallback
	}
	switch value := raw.(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	}
	return fallback
}
