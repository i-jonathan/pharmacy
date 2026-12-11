package middleware

import "net/http"

// MaxRequestBody is the most any request may send (T-152). Handlers hold their own bodies to
// less; this cap catches a route that forgets to.
const MaxRequestBody = 1024 * 1024

// LimitBody stops the server from reading more than max bytes of any request body. A handler
// that reads past it gets an *http.MaxBytesError. Paths in exempt are left alone because their
// handler sets a larger limit of its own (the product import upload, T-031).
func LimitBody(max int64, exempt ...string) Middleware {
	skip := make(map[string]bool, len(exempt))
	for _, path := range exempt {
		skip[path] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil && r.Body != http.NoBody && !skip[r.URL.Path] {
				r.Body = http.MaxBytesReader(w, r.Body, max)
			}
			next.ServeHTTP(w, r)
		})
	}
}
