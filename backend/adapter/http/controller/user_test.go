package controller

import (
	"net/http"
	"net/http/httptest"
	"pharmacy/config"
	"testing"
)

// A cookie the server can no longer read (older than 25 h, old secret, tampered) still signs out.
func TestLogoutWithAnUnreadableCookie(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/user/logout", nil)
	r.AddCookie(&http.Cookie{Name: config.SessionName, Value: "not-a-session"})
	rec := httptest.NewRecorder()
	(&userController{}).LogoutHandler(rec, r)

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/user/login" {
		t.Fatalf("sign-out should redirect to sign in, got %d %q", rec.Code,
			rec.Header().Get("Location"))
	}
	cleared := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == config.SessionName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("sign-out should clear the session cookie")
	}
}
