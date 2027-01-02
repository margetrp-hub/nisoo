package main

import (
	"net"
	"net/url"
	"strings"
)

var providerActionSuffixes = []string{
	"/chat/completions",
	"/images/generations",
	"/images/edits",
	"/videos/generations",
	"/videos",
	"/audio/speech",
	"/audio/transcriptions",
	"/embeddings",
	"/responses",
	"/rerank",
}

func isLoopbackOrBareHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return true
	}
	if idx := strings.LastIndex(h, ":"); idx > 0 && !strings.Contains(h, "]") {
		h = h[:idx]
	}
	h = strings.Trim(h, "[]")
	if h == "localhost" || h == "127.0.0.1" || h == "::1" || h == "0.0.0.0" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	// 测试桩或内网主机通常无域名点号，保留其自定义显式路径规则
	return !strings.Contains(h, ".")
}

func stripTrailingActionPath(p string) string {
	cleaned := strings.TrimRight(strings.TrimSpace(p), "/")
	if cleaned == "" {
		return ""
	}
	lower := strings.ToLower(cleaned)
	for {
		trimmed := false
		for _, suffix := range providerActionSuffixes {
			if strings.HasSuffix(lower, suffix) {
				cleaned = cleaned[:len(cleaned)-len(suffix)]
				cleaned = strings.TrimRight(cleaned, "/")
				lower = strings.ToLower(cleaned)
				trimmed = true
				break
			}
		}
		if !trimmed {
			break
		}
	}
	if strings.HasSuffix(lower, "/v1/models") {
		cleaned = cleaned[:len(cleaned)-len("/models")]
	} else if strings.HasSuffix(lower, "/v1beta/models") {
		cleaned = cleaned[:len(cleaned)-len("/models")]
	}
	return strings.TrimRight(cleaned, "/")
}

// normalizeProviderAPIBase 对上游 APIBase 做安全归一化：
// 1. 去除误粘贴的具体操作端点后缀（例如 /chat/completions、/images/generations 等）；
// 2. 当用户填入公网裸域名（空路径且非 loopback/内网测试主机）时，按协议自动补齐 /v1 或 /v1beta；
// 3. 保留反代子路径（如 /primary、/gpt、/grok）与本地测试桩前缀，绝不破坏既有路由契约。
func normalizeProviderAPIBase(protocol, rawBase string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rawBase), "/")
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return stripTrailingActionPath(trimmed)
	}
	u.Path = stripTrailingActionPath(u.Path)
	u.RawPath = ""
	if u.Path == "" && !isLoopbackOrBareHost(u.Hostname()) {
		switch strings.ToLower(strings.TrimSpace(protocol)) {
		case "google_gemini":
			u.Path = "/v1beta"
		case "cohere_rerank", providerProtocolComfyUI:
			// Cohere / ComfyUI 接口直挂根路径，不做强行 /v1 假定
		default:
			u.Path = "/v1"
		}
	}
	return strings.TrimRight(u.String(), "/")
}

func normalizeQuickSetupAPIBase(presetKey, protocol, rawBase string) string {
	normalized := normalizeProviderAPIBase(protocol, rawBase)
	key := strings.ToLower(strings.TrimSpace(presetKey))
	if (key == "ollama" || key == "nisoo-local") && normalized != "" {
		if u, err := url.Parse(normalized); err == nil && u.Scheme != "" && u.Host != "" && strings.TrimRight(u.Path, "/") == "" {
			u.Path = "/v1"
			u.RawPath = ""
			return strings.TrimRight(u.String(), "/")
		}
	}
	return normalized
}

func providerEndpointURL(protocol, rawBase, suffix string) string {
	base := normalizeProviderAPIBase(protocol, rawBase)
	if base == "" {
		return ""
	}
	cleanSuffix := "/" + strings.TrimLeft(strings.TrimSpace(suffix), "/")
	if cleanSuffix == "/" {
		return base
	}
	return base + cleanSuffix
}
