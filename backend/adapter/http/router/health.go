package router

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Pinger is what readiness asks: the database pool (*sqlx.DB) meets it.
type Pinger interface {
	PingContext(ctx context.Context) error
}

const (
	readyPingTimeout = 2 * time.Second
	// readyFresh is how long one ping's answer serves every /readyz.
	readyFresh = time.Second
)

// readiness pings the database for /readyz one call at a time and shares the answer for
// readyFresh: the URL is open to anyone, and a ping per call could take a connection each and use
// up Postgres's, stopping sales.
type readiness struct {
	db Pinger
	mu sync.Mutex
	at time.Time
	ok bool
}

func (r *readiness) check(ctx context.Context) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.at.IsZero() && time.Since(r.at) < readyFresh {
		return r.ok
	}
	ping, cancel := context.WithTimeout(context.WithoutCancel(ctx), readyPingTimeout)
	defer cancel()
	err := r.db.PingContext(ping)
	if err != nil {
		log.Printf("readyz: database: %v", err)
	}
	r.at, r.ok = time.Now(), err == nil
	return r.ok
}

// HealthHandler serves /healthz (the process answers) and /readyz (it can reach the database
// and isn't shutting down). Both are open to anyone who can reach the server, so they say only
// ok or unavailable; why goes to the log. main mounts them outside the middleware stack: no
// session or CSRF, and a pinger's requests don't fill the log.
func HealthHandler(db Pinger, draining *atomic.Bool) http.Handler {
	ready := &readiness{db: db}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeHealth(w, true)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if draining.Load() {
			writeHealth(w, false)
			return
		}
		writeHealth(w, ready.check(r.Context()))
	})
	return mux
}

func writeHealth(w http.ResponseWriter, ok bool) {
	status, code := "ok", http.StatusOK
	if !ok {
		status, code = "unavailable", http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"status": status})
}
