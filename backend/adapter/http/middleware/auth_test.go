package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"pharmacy/config"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"strings"
	"testing"
)

func TestAuthMiddlewareWithoutASession(t *testing.T) {
	reached := false
	h := Auth(cashier())(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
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

// fakeAccess serves user 7's access for the open sessions, or a failure.
type fakeAccess struct {
	access types.UserAccess
	open   map[int64]bool
	err    error
}

func (f *fakeAccess) Access(
	_ context.Context, userID int, sessionID int64,
) (types.UserAccess, bool, error) {
	if f.err != nil {
		return types.UserAccess{}, false, f.err
	}
	return f.access, f.open[sessionID] && userID == f.access.UserID, nil
}

// cashier is user 7 with session 1 open.
func cashier(perms ...string) *fakeAccess {
	p := map[string]bool{}
	for _, k := range perms {
		p[k] = true
	}
	return &fakeAccess{
		access: types.UserAccess{UserID: 7, Username: "ada", RoleName: "Cashier", Permissions: p},
		open:   map[int64]bool{1: true},
	}
}

// sessionCookie signs in user 7 with server-side session id (nil: a cookie from before sessions
// were stored on the server) at the session clock's now and returns the cookie.
func sessionCookie(t *testing.T, id any, start bool) *http.Cookie {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://shop.test/", nil)
	s := config.LoadSession(r)
	if start {
		config.StartSession(s)
	}
	s.Values[constant.UserSessionKey] = 7
	if id != nil {
		s.Values[constant.SessionIDKey] = id
	}
	rec := httptest.NewRecorder()
	if err := s.Save(r, rec); err != nil {
		t.Fatal(err)
	}
	return rec.Result().Cookies()[0]
}

// call sends an API call (or, with page, a page load) with cookie through Auth on access and
// RequirePermissions for perm (none when ""), returning the response and whether the handler ran.
func call(
	t *testing.T, access AccessSource, cookie *http.Cookie, perm string, page bool,
) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	reached := false
	var next http.Handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached = true
	})
	if perm != "" {
		next = RequirePermissions(constant.RequireAllPermissions, perm)(next)
	}
	r := httptest.NewRequest(http.MethodPost, "/inventory/stock-adjustments", nil)
	if page {
		r = httptest.NewRequest(http.MethodGet, "/app/sales", nil)
		r.Header.Set("Accept", "text/html")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	Auth(access)(next).ServeHTTP(rec, r)
	return rec, reached
}

func TestEndedSessionIsSignedOut(t *testing.T) {
	ended := sessionCookie(t, int64(1), false) // saved before T-024: no stored end
	access := cashier("stock:adjust")

	if rec, reached := call(t, access, ended, "stock:adjust", false); rec.Code !=
		http.StatusUnauthorized || reached {
		t.Fatalf("an ended session should get 401, got %d (handler ran: %v)", rec.Code, reached)
	}
	if rec, _ := call(t, access, ended, "", true); rec.Code != http.StatusSeeOther {
		t.Fatalf("a page load with an ended session should go to sign in, got %d", rec.Code)
	}
}

func TestLiveSessionStillPasses(t *testing.T) {
	if rec, reached := call(t, cashier("stock:adjust"), sessionCookie(t, int64(1), true),
		"stock:adjust", false); !reached {
		t.Fatalf("a live session with the permission should pass, got %d", rec.Code)
	}
}

// A cookie from before sessions were kept on the server has no session id: there is nothing to
// end it with, so it is signed out (once, at the deploy).
func TestCookieWithoutASessionIDIsSignedOut(t *testing.T) {
	if rec, reached := call(t, cashier(), sessionCookie(t, nil, true), "", false); rec.Code !=
		http.StatusUnauthorized || reached {
		t.Fatalf("a cookie without a session id should get 401, got %d", rec.Code)
	}
}

// Permissions come from the access service, not the cookie, so taking one away applies on the
// user's next request, and giving one applies without signing in again.
func TestPermissionChangesApplyOnTheNextRequest(t *testing.T) {
	cookie := sessionCookie(t, int64(1), true)
	access := cashier("stock:adjust")
	if _, reached := call(t, access, cookie, "stock:adjust", false); !reached {
		t.Fatal("the cashier has the permission at first")
	}

	delete(access.access.Permissions, "stock:adjust")
	rec, reached := call(t, access, cookie, "stock:adjust", false)
	if reached || rec.Code != http.StatusForbidden {
		t.Fatalf("a removed permission must be refused at once, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "sign in again") {
		t.Fatalf("signing in again no longer changes anything: %s", rec.Body.String())
	}

	access.access.Permissions["stock:adjust"] = true
	if _, reached := call(t, access, cookie, "stock:adjust", false); !reached {
		t.Fatal("a given permission must work without signing in again")
	}
}

// Signing out, an admin's sign-out-everywhere or a password reset ends the session on the server;
// its cookie, and any copy of it, is then signed out.
func TestCookieOfAnEndedSessionIsSignedOut(t *testing.T) {
	cookie := sessionCookie(t, int64(1), true)
	ended := cashier()
	delete(ended.open, 1)
	if rec, reached := call(t, ended, cookie, "", false); rec.Code != http.StatusUnauthorized ||
		reached {
		t.Fatalf("an ended session should get 401, got %d", rec.Code)
	}

	rec, reached := call(t, ended, cookie, "", true)
	if rec.Code != http.StatusSeeOther || reached {
		t.Fatalf("a page load of an ended session should go to sign in, got %d", rec.Code)
	}
	// The redirect remembers the page, and must not keep the old user signed in while doing so.
	login := httptest.NewRequest(http.MethodPost, "/user/login", nil)
	for _, c := range rec.Result().Cookies() {
		login.AddCookie(c)
	}
	s := config.LoadSession(login)
	if s.Values[constant.UserSessionKey] != nil || s.Values["next"] != "/app/sales" {
		t.Fatalf("want a signed-out session remembering /app/sales, got %v", s.Values)
	}
}

func TestDeletedUserIsSignedOut(t *testing.T) {
	gone := &fakeAccess{open: map[int64]bool{}}
	if rec, reached := call(t, gone, sessionCookie(t, int64(1), true), "", false); rec.Code !=
		http.StatusUnauthorized || reached {
		t.Fatalf("a user who no longer exists should get 401, got %d", rec.Code)
	}
}

// A database that can't be reached is not a reason to sign everyone out.
func TestFailedAccessReadIsNotASignOut(t *testing.T) {
	down := &fakeAccess{err: errors.New("connection refused")}
	rec, reached := call(t, down, sessionCookie(t, int64(1), true), "", false)
	if rec.Code != http.StatusServiceUnavailable || reached {
		t.Fatalf("a failed access read should get 503, got %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("an API call should get JSON, got %q", rec.Header().Get("Content-Type"))
	}
}

// The handler sees the user's id, permissions and names in the request context.
func TestAuthPutsTheAccessInTheContext(t *testing.T) {
	var got types.UserAccess
	var perms map[string]bool
	var id int
	h := Auth(cashier("sale:oversell"))(http.HandlerFunc(func(_ http.ResponseWriter,
		r *http.Request) {
		got, _ = r.Context().Value(constant.UserAccessKey).(types.UserAccess)
		perms, _ = r.Context().Value(constant.PermissionsSessionKey).(map[string]bool)
		id, _ = r.Context().Value(constant.UserIDKey).(int)
	}))
	r := httptest.NewRequest(http.MethodGet, "/api/permissions/me", nil)
	r.AddCookie(sessionCookie(t, int64(1), true))
	h.ServeHTTP(httptest.NewRecorder(), r)
	if id != 7 || !perms["sale:oversell"] || got.RoleName != "Cashier" || got.Username != "ada" {
		t.Fatalf("want user 7's access in the context, got id %d perms %v access %+v",
			id, perms, got)
	}
}

// The redirect to sign in remembers the page in a session sign-in can still read.
func TestSignedOutRedirectRemembersThePage(t *testing.T) {
	page := httptest.NewRequest(http.MethodGet, "/app/sales/history", nil)
	page.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	Auth(cashier())(http.NotFoundHandler()).ServeHTTP(rec, page)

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
