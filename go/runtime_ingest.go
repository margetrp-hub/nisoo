package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"erdai-agent-core/internal/netguard"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *AgentRuntime) acceptEvent(w http.ResponseWriter, r *http.Request) {
	var event transportEvent
	if err := decodeJSONBody(r, &event); err != nil {
		runtimeError(w, http.StatusBadRequest, "invalid_event")
		return
	}
	decision, err := a.acceptTransportEvent(r.Context(), event, strings.TrimSpace(r.Header.Get("Idempotency-Key")))
	if err != nil {
		writeTransportRuntimeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"data": decision})
}

type transportRuntimeError struct {
	status int
	code   string
	cause  error
}

func (e *transportRuntimeError) Error() string {
	if e.cause != nil {
		return e.code + ": " + e.cause.Error()
	}
	return e.code
}

func newTransportRuntimeError(status int, code string, cause error) error {
	return &transportRuntimeError{status: status, code: code, cause: cause}
}

func writeTransportRuntimeError(w http.ResponseWriter, err error) {
	var runtimeErr *transportRuntimeError
	if errors.As(err, &runtimeErr) {
		runtimeError(w, runtimeErr.status, runtimeErr.code)
		return
	}
	runtimeError(w, http.StatusInternalServerError, "transport_failed")
}

func (a *AgentRuntime) acceptTransportEvent(ctx context.Context, event transportEvent, idempotencyKey string) (map[string]any, error) {
	return a.acceptTransportEventWithTrust(ctx, event, idempotencyKey, false)
}

func (a *AgentRuntime) acceptTrustedTransportEvent(ctx context.Context, event transportEvent, idempotencyKey string) (map[string]any, error) {
	return a.acceptTransportEventWithTrust(ctx, event, idempotencyKey, true)
}

func (a *AgentRuntime) acceptTransportEventWithTrust(ctx context.Context, event transportEvent, idempotencyKey string, trustedIdentity bool) (decision map[string]any, retErr error) {
	event.Transport = strings.ToLower(strings.TrimSpace(event.Transport))
	resolvedInstanceID := ""
	defer func() {
		if strings.TrimSpace(event.EventID) != "" {
			a.recordTransportAudit(event, idempotencyKey, resolvedInstanceID, decision, retErr)
		}
	}()
	if (event.SchemaVersion != 1 && event.SchemaVersion != 2) || event.EventID == "" || event.EventID != idempotencyKey ||
		!supportedChannelTransport(event.Transport) || event.ReplyHandle == "" ||
		event.TransportInstance == "" || event.OccurredAt == "" ||
		event.Conversation.Key == "" || event.Sender.Key == "" {
		return nil, newTransportRuntimeError(http.StatusBadRequest, "invalid_event", nil)
	}
	if !trustedIdentity {
		event.Flags.IsAdmin = false
	}
	if event.Message.ID == "" {
		event.Message.ID = event.EventID
	}
	if event.Conversation.Kind == "group" && strings.TrimSpace(event.Conversation.ThreadKey) == "" {
		event.Conversation.ThreadKey = a.deriveTransportThreadKey(ctx, event)
	}
	if existing, ok := a.eventDecision(event.EventID); ok {
		return existing, nil
	}
	transportMode, captureUnaddressedGroups, err := a.transportPolicy()
	if err != nil {
		return nil, newTransportRuntimeError(http.StatusInternalServerError, "transport_policy_failed", err)
	}
	if transportMode == "off" {
		return map[string]any{
			"accepted": false, "disposition": "rejected", "runId": nil,
			"state": "rejected", "reason": "transport_disabled",
		}, nil
	}
	message := strings.TrimSpace(event.Message.Text)
	target, err := a.configStore.resolveAgentInstance(event.TransportInstance, event.Transport, event.Conversation.Key)
	if err != nil {
		return nil, newTransportRuntimeError(http.StatusInternalServerError, "persona_resolution_failed", err)
	}
	if target.InstanceID == "" {
		target.InstanceID = legacyAgentInstanceID
	}
	resolvedInstanceID = target.InstanceID
	memoryNamespace := strings.TrimSpace(target.MemoryNamespace)
	if memoryNamespace == "" {
		memoryNamespace = legacyAgentInstanceID
	}
	scope := runtimeScopeFromEvent(event, target.InstanceID, memoryNamespace)
	memoryConversation := scope.memoryConversationRef()
	memorySender := scope.memorySenderRef()
	if target.Matched && !target.Enabled {
		return map[string]any{
			"accepted": false, "disposition": "rejected", "runId": nil,
			"state": "rejected", "reason": "agent_instance_disabled",
		}, nil
	}
	roleCmdKind, _, isRoleCmd := roleCommand(message)
	if target.Matched && target.Enabled && roleCmdKind != "switch" && roleCmdKind != "revert" {
		if revertedTo, reverted, revertErr := a.maybeRevertIdleInstance(ctx, target.InstanceID, time.Now().UTC()); revertErr == nil && reverted && revertedTo != "" {
			target.PersonaID = revertedTo
		}
	}
	personaID := target.PersonaID
	if !target.Matched {
		personaID, err = a.activePersonaIDForInstance(event.TransportInstance, event.Transport, event.Conversation.Key)
		if err != nil {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, "persona_resolution_failed", err)
		}
	}
	var directCommand coreDirectCommand
	directCommandMatched := false
	isSlashCmd := event.Flags.IsCommand || nativePlatformIsCommand(message)
	if isSlashCmd {
		directCommand, directCommandMatched = a.resolveCoreDirectCommand(ctx, message)
		if directCommandMatched {
			allowed, allowErr := a.coreDirectCommandAllowed(personaID, target.InstanceID, directCommand)
			if allowErr != nil {
				return nil, newTransportRuntimeError(http.StatusInternalServerError, "persona_command_policy_failed", allowErr)
			}
			if !allowed {
				return map[string]any{
					"accepted": true, "disposition": "observe", "runId": nil,
					"state": "observed", "reason": "persona_command_disabled",
				}, nil
			}
		}
	}
	boundaryPolicy, err := a.configStore.contentBoundaryPolicy()
	if err != nil {
		return nil, newTransportRuntimeError(http.StatusInternalServerError, "content_policy_failed", err)
	}
	boundaryDecision, boundaryMatched := evaluateContentBoundary(boundaryPolicy, message)
	if boundaryMatched && boundaryDecision.Action == contentBoundaryActionIgnore {
		return map[string]any{
			"accepted": true, "disposition": "observe", "runId": nil,
			"state": "observed", "reason": "content_policy_ignore",
		}, nil
	}
	if event.Conversation.Kind == "group" && event.Flags.IsAtOthers && !event.Flags.IsMentionBot {
		return map[string]any{
			"accepted": true, "disposition": "observe", "runId": nil,
			"state": "observed", "reason": "mention_other_ignored",
		}, nil
	}
	if event.Conversation.Kind == "group" && !event.Flags.IsWake && !event.Flags.IsMentionBot && !event.Flags.IsCommand && !captureUnaddressedGroups {
		return map[string]any{
			"accepted": true, "disposition": "observe", "runId": nil,
			"state": "observed", "reason": "unaddressed_capture_disabled",
		}, nil
	}
	moodConversation := ""
	if message != "" && len([]rune(message)) <= 4000 &&
		(!boundaryMatched || boundaryDecision.Action == contentBoundaryActionModel) {
		contextPolicy := a.companionContextPolicy(ctx)
		occurredAt, err := time.Parse(time.RFC3339Nano, event.OccurredAt)
		if err != nil {
			return nil, newTransportRuntimeError(http.StatusBadRequest, "invalid_event", err)
		}
		_, _, err = a.memory.ObserveGroupEvent(ctx, GroupEventInput{
			ID: event.EventID, Conversation: memoryConversation,
			Sender: memorySender, SenderDisplayName: event.Sender.DisplayName,
			Role: "user", Text: message, OccurredAt: occurredAt,
			MessageID: event.Message.ID, ThreadKey: event.Conversation.ThreadKey,
			ReplyTo:   event.Message.ReplyTo,
			PersonaID: personaID,
		}, time.Duration(contextPolicy.MessageRetentionHours)*time.Hour)
		if err != nil {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, "observation_failed", err)
		}
		if err = a.memory.TrimGroupEvents(ctx, memoryConversation, contextPolicy.MaxMessagesPerGroup); err != nil {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, "observation_trim_failed", err)
		}
		if err = a.memory.MaybeRefreshEpisodeSummary(
			ctx, memoryConversation, personaID, event.Conversation.ThreadKey,
			contextPolicy.SummaryIntervalMessages, contextPolicy.SummaryWindowMessages,
			time.Duration(contextPolicy.TopicTtlHours)*time.Hour,
		); err != nil {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, "episode_summary_failed", err)
		}
		if _, _, err = a.memory.ObserveRelationship(
			ctx, event.EventID, personaConversationRef(personaID, memoryConversation), memorySender,
			event.Conversation.Kind == "private" || event.Flags.IsWake || event.Flags.IsMentionBot, occurredAt, RelationshipIdentity{
				PersonaID: personaID, ConversationRef: memoryConversation,
				SenderRef: memorySender, SenderDisplayName: event.Sender.DisplayName,
			},
		); err != nil {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, "relationship_observation_failed", err)
		}
		if event.Flags.IsWake || event.Flags.IsMentionBot {
			moodConversation = personaConversationRef(personaID, memoryConversation)
		}
	}
	understandTask := a.taskUnderstandingEnabled(ctx) && !event.Flags.IsCommand
	if err := a.queueCapture(ctx, memoryCapture{Run: runRecord{
		EventID: event.EventID, Transport: event.Transport, TransportInstance: event.TransportInstance,
		CreatedAt: event.OccurredAt, AgentInstanceID: target.InstanceID, MemoryNamespace: memoryNamespace, ThreadKey: event.Conversation.ThreadKey,
		ConversationRef: event.Conversation.Key, SenderRef: event.Sender.Key, PersonaID: personaID,
	}, Message: message, MoodConversation: moodConversation, Facts: !understandTask || !transientTaskConstraint(message)}); err != nil {
		log.Print("memory capture unavailable for inbound event")
	}
	shouldOwn := event.Flags.IsWake || event.Flags.IsMentionBot
	decisionReason := "wake_required"
	if transportMode == "active" && isSlashCmd {
		switch {
		case directCommandMatched:
			shouldOwn = true
			decisionReason = "direct_command"
		case isRoleCmd:
			shouldOwn = true
			decisionReason = "role_command"
		default:
			shouldOwn = false
			decisionReason = "unknown_command"
		}
	}
	if transportMode == "active" && !shouldOwn && !isSlashCmd {
		shouldOwn, decisionReason, err = a.shouldOwnUnaddressedGroup(ctx, event, message)
		if err != nil {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, decisionReason, err)
		}
	}
	if transportMode == "shadow" || !shouldOwn {
		if transportMode != "shadow" &&
			(!boundaryMatched || boundaryDecision.Action == contentBoundaryActionModel) &&
			len(event.Message.Attachments) > 0 {
			if observedAttachments := transientAttachments(event.Message.Attachments); len(observedAttachments) > 0 {
				a.rememberRecentDocuments(runRecord{
					AgentInstanceID:   firstNonEmpty(strings.TrimSpace(target.InstanceID), legacyAgentInstanceID),
					Transport:         event.Transport,
					TransportInstance: event.TransportInstance,
					ConversationRef:   event.Conversation.Key,
					SenderRef:         event.Sender.Key,
					MessageID:         event.Message.ID,
					ThreadKey:         event.Conversation.ThreadKey,
					CreatedAt:         firstNonEmpty(strings.TrimSpace(event.OccurredAt), time.Now().UTC().Format(time.RFC3339Nano)),
					Attachments:       observedAttachments,
				})
			}
		}
		reason := "wake_required"
		if transportMode == "shadow" {
			reason = "shadow_mode"
		} else if decisionReason != "" {
			reason = decisionReason
		}
		if event.Conversation.Kind == "group" && !event.Flags.IsCommand && !event.Flags.IsWake && !event.Flags.IsMentionBot && decisionReason == "unknown_command" {
			reason = "message_not_eligible"
		}
		return map[string]any{
			"accepted": true, "disposition": "observe", "runId": nil,
			"state": "observed", "reason": reason,
		}, nil
	}
	var inheritedAttachments []transportAttachment
	if message == "" && (event.Flags.IsMentionBot || event.Flags.IsWake) {
		if len(event.Message.Attachments) == 0 {
			probeRun := runRecord{
				AgentInstanceID:   firstNonEmpty(strings.TrimSpace(target.InstanceID), legacyAgentInstanceID),
				Transport:         event.Transport,
				TransportInstance: event.TransportInstance,
				ConversationRef:   event.Conversation.Key,
				SenderRef:         event.Sender.Key,
				ThreadKey:         event.Conversation.ThreadKey,
			}
			if event.Message.ReplyTo != nil {
				probeRun.ReplyToMessageID = strings.TrimSpace(event.Message.ReplyTo.MessageID)
			}
			inheritedAttachments = a.recentAttachmentsWithin(probeRun, recentMentionAttachmentWindow)
		}
		if len(inheritedAttachments) > 0 {
			message = nativeAttachmentOnlyPrompt(inheritedAttachments)
		} else if event.Flags.IsMentionBot {
			message = "（@了你一下）"
		}
	}
	if message == "" || len([]rune(message)) > 4000 {
		return nil, newTransportRuntimeError(http.StatusBadRequest, "invalid_message", nil)
	}
	var mergedBurst []string
	var coalesceErr error
	action := taskIntentAction(message)
	if !understandTask || action == "" {
		mergedBurst, _, coalesceErr = a.coalesceQueuedWakeRuns(ctx, event, personaID, message)
	}
	if coalesceErr != nil {
		return nil, newTransportRuntimeError(http.StatusInternalServerError, "dialogue_coalesce_failed", coalesceErr)
	}
	if len(mergedBurst) > 0 {
		// The surviving run answers the whole burst in one reply: earlier
		// unanswered messages first, the newest message last.
		message = strings.Join(append(mergedBurst, message), "\n")
	}
	attachments := transientAttachments(event.Message.Attachments)
	if len(attachments) == 0 && len(inheritedAttachments) > 0 {
		attachments = inheritedAttachments
	}
	var attachmentsCipher []byte
	if len(attachments) > 0 {
		encoded, marshalErr := json.Marshal(attachments)
		if marshalErr != nil {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, "attachment_persist_failed", marshalErr)
		}
		attachmentsCipher, err = a.encrypt(encoded)
		if err != nil {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, "attachment_persist_failed", err)
		}
	}
	ciphertext, err := a.encrypt([]byte(message))
	if err != nil {
		return nil, newTransportRuntimeError(http.StatusInternalServerError, "encryption_failed", err)
	}
	runID, err := randomID("run")
	if err != nil {
		return nil, newTransportRuntimeError(http.StatusInternalServerError, "id_failed", err)
	}
	isProactive := event.Conversation.Kind == "group" && !event.Flags.IsWake && !event.Flags.IsMentionBot &&
		!event.Flags.IsCommand && isProactiveOwnershipReason(decisionReason)
	participationLocked := false
	unlockParticipation := func() {
		if participationLocked {
			participationLocked = false
			a.participationMu.Unlock()
		}
	}
	defer unlockParticipation()
	if isProactive {
		a.participationMu.Lock()
		participationLocked = true
		admitted, admissionReason, admissionErr := a.admitProactiveRun(ctx, event, personaID)
		if admissionErr != nil {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, "proactive_admission_failed", admissionErr)
		}
		if !admitted {
			return map[string]any{
				"accepted": true, "disposition": "observe", "runId": nil,
				"state": "observed", "reason": admissionReason,
			}, nil
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	replyToMessageID := ""
	if event.Message.ReplyTo != nil {
		replyToMessageID = strings.TrimSpace(event.Message.ReplyTo.MessageID)
	}
	agentInstanceID := strings.TrimSpace(target.InstanceID)
	if agentInstanceID == "" {
		agentInstanceID = legacyAgentInstanceID
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, newTransportRuntimeError(http.StatusInternalServerError, "run_persist_failed", err)
	}
	defer tx.Rollback()
	insertResult, err := tx.ExecContext(ctx, `
		INSERT INTO agent_runs (
			id, event_id, message_id, reply_to_message_id, thread_key, transport, transport_instance, reply_handle, conversation_ref, conversation_kind, sender_ref, agent_instance_id, memory_namespace, persona_id,
			input_cipher, attachments_cipher, is_admin, is_wake, is_mention_bot, ownership_reason, state, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'queued', ?, ?)
		ON CONFLICT(event_id) DO NOTHING
	`, runID, event.EventID, event.Message.ID, replyToMessageID, event.Conversation.ThreadKey,
		event.Transport, event.TransportInstance, event.ReplyHandle, event.Conversation.Key, event.Conversation.Kind, event.Sender.Key,
		agentInstanceID, memoryNamespace, personaID, ciphertext, attachmentsCipher, event.Flags.IsAdmin, event.Flags.IsWake, event.Flags.IsMentionBot, decisionReason, now, now)
	if err != nil {
		return nil, newTransportRuntimeError(http.StatusInternalServerError, "run_persist_failed", err)
	}
	changed, _ := insertResult.RowsAffected()
	var intent *TaskIntent
	if changed == 1 && understandTask {
		intent, err = a.admitTaskIntentTx(ctx, tx, runRecord{ID: runID, EventID: event.EventID, MessageID: event.Message.ID,
			ReplyToMessageID: replyToMessageID, AgentInstanceID: agentInstanceID, MemoryNamespace: memoryNamespace,
			Transport: event.Transport, TransportInstance: event.TransportInstance, ConversationRef: event.Conversation.Key,
			ThreadKey: event.Conversation.ThreadKey, SenderRef: event.Sender.Key, PersonaID: personaID}, message)
		if err != nil {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, "task_intent_persist_failed", err)
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, newTransportRuntimeError(http.StatusInternalServerError, "run_persist_failed", err)
	}
	// Release proactive admission lock immediately after the run row is committed
	// rather than holding it across post-commit audit/stage I/O.
	unlockParticipation()
	if intent != nil && intent.PreviousRunID != "" && (intent.Action == "correction" || intent.Action == "redo" || intent.Action == "stop") {
		a.cancelSupersededTaskContexts(ctx, intent.TaskID)
	}
	if intent != nil && intent.PreviousRunID != "" && (intent.Action == "correction" || intent.Action == "redo" || intent.Action == "accepted" || intent.Action == "rejected") {
		_ = a.recordTaskFeedback(ctx, intent.PreviousRunID, event.EventID, intent.Action, "conversation")
	}
	if changed == 1 {
		stageDetails := map[string]any{"decisionReason": decisionReason, "transport": event.Transport}
		if len(mergedBurst) > 0 {
			stageDetails["mergedBurst"] = len(mergedBurst)
		}
		_ = a.recordRunStage(runID, "event_accepted", time.Now(), stageDetails)
		decision = map[string]any{
			"accepted": true, "disposition": "owned", "runId": runID,
			"state": "queued", "reason": "go_core_owned",
		}
	} else {
		var ok bool
		decision, ok = a.eventDecision(event.EventID)
		if !ok {
			return nil, newTransportRuntimeError(http.StatusInternalServerError, "run_persist_failed", nil)
		}
	}
	a.signalWorker()
	return decision, nil
}

func (a *AgentRuntime) recordTransportAudit(event transportEvent, idempotencyKey, resolvedInstanceID string, decision map[string]any, decisionErr error) {
	if a == nil || a.db == nil {
		return
	}
	replyToMessageID := ""
	if event.Message.ReplyTo != nil {
		replyToMessageID = strings.TrimSpace(event.Message.ReplyTo.MessageID)
	}
	accepted, _ := decision["accepted"].(bool)
	runID, _ := decision["runId"].(string)
	disposition, _ := decision["disposition"].(string)
	state, _ := decision["state"].(string)
	reason, _ := decision["reason"].(string)
	if decisionErr != nil {
		state = "error"
		disposition = "rejected"
		reason = decisionErr.Error()
		if len(reason) > 500 {
			cut := 500
			for cut > 0 && !utf8.RuneStart(reason[cut]) {
				cut--
			}
			reason = reason[:cut]
		}
	}
	agentInstanceID := strings.TrimSpace(resolvedInstanceID)
	if agentInstanceID == "" {
		agentInstanceID = legacyAgentInstanceID
		if a.configStore != nil {
			if target, err := a.configStore.resolveAgentInstance(event.TransportInstance, event.Transport, event.Conversation.Key); err == nil && strings.TrimSpace(target.InstanceID) != "" {
				agentInstanceID = strings.TrimSpace(target.InstanceID)
			}
		}
	}
	_, _ = a.db.Exec(`INSERT INTO agent_transport_events (
		event_id, idempotency_key, run_id, agent_instance_id, transport, transport_instance,
		conversation_ref, conversation_kind, sender_ref, message_id, reply_to_message_id,
		thread_key, is_wake, is_mention_bot, accepted, disposition, state, reason,
		occurred_at, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(event_id) DO NOTHING`, event.EventID, idempotencyKey, runID,
		agentInstanceID, event.Transport, event.TransportInstance, event.Conversation.Key, event.Conversation.Kind,
		event.Sender.Key, event.Message.ID, replyToMessageID, event.Conversation.ThreadKey,
		boolInt(event.Flags.IsWake), boolInt(event.Flags.IsMentionBot), boolInt(accepted),
		disposition, state, reason, event.OccurredAt, time.Now().UTC().Format(time.RFC3339Nano))
}

func transientAttachments(values []transportAttachment) []transportAttachment {
	result := make([]transportAttachment, 0, 3)
	for _, value := range values {
		kind := strings.ToLower(strings.TrimSpace(value.Kind))
		if len(result) == 3 || (kind != "image" && kind != "audio" && kind != "video" && kind != "file") {
			continue
		}
		raw := strings.TrimSpace(value.SourceURL)
		if raw == "" || len(raw) > 4096 {
			continue
		}
		parsed, err := url.ParseRequestURI(raw)
		if err != nil || parsed.Host == "" || parsed.User != nil ||
			(parsed.Scheme != "http" && parsed.Scheme != "https") {
			continue
		}
		value.Kind = kind
		value.ID = strings.TrimSpace(value.ID)
		if value.ID == "" || len(value.ID) > 120 {
			continue
		}
		value.Name = strings.TrimSpace(value.Name)
		if len([]rune(value.Name)) > 255 {
			value.Name = string([]rune(value.Name)[:255])
		}
		value.MimeType = ""
		value.LocalPath = ""
		value.SenderRef = ""
		value.MessageID = ""
		value.ThreadKey = ""
		value.SourceURL = parsed.String()
		result = append(result, value)
	}
	return result
}

func (a *AgentRuntime) persistInboundAttachments(ctx context.Context, run *runRecord) {
	if a == nil || run == nil || strings.TrimSpace(a.mediaDir) == "" {
		return
	}
	policy := a.documentPolicy()
	changed := false
	for index := range run.Attachments {
		attachment := &run.Attachments[index]
		if strings.TrimSpace(attachment.LocalPath) != "" {
			continue
		}
		if (attachment.Kind != "image" && attachment.Kind != "file" && attachment.Kind != "audio" && attachment.Kind != "video") || strings.TrimSpace(attachment.SourceURL) == "" {
			continue
		}
		if attachment.Kind == "file" && !documentAllowed(documentExtension(attachment.Name), policy) {
			continue
		}
		limit := int64(maxImageBytes)
		if attachment.Kind == "file" {
			limit = int64(policy.MaxFileMB) * 1024 * 1024
		}
		data, mimeType, err := a.downloadInboundAttachment(ctx, attachment.SourceURL, limit)
		if err != nil {
			log.Printf("inbound attachment %s was not persisted: %v", attachment.ID, err)
			continue
		}
		extension := strings.ToLower(filepath.Ext(attachment.Name))
		if attachment.Kind == "image" {
			if detectedExtension, detectedMime := imageFormat(data); detectedExtension != "" {
				extension, mimeType = detectedExtension, detectedMime
			}
		}
		if extension == "" || len(extension) > 10 || strings.ContainsAny(extension, `/\\`) {
			extension = ".bin"
		}
		localPath, err := a.storeInboundMedia(data, extension)
		if err != nil {
			log.Printf("inbound attachment %s could not be stored: %v", attachment.ID, err)
			continue
		}
		attachment.LocalPath = localPath
		attachment.MimeType = mimeType
		attachment.SenderRef = run.SenderRef
		attachment.MessageID = run.MessageID
		attachment.ThreadKey = run.ThreadKey
		changed = true
	}
	if changed {
		if encoded, err := json.Marshal(run.Attachments); err == nil {
			if ciphertext, encryptErr := a.encrypt(encoded); encryptErr == nil {
				_, _ = a.db.Exec("UPDATE agent_runs SET attachments_cipher = ?, updated_at = ? WHERE id = ?",
					ciphertext, time.Now().UTC().Format(time.RFC3339Nano), run.ID)
			}
		}
	}
}

// coalesceQueuedWakeRuns collapses low-information direct pings that arrive
// before the worker has had a chance to finish the previous turn. Substantive
// messages are never collapsed, so a member can still correct or replace a
// task while a stale "在吗" run is waiting in the queue.
// coalesceQueuedWakeRuns folds a same-sender burst into the newest run. Stale
// queued pings are always cancelled (legacy behavior). When the group policy
// enables smart concurrency, queued SUBSTANTIVE siblings are also cancelled
// and their text is returned so the caller can answer the whole burst with
// one reply — a person reads three rapid messages and replies once, not three
// times. SmartMaxBatchSize caps how many messages fold into one run.
func (a *AgentRuntime) coalesceQueuedWakeRuns(
	ctx context.Context, event transportEvent, personaID, message string,
) ([]string, int, error) {
	if event.Conversation.Kind != "group" || len(event.Message.Attachments) > 0 {
		return nil, 0, nil
	}
	addressed := event.Flags.IsWake || event.Flags.IsMentionBot
	if !addressed {
		// A proactive event may still be dropped by the admission gate below;
		// merging siblings into a run that never materializes would lose them.
		return nil, 0, nil
	}
	var policy groupParticipationPolicy
	mergeBudget := 0
	if err := a.integrationConfig(ctx, "group_chat_policy", &policy); err == nil {
		if strings.ToLower(strings.TrimSpace(policy.ConcurrentMode)) != "off" && policy.SmartMaxBatchSize > 1 {
			mergeBudget = policy.SmartMaxBatchSize - 1
		}
	}
	currentIsPing := looksLikeDirectPing(message)
	cutoff := time.Now().UTC().Add(-30 * time.Second).Format(time.RFC3339Nano)
	rows, err := a.readOrPrimaryDB().QueryContext(ctx, `
		SELECT id, input_cipher
		FROM agent_runs
		WHERE conversation_ref = ? AND sender_ref = ? AND persona_id = ?
		  AND state = 'queued' AND created_at >= ?
		ORDER BY created_at`, event.Conversation.Key, event.Sender.Key, personaID, cutoff)
	if err != nil {
		return nil, 0, err
	}
	type sibling struct {
		id   string
		text string // empty for pings: cancelled but never folded into the prompt
	}
	candidates := []sibling{}
	mergeCandidates := 0
	for rows.Next() {
		var id string
		var cipherText []byte
		if scanErr := rows.Scan(&id, &cipherText); scanErr != nil {
			rows.Close()
			return nil, 0, scanErr
		}
		previous, decryptErr := a.decrypt(cipherText)
		if decryptErr != nil {
			continue
		}
		previousMessage := strings.TrimSpace(string(previous))
		if !looksLikeDirectPing(previousMessage) {
			// Substantive sibling: fold its text into the current run when the
			// smart batch budget allows; otherwise leave it to run serially.
			if mergeCandidates < mergeBudget && previousMessage != "" {
				candidates = append(candidates, sibling{id: id, text: previousMessage})
				mergeCandidates++
			}
			continue
		}
		// If the current message is another ping, keep only the newest one.
		// If it is substantive, discard only the stale ping and process the new
		// task normally.
		if currentIsPing || looksLikeNewRequest(message) || utf8.RuneCountInString(message) > 12 {
			candidates = append(candidates, sibling{id: id})
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	if err = rows.Close(); err != nil {
		return nil, 0, err
	}
	if len(candidates) == 0 {
		return nil, 0, nil
	}
	// A worker may claim a sibling between the SELECT and this UPDATE. The
	// state guard makes the cancel a no-op then, and only actually-cancelled
	// text is folded in — otherwise the burst would get answered twice.
	merged := []string{}
	cancelled := 0
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	for _, candidate := range candidates {
		result, execErr := tx.ExecContext(ctx, `
			UPDATE agent_runs
			SET state = 'cancelled', error_code = 'coalesced_by_newer_dialogue', updated_at = ?
			WHERE id = ? AND state = 'queued'`, nowStr, candidate.id)
		if execErr != nil {
			return nil, 0, execErr
		}
		changed, _ := result.RowsAffected()
		if changed == 0 {
			continue
		}
		cancelled++
		if candidate.text != "" {
			merged = append(merged, candidate.text)
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, 0, err
	}
	return merged, cancelled, nil
}

func (a *AgentRuntime) downloadInboundAttachment(ctx context.Context, rawURL string, limit int64) ([]byte, string, error) {
	allowLoopback := a != nil && a.webFetchAllowLoopbackForTest
	endpoint, err := netguard.ValidateSafePublicURL(ctx, rawURL, allowLoopback)
	if err != nil {
		return nil, "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, "", err
	}
	timeout := 30 * time.Second
	if a != nil && a.client != nil && a.client.Timeout > 0 {
		timeout = a.client.Timeout
	}
	var client *http.Client
	if a != nil && a.client != nil && a.client.Transport != nil {
		if _, isStd := a.client.Transport.(*http.Transport); !isStd {
			// Preserve explicit custom mock RoundTripper in unit tests while still
			// re-validating redirect targets.
			cloned := *a.client
			cloned.CheckRedirect = func(next *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many attachment redirects")
				}
				_, redirectErr := netguard.ValidateSafePublicURL(next.Context(), next.URL.String(), allowLoopback)
				return redirectErr
			}
			client = &cloned
		}
	}
	if client == nil {
		client = a.safePublicClient(timeout)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, "", fmt.Errorf("attachment download returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(data) == 0 || int64(len(data)) > limit {
		return nil, "", errors.New("attachment is empty or too large")
	}
	mimeType := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	return data, mimeType, nil
}

func (a *AgentRuntime) storeInboundMedia(data []byte, extension string) (string, error) {
	if len(data) == 0 || strings.TrimSpace(a.mediaDir) == "" {
		return "", errors.New("inbound media is invalid")
	}
	if err := os.MkdirAll(a.mediaDir, 0o700); err != nil {
		return "", err
	}
	id, err := randomID("inbound")
	if err != nil {
		return "", err
	}
	name := id + extension
	temporary, err := os.CreateTemp(a.mediaDir, ".inbound-*.tmp")
	if err != nil {
		return "", err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err = temporary.Chmod(0o600); err == nil {
		_, err = temporary.Write(data)
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if err = os.Rename(temporaryName, filepath.Join(a.mediaDir, name)); err != nil {
		return "", err
	}
	return mediaMountRoot + "/" + name, nil
}

func (a *AgentRuntime) transportPolicy() (string, bool, error) {
	raw, err := a.configStore.integrationRaw("channel_runtime")
	if err != nil {
		return "", false, err
	}
	var policy struct {
		Mode                     string `json:"mode"`
		CaptureUnaddressedGroups bool   `json:"captureUnaddressedGroups"`
	}
	if err = json.Unmarshal(raw, &policy); err != nil {
		return "", false, err
	}
	if policy.Mode != "off" && policy.Mode != "shadow" && policy.Mode != "active" {
		return "", false, errors.New("invalid transport mode")
	}
	return policy.Mode, policy.CaptureUnaddressedGroups, nil
}

func (a *AgentRuntime) eventDecision(eventID string) (map[string]any, bool) {
	var runID, state string
	err := a.readOrPrimaryDB().QueryRow("SELECT id, state FROM agent_runs WHERE event_id = ?", eventID).Scan(&runID, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false
	}
	if err != nil {
		return nil, false
	}
	return map[string]any{
		"accepted": true, "disposition": "owned", "runId": runID,
		"state": state, "reason": "go_core_owned",
	}, true
}

func supportedChannelTransport(value string) bool {
	return supportedActivePlatformType(value)
}
