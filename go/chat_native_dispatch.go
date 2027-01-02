package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nisoo-core/internal/textguard"
	"nisoo-core/internal/workbench"
	"nisoo/runner"
)

const chatNativeTurnPath = "/api/v1/chat/native-turn"

type chatNativeTurnRequest struct {
	SessionID               string `json:"sessionId"`
	Agent                   string `json:"agent"` // codex | dsh
	Question                string `json:"question"`
	ProjectID               string `json:"projectId"`
	IncludeProjectRules     bool   `json:"includeProjectRules"`
	IncludeConfirmedResults bool   `json:"includeConfirmedResults"`
	NewThread               bool   `json:"newThread"`
	ThreadID                string `json:"threadId"`
	HandoffFromThread       string `json:"handoffFromThread"`
	WorkID                  string `json:"workId"`
	IntentID                string `json:"intentId"`
}

func (a *AgentRuntime) handleChatNativeTurn(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var req chatNativeTurnRequest
	if _, err := decodeCoreObject(r, coreFieldSet(
		"sessionId", "agent", "question", "projectId", "includeProjectRules",
		"includeConfirmedResults", "newThread", "threadId", "handoffFromThread", "workId", "intentId",
	), "chat native turn", &req); err != nil {
		return err
	}
	reqStart := time.Now().UTC()
	agent := strings.ToLower(strings.TrimSpace(req.Agent))
	manifest, hasManifest := a.lookupAdapterManifest(r.Context(), agent)
	isNativeBot := agent == "muse" || (hasManifest && manifest.Kind == "native_bot")
	if !isNativeBot && (!localAssistantRequest(r) || !filepath.IsAbs(a.configStore.dbPath)) {
		return &coreAPIError{
			status:  http.StatusForbidden,
			code:    "local_only",
			message: "原生编程助手仅允许在本机工作区或已配对的本机回环执行。",
		}
	}
	if (!isNativeBot && !isKnownLocalAssistant(r.Context(), a, agent)) || agent == "" {
		return coreInvalid("原生助手仅支持 codex、dsh、muse 或已验证的 ACP 助手清单")
	}
	question := strings.TrimSpace(textguard.NeutralizeControlTags(req.Question))
	if question == "" || len([]rune(question)) > 4000 || sensitiveWorkText(question) {
		return coreInvalid("问题为空、超过 4000 字或可能包含凭据，已阻止发送。")
	}

	// Enforce A34: if resuming an existing thread on an adapter without resume capability, fail closed while preserving draft.
	if strings.TrimSpace(req.ThreadID) != "" && !req.NewThread && hasManifest && !manifestHasCapability(manifest, "thread_resume") {
		return &coreAPIError{
			status:  http.StatusConflict,
			code:    "resume_unsupported",
			message: fmt.Sprintf("助手 %s 当前未声明多轮恢复能力，已保留原会话与草稿，请开启新线程继续。", manifest.DisplayName),
		}
	}

	cfg, _ := a.localProvider(r, agent)
	if !isNativeBot && cfg == nil && (agent == "codex" || agent == "dsh" || (agent != "antigravity" && agent != "workbuddy" && agent != "claude" && agent != "gemini" && (!hasManifest || manifest.Protocol != "acp_stdio"))) {
		return &coreAPIError{
			status:  http.StatusPreconditionFailed,
			code:    "native_assistant_unconfigured",
			message: fmt.Sprintf("本机 %s 连接尚未保存，请先在「设置 → 官方账号」完成检测或配置。", strings.ToUpper(agent)),
		}
	}

	// TECH-DEBT E6: evaluate unified server-side governance policy (persona + manifest + project grant)
	// BEFORE loading project rules/assets, brain index, or mounting workDir.
	gov, govErr := a.resolvePartnerGovernancePolicy(r.Context(), req.SessionID, "", agent, req.ProjectID)
	if govErr != nil {
		return govErr
	}
	if gov.Revoked {
		return &coreAPIError{
			status:  http.StatusForbidden,
			code:    "project_access_revoked",
			message: "该助手对此项目的访问权限已被撤销，已阻止读取项目规则或挂载目录。",
		}
	}

	var ctxParts []string
	var projectCtxParts []string
	ctxParts = append(ctxParts, question)
	sharedCount := 0
	workDir := ""
	allowWorkspaceWrite := gov.AllowWorkspaceWrite
	if projID := strings.TrimSpace(gov.ProjectID); projID != "" && gov.AllowProjectMemory {
		proj, ok, pErr := a.getWorkspaceProject(r.Context(), projID)
		if pErr != nil {
			return pErr
		}
		if ok {
			if req.IncludeProjectRules && strings.TrimSpace(proj.RulesMarkdown) != "" {
				projectCtxParts = append(projectCtxParts, "【项目规则 · "+proj.Name+"】\n"+truncateRunes(strings.TrimSpace(proj.RulesMarkdown), 1600))
				sharedCount++
			}
			if req.IncludeConfirmedResults {
				rows, qErr := a.configStore.readOrPrimaryDB().QueryContext(r.Context(),
					`SELECT title, content FROM project_candidate_assets WHERE project_id=? AND status='confirmed' ORDER BY updated_at DESC LIMIT 5`, projID)
				if qErr == nil {
					var confirmed []string
					for rows.Next() {
						var title, content string
						if rows.Scan(&title, &content) == nil {
							confirmed = append(confirmed, "- "+title+": "+truncateRunes(strings.TrimSpace(content), 300))
							sharedCount++
						}
					}
					rows.Close()
					if len(confirmed) > 0 {
						projectCtxParts = append(projectCtxParts, "【已确认项目成果】\n"+strings.Join(confirmed, "\n"))
					}
				}
			}
			if gov.ProjectRootDir != "" {
				workDir = gov.ProjectRootDir
			} else if rootPath := strings.TrimSpace(proj.RootPath); rootPath != "" {
				if validRoot, vErr := workbench.ValidateExternalWorkspaceDir(rootPath); vErr == nil {
					workDir = validRoot
				}
			}
		}
	} else {
		allowWorkspaceWrite = false
	}

	scopeKey := strings.TrimSpace(req.SessionID)
	if scopeKey == "" {
		scopeKey = "default-chat"
	}
	contextMode := "empty"
	if len(projectCtxParts) > 0 {
		rawProjCtx := strings.Join(projectCtxParts, "\n\n")
		ctxScopeKey := fmt.Sprintf("%s|%s|%s", scopeKey, agent, strings.TrimSpace(req.ProjectID))
		injectFull, mode := a.evaluateNativeContextDelta(r.Context(), ctxScopeKey, rawProjCtx, req.NewThread, time.Now().UTC())
		contextMode = mode
		if injectFull {
			ctxParts = append(ctxParts, rawProjCtx)
		} else {
			ctxParts = append(ctxParts, "【项目上下文增量提示】项目规则与已确认成果与上轮一致（已启用增量节流保护缓存）。")
		}
	}
	if gov.AllowGlobalMemory {
		if brainBlock := a.buildBrainIndexPromptBlock(r.Context()); brainBlock != "" {
			ctxParts = append(ctxParts, brainBlock)
		}
	}
	composedPrompt := strings.Join(ctxParts, "\n\n")
	obsDoneAt := time.Now().UTC()
	home := filepath.Join(filepath.Dir(a.configStore.dbPath), "native", agent, fmt.Sprintf("chat-%x", sha256.Sum256([]byte(scopeKey))))
	threadID := strings.TrimSpace(req.ThreadID)
	if req.NewThread {
		threadID = ""
	} else if threadID == "" && strings.TrimSpace(req.SessionID) != "" && a.configStore != nil {
		if meta, mErr := a.configStore.getCompanionSessionMeta(strings.TrimSpace(req.SessionID)); mErr == nil {
			if strings.EqualFold(meta.EngineID, agent) && strings.TrimSpace(meta.NativeThreadID) != "" {
				threadID = strings.TrimSpace(meta.NativeThreadID)
			}
		}
	}

	wantsSSE := strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream")
	var sseMu sync.Mutex
	var flusher http.Flusher
	if wantsSSE {
		flusher, _ = w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		if flusher != nil {
			flusher.Flush()
		}
	}
	emitSSE := func(eventName string, payload any) {
		if !wantsSSE {
			return
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return
		}
		sseMu.Lock()
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventName, raw)
		if flusher != nil {
			flusher.Flush()
		}
		sseMu.Unlock()
	}

	// Persist Write-Intent BEFORE dispatching to external CLI / ACP runner or native Bot.
	executorID := "local_core"
	if isNativeBot {
		executorID = "native_bot_" + agent
	}
	intent, isDuplicate, intentErr := a.prepareNativeDispatchIntent(r.Context(), nativeDispatchIntent{
		IntentID:     strings.TrimSpace(req.IntentID),
		WorkID:       strings.TrimSpace(req.WorkID),
		SessionID:    strings.TrimSpace(req.SessionID),
		ExecutorID:   executorID,
		AgentID:      agent,
		PromptDigest: digestPromptText(composedPrompt),
		ThreadID:     threadID,
	})
	if intentErr != nil {
		return intentErr
	}
	if isDuplicate {
		return &coreAPIError{
			status:  http.StatusConflict,
			code:    "intent_duplicate",
			message: fmt.Sprintf("意图 %s 已登记（当前状态：%s），已阻止重复派发，请先核实原执行结果。", intent.IntentID, intent.State),
		}
	}

	diffSeq := 1
	streamedDelta := false
	var firstDeltaAt time.Time
	hooks := runner.ACPStreamHooks{
		OnEvent: func(ev runner.ACPStreamEvent) {
			switch ev.Kind {
			case "delta":
				if firstDeltaAt.IsZero() {
					firstDeltaAt = time.Now().UTC()
				}
				streamedDelta = true
				a.touchNativeDispatchIntentHeartbeat(r.Context(), intent.IntentID)
				emitSSE("delta", map[string]any{"agent": agent, "text": ev.Text})
			case "diff":
				diffSeq++
				evKey, _ := randomID("ndiff")
				patch := ev.Patch
				summaryOnly := len([]rune(patch)) > 4096
				if summaryOnly {
					patch = truncateRunes(patch, 4096) + "\n... [超长差异已折叠为摘要]"
				}
				rec, err := a.upsertExecutionReceipt(r.Context(), executionReceiptRecord{
					SessionID: strings.TrimSpace(req.SessionID),
					WorkID:    strings.TrimSpace(req.WorkID),
					Source:    agent,
					EventID:   evKey,
					Seq:       diffSeq,
					Kind:      "diff_card",
					State:     "verified",
					Payload: map[string]any{
						"filePath":    ev.Path,
						"title":       ev.Title,
						"patch":       patch,
						"summaryOnly": summaryOnly,
					},
				})
				if err == nil {
					emitSSE("receipt", rec)
				}
			}
		},
		OnPermission: func(ctx context.Context, reqID, title, scope string) bool {
			evKey, _ := randomID("nappr")
			expires := time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339)
			rec, err := a.upsertExecutionReceipt(ctx, executionReceiptRecord{
				SessionID: strings.TrimSpace(req.SessionID),
				WorkID:    strings.TrimSpace(req.WorkID),
				Source:    agent,
				EventID:   evKey,
				Seq:       1,
				Kind:      "approval_card",
				State:     "pending",
				ExpiresAt: expires,
				Payload: map[string]any{
					"requestId": reqID,
					"target":    title,
					"scope":     scope,
					"agent":     agent,
				},
			})
			if err != nil {
				return false
			}
			ch := a.registerApprovalWaiter(rec.ID)
			defer a.unregisterApprovalWaiter(rec.ID)
			_ = a.updateNativeDispatchIntentState(ctx, intent.IntentID, "waiting_human", "", "", "")
			defer func() {
				_ = a.updateNativeDispatchIntentState(context.WithoutCancel(ctx), intent.IntentID, "running", "", "", "")
			}()
			emitSSE("receipt", rec)
			timer := time.NewTimer(5 * time.Minute)
			defer timer.Stop()
			settlePending := func(targetState string) {
				cleanCtx, cleanCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				defer cleanCancel()
				nowStr := mgmtNow()
				_, _ = a.configStore.db.ExecContext(cleanCtx,
					`UPDATE execution_receipts SET state=?, updated_at=?, action_version=action_version+1 WHERE id=? AND state='pending'`,
					targetState, nowStr, rec.ID)
			}
			select {
			case state := <-ch:
				return state == "approved"
			case <-timer.C:
				settlePending("expired")
				return false
			case <-ctx.Done():
				settlePending("cancelled")
				return false
			}
		},
	}

	preTurnSnapshot := a.snapshotWorkspaceForSession(r.Context(), strings.TrimSpace(req.SessionID))
	startedAt := time.Now().UTC()
	_ = a.updateNativeDispatchIntentState(r.Context(), intent.IntentID, "dispatched", threadID, "", "")
	var receipt runner.AssistantReceipt
	interactionMode := "full_session"
	deviceLabel := "local_core"
	switch agent {
	case "muse":
		deviceLabel = "vendor_muse_api"
		var museErr error
		receipt, interactionMode, museErr = a.dispatchMuseNativeBotTurn(r.Context(), strings.TrimSpace(req.SessionID), composedPrompt, threadID, emitSSE)
		if museErr != nil {
			_ = a.updateNativeDispatchIntentState(r.Context(), intent.IntentID, "failed", threadID, "", museErr.Error())
			if wantsSSE {
				emitSSE("error", map[string]any{"code": "native_bot_error", "message": museErr.Error()})
				return nil
			}
			return museErr
		}
		if receipt.Reply != "" {
			firstDeltaAt = time.Now().UTC()
			streamedDelta = true
		}
	case "dsh":
		if cfg == nil {
			return &coreAPIError{
				status:  http.StatusPreconditionFailed,
				code:    "native_assistant_unconfigured",
				message: "本机 DSH 连接尚未保存，请先填写本机端口并保存。",
			}
		}
		receipt = cfg.AskDSHStreamWithOptions(r.Context(), runner.DSHStreamOptions{
			WorkDir:             workDir,
			Home:                home,
			Thread:              threadID,
			AllowWorkspaceWrite: allowWorkspaceWrite,
			Transcript:          []string{composedPrompt},
		}, hooks)
		if receipt.Reply != "" && !streamedDelta {
			emitSSE("delta", map[string]any{"agent": agent, "text": receipt.Reply})
		}
	case "codex":
		if cfg == nil {
			return &coreAPIError{
				status:  http.StatusPreconditionFailed,
				code:    "native_assistant_unconfigured",
				message: "本机 CODEX 连接尚未保存，请先填写本机端口并保存。",
			}
		}
		receipt = cfg.AskStream(r.Context(), runner.CodexStreamOptions{
			Home:                home,
			WorkDir:             workDir,
			Thread:              threadID,
			AllowWorkspaceWrite: allowWorkspaceWrite,
			Transcript:          []string{composedPrompt},
		}, hooks)
		if receipt.Reply != "" && !streamedDelta {
			emitSSE("delta", map[string]any{"agent": agent, "text": receipt.Reply})
		}
	default:
		spec, ok := runner.BuiltinACPSpec(agent)
		if !ok && hasManifest && manifest.Protocol == "acp_stdio" && manifest.Binary != "" {
			spec = runner.ACPSpec{
				ID:              manifest.ID,
				Binary:          manifest.Binary,
				Args:            manifest.Args,
				ExpectedVersion: manifest.VersionRange,
			}
			ok = true
		}
		if !ok {
			if wantsSSE {
				emitSSE("error", map[string]any{"code": "invalid_request", "message": "该助手未配置可用的 ACP 协议规格"})
				return nil
			}
			return coreInvalid("该助手未配置可用的 ACP 协议规格")
		}
		spec.WorkDir = workDir
		spec.AllowWorkspaceWrite = allowWorkspaceWrite
		receipt = runner.AskACPStream(r.Context(), spec, home, threadID, []string{composedPrompt}, hooks)
		if receipt.State == "unsupported_capability" {
			if wantsSSE {
				emitSSE("error", map[string]any{"code": "resume_unsupported", "message": "目标 ACP 助手未开放会话恢复能力，已保留原会话与草稿。"})
				return nil
			}
			return &coreAPIError{
				status:  http.StatusConflict,
				code:    "resume_unsupported",
				message: "目标 ACP 助手未开放会话恢复能力，已保留原会话与草稿。",
			}
		}
	}
	finishedAt := time.Now().UTC()
	finalIntentState := "completed"
	switch receipt.State {
	case "failed":
		finalIntentState = "failed"
	case "waiting_external":
		finalIntentState = "running"
	case "cancelled", "local_stopped":
		finalIntentState = "cancelled"
	}

	// Persist dual-track command receipt (never rewritten by persona style prompt).
	rCmd, boundedOut, truncated := sanitizeCommandReceipt(fmt.Sprintf("%s turn (thread=%s)", agent, receipt.Thread), receipt.Reply)
	exitCode := any("unknown")
	switch receipt.State {
	case "completed":
		exitCode = 0
	case "failed":
		exitCode = 1
	}
	evID, _ := randomID("nturn")
	storedReceipt, _ := a.upsertExecutionReceipt(r.Context(), executionReceiptRecord{
		SessionID: strings.TrimSpace(req.SessionID),
		WorkID:    strings.TrimSpace(req.WorkID),
		Source:    agent,
		EventID:   evID,
		Seq:       1,
		Kind:      "command_receipt",
		State:     receipt.State,
		Payload: map[string]any{
			"agent":                agent,
			"device":               deviceLabel,
			"cloudComputerManaged": false,
			"interactionMode":      interactionMode,
			"intentId":             intent.IntentID,
			"contextMode":          contextMode,
			"redactedCommand":      rCmd,
			"thread":               receipt.Thread,
			"turn":                 receipt.Turn,
			"handoffFromThread":    strings.TrimSpace(req.HandoffFromThread),
			"sharedItemsCount":     sharedCount,
			"startedAt":            startedAt.Format(time.RFC3339),
			"finishedAt":           finishedAt.Format(time.RFC3339),
			"exitCode":             exitCode,
			"output":               boundedOut,
			"truncated":            truncated,
		},
	})
	_ = a.updateNativeDispatchIntentState(r.Context(), intent.IntentID, finalIntentState, receipt.Thread, storedReceipt.ID, "")
	feedbackDoneAt := time.Now().UTC()

	// Record six-clock telemetry for offline replay and latency regression tracking.
	infMs := int64(0)
	appMs := finishedAt.Sub(startedAt).Milliseconds()
	if !firstDeltaAt.IsZero() && !firstDeltaAt.Before(startedAt) {
		infMs = firstDeltaAt.Sub(startedAt).Milliseconds()
		appMs = finishedAt.Sub(firstDeltaAt).Milliseconds()
	}
	_ = appendSixClockRecord(a.sixClockLogPath(), sixClockRecord{
		Timestamp:     feedbackDoneAt.Format(time.RFC3339Nano),
		Agent:         agent,
		IntentID:      intent.IntentID,
		ContextMode:   contextMode,
		Outcome:       receipt.State,
		ObservationMs: obsDoneAt.Sub(reqStart).Milliseconds(),
		TransportMs:   0,
		InferenceMs:   infMs,
		DispatchMs:    startedAt.Sub(obsDoneAt).Milliseconds(),
		AppResponseMs: appMs,
		FeedbackMs:    feedbackDoneAt.Sub(finishedAt).Milliseconds(),
		TotalMs:       feedbackDoneAt.Sub(reqStart).Milliseconds(),
	})

	// Record user + assistant turn in companion session if provided, and durably bind engine + native thread ID.
	if sessID := strings.TrimSpace(req.SessionID); sessID != "" {
		_ = a.configStore.setCompanionSessionEngineThread(sessID, agent, strings.TrimSpace(receipt.Thread))
		if userMsg, mErr := a.configStore.appendCompanionMessage(sessID, "user", question, "", nil, nil, nil, ""); mErr == nil {
			_, _ = a.saveTurnCheckpoint(r.Context(), sessID, userMsg.ID, preTurnSnapshot)
		}
		replyText := strings.TrimSpace(receipt.Reply)
		if replyText == "" {
			replyText = fmt.Sprintf("[%s 状态：%s]", strings.ToUpper(agent), receipt.State)
		}
		_, _ = a.configStore.appendCompanionMessage(sessID, "assistant", replyText, "focused", nil, nil, nil, "")
	}

	donePayload := map[string]any{
		"sessionId":         strings.TrimSpace(req.SessionID),
		"agent":             agent,
		"intentId":          intent.IntentID,
		"contextMode":       contextMode,
		"state":             receipt.State,
		"thread":            receipt.Thread,
		"turn":              receipt.Turn,
		"reply":             receipt.Reply,
		"handoffFromThread": strings.TrimSpace(req.HandoffFromThread),
		"sharedItemsCount":  sharedCount,
		"receipt":           storedReceipt,
	}
	if wantsSSE {
		emitSSE("receipt", storedReceipt)
		emitSSE("done", donePayload)
		return nil
	}
	mgmtWriteData(w, http.StatusOK, donePayload)
	return nil
}
