package middleware

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"pharmacy/config"
	"pharmacy/httperror"

	"github.com/gorilla/csrf"
)

func csrfAuthKey() []byte {
	secret := config.Conf.CSRFKey
	if secret == "" {
		secret = config.Conf.SessionSecret
	}
	if secret == "" {
		panic("CSRF_KEY or SESSION_SECRET must be configured")
	}
	// v2 since T-024: CSRF cookies made before it weren't Secure, and gorilla/csrf only writes its
	// cookie with a new token, so the new key makes every browser get a new, Secure one.
	key := sha256.Sum256([]byte("pharmacy/csrf/v2:" + secret))
	return key[:]
}

// csrfErrorHandler answers an app call in JSON with the code the SPA retries on (csrf_failed);
// a page load gets plain text. API calls are told apart the same way as in AuthMiddleware.
func csrfErrorHandler(w http.ResponseWriter, r *http.Request) {
	if !wantsPage(r) {
		refusal := httperror.Forbidden("Your session token expired. Try the request again.", nil)
		refusal.Reason = "csrf_failed"
		refusal.JSONRespond(w)
		return
	}
	http.Error(w, "Forbidden - CSRF token validation failed", http.StatusForbidden)
}

func CSRFTokenHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"token": csrf.Token(r)})
}

// csrfProtection builds the CSRF check; secure marks its cookie Secure, for HTTPS requests.
func csrfProtection(secure bool) func(http.Handler) http.Handler {
	return csrf.Protect(
		csrfAuthKey(),
		csrf.Secure(secure),
		csrf.HttpOnly(true),
		csrf.Path("/"),
		csrf.ErrorHandler(http.HandlerFunc(csrfErrorHandler)),
	)
}

// CSRFMiddleware checks the CSRF token on saves. Over HTTPS (config.RequestIsHTTPS, the same check
// the session cookie uses) the cookie is Secure; over plain HTTP, on the shop's own network, it
// isn't, and the check is told the request is plain HTTP so it doesn't expect an https:// origin.
func CSRFMiddleware(next http.Handler) http.Handler {
	overHTTPS := csrfProtection(true)(next)
	overHTTP := csrfProtection(false)(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if config.RequestIsHTTPS(r) {
			overHTTPS.ServeHTTP(w, r)
			return
		}
		overHTTP.ServeHTTP(w, csrf.PlaintextHTTPRequest(r))
	})
}
