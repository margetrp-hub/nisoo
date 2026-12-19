package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	scheduleEveryMinPattern  = regexp.MustCompile(`(?i)(?:every\s*(\d{1,3})\s*m|每\s*(\d{1,3})\s*分钟)`)
	scheduleEveryHourPattern = regexp.MustCompile(`(?i)(?:every\s*(\d{1,2})\s*h|每\s*(\d{1,2})\s*(?:个)?小时)`)
)

func scheduledJobRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-manage-scheduled-job",
		Name:           "manage_scheduled_job",
		Description:    "为管理员创建、查看、暂停、恢复、修改或取消定时巡检与异步长期任务，并在完成后自动主动私聊汇报结果（仅管理员可用）。",
		AdapterRef:     "core:manage_scheduled_job",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 15,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"create", "list", "pause", "resume", "cancel", "update"},
					"description": "操作类型：create/list/pause/resume/cancel/update",
				},
				"jobId": map[string]any{
					"type":        "string",
					"description": "任务 ID（pause/resume/cancel/update 时可传；不传时可配合 title 匹配）",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "任务标题，如：每日 AI 早报",
				},
				"goal": map[string]any{
					"type":        "string",
					"description": "任务要执行的具体目标与汇报要求（create/update 时必填）",
				},
				"schedule": map[string]any{
					"type":        "string",
					"description": "执行周期表达式，支持标准 5 段 Cron（北京时间，如 0 9 * * 1-5、*/30 * * * *）、描述符（@daily/@hourly/@weekly/@every 2h）或快捷写法（daily 08:30、every 30m、once）",
				},
				"notify": map[string]any{
					"type":        "boolean",
					"description": "执行完成后是否主动发消息汇报给管理员（默认 true）",
				},
				"startImmediately": map[string]any{
					"type":        "boolean",
					"description": "创建后是否立即执行首轮；定时任务未指定时默认等待下次计划时间",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (a *AgentRuntime) executeManageScheduledJobTool(
	ctx context.Context,
	run runRecord,
	args map[string]any,
) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("manage_scheduled_job is restricted to administrators")
	}
	if a == nil || a.durableJobsDatabase() == nil {
		return toolResult{}, errors.New("durable jobs database is unavailable")
	}
	if err := ensureDurableJobsSchema(a.durableJobsDatabase()); err != nil {
		return toolResult{}, err
	}

	action := strings.ToLower(strings.TrimSpace(stringArgument(args, "action")))
	actor := strings.TrimSpace(run.SenderRef)
	if actor == "" {
		actor = "admin"
	}
	switch action {
	case "list":
		return a.listScheduledJobsToolResult(ctx, actor)
	case "create":
		goal := strings.TrimSpace(stringArgument(args, "goal"))
		title := strings.TrimSpace(stringArgument(args, "title"))
		if goal == "" {
			goal = title
		}
		if goal == "" {
			return toolResult{}, errors.New("goal is required when creating a scheduled job")
		}
		if title == "" {
			title = durableJobTitle(goal)
		}
		scheduleExpr := strings.TrimSpace(stringArgument(args, "schedule"))
		notify := true
		if rawNotify, exists := args["notify"]; exists {
			if b, ok := rawNotify.(bool); ok {
				notify = b
			}
		}
		plan, nextRun, recurring := buildSchedulePlan(scheduleExpr, goal, time.Now().UTC())
		if plan == nil {
			plan = map[string]any{"kind": "once"}
		}
		plan["notify"] = notify
		if scheduleExpr != "" {
			plan["schedule"] = scheduleExpr
		}

		startNow := !recurring
		if rawStart, exists := args["startImmediately"]; exists {
			if b, ok := rawStart.(bool); ok {
				startNow = b
			}
		}
		nextRunAt := ""
		if !startNow && !nextRun.IsZero() {
			nextRunAt = nextRun.Format(time.RFC3339Nano)
		}
		botID := strings.TrimSpace(run.AgentInstanceID)
		workspaceID := strings.TrimSpace(run.ConversationRef)
		if workspaceID == "" {
			workspaceID = "admin-private"
		}
		job, _, err := a.createDurableJob(ctx, durableJobCreatePayload{
			OwnerID:               actor,
			WorkspaceID:           workspaceID,
			BotID:                 botID,
			SourceTransport:       strings.TrimSpace(run.Transport),
			SourceConversationRef: strings.TrimSpace(run.ConversationRef),
			SourceMessageID:       strings.TrimSpace(run.MessageID),
			Title:                 title,
			Goal:                  goal,
			Instruction:           goal,
			Plan:                  plan,
			RequiresApproval:      durableJobNeedsApproval(goal),
			NextRunAt:             nextRunAt,
			StartImmediately:      boolPtr(startNow),
		})
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":     true,
			"action": "create",
			"job": map[string]any{
				"id":               job.ID,
				"title":            job.Title,
				"status":           job.Status,
				"requiresApproval": job.RequiresApproval,
				"nextRunAt":        job.NextRunAt,
				"plan":             job.Plan,
			},
		})
		return toolResult{Content: string(encoded)}, nil

	case "pause", "resume", "cancel", "update":
		targetJob, err := a.resolveManagedScheduledJob(ctx, actor, stringArgument(args, "jobId"), stringArgument(args, "title"))
		if err != nil {
			return toolResult{}, err
		}
		var updated durableJobRecord
		if action == "update" {
			newGoal := strings.TrimSpace(stringArgument(args, "goal"))
			if newGoal == "" {
				return toolResult{}, errors.New("goal is required for update")
			}
			var schedulePlan map[string]any
			nextRunAt := ""
			if scheduleExpr := strings.TrimSpace(stringArgument(args, "schedule")); scheduleExpr != "" {
				plan, nextRun, recurring := buildSchedulePlan(scheduleExpr, newGoal, time.Now().UTC())
				if plan == nil {
					plan = map[string]any{"kind": "once"}
				}
				plan["schedule"] = scheduleExpr
				schedulePlan = plan
				if recurring && !nextRun.IsZero() {
					nextRunAt = formatDurableTimestamp(nextRun)
				}
			}
			var notifyOverride *bool
			if rawNotify, exists := args["notify"]; exists {
				if b, ok := rawNotify.(bool); ok {
					notifyOverride = &b
				}
			}
			updated, err = a.updateDurableJobGoalAndPlan(ctx, targetJob.ID, newGoal, actor, schedulePlan, notifyOverride, nextRunAt)
		} else {
			updated, err = a.transitionDurableJob(ctx, targetJob.ID, action, actor)
		}
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":     true,
			"action": action,
			"job": map[string]any{
				"id":        updated.ID,
				"title":     updated.Title,
				"status":    updated.Status,
				"nextRunAt": updated.NextRunAt,
			},
		})
		return toolResult{Content: string(encoded)}, nil

	default:
		return toolResult{}, fmt.Errorf("unsupported scheduled job action %q", action)
	}
}

func buildSchedulePlan(scheduleExpr, goal string, now time.Time) (map[string]any, time.Time, bool) {
	expr := strings.TrimSpace(scheduleExpr)
	if expr == "" {
		plan := durableJobPlanFromGoal(goal)
		if plan == nil {
			return nil, time.Time{}, false
		}
		next, ok := durableJobNextRun(plan, now)
		return plan, next, ok
	}
	lower := strings.ToLower(expr)
	if lower == "once" || lower == "单次" || lower == "一次性" {
		return map[string]any{"kind": "once"}, time.Time{}, false
	}
	if cronPlan, cronNext, ok := buildCronSchedulePlan(expr, now); ok {
		return cronPlan, cronNext, true
	}

	plan := map[string]any{"kind": "recurring"}
	if m := scheduleEveryMinPattern.FindStringSubmatch(expr); len(m) == 3 {
		rawNum := firstNonEmpty(m[1], m[2])
		if mins, err := strconv.Atoi(rawNum); err == nil && mins > 0 {
			if mins < 5 {
				mins = 5
			}
			plan["interval"] = "every_minutes"
			plan["everyMinutes"] = mins
			next, ok := durableJobNextRun(plan, now)
			return plan, next, ok
		}
	}
	if m := scheduleEveryHourPattern.FindStringSubmatch(expr); len(m) == 3 {
		rawNum := firstNonEmpty(m[1], m[2])
		if hours, err := strconv.Atoi(rawNum); err == nil && hours > 0 {
			plan["interval"] = "every_minutes"
			plan["everyMinutes"] = hours * 60
			next, ok := durableJobNextRun(plan, now)
			return plan, next, ok
		}
	}
	switch {
	case strings.Contains(lower, "weekly") || strings.Contains(lower, "每周") || strings.Contains(lower, "每星期"):
		plan["interval"] = "weekly"
	case strings.Contains(lower, "hourly") || strings.Contains(lower, "每小时"):
		plan["interval"] = "hourly"
	case strings.Contains(lower, "daily") || strings.Contains(lower, "每天") || strings.Contains(lower, "每日"):
		plan["interval"] = "daily"
		if clock := parseClockHHMM(expr); clock != "" {
			plan["dailyTime"] = clock
		} else if clock := parseClockHHMM(goal); clock != "" {
			plan["dailyTime"] = clock
		}
	default:
		if clock := parseClockHHMM(expr); clock != "" {
			plan["interval"] = "daily"
			plan["dailyTime"] = clock
		} else if fallback := durableJobPlanFromGoal(expr + " " + goal); fallback != nil {
			plan = fallback
		} else {
			return map[string]any{"kind": "once"}, time.Time{}, false
		}
	}
	next, ok := durableJobNextRun(plan, now)
	return plan, next, ok
}

func buildCronSchedulePlan(expr string, now time.Time) (map[string]any, time.Time, bool) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, time.Time{}, false
	}
	isCronCandidate := strings.HasPrefix(trimmed, "@") ||
		strings.HasPrefix(trimmed, "TZ=") ||
		strings.HasPrefix(trimmed, "CRON_TZ=") ||
		len(strings.Fields(trimmed)) == 5
	if !isCronCandidate {
		return nil, time.Time{}, false
	}
	next, ok := nextDurableCronRun(trimmed, now)
	if !ok {
		return nil, time.Time{}, false
	}
	return map[string]any{
		"kind":     "recurring",
		"interval": "cron",
		"cron":     trimmed,
	}, next, true
}

func (a *AgentRuntime) listScheduledJobsToolResult(ctx context.Context, actor string) (toolResult, error) {
	_ = actor
	rows, err := a.durableJobsReadDatabase().QueryContext(ctx, `
		SELECT id, title, status, COALESCE(next_run_at, ''), plan_json, attempts, updated_at
		FROM durable_jobs
		WHERE status != 'cancelled' AND source_transport <> ?
		ORDER BY updated_at DESC LIMIT 30
	`, workTransport)
	if err != nil {
		return toolResult{}, err
	}
	defer rows.Close()
	items := make([]map[string]any, 0, 16)
	for rows.Next() {
		var id, title, status, nextRunAt, planJSON, updatedAt string
		var attempts int
		if scanErr := rows.Scan(&id, &title, &status, &nextRunAt, &planJSON, &attempts, &updatedAt); scanErr != nil {
			return toolResult{}, scanErr
		}
		items = append(items, map[string]any{
			"id":        id,
			"title":     title,
			"status":    status,
			"nextRunAt": nextRunAt,
			"plan":      decodeDurableJobPlan(planJSON),
			"attempts":  attempts,
			"updatedAt": updatedAt,
		})
	}
	if err := rows.Err(); err != nil {
		return toolResult{}, err
	}
	encoded, _ := json.Marshal(map[string]any{"ok": true, "action": "list", "jobs": items})
	return toolResult{Content: string(encoded)}, nil
}

func (a *AgentRuntime) resolveManagedScheduledJob(ctx context.Context, actor, jobID, titleHint string) (durableJobRecord, error) {
	jobID = strings.TrimSpace(jobID)
	if jobID != "" {
		rec, err := a.durableJobRecord(ctx, jobID)
		if err != nil {
			return durableJobRecord{}, err
		}
		if rec.SourceTransport == workTransport {
			return durableJobRecord{}, mgmtNotFound("durable job")
		}
		return rec, nil
	}
	titleHint = strings.ToLower(strings.TrimSpace(titleHint))
	if titleHint == "" {
		return durableJobRecord{}, errors.New("jobId or title is required")
	}
	rows, err := a.durableJobsReadDatabase().QueryContext(ctx, `
		SELECT id, title FROM durable_jobs
		WHERE status NOT IN ('cancelled', 'succeeded', 'dead_letter')
		  AND source_transport <> ?
		ORDER BY updated_at DESC LIMIT 50
	`, workTransport)
	if err != nil {
		return durableJobRecord{}, err
	}
	var matchedIDs []string
	for rows.Next() {
		var id, title string
		if scanErr := rows.Scan(&id, &title); scanErr != nil {
			rows.Close()
			return durableJobRecord{}, scanErr
		}
		if strings.Contains(strings.ToLower(title), titleHint) {
			matchedIDs = append(matchedIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return durableJobRecord{}, err
	}
	rows.Close()
	if len(matchedIDs) == 0 {
		return durableJobRecord{}, errors.New("no matching active scheduled job found")
	}
	if len(matchedIDs) > 1 {
		return durableJobRecord{}, fmt.Errorf("multiple active jobs match %q; specify jobId", titleHint)
	}
	_ = actor
	return a.durableJobRecord(ctx, matchedIDs[0])
}
