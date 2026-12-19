package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type EventCallback struct {
	URL   string
	Token string
	HTTP  *http.Client
}

func NewEventCallback(url, token string) *EventCallback {
	if strings.TrimSpace(url) == "" {
		return nil
	}
	return &EventCallback{
		URL:   strings.TrimSpace(url),
		Token: strings.TrimSpace(token),
		HTTP:  &http.Client{Timeout: 5 * time.Second},
	}
}

func (c *EventCallback) Notify(ctx context.Context, kind, title, message string) {
	c.NotifyWithData(ctx, kind, title, message, nil)
}

func (c *EventCallback) NotifyWithData(ctx context.Context, kind, title, message string, data map[string]any) {
	if c == nil || c.URL == "" {
		return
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
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.URL, bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set("X-ErDai-Admin-Token", c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}
