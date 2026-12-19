package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
}

func TestResolveDesktopUpdateStatusRemoteAndPrivate404Fallback(t *testing.T) {
	t.Parallel()

	synced := resolveDesktopUpdateStatus(nil, "", "1.0.9", "remote", "1.0.9", true)
	if !synced.OK || synced.HasUpdate || !strings.Contains(synced.Message, "1.0.9") {
		t.Fatalf("expected synced remote status, got %+v", synced)
	}

	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv404.Close()
	custom := resolveDesktopUpdateStatus(srv404.Client(), srv404.URL, "1.0.9", "local", "", false)
	if custom.OK {
		t.Fatalf("expected explicit custom endpoint 404 to report error, got %+v", custom)
	}
}
