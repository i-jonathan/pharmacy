package config

import (
	"net"
	"net/http"
	"strings"
)

// ClientAddr is the client address the sign-in limits count (T-150), or "" when it isn't known.
//
// With TRUST_PROXY_HEADERS on, the app sits behind a proxy it trusts: the address is the last
// X-Forwarded-For entry, the one that proxy added (earlier entries are whatever the client sent).
// With it off, a request that carries X-Forwarded-For or X-Real-IP came through some proxy, so
// its connection's address is the proxy's, shared by every till behind it, and the address limit
// is skipped (the per-username limit still applies); any other request's address is its
// connection's.
func ClientAddr(r *http.Request) string {
	if Conf.TrustProxyHeaders {
		values := r.Header.Values("X-Forwarded-For")
		if len(values) > 0 {
			entries := strings.Split(values[len(values)-1], ",")
			if ip := net.ParseIP(strings.TrimSpace(entries[len(entries)-1])); ip != nil {
				return ip.String()
			}
		}
	} else if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" {
		return ""
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return ""
}
