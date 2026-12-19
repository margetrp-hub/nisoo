package main

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
)

type swarmReceiptNote struct {
	SubtaskID string `json:"subtaskId,omitempty"`
	Source    string `json:"source"`
	Summary   string `json:"summary"`
	Status    string `json:"status"` // unknown_manual | ignored_after_finalize
	Recorded  string `json:"recordedAt"`
}

type swarmActionRequest struct {
	AuthorizedScopes         []string `json:"authorizedScopes,omitempty"`
	CapableSingleExecutor    bool     `json:"capableSingleExecutor,omitempty"`
	RequireIndependentReview bool     `json:"requireIndependentReview,omitempty"`
	BudgetLimitUSD           float64  `json:"budgetLimitUsd,omitempty"`
	SubtaskID                string   `json:"subtaskId,omitempty"`
	EstimatedUSD             float64  `json:"estimatedUsd,omitempty"`
	ActualUSD                float64  `json:"actualUsd,omitempty"`
	Result                   string   `json:"result,omitempty"`
	RevokedScope             string   `json:"revokedScope,omitempty"`
	Submitter                string   `json:"submitter,omitempty"`
	HandoffTarget            string   `json:"handoffTarget,omitempty"`
	Source                   string   `json:"source,omitempty"`
	Summary                  string   `json:"summary,omitempty"`
}

func roundUSD(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func appendUniqueString(list []string, val string) []string {
	val = strings.TrimSpace(val)
	if val == "" || slices.Contains(list, val) {
		return list
	}
	return append(list, val)
}

// editWorkSwarm implements PRD F12 P1 (A25 shared budget reservation & permission revocation
// partial drafts, A26 single-submitter lease / cycle detection / late receipt quarantine,
// and A27 automatic single-executor collapse without carrying over stale collaborators).
func (a *AgentRuntime) editWorkSwarm(ctx context.Context, v *workRecord, e workEdit) (bool, error) {
	switch e.Action {
	case "swarm_evaluate":
		req := swarmActionRequest{}
		if e.Swarm != nil {
			req = *e.Swarm
		}
		if req.BudgetLimitUSD < 0 || req.BudgetLimitUSD > 100000 {
			return true, coreInvalid("任务预算上限需在 0 至 100000 USD 之间")
		}
		if req.BudgetLimitUSD > 0 {
			v.TaskBudgetLimitUSD = roundUSD(req.BudgetLimitUSD)
		}
		var cleanScopes []string
		for _, sc := range req.AuthorizedScopes {
			sc = strings.TrimSpace(sc)
			if sc != "" && !sensitiveWorkText(sc) && !slices.Contains(cleanScopes, sc) {
				cleanScopes = append(cleanScopes, truncateRunes(sc, 120))
			}
		}

		// A27: Collapse to single executor whenever one capable model/executor covers all
		// authorized materials and no independent review is required — zero stale collaborators.
		if (req.CapableSingleExecutor && !req.RequireIndependentReview) || (len(cleanScopes) <= 1 && !req.RequireIndependentReview) {
			v.SwarmMode = "single"
			v.SwarmReason = "单个执行器已可独立覆盖全部已授权资料，按单人直办执行，不额外启动历史协作者或继承临时权限。"
			v.Subtasks = nil
			return true, nil
		}

		now := mgmtNow()
		if req.RequireIndependentReview {
			v.SwarmMode = "independent_review"
			v.SwarmReason = "已要求独立复核：拆分为主核查与独立复核 2 项受控分工，共享任务预算。"
			id1, err := randomID("sub")
			if err != nil {
				return true, err
			}
			id2, err := randomID("sub")
			if err != nil {
				return true, err
			}
			v.Subtasks = []workSubtask{
				{
					ID:               id1,
					Title:            "主执行器核查已授权资料并形成初稿",
					Holder:           v.Holder,
					InputRevision:    v.Revision,
					AuthorizedScopes: slices.Clone(cleanScopes),
					Status:           "pending",
					UpdatedAt:        now,
				},
				{
					ID:               id2,
					Title:            "独立复核草稿结论与引用依据",
					Holder:           "reviewer",
					DependsOn:        []string{id1},
					InputRevision:    v.Revision,
					AuthorizedScopes: slices.Clone(cleanScopes),
					Status:           "pending",
					UpdatedAt:        now,
				},
			}
			return true, nil
		}

		// Parallel verification bounded strictly to at most 2 concurrent subtasks (F12).
		v.SwarmMode = "parallel_verify"
		v.SwarmReason = fmt.Sprintf("检测到 %d 组独立授权资料，启用有限双路并行核查（并发上限 2，共享任务预算）。", len(cleanScopes))
		mid := len(cleanScopes) / 2
		if mid < 1 {
			mid = 1
		}
		groups := [][]string{cleanScopes[:mid], cleanScopes[mid:]}
		v.Subtasks = nil
		for i, grp := range groups {
			id, err := randomID("sub")
			if err != nil {
				return true, err
			}
			v.Subtasks = append(v.Subtasks, workSubtask{
				ID:               id,
				Title:            fmt.Sprintf("并行核查分项 %d（%s）", i+1, strings.Join(grp, "、")),
				Holder:           fmt.Sprintf("executor-%d", i+1),
				InputRevision:    v.Revision,
				AuthorizedScopes: grp,
				Status:           "pending",
				UpdatedAt:        now,
			})
		}
		return true, nil

	case "subtask_start":
		if e.Swarm == nil || strings.TrimSpace(e.Swarm.SubtaskID) == "" {
			return true, coreInvalid("缺少目标子任务 ID")
		}
		est := roundUSD(math.Max(0, e.Swarm.EstimatedUSD))
		idx := -1
		running := 0
		for i, st := range v.Subtasks {
			if st.ID == e.Swarm.SubtaskID {
				idx = i
			} else if st.Status == "running" {
				running++
			}
		}
		if idx < 0 {
			return true, mgmtNotFound("subtask")
		}
		st := &v.Subtasks[idx]
		if running >= 2 {
			return true, coreInvalid("单条事务最多同时运行 2 个并发子任务，禁止自动扩编。")
		}
		for _, other := range v.Subtasks {
			if other.ID != st.ID && other.Status == "running" && st.TargetPath != "" && other.TargetPath == st.TargetPath {
				return true, coreInvalid("同一目标文件已有运行中子任务，请串行等待后再启动。")
			}
		}
		// Check workspace hard budget + shared task budget pool (A25).
		if budgetErr := a.checkBudgetAllowance(ctx, v.Project); budgetErr != nil {
			st.Status = "paused_budget"
			st.MissingSource = "工作区预算已达上限：" + budgetErr.Error()
			st.UpdatedAt = mgmtNow()
			v.MissingSources = appendUniqueString(v.MissingSources, st.Title+"（预算受限）")
			return true, nil
		}
		if v.TaskBudgetLimitUSD > 0 && roundUSD(v.TaskBudgetSpentUSD+v.TaskBudgetReserved+est) > v.TaskBudgetLimitUSD {
			st.Status = "paused_budget"
			st.EstimatedUSD = est
			st.MissingSource = fmt.Sprintf("超出共享任务预算上限（已用 %.4f + 预留 %.4f + 拟用 %.4f > 上限 %.4f USD）", v.TaskBudgetSpentUSD, v.TaskBudgetReserved, est, v.TaskBudgetLimitUSD)
			st.UpdatedAt = mgmtNow()
			v.MissingSources = appendUniqueString(v.MissingSources, st.Title+"（超出共享预算）")
			return true, nil
		}
		st.EstimatedUSD = est
		st.ReservedUSD = est
		v.TaskBudgetReserved = roundUSD(v.TaskBudgetReserved + est)
		st.Status = "running"
		st.UpdatedAt = mgmtNow()
		return true, nil

	case "subtask_settle":
		if e.Swarm == nil || strings.TrimSpace(e.Swarm.SubtaskID) == "" {
			return true, coreInvalid("缺少目标子任务 ID")
		}
		actual := roundUSD(math.Max(0, e.Swarm.ActualUSD))
		resText := truncateRunes(strings.TrimSpace(e.Swarm.Result), 2000)
		if sensitiveWorkText(resText) {
			return true, coreInvalid("子任务成果不得包含明文凭据")
		}
		for i := range v.Subtasks {
			if v.Subtasks[i].ID == e.Swarm.SubtaskID {
				st := &v.Subtasks[i]
				if st.ReservedUSD > 0 {
					v.TaskBudgetReserved = roundUSD(math.Max(0, v.TaskBudgetReserved-st.ReservedUSD))
					st.ReservedUSD = 0
				}
				st.SpentUSD = roundUSD(st.SpentUSD + actual)
				v.TaskBudgetSpentUSD = roundUSD(v.TaskBudgetSpentUSD + actual)
				st.Status = "done"
				st.Result = resText
				st.UpdatedAt = mgmtNow()
				if a.configStore != nil && a.configStore.db != nil && actual > 0 {
					evID, _ := randomID("musg")
					_, _ = a.configStore.db.ExecContext(ctx, `
INSERT INTO model_usage_events(id, endpoint_id, provider, model, capability, input_tokens, output_tokens, total_tokens, estimated_cost_usd, latency_ms, status, created_at, usage_source, project_id, task_id)
VALUES(?, 'swarm-subtask', 'swarm', ?, 'task', 0, 0, 0, ?, 0, 'ok', ?, 'swarm_subtask', ?, ?)`,
						evID, st.Holder, actual, mgmtNow(), v.Project, v.ID)
				}
				return true, nil
			}
		}
		return true, mgmtNotFound("subtask")

	case "swarm_revoke_scope":
		if e.Swarm == nil || strings.TrimSpace(e.Swarm.RevokedScope) == "" {
			return true, coreInvalid("请指定要撤销的权限范围")
		}
		revoked := strings.TrimSpace(e.Swarm.RevokedScope)
		now := mgmtNow()
		for i := range v.Subtasks {
			st := &v.Subtasks[i]
			if st.Status == "done" {
				continue // Preserve already-completed verified subtask results (A25).
			}
			if slices.Contains(st.AuthorizedScopes, revoked) {
				if st.ReservedUSD > 0 {
					v.TaskBudgetReserved = roundUSD(math.Max(0, v.TaskBudgetReserved-st.ReservedUSD))
					st.ReservedUSD = 0
				}
				st.Status = "paused_permission"
				st.MissingSource = revoked
				st.UpdatedAt = now
				v.MissingSources = appendUniqueString(v.MissingSources, revoked)
			}
		}
		return true, nil

	case "accept_partial_draft":
		var completed []string
		var missing []string
		for _, m := range v.MissingSources {
			missing = appendUniqueString(missing, m)
		}
		for _, st := range v.Subtasks {
			if st.Status == "done" && strings.TrimSpace(st.Result) != "" {
				completed = append(completed, fmt.Sprintf("- %s：%s", st.Title, st.Result))
			} else if st.Status == "paused_permission" || st.Status == "paused_budget" || st.Status == "unknown_manual" {
				reason := st.MissingSource
				if reason == "" {
					reason = st.Status
				}
				missing = appendUniqueString(missing, fmt.Sprintf("%s（%s）", st.Title, reason))
			}
		}
		if len(completed) == 0 {
			return true, coreInvalid("暂无已完成的子任务成果可汇总为部分草稿")
		}
		var b strings.Builder
		b.WriteString("【已完成分项成果】\n")
		b.WriteString(strings.Join(completed, "\n"))
		if len(missing) > 0 {
			v.MissingSources = missing
			b.WriteString("\n\n【缺项标记】以下内容因权限撤销、预算上限或待核实状态未纳入：\n")
			for _, m := range missing {
				b.WriteString("- ")
				b.WriteString(m)
				b.WriteString("\n")
			}
		}
		v.Result = strings.TrimSpace(b.String())
		return true, nil

	case "swarm_submit_final":
		if e.Swarm == nil || strings.TrimSpace(e.Swarm.Submitter) == "" {
			return true, coreInvalid("请提供提交执行方标识")
		}
		submitter := strings.TrimSpace(e.Swarm.Submitter)
		if v.SubmitLeaseHolder != "" && v.SubmitLeaseHolder != submitter {
			return true, &coreAPIError{
				status:  http.StatusConflict,
				code:    "duplicate_submission_blocked",
				message: fmt.Sprintf("该事务成果已由 %s 获准提交，已阻止 %s 重复提交。", v.SubmitLeaseHolder, submitter),
			}
		}
		resText := truncateRunes(strings.TrimSpace(e.Swarm.Result), 8000)
		if resText == "" || sensitiveWorkText(resText) {
			return true, coreInvalid("最终成果为空或包含敏感凭据")
		}
		v.SubmitLeaseHolder = submitter
		v.Result = resText
		return true, nil

	case "subtask_handoff":
		if e.Swarm == nil || strings.TrimSpace(e.Swarm.SubtaskID) == "" || strings.TrimSpace(e.Swarm.HandoffTarget) == "" {
			return true, coreInvalid("缺少子任务或转交目标")
		}
		target := strings.TrimSpace(e.Swarm.HandoffTarget)
		for i := range v.Subtasks {
			if v.Subtasks[i].ID == e.Swarm.SubtaskID {
				st := &v.Subtasks[i]
				if st.Holder == target || slices.Contains(st.HandoffHistory, target) || len(st.HandoffHistory) >= 3 {
					st.Status = "unknown_manual"
					st.UpdatedAt = mgmtNow()
					return true, &coreAPIError{
						status:  http.StatusConflict,
						code:    "handoff_cycle_detected",
						message: fmt.Sprintf("检测到子任务循环转交或超过转交上限（%s -> %s），已停止自动转发并保留当前状态。", st.Holder, target),
					}
				}
				st.HandoffHistory = append(st.HandoffHistory, st.Holder)
				st.Holder = target
				st.UpdatedAt = mgmtNow()
				return true, nil
			}
		}
		return true, mgmtNotFound("subtask")

	case "swarm_late_receipt":
		if e.Swarm == nil || strings.TrimSpace(e.Swarm.Source) == "" {
			return true, coreInvalid("缺少迟到回执来源")
		}
		summary := truncateRunes(strings.TrimSpace(e.Swarm.Summary), 500)
		if sensitiveWorkText(summary) {
			return true, coreInvalid("回执摘要不得包含敏感凭据")
		}
		noteStatus := "unknown_manual"
		if v.Status == durableJobSucceeded || v.SubmitLeaseHolder != "" {
			noteStatus = "ignored_after_finalize"
		}
		v.QuarantinedReceipts = append(v.QuarantinedReceipts, swarmReceiptNote{
			SubtaskID: strings.TrimSpace(e.Swarm.SubtaskID),
			Source:    strings.TrimSpace(e.Swarm.Source),
			Summary:   summary,
			Status:    noteStatus,
			Recorded:  mgmtNow(),
		})
		if noteStatus == "unknown_manual" {
			// Do not falsely mark parent task succeeded; flag for manual verification (A26).
			v.Status = durableJobWaitingExternal
			for i := range v.Subtasks {
				if v.Subtasks[i].ID == strings.TrimSpace(e.Swarm.SubtaskID) && v.Subtasks[i].Status != "done" {
					v.Subtasks[i].Status = "unknown_manual"
					v.Subtasks[i].UpdatedAt = mgmtNow()
				}
			}
		}
		return true, nil
	}
	return false, nil
}
