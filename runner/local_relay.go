package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// A turn gets one local URL. Never forward CLI headers, redirects or retries.
type localRelay struct {
	server    *http.Server
	base      string
	forwarded atomic.Bool
}

var sharedRelayTransport = &http.Transport{
	DisableKeepAlives:     true,
	ResponseHeaderTimeout: 30 * time.Second,
}

func (c LocalProvider) startRelay(ctx context.Context, route string, payload func([]byte) ([]byte, bool)) (*localRelay, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	var accepted atomic.Bool
	relay := &localRelay{}
	token := make([]byte, 20)
	_, _ = rand.Read(token)
	path := "/" + hex.EncodeToString(token) + "/v1"
	server := http.Server{ReadHeaderTimeout: 3 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != path+route {
			http.NotFound(w, r)
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		body, ok := payload(raw)
		if err != nil || !ok || !accepted.CompareAndSwap(false, true) {
			w.WriteHeader(400)
			return
		}
		request, err := http.NewRequestWithContext(ctx, "POST", c.Base+route, bytes.NewReader(body))
		if err != nil {
			w.WriteHeader(400)
			return
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "text/event-stream")
		client := http.Client{
			Transport:     sharedRelayTransport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		res, err := client.Do(request)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer res.Body.Close()
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			w.WriteHeader(502)
			return
		}
		relay.forwarded.Store(true)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		rc := http.NewResponseController(w)
		_ = rc.Flush()
		limited := io.LimitReader(res.Body, 4<<20)
		buf := make([]byte, 4096)
		for {
			n, readErr := limited.Read(buf)
			if n > 0 {
				if _, writeErr := w.Write(buf[:n]); writeErr != nil {
					break
				}
				_ = rc.Flush()
			}
			if readErr != nil {
				break
			}
		}
	})}
	go server.Serve(listener)
	relay.server = &server
	relay.base = "http://" + listener.Addr().String() + path
	return relay, nil
}
