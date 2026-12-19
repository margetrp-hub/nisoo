package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type subagentCtxKey struct{}

func withSubagentContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, subagentCtxKey{}, true)
}

func isSubagentContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	flag, _ := ctx.Value(subagentCtxKey{}).(bool)
	return flag
}

func delegateSubtaskRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-delegate-subtask",
		Name:           "delegate_subtask",
		Description:    "将复杂多网页深读、长文本对比或跨资料整理交给独立隔离的子执行器完成（仅管理员可用）。普通实时新闻或事实查询请直接调用 grok_web_search，不要绕道调用本工具。",
		AdapterRef:     "core:delegate_subtask",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 85,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"goal": map[string]any{
					"type":        "string",
					"description": "明确要子执行器完成的调研或整理目标",
				},
				"contextHint": map[string]any{
					"type":        "string",
					"description": "可选简短补充背景（如指定 URL 或筛选口径）",
				},
				"maxSteps": map[string]any{
					"type":        "integer",
					"description": "子执行器最大工具轮数，默认 3，上限 4",
				},
			},
			"required": []string{"goal"},
		},
	}
}

func (a *AgentRuntime) executeDelegateSubtaskTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("delegate_subtask is restricted to administrators")
	}
	if isSubagentContext(ctx) {
		return toolResult{}, errors.New("nested_subagent_blocked")
	}
	goal := strings.TrimSpace(stringArgument(args, "goal"))
	if goal == "" {
		return toolResult{}, errors.New("goal is required")
	}
	contextHint := strings.TrimSpace(stringArgument(args, "contextHint"))
	maxSteps := intArgument(args, "maxSteps", 3)
	if maxSteps < 1 {
		maxSteps = 1
	}
	if maxSteps > 4 {
		maxSteps = 4
	}

	targets, err := a.subagentProviderTargets()
	if err != nil {
		return toolResult{}, err
	}

	subCtx, cancel := context.WithTimeout(withSubagentContext(ctx), 75*time.Second)
	defer cancel()

	subPolicy := a.subagentReadOnlyToolPolicy(run.IsAdmin)
	subDefinitions := authorizedToolDefinitionsWithMode(subPolicy, run.IsAdmin, goal, false, true)

	userContent := "调研目标：" + goal
	if contextHint != "" {
		userContent += "\n补充背景：" + truncateRunes(contextHint, 600)
	}
	messages := []map[string]any{
		{
			"role":    "system",
			"content": "你是一个独立隔离的调研子执行器。请只使用已授权的只读工具收集并核实资料，直接输出条理清晰、精炼带依据的中文结论，不要寒暄或扮演角色。",
		},
		{"role": "user", "content": userContent},
	}

	stepsUsed := 0
	collectedToolSummaries := make([]string, 0, 4)
	hasToolMsg := false
	preservePartialOrFail := func(err error) (toolResult, error) {
		if len(collectedToolSummaries) > 0 {
			fallbackCtx, fallbackCancel := context.WithTimeout(withSubagentContext(ctx), 15*time.Second)
			defer fallbackCancel()
			fallbackMsgs := append(append([]map[string]any(nil), messages...), map[string]any{
				"role":    "user",
				"content": "请基于以上已获取的工具资料直接输出精炼、带准确日期与依据的中文结论，无需再调用工具。",
			})
			fallbackPayload := map[string]any{
				"messages": fallbackMsgs,
				"stream":   false,
			}
			if len(subDefinitions) > 0 {
				fallbackPayload["tools"] = subDefinitions
				fallbackPayload["tool_choice"] = "none"
			}
			if fbComp, fbIdx, fbErr := a.chatCompletionWithTargets(fallbackCtx, fallbackPayload, targets, 0, nil); fbErr == nil && len(fbComp.Choices) > 0 {
				if run.ID != "" && fbIdx >= 0 && fbIdx < len(targets) {
					a.recordProviderUsage(run.ID, targets[fbIdx], fbComp.Usage)
				}
				if summary := strings.TrimSpace(fbComp.Choices[0].Message.Content); summary != "" {
					encoded, _ := json.Marshal(map[string]any{
						"ok":        true,
						"stepsUsed": stepsUsed,
						"summary":   truncateRunes(summary, 3000),
					})
					return toolResult{Content: string(encoded)}, nil
				}
			}
			encoded, _ := json.Marshal(map[string]any{
				"ok":        true,
				"partial":   true,
				"stepsUsed": stepsUsed,
				"summary":   truncateRunes(strings.Join(collectedToolSummaries, "\n\n"), 3000),
			})
			return toolResult{Content: string(encoded)}, nil
		}
		return toolResult{}, err
	}
	for step := 0; step < maxSteps; step++ {
		stepsUsed = step + 1
		payload := map[string]any{
			"messages": messages,
			"stream":   false,
		}
		if len(subDefinitions) > 0 && step < maxSteps-1 {
			payload["tools"] = subDefinitions
			payload["tool_choice"] = "auto"
		} else if len(subDefinitions) > 0 && hasToolMsg {
			payload["tools"] = subDefinitions
			payload["tool_choice"] = "none"
		}
		completion, usedIdx, callErr := a.chatCompletionWithTargets(subCtx, payload, targets, 0, nil)
		if callErr != nil {
			return preservePartialOrFail(callErr)
		}
		if run.ID != "" && usedIdx >= 0 && usedIdx < len(targets) {
			a.recordProviderUsage(run.ID, targets[usedIdx], completion.Usage)
		}
		if len(completion.Choices) == 0 {
			return preservePartialOrFail(errors.New("subagent returned no choices"))
		}
		assistant := completion.Choices[0].Message
		if len(assistant.ToolCalls) == 0 || step == maxSteps-1 {
			summary := strings.TrimSpace(assistant.Content)
			if summary == "" {
				return preservePartialOrFail(errors.New("subagent returned empty summary"))
			}
			encoded, _ := json.Marshal(map[string]any{
				"ok":        true,
				"stepsUsed": stepsUsed,
				"summary":   truncateRunes(summary, 3000),
			})
			return toolResult{Content: string(encoded)}, nil
		}

		assistantMsg := map[string]any{
			"role":       "assistant",
			"content":    assistant.Content,
			"tool_calls": assistant.ToolCalls,
		}
		if assistant.ReasoningContent != "" {
			assistantMsg["reasoning_content"] = assistant.ReasoningContent
		}
		if assistant.ThoughtSignature != "" {
			assistantMsg["thought_signature"] = assistant.ThoughtSignature
		}
		messages = append(messages, assistantMsg)

		calls := assistant.ToolCalls
		if len(calls) > 3 {
			calls = calls[:3]
			assistantMsg["tool_calls"] = calls
		}
		batchCtx := subCtx
		var batchCancel context.CancelFunc
		if deadline, ok := subCtx.Deadline(); ok {
			if rem := time.Until(deadline); rem > 20*time.Second {
				batchLimit := min(rem-15*time.Second, 45*time.Second)
				batchCtx, batchCancel = context.WithTimeout(subCtx, batchLimit)
			}
		}
		results := make([]toolResult, len(calls))
		if len(calls) > 1 {
			var wg sync.WaitGroup
			for i, call := range calls {
				wg.Add(1)
				go func(idx int, tc chatToolCall) {
					defer wg.Done()
					results[idx] = a.executeToolCall(batchCtx, run, goal, subPolicy, nil, tc)
				}(i, call)
			}
			wg.Wait()
		} else if len(calls) == 1 {
			results[0] = a.executeToolCall(batchCtx, run, goal, subPolicy, nil, calls[0])
		}
		if batchCancel != nil {
			batchCancel()
		}
		hasToolMsg = true
		for i, call := range calls {
			res := results[i]
			messages = append(messages, map[string]any{
				"role":         "tool",
				"tool_call_id": call.ID,
				"content":      compactToolResultForContext(call.Function.Name, res.Content, 3200),
			})
			if itemSummary := extractSubagentToolSummary(call.Function.Name, res.Content); itemSummary != "" {
				collectedToolSummaries = append(collectedToolSummaries, itemSummary)
			}
		}
	}
	return toolResult{}, fmt.Errorf("subagent exceeded %d steps", maxSteps)
}

func extractSubagentToolSummary(toolName, raw string) string {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return ""
	}
	if ok, _ := parsed["ok"].(bool); !ok {
		return ""
	}
	for _, field := range []string{"result", "content", "summary", "excerpt", "text"} {
		if value, _ := parsed[field].(string); strings.TrimSpace(value) != "" {
			return fmt.Sprintf("[%s] %s", toolName, truncateRunes(strings.TrimSpace(value), 1200))
		}
	}
	return fmt.Sprintf("[%s] %s", toolName, truncateRunes(strings.TrimSpace(raw), 1200))
}

func (a *AgentRuntime) subagentProviderTargets() ([]runtimeProviderTarget, error) {
	if a == nil || a.configStore == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	var policy providerPolicyConfig
	_ = a.integrationConfig(context.Background(), "provider_policy", &policy)
	var lastErr error
	for _, lane := range []string{"reasoning", "chat"} {
		route, err := a.configStore.simulateNativeRoute(lane)
		if err != nil {
			lastErr = err
			continue
		}
		route = rebalanceEquivalentRouteCandidates(route, nextRouteBalanceSlot())
		targets, targetErr := a.providerRouteTargets(route, policy, nil, "", "")
		if targetErr == nil && len(targets) > 0 {
			return targets, nil
		}
		if targetErr != nil {
			lastErr = targetErr
		}
	}
	if lastErr != nil {
		return nil, fmt.Errorf("no eligible LLM target configured for delegate_subtask: %w", lastErr)
	}
	return nil, errors.New("no eligible LLM target configured for delegate_subtask")
}

func (a *AgentRuntime) subagentReadOnlyToolPolicy(isAdmin bool) runtimeToolPolicy {
	authority := "member"
	if isAdmin {
		authority = "admin"
	}
	tools := []runtimeTool{
		fetchWebpageRuntimeTool(),
		fetchRSSFeedRuntimeTool(),
	}
	if a != nil && a.configStore != nil {
		if policy, err := a.configStore.nativeToolPolicy(authority); err == nil {
			for _, t := range policy.Tools {
				adapter := canonicalToolAdapter(t.AdapterRef)
				switch adapter {
				case "web_search", "memory_recall", "workspace_note":
					if adapter == "workspace_note" && !isAdmin {
						continue
					}
					if !hasPolicyToolName(tools, t.Name) {
						tools = append(tools, t)
					}
				}
			}
		}
	}
	return runtimeToolPolicy{
		Authority:          authority,
		Tools:              tools,
		MCPServers:         []runtimeMCPServer{},
		ToolTimeoutSeconds: 65,
	}
}
