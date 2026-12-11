package router

import (
	"html/template"
	"net/http"
	"pharmacy/adapter/http/controller"
	"pharmacy/httperror"
	"pharmacy/service"
)

func InitAdminRouter(
	svc service.AdminService, backups service.BackupService, store service.StoreSettingsService,
	tmpl *template.Template,
) http.Handler {
	ctrl := controller.NewAdminController(svc)

	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/modules", ctrl.ListModules)

	mux.HandleFunc("GET /api/permissions", ctrl.ListPermissions)
	mux.HandleFunc("POST /api/permissions", ctrl.CreatePermission)
	mux.HandleFunc("DELETE /api/permissions/{id}", ctrl.DeletePermission)
	mux.HandleFunc("POST /api/permissions/{id}/role/{roleId}", ctrl.AssignPermissionToRole)
	mux.HandleFunc("DELETE /api/permissions/{id}/role/{roleId}", ctrl.RemovePermissionFromRole)

	mux.HandleFunc("GET /api/roles", ctrl.ListRoles)

	mux.HandleFunc("GET /api/users", ctrl.ListUsers)
	mux.HandleFunc("POST /api/users", ctrl.CreateUser)
	mux.HandleFunc("POST /api/users/{id}/role", ctrl.UpdateUserRole)
	mux.HandleFunc("POST /api/users/{id}/reset-password", ctrl.ResetUserPassword)
	mux.HandleFunc("POST /api/users/{id}/sign-out", ctrl.SignOutUser)
	mux.HandleFunc("POST /api/users/{id}/unlock", ctrl.UnlockUser)
	mux.HandleFunc("GET /api/sign-in-pauses", ctrl.ListSignInPauses)
	mux.HandleFunc("DELETE /api/sign-in-pauses", ctrl.ClearSignInPauses)

	mux.HandleFunc("GET /api/categories", ctrl.ListCategories)
	mux.HandleFunc("POST /api/categories", ctrl.CreateCategory)
	mux.HandleFunc("PUT /api/categories/{id}", ctrl.UpdateCategory)
	mux.HandleFunc("DELETE /api/categories/{id}", ctrl.DeleteCategory)

	if store != nil {
		storeCtrl := controller.NewStoreSettingsController(store)
		mux.HandleFunc("GET /api/store-settings", storeCtrl.Get)
		mux.HandleFunc("PUT /api/store-settings", storeCtrl.Update)
	}

	if backups != nil {
		backupCtrl := controller.NewBackupController(backups)
		mux.HandleFunc("GET /api/backups", backupCtrl.Status)
		mux.HandleFunc("GET /api/backups/warning", backupCtrl.Warning)
		mux.HandleFunc("POST /api/backups", backupCtrl.RunNow)
	}

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httperror.NotFound("Admin Page Not Found", nil).Render(w, r, tmpl)
	})

	return http.StripPrefix("/admin", mux)
}
