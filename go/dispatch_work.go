package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nisoo/runner"
)

const workItemsPath = "/api/v1/work-items"

func dispatchWorkRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-dispatch-work",
		Name:           "dispatch_work",
		Description:    "将明确可判定的工作派发给独立的后台工作线程并行执行（支持 auto 自动择优、本机 Harness 如 codex/claude/gemini/dsh、bot2api 外部伙伴或只读子任务），创建独立会话与看板工作卡并在完成后写回回执。写操作在“危险先批”下自动暂停等用户批准。",
		AdapterRef:     "core:dispatch_work",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 180,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"goal": map[string]any{
					"type":        "string",
					"description": "明确、可判定的工作目标与验收口径",
				},
				"target": map[string]any{
					"type":        "string",
					"description": "目标执行体：auto（默认，自动择优）、codex、claude、gemini、opencode、cursor、grok、dsh、codync:<bot>、muse、subtask 或已注册的自定义 ACP / bot2api 伙伴 ID",
				},
				"reviewerTarget": map[string]any{
					"type":        "string",
					"description": "可选：第二只读复核模型/引擎（一写一审交叉复核，写完自动交其复核并进入等你拍板）",
				},
				"projectId": map[string]any{
					"type":        "string",
					"description": "可选绑定的本地项目 ID",
				},
				"contextHint": map[string]any{
					"type":        "string",
					"description": "可选简短任务背景或约束（禁止含密钥/凭据）",
				},
				"mode": map[string]any{
					"type":        "string",
					"enum":        []string{"propose", "write"},
					"description": "执行模式：propose（只读分析/提案，默认）或 write（允许修改工作区，自动隔离 git worktree 并锁 push，需审批）",
				},
				"useWorktree": map[string]any{
					"type":        "boolean",
					"description": "写模式下是否在独立 git worktree 隔离运行（默认 true）",
				},
				"async": map[string]any{
					"type":        "boolean",
					"description": "是否后台并行运行并立即返回工作线程 ID（默认 true）",
				},
			},
			"required": []string{"goal"},
		},
	}
}

type dispatchWorkRequest struct {
	ParentSessionID string `json:"parentSessionId,omitempty"`
	PersonaID       string `json:"personaId,omitempty"`
	Goal            string `json:"goal"`
	Target          string `json:"target,omitempty"`
	ReviewerTarget  string `json:"reviewerTarget,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	ContextHint     string `json:"contextHint,omitempty"`
	Mode            string `json:"mode,omitempty"` // propose | write
	UseWorktree     *bool  `json:"useWorktree,omitempty"`
	Async           *bool  `json:"async,omitempty"`
}

type dispatchWorkResult struct {
	DelegationID   string `json:"delegationId"`
	WorkSessionID  string `json:"workSessionId"`
	ReceiptID      string `json:"receiptId"`
	Target         string `json:"target"`
	Mode           string `json:"mode"`
	State          string `json:"state"`
	Summary        string `json:"summary,omitempty"`
	ResultHash     string `json:"resultHash,omitempty"`
	WorktreeBranch string `json:"worktreeBranch,omitempty"`
	DiffStat       string `json:"diffStat,omitempty"`
	ReviewTarget   string `json:"reviewTarget,omitempty"`
	ReviewSummary  string `json:"reviewSummary,omitempty"`
	Error          string `json:"error,omitempty"`
}

type workSummaryPayload struct {
	WorkSessionID  string   `json:"workSessionId,omitempty"`
	Target         string   `json:"target,omitempty"`
	Mode           string   `json:"mode,omitempty"`
	ReceiptID      string   `json:"receiptId,omitempty"`
	ResultHash     string   `json:"resultHash,omitempty"`
	Summary        string   `json:"summary,omitempty"`
	WorktreeBranch string   `json:"worktreeBranch,omitempty"`
	WorktreePath   string   `json:"worktreePath,omitempty"`
	DiffStat       string   `json:"diffStat,omitempty"`
	ChangedFiles   []string `json:"changedFiles,omitempty"`
	ReviewTarget   string   `json:"reviewTarget,omitempty"`
	ReviewSummary  string   `json:"reviewSummary,omitempty"`
}

// awaitInteractiveToolApproval creates a pending approval_card in execution_receipts,
// notifies the UI via SSE & companion event hub, and blocks until the user approves/rejects
// via /api/v1/approvals/decide or the timeout/context expires (TECH-DEBT E2).
func (a *AgentRuntime) awaitInteractiveToolApproval(
	ctx context.Context,
	run runRecord,
	toolName, rawArgs, scope string,
) (approved bool, receiptID string, finalState string) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return false, "", "unavailable"
	}
	evKey, _ := randomID("tappr")
	sid := extractCompanionSessionID(run.ConversationRef)
	expires := time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339)
	summary := truncateRunes(strings.TrimSpace(rawArgs), 240)
	if summary == "" {
		summary = "执行受控操作：" + toolName
	}
	rec, err := a.upsertExecutionReceipt(ctx, executionReceiptRecord{
		WorkspaceID: "default",
		SessionID:   sid,
		RunID:       run.ID,
		Source:      firstNonEmpty(strings.TrimSpace(run.PersonaID), "partner"),
		EventID:     evKey,
		Seq:         1,
		Kind:        "approval_card",
		State:       "pending",
		ExpiresAt:   expires,
		Payload: map[string]any{
			"tool":    toolName,
			"target":  "审批：" + toolName,
			"summary": summary,
			"scope":   firstNonEmpty(strings.TrimSpace(scope), "partner_approve_gate"),
			"risk":    "high",
		},
	})
	if err != nil {
		return false, "", "error"
	}
	ch := a.registerApprovalWaiter(rec.ID)
	defer a.unregisterApprovalWaiter(rec.ID)

	if sink := streamEventSinkFromContext(ctx); sink != nil && sink.OnStatus != nil {
		sink.OnStatus(fmt.Sprintf("已生成待确认审批卡（%s），等待你在看板批准…", toolName))
	}
	a.publishCompanionEvent(companionEvent{
		Type:      "approval_required",
		Title:     "待确认：" + toolName,
		Text:      summary,
		PersonaID: run.PersonaID,
		SessionID: sid,
		Severity:  "warn",
		Data:      map[string]any{"receiptId": rec.ID, "tool": toolName, "riskTier": "high"},
	})

	timer := time.NewTimer(5 * time.Minute)
	defer timer.Stop()
	settlePending := func(targetState string) {
		cleanCtx, cleanCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cleanCancel()
		_, _ = a.configStore.db.ExecContext(cleanCtx,
			`UPDATE execution_receipts SET state=?, updated_at=?, action_version=action_version+1 WHERE id=? AND state='pending'`,
			targetState, mgmtNow(), rec.ID)
	}
	select {
	case state := <-ch:
		return state == "approved", rec.ID, state
	case <-timer.C:
		settlePending("expired")
		return false, rec.ID, "expired"
	case <-ctx.Done():
		settlePending("cancelled")
		return false, rec.ID, "cancelled"
	}
}

func (a *AgentRuntime) localProviderByAgent(ctx context.Context, agent string) *runner.LocalProvider {
	if a == nil || a.configStore == nil || a.configStore.db == nil || !filepath.IsAbs(a.configStore.dbPath) {
		return nil
	}
	agent = strings.ToLower(strings.TrimSpace(agent))
	var cfg runner.LocalProvider
	var rev int
	if agent == "" || agent == "codex" || agent == "dsh" {
		if err := a.configStore.db.QueryRowContext(ctx, "SELECT base,model,revision FROM "+localProviderTable(agent)+" WHERE id=1").Scan(&cfg.Base, &cfg.Model, &rev); err != nil {
			return nil
		}
		if !cfg.Valid() || (agent == "dsh" && cfg.Model != runner.DSHModel) {
			return nil
		}
		return &cfg
	}
	if err := a.configStore.db.QueryRowContext(ctx, "SELECT base,model,revision FROM local_assistant_providers WHERE agent=?", agent).Scan(&cfg.Base, &cfg.Model, &rev); err != nil {
		return nil
	}
	if !cfg.Valid() {
		return nil
	}
	return &cfg
}

func (a *AgentRuntime) resolveDispatchWorkTarget(ctx context.Context, requested string) string {
	req := strings.ToLower(strings.TrimSpace(requested))
	if req != "" && req != "auto" {
		return req
	}
	// 1. Prefer configured local harness via saved local provider.
	if a != nil && a.configStore != nil && a.configStore.db != nil {
		for _, candidate := range []string{"codex", "dsh"} {
			if cfg := a.localProviderByAgent(ctx, candidate); cfg != nil {
				return candidate
			}
		}
		if partners, err := partnerLoadRegistry(); err == nil && len(partners) > 0 {
			return partners[0].ID
		}
	}
	return "subtask"
}

func (a *AgentRuntime) executeDispatchWorkTool(ctx context.Context, run runRecord, arguments map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("dispatch_work is restricted to administrators")
	}
	req := dispatchWorkRequest{
		ParentSessionID: extractCompanionSessionID(run.ConversationRef),
		PersonaID:       run.PersonaID,
		Goal:            strings.TrimSpace(stringArgument(arguments, "goal")),
		Target:          strings.TrimSpace(stringArgument(arguments, "target")),
		ReviewerTarget:  strings.TrimSpace(stringArgument(arguments, "reviewerTarget")),
		ProjectID:       strings.TrimSpace(stringArgument(arguments, "projectId")),
		ContextHint:     strings.TrimSpace(stringArgument(arguments, "contextHint")),
		Mode:            strings.TrimSpace(stringArgument(arguments, "mode")),
	}
	if rawWT, ok := arguments["useWorktree"].(bool); ok {
		req.UseWorktree = &rawWT
	}
	if rawAsync, ok := arguments["async"].(bool); ok {
		req.Async = &rawAsync
	}
	res, err := a.dispatchWork(ctx, run, req)
	if err != nil {
		return toolResult{}, err
	}
	encoded, _ := json.Marshal(map[string]any{
		"ok":            res.State != "failed" && res.State != "rejected",
		"delegationId":  res.DelegationID,
		"workSessionId": res.WorkSessionID,
		"receiptId":     res.ReceiptID,
		"target":        res.Target,
		"mode":          res.Mode,
		"state":         res.State,
		"summary":       res.Summary,
		"resultHash":    res.ResultHash,
		"error":         res.Error,
	})
	return toolResult{Content: string(encoded)}, nil
}

// dispatchWork is the single transport-agnostic work dispatcher (TECH-DEBT E1, docs/BOUNDARIES.md §5).
// It scans egress for secrets, enforces write-mode approval gates, creates an isolated parallel child
// companion_session, records a unified delegation + receipt, and executes local harnesses, bot2api
// partners, or read-only LLM subtasks.
func (a *AgentRuntime) dispatchWork(ctx context.Context, run runRecord, req dispatchWorkRequest) (dispatchWorkResult, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return dispatchWorkResult{}, errors.New("runtime store unavailable")
	}
	goal := strings.TrimSpace(req.Goal)
	if goal == "" {
		return dispatchWorkResult{}, errors.New("goal is required")
	}
	if len([]rune(goal)) > 4000 {
		return dispatchWorkResult{}, errors.New("goal exceeds 4000 character limit")
	}
	if kind := scanPartnerBrief(goal + "\n" + req.ContextHint); kind != "" || sensitiveWorkText(goal) || sensitiveWorkText(req.ContextHint) {
		return dispatchWorkResult{}, fmt.Errorf("work brief blocked by credential egress guard (%s)", firstNonEmpty(kind, "sensitive_text"))
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != "write" {
		mode = "propose"
	}
	target := a.resolveDispatchWorkTarget(ctx, req.Target)

	// TECH-DEBT E6: evaluate unified server-side governance policy across persona + target + project.
	gov, govErr := a.resolvePartnerGovernancePolicy(ctx, req.ParentSessionID, req.PersonaID, target, req.ProjectID)
	if govErr != nil {
		return dispatchWorkResult{}, govErr
	}
	if gov.Revoked {
		return dispatchWorkResult{Target: target, Mode: mode, State: "rejected", Error: "目标伙伴对当前项目的访问权限已被撤销，已阻止派发。"}, nil
	}
	if mode == "write" {
		if gov.PermissionLevel == "readonly" {
			return dispatchWorkResult{Target: target, Mode: mode, State: "rejected", Error: "当前伙伴权限为只读，不允许派发写操作工作。"}, nil
		}
		if gov.PermissionLevel == "project_write" && gov.ProjectRootDir == "" {
			return dispatchWorkResult{Target: target, Mode: mode, State: "rejected", Error: "当前伙伴权限为「项目可写」，请先绑定带有有效本机目录的项目空间。"}, nil
		}
		if gov.RequiresApproval {
			approved, apprID, state := a.awaitInteractiveToolApproval(ctx, run, "dispatch_work:"+target, goal, "dispatch_write")
			if !approved {
				return dispatchWorkResult{
					ReceiptID: apprID,
					Target:    target,
					Mode:      mode,
					State:     state,
					Error:     "写操作派单未获批准（状态：" + state + "）",
				}, nil
			}
		}
	}

	// Create dedicated parallel child session so user can inspect and continue this work thread directly.
	personaID := firstNonEmpty(strings.TrimSpace(req.PersonaID), "default")
	title := fmt.Sprintf("[%s] %s", target, truncateRunes(goal, 34))
	childSess, err := a.configStore.createCompanionSession(personaID, title, strings.TrimSpace(req.ProjectID), false, false)
	if err != nil {
		return dispatchWorkResult{}, fmt.Errorf("create work session: %w", err)
	}
	_ = a.configStore.setCompanionSessionEngineThread(childSess.ID, target, "")
	workModeVal := string(TurnModeWork)
	_, _ = a.configStore.updateCompanionSession(childSess.ID, companionSessionPatch{Mode: &workModeVal})
	_, _ = a.configStore.appendCompanionMessage(childSess.ID, "user", goal, "", nil, nil, nil, "")

	delID, _ := randomID("wrk")
	receiptEvID, _ := randomID("wrc")
	parentSID := firstNonEmpty(strings.TrimSpace(req.ParentSessionID), childSess.ID)
	rec, _ := a.upsertExecutionReceipt(ctx, executionReceiptRecord{
		WorkspaceID: "default",
		SessionID:   parentSID,
		WorkID:      childSess.ID,
		RunID:       run.ID,
		Source:      target,
		EventID:     receiptEvID,
		Seq:         1,
		Kind:        "command_receipt",
		State:       "running",
		Payload: map[string]any{
			"target":        title,
			"summary":       "已派发并行工作线程，正在后台推进…",
			"workSessionId": childSess.ID,
			"delegationId":  delID,
			"engine":        target,
			"mode":          mode,
		},
	})

	metaJSON, _ := json.Marshal(workSummaryPayload{
		WorkSessionID: childSess.ID,
		Target:        target,
		Mode:          mode,
		ReceiptID:     rec.ID,
		Summary:       "执行中",
	})
	_, _ = a.upsertSwarmDelegation(ctx, swarmDelegationRecord{
		DelegationID:  delID,
		ParentRunID:   run.ID,
		SessionID:     parentSID,
		WorkID:        childSess.ID,
		FromAgent:     personaID,
		ToAgent:       target,
		HopDepth:      1,
		Goal:          truncateRunes(goal, 240),
		State:         "running",
		ProgressCount: 0,
		ResultSummary: string(metaJSON),
	})

	a.publishCompanionEvent(companionEvent{
		Type:      "work_updated",
		Title:     title,
		Text:      "已派发至 " + target,
		PersonaID: personaID,
		SessionID: parentSID,
		Severity:  "info",
		Data:      map[string]any{"delegationId": delID, "workSessionId": childSess.ID, "receiptId": rec.ID, "state": "running", "target": target},
	})

	runBody := func(execCtx context.Context) dispatchWorkResult {
		workDir := a.resolveProjectWorkDir(execCtx, req.ProjectID)
		wtPath := ""
		wtBranch := ""
		useWT := mode == "write"
		if req.UseWorktree != nil {
			useWT = *req.UseWorktree
		}
		if mode == "write" && useWT && workDir != "" && runner.IsGitRepo(workDir) {
			wtRoot := filepath.Join(os.TempDir(), "nisoo-worktrees")
			if a.configStore != nil && filepath.IsAbs(a.configStore.dbPath) {
				wtRoot = filepath.Join(filepath.Dir(a.configStore.dbPath), "worktrees")
			}
			branchName := "nisoo/work/" + delID
			if createdPath, wtErr := runner.CreateIsolatedWorktree(workDir, wtRoot, branchName, delID); wtErr == nil {
				wtPath = createdPath
				wtBranch = branchName
			}
		}

		execWorkDir := workDir
		if wtPath != "" {
			execWorkDir = wtPath
		}
		outText, outErr := a.runDispatchedWorkTarget(execCtx, run, target, goal, req.ContextHint, execWorkDir, mode == "write")

		var diffStat string
		var changedFiles []string
		if wtPath != "" {
			_, diffStat, changedFiles = runner.CollectGitSummary(wtPath)
			// Auto-clean worktree only when the run produced zero file changes.
			if len(changedFiles) == 0 && diffStat == "" {
				runner.RemoveIsolatedWorktree(workDir, wtPath, wtBranch)
				wtPath = ""
				wtBranch = ""
			}
		}

		finalState := "completed"
		receiptState := "verified"
		honestyMark := "verified"
		errMsg := ""
		if outErr != nil {
			finalState = "failed"
			receiptState = "failed"
			honestyMark = "failed"
			errMsg = truncateRunes(redactConnectorError(outErr), 240)
			if strings.TrimSpace(outText) == "" {
				outText = "执行未完成（" + target + "）：" + errMsg
			}
		}

		// Optional second-agent cross-review ("proving" stage, inspired by OpenFactory).
		reviewer := strings.ToLower(strings.TrimSpace(req.ReviewerTarget))
		if reviewer == "" && outErr == nil && mode == "write" && workDir != "" {
			if rep := InspectProjectFactory(workDir); rep.RequiresSecondReview {
				for _, cand := range []string{"codex", "claude", "gemini", "opencode", "subtask"} {
					if cand != target {
						if cand == "subtask" || a.localProviderByAgent(execCtx, cand) != nil {
							reviewer = cand
							break
						}
					}
				}
			}
		}
		reviewSummary := ""
		if outErr == nil && reviewer != "" && reviewer != target {
			provingMeta, _ := json.Marshal(workSummaryPayload{
				WorkSessionID:  childSess.ID,
				Target:         target,
				Mode:           mode,
				ReceiptID:      rec.ID,
				Summary:        truncateRunes(outText, 200),
				WorktreeBranch: wtBranch,
				WorktreePath:   wtPath,
				DiffStat:       diffStat,
				ChangedFiles:   changedFiles,
				ReviewTarget:   reviewer,
			})
			_, _ = a.upsertSwarmDelegation(execCtx, swarmDelegationRecord{
				DelegationID:  delID,
				ParentRunID:   run.ID,
				SessionID:     parentSID,
				WorkID:        childSess.ID,
				FromAgent:     personaID,
				ToAgent:       target,
				HopDepth:      1,
				Goal:          truncateRunes(goal, 240),
				State:         "proving",
				ProgressCount: 1,
				ResultSummary: string(provingMeta),
			})
			reviewPrompt := fmt.Sprintf("请以只读复核者身份交叉审查以下改动，指出任何回归、边界漏测或风险（给出简明结论）：\n目标：%s\n执行者：%s\n分支：%s\n变更摘要：\n%s\n执行总结：\n%s",
				goal, target, firstNonEmpty(wtBranch, "workspace"), firstNonEmpty(diffStat, "(无 diff)"), truncateRunes(outText, 1200))
			revOut, revErr := a.runDispatchedWorkTarget(execCtx, run, reviewer, reviewPrompt, "", execWorkDir, false)
			if revErr != nil {
				reviewSummary = "复核未完成（" + reviewer + "）：" + truncateRunes(redactConnectorError(revErr), 180)
			} else {
				reviewSummary = truncateRunes(revOut, 600)
			}
			_, _ = a.configStore.appendCompanionMessage(childSess.ID, "assistant", fmt.Sprintf("【%s 交叉复核】\n%s", reviewer, reviewSummary), "", nil, nil, nil, "")
			// Present a pending merge/accept approval card so human makes the final ship decision.
			if wtBranch != "" || len(changedFiles) > 0 {
				finalState = "waiting_human"
				mergeEvID, _ := randomID("mrg")
				_, _ = a.upsertExecutionReceipt(execCtx, executionReceiptRecord{
					WorkspaceID: "default",
					SessionID:   parentSID,
					WorkID:      childSess.ID,
					RunID:       run.ID,
					Source:      reviewer,
					EventID:     mergeEvID,
					Seq:         1,
					Kind:        "approval_card",
					State:       "pending",
					Payload: map[string]any{
						"target":         "合入拍板：" + truncateRunes(goal, 48),
						"summary":        fmt.Sprintf("分支 %s · %s · 复核：%s", firstNonEmpty(wtBranch, "worktree"), firstNonEmpty(diffStat, "待检查"), truncateRunes(reviewSummary, 160)),
						"scope":          "factory_merge_gate",
						"risk":           "medium",
						"worktreeBranch": wtBranch,
						"workSessionId":  childSess.ID,
					},
				})
			}
		}

		sum := sha256.Sum256([]byte(outText))
		resultHash := hex.EncodeToString(sum[:])

		_, _ = a.configStore.appendCompanionMessage(childSess.ID, "assistant", outText, "", nil, nil, nil, "")
		doneMeta, _ := json.Marshal(workSummaryPayload{
			WorkSessionID:  childSess.ID,
			Target:         target,
			Mode:           mode,
			ReceiptID:      rec.ID,
			ResultHash:     resultHash,
			Summary:        truncateRunes(outText, 240),
			WorktreeBranch: wtBranch,
			WorktreePath:   wtPath,
			DiffStat:       diffStat,
			ChangedFiles:   changedFiles,
			ReviewTarget:   reviewer,
			ReviewSummary:  truncateRunes(reviewSummary, 240),
		})
		_, _ = a.upsertSwarmDelegation(execCtx, swarmDelegationRecord{
			DelegationID:  delID,
			ParentRunID:   run.ID,
			SessionID:     parentSID,
			WorkID:        childSess.ID,
			FromAgent:     personaID,
			ToAgent:       target,
			HopDepth:      1,
			Goal:          truncateRunes(goal, 240),
			State:         finalState,
			ProgressCount: 2,
			ResultSummary: string(doneMeta),
			ErrorMessage:  errMsg,
		})
		_, _ = a.upsertExecutionReceipt(execCtx, executionReceiptRecord{
			ID:          rec.ID,
			WorkspaceID: "default",
			SessionID:   parentSID,
			WorkID:      childSess.ID,
			RunID:       run.ID,
			Source:      target,
			EventID:     receiptEvID,
			Seq:         2,
			Kind:        "command_receipt",
			State:       receiptState,
			HonestyMark: honestyMark,
			Payload: map[string]any{
				"target":         title,
				"summary":        truncateRunes(outText, 260),
				"workSessionId":  childSess.ID,
				"delegationId":   delID,
				"engine":         target,
				"mode":           mode,
				"resultHash":     resultHash,
				"worktreeBranch": wtBranch,
				"diffStat":       diffStat,
				"reviewTarget":   reviewer,
				"reviewSummary":  truncateRunes(reviewSummary, 200),
				"error":          errMsg,
			},
		})
		a.publishCompanionEvent(companionEvent{
			Type:      "work_updated",
			Title:     title,
			Text:      truncateRunes(outText, 120),
			PersonaID: personaID,
			SessionID: parentSID,
			Severity:  map[bool]string{true: "warn", false: "info"}[outErr != nil],
			Data:      map[string]any{"delegationId": delID, "workSessionId": childSess.ID, "receiptId": rec.ID, "state": finalState, "target": target, "worktreeBranch": wtBranch},
		})
		return dispatchWorkResult{
			DelegationID:   delID,
			WorkSessionID:  childSess.ID,
			ReceiptID:      rec.ID,
			Target:         target,
			Mode:           mode,
			State:          finalState,
			Summary:        truncateRunes(outText, 400),
			ResultHash:     resultHash,
			WorktreeBranch: wtBranch,
			DiffStat:       diffStat,
			ReviewTarget:   reviewer,
			ReviewSummary:  truncateRunes(reviewSummary, 300),
			Error:          errMsg,
		}
	}

	asyncRun := true
	if req.Async != nil {
		asyncRun = *req.Async
	}
	if asyncRun {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
			defer cancel()
			_ = runBody(bgCtx)
		}()
		return dispatchWorkResult{
			DelegationID:  delID,
			WorkSessionID: childSess.ID,
			ReceiptID:     rec.ID,
			Target:        target,
			Mode:          mode,
			State:         "running",
			Summary:       "已派发并行工作线程，可在右侧看板或对应会话实时查看进度。",
		}, nil
	}
	return runBody(ctx), nil
}

func (a *AgentRuntime) runDispatchedWorkTarget(
	ctx context.Context,
	run runRecord,
	target, goal, contextHint, workDir string,
	allowWrite bool,
) (string, error) {
	prompt := goal
	if strings.TrimSpace(contextHint) != "" {
		prompt = "【上下文】" + strings.TrimSpace(contextHint) + "\n\n【任务】" + goal
	}
	// 0. Codync bridge (`codync:<botName>`).
	if strings.HasPrefix(strings.ToLower(target), "codync:") {
		botName := strings.TrimSpace(target[len("codync:"):])
		rec := runner.AskCodync(ctx, botName, prompt)
		if rec.State != "completed" && strings.TrimSpace(rec.Reply) == "" {
			return "", fmt.Errorf("codync(%s) returned state=%s", botName, rec.State)
		}
		return rec.Reply, nil
	}

	// 1. Check registered bot2api partner first when target matches an entry.
	if partners, err := partnerLoadRegistry(); err == nil {
		for _, p := range partners {
			if strings.EqualFold(p.ID, target) || strings.EqualFold(p.Name, target) {
				reply, _, _, pErr := partnerChatMessages(ctx, p, []partnerWireMessage{
					{Role: "user", Content: prompt},
				}, false)
				return reply, pErr
			}
		}
	}

	// 2. Local harnesses via runner (codex / dsh / builtin + custom ACP adapters).
	switch target {
	case "codex":
		cfg := a.localProviderByAgent(ctx, "codex")
		if cfg == nil {
			return "", errors.New("本机 Codex 连接未配置，请先在「设置 → 模型 → 官方账号」保存本地连接")
		}
		home, hErr := os.MkdirTemp("", "nisoo-work-codex-")
		if hErr != nil {
			return "", hErr
		}
		defer func() { _ = os.RemoveAll(home) }()
		rec := cfg.AskStream(ctx, runner.CodexStreamOptions{
			Home:                home,
			WorkDir:             workDir,
			AllowWorkspaceWrite: allowWrite,
			Transcript:          []string{prompt},
		}, runner.ACPStreamHooks{})
		if rec.State != "completed" && strings.TrimSpace(rec.Reply) == "" {
			return "", fmt.Errorf("codex returned state=%s", rec.State)
		}
		return rec.Reply, nil
	case "dsh":
		cfg := a.localProviderByAgent(ctx, "dsh")
		if cfg == nil {
			return "", errors.New("本机 DSH 连接未配置，请先在「设置 → 模型 → 官方账号」保存本地连接")
		}
		home, hErr := os.MkdirTemp("", "nisoo-work-dsh-")
		if hErr != nil {
			return "", hErr
		}
		defer func() { _ = os.RemoveAll(home) }()
		rec := cfg.AskDSHStream(ctx, workDir, home, "", []string{prompt}, runner.ACPStreamHooks{})
		if rec.State != "completed" && strings.TrimSpace(rec.Reply) == "" {
			return "", fmt.Errorf("dsh returned state=%s", rec.State)
		}
		return rec.Reply, nil
	default:
		// Check any built-in ACP adapter (claude, gemini, antigravity, workbuddy, opencode, cursor, grok)
		// or user-registered custom `acp_stdio` manifest.
		if spec, ok := runner.BuiltinACPSpec(target); ok {
			home, hErr := os.MkdirTemp("", "nisoo-work-acp-")
			if hErr != nil {
				return "", hErr
			}
			defer func() { _ = os.RemoveAll(home) }()
			spec.WorkDir = workDir
			spec.LockGitPush = true
			rec := runner.AskACPStream(ctx, spec, home, "", []string{prompt}, runner.ACPStreamHooks{})
			if rec.State != "completed" && strings.TrimSpace(rec.Reply) == "" {
				return "", fmt.Errorf("%s returned state=%s", target, rec.State)
			}
			return rec.Reply, nil
		}
		for _, custom := range a.listCustomAdapterManifests(ctx) {
			if strings.EqualFold(custom.ID, target) && custom.Protocol == "acp_stdio" && custom.Binary != "" {
				home, hErr := os.MkdirTemp("", "nisoo-work-acp-")
				if hErr != nil {
					return "", hErr
				}
				defer func() { _ = os.RemoveAll(home) }()
				spec := runner.ACPSpec{
					ID:              custom.ID,
					Binary:          custom.Binary,
					Args:            custom.Args,
					ExpectedVersion: custom.VersionRange,
					WorkDir:         workDir,
					LockGitPush:     true,
				}
				rec := runner.AskACPStream(ctx, spec, home, "", []string{prompt}, runner.ACPStreamHooks{})
				if rec.State != "completed" && strings.TrimSpace(rec.Reply) == "" {
					return "", fmt.Errorf("%s returned state=%s", target, rec.State)
				}
				return rec.Reply, nil
			}
		}
		// 3. Built-in isolated LLM subtask fallback (works everywhere with zero external CLI setup).
		res, err := a.executeDelegateSubtaskTool(ctx, run, map[string]any{
			"goal":        goal,
			"contextHint": contextHint,
			"taskLabel":   target,
			"maxSteps":    float64(3),
		})
		if err != nil {
			return "", err
		}
		var parsed struct {
			Summary string `json:"summary"`
			Result  string `json:"result"`
		}
		if json.Unmarshal([]byte(res.Content), &parsed) == nil {
			if txt := firstNonEmpty(strings.TrimSpace(parsed.Result), strings.TrimSpace(parsed.Summary)); txt != "" {
				return txt, nil
			}
		}
		return res.Content, nil
	}
}

func (a *AgentRuntime) resolveProjectWorkDir(ctx context.Context, projectID string) string {
	pid := strings.TrimSpace(projectID)
	if pid == "" || a == nil || a.configStore == nil {
		return ""
	}
	proj, ok, err := a.getWorkspaceProject(ctx, pid)
	if err != nil || !ok {
		return ""
	}
	root := strings.TrimSpace(proj.RootPath)
	if root == "" || !filepath.IsAbs(root) {
		return ""
	}
	if info, sErr := os.Stat(root); sErr == nil && info.IsDir() {
		return root
	}
	return ""
}

// --- Unified Work Items Board API (/api/v1/work-items, TECH-DEBT E7) --------

type boardWorkItem struct {
	ID             string `json:"id"`
	Kind           string `json:"kind"` // delegation | durable_job
	Target         string `json:"target"`
	Goal           string `json:"goal"`
	State          string `json:"state"`
	Stage          string `json:"stage"` // planned | building | proving | needs_you | merged
	SessionID      string `json:"sessionId,omitempty"`
	WorkSessionID  string `json:"workSessionId,omitempty"`
	ReceiptID      string `json:"receiptId,omitempty"`
	Summary        string `json:"summary,omitempty"`
	ResultHash     string `json:"resultHash,omitempty"`
	WorktreeBranch string `json:"worktreeBranch,omitempty"`
	DiffStat       string `json:"diffStat,omitempty"`
	ReviewTarget   string `json:"reviewTarget,omitempty"`
	ReviewSummary  string `json:"reviewSummary,omitempty"`
	StaleMinutes   int    `json:"staleMinutes,omitempty"`
	IsQuiet        bool   `json:"isQuiet,omitempty"`
	ErrorMessage   string `json:"errorMessage,omitempty"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
}

func boardStageForState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "queued", "planned":
		return "planned"
	case "proving", "reviewing":
		return "proving"
	case "waiting_human", "pending_approval":
		return "needs_you"
	case "completed", "merged":
		return "merged"
	default:
		return "building"
	}
}

func quietMinutesSince(raw string) int {
	ts, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return 0
	}
	mins := int(time.Since(ts).Minutes())
	if mins < 0 {
		return 0
	}
	return mins
}

func computeServerReceiptRiskTier(rec executionReceiptRecord) string {
	raw := strings.ToLower(fmt.Sprintf("%v %v %v %v",
		rec.Payload["risk"], rec.Payload["target"], rec.Payload["scope"], rec.Payload["summary"]))
	for _, hi := range []string{"high", "delete", "rm ", "drop", "secret", "token", "push", "merge", "dispatch_write", "partner_approve_gate", "高风险"} {
		if strings.Contains(raw, hi) {
			return "high"
		}
	}
	for _, mid := range []string{"medium", "write", "edit", "install", "config", "deploy", "中风险"} {
		if strings.Contains(raw, mid) {
			return "medium"
		}
	}
	return "low"
}

func (a *AgentRuntime) handleWorkItems(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		ctx := r.Context()
		delegations, err := a.listSwarmDelegations(ctx, "", "", 40)
		if err != nil {
			return err
		}
		items := make([]boardWorkItem, 0, len(delegations))
		counts := map[string]int{"running": 0, "proving": 0, "pending": 0, "completed": 0, "failed": 0, "quiet": 0}
		for _, d := range delegations {
			stage := boardStageForState(d.State)
			staleMins := 0
			isQuiet := false
			if d.State == "running" || d.State == "proving" {
				staleMins = quietMinutesSince(firstNonEmpty(d.UpdatedAt, d.CreatedAt))
				if staleMins >= 6 {
					isQuiet = true
					counts["quiet"]++
				}
			}
			item := boardWorkItem{
				ID:            d.DelegationID,
				Kind:          "delegation",
				Target:        d.ToAgent,
				Goal:          d.Goal,
				State:         d.State,
				Stage:         stage,
				SessionID:     d.SessionID,
				WorkSessionID: d.WorkID,
				StaleMinutes:  staleMins,
				IsQuiet:       isQuiet,
				ErrorMessage:  d.ErrorMessage,
				CreatedAt:     d.CreatedAt,
				UpdatedAt:     d.UpdatedAt,
			}
			var meta workSummaryPayload
			if strings.HasPrefix(strings.TrimSpace(d.ResultSummary), "{") && json.Unmarshal([]byte(d.ResultSummary), &meta) == nil {
				if meta.WorkSessionID != "" {
					item.WorkSessionID = meta.WorkSessionID
				}
				item.ReceiptID = meta.ReceiptID
				item.ResultHash = meta.ResultHash
				item.Summary = meta.Summary
				item.WorktreeBranch = meta.WorktreeBranch
				item.DiffStat = meta.DiffStat
				item.ReviewTarget = meta.ReviewTarget
				item.ReviewSummary = meta.ReviewSummary
			} else {
				item.Summary = truncateRunes(d.ResultSummary, 200)
			}
			switch d.State {
			case "running", "queued":
				counts["running"]++
			case "proving":
				counts["proving"]++
				counts["running"]++
			case "waiting_human":
				counts["pending"]++
			case "completed":
				counts["completed"]++
			case "failed", "cancelled":
				counts["failed"]++
			}
			items = append(items, item)
		}

		// Collect all global pending approvals & decision cards across parallel threads.
		allReceipts, _ := a.listExecutionReceipts(ctx, "", "", 60)
		pendingApprovals := make([]map[string]any, 0)
		for _, rec := range allReceipts {
			isPendingApproval := rec.Kind == "approval_card" && rec.State == "pending"
			isPendingDecision := rec.Kind == "decision_card" && (rec.State == "waiting_human" || rec.State == "pending")
			if !isPendingApproval && !isPendingDecision {
				continue
			}
			counts["pending"]++
			b, _ := json.Marshal(rec)
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				m["riskTier"] = computeServerReceiptRiskTier(rec)
				pendingApprovals = append(pendingApprovals, m)
			}
		}

		mgmtWriteData(w, http.StatusOK, map[string]any{
			"items":            items,
			"pendingApprovals": pendingApprovals,
			"counts":           counts,
		})
		return nil

	case http.MethodPost:
		var req dispatchWorkRequest
		if _, err := decodeCoreObject(r, coreFieldSet(
			"parentSessionId", "personaId", "goal", "target", "reviewerTarget", "projectId", "contextHint", "mode", "useWorktree", "async",
		), "dispatch work", &req); err != nil {
			return err
		}
		run := runRecord{
			ID:               "wrk_" + randomHexID(6),
			Transport:        webchatTransport,
			ConversationRef:  "mobile:" + firstNonEmpty(strings.TrimSpace(req.ParentSessionID), "owner"),
			ConversationKind: "private",
			PersonaID:        req.PersonaID,
			TurnMode:         TurnModeWork,
			IsAdmin:          true,
		}
		res, err := a.dispatchWork(r.Context(), run, req)
		if err != nil {
			return coreInvalid(err.Error())
		}
		mgmtWriteData(w, http.StatusCreated, res)
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}
