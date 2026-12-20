package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"erdai-agent-core/internal/textguard"
)

const (
	executionReceiptsPath = "/api/v1/execution-receipts"
	approvalsDecidePath   = "/api/v1/approvals/decide"
	maxCommandReceiptSize = 12 * 1024
)

type executionReceiptRecord struct {
	ID            string         `json:"id"`
	WorkspaceID   string         `json:"workspaceId"`
	SessionID     string         `json:"sessionId,omitempty"`
	WorkID        string         `json:"workId,omitempty"`
	RunID         string         `json:"runId,omitempty"`
	Source        string         `json:"source"`
	EventID       string         `json:"eventId"`
	Seq           int            `json:"seq"`
	Kind          string         `json:"kind"` // approval_card | diff_card | command_receipt | decision_card
	State         string         `json:"state"`
	ActionVersion int            `json:"actionVersion"`
	ExpiresAt     string         `json:"expiresAt,omitempty"`
	Payload       map[string]any `json:"payload"`
	DecidedBy     string         `json:"decidedBy,omitempty"`
	DecidedAt     string         `json:"decidedAt,omitempty"`
	CreatedAt     string         `json:"createdAt"`
	UpdatedAt     string         `json:"updatedAt"`
}

func isTerminalReceiptState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "approved", "rejected", "expired", "verified", "failed", "cancelled", "completed", "local_stopped", "answered":
		return true
	default:
		return false
	}
}

// sanitizeCommandReceipt masks credentials and keeps head 1/3 + tail 2/3 when output exceeds 12KB.
func sanitizeCommandReceipt(cmd, output string) (redactedCmd string, boundedOutput string, truncated bool) {
	return textguard.SanitizeCommandReceipt(cmd, output, maxCommandReceiptSize)
}

func (a *AgentRuntime) upsertExecutionReceipt(ctx context.Context, rec executionReceiptRecord) (executionReceiptRecord, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return rec, errors.New("config store unavailable")
	}
	db := a.configStore.db
	if strings.TrimSpace(rec.WorkspaceID) == "" {
		rec.WorkspaceID = "default"
	}
	if strings.TrimSpace(rec.Source) == "" {
		rec.Source = "core"
	}
	if strings.TrimSpace(rec.EventID) == "" {
		id, err := randomID("ev")
		if err != nil {
			return rec, err
		}
		rec.EventID = id
	}
	if rec.ActionVersion <= 0 {
		rec.ActionVersion = 1
	}
	if rec.Payload == nil {
		rec.Payload = map[string]any{}
	}
	payloadRaw, err := json.Marshal(rec.Payload)
	if err != nil {
		return rec, err
	}
	now := mgmtNow()

	// Execute idempotency lookup + upsert atomically inside BEGIN IMMEDIATE transaction
	// to prevent TOCTOU rollbacks and terminal-to-terminal overwrites.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return rec, err
	}
	defer tx.Rollback()

	var existingID, existingState string
	var existingVer int
	err = tx.QueryRowContext(ctx,
		`SELECT id, state, action_version FROM execution_receipts WHERE workspace_id=? AND source=? AND event_id=? AND seq=?`,
		rec.WorkspaceID, rec.Source, rec.EventID, rec.Seq).Scan(&existingID, &existingState, &existingVer)
	if err == nil {
		// Strict terminal state protection: once a receipt reaches ANY terminal state
		// (approved/rejected/expired/verified/failed/cancelled/completed/local_stopped),
		// never allow subsequent upserts to overwrite it with either non-terminal or another terminal state.
		if isTerminalReceiptState(existingState) || existingState == rec.State {
			return scanExecutionReceipt(tx.QueryRowContext(ctx,
				`SELECT id, workspace_id, session_id, work_id, run_id, source, event_id, seq, kind, state,
				        action_version, expires_at, payload_json, decided_by, decided_at, created_at, updated_at
				 FROM execution_receipts WHERE id=?`, existingID))
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE execution_receipts SET state=?, payload_json=?, updated_at=?
			 WHERE id=? AND state NOT IN ('approved','rejected','expired','verified','failed','cancelled','completed','local_stopped','answered')`,
			rec.State, string(payloadRaw), now, existingID)
		if err != nil {
			return rec, err
		}
		updated, scanErr := scanExecutionReceipt(tx.QueryRowContext(ctx,
			`SELECT id, workspace_id, session_id, work_id, run_id, source, event_id, seq, kind, state,
			        action_version, expires_at, payload_json, decided_by, decided_at, created_at, updated_at
			 FROM execution_receipts WHERE id=?`, existingID))
		if scanErr != nil {
			return rec, scanErr
		}
		if err = tx.Commit(); err != nil {
			return rec, err
		}
		return updated, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return rec, err
	}

	if strings.TrimSpace(rec.ID) == "" {
		id, idErr := randomID("rcpt")
		if idErr != nil {
			return rec, idErr
		}
		rec.ID = id
	}
	rec.CreatedAt = now
	rec.UpdatedAt = now
	_, err = tx.ExecContext(ctx, `INSERT INTO execution_receipts(
		id, workspace_id, session_id, work_id, run_id, source, event_id, seq, kind, state,
		action_version, expires_at, payload_json, decided_by, decided_at, created_at, updated_at
	) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.WorkspaceID, rec.SessionID, rec.WorkID, rec.RunID, rec.Source, rec.EventID, rec.Seq,
		rec.Kind, rec.State, rec.ActionVersion, rec.ExpiresAt, string(payloadRaw),
		rec.DecidedBy, rec.DecidedAt, rec.CreatedAt, rec.UpdatedAt)
	if err != nil {
		return rec, err
	}
	if err = tx.Commit(); err != nil {
		return rec, err
	}
	return rec, nil
}

func scanExecutionReceipt(scanner interface{ Scan(...any) error }) (executionReceiptRecord, error) {
	var rec executionReceiptRecord
	var payloadJSON string
	if err := scanner.Scan(
		&rec.ID, &rec.WorkspaceID, &rec.SessionID, &rec.WorkID, &rec.RunID,
		&rec.Source, &rec.EventID, &rec.Seq, &rec.Kind, &rec.State,
		&rec.ActionVersion, &rec.ExpiresAt, &payloadJSON,
		&rec.DecidedBy, &rec.DecidedAt, &rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return rec, err
	}
	rec.Payload = map[string]any{}
	_ = json.Unmarshal([]byte(payloadJSON), &rec.Payload)
	return rec, nil
}

func (a *AgentRuntime) getExecutionReceipt(ctx context.Context, id string) (executionReceiptRecord, error) {
	return scanExecutionReceipt(a.configStore.readOrPrimaryDB().QueryRowContext(ctx,
		`SELECT id, workspace_id, session_id, work_id, run_id, source, event_id, seq, kind, state,
		        action_version, expires_at, payload_json, decided_by, decided_at, created_at, updated_at
		 FROM execution_receipts WHERE id=?`, id))
}

func (a *AgentRuntime) listExecutionReceipts(ctx context.Context, sessionID, workID string, limit int) ([]executionReceiptRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	readDB := a.configStore.readOrPrimaryDB()
	var rows *sql.Rows
	var err error
	if sessionID != "" && workID != "" {
		rows, err = readDB.QueryContext(ctx,
			`SELECT id, workspace_id, session_id, work_id, run_id, source, event_id, seq, kind, state,
			        action_version, expires_at, payload_json, decided_by, decided_at, created_at, updated_at
			 FROM execution_receipts WHERE session_id=? OR work_id=? ORDER BY created_at DESC LIMIT ?`,
			sessionID, workID, limit)
	} else if sessionID != "" {
		rows, err = readDB.QueryContext(ctx,
			`SELECT id, workspace_id, session_id, work_id, run_id, source, event_id, seq, kind, state,
			        action_version, expires_at, payload_json, decided_by, decided_at, created_at, updated_at
			 FROM execution_receipts WHERE session_id=? ORDER BY created_at DESC LIMIT ?`,
			sessionID, limit)
	} else if workID != "" {
		rows, err = readDB.QueryContext(ctx,
			`SELECT id, workspace_id, session_id, work_id, run_id, source, event_id, seq, kind, state,
			        action_version, expires_at, payload_json, decided_by, decided_at, created_at, updated_at
			 FROM execution_receipts WHERE work_id=? ORDER BY created_at DESC LIMIT ?`,
			workID, limit)
	} else {
		rows, err = readDB.QueryContext(ctx,
			`SELECT id, workspace_id, session_id, work_id, run_id, source, event_id, seq, kind, state,
			        action_version, expires_at, payload_json, decided_by, decided_at, created_at, updated_at
			 FROM execution_receipts ORDER BY created_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []executionReceiptRecord{}
	for rows.Next() {
		item, scanErr := scanExecutionReceipt(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (a *AgentRuntime) handleExecutionReceipts(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		sessionID := strings.TrimSpace(r.URL.Query().Get("sessionId"))
		workID := strings.TrimSpace(r.URL.Query().Get("workId"))
		items, err := a.listExecutionReceipts(r.Context(), sessionID, workID, 50)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"items": items})
		return nil
	case http.MethodPost:
		var body struct {
			SessionID     string         `json:"sessionId"`
			WorkID        string         `json:"workId"`
			RunID         string         `json:"runId"`
			Source        string         `json:"source"`
			EventID       string         `json:"eventId"`
			Seq           int            `json:"seq"`
			Kind          string         `json:"kind"`
			State         string         `json:"state"`
			ActionVersion int            `json:"actionVersion"`
			ExpiresAt     string         `json:"expiresAt"`
			Payload       map[string]any `json:"payload"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet(
			"sessionId", "workId", "runId", "source", "eventId", "seq", "kind", "state", "actionVersion", "expiresAt", "payload",
		), "execution receipt", &body); err != nil {
			return err
		}
		switch body.Kind {
		case "approval_card", "diff_card", "command_receipt", "decision_card":
		default:
			return coreInvalid("kind 必须为 approval_card、diff_card、command_receipt 或 decision_card")
		}
		if strings.TrimSpace(body.State) == "" {
			body.State = "pending"
		}
		if body.Kind == "command_receipt" && body.Payload != nil {
			cmd, _ := body.Payload["command"].(string)
			out, _ := body.Payload["output"].(string)
			rCmd, bOut, trunc := sanitizeCommandReceipt(cmd, out)
			body.Payload["redactedCommand"] = rCmd
			body.Payload["output"] = bOut
			body.Payload["truncated"] = trunc
			delete(body.Payload, "command")
			if _, ok := body.Payload["exitCode"]; !ok {
				body.Payload["exitCode"] = "unknown"
			}
		}
		rec, err := a.upsertExecutionReceipt(r.Context(), executionReceiptRecord{
			SessionID:     strings.TrimSpace(body.SessionID),
			WorkID:        strings.TrimSpace(body.WorkID),
			RunID:         strings.TrimSpace(body.RunID),
			Source:        strings.TrimSpace(body.Source),
			EventID:       strings.TrimSpace(body.EventID),
			Seq:           body.Seq,
			Kind:          body.Kind,
			State:         strings.TrimSpace(body.State),
			ActionVersion: body.ActionVersion,
			ExpiresAt:     strings.TrimSpace(body.ExpiresAt),
			Payload:       body.Payload,
		})
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusCreated, rec)
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) registerApprovalWaiter(receiptID string) chan string {
	ch := make(chan string, 1)
	a.approvalWaitersMu.Lock()
	if a.approvalWaiters == nil {
		a.approvalWaiters = map[string]chan string{}
	}
	a.approvalWaiters[receiptID] = ch
	a.approvalWaitersMu.Unlock()
	return ch
}

func (a *AgentRuntime) unregisterApprovalWaiter(receiptID string) {
	a.approvalWaitersMu.Lock()
	delete(a.approvalWaiters, receiptID)
	a.approvalWaitersMu.Unlock()
}

func (a *AgentRuntime) notifyApprovalWaiter(receiptID, state string) {
	a.approvalWaitersMu.Lock()
	ch := a.approvalWaiters[receiptID]
	delete(a.approvalWaiters, receiptID)
	a.approvalWaitersMu.Unlock()
	if ch != nil {
		select {
		case ch <- state:
		default:
		}
	}
}

// handleApprovalsDecide enforces Core single-authority approval across desktop,
// mobile and Bridge clients: concurrent clicks yield exactly one winner (409 on loser),
// and expired approvals fail closed without touching the target worktree.
func (a *AgentRuntime) handleApprovalsDecide(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		ID            string `json:"id"`
		ActionVersion int    `json:"actionVersion"`
		Decision      string `json:"decision"` // approve | reject
		ActorDevice   string `json:"actorDevice"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("id", "actionVersion", "decision", "actorDevice"), "approval decision", &body); err != nil {
		return err
	}
	body.ID = strings.TrimSpace(body.ID)
	body.Decision = strings.ToLower(strings.TrimSpace(body.Decision))
	if body.ID == "" || (body.Decision != "approve" && body.Decision != "reject") {
		return coreInvalid("请提供有效的审批编号与决策（approve/reject）")
	}
	if body.ActionVersion <= 0 {
		return coreInvalid("缺少有效的 actionVersion")
	}
	actor := truncateRunes(strings.TrimSpace(body.ActorDevice), 64)
	if actor == "" {
		actor = "admin-client"
	}

	ctx := r.Context()
	rec, err := a.getExecutionReceipt(ctx, body.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return mgmtNotFound("approval")
	}
	if err != nil {
		return err
	}
	if rec.Kind != "approval_card" {
		return coreInvalid("目标回执不是可审批卡片")
	}

	// Verify pending state BEFORE evaluating expiration so already-decided receipts
	// return 409 approval_conflict rather than falsely reporting approval_expired.
	if rec.State != "pending" {
		return &coreAPIError{
			status:  http.StatusConflict,
			code:    "approval_conflict",
			message: fmt.Sprintf("该审批已被其他端处理（当前状态：%s），本次重复提交已拒绝。", rec.State),
		}
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	// Fail closed on expired or unparseable approval timestamps before any execution happens.
	if rec.ExpiresAt != "" {
		exp, parseErr := time.Parse(time.RFC3339Nano, rec.ExpiresAt)
		if parseErr != nil || !now.Before(exp) {
			_, _ = a.configStore.db.ExecContext(ctx,
				`UPDATE execution_receipts SET state='expired', updated_at=?, action_version=action_version+1 WHERE id=? AND state='pending'`,
				nowStr, rec.ID)
			a.notifyApprovalWaiter(rec.ID, "expired")
			return &coreAPIError{
				status:  http.StatusConflict,
				code:    "approval_expired",
				message: "该审批计划已过期，已自动失效且未触碰目标文件，请重新生成计划。",
			}
		}
	}

	nextState := "approved"
	if body.Decision == "reject" {
		nextState = "rejected"
	}

	res, err := a.configStore.db.ExecContext(ctx,
		`UPDATE execution_receipts
		 SET state=?, decided_by=?, decided_at=?, updated_at=?, action_version=action_version+1
		 WHERE id=? AND state='pending' AND action_version=?`,
		nextState, actor, nowStr, nowStr, rec.ID, body.ActionVersion)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected != 1 {
		latest, _ := a.getExecutionReceipt(ctx, rec.ID)
		return &coreAPIError{
			status:  http.StatusConflict,
			code:    "approval_conflict",
			message: fmt.Sprintf("该审批已被其他端处理（当前状态：%s），本次重复提交已拒绝。", latest.State),
		}
	}

	updated, err := a.getExecutionReceipt(ctx, rec.ID)
	if err != nil {
		return err
	}
	a.notifyApprovalWaiter(updated.ID, updated.State)

	// If approved and linked to a work record with a proposed local write plan, run the
	// locked two-phase transition (checkpointed -> waiting_external -> settleWorkFile) and emit a DiffCard.
	if nextState == "approved" && updated.WorkID != "" && a.aead != nil {
		if _, busy := a.workFileActions.LoadOrStore(updated.WorkID, struct{}{}); busy {
			return workConflict()
		}
		defer a.workFileActions.Delete(updated.WorkID)

		works, rErr := a.readWork(ctx, updated.WorkID)
		if rErr != nil {
			return rErr
		}
		if len(works) == 1 && works[0].Plan != nil && works[0].Plan.State == "proposed" {
			v := works[0]
			previous := v.Status
			if editErr := a.editWork(&v, workEdit{Action: "approve"}); editErr != nil {
				return editErr
			}
			v.Revision++
			v.Updated = mgmtNow()
			if persistErr := a.persistWork(ctx, v, previous, "approve"); persistErr != nil {
				return persistErr
			}
			if sErr := a.settleWorkFile(ctx, &v, true); sErr != nil {
				return sErr
			}
			if v.Plan != nil {
				diffText := string(workMarkdown(v))
				summaryOnly := len([]rune(diffText)) > 4096
				if summaryOnly {
					diffText = truncateRunes(diffText, 4096) + "\n... [超长差异已折叠为摘要]"
				}
				if _, dErr := a.upsertExecutionReceipt(ctx, executionReceiptRecord{
					SessionID: updated.SessionID,
					WorkID:    updated.WorkID,
					RunID:     updated.RunID,
					Source:    "work_file",
					EventID:   updated.ID + ":diff",
					Seq:       1,
					Kind:      "diff_card",
					State:     v.Plan.State,
					Payload: map[string]any{
						"filePath":    v.Plan.Path,
						"targetSha":   v.Plan.Digest,
						"baseSha":     fmt.Sprintf("%x", sha256.Sum256(nil)),
						"patch":       diffText,
						"summaryOnly": summaryOnly,
					},
				}); dErr != nil {
					return dErr
				}
			}
		}
	}

	mgmtWriteData(w, http.StatusOK, updated)
	return nil
}
