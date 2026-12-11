package controller

import (
	"errors"
	"io"
	"net/http"
	"pharmacy/adapter/http/helper"
	"pharmacy/httperror"
	"pharmacy/service"
)

// The bulk product import (T-031): the template, a preview that saves nothing, and the import.

// importFormOverhead is room for the multipart framing and the retry key around the file.
const importFormOverhead = 64 << 10

// ImportTemplate sends the spreadsheet template with its one example row.
func (c *inventoryController) ImportTemplate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="product-import-template.csv"`)
	_, _ = io.WriteString(w, service.ProductImportTemplate)
}

// PreviewImport checks an uploaded sheet row by row and saves nothing.
func (c *inventoryController) PreviewImport(w http.ResponseWriter, r *http.Request) {
	data, _, ok := readImportFile(w, r)
	if !ok {
		return
	}
	report, err := c.service.PreviewProductImport(r.Context(), data)
	if err != nil {
		respondServiceError(w, err, "failed to check the file")
		return
	}
	helper.JSONResponse(w, http.StatusOK, report)
}

// ImportProducts saves every new product in the sheet, or nothing when a row has a problem.
func (c *inventoryController) ImportProducts(w http.ResponseWriter, r *http.Request) {
	data, name, ok := readImportFile(w, r)
	if !ok {
		return
	}
	key := r.FormValue("idempotency_key")
	result, refused, err := c.service.ImportProducts(
		r.Context(), data, name, key, requestUserID(r),
	)
	if err != nil {
		respondServiceError(w, err, "failed to import products")
		return
	}
	if refused != nil {
		helper.JSONResponse(w, http.StatusBadRequest, map[string]any{
			"error":  "Some rows have problems, so nothing was saved.",
			"code":   "import_problems",
			"report": refused,
		})
		return
	}
	helper.JSONResponse(w, http.StatusOK, result)
}

// readImportFile reads the multipart "file" field, keeping one byte over the limit so the
// service can say the file is too large. It answers the request itself when ok is false.
func readImportFile(w http.ResponseWriter, r *http.Request) ([]byte, string, bool) {
	limit := int64(service.MaxProductImportBytes) + importFormOverhead
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(limit); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			httperror.BadRequest("The file is larger than 5 MB.", err).JSONRespond(w)
			return nil, "", false
		}
		httperror.BadRequest("Choose a file to upload.", err).JSONRespond(w)
		return nil, "", false
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		httperror.BadRequest("Choose a file to upload.", err).JSONRespond(w)
		return nil, "", false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(service.MaxProductImportBytes)+1))
	if err != nil {
		httperror.BadRequest("The file could not be read.", err).JSONRespond(w)
		return nil, "", false
	}
	return data, header.Filename, true
}
