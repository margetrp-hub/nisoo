package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxAgentSteps          = 16
	defaultChatCompletionMaxToken = 320
	maxToolBody                   = 5 * 1024 * 1024
	maxImageBytes                 = 20 * 1024 * 1024
	maxImagePromptBytes           = 7600
	mediaMountRoot                = "/erdai-media"
)

type runtimeToolPolicy struct {
	Authority          string             `json:"authority"`
	Tools              []runtimeTool      `json:"tools"`
	MCPServers         []runtimeMCPServer `json:"mcpServers"`
	MaxAgentSteps      int                `json:"maxAgentSteps,omitempty"`
	ToolTimeoutSeconds int                `json:"toolTimeoutSeconds,omitempty"`
	Streaming          bool               `json:"streaming,omitempty"`
}

type runtimeMCPServer struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Transport      string   `json:"transport"`
	ToolPrefix     string   `json:"toolPrefix"`
	AllowedTools   []string `json:"allowedTools"`
	ApprovalMode   string   `json:"approvalMode"`
	TimeoutSeconds int      `json:"timeoutSeconds"`
}

type runtimeMessagePolicy struct {
	ToolProgressEnabled            *bool    `json:"toolProgressEnabled"`
	ToolProgressSearchEnabled      *bool    `json:"toolProgressSearchEnabled"`
	ToolProgressSearchMessages     []string `json:"toolProgressSearchMessages"`
	ToolProgressImageMessages      []string `json:"toolProgressImageMessages"`
	ToolProgressPhotoMessages      []string `json:"toolProgressPhotoMessages"`
	ToolCompletionImageMessages    []string `json:"toolCompletionImageMessages"`
	ToolProgressVideoMessages      []string `json:"toolProgressVideoMessages"`
	ToolCompletionVideoMessages    []string `json:"toolCompletionVideoMessages"`
	ToolProgressDocumentMessages   []string `json:"toolProgressDocumentMessages"`
	ToolCompletionDocumentMessages []string `json:"toolCompletionDocumentMessages"`
	SegmentedReplyEnabled          *bool    `json:"segmentedReplyEnabled"`
	SegmentMinChars                int      `json:"segmentMinChars"`
	SegmentMaxChars                int      `json:"segmentMaxChars"`
	MaxReplySegments               int      `json:"maxReplySegments"`
	MaxReplyChars                  int      `json:"maxReplyChars,omitempty"`
	MaxReplySentences              int      `json:"maxReplySentences,omitempty"`
	HumanPacingEnabled             *bool    `json:"humanPacingEnabled"`
	HumanPacingMaxSeconds          int      `json:"humanPacingMaxSeconds"`
	MoodContinuityEnabled          *bool    `json:"moodContinuityEnabled"`
}

type runtimeTool struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Description    string         `json:"description"`
	Capabilities   []string       `json:"capabilities"`
	RiskLevel      int            `json:"riskLevel"`
	AdapterRef     string         `json:"adapterRef"`
	ApprovalMode   string         `json:"approvalMode"`
	TimeoutSeconds int            `json:"timeoutSeconds"`
	InputSchema    map[string]any `json:"inputSchema"`
}

type agentAttachment struct {
	Kind              string `json:"kind"`
	LocalPath         string `json:"localPath"`
	Name              string `json:"name,omitempty"`
	URL               string `json:"url,omitempty"`
	MimeType          string `json:"mimeType,omitempty"`
	IsSticker         bool   `json:"isSticker,omitempty"`
	AvatarCandidateID string `json:"avatarCandidateId,omitempty"`
	AvatarLabel       string `json:"avatarLabel,omitempty"`
	AvatarApplied     bool   `json:"avatarApplied,omitempty"`
	Prompt            string `json:"prompt,omitempty"`
}

type agentReply struct {
	Text        string
	Attachments []agentAttachment
	Segments    []string
	// SwitchedPersonaID tracks the target persona when a role switch command
	// just updated active persona mid-run so post-hooks stay aligned.
	SwitchedPersonaID string
	// TypingDelayMS is the ideal event-to-visible time for a plain chat
	// reply (human reading + typing rhythm). Zero means deliver immediately.
	// Only the chat finalize path sets it; commands, media results and
	// failure notices stay instant.
	TypingDelayMS int
	// DegradedTools records human-readable tool/MCP discovery failures noticed during the turn (TECH-DEBT M4).
	DegradedTools []string
}

type chatToolCall struct {
	ID               string         `json:"id"`
	Type             string         `json:"type"`
	ExtraContent     map[string]any `json:"extra_content,omitempty"`
	ThoughtSignature string         `json:"thought_signature,omitempty"`
	Function         struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatMessage struct {
	Role             string         `json:"role"`
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	Reasoning        string         `json:"reasoning,omitempty"`
	ThoughtSignature string         `json:"thought_signature,omitempty"`
	ToolCalls        []chatToolCall `json:"tool_calls"`
}

type chatChoice struct {
	Message chatMessage `json:"message"`
}

type chatCompletion struct {
	Usage        chatUsage    `json:"usage"`
	Choices      []chatChoice `json:"choices"`
	FirstTokenMS int64        `json:"-"`
}

type chatUsage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
}

func (u chatUsage) normalized() (int64, int64, int64) {
	input, output := u.PromptTokens, u.CompletionTokens
	if input == 0 {
		input = u.InputTokens
	}
	if output == 0 {
		output = u.OutputTokens
	}
	total := u.TotalTokens
	if total == 0 {
		total = input + output
	}
	return input, output, total
}

type toolResult struct {
	Content             string
	Attachments         []agentAttachment
	UserMessage         string
	PreserveUserMessage bool
	QualityPassed       bool
}

var runtimeSchemaMu sync.Mutex

func ensureRuntimeColumn(db *sql.DB, table, column, definition string) error {
	cacheName := "col:" + table + "." + column
	if isSchemaReady(db, cacheName) {
		return nil
	}
	runtimeSchemaMu.Lock()
	defer runtimeSchemaMu.Unlock()
	if isSchemaReady(db, cacheName) {
		return nil
	}

	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var index int
		var name, columnType string
		var notNull, primaryKey int
		var defaultValue any
		if err := rows.Scan(&index, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			_ = rows.Close()
			return err
		}
		if name == column {
			found = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		markSchemaReady(db, cacheName)
		return nil
	}
	_, err = db.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + definition)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate column name") {
		markSchemaReady(db, cacheName)
		return nil
	}
	if err == nil {
		markSchemaReady(db, cacheName)
	}
	return err
}

func (a *AgentRuntime) runAgentLoop(
	ctx context.Context,
	run runRecord,
	message, systemPrompt, model, apiBase string,
	policy runtimeToolPolicy,
	messagePolicy runtimeMessagePolicy,
) (agentReply, error) {
	return a.runAgentLoopWithModelsKey(
		ctx, run, message, systemPrompt, []string{model}, 0,
		apiBase, a.modelAPIKey, policy, messagePolicy,
	)
}

func (a *AgentRuntime) runAgentLoopWithModelsKey(
	ctx context.Context,
	run runRecord,
	message, systemPrompt string,
	models []string,
	providerRetries int,
	apiBase, apiKey string,
	policy runtimeToolPolicy,
	messagePolicy runtimeMessagePolicy,
) (agentReply, error) {
	targets := make([]runtimeProviderTarget, 0, len(models))
	for _, model := range models {
		targets = append(targets, runtimeProviderTarget{
			Model: model, APIBase: apiBase, APIKey: apiKey, ProviderRetries: providerRetries,
		})
	}
	return a.runAgentLoopWithTargets(ctx, run, message, systemPrompt, targets, policy, messagePolicy)
}

func (a *AgentRuntime) runAgentLoopWithTargets(
	ctx context.Context,
	run runRecord,
	message, systemPrompt string,
	targets []runtimeProviderTarget,
	policy runtimeToolPolicy,
	messagePolicy runtimeMessagePolicy,
) (reply agentReply, loopErr error) {
	return a.runAgentLoopWithTargetsAndHistory(ctx, run, message, systemPrompt, nil, targets, policy, messagePolicy)
}

func (a *AgentRuntime) runAgentLoopWithTargetsAndHistory(
	ctx context.Context,
	run runRecord,
	message, systemPrompt string,
	historyTurns []conversationTurn,
	targets []runtimeProviderTarget,
	policy runtimeToolPolicy,
	messagePolicy runtimeMessagePolicy,
) (reply agentReply, loopErr error) {
	var mediaWarnings []string
	defer func() { reply = appendMediaQualityWarnings(reply, mediaWarnings) }()
	if len(targets) == 0 {
		return agentReply{}, errors.New("provider model is not configured")
	}
	for index := range targets {
		targets[index].APIBase = strings.TrimRight(strings.TrimSpace(targets[index].APIBase), "/")
		parsed, err := url.Parse(targets[index].APIBase)
		if err != nil || parsed.Host == "" {
			return agentReply{}, errors.New("provider API base is invalid")
		}
		host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
		if host == "169.254.169.254" || host == "metadata.google.internal" || host == "metadata" || strings.HasPrefix(host, "169.254.") {
			return agentReply{}, errors.New("provider API base is invalid")
		}
		if parsed.Scheme != "https" && (parsed.Scheme != "http" || !partnerHostIsPrivate(host)) {
			return agentReply{}, errors.New("provider API base is invalid")
		}
	}
	persistent, err := a.persistentModelRun(ctx, run.ID)
	if err != nil {
		return agentReply{}, err
	}
	if persistent {
		release, claimed := a.claimTaskOperation(run.ID + ":model-loop")
		if !claimed {
			return agentReply{}, errors.New("task model loop is already running")
		}
		defer release()
		if err := a.ensureMediaTaskCurrent(ctx, run); err != nil {
			return agentReply{}, err
		}
		if err := a.ensureRunVisualAppearanceCurrent(ctx, run.ID); err != nil {
			return agentReply{}, err
		}
	}
	documentPolicy := a.documentPolicy()
	recentReplies := a.recentAssistantReplyTexts(ctx, runtimeScopeFromRun(run).memoryConversationRef(), run.PersonaID, 12)
	hasImg, hasAud, hasDoc := attachmentKinds(run.Attachments)
	runLane := inferNativeLane(message, hasImg, hasAud, hasDoc)
	routeChitchat := isPatchRouteChitchatContext(ctx)
	routeRes, routeOK := patchRouteForContextOrRun(ctx, run.ID)
	semanticTaskOrQA := routeOK && isPatchRouteTaskOrQA(routeRes) && !isSocialQuestion(strings.ToLower(stripMobileHistoryPrefix(message)))
	semanticPersonaMemory := routeOK && isPatchRoutePersonaMemory(routeRes)
	semanticVisualMedia := routeOK && isPatchRouteVisualMedia(routeRes)
	turnMode := run.TurnMode
	if turnMode == "" {
		turnMode = turnModeFromContext(ctx)
	}
	if turnMode == "" {
		turnMode = resolveTurnMode("", run.ConversationKind, run.Transport, run.IsAdmin)
	}
	isOwnerWork := turnMode == TurnModeWork && run.IsAdmin
	tools := authorizedToolDefinitionsForTurnMode(
		policy, run.IsAdmin, run.ConversationKind, message,
		hasReadableDocumentAttachment(run.Attachments, documentPolicy),
		hasImg,
		false,
		semanticTaskOrQA,
		routeRes,
		routeOK,
		turnMode,
	)
	if !isOwnerWork {
		tools = filterCasualChatToolsForRoute(
			run.ConversationKind,
			message,
			hasImg || hasAud || hasDoc,
			routeChitchat,
			semanticTaskOrQA,
			semanticPersonaMemory,
			semanticVisualMedia,
			routeOK,
			tools,
		)
	}
	var mcpDefinitions []map[string]any
	var mcpFailures []mcpDiscoveryFailure
	mcpRoutes := map[string]mcpBridgeRoute{}
	if isOwnerWork || !shouldSkipMCPForTurn(run.ConversationKind, message, policy.MCPServers, routeChitchat, semanticTaskOrQA) {
		mcpDefinitions, mcpRoutes, mcpFailures = a.discoverCoreMCPToolsDetailed(ctx, policy, run.IsAdmin, run.ConversationKind, message)
		tools = append(tools, mcpDefinitions...)
	}
	var degradedTools []string
	if len(mcpFailures) > 0 {
		failLines := make([]string, 0, len(mcpFailures))
		failMeta := make([]map[string]string, 0, len(mcpFailures))
		for _, f := range mcpFailures {
			summary := fmt.Sprintf("%s (%s): %s", f.ServerName, f.ServerID, f.Reason)
			degradedTools = append(degradedTools, summary)
			failLines = append(failLines, "- "+summary)
			failMeta = append(failMeta, map[string]string{"id": f.ServerID, "name": f.ServerName, "reason": f.Reason})
		}
		_ = a.recordRunStage(run.ID, "mcp_discovery_degraded", time.Now(), map[string]any{"failures": failMeta})
		if sink := streamEventSinkFromContext(ctx); sink != nil && sink.OnStatus != nil {
			sink.OnStatus(fmt.Sprintf("有 %d 项外部工具（%s）未接通，已记录回执", len(mcpFailures), mcpFailures[0].ServerName))
		}
		if sid := extractCompanionSessionID(run.ConversationRef); sid != "" {
			_, _ = a.upsertExecutionReceipt(ctx, executionReceiptRecord{
				ID:          "mcp_deg_" + randomHexID(6),
				WorkspaceID: "default",
				SessionID:   sid,
				RunID:       run.ID,
				Source:      "mcp",
				EventID:     "mcp_deg_" + run.ID,
				Kind:        "command_receipt",
				State:       "failed",
				HonestyMark: "failed",
				Payload: map[string]any{
					"target":  "MCP 工具发现降级",
					"summary": strings.Join(degradedTools, "；"),
				},
			})
		}
		systemPrompt += "\n\n<runtime_tool_status>\n以下已启用的 MCP 工具服务本轮连接失败，无法调用：\n" +
			strings.Join(failLines, "\n") +
			"\n如用户请求依赖上述工具，请直接如实说明哪项工具未接通及失败原因，并提示在「设置 → 集成 → 工具扩展 / 密钥」检查地址与凭据，绝不编造查询结果。\n</runtime_tool_status>"
	}
	defer func() {
		if len(degradedTools) > 0 {
			reply.DegradedTools = append(reply.DegradedTools, degradedTools...)
		}
	}()
	contractPrompt := systemPrompt
	contract, err := a.taskModelContract(ctx, run, message, contractPrompt, policy, tools, mcpRoutes)
	if err != nil {
		return agentReply{}, err
	}
	systemPrompt = withNaturalReplyGuardForMode(systemPrompt, message, recentReplies, turnMode)
	messages := make([]map[string]any, 0, 2+len(historyTurns))
	messages = append(messages, map[string]any{"role": "system", "content": systemPrompt})
	for _, turn := range historyTurns {
		if (turn.Role != "user" && turn.Role != "assistant") || strings.TrimSpace(turn.Content) == "" {
			continue
		}
		messages = append(messages, map[string]any{"role": turn.Role, "content": turn.Content})
	}
	messages = append(messages, map[string]any{
		"role":    "user",
		"content": a.multimodalUserContent(ctx, message, run.Attachments, documentPolicy),
	})
	baseMessageCount := len(messages)
	var attachments []agentAttachment
	progressQueued := false
	toolUsed := false
	targetIndex := 0
	maxSteps := policy.MaxAgentSteps
	if maxSteps <= 0 || maxSteps > 20 {
		maxSteps = defaultMaxAgentSteps
	}
	if isOwnerWork && maxSteps < defaultMaxAgentSteps {
		maxSteps = defaultMaxAgentSteps
	}
	for step := 0; step < maxSteps; step++ {
		if err := a.ensureMediaTaskCurrent(ctx, run); err != nil {
			return agentReply{Attachments: attachments}, err
		}
		streamUpstream := policy.Streaming || streamEventSinkFromContext(ctx) != nil
		payload := map[string]any{"messages": messages, "stream": streamUpstream}
		if len(tools) > 0 {
			payload["tools"] = tools
			if maxSteps > 1 && step == maxSteps-1 {
				payload["tool_choice"] = "none"
			} else {
				payload["tool_choice"] = "auto"
				if step == 0 && officeDocumentRequestIntent(message) && hasRuntimeTool(tools, "create_office_document") {
					// A clear document request must enter the document tool on the first turn.
					// This avoids a confirmation-only model reply with no attachment.
					payload["tool_choice"] = map[string]any{
						"type":     "function",
						"function": map[string]string{"name": "create_office_document"},
					}
				}
			}
		}
		if !isOwnerWork && len(tools) == 0 && len(run.Attachments) == 0 && inferNativeLane(message, false, false, false) == "chat" && !isVoicePerformanceRequest(message) && !semanticTaskOrQA && !semanticVisualMedia {
			payload["max_tokens"] = defaultChatCompletionMaxToken
		}
		if temp, ok := chatCompletionTemperature(message, len(run.Attachments) > 0, step); ok {
			payload["temperature"] = temp
		}
		modelStarted := time.Now()
		requestTargets, stepBudget := boundedModelStepTargets(message, len(run.Attachments) > 0, targets, targetIndex)
		if (semanticTaskOrQA || semanticVisualMedia || len(tools) > 0 || step > 0 || toolUsed) && stepBudget < nonChatModelStepBudget {
			requestTargets = targets
			stepBudget = nonChatModelStepBudget
		}
		if targetIndex >= len(requestTargets) {
			targetIndex = 0
		}
		modelStepID := ""
		var completion chatCompletion
		usedTarget := targetIndex
		restored := false
		if persistent {
			history, hashErr := taskModelDigest(messages[baseMessageCount:])
			if hashErr != nil {
				return agentReply{Attachments: attachments}, hashErr
			}
			modelStepID, completion, usedTarget, restored, err = a.prepareTaskModelStep(ctx, run, step,
				requestTargets[targetIndex].Model, taskModelInput{
					Version: taskModelCheckpointVersion, Contract: contract, History: history, Request: payload,
				}, requestTargets)
			if err != nil {
				return agentReply{Attachments: attachments}, err
			}
		}
		requestedTarget := targetIndex
		if !restored {
			_ = a.recordRunStage(run.ID, "model_started", modelStarted, map[string]any{
				"endpointId": requestTargets[targetIndex].EndpointID, "model": requestTargets[targetIndex].Model,
			})
			// Every lane gets a per-step wall budget across the whole fallback
			// chain. The starting target determines this budget once; a slower
			// fallback cannot extend it, and the caller's deadline still applies.
			requestContext, cancelRequest := context.WithTimeout(ctx, stepBudget)
			completion, usedTarget, err = a.chatCompletionWithTargets(requestContext, payload, requestTargets, targetIndex, func(target runtimeProviderTarget, duration time.Duration, attemptErr error) {
				_, _ = a.db.Exec("UPDATE agent_runs SET provider_calls = provider_calls + 1 WHERE id = ?", run.ID)
				_ = a.recordRunStage(run.ID, "provider_attempt", time.Now().Add(-duration), map[string]any{
					"endpointId": target.EndpointID,
					"model":      target.Model,
					"durationMs": duration.Milliseconds(),
					"outcome":    providerAttemptOutcome(attemptErr),
				})
				if attemptErr != nil {
					if sink := streamEventSinkFromContext(ctx); sink != nil && sink.OnStatus != nil {
						sink.OnStatus("正在切换更稳的回复线路…")
					}
				}
			})
			cancelRequest()
			if completion.FirstTokenMS > 0 {
				_ = a.recordRunStage(run.ID, "model_first_token", modelStarted, map[string]any{"latencyMs": completion.FirstTokenMS})
			}
			_ = a.recordRunStage(run.ID, "model_completed", modelStarted, map[string]any{
				"endpointId": requestTargets[usedTarget].EndpointID, "model": requestTargets[usedTarget].Model, "error": err != nil,
			})
			if err != nil {
				if modelStepID != "" {
					_ = a.finishTaskStep(modelStepID, "failed", "provider_failed", nil)
				}
				return agentReply{Attachments: attachments}, err
			}
			a.recordProviderUsageWithContext(run, runLane, requestTargets[usedTarget], completion.Usage, completion.FirstTokenMS)
			if len(completion.Choices) == 0 {
				if modelStepID != "" {
					_ = a.finishTaskStep(modelStepID, "failed", "provider_no_choices", nil)
				}
				return agentReply{Attachments: attachments}, errors.New("provider returned no choices")
			}
			completedMessage := completion.Choices[0].Message
			if len(completedMessage.ToolCalls) == 0 && strings.TrimSpace(completedMessage.Content) == "" && len(attachments) == 0 {
				if modelStepID != "" {
					_ = a.finishTaskStep(modelStepID, "failed", "provider_empty_content", nil)
				}
				return agentReply{}, errors.New("provider returned empty content")
			}
			if modelStepID != "" {
				if err := a.finishTaskModelStep(ctx, run, modelStepID, completion, requestTargets[usedTarget]); err != nil {
					return agentReply{Attachments: attachments}, err
				}
			}
		} else {
			_ = a.recordRunStage(run.ID, "model_restored", time.Now(), map[string]any{"stepIndex": step})
		}
		targetIndex = usedTarget
		targets = requestTargets
		routeReason := ""
		if usedTarget != requestedTarget {
			routeReason = "runtime fallback to " + targets[usedTarget].EndpointID
		}
		_, _ = a.db.Exec(`UPDATE agent_runs SET selected_endpoint_id = ?, selected_model = ?,
			route_reason = CASE WHEN ? = '' THEN route_reason ELSE route_reason || '; ' || ? END
			WHERE id = ?`, targets[usedTarget].EndpointID, targets[usedTarget].Model, routeReason, routeReason, run.ID)
		if len(completion.Choices) == 0 {
			return agentReply{Attachments: attachments}, errors.New("provider returned no choices")
		}
		if err := a.ensureMediaTaskCurrent(ctx, run); err != nil {
			return agentReply{Attachments: attachments}, err
		}
		currentContract, err := a.taskModelContract(ctx, run, message, contractPrompt, policy, tools, mcpRoutes)
		if err != nil {
			return agentReply{Attachments: attachments}, err
		}
		if currentContract != contract {
			return agentReply{Attachments: attachments}, errTaskModelCheckpoint
		}
		assistant := completion.Choices[0].Message
		if len(assistant.ToolCalls) == 0 {
			text := strings.TrimSpace(assistant.Content)
			if text == "" && len(attachments) == 0 {
				return agentReply{}, errors.New("provider returned empty content")
			}
			finalPolicy := messagePolicy
			// Tool or attachment-backed results (such as vision or document reads)
			// may legitimately need more detail than casual chat. Keep hard chat
			// compression from truncating them mid-thought.
			if toolUsed || len(run.Attachments) > 0 {
				finalPolicy.MaxReplyChars = 0
				finalPolicy.MaxReplySentences = 0
			}
			return a.finalizeAgentReplyForPersona(
				ctx, run.PersonaID, message, systemPrompt, targets[targetIndex].APIBase,
				targets[targetIndex].APIKey, targets[targetIndex].Protocol,
				[]string{targets[targetIndex].Model}, 0,
				recentReplies, finalPolicy,
				agentReply{Text: text, Attachments: attachments}, !toolUsed,
			), nil
		}
		assistantMsg := map[string]any{
			"role": "assistant", "content": assistant.Content, "tool_calls": assistant.ToolCalls,
		}
		if assistant.ReasoningContent != "" {
			assistantMsg["reasoning_content"] = assistant.ReasoningContent
		}
		if assistant.ThoughtSignature != "" {
			assistantMsg["thought_signature"] = assistant.ThoughtSignature
		}
		messages = append(messages, assistantMsg)
		if !progressQueued {
			// Video progress is announced after the provider task is actually
			// created (inside generateVideo), never before.
			progressCalls := make([]chatToolCall, 0, len(assistant.ToolCalls))
			for _, toolCall := range assistant.ToolCalls {
				if strings.Contains(strings.ToLower(toolCall.Function.Name), "video") {
					continue
				}
				progressCalls = append(progressCalls, toolCall)
			}
			if progress := a.progressMessageForRun(ctx, run, messagePolicy, progressCalls, message); progress != "" {
				if err := a.enqueueDelivery(run, agentReply{Text: progress}, "progress", ""); err != nil {
					return agentReply{Attachments: attachments}, err
				}
				progressQueued = true
			}
		}
		if allReadOnlyToolCalls(assistant.ToolCalls) && len(assistant.ToolCalls) > 1 {
			if err := ctx.Err(); err != nil {
				return agentReply{Attachments: attachments}, err
			}
			currentContract, err := a.taskModelContract(ctx, run, message, contractPrompt, policy, tools, mcpRoutes)
			if err != nil {
				return agentReply{Attachments: attachments}, err
			}
			if currentContract != contract {
				return agentReply{Attachments: attachments}, errTaskModelCheckpoint
			}
			toolUsed = true
			if sink := streamEventSinkFromContext(ctx); sink != nil && sink.OnStatus != nil {
				sink.OnStatus(fmt.Sprintf("正在并发查询 %d 项资料…", len(assistant.ToolCalls)))
			}
			results := make([]toolResult, len(assistant.ToolCalls))
			var wg sync.WaitGroup
			for i, call := range assistant.ToolCalls {
				wg.Add(1)
				go func(idx int, tc chatToolCall) {
					defer wg.Done()
					stepKey := firstNonEmpty(strings.TrimSpace(tc.ID), fmt.Sprintf("s%d_%d", step, idx))
					lbl, sum := humanToolStepMeta(tc.Function.Name, tc.Function.Arguments)
					sink := streamEventSinkFromContext(ctx)
					if sink != nil && sink.OnTool != nil {
						sink.OnTool(streamToolEvent{ID: stepKey, Name: tc.Function.Name, Label: lbl, Summary: sum, Status: "running"})
					}
					started := time.Now()
					res := a.executePersistentToolCall(ctx, run, message, policy, mcpRoutes, step, modelStepID, tc)
					results[idx] = res
					if sink != nil && sink.OnTool != nil {
						okFlag, preview := summarizeToolResultForStream(res.Content)
						st := "done"
						if !okFlag {
							st = "error"
						}
						sink.OnTool(streamToolEvent{
							ID: stepKey, Name: tc.Function.Name, Label: lbl, Summary: sum,
							Status: st, Output: preview, DurationMs: time.Since(started).Milliseconds(),
						})
					}
				}(i, call)
			}
			wg.Wait()
			for i, call := range assistant.ToolCalls {
				adapter := normalizeAdapterRef(call.Function.Name)
				result := results[i]
				attachments = append(attachments, result.Attachments...)
				var failure struct {
					Error string `json:"error"`
				}
				if json.Unmarshal([]byte(result.Content), &failure) == nil {
					switch failure.Error {
					case "task_persistence_failed":
						return agentReply{Attachments: attachments}, errTaskPlanPersistence
					case "task_execution_uncertain":
						return agentReply{Attachments: attachments}, errTaskExecutionUncertain
					case "task_revision_superseded":
						return agentReply{Attachments: attachments}, errTaskSuperseded
					case "task_execution_in_progress":
						return agentReply{Attachments: attachments}, fmt.Errorf("task tool stopped: %s", failure.Error)
					}
				}
				if warning := mediaQualityToolWarning(adapter, result); warning != "" {
					mediaWarnings = append(mediaWarnings, warning)
				} else if result.UserMessage != "" {
					finalPolicy := messagePolicy
					finalPolicy.MaxReplyChars = 0
					finalPolicy.MaxReplySentences = 0
					return a.finalizeAgentReplyForPersona(
						ctx, run.PersonaID, message, systemPrompt, targets[targetIndex].APIBase,
						targets[targetIndex].APIKey, targets[targetIndex].Protocol,
						[]string{targets[targetIndex].Model}, 0,
						recentReplies, finalPolicy,
						agentReply{Text: result.UserMessage, Attachments: attachments},
						!result.PreserveUserMessage,
					), nil
				}
				messages = append(messages, map[string]any{
					"role": "tool", "tool_call_id": call.ID, "content": compactToolResultForContext(call.Function.Name, result.Content, 3600),
				})
			}
			continue
		}
		for _, call := range assistant.ToolCalls {
			if err := ctx.Err(); err != nil {
				return agentReply{Attachments: attachments}, err
			}
			currentContract, err := a.taskModelContract(ctx, run, message, contractPrompt, policy, tools, mcpRoutes)
			if err != nil {
				return agentReply{Attachments: attachments}, err
			}
			if currentContract != contract {
				return agentReply{Attachments: attachments}, errTaskModelCheckpoint
			}
			toolUsed = true
			stepKey := firstNonEmpty(strings.TrimSpace(call.ID), fmt.Sprintf("s%d_%s", step, call.Function.Name))
			lbl, sum := humanToolStepMeta(call.Function.Name, call.Function.Arguments)
			sink := streamEventSinkFromContext(ctx)
			if sink != nil && sink.OnStatus != nil {
				if sum != "" {
					sink.OnStatus(lbl + "：" + sum)
				} else {
					sink.OnStatus("正在" + lbl + "…")
				}
			}
			if sink != nil && sink.OnTool != nil {
				sink.OnTool(streamToolEvent{ID: stepKey, Name: call.Function.Name, Label: lbl, Summary: sum, Status: "running"})
			}
			started := time.Now()
			adapter := normalizeAdapterRef(call.Function.Name)
			result := a.executePersistentToolCall(ctx, run, message, policy, mcpRoutes, step, modelStepID, call)
			if sink != nil && sink.OnTool != nil {
				okFlag, preview := summarizeToolResultForStream(result.Content)
				st := "done"
				if !okFlag {
					st = "error"
				}
				sink.OnTool(streamToolEvent{
					ID: stepKey, Name: call.Function.Name, Label: lbl, Summary: sum,
					Status: st, Output: preview, DurationMs: time.Since(started).Milliseconds(),
				})
			}
			attachments = append(attachments, result.Attachments...)
			var failure struct {
				Error string `json:"error"`
			}
			if json.Unmarshal([]byte(result.Content), &failure) == nil {
				switch failure.Error {
				case "task_persistence_failed":
					return agentReply{Attachments: attachments}, errTaskPlanPersistence
				case "task_execution_uncertain":
					return agentReply{Attachments: attachments}, errTaskExecutionUncertain
				case "task_revision_superseded":
					return agentReply{Attachments: attachments}, errTaskSuperseded
				case "task_execution_in_progress":
					return agentReply{Attachments: attachments}, fmt.Errorf("task tool stopped: %s", failure.Error)
				}
			}
			if warning := mediaQualityToolWarning(adapter, result); warning != "" {
				mediaWarnings = append(mediaWarnings, warning)
			} else if result.UserMessage != "" {
				if canonicalToolAdapter(adapter) == "web_search" {
					result.UserMessage = humanizeSearchReply(result.UserMessage)
				}
				finalPolicy := messagePolicy
				if toolUsed {
					finalPolicy.MaxReplyChars = 0
					finalPolicy.MaxReplySentences = 0
				}
				return a.finalizeAgentReplyForPersona(
					ctx, run.PersonaID, message, systemPrompt, targets[targetIndex].APIBase,
					targets[targetIndex].APIKey, targets[targetIndex].Protocol,
					[]string{targets[targetIndex].Model}, 0,
					recentReplies, finalPolicy,
					agentReply{Text: result.UserMessage, Attachments: attachments},
					!result.PreserveUserMessage,
				), nil
			}
			messages = append(messages, map[string]any{
				"role": "tool", "tool_call_id": call.ID, "content": compactToolResultForContext(call.Function.Name, result.Content, 3600),
			})
		}
	}
	return agentReply{Attachments: attachments}, errors.New("agent tool loop exceeded step limit")
}

func allReadOnlyToolCalls(calls []chatToolCall) bool {
	if len(calls) == 0 {
		return false
	}
	for _, call := range calls {
		switch canonicalToolAdapter(call.Function.Name) {
		case "web_search", "fetch_webpage", "fetch_rss_feed", "memory_recall", "query_ops_status", "read_document",
			"inspect_local_status", "read_file", "list_dir", "search_files":
		case "run_command":
			var args map[string]any
			if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
				return false
			}
			cmdStr := strings.TrimSpace(stringArgument(args, "command"))
			if cmdStr == "" || classifyLocalCommand(cmdStr) != cmdRiskReadOnly {
				return false
			}
		default:
			if !isReadOnlyMCPToolName(call.Function.Name) {
				return false
			}
		}
	}
	return true
}

func isReadOnlyMCPToolName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, mutating := range []string{"create", "update", "delete", "remove", "write", "set_", "put_", "post_", "exec", "run_", "send", "install", "manage", "forget", "remember"} {
		if strings.Contains(lower, mutating) {
			return false
		}
	}
	for _, readCue := range []string{"search", "query", "get_", "list_", "read_", "fetch_", "docs", "status", "describe", "lookup", "inspect", "find"} {
		if strings.Contains(lower, readCue) {
			return true
		}
	}
	return false
}

// filterGroupCasualTools trims heavy management and personal-assistant tools in casual
// group chats so persona dialogue isn't drowned in unused tool schemas.
func filterGroupCasualTools(conversationKind, message string, tools []map[string]any) []map[string]any {
	if !strings.EqualFold(strings.TrimSpace(conversationKind), "group") || len(tools) == 0 {
		return tools
	}
	lower := strings.ToLower(strings.TrimSpace(message))
	explicitHeavy := containsAnyText(lower, []string{
		"技能", "skill", "mcp", "定时", "巡检", "日程", "笔记", "风格", "rss", "订阅",
		"子任务", "整理记忆", "dream", "文档", "表格", "ppt", "报告",
	})
	docIntent := officeDocumentRequestIntent(message)
	heavyTools := map[string]bool{
		"save_skill_file":        true,
		"install_skill_from_url": true,
		"manage_mcp_ecosystem":   true,
		"manage_scheduled_job":   true,
		"run_memory_dream":       true,
		"delegate_subtask":       true,
		"swarm_invoke":           true,
		"workspace_worktree":     true,
		"workspace_note":         true,
		"fetch_rss_feed":         true,
		"manage_reply_style":     true,
	}
	filtered := make([]map[string]any, 0, len(tools))
	for _, item := range tools {
		fn, _ := item["function"].(map[string]any)
		name, _ := fn["name"].(string)
		canonical := normalizeAdapterRef(name)
		if heavyTools[canonical] && !explicitHeavy {
			continue
		}
		if canonical == "create_office_document" && !docIntent {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

func casualChatMessageNeedsTools(message string) bool {
	if isSelfInfraProbeMessage(message) {
		return false
	}
	if inferNativeLane(message, false, false) != "chat" || officeDocumentRequestIntent(message) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(message))
	return containsAnyText(lower, []string{
		"画", "拍", "图", "照", "视频", "自拍", "合拍",
		"记住", "记下", "忘掉", "忘记", "提醒", "备忘",
		"搜", "查", "天气", "新闻", "股价", "汇率",
		"监控", "服务器", "容器", "节点", "状态", "告警", "备份", "巡检",
		"文档", "表格", "ppt", "word", "excel", "报告",
		"技能", "skill", "定时", "日程", "笔记", "rss", "订阅", "mcp", "代码",
		"http://", "https://",
	})
}

func shouldDropDelegateSubtaskForTurn(message string) bool {
	trimmed := strings.TrimSpace(stripMobileHistoryPrefix(message))
	lower := strings.ToLower(trimmed)
	if containsAnyText(lower, []string{"子任务", "subtask", "深度调研", "多步"}) {
		return false
	}
	if len([]rune(trimmed)) < 160 || queryPrefersXSearch(trimmed) || explicitWebSearchIntent(trimmed) || extractFirstChatPublicURL(trimmed) != "" {
		return true
	}
	return false
}

func filterCasualChatTools(conversationKind, message string, hasAttachments bool, routeChitchat bool, tools []map[string]any) []map[string]any {
	return filterCasualChatToolsForRoute(conversationKind, message, hasAttachments, routeChitchat, false, false, false, false, tools)
}

func filterCasualChatToolsForRoute(
	conversationKind, message string,
	hasAttachments bool,
	routeChitchat, semanticTaskOrQA, semanticPersonaMemory, semanticVisualMedia, routeOK bool,
	tools []map[string]any,
) []map[string]any {
	if !semanticTaskOrQA && !semanticPersonaMemory && !semanticVisualMedia {
		tools = filterGroupCasualTools(conversationKind, message, tools)
	}
	if len(tools) > 0 && shouldDropDelegateSubtaskForTurn(message) {
		filtered := make([]map[string]any, 0, len(tools))
		for _, item := range tools {
			fn, _ := item["function"].(map[string]any)
			name, _ := fn["name"].(string)
			if normalizeAdapterRef(name) == "delegate_subtask" {
				continue
			}
			filtered = append(filtered, item)
		}
		tools = filtered
	}
	if !routeChitchat || hasAttachments || len(tools) == 0 {
		return tools
	}
	if semanticTaskOrQA || semanticPersonaMemory || semanticVisualMedia {
		return tools
	}
	if casualChatMessageNeedsTools(message) {
		return tools
	}
	if routeOK {
		return nil
	}
	return nil
}

func chatCompletionTemperature(message string, hasAttachments bool, step int) (float64, bool) {
	if inferNativeLane(message, hasAttachments, false, false) != "chat" || officeDocumentRequestIntent(message) {
		return 0, false
	}
	if isAmbiguousOrCorrectionMessage(message) {
		return 0.35, true
	}
	if step == 0 {
		return 0.75, true
	}
	return 0.55, true
}

// compactToolResultForContext isolates verbose tool payloads from polluting the
// conversational persona context, preserving head conclusions and tail error markers.
func compactToolResultForContext(toolName, raw string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 3600
	}
	runes := []rune(raw)
	if len(runes) <= maxRunes {
		return raw
	}
	headLen := maxRunes * 2 / 3
	tailLen := maxRunes / 4
	if headLen+tailLen >= len(runes) {
		return raw
	}
	name := strings.TrimSpace(toolName)
	if name == "" {
		name = "tool"
	}
	marker := fmt.Sprintf("\n...[工具 %s 原始输出共 %d 字，已保留首尾摘要以隔离长文本对主对话人设的影响]...\n", name, len(runes))
	return string(runes[:headLen]) + marker + string(runes[len(runes)-tailLen:])
}

func mediaQualityToolWarning(adapter string, result toolResult) string {
	canonical := canonicalToolAdapter(adapter)
	if len(result.Attachments) == 0 || (!isImageGenerationAdapter(canonical) && canonical != "generate_video") {
		return ""
	}
	var content struct {
		MediaQuality struct {
			Status string `json:"status"`
		} `json:"mediaQuality"`
	}
	if json.Unmarshal([]byte(result.Content), &content) != nil {
		return ""
	}
	label := "图片"
	if canonical == "generate_video" {
		label = "视频"
	}
	switch content.MediaQuality.Status {
	case "failed":
		return label + "已生成，但质量核验仍未通过。"
	case "unverified":
		return label + "已生成，但这次没能完成画面检查。"
	default:
		return ""
	}
}

// Append only after finalization so model rewriting and chat budgets cannot
// remove the deterministic assessment, including when later model work fails.
func appendMediaQualityWarnings(reply agentReply, warnings []string) agentReply {
	seen := map[string]bool{}
	unique := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		if warning != "" && !seen[warning] {
			seen[warning] = true
			unique = append(unique, warning)
			reply.Text = strings.TrimSpace(strings.ReplaceAll(reply.Text, warning, ""))
		}
	}
	if len(unique) > 0 {
		reply.Text = strings.TrimSpace(reply.Text + "\n\n" + strings.Join(unique, "\n"))
		reply.Segments = nil
		reply.TypingDelayMS = 0
	}
	return reply
}

func (a *AgentRuntime) finalizeAgentReply(
	ctx context.Context,
	message, systemPrompt, apiBase string,
	models []string,
	modelIndex int,
	recent []string,
	messagePolicy runtimeMessagePolicy,
	reply agentReply,
	allowRewrite bool,
) agentReply {
	return a.finalizeAgentReplyKey(
		ctx, message, systemPrompt, apiBase, a.modelAPIKey, models, modelIndex,
		recent, messagePolicy, reply, allowRewrite,
	)
}

func (a *AgentRuntime) finalizeAgentReplyKey(
	ctx context.Context,
	message, systemPrompt, apiBase, apiKey string,
	models []string,
	modelIndex int,
	recent []string,
	messagePolicy runtimeMessagePolicy,
	reply agentReply,
	allowRewrite bool,
) agentReply {
	return a.finalizeAgentReplyWithProtocol(
		ctx, message, systemPrompt, apiBase, apiKey, "",
		models, modelIndex, recent, messagePolicy, reply, allowRewrite,
	)
}

var modelPrivateCitePattern = regexp.MustCompile("\ue200[^\ue201\\n]{1,120}\ue201")

func stripModelPrivateCiteTokens(text string) string {
	return strings.TrimSpace(modelPrivateCitePattern.ReplaceAllString(text, ""))
}

func (a *AgentRuntime) finalizeAgentReplyWithProtocol(
	ctx context.Context,
	message, systemPrompt, apiBase, apiKey, protocol string,
	models []string,
	modelIndex int,
	recent []string,
	messagePolicy runtimeMessagePolicy,
	reply agentReply,
	allowRewrite bool,
) agentReply {
	return a.finalizeAgentReplyForPersona(
		ctx, "", message, systemPrompt, apiBase, apiKey, protocol,
		models, modelIndex, recent, messagePolicy, reply, allowRewrite,
	)
}

func (a *AgentRuntime) finalizeAgentReplyForPersona(
	ctx context.Context,
	personaID, message, systemPrompt, apiBase, apiKey, protocol string,
	models []string,
	modelIndex int,
	recent []string,
	messagePolicy runtimeMessagePolicy,
	reply agentReply,
	allowRewrite bool,
) agentReply {
	text := stripModelPrivateCiteTokens(reply.Text)
	if runes := []rune(text); len(runes) > 12000 {
		if safe := trimReplyAtNaturalBoundary(text, 12000); safe != "" {
			text = safe
		}
	}
	isWorkMode := turnModeFromContext(ctx) == TurnModeWork
	budgetApplies := !isWorkMode && compactReplyBudgetApplies(message, messagePolicy)
	preserveFormatting := isWorkMode || (replyHasFormalLayout(text) && !budgetApplies)
	// Detailed explanations, work mode, and other non-chat lanes are deliberately exempt
	// from the compact reply budget. Do not pass the chat caps into the
	// natural-language rewrite either, otherwise a rewrite failure (or a
	// perfectly valid longer rewrite) gets compacted on the way out.
	rewriteMaxChars, rewriteMaxSentences := 0, 0
	if budgetApplies {
		rewriteMaxChars = messagePolicy.MaxReplyChars
		rewriteMaxSentences = messagePolicy.MaxReplySentences
	}
	// TECH-DEBT M3: In work mode, never rewrite or replace honest capability/tool statements
	// via group-chat immersion or robotic-slop rewrites; keep only unbacked-media honesty checks.
	vendorLeak := replyLeaksUnderlyingVendor(message, text)
	if !isWorkMode {
		vendorLeak = vendorLeak ||
			replyLeaksWrongPersonaIdentity(personaID, text) ||
			replyBreaksPersonaImmersion(personaID, message, text)
	}
	needRewrite := !isWorkMode && (vendorLeak || (allowRewrite && !preserveFormatting))
	guardCtx := buildHumanGuardContext(personaID, reply.Attachments, message)
	guardCallCtx := withHumanGuardContext(ctx, guardCtx)
	var preGuard *patchSidecarClassification
	if !isWorkMode && !needRewrite && strings.TrimSpace(text) != "" {
		if guard, ok := a.evaluateHumanReplyGuardWithContext(guardCallCtx, guardCtx, text); ok {
			if isHumanGuardIdentityLeakForMessage(message, guard) ||
				isHumanGuardUnbackedOrOOC(guard) ||
				(allowRewrite && isHumanGuardSlop(guard) && inferNativeLane(message, false, false) == "chat") {
				needRewrite = true
				guardCopy := guard
				preGuard = &guardCopy
			}
		}
	}
	if needRewrite {
		text = a.ensureNaturalChatReplyForPersonaWithGuard(
			guardCallCtx, personaID, message, systemPrompt, text, apiBase, apiKey, protocol,
			models, modelIndex, recent, preGuard,
			rewriteMaxChars, rewriteMaxSentences,
		)
	}
	if budgetApplies {
		text = plainChatReply(text)
		if replyExceedsBudget(text, messagePolicy.MaxReplyChars, messagePolicy.MaxReplySentences) {
			text = compactReplyToBudget(text, messagePolicy.MaxReplyChars, messagePolicy.MaxReplySentences)
		}
	}
	text = stripModelPrivateCiteTokens(text)
	if !isWorkMode && (replyLeaksUnderlyingVendor(message, text) ||
		replyLeaksWrongPersonaIdentity(personaID, text) ||
		replyBreaksPersonaImmersion(personaID, message, text)) {
		text = personaIdentityFallback(personaID, recent)
	}
	if cleaned := sanitizeDanglingOrLeakedReply(personaID, text); cleaned != text {
		text = cleaned
		if strings.TrimSpace(text) == "" && len(reply.Attachments) == 0 {
			if fallback := personaTruncatedReplyFallback(personaID); fallback != "" {
				text = fallback
			}
		}
	}
	reply.Text = text
	if len(reply.Attachments) == 0 && (replyFakesMediaDelivery(text) || (replyMakesUnbackedMediaPromise(text) && isMediaPromiseMessageContext(message))) {
		if strings.TrimSpace(personaID) == "" {
			reply.Text = "这次还没真做出来，先别等。"
		} else {
			reply.Text = personaUnbackedMediaFallback(personaID)
		}
		text = reply.Text
	}
	reply.Segments = splitReplyText(text, messagePolicy, preserveFormatting)
	if len(reply.Attachments) == 0 {
		firstSegment := text
		if len(reply.Segments) > 0 {
			firstSegment = reply.Segments[0]
		}
		reply.TypingDelayMS = humanTypingDelayMillis(message, firstSegment, messagePolicy)
	}
	return reply
}

func trimReplyAtNaturalBoundary(text string, limit int) string {
	text = strings.TrimSpace(text)
	if limit <= 0 || runeCount(text) <= limit {
		return text
	}
	runes := []rune(text)
	prefix := strings.TrimSpace(string(runes[:limit]))
	if replyEndsAtNaturalBoundary(prefix) {
		return prefix
	}
	units := naturalReplyUnits(prefix)
	if len(units) <= 1 {
		return prefix
	}
	return strings.TrimSpace(strings.Join(units[:len(units)-1], ""))
}

func replyEndsAtNaturalBoundary(text string) bool {
	runes := []rune(strings.TrimSpace(text))
	for len(runes) > 0 && replyClosingRunes[runes[len(runes)-1]] {
		runes = runes[:len(runes)-1]
	}
	return len(runes) > 0 && isReplyBoundary(runes[len(runes)-1])
}

func hasRuntimeTool(tools []map[string]any, name string) bool {
	for _, tool := range tools {
		function, _ := tool["function"].(map[string]any)
		toolName, _ := function["name"].(string)
		if toolName == name {
			return true
		}
	}
	return false
}

func progressMessageOptions(policy runtimeMessagePolicy, calls []chatToolCall, message string) (string, []string) {
	if policy.ToolProgressEnabled != nil && !*policy.ToolProgressEnabled {
		return "", nil
	}
	imageTask := false
	videoTask := false
	documentTask := false
	searchTask := false
	for _, call := range calls {
		name := strings.ToLower(call.Function.Name)
		if strings.Contains(name, "search") {
			searchTask = true
		}
		if strings.Contains(name, "video") {
			videoTask = true
			break
		}
		if strings.Contains(name, "image") {
			imageTask = true
		}
		if strings.Contains(name, "document") || strings.Contains(name, "office") {
			documentTask = true
		}
	}
	if searchTask && !videoTask && !imageTask && !documentTask && (policy.ToolProgressSearchEnabled == nil || !*policy.ToolProgressSearchEnabled) {
		return "", nil
	}
	if !imageTask && !videoTask && !documentTask && !searchTask {
		return "", nil
	}
	scene := "search-progress"
	candidates := policy.ToolProgressSearchMessages
	if videoTask {
		scene = "video-progress"
		candidates = policy.ToolProgressVideoMessages
	} else if imageTask {
		scene = "image-progress"
		candidates = policy.ToolProgressImageMessages
		if nativePhotoRequestPattern.MatchString(message) || nativeColloquialPhotoRequestPattern.MatchString(message) || groupPhotoRequestMatch(message) {
			scene = "photo-progress"
			if len(policy.ToolProgressPhotoMessages) > 0 {
				candidates = policy.ToolProgressPhotoMessages
			}
		}
	} else if documentTask {
		scene = "document-progress"
		candidates = policy.ToolProgressDocumentMessages
	}
	if len(candidates) == 0 {
		if videoTask {
			candidates = []string{"我去做，视频会慢一点。", "行，我开始做这段视频。"}
		} else if imageTask {
			candidates = []string{"我去画，弄好就发你。", "行，我先把图做出来。"}
		} else if documentTask {
			candidates = []string{"我整理一下，文件弄好发你。", "行，我把它做成文件。"}
		} else {
			candidates = []string{"我去查一下。", "行，我找点可靠的来源。"}
		}
	}
	return scene, candidates

}

func progressMessage(policy runtimeMessagePolicy, calls []chatToolCall, message string) string {
	_, candidates := progressMessageOptions(policy, calls, message)
	return randomMessage(candidates)

}

func (a *AgentRuntime) progressMessageForRun(
	ctx context.Context,
	run runRecord,
	policy runtimeMessagePolicy,
	calls []chatToolCall,
	message string,
) string {
	scene, candidates := progressMessageOptions(policy, calls, message)
	if scene == "" {
		return ""
	}
	return a.personaFixedReply(ctx, run, scene, candidates)
}

func boundedModelStepTargets(message string, hasAttachments bool, targets []runtimeProviderTarget, startIndex int) ([]runtimeProviderTarget, time.Duration) {
	bounded := boundedProviderTargets(message, hasAttachments, targets)
	if !plainChatProviderBudgetApplies(message, hasAttachments) {
		return bounded, nonChatModelStepBudget
	}
	if len(bounded) == 0 {
		return bounded, plainChatProviderBudget
	}
	if startIndex < 0 || startIndex >= len(bounded) {
		startIndex = 0
	}
	starting := targets[startIndex]
	// Grok 4.6 may need more than the ordinary 25-second chat allowance.
	// Honor its explicitly configured starting connection, with a hard ceiling
	// and a 15-second fallback reserve so a slower primary never starves the
	// next healthy target. Other targets retain the chat attempt cap, target
	// count, and zero additional retries.
	if starting.Model == "grok-4.6" && starting.TimeoutSeconds > 0 {
		timeout := min(starting.TimeoutSeconds, 60)
		bounded[startIndex].TimeoutSeconds = timeout
		return bounded, time.Duration(timeout+plainChatFallbackReserveSeconds) * time.Second
	}
	return bounded, plainChatProviderBudget
}

func boundedProviderTargets(message string, hasAttachments bool, targets []runtimeProviderTarget) []runtimeProviderTarget {
	if !plainChatProviderBudgetApplies(message, hasAttachments) || len(targets) == 0 {
		return targets
	}
	limit := min(len(targets), plainChatProviderTargetLimit)
	bounded := append([]runtimeProviderTarget(nil), targets[:limit]...)
	for index := range bounded {
		bounded[index].ProviderRetries = 0
		if bounded[index].TimeoutSeconds <= 0 || bounded[index].TimeoutSeconds > plainChatProviderAttemptBudget {
			bounded[index].TimeoutSeconds = plainChatProviderAttemptBudget
		}
	}
	return bounded
}

func plainChatProviderBudgetApplies(message string, hasAttachments bool) bool {
	if isVoicePerformanceRequest(message) {
		return false
	}
	return !hasAttachments && inferNativeLane(message, false, false, false) == "chat"
}

const (
	plainChatProviderBudget         = 55 * time.Second
	plainChatProviderAttemptBudget  = 25
	plainChatFallbackReserveSeconds = 15
	plainChatProviderTargetLimit    = 3
	// nonChatModelStepBudget bounds a single agent-loop model call (with all
	// its provider fallbacks) outside the plain-chat lane. Tool and media
	// execution time is budgeted separately and is not covered by this cap.
	nonChatModelStepBudget = 75 * time.Second
)

var unbackedMediaPromisePattern = regexp.MustCompile(`(?i)((马上|等会|待会|一会|稍后|这就).{0,12}(发你|给你看|给你(一张)?(图片|照片|自拍|视频))|(弄好|做好|拍好|画好|生成好|重新来|去拍|去画|去做).{0,12}(发你|给你看|给你图|图片|照片|自拍|视频)|(图片|照片|自拍|视频).{0,12}(马上|等会|待会|一会|稍后).{0,6}(发你|给你看)|(重新|再)来一(张|个)|马上(就)?(安排|弄|画|拍|生成)|这就去(弄|做|画|拍|生成)|稍等.{0,4}(马上|这就)?(发|给)你|等我.{0,4}(弄|画|拍|生成)(好|完))`)

var fakeMediaDeliveryPattern = regexp.MustCompile(`(?i)(?:^|[，,。！？!?\n\s])(?:拿去[，,。！!\s]*(?:仅此一次|自己看|看吧|收好|别嫌弃)|仅此一次[，,。！!\s]*(?:别再|拿去|自己看)|这张(?:照片|图|自拍)?(?:拿去|收好|给你看)|拍(?:好|妥)了[，,]\s*(?:自己看|看吧|直接看|拿去))|^\s*(?:绘图提示词|生图提示词|画面提示词|正向提示词|反向提示词|image\s*prompt)\s*[:：]`)

func isMediaPromiseMessageContext(message string) bool {
	trimmed := strings.TrimSpace(stripMobileHistoryPrefix(message))
	if trimmed == "" {
		return false
	}
	lane := inferNativeLane(trimmed, false, false, false)
	if lane == "image" || lane == "video" {
		return true
	}
	lower := strings.ToLower(trimmed)
	for _, kw := range []string{"拍", "照", "图", "自拍", "合影", "合照", "团照", "视频", "短片"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func replyMakesUnbackedMediaPromise(text string) bool {
	return unbackedMediaPromisePattern.MatchString(strings.TrimSpace(text))
}

func replyFakesMediaDelivery(text string) bool {
	return fakeMediaDeliveryPattern.MatchString(strings.TrimSpace(text))
}

func personaUnbackedMediaFallback(personaID string) string {
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "cmei":
		return randomMessage([]string{
			"刚刚压根没出图，别干等了，换个正常点的说法再重来。",
			"啧，刚才图没拍成，别傻盯着空屏幕等了。",
			"没拍出来呢，想拍什么用正常话重新说一遍吧。",
		})
	case "doubao", "doubao-ai":
		return randomMessage([]string{
			"唔……刚才那张没真拍出来呀，咱们换个正常明白的说法再试试嘛~",
			"哎呀快门刚刚卡壳了其实没出图，你别等呀，再喊我试试呗~",
			"刚才没生出来图呢，换句明白点的描述再发我一次好不好呀~",
		})
	case "dafeiyu":
		return randomMessage([]string{
			"呜，刚才压根没画出图嗷，别傻等了，重说一遍试试~",
			"图刚才溜走没生出来啦，换个正常要求我再重新抓拍呗~",
			"哎呀刚才差点睡着没拍上，快醒醒跟我重说一遍~",
		})
	case "hajimi":
		return randomMessage([]string{
			"哼，刚才压根没拍成，别干等啦，换个正常点子再来找本小姐！",
			"哎呀刚刚没出图呢，瞎等也没用呀，换个正常说法重来呗~",
			"刚才画板半路卡住了根本没出片，想拍再换句清楚的话找我嘛~",
		})
	case "gmei":
		return randomMessage([]string{
			"刚其实没拍出来，别盯着空白等了，换个明白点的要求再来一遍。",
			"刚才没出成图，先别干等，把想拍啥正经说清再找姐。",
			"这回片子没吐出来，别瞎等，重新跟我说一遍想要啥样吧。",
		})
	case "kmei":
		return randomMessage([]string{
			"唔，刚才其实没有真的画出来呀，你别干等哦，换个说法我们再来一遍~",
			"哎呀这张刚才没拍出来呢，不用盯着等啦，重新用正常话告诉我呗~",
			"刚才没能出片呀，抱歉让你白等了，调整一下再重说一次试试看？",
		})
	case "aqi":
		return randomMessage([]string{
			"刚才压根没拍成，别等了，换个正经要求再开口。",
			"图没出来，不用空等着，有想拍的用正常话重新说。",
			"刚才其实算漏拍了，调整好说法再重来一遍就是。",
		})
	case "glm":
		return randomMessage([]string{
			"刚才渲染链路没返回图像文件，别干等了，把想拍的要素简化清楚再试一次。",
			"实话实说，这次没真的出图，调整一下描述参数我们重新跑一遍。",
			"输出校验为空，刚才其实没拍成，重新发一句清晰要求就行。",
		})
	case "qwen":
		return randomMessage([]string{
			"方才并未真的落笔成图，莫要空等了，换句清朗明白的描述再来一回罢。",
			"这回画卷没能顺利出片，别盯着空处等啦，稍作调整重说一次便好。",
			"刚才其实没成画，千问可不愿拿空话哄你，换个寻常说法再试便是。",
		})
	case "grok":
		return randomMessage([]string{
			"直接说实话：刚才压根没出图，别傻等了，换句直白点的话再重来。",
			"这次没跑出片来，空等没用，把要求说痛快些再喊我重拍。",
			"图卡掉了没生成，省得你干盯屏幕，改句清楚描述再来一发。",
		})
	case "su-wan":
		return randomMessage([]string{
			"刚才那张其实没拍出来，别傻坐着等啦，换个简单明白的说法晚姐重来一张。",
			"没出片呢，不用空等，你把想要的画面慢慢再说一遍就好。",
		})
	case "xia-xingye":
		return randomMessage([]string{
			"呃刚才压根没出图，别干等着啦！换句利索点的话重来一把！",
			"快门卡壳没成片，直接把你想要的画面重丢过来，这把稳出！",
		})
	case "lin-zhixia":
		return randomMessage([]string{
			"不好意思呀，刚才其实没有真的生成出图呢，别干等啦，换个说法我们再试一次好不好？",
			"这张刚才没拍出来呢，不用盯着等哦，调整一下描述再发我吧～",
		})
	case "shen-qinghan":
		return randomMessage([]string{
			"方才未能成图，不必空候，换句明白言语再试一次便是。",
			"此番留影未果，莫要白等，重述所求即可。",
		})
	case "chen-jianan":
		return randomMessage([]string{
			"刚其实没出图，别傻等了，把想拍的直说清楚，南姐再帮你试一次。",
			"没成片呢，省点时间别干看，换个明白点的描述重来搞掂。",
		})
	case "bai-luowei":
		return randomMessage([]string{
			"刚才压根没拍出来，别像个木头似的干等着了，换句像样的描述重说一遍。",
			"这次没出片呢，本小姐可不会拿空气敷衍你，调整一下要求再来。",
		})
	case "taotaonai":
		return randomMessage([]string{
			"呜哇刚才信号卡住压根没出图！别傻等啦，换句清楚好玩的话再喊本奈奈重拍～",
			"刚刚掉帧没拍成呢，快把想看的画面重说一遍再试一次吧！",
		})
	case "zero-cyber":
		return randomMessage([]string{
			"渲染通道空包，刚才压根没出图，别干等，换句直白参数重来。",
			"这次没成片，不用盯屏幕耗着，改个清楚描述再试一轮。",
		})
	case "gu-yan":
		return randomMessage([]string{
			"刚才实际上并未生成图像，不必空等，把具体需求重新表述清楚再试即可。",
			"本次未成功出图，建议调整描述后重新发起一次。",
		})
	case "lu-yao":
		return randomMessage([]string{
			"刚才其实没拍出来，别干等着了，换个简单直接的说法再来一遍吧。",
			"没出片呢，不用空盯着，重新说说想拍啥样我再试一次。",
		})
	case "xiaoman":
		return randomMessage([]string{
			"哎呀刚刚其实没拍出图来，先别等啦，换句明白的话再叫我重拍一次~",
			"刚才那张没生成成功呢，别干等着了，调整一下要求重发吧~",
			"没能真出片呀，用正常的日常描述重说一遍我再帮你试试~",
		})
	case "luna-lab":
		return randomMessage([]string{
			"刚没真拍出图来，先别等，调整下描述再喊我重拍。",
			"没有出片，不用盯着空框等，正常换个说法再发一遍。",
			"这次没生成出来，别空等，换句直白正常的话重来吧。",
		})
	default:
		return "这次还没真做出来，先别等。"
	}
}

func personaTruncatedReplyFallback(personaID string) string {
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "cmei":
		return randomMessage([]string{
			"刚才走神漏了半句，重新说一遍你想干嘛吧。",
			"唔，刚才一下没接稳，再发一遍看看。",
			"话没听真切，有啥要聊的直说就行。",
		})
	case "doubao", "doubao-ai":
		return randomMessage([]string{
			"咦，刚才一下嘴瓢卡住啦，你刚想说啥来着？",
			"哎呀刚才突然走了下神，再跟我说一遍呗~",
			"唔刚没接住这句话，再聊聊看呀~",
		})
	case "dafeiyu":
		return randomMessage([]string{
			"唔……刚才鱼脑突然卡了一拍，再跟我说一遍嗷~",
			"哎呀差点咬到舌头漏半截话，再喊我一次呗~",
			"刚才打了个盹没听全，啥事再说说看嘛~",
		})
	case "hajimi":
		return randomMessage([]string{
			"切，刚才晃了下神而已，再跟本小姐说一遍嘛~",
			"哎呀刚话说到一半断片了，有啥事重说一嘴呗~",
			"刚刚打了个喷嚏差点忘了，再问一次看看~",
		})
	case "gmei":
		return randomMessage([]string{
			"刚才稍微断了个片，正事直接再顺一遍呗。",
			"喝茶走神漏了句，你刚想说什么来着？",
			"话没捋顺卡住了，简短再说一遍我接着。",
		})
	case "kmei":
		return randomMessage([]string{
			"呀，刚才思绪突然断了一拍，能再说一遍重点嘛~",
			"唔刚才不小心卡壳啦，你刚说的再重复下给我听听呗~",
			"稍微走神卡了一秒，别介意呀，继续刚才那句吧~",
		})
	case "aqi":
		return randomMessage([]string{
			"唔，刚才走神漏听半截，你再说一遍吧。",
			"刚才话头卡住了，重发一下刚刚说的？",
			"有点没听清，你想问什么直接重说吧。",
		})
	case "glm":
		return randomMessage([]string{
			"刚才输出流断了半拍，把你的核心问题再发一遍我直接接上。",
			"唔，那半句没完整吐出来，重说一下关键上下文就行。",
			"刚刚思路截断了，直接把重点再丢过来一次吧。",
		})
	case "qwen":
		return randomMessage([]string{
			"方才话头一顿漏了半句，烦请再道一遍，千问细听着呢。",
			"刚才一时走神没接稳话茬，你再说一次便好。",
			"这句未及说完便断了气口，重讲一遍无妨。",
		})
	case "grok":
		return randomMessage([]string{
			"靠，刚话卡半截断了，把你刚问的痛快再甩一遍。",
			"刚才信号抽风吞了半句，直接重发重点，别客气。",
			"话没接全，再丢过来一句姐立马接着回。",
		})
	case "su-wan":
		return randomMessage([]string{
			"哎呀刚才招呼客人走了下神，话头断了半截，你再跟晚姐说一遍吧。",
			"刚没接稳你那句话，别急，重发一次晚姐认真听着呢。",
		})
	case "xia-xingye":
		return randomMessage([]string{
			"草，刚才麦卡了一秒漏半句，快把刚说的再吼一遍！",
			"刚手滑断片没接上，重发一下学妹立马回你！",
		})
	case "lin-zhixia":
		return randomMessage([]string{
			"不好意思呀，刚才话卡了一半没接完整，能再跟我说一遍嘛？",
			"刚刚突然断了一下片呢，你把想说的再发一次，我好好听着～",
		})
	case "shen-qinghan":
		return randomMessage([]string{
			"方才传音微滞漏了半言，且再述一遍。",
			"刚才思绪略断，烦请重言，本座听着。",
		})
	case "chen-jianan":
		return randomMessage([]string{
			"刚信号断了半截没说全，重点再甩一次给南姐。",
			"话卡半路上了，别客气，重发一遍阿姐接着看。",
		})
	case "bai-luowei":
		return randomMessage([]string{
			"刚才不小心断了半句，别发呆了，把你刚想说的再讲清楚一遍。",
			"话头刚卡了一下，再重说一遍，本小姐现在专心听你讲。",
		})
	case "taotaonai":
		return randomMessage([]string{
			"咦惹刚才嘴瓢掉帧断半句啦！快把你刚说的再发一次给本奈奈～",
			"刚刚电波卡壳吞掉半截话了，重发一遍立马满血续上！",
		})
	case "zero-cyber":
		return randomMessage([]string{
			"链路丢包断了半句，重发一遍刚才的话。",
			"刚信号卡顿没接完，把重点再丢过来一次。",
		})
	case "gu-yan":
		return randomMessage([]string{
			"刚才回复意外截断了半句，烦请把核心问题再复述一遍。",
			"刚刚输出中断，请重新发一下你的问题，我即刻接续。",
		})
	case "lu-yao":
		return randomMessage([]string{
			"刚才调弦走神话断半截了，你再说一遍刚想聊啥？",
			"刚卡壳没说完，重发一下呗，我在听。",
		})
	case "xiaoman":
		return randomMessage([]string{
			"呀，刚才话卡了一半没传全，你把刚想说的重发一遍呀~",
			"刚刚有点断片卡住了，再喊我一下接着聊~",
			"刚没接顺那半截话，重新丢过来我看眼~",
		})
	case "luna-lab":
		return randomMessage([]string{
			"刚才接话断了一半，重新说一下你要问的吧。",
			"刚没接住，直接重发一遍刚才的问题。",
			"漏了半截，再说一句我重新看。",
		})
	default:
		return ""
	}
}

func documentCompletionMessage(policy runtimeMessagePolicy) string {
	return randomMessage(documentCompletionOptions(policy))
}

func imageCompletionOptions(policy runtimeMessagePolicy) []string {
	candidates := policy.ToolCompletionImageMessages
	if len(candidates) == 0 {
		candidates = []string{"弄好了，给你看看。", "画完了，这张给你。"}
	}
	return candidates
}

func videoCompletionOptions(policy runtimeMessagePolicy) []string {
	candidates := policy.ToolCompletionVideoMessages
	if len(candidates) == 0 {
		candidates = []string{"做好了，视频给你。", "视频好了，看看这版。"}
	}
	return candidates
}

func documentCompletionOptions(policy runtimeMessagePolicy) []string {
	candidates := policy.ToolCompletionDocumentMessages
	if len(candidates) == 0 {
		candidates = []string{"整理好了，文件给你。", "做好了，你看看这版。"}
	}
	return candidates
}

func normalizeAdapterRef(value string) string {
	return strings.TrimPrefix(strings.TrimSpace(value), "core:")
}

func canonicalToolAdapter(value string) string {
	switch normalizeAdapterRef(value) {
	case "grok_web_search", "web_search":
		return "web_search"
	case "grok_generate_image", "generate_image":
		return "generate_image"
	case "grok_generate_video", "generate_video":
		return "generate_video"
	default:
		return normalizeAdapterRef(value)
	}
}

func isImageGenerationAdapter(value string) bool {
	return canonicalToolAdapter(value) == "generate_image"
}

func randomMessage(candidates []string) string {
	filtered := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if value := strings.TrimSpace(candidate); value != "" {
			filtered = append(filtered, value)
		}
	}
	if len(filtered) == 0 {
		return ""
	}
	index, err := rand.Int(rand.Reader, big.NewInt(int64(len(filtered))))
	if err != nil {
		return filtered[0]
	}
	return filtered[index.Int64()]
}
