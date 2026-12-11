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
// With it off, the address is the connection's, whatever headers the client sends; the one
// exception is a proxy on the same machine or private network (the connection is from a loopback
// or private address and carries X-Forwarded-For or X-Real-IP, as through Docker's bridge), where
// every till would share the proxy's address and 30 wrong passwords would pause them all. There
// the address limit is skipped and only the per-username limit applies. A device on the shop's
// own network can skip it the same way by sending the header; it still meets the username limit.
func ClientAddr(r *http.Request) string {
	conn := connectionAddr(r)
	if Conf.TrustProxyHeaders {
		values := r.Header.Values("X-Forwarded-For")
		if len(values) > 0 {
			entries := strings.Split(values[len(values)-1], ",")
			if ip := net.ParseIP(strings.TrimSpace(entries[len(entries)-1])); ip != nil {
				return ip.String()
			}
		}
		return ipString(conn)
	}
	proxied := r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != ""
	if conn != nil && (conn.IsLoopback() || conn.IsPrivate()) && proxied {
		return ""
	}
	return ipString(conn)
}

func connectionAddr(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return net.ParseIP(host)
}

func ipString(ip net.IP) string {
	if ip == nil {
		return ""
	}
	return ip.String()
}
