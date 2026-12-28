package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type platformConnectorHealth struct {
	ID             string         `json:"id"`
	Type           string         `json:"type"`
	Status         string         `json:"status"`
	LastEventAt    *string        `json:"lastEventAt"`
	LastDeliveryAt *string        `json:"lastDeliveryAt"`
	LastError      string         `json:"lastError,omitempty"`
	Details        map[string]any `json:"details,omitempty"`
}

func clonePlatformConnectorHealth(h platformConnectorHealth) platformConnectorHealth {
	if h.LastEventAt != nil {
		v := *h.LastEventAt
		h.LastEventAt = &v
	}
	if h.LastDeliveryAt != nil {
		v := *h.LastDeliveryAt
		h.LastDeliveryAt = &v
	}
	if h.Details != nil {
		h.Details = maps.Clone(h.Details)
	}
	return h
}

type platformReplyRoute struct {
	ConnectorID string `json:"connectorId"`
	Transport   string `json:"transport"`
	Kind        string `json:"kind"`
	TargetID    string `json:"targetId"`
	TargetType  string `json:"targetType,omitempty"`
	AccessHash  int64  `json:"accessHash,omitempty"`
	GuildID     string `json:"guildId,omitempty"`
	ChannelID   string `json:"channelId,omitempty"`
	MessageID   string `json:"messageId"`
}

type platformConnector interface {
	ID() string
	Type() string
	Start(context.Context) error
	Close() error
	Deliver(context.Context, platformReplyRoute, leasedTransportDelivery) error
	Health() platformConnectorHealth
}

type platformDeliveryError struct {
	Retryable bool
	Reason    string
	Cause     error
}

func (e *platformDeliveryError) Error() string {
	if e.Cause != nil {
		return e.Reason + ": " + e.Cause.Error()
	}
	return e.Reason
}

var connectorErrorSecretPatterns = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`(?i)/bot[^/\s"']+/`), "/bot[redacted]/"},
	{regexp.MustCompile(`(?i)(access[_-]?token|token|secret|api[_-]?key)=([^&\s"']+)`), "$1=[redacted]"},
	{regexp.MustCompile(`(?i)(authorization[:=]\s*bearer\s+)[^\s,"']+`), "$1[redacted]"},
}

func redactConnectorError(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	for _, item := range connectorErrorSecretPatterns {
		message = item.pattern.ReplaceAllString(message, item.replacement)
	}
	if runes := []rune(message); len(runes) > 500 {
		message = string(runes[:500])
	}
	return message
}

type platformConnectorManager struct {
	runtime *AgentRuntime
	// mu guards connectors/configured/cancel: connectors start
	// asynchronously while HTTP handlers may already query health.
	mu         sync.Mutex
	connectors map[string]platformConnector
	configured []platformConnectorHealth
	poll       time.Duration
	cancel     context.CancelFunc
	wg         sync.WaitGroup
}

// connectorSnapshot copies the connector map under lock for safe reads
// while Start is still mutating it.
func (m *platformConnectorManager) connectorSnapshot() map[string]platformConnector {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]platformConnector, len(m.connectors))
	for id, conn := range m.connectors {
		out[id] = conn
	}
	return out
}

func newPlatformConnectorManager(runtime *AgentRuntime) (*platformConnectorManager, error) {
	platforms, err := runtime.configStore.mgmtPlatforms()
	if err != nil {
		return nil, err
	}
	manager := &platformConnectorManager{
		runtime: runtime, connectors: map[string]platformConnector{}, poll: 400 * time.Millisecond,
	}
	var channelPolicy struct {
		DeliveryPollSeconds float64 `json:"deliveryPollSeconds"`
	}
	if raw, rawErr := runtime.configStore.integrationRaw("channel_runtime"); rawErr == nil {
		_ = json.Unmarshal(raw, &channelPolicy)
	}
	if channelPolicy.DeliveryPollSeconds >= 0.2 && channelPolicy.DeliveryPollSeconds <= 30 {
		manager.poll = time.Duration(channelPolicy.DeliveryPollSeconds * float64(time.Second))
	}
	for _, platform := range platforms {
		if !platform.Enabled {
			continue
		}
		if !supportedActivePlatformType(platform.Type) {
			log.Printf("skipping retired platform connector %s (%s)", platform.ID, platform.Type)
			continue
		}
		status := platformConnectorHealth{ID: platform.ID, Type: platform.Type, Status: "error"}
		connector, connectorErr := newPlatformConnector(runtime, platform)
		if connectorErr != nil {
			status.Status = "error"
			status.LastError = redactConnectorError(connectorErr)
			manager.configured = append(manager.configured, status)
			continue
		}
		manager.connectors[connector.ID()] = connector
	}
	return manager, nil
}

func (m *platformConnectorManager) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	m.mu.Lock()
	m.cancel = cancel
	pending := make(map[string]platformConnector, len(m.connectors))
	for id, connector := range m.connectors {
		pending[id] = connector
	}
	m.mu.Unlock()
	// connector.Start may do synchronous network work (token refresh,
	// GetMe); never hold mu across it or health queries would stall.
	for id, connector := range pending {
		if err := connector.Start(ctx); err != nil {
			m.mu.Lock()
			m.configured = append(m.configured, platformConnectorHealth{
				ID: id, Type: connector.Type(), Status: "error", LastError: redactConnectorError(err),
			})
			delete(m.connectors, id)
			m.mu.Unlock()
		}
	}
	if len(m.connectorSnapshot()) == 0 {
		return
	}
	// Leasing serializes each conversation; independent conversations can send
	// concurrently without allowing an upload to stall every connector.
	for worker := 0; worker < 4; worker++ {
		m.wg.Add(1)
		go m.deliveryLoop(ctx)
	}
}

func (m *platformConnectorManager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	cancel := m.cancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	var closeErr error
	for _, connector := range m.connectorSnapshot() {
		closeErr = errors.Join(closeErr, connector.Close())
	}
	m.wg.Wait()
	return closeErr
}

func (m *platformConnectorManager) deliveryLoop(ctx context.Context) {
	defer m.wg.Done()
	ticker := time.NewTicker(m.poll)
	defer ticker.Stop()
	var wake <-chan struct{}
	if m.runtime != nil {
		wake = m.runtime.deliveryWake
	}
	for {
		m.deliverPending(ctx)
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-ticker.C:
		}
	}
}

func (m *platformConnectorManager) deliverPending(ctx context.Context) {
	for count := 0; count < 10 && ctx.Err() == nil; count++ {
		// Lease just before sending so queued attachments do not expire while
		// an earlier delivery is still uploading.
		deliveries, err := m.runtime.leaseTransportDeliveries(ctx, "erdai-go-platforms", 1, 300)
		if err != nil {
			log.Printf("platform delivery lease failed: %s", redactConnectorError(err))
			return
		}
		if len(deliveries) == 0 {
			return
		}
		delivery := deliveries[0]
		receipt := deliveryLeaseReceipt{LeaseOwner: delivery.LeaseOwner, Attempts: delivery.Attempts}
		sent, err := m.runtime.platformDeliveryWasSent(ctx, delivery.ID)
		if err != nil {
			log.Printf("platform delivery %s receipt read failed: %s", delivery.ID, redactConnectorError(err))
			m.failDelivery(ctx, delivery, true, "delivery_receipt_read_failed", receipt)
			return
		}
		if sent {
			m.ackDelivery(ctx, delivery, receipt)
			continue
		}
		route, routeErr := m.runtime.platformRoute(ctx, delivery.ReplyHandle)
		connector := m.connectorSnapshot()[route.ConnectorID]
		if routeErr == nil && connector == nil {
			routeErr = errors.New("connector is not running")
		}
		if routeErr != nil {
			m.failDelivery(ctx, delivery, false, "unknown_reply_handle", receipt)
			continue
		}
		if err = m.runtime.ensureDeliveryTaskCurrent(ctx, delivery.ID); err != nil {
			m.failDelivery(ctx, delivery, !errors.Is(err, errTaskSuperseded), "task_revision_unavailable", receipt)
			continue
		}
		sendStarted := time.Now()
		sendContext, cancelSend := context.WithTimeout(ctx, 270*time.Second)
		err = connector.Deliver(sendContext, route, delivery)
		cancelSend()
		_ = m.runtime.recordRunStage(delivery.RunID, "connector_send", sendStarted, map[string]any{
			"connectorId": route.ConnectorID, "deliveryId": delivery.ID, "error": err != nil,
		})
		if err != nil {
			retryable, reason := true, "platform_delivery_failed"
			var deliveryErr *platformDeliveryError
			if errors.As(err, &deliveryErr) {
				retryable = deliveryErr.Retryable
				if strings.TrimSpace(deliveryErr.Reason) != "" {
					reason = deliveryErr.Reason
				}
			}
			m.failDelivery(ctx, delivery, retryable, reason, receipt)
			continue
		}
		if err = m.runtime.markPlatformDeliverySent(ctx, delivery.ID); err != nil {
			log.Printf("platform delivery %s receipt write failed: %s", delivery.ID, redactConnectorError(err))
			m.failDelivery(ctx, delivery, true, "delivery_receipt_failed", receipt)
			continue
		}
		m.ackDelivery(ctx, delivery, receipt)
	}
}

func (m *platformConnectorManager) ackDelivery(ctx context.Context, delivery leasedTransportDelivery, receipt deliveryLeaseReceipt) {
	if err := m.runtime.ackTransportDelivery(ctx, delivery.ID, receipt); err != nil {
		log.Printf("platform delivery %s ACK failed: %s", delivery.ID, redactConnectorError(err))
	}
}

func (m *platformConnectorManager) failDelivery(ctx context.Context, delivery leasedTransportDelivery, retryable bool, reason string, receipt deliveryLeaseReceipt) {
	if _, err := m.runtime.failTransportDelivery(ctx, delivery.ID, retryable, reason, receipt); err != nil {
		log.Printf("platform delivery %s FAIL failed: %s", delivery.ID, redactConnectorError(err))
	}
}

func (m *platformConnectorManager) Health() []platformConnectorHealth {
	if m == nil {
		return []platformConnectorHealth{}
	}
	m.mu.Lock()
	values := append([]platformConnectorHealth{}, m.configured...)
	m.mu.Unlock()
	for _, connector := range m.connectorSnapshot() {
		values = append(values, connector.Health())
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	return values
}

// ActiveTelegramConnector returns the first running Telegram connector (or preferredID if set).
func (m *platformConnectorManager) ActiveTelegramConnector(preferredID string) (*telegramConnector, string) {
	if m == nil {
		return nil, ""
	}
	connectors := m.connectorSnapshot()
	preferredID = strings.TrimSpace(preferredID)
	if preferredID != "" {
		if conn, ok := connectors[preferredID]; ok {
			if tg, ok := conn.(*telegramConnector); ok {
				return tg, preferredID
			}
		}
	}
	ids := make([]string, 0, len(connectors))
	for id, conn := range connectors {
		if _, ok := conn.(*telegramConnector); ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if tg, ok := connectors[id].(*telegramConnector); ok {
			return tg, id
		}
	}
	return nil, ""
}

// TelegramStatus reports whether a live Telegram connector is active and ready.
func (m *platformConnectorManager) TelegramStatus(preferredID string) (bool, string) {
	tg, id := m.ActiveTelegramConnector(preferredID)
	if tg == nil {
		return false, ""
	}
	tg.mu.Lock()
	ready := tg.client != nil
	tg.mu.Unlock()
	return ready, id
}

func supportedActivePlatformType(value string) bool {
	switch strings.TrimSpace(value) {
	case "qq_official", "qq_official_webhook", "aiocqhttp", "webchat", "feishu", "telegram", "discord":
		return true
	default:
		return false
	}
}

func resolvePlatformCredential(platform mgmtPlatform, name string) string {
	reference, _ := platform.CredentialRefs[name].(string)
	reference = strings.TrimSpace(reference)
	if reference == "" || !validRuntimeCredentialReference(reference) {
		return ""
	}
	return strings.TrimSpace(os.Getenv(reference))
}

func (a *AgentRuntime) platformPseudonym(kind, value string) string {
	mac := hmac.New(sha256.New, a.identitySecret)
	_, _ = mac.Write([]byte(kind + ":" + value))
	return kind + "_" + hex.EncodeToString(mac.Sum(nil))[:32]
}

func (a *AgentRuntime) rememberPlatformRoute(ctx context.Context, eventID string, route platformReplyRoute) (string, error) {
	if eventID == "" || route.ConnectorID == "" || route.Transport == "" ||
		route.Kind == "" || route.TargetID == "" {
		return "", errors.New("platform route is incomplete")
	}
	handle := a.platformPseudonym("reply", eventID)
	encoded, err := json.Marshal(route)
	if err != nil {
		return "", err
	}
	ciphertext, err := a.encrypt(encoded)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = a.db.ExecContext(ctx, `
		INSERT INTO platform_reply_routes (
			reply_handle, event_id, route_cipher, next_sequence, created_at, updated_at
		) VALUES (?, ?, ?, 0, ?, ?)
		ON CONFLICT(event_id) DO NOTHING
	`, handle, eventID, ciphertext, now, now)
	if err != nil {
		return "", err
	}
	if err = a.db.QueryRowContext(ctx,
		"SELECT reply_handle FROM platform_reply_routes WHERE event_id = ?", eventID,
	).Scan(&handle); err != nil {
		return "", err
	}
	return handle, nil
}

func (a *AgentRuntime) forgetPlatformRoute(ctx context.Context, eventID string) {
	_, _ = a.db.ExecContext(ctx, `
		DELETE FROM platform_reply_routes WHERE event_id = ?
		AND NOT EXISTS (SELECT 1 FROM agent_runs WHERE event_id = ?)
	`, eventID, eventID)
}

func (a *AgentRuntime) platformRoute(ctx context.Context, handle string) (platformReplyRoute, error) {
	var ciphertext []byte
	if err := a.db.QueryRowContext(ctx,
		"SELECT route_cipher FROM platform_reply_routes WHERE reply_handle = ?", handle,
	).Scan(&ciphertext); err != nil {
		return platformReplyRoute{}, err
	}
	plaintext, err := a.decrypt(ciphertext)
	if err != nil {
		return platformReplyRoute{}, err
	}
	var route platformReplyRoute
	if err = json.Unmarshal(plaintext, &route); err != nil {
		return platformReplyRoute{}, err
	}
	return route, nil
}

func (a *AgentRuntime) nextPlatformMessageSequence(ctx context.Context, handle string) (uint32, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var current uint32
	if err = tx.QueryRowContext(ctx,
		"SELECT next_sequence FROM platform_reply_routes WHERE reply_handle = ?", handle,
	).Scan(&current); err != nil {
		return 0, err
	}
	current++
	if _, err = tx.ExecContext(ctx, `
		UPDATE platform_reply_routes SET next_sequence = ?, updated_at = ? WHERE reply_handle = ?
	`, current, time.Now().UTC().Format(time.RFC3339Nano), handle); err != nil {
		return 0, err
	}
	return current, tx.Commit()
}

func (a *AgentRuntime) platformDeliveryWasSent(ctx context.Context, deliveryID string) (bool, error) {
	var found int
	err := a.db.QueryRowContext(ctx,
		"SELECT 1 FROM platform_sent_deliveries WHERE delivery_id = ?", deliveryID,
	).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (a *AgentRuntime) markPlatformDeliverySent(ctx context.Context, deliveryID string) error {
	_, err := a.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO platform_sent_deliveries (delivery_id, sent_at) VALUES (?, ?)
	`, deliveryID, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (a *AgentRuntime) platformDeliveryPartSent(ctx context.Context, deliveryID, part string) (bool, error) {
	if deliveryID == "" {
		return false, nil
	}
	var found int
	err := a.db.QueryRowContext(ctx, `SELECT 1 FROM platform_sent_delivery_parts WHERE delivery_id = ? AND part_key = ?`, deliveryID, part).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (a *AgentRuntime) markPlatformDeliveryPartSent(ctx context.Context, deliveryID, part string) error {
	if deliveryID == "" {
		return nil
	}
	_, err := a.db.ExecContext(ctx, `INSERT OR IGNORE INTO platform_sent_delivery_parts
		(delivery_id, part_key, sent_at)
		SELECT id, ?, ? FROM agent_deliveries WHERE id = ?`,
		part, time.Now().UTC().Format(time.RFC3339Nano), deliveryID)
	return err
}

func platformConnectorStartupError(platform mgmtPlatform, field string) error {
	return fmt.Errorf("%s %s is not configured", platform.ID, field)
}

func newPlatformConnector(runtime *AgentRuntime, platform mgmtPlatform) (platformConnector, error) {
	switch platform.Type {
	case "qq_official":
		return newQQOfficialConnector(runtime, platform)
	case "qq_official_webhook":
		return newQQOfficialWebhookConnector(runtime, platform)
	case "aiocqhttp":
		return newOneBotConnector(runtime, platform)
	case "webchat":
		return newWebchatConnector(runtime, platform)
	case "feishu":
		return newFeishuConnector(runtime, platform)
	case "telegram":
		return newTelegramConnector(runtime, platform)
	case "discord":
		return newDiscordConnector(runtime, platform)
	default:
		return nil, fmt.Errorf("%s connector has been retired in this build", platform.Type)
	}
}
