package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"pharmacy/config"
	"pharmacy/internal/types"
	"strings"
	"testing"
)

// TestRequestStackCapsBodiesButNotTheImportUpload builds the stack main serves with and checks
// the 1 MB cap is on (a route past it) and off for the product import upload (T-152). GET keeps
// CSRF out of the way; the cap does not depend on the method.
func TestRequestStackCapsBodiesButNotTheImportUpload(t *testing.T) {
	saved := config.Conf
	config.Conf = &config.Config{
		SessionSecret: "test-only-session-secret-0123456789",
		CSRFKey:       "test-only-csrf-key",
	}
	t.Cleanup(func() { config.Conf = saved })
	read := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		}
	})
	stack := requestStack(
		func(context.Context) types.StoreSettings { return types.StoreSettings{} },
	)
	body := strings.Repeat("a", 2<<20)

	for path, want := range map[string]int{
		"/sales/":                   http.StatusRequestEntityTooLarge,
		"/inventory/import":         http.StatusOK,
		"/inventory/import/preview": http.StatusOK,
	} {
		rec := httptest.NewRecorder()
		stack(
			read,
		).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, strings.NewReader(body)))
		if rec.Code != want {
			t.Errorf("%s with 2 MB: want %d, got %d", path, want, rec.Code)
		}
		// The served stack carries the security headers (T-151), on a refusal too.
		if rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s: the served stack should set a Content-Security-Policy", path)
		}
	}
}
