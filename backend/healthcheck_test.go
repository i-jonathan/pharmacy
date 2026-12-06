package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthcheckCommand(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	if code := runHealthcheck(up.URL + "/healthz"); code != 0 {
		t.Fatalf("a server answering 200 is healthy, got exit %d", code)
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failing.Close()
	if code := runHealthcheck(failing.URL + "/healthz"); code != 1 {
		t.Fatalf("a 503 is unhealthy, got exit %d", code)
	}

	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	if code := runHealthcheck(gone.URL + "/healthz"); code != 1 {
		t.Fatalf("no server is unhealthy, got exit %d", code)
	}
}

func TestHealthcheckURL(t *testing.T) {
	if got := healthcheckURL("8000"); got != "http://127.0.0.1:8000/healthz" {
		t.Fatalf("got %s", got)
	}
}
