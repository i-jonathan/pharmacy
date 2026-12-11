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
		forward []string
		realIP  string
		want    string
	}{
		{name: "direct", want: "192.0.2.7"},
		{name: "through a proxy it doesn't trust", forward: []string{"203.0.113.9"}, want: ""},
		{name: "X-Real-IP only, not trusted", realIP: "203.0.113.9", want: ""},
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
