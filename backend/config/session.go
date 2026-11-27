package config

import (
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/sessions"
)

// SessionName is the name of the session cookie.
const SessionName = "session"

// sessionExpiresKey holds, in the session, the unix time it stops working. The browser drops the
// cookie then, but the cookie is only signed, so a copy of it would keep working; the server checks
// this too.
const sessionExpiresKey = "expires_at"

// sessionCodecMaxAge is how old a saved session cookie may be before the server refuses to decode
// it. Every session ends at the 03:00 after it was saved, which is never more than 24 h away, so
// this only backs up the stored expiry.
const sessionCodecMaxAge = 24 * 60 * 60

// sessionNow is the session clock; a var so tests can move it.
var sessionNow = time.Now

// SessionExpiry is when a session cookie saved at now stops working: the next 03:00.
func SessionExpiry(now time.Time) time.Time {
	expiry := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, now.Location())
	if !now.Before(expiry) {
		expiry = expiry.Add(24 * time.Hour)
	}
	return expiry
}

// cookieMaxAge is the cookie's Max-Age in whole seconds until expiry, rounded up and at least 1:
// 0 would make a cookie that only ends when the browser closes.
func cookieMaxAge(now, expiry time.Time) int {
	left := expiry.Sub(now)
	seconds := int(left / time.Second)
	if left%time.Second > 0 {
		seconds++
	}
	return max(seconds, 1)
}

// RequestIsHTTPS reports whether the browser reached the app over HTTPS: directly over TLS, or
// through a proxy that says so in X-Forwarded-Proto (see docs/deployment.md).
func RequestIsHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// newSessionStore builds the session store for one request. The cookie is Secure when the
// request came over HTTPS, so plain HTTP on the shop's own network keeps working.
func newSessionStore(r *http.Request) *sessions.CookieStore {
	now := sessionNow()
	s := sessions.NewCookieStore([]byte(Conf.SessionSecret))
	s.MaxAge(sessionCodecMaxAge)
	s.Options = &sessions.Options{
		Path:     "/",
		MaxAge:   cookieMaxAge(now, SessionExpiry(now)),
		HttpOnly: true,
		Secure:   r != nil && RequestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	}
	return s
}

// NewSessionStore is the store without a request; it never marks the cookie Secure.
//
// Deprecated: use LoadSession, which also enforces the session's end.
func NewSessionStore() *sessions.CookieStore {
	return newSessionStore(nil)
}

// LoadSession returns the request's session. A session that cannot be decoded, has passed its
// stored expiry, or has none (saved before the expiry was stored) comes back empty and new, so
// every reader sees an ended session as signed out.
func LoadSession(r *http.Request) *sessions.Session {
	store := newSessionStore(r)
	session, err := store.Get(r, SessionName)
	if err != nil || session == nil {
		session, _ = store.New(r, SessionName)
		session.Values = map[any]any{}
		session.IsNew = true
		return session
	}
	if session.IsNew {
		return session
	}
	expires, ok := session.Values[sessionExpiresKey].(int64)
	if !ok || !sessionNow().Before(time.Unix(expires, 0)) {
		for k := range session.Values {
			delete(session.Values, k)
		}
		session.IsNew = true
	}
	return session
}

// StartSession stamps a session being signed in with when it ends: the next 03:00.
func StartSession(session *sessions.Session) {
	session.Values[sessionExpiresKey] = SessionExpiry(sessionNow()).Unix()
}
