package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCompanionEventHubPublishesAndBoundsHistory(t *testing.T) {
	t.Parallel()
	hub := newCompanionEventHub()
	ch, unsub := hub.Subscribe()
	defer unsub()

	for i := range 25 {
		hub.Publish(companionEvent{
			Type:  "proactive_message",
			Title: fmt.Sprintf("msg-%d", i),
			Text:  "提醒测试",
		})
	}
	received := 0
	for range 25 {
		select {
		case <-ch:
			received++
		case <-time.After(time.Second):
			t.Fatalf("expected 25 events, received %d", received)
		}
	}
	recent := hub.Recent()
	if len(recent) != companionEventHistoryLimit || recent[0].Title != "msg-5" {
		t.Fatalf("unexpected recent history size=%d first=%q", len(recent), recent[0].Title)
	}
}

func TestCompanionEventsSSEAndPublishEndpoint(t *testing.T) {
	t.Parallel()
	runtime := newManagementRuntime(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	gw := NewGateway(managementAdminToken)
	gw.runtime = runtime
	srv := httptest.NewServer(gw)
	defer srv.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/companion/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(adminTokenHeader, managementAdminToken)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected SSE status/header: %d %v", resp.StatusCode, resp.Header)
	}

	scanner := bufio.NewScanner(resp.Body)
	lines := make(chan string, 32)
	go func() {
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()

	waitLine := func(sub string) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					t.Fatalf("SSE stream closed before %q", sub)
				}
				if strings.Contains(line, sub) {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE line containing %q", sub)
			}
		}
	}

	waitLine("event: connected")

	pubRec := managementRequest(t, runtime, http.MethodPost, "/api/v1/companion/events/publish", map[string]any{
		"type":      "proactive_message",
		"title":     "早安提醒",
		"text":      "该喝水了",
		"personaId": "doubao",
	}, "admin")
	if pubRec.Code != http.StatusOK {
		t.Fatalf("publish failed: %d %s", pubRec.Code, pubRec.Body.String())
	}

	waitLine("event: proactive_message")
	waitLine("该喝水了")

	// Also verify replay=1 returns buffered events immediately.
	replayCtx, cancelReplay := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelReplay()
	req2, _ := http.NewRequestWithContext(replayCtx, http.MethodGet, srv.URL+"/api/v1/companion/events?replay=1", nil)
	req2.Header.Set(adminTokenHeader, managementAdminToken)
	resp2, err := srv.Client().Do(req2)
	if err != nil && !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatal(err)
	}
	if resp2 != nil {
		defer resp2.Body.Close()
		var buf strings.Builder
		sc2 := bufio.NewScanner(resp2.Body)
		for sc2.Scan() {
			buf.WriteString(sc2.Text() + "\n")
			if strings.Contains(sc2.Text(), "该喝水了") {
				break
			}
		}
		var raw map[string]any
		_ = json.Unmarshal([]byte("{}"), &raw)
		if !strings.Contains(buf.String(), "该喝水了") {
			t.Fatalf("replay stream did not include event: %s", buf.String())
		}
	}
}

func TestCompanionSSECRLFRejectedAndNoMapRace(t *testing.T) {
	t.Parallel()
	runtime := newManagementRuntime(t)

	// 1. CRLF / header-injection event type MUST be rejected with HTTP 400.
	for _, badType := range []string{
		"proactive\r\ndata: injected",
		"proactive\nevent: forged",
		"bad space type",
		strings.Repeat("a", 65),
	} {
		rec := managementRequest(t, runtime, http.MethodPost, "/api/v1/companion/events/publish", map[string]any{
			"type":  badType,
			"title": "inject",
			"text":  "test",
		}, "admin")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid SSE event type %q, got %d %s", badType, rec.Code, rec.Body.String())
		}
	}

	// 2. Concurrent publishers mutating caller Data map + SSE subscribers + Recent() readers must have zero data races.
	hub := newCompanionEventHub()
	const subCount = 6
	var wg sync.WaitGroup
	stop := make(chan struct{})

	for range subCount {
		ch, _, unsub, ok := hub.subscribeSSE(true)
		if !ok {
			t.Fatal("subscribeSSE failed unexpectedly")
		}
		wg.Add(1)
		go func(c <-chan companionEventEnvelope, u func()) {
			defer wg.Done()
			defer u()
			for {
				select {
				case frame, open := <-c:
					if !open {
						return
					}
					if bytesLen := len(frame.frame); bytesLen == 0 {
						t.Error("empty SSE frame")
					}
				case <-stop:
					return
				}
			}
		}(ch, unsub)
	}

	var pubWG sync.WaitGroup
	for p := range 4 {
		pubWG.Add(1)
		go func(worker int) {
			defer pubWG.Done()
			for i := range 40 {
				data := map[string]any{"worker": worker, "iter": i}
				hub.Publish(companionEvent{
					Type:  "proactive_message",
					Title: fmt.Sprintf("w%d-%d", worker, i),
					Text:  "concurrent payload",
					Data:  data,
				})
				// Mutate caller's map immediately after Publish; must never race with subscribers or Recent().
				data["mutated"] = i + 1
				_ = hub.Recent()
			}
		}(p)
	}
	pubWG.Wait()
	close(stop)
	wg.Wait()
}
