package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

const groupEventsPruneInterval = 5 * time.Minute

var groupEventsPruneTracker = struct {
	mu   sync.Mutex
	byDB map[*sql.DB]time.Time
}{byDB: map[*sql.DB]time.Time{}}

func (s *MemoryGroupStore) maybePruneExpiredGroupEvents(ctx context.Context, now time.Time, nowFormatted string) error {
	if s == nil || s.runtime == nil || s.runtime.db == nil {
		return nil
	}
	db := s.runtime.db
	groupEventsPruneTracker.mu.Lock()
	if last, ok := groupEventsPruneTracker.byDB[db]; ok && now.Sub(last) >= 0 && now.Sub(last) < groupEventsPruneInterval {
		groupEventsPruneTracker.mu.Unlock()
		return nil
	}
	if len(groupEventsPruneTracker.byDB) > 128 {
		groupEventsPruneTracker.byDB = map[*sql.DB]time.Time{}
	}
	groupEventsPruneTracker.byDB[db] = now
	groupEventsPruneTracker.mu.Unlock()

	var exists int
	err := s.runtime.readOrPrimaryDB().QueryRowContext(
		ctx,
		"SELECT 1 FROM conversation_events WHERE expires_at <= ? LIMIT 1",
		nowFormatted,
	).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.PruneExpiredGroupEvents(ctx)
}

func (s *MemoryGroupStore) ObserveGroupEvent(ctx context.Context, input GroupEventInput, ttl time.Duration) (RecalledGroupEvent, bool, error) {
	if strings.TrimSpace(input.Conversation) == "" || strings.TrimSpace(input.Text) == "" {
		return RecalledGroupEvent{}, false, errors.New("conversation and text are required")
	}
	if ttl <= 0 {
		return RecalledGroupEvent{}, false, errors.New("conversation event ttl must be positive")
	}
	if (input.LegacySource == "") != (input.LegacyID == "") {
		return RecalledGroupEvent{}, false, errors.New("legacy source and id must be provided together")
	}
	if input.OccurredAt.IsZero() {
		input.OccurredAt = s.now()
	}
	if input.ID == "" {
		var err error
		input.ID, err = secureRecordID("evt")
		if err != nil {
			return RecalledGroupEvent{}, false, err
		}
	}
	ciphertext, err := s.runtime.encrypt([]byte(input.Text))
	if err != nil {
		return RecalledGroupEvent{}, false, err
	}
	var encrypted [9][]byte
	optional := [9]string{
		input.Sender, input.SenderDisplayName, input.PersonaID, input.MessageID, input.ThreadKey,
		"", "", "", "",
	}
	if input.ReplyTo != nil {
		optional[5] = input.ReplyTo.MessageID
		optional[6] = input.ReplyTo.SenderKey
		optional[7] = input.ReplyTo.SenderDisplayName
		optional[8] = input.ReplyTo.Text
	}
	for index, value := range optional {
		if strings.TrimSpace(value) == "" {
			continue
		}
		encrypted[index], err = s.runtime.encrypt([]byte(value))
		if err != nil {
			return RecalledGroupEvent{}, false, err
		}
	}
	conversationDigest := s.digest("conversation", input.Conversation)
	senderDigest := s.digest("sender", input.Sender)
	occurredAt := input.OccurredAt.UTC()
	var sourceArg, legacyIDArg any
	if input.LegacySource != "" {
		sourceArg = input.LegacySource
		legacyIDArg = input.LegacyID
	}
	result, err := s.runtime.db.ExecContext(ctx, `
		INSERT INTO conversation_events (
			id, conversation_digest, sender_digest, sender_ref_cipher, sender_display_cipher, persona_id_cipher,
			role, text_cipher, message_id_cipher, thread_key_cipher,
			reply_to_message_id_cipher, reply_to_sender_ref_cipher,
			reply_to_sender_display_cipher, quoted_text_cipher,
			occurred_at, expires_at, legacy_source, legacy_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING
	`, input.ID, conversationDigest, senderDigest, encrypted[0], encrypted[1], encrypted[2], input.Role, ciphertext,
		encrypted[3], encrypted[4], encrypted[5], encrypted[6], encrypted[7], encrypted[8],
		formatStoreTime(occurredAt), formatStoreTime(occurredAt.Add(ttl)), sourceArg, legacyIDArg)
	if err != nil {
		return RecalledGroupEvent{}, false, err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return RecalledGroupEvent{}, false, err
	}
	if inserted == 1 {
		return RecalledGroupEvent{
			ID: input.ID, SenderRef: input.Sender, SenderDisplayName: input.SenderDisplayName, PersonaID: input.PersonaID,
			Role: input.Role, UntrustedText: input.Text, MessageID: input.MessageID,
			ThreadKey: input.ThreadKey, ReplyToMessageID: optional[5],
			ReplyToSenderRef: optional[6], ReplyToSenderDisplayName: optional[7],
			UntrustedQuotedText: optional[8], OccurredAt: occurredAt,
		}, true, nil
	}

	existing, found, err := s.groupEventByIdentity(ctx, input.ID, input.LegacySource, input.LegacyID)
	if err != nil {
		return RecalledGroupEvent{}, false, err
	}
	if !found {
		return RecalledGroupEvent{}, false, errors.New("conversation event conflict could not be resolved")
	}
	if subtle.ConstantTimeCompare(existing.conversationDigest, conversationDigest) != 1 {
		return RecalledGroupEvent{}, false, errors.New("conversation event belongs to another conversation")
	}
	return existing.event, false, nil
}

func (s *MemoryGroupStore) RecentGroupEvents(ctx context.Context, conversation string, limit int) ([]RecalledGroupEvent, error) {
	if strings.TrimSpace(conversation) == "" {
		return nil, errors.New("conversation is required")
	}
	now := s.now().UTC()
	nowFormatted := formatStoreTime(now)
	if err := s.maybePruneExpiredGroupEvents(ctx, now, nowFormatted); err != nil {
		return nil, err
	}
	limit = normalizeGroupEventLimit(limit)
	rows, err := s.runtime.readOrPrimaryDB().QueryContext(ctx, `
		SELECT id, sender_ref_cipher, sender_display_cipher, persona_id_cipher, role, text_cipher,
			message_id_cipher, thread_key_cipher, reply_to_message_id_cipher,
			reply_to_sender_ref_cipher, reply_to_sender_display_cipher, quoted_text_cipher, occurred_at
		FROM conversation_events
		WHERE conversation_digest = ? AND expires_at > ?
		ORDER BY occurred_at DESC, id DESC
		LIMIT ?
	`, s.digest("conversation", conversation), nowFormatted, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	reverse := make([]RecalledGroupEvent, 0, limit)
	for rows.Next() {
		var event RecalledGroupEvent
		var ciphertext []byte
		var optional [9][]byte
		var occurredAt string
		if err := rows.Scan(&event.ID, &optional[0], &optional[1], &optional[2], &event.Role, &ciphertext,
			&optional[3], &optional[4], &optional[5], &optional[6], &optional[7], &optional[8], &occurredAt); err != nil {
			return nil, err
		}
		plaintext, err := s.runtime.decrypt(ciphertext)
		if err != nil {
			return nil, fmt.Errorf("decrypt conversation event %s: %w", event.ID, err)
		}
		event.UntrustedText = string(plaintext)
		var values [9]string
		for index := range values {
			if len(optional[index]) == 0 {
				continue
			}
			decoded, decryptErr := s.runtime.decrypt(optional[index])
			if decryptErr != nil {
				return nil, fmt.Errorf("decrypt conversation metadata %s: %w", event.ID, decryptErr)
			}
			values[index] = string(decoded)
		}
		event.SenderRef, event.SenderDisplayName, event.PersonaID = values[0], values[1], values[2]
		event.MessageID, event.ThreadKey = values[3], values[4]
		event.ReplyToMessageID, event.ReplyToSenderRef = values[5], values[6]
		event.ReplyToSenderDisplayName, event.UntrustedQuotedText = values[7], values[8]
		event.OccurredAt, err = parseStoreTime(occurredAt)
		if err != nil {
			return nil, err
		}
		reverse = append(reverse, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for left, right := 0, len(reverse)-1; left < right; left, right = left+1, right-1 {
		reverse[left], reverse[right] = reverse[right], reverse[left]
	}
	return reverse, nil
}

func (s *MemoryGroupStore) RecentPersonaGroupEvents(
	ctx context.Context,
	conversation, personaID string,
	limit int,
) ([]RecalledGroupEvent, error) {
	if strings.TrimSpace(conversation) == "" {
		return nil, errors.New("conversation is required")
	}
	now := s.now().UTC()
	nowFormatted := formatStoreTime(now)
	if err := s.maybePruneExpiredGroupEvents(ctx, now, nowFormatted); err != nil {
		return nil, err
	}
	limit = normalizeGroupEventLimit(limit)
	scanLimit := limit * 4
	if scanLimit < 100 {
		scanLimit = 100
	}
	if scanLimit > maxGroupEventQueryLimit {
		scanLimit = maxGroupEventQueryLimit
	}
	rows, err := s.runtime.readOrPrimaryDB().QueryContext(ctx, `
		SELECT id, sender_ref_cipher, sender_display_cipher, persona_id_cipher, role, text_cipher,
			message_id_cipher, thread_key_cipher, reply_to_message_id_cipher,
			reply_to_sender_ref_cipher, reply_to_sender_display_cipher, quoted_text_cipher, occurred_at
		FROM conversation_events
		WHERE conversation_digest = ? AND expires_at > ?
		ORDER BY occurred_at DESC, id DESC
		LIMIT ?
	`, s.digest("conversation", conversation), nowFormatted, scanLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	filtered := make([]RecalledGroupEvent, 0, limit)
	for rows.Next() {
		var event RecalledGroupEvent
		var ciphertext []byte
		var optional [9][]byte
		var occurredAt string
		if err := rows.Scan(&event.ID, &optional[0], &optional[1], &optional[2], &event.Role, &ciphertext,
			&optional[3], &optional[4], &optional[5], &optional[6], &optional[7], &optional[8], &occurredAt); err != nil {
			return nil, err
		}
		var rowPersonaID string
		if len(optional[2]) > 0 {
			decoded, decryptErr := s.runtime.decrypt(optional[2])
			if decryptErr != nil {
				return nil, fmt.Errorf("decrypt conversation metadata %s: %w", event.ID, decryptErr)
			}
			rowPersonaID = string(decoded)
		}
		if !personaEventMatches(rowPersonaID, personaID) {
			continue
		}
		plaintext, err := s.runtime.decrypt(ciphertext)
		if err != nil {
			return nil, fmt.Errorf("decrypt conversation event %s: %w", event.ID, err)
		}
		event.UntrustedText = string(plaintext)
		var values [9]string
		values[2] = rowPersonaID
		for index := range values {
			if index == 2 || len(optional[index]) == 0 {
				continue
			}
			decoded, decryptErr := s.runtime.decrypt(optional[index])
			if decryptErr != nil {
				return nil, fmt.Errorf("decrypt conversation metadata %s: %w", event.ID, decryptErr)
			}
			values[index] = string(decoded)
		}
		event.SenderRef, event.SenderDisplayName, event.PersonaID = values[0], values[1], values[2]
		event.MessageID, event.ThreadKey = values[3], values[4]
		event.ReplyToMessageID, event.ReplyToSenderRef = values[5], values[6]
		event.ReplyToSenderDisplayName, event.UntrustedQuotedText = values[7], values[8]
		event.OccurredAt, err = parseStoreTime(occurredAt)
		if err != nil {
			return nil, err
		}
		filtered = append(filtered, event)
		if len(filtered) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for left, right := 0, len(filtered)-1; left < right; left, right = left+1, right-1 {
		filtered[left], filtered[right] = filtered[right], filtered[left]
	}
	return filtered, nil
}

func personaEventMatches(eventPersonaID, requestedPersonaID string) bool {
	eventPersonaID = strings.TrimSpace(eventPersonaID)
	requestedPersonaID = strings.TrimSpace(requestedPersonaID)
	if eventPersonaID == requestedPersonaID {
		return true
	}
	return eventPersonaID == "" && (requestedPersonaID == "" || requestedPersonaID == "doubao")
}

// RecentGroupSisterEvents returns recent public assistant replies from sibling
// personas in the same group conversation so sisters in one group can see and
// riff on each other without polluting the caller's own assistant turn history.
func (s *MemoryGroupStore) RecentGroupSisterEvents(
	ctx context.Context,
	conversation, selfPersonaID string,
	within time.Duration,
	limit int,
) ([]RecalledGroupEvent, error) {
	if s == nil || limit <= 0 {
		return nil, nil
	}
	if within <= 0 {
		within = 15 * time.Minute
	}
	scanLimit := 40
	events, err := s.RecentGroupEvents(ctx, conversation, scanLimit)
	if err != nil {
		return nil, err
	}
	selfID := canonicalCardPersonaID(selfPersonaID)
	cutoff := s.now().UTC().Add(-within)
	filtered := make([]RecalledGroupEvent, 0, limit)
	for index := len(events) - 1; index >= 0 && len(filtered) < limit; index-- {
		ev := events[index]
		if ev.Role != "assistant" {
			continue
		}
		evPID := canonicalCardPersonaID(ev.PersonaID)
		if evPID == "" || evPID == selfID {
			continue
		}
		if !ev.OccurredAt.IsZero() && ev.OccurredAt.Before(cutoff) {
			continue
		}
		text := strings.TrimSpace(ev.UntrustedText)
		if text == "" || shouldFilterConversationHistoryText(ev.Role, text) {
			continue
		}
		filtered = append(filtered, ev)
	}
	for left, right := 0, len(filtered)-1; left < right; left, right = left+1, right-1 {
		filtered[left], filtered[right] = filtered[right], filtered[left]
	}
	return filtered, nil
}

func rankGroupEventsByQuery(events []RecalledGroupEvent, queryTokens map[string]struct{}, now time.Time, resultLimit int) []RecalledGroupEvent {
	type scoredEvent struct {
		event RecalledGroupEvent
		score float64
	}
	scored := make([]scoredEvent, 0, min(resultLimit, len(events)))
	for _, event := range events {
		contentTokens := memorySearchTokens(event.UntrustedText)
		intersection := 0
		for token := range queryTokens {
			if _, ok := contentTokens[token]; ok {
				intersection++
			}
		}
		if intersection == 0 {
			continue
		}
		coverage := float64(intersection) / float64(maxInt(1, len(queryTokens)))
		recency := math.Exp(-math.Max(0, now.Sub(event.OccurredAt).Hours()) / (24 * 180))
		scored = append(scored, scoredEvent{event: event, score: coverage + recency*0.15})
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score == scored[j].score {
			return scored[i].event.OccurredAt.After(scored[j].event.OccurredAt)
		}
		return scored[i].score > scored[j].score
	})
	if len(scored) > resultLimit {
		scored = scored[:resultLimit]
	}
	result := make([]RecalledGroupEvent, 0, len(scored))
	for _, item := range scored {
		result = append(result, item.event)
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].OccurredAt.Before(result[j].OccurredAt)
	})
	return result
}

func (s *MemoryGroupStore) SearchGroupEvents(
	ctx context.Context,
	conversation, query string,
	scanLimit, resultLimit int,
) ([]RecalledGroupEvent, error) {
	queryTokens := memorySearchTokens(stripHistoryRecallWords(query))
	if len(queryTokens) == 0 || resultLimit <= 0 {
		return nil, nil
	}
	events, err := s.RecentGroupEvents(ctx, conversation, scanLimit)
	if err != nil {
		return nil, err
	}
	return rankGroupEventsByQuery(events, queryTokens, s.now().UTC(), resultLimit), nil
}

func (s *MemoryGroupStore) SearchPersonaGroupEvents(
	ctx context.Context,
	conversation, personaID, query string,
	scanLimit, resultLimit int,
) ([]RecalledGroupEvent, error) {
	queryTokens := memorySearchTokens(stripHistoryRecallWords(query))
	if len(queryTokens) == 0 || resultLimit <= 0 {
		return nil, nil
	}
	events, err := s.RecentPersonaGroupEvents(ctx, conversation, personaID, scanLimit)
	if err != nil {
		return nil, err
	}
	return rankGroupEventsByQuery(events, queryTokens, s.now().UTC(), normalizeGroupEventLimit(resultLimit)), nil
}

func stripHistoryRecallWords(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, marker := range []string{
		"之前", "上次", "以前", "前面", "当时", "刚才", "还记得", "记不记得",
		"我们说过", "我们聊过", "聊过", "提过", "回顾", "翻一下", "找一下", "那个",
	} {
		value = strings.ReplaceAll(value, marker, " ")
	}
	return strings.TrimSpace(value)
}

func (s *MemoryGroupStore) PruneExpiredGroupEvents(ctx context.Context) error {
	_, err := s.runtime.db.ExecContext(ctx,
		"DELETE FROM conversation_events WHERE expires_at <= ?",
		formatStoreTime(s.now().UTC()),
	)
	return err
}

func (s *MemoryGroupStore) TrimGroupEvents(ctx context.Context, conversation string, maximum int) error {
	if strings.TrimSpace(conversation) == "" || maximum < 1 {
		return errors.New("conversation and maximum are required")
	}
	_, err := s.runtime.db.ExecContext(ctx, `
		DELETE FROM conversation_events
		WHERE conversation_digest = ? AND id NOT IN (
			SELECT id FROM conversation_events
			WHERE conversation_digest = ?
			ORDER BY occurred_at DESC, id DESC LIMIT ?
		)
	`, s.digest("conversation", conversation), s.digest("conversation", conversation), maximum)
	return err
}

func (s *MemoryGroupStore) MarkBotReplyAck(ctx context.Context, conversation string, ackAt time.Time) error {
	if strings.TrimSpace(conversation) == "" {
		return errors.New("conversation is required")
	}
	if ackAt.IsZero() {
		ackAt = s.now()
	}
	formattedAck := formatStoreTime(ackAt.UTC())
	_, err := s.runtime.db.ExecContext(ctx, `
		INSERT INTO conversation_state (conversation_digest, last_bot_reply_ack_at, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(conversation_digest) DO UPDATE SET
			last_bot_reply_ack_at = CASE
				WHEN conversation_state.last_bot_reply_ack_at IS NULL
					OR excluded.last_bot_reply_ack_at > conversation_state.last_bot_reply_ack_at
				THEN excluded.last_bot_reply_ack_at
				ELSE conversation_state.last_bot_reply_ack_at
			END,
			updated_at = excluded.updated_at
	`, s.digest("conversation", conversation), formattedAck, formatStoreTime(s.now().UTC()))
	return err
}
