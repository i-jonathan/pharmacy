package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// oversized is a JSON body just past n bytes, so only its size can refuse it.
func oversized(n int) string {
	return `{"name":"` + strings.Repeat("a", n) + `"}`
}

// TestEveryControllerRefusesAnOversizedBody sends a body past each endpoint's limit and expects
// 413 with the code too_large before the service is reached (T-152).
func TestEveryControllerRefusesAnOversizedBody(t *testing.T) {
	const kb = 1024
	cases := []struct {
		name, method, path string
		size               int
		handler            http.Handler
	}{
		{"add item", http.MethodPost, "/inventory/add-item", 16 * kb,
			InitInventoryRouter(nil, errorPage)},
		{"receiving", http.MethodPost, "/inventory/receive-items", 1024 * kb,
			InitInventoryRouter(nil, errorPage)},
		{"sale", http.MethodPost, "/sales/", 256 * kb, InitSalesRouter(nil, errorPage)},
		{"category", http.MethodPost, "/admin/api/categories", 16 * kb,
			InitAdminRouter(nil, nil, nil, errorPage)},
		{"stock count", http.MethodPost, "/stock-taking/api/3/item/4", 16 * kb,
			InitStockTakingRouter(nil, errorPage, nil)},
	}
	for _, c := range cases {
		req := withSession(t,
			httptest.NewRequest(c.method, c.path, strings.NewReader(oversized(c.size))))

		rec := serve(c.handler, req)

		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != http.StatusRequestEntityTooLarge || body["code"] != "too_large" {
			t.Errorf("%s: want 413 too_large, got %d %s", c.name, rec.Code, rec.Body.String())
		}
	}
}

// TestASaleUnderItsLimitIsNotRefusedForSize checks the sale limit leaves room for a big sale: a
// body of 200 KB gets past the size check (and fails later only because the JSON is not a sale).
func TestASaleUnderItsLimitIsNotRefusedForSize(t *testing.T) {
	req := withSession(t, httptest.NewRequest(http.MethodPost, "/sales/",
		strings.NewReader(`[`+strings.Repeat(" ", 200*1024)+`]`)))

	rec := serve(InitSalesRouter(nil, errorPage), req)

	if rec.Code == http.StatusRequestEntityTooLarge {
		t.Fatalf("a 200 KB sale was refused for its size")
	}
}
