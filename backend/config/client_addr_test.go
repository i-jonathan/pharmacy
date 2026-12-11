package config

import (
	"net/http/httptest"
	"testing"
)

func TestClientAddr(t *testing.T) {
	saved := Conf
	t.Cleanup(func() { Conf = saved })

	for _, tc := range []struct {
		name    string
		trust   bool
		remote  string
		forward []string
		realIP  string
		want    string
	}{
		{name: "direct", want: "192.0.2.7"},
		{name: "headers it doesn't trust are ignored", forward: []string{"203.0.113.9"},
			want: "192.0.2.7"},
		{name: "X-Real-IP, not trusted", realIP: "203.0.113.9", want: "192.0.2.7"},
		{name: "proxy on this machine, not trusted", remote: "127.0.0.1:40000",
			forward: []string{"203.0.113.9"}, want: ""},
		{name: "proxy on this machine over IPv6", remote: "[::1]:40000",
			realIP: "203.0.113.9", want: ""},
		{name: "loopback without proxy headers", remote: "127.0.0.1:40000", want: "127.0.0.1"},
		{name: "proxy on a private network (Docker bridge)", remote: "172.17.0.1:40000",
			forward: []string{"203.0.113.9"}, want: ""},
		{name: "private address without proxy headers", remote: "192.168.1.20:40000",
			want: "192.168.1.20"},
		{name: "public connection with proxy headers it doesn't trust", remote: "198.51.100.4:1",
			forward: []string{"203.0.113.9"}, want: "198.51.100.4"},
		{name: "trusted proxy", trust: true, forward: []string{"203.0.113.9"},
			want: "203.0.113.9"},
		{name: "trusted proxy, client sent its own entry first", trust: true,
			forward: []string{"10.9.9.9, 203.0.113.9"}, want: "203.0.113.9"},
		{name: "trusted proxy, header twice", trust: true,
			forward: []string{"10.9.9.9", "203.0.113.9"}, want: "203.0.113.9"},
		{name: "trusted, no header: the connection", trust: true, want: "192.0.2.7"},
		{name: "trusted, junk entry: the connection", trust: true, forward: []string{"junk"},
			want: "192.0.2.7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			Conf = &Config{TrustProxyHeaders: tc.trust}
			r := httptest.NewRequest("POST", "/user/login", nil)
			r.RemoteAddr = "192.0.2.7:51234"
			if tc.remote != "" {
				r.RemoteAddr = tc.remote
			}
			for _, v := range tc.forward {
				r.Header.Add("X-Forwarded-For", v)
			}
			if tc.realIP != "" {
				r.Header.Set("X-Real-IP", tc.realIP)
			}
			if got := ClientAddr(r); got != tc.want {
				t.Fatalf("want %q, got %q", tc.want, got)
			}
		})
	}
}
