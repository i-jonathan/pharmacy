package router

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"pharmacy/adapter/http/middleware"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"strings"
	"testing"
)

type fakeStoreSettings struct {
	row     types.StoreSettings
	savedBy int
	stale   bool
}

func (f *fakeStoreSettings) Get(context.Context) types.StoreSettings { return f.row }

func (f *fakeStoreSettings) Load(context.Context) (types.StoreSettings, error) {
	return f.row, nil
}

func (f *fakeStoreSettings) Update(
	_ context.Context, userID int, req types.StoreSettingsRequest,
) (types.StoreSettings, error) {
	if f.stale {
		e := httperror.Conflict("Someone else saved.", nil)
		e.Reason = "changed"
		return types.StoreSettings{}, e
	}
	f.savedBy = userID
	f.row = types.StoreSettings{Name: req.Name, Version: req.Version + 1}
	return f.row, nil
}

func storeRequest(method, body string, userID int) *http.Request {
	req := httptest.NewRequest(method, "/admin/api/store-settings", strings.NewReader(body))
	if userID > 0 {
		req = req.WithContext(context.WithValue(req.Context(), constant.UserIDKey, userID))
	}
	return req
}

func TestStoreSettingsRoutes(t *testing.T) {
	svc := &fakeStoreSettings{row: types.StoreSettings{Name: "Primocrest Pharmacy", Version: 1}}
	handler := InitAdminRouter(nil, nil, svc, errorPage)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, storeRequest(http.MethodGet, "", 7))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"Primocrest Pharmacy"`) {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, storeRequest(http.MethodPut, `{"name":"Ada","version":1}`, 7))
	if rec.Code != http.StatusOK || svc.savedBy != 7 {
		t.Fatalf("put: %d %s (saved by %d)", rec.Code, rec.Body, svc.savedBy)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, storeRequest(http.MethodPut, `{"name":"Ada","version":1}`, 0))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no user: %d", rec.Code)
	}

	svc.stale = true
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, storeRequest(http.MethodPut, `{"name":"Ada","version":1}`, 7))
	var body map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusConflict || body["code"] != "changed" {
		t.Fatalf("stale: %d %s", rec.Code, rec.Body)
	}
}

// The error page is named for the store the middleware put in the request.
func TestErrorPageShowsTheStoreName(t *testing.T) {
	page := template.Must(template.New("").Parse(`{{define "error.html"}}{{.StoreName}}{{end}}`))
	get := func(context.Context) types.StoreSettings { return types.StoreSettings{Name: "Ada"} }
	handler := middleware.StoreSettings(get)(InitAdminRouter(nil, nil, nil, page))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/nowhere", nil))
	if rec.Code != http.StatusNotFound || rec.Body.String() != "Ada" {
		t.Fatalf("got %d %q", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	InitAdminRouter(nil, nil, nil, page).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/admin/nowhere", nil))
	if rec.Body.String() != types.DefaultStoreName {
		t.Fatalf("outside the middleware got %q", rec.Body)
	}
}
