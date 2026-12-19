package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	discordTransport           = "discord"
	defaultDiscordAPIBase      = "https://discord.com/api/v10"
	defaultDiscordGatewayURL   = "wss://gateway.discord.gg/?v=10&encoding=json"
	discordGatewayIntents      = (1 << 0) | (1 << 9) | (1 << 12) | (1 << 15)
	discordMaxMessageRunes     = 1900
	discordMaxReconnectBackoff = 30 * time.Second
	discordMaxReadBytes        = 4 << 20
)

var errDiscordFatalClose = errors.New("discord gateway closed with fatal error")

type discordGatewayPayload struct {
	Op   int             `json:"op"`
	Data json.RawMessage `json:"d,omitempty"`
	Seq  *int64          `json:"s,omitempty"`
	Type string          `json:"t,omitempty"`
}

type discordHelloData struct {
	HeartbeatInterval int `json:"heartbeat_interval"`
}

type discordUser struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	GlobalName string `json:"global_name"`
	Bot        bool   `json:"bot"`
}

type discordAttachment struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	URL         string `json:"url"`
	ProxyURL    string `json:"proxy_url"`
	Size        int64  `json:"size"`
}

type discordMessageReference struct {
	MessageID       string `json:"message_id,omitempty"`
	ChannelID       string `json:"channel_id,omitempty"`
	GuildID         string `json:"guild_id,omitempty"`
	FailIfNotExists *bool  `json:"fail_if_not_exists,omitempty"`
}

type discordMessageCreate struct {
	ID                string                `json:"id"`
	ChannelID         string                `json:"channel_id"`
	GuildID           string                `json:"guild_id"`
	Content           string                `json:"content"`
	Timestamp         string                `json:"timestamp"`
	Author            discordUser           `json:"author"`
	Mentions          []discordUser         `json:"mentions"`
	Attachments       []discordAttachment   `json:"attachments"`
	ReferencedMessage *discordMessageCreate `json:"referenced_message"`
}

type discordReadyEvent struct {
	User             discordUser `json:"user"`
	SessionID        string      `json:"session_id"`
	ResumeGatewayURL string      `json:"resume_gateway_url"`
}

type discordConnector struct {
	runtime         *AgentRuntime
	platform        mgmtPlatform
	botToken        string
	apiBase         string
	gatewayURL      string
	activityName    string
	enableGroupChat bool
	allowChannels   map[string]struct{}
	adminIDs        map[string]struct{}
	httpProxy       string
	httpClient      *http.Client
	wsDialer        *websocket.Dialer
	state           nativeConnectorState

	mu         sync.Mutex
	cancel     context.CancelFunc
	activeConn *websocket.Conn
	writeMu    sync.Mutex
	botUserID  string
	sessionID  string
	resumeURL  string
	lastSeq    atomic.Int64
	hasSeq     atomic.Bool
}

func parseChannelAllowList(raw string) map[string]struct{} {
	allowed := map[string]struct{}{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r' || r == ' ' || r == '\t'
	}) {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			allowed[trimmed] = struct{}{}
		}
	}
	return allowed
}

func newDiscordConnector(runtime *AgentRuntime, platform mgmtPlatform) (*discordConnector, error) {
	token := resolvePlatformCredential(platform, "bot_token")
	if token == "" {
		return nil, platformConnectorStartupError(platform, "bot_token")
	}
	enableGroup := true
	if rawGroup, exists := platform.Settings["enable_group_chat"]; exists {
		if b, ok := rawGroup.(bool); ok {
			enableGroup = b
		}
	}
	allowRaw, _ := platform.Settings["allow_channel_ids"].(string)
	activityName, _ := platform.Settings["discord_activity_name"].(string)
	activityName = strings.TrimSpace(activityName)

	apiBase, _ := platform.Settings["discord_api_base_url"].(string)
	apiBase = strings.TrimRight(strings.TrimSpace(apiBase), "/")
	if apiBase == "" {
		apiBase = defaultDiscordAPIBase
	} else if parsed, err := url.ParseRequestURI(apiBase); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("discord_api_base_url is invalid: %w", err)
	}

	gatewayURL, _ := platform.Settings["discord_gateway_url"].(string)
	gatewayURL = strings.TrimSpace(gatewayURL)
	if gatewayURL != "" {
		if parsed, err := url.ParseRequestURI(gatewayURL); err != nil || (parsed.Scheme != "ws" && parsed.Scheme != "wss") {
			return nil, fmt.Errorf("discord_gateway_url is invalid: %w", err)
		}
	}

	httpProxy, _ := platform.Settings["http_proxy"].(string)
	httpProxy = strings.TrimSpace(httpProxy)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	wsDialer := &websocket.Dialer{
		HandshakeTimeout: 20 * time.Second,
	}
	if httpProxy != "" {
		parsedProxy, err := url.ParseRequestURI(httpProxy)
		if err != nil {
			return nil, fmt.Errorf("discord http_proxy is invalid: %w", err)
		}
		transport.Proxy = http.ProxyURL(parsedProxy)
		wsDialer.Proxy = http.ProxyURL(parsedProxy)
	}

	return &discordConnector{
		runtime:         runtime,
		platform:        platform,
		botToken:        token,
		apiBase:         apiBase,
		gatewayURL:      gatewayURL,
		activityName:    activityName,
		enableGroupChat: enableGroup,
		allowChannels:   parseChannelAllowList(allowRaw),
		adminIDs:        nativePlatformAdminIDs(platform),
		httpProxy:       httpProxy,
		httpClient:      &http.Client{Transport: transport, Timeout: 30 * time.Second},
		wsDialer:        wsDialer,
		state:           newNativeConnectorState(platform),
	}, nil
}

func (c *discordConnector) ID() string                      { return c.platform.ID }
func (c *discordConnector) Type() string                    { return discordTransport }
func (c *discordConnector) Health() platformConnectorHealth { return c.state.snapshot() }

func (c *discordConnector) Start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()
	c.state.setStatus("connecting")
	go c.runGatewayLoop(ctx)
	return nil
}

func (c *discordConnector) Close() error {
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	conn := c.activeConn
	c.activeConn = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
	if c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
	c.state.setStatus("stopped")
	return nil
}

func (c *discordConnector) resolveGatewayEndpoint(ctx context.Context) (string, bool) {
	c.mu.Lock()
	resumeURL := c.resumeURL
	hasResume := c.sessionID != "" && resumeURL != ""
	c.mu.Unlock()
	if hasResume {
		return ensureDiscordGatewayQuery(resumeURL), true
	}
	if c.gatewayURL != "" {
		return ensureDiscordGatewayQuery(c.gatewayURL), false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, c.apiBase+"/gateway/bot", nil)
	if err == nil {
		req.Header.Set("Authorization", "Bot "+c.botToken)
		if resp, doErr := c.httpClient.Do(req); doErr == nil {
			defer func() {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
				_ = resp.Body.Close()
			}()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				var out struct {
					URL string `json:"url"`
				}
				if json.NewDecoder(io.LimitReader(resp.Body, 16*1024)).Decode(&out) == nil && strings.TrimSpace(out.URL) != "" {
					return ensureDiscordGatewayQuery(strings.TrimSpace(out.URL)), false
				}
			}
		}
	}
	return defaultDiscordGatewayURL, false
}

func ensureDiscordGatewayQuery(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	q := parsed.Query()
	if q.Get("v") == "" {
		q.Set("v", "10")
	}
	if q.Get("encoding") == "" {
		q.Set("encoding", "json")
	}
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

func (c *discordConnector) runGatewayLoop(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		err := c.connectOnce(ctx)
		if ctx.Err() != nil {
			c.state.setStatus("stopped")
			return
		}
		if err != nil {
			c.state.setError(err)
			if errors.Is(err, errDiscordFatalClose) {
				return
			}
		}
		if time.Since(started) > 30*time.Second {
			backoff = time.Second
		}
		jittered := time.Duration(float64(backoff) * (0.75 + rand.Float64()*0.5))
		timer := time.NewTimer(jittered)
		select {
		case <-ctx.Done():
			timer.Stop()
			c.state.setStatus("stopped")
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > discordMaxReconnectBackoff {
			backoff = discordMaxReconnectBackoff
		}
	}
}

func (c *discordConnector) connectOnce(ctx context.Context) error {
	wsURL, isResume := c.resolveGatewayEndpoint(ctx)
	conn, _, err := c.wsDialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		if isResume {
			c.clearSession()
		}
		return fmt.Errorf("discord gateway dial: %w", err)
	}
	conn.SetReadLimit(discordMaxReadBytes)
	c.mu.Lock()
	c.activeConn = conn
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.activeConn == conn {
			c.activeConn = nil
		}
		c.mu.Unlock()
		_ = conn.Close()
	}()

	connCtx, cancelConn := context.WithCancel(ctx)
	defer cancelConn()
	go func() {
		<-connCtx.Done()
		_ = conn.Close()
	}()

	var hbStopOnce sync.Once
	hbDone := make(chan struct{})
	stopHeartbeat := func() {
		hbStopOnce.Do(func() { close(hbDone) })
	}
	defer stopHeartbeat()

	var hbAcked atomic.Bool
	hbAcked.Store(true)

	for {
		_, raw, readErr := conn.ReadMessage()
		if readErr != nil {
			if websocket.IsCloseError(readErr, 4004, 4013, 4014) {
				c.clearSession()
				return fmt.Errorf("%w: %v", errDiscordFatalClose, readErr)
			}
			if websocket.IsCloseError(readErr, 4007, 4009, 4010, 4011, 4012) {
				c.clearSession()
			}
			return readErr
		}
		var pkt discordGatewayPayload
		if err := json.Unmarshal(raw, &pkt); err != nil {
			continue
		}
		if pkt.Seq != nil {
			c.lastSeq.Store(*pkt.Seq)
			c.hasSeq.Store(true)
		}
		switch pkt.Op {
		case 10: // Hello
			var hello discordHelloData
			_ = json.Unmarshal(pkt.Data, &hello)
			interval := time.Duration(hello.HeartbeatInterval) * time.Millisecond
			if interval < 500*time.Millisecond {
				interval = 41250 * time.Millisecond
			}
			hbAcked.Store(true)
			go c.heartbeatLoop(connCtx, conn, interval, &hbAcked, hbDone)
			if err := c.sendIdentifyOrResume(conn); err != nil {
				return err
			}
		case 11: // Heartbeat ACK
			hbAcked.Store(true)
		case 1: // Heartbeat request
			_ = c.sendHeartbeat(conn)
		case 7: // Reconnect
			return errors.New("discord gateway requested reconnect")
		case 9: // Invalid Session
			var resumable bool
			_ = json.Unmarshal(pkt.Data, &resumable)
			if !resumable {
				c.clearSession()
			}
			return errors.New("discord invalid session")
		case 0: // Dispatch
			c.handleDispatch(connCtx, pkt.Type, pkt.Data)
		}
	}
}

func (c *discordConnector) clearSession() {
	c.mu.Lock()
	c.sessionID = ""
	c.resumeURL = ""
	c.mu.Unlock()
	c.hasSeq.Store(false)
	c.lastSeq.Store(0)
}

func (c *discordConnector) writeJSON(conn *websocket.Conn, payload any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return conn.WriteJSON(payload)
}

func (c *discordConnector) sendHeartbeat(conn *websocket.Conn) error {
	var d any
	if c.hasSeq.Load() {
		d = c.lastSeq.Load()
	}
	return c.writeJSON(conn, map[string]any{
		"op": 1,
		"d":  d,
	})
}

func (c *discordConnector) heartbeatLoop(ctx context.Context, conn *websocket.Conn, interval time.Duration, hbAcked *atomic.Bool, stop <-chan struct{}) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stop:
			return
		case <-ticker.C:
			if hbAcked != nil && !hbAcked.Swap(false) {
				// Missed previous Op 11 Heartbeat ACK -> zombie connection; force reconnect.
				_ = conn.Close()
				return
			}
			if err := c.sendHeartbeat(conn); err != nil {
				_ = conn.Close()
				return
			}
		}
	}
}

func (c *discordConnector) sendIdentifyOrResume(conn *websocket.Conn) error {
	c.mu.Lock()
	sessionID := c.sessionID
	resumeURL := c.resumeURL
	c.mu.Unlock()
	if sessionID != "" && resumeURL != "" && c.hasSeq.Load() {
		return c.writeJSON(conn, map[string]any{
			"op": 6,
			"d": map[string]any{
				"token":      c.botToken,
				"session_id": sessionID,
				"seq":        c.lastSeq.Load(),
			},
		})
	}
	activity := c.activityName
	if activity == "" {
		activity = "陪你聊天中"
	}
	return c.writeJSON(conn, map[string]any{
		"op": 2,
		"d": map[string]any{
			"token":   c.botToken,
			"intents": discordGatewayIntents,
			"properties": map[string]string{
				"os":      "linux",
				"browser": "erdai-agent",
				"device":  "erdai-agent",
			},
			"presence": map[string]any{
				"status": "online",
				"afk":    false,
				"activities": []map[string]any{
					{
						"name": activity,
						"type": 0,
					},
				},
			},
		},
	})
}

func (c *discordConnector) handleDispatch(ctx context.Context, eventType string, data json.RawMessage) {
	switch eventType {
	case "READY":
		var ready discordReadyEvent
		if json.Unmarshal(data, &ready) == nil {
			c.mu.Lock()
			c.botUserID = strings.TrimSpace(ready.User.ID)
			c.sessionID = strings.TrimSpace(ready.SessionID)
			c.resumeURL = strings.TrimSpace(ready.ResumeGatewayURL)
			c.mu.Unlock()
			c.state.setStatus("connected")
		}
	case "RESUMED":
		c.state.setStatus("connected")
	case "MESSAGE_CREATE":
		var msg discordMessageCreate
		if json.Unmarshal(data, &msg) == nil {
			c.handleMessageCreate(ctx, msg)
		}
	}
}

type discordNormalizedInbound struct {
	MessageID        string
	ChannelID        string
	GuildID          string
	RouteKind        string
	ConversationKind string
	SenderID         string
	SenderName       string
	Text             string
	Attachments      []transportAttachment
	IsMentionBot     bool
	IsWake           bool
	IsCommand        bool
	OccurredAt       time.Time
}

func discordAttachmentKind(att discordAttachment) string {
	ctype := strings.ToLower(strings.TrimSpace(att.ContentType))
	switch {
	case strings.HasPrefix(ctype, "image/"):
		return "image"
	case strings.HasPrefix(ctype, "audio/"):
		return "audio"
	case strings.HasPrefix(ctype, "video/"):
		return "video"
	}
	ext := strings.ToLower(filepath.Ext(att.Filename))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return "image"
	case ".mp3", ".wav", ".ogg", ".m4a", ".flac", ".webm":
		return "audio"
	case ".mp4", ".mov", ".mkv":
		return "video"
	default:
		return "file"
	}
}

func normalizeDiscordMessage(msg discordMessageCreate, botUserID string, enableGroup bool, allowChannels map[string]struct{}) (discordNormalizedInbound, bool) {
	if msg.ID == "" || msg.ChannelID == "" || msg.Author.ID == "" {
		return discordNormalizedInbound{}, false
	}
	if msg.Author.Bot || (botUserID != "" && msg.Author.ID == botUserID) {
		return discordNormalizedInbound{}, false
	}
	isGroup := strings.TrimSpace(msg.GuildID) != ""
	if isGroup && !enableGroup {
		return discordNormalizedInbound{}, false
	}
	if len(allowChannels) > 0 {
		if _, ok := allowChannels[strings.TrimSpace(msg.ChannelID)]; !ok {
			return discordNormalizedInbound{}, false
		}
	}

	text := strings.TrimSpace(msg.Content)
	mentionBot := false
	if botUserID != "" {
		for _, m := range msg.Mentions {
			if m.ID == botUserID {
				mentionBot = true
				break
			}
		}
		for _, tag := range []string{"<@" + botUserID + ">", "<@!" + botUserID + ">"} {
			if strings.Contains(text, tag) {
				mentionBot = true
				text = strings.TrimSpace(strings.ReplaceAll(text, tag, ""))
			}
		}
	}
	if !mentionBot && msg.ReferencedMessage != nil && botUserID != "" && msg.ReferencedMessage.Author.ID == botUserID {
		mentionBot = true
	}

	attachments := make([]transportAttachment, 0, 3)
	for _, att := range msg.Attachments {
		src := strings.TrimSpace(firstNonEmpty(att.URL, att.ProxyURL))
		if src == "" || !isSafeInboundAttachmentURL(src) {
			continue
		}
		attachments = append(attachments, transportAttachment{
			Kind:      discordAttachmentKind(att),
			SourceURL: src,
			Name:      strings.TrimSpace(att.Filename),
			MimeType:  strings.TrimSpace(att.ContentType),
		})
		if len(attachments) == 3 {
			break
		}
	}

	if text == "" && len(attachments) > 0 {
		text = nativeAttachmentOnlyPrompt(attachments)
	}
	if text == "" {
		return discordNormalizedInbound{}, false
	}

	command := nativePlatformIsCommand(text)
	senderName := firstNonEmpty(msg.Author.GlobalName, msg.Author.Username, msg.Author.ID)
	routeKind := "private"
	if isGroup {
		routeKind = "group"
	}
	occurredAt := time.Now().UTC()
	if parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(msg.Timestamp)); err == nil {
		occurredAt = parsed.UTC()
	}

	return discordNormalizedInbound{
		MessageID:        msg.ID,
		ChannelID:        msg.ChannelID,
		GuildID:          msg.GuildID,
		RouteKind:        routeKind,
		ConversationKind: routeKind,
		SenderID:         msg.Author.ID,
		SenderName:       senderName,
		Text:             text,
		Attachments:      attachments,
		IsMentionBot:     mentionBot,
		IsWake:           !isGroup || mentionBot || command,
		IsCommand:        command,
		OccurredAt:       occurredAt,
	}, true
}

func (c *discordConnector) handleMessageCreate(ctx context.Context, msg discordMessageCreate) {
	c.mu.Lock()
	botUserID := c.botUserID
	c.mu.Unlock()

	normalized, ok := normalizeDiscordMessage(msg, botUserID, c.enableGroupChat, c.allowChannels)
	if !ok {
		return
	}
	err := c.runtime.acceptNativePlatformInbound(ctx, nativePlatformInbound{
		ConnectorID:      c.ID(),
		Transport:        discordTransport,
		MessageID:        normalized.MessageID,
		RouteKind:        normalized.RouteKind,
		TargetID:         normalized.ChannelID,
		ConversationID:   normalized.ChannelID,
		ConversationKind: normalized.ConversationKind,
		GuildID:          normalized.GuildID,
		ChannelID:        normalized.ChannelID,
		SenderID:         normalized.SenderID,
		SenderName:       normalized.SenderName,
		Text:             normalized.Text,
		Attachments:      normalized.Attachments,
		OccurredAt:       normalized.OccurredAt,
		IsWake:           normalized.IsWake,
		IsAdmin:          nativePlatformIsAdmin(c.adminIDs, normalized.SenderID),
		IsMentionBot:     normalized.IsMentionBot,
		IsCommand:        normalized.IsCommand,
	})
	if err != nil {
		c.state.setError(err)
		return
	}
	c.state.markEvent()
}

func (c *discordConnector) postChannelJSON(ctx context.Context, channelID string, body map[string]any) *platformDeliveryError {
	encoded, err := json.Marshal(body)
	if err != nil {
		return &platformDeliveryError{Retryable: false, Reason: "discord_payload_encode_failed", Cause: err}
	}
	endpoint := c.apiBase + "/channels/" + url.PathEscape(channelID) + "/messages"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return &platformDeliveryError{Retryable: false, Reason: "discord_request_invalid", Cause: err}
	}
	req.Header.Set("Authorization", "Bot "+c.botToken)
	req.Header.Set("Content-Type", "application/json")
	return c.executeDiscordRequest(req)
}

func (c *discordConnector) postChannelFile(ctx context.Context, channelID, replyMessageID string, filename string, data []byte) *platformDeliveryError {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	payload := map[string]any{}
	if replyMessageID != "" {
		failIfNotExists := false
		payload["message_reference"] = discordMessageReference{
			MessageID:       replyMessageID,
			FailIfNotExists: &failIfNotExists,
		}
	}
	payloadBytes, _ := json.Marshal(payload)
	_ = mw.WriteField("payload_json", string(payloadBytes))
	if filename == "" {
		filename = "attachment.bin"
	}
	fw, err := mw.CreateFormFile("files[0]", filepath.Base(filename))
	if err != nil {
		return &platformDeliveryError{Retryable: false, Reason: "discord_multipart_failed", Cause: err}
	}
	if _, err = fw.Write(data); err != nil {
		return &platformDeliveryError{Retryable: false, Reason: "discord_multipart_write_failed", Cause: err}
	}
	_ = mw.Close()

	endpoint := c.apiBase + "/channels/" + url.PathEscape(channelID) + "/messages"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &buf)
	if err != nil {
		return &platformDeliveryError{Retryable: false, Reason: "discord_request_invalid", Cause: err}
	}
	req.Header.Set("Authorization", "Bot "+c.botToken)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return c.executeDiscordRequest(req)
}

func (c *discordConnector) executeDiscordRequest(req *http.Request) *platformDeliveryError {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.state.setError(err)
		return &platformDeliveryError{Retryable: true, Reason: "discord_http_error", Cause: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil
	}
	detail, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
	retryable := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
	retryAfter := strings.TrimSpace(resp.Header.Get("Retry-After"))
	errMsg := fmt.Errorf("discord HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	if resp.StatusCode == http.StatusTooManyRequests && retryAfter != "" {
		errMsg = fmt.Errorf("discord HTTP 429 (retry-after=%s): %s", retryAfter, strings.TrimSpace(string(detail)))
	}
	c.state.setError(errMsg)
	return &platformDeliveryError{
		Retryable: retryable,
		Reason:    "discord_api_http_" + strconv.Itoa(resp.StatusCode),
		Cause:     errMsg,
	}
}

func (c *discordConnector) Deliver(ctx context.Context, route platformReplyRoute, delivery leasedTransportDelivery) error {
	channelID := strings.TrimSpace(route.TargetID)
	if channelID == "" {
		return &platformDeliveryError{Retryable: false, Reason: "discord_channel_id_invalid"}
	}
	replyMsgID := strings.TrimSpace(route.MessageID)

	if text := strings.TrimSpace(delivery.Message.Text); text != "" {
		chunks := splitLongPlatformText(text, discordMaxMessageRunes)
		for idx, chunk := range chunks {
			partKey := fmt.Sprintf("discord-text-%d", idx)
			sent, readErr := c.runtime.platformDeliveryPartSent(ctx, delivery.ID, partKey)
			if readErr != nil {
				return &platformDeliveryError{Retryable: true, Reason: "discord_receipt_read_failed", Cause: readErr}
			}
			if sent {
				continue
			}
			body := map[string]any{"content": chunk}
			if idx == 0 && route.Kind == "group" && replyMsgID != "" {
				failIfNotExists := false
				body["message_reference"] = discordMessageReference{
					MessageID:       replyMsgID,
					FailIfNotExists: &failIfNotExists,
				}
			}
			if sendErr := c.postChannelJSON(ctx, channelID, body); sendErr != nil {
				return sendErr
			}
			if writeErr := c.runtime.markPlatformDeliveryPartSent(ctx, delivery.ID, partKey); writeErr != nil {
				return &platformDeliveryError{Retryable: true, Reason: "discord_receipt_write_failed", Cause: writeErr}
			}
		}
	}

	for idx, attachment := range delivery.Message.Attachments {
		partKey := fmt.Sprintf("discord-media-%d", idx)
		sent, readErr := c.runtime.platformDeliveryPartSent(ctx, delivery.ID, partKey)
		if readErr != nil {
			return &platformDeliveryError{Retryable: true, Reason: "discord_receipt_read_failed", Cause: readErr}
		}
		if sent {
			continue
		}
		data, cleanPath, mediaErr := readNativeMedia(attachment)
		if mediaErr != nil {
			return &platformDeliveryError{Retryable: false, Reason: "discord_media_invalid", Cause: mediaErr}
		}
		name := filepath.Base(firstNonEmpty(strings.TrimSpace(attachment.Name), filepath.Base(cleanPath), "attachment.bin"))
		if name == "" || name == "." || name == string(filepath.Separator) {
			name = "attachment.bin"
		}
		refID := ""
		if idx == 0 && strings.TrimSpace(delivery.Message.Text) == "" && route.Kind == "group" {
			refID = replyMsgID
		}
		if sendErr := c.postChannelFile(ctx, channelID, refID, name, data); sendErr != nil {
			return sendErr
		}
		if writeErr := c.runtime.markPlatformDeliveryPartSent(ctx, delivery.ID, partKey); writeErr != nil {
			return &platformDeliveryError{Retryable: true, Reason: "discord_receipt_write_failed", Cause: writeErr}
		}
	}

	c.state.markDelivery()
	return nil
}

// SendDirect sends a standalone text alert via the live Discord REST client.
func (c *discordConnector) SendDirect(ctx context.Context, channelID, text string) error {
	if c == nil || c.httpClient == nil {
		return errors.New("discord client not connected")
	}
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return errors.New("discord channel_id invalid")
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return errors.New("empty alert text")
	}
	for _, chunk := range splitLongPlatformText(trimmed, discordMaxMessageRunes) {
		if sendErr := c.postChannelJSON(ctx, channelID, map[string]any{"content": chunk}); sendErr != nil {
			return sendErr
		}
	}
	c.state.markDelivery()
	return nil
}
