package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var sseScannerBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 64*1024)
		return &buf
	},
}

func authorizedToolDefinitions(policy runtimeToolPolicy, isAdmin bool, message string, hasDocument bool) []map[string]any {
	return authorizedToolDefinitionsInConversation(policy, isAdmin, "", message, hasDocument)
}

func authorizedToolDefinitionsInConversation(policy runtimeToolPolicy, isAdmin bool, conversationKind, message string, hasDocument bool) []map[string]any {
	return authorizedToolDefinitionsWithModeAndConversation(policy, isAdmin, conversationKind, message, hasDocument, false)
}

func authorizedToolDefinitionsWithMode(policy runtimeToolPolicy, isAdmin bool, message string, hasDocument bool, subagentMode bool) []map[string]any {
	return authorizedToolDefinitionsWithModeAndConversation(policy, isAdmin, "", message, hasDocument, subagentMode)
}

func authorizedToolDefinitionsWithModeAndConversation(policy runtimeToolPolicy, isAdmin bool, conversationKind, message string, hasDocument bool, subagentMode bool) []map[string]any {
	return authorizedToolDefinitionsForRoute(policy, isAdmin, conversationKind, message, hasDocument, subagentMode, false)
}

func authorizedToolDefinitionsForRoute(policy runtimeToolPolicy, isAdmin bool, conversationKind, message string, hasDocument, subagentMode, semanticTaskOrQA bool) []map[string]any {
	return authorizedToolDefinitionsForPatchRoute(
		policy, isAdmin, conversationKind, message, hasDocument, false, subagentMode, semanticTaskOrQA, patchSidecarClassification{}, false,
	)
}

func authorizedToolDefinitionsForPatchRoute(
	policy runtimeToolPolicy,
	isAdmin bool,
	conversationKind, message string,
	hasDocument, hasImage, subagentMode, semanticTaskOrQA bool,
	route patchSidecarClassification,
	routeOK bool,
) []map[string]any {
	return authorizedToolDefinitionsForTurnMode(
		policy, isAdmin, conversationKind, message,
		hasDocument, hasImage, subagentMode, semanticTaskOrQA, route, routeOK, TurnModeChitchat,
	)
}

func authorizedToolDefinitionsForTurnMode(
	policy runtimeToolPolicy,
	isAdmin bool,
	conversationKind, message string,
	hasDocument, hasImage, subagentMode, semanticTaskOrQA bool,
	route patchSidecarClassification,
	routeOK bool,
	turnMode TurnMode,
) []map[string]any {
	expected := "member"
	if isAdmin {
		expected = "admin"
	}
	if policy.Authority != expected {
		return nil
	}
	ownerWorkMode := turnMode == TurnModeWork && isAdmin
	definitions := make([]map[string]any, 0, len(policy.Tools))
	for _, tool := range policy.Tools {
		if strings.TrimSpace(tool.Name) == "" || tool.InputSchema == nil {
			continue
		}
		needsInteractiveApproval := isAdmin && tool.ApprovalMode == "approval_required"
		if !needsInteractiveApproval &&
			!toolPermittedForTurnMode(tool, isAdmin, conversationKind, message, hasImage, route, routeOK, turnMode) {
			continue
		}
		if normalizeAdapterRef(tool.AdapterRef) == "read_document" && !hasDocument {
			continue
		}
		if !ownerWorkMode && !subagentMode && !semanticTaskOrQA && canonicalToolAdapter(tool.AdapterRef) == "web_search" && !explicitWebSearchIntent(message) {
			continue
		}
		if !ownerWorkMode && !subagentMode && !isAdmin && normalizeAdapterRef(tool.AdapterRef) == "fetch_webpage" &&
			!strings.Contains(strings.ToLower(message), "http://") &&
			!strings.Contains(strings.ToLower(message), "https://") {
			continue
		}
		definitions = append(definitions, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name": tool.Name, "description": tool.Description, "parameters": tool.InputSchema,
			},
		})
	}
	return definitions
}

func (a *AgentRuntime) executeToolCall(
	ctx context.Context,
	run runRecord,
	message string,
	policy runtimeToolPolicy,
	mcpRoutes map[string]mcpBridgeRoute,
	call chatToolCall,
) toolResult {
	fail := func(code string) toolResult {
		body, _ := json.Marshal(map[string]any{"ok": false, "error": code})
		return toolResult{Content: string(body)}
	}
	expected := "member"
	if run.IsAdmin {
		expected = "admin"
	}
	if policy.Authority != expected {
		return fail("authority_mismatch")
	}
	var selected *runtimeTool
	for index := range policy.Tools {
		if policy.Tools[index].Name == call.Function.Name {
			selected = &policy.Tools[index]
			break
		}
	}
	if selected == nil {
		if requestedCanonical := canonicalToolAdapter(call.Function.Name); requestedCanonical != "" {
			for index := range policy.Tools {
				if canonicalToolAdapter(policy.Tools[index].Name) == requestedCanonical ||
					canonicalToolAdapter(policy.Tools[index].AdapterRef) == requestedCanonical {
					selected = &policy.Tools[index]
					break
				}
			}
		}
	}
	if selected == nil {
		if route, ok := mcpRoutes[call.Function.Name]; ok {
			timeout := route.TimeoutSeconds
			if policy.ToolTimeoutSeconds > 0 && (timeout <= 0 || timeout > policy.ToolTimeoutSeconds) {
				timeout = policy.ToolTimeoutSeconds
			}
			if timeout <= 0 || timeout > 300 {
				timeout = 30
			}
			toolContext, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
			defer cancel()
			return a.callCoreMCP(toolContext, route, call.Function.Arguments)
		}
		return fail("tool_not_allowed")
	}
	routeRes, routeOK := patchRouteForContextOrRun(ctx, run.ID)
	hasImg, _, _ := attachmentKinds(run.Attachments)
	execTurnMode := run.TurnMode
	if execTurnMode == "" {
		execTurnMode = turnModeFromContext(ctx)
	}
	if selected.ApprovalMode == "approval_required" && run.IsAdmin {
		// TECH-DEBT E2: Emit a real pending approval_card and await user confirmation
		// instead of silently failing closed with no visible card.
		approved, receiptID, finalState := a.awaitInteractiveToolApproval(ctx, run, selected.Name, call.Function.Arguments, "partner_approve_gate")
		if !approved {
			body, _ := json.Marshal(map[string]any{
				"ok":        false,
				"error":     "approval_rejected",
				"state":     finalState,
				"receiptId": receiptID,
				"tool":      selected.Name,
			})
			return toolResult{Content: string(body)}
		}
	} else if !toolPermittedForTurnMode(*selected, run.IsAdmin, run.ConversationKind, message, hasImg, routeRes, routeOK, execTurnMode) {
		logRuntimeEvent("warn", "tool_permission_denied", "runId", run.ID, "tool", selected.Name, "isAdmin", run.IsAdmin)
		return fail("approval_required")
	}
	var arguments map[string]any
	if err := json.Unmarshal([]byte(call.Function.Arguments), &arguments); err != nil {
		return fail("invalid_arguments")
	}
	if isImageGenerationAdapter(selected.AdapterRef) && a.nonAdminImageBlocked(run, message, stringArgument(arguments, "prompt")) {
		logRuntimeEvent("warn", "tool_permission_denied", "runId", run.ID, "tool", selected.Name, "reason", "non_admin_persona_image_only")
		return fail("non_admin_persona_image_only: 普通成员仅支持生成与当前角色或姐妹团相关的自拍、生活照或合照，不相关图片的生成仅限管理员使用。")
	}
	timeout := time.Duration(selected.TimeoutSeconds) * time.Second
	adapterRef := canonicalToolAdapter(selected.AdapterRef)
	if policy.ToolTimeoutSeconds > 0 && adapterRef != "generate_video" && !isImageGenerationAdapter(adapterRef) &&
		(timeout <= 0 || timeout > time.Duration(policy.ToolTimeoutSeconds)*time.Second) {
		timeout = time.Duration(policy.ToolTimeoutSeconds) * time.Second
	}
	if adapterRef == "generate_video" {
		if timeout <= 0 || timeout > maxVideoGenerationDuration {
			timeout = maxVideoGenerationDuration
		}
	} else if adapterRef == "web_search" {
		if timeout <= 0 {
			timeout = searchTaskLimit
		}
	} else if isImageGenerationAdapter(adapterRef) {
		fallbackSeconds := selected.TimeoutSeconds
		if fallbackSeconds <= 0 {
			fallbackSeconds = 600
		}
		timeout = a.imageTaskTimeout(ctx, fallbackSeconds)
	} else if normalizeAdapterRef(selected.AdapterRef) == "read_document" {
		policyTimeout := time.Duration(a.documentPolicy().ExtractionTimeoutSeconds) * time.Second
		if timeout <= 0 || timeout > policyTimeout {
			timeout = policyTimeout
		}
	} else if timeout <= 0 || timeout > 300*time.Second {
		timeout = 30 * time.Second
	}
	toolContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := a.executeBuiltInWithMessage(toolContext, run, message, *selected, arguments)
	if err != nil {
		var exceeded *mediaQuotaExceededError
		if errors.As(err, &exceeded) {
			return a.quotaToolResult(ctx, run, exceeded.Kind)
		}
		detail := truncateRunes(redactConnectorError(err), 160)
		logRuntimeEvent("warn", "tool_failed", "runId", run.ID, "tool", selected.Name, "error", detail)
		body, _ := json.Marshal(map[string]any{"ok": false, "error": "tool_execution_failed", "tool": selected.Name, "detail": detail})
		return toolResult{Content: string(body)}
	}
	return result
}

func toolPermitted(tool runtimeTool, isAdmin bool, message string) bool {
	return toolPermittedInConversation(tool, isAdmin, "", message)
}

func explicitVisualRequestNegated(normalized string) bool {
	return visualClauseNegated(normalized) || containsAnyText(normalized, []string{
		"别发图", "别发照", "别发照片", "别发自拍", "不发图", "不发照", "不发照片", "不发自拍",
		"别画", "不画", "别生图", "不生图", "别发视频", "不发视频", "别拍视频", "不拍视频",
	})
}

func toolPermittedForRoute(
	tool runtimeTool,
	isAdmin bool,
	conversationKind, message string,
	hasImage bool,
	route patchSidecarClassification,
	routeOK bool,
) bool {
	return toolPermittedForTurnMode(tool, isAdmin, conversationKind, message, hasImage, route, routeOK, TurnModeChitchat)
}

func toolPermittedForTurnMode(
	tool runtimeTool,
	isAdmin bool,
	conversationKind, message string,
	hasImage bool,
	route patchSidecarClassification,
	routeOK bool,
	turnMode TurnMode,
) bool {
	if tool.RiskLevel == 0 && tool.ApprovalMode == "auto" {
		return true
	}
	if tool.ApprovalMode == "admin_private_only" {
		return isAdmin && strings.EqualFold(strings.TrimSpace(conversationKind), "private")
	}
	// TECH-DEBT M6: In owner work mode, structural permission/approval gates govern tools
	// rather than brittle Chinese keyword whitelists (explicit media still requires user intent).
	if turnMode == TurnModeWork && isAdmin {
		adapter := canonicalToolAdapter(tool.AdapterRef)
		if tool.ApprovalMode == "confirm" && tool.RiskLevel <= 1 {
			switch adapter {
			case "memory_remember", "create_office_document":
				return true
			}
		}
		if tool.ApprovalMode == "admin_only" {
			switch adapter {
			case "memory_forget", "run_memory_dream", "manage_scheduled_job", "workspace_note",
				"manage_mcp_ecosystem", "manage_reply_style", "install_skill_from_url",
				"save_skill_file", "delegate_subtask", "dispatch_work", "swarm_invoke", "ask_human", "workspace_worktree":
				return true
			}
		}
	}
	if toolPermittedInConversation(tool, isAdmin, conversationKind, message) {
		return true
	}
	if !routeOK || isPatchRouteChitchat(route) {
		return false
	}
	adapter := canonicalToolAdapter(tool.AdapterRef)
	normalized := strings.ToLower(stripMobileHistoryPrefix(message))
	taskOrQA := isPatchRouteTaskOrQA(route)
	personaMemory := isPatchRoutePersonaMemory(route)
	visualMedia := isPatchRouteVisualMedia(route)
	isPrivate := strings.EqualFold(strings.TrimSpace(conversationKind), "private")

	if tool.ApprovalMode == "confirm" && tool.RiskLevel <= 1 {
		switch adapter {
		case "memory_remember":
			return personaMemory || taskOrQA
		case "create_office_document":
			return taskOrQA
		case "generate_image":
			if explicitVisualRequestNegated(normalized) {
				return false
			}
			return visualMedia || (hasImage && (taskOrQA || personaMemory))
		case "generate_video":
			if explicitVisualRequestNegated(normalized) {
				return false
			}
			return visualMedia
		}
	}
	if tool.ApprovalMode == "admin_only" && isAdmin {
		switch adapter {
		case "memory_forget", "run_memory_dream":
			return personaMemory || (isPrivate && taskOrQA)
		case "manage_scheduled_job", "workspace_note", "manage_mcp_ecosystem", "manage_reply_style":
			return taskOrQA || personaMemory
		case "install_skill_from_url", "save_skill_file":
			return isPrivate && taskOrQA
		case "delegate_subtask", "dispatch_work", "swarm_invoke", "ask_human", "workspace_worktree":
			return true
		}
	}
	return false
}

func toolPermittedInConversation(tool runtimeTool, isAdmin bool, conversationKind, message string) bool {
	if tool.RiskLevel == 0 && tool.ApprovalMode == "auto" {
		return true
	}
	adapter := canonicalToolAdapter(tool.AdapterRef)
	if tool.ApprovalMode == "admin_private_only" {
		return isAdmin && strings.EqualFold(strings.TrimSpace(conversationKind), "private")
	}
	normalized := strings.ToLower(stripMobileHistoryPrefix(message))
	explicit := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(normalized, word) {
				return true
			}
		}
		return false
	}
	if tool.ApprovalMode == "confirm" && tool.RiskLevel <= 1 {
		switch adapter {
		case "generate_image":
			return explicitImageGenerationIntent(normalized)
		case "generate_video":
			return explicitVideoGenerationIntent(normalized)
		case "memory_remember":
			return explicit("记住", "记一下", "帮我记")
		case "create_office_document":
			return officeDocumentRequestIntent(normalized)
		}
	}
	if tool.ApprovalMode == "admin_only" && isAdmin {
		switch adapter {
		case "memory_forget":
			return explicit("忘记", "删除记忆", "清除记忆")
		case "install_skill_from_url":
			return explicit("安装技能", "导入技能", "装技能", "装个技能", "clawhub") ||
				(explicit("skill", "技能") && explicit("安装", "导入", "install", "import", "github", "http://", "https://"))
		case "save_skill_file":
			return explicit("保存技能", "写技能", "创建技能", "新建技能", "整理成技能", "做成技能", "skill.md", "save_skill")
		case "manage_mcp_ecosystem":
			return explicit("mcp", "接入服务", "外部工具", "工具服务", "预设服务", "registry")
		case "manage_scheduled_job":
			return explicit("定时", "提醒", "计划任务", "周期任务", "巡检", "每日", "每天", "每周", "每月", "每隔", "cron", "取消任务", "删除任务", "查看任务", "暂停任务", "恢复任务", "scheduled")
		case "workspace_note":
			return explicit("笔记", "备忘", "记录", "便签", "写下来", "记到工作区", "工作区", "workspace", "note")
		case "manage_reply_style":
			return explicit("回复风格", "说话风格", "换个风格", "语气风格", "风格模板", "说话语气", "reply style", "style preset")
		case "run_memory_dream":
			return explicit("梦境", "做梦", "整理记忆", "沉淀记忆", "memory dream", "dream")
		case "delegate_subtask", "dispatch_work", "swarm_invoke", "ask_human":
			return true
		case "workspace_worktree":
			return explicit("worktree", "工作树", "分支隔离", "git worktree")
		}
	}
	return false
}

func (a *AgentRuntime) executeBuiltIn(ctx context.Context, run runRecord, tool runtimeTool, arguments map[string]any) (toolResult, error) {
	return a.executeBuiltInWithMessage(ctx, run, "", tool, arguments)
}

func (a *AgentRuntime) executeBuiltInWithMessage(ctx context.Context, run runRecord, userMessage string, tool runtimeTool, arguments map[string]any) (toolResult, error) {
	adapter := normalizeAdapterRef(tool.AdapterRef)
	switch adapter {
	case "web_search", "grok_web_search":
		return a.grokSearchForRun(ctx, run, stringArgument(arguments, "query"))
	case "grok_generate_image":
		prompt := stringArgument(arguments, "prompt")
		if boundaryPolicy, policyErr := a.configStore.contentBoundaryPolicy(); policyErr == nil {
			nsfwLevel := effectiveNSFWLevel(boundaryPolicy, run.Transport, run.ConversationKind, run.ConversationRef)
			if refusal, blocked := evaluateNSFWVisualPrompt(boundaryPolicy, nsfwLevel, prompt); blocked {
				return toolResult{Content: "blocked by nsfw visual policy", UserMessage: refusal}, nil
			}
		}
		return a.executeQuotaMedia(ctx, run, mediaKindImage, func() (toolResult, error) {
			return a.generateImageForRun(ctx, run, prompt, true)
		})
	case "generate_image":
		prompt := stringArgument(arguments, "prompt")
		if boundaryPolicy, policyErr := a.configStore.contentBoundaryPolicy(); policyErr == nil {
			nsfwLevel := effectiveNSFWLevel(boundaryPolicy, run.Transport, run.ConversationKind, run.ConversationRef)
			if refusal, blocked := evaluateNSFWVisualPrompt(boundaryPolicy, nsfwLevel, prompt); blocked {
				return toolResult{Content: "blocked by nsfw visual policy", UserMessage: refusal}, nil
			}
		}
		return a.executeQuotaMedia(ctx, run, mediaKindImage, func() (toolResult, error) {
			return a.generateImageForRun(ctx, run, prompt, false)
		})
	case "generate_video", "grok_generate_video":
		prompt := stringArgument(arguments, "prompt")
		if a.nonAdminVideoBlocked(run, firstNonEmpty(userMessage, prompt), prompt) {
			return toolResult{Content: "blocked by non-admin video policy", UserMessage: personaNonAdminVideoRefusal(run.PersonaID)}, nil
		}
		if boundaryPolicy, policyErr := a.configStore.contentBoundaryPolicy(); policyErr == nil {
			nsfwLevel := effectiveNSFWLevel(boundaryPolicy, run.Transport, run.ConversationKind, run.ConversationRef)
			if refusal, blocked := evaluateNSFWVisualPrompt(boundaryPolicy, nsfwLevel, prompt); blocked {
				return toolResult{Content: "blocked by nsfw visual policy", UserMessage: refusal}, nil
			}
		}
		return a.executeQuotaMedia(ctx, run, mediaKindVideo, func() (toolResult, error) {
			return a.generateVideo(ctx, run, prompt)
		})
	case "ops_status", "query_ops_status":
		return a.queryOPS(ctx, "")
	case "memory_recall":
		return a.recallMemory(ctx, run, stringArgument(arguments, "query"))
	case "memory_remember":
		return a.rememberMemory(ctx, run, stringArgument(arguments, "fact"))
	case "memory_forget":
		return a.forgetMemory(ctx, run, stringArgument(arguments, "query"))
	case "read_document":
		return a.readDocumentAttachment(ctx, run, stringArgument(arguments, "attachmentId"))
	case "create_office_document":
		result, err := a.createOfficeDocument(ctx, arguments)
		if err == nil && result.UserMessage != "" {
			var policy runtimeMessagePolicy
			policyErr := a.integrationConfig(ctx, "message_policy", &policy)
			if policyErr == nil {
				result.UserMessage = a.personaFixedReply(
					ctx, run, "document-completion", documentCompletionOptions(policy),
				)
			}
		}
		return result, err
	case "manage_scheduled_job":
		return a.executeManageScheduledJobTool(ctx, run, arguments)
	case "fetch_webpage":
		return a.executeFetchWebpageTool(ctx, arguments)
	case "fetch_rss_feed":
		return a.executeFetchRSSFeedTool(ctx, arguments)
	case "workspace_note":
		return a.executeWorkspaceNoteTool(ctx, run, arguments)
	case "personal_space":
		return a.executePersonalSpaceTool(ctx, run, arguments)
	case "save_skill_file":
		return a.executeSaveSkillFileTool(run, arguments)
	case "install_skill_from_url":
		return a.executeInstallSkillFromURLTool(ctx, run, arguments)
	case "manage_mcp_ecosystem":
		return a.executeManageMCPEcosystemTool(ctx, run, arguments)
	case "manage_reply_style":
		return a.executeManageReplyStyleTool(ctx, run, arguments)
	case "run_memory_dream":
		return a.executeRunMemoryDreamTool(ctx, run, arguments)
	case "delegate_subtask":
		return a.executeDelegateSubtaskTool(ctx, run, arguments)
	case "dispatch_work":
		return a.executeDispatchWorkTool(ctx, run, arguments)
	case "ask_partner":
		return a.executeAskPartnerTool(ctx, run, arguments)
	case "swarm_invoke":
		if _, ok := arguments["target"]; !ok {
			if ta := strings.TrimSpace(stringArgument(arguments, "targetAgent")); ta != "" {
				arguments["target"] = ta
			}
		}
		return a.executeDispatchWorkTool(ctx, run, arguments)
	case "ask_human":
		return a.executeAskHumanTool(ctx, run, arguments)
	case "inspect_local_status":
		return a.executeInspectLocalStatusTool(ctx, run, arguments)
	case "run_command":
		return a.executeRunCommandTool(ctx, run, arguments)
	case "read_file":
		return a.executeReadLocalFileTool(ctx, run, arguments)
	case "list_dir":
		return a.executeListLocalDirTool(ctx, run, arguments)
	case "search_files":
		return a.executeSearchLocalFilesTool(ctx, run, arguments)
	case "write_file":
		return a.executeWriteLocalFileTool(ctx, run, arguments)
	case "workspace_worktree":
		return a.executeWorkspaceWorktreeTool(ctx, run, arguments)
	case "create_companion_persona":
		return a.executeCreateCompanionPersonaTool(ctx, run, arguments)
	case "manage_workspace_project":
		return a.executeManageWorkspaceProjectTool(ctx, run, arguments)
	default:
		return toolResult{}, errors.New("tool adapter is not implemented")
	}
}

func attachmentKinds(attachments []transportAttachment) (bool, bool, bool) {
	hasImage, hasAudio, hasDocument := false, false, false
	for _, attachment := range attachments {
		switch attachment.Kind {
		case "image":
			hasImage = true
		case "audio":
			hasAudio = true
		case "file":
			hasDocument = true
		}
	}
	return hasImage, hasAudio, hasDocument
}

func (a *AgentRuntime) rememberMemory(ctx context.Context, run runRecord, fact string) (toolResult, error) {
	fact = strings.TrimSpace(fact)
	if a.memory == nil || fact == "" || len([]rune(fact)) > 500 || containsSensitiveMemory(fact) {
		return toolResult{}, errors.New("memory content is invalid or sensitive")
	}
	scope := personaMemoryScope(run.PersonaID, "user", runtimeScopeFromRun(run).userMemoryRef())
	memory, inserted, err := a.memory.AddMemory(ctx, scope, fact)
	if err != nil {
		return toolResult{}, err
	}
	policy := a.memoryPolicy(ctx)
	if policy.MaxMemoriesPerScope > 0 {
		_ = a.memory.TrimScope(ctx, scope, policy.MaxMemoriesPerScope)
	}
	encoded, _ := json.Marshal(map[string]any{
		"ok": true, "saved": inserted, "memoryId": memory.ID,
	})
	return toolResult{Content: string(encoded)}, nil
}

func (a *AgentRuntime) forgetMemory(ctx context.Context, run runRecord, query string) (toolResult, error) {
	if a.memory == nil || strings.TrimSpace(query) == "" {
		return toolResult{}, errors.New("memory query is required")
	}
	scope := personaMemoryScope(run.PersonaID, "user", runtimeScopeFromRun(run).userMemoryRef())
	// Semantic similarity is useful for recall, not authority to delete related facts.
	memories, err := a.memory.SearchMemoriesKeyword(ctx, scope, query, 20)
	if err != nil {
		return toolResult{}, err
	}
	deleted := 0
	for _, memory := range memories {
		ok, err := a.memory.ForgetMemory(ctx, scope, memory.ID)
		if err != nil {
			return toolResult{}, err
		}
		if ok {
			deleted++
		}
	}
	// Temporary dialogue events live in their own instance/user/conversation
	// scope. Explicit forget requests should clear those too, without widening
	// deletion to durable user facts in another scope.
	eventScope := dialogueEventScope(run)
	eventMemories, eventErr := a.memory.SearchMemoriesKeyword(ctx, eventScope, query, 20)
	if eventErr != nil {
		return toolResult{}, eventErr
	}
	for _, memory := range eventMemories {
		if ok, forgetErr := a.memory.ForgetMemory(ctx, eventScope, memory.ID); forgetErr != nil {
			return toolResult{}, forgetErr
		} else if ok {
			deleted++
		}
	}
	encoded, _ := json.Marshal(map[string]any{"ok": true, "deleted": deleted})
	return toolResult{Content: string(encoded)}, nil
}

func containsSensitiveMemory(content string) bool {
	normalized := strings.ToLower(content)
	for _, marker := range []string{
		"密码", "密钥", "身份证", "银行卡", "private key", "access token", "api key", "sk-",
	} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func (a *AgentRuntime) recallMemory(ctx context.Context, run runRecord, query string) (result toolResult, recallErr error) {
	started := time.Now()
	userMatches, groupMatches := 0, 0
	defer func() {
		_ = a.recordRunStage(run.ID, "memory_recall", started, map[string]any{
			"queryChars":   len([]rune(strings.TrimSpace(query))),
			"userMatches":  userMatches,
			"groupMatches": groupMatches,
			"returned":     userMatches + groupMatches,
			"success":      recallErr == nil,
		})
	}()
	if a.memory == nil {
		return toolResult{}, errors.New("memory store is not configured")
	}
	policy := a.memoryPolicy(ctx)
	if !policy.Enabled {
		return toolResult{}, errors.New("memory is disabled")
	}
	scope := runtimeScopeFromRun(run)
	userMemories, err := a.memory.SearchMemories(ctx, personaMemoryScope(run.PersonaID, "user", scope.userMemoryRef()), query, policy.RetrievalLimit)
	if err != nil {
		return toolResult{}, err
	}
	userMatches = len(userMemories)
	groupMemories := []RecalledMemory{}
	if policy.AllowGroupSharedMemory {
		groupMemories, err = a.memory.SearchMemories(ctx, personaMemoryScope(run.PersonaID, "group", scope.groupMemoryRef()), query, policy.RetrievalLimit)
		if err != nil {
			return toolResult{}, err
		}
		groupMatches = len(groupMemories)
	}
	items := make([]string, 0, len(userMemories)+len(groupMemories))
	for _, memory := range append(userMemories, groupMemories...) {
		items = append(items, memory.UntrustedContent)
	}
	encoded, _ := json.Marshal(map[string]any{
		"ok": true, "untrusted": true, "memories": items,
	})
	return toolResult{Content: string(encoded)}, nil
}

func stringArgument(arguments map[string]any, name string) string {
	value, _ := arguments[name].(string)
	return strings.TrimSpace(value)
}

func (a *AgentRuntime) integrationConfig(_ context.Context, id string, target any) error {
	if a == nil || a.configStore == nil {
		return errors.New("integration config store is unavailable")
	}
	raw, err := a.configStore.integrationRaw(id)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

func secureServiceBase(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("tool service URL is invalid")
	}
	if parsed.Scheme != "https" && (parsed.Scheme != "http" || !mgmtPrivateHost(parsed.Hostname())) {
		return "", errors.New("tool service URL must use HTTPS or an approved private HTTP host")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// Use only for bounded decisions and visual checks. These models default to
// high reasoning effort; primary chat keeps its own normal model behavior.
func applyLowLatencyReasoning(payload map[string]any, model string) {
	switch model {
	case "grok-4.5", "grok-4.6":
		payload["reasoning_effort"] = "low"
	}
}

func (a *AgentRuntime) postProviderJSON(ctx context.Context, endpoint, key string, payload, target any) error {
	return a.postProviderJSONWithLimit(ctx, endpoint, key, payload, target, maxToolBody)
}

func (a *AgentRuntime) postProviderJSONWithLimit(ctx context.Context, endpoint, key string, payload, target any, maxResponseBytes int64) error {
	effectivePayload := payload
	if sink := streamEventSinkFromContext(ctx); sink != nil {
		if _, isChat := target.(*chatCompletion); isChat {
			if originalMap, ok := payload.(map[string]any); ok {
				if _, hasStream := originalMap["stream"]; !hasStream {
					cloned := make(map[string]any, len(originalMap)+1)
					for k, v := range originalMap {
						cloned[k] = v
					}
					cloned["stream"] = true
					effectivePayload = cloned
				}
			}
		}
	}
	body, err := json.Marshal(effectivePayload)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	var streamOption *bool
	if m, ok := effectivePayload.(map[string]any); ok {
		if raw, exists := m["stream"]; exists {
			if b, ok := raw.(bool); ok {
				streamOption = &b
			}
		}
	} else {
		var options struct {
			Stream *bool `json:"stream"`
		}
		_ = json.Unmarshal(body, &options)
		streamOption = options.Stream
	}
	request.Header.Set("Accept", "application/json")
	if streamOption != nil && *streamOption {
		request.Header.Set("Accept", "text/event-stream")
	} else if streamOption != nil && !*streamOption {
		// Background/internal callers requesting stream=false must never forward
		// upstream SSE chunks into the caller's live user SSE delta sink.
		request = request.WithContext(withoutStreamEventSink(request.Context()))
	}
	return a.doProviderRequest(request, target, maxResponseBytes)
}

func (a *AgentRuntime) doProviderRequest(request *http.Request, target any, maxResponseBytes int64) error {
	started := time.Now()
	response, err := a.httpClient().Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
		a.reportUpstreamIssue(request.URL.Host, "", response.StatusCode, string(body))
		return &providerHTTPError{StatusCode: response.StatusCode, Message: string(body)}
	}
	var decodeErr error
	if strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		// Some gateways label a complete JSON response as SSE even when
		// stream=false. Inspect only the first non-whitespace byte so genuine
		// event streams keep their incremental decoding and bounded reads.
		reader := bufio.NewReader(io.LimitReader(response.Body, maxResponseBytes))
		for {
			prefix, err := reader.Peek(1)
			if err != nil {
				return err
			}
			if bytes.ContainsAny(prefix, " \t\r\n") {
				_, _ = reader.Discard(1)
				continue
			}
			if prefix[0] == '{' || prefix[0] == '[' {
				decodeErr = json.NewDecoder(reader).Decode(target)
				goto normalize
			}
			break
		}
		switch value := target.(type) {
		case *chatCompletion:
			decodeErr = decodeChatCompletionStreamWithContext(request.Context(), reader, value, started)
		case *xaiResponsesResponse:
			decodeErr = decodeXAIResponsesStream(reader, value)
		default:
			return errors.New("streaming provider response is unsupported for this request")
		}
	} else {
		decodeErr = json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes)).Decode(target)
	}

normalize:
	if decodeErr != nil {
		return decodeErr
	}
	if completion, ok := target.(*chatCompletion); ok {
		normalizeChatCompletion(completion)
	}
	return nil
}

func decodeChatCompletionStreamWithContext(ctx context.Context, body io.Reader, completion *chatCompletion, started time.Time) error {
	type streamToolCallDelta struct {
		Index            int            `json:"index"`
		ID               string         `json:"id"`
		Type             string         `json:"type"`
		ExtraContent     map[string]any `json:"extra_content,omitempty"`
		ThoughtSignature string         `json:"thought_signature,omitempty"`
		Function         struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	type streamDelta struct {
		Content          string                `json:"content"`
		ReasoningContent string                `json:"reasoning_content,omitempty"`
		Reasoning        string                `json:"reasoning,omitempty"`
		ThoughtSignature string                `json:"thought_signature,omitempty"`
		ToolCalls        []streamToolCallDelta `json:"tool_calls"`
	}
	type streamChunk struct {
		Choices []struct {
			Delta streamDelta `json:"delta"`
		} `json:"choices"`
		Usage *chatUsage `json:"usage"`
	}
	scanner := bufio.NewScanner(io.LimitReader(body, maxToolBody))
	bufPtr := sseScannerBufPool.Get().(*[]byte)
	scanner.Buffer(*bufPtr, maxToolBody)
	defer sseScannerBufPool.Put(bufPtr)
	var content strings.Builder
	var reasoningContent strings.Builder
	var reasoning strings.Builder
	thoughtSignature := ""
	const maxStreamToolCalls = 64
	toolCalls := []chatToolCall{}
	toolNameBuilders := []strings.Builder{}
	toolArgBuilders := []strings.Builder{}
	sawChoice := false
	sink := streamEventSinkFromContext(ctx)
	var thinkFilter streamingThinkFilter
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return err
		}
		if len(chunk.Choices) == 0 {
			if chunk.Usage != nil {
				completion.Usage = *chunk.Usage
			}
			continue
		}
		sawChoice = true
		if chunk.Usage != nil {
			completion.Usage = *chunk.Usage
		}
		if completion.FirstTokenMS == 0 {
			completion.FirstTokenMS = time.Since(started).Milliseconds()
			if completion.FirstTokenMS == 0 {
				completion.FirstTokenMS = 1
			}
		}
		deltaMsg := chunk.Choices[0].Delta
		content.WriteString(deltaMsg.Content)
		reasoningContent.WriteString(deltaMsg.ReasoningContent)
		reasoning.WriteString(deltaMsg.Reasoning)
		if sink != nil && sink.OnDelta != nil && deltaMsg.Content != "" && len(toolCalls) == 0 && len(deltaMsg.ToolCalls) == 0 {
			if safeDelta := thinkFilter.Push(deltaMsg.Content); safeDelta != "" {
				sink.OnDelta(safeDelta)
			}
		}
		if sig := strings.TrimSpace(deltaMsg.ThoughtSignature); sig != "" {
			thoughtSignature = sig
		}
		for _, delta := range deltaMsg.ToolCalls {
			if delta.Index < 0 || delta.Index >= maxStreamToolCalls {
				continue
			}
			for len(toolCalls) <= delta.Index {
				toolCalls = append(toolCalls, chatToolCall{})
				toolNameBuilders = append(toolNameBuilders, strings.Builder{})
				toolArgBuilders = append(toolArgBuilders, strings.Builder{})
			}
			call := &toolCalls[delta.Index]
			if delta.ID != "" {
				call.ID = delta.ID
			}
			if delta.Type != "" {
				call.Type = delta.Type
			}
			if len(delta.ExtraContent) > 0 {
				call.ExtraContent = delta.ExtraContent
			}
			if sig := strings.TrimSpace(delta.ThoughtSignature); sig != "" {
				call.ThoughtSignature = sig
			}
			if delta.Function.Name != "" {
				toolNameBuilders[delta.Index].WriteString(delta.Function.Name)
			}
			if delta.Function.Arguments != "" {
				toolArgBuilders[delta.Index].WriteString(delta.Function.Arguments)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if !sawChoice {
		return errors.New("provider stream returned no completion choices")
	}
	for i := range toolCalls {
		toolCalls[i].Function.Name = toolNameBuilders[i].String()
		toolCalls[i].Function.Arguments = toolArgBuilders[i].String()
	}
	toolCalls = compactStreamToolCalls(toolCalls)
	if sink != nil && sink.OnDelta != nil && len(toolCalls) == 0 {
		if tail := thinkFilter.Flush(); tail != "" {
			sink.OnDelta(tail)
		}
	}
	completion.Choices = []chatChoice{{
		Message: chatMessage{
			Role:             "assistant",
			Content:          content.String(),
			ReasoningContent: reasoningContent.String(),
			Reasoning:        reasoning.String(),
			ThoughtSignature: thoughtSignature,
			ToolCalls:        toolCalls,
		},
	}}
	return nil
}

// compactStreamToolCalls removes sparse empty gaps left when an upstream proxy
// streams reasoning/message items before a tool call (e.g. delta.Index = 1).
func compactStreamToolCalls(raw []chatToolCall) []chatToolCall {
	if len(raw) == 0 {
		return nil
	}
	cleaned := make([]chatToolCall, 0, len(raw))
	for _, call := range raw {
		name := strings.TrimSpace(call.Function.Name)
		args := strings.TrimSpace(call.Function.Arguments)
		id := strings.TrimSpace(call.ID)
		if id == "" && name == "" && args == "" {
			continue
		}
		if name == "" {
			continue
		}
		if strings.TrimSpace(call.Type) == "" {
			call.Type = "function"
		}
		if id == "" {
			call.ID = fmt.Sprintf("call_%d", len(cleaned)+1)
		}
		if args == "" {
			call.Function.Arguments = "{}"
		}
		cleaned = append(cleaned, call)
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

func (a *AgentRuntime) downloadImage(ctx context.Context, rawURL, providerBase string) ([]byte, error) {
	base, err := url.Parse(providerBase)
	if err != nil || base.Host == "" {
		return nil, errors.New("image provider URL is invalid")
	}
	reference, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || reference.User != nil || reference.Fragment != "" {
		return nil, errors.New("image URL is invalid")
	}
	if reference.IsAbs() && reference.Scheme == "http" && base.Scheme == "http" && mgmtPrivateHost(base.Hostname()) {
		referenceHost := strings.Trim(strings.ToLower(reference.Hostname()), "[]")
		referenceIP := net.ParseIP(referenceHost)
		if referenceHost == "localhost" || referenceIP != nil && referenceIP.IsLoopback() {
			reference.Scheme = base.Scheme
			reference.Host = base.Host
		}
	}
	parsed := base.ResolveReference(reference)
	privateHTTP := parsed.Scheme == "http" && base.Scheme == "http" &&
		mgmtPrivateHost(base.Hostname()) && sameOrigin(base, parsed)
	if parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "https" && !privateHTTP) {
		return nil, errors.New("image URL must use HTTPS or the configured private provider origin")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	var client *http.Client
	if sameOrigin(base, parsed) && mgmtPrivateHost(base.Hostname()) {
		baseClient := a.httpClient()
		cloned := *baseClient
		cloned.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			if len(via) >= maxWebFetchRedirectHops {
				return errors.New("too many image redirects")
			}
			if !sameOrigin(base, next.URL) {
				return errors.New("blocked_private_network")
			}
			return nil
		}
		client = &cloned
	} else {
		allowLoopback := a != nil && a.webFetchAllowLoopbackForTest
		if _, valErr := validateSafePublicURLSyntax(parsed.String(), allowLoopback); valErr != nil {
			return nil, valErr
		}
		timeout := 30 * time.Second
		if a != nil && a.client != nil && a.client.Timeout > 0 {
			timeout = a.client.Timeout
		}
		client = a.safePublicHTTPClient(timeout)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("image download returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxImageBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxImageBytes {
		return nil, errors.New("image download is invalid")
	}
	return data, nil
}

func (a *AgentRuntime) storeImage(data []byte) (agentAttachment, error) {
	extension, mimeType := imageFormat(data)
	if extension == "" || len(data) > maxImageBytes || strings.TrimSpace(a.mediaDir) == "" {
		return agentAttachment{}, errors.New("image data is invalid")
	}
	if err := os.MkdirAll(a.mediaDir, 0o700); err != nil {
		return agentAttachment{}, err
	}
	id, err := randomID("image")
	if err != nil {
		return agentAttachment{}, err
	}
	name := id + extension
	temporary, err := os.CreateTemp(a.mediaDir, ".image-*.tmp")
	if err != nil {
		return agentAttachment{}, err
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
		return agentAttachment{}, err
	}
	destination := filepath.Join(a.mediaDir, name)
	if err := os.Rename(temporaryName, destination); err != nil {
		return agentAttachment{}, err
	}
	return agentAttachment{
		Kind: "image", LocalPath: mediaMountRoot + "/" + name, Name: name, MimeType: mimeType,
	}, nil
}

func imageFormat(data []byte) (string, string) {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte("\x89PNG\r\n\x1a\n")):
		return ".png", "image/png"
	case len(data) >= 3 && bytes.Equal(data[:3], []byte("\xff\xd8\xff")):
		return ".jpg", "image/jpeg"
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return ".webp", "image/webp"
	case len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))):
		return ".gif", "image/gif"
	default:
		return "", ""
	}
}
