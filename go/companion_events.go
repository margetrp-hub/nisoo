package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	companionEventHistoryLimit   = 20
	maxCompanionSSESubscribers   = 128
	companionSSEWriteTimeout     = 10 * time.Second
)

var companionEventTypeRe = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,64}$`)

func isValidCompanionEventType(eventType string) bool {
	return companionEventTypeRe.MatchString(eventType)
}

func formatCompanionSSEFrame(evt companionEvent) ([]byte, error) {
	payload, err := json.Marshal(evt)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 0, len("event: ")+len(evt.Type)+len("\ndata: ")+len(payload)+2)
	frame = append(frame, "event: "...)
	frame = append(frame, evt.Type...)
	frame = append(frame, "\ndata: "...)
	frame = append(frame, payload...)
	frame = append(frame, '\n', '\n')
	return frame, nil
}

type companionEventEnvelope struct {
	evt   companionEvent
	frame []byte
}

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
	subscribers map[chan companionEventEnvelope]struct{}
	rawSubs     map[chan companionEvent]struct{}
	recent      []companionEventEnvelope
	closed      bool
}

// Close terminates every subscriber stream. http.Server.Shutdown does not
// cancel in-flight request contexts, so without this a single open
// companion SSE connection (the UI keeps one permanently) stalls shutdown
// for the full grace period. Idempotent.
func (h *companionEventHub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	for ch := range h.subscribers {
		close(ch)
	}
	for ch := range h.rawSubs {
		close(ch)
	}
	h.subscribers = make(map[chan companionEventEnvelope]struct{})
	h.rawSubs = make(map[chan companionEvent]struct{})
}

func newCompanionEventHub() *companionEventHub {
	return &companionEventHub{
		subscribers: make(map[chan companionEventEnvelope]struct{}),
		rawSubs:     make(map[chan companionEvent]struct{}),
	}
}

func nextCompanionEventID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("evt_%d", time.Now().UTC().UnixNano())
	}
	return "evt_" + hex.EncodeToString(raw[:])
}

func cloneEventDataShallow(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (h *companionEventHub) Publish(evt companionEvent) companionEvent {
	if strings.TrimSpace(evt.ID) == "" {
		evt.ID = nextCompanionEventID()
	}
	evt.Type = strings.TrimSpace(evt.Type)
	if !isValidCompanionEventType(evt.Type) {
		evt.Type = "proactive_message"
	}
	if strings.TrimSpace(evt.CreatedAt) == "" {
		evt.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	// Pre-marshal the SSE frame once synchronously on Publish so concurrent
	// subscribers never race on evt.Data and avoid N× JSON marshaling.
	frame, err := formatCompanionSSEFrame(evt)
	if err != nil {
		return evt
	}
	snapshotEvt := evt
	snapshotEvt.Data = cloneEventDataShallow(evt.Data)
	env := companionEventEnvelope{
		evt:   snapshotEvt,
		frame: frame,
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return evt
	}
	h.recent = append(h.recent, env)
	if len(h.recent) > companionEventHistoryLimit {
		h.recent = append([]companionEventEnvelope(nil), h.recent[len(h.recent)-companionEventHistoryLimit:]...)
	}
	envTargets := make([]chan companionEventEnvelope, 0, len(h.subscribers))
	for ch := range h.subscribers {
		envTargets = append(envTargets, ch)
	}
	rawTargets := make([]chan companionEvent, 0, len(h.rawSubs))
	for ch := range h.rawSubs {
		rawTargets = append(rawTargets, ch)
	}
	h.mu.Unlock()

	for _, ch := range envTargets {
		select {
		case ch <- env:
		default:
			// Drop for slow consumers rather than stalling runtime workers.
		}
	}
	for _, ch := range rawTargets {
		select {
		case ch <- snapshotEvt:
		default:
		}
	}
	return evt
}

func (h *companionEventHub) Subscribe() (<-chan companionEvent, func()) {
	ch := make(chan companionEvent, 32)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	if h.rawSubs == nil {
		h.rawSubs = make(map[chan companionEvent]struct{})
	}
	h.rawSubs[ch] = struct{}{}
	h.mu.Unlock()
	unsubscribe := func() {
		h.mu.Lock()
		delete(h.rawSubs, ch)
		h.mu.Unlock()
	}
	return ch, unsubscribe
}

func (h *companionEventHub) subscribeSSE(replay bool) (<-chan companionEventEnvelope, []companionEventEnvelope, func(), bool) {
	ch := make(chan companionEventEnvelope, 32)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		close(ch)
		return ch, nil, func() {}, true
	}
	if len(h.subscribers) >= maxCompanionSSESubscribers {
		h.mu.Unlock()
		return nil, nil, nil, false
	}
	h.subscribers[ch] = struct{}{}
	var recentCopy []companionEventEnvelope
	if replay && len(h.recent) > 0 {
		recentCopy = make([]companionEventEnvelope, len(h.recent))
		copy(recentCopy, h.recent)
	}
	h.mu.Unlock()
	unsubscribe := func() {
		h.mu.Lock()
		delete(h.subscribers, ch)
		h.mu.Unlock()
	}
	return ch, recentCopy, unsubscribe, true
}

func (h *companionEventHub) Recent() []companionEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]companionEvent, len(h.recent))
	for i, env := range h.recent {
		out[i] = env.evt
	}
	return out
}

func (h *companionEventHub) SubscriberCount() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subscribers) + len(h.rawSubs)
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

// CloseCompanionEventHub ends all companion SSE streams. Call before
// http.Server.Shutdown so open UI event streams do not stall exit.
func (a *AgentRuntime) CloseCompanionEventHub() {
	if a == nil {
		return
	}
	if hub := a.eventHub(); hub != nil {
		hub.Close()
	}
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
	replay := strings.TrimSpace(r.URL.Query().Get("replay")) == "1"
	ch, recent, unsubscribe, ok := hub.subscribeSSE(replay)
	if !ok {
		return &coreAPIError{status: http.StatusTooManyRequests, code: "too_many_subscribers", message: "too many concurrent event stream subscribers"}
	}
	defer unsubscribe()

	rc := http.NewResponseController(w)
	writeChunk := func(data []byte) error {
		_ = rc.SetWriteDeadline(time.Now().Add(companionSSEWriteTimeout))
		if _, err := w.Write(data); err != nil {
			return err
		}
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		return nil
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	if err := writeChunk([]byte("event: connected\ndata: {\"ok\":true}\n\n")); err != nil {
		return nil
	}

	seenReplay := map[string]struct{}{}
	if len(recent) > 0 {
		seenReplay = make(map[string]struct{}, len(recent))
		for _, env := range recent {
			seenReplay[env.evt.ID] = struct{}{}
			if err := writeChunk(env.frame); err != nil {
				return nil
			}
		}
	}

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return nil
		case env, ok := <-ch:
			if !ok {
				// Hub closed during shutdown; end the stream so
				// http.Server.Shutdown is not stalled.
				return nil
			}
			if len(seenReplay) > 0 {
				if _, dup := seenReplay[env.evt.ID]; dup {
					delete(seenReplay, env.evt.ID)
					continue
				}
			}
			if err := writeChunk(env.frame); err != nil {
				return nil
			}
		case <-keepalive.C:
			if err := writeChunk([]byte(": keepalive\n\n")); err != nil {
				return nil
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
	} else if !isValidCompanionEventType(eventType) {
		return coreInvalid("invalid companion event type")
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
