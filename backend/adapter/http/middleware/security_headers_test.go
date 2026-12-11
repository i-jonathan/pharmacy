package middleware

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"pharmacy/internal/types"
	"strings"
	"testing"
)

func withHeaders(req *http.Request) (*httptest.ResponseRecorder, string) {
	var nonce string
	rec := httptest.NewRecorder()
	SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce = types.CSPNonce(r.Context())
	})).ServeHTTP(rec, req)
	return rec, nonce
}

func TestSecurityHeadersAreSetOnEveryResponse(t *testing.T) {
	rec, nonce := withHeaders(
		httptest.NewRequest(http.MethodGet, "http://shop.local:8000/app/", nil),
	)
	h := rec.Header()

	for name, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "SAMEORIGIN",
		"Referrer-Policy":        "same-origin",
		"Permissions-Policy":     "camera=(), microphone=(), geolocation=(), payment=()",
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s: want %q, got %q", name, want, got)
		}
	}
	csp := h.Get("Content-Security-Policy")
	for _, part := range []string{
		"default-src 'self'", "script-src 'self' 'nonce-" + nonce + "'", "object-src 'none'",
		"frame-ancestors 'self'", "base-uri 'self'", "form-action 'self'",
		"connect-src 'self' ws://shop.local:8000 wss://shop.local:8000",
	} {
		if !strings.Contains(csp, part) {
			t.Errorf("policy lacks %q: %s", part, csp)
		}
	}
	if strings.Contains(csp, "unsafe-eval") ||
		strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Errorf("policy allows eval or any inline script: %s", csp)
	}
	if nonce == "" {
		t.Fatal("the handler got no nonce")
	}
}

func TestEachRequestGetsItsOwnNonce(t *testing.T) {
	_, first := withHeaders(httptest.NewRequest(http.MethodGet, "/app/", nil))
	_, second := withHeaders(httptest.NewRequest(http.MethodGet, "/app/", nil))
	if first == second || len(first) < 22 {
		t.Fatalf("want two different nonces of 16 bytes, got %q and %q", first, second)
	}
}

func TestHSTSOnlyOverHTTPS(t *testing.T) {
	plain, _ := withHeaders(httptest.NewRequest(http.MethodGet, "/app/", nil))
	if got := plain.Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("plain HTTP: want no HSTS, got %q", got)
	}

	proxied := httptest.NewRequest(http.MethodGet, "/app/", nil)
	proxied.Header.Set("X-Forwarded-Proto", "https")
	direct := httptest.NewRequest(http.MethodGet, "/app/", nil)
	direct.TLS = &tls.ConnectionState{}
	for name, req := range map[string]*http.Request{"proxy": proxied, "TLS": direct} {
		rec, _ := withHeaders(req)
		if got := rec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
			t.Errorf("%s: want max-age=31536000 without subdomains, got %q", name, got)
		}
	}
}

func TestAnOddHostCannotAddToThePolicy(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/app/", nil)
	req.Host = "shop;script-src"
	rec, _ := withHeaders(req)
	csp := rec.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "shop;") || !strings.Contains(csp, "connect-src 'self';") {
		t.Fatalf("the host leaked into the policy: %s", csp)
	}
}

func TestAnIPv6HostIsLeftToSelf(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/app/", nil)
	req.Host = "[fd00::10]:8000"
	rec, _ := withHeaders(req)
	if csp := rec.Header().
		Get("Content-Security-Policy"); !strings.Contains(
		csp,
		"connect-src 'self';",
	) {
		t.Fatalf("a bracketed host is not a valid CSP source: %s", csp)
	}
}
