package router

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync/atomic"
	"time"
)

// Pinger is what readiness asks: the database pool (*sqlx.DB) meets it.
type Pinger interface {
	PingContext(ctx context.Context) error
}

const readyPingTimeout = 2 * time.Second

// HealthHandler serves /healthz (the process answers) and /readyz (it can reach the database
// and isn't shutting down). Both are open to anyone who can reach the server, so they say only
// ok or unavailable; why goes to the log. main mounts them outside the middleware stack: no
// session or CSRF, and a pinger's requests don't fill the log.
func HealthHandler(db Pinger, draining *atomic.Bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeHealth(w, true)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if draining.Load() {
			writeHealth(w, false)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), readyPingTimeout)
		defer cancel()
		if err := db.PingContext(ctx); err != nil {
			log.Printf("readyz: database: %v", err)
			writeHealth(w, false)
			return
		}
		writeHealth(w, true)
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
