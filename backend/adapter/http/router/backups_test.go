package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"strings"
	"testing"
)

type fakeBackupService struct {
	ranBy int
	busy  bool
}

func (f *fakeBackupService) Status(context.Context) (types.BackupStatus, error) {
	return types.BackupStatus{Enabled: true, KeepDays: 14}, nil
}

func (f *fakeBackupService) Warning(context.Context) (types.BackupWarning, error) {
	return types.BackupWarning{Level: "error", Message: "The last backup failed."}, nil
}

func (f *fakeBackupService) RunNow(_ context.Context, userID int) (types.BackupRun, error) {
	if f.busy {
		refusal := httperror.Conflict("A backup is already being made.", nil)
		refusal.Reason = "backup_running"
		return types.BackupRun{}, refusal
	}
	f.ranBy = userID
	return types.BackupRun{ID: 3, Status: types.BackupStatusOK}, nil
}

func backupRequest(method, path string, userID int) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	if userID > 0 {
		req = req.WithContext(context.WithValue(req.Context(), constant.UserIDKey, userID))
	}
	return req
}

func TestBackUpNowRunsAsTheSignedInUser(t *testing.T) {
	svc := &fakeBackupService{}
	rec := httptest.NewRecorder()
	InitAdminRouter(nil, svc, nil, errorPage).ServeHTTP(rec, backupRequest(http.MethodPost,
		"/admin/api/backups", 7))

	if rec.Code != http.StatusAccepted || svc.ranBy != 7 {
		t.Fatalf("expected 202 and a run by 7, got %d (%d): %s", rec.Code, svc.ranBy, rec.Body)
	}
	var run types.BackupRun
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil || run.ID != 3 {
		t.Fatalf("expected the run back, got %s", rec.Body)
	}
}

func TestBackUpNowWhileOneRuns(t *testing.T) {
	rec := httptest.NewRecorder()
	InitAdminRouter(nil, &fakeBackupService{busy: true}, nil, errorPage).ServeHTTP(rec,
		backupRequest(http.MethodPost, "/admin/api/backups", 7))

	var body map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusConflict || body["code"] != "backup_running" {
		t.Fatalf("expected 409 backup_running, got %d %s", rec.Code, rec.Body)
	}
}

func TestBackUpNowNeedsASignedInUser(t *testing.T) {
	svc := &fakeBackupService{}
	rec := httptest.NewRecorder()
	InitAdminRouter(nil, svc, nil, errorPage).ServeHTTP(rec, backupRequest(http.MethodPost,
		"/admin/api/backups", 0))
	if rec.Code != http.StatusUnauthorized || svc.ranBy != 0 {
		t.Fatalf("expected 401 and no backup, got %d", rec.Code)
	}
}

func TestBackupStatusAndWarning(t *testing.T) {
	handler := InitAdminRouter(nil, &fakeBackupService{}, nil, errorPage)
	for path, want := range map[string]string{
		"/admin/api/backups":         `"keep_days":14`,
		"/admin/api/backups/warning": `"level":"error"`,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, backupRequest(http.MethodGet, path, 7))
		if rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) ||
			!strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: got %d %s", path, rec.Code, rec.Body)
		}
	}
}
