package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	cron "github.com/robfig/cron/v3"
)

func boolPtr(value bool) *bool { return &value }

// durableJobStatuses are intentionally separate from agent_runs. A run is one
// wake-up/message turn; a durable job is the user-owned work that may span
// multiple wake-ups, approvals, retries, or process restarts.
const (
	durableJobPlanned         = "planned"
	durableJobQueued          = "queued"
	durableJobLeased          = "leased"
	durableJobRunning         = "running"
	durableJobCheckpointed    = "checkpointed"
	durableJobWaitingApproval = "waiting_approval"
	durableJobWaitingExternal = "waiting_external"
	durableJobPaused          = "paused"
	durableJobRetrying        = "retrying"
	durableJobSucceeded       = "succeeded"
	durableJobFailed          = "failed"
	durableJobCancelled       = "cancelled"
	durableJobDeadLetter      = "dead_letter"
	durableJobUnknownManual   = "unknown_manual"
)

var durableJobStatusSet = map[string]struct{}{
	durableJobPlanned: {}, durableJobQueued: {}, durableJobLeased: {}, durableJobRunning: {},
	durableJobCheckpointed: {}, durableJobWaitingApproval: {}, durableJobWaitingExternal: {},
	durableJobPaused: {}, durableJobRetrying: {}, durableJobSucceeded: {}, durableJobFailed: {},
	durableJobCancelled: {}, durableJobDeadLetter: {}, durableJobUnknownManual: {},
}

const durableTimestampLayout = "2006-01-02T15:04:05.000000000Z"

func durableJobNow() string {
	return time.Now().UTC().Format(durableTimestampLayout)
}

func formatDurableTimestamp(t time.Time) string {
	return t.UTC().Format(durableTimestampLayout)
}

// ensureDurableJobsSchema is deliberately idempotent and does not change the
// Core PRAGMA user_version. The release line can therefore introduce the
// control-plane tables without invalidating an existing runtime database.
func ensureDurableJobsSchema(db interface {
	Exec(query string, args ...any) (sql.Result, error)
}) error {
	sqlDB, isSQLDB := db.(*sql.DB)
	if isSQLDB && isSchemaReady(sqlDB, "durable_jobs_schema_v2") {
		return nil
	}
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS durable_jobs (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL DEFAULT '',
  workspace_id TEXT NOT NULL DEFAULT '',
  bot_id TEXT NOT NULL DEFAULT '',
  source_transport TEXT NOT NULL DEFAULT '',
  source_conversation_ref TEXT NOT NULL DEFAULT '',
  source_message_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  goal_cipher BLOB NOT NULL,
  plan_json TEXT NOT NULL DEFAULT '{}',
  status TEXT NOT NULL CHECK (status IN ('planned','queued','leased','running','checkpointed','waiting_approval','waiting_external','paused','retrying','succeeded','failed','cancelled','dead_letter','unknown_manual')),
  requires_approval INTEGER NOT NULL DEFAULT 0 CHECK (requires_approval IN (0,1)),
  priority INTEGER NOT NULL DEFAULT 100,
  next_action TEXT NOT NULL DEFAULT '',
  next_run_at TEXT,
  lease_owner TEXT,
  lease_expires_at TEXT,
  heartbeat_at TEXT,
  attempts INTEGER NOT NULL DEFAULT 0,
  consecutive_failures INTEGER NOT NULL DEFAULT 0,
  max_attempts INTEGER NOT NULL DEFAULT 3 CHECK (max_attempts BETWEEN 1 AND 100),
  idempotency_key TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  started_at TEXT,
  finished_at TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_durable_jobs_idempotency
  ON durable_jobs(owner_id, workspace_id, idempotency_key)
  WHERE idempotency_key <> '';
CREATE INDEX IF NOT EXISTS idx_durable_jobs_queue
  ON durable_jobs(status, next_run_at, priority DESC, created_at);
CREATE INDEX IF NOT EXISTS idx_durable_jobs_list
  ON durable_jobs(source_transport, status, priority DESC, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_durable_jobs_lease
  ON durable_jobs(status, lease_expires_at);
CREATE INDEX IF NOT EXISTS idx_durable_jobs_owner
  ON durable_jobs(owner_id, workspace_id, updated_at DESC);
CREATE TABLE IF NOT EXISTS durable_job_checkpoints (
  job_id TEXT PRIMARY KEY REFERENCES durable_jobs(id) ON DELETE CASCADE,
  revision INTEGER NOT NULL,
  body_cipher BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS durable_job_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  job_id TEXT NOT NULL REFERENCES durable_jobs(id) ON DELETE CASCADE,
  event_type TEXT NOT NULL,
  from_status TEXT NOT NULL DEFAULT '',
  to_status TEXT NOT NULL DEFAULT '',
  reason TEXT NOT NULL DEFAULT '',
  next_action TEXT NOT NULL DEFAULT '',
  actor TEXT NOT NULL DEFAULT 'system',
  payload_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_durable_job_events_job
  ON durable_job_events(job_id, id);
CREATE TABLE IF NOT EXISTS durable_job_results (
  job_id TEXT NOT NULL REFERENCES durable_jobs(id) ON DELETE CASCADE,
  attempt INTEGER NOT NULL,
  result_cipher BLOB NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY(job_id, attempt)
);
`)
	if err == nil && isSQLDB {
		err = ensureRuntimeColumn(sqlDB, "durable_jobs", "consecutive_failures", "INTEGER NOT NULL DEFAULT 0")
	}
	if err == nil && isSQLDB {
		markSchemaReady(sqlDB, "durable_jobs_schema_v2")
	}
	return err
}

type durableJobCreatePayload struct {
	OwnerID               string         `json:"ownerId"`
	WorkspaceID           string         `json:"workspaceId"`
	BotID                 string         `json:"botId"`
	SourceTransport       string         `json:"sourceTransport"`
	SourceConversationRef string         `json:"sourceConversationRef"`
	SourceMessageID       string         `json:"sourceMessageId"`
	Title                 string         `json:"title"`
	Goal                  string         `json:"goal"`
	Instruction           string         `json:"instruction"`
	Plan                  map[string]any `json:"plan"`
	RequiresApproval      bool           `json:"requiresApproval"`
	Priority              int            `json:"priority"`
	NextRunAt             string         `json:"nextRunAt"`
	MaxAttempts           int            `json:"maxAttempts"`
	IdempotencyKey        string         `json:"idempotencyKey"`
	StartImmediately      *bool          `json:"startImmediately"`
}

var durableJobCreateFields = coreFieldSet(
	"ownerId", "workspaceId", "botId", "sourceTransport", "sourceConversationRef", "sourceMessageId",
	"title", "goal", "instruction", "plan", "requiresApproval", "priority", "nextRunAt", "maxAttempts",
	"idempotencyKey", "startImmediately",
)

type durableJobRecord struct {
	ID, OwnerID, WorkspaceID, BotID                         string
	SourceTransport, SourceConversationRef, SourceMessageID string
	Title, Goal, Status, NextAction, NextRunAt              string
	Plan                                                    map[string]any
	RequiresApproval                                        bool
	Priority, Attempts, ConsecutiveFailures, MaxAttempts    int
	LeaseOwner, LeaseExpiresAt, HeartbeatAt, LastError      string
	CreatedAt, UpdatedAt, StartedAt, FinishedAt             string
	ResultText                                              string
}

func (a *AgentRuntime) updateDurableJobGoal(ctx context.Context, id, goal, actor string) (durableJobRecord, error) {
	return a.updateDurableJobGoalAndPlan(ctx, id, goal, actor, nil, nil, "")
}

func (a *AgentRuntime) updateDurableJobGoalAndPlan(ctx context.Context, id, goal, actor string, schedulePlan map[string]any, notifyOverride *bool, nextRunAt string) (durableJobRecord, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return durableJobRecord{}, coreInvalid("goal is required")
	}
	goal, err := normalizeCoreText(goal, "goal", 8000, true)
	if err != nil {
		return durableJobRecord{}, err
	}
	if a.aead == nil {
		return durableJobRecord{}, errors.New("durable job encryption is unavailable")
	}
	var normalizedNextRun any
	if strings.TrimSpace(nextRunAt) != "" {
		parsedNext, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(nextRunAt))
		if parseErr != nil {
			return durableJobRecord{}, coreInvalid("nextRunAt must be RFC3339")
		}
		normalizedNextRun = formatDurableTimestamp(parsedNext)
	}
	ciphertext, err := a.encrypt([]byte(goal))
	if err != nil {
		return durableJobRecord{}, err
	}
	tx, err := a.durableJobsDatabase().BeginTx(ctx, nil)
	if err != nil {
		return durableJobRecord{}, err
	}
	defer tx.Rollback()
	var status, existingPlanJSON string
	if err = tx.QueryRowContext(ctx, "SELECT status, plan_json FROM durable_jobs WHERE id=? AND source_transport<>?", id, workTransport).Scan(&status, &existingPlanJSON); errors.Is(err, sql.ErrNoRows) {
		return durableJobRecord{}, mgmtNotFound("durable job")
	} else if err != nil {
		return durableJobRecord{}, err
	}
	if status == durableJobSucceeded || status == durableJobCancelled || status == durableJobDeadLetter {
		return durableJobRecord{}, coreInvalid("terminal durable job cannot be edited")
	}
	if status == durableJobRunning || status == durableJobLeased {
		return durableJobRecord{}, coreInvalid("running or leased durable job cannot be edited")
	}

	mergedPlan := decodeDurableJobPlan(existingPlanJSON)
	if schedulePlan != nil {
		for _, k := range []string{"kind", "interval", "everyMinutes", "dailyTime", "cron", "schedule"} {
			delete(mergedPlan, k)
		}
		for k, v := range schedulePlan {
			mergedPlan[k] = v
		}
	} else if derived := durableJobPlanFromGoal(goal); derived != nil {
		for _, k := range []string{"kind", "interval", "everyMinutes", "dailyTime", "cron", "schedule"} {
			delete(mergedPlan, k)
		}
		for k, v := range derived {
			mergedPlan[k] = v
		}
	}
	if notifyOverride != nil {
		mergedPlan["notify"] = *notifyOverride
	}
	planJSON := "{}"
	if len(mergedPlan) > 0 {
		encoded, marshalErr := json.Marshal(mergedPlan)
		if marshalErr != nil {
			return durableJobRecord{}, marshalErr
		}
		planJSON = string(encoded)
	}

	now := durableJobNow()
	// A revised goal is a new execution attempt. Clear an old lease/error and
	// queue it immediately unless the job requires approval or has an explicit future schedule.
	target := durableJobQueued
	nextAction := "等待调度器领取"
	// Re-evaluate the approval policy from the replacement goal. Callers may
	// explicitly request approval, but they must not be able to clear the
	// built-in high-risk gate by editing a task through the API.
	requiresApproval := durableJobNeedsApproval(goal)
	if requiresApproval {
		target = durableJobWaitingApproval
		nextAction = "等待管理员批准"
	} else if normalizedNextRun != nil {
		target = durableJobPlanned
		nextAction = "等待下一次执行"
	}
	_, err = tx.ExecContext(ctx, `UPDATE durable_jobs SET goal_cipher=?, plan_json=?, requires_approval=?, status=?, next_action=?, next_run_at=?,
		consecutive_failures=0, last_error='', lease_owner=NULL, lease_expires_at=NULL, heartbeat_at=NULL, finished_at=NULL, updated_at=? WHERE id=?`,
		ciphertext, planJSON, boolInt(requiresApproval), target, nextAction, normalizedNextRun, now, id)
	if err != nil {
		return durableJobRecord{}, err
	}
	if err = a.appendDurableJobEvent(ctx, tx, id, "goal_updated", status, target, "user changed the goal", nextAction, actor, map[string]any{"goalLength": len([]rune(goal))}); err != nil {
		return durableJobRecord{}, err
	}
	if err = tx.Commit(); err != nil {
		return durableJobRecord{}, err
	}
	return a.durableJobRecord(ctx, id)
}

func durableJobNeedsApproval(goal string) bool {
	goal = strings.ToLower(strings.TrimSpace(goal))
	for _, word := range []string{"删除", "部署", "发布", "付款", "支付", "发送", "群发", "修改生产", "清理服务器"} {
		if strings.Contains(goal, word) {
			return true
		}
	}
	return false
}

func durableJobTitle(goal string) string {
	goal = strings.TrimSpace(goal)
	if len([]rune(goal)) > 80 {
		return string([]rune(goal)[:80]) + "…"
	}
	return goal
}

var (
	durableEveryMinutesPattern = regexp.MustCompile(`每\s*(\d{1,3})\s*分钟`)
	durableEveryHoursPattern   = regexp.MustCompile(`每\s*(\d{1,2})\s*(?:个)?小时`)
	durableClockPattern        = regexp.MustCompile(`(?:^|[^0-9])([01]?\d|2[0-3]):([0-5]\d)(?:$|[^0-9])`)
)

func durableJobPlanFromGoal(goal string) map[string]any {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return nil
	}
	plan := map[string]any{}
	if m := durableEveryMinutesPattern.FindStringSubmatch(goal); len(m) == 2 {
		if mins, err := strconv.Atoi(m[1]); err == nil && mins >= 1 {
			plan["kind"] = "recurring"
			plan["interval"] = "every_minutes"
			plan["everyMinutes"] = mins
			return plan
		}
	}
	if m := durableEveryHoursPattern.FindStringSubmatch(goal); len(m) == 2 {
		if hours, err := strconv.Atoi(m[1]); err == nil && hours >= 1 {
			plan["kind"] = "recurring"
			plan["interval"] = "every_minutes"
			plan["everyMinutes"] = hours * 60
			return plan
		}
	}
	for _, item := range []struct {
		markers  []string
		interval string
	}{
		{[]string{"每分钟"}, "minutely"},
		{[]string{"每半小时"}, "every_30m"},
		{[]string{"每小时"}, "hourly"},
		{[]string{"每两小时"}, "every_2h"},
		{[]string{"每天", "每日"}, "daily"},
		{[]string{"每周", "每星期"}, "weekly"},
	} {
		for _, marker := range item.markers {
			if strings.Contains(goal, marker) {
				plan["kind"] = "recurring"
				plan["interval"] = item.interval
				if item.interval == "daily" {
					if clock := parseClockHHMM(goal); clock != "" {
						plan["dailyTime"] = clock
					}
				}
				return plan
			}
		}
	}
	return nil
}

func parseClockHHMM(text string) string {
	m := durableClockPattern.FindStringSubmatch(text)
	if len(m) != 3 {
		return ""
	}
	hour, err1 := strconv.Atoi(m[1])
	minute, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return ""
	}
	return fmt.Sprintf("%02d:%02d", hour, minute)
}

var durableCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

func nextDurableCronRun(expr string, now time.Time) (time.Time, bool) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return time.Time{}, false
	}
	sched, err := durableCronParser.Parse(trimmed)
	if err != nil {
		return time.Time{}, false
	}
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	localNow := now.In(loc)
	next := sched.Next(localNow)
	if next.IsZero() {
		return time.Time{}, false
	}
	return next.UTC(), true
}

func durableJobNextRun(plan map[string]any, now time.Time) (time.Time, bool) {
	if rawCron, _ := plan["cron"].(string); strings.TrimSpace(rawCron) != "" {
		if next, ok := nextDurableCronRun(rawCron, now); ok {
			return next, true
		}
	}
	if rawMinutes, ok := plan["everyMinutes"]; ok {
		var mins int
		switch v := rawMinutes.(type) {
		case int:
			mins = v
		case int64:
			mins = int(v)
		case float64:
			mins = int(v)
		}
		if mins >= 1 {
			return now.Add(time.Duration(mins) * time.Minute), true
		}
	}
	interval, _ := plan["interval"].(string)
	switch strings.ToLower(strings.TrimSpace(interval)) {
	case "minutely":
		return now.Add(time.Minute), true
	case "every_15m":
		return now.Add(15 * time.Minute), true
	case "every_30m":
		return now.Add(30 * time.Minute), true
	case "hourly":
		return now.Add(time.Hour), true
	case "every_2h":
		return now.Add(2 * time.Hour), true
	case "every_6h":
		return now.Add(6 * time.Hour), true
	case "daily":
		if rawClock, _ := plan["dailyTime"].(string); strings.TrimSpace(rawClock) != "" {
			if next, ok := nextAsiaShanghaiClockRun(now, rawClock); ok {
				return next, true
			}
		}
		return now.Add(24 * time.Hour), true
	case "weekly":
		return now.Add(7 * 24 * time.Hour), true
	default:
		return time.Time{}, false
	}
}

func nextAsiaShanghaiClockRun(now time.Time, hhmm string) (time.Time, bool) {
	parts := strings.Split(strings.TrimSpace(hhmm), ":")
	if len(parts) != 2 {
		return time.Time{}, false
	}
	hour, err1 := strconv.Atoi(parts[0])
	minute, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return time.Time{}, false
	}
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	localNow := now.In(loc)
	candidate := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), hour, minute, 0, 0, loc)
	if !candidate.After(localNow) {
		candidate = candidate.Add(24 * time.Hour)
	}
	return candidate.UTC(), true
}

func shouldNotifyDurableJob(job durableJobRecord) bool {
	notify, _ := job.Plan["notify"].(bool)
	if !notify {
		return false
	}
	transport := strings.TrimSpace(job.SourceTransport)
	return transport != "" && transport != "durable" && strings.TrimSpace(job.SourceConversationRef) != ""
}

func (a *AgentRuntime) handleDurableJobDirectCommand(ctx context.Context, run runRecord, command coreDirectCommand) (agentReply, error) {
	if !run.IsAdmin {
		return agentReply{}, errAdminCommandSuppressed
	}
	actor := strings.TrimSpace(run.SenderRef)
	if actor == "" {
		return agentReply{}, coreInvalid("sender identity is required for durable jobs")
	}
	if command.DurableJobAction == "create" {
		goal := strings.TrimSpace(command.DurableJobGoal)
		value, _, err := a.createDurableJob(ctx, durableJobCreatePayload{
			OwnerID: actor, WorkspaceID: strings.TrimSpace(run.ConversationRef), BotID: strings.TrimSpace(run.AgentInstanceID),
			SourceTransport: run.Transport, SourceConversationRef: run.ConversationRef, SourceMessageID: run.MessageID,
			Title: durableJobTitle(goal), Goal: goal, Instruction: goal, Plan: durableJobPlanFromGoal(goal), RequiresApproval: durableJobNeedsApproval(goal),
			StartImmediately: boolPtr(true),
		})
		if err != nil {
			return agentReply{}, err
		}
		status := "已排队"
		if value.RequiresApproval {
			status = "等待确认"
		}
		return agentReply{Text: fmt.Sprintf("已创建长期任务：%s\n任务编号：%s\n状态：%s", value.Title, value.ID, status)}, nil
	}
	value, err := a.durableJobRecord(ctx, command.DurableJobID)
	if err != nil {
		return agentReply{}, err
	}
	if command.DurableJobAction == "update" {
		value, err = a.updateDurableJobGoal(ctx, value.ID, command.DurableJobGoal, actor)
	} else {
		value, err = a.transitionDurableJob(ctx, value.ID, command.DurableJobAction, actor)
	}
	if err != nil {
		return agentReply{}, err
	}
	labels := map[string]string{"pause": "已暂停", "resume": "已继续", "cancel": "已取消", "retry": "已安排重试", "approve": "已批准", "update": "已更新目标"}
	label := labels[command.DurableJobAction]
	if label == "" {
		label = "已更新"
	}
	return agentReply{Text: fmt.Sprintf("%s：%s\n当前状态：%s", label, value.ID, value.Status)}, nil
}

func (a *AgentRuntime) durableJobsDatabase() *sql.DB {
	if a != nil && a.configStore != nil && a.configStore.db != nil {
		return a.configStore.db
	}
	if a == nil {
		return nil
	}
	return a.db
}

func (a *AgentRuntime) durableJobsReadDatabase() *sql.DB {
	if a != nil && a.configStore != nil {
		if db := a.configStore.readOrPrimaryDB(); db != nil {
			return db
		}
	}
	if a != nil && a.readDB != nil {
		return a.readDB
	}
	return a.durableJobsDatabase()
}

func normalizeDurableJobStatus(value string) string {
	value = strings.TrimSpace(value)
	if _, ok := durableJobStatusSet[value]; ok {
		return value
	}
	return ""
}

func durableJobTransitionAllowed(from, to string) bool {
	if from == to {
		return true
	}
	switch from {
	case durableJobPlanned:
		return to == durableJobQueued || to == durableJobWaitingApproval || to == durableJobPaused || to == durableJobCancelled
	case durableJobQueued:
		return to == durableJobLeased || to == durableJobPaused || to == durableJobCancelled
	case durableJobLeased:
		return to == durableJobRunning || to == durableJobQueued || to == durableJobPaused || to == durableJobCancelled
	case durableJobRunning:
		// A running tool round may already have produced an external side effect.
		// Pause/cancel therefore cannot pretend to be terminal while the worker
		// is still executing; lease expiry or the worker result must settle it.
		return to == durableJobCheckpointed || to == durableJobWaitingApproval || to == durableJobWaitingExternal || to == durableJobRetrying || to == durableJobSucceeded || to == durableJobFailed || to == durableJobDeadLetter || to == durableJobPlanned || to == durableJobUnknownManual
	case durableJobCheckpointed:
		return to == durableJobQueued || to == durableJobRunning || to == durableJobPaused || to == durableJobCancelled
	case durableJobWaitingApproval, durableJobWaitingExternal, durableJobPaused:
		return to == durableJobQueued || to == durableJobRunning || to == durableJobCancelled
	case durableJobRetrying:
		return to == durableJobQueued || to == durableJobRunning || to == durableJobFailed || to == durableJobDeadLetter || to == durableJobCancelled
	case durableJobFailed, durableJobUnknownManual:
		return to == durableJobRetrying || to == durableJobQueued || to == durableJobCancelled || to == durableJobDeadLetter
	case durableJobCancelled:
		return to == durableJobRetrying
	case durableJobSucceeded, durableJobDeadLetter:
		return false
	default:
		return false
	}
}

func decodeDurableJobPlan(raw string) map[string]any {
	value := map[string]any{}
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &value)
	}
	return value
}

const durableJobSelectColumns = `j.id, j.owner_id, j.workspace_id, j.bot_id, j.source_transport, j.source_conversation_ref,
	j.source_message_id, j.title, j.goal_cipher, j.plan_json, j.status, j.requires_approval, j.priority,
	j.next_action, j.next_run_at, j.lease_owner, j.lease_expires_at, j.heartbeat_at, j.attempts,
	j.consecutive_failures, j.max_attempts, j.last_error, j.created_at, j.updated_at, j.started_at, j.finished_at,
	(SELECT r.result_cipher FROM durable_job_results r WHERE r.job_id = j.id ORDER BY r.attempt DESC LIMIT 1)`

func (a *AgentRuntime) scanDurableJobRow(scanner interface{ Scan(...any) error }) (durableJobRecord, error) {
	var value durableJobRecord
	var goalCipher, resultCipher []byte
	var planJSON string
	var approval int
	var nextRun, leaseOwner, leaseExpires, heartbeat, started, finished sql.NullString
	err := scanner.Scan(
		&value.ID, &value.OwnerID, &value.WorkspaceID, &value.BotID, &value.SourceTransport, &value.SourceConversationRef,
		&value.SourceMessageID, &value.Title, &goalCipher, &planJSON, &value.Status, &approval, &value.Priority,
		&value.NextAction, &nextRun, &leaseOwner, &leaseExpires, &heartbeat, &value.Attempts,
		&value.ConsecutiveFailures, &value.MaxAttempts,
		&value.LastError, &value.CreatedAt, &value.UpdatedAt, &started, &finished, &resultCipher,
	)
	if err != nil {
		return durableJobRecord{}, err
	}
	if len(goalCipher) > 0 && a.aead != nil {
		if plain, decryptErr := a.decrypt(goalCipher); decryptErr == nil {
			value.Goal = string(plain)
		} else {
			value.Goal = "[无法解密]"
		}
	}
	value.Plan = decodeDurableJobPlan(planJSON)
	value.RequiresApproval = approval == 1
	value.NextRunAt, value.LeaseOwner, value.LeaseExpiresAt, value.HeartbeatAt, value.StartedAt, value.FinishedAt = nextRun.String, leaseOwner.String, leaseExpires.String, heartbeat.String, started.String, finished.String
	if len(resultCipher) > 0 && a.aead != nil {
		if plain, decryptErr := a.decrypt(resultCipher); decryptErr == nil {
			var reply agentReply
			if json.Unmarshal(plain, &reply) == nil {
				value.ResultText = strings.TrimSpace(reply.Text)
			}
		}
	}
	return value, nil
}

func (a *AgentRuntime) durableJobRecord(ctx context.Context, id string) (durableJobRecord, error) {
	value, err := a.scanDurableJobRow(a.durableJobsReadDatabase().QueryRowContext(ctx,
		`SELECT `+durableJobSelectColumns+` FROM durable_jobs j WHERE j.id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return durableJobRecord{}, mgmtNotFound("durable job")
		}
		return durableJobRecord{}, err
	}
	return value, nil
}

func durableJobResponse(value durableJobRecord) map[string]any {
	return map[string]any{
		"id": value.ID, "ownerId": value.OwnerID, "workspaceId": value.WorkspaceID, "botId": value.BotID,
		"sourceTransport": value.SourceTransport, "sourceConversationRef": value.SourceConversationRef,
		"sourceMessageId": value.SourceMessageID, "title": value.Title, "goal": value.Goal, "plan": value.Plan,
		"status": value.Status, "requiresApproval": value.RequiresApproval, "priority": value.Priority,
		"nextAction": value.NextAction, "nextRunAt": value.NextRunAt, "leaseOwner": value.LeaseOwner,
		"leaseExpiresAt": value.LeaseExpiresAt, "heartbeatAt": value.HeartbeatAt, "attempts": value.Attempts,
		"maxAttempts": value.MaxAttempts, "lastError": value.LastError, "createdAt": value.CreatedAt,
		"updatedAt": value.UpdatedAt, "startedAt": value.StartedAt, "finishedAt": value.FinishedAt, "result": value.ResultText,
	}
}

func (a *AgentRuntime) appendDurableJobEvent(ctx context.Context, tx *sql.Tx, jobID, eventType, fromStatus, toStatus, reason, nextAction, actor string, payload any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO durable_job_events
		(job_id,event_type,from_status,to_status,reason,next_action,actor,payload_json,created_at)
		VALUES (?,?,?,?,?,?,?,?,?)`, jobID, eventType, fromStatus, toStatus, reason, nextAction, actor, string(encoded), mgmtNow())
	return err
}

func (a *AgentRuntime) createDurableJob(ctx context.Context, input durableJobCreatePayload) (durableJobRecord, bool, error) {
	if db := a.durableJobsDatabase(); db == nil {
		return durableJobRecord{}, false, errors.New("runtime database is unavailable")
	} else if err := ensureDurableJobsSchema(db); err != nil {
		return durableJobRecord{}, false, err
	}
	goal := strings.TrimSpace(input.Instruction)
	if goal == "" {
		goal = strings.TrimSpace(input.Goal)
	}
	goal, err := normalizeCoreText(goal, "goal", 8000, true)
	if err != nil {
		return durableJobRecord{}, false, err
	}
	owner, err := normalizeCoreText(input.OwnerID, "ownerId", 160, false)
	if err != nil {
		return durableJobRecord{}, false, err
	}
	if owner == "" {
		owner = "admin"
	}
	workspace, err := normalizeCoreText(input.WorkspaceID, "workspaceId", 160, false)
	if err != nil {
		return durableJobRecord{}, false, err
	}
	if workspace == "" {
		workspace = "default"
	}
	bot, err := normalizeCoreText(input.BotID, "botId", 160, false)
	if err != nil {
		return durableJobRecord{}, false, err
	}
	if bot == "" {
		bot = legacyAgentInstanceID
	}
	title, err := normalizeCoreText(input.Title, "title", 240, false)
	if err != nil {
		return durableJobRecord{}, false, err
	}
	if input.Priority == 0 {
		input.Priority = 100
	}
	if input.Priority < -10000 || input.Priority > 10000 {
		return durableJobRecord{}, false, coreInvalid("priority is out of range")
	}
	if input.MaxAttempts == 0 {
		input.MaxAttempts = 3
	}
	if input.MaxAttempts < 1 || input.MaxAttempts > 100 {
		return durableJobRecord{}, false, coreInvalid("maxAttempts is out of range")
	}
	if input.NextRunAt != "" {
		parsedNext, parseErr := time.Parse(time.RFC3339Nano, input.NextRunAt)
		if parseErr != nil {
			return durableJobRecord{}, false, coreInvalid("nextRunAt must be RFC3339")
		}
		input.NextRunAt = formatDurableTimestamp(parsedNext)
	}
	if len(input.IdempotencyKey) > 160 {
		return durableJobRecord{}, false, coreInvalid("idempotencyKey is too long")
	}
	if a.aead == nil {
		return durableJobRecord{}, false, errors.New("durable job encryption is unavailable")
	}
	ciphertext, err := a.encrypt([]byte(goal))
	if err != nil {
		return durableJobRecord{}, false, err
	}
	planJSON := "{}"
	if input.Plan == nil {
		input.Plan = durableJobPlanFromGoal(goal)
	}
	if input.Plan != nil {
		encoded, marshalErr := json.Marshal(input.Plan)
		if marshalErr != nil {
			return durableJobRecord{}, false, coreInvalid("plan must be JSON")
		}
		planJSON = string(encoded)
	}
	status := durableJobQueued
	// High-risk goals are gated even when the API caller omitted the optional
	// flag. The direct-command path already sets the flag; keeping the policy
	// here closes the management API path as well.
	input.RequiresApproval = input.RequiresApproval || durableJobNeedsApproval(goal)
	if input.RequiresApproval {
		status = durableJobWaitingApproval
	} else {
		if input.StartImmediately != nil && !*input.StartImmediately {
			status = durableJobPlanned
		}
		if input.NextRunAt != "" && status == durableJobQueued {
			status = durableJobPlanned
		}
	}
	id, err := newCoreUUID()
	if err != nil {
		return durableJobRecord{}, false, err
	}
	now := mgmtNow()
	tx, err := a.durableJobsDatabase().BeginTx(ctx, nil)
	if err != nil {
		return durableJobRecord{}, false, err
	}
	defer tx.Rollback()
	if input.IdempotencyKey != "" {
		var existing string
		lookupErr := tx.QueryRowContext(ctx, "SELECT id FROM durable_jobs WHERE owner_id=? AND workspace_id=? AND idempotency_key=?", owner, workspace, input.IdempotencyKey).Scan(&existing)
		if lookupErr == nil {
			if err = tx.Commit(); err != nil {
				return durableJobRecord{}, false, err
			}
			value, readErr := a.durableJobRecord(ctx, existing)
			return value, true, readErr
		}
		if !errors.Is(lookupErr, sql.ErrNoRows) {
			return durableJobRecord{}, false, lookupErr
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO durable_jobs
		(id,owner_id,workspace_id,bot_id,source_transport,source_conversation_ref,source_message_id,title,goal_cipher,plan_json,status,requires_approval,priority,next_action,next_run_at,attempts,max_attempts,idempotency_key,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, owner, workspace, bot, input.SourceTransport, input.SourceConversationRef, input.SourceMessageID,
		title, ciphertext, planJSON, status, boolInt(input.RequiresApproval), input.Priority, "等待调度器领取", nullable(input.NextRunAt), 0, input.MaxAttempts, input.IdempotencyKey, now, now)
	if err != nil {
		return durableJobRecord{}, false, mgmtConstraintError(err, "durable job idempotency key already exists")
	}
	if err = a.appendDurableJobEvent(ctx, tx, id, "created", "", status, "", "等待调度器领取", "admin", map[string]any{"goalLength": len([]rune(goal))}); err != nil {
		return durableJobRecord{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return durableJobRecord{}, false, err
	}
	if a.configStore != nil {
		_ = a.configStore.mgmtAudit("create", "durable_job", id, []string{"goal", "status", "plan"})
		if status == durableJobWaitingApproval && a.configStore.db != nil {
			_, _ = a.upsertExecutionReceipt(ctx, executionReceiptRecord{
				WorkspaceID: workspace,
				WorkID:      id,
				Source:      "durable_job",
				EventID:     "job:" + id,
				Seq:         1,
				Kind:        "approval_card",
				State:       "pending",
				Payload: map[string]any{
					"jobId":  id,
					"target": title,
					"scope":  "durable_job_approval",
					"goal":   truncateRunes(goal, 240),
				},
			})
		}
	}
	value, err := a.durableJobRecord(ctx, id)
	return value, false, err
}

func (a *AgentRuntime) transitionDurableJob(ctx context.Context, id, action, actor string) (durableJobRecord, error) {
	target := map[string]string{"pause": durableJobPaused, "resume": durableJobQueued, "cancel": durableJobCancelled, "retry": durableJobRetrying, "approve": durableJobQueued}[action]
	if target == "" {
		return durableJobRecord{}, coreInvalid("unsupported durable job action")
	}
	now := mgmtNow()
	tx, err := a.durableJobsDatabase().BeginTx(ctx, nil)
	if err != nil {
		return durableJobRecord{}, err
	}
	defer tx.Rollback()
	var status string
	if err = tx.QueryRowContext(ctx, "SELECT status FROM durable_jobs WHERE id=? AND source_transport<>?", id, workTransport).Scan(&status); errors.Is(err, sql.ErrNoRows) {
		return durableJobRecord{}, mgmtNotFound("durable job")
	} else if err != nil {
		return durableJobRecord{}, err
	}
	// Approval is a separate gate. A generic resume must not move an approval
	// waiting job into the queue while leaving requires_approval set, because
	// the worker deliberately refuses such a job and it would become stuck.
	if status == durableJobWaitingApproval && action != "approve" && action != "cancel" {
		return durableJobRecord{}, coreInvalid("durable job is waiting for approval")
	}
	if action == "approve" && status != durableJobWaitingApproval {
		return durableJobRecord{}, coreInvalid("durable job is not waiting for approval")
	}
	if !durableJobTransitionAllowed(status, target) {
		return durableJobRecord{}, coreInvalid("durable job cannot transition from " + status + " to " + target)
	}
	nextAction := "等待调度器领取"
	if target == durableJobPaused {
		nextAction = "等待恢复"
	}
	if target == durableJobCancelled {
		nextAction = "已结束"
	}
	approvalReset := 0
	if action == "approve" {
		approvalReset = 1
	}
	_, err = tx.ExecContext(ctx, `UPDATE durable_jobs SET status=?, requires_approval=CASE WHEN ?=1 THEN 0 ELSE requires_approval END, next_action=?,
		consecutive_failures=CASE WHEN ?='retrying' THEN 0 ELSE consecutive_failures END,
		last_error=CASE WHEN ?='retrying' THEN '' ELSE last_error END,
		lease_owner=NULL, lease_expires_at=NULL, heartbeat_at=NULL, updated_at=?, finished_at=CASE WHEN ?='cancelled' THEN ? ELSE finished_at END WHERE id=?`,
		target, approvalReset, nextAction, target, target, now, target, now, id)
	if err != nil {
		return durableJobRecord{}, err
	}
	if err = a.appendDurableJobEvent(ctx, tx, id, action, status, target, "", nextAction, actor, nil); err != nil {
		return durableJobRecord{}, err
	}
	if err = tx.Commit(); err != nil {
		return durableJobRecord{}, err
	}
	if a.configStore != nil {
		_ = a.configStore.mgmtAudit(action, "durable_job", id, []string{"status"})
		if a.configStore.db != nil && (action == "approve" || (status == durableJobWaitingApproval && action == "cancel")) {
			rcptState := "approved"
			if action == "cancel" {
				rcptState = "rejected"
			}
			_, _ = a.configStore.db.ExecContext(ctx,
				`UPDATE execution_receipts
				 SET state=?, decided_by=?, decided_at=?, updated_at=?, action_version=action_version+1
				 WHERE source='durable_job' AND event_id=? AND state='pending'`,
				rcptState, firstNonEmpty(strings.TrimSpace(actor), "admin-client"), now, now, "job:"+id)
		}
	}
	return a.durableJobRecord(ctx, id)
}

func (a *AgentRuntime) durableJobEvents(ctx context.Context, id string) ([]map[string]any, error) {
	return a.durableJobEventsLimited(ctx, id, 100)
}

func (a *AgentRuntime) durableJobEventsLimited(ctx context.Context, id string, limit int) ([]map[string]any, error) {
	if limit < 1 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := a.durableJobsReadDatabase().QueryContext(ctx, `SELECT id,event_type,from_status,to_status,reason,next_action,actor,payload_json,created_at
		FROM (
			SELECT id,event_type,from_status,to_status,reason,next_action,actor,payload_json,created_at
			FROM durable_job_events WHERE job_id=? ORDER BY id DESC LIMIT ?
		) ORDER BY id ASC`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var eventID int64
		var eventType, from, to, reason, nextAction, actor, payload, created string
		if err = rows.Scan(&eventID, &eventType, &from, &to, &reason, &nextAction, &actor, &payload, &created); err != nil {
			return nil, err
		}
		var decoded any
		if json.Unmarshal([]byte(payload), &decoded) != nil {
			decoded = map[string]any{}
		}
		items = append(items, map[string]any{"id": eventID, "eventType": eventType, "fromStatus": from, "toStatus": to, "reason": reason, "nextAction": nextAction, "actor": actor, "payload": decoded, "createdAt": created})
	}
	return items, rows.Err()
}

func (a *AgentRuntime) handleDurableJobManagement(w http.ResponseWriter, r *http.Request, path string) error {
	db := a.durableJobsDatabase()
	if db == nil {
		return errors.New("runtime database is unavailable")
	}
	if err := ensureDurableJobsSchema(db); err != nil {
		return err
	}
	if path == "/api/v1/jobs/workspace" {
		return a.handleWorkRecords(w, r)
	}
	if path == "/api/v1/jobs/workspace/archive" {
		return a.handleWorkArchive(w, r)
	}
	if path == "/api/v1/jobs" {
		if r.Method == http.MethodPost {
			var input durableJobCreatePayload
			if _, err := decodeCoreObject(r, durableJobCreateFields, "durable job", &input); err != nil {
				return err
			}
			if input.SourceTransport == workTransport {
				return coreInvalid("use the workspace route")
			}
			value, existing, err := a.createDurableJob(r.Context(), input)
			if err == nil {
				status := http.StatusCreated
				if existing {
					status = http.StatusOK
				}
				mgmtWriteData(w, status, durableJobResponse(value))
			}
			return err
		}
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit < 1 || limit > 200 {
			limit = 50
		}
		status := normalizeDurableJobStatus(r.URL.Query().Get("status"))
		query := `SELECT ` + durableJobSelectColumns + ` FROM durable_jobs j WHERE j.source_transport <> ?`
		args := []any{workTransport}
		if status != "" {
			query += " AND j.status = ?"
			args = append(args, status)
		}
		query += " ORDER BY j.priority DESC, j.updated_at DESC LIMIT ?"
		args = append(args, limit)
		rows, err := a.durableJobsReadDatabase().QueryContext(r.Context(), query, args...)
		if err != nil {
			return err
		}
		items := []map[string]any{}
		for rows.Next() {
			value, scanErr := a.scanDurableJobRow(rows)
			if scanErr != nil {
				rows.Close()
				return scanErr
			}
			items = append(items, durableJobResponse(value))
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, items)
		return nil
	}
	idPath := strings.TrimPrefix(path, "/api/v1/jobs/")
	parts := strings.Split(strings.TrimSuffix(idPath, "/"), "/")
	if len(parts) == 0 || parts[0] == "" || strings.Contains(parts[0], "?") {
		return mgmtNotFound("durable job")
	}
	if len(parts) > 2 {
		return mgmtNotFound("route")
	}
	id := parts[0]
	if len(parts) == 2 && parts[1] == "events" {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		var exists int
		if err := a.durableJobsReadDatabase().QueryRowContext(r.Context(), "SELECT 1 FROM durable_jobs WHERE id=?", id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
			return mgmtNotFound("durable job")
		} else if err != nil {
			return err
		}
		eventLimit := 100
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			if parsed, convErr := strconv.Atoi(rawLimit); convErr == nil {
				if parsed > 500 {
					eventLimit = 500
				} else if parsed >= 1 {
					eventLimit = parsed
				}
			}
		}
		events, err := a.durableJobEventsLimited(r.Context(), id, eventLimit)
		if err == nil {
			mgmtWriteData(w, http.StatusOK, events)
		}
		return err
	}
	if len(parts) == 2 {
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		value, err := a.transitionDurableJob(r.Context(), id, parts[1], "admin")
		if err == nil {
			mgmtWriteData(w, http.StatusAccepted, durableJobResponse(value))
		}
		return err
	}
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	value, err := a.durableJobRecord(r.Context(), id)
	if err == nil {
		mgmtWriteData(w, http.StatusOK, durableJobResponse(value))
	}
	return err
}

// startDurableJobReconciler owns the single low-concurrency durable worker.
// SQLite remains the queue and lease source of truth; no extra broker is
// required for a single VPS deployment.
func (a *AgentRuntime) startDurableJobReconciler(ctx context.Context) {
	a.workers.Add(2)
	go func() {
		defer a.workers.Done()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		a.reconcileDurableJobs(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.reconcileDurableJobs(ctx)
			}
		}
	}()
	go func() {
		defer a.workers.Done()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.runOneDurableJob(ctx)
			}
		}
	}()
}

func (a *AgentRuntime) reconcileDurableJobs(ctx context.Context) {
	db := a.durableJobsDatabase()
	if db == nil || ensureDurableJobsSchema(db) != nil {
		return
	}
	now := durableJobNow()
	// Fast read-only peek avoids acquiring SQLite BEGIN IMMEDIATE write locks when idle.
	var hasDue int
	peekErr := a.durableJobsReadDatabase().QueryRowContext(ctx, `SELECT 1 WHERE
		EXISTS(SELECT 1 FROM durable_jobs WHERE status='planned' AND requires_approval=0 AND next_run_at IS NOT NULL AND next_run_at <= ?) OR
		EXISTS(SELECT 1 FROM durable_jobs WHERE status='retrying' AND (next_run_at IS NULL OR next_run_at <= ?)) OR
		EXISTS(SELECT 1 FROM durable_jobs WHERE status='leased' AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?) OR
		EXISTS(SELECT 1 FROM durable_jobs WHERE status='running' AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?)`,
		now, now, now, now).Scan(&hasDue)
	if errors.Is(peekErr, sql.ErrNoRows) {
		return
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		SELECT id, status FROM durable_jobs WHERE status='planned' AND requires_approval=0 AND next_run_at IS NOT NULL AND next_run_at <= ?
		UNION ALL
		SELECT id, status FROM durable_jobs WHERE status='retrying' AND (next_run_at IS NULL OR next_run_at <= ?)
		UNION ALL
		SELECT id, status FROM durable_jobs WHERE status='leased' AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?
		UNION ALL
		SELECT id, status FROM durable_jobs WHERE status='running' AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?`,
		now, now, now, now)
	if err != nil {
		return
	}
	type dueJob struct{ id, status string }
	var due []dueJob
	for rows.Next() {
		var value dueJob
		if rows.Scan(&value.id, &value.status) != nil {
			rows.Close()
			return
		}
		due = append(due, value)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return
	}
	if rows.Close() != nil {
		return
	}
	for _, item := range due {
		target := durableJobQueued
		eventType := "scheduled"
		nextAction := "等待调度器领取"
		reason := "next_run_at reached"
		updateError := false
		lastError := ""
		switch item.status {
		case durableJobPlanned:
			updateError = true
			lastError = ""
		case durableJobRetrying:
			target = durableJobQueued
			eventType = "retry_due"
			reason = "retry backoff elapsed"
		case durableJobLeased:
			target = durableJobQueued
			eventType = "lease_expired"
			nextAction = "等待调度器领取"
			reason = "lease expired before worker started"
			updateError = true
			lastError = reason
		case durableJobRunning:
			target = durableJobUnknownManual
			eventType = "lease_expired"
			nextAction = "需要人工确认执行结果"
			reason = "running lease expired; side effect may be unknown"
			updateError = true
			lastError = reason
		}
		if updateError {
			if _, err = tx.ExecContext(ctx, `UPDATE durable_jobs SET status=?, next_action=?, lease_owner=NULL,
				lease_expires_at=NULL, heartbeat_at=NULL, updated_at=?, last_error=? WHERE id=? AND status=?`,
				target, nextAction, now, lastError, item.id, item.status); err != nil {
				return
			}
		} else {
			if _, err = tx.ExecContext(ctx, `UPDATE durable_jobs SET status=?, next_action=?, lease_owner=NULL,
				lease_expires_at=NULL, heartbeat_at=NULL, updated_at=? WHERE id=? AND status=?`,
				target, nextAction, now, item.id, item.status); err != nil {
				return
			}
		}
		if err = a.appendDurableJobEvent(ctx, tx, item.id, eventType, item.status, target, reason, nextAction, "reconciler", nil); err != nil {
			return
		}
	}
	if len(due) > 0 {
		_ = tx.Commit()
	}
}

const durableJobLeaseDuration = 2 * time.Minute

func (a *AgentRuntime) claimDurableJob(ctx context.Context, workerID string) (durableJobRecord, bool, error) {
	db := a.durableJobsDatabase()
	if db == nil {
		return durableJobRecord{}, false, errors.New("runtime database is unavailable")
	}
	now := durableJobNow()
	// Fast read-only peek prevents idle BEGIN IMMEDIATE write-lock polling every 2s.
	var hasQueued int
	peekErr := a.durableJobsReadDatabase().QueryRowContext(ctx, `SELECT 1 FROM durable_jobs
		WHERE status='queued' AND requires_approval=0
		  AND (next_run_at IS NULL OR next_run_at <= ?)
		LIMIT 1`, now).Scan(&hasQueued)
	if errors.Is(peekErr, sql.ErrNoRows) {
		return durableJobRecord{}, false, nil
	}
	if peekErr != nil {
		return durableJobRecord{}, false, peekErr
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return durableJobRecord{}, false, err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT id FROM durable_jobs
		WHERE status='queued' AND requires_approval=0
		  AND (next_run_at IS NULL OR next_run_at <= ?)
		ORDER BY priority DESC, COALESCE(next_run_at, created_at), created_at LIMIT 1`, now).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return durableJobRecord{}, false, nil
	}
	if err != nil {
		return durableJobRecord{}, false, err
	}
	leaseUntil := formatDurableTimestamp(time.Now().UTC().Add(durableJobLeaseDuration))
	result, err := tx.ExecContext(ctx, `UPDATE durable_jobs SET status='leased', lease_owner=?, lease_expires_at=?, heartbeat_at=?, attempts=attempts+1, started_at=COALESCE(started_at,?), updated_at=?, next_action='准备执行' WHERE id=? AND status='queued'`, workerID, leaseUntil, now, now, now, id)
	if err != nil {
		return durableJobRecord{}, false, err
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return durableJobRecord{}, false, nil
	}
	if err = a.appendDurableJobEvent(ctx, tx, id, "leased", durableJobQueued, durableJobLeased, "worker claimed job", "准备执行", workerID, map[string]any{"leaseExpiresAt": leaseUntil}); err != nil {
		return durableJobRecord{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return durableJobRecord{}, false, err
	}
	value, err := a.durableJobRecord(ctx, id)
	return value, true, err
}

func (a *AgentRuntime) setDurableJobRunning(ctx context.Context, jobID, workerID string) error {
	now := durableJobNow()
	leaseUntil := formatDurableTimestamp(time.Now().UTC().Add(durableJobLeaseDuration))
	tx, err := a.durableJobsDatabase().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE durable_jobs SET status='running', lease_expires_at=?, heartbeat_at=?, next_action='正在执行', updated_at=? WHERE id=? AND status='leased' AND lease_owner=?`, leaseUntil, now, now, jobID, workerID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return coreInvalid("durable job lease is no longer active")
	}
	if err = a.appendDurableJobEvent(ctx, tx, jobID, "started", durableJobLeased, durableJobRunning, "worker started execution", "正在执行", workerID, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func (a *AgentRuntime) heartbeatDurableJob(ctx context.Context, cancel context.CancelFunc, jobID, workerID string) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := durableJobNow()
			leaseUntil := formatDurableTimestamp(time.Now().UTC().Add(durableJobLeaseDuration))
			res, err := a.durableJobsDatabase().ExecContext(ctx, `UPDATE durable_jobs SET heartbeat_at=?, lease_expires_at=?, updated_at=? WHERE id=? AND status='running' AND lease_owner=?`, now, leaseUntil, now, jobID, workerID)
			if err == nil {
				if changed, aErr := res.RowsAffected(); aErr == nil && changed == 0 {
					cancel()
					return
				}
			}
		}
	}
}

var errDurableVideoStillPending = errors.New("durable video job is still pending")

func (a *AgentRuntime) durableJobRunRecord(ctx context.Context, job durableJobRecord) (runRecord, error) {
	runID, err := newCoreUUID()
	if err != nil {
		return runRecord{}, err
	}
	if a.aead == nil {
		return runRecord{}, errors.New("durable job encryption is unavailable")
	}
	inputCipher, err := a.encrypt([]byte(job.Goal))
	if err != nil {
		return runRecord{}, err
	}
	now := mgmtNow()
	conversation := strings.TrimSpace(job.SourceConversationRef)
	if conversation == "" {
		conversation = "durable:" + job.ID
	}
	transport := strings.TrimSpace(job.SourceTransport)
	if transport == "" {
		transport = "durable"
	}
	sender := strings.TrimSpace(job.OwnerID)
	if sender == "" {
		sender = "durable-worker"
	}
	replyHandle, _ := job.Plan["replyHandle"].(string)
	replyHandle = strings.TrimSpace(replyHandle)
	eventID := "durable-job:" + job.ID + ":" + strconv.Itoa(job.Attempts) + ":" + runID
	_, err = a.db.ExecContext(ctx, `INSERT INTO agent_runs
		(id,event_id,message_id,transport,transport_instance,reply_handle,conversation_ref,conversation_kind,sender_ref,agent_instance_id,memory_namespace,persona_id,input_cipher,is_admin,is_wake,is_mention_bot,ownership_reason,state,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, runID, eventID, job.SourceMessageID, transport, job.BotID, replyHandle, conversation, "private", sender, job.BotID, job.WorkspaceID, job.BotID, inputCipher, 0, 1, 0, "durable_job", "running", now, now)
	if err != nil {
		return runRecord{}, err
	}
	// A durable task must never gain administrator authority merely because a
	// worker is executing it. The job's tool policy is evaluated as a member;
	// explicit high-risk work remains visible for approval/manual handling.
	return runRecord{ID: runID, EventID: eventID, MessageID: job.SourceMessageID, Transport: transport, TransportInstance: job.BotID, ReplyHandle: replyHandle, ConversationRef: conversation, ConversationKind: "private", SenderRef: sender, AgentInstanceID: job.BotID, MemoryNamespace: job.WorkspaceID, PersonaID: job.BotID, InputCipher: inputCipher, State: "running", IsAdmin: false, IsWake: true, CreatedAt: now}, nil
}

func (a *AgentRuntime) finishDurableJob(ctx context.Context, job durableJobRecord, workerID string, run runRecord, reply agentReply, runErr error) error {
	if errors.Is(runErr, errDurableVideoStillPending) {
		now := durableJobNow()
		nextPoll := formatDurableTimestamp(time.Now().UTC().Add(8 * time.Second))
		tx, err := a.durableJobsDatabase().BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		result, err := tx.ExecContext(ctx, `UPDATE durable_jobs SET status='planned', next_action='等待视频成片', next_run_at=?, attempts=CASE WHEN attempts > 0 THEN attempts-1 ELSE 0 END, lease_owner=NULL, lease_expires_at=NULL, heartbeat_at=NULL, updated_at=? WHERE id=? AND status='running' AND lease_owner=?`, nextPoll, now, job.ID, workerID)
		if err != nil {
			return err
		}
		if changed, _ := result.RowsAffected(); changed != 1 {
			return coreInvalid("durable job lease is no longer active")
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		if run.ID != "" {
			_, _ = a.db.ExecContext(ctx, `UPDATE agent_runs SET state='succeeded', input_cipher=NULL, updated_at=? WHERE id=?`, now, run.ID)
		}
		return nil
	}
	status := durableJobSucceeded
	reason, nextAction := "执行完成", "已完成"
	lastError := ""
	consecutiveFailures := 0
	if runErr != nil {
		consecutiveFailures = job.ConsecutiveFailures + 1
		if errors.Is(runErr, errTaskExecutionUncertain) || errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded) {
			status, reason, nextAction = durableJobUnknownManual, runErr.Error(), "需要人工确认执行结果"
		} else if consecutiveFailures >= job.MaxAttempts {
			status, reason, nextAction = durableJobDeadLetter, runErr.Error(), "已超过最大重试次数"
		} else {
			status, reason, nextAction = durableJobRetrying, runErr.Error(), "等待自动重试"
		}
		lastError = strings.TrimSpace(reason)
	}
	var nextRunValue any
	if runErr == nil {
		if nextRun, ok := durableJobNextRun(job.Plan, time.Now().UTC()); ok {
			status = durableJobPlanned
			reason = "本轮执行完成"
			nextAction = "等待下一次执行"
			nextRunValue = formatDurableTimestamp(nextRun)
		}
	}
	now := durableJobNow()
	tx, err := a.durableJobsDatabase().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if runErr == nil {
		encoded, marshalErr := json.Marshal(reply)
		if marshalErr != nil {
			return marshalErr
		}
		ciphertext, encryptErr := a.encrypt(encoded)
		if encryptErr != nil {
			return encryptErr
		}
		if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO durable_job_results(job_id,attempt,result_cipher,created_at) VALUES (?,?,?,?)`, job.ID, job.Attempts, ciphertext, now); err != nil {
			return err
		}
	}
	nextRun := nextRunValue
	if status == durableJobRetrying {
		backoff := time.Duration(1<<minInt(consecutiveFailures-1, 6)) * time.Minute
		nextRun = formatDurableTimestamp(time.Now().UTC().Add(backoff))
	}
	finishedAt := any(nil)
	if status == durableJobSucceeded || status == durableJobDeadLetter || status == durableJobUnknownManual {
		finishedAt = now
	}
	result, err := tx.ExecContext(ctx, `UPDATE durable_jobs SET status=?, next_action=?, next_run_at=?, consecutive_failures=?, last_error=?, lease_owner=NULL, lease_expires_at=NULL, heartbeat_at=NULL, updated_at=?, finished_at=? WHERE id=? AND status='running' AND lease_owner=?`,
		status, nextAction, nextRun, consecutiveFailures, lastError, now, finishedAt, job.ID, workerID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return coreInvalid("durable job lease is no longer active")
	}
	if err = a.appendDurableJobEvent(ctx, tx, job.ID, "finished", durableJobRunning, status, reason, nextAction, workerID, map[string]any{"attempt": job.Attempts}); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// The runtime and control-plane databases are normally separate, but tests
	// and small installs may point both handles at the same SQLite file. Update
	// the synthetic run only after committing the job transaction so a single
	// connection cannot deadlock itself.
	if run.ID != "" {
		runState := "succeeded"
		if runErr != nil {
			runState = "failed"
		}
		_, _ = a.db.ExecContext(ctx, `UPDATE agent_runs SET state=?, error_code=?, input_cipher=NULL, updated_at=? WHERE id=?`, runState, lastError, now, run.ID)
		if runErr == nil && (strings.TrimSpace(reply.Text) != "" || len(reply.Attachments) > 0) {
			a.publishCompanionEvent(companionEvent{
				Type:      "job_completed",
				Title:     job.Title,
				Text:      strings.TrimSpace(reply.Text),
				PersonaID: run.PersonaID,
				Severity:  "info",
				Data:      map[string]any{"jobId": job.ID, "status": status},
			})
		} else if status == durableJobDeadLetter || status == durableJobUnknownManual {
			a.publishCompanionEvent(companionEvent{
				Type:      "job_completed",
				Title:     job.Title,
				Text:      fmt.Sprintf("定时任务「%s」执行失败：%s", job.Title, reason),
				PersonaID: run.PersonaID,
				Severity:  "warning",
				Data:      map[string]any{"jobId": job.ID, "status": status},
			})
		}
		if shouldNotifyDurableJob(job) && a != nil && a.db != nil {
			if runErr == nil && (strings.TrimSpace(reply.Text) != "" || len(reply.Attachments) > 0) {
				if deliverErr := a.enqueueAgentReply(run, reply, ""); deliverErr != nil {
					log.Printf("durable job %s outbox notify failed: %v", job.ID, deliverErr)
				}
			} else if status == durableJobDeadLetter || status == durableJobUnknownManual {
				notice := fmt.Sprintf("定时任务「%s」（%s）执行失败：%s", job.Title, job.ID, reason)
				if deliverErr := a.enqueueAgentReply(run, agentReply{Text: notice}, "durable_job_failed"); deliverErr != nil {
					log.Printf("durable job %s failure notify failed: %v", job.ID, deliverErr)
				}
			}
		}
	}
	return nil
}

func (a *AgentRuntime) runOneDurableJob(ctx context.Context) {
	workerID := "durable-worker"
	job, claimed, err := a.claimDurableJob(ctx, workerID)
	if err != nil || !claimed {
		return
	}
	if err = a.setDurableJobRunning(ctx, job.ID, workerID); err != nil {
		return
	}
	job.Status = durableJobRunning
	run, err := a.durableJobRunRecord(ctx, job)
	if err != nil {
		finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer finishCancel()
		_ = a.finishDurableJob(finishCtx, job, workerID, runRecord{}, agentReply{}, err)
		return
	}
	jobCtx, cancel := context.WithCancel(ctx)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		a.heartbeatDurableJob(jobCtx, cancel, job.ID, workerID)
	}()
	var reply agentReply
	if kind, _ := job.Plan["kind"].(string); kind == "video_poll" {
		reply, err = a.executeDurableVideoPoll(jobCtx, job)
	} else if a.durableJobRun != nil {
		reply, err = a.durableJobRun(jobCtx, run, job.Goal)
	} else {
		reply, err = a.generate(jobCtx, run, job.Goal)
	}
	cancel()
	<-heartbeatDone
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer finishCancel()
	if finishErr := a.finishDurableJob(finishCtx, job, workerID, run, reply, err); finishErr != nil {
		log.Printf("durable job %s finish failed: %v", job.ID, finishErr)
	}
}
