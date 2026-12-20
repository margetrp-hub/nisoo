package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	decisionsAskPath    = "/api/v1/decisions/ask"
	decisionsAnswerPath = "/api/v1/decisions/answer"
)

type decisionOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

type decisionAnswerPayload struct {
	SelectedOptions []string `json:"selectedOptions"`
	CustomText      string   `json:"customText,omitempty"`
	ActorDevice     string   `json:"actorDevice"`
	AnsweredAt      string   `json:"answeredAt"`
}

func (a *AgentRuntime) registerDecisionWaiter(receiptID string) chan decisionAnswerPayload {
	ch := make(chan decisionAnswerPayload, 1)
	a.decisionWaitersMu.Lock()
	if a.decisionWaiters == nil {
		a.decisionWaiters = map[string]chan decisionAnswerPayload{}
	}
	a.decisionWaiters[receiptID] = ch
	a.decisionWaitersMu.Unlock()
	return ch
}

func (a *AgentRuntime) unregisterDecisionWaiter(receiptID string) {
	a.decisionWaitersMu.Lock()
	delete(a.decisionWaiters, receiptID)
	a.decisionWaitersMu.Unlock()
}

func (a *AgentRuntime) notifyDecisionWaiter(receiptID string, answer decisionAnswerPayload) {
	a.decisionWaitersMu.Lock()
	ch := a.decisionWaiters[receiptID]
	delete(a.decisionWaiters, receiptID)
	a.decisionWaitersMu.Unlock()
	if ch != nil {
		select {
		case ch <- answer:
		default:
		}
	}
}

func validateDecisionOptions(raw []decisionOption) ([]decisionOption, error) {
	if len(raw) < 2 || len(raw) > 10 {
		return nil, coreInvalid("决策卡选项数量必须在 2 到 10 项之间")
	}
	seen := make(map[string]bool, len(raw))
	clean := make([]decisionOption, 0, len(raw))
	for i, opt := range raw {
		id := strings.TrimSpace(opt.ID)
		if id == "" {
			id = fmt.Sprintf("%c", 'A'+i)
		}
		if seen[id] {
			return nil, coreInvalid("决策卡选项 id 不能重复：" + id)
		}
		label := truncateRunes(strings.TrimSpace(opt.Label), 120)
		if label == "" {
			return nil, coreInvalid("每个决策卡选项都必须包含非空 label")
		}
		seen[id] = true
		clean = append(clean, decisionOption{
			ID:          id,
			Label:       label,
			Description: truncateRunes(strings.TrimSpace(opt.Description), 240),
			Recommended: opt.Recommended,
		})
	}
	return clean, nil
}

// createDecisionCard persists a structured ask_human decision_card distinct from tool
// approval_card, and pauses timeout tracking on any linked native_dispatch_intent or
// swarm_delegation by moving it into waiting_human.
func (a *AgentRuntime) createDecisionCard(
	ctx context.Context,
	sessionID, workID, runID, source, intentID, delegationID, question, scope string,
	options []decisionOption,
	multiSelect, allowCustomText bool,
) (executionReceiptRecord, error) {
	q := truncateRunes(strings.TrimSpace(question), 600)
	if q == "" {
		return executionReceiptRecord{}, coreInvalid("决策问题 question 不能为空")
	}
	cleanOpts, err := validateDecisionOptions(options)
	if err != nil {
		return executionReceiptRecord{}, err
	}
	evID, err := randomID("ndec")
	if err != nil {
		return executionReceiptRecord{}, err
	}
	if strings.TrimSpace(source) == "" {
		source = "core"
	}
	if strings.TrimSpace(scope) == "" {
		scope = "business_decision"
	}
	rec, err := a.upsertExecutionReceipt(ctx, executionReceiptRecord{
		SessionID: strings.TrimSpace(sessionID),
		WorkID:    strings.TrimSpace(workID),
		RunID:     strings.TrimSpace(runID),
		Source:    strings.TrimSpace(source),
		EventID:   evID,
		Seq:       1,
		Kind:      "decision_card",
		State:     "waiting_human",
		Payload: map[string]any{
			"question":        q,
			"scope":           truncateRunes(strings.TrimSpace(scope), 120),
			"options":         cleanOpts,
			"multiSelect":     multiSelect,
			"allowCustomText": allowCustomText,
			"timeoutPaused":   true,
			"intentId":        strings.TrimSpace(intentID),
			"delegationId":    strings.TrimSpace(delegationID),
			"approvalNotice":  "本卡片仅用于业务方案拍板，不自动放行后续高危命令或权限。",
		},
	})
	if err != nil {
		return executionReceiptRecord{}, err
	}
	if id := strings.TrimSpace(intentID); id != "" {
		_ = a.updateNativeDispatchIntentState(ctx, id, "waiting_human", "", "", "")
	}
	if did := strings.TrimSpace(delegationID); did != "" {
		_, _ = a.configStore.db.ExecContext(ctx,
			`UPDATE swarm_delegations SET state='waiting_human', updated_at=? WHERE delegation_id=? AND state IN ('queued','running')`,
			mgmtNow(), did)
	}
	return rec, nil
}

func (a *AgentRuntime) handleDecisionsAsk(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		SessionID       string           `json:"sessionId"`
		WorkID          string           `json:"workId"`
		RunID           string           `json:"runId"`
		Source          string           `json:"source"`
		IntentID        string           `json:"intentId"`
		DelegationID    string           `json:"delegationId"`
		Question        string           `json:"question"`
		Scope           string           `json:"scope"`
		Options         []decisionOption `json:"options"`
		MultiSelect     bool             `json:"multiSelect"`
		AllowCustomText bool             `json:"allowCustomText"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet(
		"sessionId", "workId", "runId", "source", "intentId", "delegationId",
		"question", "scope", "options", "multiSelect", "allowCustomText",
	), "decision ask", &body); err != nil {
		return err
	}
	rec, err := a.createDecisionCard(
		r.Context(),
		body.SessionID, body.WorkID, body.RunID, body.Source, body.IntentID, body.DelegationID,
		body.Question, body.Scope, body.Options, body.MultiSelect, body.AllowCustomText,
	)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusCreated, rec)
	return nil
}

// handleDecisionsAnswer settles a waiting_human decision_card with strict actionVersion
// optimistic locking (409 on loser), resumes linked intent/delegation timeout tracking,
// and notifies any suspended waiter.
func (a *AgentRuntime) handleDecisionsAnswer(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		ID              string   `json:"id"`
		ActionVersion   int      `json:"actionVersion"`
		SelectedOptions []string `json:"selectedOptions"`
		CustomText      string   `json:"customText"`
		ActorDevice     string   `json:"actorDevice"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet(
		"id", "actionVersion", "selectedOptions", "customText", "actorDevice",
	), "decision answer", &body); err != nil {
		return err
	}
	body.ID = strings.TrimSpace(body.ID)
	if body.ID == "" || body.ActionVersion <= 0 {
		return coreInvalid("请提供有效的决策卡编号与 actionVersion")
	}
	actor := truncateRunes(strings.TrimSpace(body.ActorDevice), 64)
	if actor == "" {
		actor = "admin-client"
	}

	ctx := r.Context()
	rec, err := a.getExecutionReceipt(ctx, body.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return mgmtNotFound("decision card")
	}
	if err != nil {
		return err
	}
	if rec.Kind != "decision_card" {
		return coreInvalid("目标回执不是可作答的业务决策卡")
	}
	if rec.State != "waiting_human" && rec.State != "pending" {
		return &coreAPIError{
			status:  http.StatusConflict,
			code:    "decision_conflict",
			message: fmt.Sprintf("该决策卡已被处理（当前状态：%s），本次重复提交已拒绝。", rec.State),
		}
	}

	// Extract valid option IDs and rules from persisted payload.
	multiSelect, _ := rec.Payload["multiSelect"].(bool)
	allowCustom, _ := rec.Payload["allowCustomText"].(bool)
	validOptionIDs := map[string]bool{}
	if rawOpts, ok := rec.Payload["options"].([]any); ok {
		for _, item := range rawOpts {
			if m, ok := item.(map[string]any); ok {
				if id, _ := m["id"].(string); strings.TrimSpace(id) != "" {
					validOptionIDs[strings.TrimSpace(id)] = true
				}
			}
		}
	}

	selected := make([]string, 0, len(body.SelectedOptions))
	seenSel := map[string]bool{}
	for _, s := range body.SelectedOptions {
		s = strings.TrimSpace(s)
		if s == "" || seenSel[s] {
			continue
		}
		if len(validOptionIDs) > 0 && !validOptionIDs[s] {
			return coreInvalid("包含无效选项：" + s)
		}
		seenSel[s] = true
		selected = append(selected, s)
	}
	customText := truncateRunes(strings.TrimSpace(body.CustomText), 600)
	if !multiSelect && len(selected) > 1 {
		return coreInvalid("当前决策卡为单选，最多只能选择 1 项")
	}
	if customText != "" && !allowCustom {
		return coreInvalid("当前决策卡不允许自定义补充文本")
	}
	if len(selected) == 0 && customText == "" {
		return coreInvalid("请至少选择一个选项或输入自定义说明")
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	answer := decisionAnswerPayload{
		SelectedOptions: selected,
		CustomText:      customText,
		ActorDevice:     actor,
		AnsweredAt:      nowStr,
	}
	nextPayload := map[string]any{}
	for k, v := range rec.Payload {
		nextPayload[k] = v
	}
	nextPayload["selectedOptions"] = selected
	if customText != "" {
		nextPayload["customText"] = customText
	}
	nextPayload["timeoutPaused"] = false
	nextPayload["answeredAt"] = nowStr
	payloadRaw, err := json.Marshal(nextPayload)
	if err != nil {
		return err
	}

	res, err := a.configStore.db.ExecContext(ctx, `
		UPDATE execution_receipts
		SET state='answered', payload_json=?, decided_by=?, decided_at=?, updated_at=?, action_version=action_version+1
		WHERE id=? AND state IN ('waiting_human','pending') AND action_version=?`,
		string(payloadRaw), actor, nowStr, nowStr, rec.ID, body.ActionVersion)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected != 1 {
		latest, _ := a.getExecutionReceipt(ctx, rec.ID)
		return &coreAPIError{
			status:  http.StatusConflict,
			code:    "decision_conflict",
			message: fmt.Sprintf("该决策卡已被其他端处理（当前状态：%s），本次提交已拒绝。", latest.State),
		}
	}

	if intentID, _ := rec.Payload["intentId"].(string); strings.TrimSpace(intentID) != "" {
		_ = a.updateNativeDispatchIntentState(ctx, intentID, "running", "", "", "")
	}
	if delegID, _ := rec.Payload["delegationId"].(string); strings.TrimSpace(delegID) != "" {
		_, _ = a.configStore.db.ExecContext(ctx,
			`UPDATE swarm_delegations SET state='running', updated_at=? WHERE delegation_id=? AND state='waiting_human'`,
			nowStr, delegID)
	}

	updated, err := a.getExecutionReceipt(ctx, rec.ID)
	if err != nil {
		return err
	}
	a.notifyDecisionWaiter(updated.ID, answer)
	mgmtWriteData(w, http.StatusOK, updated)
	return nil
}

func askHumanRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-ask-human",
		Name:           "ask_human",
		Description:    "在遇到方案取舍、口径分歧或需要用户拍板时，向用户发送 2-10 项结构化业务决策卡（decision_card），等待期间暂停任务超时计时。注意：本工具仅用于业务选择，不能替代高危命令权限审批。",
		AdapterRef:     "core:ask_human",
		ApprovalMode:   "admin_only",
		RiskLevel:      0,
		TimeoutSeconds: 30,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"question": map[string]any{
					"type":        "string",
					"description": "需要用户拍板的清晰问题",
				},
				"scope": map[string]any{
					"type":        "string",
					"description": "影响范围说明（如 architecture / copy / release）",
				},
				"options": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"id":          map[string]any{"type": "string"},
							"label":       map[string]any{"type": "string"},
							"description": map[string]any{"type": "string"},
							"recommended": map[string]any{"type": "boolean"},
						},
						"required": []string{"label"},
					},
				},
				"multiSelect":     map[string]any{"type": "boolean"},
				"allowCustomText": map[string]any{"type": "boolean"},
			},
			"required": []string{"question", "options"},
		},
	}
}

func (a *AgentRuntime) executeAskHumanTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("ask_human is restricted to administrators")
	}
	question := stringArgument(args, "question")
	scope := stringArgument(args, "scope")
	multiSelect, _ := args["multiSelect"].(bool)
	allowCustom, _ := args["allowCustomText"].(bool)
	rawOpts, _ := args["options"].([]any)
	opts := make([]decisionOption, 0, len(rawOpts))
	for _, item := range rawOpts {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		opt := decisionOption{}
		opt.ID, _ = m["id"].(string)
		opt.Label, _ = m["label"].(string)
		opt.Description, _ = m["description"].(string)
		opt.Recommended, _ = m["recommended"].(bool)
		opts = append(opts, opt)
	}
	rec, err := a.createDecisionCard(
		ctx, run.ConversationRef, "", run.ID, firstNonEmpty(run.PersonaID, "steward"),
		"", "", question, scope, opts, multiSelect, allowCustom,
	)
	if err != nil {
		return toolResult{}, err
	}
	encoded, _ := json.Marshal(map[string]any{
		"ok":            true,
		"decisionId":    rec.ID,
		"state":         rec.State,
		"actionVersion": rec.ActionVersion,
		"timeoutPaused": true,
		"message":       "已向用户推送业务决策卡，等待用户作答后再继续执行。",
	})
	return toolResult{Content: string(encoded)}, nil
}
