package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

type mcpBridgeRoute struct {
	ServerID         string
	ToolName         string
	Authority        string
	ConversationKind string
	Approved         bool
	TimeoutSeconds   int
}

func (a *AgentRuntime) discoverCoreMCPTools(
	ctx context.Context,
	policy runtimeToolPolicy,
	isAdmin bool,
	message string,
) ([]map[string]any, map[string]mcpBridgeRoute) {
	return a.discoverCoreMCPToolsWithKind(ctx, policy, isAdmin, "", message)
}

type mcpDiscoveryFailure struct {
	ServerID   string
	ServerName string
	Reason     string
}

func (a *AgentRuntime) discoverCoreMCPToolsWithKind(
	ctx context.Context,
	policy runtimeToolPolicy,
	isAdmin bool,
	conversationKind string,
	message string,
) ([]map[string]any, map[string]mcpBridgeRoute) {
	defs, routes, _ := a.discoverCoreMCPToolsDetailed(ctx, policy, isAdmin, conversationKind, message)
	return defs, routes
}

func (a *AgentRuntime) discoverCoreMCPToolsDetailed(
	ctx context.Context,
	policy runtimeToolPolicy,
	isAdmin bool,
	conversationKind string,
	message string,
) ([]map[string]any, map[string]mcpBridgeRoute, []mcpDiscoveryFailure) {
	routes := make(map[string]mcpBridgeRoute)
	definitions := make([]map[string]any, 0)
	failures := make([]mcpDiscoveryFailure, 0)
	authority := "member"
	if isAdmin {
		authority = "admin"
	}
	if policy.Authority != authority {
		return definitions, routes, failures
	}
	type serverCandidate struct {
		server   runtimeMCPServer
		approved bool
	}
	candidates := make([]serverCandidate, 0, len(policy.MCPServers))
	for _, server := range policy.MCPServers {
		approved, allowed := mcpServerPermittedInConversation(server, isAdmin, conversationKind, message)
		transport := strings.ToLower(strings.TrimSpace(server.Transport))
		if !allowed || (transport != "http" && transport != "sse" && transport != "stdio") || strings.TrimSpace(server.ID) == "" {
			continue
		}
		candidates = append(candidates, serverCandidate{server: server, approved: approved})
	}
	if len(candidates) == 0 {
		return definitions, routes, failures
	}

	discoverCtx, cancelDiscover := context.WithTimeout(ctx, 4*time.Second)
	defer cancelDiscover()
	discoveredLists := make([][]nativeMCPTool, len(candidates))
	discoveredErrs := make([]error, len(candidates))
	var wg sync.WaitGroup
	for i, cand := range candidates {
		wg.Add(1)
		go func(idx int, item serverCandidate) {
			defer wg.Done()
			tools, err := a.discoverNativeMCPToolsWithKind(discoverCtx, item.server, authority, conversationKind, item.approved)
			if err == nil {
				discoveredLists[idx] = tools
			} else {
				discoveredErrs[idx] = err
			}
		}(i, cand)
	}
	wg.Wait()

	for i, cand := range candidates {
		if discoveredErrs[i] != nil {
			name := strings.TrimSpace(cand.server.Name)
			if name == "" {
				name = cand.server.ID
			}
			failures = append(failures, mcpDiscoveryFailure{
				ServerID:   cand.server.ID,
				ServerName: name,
				Reason:     truncateRunes(redactConnectorError(discoveredErrs[i]), 140),
			})
			continue
		}
		for _, tool := range discoveredLists[i] {
			if strings.TrimSpace(tool.Name) == "" {
				continue
			}
			modelName := mcpModelToolName(cand.server.ToolPrefix, tool.Name)
			if modelName == "" {
				continue
			}
			if _, exists := routes[modelName]; exists {
				continue
			}
			schema := tool.InputSchema
			if schema == nil {
				schema = map[string]any{"type": "object"}
			}
			definitions = append(definitions, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        modelName,
					"description": tool.Description,
					"parameters":  schema,
				},
			})
			routes[modelName] = mcpBridgeRoute{
				ServerID: cand.server.ID, ToolName: tool.Name,
				Authority: authority, ConversationKind: conversationKind, Approved: cand.approved,
				TimeoutSeconds: cand.server.TimeoutSeconds,
			}
		}
	}
	return definitions, routes, failures
}

func groupCasualSkipsMCP(conversationKind, message string, servers []runtimeMCPServer) bool {
	if !strings.EqualFold(strings.TrimSpace(conversationKind), "group") {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(message))
	if containsAnyText(lower, []string{
		"监控", "服务器", "容器", "节点", "告警", "备份", "健康", "状态", "巡检",
		"负载", "磁盘", "内存", "ops", "watch", "mcp", "cluster", "docker", "host", "alert", "backup",
		"搜", "查", "推特", "推文", "twitter", "x.com", "网页", "链接", "http://", "https://", "rss", "jina", "searxng", "arxiv", "pdf",
	}) {
		return false
	}
	for _, server := range servers {
		if server.ApprovalMode == "confirm" {
			if _, allowed := mcpServerPermitted(server, true, message); allowed {
				return false
			}
		}
	}
	return true
}

func shouldSkipMCPForCasualChat(conversationKind, message string, servers []runtimeMCPServer, routeChitchat bool) bool {
	return shouldSkipMCPForTurn(conversationKind, message, servers, routeChitchat, false)
}

func shouldSkipMCPForTurn(conversationKind, message string, servers []runtimeMCPServer, routeChitchat, semanticTaskOrQA bool) bool {
	if semanticTaskOrQA {
		return false
	}
	if groupCasualSkipsMCP(conversationKind, message, servers) {
		return true
	}
	if !routeChitchat {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(message))
	if containsAnyText(lower, []string{
		"监控", "服务器", "容器", "节点", "告警", "备份", "健康", "状态", "巡检",
		"负载", "磁盘", "内存", "ops", "watch", "mcp", "cluster", "docker", "host", "alert", "backup",
		"cloudflare", "context7", "deepwiki", "github", "mslearn", "microsoft", "文档", "代码", "仓库", "技能", "定时",
		"搜", "查", "推特", "推文", "twitter", "x.com", "网页", "链接", "http://", "https://", "rss", "jina", "searxng", "arxiv", "pdf",
	}) {
		return false
	}
	for _, server := range servers {
		terms := append([]string{server.ID, server.Name, server.ToolPrefix}, server.AllowedTools...)
		for _, term := range terms {
			term = strings.ToLower(strings.Trim(strings.TrimSpace(term), "_-"))
			if term != "" && strings.Contains(lower, term) {
				return false
			}
		}
	}
	return true
}

func mcpServerPermitted(server runtimeMCPServer, isAdmin bool, message string) (bool, bool) {
	return mcpServerPermittedInConversation(server, isAdmin, "", message)
}

func mcpServerPermittedInConversation(server runtimeMCPServer, isAdmin bool, conversationKind, message string) (bool, bool) {
	switch server.ApprovalMode {
	case "auto":
		return true, true
	case "admin_only":
		return isAdmin, isAdmin
	case "admin_private_only":
		ok := isAdmin && strings.EqualFold(strings.TrimSpace(conversationKind), "private")
		return ok, ok
	case "confirm":
		normalized := strings.ToLower(strings.TrimSpace(message))
		terms := append([]string{server.Name, server.ID, server.ToolPrefix}, server.AllowedTools...)
		for _, term := range terms {
			term = strings.ToLower(strings.Trim(strings.TrimSpace(term), "_-"))
			if term != "" && strings.Contains(normalized, term) {
				return true, true
			}
		}
		return false, false
	default:
		return false, false
	}
}

func mcpModelToolName(prefix, name string) string {
	cleanPrefix := strings.TrimSpace(prefix)
	cleanName := strings.TrimSpace(name)
	raw := cleanPrefix + cleanName
	if cleanPrefix != "" && strings.HasPrefix(cleanName, cleanPrefix) {
		raw = cleanName
	}
	var builder strings.Builder
	for _, char := range raw {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '_' || char == '-' {
			builder.WriteRune(char)
		} else {
			builder.WriteByte('_')
		}
		if builder.Len() >= 64 {
			break
		}
	}
	return strings.Trim(builder.String(), "_-")
}

func (a *AgentRuntime) callCoreMCP(ctx context.Context, route mcpBridgeRoute, rawArguments string) toolResult {
	fail := func(code string) toolResult {
		encoded, _ := json.Marshal(map[string]any{"ok": false, "error": code})
		return toolResult{Content: string(encoded)}
	}
	var arguments map[string]any
	if err := json.Unmarshal([]byte(rawArguments), &arguments); err != nil {
		return fail("invalid_arguments")
	}
	result, err := a.callNativeMCPTool(ctx, route, arguments)
	if err != nil {
		detail := redactConnectorError(err)
		if runes := []rune(detail); len(runes) > 160 {
			detail = string(runes[:160]) + "..."
		}
		encoded, _ := json.Marshal(map[string]any{"ok": false, "error": "mcp_call_failed", "detail": detail})
		return toolResult{Content: string(encoded)}
	}
	encoded, _ := json.Marshal(map[string]any{
		"ok": true, "untrusted": true, "result": result,
	})
	return toolResult{Content: string(encoded)}
}
