package middleware

import (
	"context"
	"net/http"
	"pharmacy/internal/types"
)

// StoreSettings puts the pharmacy's own details (T-030) in every request's context, for the
// pages and the error page that show the store name. get never fails (it falls back to the last
// copy read, else the default name) and is served from memory.
func StoreSettings(get func(context.Context) types.StoreSettings) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := types.WithStoreSettings(r.Context(), get(r.Context()))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
