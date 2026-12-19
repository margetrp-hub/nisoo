package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	callbackMaxQueue    = 64
	callbackMaxAttempts = 3
	callbackBaseBackoff = 200 * time.Millisecond
)

type callbackItem struct {
	kind    string
	title   string
	message string
	data    map[string]any
}

type EventCallback struct {
	URL         string
	Token       string
	HTTP        *http.Client
	BaseBackoff time.Duration

	mu      sync.Mutex
	queue   []callbackItem
	running bool
	closed  bool
	wg      sync.WaitGroup
}

func NewEventCallback(url, token string) *EventCallback {
	if strings.TrimSpace(url) == "" {
		return nil
	}
	return &EventCallback{
		URL:         strings.TrimSpace(url),
		Token:       strings.TrimSpace(token),
		HTTP:        &http.Client{Timeout: 5 * time.Second},
		BaseBackoff: callbackBaseBackoff,
	}
}

func (c *EventCallback) Enqueue(kind, title, message string) {
	c.EnqueueWithData(kind, title, message, nil)
}

func (c *EventCallback) EnqueueWithData(kind, title, message string, data map[string]any) {
	if c == nil || c.URL == "" {
		return
	}
	c.mu.Lock()
	if c.closed || len(c.queue) >= callbackMaxQueue {
		c.mu.Unlock()
		return
	}
	c.queue = append(c.queue, callbackItem{
		kind:    kind,
		title:   title,
		message: message,
		data:    data,
	})
	if !c.running {
		c.running = true
		c.wg.Add(1)
		go c.drain()
	}
	c.mu.Unlock()
}

func (c *EventCallback) drain() {
	defer c.wg.Done()
	for {
		c.mu.Lock()
		if len(c.queue) == 0 {
			c.running = false
			c.mu.Unlock()
			return
		}
		item := c.queue[0]
		c.queue[0] = callbackItem{}
		c.queue = c.queue[1:]
		if len(c.queue) == 0 {
			c.queue = nil
		}
		c.mu.Unlock()
		c.NotifyWithData(context.Background(), item.kind, item.title, item.message, item.data)
	}
}

func (c *EventCallback) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.wg.Wait()
}

func (c *EventCallback) Notify(ctx context.Context, kind, title, message string) {
	c.NotifyWithData(ctx, kind, title, message, nil)
}

func (c *EventCallback) NotifyWithData(ctx context.Context, kind, title, message string, data map[string]any) {
	if c == nil || c.URL == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	payload := map[string]any{
		"type":  kind,
		"title": title,
		"text":  message,
	}
	if len(data) > 0 {
		payload["data"] = data
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	baseWait := c.BaseBackoff
	if baseWait <= 0 {
		baseWait = callbackBaseBackoff
	}

	for attempt := 0; attempt < callbackMaxAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.URL, bytes.NewReader(raw))
		if err != nil {
			cancel()
			return
		}
		req.Header.Set("Content-Type", "application/json")
		if c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
			req.Header.Set("X-ErDai-Admin-Token", c.Token)
		}
		resp, err := client.Do(req)
		retry := false
		if err != nil {
			retry = true
		} else if resp != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode >= 500 {
				retry = true
			}
		}
		cancel()
		if !retry || attempt == callbackMaxAttempts-1 {
			return
		}
		wait := baseWait * time.Duration(1+2*attempt) // 200ms, 600ms
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
