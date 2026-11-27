package router

import (
	"net/http"
	"net/http/httptest"
	"pharmacy/config"
	"pharmacy/internal/constant"
	"testing"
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

	r := httptest.NewRequest(http.MethodGet, "/user/logout", nil)
	r.Header.Set("Accept", "text/html")
	r.AddCookie(rec.Result().Cookies()[0])
	rec = httptest.NewRecorder()
	InitUserRouter(nil, nil).ServeHTTP(rec, r)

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
