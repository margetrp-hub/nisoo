package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

const feishuTransport = "feishu"

var feishuMentionPlaceholderPattern = regexp.MustCompile(`@_user_\d+\s*`)

type feishuConnector struct {
	runtime         *AgentRuntime
	platform        mgmtPlatform
	appID           string
	appSecret       string
	baseURL         string
	enableGroupChat bool
	adminIDs        map[string]struct{}
	apiClient       *lark.Client
	state           nativeConnectorState
	mu              sync.Mutex
	runCtx          context.Context
	cancel          context.CancelFunc
	inboundSem      chan struct{}
}

func feishuBaseURLForRegion(region string) string {
	if strings.EqualFold(strings.TrimSpace(region), "lark") {
		return lark.LarkBaseUrl
	}
	return lark.FeishuBaseUrl
}

func newFeishuConnector(runtime *AgentRuntime, platform mgmtPlatform) (*feishuConnector, error) {
	appID, _ := platform.Settings["app_id"].(string)
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return nil, platformConnectorStartupError(platform, "app_id")
	}
	appSecret := resolvePlatformCredential(platform, "app_secret")
	if appSecret == "" {
		return nil, platformConnectorStartupError(platform, "app_secret")
	}
	region, _ := platform.Settings["region"].(string)
	baseURL := feishuBaseURLForRegion(region)

	enableGroup := true
	if rawGroup, exists := platform.Settings["enable_group_chat"]; exists {
		if b, ok := rawGroup.(bool); ok {
			enableGroup = b
		}
	}

	adminIDs := nativePlatformAdminIDs(platform)
	if rawOpenIDs, ok := platform.Settings["admin_open_ids"].(string); ok && strings.TrimSpace(rawOpenIDs) != "" {
		for _, item := range strings.FieldsFunc(rawOpenIDs, func(r rune) bool {
			return r == ',' || r == ';' || r == '\n' || r == '\r'
		}) {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				adminIDs[trimmed] = struct{}{}
			}
		}
	}

	apiClient := lark.NewClient(
		appID,
		appSecret,
		lark.WithOpenBaseUrl(baseURL),
		lark.WithHttpClient(&http.Client{Timeout: 20 * time.Second}),
	)
	return &feishuConnector{
		runtime:         runtime,
		platform:        platform,
		appID:           appID,
		appSecret:       appSecret,
		baseURL:         baseURL,
		enableGroupChat: enableGroup,
		adminIDs:        adminIDs,
		apiClient:       apiClient,
		state:           newNativeConnectorState(platform),
		inboundSem:      make(chan struct{}, 16),
	}, nil
}

func (c *feishuConnector) ID() string   { return c.platform.ID }
func (c *feishuConnector) Type() string { return feishuTransport }

func (c *feishuConnector) Health() platformConnectorHealth { return c.state.snapshot() }

func (c *feishuConnector) Start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	c.mu.Lock()
	c.runCtx = ctx
	c.cancel = cancel
	c.mu.Unlock()

	eventHandler := dispatcher.NewEventDispatcher("", "").
		OnP2MessageReceiveV1(func(cbCtx context.Context, event *larkim.P2MessageReceiveV1) error {
			return c.handleMessageEvent(cbCtx, event)
		})

	wsClient := larkws.NewClient(
		c.appID,
		c.appSecret,
		larkws.WithEventHandler(eventHandler),
		larkws.WithDomain(c.baseURL),
		larkws.WithLogLevel(larkcore.LogLevelWarn),
		larkws.WithAutoReconnect(true),
	)

	c.state.setStatus("connecting")
	go func() {
		c.state.setStatus("connected")
		if err := wsClient.Start(ctx); err != nil && ctx.Err() == nil {
			c.state.setError(err)
			return
		}
		if ctx.Err() != nil {
			c.state.setStatus("stopped")
		}
	}()
	return nil
}

func (c *feishuConnector) Close() error {
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	c.runCtx = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.state.setStatus("stopped")
	return nil
}

type feishuNormalizedMessage struct {
	MessageID        string
	ChatID           string
	RouteKind        string
	ConversationKind string
	SenderID         string
	Text             string
	IsMentionBot     bool
	IsWake           bool
	IsCommand        bool
	OccurredAt       time.Time
}

func parseFeishuMessageEvent(event *larkim.P2MessageReceiveV1, enableGroup bool) (feishuNormalizedMessage, bool) {
	if event == nil || event.Event == nil || event.Event.Message == nil {
		return feishuNormalizedMessage{}, false
	}
	msg := event.Event.Message
	messageID := larkStringPtr(msg.MessageId)
	chatID := larkStringPtr(msg.ChatId)
	if messageID == "" || chatID == "" {
		return feishuNormalizedMessage{}, false
	}
	senderType := ""
	senderID := ""
	if event.Event.Sender != nil {
		senderType = larkStringPtr(event.Event.Sender.SenderType)
		if event.Event.Sender.SenderId != nil {
			senderID = firstNonEmpty(
				larkStringPtr(event.Event.Sender.SenderId.OpenId),
				larkStringPtr(event.Event.Sender.SenderId.UserId),
				larkStringPtr(event.Event.Sender.SenderId.UnionId),
			)
		}
	}
	if strings.EqualFold(senderType, "bot") || senderID == "" {
		return feishuNormalizedMessage{}, false
	}

	chatType := strings.ToLower(larkStringPtr(msg.ChatType))
	isGroup := chatType == "group"
	if isGroup && !enableGroup {
		return feishuNormalizedMessage{}, false
	}
	routeKind := "private"
	if isGroup {
		routeKind = "group"
	}

	mentionBot := false
	for _, m := range msg.Mentions {
		if m != nil && strings.EqualFold(larkStringPtr(m.MentionedType), "bot") {
			mentionBot = true
			break
		}
	}
	// If mentions exist in a group chat without explicit type tag, any bot mention flag still wakes when @_user_1 appears first
	if !mentionBot && isGroup && len(msg.Mentions) > 0 {
		for _, m := range msg.Mentions {
			if m != nil && strings.TrimSpace(larkStringPtr(m.MentionedType)) == "" {
				mentionBot = true
				break
			}
		}
	}

	rawText := extractFeishuTextContent(larkStringPtr(msg.MessageType), larkStringPtr(msg.Content))
	cleanedText := strings.TrimSpace(feishuMentionPlaceholderPattern.ReplaceAllString(rawText, ""))
	if cleanedText == "" {
		return feishuNormalizedMessage{}, false
	}

	occurredAt := time.Now().UTC()
	if rawTS := larkStringPtr(msg.CreateTime); rawTS != "" {
		if ms, err := strconv.ParseInt(rawTS, 10, 64); err == nil && ms > 0 {
			occurredAt = time.UnixMilli(ms).UTC()
		}
	}

	command := nativePlatformIsCommand(cleanedText)
	return feishuNormalizedMessage{
		MessageID:        messageID,
		ChatID:           chatID,
		RouteKind:        routeKind,
		ConversationKind: routeKind,
		SenderID:         senderID,
		Text:             cleanedText,
		IsMentionBot:     mentionBot,
		IsWake:           !isGroup || mentionBot || command,
		IsCommand:        command,
		OccurredAt:       occurredAt,
	}, true
}

func extractFeishuTextContent(msgType, rawContent string) string {
	msgType = strings.ToLower(strings.TrimSpace(msgType))
	rawContent = strings.TrimSpace(rawContent)
	if rawContent == "" {
		return ""
	}
	switch msgType {
	case "", "text":
		var body struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(rawContent), &body) == nil {
			return body.Text
		}
		return rawContent
	case "post":
		var postBody map[string]any
		if json.Unmarshal([]byte(rawContent), &postBody) != nil {
			return ""
		}
		var out strings.Builder
		collectFeishuPostText(postBody, &out)
		return strings.TrimSpace(out.String())
	case "image":
		return "[用户发送了一张图片]"
	case "file":
		return "[用户发送了一个文件]"
	default:
		return ""
	}
}

func collectFeishuPostText(node any, out *strings.Builder) {
	switch typed := node.(type) {
	case map[string]any:
		if t, _ := typed["title"].(string); strings.TrimSpace(t) != "" {
			out.WriteString(t + "\n")
		}
		if txt, _ := typed["text"].(string); strings.TrimSpace(txt) != "" {
			out.WriteString(txt)
		}
		if content, exists := typed["content"]; exists {
			collectFeishuPostText(content, out)
		}
		keys := make([]string, 0, len(typed))
		for k := range typed {
			if k == "title" || k == "text" || k == "content" || k == "tag" {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			collectFeishuPostText(typed[k], out)
		}
	case []any:
		for _, item := range typed {
			collectFeishuPostText(item, out)
		}
		out.WriteByte('\n')
	}
}

func larkStringPtr(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func (c *feishuConnector) handleMessageEvent(ctx context.Context, event *larkim.P2MessageReceiveV1) error {
	normalized, ok := parseFeishuMessageEvent(event, c.enableGroupChat)
	if !ok {
		return nil
	}
	isAdmin := nativePlatformIsAdmin(c.adminIDs, normalized.SenderID)
	// Accept asynchronously into Core so Feishu's callback returns well within its 3s budget.
	inbound := nativePlatformInbound{
		ConnectorID:      c.ID(),
		Transport:        feishuTransport,
		MessageID:        normalized.MessageID,
		RouteKind:        normalized.RouteKind,
		TargetID:         normalized.ChatID,
		ConversationID:   normalized.ChatID,
		ConversationKind: normalized.ConversationKind,
		SenderID:         normalized.SenderID,
		SenderName:       normalized.SenderID,
		Text:             normalized.Text,
		OccurredAt:       normalized.OccurredAt,
		IsWake:           normalized.IsWake,
		IsAdmin:          isAdmin,
		IsMentionBot:     normalized.IsMentionBot,
		IsCommand:        normalized.IsCommand,
	}
	c.mu.Lock()
	baseCtx := c.runCtx
	c.mu.Unlock()
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	sem := c.inboundSem
	if sem != nil {
		select {
		case sem <- struct{}{}:
		default:
			c.state.setError(errors.New("feishu inbound queue saturated"))
			return nil
		}
	}
	go func() {
		if sem != nil {
			defer func() { <-sem }()
		}
		acceptCtx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		if err := c.runtime.acceptNativePlatformInbound(acceptCtx, inbound); err != nil {
			c.state.setError(err)
			return
		}
		c.state.markEvent()
	}()
	return nil
}

func (c *feishuConnector) Deliver(ctx context.Context, route platformReplyRoute, delivery leasedTransportDelivery) error {
	if strings.TrimSpace(route.TargetID) == "" {
		return &platformDeliveryError{Retryable: false, Reason: "feishu_route_invalid"}
	}
	if text := strings.TrimSpace(delivery.Message.Text); text != "" {
		chunks := splitLongPlatformText(text, 3500)
		for idx, chunk := range chunks {
			partKey := fmt.Sprintf("feishu-text-%d", idx)
			sent, err := c.runtime.platformDeliveryPartSent(ctx, delivery.ID, partKey)
			if err != nil {
				return &platformDeliveryError{Retryable: true, Reason: "feishu_receipt_read_failed", Cause: err}
			}
			if sent {
				continue
			}
			contentJSON, _ := json.Marshal(map[string]string{"text": chunk})
			req := larkim.NewCreateMessageReqBuilder().
				ReceiveIdType(larkim.CreateMessageV1ReceiveIDTypeChatId).
				Body(larkim.NewCreateMessageReqBodyBuilder().
					ReceiveId(route.TargetID).
					MsgType(larkim.MsgTypeText).
					Content(string(contentJSON)).
					Build()).
				Build()
			resp, err := c.apiClient.Im.V1.Message.Create(ctx, req)
			if err != nil {
				c.state.setError(err)
				return &platformDeliveryError{Retryable: true, Reason: "feishu_send_failed", Cause: err}
			}
			if resp != nil && !resp.Success() {
				apiErr := fmt.Errorf("feishu error code=%d msg=%s", resp.Code, resp.Msg)
				c.state.setError(apiErr)
				return &platformDeliveryError{Retryable: true, Reason: "feishu_api_error", Cause: apiErr}
			}
			if err = c.runtime.markPlatformDeliveryPartSent(ctx, delivery.ID, partKey); err != nil {
				return &platformDeliveryError{Retryable: true, Reason: "feishu_receipt_write_failed", Cause: err}
			}
		}
	}

	for idx, attachment := range delivery.Message.Attachments {
		if !strings.EqualFold(attachment.Kind, "image") {
			continue
		}
		partKey := fmt.Sprintf("feishu-img-%d", idx)
		sent, err := c.runtime.platformDeliveryPartSent(ctx, delivery.ID, partKey)
		if err != nil {
			return &platformDeliveryError{Retryable: true, Reason: "feishu_receipt_read_failed", Cause: err}
		}
		if sent {
			continue
		}
		data, _, err := readNativeMedia(attachment)
		if err != nil {
			return &platformDeliveryError{Retryable: false, Reason: "feishu_image_invalid", Cause: err}
		}
		imgReq := larkim.NewCreateImageReqBuilder().
			Body(larkim.NewCreateImageReqBodyBuilder().
				ImageType(larkim.CreateImageImageTypeMessage).
				Image(bytes.NewReader(data)).
				Build()).
			Build()
		imgResp, err := c.apiClient.Im.V1.Image.Create(ctx, imgReq)
		if err != nil {
			c.state.setError(err)
			return &platformDeliveryError{Retryable: true, Reason: "feishu_image_upload_failed", Cause: err}
		}
		if imgResp == nil || !imgResp.Success() || imgResp.Data == nil || imgResp.Data.ImageKey == nil {
			apiErr := errors.New("feishu image upload returned empty response")
			if imgResp != nil && !imgResp.Success() {
				apiErr = fmt.Errorf("feishu error code=%d msg=%s", imgResp.Code, imgResp.Msg)
			}
			c.state.setError(apiErr)
			return &platformDeliveryError{Retryable: true, Reason: "feishu_image_upload_failed", Cause: apiErr}
		}
		contentJSON, _ := json.Marshal(map[string]string{"image_key": *imgResp.Data.ImageKey})
		msgReq := larkim.NewCreateMessageReqBuilder().
			ReceiveIdType(larkim.CreateMessageV1ReceiveIDTypeChatId).
			Body(larkim.NewCreateMessageReqBodyBuilder().
				ReceiveId(route.TargetID).
				MsgType(larkim.MsgTypeImage).
				Content(string(contentJSON)).
				Build()).
			Build()
		msgResp, err := c.apiClient.Im.V1.Message.Create(ctx, msgReq)
		if err != nil {
			c.state.setError(err)
			return &platformDeliveryError{Retryable: true, Reason: "feishu_image_send_failed", Cause: err}
		}
		if msgResp != nil && !msgResp.Success() {
			apiErr := fmt.Errorf("feishu error code=%d msg=%s", msgResp.Code, msgResp.Msg)
			c.state.setError(apiErr)
			return &platformDeliveryError{Retryable: true, Reason: "feishu_image_send_failed", Cause: apiErr}
		}
		if err = c.runtime.markPlatformDeliveryPartSent(ctx, delivery.ID, partKey); err != nil {
			return &platformDeliveryError{Retryable: true, Reason: "feishu_receipt_write_failed", Cause: err}
		}
	}

	c.state.markDelivery()
	return nil
}

// SendDirect sends a standalone text alert via the live Feishu client.
func (c *feishuConnector) SendDirect(ctx context.Context, chatID, text string) error {
	if c == nil || c.apiClient == nil {
		return errors.New("feishu client not connected")
	}
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return errors.New("feishu chat_id invalid")
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return errors.New("empty alert text")
	}
	for _, chunk := range splitLongPlatformText(trimmed, 3500) {
		contentJSON, _ := json.Marshal(map[string]string{"text": chunk})
		req := larkim.NewCreateMessageReqBuilder().
			ReceiveIdType(larkim.CreateMessageV1ReceiveIDTypeChatId).
			Body(larkim.NewCreateMessageReqBodyBuilder().
				ReceiveId(chatID).
				MsgType(larkim.MsgTypeText).
				Content(string(contentJSON)).
				Build()).
			Build()
		resp, err := c.apiClient.Im.V1.Message.Create(ctx, req)
		if err != nil {
			c.state.setError(err)
			return err
		}
		if resp != nil && !resp.Success() {
			apiErr := fmt.Errorf("feishu error code=%d msg=%s", resp.Code, resp.Msg)
			c.state.setError(apiErr)
			return apiErr
		}
	}
	c.state.markDelivery()
	return nil
}

func splitLongPlatformText(text string, maxRunes int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if maxRunes <= 0 {
		return []string{text}
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return []string{text}
	}
	var chunks []string
	for len(runes) > 0 {
		if len(runes) <= maxRunes {
			if trimmed := strings.TrimSpace(string(runes)); trimmed != "" {
				chunks = append(chunks, trimmed)
			}
			break
		}
		cut := maxRunes
		for i := maxRunes - 1; i > maxRunes/2; i-- {
			if runes[i] == '\n' {
				cut = i + 1
				break
			}
		}
		if trimmed := strings.TrimSpace(string(runes[:cut])); trimmed != "" {
			chunks = append(chunks, trimmed)
		}
		runes = runes[cut:]
	}
	return chunks
}
