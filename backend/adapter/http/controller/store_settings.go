package controller

import (
	"encoding/json"
	"net/http"
	"pharmacy/adapter/http/helper"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/service"
)

type storeSettingsController struct {
	settings service.StoreSettingsService
}

func NewStoreSettingsController(svc service.StoreSettingsService) *storeSettingsController {
	return &storeSettingsController{settings: svc}
}

// Get is Administration -> Store's form: the stored details and their version.
func (c *storeSettingsController) Get(w http.ResponseWriter, r *http.Request) {
	settings, err := c.settings.Load(r.Context())
	if err != nil {
		respondServiceError(w, err, "failed to load the store settings")
		return
	}
	helper.JSONResponse(w, http.StatusOK, settings)
}

// Update saves the form; 409 "changed" when someone saved since it loaded.
func (c *storeSettingsController) Update(w http.ResponseWriter, r *http.Request) {
	userID, ok := r.Context().Value(constant.UserIDKey).(int)
	if !ok || userID <= 0 {
		httperror.Unauthorized("sign in to change the store settings", nil).JSONRespond(w)
		return
	}
	var req types.StoreSettingsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return
	}
	settings, err := c.settings.Update(r.Context(), userID, req)
	if err != nil {
		respondServiceError(w, err, "failed to save the store settings")
		return
	}
	helper.JSONResponse(w, http.StatusOK, settings)
}
