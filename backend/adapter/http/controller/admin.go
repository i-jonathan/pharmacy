package controller

import (
	"errors"
	"net/http"
	"pharmacy/adapter/http/helper"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/service"
	"strconv"
)

type adminController struct {
	adminService service.AdminService
}

func NewAdminController(svc service.AdminService) *adminController {
	return &adminController{adminService: svc}
}

func (c *adminController) ListModules(w http.ResponseWriter, r *http.Request) {
	modules := c.adminService.GetModules(r.Context())
	helper.JSONResponse(w, http.StatusOK, modules)
}

func (c *adminController) ListPermissions(w http.ResponseWriter, r *http.Request) {
	permissions, err := c.adminService.GetPermissions(r.Context())
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to fetch permissions", err).JSONRespond(w)
		return
	}
	helper.JSONResponse(w, http.StatusOK, permissions)
}

func (c *adminController) CreatePermission(w http.ResponseWriter, r *http.Request) {
	var params types.CreatePermissionRequest
	if !decodeLimitedJSON(w, r, &params) {
		return
	}

	if err := c.adminService.CreatePermission(
		r.Context(), params.Resource, params.Action,
	); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to create permission", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]string{"message": "Permission created"})
}

func (c *adminController) DeletePermission(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid permission id", err).JSONRespond(w)
		return
	}

	if err := c.adminService.DeletePermission(r.Context(), id); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to delete permission", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]string{"message": "Permission deleted"})
}

func (c *adminController) AssignPermissionToRole(w http.ResponseWriter, r *http.Request) {
	permID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid permission id", err).JSONRespond(w)
		return
	}
	roleID, err := strconv.Atoi(r.PathValue("roleId"))
	if err != nil {
		httperror.BadRequest("invalid role id", err).JSONRespond(w)
		return
	}

	if err := c.adminService.AssignPermissionToRole(r.Context(), roleID, permID); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to assign permission", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]string{"message": "Permission assigned"})
}

func (c *adminController) RemovePermissionFromRole(w http.ResponseWriter, r *http.Request) {
	permID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid permission id", err).JSONRespond(w)
		return
	}
	roleID, err := strconv.Atoi(r.PathValue("roleId"))
	if err != nil {
		httperror.BadRequest("invalid role id", err).JSONRespond(w)
		return
	}

	if err := c.adminService.RemovePermissionFromRole(r.Context(), roleID, permID); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to remove permission", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]string{"message": "Permission removed"})
}

func (c *adminController) ListRoles(w http.ResponseWriter, r *http.Request) {
	roles, err := c.adminService.GetRoles(r.Context())
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to fetch roles", err).JSONRespond(w)
		return
	}
	helper.JSONResponse(w, http.StatusOK, roles)
}

func (c *adminController) ListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := c.adminService.GetUsers(r.Context())
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to fetch users", err).JSONRespond(w)
		return
	}
	helper.JSONResponse(w, http.StatusOK, users)
}

// CreateUser adds a staff account. The admin making the request is recorded as the actor.
func (c *adminController) CreateUser(w http.ResponseWriter, r *http.Request) {
	actorID, ok := r.Context().Value(constant.UserIDKey).(int)
	if !ok || actorID <= 0 {
		httperror.Unauthorized("sign in to add users", nil).JSONRespond(w)
		return
	}

	var params types.CreateUserRequest
	if !decodeLimitedJSON(w, r, &params) {
		return
	}
	id, err := c.adminService.CreateUser(r.Context(), params, actorID)
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to create user", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusCreated, map[string]int{"id": id})
}

func (c *adminController) UpdateUserRole(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid user id", err).JSONRespond(w)
		return
	}

	var params types.UpdateUserRoleRequest
	if !decodeLimitedJSON(w, r, &params) {
		return
	}

	if err := c.adminService.UpdateUserRole(r.Context(), userID, params.RoleID); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to update user role", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]string{"message": "User role updated"})
}

func (c *adminController) ResetUserPassword(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid user id", err).JSONRespond(w)
		return
	}

	var params types.ResetPasswordRequest
	if !decodeLimitedJSON(w, r, &params) {
		return
	}

	if err := c.adminService.ResetUserPassword(
		r.Context(), userID, params.NewPassword,
	); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to reset password", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(
		w, http.StatusOK, map[string]string{"message": "Password reset successfully"},
	)
}

// UnlockUser ends a user's sign-in lock early (T-150).
func (c *adminController) UnlockUser(w http.ResponseWriter, r *http.Request) {
	actorID, ok := r.Context().Value(constant.UserIDKey).(int)
	if !ok || actorID <= 0 {
		httperror.Unauthorized("sign in to unlock users", nil).JSONRespond(w)
		return
	}
	userID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || userID <= 0 {
		httperror.BadRequest("invalid user id", err).JSONRespond(w)
		return
	}
	if err := c.adminService.UnlockUser(r.Context(), userID, actorID); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to unlock the user", err).JSONRespond(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListSignInPauses lists the client addresses whose sign-ins are paused (T-150).
func (c *adminController) ListSignInPauses(w http.ResponseWriter, r *http.Request) {
	pauses, err := c.adminService.GetSignInPauses(r.Context())
	if err != nil {
		var httperr *httperror.HTTPError
		if !errors.As(err, &httperr) {
			httperr = httperror.ServerError("failed to read sign-in pauses", err)
		}
		httperr.JSONRespond(w)
		return
	}
	helper.JSONResponse(w, http.StatusOK, pauses)
}

// ClearSignInPauses lifts every address pause (T-150).
func (c *adminController) ClearSignInPauses(w http.ResponseWriter, r *http.Request) {
	actorID, ok := r.Context().Value(constant.UserIDKey).(int)
	if !ok || actorID <= 0 {
		httperror.Unauthorized("sign in to lift sign-in pauses", nil).JSONRespond(w)
		return
	}
	if err := c.adminService.ClearSignInPauses(r.Context(), actorID); err != nil {
		var httperr *httperror.HTTPError
		if !errors.As(err, &httperr) {
			httperr = httperror.ServerError("failed to lift sign-in pauses", err)
		}
		httperr.JSONRespond(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SignOutUser ends every session of a user, on every device.
func (c *adminController) SignOutUser(w http.ResponseWriter, r *http.Request) {
	actorID, ok := r.Context().Value(constant.UserIDKey).(int)
	if !ok || actorID <= 0 {
		httperror.Unauthorized("sign in to sign users out", nil).JSONRespond(w)
		return
	}
	userID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || userID <= 0 {
		httperror.BadRequest("invalid user id", err).JSONRespond(w)
		return
	}
	if err := c.adminService.SignOutUser(r.Context(), userID, actorID); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to sign the user out", err).JSONRespond(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *adminController) ListCategories(w http.ResponseWriter, r *http.Request) {
	categories, err := c.adminService.GetCategories(r.Context())
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to fetch categories", err).JSONRespond(w)
		return
	}
	helper.JSONResponse(w, http.StatusOK, categories)
}

func (c *adminController) CreateCategory(w http.ResponseWriter, r *http.Request) {
	var params types.CreateCategoryRequest
	if !decodeLimitedJSON(w, r, &params) {
		return
	}

	if err := c.adminService.CreateCategory(r.Context(), params.Name); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to create category", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]string{"message": "Category created"})
}

func (c *adminController) UpdateCategory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid category id", err).JSONRespond(w)
		return
	}

	var params types.UpdateCategoryRequest
	if !decodeLimitedJSON(w, r, &params) {
		return
	}

	if err := c.adminService.UpdateCategory(r.Context(), id, params.Name); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to update category", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]string{"message": "Category updated"})
}

func (c *adminController) DeleteCategory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid category id", err).JSONRespond(w)
		return
	}

	if err := c.adminService.DeleteCategory(r.Context(), id); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to delete category", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]string{"message": "Category deleted"})
}
