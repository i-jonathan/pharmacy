package controller

import (
	"net/http"
	"pharmacy/adapter/http/helper"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/service"
)

type backupController struct {
	backups service.BackupService
}

func NewBackupController(svc service.BackupService) *backupController {
	return &backupController{backups: svc}
}

// Status is the Backups panel: the last good backup, where backups go, recent runs and the one
// warning to show.
func (c *backupController) Status(w http.ResponseWriter, r *http.Request) {
	status, err := c.backups.Status(r.Context())
	if err != nil {
		respondServiceError(w, err, "failed to load the backups")
		return
	}
	helper.JSONResponse(w, http.StatusOK, status)
}

// Warning is the sidebar's notice: {level, message}, level "" when all is well.
func (c *backupController) Warning(w http.ResponseWriter, r *http.Request) {
	warning, err := c.backups.Warning(r.Context())
	if err != nil {
		respondServiceError(w, err, "failed to load the backups")
		return
	}
	helper.JSONResponse(w, http.StatusOK, warning)
}

// RunNow is "Back up now". It answers 202 at once with the run, still running; the panel polls
// the status until it finishes (a backup can outlast a proxy's request timeout). 409
// backup_running while one is being made.
func (c *backupController) RunNow(w http.ResponseWriter, r *http.Request) {
	userID, ok := r.Context().Value(constant.UserIDKey).(int)
	if !ok || userID <= 0 {
		httperror.Unauthorized("sign in to make a backup", nil).JSONRespond(w)
		return
	}
	run, err := c.backups.RunNow(r.Context(), userID)
	if err != nil {
		respondServiceError(w, err, "failed to make the backup")
		return
	}
	helper.JSONResponse(w, http.StatusAccepted, run)
}
