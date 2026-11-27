package middleware

import (
	"net/http"
	"net/http/httptest"
	"pharmacy/config"
	"pharmacy/internal/constant"
	"strings"
	"testing"
)

func TestAuthMiddlewareWithoutASession(t *testing.T) {
	reached := false
	h := AuthMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached = true
	}))

	// A page load goes to the sign-in page.
	page := httptest.NewRequest(http.MethodGet, "/app/stock-adjustments", nil)
	page.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, page)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/user/login" {
		t.Fatalf("a page load should redirect to sign in, got %d %q", rec.Code,
			rec.Header().Get("Location"))
	}

	// A call from the app gets 401 with a message: following the redirect would hand the
	// caller a 200 login page, which it would take for success.
	api := httptest.NewRequest(http.MethodPost, "/inventory/stock-adjustments", nil)
	api.Header.Set("Accept", "*/*")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, api)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "sign in") {
		t.Fatalf("an API call should get 401 with a message, got %d %s", rec.Code,
			rec.Body.String())
	}
	if strings.Contains(strings.Join(rec.Header().Values("Set-Cookie"), ";"), "session") {
		t.Fatal("an API call must not save itself as the page to return to after sign-in")
	}
	if reached {
		t.Fatal("the handler must not run without a session")
	}
}

// The app shows the server's message, so a refused API call says why in JSON; a page load keeps
// the plain refusal.
func TestRequirePermissionsRefusalSaysWhy(t *testing.T) {
	h := RequirePermissions(constant.RequireAllPermissions, "stock:adjust")(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Fatal("the handler must not run without the permission")
		}),
	)
	api := httptest.NewRequest(http.MethodPost, "/inventory/stock-adjustments", nil)
	api.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, api)
	if rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Header().Get("Content-Type"), "application/json") ||
		!strings.Contains(rec.Body.String(), "permission") {
		t.Fatalf("an API call should get a JSON 403 that mentions permission, got %d %q %s",
			rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

// The SPA retries a request once when the CSRF refusal carries code csrf_failed.
func TestCSRFRefusalOfAnAPICallCarriesItsCode(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/inventory/stock-adjustments", nil)
	rec := httptest.NewRecorder()
	csrfErrorHandler(rec, req)
	if rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Body.String(), `"code":"csrf_failed"`) {
		t.Fatalf(
			"expected a JSON 403 with code csrf_failed, got %d %s",
			rec.Code,
			rec.Body.String(),
		)
	}
}

// sessionCookie signs in user 7 with perms at the session clock's now and returns the cookie.
func sessionCookie(t *testing.T, perms string, start bool) *http.Cookie {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://shop.test/", nil)
	s := config.LoadSession(r)
	if start {
		config.StartSession(s)
	}
	s.Values[constant.UserSessionKey] = 7
	s.Values[constant.PermissionsSessionKey] = perms
	rec := httptest.NewRecorder()
	if err := s.Save(r, rec); err != nil {
		t.Fatal(err)
	}
	return rec.Result().Cookies()[0]
}

func TestEndedSessionIsSignedOut(t *testing.T) {
	ended := sessionCookie(t, `{"stock:adjust":true}`, false) // saved before T-024: no stored end
	reached := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })

	api := httptest.NewRequest(http.MethodPost, "/inventory/stock-adjustments", nil)
	api.AddCookie(ended)
	rec := httptest.NewRecorder()
	AuthMiddleware(next).ServeHTTP(rec, api)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("an ended session should get 401, got %d", rec.Code)
	}

	page := httptest.NewRequest(http.MethodGet, "/app/sales", nil)
	page.Header.Set("Accept", "text/html")
	page.AddCookie(ended)
	rec = httptest.NewRecorder()
	AuthMiddleware(next).ServeHTTP(rec, page)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("a page load with an ended session should go to sign in, got %d", rec.Code)
	}

	perm := httptest.NewRequest(http.MethodPost, "/inventory/stock-adjustments", nil)
	perm.AddCookie(ended)
	rec = httptest.NewRecorder()
	RequirePermissions(constant.RequireAllPermissions, "stock:adjust")(next).ServeHTTP(rec, perm)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("an ended session's permissions must not count, got %d", rec.Code)
	}
	if reached {
		t.Fatal("the handler must not run for an ended session")
	}
}

func TestLiveSessionStillPasses(t *testing.T) {
	live := sessionCookie(t, `{"stock:adjust":true}`, true)
	reached := 0
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ })
	h := AuthMiddleware(RequirePermissions(constant.RequireAllPermissions, "stock:adjust")(next))
	r := httptest.NewRequest(http.MethodPost, "/inventory/stock-adjustments", nil)
	r.AddCookie(live)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if reached != 1 {
		t.Fatalf("a live session with the permission should pass, got %d", rec.Code)
	}
}

// The redirect to sign in remembers the page in a session sign-in can still read.
func TestSignedOutRedirectRemembersThePage(t *testing.T) {
	page := httptest.NewRequest(http.MethodGet, "/app/sales/history", nil)
	page.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	AuthMiddleware(http.NotFoundHandler()).ServeHTTP(rec, page)

	login := httptest.NewRequest(http.MethodPost, "/user/login", nil)
	for _, c := range rec.Result().Cookies() {
		login.AddCookie(c)
	}
	if got := config.LoadSession(login).Values["next"]; got != "/app/sales/history" {
		t.Fatalf("sign-in should find next = /app/sales/history, got %v", got)
	}
}

// csrfCookie fetches a CSRF token through the middleware and returns the cookie it sets.
func csrfCookie(t *testing.T, forwardedProto string) *http.Cookie {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://shop.test/csrf-token", nil)
	if forwardedProto != "" {
		r.Header.Set("X-Forwarded-Proto", forwardedProto)
	}
	rec := httptest.NewRecorder()
	CSRFMiddleware(http.HandlerFunc(CSRFTokenHandler)).ServeHTTP(rec, r)
	for _, c := range rec.Result().Cookies() {
		if strings.HasPrefix(c.Name, "_gorilla_csrf") {
			return c
		}
	}
	t.Fatalf("no CSRF cookie was set (status %d)", rec.Code)
	return nil
}

func TestCSRFCookieIsSecureOnlyOverHTTPS(t *testing.T) {
	if csrfCookie(t, "").Secure {
		t.Error("over plain HTTP the CSRF cookie must not be Secure, or the shop LAN can't save")
	}
	if !csrfCookie(t, "https").Secure {
		t.Error("behind an HTTPS proxy the CSRF cookie must be Secure")
	}
}
