package config

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSessionExpiryIsTheNext3AM(t *testing.T) {
	lagos := time.FixedZone("WAT", 3600)
	cases := []struct{ now, want time.Time }{
		{
			time.Date(2026, 11, 26, 2, 59, 0, 0, lagos),
			time.Date(2026, 11, 26, 3, 0, 0, 0, lagos),
		},
		{
			time.Date(2026, 11, 26, 3, 0, 0, 0, lagos),
			time.Date(2026, 11, 27, 3, 0, 0, 0, lagos),
		},
		{
			time.Date(2026, 12, 31, 22, 0, 0, 0, lagos),
			time.Date(2027, 1, 1, 3, 0, 0, 0, lagos),
		},
	}
	for _, c := range cases {
		if got := SessionExpiry(c.now); !got.Equal(c.want) {
			t.Errorf("SessionExpiry(%v) = %v, want %v", c.now, got, c.want)
		}
	}
}

func TestCookieMaxAgeRoundsUpAndIsNeverZero(t *testing.T) {
	now := time.Date(2026, 11, 26, 2, 59, 59, 600_000_000, time.UTC)
	cases := []struct {
		expiry time.Time
		want   int
	}{
		{now.Add(400 * time.Millisecond), 1},
		{now.Add(10 * time.Second), 10},
		{now.Add(10*time.Second + time.Millisecond), 11},
		{now, 1},
	}
	for _, c := range cases {
		if got := cookieMaxAge(now, c.expiry); got != c.want {
			t.Errorf("cookieMaxAge(%v left) = %d, want %d", c.expiry.Sub(now), got, c.want)
		}
	}
}

func TestRequestIsHTTPS(t *testing.T) {
	plain := httptest.NewRequest(http.MethodGet, "http://shop.test/", nil)
	if RequestIsHTTPS(plain) {
		t.Error("a plain HTTP request is not HTTPS")
	}
	tls := httptest.NewRequest(http.MethodGet, "https://shop.test/", nil)
	if !RequestIsHTTPS(tls) {
		t.Error("a TLS request is HTTPS")
	}
	cases := map[string]bool{
		"https": true, "HTTPS": true, "http": false, "": false,
		// A chain of proxies sends a list, in no order every proxy agrees on.
		"https, http": true, "http, https": true, " https ": true, "http, http": false,
	}
	for proto, want := range cases {
		r := httptest.NewRequest(http.MethodGet, "http://shop.test/", nil)
		r.Header.Set("X-Forwarded-Proto", proto)
		if got := RequestIsHTTPS(r); got != want {
			t.Errorf("X-Forwarded-Proto %q: RequestIsHTTPS = %v, want %v", proto, got, want)
		}
	}
}

// savedCookie signs in on r and returns the session cookie the response sets.
func savedCookie(t *testing.T, r *http.Request) *http.Cookie {
	t.Helper()
	session := LoadSession(r)
	StartSession(session)
	session.Values["user"] = 7
	rec := httptest.NewRecorder()
	if err := session.Save(r, rec); err != nil {
		t.Fatal(err)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionName {
			return c
		}
	}
	t.Fatal("no session cookie was set")
	return nil
}

func TestSessionCookieAttributes(t *testing.T) {
	plain := savedCookie(t, httptest.NewRequest(http.MethodGet, "http://shop.test/", nil))
	if plain.Secure {
		t.Error("a cookie set over plain HTTP must not be Secure, or the shop LAN can't sign in")
	}
	if plain.SameSite != http.SameSiteLaxMode || !plain.HttpOnly || plain.Path != "/" {
		t.Errorf("want SameSite=Lax, HttpOnly, Path=/; got %v %v %q",
			plain.SameSite, plain.HttpOnly, plain.Path)
	}
	if plain.MaxAge < 1 {
		t.Errorf("MaxAge must be at least 1, got %d", plain.MaxAge)
	}

	proxied := httptest.NewRequest(http.MethodGet, "http://shop.test/", nil)
	proxied.Header.Set("X-Forwarded-Proto", "https")
	if !savedCookie(t, proxied).Secure {
		t.Error("a cookie set behind an HTTPS proxy must be Secure")
	}
	if !savedCookie(t, httptest.NewRequest(http.MethodGet, "https://shop.test/", nil)).Secure {
		t.Error("a cookie set over TLS must be Secure")
	}
}

// withNow fixes the session clock for one test.
func withNow(t *testing.T, at time.Time) {
	t.Helper()
	old := sessionNow
	sessionNow = func() time.Time { return at }
	t.Cleanup(func() { sessionNow = old })
}

func requestWith(c *http.Cookie) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://shop.test/app/", nil)
	r.AddCookie(c)
	return r
}

func TestSessionEndsAtTheNext3AMOnTheServer(t *testing.T) {
	signIn := time.Date(2026, 11, 26, 10, 0, 0, 0, time.Local)
	withNow(t, signIn)
	cookie := savedCookie(t, httptest.NewRequest(http.MethodGet, "http://shop.test/", nil))

	// 02:00 the next night: 16 h after sign-in, still before 03:00, so still signed in.
	withNow(t, time.Date(2026, 11, 27, 2, 0, 0, 0, time.Local))
	if got := LoadSession(requestWith(cookie)).Values["user"]; got != 7 {
		t.Fatalf("a session before its 03:00 must still load, got user %v", got)
	}

	// 03:00: the browser should have dropped it, and a copy of it no longer works.
	withNow(t, time.Date(2026, 11, 27, 3, 0, 0, 0, time.Local))
	s := LoadSession(requestWith(cookie))
	if len(s.Values) != 0 || !s.IsNew {
		t.Fatalf("a session at or after its 03:00 must load empty, got %v", s.Values)
	}
}

func TestSessionWithoutStoredExpiryHasEnded(t *testing.T) {
	// A cookie saved before the expiry was stored (before T-024): signed, but no expires_at.
	r := httptest.NewRequest(http.MethodGet, "http://shop.test/", nil)
	old := LoadSession(r)
	old.Values["user"] = 7
	rec := httptest.NewRecorder()
	if err := old.Save(r, rec); err != nil {
		t.Fatal(err)
	}
	s := LoadSession(requestWith(rec.Result().Cookies()[0]))
	if len(s.Values) != 0 {
		t.Fatalf("a session without a stored expiry must load empty, got %v", s.Values)
	}
}

// On a daylight-saving change the next day's 03:00 is 23 or 25 hours away, not 24.
func TestSessionExpiryAcrossADaylightSavingChange(t *testing.T) {
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Skip("no time zone data:", err)
	}
	// Clocks go back at 02:00 BST on Sunday 25 October 2026.
	signIn := time.Date(2026, 10, 24, 3, 30, 0, 0, london)
	want := time.Date(2026, 10, 25, 3, 0, 0, 0, london)
	if got := SessionExpiry(signIn); !got.Equal(want) {
		t.Fatalf("SessionExpiry(%v) = %v, want %v", signIn, got, want)
	}
	if left := want.Sub(signIn); left > sessionCodecMaxAge*time.Second {
		t.Fatalf("a session %v long outlives the codec max age", left)
	}
}

// The signed-out redirect saves the page to return to; sign-in must still find it.
func TestSignedOutSessionKeepsItsValuesUntilItEnds(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://shop.test/", nil)
	s := LoadSession(r)
	StartSession(s)
	s.Values["next"] = "/app/sales"
	rec := httptest.NewRecorder()
	if err := s.Save(r, rec); err != nil {
		t.Fatal(err)
	}
	loaded := LoadSession(requestWith(rec.Result().Cookies()[0]))
	if got := loaded.Values["next"]; got != "/app/sales" {
		t.Fatalf("next = %v, want /app/sales", got)
	}
}

func TestUndecodableCookieLoadsEmpty(t *testing.T) {
	s := LoadSession(requestWith(&http.Cookie{Name: SessionName, Value: "not-a-session"}))
	if s == nil || len(s.Values) != 0 || !s.IsNew {
		t.Fatalf("an undecodable cookie must load as a new, empty session, got %+v", s)
	}
}

// The cookie's Max-Age and the stored end come from one clock reading, so a sign-in on the stroke
// of 03:00 can't get a 1 s cookie that the server would accept for a day.
func TestStartSessionSetsMaxAgeFromTheSameReading(t *testing.T) {
	readings := []time.Time{
		time.Date(2026, 11, 27, 2, 59, 59, 999_500_000, time.Local), // LoadSession
		time.Date(2026, 11, 27, 3, 0, 0, 100_000, time.Local),       // StartSession
	}
	old := sessionNow
	sessionNow = func() time.Time {
		at := readings[0]
		if len(readings) > 1 {
			readings = readings[1:]
		}
		return at
	}
	t.Cleanup(func() { sessionNow = old })

	s := LoadSession(httptest.NewRequest(http.MethodGet, "http://shop.test/", nil))
	StartSession(s)
	if s.Options.MaxAge < 23*60*60 {
		t.Fatalf("Max-Age %d s disagrees with the stored end (tomorrow's 03:00)", s.Options.MaxAge)
	}
}
