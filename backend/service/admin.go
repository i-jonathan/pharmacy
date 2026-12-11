package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/model"
	"pharmacy/repository"
	"slices"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

type adminService struct {
	repo repository.PharmacyRepository
	// access is the server's access cache, cleared by every change to who may do what. Nil for
	// the create-admin command, which runs without a server.
	access AccessService
}

func NewAdminService(repo repository.PharmacyRepository, access AccessService) AdminService {
	return &adminService{repo: repo, access: access}
}

// forget makes the user's next request read their access again.
func (s *adminService) forget(userID int) {
	if s.access != nil {
		s.access.Forget(userID)
	}
}

// forgetAll makes every user's next request read their access again: a role's permissions changed.
func (s *adminService) forgetAll() {
	if s.access != nil {
		s.access.ForgetAll()
	}
}

func (s *adminService) GetModules(_ context.Context) []types.AdminModuleInfo {
	return []types.AdminModuleInfo{
		{
			Name:        "Permissions",
			Description: "Manage access permissions and assign them to roles",
			Icon:        "shield",
			Path:        "permissions",
		},
		{
			Name:        "Roles",
			Description: "View roles and their permission assignments",
			Icon:        "users",
			Path:        "roles",
		},
		{
			Name:        "Users",
			Description: "Manage users, change roles, reset passwords",
			Icon:        "user-cog",
			Path:        "users",
		},
		{
			Name:        "Categories",
			Description: "Manage product categories",
			Icon:        "tags",
			Path:        "categories",
		},
		{
			Name:        "Store",
			Description: "The pharmacy's name, address and phone, and the receipt footer",
			Icon:        "store",
			Path:        "store",
		},
		{
			Name:        "Backups",
			Description: "Daily database backups, the copy, and Back up now",
			Icon:        "database-backup",
			Path:        "backups",
		},
	}
}

func (s *adminService) GetPermissions(ctx context.Context) ([]types.PermissionInfo, error) {
	perms, err := s.repo.GetAllPermissions(ctx)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch permissions", err)
	}

	result := make([]types.PermissionInfo, 0, len(perms))
	for _, p := range perms {
		result = append(result, types.PermissionInfo{
			ID:       p.ID,
			Resource: p.Resource,
			Action:   p.Action,
		})
	}
	return result, nil
}

func (s *adminService) CreatePermission(ctx context.Context, resource, action string) error {
	resource = strings.TrimSpace(resource)
	action = strings.TrimSpace(action)

	if resource == "" || action == "" {
		return httperror.BadRequest("resource and action are required", nil)
	}

	_, err := s.repo.CreatePermission(ctx, resource, action)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to create permission", err)
	}
	return nil
}

func (s *adminService) DeletePermission(ctx context.Context, id int) error {
	err := s.repo.DeletePermission(ctx, id)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to delete permission", err)
	}
	s.forgetAll()
	return nil
}

func (s *adminService) GetRolePermissions(
	ctx context.Context, roleID int,
) ([]types.PermissionInfo, error) {
	perms, err := s.repo.GetRolePermissions(ctx, roleID)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch role permissions", err)
	}

	result := make([]types.PermissionInfo, 0, len(perms))
	for _, p := range perms {
		result = append(result, types.PermissionInfo{
			ID:       p.ID,
			Resource: p.Resource,
			Action:   p.Action,
		})
	}
	return result, nil
}

func (s *adminService) AssignPermissionToRole(ctx context.Context, roleID, permissionID int) error {
	err := s.repo.AssignPermissionToRole(ctx, roleID, permissionID)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to assign permission", err)
	}
	s.forgetAll()
	return nil
}

func (s *adminService) RemovePermissionFromRole(
	ctx context.Context, roleID, permissionID int,
) error {
	err := s.repo.RemovePermissionFromRole(ctx, roleID, permissionID)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to remove permission", err)
	}
	s.forgetAll()
	return nil
}

func (s *adminService) GetRoles(ctx context.Context) ([]types.RoleWithPermissions, error) {
	roles, err := s.repo.GetAllRolesWithPermissions(ctx)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch roles", err)
	}
	return roles, nil
}

func (s *adminService) GetUsers(ctx context.Context) ([]types.UserListItem, error) {
	users, err := s.repo.ListUsers(ctx)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch users", err)
	}
	// A failed read of the locks still lists the users, just without their locks.
	locks, err := s.repo.FetchLoginLocks(ctx, time.Now())
	if err != nil {
		log.Printf("users: reading sign-in locks: %v", err)
	}
	for i := range users {
		if until, ok := locks[usernameLockKey(users[i].Username)]; ok {
			users[i].LockedUntil = &until
		}
	}
	return users, nil
}

// UnlockUser ends the user's sign-in lock and forgets their wrong passwords, so they can try
// again at once. A user who isn't locked still has their wrong passwords forgotten, and gets a
// 409 that points at address pauses, the other thing that refuses a sign-in as too many
// attempts.
func (s *adminService) UnlockUser(ctx context.Context, userID, actorID int) error {
	username, err := s.repo.FetchUsernameByID(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return httperror.NotFound("user not found", err)
	}
	if err != nil {
		return httperror.ServerError("failed to unlock the user", err)
	}
	wasLocked := false
	err = runInTx(ctx, s.repo, "failed to unlock the user", func(tx *sqlx.Tx) error {
		var err error
		wasLocked, err = s.repo.ClearUsernameLoginLimitTx(
			ctx, tx, usernameLockKey(username), LoginUsername(username),
		)
		if err != nil {
			return httperror.ServerError("failed to unlock the user", err)
		}
		if !wasLocked {
			return nil
		}
		return appendAudit(ctx, s.repo, tx, actorID, constant.AuditEntityUser, userID,
			constant.AuditActionUnlocked, "", struct{}{})
	})
	if err != nil {
		return err
	}
	if !wasLocked {
		// Their wrong passwords are forgotten all the same.
		return httperror.Conflict("They aren't locked. If sign-in still says too many "+
			"attempts, sign-ins from their address are paused: lift the pause on this page.", nil)
	}
	return nil
}

func (s *adminService) UpdateUserRole(ctx context.Context, userID, roleID int) error {
	err := s.repo.UpdateUserRole(ctx, userID, roleID)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to update user role", err)
	}
	s.forget(userID)
	return nil
}

func (s *adminService) ResetUserPassword(
	ctx context.Context, userID int, newPassword string,
) error {
	username, err := s.repo.FetchUsernameByID(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return httperror.NotFound("user not found", err)
	}
	if err != nil {
		return httperror.ServerError("failed to fetch user", err)
	}
	// Stored exactly as typed: login compares the untrimmed password.
	u := model.User{UserName: username, Password: newPassword}
	if err := u.ValidatePassword(); err != nil {
		return httperror.BadRequest(err.Error(), err)
	}

	if err := u.HashPassword(); err != nil {
		log.Println(err)
		return httperror.ServerError("failed to hash password", err)
	}

	// Also ends the user's sessions (updateUserPasswordQuery): a cookie signed in under the old
	// password stops working.
	err = s.repo.UpdateUserPassword(ctx, userID, u.Password, ownSession(ctx, userID))
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to update password", err)
	}
	s.forget(userID)
	return nil
}

// ownSession is the caller's own session id when they act on their own account, so a password
// reset or sign-out-everywhere ends their other sessions but not the one they are using (ASVS
// 3.3.3); 0 otherwise.
func ownSession(ctx context.Context, userID int) int64 {
	if caller, _ := ctx.Value(constant.UserIDKey).(int); caller != userID {
		return 0
	}
	id, _ := ctx.Value(constant.SessionContextKey).(int64)
	return id
}

// SignOutUser ends every session of the user on every device (but the admin's own, when it is
// their account), and records which admin did it.
func (s *adminService) SignOutUser(ctx context.Context, userID, actorID int) error {
	err := runInTx(ctx, s.repo, "failed to sign the user out", func(tx *sqlx.Tx) error {
		found, err := s.repo.EndUserSessionsTx(ctx, tx, userID, ownSession(ctx, userID))
		if err != nil {
			return httperror.ServerError("failed to sign the user out", err)
		}
		if !found {
			return httperror.NotFound("user not found", nil)
		}
		return appendAudit(ctx, s.repo, tx, actorID, constant.AuditEntityUser, userID,
			constant.AuditActionSignedOutEverywhere, "", struct{}{})
	})
	if err != nil {
		return err
	}
	s.forget(userID)
	return nil
}

// GetSignInPauses lists the client addresses whose sign-ins are paused (T-150), soonest end
// first.
func (s *adminService) GetSignInPauses(ctx context.Context) ([]types.SignInPause, error) {
	locks, err := s.repo.FetchLoginLocks(ctx, time.Now())
	if err != nil {
		return nil, httperror.ServerError("failed to read sign-in pauses", err)
	}
	pauses := []types.SignInPause{}
	for key, until := range locks {
		if addr, ok := strings.CutPrefix(key, "addr:"); ok {
			pauses = append(pauses, types.SignInPause{Address: addr, PausedUntil: until})
		}
	}
	slices.SortFunc(pauses, func(a, b types.SignInPause) int {
		return a.PausedUntil.Compare(b.PausedUntil)
	})
	return pauses, nil
}

// ClearSignInPauses lifts every address pause, logged under the admin (an address belongs to no
// user, so there is nothing to audit it against).
func (s *adminService) ClearSignInPauses(ctx context.Context, actorID int) error {
	n, err := s.repo.ClearAddrLoginLocks(ctx)
	if err != nil {
		return httperror.ServerError("failed to lift sign-in pauses", err)
	}
	log.Printf("sign-in: user %d lifted %d address pauses", actorID, n)
	return nil
}

func (s *adminService) GetCategories(ctx context.Context) ([]types.CategoryListItem, error) {
	cats, err := s.repo.FetchProductCategories(ctx)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch categories", err)
	}

	result := make([]types.CategoryListItem, 0, len(cats))
	for _, c := range cats {
		result = append(result, types.CategoryListItem{
			ID:        c.ID,
			Name:      c.Name,
			CreatedAt: c.CreatedAt,
		})
	}
	return result, nil
}

func (s *adminService) CreateCategory(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return httperror.BadRequest("category name is required", nil)
	}

	_, err := s.repo.CreateCategory(ctx, name)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to create category", err)
	}
	return nil
}

func (s *adminService) UpdateCategory(ctx context.Context, id int, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return httperror.BadRequest("category name is required", nil)
	}

	err := s.repo.UpdateCategory(ctx, id, name)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to update category", err)
	}
	return nil
}

func (s *adminService) DeleteCategory(ctx context.Context, id int) error {
	err := s.repo.DeleteCategory(ctx, id)
	if err != nil {
		log.Println(err)
		errMsg := err.Error()
		if strings.Contains(errMsg, "foreign key") || strings.Contains(errMsg, "constraint") {
			return httperror.BadRequest(
				"cannot delete category: it is used by existing products", err,
			)
		}
		return httperror.ServerError("failed to delete category", err)
	}
	return nil
}

// CreateUser adds a staff account with its role and starting password, and records who added
// it. actorID is 0 when there is no signed-in user (the create-admin command).
func (s *adminService) CreateUser(
	ctx context.Context, req types.CreateUserRequest, actorID int,
) (int, error) {
	user := model.User{UserName: strings.TrimSpace(req.Username), Password: req.Password}
	if err := user.ValidateUsername(); err != nil {
		return 0, httperror.BadRequest(err.Error(), err)
	}
	if err := user.ValidatePassword(); err != nil {
		return 0, httperror.BadRequest(err.Error(), err)
	}
	if req.RoleID <= 0 {
		return 0, httperror.BadRequest("choose a role", nil)
	}
	if actorID < 0 {
		return 0, httperror.BadRequest("invalid actor", nil)
	}

	// Hash before opening the transaction: Argon2id is slow on purpose, and a connection
	// shouldn't be held while it runs.
	if err := user.HashPassword(); err != nil {
		return 0, httperror.ServerError("failed to hash password", err)
	}

	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return 0, httperror.ServerError("failed to start transaction", err)
	}
	committed := false
	defer func() {
		if !committed {
			s.repo.RollbackTx(tx)
		}
	}()

	user.RoleID = req.RoleID
	id, err := s.repo.CreateUserTx(ctx, tx, user)
	if errors.Is(err, repository.ErrUsernameTaken) {
		return 0, httperror.NewHttpError(http.StatusConflict, "username already exists", nil)
	}
	if errors.Is(err, repository.ErrInvalidReference) {
		return 0, httperror.BadRequest("that role does not exist", err)
	}
	if err != nil {
		log.Println(err)
		return 0, httperror.ServerError("failed to create user", err)
	}

	facts := map[string]any{"username": user.UserName, "role_id": req.RoleID}
	if req.Recovery {
		facts["recovery"] = true
	}
	details, err := json.Marshal(facts)
	if err != nil {
		return 0, httperror.ServerError("failed to record audit entry", err)
	}
	err = s.repo.InsertAuditLogTx(ctx, tx, types.AuditEntry{
		ActorID:    actorID,
		NoActor:    actorID == 0,
		EntityType: constant.AuditEntityUser,
		EntityID:   id,
		Action:     constant.AuditCreated,
		Details:    details,
	})
	if err != nil {
		return 0, httperror.ServerError("failed to record audit entry", err)
	}

	if err = s.repo.CommitTx(tx); err != nil {
		return 0, httperror.ServerError("failed to create user", err)
	}
	committed = true
	return id, nil
}
