package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

func (a *AgentRuntime) enqueueAgentReply(run runRecord, reply agentReply, errorCode string) error {
	return a.enqueueDelivery(run, reply, "terminal", errorCode)
}

func (a *AgentRuntime) enqueueDelivery(run runRecord, reply agentReply, phase, errorCode string) error {
	if len(reply.Attachments) > 0 {
		if err := a.ensureRunVisualAppearanceCurrent(context.Background(), run.ID); err != nil {
			if errors.Is(err, errTaskSuperseded) {
				return errStaleTerminalReply
			}
			return err
		}
	}
	if phase != "progress" && phase != "terminal" {
		return errors.New("delivery phase is invalid")
	}
	// Promise gate at the single choke point every delivery passes through:
	// a terminal reply may only claim work is underway when this run really
	// started a media/tool task. A chat run improvising "马上给你看" is rewritten
	// into an honest no-commitment reply before it can reach the platform.
	hasTaskEvidence := phase == "terminal" && a.runHasMediaTaskEvidence(run.ID)
	if phase == "terminal" && errorCode == "" && len(reply.Attachments) == 0 &&
		replyMakesUnbackedMediaPromise(reply.Text) && !hasTaskEvidence {
		reply.Text = "这次还没真做出来，先别等。"
		reply.Segments = nil
	}
	parts := []agentReply{reply}
	// Keep text and media in one delivery. Splitting a media reply makes QQ
	// render the caption, voice, and video as unrelated messages.
	if phase == "terminal" && len(reply.Attachments) == 0 && len(reply.Segments) > 0 {
		parts = make([]agentReply, 0, len(reply.Segments))
		for _, segment := range reply.Segments {
			part := agentReply{Text: segment}
			parts = append(parts, part)
		}
	}
	baseTime := time.Now().UTC()
	now := baseTime.Format(time.RFC3339Nano)
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = ensureTaskCurrentQuery(context.Background(), tx, run.ID); err != nil {
		if errors.Is(err, errTaskSuperseded) {
			return errStaleTerminalReply
		}
		return err
	}
	var currentState string
	if err = tx.QueryRow("SELECT state FROM agent_runs WHERE id = ?", run.ID).Scan(&currentState); err != nil {
		if phase == "progress" && errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if currentState == "cancelled" {
		return errors.New("run is cancelled")
	}
	// One progress announcement per run. Multiple emission paths (tool loop,
	// post-task-creation) stay honest and idempotent instead of stacking
	// "正在弄" messages.
	if phase == "progress" {
		var existingProgress int
		if err = tx.QueryRow(`SELECT count(*) FROM agent_deliveries
			WHERE run_id = ? AND phase = 'progress' AND status <> 'cancelled'`,
			run.ID).Scan(&existingProgress); err != nil {
			return err
		}
		if existingProgress > 0 {
			return nil
		}
	}
	// A terminal reply for a group message must not land after a newer message
	// from the same member already got its terminal reply. This check runs in
	// the same transaction that writes the outbox row, so unlike the
	// pre-generation supersede check it cannot race with a sibling worker.
	if phase == "terminal" && !hasTaskEvidence && run.ConversationKind == "group" && strings.TrimSpace(run.CreatedAt) != "" {
		var newerDelivered int
		if err = tx.QueryRow(`SELECT count(*) FROM agent_deliveries d
			JOIN agent_runs r ON r.id = d.run_id
			WHERE r.agent_instance_id = ? AND r.transport = ? AND r.transport_instance = ?
			  AND r.conversation_ref = ? AND r.sender_ref = ?
			  AND d.phase = 'terminal' AND d.status IN ('sending', 'delivered')
			  AND r.created_at > ?`,
			run.AgentInstanceID, run.Transport, run.TransportInstance,
			run.ConversationRef, run.SenderRef, run.CreatedAt).Scan(&newerDelivered); err != nil {
			return err
		}
		if newerDelivered > 0 {
			return errStaleTerminalReply
		}
	}
	// Human typing rhythm: hold the first text segment until the ideal
	// event-to-visible budget is used up. Generation time already spent
	// counts toward the budget, so slow model turns add nothing on top.
	firstSegmentDelay := time.Duration(0)
	if phase == "terminal" && errorCode == "" && reply.TypingDelayMS > 0 && len(reply.Attachments) == 0 {
		if remaining := int64(reply.TypingDelayMS) - runElapsedMillis(run, baseTime); remaining > 0 {
			firstSegmentDelay = time.Duration(remaining) * time.Millisecond
		}
	}
	for index, part := range parts {
		deliveryID, idErr := randomID("delivery")
		if idErr != nil {
			return idErr
		}
		attachments := part.Attachments
		if attachments == nil {
			attachments = []agentAttachment{}
		}
		payload, marshalErr := json.Marshal(map[string]any{
			"text": strings.TrimSpace(part.Text), "attachments": attachments,
		})
		if marshalErr != nil {
			return marshalErr
		}
		createdAt := baseTime.Add(time.Duration(index) * time.Nanosecond).
			Format("2006-01-02T15:04:05.000000000Z07:00")
		// The first segment waits out the remainder of the human typing
		// budget (ideal event-to-visible time minus what generation already
		// consumed); later segments stagger on top of that. Scheduling via
		// next_attempt_at keeps the delivery loop non-blocking and never
		// delays media results, ACKs, failure notices or command replies.
		var nextAttemptAt any
		if offset := firstSegmentDelay + time.Duration(index)*segmentPacingDelay; offset > 0 {
			nextAttemptAt = baseTime.Add(offset).Format(time.RFC3339Nano)
		}
		if _, err = tx.Exec(`
			INSERT INTO agent_deliveries (
				id, run_id, reply_handle, payload_json, phase, status, created_at, updated_at, next_attempt_at
			) VALUES (?, ?, ?, ?, ?, 'pending', ?, ?, ?)
		`, deliveryID, run.ID, run.ReplyHandle, string(payload), phase, createdAt, createdAt, nextAttemptAt); err != nil {
			return err
		}
	}
	// First-response latency is measured event->first outbox write, and a
	// progress message counts: it is the first thing the member actually sees.
	if _, err = tx.Exec(`UPDATE agent_runs SET first_response_ms = ?
		WHERE id = ? AND first_response_ms = 0`,
		runElapsedMillis(run, baseTime), run.ID); err != nil {
		return err
	}
	if phase == "progress" {
		if err = tx.Commit(); err != nil {
			return err
		}
		a.signalDelivery()
		return nil
	}
	if _, err = tx.Exec(`
		UPDATE agent_deliveries SET status = 'cancelled', updated_at = ?
		WHERE run_id = ? AND phase = 'progress' AND status = 'pending'
	`, now, run.ID); err != nil {
		return err
	}
	state := "responding"
	if errorCode != "" {
		state = "failed"
	}
	if _, err = tx.Exec(
		"UPDATE agent_runs SET state = ?, error_code = ?, input_cipher = NULL, updated_at = ? WHERE id = ?",
		state, nullable(errorCode), now, run.ID,
	); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if firstSegmentDelay > 0 {
		time.AfterFunc(firstSegmentDelay, a.signalDelivery)
		_ = a.recordRunStage(run.ID, "human_pacing", baseTime, map[string]any{
			"delayMs": firstSegmentDelay.Milliseconds(), "budgetMs": reply.TypingDelayMS,
		})
	} else {
		a.signalDelivery()
	}
	if a.memory != nil && failureDeflatesMood(errorCode) {
		_ = a.memory.ObserveBotMoodCue(context.Background(),
			personaConversationRef(run.PersonaID, runtimeScopeFromRun(run).memoryConversationRef()), botMoodDeflated)
	}
	// The run left 'running'; wake a worker in case a sibling run in the same
	// conversation was held back by the serial-claim gate.
	a.signalWorker()
	return nil
}

var errStaleTerminalReply = errors.New("terminal reply is stale: a newer run already delivered")

// segmentPacingDelay spaces consecutive text segments of one reply so they
// land with a natural typing rhythm.
const segmentPacingDelay = 1100 * time.Millisecond

// runHasMediaTaskEvidence reports whether this run actually started media or
// tool work that could back an "in progress" style promise.
func (a *AgentRuntime) runHasMediaTaskEvidence(runID string) bool {
	var count int
	if err := a.db.QueryRow(`SELECT count(*) FROM agent_task_steps
		WHERE run_id = ? AND kind = 'tool'
		  AND (status = 'running' OR (status = 'succeeded' AND EXISTS (
			SELECT 1 FROM agent_task_artifacts artifact WHERE artifact.step_id = agent_task_steps.id
		 )))
		  AND (name LIKE '%image%' OR name LIKE '%video%' OR name LIKE '%photo%'
		       OR name LIKE '%document%' OR name LIKE '%office%')`,
		runID).Scan(&count); err != nil {
		return false
	}
	return count > 0
}

func runElapsedMillis(run runRecord, now time.Time) int64 {
	created, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(run.CreatedAt))
	if err != nil {
		return 0
	}
	elapsed := now.Sub(created).Milliseconds()
	if elapsed < 0 {
		return 0
	}
	return elapsed
}

func (a *AgentRuntime) leaseDeliveries(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ConsumerID   string `json:"consumerId"`
		Limit        int    `json:"limit"`
		LeaseSeconds int    `json:"leaseSeconds"`
	}
	if err := decodeJSONBody(r, &input); err != nil || strings.TrimSpace(input.ConsumerID) == "" {
		runtimeError(w, http.StatusBadRequest, "invalid_lease")
		return
	}
	if input.Limit < 1 || input.Limit > 50 {
		input.Limit = 10
	}
	if input.LeaseSeconds < 5 || input.LeaseSeconds > 300 {
		input.LeaseSeconds = 30
	}
	output, err := a.leaseTransportDeliveries(r.Context(), input.ConsumerID, input.Limit, input.LeaseSeconds)
	if err != nil {
		runtimeError(w, http.StatusInternalServerError, "lease_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": output})
}

type transportDeliveryMessage struct {
	Text        string            `json:"text"`
	Attachments []agentAttachment `json:"attachments"`
}

type leasedTransportDelivery struct {
	ID             string                   `json:"id"`
	RunID          string                   `json:"runId"`
	ReplyHandle    string                   `json:"replyHandle"`
	Message        transportDeliveryMessage `json:"message"`
	Phase          string                   `json:"phase"`
	Status         string                   `json:"status"`
	Attempts       int                      `json:"attempts"`
	LeaseOwner     string                   `json:"leaseOwner"`
	LeaseExpiresAt string                   `json:"leaseExpiresAt"`
	CreatedAt      string                   `json:"createdAt"`
	UpdatedAt      string                   `json:"updatedAt"`
}

func (a *AgentRuntime) leaseTransportDeliveries(ctx context.Context, consumerID string, limit, leaseSeconds int) ([]leasedTransportDelivery, error) {
	consumerID = strings.TrimSpace(consumerID)
	if consumerID == "" {
		return nil, errors.New("consumer id is required")
	}
	if limit < 1 || limit > 50 {
		limit = 10
	}
	if leaseSeconds < 5 || leaseSeconds > 300 {
		leaseSeconds = 30
	}
	// Fast-path empty-outbox check on read pool using split partial covering
	// indexes (agent_deliveries_pending_idx + agent_deliveries_sending_idx) so
	// 1 Hz idle polling avoids leaseMu and BEGIN IMMEDIATE write locks.
	var hasActive int
	if err := a.readOrPrimaryDB().QueryRowContext(ctx, `
		SELECT CASE
			WHEN EXISTS(SELECT 1 FROM agent_deliveries WHERE status = 'pending')
			  OR EXISTS(SELECT 1 FROM agent_deliveries WHERE status = 'sending')
			THEN 1 ELSE 0 END
	`).Scan(&hasActive); err == nil && hasActive == 0 {
		return nil, nil
	}
	a.leaseMu.Lock()
	defer a.leaseMu.Unlock()
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE agent_deliveries SET status='cancelled', lease_owner=NULL,
		lease_expires_at=NULL, last_error='task_revision_superseded', updated_at=?
		WHERE (status = 'pending' OR status = 'sending') AND run_id IN (SELECT r.id FROM agent_runs r
		WHERE r.state='cancelled' OR (r.task_id<>'' AND EXISTS(SELECT 1 FROM agent_runs newer
		WHERE newer.task_id=r.task_id AND newer.task_scope_key=r.task_scope_key AND newer.task_revision>r.task_revision)))`,
		nowStr); err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE agent_deliveries
		SET status = 'pending', lease_owner = NULL, lease_expires_at = NULL, updated_at = ?
		WHERE status = 'sending' AND julianday(lease_expires_at) <= julianday(?)
	`, nowStr, nowStr)
	if err != nil {
		return nil, err
	}
	// SQLite's integer insertion sequence is the outbox FIFO order, including
	// legacy rows. RFC3339Nano strings have variable precision and cannot sort
	// timestamps correctly; clock changes must not reorder queued messages.
	rows, err := tx.QueryContext(ctx, `
		SELECT d.id, d.run_id, d.reply_handle, d.payload_json, d.phase, d.attempts, d.created_at, d.updated_at
		FROM agent_deliveries d JOIN agent_runs r ON r.id = d.run_id
		WHERE d.status = 'pending' AND (d.next_attempt_at IS NULL OR julianday(d.next_attempt_at) <= julianday(?))
		AND NOT EXISTS (
			SELECT 1 FROM agent_deliveries earlier JOIN agent_runs er ON er.id = earlier.run_id
			WHERE (earlier.status = 'sending' OR (earlier.status = 'pending' AND earlier.rowid < d.rowid))
			AND earlier.id <> d.id
			AND er.transport = r.transport AND er.transport_instance = r.transport_instance
			AND er.conversation_ref = r.conversation_ref
		)
		ORDER BY d.rowid LIMIT ?
	`, nowStr, limit)
	if err != nil {
		return nil, err
	}
	type deliveryRow struct {
		ID, RunID, ReplyHandle, Payload, Phase, CreatedAt, UpdatedAt string
		Attempts                                                     int
	}
	var selected []deliveryRow
	for rows.Next() {
		var item deliveryRow
		if err := rows.Scan(&item.ID, &item.RunID, &item.ReplyHandle, &item.Payload, &item.Phase,
			&item.Attempts, &item.CreatedAt, &item.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		selected = append(selected, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(selected) == 0 {
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return nil, nil
	}
	// Pre-validate payloads before updating rows so corrupt JSON rolls back cleanly.
	messages := make([]transportDeliveryMessage, len(selected))
	for i, item := range selected {
		if err = json.Unmarshal([]byte(item.Payload), &messages[i]); err != nil {
			return nil, err
		}
		if messages[i].Attachments == nil {
			messages[i].Attachments = []agentAttachment{}
		}
	}
	expires := now.Add(time.Duration(leaseSeconds) * time.Second).Format(time.RFC3339Nano)
	output := make([]leasedTransportDelivery, 0, len(selected))
	for i, item := range selected {
		if _, err = tx.ExecContext(ctx, `
			UPDATE agent_deliveries
			SET status = 'sending', attempts = attempts + 1, lease_owner = ?,
			    lease_expires_at = ?, updated_at = ?
			WHERE id = ? AND status = 'pending'
		`, consumerID, expires, nowStr, item.ID); err != nil {
			return nil, err
		}
		output = append(output, leasedTransportDelivery{
			ID: item.ID, RunID: item.RunID, ReplyHandle: item.ReplyHandle,
			Message: messages[i], Phase: item.Phase, Status: "sending", Attempts: item.Attempts + 1,
			LeaseOwner: consumerID, LeaseExpiresAt: expires,
			CreatedAt: item.CreatedAt, UpdatedAt: nowStr,
		})
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return output, nil
}

type deliveryLeaseReceipt struct {
	LeaseOwner string `json:"leaseOwner"`
	Attempts   int    `json:"attempts"`
}

func deliveryLeaseMatches(owner string, attempts int, expires string, receipts []deliveryLeaseReceipt) bool {
	deadline, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil || !deadline.After(time.Now()) {
		return false
	}
	// Older transports may ACK their first attempt without a receipt. Once a
	// delivery is re-leased, only the exact lease owner and attempt are accepted.
	if len(receipts) == 0 || (receipts[0].Attempts == 0 && receipts[0].LeaseOwner == "") {
		return attempts == 1
	}
	return receipts[0].Attempts == attempts && receipts[0].LeaseOwner == owner
}

func (a *AgentRuntime) ackDelivery(w http.ResponseWriter, r *http.Request, id string) {
	var receipt deliveryLeaseReceipt
	if err := decodeJSONBody(r, &receipt); err != nil && !errors.Is(err, io.EOF) {
		runtimeError(w, http.StatusBadRequest, "invalid_ack")
		return
	}
	if err := a.ackTransportDelivery(r.Context(), id, receipt); err != nil {
		writeTransportRuntimeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"id": id, "status": "delivered"}})
}

func (a *AgentRuntime) ackTransportDelivery(ctx context.Context, id string, receipts ...deliveryLeaseReceipt) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return newTransportRuntimeError(http.StatusNotFound, "delivery_not_found", nil)
	}
	ackedAt := time.Now().UTC()
	now := ackedAt.Format(time.RFC3339Nano)
	tx, err := a.db.BeginTx(ctx, nil)
	var runID, status, phase, conversationRef, senderRef, personaID, payloadJSON string
	var agentInstanceID, memoryNamespace, transport, transportInstance, threadKey, inputMessageID string
	var leaseOwner, leaseExpires string
	var attempts int
	newlyDelivered := false
	terminalCompleted := false
	if err == nil {
		err = tx.QueryRowContext(ctx, `
			SELECT delivery.run_id, delivery.status, delivery.phase,
			       run.conversation_ref, run.sender_ref, run.persona_id, delivery.payload_json,
			       run.agent_instance_id, run.memory_namespace, run.transport, run.transport_instance, run.thread_key, run.message_id,
			       COALESCE(delivery.lease_owner, ''), COALESCE(delivery.lease_expires_at, ''), delivery.attempts
			FROM agent_deliveries delivery
			JOIN agent_runs run ON run.id = delivery.run_id
			WHERE delivery.id = ?
		`, id).Scan(&runID, &status, &phase, &conversationRef, &senderRef, &personaID, &payloadJSON,
			&agentInstanceID, &memoryNamespace, &transport, &transportInstance, &threadKey, &inputMessageID, &leaseOwner, &leaseExpires, &attempts)
	}
	if errors.Is(err, sql.ErrNoRows) {
		tx.Rollback()
		return newTransportRuntimeError(http.StatusNotFound, "delivery_not_found", err)
	}
	if err == nil && status == "delivered" {
		return tx.Commit()
	}
	if err == nil && (status != "sending" || !deliveryLeaseMatches(leaseOwner, attempts, leaseExpires, receipts)) {
		tx.Rollback()
		return newTransportRuntimeError(http.StatusConflict, "stale_delivery_lease", nil)
	}
	if err == nil {
		_, err = tx.ExecContext(ctx,
			"UPDATE agent_deliveries SET status = 'delivered', lease_owner = NULL, lease_expires_at = NULL, next_attempt_at = NULL, last_error = NULL, updated_at = ? WHERE id = ? AND status = 'sending' AND attempts = ?",
			now, id, attempts,
		)
		newlyDelivered = err == nil
	}
	if err == nil && phase == "terminal" {
		var remaining int
		err = tx.QueryRowContext(ctx, `
			SELECT count(*) FROM agent_deliveries
			WHERE run_id = ? AND phase = 'terminal' AND status != 'delivered'
		`, runID).Scan(&remaining)
		if err == nil && remaining == 0 {
			terminalCompleted = newlyDelivered
			_, err = tx.ExecContext(ctx, `
				UPDATE agent_runs SET state = 'delivered', updated_at = ?,
					total_duration_ms = CAST((julianday(?) - julianday(created_at)) * 86400000 AS INTEGER)
				WHERE id = ? AND state NOT IN ('failed', 'cancelled')
			`, now, now, runID)
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		if tx != nil {
			tx.Rollback()
		}
		return newTransportRuntimeError(http.StatusInternalServerError, "ack_failed", err)
	}
	if phase == "terminal" && a.memory != nil {
		scope := runtimeScope{AgentInstanceID: agentInstanceID, MemoryNamespace: memoryNamespace, Transport: transport,
			TransportInstance: transportInstance, ConversationRef: conversationRef,
			ThreadKey: threadKey, SenderRef: senderRef}.normalized()
		memoryConversation := scope.memoryConversationRef()
		memorySender := scope.memorySenderRef()
		conversationScope := personaConversationRef(personaID, memoryConversation)
		_ = a.memory.MarkBotReplyAck(ctx, conversationScope, ackedAt)
		if terminalCompleted && a.memoryPolicy(ctx).OutputFeedbackEnabled {
			_ = a.memory.ObserveRelationshipReply(ctx, id, conversationScope, memorySender, ackedAt)
		}
		contextPolicy := a.companionContextPolicy(ctx)
		var payload struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(payloadJSON), &payload) == nil && strings.TrimSpace(payload.Text) != "" {
			var outputMessageID string
			_ = a.db.QueryRowContext(ctx, `SELECT message_id FROM platform_sent_delivery_parts
				WHERE delivery_id=? AND part_key='text'`, id).Scan(&outputMessageID)
			_, _, _ = a.memory.ObserveGroupEvent(ctx, GroupEventInput{
				ID: "delivery:" + id, Conversation: memoryConversation, Sender: "agent",
				PersonaID: personaID, Role: "assistant", Text: payload.Text, OccurredAt: ackedAt,
				MessageID: outputMessageID, ThreadKey: threadKey,
				ReplyTo: &transportReplyReference{MessageID: inputMessageID, SenderKey: memorySender},
			}, time.Duration(contextPolicy.MessageRetentionHours)*time.Hour)
			_ = a.memory.TrimGroupEvents(ctx, memoryConversation, contextPolicy.MaxMessagesPerGroup)
		}
	}
	_ = a.recordRunStage(runID, "ack_received", time.Now(), map[string]any{"deliveryId": id, "phase": phase})
	return nil
}

func (a *AgentRuntime) failDelivery(w http.ResponseWriter, r *http.Request, id string) {
	var input struct {
		deliveryLeaseReceipt
		Retryable bool   `json:"retryable"`
		Reason    string `json:"reason"`
	}
	if err := decodeJSONBody(r, &input); err != nil {
		runtimeError(w, http.StatusBadRequest, "invalid_failure")
		return
	}
	status, err := a.failTransportDelivery(r.Context(), id, input.Retryable, input.Reason, input.deliveryLeaseReceipt)
	if err != nil {
		writeTransportRuntimeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"id": id, "status": status}})
}

func (a *AgentRuntime) failTransportDelivery(ctx context.Context, id string, retryable bool, reason string, receipts ...deliveryLeaseReceipt) (string, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var runID, phase, currentStatus, leaseOwner, leaseExpires string
	var attempts int
	err = tx.QueryRowContext(ctx, `SELECT run_id, attempts, phase, status, COALESCE(lease_owner, ''), COALESCE(lease_expires_at, '')
		FROM agent_deliveries WHERE id = ?`, id).Scan(&runID, &attempts, &phase, &currentStatus, &leaseOwner, &leaseExpires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", newTransportRuntimeError(http.StatusNotFound, "delivery_not_found", err)
	}
	if err != nil {
		return "", newTransportRuntimeError(http.StatusInternalServerError, "failure_update_failed", err)
	}
	if currentStatus != "sending" || !deliveryLeaseMatches(leaseOwner, attempts, leaseExpires, receipts) {
		return "", newTransportRuntimeError(http.StatusConflict, "stale_delivery_lease", nil)
	}
	status := "failed"
	var nextAttempt any
	if retryable && attempts < 5 {
		status = "pending"
		delay := time.Duration(1<<max(0, attempts-1)) * time.Second
		nextAttempt = time.Now().Add(min(delay, 30*time.Second)).UTC().Format(time.RFC3339Nano)
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE agent_deliveries
		SET status = ?, next_attempt_at = ?, lease_owner = NULL, lease_expires_at = NULL, last_error = ?, updated_at = ?
		WHERE id = ? AND status = 'sending' AND attempts = ?
	`, status, nextAttempt, strings.TrimSpace(reason), time.Now().UTC().Format(time.RFC3339Nano), id, attempts)
	if err != nil {
		return "", newTransportRuntimeError(http.StatusInternalServerError, "failure_update_failed", err)
	}
	if status == "failed" && phase == "terminal" {
		_, err = tx.ExecContext(ctx, "UPDATE agent_runs SET state = 'failed', error_code = ?, updated_at = ? WHERE id = ? AND state NOT IN ('delivered', 'cancelled')",
			strings.TrimSpace(reason), time.Now().UTC().Format(time.RFC3339Nano), runID)
		if err != nil {
			return "", err
		}
	}
	return status, tx.Commit()
}

func (a *AgentRuntime) cancelRun(w http.ResponseWriter, id string) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := a.db.Begin()
	var state string
	if err == nil {
		err = tx.QueryRow("SELECT state FROM agent_runs WHERE id = ?", id).Scan(&state)
	}
	if errors.Is(err, sql.ErrNoRows) {
		tx.Rollback()
		runtimeError(w, http.StatusNotFound, "run_not_found")
		return
	}
	if err == nil && state != "delivered" && state != "failed" {
		_, err = tx.Exec("UPDATE agent_runs SET state = 'cancelled', input_cipher = NULL, updated_at = ? WHERE id = ?", now, id)
	}
	if err == nil {
		_, err = tx.Exec(`
			UPDATE agent_deliveries SET status = 'cancelled', lease_owner = NULL,
			lease_expires_at = NULL, next_attempt_at = NULL, updated_at = ?
			WHERE run_id = ? AND status IN ('pending', 'sending')
		`, now, id)
	}
	if err == nil {
		_, err = tx.Exec(`UPDATE agent_task_steps SET status = 'cancelled', finished_at = ?, updated_at = ?
			WHERE run_id = ? AND status IN ('pending', 'running')`, now, now, id)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		if tx != nil {
			tx.Rollback()
		}
		runtimeError(w, http.StatusInternalServerError, "cancel_failed")
		return
	}
	cancelled := state != "delivered" && state != "failed"
	if cancelled {
		state = "cancelled"
		a.cancelTaskRunContext(id)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"id": id, "state": state, "cancelled": cancelled,
	}})
}
