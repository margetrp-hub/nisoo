package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

const telegramTransport = "telegram"

type telegramConnector struct {
	runtime         *AgentRuntime
	platform        mgmtPlatform
	botToken        string
	botUsername     string
	enableGroupChat bool
	httpProxy       string
	adminIDs        map[string]struct{}
	client          *bot.Bot
	state           nativeConnectorState
	mu              sync.Mutex
	cancel          context.CancelFunc
}

func newTelegramConnector(runtime *AgentRuntime, platform mgmtPlatform) (*telegramConnector, error) {
	token := resolvePlatformCredential(platform, "bot_token")
	if token == "" {
		return nil, platformConnectorStartupError(platform, "bot_token")
	}
	botUsername, _ := platform.Settings["bot_username"].(string)
	botUsername = strings.TrimPrefix(strings.TrimSpace(botUsername), "@")

	enableGroup := true
	if rawGroup, exists := platform.Settings["enable_group_chat"]; exists {
		if b, ok := rawGroup.(bool); ok {
			enableGroup = b
		}
	}
	httpProxy, _ := platform.Settings["http_proxy"].(string)
	httpProxy = strings.TrimSpace(httpProxy)
	if httpProxy != "" {
		if _, err := url.ParseRequestURI(httpProxy); err != nil {
			return nil, fmt.Errorf("telegram http_proxy is invalid: %w", err)
		}
	}

	return &telegramConnector{
		runtime:         runtime,
		platform:        platform,
		botToken:        token,
		botUsername:     botUsername,
		enableGroupChat: enableGroup,
		httpProxy:       httpProxy,
		adminIDs:        nativePlatformAdminIDs(platform),
		state:           newNativeConnectorState(platform),
	}, nil
}

func (c *telegramConnector) ID() string   { return c.platform.ID }
func (c *telegramConnector) Type() string { return telegramTransport }

func (c *telegramConnector) Health() platformConnectorHealth { return c.state.snapshot() }

func (c *telegramConnector) Start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()

	opts := []bot.Option{
		bot.WithDefaultHandler(c.handleUpdate),
		bot.WithErrorsHandler(func(err error) {
			if err != nil && ctx.Err() == nil {
				c.state.setError(err)
			}
		}),
	}
	if c.httpProxy != "" {
		if parsedProxy, err := url.Parse(c.httpProxy); err == nil {
			transport := http.DefaultTransport.(*http.Transport).Clone()
			transport.Proxy = http.ProxyURL(parsedProxy)
			opts = append(opts, bot.WithHTTPClient(65*time.Second, &http.Client{
				Transport: transport,
				Timeout:   75 * time.Second,
			}))
		}
	}
	if c.botUsername != "" {
		// Allow fast startup while retaining GetMe refresh below if needed
		opts = append(opts, bot.WithSkipGetMe())
	}

	b, err := bot.New(c.botToken, opts...)
	if err != nil {
		cancel()
		c.state.setError(err)
		return err
	}
	c.mu.Lock()
	c.client = b
	c.mu.Unlock()

	if c.botUsername == "" {
		go func() {
			meCtx, meCancel := context.WithTimeout(ctx, 10*time.Second)
			defer meCancel()
			if me, meErr := b.GetMe(meCtx); meErr == nil && me != nil && strings.TrimSpace(me.Username) != "" {
				c.mu.Lock()
				c.botUsername = strings.TrimSpace(me.Username)
				c.mu.Unlock()
			}
		}()
	}

	c.state.setStatus("connected")
	go func() {
		b.Start(ctx)
		if ctx.Err() != nil {
			c.state.setStatus("stopped")
		}
	}()
	return nil
}

func (c *telegramConnector) Close() error {
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.state.setStatus("stopped")
	return nil
}

type telegramNormalizedInbound struct {
	MessageID        string
	ChatID           string
	RouteKind        string
	ConversationKind string
	SenderID         string
	SenderName       string
	Text             string
	IsMentionBot     bool
	IsWake           bool
	IsCommand        bool
	OccurredAt       time.Time
}

func normalizeTelegramUpdate(update *models.Update, botUsername string, enableGroup bool) (telegramNormalizedInbound, bool) {
	if update == nil || update.Message == nil {
		return telegramNormalizedInbound{}, false
	}
	msg := update.Message
	if msg.From == nil || msg.From.IsBot {
		return telegramNormalizedInbound{}, false
	}
	isGroup := msg.Chat.Type == models.ChatTypeGroup || msg.Chat.Type == models.ChatTypeSupergroup
	if msg.Chat.Type != models.ChatTypePrivate && !isGroup {
		return telegramNormalizedInbound{}, false
	}
	if isGroup && !enableGroup {
		return telegramNormalizedInbound{}, false
	}

	text := strings.TrimSpace(firstNonEmpty(msg.Text, msg.Caption))
	if text == "" {
		switch {
		case len(msg.Photo) > 0:
			text = "[用户发送了一张图片]"
		case msg.Document != nil:
			text = "[用户发送了一个文件]"
		default:
			return telegramNormalizedInbound{}, false
		}
	}

	botUsername = strings.TrimPrefix(strings.TrimSpace(botUsername), "@")
	mentionBot := false
	if botUsername != "" {
		mentionTag := "@" + botUsername
		if strings.Contains(strings.ToLower(text), strings.ToLower(mentionTag)) {
			mentionBot = true
			text = strings.TrimSpace(replaceCaseInsensitive(text, mentionTag, ""))
		}
	}
	if !mentionBot && msg.ReplyToMessage != nil && msg.ReplyToMessage.From != nil && msg.ReplyToMessage.From.IsBot {
		if botUsername == "" || strings.EqualFold(msg.ReplyToMessage.From.Username, botUsername) {
			mentionBot = true
		}
	}
	command := nativePlatformIsCommand(text)
	if text == "" {
		return telegramNormalizedInbound{}, false
	}

	senderID := strconv.FormatInt(msg.From.ID, 10)
	senderName := strings.TrimSpace(strings.TrimSpace(msg.From.FirstName + " " + msg.From.LastName))
	if senderName == "" {
		senderName = firstNonEmpty(msg.From.Username, senderID)
	}
	routeKind := "private"
	if isGroup {
		routeKind = "group"
	}
	occurredAt := time.Now().UTC()
	if msg.Date > 0 {
		occurredAt = time.Unix(int64(msg.Date), 0).UTC()
	}

	return telegramNormalizedInbound{
		MessageID:        strconv.Itoa(msg.ID),
		ChatID:           strconv.FormatInt(msg.Chat.ID, 10),
		RouteKind:        routeKind,
		ConversationKind: routeKind,
		SenderID:         senderID,
		SenderName:       senderName,
		Text:             text,
		IsMentionBot:     mentionBot,
		IsWake:           !isGroup || mentionBot || command,
		IsCommand:        command,
		OccurredAt:       occurredAt,
	}, true
}

func replaceCaseInsensitive(src, oldSub, newSub string) string {
	if oldSub == "" {
		return src
	}
	lowerSrc := strings.ToLower(src)
	lowerOld := strings.ToLower(oldSub)
	var b strings.Builder
	i := 0
	for {
		idx := strings.Index(lowerSrc[i:], lowerOld)
		if idx < 0 {
			b.WriteString(src[i:])
			break
		}
		b.WriteString(src[i : i+idx])
		b.WriteString(newSub)
		i += idx + len(oldSub)
	}
	return b.String()
}

func (c *telegramConnector) handleUpdate(ctx context.Context, _ *bot.Bot, update *models.Update) {
	c.mu.Lock()
	botUsername := c.botUsername
	c.mu.Unlock()

	normalized, ok := normalizeTelegramUpdate(update, botUsername, c.enableGroupChat)
	if !ok {
		return
	}
	err := c.runtime.acceptNativePlatformInbound(ctx, nativePlatformInbound{
		ConnectorID:      c.ID(),
		Transport:        telegramTransport,
		MessageID:        normalized.MessageID,
		RouteKind:        normalized.RouteKind,
		TargetID:         normalized.ChatID,
		ConversationID:   normalized.ChatID,
		ConversationKind: normalized.ConversationKind,
		SenderID:         normalized.SenderID,
		SenderName:       normalized.SenderName,
		Text:             normalized.Text,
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

func (c *telegramConnector) Deliver(ctx context.Context, route platformReplyRoute, delivery leasedTransportDelivery) error {
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client == nil {
		return &platformDeliveryError{Retryable: true, Reason: "telegram_client_unavailable"}
	}
	chatID, err := strconv.ParseInt(strings.TrimSpace(route.TargetID), 10, 64)
	if err != nil || chatID == 0 {
		return &platformDeliveryError{Retryable: false, Reason: "telegram_chat_id_invalid"}
	}
	replyMsgID, _ := strconv.Atoi(strings.TrimSpace(route.MessageID))

	if text := strings.TrimSpace(delivery.Message.Text); text != "" {
		chunks := splitLongPlatformText(text, 3800)
		for idx, chunk := range chunks {
			partKey := fmt.Sprintf("tg-text-%d", idx)
			sent, readErr := c.runtime.platformDeliveryPartSent(ctx, delivery.ID, partKey)
			if readErr != nil {
				return &platformDeliveryError{Retryable: true, Reason: "telegram_receipt_read_failed", Cause: readErr}
			}
			if sent {
				continue
			}
			params := &bot.SendMessageParams{
				ChatID: chatID,
				Text:   chunk,
			}
			if idx == 0 && route.Kind == "group" && replyMsgID > 0 {
				params.ReplyParameters = &models.ReplyParameters{MessageID: replyMsgID}
			}
			if _, sendErr := client.SendMessage(ctx, params); sendErr != nil {
				c.state.setError(sendErr)
				return &platformDeliveryError{Retryable: true, Reason: "telegram_send_failed", Cause: sendErr}
			}
			if writeErr := c.runtime.markPlatformDeliveryPartSent(ctx, delivery.ID, partKey); writeErr != nil {
				return &platformDeliveryError{Retryable: true, Reason: "telegram_receipt_write_failed", Cause: writeErr}
			}
		}
	}

	for idx, attachment := range delivery.Message.Attachments {
		partKey := fmt.Sprintf("tg-media-%d", idx)
		sent, readErr := c.runtime.platformDeliveryPartSent(ctx, delivery.ID, partKey)
		if readErr != nil {
			return &platformDeliveryError{Retryable: true, Reason: "telegram_receipt_read_failed", Cause: readErr}
		}
		if sent {
			continue
		}
		data, name, mediaErr := readNativeMedia(attachment)
		if mediaErr != nil {
			return &platformDeliveryError{Retryable: false, Reason: "telegram_media_invalid", Cause: mediaErr}
		}
		if name == "" {
			name = "attachment.bin"
		}
		if strings.EqualFold(attachment.Kind, "image") {
			if _, sendErr := client.SendPhoto(ctx, &bot.SendPhotoParams{
				ChatID: chatID,
				Photo:  &models.InputFileUpload{Filename: name, Data: bytes.NewReader(data)},
			}); sendErr != nil {
				c.state.setError(sendErr)
				return &platformDeliveryError{Retryable: true, Reason: "telegram_photo_send_failed", Cause: sendErr}
			}
		} else {
			if _, sendErr := client.SendDocument(ctx, &bot.SendDocumentParams{
				ChatID:   chatID,
				Document: &models.InputFileUpload{Filename: name, Data: bytes.NewReader(data)},
			}); sendErr != nil {
				c.state.setError(sendErr)
				return &platformDeliveryError{Retryable: true, Reason: "telegram_document_send_failed", Cause: sendErr}
			}
		}
		_ = c.runtime.markPlatformDeliveryPartSent(ctx, delivery.ID, partKey)
	}

	c.state.markDelivery()
	return nil
}

// SendDirect sends a standalone text alert via the live Telegram bot client.
func (c *telegramConnector) SendDirect(ctx context.Context, chatID int64, text string) error {
	if c == nil {
		return errors.New("telegram connector unavailable")
	}
	if chatID == 0 {
		return errors.New("telegram chat_id invalid")
	}
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client == nil {
		return errors.New("telegram client not connected")
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return errors.New("empty alert text")
	}
	for _, chunk := range splitLongPlatformText(trimmed, 3800) {
		if _, err := client.SendMessage(ctx, &bot.SendMessageParams{
			ChatID: chatID,
			Text:   chunk,
		}); err != nil {
			c.state.setError(err)
			return err
		}
	}
	c.state.markDelivery()
	return nil
}
