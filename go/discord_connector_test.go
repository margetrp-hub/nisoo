package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestDiscordMessageNormalizationAndAllowList(t *testing.T) {

	msg := discordMessageCreate{
		ID:        "msg-101",
		ChannelID: "chan-general",
		GuildID:   "guild-1",
		Content:   "  <@bot-99> 帮我看下这张截图  ",
		Timestamp: "2026-11-29T08:00:00Z",
		Author: discordUser{
			ID:         "user-1",
			Username:   "king",
			GlobalName: "KingBoss",
		},
		Mentions: []discordUser{{ID: "bot-99"}},
		Attachments: []discordAttachment{
			{
				ID:          "att-1",
				Filename:    "screen.png",
				ContentType: "image/png",
				URL:         "https://cdn.example.invalid/screen.png",
			},
		},
	}

	if _, ok := normalizeDiscordMessage(msg, "bot-99", false, nil); ok {
		t.Fatal("expected guild message rejected when enableGroup=false")
	}
	if _, ok := normalizeDiscordMessage(msg, "bot-99", true, parseChannelAllowList("chan-other")); ok {
		t.Fatal("expected channel outside allowlist to be ignored")
	}

	got, ok := normalizeDiscordMessage(msg, "bot-99", true, parseChannelAllowList("chan-other, chan-general"))
	if !ok {
		t.Fatal("expected normalized discord message")
	}
	if !got.IsMentionBot || !got.IsWake || got.RouteKind != "group" || got.SenderName != "KingBoss" {
		t.Fatalf("unexpected discord normalization: %+v", got)
	}
	if got.Text != "帮我看下这张截图" {
		t.Fatalf("expected mention tag stripped, got %q", got.Text)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Kind != "image" || got.Attachments[0].Name != "screen.png" {
		t.Fatalf("unexpected attachments: %+v", got.Attachments)
	}

	// Self-messages and other bots must always be ignored.
	botMsg := msg
	botMsg.Author.Bot = true
	if _, ok := normalizeDiscordMessage(botMsg, "bot-99", true, nil); ok {
		t.Fatal("expected bot author message ignored")
	}

	// Reply-to-bot counts as mentionBot in guild channels.
	replyMsg := discordMessageCreate{
		ID:        "msg-102",
		ChannelID: "chan-general",
		GuildID:   "guild-1",
		Content:   "继续补充一点",
		Author:    discordUser{ID: "user-2", Username: "alex"},
		ReferencedMessage: &discordMessageCreate{
			ID:     "msg-prev",
			Author: discordUser{ID: "bot-99", Bot: true},
		},
	}
	replyNorm, ok := normalizeDiscordMessage(replyMsg, "bot-99", true, nil)
	if !ok || !replyNorm.IsMentionBot || !replyNorm.IsWake {
		t.Fatalf("expected reply-to-bot to wake: %+v", replyNorm)
	}
}

func TestDiscordGatewayHandshakeInboundAndDeliver(t *testing.T) {
	var (
		mu             sync.Mutex
		identified     bool
		identToken     string
		identIntents   int
		deliveredTexts []string
		uploadedFiles  int
		deliveredRefID string
	)

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mockDiscord := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ws":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]any{
				"op": 10,
				"d":  map[string]any{"heartbeat_interval": 15000},
			})
			for {
				_, raw, readErr := conn.ReadMessage()
				if readErr != nil {
					return
				}
				var pkt discordGatewayPayload
				if json.Unmarshal(raw, &pkt) != nil {
					continue
				}
				if pkt.Op == 2 {
					var ident struct {
						Token   string `json:"token"`
						Intents int    `json:"intents"`
					}
					_ = json.Unmarshal(pkt.Data, &ident)
					mu.Lock()
					identified = true
					identToken = ident.Token
					identIntents = ident.Intents
					mu.Unlock()

					seq := int64(1)
					_ = conn.WriteJSON(map[string]any{
						"op": 0,
						"t":  "READY",
						"s":  seq,
						"d": map[string]any{
							"session_id": "sess-discord-1",
							"user":       map[string]any{"id": "bot-42", "username": "ErDaiBot", "bot": true},
						},
					})
					seq++
					_ = conn.WriteJSON(map[string]any{
						"op": 0,
						"t":  "MESSAGE_CREATE",
						"s":  seq,
						"d": map[string]any{
							"id":         "m-discord-777",
							"channel_id": "ch-900",
							"guild_id":   "g-100",
							"content":    "<@bot-42> 晚上好，今天怎么样",
							"author":     map[string]any{"id": "u-1", "username": "kingboss"},
						},
					})
				}
			}
		case "/api/v10/channels/ch-900/messages":
			if gotAuth := r.Header.Get("Authorization"); gotAuth != "Bot test-discord-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			ctype := r.Header.Get("Content-Type")
			if strings.HasPrefix(ctype, "multipart/form-data") {
				if err := r.ParseMultipartForm(4 << 20); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				mu.Lock()
				uploadedFiles++
				mu.Unlock()
			} else {
				var body struct {
					Content          string                   `json:"content"`
					MessageReference *discordMessageReference `json:"message_reference"`
				}
				if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				mu.Lock()
				deliveredTexts = append(deliveredTexts, body.Content)
				if body.MessageReference != nil && deliveredRefID == "" {
					deliveredRefID = body.MessageReference.MessageID
				}
				mu.Unlock()
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"sent-1"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockDiscord.Close()

	runtime := newIdleRuntime(t)
	defer runtime.Close()
	t.Setenv("ERDAI_DISCORD_BOT_TOKEN", "test-discord-token")

	wsURL := "ws" + strings.TrimPrefix(mockDiscord.URL, "http") + "/ws"
	platform := mgmtPlatform{
		ID:      "discord-main",
		Type:    "discord",
		Enabled: true,
		Settings: map[string]any{
			"enable_group_chat":    true,
			"discord_api_base_url": mockDiscord.URL + "/api/v10",
			"discord_gateway_url":  wsURL,
		},
		CredentialRefs: map[string]any{"bot_token": "ERDAI_DISCORD_BOT_TOKEN"},
	}

	conn, err := newDiscordConnector(runtime, platform)
	if err != nil {
		t.Fatalf("newDiscordConnector failed: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := conn.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer conn.Close()

	deadline := time.Now().Add(4 * time.Second)
	var inboundRunCount int
	for time.Now().Before(deadline) {
		_ = runtime.db.QueryRow(`SELECT count(*) FROM agent_runs`).Scan(&inboundRunCount)
		if inboundRunCount > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if inboundRunCount == 0 {
		t.Fatalf("expected discord inbound message to enqueue an agent run (health=%+v)", conn.Health())
	}

	mu.Lock()
	if !identified || identToken != "test-discord-token" || identIntents != discordGatewayIntents {
		mu.Unlock()
		t.Fatalf("unexpected gateway identify: identified=%v token=%q intents=%d", identified, identToken, identIntents)
	}
	mu.Unlock()

	// Deliver long message (> 1900 runes); test attachment upload if mediaMountRoot is writable.
	var attachments []agentAttachment
	if mkErr := os.MkdirAll(mediaMountRoot, 0o700); mkErr == nil {
		if tmpFile, crErr := os.CreateTemp(mediaMountRoot, "erdai-discord-*.png"); crErr == nil {
			imgPath := tmpFile.Name()
			_, _ = tmpFile.Write([]byte("PNG-MOCK-DATA"))
			_ = tmpFile.Close()
			t.Cleanup(func() { _ = os.Remove(imgPath) })
			attachments = append(attachments, agentAttachment{Kind: "image", LocalPath: imgPath, Name: "sample.png"})
		}
	}

	longText := strings.Repeat("早安阿栖，", 500)
	err = conn.Deliver(context.Background(), platformReplyRoute{
		ConnectorID: "discord-main",
		Transport:   "discord",
		Kind:        "group",
		TargetID:    "ch-900",
		MessageID:   "m-discord-777",
	}, leasedTransportDelivery{
		ID: "",
		Message: transportDeliveryMessage{
			Text:        longText,
			Attachments: attachments,
		},
	})
	if err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(deliveredTexts) < 2 {
		t.Fatalf("expected multi-chunk discord text delivery, got %d chunks", len(deliveredTexts))
	}
	if deliveredRefID != "m-discord-777" {
		t.Fatalf("expected message_reference reply id m-discord-777, got %q", deliveredRefID)
	}
	if len(attachments) > 0 && uploadedFiles != 1 {
		t.Fatalf("expected 1 multipart attachment upload, got %d", uploadedFiles)
	}
}

func TestDiscordPlatformCreationViaManagementAPI(t *testing.T) {
	t.Setenv("ERDAI_DISCORD_BOT_TOKEN", "discord-secret-token")
	runtime := newCompleteManagementRuntime(t)

	res := managementRequest(t, runtime, http.MethodPost, "/api/v1/platforms", map[string]any{
		"id":          "discord-main",
		"type":        "discord",
		"displayName": "Discord 主力频道",
		"enabled":     true,
		"settings": map[string]any{
			"enable_group_chat":     true,
			"allow_channel_ids":     "123456, 789012",
			"discord_activity_name": "随时待命",
		},
		"credentialRefs": map[string]any{
			"bot_token": "ERDAI_DISCORD_BOT_TOKEN",
		},
	}, "admin")
	if res.Code != http.StatusCreated {
		t.Fatalf("create discord platform status = %d: %s", res.Code, res.Body.String())
	}
	if !strings.Contains(res.Body.String(), `"type":"discord"`) {
		t.Fatalf("unexpected response body: %s", res.Body.String())
	}
}
