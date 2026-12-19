package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

const (
	maxMemoryQueryLimit     = 100
	maxGroupEventQueryLimit = 20000
)

type memoryVectorCacheEntry struct {
	contentDigest [sha256.Size]byte
	vector        []float32
}

type memoryVectorCache struct {
	mu      sync.RWMutex
	entries map[string]memoryVectorCacheEntry
}

const maxMemoryVectorCacheEntries = 2048

type MemoryGroupStore struct {
	runtime     *AgentRuntime
	identityKey []byte
	now         func() time.Time
	vecCache    *memoryVectorCache
}

type RecalledMemory struct {
	ID               string     `json:"id"`
	PersonaID        string     `json:"personaId,omitempty"`
	ScopeKind        string     `json:"scopeKind,omitempty"`
	ScopeReference   string     `json:"scopeReference,omitempty"`
	UntrustedContent string     `json:"content"`
	Source           string     `json:"source"`
	Kind             string     `json:"kind"`
	Confidence       float64    `json:"confidence"`
	Importance       float64    `json:"importance"`
	AccessCount      int        `json:"accessCount"`
	LastAccessedAt   *time.Time `json:"lastAccessedAt,omitempty"`
	ExpiresAt        *time.Time `json:"expiresAt,omitempty"`
	CreatedAt        time.Time  `json:"createdAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
}

type MemoryMetadata struct {
	Source     string
	Kind       string
	Confidence float64
	Importance float64
	ExpiresAt  *time.Time
}

type GroupEventInput struct {
	ID                string
	Conversation      string
	Sender            string
	SenderDisplayName string
	PersonaID         string
	Role              string
	Text              string
	MessageID         string
	ThreadKey         string
	ReplyTo           *transportReplyReference
	OccurredAt        time.Time
	LegacySource      string
	LegacyID          string
}

type RecalledGroupEvent struct {
	ID                       string
	SenderRef                string
	SenderDisplayName        string
	PersonaID                string
	Role                     string
	UntrustedText            string
	MessageID                string
	ThreadKey                string
	ReplyToMessageID         string
	ReplyToSenderRef         string
	ReplyToSenderDisplayName string
	UntrustedQuotedText      string
	OccurredAt               time.Time
}

type RecalledEpisode struct {
	ID         string    `json:"id"`
	PersonaID  string    `json:"personaId"`
	ThreadKey  string    `json:"threadKey,omitempty"`
	Summary    string    `json:"summary"`
	EventCount int       `json:"eventCount"`
	StartedAt  time.Time `json:"startedAt"`
	EndedAt    time.Time `json:"endedAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type RelationshipState struct {
	Stage            string             `json:"stage"`
	Intimacy         float64            `json:"intimacy"`
	AutoIntimacy     float64            `json:"autoIntimacy"`
	IntimacyLocked   bool               `json:"intimacyLocked"`
	InteractionCount int                `json:"interactionCount"`
	AddressedCount   int                `json:"addressedCount"`
	ReplyCount       int                `json:"replyCount"`
	LastInteraction  time.Time          `json:"lastInteraction"`
	LastReply        time.Time          `json:"lastReply,omitempty"`
	Pulse            *RelationshipPulse `json:"pulse,omitempty"`
}

// RelationshipPulse is derived from actual interactions and memory use. It is
// an internal tendency, not a claim about what the other person feels.
type RelationshipPulse struct {
	Ready                 bool    `json:"ready"`
	OutputReflow          float64 `json:"outputReflow"`
	FeedbackReady         bool    `json:"feedbackReady"`
	QuestionsObserved     int     `json:"questionsObserved"`
	QuestionsAnswered     int     `json:"questionsAnswered"`
	Corrections           int     `json:"corrections"`
	Accepted              int     `json:"accepted"`
	MemoryResonance       float64 `json:"memoryResonance"`
	RoutineExpectation    float64 `json:"routineExpectation"`
	Longing               float64 `json:"longing"`
	Sharing               float64 `json:"sharing"`
	BucketHealth          float64 `json:"bucketHealth"`
	MemoryCount           int     `json:"memoryCount"`
	MemoryKinds           int     `json:"memoryKinds"`
	RecentInteractions    int     `json:"recentInteractions"`
	ReplyCount            int     `json:"replyCount"`
	TypicalGapHours       float64 `json:"typicalGapHours"`
	HoursSinceInteraction float64 `json:"hoursSinceInteraction"`
	PreferredHour         int     `json:"preferredHour"`
	Evidence              string  `json:"evidence"`
}

type RelationshipIdentity struct {
	PersonaID         string
	ConversationRef   string
	SenderRef         string
	SenderDisplayName string
}

type ManagedRelationship struct {
	ID                string            `json:"id"`
	PersonaID         string            `json:"personaId"`
	ConversationRef   string            `json:"conversationRef"`
	SenderRef         string            `json:"senderRef,omitempty"`
	SenderDisplayName string            `json:"senderDisplayName"`
	State             RelationshipState `json:"state"`
}

func NewMemoryGroupStore(runtime *AgentRuntime, identityKey []byte) (*MemoryGroupStore, error) {
	if runtime == nil || runtime.db == nil || runtime.aead == nil {
		return nil, errors.New("runtime database and encryption are required")
	}
	if len(identityKey) != sha256.Size {
		return nil, errors.New("identity key must contain exactly 32 bytes")
	}
	key := append([]byte(nil), identityKey...)
	return &MemoryGroupStore{
		runtime:     runtime,
		identityKey: key,
		now:         time.Now,
		vecCache:    &memoryVectorCache{entries: make(map[string]memoryVectorCacheEntry, 64)},
	}, nil
}

func (s *MemoryGroupStore) InitSchema(ctx context.Context) error {
	_, err := s.runtime.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS memory_capture_queue(event BLOB PRIMARY KEY,scope BLOB NOT NULL,payload BLOB,queued INTEGER NOT NULL);
        CREATE INDEX IF NOT EXISTS capture_pending ON memory_capture_queue(scope,queued) WHERE payload IS NOT NULL;
        CREATE TABLE IF NOT EXISTS memory_revocations(scope BLOB NOT NULL,content BLOB NOT NULL,event BLOB,fact BLOB,revoked TEXT NOT NULL,PRIMARY KEY(scope,content));
        CREATE TABLE IF NOT EXISTS agent_memories (
			id TEXT PRIMARY KEY,
			scope_digest BLOB NOT NULL,
			content_cipher BLOB NOT NULL,
			content_digest BLOB NOT NULL,
			legacy_source TEXT,
			legacy_id TEXT,
			source TEXT NOT NULL DEFAULT 'manual',
			kind TEXT NOT NULL DEFAULT 'fact',
			confidence REAL NOT NULL DEFAULT 1,
			importance REAL NOT NULL DEFAULT 0.5,
			access_count INTEGER NOT NULL DEFAULT 0,
			last_accessed_at TEXT,
			expires_at TEXT,
			persona_id TEXT,
			scope_kind TEXT,
			scope_ref_cipher BLOB,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(scope_digest, content_digest)
		);
		CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_memories_legacy
			ON agent_memories(legacy_source, legacy_id)
			WHERE legacy_source IS NOT NULL AND legacy_id IS NOT NULL;
		CREATE INDEX IF NOT EXISTS idx_agent_memories_scope_updated
			ON agent_memories(scope_digest, updated_at DESC);

		CREATE TABLE IF NOT EXISTS conversation_events (
			id TEXT PRIMARY KEY,
			conversation_digest BLOB NOT NULL,
			sender_digest BLOB NOT NULL,
			sender_ref_cipher BLOB,
			sender_display_cipher BLOB,
			persona_id_cipher BLOB,
			role TEXT NOT NULL,
			text_cipher BLOB NOT NULL,
			message_id_cipher BLOB,
			thread_key_cipher BLOB,
			reply_to_message_id_cipher BLOB,
			reply_to_sender_ref_cipher BLOB,
			reply_to_sender_display_cipher BLOB,
			quoted_text_cipher BLOB,
			occurred_at TEXT NOT NULL,
			expires_at TEXT NOT NULL,
			legacy_source TEXT,
			legacy_id TEXT
		);
		CREATE UNIQUE INDEX IF NOT EXISTS idx_conversation_events_legacy
			ON conversation_events(legacy_source, legacy_id)
			WHERE legacy_source IS NOT NULL AND legacy_id IS NOT NULL;
		CREATE INDEX IF NOT EXISTS idx_conversation_events_recent
			ON conversation_events(conversation_digest, occurred_at DESC);
		CREATE INDEX IF NOT EXISTS idx_conversation_events_expiry
			ON conversation_events(expires_at);

		CREATE TABLE IF NOT EXISTS conversation_state (
			conversation_digest BLOB PRIMARY KEY,
			last_bot_reply_ack_at TEXT,
			updated_at TEXT NOT NULL
		);

		CREATE TABLE IF NOT EXISTS relationship_events (
			event_id TEXT PRIMARY KEY,
			conversation_digest BLOB NOT NULL,
			sender_digest BLOB NOT NULL,
			occurred_at TEXT NOT NULL
		);

		CREATE TABLE IF NOT EXISTS relationship_reply_events (
			delivery_id TEXT PRIMARY KEY,
			conversation_digest BLOB NOT NULL,
			sender_digest BLOB NOT NULL,
			occurred_at TEXT NOT NULL
		);

		CREATE TABLE IF NOT EXISTS member_relationship_state (
			conversation_digest BLOB NOT NULL,
			sender_digest BLOB NOT NULL,
			relationship_id TEXT NOT NULL DEFAULT '',
			persona_id TEXT NOT NULL DEFAULT '',
			conversation_ref_cipher BLOB,
			sender_ref_cipher BLOB,
			sender_display_cipher BLOB,
			interaction_count INTEGER NOT NULL DEFAULT 0,
			addressed_count INTEGER NOT NULL DEFAULT 0,
			reply_count INTEGER NOT NULL DEFAULT 0,
			manual_intimacy REAL,
			intimacy_locked INTEGER NOT NULL DEFAULT 0,
			last_interaction_at TEXT NOT NULL,
			last_reply_at TEXT,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (conversation_digest, sender_digest)
		);

		CREATE TABLE IF NOT EXISTS conversation_episodes (
			id TEXT PRIMARY KEY,
			conversation_digest BLOB NOT NULL,
			persona_id TEXT NOT NULL,
			thread_key_cipher BLOB,
			summary_cipher BLOB NOT NULL,
			event_count INTEGER NOT NULL,
			started_at TEXT NOT NULL,
			ended_at TEXT NOT NULL,
			expires_at TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(conversation_digest, persona_id, id)
		);
	`)
	if err != nil {
		return err
	}
	for _, column := range []struct{ name, definition string }{
		{"sender_ref_cipher", "BLOB"},
		{"sender_display_cipher", "BLOB"},
		{"persona_id_cipher", "BLOB"},
		{"message_id_cipher", "BLOB"},
		{"thread_key_cipher", "BLOB"},
		{"reply_to_message_id_cipher", "BLOB"},
		{"reply_to_sender_ref_cipher", "BLOB"},
		{"reply_to_sender_display_cipher", "BLOB"},
		{"quoted_text_cipher", "BLOB"},
	} {
		if err = ensureRuntimeColumn(s.runtime.db, "conversation_events", column.name, column.definition); err != nil {
			return err
		}
	}
	for _, column := range []struct{ name, definition string }{
		{"relationship_id", "TEXT NOT NULL DEFAULT ''"},
		{"persona_id", "TEXT NOT NULL DEFAULT ''"},
		{"conversation_ref_cipher", "BLOB"},
		{"sender_ref_cipher", "BLOB"},
		{"sender_display_cipher", "BLOB"},
		{"manual_intimacy", "REAL"},
		{"intimacy_locked", "INTEGER NOT NULL DEFAULT 0"},
		{"reply_count", "INTEGER NOT NULL DEFAULT 0"},
		{"last_reply_at", "TEXT"},
	} {
		if err = ensureRuntimeColumn(s.runtime.db, "member_relationship_state", column.name, column.definition); err != nil {
			return err
		}
	}
	for _, column := range []struct{ name, definition string }{
		{"source", "TEXT NOT NULL DEFAULT 'manual'"},
		{"kind", "TEXT NOT NULL DEFAULT 'fact'"},
		{"confidence", "REAL NOT NULL DEFAULT 1"},
		{"importance", "REAL NOT NULL DEFAULT 0.5"},
		{"access_count", "INTEGER NOT NULL DEFAULT 0"},
		{"last_accessed_at", "TEXT"},
		{"expires_at", "TEXT"},
		{"persona_id", "TEXT"},
		{"scope_kind", "TEXT"},
		{"scope_ref_cipher", "BLOB"},
		{"fact_key_digest", "BLOB"},
		{"source_event_digest", "BLOB"},
		{"observed_at", "TEXT"},
	} {
		if err = ensureRuntimeColumn(s.runtime.db, "agent_memories", column.name, column.definition); err != nil {
			return err
		}
	}
	// 机器人对话级情绪底色:被夸/被怼/办砸事的短寿命状态,只影响语气。
	for _, column := range []struct{ name, definition string }{
		{"bot_mood", "TEXT NOT NULL DEFAULT ''"},
		{"bot_mood_updated_at", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err = ensureRuntimeColumn(s.runtime.db, "conversation_state", column.name, column.definition); err != nil {
			return err
		}
	}
	_, err = s.runtime.db.ExecContext(ctx, `
		CREATE INDEX IF NOT EXISTS idx_agent_memories_scope_relevance
			ON agent_memories(scope_digest, importance DESC, updated_at DESC);
		CREATE INDEX IF NOT EXISTS idx_agent_memories_expiry ON agent_memories(expires_at);
		CREATE INDEX IF NOT EXISTS idx_agent_memories_fact
			ON agent_memories(scope_digest, fact_key_digest);
		CREATE TABLE IF NOT EXISTS agent_memory_embeddings (
			memory_id TEXT NOT NULL REFERENCES agent_memories(id) ON DELETE CASCADE,
			endpoint_digest BLOB NOT NULL,
			content_digest BLOB NOT NULL,
			vector_cipher BLOB NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY(memory_id, endpoint_digest)
		);
		CREATE TRIGGER IF NOT EXISTS invalidate_changed_memory AFTER UPDATE OF content_digest ON agent_memories
        WHEN OLD.content_digest<>NEW.content_digest BEGIN DELETE FROM agent_memory_embeddings WHERE memory_id=OLD.id; END;
        CREATE INDEX IF NOT EXISTS idx_agent_memories_persona
			ON agent_memories(persona_id, scope_kind, updated_at DESC);
		CREATE INDEX IF NOT EXISTS idx_relationship_state_recent
			ON member_relationship_state(conversation_digest, last_interaction_at DESC);
		CREATE INDEX IF NOT EXISTS idx_relationship_state_persona_recent
			ON member_relationship_state(persona_id, last_interaction_at DESC, relationship_id DESC);
		CREATE INDEX IF NOT EXISTS idx_relationship_events_lookup
			ON relationship_events(conversation_digest, sender_digest, occurred_at DESC);
		CREATE INDEX IF NOT EXISTS idx_relationship_events_occurred
			ON relationship_events(occurred_at);
		CREATE INDEX IF NOT EXISTS idx_relationship_reply_events_lookup
			ON relationship_reply_events(conversation_digest, sender_digest, occurred_at DESC);
		CREATE UNIQUE INDEX IF NOT EXISTS idx_relationship_state_id
			ON member_relationship_state(relationship_id) WHERE relationship_id <> '';
		CREATE INDEX IF NOT EXISTS idx_conversation_episodes_recent
			ON conversation_episodes(conversation_digest, persona_id, ended_at DESC);
		CREATE INDEX IF NOT EXISTS idx_memory_revocations_scope_fact
			ON memory_revocations(scope, fact) WHERE fact IS NOT NULL;
		CREATE INDEX IF NOT EXISTS idx_memory_revocations_scope_event
			ON memory_revocations(scope, event) WHERE event IS NOT NULL;
		CREATE INDEX IF NOT EXISTS idx_memory_capture_queue_queued
			ON memory_capture_queue(queued);
		CREATE INDEX IF NOT EXISTS idx_conversation_events_recent_v2
			ON conversation_events(conversation_digest, occurred_at DESC, id DESC);
		CREATE INDEX IF NOT EXISTS idx_conversation_events_occurred
			ON conversation_events(occurred_at DESC);
	`)
	if err == nil {
		_, err = s.runtime.db.ExecContext(ctx, `
			UPDATE member_relationship_state
			SET relationship_id = 'rel_' || lower(hex(conversation_digest) || hex(sender_digest))
			WHERE relationship_id = ''
		`)
	}
	if err != nil {
		return err
	}
	return s.backfillRelationshipIdentities(ctx)
}

func (s *MemoryGroupStore) backfillRelationshipIdentities(ctx context.Context) error {
	rows, err := s.runtime.db.QueryContext(ctx, `
		WITH latest AS (
			SELECT state.rowid AS state_rowid,
				(SELECT relations.event_id
				 FROM relationship_events relations
				 JOIN conversation_events events ON events.id = relations.event_id
				 WHERE relations.conversation_digest = state.conversation_digest
				   AND relations.sender_digest = state.sender_digest
				   AND events.persona_id_cipher IS NOT NULL
				 ORDER BY relations.occurred_at DESC LIMIT 1) AS event_id
			FROM member_relationship_state state
			WHERE state.persona_id = ''
		)
		SELECT latest.state_rowid, events.persona_id_cipher, events.sender_ref_cipher, events.sender_display_cipher
		FROM latest
		LEFT JOIN conversation_events events ON events.id = latest.event_id
		WHERE latest.event_id IS NOT NULL
	`)
	if err != nil {
		return err
	}
	type relationshipIdentityBackfill struct {
		rowID                    int64
		persona, sender, display []byte
		personaID                string
	}
	pending := make([]relationshipIdentityBackfill, 0)
	for rows.Next() {
		var item relationshipIdentityBackfill
		if err = rows.Scan(&item.rowID, &item.persona, &item.sender, &item.display); err != nil {
			rows.Close()
			return err
		}
		if len(item.persona) == 0 {
			continue
		}
		plaintext, decryptErr := s.runtime.decrypt(item.persona)
		if decryptErr != nil || strings.TrimSpace(string(plaintext)) == "" {
			continue
		}
		item.personaID = strings.TrimSpace(string(plaintext))
		pending = append(pending, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}
	tx, err := s.runtime.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range pending {
		if _, err = tx.ExecContext(ctx, `
			UPDATE member_relationship_state
			SET persona_id = ?, sender_ref_cipher = COALESCE(sender_ref_cipher, ?),
				sender_display_cipher = COALESCE(sender_display_cipher, ?)
			WHERE rowid = ? AND persona_id = ''
		`, item.personaID, nullableBytes(item.sender), nullableBytes(item.display), item.rowID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *MemoryGroupStore) MaybeRefreshEpisodeSummary(
	ctx context.Context, conversation, personaID, threadKey string,
	interval, window int, ttl time.Duration,
) error {
	if interval <= 0 || window <= 0 || ttl <= 0 || strings.TrimSpace(personaID) == "" {
		return nil
	}
	var count int
	if err := s.runtime.db.QueryRowContext(ctx, `
		SELECT count(*) FROM conversation_events
		WHERE conversation_digest = ? AND expires_at > ?
	`, s.digest("conversation", conversation), formatStoreTime(s.now().UTC())).Scan(&count); err != nil {
		return err
	}
	if count == 0 || count%interval != 0 {
		return nil
	}
	events, err := s.RecentPersonaGroupEvents(ctx, conversation, personaID, window)
	if err != nil || len(events) == 0 {
		return err
	}
	var summary strings.Builder
	for _, event := range events {
		line := conversationEventLine(event, truncateRunes(strings.TrimSpace(event.UntrustedText), 180))
		if line == "" {
			continue
		}
		if summary.Len() > 0 {
			summary.WriteString("；")
		}
		summary.WriteString(line)
		if summary.Len() >= 1800 {
			break
		}
	}
	if strings.TrimSpace(summary.String()) == "" {
		return nil
	}
	endedAt := events[len(events)-1].OccurredAt
	startedAt := events[0].OccurredAt
	if startedAt.After(endedAt) {
		startedAt, endedAt = endedAt, startedAt
	}
	threadKeyCipher, err := s.runtime.encrypt([]byte(strings.TrimSpace(threadKey)))
	if err != nil {
		return err
	}
	summaryCipher, err := s.runtime.encrypt([]byte(summary.String()))
	if err != nil {
		return err
	}
	id := "episode-" + hex.EncodeToString(s.digestBytes("episode", []byte(conversation), []byte(personaID), []byte(threadKey)))
	now := s.now().UTC()
	_, err = s.runtime.db.ExecContext(ctx, `
		INSERT INTO conversation_episodes (
			id, conversation_digest, persona_id, thread_key_cipher, summary_cipher,
			event_count, started_at, ended_at, expires_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET thread_key_cipher = excluded.thread_key_cipher,
			summary_cipher = excluded.summary_cipher, event_count = excluded.event_count,
			started_at = excluded.started_at, ended_at = excluded.ended_at,
			expires_at = excluded.expires_at, updated_at = excluded.updated_at
	`, id, s.digest("conversation", conversation), personaID, nullableBytes(threadKeyCipher), summaryCipher,
		len(events), formatStoreTime(startedAt), formatStoreTime(endedAt), formatStoreTime(now.Add(ttl)),
		formatStoreTime(now), formatStoreTime(now))
	return err
}

func (s *MemoryGroupStore) RecentPersonaEpisodes(
	ctx context.Context, conversation, personaID string, limit int,
) ([]RecalledEpisode, error) {
	limit = normalizeStoreLimit(limit)
	rows, err := s.runtime.db.QueryContext(ctx, `
		SELECT id, persona_id, thread_key_cipher, summary_cipher, event_count,
			started_at, ended_at, updated_at
		FROM conversation_episodes
		WHERE conversation_digest = ? AND persona_id = ? AND expires_at > ?
		ORDER BY ended_at DESC, id DESC LIMIT ?
	`, s.digest("conversation", conversation), strings.TrimSpace(personaID), formatStoreTime(s.now().UTC()), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]RecalledEpisode, 0, limit)
	for rows.Next() {
		var item RecalledEpisode
		var threadCipher, summaryCipher []byte
		var startedAt, endedAt, updatedAt string
		if err := rows.Scan(&item.ID, &item.PersonaID, &threadCipher, &summaryCipher, &item.EventCount, &startedAt, &endedAt, &updatedAt); err != nil {
			return nil, err
		}
		plaintext, err := s.runtime.decrypt(summaryCipher)
		if err != nil {
			return nil, err
		}
		item.Summary = string(plaintext)
		if len(threadCipher) > 0 {
			plaintext, err = s.runtime.decrypt(threadCipher)
			if err != nil {
				return nil, err
			}
			item.ThreadKey = string(plaintext)
		}
		if item.StartedAt, err = parseStoreTime(startedAt); err != nil {
			return nil, err
		}
		if item.EndedAt, err = parseStoreTime(endedAt); err != nil {
			return nil, err
		}
		if item.UpdatedAt, err = parseStoreTime(updatedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// ObserveBotMoodCue 记录一条会指向机器人自身情绪的线索(被夸/被怼/办砸)。
// 空 mood 不写入;情绪只影响语气,由读取侧按 TTL 判定是否仍然有效。
func (s *MemoryGroupStore) ObserveBotMoodCue(ctx context.Context, conversation, mood string) error {
	if strings.TrimSpace(conversation) == "" || strings.TrimSpace(mood) == "" {
		return nil
	}
	now := formatStoreTime(s.now().UTC())
	_, err := s.runtime.db.ExecContext(ctx, `
		INSERT INTO conversation_state (conversation_digest, bot_mood, bot_mood_updated_at, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(conversation_digest) DO UPDATE SET
			bot_mood = excluded.bot_mood,
			bot_mood_updated_at = excluded.bot_mood_updated_at,
			updated_at = excluded.updated_at
	`, s.digest("conversation", conversation), strings.TrimSpace(mood), now, now)
	return err
}

// BotMood 返回该会话内机器人当前仍有效的情绪底色;过期返回空。
func (s *MemoryGroupStore) BotMood(ctx context.Context, conversation string) string {
	if strings.TrimSpace(conversation) == "" {
		return ""
	}
	var mood, updatedAt string
	err := s.runtime.db.QueryRowContext(ctx, `
		SELECT bot_mood, bot_mood_updated_at FROM conversation_state
		WHERE conversation_digest = ?
	`, s.digest("conversation", conversation)).Scan(&mood, &updatedAt)
	if err != nil || strings.TrimSpace(mood) == "" {
		return ""
	}
	if !moodStillFresh(updatedAt, s.now()) {
		return ""
	}
	return mood
}

func (s *MemoryGroupStore) LastBotReplyAck(ctx context.Context, conversation string) (time.Time, bool, error) {
	if strings.TrimSpace(conversation) == "" {
		return time.Time{}, false, errors.New("conversation is required")
	}
	var raw sql.NullString
	err := s.runtime.db.QueryRowContext(ctx,
		"SELECT last_bot_reply_ack_at FROM conversation_state WHERE conversation_digest = ?",
		s.digest("conversation", conversation),
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || !raw.Valid {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	ackAt, err := parseStoreTime(raw.String)
	return ackAt, err == nil, err
}

func (s *MemoryGroupStore) ObserveRelationship(
	ctx context.Context,
	eventID, conversation, sender string,
	addressed bool,
	occurredAt time.Time,
	identities ...RelationshipIdentity,
) (RelationshipState, bool, error) {
	if strings.TrimSpace(eventID) == "" || strings.TrimSpace(conversation) == "" || strings.TrimSpace(sender) == "" {
		return RelationshipState{}, false, errors.New("relationship event, conversation and sender are required")
	}
	if occurredAt.IsZero() {
		occurredAt = s.now()
	}
	conversationDigest := s.digest("conversation", conversation)
	senderDigest := s.digest("sender", sender)
	relationshipID := "rel_" + hex.EncodeToString(s.digestBytes("relationship", conversationDigest, senderDigest))[:24]
	identity := RelationshipIdentity{}
	if len(identities) > 0 {
		identity = identities[0]
	}
	identity.PersonaID = strings.TrimSpace(identity.PersonaID)
	encryptedIdentity := make([][]byte, 3)
	var err error
	for index, value := range []string{identity.ConversationRef, identity.SenderRef, identity.SenderDisplayName} {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		encryptedIdentity[index], err = s.runtime.encrypt([]byte(value))
		if err != nil {
			return RelationshipState{}, false, err
		}
	}
	tx, err := s.runtime.db.BeginTx(ctx, nil)
	if err != nil {
		return RelationshipState{}, false, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO relationship_events (event_id, conversation_digest, sender_digest, occurred_at)
		VALUES (?, ?, ?, ?) ON CONFLICT(event_id) DO NOTHING
	`, eventID, conversationDigest, senderDigest, formatStoreTime(occurredAt.UTC()))
	if err != nil {
		return RelationshipState{}, false, err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return RelationshipState{}, false, err
	}
	if inserted == 1 {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO member_relationship_state (
				conversation_digest, sender_digest, relationship_id, persona_id,
				conversation_ref_cipher, sender_ref_cipher, sender_display_cipher,
				interaction_count, addressed_count, last_interaction_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)
			ON CONFLICT(conversation_digest, sender_digest) DO UPDATE SET
				relationship_id = CASE WHEN member_relationship_state.relationship_id = '' THEN excluded.relationship_id ELSE member_relationship_state.relationship_id END,
				persona_id = CASE WHEN excluded.persona_id <> '' THEN excluded.persona_id ELSE member_relationship_state.persona_id END,
				conversation_ref_cipher = COALESCE(excluded.conversation_ref_cipher, member_relationship_state.conversation_ref_cipher),
				sender_ref_cipher = COALESCE(excluded.sender_ref_cipher, member_relationship_state.sender_ref_cipher),
				sender_display_cipher = COALESCE(excluded.sender_display_cipher, member_relationship_state.sender_display_cipher),
				interaction_count = interaction_count + 1,
				addressed_count = addressed_count + excluded.addressed_count,
				last_interaction_at = CASE
					WHEN excluded.last_interaction_at > last_interaction_at THEN excluded.last_interaction_at
					ELSE last_interaction_at END,
				updated_at = excluded.updated_at
		`, conversationDigest, senderDigest, relationshipID, identity.PersonaID,
			nullableBytes(encryptedIdentity[0]), nullableBytes(encryptedIdentity[1]), nullableBytes(encryptedIdentity[2]), boolInt(addressed),
			formatStoreTime(occurredAt.UTC()), formatStoreTime(s.now().UTC()))
		if err != nil {
			return RelationshipState{}, false, err
		}
	}
	state, err := relationshipStateFromRow(tx.QueryRowContext(ctx, `
		SELECT interaction_count, addressed_count, reply_count, last_interaction_at, last_reply_at,
			manual_intimacy, intimacy_locked
		FROM member_relationship_state WHERE conversation_digest = ? AND sender_digest = ?
	`, conversationDigest, senderDigest), s.now())
	if err != nil {
		return RelationshipState{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return RelationshipState{}, false, err
	}
	return state, inserted == 1, nil
}

// ObserveRelationshipReply records a terminal assistant delivery once. This
// makes output feedback measurable without counting duplicate connector ACKs.
func (s *MemoryGroupStore) ObserveRelationshipReply(ctx context.Context, deliveryID, conversation, sender string, occurredAt time.Time) error {
	if strings.TrimSpace(deliveryID) == "" || strings.TrimSpace(conversation) == "" || strings.TrimSpace(sender) == "" {
		return errors.New("delivery, conversation and sender are required")
	}
	if occurredAt.IsZero() {
		occurredAt = s.now()
	}
	conversationDigest := s.digest("conversation", conversation)
	senderDigest := s.digest("sender", sender)
	tx, err := s.runtime.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO relationship_reply_events (delivery_id, conversation_digest, sender_digest, occurred_at)
		VALUES (?, ?, ?, ?) ON CONFLICT(delivery_id) DO NOTHING
	`, deliveryID, conversationDigest, senderDigest, formatStoreTime(occurredAt.UTC()))
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if inserted == 1 {
		if _, err = tx.ExecContext(ctx, `
			UPDATE member_relationship_state
			SET reply_count = reply_count + 1, last_reply_at = ?, updated_at = ?
			WHERE conversation_digest = ? AND sender_digest = ?
		`, formatStoreTime(occurredAt.UTC()), formatStoreTime(s.now().UTC()), conversationDigest, senderDigest); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *MemoryGroupStore) Relationship(
	ctx context.Context,
	conversation, sender string,
) (RelationshipState, bool, error) {
	if strings.TrimSpace(conversation) == "" || strings.TrimSpace(sender) == "" {
		return RelationshipState{}, false, errors.New("conversation and sender are required")
	}
	state, err := relationshipStateFromRow(s.runtime.db.QueryRowContext(ctx, `
		SELECT interaction_count, addressed_count, reply_count, last_interaction_at, last_reply_at,
			manual_intimacy, intimacy_locked
		FROM member_relationship_state WHERE conversation_digest = ? AND sender_digest = ?
	`, s.digest("conversation", conversation), s.digest("sender", sender)), s.now())
	if errors.Is(err, sql.ErrNoRows) {
		return RelationshipState{Stage: "新群友"}, false, nil
	}
	return state, err == nil, err
}

func (s *MemoryGroupStore) ListRelationships(ctx context.Context, personaID string, limit, offset int) ([]ManagedRelationship, int, error) {
	personaID = strings.TrimSpace(personaID)
	if personaID == "" {
		return nil, 0, errors.New("persona id is required")
	}
	limit = normalizeStoreLimit(limit)
	if offset < 0 {
		offset = 0
	}
	rdb := s.runtime.readOrPrimaryDB()
	var total int
	if err := rdb.QueryRowContext(ctx,
		"SELECT count(*) FROM member_relationship_state WHERE persona_id = ?", personaID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := rdb.QueryContext(ctx, `
		SELECT relationship_id, persona_id, conversation_ref_cipher, sender_ref_cipher, sender_display_cipher,
			interaction_count, addressed_count, reply_count, last_interaction_at, last_reply_at,
			manual_intimacy, intimacy_locked, conversation_digest, sender_digest
		FROM member_relationship_state
		WHERE persona_id = ?
		ORDER BY last_interaction_at DESC, relationship_id DESC
		LIMIT ? OFFSET ?
	`, personaID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]ManagedRelationship, 0, limit)
	type pulseInput struct {
		senderRef          string
		conversationDigest []byte
		senderDigest       []byte
	}
	pulseInputs := make([]pulseInput, 0, limit)
	for rows.Next() {
		var item ManagedRelationship
		var conversationCipher, senderCipher, displayCipher, conversationDigest, senderDigest []byte
		var lastInteraction, lastReply sql.NullString
		var manual sql.NullFloat64
		var locked int
		if err := rows.Scan(&item.ID, &item.PersonaID, &conversationCipher, &senderCipher, &displayCipher,
			&item.State.InteractionCount, &item.State.AddressedCount, &item.State.ReplyCount,
			&lastInteraction, &lastReply, &manual, &locked, &conversationDigest, &senderDigest); err != nil {
			return nil, 0, err
		}
		if conversationCipher != nil {
			value, err := s.runtime.decrypt(conversationCipher)
			if err != nil {
				return nil, 0, err
			}
			item.ConversationRef = string(value)
		}
		if displayCipher != nil {
			value, err := s.runtime.decrypt(displayCipher)
			if err != nil {
				return nil, 0, err
			}
			item.SenderDisplayName = string(value)
		}
		item.State.LastInteraction, err = parseStoreTime(lastInteraction.String)
		if err != nil {
			return nil, 0, err
		}
		if lastReply.Valid {
			item.State.LastReply, err = parseStoreTime(lastReply.String)
			if err != nil {
				return nil, 0, err
			}
		}
		item.State.AutoIntimacy = relationshipIntimacy(item.State.InteractionCount, item.State.AddressedCount, item.State.ReplyCount, item.State.LastInteraction, s.now())
		item.State.Intimacy = item.State.AutoIntimacy
		item.State.IntimacyLocked = locked == 1 && manual.Valid
		if item.State.IntimacyLocked {
			item.State.Intimacy = math.Max(0, math.Min(100, manual.Float64))
		}
		item.State.Stage = relationshipStage(item.State.Intimacy)
		input := pulseInput{conversationDigest: append([]byte(nil), conversationDigest...), senderDigest: append([]byte(nil), senderDigest...)}
		if senderCipher != nil {
			value, decryptErr := s.runtime.decrypt(senderCipher)
			if decryptErr != nil {
				return nil, 0, decryptErr
			}
			input.senderRef = string(value)
			item.SenderRef = relationshipPlatformSenderRef(item.ConversationRef, input.senderRef)
		}
		items = append(items, item)
		pulseInputs = append(pulseInputs, input)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	if err = rows.Close(); err != nil {
		return nil, 0, err
	}
	policy := s.runtime.memoryPolicy(ctx)
	eventsByConv := map[string][]RecalledGroupEvent{}
	eventsLoaded := map[string]bool{}
	for index := range items {
		input := pulseInputs[index]
		if input.senderRef == "" {
			continue
		}
		var prefetched []RecalledGroupEvent
		hasPrefetched := false
		if policy.RelationshipPulseEnabled && policy.OutputFeedbackEnabled && items[index].ConversationRef != "" {
			cacheKey := items[index].ConversationRef + "\x00" + items[index].PersonaID
			if !eventsLoaded[cacheKey] {
				eventsLoaded[cacheKey] = true
				if evs, evErr := s.RecentPersonaGroupEvents(ctx, items[index].ConversationRef, items[index].PersonaID, policy.RhythmWindowEvents); evErr == nil {
					eventsByConv[cacheKey] = evs
				}
			}
			prefetched = eventsByConv[cacheKey]
			hasPrefetched = true
		}
		items[index].State.Pulse = s.relationshipPulseWithEvents(
			ctx, items[index].PersonaID, input.senderRef,
			input.conversationDigest, input.senderDigest,
			items[index].State, policy, prefetched, hasPrefetched, items[index].ConversationRef,
		)
	}
	return items, total, nil
}

func (s *MemoryGroupStore) UpdateRelationship(ctx context.Context, id string, intimacy float64, locked bool) (ManagedRelationship, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" || intimacy < 0 || intimacy > 100 {
		return ManagedRelationship{}, false, errors.New("relationship id and intimacy between 0 and 100 are required")
	}
	var manual any
	if locked {
		manual = intimacy
	}
	result, err := s.runtime.db.ExecContext(ctx, `
		UPDATE member_relationship_state
		SET manual_intimacy = ?, intimacy_locked = ?, updated_at = ?
		WHERE relationship_id = ?
	`, manual, boolInt(locked), formatStoreTime(s.now().UTC()), id)
	if err != nil {
		return ManagedRelationship{}, false, err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return ManagedRelationship{}, changed == 1, err
	}
	item, found, err := s.relationshipByID(ctx, id)
	return item, found, err
}

func (s *MemoryGroupStore) DeleteRelationship(ctx context.Context, id string) (bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return false, errors.New("relationship id is required")
	}
	tx, err := s.runtime.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var conversationDigest, senderDigest []byte
	if err = tx.QueryRowContext(ctx, `SELECT conversation_digest, sender_digest FROM member_relationship_state WHERE relationship_id = ?`, id).Scan(&conversationDigest, &senderDigest); errors.Is(err, sql.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM relationship_events WHERE conversation_digest = ? AND sender_digest = ?`, conversationDigest, senderDigest); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM relationship_reply_events WHERE conversation_digest = ? AND sender_digest = ?`, conversationDigest, senderDigest); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM member_relationship_state WHERE relationship_id = ?`, id)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return changed == 1, nil
}

func (s *MemoryGroupStore) relationshipByID(ctx context.Context, id string) (ManagedRelationship, bool, error) {
	var item ManagedRelationship
	var conversationCipher, senderCipher, displayCipher, conversationDigest, senderDigest []byte
	var lastInteraction, lastReply sql.NullString
	var manual sql.NullFloat64
	var locked int
	err := s.runtime.db.QueryRowContext(ctx, `
		SELECT relationship_id, persona_id, conversation_ref_cipher, sender_ref_cipher, sender_display_cipher,
			interaction_count, addressed_count, reply_count, last_interaction_at, last_reply_at,
			manual_intimacy, intimacy_locked, conversation_digest, sender_digest
		FROM member_relationship_state WHERE relationship_id = ?
	`, id).Scan(&item.ID, &item.PersonaID, &conversationCipher, &senderCipher, &displayCipher,
		&item.State.InteractionCount, &item.State.AddressedCount, &item.State.ReplyCount,
		&lastInteraction, &lastReply, &manual, &locked, &conversationDigest, &senderDigest)
	if errors.Is(err, sql.ErrNoRows) {
		return ManagedRelationship{}, false, nil
	}
	if err != nil {
		return ManagedRelationship{}, false, err
	}
	if conversationCipher != nil {
		value, err := s.runtime.decrypt(conversationCipher)
		if err != nil {
			return ManagedRelationship{}, false, err
		}
		item.ConversationRef = string(value)
	}
	if displayCipher != nil {
		value, err := s.runtime.decrypt(displayCipher)
		if err != nil {
			return ManagedRelationship{}, false, err
		}
		item.SenderDisplayName = string(value)
	}
	item.State.LastInteraction, err = parseStoreTime(lastInteraction.String)
	if err != nil {
		return ManagedRelationship{}, false, err
	}
	if lastReply.Valid {
		item.State.LastReply, err = parseStoreTime(lastReply.String)
		if err != nil {
			return ManagedRelationship{}, false, err
		}
	}
	item.State.AutoIntimacy = relationshipIntimacy(item.State.InteractionCount, item.State.AddressedCount, item.State.ReplyCount, item.State.LastInteraction, s.now())
	item.State.Intimacy = item.State.AutoIntimacy
	item.State.IntimacyLocked = locked == 1 && manual.Valid
	if item.State.IntimacyLocked {
		item.State.Intimacy = math.Max(0, math.Min(100, manual.Float64))
	}
	item.State.Stage = relationshipStage(item.State.Intimacy)
	if senderCipher != nil {
		value, decryptErr := s.runtime.decrypt(senderCipher)
		if decryptErr != nil {
			return ManagedRelationship{}, false, decryptErr
		}
		item.SenderRef = relationshipPlatformSenderRef(item.ConversationRef, string(value))
		item.State.Pulse = s.relationshipPulse(ctx, item.PersonaID, string(value), conversationDigest, senderDigest, item.State, s.runtime.memoryPolicy(ctx), item.ConversationRef)
	}
	return item, true, nil
}

func relationshipStateFromRow(row rowScanner, now time.Time) (RelationshipState, error) {
	var state RelationshipState
	var lastInteraction string
	var lastReply sql.NullString
	var manual sql.NullFloat64
	var locked int
	if err := row.Scan(&state.InteractionCount, &state.AddressedCount, &state.ReplyCount, &lastInteraction, &lastReply, &manual, &locked); err != nil {
		return RelationshipState{}, err
	}
	var err error
	state.LastInteraction, err = parseStoreTime(lastInteraction)
	if err == nil && lastReply.Valid {
		state.LastReply, err = parseStoreTime(lastReply.String)
	}
	state.AutoIntimacy = relationshipIntimacy(state.InteractionCount, state.AddressedCount, state.ReplyCount, state.LastInteraction, now)
	state.Intimacy = state.AutoIntimacy
	state.IntimacyLocked = locked == 1 && manual.Valid
	if state.IntimacyLocked {
		state.Intimacy = math.Max(0, math.Min(100, manual.Float64))
	}
	state.Stage = relationshipStage(state.Intimacy)
	return state, err
}

func relationshipIntimacy(interactions, addressed, replies int, lastInteraction, now time.Time) float64 {
	// Seeing a member in the group is a familiarity signal, not evidence of a
	// close relationship. Cap unaddressed observations so a busy group cannot
	// promote a lurker to "亲近的人" without reciprocal turns.
	if interactions < 0 {
		interactions = 0
	}
	if addressed < 0 {
		addressed = 0
	}
	if replies < 0 {
		replies = 0
	}
	// Allow the current inbound turn, but require delivered replies before
	// further directed-message volume can strengthen the relationship.
	addressed = minInt(addressed, replies+1)
	observedForRelationship := interactions
	maximumObserved := addressed*4 + 3
	if observedForRelationship > maximumObserved {
		observedForRelationship = maximumObserved
	}
	score := math.Log1p(float64(observedForRelationship))*13 + math.Log1p(float64(addressed))*11
	if !lastInteraction.IsZero() && now.After(lastInteraction) {
		days := now.Sub(lastInteraction).Hours() / 24
		score *= 0.55 + 0.45*math.Exp(-days/180)
	}
	return math.Round(math.Max(0, math.Min(100, score))*10) / 10
}

func relationshipStage(intimacy float64) string {
	switch {
	case intimacy >= 85:
		return "亲近的人"
	case intimacy >= 65:
		return "老熟人"
	case intimacy >= 38:
		return "熟悉群友"
	case intimacy >= 12:
		return "普通群友"
	default:
		return "新群友"
	}
}

func (s *MemoryGroupStore) TrimScope(ctx context.Context, scope string, maximum int) error {
	if strings.TrimSpace(scope) == "" || maximum < 1 {
		return errors.New("memory scope and positive maximum are required")
	}
	_, err := s.runtime.db.ExecContext(ctx, `
		DELETE FROM agent_memories WHERE id IN (
			SELECT id FROM agent_memories WHERE scope_digest = ?
			ORDER BY importance DESC, confidence DESC, updated_at DESC
			LIMIT -1 OFFSET ?
		)
	`, s.digest("scope", scope), maximum)
	return err
}

func (s *MemoryGroupStore) PruneExpiredMemories(ctx context.Context) error {
	if _, err := s.runtime.db.ExecContext(ctx, `DELETE FROM memory_capture_queue WHERE queued<?`, s.now().Add(-30*24*time.Hour).UnixMilli()); err != nil {
		return err
	}
	_, err := s.runtime.db.ExecContext(ctx,
		"DELETE FROM agent_memories WHERE expires_at IS NOT NULL AND expires_at <= ?",
		formatStoreTime(s.now().UTC()),
	)
	return err
}

type memoryWithScope struct {
	memory      RecalledMemory
	scopeDigest []byte
}

func (s *MemoryGroupStore) memoryByLegacyID(ctx context.Context, source, legacyID string) (memoryWithScope, bool, error) {
	row := s.runtime.db.QueryRowContext(ctx, `
		SELECT id, scope_digest, content_cipher, source, kind, confidence, importance,
			access_count, last_accessed_at, expires_at, created_at, updated_at
		FROM agent_memories WHERE legacy_source = ? AND legacy_id = ?
	`, source, legacyID)
	var result memoryWithScope
	err := s.scanMemoryWithScope(row, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return memoryWithScope{}, false, nil
	}
	if err != nil {
		return memoryWithScope{}, false, err
	}
	return result, true, nil
}

func (s *MemoryGroupStore) memoryByDigest(ctx context.Context, scopeDigest, contentDigest []byte) (RecalledMemory, bool, error) {
	row := s.runtime.db.QueryRowContext(ctx, `
		SELECT id, content_cipher, source, kind, confidence, importance, access_count,
			last_accessed_at, expires_at, created_at, updated_at
		FROM agent_memories WHERE scope_digest = ? AND content_digest = ?
	`, scopeDigest, contentDigest)
	memory, err := s.scanMemory(row)
	if errors.Is(err, sql.ErrNoRows) {
		return RecalledMemory{}, false, nil
	}
	return memory, err == nil, err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func (s *MemoryGroupStore) scanMemory(row rowScanner) (RecalledMemory, error) {
	var memory RecalledMemory
	var ciphertext []byte
	var createdAt, updatedAt string
	var lastAccessedAt, expiresAt sql.NullString
	if err := row.Scan(
		&memory.ID, &ciphertext, &memory.Source, &memory.Kind, &memory.Confidence,
		&memory.Importance, &memory.AccessCount, &lastAccessedAt, &expiresAt,
		&createdAt, &updatedAt,
	); err != nil {
		return RecalledMemory{}, err
	}
	if err := s.fillMemory(&memory, ciphertext, createdAt, updatedAt, lastAccessedAt, expiresAt); err != nil {
		return RecalledMemory{}, err
	}
	return memory, nil
}

func (s *MemoryGroupStore) scanManagedMemory(row rowScanner) (RecalledMemory, error) {
	var memory RecalledMemory
	var ciphertext, referenceCipher []byte
	var createdAt, updatedAt string
	var lastAccessedAt, expiresAt, personaID, scopeKind sql.NullString
	if err := row.Scan(
		&memory.ID, &ciphertext, &memory.Source, &memory.Kind, &memory.Confidence,
		&memory.Importance, &memory.AccessCount, &lastAccessedAt, &expiresAt,
		&createdAt, &updatedAt, &personaID, &scopeKind, &referenceCipher,
	); err != nil {
		return RecalledMemory{}, err
	}
	if err := s.fillMemory(&memory, ciphertext, createdAt, updatedAt, lastAccessedAt, expiresAt); err != nil {
		return RecalledMemory{}, err
	}
	memory.PersonaID = personaID.String
	memory.ScopeKind = scopeKind.String
	if len(referenceCipher) > 0 {
		plaintext, err := s.runtime.decrypt(referenceCipher)
		if err != nil {
			return RecalledMemory{}, fmt.Errorf("decrypt memory scope %s: %w", memory.ID, err)
		}
		memory.ScopeReference = string(plaintext)
	}
	return memory, nil
}

func (s *MemoryGroupStore) scanMemoryWithScope(row rowScanner, result *memoryWithScope) error {
	var ciphertext []byte
	var createdAt, updatedAt string
	var lastAccessedAt, expiresAt sql.NullString
	if err := row.Scan(
		&result.memory.ID, &result.scopeDigest, &ciphertext, &result.memory.Source,
		&result.memory.Kind, &result.memory.Confidence, &result.memory.Importance,
		&result.memory.AccessCount, &lastAccessedAt, &expiresAt, &createdAt, &updatedAt,
	); err != nil {
		return err
	}
	return s.fillMemory(&result.memory, ciphertext, createdAt, updatedAt, lastAccessedAt, expiresAt)
}

func (s *MemoryGroupStore) fillMemory(
	memory *RecalledMemory,
	ciphertext []byte,
	createdAt, updatedAt string,
	lastAccessedAt, expiresAt sql.NullString,
) error {
	plaintext, err := s.runtime.decrypt(ciphertext)
	if err != nil {
		return fmt.Errorf("decrypt memory %s: %w", memory.ID, err)
	}
	memory.UntrustedContent = string(plaintext)
	memory.CreatedAt, err = parseStoreTime(createdAt)
	if err != nil {
		return err
	}
	memory.UpdatedAt, err = parseStoreTime(updatedAt)
	if err != nil {
		return err
	}
	if lastAccessedAt.Valid {
		parsed, parseErr := parseStoreTime(lastAccessedAt.String)
		if parseErr != nil {
			return parseErr
		}
		memory.LastAccessedAt = &parsed
	}
	if expiresAt.Valid {
		parsed, parseErr := parseStoreTime(expiresAt.String)
		if parseErr != nil {
			return parseErr
		}
		memory.ExpiresAt = &parsed
	}
	return nil
}

type groupEventWithConversation struct {
	event              RecalledGroupEvent
	conversationDigest []byte
}

func (s *MemoryGroupStore) groupEventByIdentity(ctx context.Context, id, legacySource, legacyID string) (groupEventWithConversation, bool, error) {
	query := `
		SELECT id, conversation_digest, sender_ref_cipher, sender_display_cipher, persona_id_cipher, role, text_cipher,
			message_id_cipher, thread_key_cipher, reply_to_message_id_cipher,
			reply_to_sender_ref_cipher, reply_to_sender_display_cipher, quoted_text_cipher, occurred_at
		FROM conversation_events WHERE id = ?
	`
	args := []any{id}
	if legacySource != "" {
		query = `
			SELECT id, conversation_digest, sender_ref_cipher, sender_display_cipher, persona_id_cipher, role, text_cipher,
				message_id_cipher, thread_key_cipher, reply_to_message_id_cipher,
				reply_to_sender_ref_cipher, reply_to_sender_display_cipher, quoted_text_cipher, occurred_at
			FROM conversation_events WHERE legacy_source = ? AND legacy_id = ?
		`
		args = []any{legacySource, legacyID}
	}
	var result groupEventWithConversation
	var ciphertext []byte
	optional := make([][]byte, 9)
	var occurredAt string
	err := s.runtime.db.QueryRowContext(ctx, query, args...).Scan(
		&result.event.ID, &result.conversationDigest, &optional[0], &optional[1], &optional[2],
		&result.event.Role, &ciphertext, &optional[3], &optional[4], &optional[5],
		&optional[6], &optional[7], &optional[8], &occurredAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return groupEventWithConversation{}, false, nil
	}
	if err != nil {
		return groupEventWithConversation{}, false, err
	}
	plaintext, err := s.runtime.decrypt(ciphertext)
	if err != nil {
		return groupEventWithConversation{}, false, err
	}
	result.event.UntrustedText = string(plaintext)
	values := make([]string, len(optional))
	for index := range optional {
		if len(optional[index]) == 0 {
			continue
		}
		decoded, decryptErr := s.runtime.decrypt(optional[index])
		if decryptErr != nil {
			return groupEventWithConversation{}, false, decryptErr
		}
		values[index] = string(decoded)
	}
	result.event.SenderRef, result.event.SenderDisplayName, result.event.PersonaID = values[0], values[1], values[2]
	result.event.MessageID, result.event.ThreadKey = values[3], values[4]
	result.event.ReplyToMessageID, result.event.ReplyToSenderRef = values[5], values[6]
	result.event.ReplyToSenderDisplayName, result.event.UntrustedQuotedText = values[7], values[8]
	result.event.OccurredAt, err = parseStoreTime(occurredAt)
	return result, err == nil, err
}

func (s *MemoryGroupStore) digest(label, value string) []byte {
	return s.digestBytes(label, []byte(value))
}

func (s *MemoryGroupStore) digestBytes(label string, parts ...[]byte) []byte {
	mac := hmac.New(sha256.New, s.identityKey)
	mac.Write([]byte(label))
	mac.Write([]byte{0})
	for _, part := range parts {
		mac.Write(part)
		mac.Write([]byte{0})
	}
	return mac.Sum(nil)
}

func secureRecordID(prefix string) (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(random), nil
}

func normalizeStoreLimit(limit int) int {
	if limit <= 0 {
		return 20
	}
	if limit > maxMemoryQueryLimit {
		return maxMemoryQueryLimit
	}
	return limit
}

func normalizeGroupEventLimit(limit int) int {
	if limit <= 0 {
		return 20
	}
	if limit > maxGroupEventQueryLimit {
		return maxGroupEventQueryLimit
	}
	return limit
}

func formatStoreTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func parseStoreTime(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse stored time: %w", err)
	}
	return parsed, nil
}

func formatOptionalStoreTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatStoreTime(value.UTC())
}
