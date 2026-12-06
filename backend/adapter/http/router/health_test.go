package router

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakePinger struct{ err error }

func (p fakePinger) PingContext(context.Context) error { return p.err }

func healthRequest(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestHealthz(t *testing.T) {
	// Liveness never asks the database: a database outage is /readyz's to report.
	h := HealthHandler(fakePinger{err: errors.New("down")}, new(atomic.Bool))
	rec := healthRequest(t, h, http.MethodGet, "/healthz")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"status":"ok"}` {
		t.Fatalf("body = %s", got)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

func TestReadyz(t *testing.T) {
	tests := []struct {
		name     string
		pingErr  error
		draining bool
		want     int
		body     string
	}{
		{"database reachable", nil, false, http.StatusOK, `{"status":"ok"}`},
		{"database down", errors.New("dial tcp 10.0.0.5:5432: refused"), false,
			http.StatusServiceUnavailable, `{"status":"unavailable"}`},
		{"shutting down", nil, true, http.StatusServiceUnavailable, `{"status":"unavailable"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			draining := new(atomic.Bool)
			draining.Store(tt.draining)
			rec := healthRequest(t, HealthHandler(fakePinger{err: tt.pingErr}, draining),
				http.MethodGet, "/readyz")
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.body {
				t.Fatalf("body = %s, want %s", got, tt.body)
			}
		})
	}
}

func TestHealthAllowsHeadButNotPost(t *testing.T) {
	h := HealthHandler(fakePinger{}, new(atomic.Bool))
	if rec := healthRequest(t, h, http.MethodHead, "/healthz"); rec.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200", rec.Code)
	}
	rec := healthRequest(t, h, http.MethodPost, "/readyz")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
}

type countingPinger struct{ pings atomic.Int32 }

func (p *countingPinger) PingContext(context.Context) error {
	p.pings.Add(1)
	time.Sleep(10 * time.Millisecond)
	return nil
}

// /readyz is open to anyone: a flood of calls shares one database ping instead of taking a
// connection each, which could use up Postgres's connections and stop sales.
func TestReadyzSharesOnePing(t *testing.T) {
	db := new(countingPinger)
	h := HealthHandler(db, new(atomic.Bool))
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := healthRequest(t, h, http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
				t.Errorf("status = %d", rec.Code)
			}
		}()
	}
	wg.Wait()
	if n := db.pings.Load(); n != 1 {
		t.Fatalf("expected one ping for the burst, got %d", n)
	}
}
