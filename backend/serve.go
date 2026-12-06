package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// Server timeouts (T-027). The write timeout leaves room for a big PDF or report on a slow shop
// machine; gorilla/websocket clears these deadlines when /ws upgrades, so live counts aren't cut.
const (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 2 * time.Minute
	idleTimeout       = 2 * time.Minute
	// shutdownGrace is how long a stop waits for requests in flight; compose.yml's
	// stop_grace_period (30 s) must stay longer than it plus closing the sockets (1 s, CloseAll)
	// and the backup stop (backupStopGrace).
	shutdownGrace = 20 * time.Second
	// backupStopGrace is how long the stop then waits for a cancelled backup to save its end.
	backupStopGrace = 5 * time.Second
)

// serve serves srv on ln until ctx ends (a stop signal), then shuts down gracefully: it marks
// the server draining (a /readyz already on its way answers 503; new connections are refused
// from here on), stops accepting connections and waits up to grace
// for the requests in flight, such as a sale being saved, to finish. A failure to serve returns
// at once. A request cut off at the end of grace is reported as an error.
func serve(
	ctx context.Context, srv *http.Server, ln net.Listener, grace time.Duration,
	draining *atomic.Bool,
) error {
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}

	draining.Store(true)
	log.Println("Stopping: finishing the requests in progress...")
	shutdown, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	err := srv.Shutdown(shutdown)
	if err != nil {
		srv.Close()
		err = fmt.Errorf("requests still running after %s were cut off: %w", grace, err)
	}
	if served := <-served; !errors.Is(served, http.ErrServerClosed) {
		err = errors.Join(err, served)
	}
	return err
}
