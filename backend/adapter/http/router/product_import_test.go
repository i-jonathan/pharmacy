package router

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/service"
	"strings"
	"testing"
)

// fakeImportService records the import calls; the rest of the inventory service is unused.
type fakeImportService struct {
	service.InventoryService
	data    []byte
	name    string
	key     string
	userID  int
	refused *types.ProductImportReport
}

func (f *fakeImportService) PreviewProductImport(
	_ context.Context, data []byte,
) (types.ProductImportReport, error) {
	f.data = data
	return types.ProductImportReport{Summary: types.ProductImportSummary{New: 2}}, nil
}

func (f *fakeImportService) ImportProducts(
	_ context.Context, data []byte, name, key string, userID int,
) (types.ProductImportResult, *types.ProductImportReport, error) {
	f.data, f.name, f.key, f.userID = data, name, key, userID
	if f.refused != nil {
		return types.ProductImportResult{}, f.refused, nil
	}
	return types.ProductImportResult{Created: 2, ReceivingBatchID: 5}, nil, nil
}

func importUpload(t *testing.T, path, content, key string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if key != "" {
		_ = form.WriteField("idempotency_key", key)
	}
	part, err := form.CreateFormFile("file", "stock.csv")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte(content))
	_ = form.Close()
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

func TestImportRoutesNeedTheEditPermission(t *testing.T) {
	h := InitInventoryRouter(&fakeImportService{}, errorPage)
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/inventory/import/template.csv", nil),
		importUpload(t, "/inventory/import/preview", "a", ""),
		importUpload(t, "/inventory/import", "a", "k"),
	} {
		rec := serve(h, withSession(t, req, constant.FlagStockPermissionKey))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: got %d, want 403", req.Method, req.URL.Path, rec.Code)
		}
	}
}

func TestImportTemplateDownloads(t *testing.T) {
	h := InitInventoryRouter(&fakeImportService{}, errorPage)
	req := httptest.NewRequest(http.MethodGet, "/inventory/import/template.csv", nil)
	rec := serve(h, withSession(t, req, constant.EditInventoryPermissionKey))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "name,category,") {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal("template is not sent as a download")
	}
}

func TestImportPassesTheFileAndKey(t *testing.T) {
	fake := &fakeImportService{}
	h := InitInventoryRouter(fake, errorPage)
	rec := serve(h, withSession(t,
		importUpload(t, "/inventory/import/preview", "name,category\n", ""),
		constant.EditInventoryPermissionKey))
	if rec.Code != http.StatusOK || string(fake.data) != "name,category\n" {
		t.Fatalf("preview: %d %q", rec.Code, fake.data)
	}

	rec = serve(h, withSession(t,
		importUpload(t, "/inventory/import", "sheet", "key-1"),
		constant.EditInventoryPermissionKey))
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	if fake.name != "stock.csv" || fake.key != "key-1" || fake.userID != 7 {
		t.Fatalf("import got name %q key %q user %d", fake.name, fake.key, fake.userID)
	}
}

func TestRefusedImportAnswersTheReport(t *testing.T) {
	fake := &fakeImportService{refused: &types.ProductImportReport{
		Summary: types.ProductImportSummary{Error: 1},
	}}
	h := InitInventoryRouter(fake, errorPage)
	rec := serve(h, withSession(t,
		importUpload(t, "/inventory/import", "sheet", "key-1"),
		constant.EditInventoryPermissionKey))
	var body struct {
		Code   string                    `json:"code"`
		Report types.ProductImportReport `json:"report"`
	}
	_ = json.NewDecoder(rec.Body).Decode(&body)
	if rec.Code != http.StatusBadRequest || body.Code != "import_problems" ||
		body.Report.Summary.Error != 1 {
		t.Fatalf("got %d %+v", rec.Code, body)
	}
}

func TestImportWithoutAFileIsRefused(t *testing.T) {
	h := InitInventoryRouter(&fakeImportService{}, errorPage)
	req := httptest.NewRequest(http.MethodPost, "/inventory/import/preview", nil)
	rec := serve(h, withSession(t, req, constant.EditInventoryPermissionKey))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d", rec.Code)
	}
}
