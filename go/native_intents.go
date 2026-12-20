package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	nativeIntentsPath          = "/api/v1/native-intents"
	nativeIntentsReconcilePath = "/api/v1/native-intents/reconcile"

	nativeContextFullTurnInterval = 8
	nativeContextFullMaxAge       = 30 * time.Minute
)

type nativeDispatchIntent struct {
	IntentID      string `json:"intentId"`
	WorkID        string `json:"workId,omitempty"`
	SessionID     string `json:"sessionId,omitempty"`
	ExecutorID    string `json:"executorId"`
	AgentID       string `json:"agentId"`
	ActionVersion int    `json:"actionVersion"`
	State         string `json:"state"`
	PromptDigest  string `json:"promptDigest,omitempty"`
	ThreadID      string `json:"threadId,omitempty"`
	ResultRef     string `json:"resultRef,omitempty"`
	LastError     string `json:"lastError,omitempty"`
	HeartbeatAt   string `json:"heartbeatAt"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

func isTerminalIntentState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "completed", "failed", "cancelled":
		return true
	default:
		return false
	}
}

func digestPromptText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}

// prepareNativeDispatchIntent persists a write-intent BEFORE any external runner process
// or Bridge call is invoked. If the same intentId was already recorded, it returns the
// existing intent and duplicate=true so callers never blindly execute the same side effect twice.
func (a *AgentRuntime) prepareNativeDispatchIntent(ctx context.Context, intent nativeDispatchIntent) (nativeDispatchIntent, bool, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return intent, false, errors.New("config store unavailable")
	}
	if strings.TrimSpace(intent.IntentID) == "" {
		id, err := randomID("nint")
		if err != nil {
			return intent, false, err
		}
		intent.IntentID = id
	}
	if strings.TrimSpace(intent.ExecutorID) == "" {
		intent.ExecutorID = "local_core"
	}
	if intent.ActionVersion <= 0 {
		intent.ActionVersion = 1
	}
	now := mgmtNow()
	intent.State = "prepared"
	intent.HeartbeatAt = now
	intent.CreatedAt = now
	intent.UpdatedAt = now

	res, err := a.configStore.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO native_dispatch_intents (
			intent_id, work_id, session_id, executor_id, agent_id, action_version, state,
			prompt_digest, thread_id, result_ref, last_error, heartbeat_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		intent.IntentID, intent.WorkID, intent.SessionID, intent.ExecutorID, intent.AgentID,
		intent.ActionVersion, intent.State, intent.PromptDigest, intent.ThreadID, intent.ResultRef,
		intent.LastError, intent.HeartbeatAt, intent.CreatedAt, intent.UpdatedAt)
	if err != nil {
		return intent, false, err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		existing, getErr := a.getNativeDispatchIntent(ctx, intent.IntentID)
		if getErr != nil {
			return intent, true, getErr
		}
		return existing, true, nil
	}
	return intent, false, nil
}

func (a *AgentRuntime) getNativeDispatchIntent(ctx context.Context, intentID string) (nativeDispatchIntent, error) {
	var rec nativeDispatchIntent
	err := a.configStore.readOrPrimaryDB().QueryRowContext(ctx, `
		SELECT intent_id, work_id, session_id, executor_id, agent_id, action_version, state,
		       prompt_digest, thread_id, result_ref, last_error, heartbeat_at, created_at, updated_at
		FROM native_dispatch_intents WHERE intent_id = ?`, intentID).Scan(
		&rec.IntentID, &rec.WorkID, &rec.SessionID, &rec.ExecutorID, &rec.AgentID, &rec.ActionVersion,
		&rec.State, &rec.PromptDigest, &rec.ThreadID, &rec.ResultRef, &rec.LastError,
		&rec.HeartbeatAt, &rec.CreatedAt, &rec.UpdatedAt)
	return rec, err
}

func (a *AgentRuntime) updateNativeDispatchIntentState(ctx context.Context, intentID, nextState, threadID, resultRef, lastError string) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil || strings.TrimSpace(intentID) == "" {
		return nil
	}
	now := mgmtNow()
	_, err := a.configStore.db.ExecContext(ctx, `
		UPDATE native_dispatch_intents
		SET state = ?,
		    thread_id = CASE WHEN ? != '' THEN ? ELSE thread_id END,
		    result_ref = CASE WHEN ? != '' THEN ? ELSE result_ref END,
		    last_error = CASE WHEN ? != '' THEN ? ELSE last_error END,
		    heartbeat_at = ?,
		    updated_at = ?,
		    action_version = action_version + 1
		WHERE intent_id = ?
		  AND state NOT IN ('completed','failed','cancelled')`,
		nextState, threadID, threadID, resultRef, resultRef, lastError, lastError, now, now, intentID)
	return err
}

func (a *AgentRuntime) touchNativeDispatchIntentHeartbeat(ctx context.Context, intentID string) {
	if a == nil || a.configStore == nil || a.configStore.db == nil || strings.TrimSpace(intentID) == "" {
		return
	}
	now := mgmtNow()
	_, _ = a.configStore.db.ExecContext(ctx, `
		UPDATE native_dispatch_intents
		SET heartbeat_at = ?, updated_at = ?
		WHERE intent_id = ? AND state IN ('dispatched','running','waiting_human')`,
		now, now, intentID)
}

// reconcileCrashedNativeIntents runs on startup to convert any leftover non-terminal
// in-flight intents into 'unknown_after_crash' and persist a visible 'unknown_after_crash'
// command receipt, guaranteeing crashes never trigger silent duplicate side effects.
func (a *AgentRuntime) reconcileCrashedNativeIntents(ctx context.Context) (int, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return 0, nil
	}
	rows, err := a.configStore.db.QueryContext(ctx, `
		SELECT intent_id, work_id, session_id, executor_id, agent_id, action_version, state,
		       prompt_digest, thread_id, result_ref, last_error, heartbeat_at, created_at, updated_at
		FROM native_dispatch_intents
		WHERE state IN ('prepared','dispatched','running')`)
	if err != nil {
		return 0, err
	}
	var stale []nativeDispatchIntent
	for rows.Next() {
		var rec nativeDispatchIntent
		if scanErr := rows.Scan(
			&rec.IntentID, &rec.WorkID, &rec.SessionID, &rec.ExecutorID, &rec.AgentID, &rec.ActionVersion,
			&rec.State, &rec.PromptDigest, &rec.ThreadID, &rec.ResultRef, &rec.LastError,
			&rec.HeartbeatAt, &rec.CreatedAt, &rec.UpdatedAt,
		); scanErr != nil {
			rows.Close()
			return 0, scanErr
		}
		stale = append(stale, rec)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	_ = rows.Close()

	now := mgmtNow()
	recovered := 0
	for _, item := range stale {
		res, execErr := a.configStore.db.ExecContext(ctx, `
			UPDATE native_dispatch_intents
			SET state = 'unknown_after_crash',
			    last_error = '进程异常中断，外部执行结果未知；请先核实工作区现状再决定是否重发。',
			    updated_at = ?,
			    action_version = action_version + 1
			WHERE intent_id = ? AND state IN ('prepared','dispatched','running')`,
			now, item.IntentID)
		if execErr != nil {
			return recovered, execErr
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			continue
		}
		recovered++
		_, _ = a.upsertExecutionReceipt(ctx, executionReceiptRecord{
			SessionID: item.SessionID,
			WorkID:    item.WorkID,
			Source:    item.AgentID,
			EventID:   item.IntentID + ":crash_unknown",
			Seq:       1,
			Kind:      "command_receipt",
			State:     "unknown_after_crash",
			Payload: map[string]any{
				"agent":           item.AgentID,
				"device":          item.ExecutorID,
				"intentId":        item.IntentID,
				"thread":          item.ThreadID,
				"exitCode":        "unknown",
				"redactedCommand": fmt.Sprintf("%s intent=%s (interrupted)", item.AgentID, item.IntentID),
				"output":          "进程重启时发现未收口的写前意图，外部执行结果未知，系统已阻止自动重跑。请核对目标工作区改动后点击「核实状态」。",
				"truncated":       false,
			},
		})
	}
	return recovered, nil
}

func (a *AgentRuntime) listNativeDispatchIntents(ctx context.Context, sessionID, workID, state string, limit int) ([]nativeDispatchIntent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := `SELECT intent_id, work_id, session_id, executor_id, agent_id, action_version, state,
	                 prompt_digest, thread_id, result_ref, last_error, heartbeat_at, created_at, updated_at
	          FROM native_dispatch_intents WHERE 1=1`
	var args []any
	if s := strings.TrimSpace(sessionID); s != "" {
		query += ` AND session_id = ?`
		args = append(args, s)
	}
	if w := strings.TrimSpace(workID); w != "" {
		query += ` AND work_id = ?`
		args = append(args, w)
	}
	if st := strings.TrimSpace(state); st != "" {
		query += ` AND state = ?`
		args = append(args, st)
	}
	query += ` ORDER BY updated_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []nativeDispatchIntent{}
	for rows.Next() {
		var rec nativeDispatchIntent
		if scanErr := rows.Scan(
			&rec.IntentID, &rec.WorkID, &rec.SessionID, &rec.ExecutorID, &rec.AgentID, &rec.ActionVersion,
			&rec.State, &rec.PromptDigest, &rec.ThreadID, &rec.ResultRef, &rec.LastError,
			&rec.HeartbeatAt, &rec.CreatedAt, &rec.UpdatedAt,
		); scanErr != nil {
			return nil, scanErr
		}
		items = append(items, rec)
	}
	return items, rows.Err()
}

func (a *AgentRuntime) handleNativeIntents(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	items, err := a.listNativeDispatchIntents(
		r.Context(),
		r.URL.Query().Get("sessionId"),
		r.URL.Query().Get("workId"),
		r.URL.Query().Get("state"),
		50,
	)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"items": items})
	return nil
}

// handleNativeIntentsReconcile explicitly reconciles an 'unknown_after_crash' intent
// after human/tool inspection, moving it to 'completed' (verified externally) or 'cancelled'
// so users never accidentally trigger duplicate executions.
func (a *AgentRuntime) handleNativeIntentsReconcile(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		IntentID   string `json:"intentId"`
		Resolution string `json:"resolution"` // verified_completed | mark_cancelled
		Note       string `json:"note"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("intentId", "resolution", "note"), "native intent reconcile", &body); err != nil {
		return err
	}
	body.IntentID = strings.TrimSpace(body.IntentID)
	body.Resolution = strings.ToLower(strings.TrimSpace(body.Resolution))
	if body.IntentID == "" {
		return coreInvalid("缺少 intentId")
	}
	var nextState string
	switch body.Resolution {
	case "verified_completed":
		nextState = "completed"
	case "mark_cancelled":
		nextState = "cancelled"
	default:
		return coreInvalid("resolution 必须为 verified_completed 或 mark_cancelled")
	}

	ctx := r.Context()
	existing, err := a.getNativeDispatchIntent(ctx, body.IntentID)
	if errors.Is(err, sql.ErrNoRows) {
		return mgmtNotFound("native intent")
	}
	if err != nil {
		return err
	}
	if isTerminalIntentState(existing.State) {
		return &coreAPIError{
			status:  http.StatusConflict,
			code:    "intent_already_terminal",
			message: fmt.Sprintf("意图 %s 已进入终态（%s），无需重复核销。", existing.IntentID, existing.State),
		}
	}

	now := mgmtNow()
	note := truncateRunes(strings.TrimSpace(body.Note), 400)
	res, err := a.configStore.db.ExecContext(ctx, `
		UPDATE native_dispatch_intents
		SET state = ?, last_error = ?, updated_at = ?, action_version = action_version + 1
		WHERE intent_id = ? AND state = ?`,
		nextState, note, now, existing.IntentID, existing.State)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected != 1 {
		return &coreAPIError{
			status:  http.StatusConflict,
			code:    "intent_conflict",
			message: "该意图状态已被并发更新，请刷新后再核实。",
		}
	}
	// Update corresponding unknown_after_crash receipt if present.
	receiptState := "verified"
	if nextState == "cancelled" {
		receiptState = "cancelled"
	}
	_, _ = a.configStore.db.ExecContext(ctx, `
		UPDATE execution_receipts
		SET state = ?, updated_at = ?, action_version = action_version + 1
		WHERE event_id = ? AND state = 'unknown_after_crash'`,
		receiptState, now, existing.IntentID+":crash_unknown")

	updated, err := a.getNativeDispatchIntent(ctx, existing.IntentID)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, updated)
	return nil
}

// evaluateNativeContextDelta determines whether project rules / confirmed results should
// be injected in full or as a lightweight delta reminder to protect Prompt Cache hit rates.
// Full injection occurs on: first turn, explicit newThread, digest change, every 8 turns,
// or >= 30 minutes since the last full injection.
func (a *AgentRuntime) evaluateNativeContextDelta(ctx context.Context, scopeKey, contextBody string, forceFull bool, now time.Time) (injectFull bool, mode string) {
	if strings.TrimSpace(contextBody) == "" {
		return false, "empty"
	}
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return true, "full"
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	digest := digestPromptText(contextBody)
	nowStr := now.UTC().Format(time.RFC3339Nano)

	var prevDigest, lastFullAtStr string
	var turnCount, lastFullTurn int
	err := a.configStore.db.QueryRowContext(ctx,
		`SELECT context_digest, turn_count, last_full_turn, last_full_at FROM native_context_sync WHERE scope_key = ?`,
		scopeKey).Scan(&prevDigest, &turnCount, &lastFullTurn, &lastFullAtStr)

	nextTurn := turnCount + 1
	shouldFull := forceFull || errors.Is(err, sql.ErrNoRows) || err != nil || prevDigest != digest
	if !shouldFull {
		if nextTurn-lastFullTurn >= nativeContextFullTurnInterval {
			shouldFull = true
		} else if parsed, parseErr := time.Parse(time.RFC3339Nano, lastFullAtStr); parseErr != nil || now.Sub(parsed) >= nativeContextFullMaxAge {
			shouldFull = true
		}
	}

	if shouldFull {
		_, _ = a.configStore.db.ExecContext(ctx, `
			INSERT INTO native_context_sync (scope_key, context_digest, turn_count, last_full_turn, last_full_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(scope_key) DO UPDATE SET
				context_digest = excluded.context_digest,
				turn_count = excluded.turn_count,
				last_full_turn = excluded.last_full_turn,
				last_full_at = excluded.last_full_at,
				updated_at = excluded.updated_at`,
			scopeKey, digest, nextTurn, nextTurn, nowStr, nowStr)
		return true, "full"
	}

	_, _ = a.configStore.db.ExecContext(ctx, `
		UPDATE native_context_sync
		SET turn_count = ?, updated_at = ?
		WHERE scope_key = ?`,
		nextTurn, nowStr, scopeKey)
	return false, "delta"
}
