package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// A stop lets a request already being served finish (a sale being saved), refuses new
// connections, and marks the server as draining so /readyz turns away the proxy.
func TestServeFinishesRequestsInFlightOnStop(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		io.WriteString(w, "saved")
	})}
	ctx, stop := context.WithCancel(context.Background())
	draining := new(atomic.Bool)
	served := make(chan error, 1)
	go func() { served <- serve(ctx, srv, ln, 5*time.Second, draining) }()

	url := "http://" + ln.Addr().String()
	answer := make(chan string, 1)
	go func() {
		res, err := http.Get(url)
		if err != nil {
			answer <- "error: " + err.Error()
			return
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		answer <- string(body)
	}()
	<-started
	stop()
	for !draining.Load() {
		time.Sleep(time.Millisecond)
	}
	// The listener is closed once Shutdown has begun: a new connection is refused.
	for deadline := time.Now().Add(2 * time.Second); ; {
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			break
		}
		conn.Close()
		if time.Now().After(deadline) {
			t.Fatal("new connections should be refused after a stop")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-served:
		t.Fatalf("serve returned (%v) before the request in flight finished", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	if got := <-answer; got != "saved" {
		t.Fatalf("the request in flight should finish, got %q", got)
	}
	if err := <-served; err != nil {
		t.Fatalf("a clean stop is not an error, got %v", err)
	}
}

// A request still running when the grace period ends is cut, and serve reports it.
func TestServeGivesUpAfterTheGracePeriod(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	})}
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serve(ctx, srv, ln, 50*time.Millisecond, new(atomic.Bool)) }()
	go http.Get("http://" + ln.Addr().String())
	<-started
	stop()
	select {
	case err := <-served:
		if err == nil {
			t.Fatal("cutting a request short should be reported")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve should give up after its grace period")
	}
}

// A server that cannot listen is an error at once.
func TestServeReturnsAListenError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	err = serve(context.Background(), &http.Server{}, ln, time.Second, new(atomic.Bool))
	if err == nil {
		t.Fatal("expected the listen error")
	}
}
