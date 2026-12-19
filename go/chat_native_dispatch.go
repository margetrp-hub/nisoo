package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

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
		"includeConfirmedResults", "newThread", "threadId", "handoffFromThread", "workId",
	), "chat native turn", &req); err != nil {
		return err
	}
	agent := strings.ToLower(strings.TrimSpace(req.Agent))
	manifest, hasManifest := a.lookupAdapterManifest(r.Context(), agent)
	if !isKnownLocalAssistant(r.Context(), a, agent) || agent == "" {
		return coreInvalid("原生助手仅支持 codex、dsh 或已验证的 ACP 助手清单")
	}
	question := strings.TrimSpace(req.Question)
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
	if cfg == nil && agent != "antigravity" && agent != "workbuddy" && agent != "claude" && agent != "gemini" && (!hasManifest || manifest.Protocol != "acp_stdio") {
		return &coreAPIError{
			status:  http.StatusPreconditionFailed,
			code:    "native_assistant_unconfigured",
			message: fmt.Sprintf("本机 %s 连接尚未保存，请先在「设置 → 工具连接 → 原生助手」填写本机端口并保存。", strings.ToUpper(agent)),
		}
	}

	// Assemble strictly scoped project context (rules & confirmed results ONLY — never private persona chats).
	var ctxParts []string
	ctxParts = append(ctxParts, question)
	sharedCount := 0
	if projID := strings.TrimSpace(req.ProjectID); projID != "" && (req.IncludeProjectRules || req.IncludeConfirmedResults) {
		var projName, rulesMD string
		if err := a.configStore.db.QueryRowContext(r.Context(),
			`SELECT name, rules_markdown FROM workspace_projects WHERE id=?`, projID).Scan(&projName, &rulesMD); err == nil {
			if req.IncludeProjectRules && strings.TrimSpace(rulesMD) != "" {
				ctxParts = append(ctxParts, "【项目规则 · "+projName+"】\n"+truncateRunes(strings.TrimSpace(rulesMD), 1600))
				sharedCount++
			}
			if req.IncludeConfirmedResults {
				rows, qErr := a.configStore.db.QueryContext(r.Context(),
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
						ctxParts = append(ctxParts, "【已确认项目成果】\n"+strings.Join(confirmed, "\n"))
					}
				}
			}
		}
	}
	composedPrompt := strings.Join(ctxParts, "\n\n")

	scopeKey := strings.TrimSpace(req.SessionID)
	if scopeKey == "" {
		scopeKey = "default-chat"
	}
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

	// Resolve optional authorized project root directory for real workspace mounting.
	workDir := ""
	allowWorkspaceWrite := false
	if projID := strings.TrimSpace(req.ProjectID); projID != "" {
		if proj, ok, _ := a.getWorkspaceProject(r.Context(), projID); ok && filepath.IsAbs(strings.TrimSpace(proj.RootPath)) {
			if info, statErr := os.Stat(strings.TrimSpace(proj.RootPath)); statErr == nil && info.IsDir() {
				revoked := false
				if grants, gErr := a.listProjectGrants(r.Context(), projID); gErr == nil {
					for _, g := range grants {
						if strings.EqualFold(strings.TrimSpace(g.ClientID), agent) {
							if g.AccessMode == "revoked" {
								revoked = true
							} else if g.AccessMode == "candidate_write" {
								allowWorkspaceWrite = true
							}
						}
					}
				}
				if !revoked {
					workDir = strings.TrimSpace(proj.RootPath)
				}
			}
		}
	}

	diffSeq := 1
	streamedDelta := false
	hooks := runner.ACPStreamHooks{
		OnEvent: func(ev runner.ACPStreamEvent) {
			switch ev.Kind {
			case "delta":
				streamedDelta = true
				emitSSE("delta", map[string]any{"agent": agent, "text": ev.Text})
			case "diff":
				diffSeq++
				evKey, _ := randomID("ndiff")
				patch := ev.Patch
				summaryOnly := len(patch) > 4096
				if summaryOnly {
					patch = patch[:4096] + "\n... [超长差异已折叠为摘要]"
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
			emitSSE("receipt", rec)
			timer := time.NewTimer(5 * time.Minute)
			defer timer.Stop()
			select {
			case state := <-ch:
				return state == "approved"
			case <-timer.C:
				return false
			case <-ctx.Done():
				return false
			}
		},
	}

	startedAt := time.Now().UTC()
	var receipt runner.AssistantReceipt
	switch agent {
	case "dsh":
		receipt = cfg.AskDSHStream(r.Context(), workDir, home, threadID, []string{composedPrompt}, hooks)
		if receipt.Reply != "" && !streamedDelta {
			emitSSE("delta", map[string]any{"agent": agent, "text": receipt.Reply})
		}
	case "codex":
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
