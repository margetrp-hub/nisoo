package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckReleaseUpdateFromEndpointDetectsLatestAndCurrent(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.28.1","html_url":"https://github.com/margetrp-hub/erdai-agent/releases/tag/v0.28.1"}`))
	}))
	defer srv.Close()

	up := checkReleaseUpdateFromEndpoint(srv.Client(), srv.URL, "0.28.0")
	if !up.OK || !up.HasUpdate || up.LatestVersion != "0.28.1" {
		t.Fatalf("expected available update, got %+v", up)
	}

	same := checkReleaseUpdateFromEndpoint(srv.Client(), srv.URL, "0.28.1")
	if !same.OK || same.HasUpdate || same.LatestVersion != "0.28.1" {
		t.Fatalf("expected up-to-date status, got %+v", same)
	}

	// Newer local dev build must not report older release as an update.
	newerLocal := checkReleaseUpdateFromEndpoint(srv.Client(), srv.URL, "1.4.0")
	if !newerLocal.OK || newerLocal.HasUpdate {
		t.Fatalf("newer local build should not report downgrade as update: %+v", newerLocal)
	}
}

func TestResolveDesktopUpdateStatusRemoteAndPrivate404Fallback(t *testing.T) {
	t.Parallel()

	synced := resolveDesktopUpdateStatus(nil, "", "1.0.9", "remote", "1.0.9", true)
	if !synced.OK || synced.HasUpdate || !strings.Contains(synced.Message, "1.0.9") {
		t.Fatalf("expected synced remote status, got %+v", synced)
	}

	var hits atomic.Int32
	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv404.Close()
	custom := resolveDesktopUpdateStatus(srv404.Client(), srv404.URL, "1.0.9", "local", "", false)
	if custom.OK {
		t.Fatalf("expected explicit custom endpoint 404 to report error, got %+v", custom)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected single HTTP request, got %d", hits.Load())
	}

	// Private build 404 fallback makes a single HTTP request and returns OK.
	hits.Store(0)
	priv := fetchReleaseUpdate(srv404.Client(), srv404.URL, "1.4.0", true)
	if !priv.OK || priv.HasUpdate || hits.Load() != 1 {
		t.Fatalf("expected private 404 fallback OK with 1 request, got %+v hits=%d", priv, hits.Load())
	}
}

func TestNextLateNightWindowSchedulesZeroDaytimeWakeups(t *testing.T) {
	t.Parallel()
	loc := time.Local
	daytime := time.Date(2026, 12, 19, 10, 0, 0, 0, loc)
	next := nextLateNightWindow(daytime)
	want := time.Date(2026, 12, 19, 23, 30, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("expected daytime nextLateNightWindow = %v, got %v", want, next)
	}

	lateNight := time.Date(2026, 12, 19, 23, 45, 0, 0, loc)
	if got := nextLateNightWindow(lateNight); !got.Equal(lateNight) {
		t.Fatalf("expected late-night window to return now (%v), got %v", lateNight, got)
	}
}
