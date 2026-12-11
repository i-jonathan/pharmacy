package middleware

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// readAll answers 413 when the body is past the limit and 200 with the length otherwise.
var readAll = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(r.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	_, _ = io.WriteString(w, strings.Repeat("x", len(data)))
})

func limited(path string, size int) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(strings.Repeat("a", size)))
	LimitBody(10, "/import")(readAll).ServeHTTP(rec, req)
	return rec
}

func TestLimitBodyStopsAReadPastTheLimit(t *testing.T) {
	if rec := limited("/sales/", 11); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413 for 11 bytes over a limit of 10, got %d", rec.Code)
	}
}

func TestLimitBodyLeavesASmallerBodyAlone(t *testing.T) {
	if rec := limited("/sales/", 10); rec.Code != http.StatusOK || rec.Body.Len() != 10 {
		t.Fatalf("want all 10 bytes read, got %d with %d", rec.Code, rec.Body.Len())
	}
}

func TestLimitBodySkipsAnExemptPath(t *testing.T) {
	if rec := limited("/import", 50); rec.Code != http.StatusOK || rec.Body.Len() != 50 {
		t.Fatalf("an exempt path keeps its whole body, got %d with %d", rec.Code, rec.Body.Len())
	}
}
