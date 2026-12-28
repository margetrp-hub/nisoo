package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"erdai-agent-core/internal/swarmguard"
)

const (
	swarmDelegationsPath  = "/api/v1/swarm/delegations"
	swarmBudgetExtendPath = "/api/v1/swarm/budget/extend"
)

type swarmDelegationRecord struct {
	DelegationID  string `json:"delegationId"`
	ParentRunID   string `json:"parentRunId,omitempty"`
	SessionID     string `json:"sessionId,omitempty"`
	WorkID        string `json:"workId,omitempty"`
	FromAgent     string `json:"fromAgent"`
	ToAgent       string `json:"toAgent"`
	HopDepth      int    `json:"hopDepth"`
	Goal          string `json:"goal"`
	State         string `json:"state"`
	ProgressCount int    `json:"progressCount"`
	ResultSummary string `json:"resultSummary,omitempty"`
	ErrorMessage  string `json:"errorMessage,omitempty"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

func (a *AgentRuntime) swarmGuardInstance() *swarmguard.Guard {
	a.swarmGuardOnce.Do(func() {
		a.swarmGuard = swarmguard.New(swarmguard.DefaultBudgetConfig())
	})
	return a.swarmGuard
}

func swarmInvokeRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-swarm-invoke",
		Name:           "swarm_invoke",
		Description:    "以结构化、受防环预算保护的方式将独立子任务委派给指定协作者/助手执行，并通过完成回执自动唤醒当前会话（免轮询，仅管理员可用）。",
		AdapterRef:     "core:swarm_invoke",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 90,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"targetAgent": map[string]any{
					"type":        "string",
					"description": "目标协作者或只读调研执行器标识（例如 researcher / reviewer / tester）",
				},
				"goal": map[string]any{
					"type":        "string",
					"description": "明确、可判定的子任务目标",
				},
				"contextHint": map[string]any{
					"type":        "string",
					"description": "可选简短补充上下文",
				},
				"hopDepth": map[string]any{
					"type":        "integer",
					"description": "当前调用链深度（默认 1，上限 3）",
				},
				"maxSteps": map[string]any{
					"type":        "integer",
					"description": "子执行器最大工具轮数（1-4，默认 3）",
				},
			},
			"required": []string{"targetAgent", "goal"},
		},
	}
}

func (a *AgentRuntime) upsertSwarmDelegation(ctx context.Context, rec swarmDelegationRecord) (swarmDelegationRecord, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return rec, errors.New("config store unavailable")
	}
	now := mgmtNow()
	if strings.TrimSpace(rec.DelegationID) == "" {
		id, err := randomID("swm")
		if err != nil {
			return rec, err
		}
		rec.DelegationID = id
	}
	if rec.HopDepth <= 0 {
		rec.HopDepth = 1
	}
	if rec.CreatedAt == "" {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now

	_, err := a.configStore.db.ExecContext(ctx, `
		INSERT INTO swarm_delegations (
			delegation_id, parent_run_id, session_id, work_id, from_agent, to_agent, hop_depth,
			goal, state, progress_count, result_summary, error_message, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(delegation_id) DO UPDATE SET
			state = excluded.state,
			progress_count = excluded.progress_count,
			result_summary = excluded.result_summary,
			error_message = excluded.error_message,
			updated_at = excluded.updated_at`,
		rec.DelegationID, rec.ParentRunID, rec.SessionID, rec.WorkID, rec.FromAgent, rec.ToAgent,
		rec.HopDepth, rec.Goal, rec.State, rec.ProgressCount, rec.ResultSummary, rec.ErrorMessage,
		rec.CreatedAt, rec.UpdatedAt)
	return rec, err
}

func (a *AgentRuntime) listSwarmDelegations(ctx context.Context, sessionID, workID string, limit int) ([]swarmDelegationRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := `SELECT delegation_id, parent_run_id, session_id, work_id, from_agent, to_agent, hop_depth,
	                 goal, state, progress_count, result_summary, error_message, created_at, updated_at
	          FROM swarm_delegations WHERE 1=1`
	var args []any
	if s := strings.TrimSpace(sessionID); s != "" {
		// Delegations persist SessionID = run.ConversationRef, which for web
		// chat is "mobile:<sessionId>", while the UI queries by the bare
		// sessionId. Match both forms so the task banner can find them.
		query += ` AND (session_id = ? OR session_id = ?)`
		args = append(args, s, "mobile:"+strings.TrimPrefix(s, "mobile:"))
	}
	if w := strings.TrimSpace(workID); w != "" {
		query += ` AND work_id = ?`
		args = append(args, w)
	}
	query += ` ORDER BY updated_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []swarmDelegationRecord{}
	for rows.Next() {
		var rec swarmDelegationRecord
		if scanErr := rows.Scan(
			&rec.DelegationID, &rec.ParentRunID, &rec.SessionID, &rec.WorkID, &rec.FromAgent,
			&rec.ToAgent, &rec.HopDepth, &rec.Goal, &rec.State, &rec.ProgressCount,
			&rec.ResultSummary, &rec.ErrorMessage, &rec.CreatedAt, &rec.UpdatedAt,
		); scanErr != nil {
			return nil, scanErr
		}
		items = append(items, rec)
	}
	return items, rows.Err()
}

func (a *AgentRuntime) executeSwarmInvokeTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("swarm_invoke is restricted to administrators")
	}
	targetAgent := strings.ToLower(strings.TrimSpace(stringArgument(args, "targetAgent")))
	goal := strings.TrimSpace(stringArgument(args, "goal"))
	if targetAgent == "" || goal == "" {
		return toolResult{}, errors.New("targetAgent and goal are required")
	}
	fromAgent := strings.ToLower(strings.TrimSpace(run.PersonaID))
	if fromAgent == "" {
		fromAgent = "steward"
	}
	hopDepth := intArgument(args, "hopDepth", 1)
	if hopDepth <= 0 {
		hopDepth = 1
	}
	scopeKey := firstNonEmpty(strings.TrimSpace(run.ConversationRef), strings.TrimSpace(run.ID), "default")

	guard := a.swarmGuardInstance()
	decision := guard.CheckAndRecord(swarmguard.CheckRequest{
		ScopeKey:             scopeKey,
		FromAgent:            fromAgent,
		ToAgent:              targetAgent,
		HopDepth:             hopDepth,
		StructuredDelegation: true,
		Now:                  time.Now().UTC(),
	})

	delegRec := swarmDelegationRecord{
		ParentRunID: run.ID,
		SessionID:   run.ConversationRef,
		FromAgent:   fromAgent,
		ToAgent:     targetAgent,
		HopDepth:    hopDepth,
		Goal:        truncateRunes(goal, 500),
		State:       "running",
	}
	if !decision.Allowed {
		delegRec.State = "budget_blocked"
		delegRec.ErrorMessage = decision.Message
		delegRec, _ = a.upsertSwarmDelegation(ctx, delegRec)
		encoded, _ := json.Marshal(map[string]any{
			"ok":           false,
			"blocked":      true,
			"reasonCode":   decision.ReasonCode,
			"message":      decision.Message,
			"delegationId": delegRec.DelegationID,
			"snapshot":     decision.Snapshot,
		})
		return toolResult{Content: string(encoded)}, nil
	}

	delegRec, err := a.upsertSwarmDelegation(ctx, delegRec)
	if err != nil {
		return toolResult{}, err
	}

	// Non-polling completion wakeup: run isolated read-only subagent in a goroutine and deliver
	// the structured completion receipt through a buffered channel.
	type wakeOutcome struct {
		res toolResult
		err error
	}
	doneCh := make(chan wakeOutcome, 1)
	subArgs := map[string]any{
		"goal":        fmt.Sprintf("[协作者:%s] %s", targetAgent, goal),
		"contextHint": stringArgument(args, "contextHint"),
		"maxSteps":    intArgument(args, "maxSteps", 3),
	}
	if guard.AllowProgressUpdate(delegRec.DelegationID, true) {
		delegRec.ProgressCount++
		delegRec, _ = a.upsertSwarmDelegation(ctx, delegRec)
	}
	go func() {
		res, subErr := a.executeDelegateSubtaskTool(ctx, run, subArgs)
		doneCh <- wakeOutcome{res: res, err: subErr}
	}()

	select {
	case out := <-doneCh:
		if out.err != nil {
			delegRec.State = "failed"
			delegRec.ErrorMessage = truncateRunes(out.err.Error(), 400)
			_, _ = a.upsertSwarmDelegation(ctx, delegRec)
			return toolResult{}, out.err
		}
		delegRec.State = "completed"
		delegRec.ResultSummary = truncateRunes(out.res.Content, 2000)
		delegRec, _ = a.upsertSwarmDelegation(ctx, delegRec)
		encoded, _ := json.Marshal(map[string]any{
			"ok":            true,
			"delegationId":  delegRec.DelegationID,
			"targetAgent":   targetAgent,
			"hopDepth":      hopDepth,
			"wakeupMode":    "completion_receipt",
			"resultSummary": delegRec.ResultSummary,
		})
		return toolResult{Content: string(encoded)}, nil
	case <-ctx.Done():
		delegRec.State = "cancelled"
		delegRec.ErrorMessage = ctx.Err().Error()
		_, _ = a.upsertSwarmDelegation(context.Background(), delegRec)
		return toolResult{}, ctx.Err()
	}
}

func (a *AgentRuntime) handleSwarmDelegations(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	items, err := a.listSwarmDelegations(
		r.Context(),
		r.URL.Query().Get("sessionId"),
		r.URL.Query().Get("workId"),
		40,
	)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"items":     items,
		"snapshots": a.swarmGuardInstance().Snapshots(),
	})
	return nil
}

func (a *AgentRuntime) handleSwarmBudgetExtend(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		ScopeKey        string `json:"scopeKey"`
		ExtraTurns      int    `json:"extraTurns"`
		ExtraDailyQuota int    `json:"extraDailyQuota"`
		Reason          string `json:"reason"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("scopeKey", "extraTurns", "extraDailyQuota", "reason"), "swarm budget extend", &body); err != nil {
		return err
	}
	scopeKey := strings.TrimSpace(body.ScopeKey)
	if scopeKey == "" {
		return coreInvalid("缺少 scopeKey")
	}
	if body.ExtraTurns < 0 || body.ExtraTurns > 50 || body.ExtraDailyQuota < 0 || body.ExtraDailyQuota > 200 {
		return coreInvalid("延展额度超出单次人工放行安全上限（extraTurns<=50, extraDailyQuota<=200）")
	}
	snap := a.swarmGuardInstance().ExtendBudget(scopeKey, body.ExtraTurns, body.ExtraDailyQuota, time.Now().UTC())
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"snapshot": snap,
		"reason":   truncateRunes(strings.TrimSpace(body.Reason), 200),
	})
	return nil
}
