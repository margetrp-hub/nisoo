package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultLiveBenchBaseURL       = "https://livebench.ai"
	defaultLiveBenchFallbackRel   = "20261106"
	defaultGeminiRadarURL         = "https://geminiradar.com/model-iq-data.json"
	defaultCodexRadarSpeed24hURL  = "https://speed-api.codexradar.com/api/agent-speed/public/models?window=24h&source=all"
	radarMemoryCacheTTL           = 5 * time.Minute
	radarStaleFallbackTTL         = 24 * time.Hour
	opsMemoryCacheTTL             = 15 * time.Second
	opsStaleFallbackTTL           = 5 * time.Minute
	liveBenchReleaseCacheTTL      = 6 * time.Hour
)

type opsGroupsCacheEntry struct {
	key       string
	groups    []opsGroup
	fetchedAt time.Time
}

type radarCacheEntry struct {
	text      string
	fetchedAt time.Time
}

type liveBenchReleaseCache struct {
	release   string
	fetchedAt time.Time
}

type liveBenchModel struct {
	ID          string
	Name        string
	Vendor      string // openai, anthropic, google, xai, deepseek, zhipu, moonshot, qwen, minimax, other
	VendorLabel string
	Overall     float64
	Coding      *float64
	LongAgentic *float64
	Reasoning   *float64
	OutputTokS  *float64
	ColCount    int
}

type liveBenchDataset struct {
	Release   string
	Models    []liveBenchModel
	FetchedAt time.Time
}

type speedRadarItem struct {
	Model      string  `json:"model"`
	OutputTokS float64 `json:"outputTokS"`
	Requests   int     `json:"requests"`
	LowSample  bool    `json:"lowSample"`
	Window     string  `json:"-"`
}

var (
	liveBenchMainJSRe = regexp.MustCompile(`(?:\./|/)static/js/main\.[a-zA-Z0-9_-]+\.js`)
	liveBenchRelArrRe = regexp.MustCompile(`\bYt\s*=\s*\[([^\]]+)\]`)
	liveBenchDateRe   = regexp.MustCompile(`"(\d{8})"`)
)

func (a *AgentRuntime) readRadarCache(key string, allowStale bool) (string, bool, bool) {
	if a == nil {
		return "", false, false
	}
	a.radarCacheMu.Lock()
	defer a.radarCacheMu.Unlock()
	if a.radarCaches == nil {
		return "", false, false
	}
	entry, ok := a.radarCaches[key]
	if !ok || strings.TrimSpace(entry.text) == "" {
		return "", false, false
	}
	age := time.Since(entry.fetchedAt)
	if age <= radarMemoryCacheTTL {
		return entry.text, true, false
	}
	if allowStale && age <= radarStaleFallbackTTL {
		return entry.text, true, true
	}
	return "", false, false
}

func (a *AgentRuntime) writeRadarCache(key, text string) {
	if a == nil || strings.TrimSpace(text) == "" {
		return
	}
	a.radarCacheMu.Lock()
	defer a.radarCacheMu.Unlock()
	if a.radarCaches == nil {
		a.radarCaches = make(map[string]radarCacheEntry)
	}
	a.radarCaches[key] = radarCacheEntry{text: text, fetchedAt: time.Now()}
}

func normalizeRadarSubcommand(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	switch key {
	case "", "all", "总榜", "全平台", "综合":
		return ""
	case "4题", "四题", "智商", "iq", "codexradar", "复测":
		return "four_task"
	case "速度", "速蹬", "speed", "tok", "tps":
		return "speed"
	case "gpt", "openai", "codex":
		return "vendor:openai"
	case "claude", "anthropic", "cc":
		return "vendor:anthropic"
	case "gemini", "google":
		return "vendor:google"
	case "grok", "xai":
		return "vendor:xai"
	case "国产", "cn", "中国", "国内":
		return "vendor:cn"
	case "deepseek", "ds":
		return "vendor:deepseek"
	case "glm", "zhipu", "智谱":
		return "vendor:zhipu"
	case "kimi", "moonshot":
		return "vendor:moonshot"
	case "qwen", "千问", "通义":
		return "vendor:qwen"
	default:
		return "unknown:" + key
	}
}

func isCodexRadarHostedURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	return host == "codexradar.com" || strings.HasSuffix(host, ".codexradar.com")
}

func (a *AgentRuntime) shouldUseMultiPlatformRadar(policy opsPolicy, subcommand string) bool {
	if strings.TrimSpace(subcommand) != "" {
		return true
	}
	if strings.TrimSpace(policy.RadarLiveBenchURL) != "" || strings.TrimSpace(policy.RadarGeminiURL) != "" {
		return true
	}
	return isCodexRadarHostedURL(policy.RadarURL)
}

func (a *AgentRuntime) queryRadarWithArg(ctx context.Context, policy opsPolicy, rawSubcommand string) (toolResult, error) {
	if !policy.Enabled || !policy.RadarEnabled {
		return toolResult{}, errors.New("model radar is disabled")
	}
	mode := normalizeRadarSubcommand(rawSubcommand)
	if strings.HasPrefix(mode, "unknown:") {
		text := "暂不支持这个雷达视角。\n可选：/雷达（全平台总榜）· /雷达 4题 · /雷达 速度 · /雷达 claude · /雷达 gemini · /雷达 gpt · /雷达 grok · /雷达 国产"
		encoded, _ := json.Marshal(map[string]any{"ok": true, "result": text})
		return toolResult{Content: string(encoded)}, nil
	}

	if !a.shouldUseMultiPlatformRadar(policy, rawSubcommand) {
		return a.querySingleSourceRadar(ctx, policy)
	}

	cacheKey := fmt.Sprintf("%s|%s|%s|%s|%s",
		mode,
		strings.TrimSpace(policy.RadarURL),
		strings.TrimSpace(policy.RadarLiveBenchURL),
		strings.TrimSpace(policy.RadarGeminiURL),
		strings.TrimSpace(policy.RadarSpeedURL),
	)
	if cached, ok, _ := a.readRadarCache(cacheKey, false); ok {
		encoded, _ := json.Marshal(map[string]any{"ok": true, "result": cached})
		return toolResult{Content: string(encoded)}, nil
	}

	var (
		text string
		err  error
	)
	switch {
	case mode == "speed":
		text, err = a.querySpeedLeaderboard(ctx, policy)
	case mode == "four_task":
		text, err = a.queryFourTaskCombinedRadar(ctx, policy)
	case strings.HasPrefix(mode, "vendor:"):
		vendor := strings.TrimPrefix(mode, "vendor:")
		text, err = a.queryVendorRadar(ctx, policy, vendor)
	default:
		// Default `/雷达`: LiveBench cross-platform leaderboard + live speed;
		// smoothly falls back to CodexRadar + GeminiRadar 4-task board if LiveBench is down.
		text, err = a.queryCrossPlatformOverviewRadar(ctx, policy)
		if err != nil {
			if fallbackText, fbErr := a.queryFourTaskCombinedRadar(ctx, policy); fbErr == nil {
				text, err = fallbackText, nil
			}
		}
	}

	if err != nil {
		if stale, ok, isStale := a.readRadarCache(cacheKey, true); ok && isStale {
			staleText := stale + "\n（上游数据源临时波动，暂用缓存快照）"
			encoded, _ := json.Marshal(map[string]any{"ok": true, "result": staleText})
			return toolResult{Content: string(encoded)}, nil
		}
		return toolResult{}, err
	}

	a.writeRadarCache(cacheKey, text)
	encoded, _ := json.Marshal(map[string]any{"ok": true, "result": text})
	return toolResult{Content: string(encoded)}, nil
}

func (a *AgentRuntime) fetchRadarSpeedItems(ctx context.Context, policy opsPolicy) (map[string]speedRadarItem, []speedRadarItem) {
	primaryURL := strings.TrimSpace(policy.RadarSpeedURL)
	var fallbackURL string
	if primaryURL == "" {
		if isCodexRadarHostedURL(policy.RadarURL) || strings.TrimSpace(policy.RadarLiveBenchURL) != "" {
			primaryURL = defaultCodexRadarSpeedURL
			fallbackURL = defaultCodexRadarSpeed24hURL
		}
	} else if strings.Contains(primaryURL, "window=5m") {
		fallbackURL = strings.Replace(primaryURL, "window=5m", "window=24h", 1)
	}
	if primaryURL == "" {
		return nil, nil
	}

	fetchOne := func(rawURL, win string) []speedRadarItem {
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return nil
		}
		reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsed.String(), nil)
		if err != nil {
			return nil
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "ErDai-Agent-Radar/"+erdaiRuntimeVersion)
		resp, err := a.client.Do(req)
		if err != nil {
			return nil
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			return nil
		}
		var payload struct {
			Items []speedRadarItem `json:"items"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&payload); err != nil {
			return nil
		}
		out := make([]speedRadarItem, 0, len(payload.Items))
		for _, item := range payload.Items {
			key := strings.ToLower(strings.TrimSpace(item.Model))
			if key == "" || key == "local" || key == "unknown" || item.OutputTokS <= 0 || item.LowSample {
				continue
			}
			item.Model = key
			item.Window = win
			out = append(out, item)
		}
		return out
	}

	var (
		items5m  []speedRadarItem
		items24h []speedRadarItem
		wg       sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		win := "5m"
		if strings.Contains(primaryURL, "window=24h") {
			win = "24h"
		}
		items5m = fetchOne(primaryURL, win)
	}()
	if fallbackURL != "" && fallbackURL != primaryURL {
		wg.Add(1)
		go func() {
			defer wg.Done()
			items24h = fetchOne(fallbackURL, "24h")
		}()
	}
	wg.Wait()

	merged := make(map[string]speedRadarItem, len(items5m)+len(items24h))
	for _, it := range items24h {
		merged[it.Model] = it
	}
	for _, it := range items5m {
		merged[it.Model] = it
	}
	if len(merged) == 0 {
		return nil, nil
	}
	list := make([]speedRadarItem, 0, len(merged))
	for _, it := range merged {
		list = append(list, it)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].OutputTokS == list[j].OutputTokS {
			return list[i].Requests > list[j].Requests
		}
		return list[i].OutputTokS > list[j].OutputTokS
	})
	return merged, list
}

func lookupModelSpeed(speeds map[string]speedRadarItem, modelID string) *float64 {
	if len(speeds) == 0 {
		return nil
	}
	key := strings.ToLower(strings.TrimSpace(modelID))
	if it, ok := speeds[key]; ok && it.OutputTokS > 0 {
		v := it.OutputTokS
		return &v
	}
	if hyphenKey := strings.ReplaceAll(key, ".", "-"); hyphenKey != key {
		if it, ok := speeds[hyphenKey]; ok && it.OutputTokS > 0 {
			v := it.OutputTokS
			return &v
		}
	}
	// Match versioned LiveBench slugs like deepseek-v4.1-flash-1017 -> deepseek-flash
	switch {
	case strings.HasPrefix(key, "deepseek-") && strings.Contains(key, "flash"):
		if it, ok := speeds["deepseek-flash"]; ok && it.OutputTokS > 0 {
			v := it.OutputTokS
			return &v
		}
	case strings.HasPrefix(key, "kimi-k3"):
		if it, ok := speeds["kimi-k3"]; ok && it.OutputTokS > 0 {
			v := it.OutputTokS
			return &v
		}
	}
	return nil
}

func (a *AgentRuntime) resolveLiveBenchRelease(ctx context.Context, baseURL string) string {
	if a != nil {
		a.radarCacheMu.Lock()
		cached := a.liveBenchRel
		a.radarCacheMu.Unlock()
		if cached.release != "" && time.Since(cached.fetchedAt) <= liveBenchReleaseCacheTTL {
			return cached.release
		}
	}
	discover := func() string {
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/", nil)
		if err != nil {
			return ""
		}
		req.Header.Set("User-Agent", "ErDai-Agent-Radar/"+erdaiRuntimeVersion)
		resp, err := a.client.Do(req)
		if err != nil {
			return ""
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return ""
		}
		htmlBytes, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
		if err != nil {
			return ""
		}
		jsMatch := liveBenchMainJSRe.FindString(string(htmlBytes))
		if jsMatch == "" {
			return ""
		}
		jsURL := strings.TrimRight(baseURL, "/") + "/" + strings.TrimPrefix(strings.TrimPrefix(jsMatch, "./"), "/")
		jsReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, jsURL, nil)
		if err != nil {
			return ""
		}
		jsReq.Header.Set("User-Agent", "ErDai-Agent-Radar/"+erdaiRuntimeVersion)
		jsResp, err := a.client.Do(jsReq)
		if err != nil {
			return ""
		}
		defer jsResp.Body.Close()
		if jsResp.StatusCode < 200 || jsResp.StatusCode >= 300 {
			return ""
		}
		jsBytes, err := io.ReadAll(io.LimitReader(jsResp.Body, 2*1024*1024))
		if err != nil {
			return ""
		}
		arrMatch := liveBenchRelArrRe.FindStringSubmatch(string(jsBytes))
		if len(arrMatch) < 2 {
			return ""
		}
		dates := liveBenchDateRe.FindAllStringSubmatch(arrMatch[1], -1)
		if len(dates) == 0 {
			return ""
		}
		return dates[len(dates)-1][1]
	}

	rel := discover()
	if rel == "" {
		rel = defaultLiveBenchFallbackRel
	}
	if a != nil {
		a.radarCacheMu.Lock()
		a.liveBenchRel = liveBenchReleaseCache{release: rel, fetchedAt: time.Now()}
		a.radarCacheMu.Unlock()
	}
	return rel
}

func (a *AgentRuntime) fetchLiveBenchDataset(ctx context.Context, policy opsPolicy) (liveBenchDataset, error) {
	base := strings.TrimRight(strings.TrimSpace(policy.RadarLiveBenchURL), "/")
	var tableURL, catsURL, release string
	if base == "" {
		base = defaultLiveBenchBaseURL
		release = a.resolveLiveBenchRelease(ctx, base)
		tableURL = fmt.Sprintf("%s/data/%s/table.csv", base, release)
		catsURL = fmt.Sprintf("%s/data/%s/categories.json", base, release)
	} else if strings.HasSuffix(strings.ToLower(base), "/table.csv") {
		tableURL = base
		catsURL = strings.TrimSuffix(base, "table.csv") + "categories.json"
		parts := strings.Split(strings.TrimSuffix(base, "/table.csv"), "/")
		if len(parts) > 0 {
			release = parts[len(parts)-1]
		}
	} else {
		release = a.resolveLiveBenchRelease(ctx, base)
		tableURL = fmt.Sprintf("%s/data/%s/table.csv", base, release)
		catsURL = fmt.Sprintf("%s/data/%s/categories.json", base, release)
	}

	timeout := policy.RequestTimeoutSeconds
	if timeout < 3 || timeout > 30 {
		timeout = 10
	}
	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	fetchText := func(rawURL string) ([]byte, error) {
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return nil, errors.New("livebench URL is invalid")
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsed.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "ErDai-Agent-Radar/"+erdaiRuntimeVersion)
		resp, err := a.client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			return nil, fmt.Errorf("livebench returned HTTP %d", resp.StatusCode)
		}
		return io.ReadAll(io.LimitReader(resp.Body, maxToolBody))
	}

	var (
		tableBytes []byte
		catsBytes  []byte
		tableErr   error
		wg         sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		tableBytes, tableErr = fetchText(tableURL)
	}()
	go func() {
		defer wg.Done()
		catsBytes, _ = fetchText(catsURL)
	}()
	wg.Wait()

	if tableErr != nil {
		return liveBenchDataset{}, tableErr
	}
	colWeights := parseLiveBenchWeights(catsBytes)
	models, err := parseLiveBenchTableCSV(tableBytes, colWeights)
	if err != nil {
		return liveBenchDataset{}, err
	}
	if len(models) == 0 {
		return liveBenchDataset{}, errors.New("livebench returned no eligible models")
	}
	return liveBenchDataset{
		Release:   release,
		Models:    models,
		FetchedAt: time.Now(),
	}, nil
}

func parseLiveBenchWeights(raw []byte) map[string]float64 {
	weights := map[string]float64{
		"long_agentic": 2.0,
		"coding":       1.5,
		"design":       1.5,
	}
	if len(raw) == 0 {
		return weights
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return weights
	}
	overallWeights := make(map[string]float64)
	if rawW, ok := doc["_overall_weights"]; ok {
		_ = json.Unmarshal(rawW, &overallWeights)
	}
	parsed := make(map[string]float64)
	for name, rawCols := range doc {
		if strings.HasPrefix(name, "_") {
			continue
		}
		var cols []string
		if err := json.Unmarshal(rawCols, &cols); err != nil || len(cols) == 0 {
			continue
		}
		w := overallWeights[name]
		if w <= 0 {
			w = 1.0
		}
		perCol := w / float64(len(cols))
		for _, col := range cols {
			parsed[strings.ToLower(strings.TrimSpace(col))] = perCol
		}
	}
	if len(parsed) > 0 {
		return parsed
	}
	return weights
}

func parseLiveBenchTableCSV(raw []byte, colWeights map[string]float64) ([]liveBenchModel, error) {
	reader := csv.NewReader(strings.NewReader(string(raw)))
	records, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(records) < 2 {
		return nil, errors.New("livebench table is empty")
	}
	headers := make([]string, len(records[0]))
	for i, h := range records[0] {
		headers[i] = strings.ToLower(strings.TrimSpace(h))
	}
	models := make([]liveBenchModel, 0, len(records)-1)
	for _, row := range records[1:] {
		if len(row) == 0 {
			continue
		}
		id := strings.TrimSpace(row[0])
		if id == "" {
			continue
		}
		var num, den float64
		var colCount int
		var coding, agentic, reasoning *float64
		for i := 1; i < len(headers) && i < len(row); i++ {
			cell := strings.TrimSpace(row[i])
			if cell == "" {
				continue
			}
			val, parseErr := strconv.ParseFloat(cell, 64)
			if parseErr != nil || math.IsNaN(val) || math.IsInf(val, 0) {
				continue
			}
			col := headers[i]
			w := colWeights[col]
			if w <= 0 {
				w = 1.0
			}
			num += val * w
			den += w
			colCount++
			valCopy := val
			switch col {
			case "coding":
				coding = &valCopy
			case "long_agentic":
				agentic = &valCopy
			case "reasoning":
				reasoning = &valCopy
			}
		}
		if den <= 0 || colCount < 3 {
			continue
		}
		vendor, vendorLabel := classifyRadarVendor(id)
		models = append(models, liveBenchModel{
			ID:          id,
			Name:        prettyCrossPlatformModelName(id),
			Vendor:      vendor,
			VendorLabel: vendorLabel,
			Overall:     num / den,
			Coding:      coding,
			LongAgentic: agentic,
			Reasoning:   reasoning,
			ColCount:    colCount,
		})
	}
	sort.SliceStable(models, func(i, j int) bool {
		if math.Abs(models[i].Overall-models[j].Overall) > 1e-9 {
			return models[i].Overall > models[j].Overall
		}
		return models[i].Name < models[j].Name
	})
	return models, nil
}

func classifyRadarVendor(modelID string) (string, string) {
	lower := strings.ToLower(strings.TrimSpace(modelID))
	switch {
	case strings.HasPrefix(lower, "gpt-") || strings.HasPrefix(lower, "o1") || strings.HasPrefix(lower, "o3") || strings.HasPrefix(lower, "o4") || strings.Contains(lower, "codex"):
		return "openai", "OpenAI"
	case strings.HasPrefix(lower, "claude"):
		return "anthropic", "Claude"
	case strings.HasPrefix(lower, "gemini"):
		return "google", "Gemini"
	case strings.HasPrefix(lower, "grok"):
		return "xai", "Grok"
	case strings.HasPrefix(lower, "deepseek"):
		return "deepseek", "DeepSeek"
	case strings.HasPrefix(lower, "glm"):
		return "zhipu", "GLM"
	case strings.HasPrefix(lower, "kimi"):
		return "moonshot", "Kimi"
	case strings.HasPrefix(lower, "qwen"):
		return "qwen", "Qwen"
	case strings.HasPrefix(lower, "minimax"):
		return "minimax", "MiniMax"
	case strings.HasPrefix(lower, "step-") || strings.HasPrefix(lower, "mimo"):
		return "cn_other", "国产"
	default:
		return "other", "其他"
	}
}

func isChineseVendor(vendor string) bool {
	switch vendor {
	case "deepseek", "zhipu", "moonshot", "qwen", "minimax", "cn_other":
		return true
	default:
		return false
	}
}

func prettyCrossPlatformModelName(id string) string {
	lower := strings.ToLower(strings.TrimSpace(id))
	if known := radarFamilyName(lower); known != strings.TrimSpace(lower) && known != "" {
		return known
	}
	// Strip trailing snapshot dates such as -1017 or -20261017
	cleaned := lower
	if parts := strings.Split(cleaned, "-"); len(parts) > 2 {
		last := parts[len(parts)-1]
		if (len(last) == 4 || len(last) == 8) && isAllDigits(last) {
			cleaned = strings.Join(parts[:len(parts)-1], "-")
		}
	}
	switch {
	case strings.HasPrefix(cleaned, "gpt-"):
		return "GPT-" + titleHyphenTokens(strings.TrimPrefix(cleaned, "gpt-"))
	case strings.HasPrefix(cleaned, "claude-"):
		return "Claude " + formatClaudeRest(strings.TrimPrefix(cleaned, "claude-"))
	case strings.HasPrefix(cleaned, "gemini-"):
		return "Gemini " + titleHyphenTokens(strings.TrimPrefix(cleaned, "gemini-"))
	case strings.HasPrefix(cleaned, "grok-"):
		return "Grok " + titleHyphenTokens(strings.TrimPrefix(cleaned, "grok-"))
	case strings.HasPrefix(cleaned, "deepseek-"):
		return "DeepSeek " + titleHyphenTokens(strings.TrimPrefix(cleaned, "deepseek-"))
	case strings.HasPrefix(cleaned, "glm-"):
		return "GLM-" + titleHyphenTokens(strings.TrimPrefix(cleaned, "glm-"))
	case strings.HasPrefix(cleaned, "kimi-"):
		return "Kimi " + titleHyphenTokens(strings.TrimPrefix(cleaned, "kimi-"))
	case strings.HasPrefix(cleaned, "qwen"):
		return "Qwen" + titleHyphenTokens(strings.TrimPrefix(cleaned, "qwen"))
	case strings.HasPrefix(cleaned, "minimax-"):
		return "MiniMax " + titleHyphenTokens(strings.TrimPrefix(cleaned, "minimax-"))
	default:
		return titleHyphenTokens(cleaned)
	}
}

func formatClaudeRest(rest string) string {
	parts := strings.Split(rest, "-")
	out := make([]string, 0, len(parts))
	for i := 0; i < len(parts); i++ {
		if i+1 < len(parts) && isAllDigits(parts[i]) && isAllDigits(parts[i+1]) {
			out = append(out, parts[i]+"."+parts[i+1])
			i++
			continue
		}
		out = append(out, titleWord(parts[i]))
	}
	return strings.Join(out, " ")
}

func titleHyphenTokens(value string) string {
	parts := strings.Split(value, "-")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		out = append(out, titleWord(p))
	}
	return strings.Join(out, " ")
}

func titleWord(p string) string {
	if p == "" {
		return ""
	}
	lower := strings.ToLower(p)
	if lower == "pro" || lower == "max" || lower == "flash" || lower == "lite" || lower == "ultra" || lower == "mini" {
		return strings.ToUpper(lower[:1]) + lower[1:]
	}
	if strings.HasPrefix(lower, "v") && len(lower) > 1 && lower[1] >= '0' && lower[1] <= '9' {
		return "V" + lower[1:]
	}
	if strings.HasPrefix(lower, "k") && len(lower) > 1 && lower[1] >= '0' && lower[1] <= '9' {
		return "K" + lower[1:]
	}
	if strings.HasPrefix(lower, "m") && len(lower) > 1 && lower[1] >= '0' && lower[1] <= '9' {
		return "M" + lower[1:]
	}
	if lower[0] >= 'a' && lower[0] <= 'z' {
		return strings.ToUpper(lower[:1]) + lower[1:]
	}
	return p
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func formatLiveBenchReleaseDate(rel string) string {
	if len(rel) == 8 && isAllDigits(rel) {
		return rel[0:4] + "-" + rel[4:6] + "-" + rel[6:8]
	}
	return rel
}

func stationChannelHintForVendor(vendor string) string {
	switch vendor {
	case "openai":
		return "ChatGPT 稳定 / 不降智"
	case "anthropic":
		return "CC MAX / Claude Cursor"
	case "google":
		return "Gemini / Gemini Ultra"
	case "xai":
		return "GROK heavy"
	case "deepseek":
		return "DeepSeek"
	case "zhipu":
		return "GLM"
	case "moonshot":
		return "Kimi"
	default:
		return ""
	}
}

func (a *AgentRuntime) queryCrossPlatformOverviewRadar(ctx context.Context, policy opsPolicy) (string, error) {
	var (
		ds       liveBenchDataset
		dsErr    error
		speedMap map[string]speedRadarItem
		wg       sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		ds, dsErr = a.fetchLiveBenchDataset(ctx, policy)
	}()
	go func() {
		defer wg.Done()
		speedMap, _ = a.fetchRadarSpeedItems(ctx, policy)
	}()
	wg.Wait()
	if dsErr != nil {
		return "", dsErr
	}

	hasSpeed := false
	for i := range ds.Models {
		if tokS := lookupModelSpeed(speedMap, ds.Models[i].ID); tokS != nil {
			ds.Models[i].OutputTokS = tokS
			hasSpeed = true
		}
	}

	// Build concise cross-platform top 8 (at most 3 models per vendor so one family doesn't monopolize).
	selected := make([]liveBenchModel, 0, 12)
	selectedIDs := make(map[string]bool)
	vendorCount := make(map[string]int)
	for _, m := range ds.Models {
		if len(selected) >= 8 {
			break
		}
		if m.Vendor == "other" {
			continue
		}
		if vendorCount[m.Vendor] >= 2 {
			continue
		}
		selected = append(selected, m)
		selectedIDs[m.ID] = true
		vendorCount[m.Vendor]++
	}

	// Ensure key station vendors not in Top 8 still show their flagship underneath.
	extraVendors := []string{"xai", "deepseek", "zhipu", "moonshot", "qwen"}
	extras := make([]liveBenchModel, 0, len(extraVendors))
	for _, v := range extraVendors {
		if vendorCount[v] > 0 {
			continue
		}
		for _, m := range ds.Models {
			if m.Vendor == v && !selectedIDs[m.ID] {
				extras = append(extras, m)
				selectedIDs[m.ID] = true
				break
			}
		}
	}

	formatLine := func(prefix string, m liveBenchModel) string {
		parts := []string{fmt.Sprintf("综合 %s", formatScore(m.Overall))}
		if m.Coding != nil {
			parts = append(parts, "编码 "+formatScore(*m.Coding))
		}
		if m.LongAgentic != nil {
			parts = append(parts, "Agent "+formatScore(*m.LongAgentic))
		}
		if m.OutputTokS != nil && *m.OutputTokS > 0 {
			parts = append(parts, strconv.FormatFloat(*m.OutputTokS, 'f', 0, 64)+" tok/s")
		}
		return fmt.Sprintf("%s %s  %s", prefix, m.Name, strings.Join(parts, " · "))
	}

	medals := []string{"🥇", "🥈", "🥉"}
	lines := []string{"📡 全平台模型雷达 · 综合天梯", "━━━━━━━━━━━━"}
	for idx, m := range selected {
		prefix := "·"
		if idx < len(medals) {
			prefix = medals[idx]
		}
		lines = append(lines, formatLine(prefix, m))
	}
	if len(extras) > 0 {
		lines = append(lines, "━━━━━━━━━━━━", "🏢 其他厂牌主力")
		for _, m := range extras {
			lines = append(lines, formatLine("·", m))
		}
	}

	// Direct conclusions
	var bestCoding, bestAgent, bestCN, fastest *liveBenchModel
	for i := range ds.Models {
		m := &ds.Models[i]
		if m.Vendor == "other" {
			continue
		}
		if m.Coding != nil && (bestCoding == nil || *m.Coding > *bestCoding.Coding) {
			bestCoding = m
		}
		if m.LongAgentic != nil && (bestAgent == nil || *m.LongAgentic > *bestAgent.LongAgentic) {
			bestAgent = m
		}
		if isChineseVendor(m.Vendor) && (bestCN == nil || m.Overall > bestCN.Overall) {
			bestCN = m
		}
		if m.OutputTokS != nil && m.Overall >= 70 && (fastest == nil || *m.OutputTokS > *fastest.OutputTokS) {
			fastest = m
		}
	}
	lines = append(lines, "━━━━━━━━━━━━", "🎯 直接结论")
	if len(selected) > 0 {
		hint := stationChannelHintForVendor(selected[0].Vendor)
		if hint != "" {
			lines = append(lines, fmt.Sprintf("· 综合最强：%s（%s分 · 站内选 %s）", selected[0].Name, formatScore(selected[0].Overall), hint))
		} else {
			lines = append(lines, fmt.Sprintf("· 综合最强：%s（%s分）", selected[0].Name, formatScore(selected[0].Overall)))
		}
	}
	if bestCoding != nil {
		lines = append(lines, fmt.Sprintf("· 编码最强：%s（编码 %s）", bestCoding.Name, formatScore(*bestCoding.Coding)))
	}
	if bestAgent != nil && (len(selected) == 0 || bestAgent.ID != selected[0].ID) {
		lines = append(lines, fmt.Sprintf("· 长程Agent：%s（Agent %s）", bestAgent.Name, formatScore(*bestAgent.LongAgentic)))
	}
	if fastest != nil {
		lines = append(lines, fmt.Sprintf("· 极速主力：%s（%.0f tok/s · 综合 %s）", fastest.Name, *fastest.OutputTokS, formatScore(fastest.Overall)))
	}
	if bestCN != nil {
		lines = append(lines, fmt.Sprintf("· 国产领先：%s（综合 %s）", bestCN.Name, formatScore(bestCN.Overall)))
	}

	footer := fmt.Sprintf("📊 LiveBench %s · %d模型", formatLiveBenchReleaseDate(ds.Release), len(ds.Models))
	source := "数据来源：LiveBench livebench.ai"
	if hasSpeed {
		source += " + 速蹬实时速度"
	}
	lines = append(lines,
		"━━━━━━━━━━━━",
		footer,
		source,
		"💡 视角：/雷达 4题 · /雷达 速度 · /雷达 claude · /雷达 gemini · /雷达 gpt · /雷达 国产",
	)
	return strings.Join(lines, "\n"), nil
}

func (a *AgentRuntime) queryVendorRadar(ctx context.Context, policy opsPolicy, vendor string) (string, error) {
	var (
		ds       liveBenchDataset
		dsErr    error
		speedMap map[string]speedRadarItem
		wg       sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		ds, dsErr = a.fetchLiveBenchDataset(ctx, policy)
	}()
	go func() {
		defer wg.Done()
		speedMap, _ = a.fetchRadarSpeedItems(ctx, policy)
	}()
	wg.Wait()
	if dsErr != nil {
		return "", dsErr
	}

	titleMap := map[string]string{
		"openai":    "OpenAI / GPT",
		"anthropic": "Anthropic / Claude",
		"google":    "Google / Gemini",
		"xai":       "xAI / Grok",
		"deepseek":  "DeepSeek",
		"zhipu":     "智谱 GLM",
		"moonshot":  "月之暗面 Kimi",
		"qwen":      "阿里 Qwen",
		"cn":        "国产主力模型",
	}
	title := titleMap[vendor]
	if title == "" {
		title = strings.ToUpper(vendor)
	}

	matched := make([]liveBenchModel, 0)
	for _, m := range ds.Models {
		if vendor == "cn" {
			if !isChineseVendor(m.Vendor) {
				continue
			}
		} else if m.Vendor != vendor {
			continue
		}
		if tokS := lookupModelSpeed(speedMap, m.ID); tokS != nil {
			m.OutputTokS = tokS
		}
		matched = append(matched, m)
	}
	if len(matched) == 0 {
		return "", fmt.Errorf("no eligible samples for vendor %s", vendor)
	}
	if len(matched) > 10 {
		matched = matched[:10]
	}

	medals := []string{"🥇", "🥈", "🥉"}
	lines := []string{fmt.Sprintf("📡 模型雷达 · %s", title), "━━━━━━━━━━━━"}
	for idx, m := range matched {
		prefix := "·"
		if idx < len(medals) {
			prefix = medals[idx]
		}
		parts := []string{"综合 " + formatScore(m.Overall)}
		if m.Coding != nil {
			parts = append(parts, "编码 "+formatScore(*m.Coding))
		}
		if m.LongAgentic != nil {
			parts = append(parts, "Agent "+formatScore(*m.LongAgentic))
		}
		if m.Reasoning != nil {
			parts = append(parts, "推理 "+formatScore(*m.Reasoning))
		}
		if m.OutputTokS != nil && *m.OutputTokS > 0 {
			parts = append(parts, strconv.FormatFloat(*m.OutputTokS, 'f', 0, 64)+" tok/s")
		}
		lines = append(lines, fmt.Sprintf("%s %s  %s", prefix, m.Name, strings.Join(parts, " · ")))
	}

	if hint := stationChannelHintForVendor(vendor); hint != "" {
		lines = append(lines, "━━━━━━━━━━━━", "🔌 站内对应分组："+hint)
	} else if vendor == "cn" {
		lines = append(lines, "━━━━━━━━━━━━", "🔌 站内对应分组：DeepSeek / Kimi / GLM")
	}
	lines = append(lines,
		fmt.Sprintf("📊 LiveBench %s · 数据来源：livebench.ai", formatLiveBenchReleaseDate(ds.Release)),
		"💡 /雷达 看总榜 · /雷达 4题 看四题复测 · /雷达 速度 看吞吐天梯",
	)
	return strings.Join(lines, "\n"), nil
}

func (a *AgentRuntime) querySpeedLeaderboard(ctx context.Context, policy opsPolicy) (string, error) {
	_, list := a.fetchRadarSpeedItems(ctx, policy)
	if len(list) == 0 {
		return "", errors.New("speed radar has no eligible samples")
	}
	if len(list) > 12 {
		list = list[:12]
	}
	medals := []string{"🥇", "🥈", "🥉"}
	lines := []string{"⚡ 全平台模型雷达 · 实时吐字速度", "━━━━━━━━━━━━"}
	for idx, it := range list {
		prefix := "·"
		if idx < len(medals) {
			prefix = medals[idx]
		}
		_, vendorLabel := classifyRadarVendor(it.Model)
		winTag := it.Window
		if winTag == "" {
			winTag = "5m"
		}
		lines = append(lines, fmt.Sprintf("%s %s（%s） %.0f tok/s · %d次/%s",
			prefix, prettyCrossPlatformModelName(it.Model), vendorLabel, it.OutputTokS, it.Requests, winTag))
	}
	lines = append(lines,
		"━━━━━━━━━━━━",
		"📊 实时吞吐统计（优先近5分钟，低样本项自动补24h）",
		"数据来源：速蹬雷达 deng.codexradar.com",
		"💡 /雷达 看综合总榜 · /雷达 4题 看四题复测",
	)
	return strings.Join(lines, "\n"), nil
}

type geminiRadarPayload struct {
	Round struct {
		ID          string    `json:"id"`
		PublishedAt time.Time `json:"published_at"`
		VerifiedAt  time.Time `json:"verified_at"`
		ScoreMax    float64   `json:"score_max"`
	} `json:"round"`
	Models []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Variants []struct {
			Effort string   `json:"effort"`
			Score  *float64 `json:"score"`
		} `json:"variants"`
	} `json:"models"`
}

func (a *AgentRuntime) fetchGeminiFourTaskModels(ctx context.Context, policy opsPolicy) ([]radarModel, time.Time) {
	rawURL := strings.TrimSpace(policy.RadarGeminiURL)
	if rawURL == "" && isCodexRadarHostedURL(policy.RadarURL) {
		rawURL = defaultGeminiRadarURL
	}
	if rawURL == "" {
		return nil, time.Time{}
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, time.Time{}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, time.Time{}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ErDai-Agent-Radar/"+erdaiRuntimeVersion)
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, time.Time{}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, time.Time{}
	}
	var payload geminiRadarPayload
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&payload); err != nil {
		return nil, time.Time{}
	}
	effortRank := map[string]int{"low": 1, "medium": 2, "high": 3, "xhigh": 4, "max": 5, "ultra": 6}
	out := make([]radarModel, 0, len(payload.Models))
	for _, m := range payload.Models {
		bestEffort := ""
		var bestScore *float64
		for _, v := range m.Variants {
			if v.Score == nil {
				continue
			}
			if bestScore == nil || *v.Score > *bestScore+1e-9 ||
				(math.Abs(*v.Score-*bestScore) <= 1e-9 && effortRank[strings.ToLower(v.Effort)] < effortRank[strings.ToLower(bestEffort)]) {
				sc := *v.Score
				bestScore = &sc
				bestEffort = strings.TrimSpace(v.Effort)
			}
		}
		if bestScore == nil {
			continue
		}
		family := strings.TrimSpace(m.Name)
		if family == "" {
			family = prettyCrossPlatformModelName(m.ID)
		}
		out = append(out, radarModel{
			Model:    strings.TrimSpace(m.ID),
			Effort:   bestEffort,
			Group:    family,
			Label:    strings.TrimSpace(family + " " + bestEffort),
			Average:  bestScore,
			IQ:       bestScore,
			Total:    4,
			Count:    4,
			FourTask: true,
		})
	}
	updated := payload.Round.PublishedAt
	if updated.IsZero() {
		updated = payload.Round.VerifiedAt
	}
	return out, updated
}

func (a *AgentRuntime) queryFourTaskCombinedRadar(ctx context.Context, policy opsPolicy) (string, error) {
	radarURL, err := url.Parse(policy.RadarURL)
	if err != nil || radarURL.Scheme != "https" || radarURL.Host == "" {
		return "", errors.New("model radar URL is invalid")
	}
	timeout := policy.RequestTimeoutSeconds
	if timeout < 1 || timeout > 30 {
		timeout = 10
	}

	var (
		codexPayload radarPayload
		codexErr     error
		geminiModels []radarModel
		geminiAt     time.Time
		speedMap     map[string]speedRadarItem
		wg           sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		defer cancel()
		req, reqErr := http.NewRequestWithContext(reqCtx, http.MethodGet, radarURL.String(), nil)
		if reqErr != nil {
			codexErr = reqErr
			return
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "ErDai-Agent-Radar/"+erdaiRuntimeVersion)
		resp, doErr := a.client.Do(req)
		if doErr != nil {
			codexErr = doErr
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			codexErr = fmt.Errorf("model radar returned HTTP %d", resp.StatusCode)
			return
		}
		codexErr = json.NewDecoder(io.LimitReader(resp.Body, maxToolBody)).Decode(&codexPayload)
	}()
	go func() {
		defer wg.Done()
		geminiModels, geminiAt = a.fetchGeminiFourTaskModels(ctx, policy)
	}()
	go func() {
		defer wg.Done()
		speedMap, _ = a.fetchRadarSpeedItems(ctx, policy)
	}()
	wg.Wait()

	if codexErr != nil && len(geminiModels) == 0 {
		return "", codexErr
	}

	speeds := make(map[string]float64, len(speedMap))
	for k, it := range speedMap {
		speeds[k] = it.OutputTokS
	}
	codexPayload.SpeedByModel = speeds

	// Collect CodexRadar best models + GeminiRadar best models on the exact same 150-point 4-task benchmark.
	combinedBest := make([]radarModel, 0, 12)
	allEligible := make([]radarModel, 0, 64)
	if codexErr == nil {
		codexEligible := eligibleRadarModels(codexPayload, policy)
		allEligible = append(allEligible, codexEligible...)
		bestMap := bestRadarModels(codexPayload, policy)
		for _, m := range bestMap {
			combinedBest = append(combinedBest, m)
		}
	}
	for _, gm := range geminiModels {
		if tokS := lookupModelSpeed(speedMap, gm.Model); tokS != nil {
			gm.OutputTokS = tokS
		}
		combinedBest = append(combinedBest, gm)
		allEligible = append(allEligible, gm)
	}
	if len(combinedBest) == 0 {
		return "", errors.New("model radar has no eligible samples")
	}
	sort.SliceStable(combinedBest, func(i, j int) bool {
		if radarModelBetter(combinedBest[i], combinedBest[j]) {
			return true
		}
		if radarModelBetter(combinedBest[j], combinedBest[i]) {
			return false
		}
		// Tie-breaker when one model lacks cost (e.g. GeminiRadar) and both score 150: faster speed wins.
		if combinedBest[i].OutputTokS != nil && combinedBest[j].OutputTokS != nil && *combinedBest[i].OutputTokS != *combinedBest[j].OutputTokS {
			return *combinedBest[i].OutputTokS > *combinedBest[j].OutputTokS
		}
		return combinedBest[i].Label < combinedBest[j].Label
	})

	medals := []string{"🥇", "🥈", "🥉"}
	title := "📡 四题复测雷达 · OpenAI + Gemini 同口径 IQ"
	if len(geminiModels) == 0 {
		title = "📡 Codex 雷达 · 智力效率"
	}
	lines := []string{title, "━━━━━━━━━━━━"}
	hasSpeed := false
	for index, model := range combinedBest {
		medal := "·"
		if index < len(medals) {
			medal = medals[index]
		}
		line := fmt.Sprintf("%s %s  IQ %s", medal, model.Label, formatScore(*model.Average))
		details := make([]string, 0, 3)
		if model.AveragePriceUSD != nil {
			details = append(details, "$"+strconv.FormatFloat(*model.AveragePriceUSD, 'f', 2, 64))
		}
		if model.AverageMinutes != nil {
			details = append(details, formatScore(*model.AverageMinutes)+"分钟")
		}
		if model.OutputTokS != nil && *model.OutputTokS > 0 {
			hasSpeed = true
			details = append(details, strconv.FormatFloat(*model.OutputTokS, 'f', 0, 64)+" tok/s")
		}
		if len(details) > 0 {
			line += " · " + strings.Join(details, " · ")
		}
		lines = append(lines, line)
	}
	if recs := radarMetricRecommendations(allEligible); len(recs) > 0 {
		lines = append(lines, "━━━━━━━━━━━━", "🎯 直接结论")
		lines = append(lines, recs...)
	}
	updated := codexPayload.ScoreSnapshotAt
	if updated.IsZero() {
		updated = codexPayload.VerifiedAt
	}
	if geminiAt.After(updated) {
		updated = geminiAt
	}
	if updated.IsZero() {
		updated = time.Now()
	}
	source := "数据来源：CodexRadar " + radarURL.Host
	if len(geminiModels) > 0 {
		source += " + GeminiRadar geminiradar.com"
	}
	if hasSpeed {
		source += "（含实时速度）"
	}
	lines = append(lines,
		"━━━━━━━━━━━━",
		fmt.Sprintf("📊 同套4题复测（满分150）· %s", chinaTime(updated)),
		source,
		"💡 /雷达 看全平台总榜 · /雷达 速度 看吐字天梯",
	)
	return strings.Join(lines, "\n"), nil
}

func opsGroupVendorRank(name string) int {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(lower, "chatgpt") || strings.Contains(lower, "codex") || strings.Contains(lower, "openai"):
		return 10
	case strings.Contains(lower, "claude") || strings.Contains(lower, "cc max") || strings.Contains(lower, "kiro"):
		return 20
	case strings.Contains(lower, "gemini"):
		return 30
	case strings.Contains(lower, "grok") && !strings.Contains(lower, "生图") && !strings.Contains(lower, "视频"):
		return 40
	case strings.Contains(lower, "deepseek") || strings.Contains(lower, "kimi") || strings.Contains(lower, "glm") || strings.Contains(lower, "qwen"):
		return 50
	case strings.Contains(lower, "生图") || strings.Contains(lower, "image") || strings.Contains(lower, "视频"):
		return 60
	default:
		return 70
	}
}
