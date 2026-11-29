package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"pharmacy/adapter/websocket"
	"pharmacy/config"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"strings"
	"testing"
	"time"

	gws "github.com/gorilla/websocket"
)

// signedInCookie returns the session cookie the login handler would set for a user.
func signedInCookie(t *testing.T) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	session := config.LoadSession(req)
	config.StartSession(session)
	session.Values[constant.UserSessionKey] = 7
	session.Values[constant.SessionIDKey] = int64(1)
	if err := session.Save(req, rec); err != nil {
		t.Fatal(err)
	}
	c := rec.Result().Cookies()[0]
	return c.Name + "=" + c.Value
}

// userSeven is the access service for a server whose only user is 7, with session 1 open.
type userSeven struct{}

func (userSeven) Access(_ context.Context, id int, sid int64) (types.UserAccess, bool, error) {
	return types.UserAccess{UserID: id, Permissions: map[string]bool{}}, id == 7 && sid == 1, nil
}

// dialLiveCount opens the stock-taking socket the way the browser does, returning the
// connection (nil when refused) and the handshake status.
func dialLiveCount(
	t *testing.T,
	srv *httptest.Server,
	query, cookie, origin string,
) (*gws.Conn, int) {
	t.Helper()
	return dial(t, srv, query, "", cookie, origin)
}

// dialLiveCountAs dials stock taking 1 with the given Host header ("" for the server's own).
func dialLiveCountAs(
	t *testing.T,
	srv *httptest.Server,
	host, cookie, origin string,
) (*gws.Conn, int) {
	t.Helper()
	return dial(t, srv, "stockTakingId=1", host, cookie, origin)
}

func dial(t *testing.T, srv *httptest.Server, query, host, cookie, origin string) (*gws.Conn, int) {
	t.Helper()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?" + query
	header := http.Header{}
	if host != "" {
		header.Set("Host", host)
	}
	if cookie != "" {
		header.Set("Cookie", cookie)
	}
	if origin != "" {
		header.Set("Origin", origin)
	}
	conn, resp, err := gws.DefaultDialer.Dial(url, header)
	if err == nil {
		t.Cleanup(func() { conn.Close() })
		return conn, resp.StatusCode
	}
	if resp == nil {
		t.Fatalf("dial failed without a response: %v", err)
	}
	return nil, resp.StatusCode
}

func liveCountServer(t *testing.T) (*httptest.Server, *websocket.Hub) {
	t.Helper()
	hub := websocket.StartHub()
	srv := httptest.NewServer(InitWebSocketRouter(hub, userSeven{}))
	t.Cleanup(srv.Close)
	return srv, hub
}

func TestLiveCountSocketNeedsASession(t *testing.T) {
	srv, _ := liveCountServer(t)
	conn, status := dialLiveCount(t, srv, "stockTakingId=1", "", srv.URL)
	if conn != nil || status != http.StatusUnauthorized {
		t.Fatalf("a signed-out handshake should get 401 and no socket, got %d", status)
	}
}

func TestLiveCountSocketDeliversUpdatesToASignedInUser(t *testing.T) {
	srv, hub := liveCountServer(t)
	conn, status := dialLiveCount(t, srv, "stockTakingId=4", signedInCookie(t), srv.URL)
	if conn == nil {
		t.Fatalf("a signed-in same-origin handshake should upgrade, got %d", status)
	}
	// The hub registers the client asynchronously; keep broadcasting until one arrives.
	got := make(chan websocket.Message, 1)
	go func() {
		var m websocket.Message
		if conn.ReadJSON(&m) == nil {
			got <- m
		}
	}()
	deadline := time.After(2 * time.Second)
	for {
		hub.BroadcastStockTakingComplete(4)
		select {
		case m := <-got:
			if m.Type != websocket.StockTakingComplete || m.StockTakingID != 4 {
				t.Fatalf("unexpected message %+v", m)
			}
			return
		case <-deadline:
			t.Fatal("no message arrived")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Once the socket trusts the session cookie, another site the cashier visits must not be able to
// open it with that cookie, even when the shop's server is on localhost (the old check let any
// origin in when the Host named localhost).
func TestLiveCountSocketRefusesAnotherOrigin(t *testing.T) {
	srv, _ := liveCountServer(t)
	port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	for _, host := range []string{"", "localhost:" + port} {
		for _, origin := range []string{"https://evil.example", "http://localhost:5173"} {
			conn, status := dialLiveCountAs(t, srv, host, signedInCookie(t), origin)
			if conn != nil || status != http.StatusForbidden {
				t.Fatalf("host %q origin %s should be refused with 403, got %d", host, origin,
					status)
			}
		}
	}
}

func TestLiveCountSocketNeedsAStockTakingID(t *testing.T) {
	srv, _ := liveCountServer(t)
	for _, q := range []string{"", "stockTakingId=abc", "stockTakingId=0", "stockTakingId=-3"} {
		conn, status := dialLiveCount(t, srv, q, signedInCookie(t), srv.URL)
		if conn != nil || status != http.StatusBadRequest {
			t.Fatalf("query %q should be refused with 400, got %d", q, status)
		}
	}
}
