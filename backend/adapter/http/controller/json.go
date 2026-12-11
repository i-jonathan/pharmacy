package controller

import (
	"encoding/json"
	"errors"
	"net/http"
	"pharmacy/httperror"
)

// Request body limits (T-152). The router's outer cap (middleware.MaxRequestBody) stops anything
// larger than the biggest of these; each handler then holds its own body to what it can need.
const (
	// maxJSONBody fits a single form: a product, a category, a user (whose password is then hashed
	// with Argon2id), a reason or a version number.
	maxJSONBody = 16 * 1024
	// maxSaleBody fits a sale, a held sale or a return of a few hundred lines.
	maxSaleBody = 256 * 1024
	// maxListBody fits a purchase order, a receiving list or held receiving: a 300-line receiving
	// list is about 60 KB.
	maxListBody = 1024 * 1024
)

// decodeLimitedJSON decodes a JSON body of at most maxJSONBody bytes into v. It writes the error
// response itself and reports whether decoding succeeded.
func decodeLimitedJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSONWithin(w, r, v, maxJSONBody)
}

// decodeJSONWithin is decodeLimitedJSON with its own size limit, for larger requests. A body over
// the limit is answered with 413 and the code "too_large".
func decodeJSONWithin(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		tooLargeError(err).JSONRespond(w)
		return false
	case err != nil:
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return false
	}
	return true
}

// tooLargeError's message is shown as is: most pages print the server's "error" text.
func tooLargeError(err error) *httperror.HTTPError {
	e := httperror.NewHttpError(http.StatusRequestEntityTooLarge,
		"That's too much to send at once. Split it into smaller parts and try again.", err)
	e.Reason = "too_large"
	return e
}
