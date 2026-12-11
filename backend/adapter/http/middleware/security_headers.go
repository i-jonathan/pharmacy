package middleware

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"pharmacy/config"
	"pharmacy/internal/types"
	"strings"
)

// hstsMaxAge is one year. includeSubDomains waits for hosted pharmacies' subdomains (T-170).
const hstsMaxAge = "max-age=31536000"

// SecurityHeaders tells the browser to refuse what a header can stop (T-151): being shown inside
// another site's page, guessing content types, sending this site's addresses to others, running
// scripts the server did not send, and (once the app has been reached over HTTPS) plain HTTP.
// Each request gets a fresh nonce, which pages put on their few inline scripts.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce := newNonce()
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy(nonce, r.Host))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		// Browsers ignore HSTS over plain HTTP, and most shops run on http:// on their own
		// network, so it is sent only when the request came over HTTPS.
		if config.RequestIsHTTPS(r) {
			h.Set("Strict-Transport-Security", hstsMaxAge)
		}
		next.ServeHTTP(w, r.WithContext(types.WithCSPNonce(r.Context(), nonce)))
	})
}

// contentSecurityPolicy allows only this site's own scripts (plus inline ones carrying the
// nonce), styles, images, fonts and connections. Inline styles stay allowed: Vue and the
// receipt's print frame set style attributes. frame-ancestors 'self' keeps receipt printing,
// which uses a same-origin frame, working. The WebSocket is named by host because older
// browsers do not count ws:// as 'self'.
func contentSecurityPolicy(nonce, host string) string {
	connect := "connect-src 'self'"
	if plainHost(host) {
		connect += " ws://" + host + " wss://" + host
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self' 'nonce-" + nonce + "'",
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob:",
		"font-src 'self' data:",
		connect,
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'self'",
	}, "; ")
}

// plainHost reports whether host is only a name or IPv4 address and a port, so it cannot add to
// the policy (the Host header may carry characters such as ';'). An IPv6 host is left to 'self':
// a bracketed address is not a valid CSP source.
func plainHost(host string) bool {
	if host == "" {
		return false
	}
	for _, c := range host {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.ContainsRune(".-:", c)
		if !ok {
			return false
		}
	}
	return true
}

func newNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read never fails on supported platforms (Go 1.24+)
	return base64.StdEncoding.EncodeToString(b)
}
