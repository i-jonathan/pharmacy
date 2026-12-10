package router

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/service"
	"strings"
	"testing"
)

var errorPage = template.Must(template.New("").Parse(`{{define "error.html"}}{{.Message}}{{end}}`))

func TestPublicRegistrationIsGone(t *testing.T) {
	handler := InitUserRouter(nil, nil, errorPage)
	req := httptest.NewRequest(
		http.MethodPost, "/user/register", strings.NewReader("username=x&password=y"),
	)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST /user/register should be gone, got status %d", rec.Code)
	}
}

// fakeAdminService captures the create-user call; everything else is unused here.
type fakeAdminService struct {
	service.AdminService
	got       types.CreateUserRequest
	actorID   int
	resetFor  int
	resetTo   string
	signedOut int
}

func (f *fakeAdminService) SignOutUser(_ context.Context, userID, actorID int) error {
	f.signedOut, f.actorID = userID, actorID
	return nil
}

func (f *fakeAdminService) CreateUser(
	_ context.Context, req types.CreateUserRequest, actorID int,
) (int, error) {
	f.got, f.actorID = req, actorID
	return 42, nil
}

func TestAdminCreateUserPassesTheRequestAndActor(t *testing.T) {
	svc := &fakeAdminService{}
	handler := InitAdminRouter(svc, nil, nil, errorPage)
	body := `{"username":"ada","password":"ten chars!","role_id":3}`
	req := httptest.NewRequest(http.MethodPost, "/admin/api/users", strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), constant.UserIDKey, 7))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.ID != 42 {
		t.Fatalf("expected {\"id\":42}, got %s", rec.Body.String())
	}
	want := types.CreateUserRequest{Username: "ada", Password: "ten chars!", RoleID: 3}
	if svc.got != want || svc.actorID != 7 {
		t.Fatalf("service got %+v from actor %d", svc.got, svc.actorID)
	}
}

func TestAdminCreateUserNeedsASignedInUser(t *testing.T) {
	svc := &fakeAdminService{}
	handler := InitAdminRouter(svc, nil, nil, errorPage)
	body := `{"username":"ada","password":"ten chars!","role_id":3}`
	req := httptest.NewRequest(http.MethodPost, "/admin/api/users", strings.NewReader(body))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized || svc.got.Username != "" {
		t.Fatalf("expected 401 without calling the service, got %d (service saw %+v)",
			rec.Code, svc.got)
	}
}

func TestAdminCreateUserRefusesAnOversizedBody(t *testing.T) {
	svc := &fakeAdminService{}
	handler := InitAdminRouter(svc, nil, nil, errorPage)
	big := `{"username":"ada","password":"` + strings.Repeat("x", 32*1024) + `","role_id":3}`
	req := httptest.NewRequest(http.MethodPost, "/admin/api/users", strings.NewReader(big))
	req = req.WithContext(context.WithValue(req.Context(), constant.UserIDKey, 7))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge || svc.got.Username != "" {
		t.Fatalf("expected 413 without calling the service, got %d", rec.Code)
	}
}

func (f *fakeAdminService) ResetUserPassword(_ context.Context, userID int, password string) error {
	f.resetFor, f.resetTo = userID, password
	return nil
}

func TestAdminResetPasswordRefusesAnOversizedBody(t *testing.T) {
	svc := &fakeAdminService{}
	handler := InitAdminRouter(svc, nil, nil, errorPage)
	big := `{"new_password":"` + strings.Repeat("x", 32*1024) + `"}`
	req := httptest.NewRequest(
		http.MethodPost, "/admin/api/users/5/reset-password", strings.NewReader(big),
	)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge || svc.resetFor != 0 {
		t.Fatalf("expected 413 without calling the service, got %d", rec.Code)
	}
}

func TestRecoveryCannotBeSetOverTheWeb(t *testing.T) {
	svc := &fakeAdminService{}
	handler := InitAdminRouter(svc, nil, nil, errorPage)
	body := `{"username":"ada","password":"ten chars!","role_id":3,"recovery":true,"Recovery":true}`
	req := httptest.NewRequest(http.MethodPost, "/admin/api/users", strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), constant.UserIDKey, 7))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if svc.got.Recovery {
		t.Fatal("the recovery marker must only come from create-admin")
	}
}

func TestAdminSignOutUserPassesTheUserAndActor(t *testing.T) {
	svc := &fakeAdminService{}
	req := httptest.NewRequest(http.MethodPost, "/admin/api/users/5/sign-out", nil)
	req = req.WithContext(context.WithValue(req.Context(), constant.UserIDKey, 1))
	rec := httptest.NewRecorder()
	InitAdminRouter(svc, nil, nil, errorPage).ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || svc.signedOut != 5 || svc.actorID != 1 {
		t.Fatalf("want user 5 signed out by 1 (204), got %d: %d by %d",
			rec.Code, svc.signedOut, svc.actorID)
	}
}

// The app's signed-out notice asks who is signed in now, to carry on or reload as someone else.
func TestMeAnswersTheSignedInUserAndPermissions(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req = req.WithContext(context.WithValue(req.Context(), constant.UserAccessKey, types.UserAccess{
		UserID: 7, Username: "ada", RoleName: "Cashier",
		Permissions: map[string]bool{"stock:flag": true},
	}))
	rec := httptest.NewRecorder()
	InitDashboardRouter(nil).ServeHTTP(rec, req)
	var got struct {
		User struct {
			ID       int    `json:"id"`
			Username string `json:"username"`
			Role     string `json:"role"`
		} `json:"user"`
		Permissions map[string]bool `json:"permissions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("want 200 JSON, got %d %s", rec.Code, rec.Body.String())
	}
	if got.User.ID != 7 || got.User.Username != "ada" || got.User.Role != "Cashier" ||
		!got.Permissions["stock:flag"] {
		t.Fatalf("unexpected answer %+v", got)
	}
}
