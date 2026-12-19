package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const companionEventHistoryLimit = 20

type companionEvent struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	Title     string         `json:"title,omitempty"`
	Text      string         `json:"text,omitempty"`
	PersonaID string         `json:"personaId,omitempty"`
	SessionID string         `json:"sessionId,omitempty"`
	Severity  string         `json:"severity,omitempty"`
	CreatedAt string         `json:"createdAt"`
	Data      map[string]any `json:"data,omitempty"`
}

type companionEventHub struct {
	mu          sync.Mutex
	subscribers map[chan companionEvent]struct{}
	recent      []companionEvent
}

func newCompanionEventHub() *companionEventHub {
	return &companionEventHub{
		subscribers: make(map[chan companionEvent]struct{}),
	}
}

func nextCompanionEventID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("evt_%d", time.Now().UTC().UnixNano())
	}
	return "evt_" + hex.EncodeToString(raw[:])
}

func (h *companionEventHub) Publish(evt companionEvent) companionEvent {
	if strings.TrimSpace(evt.ID) == "" {
		evt.ID = nextCompanionEventID()
	}
	if strings.TrimSpace(evt.Type) == "" {
		evt.Type = "proactive_message"
	}
	if strings.TrimSpace(evt.CreatedAt) == "" {
		evt.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	h.mu.Lock()
	h.recent = append(h.recent, evt)
	if len(h.recent) > companionEventHistoryLimit {
		h.recent = append([]companionEvent(nil), h.recent[len(h.recent)-companionEventHistoryLimit:]...)
	}
	targets := make([]chan companionEvent, 0, len(h.subscribers))
	for ch := range h.subscribers {
		targets = append(targets, ch)
	}
	h.mu.Unlock()

	for _, ch := range targets {
		select {
		case ch <- evt:
		default:
			// Drop for slow consumers rather than stalling runtime workers.
		}
	}
	return evt
}

func (h *companionEventHub) Subscribe() (<-chan companionEvent, func()) {
	ch := make(chan companionEvent, 32)
	h.mu.Lock()
	h.subscribers[ch] = struct{}{}
	h.mu.Unlock()
	unsubscribe := func() {
		h.mu.Lock()
		delete(h.subscribers, ch)
		h.mu.Unlock()
	}
	return ch, unsubscribe
}

func (h *companionEventHub) Recent() []companionEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]companionEvent, len(h.recent))
	copy(out, h.recent)
	return out
}

func (h *companionEventHub) SubscriberCount() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subscribers)
}

func (a *AgentRuntime) eventHub() *companionEventHub {
	if a == nil {
		return nil
	}
	a.eventsHubOnce.Do(func() {
		if a.companionEvents == nil {
			a.companionEvents = newCompanionEventHub()
		}
	})
	return a.companionEvents
}

func (a *AgentRuntime) persistCompanionEventMessage(evt *companionEvent) {
	if a == nil || evt == nil || a.configStore == nil || a.configStore.db == nil {
		return
	}
	if evt.Type != "proactive_message" && evt.Type != "reminder" && evt.Type != "job_completed" &&
		evt.Type != "bridge_approval" && evt.Type != "dev_bridge_failed" {
		return
	}
	if evt.Data != nil {
		if persistFlag, ok := evt.Data["persist"].(bool); ok && !persistFlag {
			return
		}
	}
	body := strings.TrimSpace(evt.Text)
	if body == "" {
		return
	}
	if title := strings.TrimSpace(evt.Title); title != "" {
		body = "**" + title + "**\n" + body
	}
	targetSession := strings.TrimSpace(evt.SessionID)
	if targetSession == "" || !a.configStore.companionSessionExists(targetSession) {
		sessions, err := a.configStore.listCompanionSessions(strings.TrimSpace(evt.PersonaID), "", 1)
		if err != nil || len(sessions) == 0 {
			return
		}
		targetSession = sessions[0].ID
	}
	msg, err := a.configStore.appendCompanionMessage(targetSession, "assistant", body, "", nil, nil, nil, "")
	if err != nil {
		return
	}
	evt.SessionID = msg.SessionID
	if evt.Data == nil {
		evt.Data = map[string]any{}
	}
	evt.Data["messageId"] = msg.ID
}

func (a *AgentRuntime) publishCompanionEvent(evt companionEvent) companionEvent {
	a.persistCompanionEventMessage(&evt)
	hub := a.eventHub()
	if hub == nil {
		return evt
	}
	return hub.Publish(evt)
}

func (a *AgentRuntime) handleCompanionEventsSSE(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	hub := a.eventHub()
	if hub == nil {
		return coreInvalid("companion event hub is unavailable")
	}
	ch, unsubscribe := hub.Subscribe()
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	_, _ = fmt.Fprint(w, "event: connected\ndata: {\"ok\":true}\n\n")
	if flusher != nil {
		flusher.Flush()
	}

	if strings.TrimSpace(r.URL.Query().Get("replay")) == "1" {
		for _, evt := range hub.Recent() {
			payload, err := json.Marshal(evt)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt.Type, string(payload))
		}
		if flusher != nil {
			flusher.Flush()
		}
	}

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return nil
		case evt := <-ch:
			payload, err := json.Marshal(evt)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt.Type, string(payload)); err != nil {
				return nil
			}
			if flusher != nil {
				flusher.Flush()
			}
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return nil
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func (a *AgentRuntime) handleCompanionEventPublish(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var input struct {
		Type      string         `json:"type"`
		Title     string         `json:"title"`
		Text      string         `json:"text"`
		PersonaID string         `json:"personaId"`
		SessionID string         `json:"sessionId"`
		Severity  string         `json:"severity"`
		Data      map[string]any `json:"data"`
	}
	if err := decodeJSONBody(r, &input); err != nil {
		return coreInvalid("invalid companion event payload")
	}
	eventType := strings.TrimSpace(input.Type)
	if eventType == "" {
		eventType = "proactive_message"
	}
	text := strings.TrimSpace(input.Text)
	title := strings.TrimSpace(input.Title)
	if text == "" && title == "" {
		return coreInvalid("title or text is required")
	}
	if len([]rune(text)) > 4000 {
		text = string([]rune(text)[:4000])
	}
	if len([]rune(title)) > 200 {
		title = string([]rune(title)[:200])
	}
	evt := a.publishCompanionEvent(companionEvent{
		Type:      eventType,
		Title:     title,
		Text:      text,
		PersonaID: strings.TrimSpace(input.PersonaID),
		SessionID: strings.TrimSpace(input.SessionID),
		Severity:  strings.TrimSpace(input.Severity),
		Data:      input.Data,
	})
	mgmtWriteData(w, http.StatusOK, evt)
	return nil
}
