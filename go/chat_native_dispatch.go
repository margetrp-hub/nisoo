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

	"erdai-agent-core/internal/textguard"
	"erdai-agent-core/internal/workbench"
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
	if !localAssistantRequest(r) || !filepath.IsAbs(a.configStore.dbPath) {
		return &coreAPIError{
			status:  http.StatusForbidden,
			code:    "local_only",
			message: "原生编程助手仅允许在本机工作区或已配对的本机回环执行。",
		}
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
	if !isKnownLocalAssistant(r.Context(), a, agent) || agent == "" {
		return coreInvalid("原生助手仅支持 codex、dsh 或已验证的 ACP 助手清单")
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
	if cfg == nil && (agent == "codex" || agent == "dsh" || (agent != "antigravity" && agent != "workbuddy" && agent != "claude" && agent != "gemini" && (!hasManifest || manifest.Protocol != "acp_stdio"))) {
		return &coreAPIError{
			status:  http.StatusPreconditionFailed,
			code:    "native_assistant_unconfigured",
			message: fmt.Sprintf("本机 %s 连接尚未保存，请先在「设置 → 工具连接 → 原生助手」填写本机端口并保存。", strings.ToUpper(agent)),
		}
	}

	// Evaluate project_client_grants BEFORE loading project rules/assets or mounting workDir.
	// Fail closed on DB errors or revoked grants, and require an explicit grant for context/mount.
	var ctxParts []string
	var projectCtxParts []string
	ctxParts = append(ctxParts, question)
	sharedCount := 0
	workDir := ""
	allowWorkspaceWrite := false
	if projID := strings.TrimSpace(req.ProjectID); projID != "" {
		grants, gErr := a.listProjectGrants(r.Context(), projID)
		if gErr != nil {
			return gErr
		}
		hasGrant := false
		revoked := false
		for _, g := range grants {
			if strings.ToLower(strings.TrimSpace(g.ClientID)) == agent {
				switch g.AccessMode {
				case "revoked":
					revoked = true
				case "candidate_write":
					hasGrant = true
					allowWorkspaceWrite = true
				case "readonly":
					hasGrant = true
				}
			}
		}
		if revoked {
			return &coreAPIError{
				status:  http.StatusForbidden,
				code:    "project_access_revoked",
				message: "该助手对此项目的访问权限已被撤销，已阻止读取项目规则或挂载目录。",
			}
		}
		if hasGrant {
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
				if rootPath := strings.TrimSpace(proj.RootPath); rootPath != "" {
					if validRoot, vErr := workbench.ValidateExternalWorkspaceDir(rootPath); vErr == nil {
						workDir = validRoot
					}
				}
			}
		} else {
			allowWorkspaceWrite = false
		}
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
	composedPrompt := strings.Join(ctxParts, "\n\n")
	obsDoneAt := time.Now().UTC()
	home := filepath.Join(filepath.Dir(a.configStore.dbPath), "native", agent, fmt.Sprintf("chat-%x", sha256.Sum256([]byte(scopeKey))))
	threadID := strings.TrimSpace(req.ThreadID)
	if req.NewThread {
		threadID = ""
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

	// Persist Write-Intent BEFORE dispatching to external CLI / ACP runner.
	intent, isDuplicate, intentErr := a.prepareNativeDispatchIntent(r.Context(), nativeDispatchIntent{
		IntentID:     strings.TrimSpace(req.IntentID),
		WorkID:       strings.TrimSpace(req.WorkID),
		SessionID:    strings.TrimSpace(req.SessionID),
		ExecutorID:   "local_core",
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

	startedAt := time.Now().UTC()
	_ = a.updateNativeDispatchIntentState(r.Context(), intent.IntentID, "dispatched", threadID, "", "")
	var receipt runner.AssistantReceipt
	switch agent {
	case "dsh":
		if cfg == nil {
			return &coreAPIError{
				status:  http.StatusPreconditionFailed,
				code:    "native_assistant_unconfigured",
				message: "本机 DSH 连接尚未保存，请先填写本机端口并保存。",
			}
		}
		receipt = cfg.AskDSHStream(r.Context(), workDir, home, threadID, []string{composedPrompt}, hooks)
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
	if receipt.State == "failed" {
		finalIntentState = "failed"
	} else if receipt.State == "cancelled" || receipt.State == "local_stopped" {
		finalIntentState = "cancelled"
	}

	// Persist dual-track command receipt (never rewritten by persona style prompt).
	rCmd, boundedOut, truncated := sanitizeCommandReceipt(fmt.Sprintf("%s turn (thread=%s)", agent, receipt.Thread), receipt.Reply)
	exitCode := any("unknown")
	if receipt.State == "completed" {
		exitCode = 0
	} else if receipt.State == "failed" {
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
			"agent":             agent,
			"device":            "local_core",
			"intentId":          intent.IntentID,
			"contextMode":       contextMode,
			"redactedCommand":   rCmd,
			"thread":            receipt.Thread,
			"turn":              receipt.Turn,
			"handoffFromThread": strings.TrimSpace(req.HandoffFromThread),
			"sharedItemsCount":  sharedCount,
			"startedAt":         startedAt.Format(time.RFC3339),
			"finishedAt":        finishedAt.Format(time.RFC3339),
			"exitCode":          exitCode,
			"output":            boundedOut,
			"truncated":         truncated,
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

	// Record user + assistant turn in companion session if provided.
	if sessID := strings.TrimSpace(req.SessionID); sessID != "" {
		_, _ = a.configStore.appendCompanionMessage(sessID, "user", question, "", nil, nil, nil, "")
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
