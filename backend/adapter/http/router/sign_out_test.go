package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"pharmacy/adapter/http/middleware"
	"pharmacy/config"
	"pharmacy/internal/constant"
	"testing"
)

// sessionFiveCookie returns the cookie of a signed-in browser whose server-side session is 5.
func sessionFiveCookie(t *testing.T) *http.Cookie {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	s := config.LoadSession(r)
	config.StartSession(s)
	s.Values[constant.UserSessionKey] = 7
	s.Values[constant.SessionIDKey] = int64(5)
	rec := httptest.NewRecorder()
	if err := s.Save(r, rec); err != nil {
		t.Fatal(err)
	}
	return rec.Result().Cookies()[0]
}

// A link, an image or another site's page can't sign the user out: a GET ends nothing and goes
// to the app, and a POST without the app's CSRF token is refused.
func TestOnlyTheAppCanSignOut(t *testing.T) {
	sessions := &fakeSessions{}
	users := middleware.CSRFMiddleware(InitUserRouter(nil, sessions, nil))

	get := httptest.NewRequest(http.MethodGet, "/user/logout", nil)
	get.AddCookie(sessionFiveCookie(t))
	rec := httptest.NewRecorder()
	users.ServeHTTP(rec, get)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/app/" {
		t.Fatalf("GET sign-out should go to the app, got %d %q", rec.Code,
			rec.Header().Get("Location"))
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == config.SessionName {
			t.Fatal("GET sign-out must not touch the session cookie")
		}
	}

	post := httptest.NewRequest(http.MethodPost, "/user/logout", nil)
	post.AddCookie(sessionFiveCookie(t))
	rec = httptest.NewRecorder()
	users.ServeHTTP(rec, post)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST sign-out without a CSRF token should be refused, got %d", rec.Code)
	}
	if len(sessions.ended) != 0 {
		t.Fatalf("a refused sign-out must end nothing, ended %v", sessions.ended)
	}
}

// The app's own sign-out, with its token, ends the session.
func TestTheAppSignsOutWithItsToken(t *testing.T) {
	sessions := &fakeSessions{}
	users := middleware.CSRFMiddleware(InitUserRouter(nil, sessions, nil))
	stack := http.NewServeMux()
	stack.Handle("/user/", users)
	stack.Handle("/csrf-token", middleware.CSRFMiddleware(
		http.HandlerFunc(middleware.CSRFTokenHandler)))

	rec := httptest.NewRecorder()
	stack.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/csrf-token", nil))
	token := extractToken(t, rec.Body.String())
	var csrfCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name != config.SessionName {
			csrfCookie = c
		}
	}
	if csrfCookie == nil {
		t.Fatal("no CSRF cookie was set")
	}

	post := httptest.NewRequest(http.MethodPost, "/user/logout", nil)
	post.Header.Set("X-CSRF-Token", token)
	post.Header.Set("Accept", "application/json")
	post.AddCookie(csrfCookie)
	post.AddCookie(sessionFiveCookie(t))
	rec = httptest.NewRecorder()
	stack.ServeHTTP(rec, post)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/user/login" {
		t.Fatalf("sign-out should redirect to sign in, got %d %q %s", rec.Code,
			rec.Header().Get("Location"), rec.Body.String())
	}
	if len(sessions.ended) != 1 || sessions.ended[0] != 5 {
		t.Fatalf("want session 5 ended, got %v", sessions.ended)
	}
}

func extractToken(t *testing.T, body string) string {
	t.Helper()
	var got struct{ Token string }
	if err := json.Unmarshal([]byte(body), &got); err != nil || got.Token == "" {
		t.Fatalf("no CSRF token in %q (%v)", body, err)
	}
	return got.Token
}
