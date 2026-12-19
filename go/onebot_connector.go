package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	oneBotTransport               = "aiocqhttp"
	oneBotBoundedMapLimit         = 4096
	oneBotMaxModerationConcurrent = 8
	oneBotMaxReadBytes            = 16 << 20
)

type oneBotSegment struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

type oneBotSender struct {
	UserID   json.Number `json:"user_id"`
	Nickname string      `json:"nickname"`
	Card     string      `json:"card"`
}

type oneBotEvent struct {
	PostType    string          `json:"post_type"`
	MessageType string          `json:"message_type"`
	NoticeType  string          `json:"notice_type"`
	SubType     string          `json:"sub_type"`
	MessageID   json.Number     `json:"message_id"`
	UserID      json.Number     `json:"user_id"`
	SenderID    json.Number     `json:"sender_id"`
	TargetID    json.Number     `json:"target_id"`
	GroupID     json.Number     `json:"group_id"`
	SelfID      json.Number     `json:"self_id"`
	Time        int64           `json:"time"`
	RawMessage  string          `json:"raw_message"`
	Message     json.RawMessage `json:"message"`
	Sender      oneBotSender    `json:"sender"`
}

var (
	oneBotCQTagPattern  = regexp.MustCompile(`\[CQ:([a-zA-Z0-9_-]+)(?:,([^\]]*))?\]`)
	oneBotSnowLumaProbe = regexp.MustCompile(`(?i)^#sl(?:\s+status)?$`)
)

type oneBotResponse struct {
	Status  string          `json:"status"`
	RetCode int             `json:"retcode"`
	Message string          `json:"message"`
	Wording string          `json:"wording"`
	Echo    json.RawMessage `json:"echo"`
}

type oneBotGuardrails struct {
	mu                 sync.Mutex
	rateLimitPerMinute int
	rateLimitPerHour   int
	quietStartMin      int
	quietEndMin        int
	hasQuietHours      bool
	dedupeWindow       time.Duration
	blockGroupMedia    bool
	sentTimestamps     []time.Time
	lastSentByTarget   map[string]oneBotSentRecord
	blockedCount       atomic.Int64
	nowFn              func() time.Time
}

type oneBotSentRecord struct {
	hash   string
	sentAt time.Time
}

func parseQuietHoursRange(raw string) (startMin, endMin int, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, 0, false
	}
	parts := strings.Split(trimmed, "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	parseClock := func(clock string) (int, bool) {
		fields := strings.Split(strings.TrimSpace(clock), ":")
		if len(fields) != 2 {
			return 0, false
		}
		hh, errH := strconv.Atoi(strings.TrimSpace(fields[0]))
		mm, errM := strconv.Atoi(strings.TrimSpace(fields[1]))
		if errH != nil || errM != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
			return 0, false
		}
		return hh*60 + mm, true
	}
	s, ok1 := parseClock(parts[0])
	e, ok2 := parseClock(parts[1])
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	return s, e, true
}

func newOneBotGuardrails(settings map[string]any) *oneBotGuardrails {
	blockMedia, _ := settings["block_group_media"].(bool)
	quietRaw, _ := settings["quiet_hours"].(string)
	startMin, endMin, hasQuiet := parseQuietHoursRange(quietRaw)
	dedupeSec := intSetting(settings, "dedupe_window_seconds", 0)
	if dedupeSec < 0 {
		dedupeSec = 0
	}
	perMin := intSetting(settings, "rate_limit_per_minute", 0)
	if perMin < 0 {
		perMin = 0
	}
	perHour := intSetting(settings, "rate_limit_per_hour", 0)
	if perHour < 0 {
		perHour = 0
	}
	return &oneBotGuardrails{
		rateLimitPerMinute: perMin,
		rateLimitPerHour:   perHour,
		quietStartMin:      startMin,
		quietEndMin:        endMin,
		hasQuietHours:      hasQuiet,
		dedupeWindow:       time.Duration(dedupeSec) * time.Second,
		blockGroupMedia:    blockMedia,
		lastSentByTarget:   map[string]oneBotSentRecord{},
		nowFn:              time.Now,
	}
}

func (g *oneBotGuardrails) isQuietNow(now time.Time) bool {
	if g == nil || !g.hasQuietHours {
		return false
	}
	curMin := now.Hour()*60 + now.Minute()
	if g.quietStartMin == g.quietEndMin {
		return true
	}
	if g.quietStartMin < g.quietEndMin {
		return curMin >= g.quietStartMin && curMin < g.quietEndMin
	}
	return curMin >= g.quietStartMin || curMin < g.quietEndMin
}

func (g *oneBotGuardrails) allowOutbound(targetKey, text string) (bool, string) {
	if g == nil {
		return true, ""
	}
	now := time.Now()
	if g.nowFn != nil {
		now = g.nowFn()
	}
	if g.isQuietNow(now) {
		g.blockedCount.Add(1)
		return false, "onebot_quiet_hours"
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	trimmedText := strings.TrimSpace(text)
	var textHash string
	if g.dedupeWindow > 0 && trimmedText != "" {
		sum := sha256.Sum256([]byte(trimmedText))
		textHash = hex.EncodeToString(sum[:8])
		if prev, ok := g.lastSentByTarget[targetKey]; ok && prev.hash == textHash && now.Sub(prev.sentAt) < g.dedupeWindow {
			g.blockedCount.Add(1)
			return false, "onebot_duplicate_suppressed"
		}
	}

	if g.rateLimitPerMinute > 0 || g.rateLimitPerHour > 0 {
		cutoffHour := now.Add(-time.Hour)
		cutoffMin := now.Add(-time.Minute)
		kept := g.sentTimestamps[:0]
		var countMin, countHour int
		for _, ts := range g.sentTimestamps {
			if ts.After(cutoffHour) {
				kept = append(kept, ts)
				countHour++
				if ts.After(cutoffMin) {
					countMin++
				}
			}
		}
		g.sentTimestamps = kept

		if g.rateLimitPerMinute > 0 && countMin >= g.rateLimitPerMinute {
			g.blockedCount.Add(1)
			return false, "onebot_rate_limit_minute"
		}
		if g.rateLimitPerHour > 0 && countHour >= g.rateLimitPerHour {
			g.blockedCount.Add(1)
			return false, "onebot_rate_limit_hour"
		}

		g.sentTimestamps = append(g.sentTimestamps, now)
	}
	if g.dedupeWindow > 0 && trimmedText != "" {
		if g.lastSentByTarget == nil {
			g.lastSentByTarget = map[string]oneBotSentRecord{}
		}
		if len(g.lastSentByTarget) >= oneBotBoundedMapLimit {
			oldestKey := ""
			var oldest time.Time
			for k, rec := range g.lastSentByTarget {
				if now.Sub(rec.sentAt) >= g.dedupeWindow {
					delete(g.lastSentByTarget, k)
					continue
				}
				if oldestKey == "" || rec.sentAt.Before(oldest) {
					oldestKey, oldest = k, rec.sentAt
				}
			}
			if len(g.lastSentByTarget) >= oneBotBoundedMapLimit && oldestKey != "" {
				delete(g.lastSentByTarget, oldestKey)
			}
		}
		g.lastSentByTarget[targetKey] = oneBotSentRecord{
			hash:   textHash,
			sentAt: now,
		}
	}
	return true, ""
}

type oneBotConnector struct {
	runtime              *AgentRuntime
	platform             mgmtPlatform
	connectionMode       string
	forwardURL           string
	host                 string
	port                 int
	token                string
	adminIDs             map[string]struct{}
	moderationOnlyGroups map[string]struct{}
	enablePokeReply      bool
	pokeMu               sync.Mutex
	lastPokeAt           map[string]time.Time
	guardrails           *oneBotGuardrails
	state                nativeConnectorState
	server               *http.Server
	listener             net.Listener
	upgrader             websocket.Upgrader
	dialer               *websocket.Dialer
	cancel               context.CancelFunc
	connMu               sync.RWMutex
	conn                 *websocket.Conn
	writeMu              sync.Mutex
	pendingMu            sync.Mutex
	pending              map[string]chan oneBotResponse
	modSem               chan struct{}
	sequence             atomic.Uint64
}

func parseOneBotIDSet(raw string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, field := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n' || r == '\r' || r == ' ' || r == '\t'
	}) {
		if id := strings.TrimSpace(field); id != "" {
			out[id] = struct{}{}
		}
	}
	return out
}

func oneBotIDParam(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return n
	}
	return trimmed
}

func newOneBotConnector(runtime *AgentRuntime, platform mgmtPlatform) (*oneBotConnector, error) {
	mode, _ := platform.Settings["connection_mode"].(string)
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "ws_reverse"
	}
	if mode != "ws_reverse" && mode != "ws_forward" {
		return nil, errors.New("OneBot connection_mode must be ws_reverse or ws_forward")
	}

	forwardURL, _ := platform.Settings["ws_forward_url"].(string)
	forwardURL = strings.TrimSpace(forwardURL)
	token := resolvePlatformCredential(platform, "ws_reverse_token")
	host, _ := platform.Settings["ws_reverse_host"].(string)
	host = strings.TrimSpace(host)
	if host == "" {
		if token == "" {
			host = "127.0.0.1"
		} else {
			host = "0.0.0.0"
		}
	}
	port := intSetting(platform.Settings, "ws_reverse_port", 6199)

	if mode == "ws_forward" {
		if forwardURL == "" {
			return nil, errors.New("OneBot ws_forward_url is required when connection_mode is ws_forward")
		}
		parsed, err := url.ParseRequestURI(forwardURL)
		if err != nil || (parsed.Scheme != "ws" && parsed.Scheme != "wss") || parsed.Host == "" {
			return nil, errors.New("OneBot ws_forward_url must be a valid ws:// or wss:// URL")
		}
	} else {
		if port < 1 || port > 65535 {
			return nil, errors.New("OneBot reverse WebSocket port is invalid")
		}
		if token == "" && !isLoopbackBindHost(host) {
			return nil, errors.New("ws_reverse_token is required when OneBot reverse WebSocket listens outside loopback")
		}
	}

	moderationOnlyRaw, _ := platform.Settings["moderation_only_groups"].(string)
	enablePoke := true
	if configured, ok := platform.Settings["enable_poke_reply"].(bool); ok {
		enablePoke = configured
	}

	return &oneBotConnector{
		runtime:              runtime,
		platform:             platform,
		connectionMode:       mode,
		forwardURL:           forwardURL,
		host:                 host,
		port:                 port,
		token:                token,
		adminIDs:             nativePlatformAdminIDs(platform),
		moderationOnlyGroups: parseOneBotIDSet(moderationOnlyRaw),
		enablePokeReply:      enablePoke,
		lastPokeAt:           map[string]time.Time{},
		guardrails:           newOneBotGuardrails(platform.Settings),
		state:                newNativeConnectorState(platform),
		upgrader:             websocket.Upgrader{CheckOrigin: checkOneBotOrigin},
		dialer:               &websocket.Dialer{HandshakeTimeout: 15 * time.Second},
		pending:              map[string]chan oneBotResponse{},
		modSem:               make(chan struct{}, oneBotMaxModerationConcurrent),
	}, nil
}

func (c *oneBotConnector) ID() string   { return c.platform.ID }
func (c *oneBotConnector) Type() string { return oneBotTransport }

func (c *oneBotConnector) Start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	c.cancel = cancel
	if c.connectionMode == "ws_forward" {
		c.state.setStatus("connecting")
		go c.runForwardLoop(ctx)
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", c.handleWebSocket)
	c.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	listener, err := net.Listen("tcp", net.JoinHostPort(c.host, strconv.Itoa(c.port)))
	if err != nil {
		cancel()
		c.state.setError(err)
		return err
	}
	c.listener = listener
	c.state.setStatus("listening")
	go func() {
		if serveErr := c.server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) && ctx.Err() == nil {
			c.state.setError(serveErr)
		}
	}()
	return nil
}

func (c *oneBotConnector) runForwardLoop(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		err := c.connectForwardOnce(ctx)
		if ctx.Err() != nil {
			c.state.setStatus("stopped")
			return
		}
		if err != nil {
			c.state.setError(err)
		}
		if time.Since(started) > 30*time.Second {
			backoff = time.Second
		}
		wait := oneBotJitteredBackoff(backoff)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			c.state.setStatus("stopped")
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

func oneBotJitteredBackoff(base time.Duration) time.Duration {
	if base <= 0 {
		return time.Second
	}
	// Apply +/-25% jitter so reconnect storms desynchronize.
	factor := 0.75 + rand.Float64()*0.5
	return time.Duration(float64(base) * factor)
}

func (c *oneBotConnector) connectForwardOnce(ctx context.Context) error {
	headers := http.Header{}
	if c.token != "" {
		headers.Set("Authorization", "Bearer "+c.token)
	}
	conn, _, err := c.dialer.DialContext(ctx, c.forwardURL, headers)
	if err != nil {
		return err
	}
	conn.SetReadLimit(oneBotMaxReadBytes)
	c.connMu.Lock()
	previous := c.conn
	c.conn = conn
	c.connMu.Unlock()
	if previous != nil {
		_ = previous.Close()
	}
	c.state.setStatus("connected")

	connCtx, cancelConn := context.WithCancel(ctx)
	defer cancelConn()
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				_ = conn.Close()
				return
			case <-ticker.C:
				c.writeMu.Lock()
				pingErr := conn.WriteControl(websocket.PingMessage, []byte("ping"), time.Now().Add(5*time.Second))
				c.writeMu.Unlock()
				if pingErr != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	defer func() {
		wasActive := false
		c.connMu.Lock()
		if c.conn == conn {
			c.conn = nil
			wasActive = true
			if ctx.Err() == nil {
				c.state.setStatus("reconnecting")
			}
		}
		c.connMu.Unlock()
		if wasActive {
			c.failAllPending("OneBot WebSocket disconnected")
		}
		_ = conn.Close()
	}()

	for {
		_, payload, readErr := conn.ReadMessage()
		if readErr != nil {
			return readErr
		}
		if err = c.handlePayload(connCtx, payload); err != nil {
			c.state.setError(err)
		}
	}
}

func (c *oneBotConnector) Close() error {
	if c.cancel != nil {
		c.cancel()
	}
	c.connMu.Lock()
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
	c.connMu.Unlock()
	c.failAllPending("OneBot connector closed")
	var err error
	if c.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = c.server.Shutdown(ctx)
		cancel()
	}
	c.state.setStatus("stopped")
	return err
}

func (c *oneBotConnector) Health() platformConnectorHealth {
	snap := c.state.snapshot()
	if snap.Details == nil {
		snap.Details = map[string]any{}
	}
	snap.Details["connectionMode"] = c.connectionMode
	snap.Details["moderationOnlyGroups"] = len(c.moderationOnlyGroups)
	snap.Details["enablePokeReply"] = c.enablePokeReply
	if c.guardrails != nil {
		snap.Details["guardrailBlocked"] = c.guardrails.blockedCount.Load()
	}
	return snap
}

func (c *oneBotConnector) isModerationOnlyGroup(groupID string) bool {
	if len(c.moderationOnlyGroups) == 0 {
		return false
	}
	if _, all := c.moderationOnlyGroups["*"]; all {
		return true
	}
	_, ok := c.moderationOnlyGroups[strings.TrimSpace(groupID)]
	return ok
}

func (c *oneBotConnector) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	if !c.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := c.upgrader.Upgrade(w, r, nil)
	if err != nil {
		c.state.setError(err)
		return
	}
	conn.SetReadLimit(oneBotMaxReadBytes)
	_ = conn.SetReadDeadline(time.Now().Add(70 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(70 * time.Second))
	})
	c.connMu.Lock()
	previous := c.conn
	c.conn = conn
	c.connMu.Unlock()
	if previous != nil {
		_ = previous.Close()
	}
	c.state.setStatus("connected")

	connCtx, cancelConn := context.WithCancel(r.Context())
	defer cancelConn()
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				c.writeMu.Lock()
				pingErr := conn.WriteControl(websocket.PingMessage, []byte("ping"), time.Now().Add(5*time.Second))
				c.writeMu.Unlock()
				if pingErr != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	defer func() {
		wasActive := false
		c.connMu.Lock()
		if c.conn == conn {
			c.conn = nil
			wasActive = true
			c.state.setStatus("listening")
		}
		c.connMu.Unlock()
		if wasActive {
			c.failAllPending("OneBot WebSocket disconnected")
		}
		_ = conn.Close()
	}()
	for {
		_, payload, readErr := conn.ReadMessage()
		if readErr != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(70 * time.Second))
		if err = c.handlePayload(connCtx, payload); err != nil {
			c.state.setError(err)
		}
	}
}

func checkOneBotOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed == nil || parsed.Host == "" {
		return false
	}
	return strings.EqualFold(parsed.Host, r.Host)
}

func (c *oneBotConnector) authorized(r *http.Request) bool {
	if c.token == "" {
		return isLoopbackRemoteAddr(r.RemoteAddr)
	}
	expected := sha256.Sum256([]byte(c.token))
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) >= len("Bearer") && strings.EqualFold(auth[:len("Bearer")], "Bearer") {
		auth = strings.TrimSpace(auth[len("Bearer"):])
	}
	if auth != "" {
		provided := sha256.Sum256([]byte(auth))
		if subtle.ConstantTimeCompare(provided[:], expected[:]) == 1 {
			return true
		}
	}
	if q := strings.TrimSpace(r.URL.Query().Get("access_token")); q != "" {
		provided := sha256.Sum256([]byte(q))
		if subtle.ConstantTimeCompare(provided[:], expected[:]) == 1 {
			return true
		}
	}
	return false
}

func (c *oneBotConnector) failAllPending(reason string) {
	c.pendingMu.Lock()
	pending := c.pending
	c.pending = map[string]chan oneBotResponse{}
	c.pendingMu.Unlock()
	if len(pending) == 0 {
		return
	}
	resp := oneBotResponse{Status: "failed", RetCode: -1, Message: reason}
	for _, waiter := range pending {
		select {
		case waiter <- resp:
		default:
		}
	}
}

func (c *oneBotConnector) handlePayload(ctx context.Context, payload []byte) error {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return err
	}
	if rawEcho := envelope["echo"]; len(rawEcho) > 0 && string(rawEcho) != "null" {
		var response oneBotResponse
		if err := json.Unmarshal(payload, &response); err != nil {
			return err
		}
		echo := strings.Trim(string(response.Echo), "\"")
		c.pendingMu.Lock()
		waiter := c.pending[echo]
		delete(c.pending, echo)
		c.pendingMu.Unlock()
		if waiter != nil {
			waiter <- response
		}
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var event oneBotEvent
	if err := decoder.Decode(&event); err != nil {
		return err
	}
	if event.PostType == "notice" {
		return c.handleNotice(ctx, event)
	}
	if event.PostType != "message" || event.UserID.String() == event.SelfID.String() {
		return nil
	}
	return c.handleMessage(ctx, event)
}

func (c *oneBotConnector) handleNotice(ctx context.Context, event oneBotEvent) error {
	if !c.enablePokeReply || event.NoticeType != "notify" || event.SubType != "poke" {
		return nil
	}
	selfID := strings.TrimSpace(event.SelfID.String())
	targetID := strings.TrimSpace(event.TargetID.String())
	actorID := strings.TrimSpace(firstNonEmpty(event.UserID.String(), event.SenderID.String()))
	if selfID == "" || targetID != selfID || actorID == "" || actorID == selfID {
		return nil
	}
	groupID := strings.TrimSpace(event.GroupID.String())
	isGroup := groupID != "" && groupID != "0"
	if isGroup && c.isModerationOnlyGroup(groupID) {
		return nil
	}
	cooldownKey := "private:" + actorID
	if isGroup {
		cooldownKey = "group:" + groupID + ":" + actorID
	}
	now := time.Now().UTC()
	c.pokeMu.Lock()
	if c.lastPokeAt == nil {
		c.lastPokeAt = map[string]time.Time{}
	}
	if prev, ok := c.lastPokeAt[cooldownKey]; ok && now.Sub(prev) < 15*time.Second {
		c.pokeMu.Unlock()
		return nil
	}
	if len(c.lastPokeAt) >= oneBotBoundedMapLimit {
		oldestKey := ""
		var oldest time.Time
		for k, ts := range c.lastPokeAt {
			if now.Sub(ts) >= 15*time.Second {
				delete(c.lastPokeAt, k)
				continue
			}
			if oldestKey == "" || ts.Before(oldest) {
				oldestKey, oldest = k, ts
			}
		}
		if len(c.lastPokeAt) >= oneBotBoundedMapLimit && oldestKey != "" {
			delete(c.lastPokeAt, oldestKey)
		}
	}
	c.lastPokeAt[cooldownKey] = now
	c.pokeMu.Unlock()

	routeTarget, kind, convID, convKind := actorID, "private", actorID, "private"
	if isGroup {
		routeTarget, kind, convID, convKind = groupID, "group", groupID, "group"
	}
	occurredAt := now
	if event.Time > 0 {
		occurredAt = time.Unix(event.Time, 0).UTC()
	}
	syntheticID := fmt.Sprintf("poke-%s-%d", actorID, occurredAt.UnixNano())
	if err := c.runtime.acceptNativePlatformInbound(ctx, nativePlatformInbound{
		ConnectorID: c.ID(), Transport: oneBotTransport, MessageID: syntheticID,
		RouteKind: kind, TargetID: routeTarget, ConversationID: convID, ConversationKind: convKind,
		SenderID: actorID, SenderName: firstNonEmpty(event.Sender.Card, event.Sender.Nickname, actorID),
		Text: "[戳了戳你]", OccurredAt: occurredAt,
		IsWake: true, IsAdmin: nativePlatformIsAdmin(c.adminIDs, actorID),
		IsMentionBot: true,
	}); err != nil {
		return err
	}
	c.state.markEvent()
	return nil
}

func (c *oneBotConnector) handleMessage(ctx context.Context, event oneBotEvent) error {
	messageID, senderID := event.MessageID.String(), event.UserID.String()
	if messageID == "" || senderID == "" {
		return errors.New("OneBot message identity is incomplete")
	}
	text, attachments, mentionBot, atOthers, atAll := normalizeOneBotMessage(event.Message, event.RawMessage, event.SelfID.String())
	isGroup := event.MessageType == "group" && event.GroupID.String() != ""
	targetID, kind, conversationID, conversationKind := senderID, "private", senderID, "private"
	if isGroup {
		targetID, kind, conversationID, conversationKind = event.GroupID.String(), "group", event.GroupID.String(), "group"
	}
	if text == "" && len(attachments) > 0 {
		text = nativeAttachmentOnlyPrompt(attachments)
	}
	command := nativePlatformIsCommand(text)
	occurredAt := time.Now().UTC()
	if event.Time > 0 {
		occurredAt = time.Unix(event.Time, 0).UTC()
	}
	name := firstNonEmpty(event.Sender.Card, event.Sender.Nickname, senderID)
	if isGroup {
		isAdmin := nativePlatformIsAdmin(c.adminIDs, senderID)
		decision, moderationErr := c.runtime.evaluateGroupModeration(ctx, c.ID(), conversationID, senderID, name, text, isAdmin)
		if moderationErr != nil {
			return moderationErr
		}
		if decision.Matched {
			c.runtime.recordGroupModerationAudit(decision, "group_moderation_detected", c.ID(), conversationID, messageID, "")
			if decision.Mode == "enforce" {
				baseCtx := ctx
				if baseCtx == nil {
					baseCtx = context.Background()
				}
				sem := c.modSem
				if sem != nil {
					select {
					case sem <- struct{}{}:
					default:
						c.runtime.recordGroupModerationAudit(decision, "group_moderation_retract_failed", c.ID(), conversationID, messageID, "onebot_moderation_busy")
						c.state.markEvent()
						return nil
					}
				}
				go func() {
					if sem != nil {
						defer func() { <-sem }()
					}
					retractContext, cancel := context.WithTimeout(baseCtx, 20*time.Second)
					defer cancel()
					if err := c.call(retractContext, "delete_msg", map[string]any{"message_id": oneBotIDParam(messageID)}); err != nil {
						c.runtime.recordGroupModerationAudit(decision, "group_moderation_retract_failed", c.ID(), conversationID, messageID, "onebot_delete_failed")
						return
					}
					c.runtime.recordGroupModerationAudit(decision, "group_moderation_retracted", c.ID(), conversationID, messageID, "")
				}()
				c.state.markEvent()
				return nil
			}
		}
		if c.isModerationOnlyGroup(conversationID) {
			c.state.markEvent()
			return nil
		}
	}
	if oneBotSnowLumaProbe.MatchString(strings.TrimSpace(text)) {
		c.state.markEvent()
		return nil
	}
	if err := c.runtime.acceptNativePlatformInbound(ctx, nativePlatformInbound{
		ConnectorID: c.ID(), Transport: oneBotTransport, MessageID: messageID,
		RouteKind: kind, TargetID: targetID, ConversationID: conversationID, ConversationKind: conversationKind,
		SenderID: senderID, SenderName: name, Text: text, Attachments: attachments, OccurredAt: occurredAt,
		IsWake: !isGroup || mentionBot || command, IsAdmin: nativePlatformIsAdmin(c.adminIDs, senderID),
		IsMentionBot: mentionBot, IsAtOthers: atOthers, IsCommand: command, IsAtAll: atAll,
	}); err != nil {
		return err
	}
	c.state.markEvent()
	return nil
}

func parseOneBotCQString(plain, selfID string) (string, []transportAttachment, bool, bool, bool) {
	if !strings.Contains(plain, "[CQ:") {
		return strings.TrimSpace(plain), nil, false, false, false
	}
	attachments := []transportAttachment{}
	mentionBot, atOthers, atAll := false, false, false
	cleaned := oneBotCQTagPattern.ReplaceAllStringFunc(plain, func(match string) string {
		sub := oneBotCQTagPattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return ""
		}
		cqType := strings.ToLower(strings.TrimSpace(sub[1]))
		params := map[string]string{}
		if len(sub) >= 3 && sub[2] != "" {
			for _, pair := range strings.Split(sub[2], ",") {
				k, v, ok := strings.Cut(pair, "=")
				if ok {
					v = strings.ReplaceAll(v, "&amp;", "&")
					v = strings.ReplaceAll(v, "&#91;", "[")
					v = strings.ReplaceAll(v, "&#93;", "]")
					v = strings.ReplaceAll(v, "&#44;", ",")
					params[strings.TrimSpace(k)] = strings.TrimSpace(v)
				}
			}
		}
		switch cqType {
		case "at":
			target := firstNonEmpty(params["qq"], params["id"])
			if target == "all" {
				atAll = true
				return ""
			}
			if target == selfID && selfID != "" {
				mentionBot = true
				return ""
			}
			if target != "" {
				atOthers = true
				return "@" + firstNonEmpty(params["name"], target) + " "
			}
		case "reply":
			if id := params["id"]; id != "" {
				return "[引用消息 " + id + "] "
			}
		case "mface":
			return firstNonEmpty(params["summary"], "[动画表情]")
		case "forward":
			return "[合并转发]"
		case "image", "record", "video", "file":
			if len(attachments) < 3 {
				kind := map[string]string{"record": "audio"}[cqType]
				if kind == "" {
					kind = cqType
				}
				source := firstNonEmpty(params["url"], params["file"])
				if source != "" && !strings.HasPrefix(source, "base64://") && isSafeInboundAttachmentURL(source) {
					attachments = append(attachments, transportAttachment{Kind: kind, SourceURL: source, Name: firstNonEmpty(params["name"], params["file_id"])})
				}
			}
		}
		return ""
	})
	return strings.TrimSpace(cleaned), attachments, mentionBot, atOthers, atAll
}

func normalizeOneBotMessage(raw json.RawMessage, fallback, selfID string) (string, []transportAttachment, bool, bool, bool) {
	var plain string
	if err := json.Unmarshal(raw, &plain); err == nil {
		return parseOneBotCQString(plain, selfID)
	}
	var segments []oneBotSegment
	if err := json.Unmarshal(raw, &segments); err != nil {
		return parseOneBotCQString(fallback, selfID)
	}
	var text strings.Builder
	attachments := []transportAttachment{}
	mentionBot, atOthers, atAll := false, false, false
	for _, segment := range segments {
		switch segment.Type {
		case "text", "markdown":
			text.WriteString(oneBotString(segment.Data, "text", "content", "markdown"))
		case "at":
			target := oneBotString(segment.Data, "qq", "id")
			if target == "all" {
				atAll = true
			} else if target == selfID && selfID != "" {
				mentionBot = true
			} else if target != "" {
				atOthers = true
				text.WriteString("@" + firstNonEmpty(oneBotString(segment.Data, "name"), target) + " ")
			}
		case "reply":
			if id := oneBotString(segment.Data, "id"); id != "" {
				text.WriteString("[引用消息 " + id + "] ")
			}
		case "mface":
			text.WriteString(firstNonEmpty(oneBotString(segment.Data, "summary"), "[动画表情]"))
		case "forward":
			text.WriteString("[合并转发]")
		case "image", "record", "video", "file":
			if len(attachments) < 3 {
				kind := map[string]string{"record": "audio"}[segment.Type]
				if kind == "" {
					kind = segment.Type
				}
				source := oneBotString(segment.Data, "url", "file")
				if source != "" && !strings.HasPrefix(source, "base64://") && isSafeInboundAttachmentURL(source) {
					attachments = append(attachments, transportAttachment{Kind: kind, SourceURL: source, Name: oneBotString(segment.Data, "name", "file_id")})
				}
			}
		}
	}
	return strings.TrimSpace(text.String()), attachments, mentionBot, atOthers, atAll
}

func oneBotString(data map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, found := data[key]; found && value != nil {
			return strings.TrimSpace(fmt.Sprint(value))
		}
	}
	return ""
}

func (c *oneBotConnector) Deliver(ctx context.Context, route platformReplyRoute, delivery leasedTransportDelivery) error {
	if route.Kind != "group" && route.Kind != "private" {
		return &platformDeliveryError{Retryable: false, Reason: "onebot_reply_kind_unsupported"}
	}
	baseSegments := []oneBotSegment{}
	recordSegments := []oneBotSegment{}
	text := sanitizeQQPlainText(delivery.Message.Text)
	if text != "" {
		baseSegments = append(baseSegments, oneBotSegment{Type: "text", Data: map[string]any{"text": text}})
	}
	stripMedia := route.Kind == "group" && c.guardrails != nil && c.guardrails.blockGroupMedia
	if !stripMedia {
		for _, attachment := range delivery.Message.Attachments {
			data, _, err := readOneBotMediaBytes(c.runtime, attachment)
			if err != nil {
				return &platformDeliveryError{Retryable: false, Reason: "onebot_attachment_invalid", Cause: err}
			}
			kind := strings.ToLower(attachment.Kind)
			segmentType := map[string]string{"audio": "record"}[kind]
			if segmentType == "" {
				segmentType = kind
			}
			if segmentType != "image" && segmentType != "record" && segmentType != "video" && segmentType != "file" {
				return &platformDeliveryError{Retryable: false, Reason: "onebot_attachment_kind_unsupported"}
			}
			segData := map[string]any{"name": attachment.Name}
			if segmentType == "image" && isStickerAttachment(attachment, attachment.Name) {
				if resized, changed := prepareOutboundStickerImage(attachment, attachment.Name, data); changed {
					data = resized
				}
				segData["subType"] = 1
				segData["summary"] = "[动画表情]"
			}
			segData["file"] = "base64://" + base64.StdEncoding.EncodeToString(data)
			seg := oneBotSegment{Type: segmentType, Data: segData}
			if segmentType == "record" {
				recordSegments = append(recordSegments, seg)
			} else {
				baseSegments = append(baseSegments, seg)
			}
		}
	}
	if len(baseSegments) == 0 && len(recordSegments) == 0 {
		return nil
	}
	targetKey := route.Kind + ":" + route.TargetID
	if allowed, _ := c.guardrails.allowOutbound(targetKey, text); !allowed {
		// Suppress silently rather than returning a retryable error that could amplify spam/ban risk.
		return nil
	}
	sendSegments := func(segs []oneBotSegment) error {
		action, params := "send_private_msg", map[string]any{"user_id": oneBotIDParam(route.TargetID), "message": segs}
		if route.Kind == "group" {
			action, params = "send_group_msg", map[string]any{"group_id": oneBotIDParam(route.TargetID), "message": segs}
		}
		if err := c.call(ctx, action, params); err != nil {
			return &platformDeliveryError{Retryable: true, Reason: "onebot_send_failed", Cause: err}
		}
		return nil
	}
	sendPart := func(partKey string, segs []oneBotSegment) error {
		if c.runtime != nil && delivery.ID != "" {
			sent, readErr := c.runtime.platformDeliveryPartSent(ctx, delivery.ID, partKey)
			if readErr != nil {
				return &platformDeliveryError{Retryable: true, Reason: "onebot_receipt_read_failed", Cause: readErr}
			}
			if sent {
				return nil
			}
		}
		if err := sendSegments(segs); err != nil {
			return err
		}
		if c.runtime != nil && delivery.ID != "" {
			if writeErr := c.runtime.markPlatformDeliveryPartSent(ctx, delivery.ID, partKey); writeErr != nil {
				return &platformDeliveryError{Retryable: true, Reason: "onebot_receipt_write_failed", Cause: writeErr}
			}
		}
		return nil
	}
	if len(baseSegments) > 0 {
		if err := sendPart("onebot-base", baseSegments); err != nil {
			return err
		}
	}
	// QQNT / OneBot requires each voice record segment to be delivered as its own standalone message.
	for idx, recSeg := range recordSegments {
		if err := sendPart(fmt.Sprintf("onebot-record-%d", idx), []oneBotSegment{recSeg}); err != nil {
			return err
		}
	}
	c.state.markDelivery()
	return nil
}

func (c *oneBotConnector) call(ctx context.Context, action string, params map[string]any) error {
	c.connMu.RLock()
	conn := c.conn
	c.connMu.RUnlock()
	if conn == nil {
		return errors.New("OneBot WebSocket is not connected")
	}
	echo := fmt.Sprintf("erdai-%d", c.sequence.Add(1))
	waiter := make(chan oneBotResponse, 1)
	c.pendingMu.Lock()
	c.pending[echo] = waiter
	c.pendingMu.Unlock()
	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, echo)
		c.pendingMu.Unlock()
	}()
	c.writeMu.Lock()
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	err := conn.WriteJSON(map[string]any{"action": action, "params": params, "echo": echo})
	c.writeMu.Unlock()
	if err != nil {
		return err
	}
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case response := <-waiter:
		st := strings.ToLower(strings.TrimSpace(response.Status))
		if response.RetCode != 0 || (st != "" && st != "ok" && st != "async") {
			return fmt.Errorf("OneBot action failed: retcode=%d %s", response.RetCode, firstNonEmpty(response.Wording, response.Message))
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("OneBot action timed out")
	}
}

func readOneBotMediaBytes(runtime *AgentRuntime, attachment agentAttachment) ([]byte, string, error) {
	if runtime != nil && strings.TrimSpace(runtime.mediaDir) != "" {
		trimmed := strings.TrimSpace(attachment.LocalPath)
		if strings.HasPrefix(trimmed, mediaMountRoot+"/") {
			cleanBase := filepath.Base(trimmed)
			if cleanBase != "" && cleanBase != "." && cleanBase != ".." {
				localCandidate := filepath.Join(runtime.mediaDir, cleanBase)
				if data, cleanPath, err := readConfinedNativeMedia(runtime.mediaDir, localCandidate, maxImageBytes); err == nil {
					return data, cleanPath, nil
				}
			}
		}
	}
	return readNativeMedia(attachment)
}

func intSetting(settings map[string]any, key string, fallback int) int {
	value, found := settings[key]
	if !found {
		return fallback
	}
	switch number := value.(type) {
	case float64:
		return int(number)
	case int:
		return number
	case json.Number:
		parsed, _ := number.Int64()
		return int(parsed)
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(number))
		if err == nil {
			return parsed
		}
	}
	return fallback
}
