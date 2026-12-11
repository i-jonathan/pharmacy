package router

import (
	"context"
	"html/template"
	"net/http"
	"net/http/httptest"
	"pharmacy/config"
	"pharmacy/internal/constant"
	"pharmacy/model"
	"pharmacy/service"
	"strings"
	"testing"
	"time"
)

// Sign-out works with any cookie: one that ended at 03:00, or one saved before the end was stored
// (every open tab after the T-024 deploy). It must not go through sign-in and remember
// /user/logout as the page to return to, or the next sign-in signs the user straight out again.
func TestSignOutWithAnEndedSession(t *testing.T) {
	old := httptest.NewRequest(http.MethodGet, "/", nil)
	s := config.LoadSession(old)
	s.Values[constant.UserSessionKey] = 7 // no StartSession: no stored end
	rec := httptest.NewRecorder()
	if err := s.Save(old, rec); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest(http.MethodPost, "/user/logout", nil)
	r.Header.Set("Accept", "text/html")
	r.AddCookie(rec.Result().Cookies()[0])
	rec = httptest.NewRecorder()
	InitUserRouter(nil, nil, nil).ServeHTTP(rec, r)

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/user/login" {
		t.Fatalf("sign-out should redirect to sign in, got %d %q", rec.Code,
			rec.Header().Get("Location"))
	}
	var cleared *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == config.SessionName {
			cleared = c
		}
	}
	if cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("sign-out should clear the session cookie, got %+v", cleared)
	}
}

// fakeSessions records the server-side sessions sign-in starts and sign-out ends.
type fakeSessions struct {
	started []int
	ended   []int64
}

func (f *fakeSessions) StartSession(_ context.Context, userID int, _ time.Time) (int64, error) {
	f.started = append(f.started, userID)
	return 40 + int64(len(f.started)), nil
}

func (f *fakeSessions) EndSession(_ context.Context, sessionID int64) error {
	f.ended = append(f.ended, sessionID)
	return nil
}

// Sign-out ends its session on the server too, so a copy of the cookie stops working.
func TestSignOutEndsTheSessionOnTheServer(t *testing.T) {
	signIn := httptest.NewRequest(http.MethodGet, "/", nil)
	s := config.LoadSession(signIn)
	config.StartSession(s)
	s.Values[constant.UserSessionKey] = 7
	s.Values[constant.SessionIDKey] = int64(3)
	rec := httptest.NewRecorder()
	if err := s.Save(signIn, rec); err != nil {
		t.Fatal(err)
	}

	sessions := &fakeSessions{}
	r := httptest.NewRequest(http.MethodPost, "/user/logout", nil)
	r.AddCookie(rec.Result().Cookies()[0])
	InitUserRouter(nil, sessions, nil).ServeHTTP(httptest.NewRecorder(), r)
	if len(sessions.ended) != 1 || sessions.ended[0] != 3 {
		t.Fatalf("want session 3 ended, got %v", sessions.ended)
	}

	// Without a signed-in session there is nothing to end.
	r = httptest.NewRequest(http.MethodPost, "/user/logout", nil)
	InitUserRouter(nil, sessions, nil).ServeHTTP(httptest.NewRecorder(), r)
	if len(sessions.ended) != 1 {
		t.Fatal("a signed-out browser's sign-out must not end anyone's session")
	}
}

// Sign-in starts a clean session: values an older cookie carried (permissions, names) are
// dropped, and only the page to return to is kept for the answer.
func TestSignInStartsAFreshSession(t *testing.T) {
	old := httptest.NewRequest(http.MethodGet, "/", nil)
	s := config.LoadSession(old)
	config.StartSession(s)
	s.Values[constant.PermissionsSessionKey] = `{"admin:access":true}`
	s.Values[constant.SessionIDKey] = int64(9)
	s.Values["next"] = "/app/sales-history"
	rec := httptest.NewRecorder()
	if err := s.Save(old, rec); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest(http.MethodPost, "/user/login",
		strings.NewReader(`{"username":"ada","password":"calm river 47"}`))
	r.AddCookie(rec.Result().Cookies()[0])
	rec = httptest.NewRecorder()
	sessions := &fakeSessions{}
	InitUserRouter(signsInAda{}, sessions, nil).ServeHTTP(rec, r)
	if !strings.Contains(rec.Body.String(), "/app/sales-history") {
		t.Fatalf("sign-in should send the user back to the remembered page, got %s",
			rec.Body.String())
	}
	after := httptest.NewRequest(http.MethodGet, "/", nil)
	after.AddCookie(rec.Result().Cookies()[0])
	v := config.LoadSession(after).Values
	if v[constant.PermissionsSessionKey] != nil || v["next"] != nil ||
		v[constant.UserSessionKey] != 7 || v[constant.SessionIDKey] != int64(41) {
		t.Fatalf("want a fresh session for user 7 with server-side session 41, got %v", v)
	}
	if len(sessions.ended) != 1 || sessions.ended[0] != 9 {
		t.Fatalf("signing in over session 9 should end it on the server, got %v", sessions.ended)
	}
	if len(sessions.started) != 1 || sessions.started[0] != 7 {
		t.Fatalf("sign-in should start one server-side session for user 7, got %v",
			sessions.started)
	}
}

// signsInAda accepts any password for user 7.
type signsInAda struct{ service.UserService }

func (signsInAda) AuthenticateUser(_ context.Context, u *model.User, _ string) error {
	u.ID = 7
	return nil
}

// The sign-in page opens for a cookie without a server-side session (from before T-023) instead
// of bouncing through /app/ and back.
func TestSignInPageOpensForACookieWithoutASession(t *testing.T) {
	old := httptest.NewRequest(http.MethodGet, "/", nil)
	s := config.LoadSession(old)
	config.StartSession(s)
	s.Values[constant.UserSessionKey] = 7
	rec := httptest.NewRecorder()
	if err := s.Save(old, rec); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/user/login", nil)
	r.AddCookie(rec.Result().Cookies()[0])
	rec = httptest.NewRecorder()
	page := template.Must(template.New("login-v2.html").Parse("sign in"))
	InitUserRouter(nil, nil, page).ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("want the sign-in page, got %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

// locksOut refuses every sign-in as locked for 14 minutes and 2 seconds more.
type locksOut struct{}

func (locksOut) AuthenticateUser(_ context.Context, _ *model.User, _ string) error {
	now := time.Now()
	return &service.LockedOutError{Until: now.Add(14*time.Minute + 2*time.Second), Now: now}
}

// A locked sign-in is 429 with code locked_out, the seconds to wait and a message in minutes.
func TestALockedSignInIsTooManyRequests(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/user/login",
		strings.NewReader(`{"username":"ada","password":"calm river 47"}`))
	rec := httptest.NewRecorder()
	InitUserRouter(locksOut{}, &fakeSessions{}, nil).ServeHTTP(rec, r)

	body := rec.Body.String()
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "842" ||
		!strings.Contains(body, `"code":"locked_out"`) ||
		!strings.Contains(body, `"retry_after_seconds":842`) ||
		!strings.Contains(body, "Try again in 15 minutes.") {
		t.Fatalf("want 429 locked_out, got %d %q %s", rec.Code, rec.Header().Get("Retry-After"),
			body)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("a locked sign-in must not start a session")
	}
}
