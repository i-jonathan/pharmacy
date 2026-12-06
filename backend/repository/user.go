package repository

import (
	"context"
	"errors"
	"pharmacy/internal/types"
	"pharmacy/model"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

func (r *repo) FetchUserWithPassword(ctx context.Context, username string) (model.User, error) {
	var user model.User
	err := r.Data.GetContext(ctx, &user, fetchUserByNameQuery, username)
	if err != nil {
		return model.User{}, err
	}

	return user, nil
}

func (r *repo) BulkFetchUserByIDTx(
	ctx context.Context,
	tx *sqlx.Tx,
	userIDs []int,
) ([]model.User, error) {
	var users []model.User

	err := tx.SelectContext(ctx, &users, bulkFetchUserByIDQuery, pq.Array(userIDs))
	if err != nil {
		return nil, err
	}
	return users, nil
}

// ErrUsernameTaken is returned when a new user's username is already in use.
var ErrUsernameTaken = errors.New("username already exists")

// CreateUserTx inserts a user with its role and returns the new id. The unique index on
// username decides duplicates, so two admins adding the same name at once can't both succeed,
// and the role's foreign key decides whether the role exists (ErrInvalidReference).
func (r *repo) CreateUserTx(ctx context.Context, tx *sqlx.Tx, user model.User) (int, error) {
	var id int
	err := tx.GetContext(
		ctx, &id, createUserWithRoleQuery, user.UserName, user.Password, user.RoleID,
	)
	if isUniqueViolation(err) {
		return 0, ErrUsernameTaken
	}
	return id, mapForeignKeyError(err)
}

func (r *repo) FetchUsernameByID(ctx context.Context, userID int) (string, error) {
	var name string
	err := r.Data.GetContext(ctx, &name, usernameByIDQuery, userID)
	return name, err
}

func (r *repo) FetchRoleIDByName(ctx context.Context, name string) (int, error) {
	var id int
	err := r.Data.GetContext(ctx, &id, roleIDByNameQuery, name)
	return id, err
}

func (r *repo) FetchUsernamesByRole(ctx context.Context, roleID int) ([]string, error) {
	names := []string{}
	err := r.Data.SelectContext(ctx, &names, usernamesByRoleQuery, roleID)
	return names, err
}

func (r *repo) CreateSession(
	ctx context.Context, userID int, expiresAt time.Time,
) (int64, error) {
	var id int64
	err := r.Data.GetContext(ctx, &id, createSessionQuery, userID, expiresAt)
	return id, err
}

func (r *repo) FetchSessionAccess(
	ctx context.Context, sessionID int64,
) (types.UserAccess, error) {
	var row struct {
		UserID      int            `db:"user_id"`
		Username    string         `db:"username"`
		RoleName    string         `db:"role_name"`
		Permissions pq.StringArray `db:"permissions"`
	}
	if err := r.Data.GetContext(ctx, &row, fetchSessionAccessQuery, sessionID); err != nil {
		return types.UserAccess{}, err
	}
	perms := make(map[string]bool, len(row.Permissions))
	for _, key := range row.Permissions {
		// Lowercased as sign-in always has, so keys match internal/constant/permissions.go.
		perms[strings.ToLower(key)] = true
	}
	return types.UserAccess{
		UserID: row.UserID, Username: row.Username, RoleName: row.RoleName, Permissions: perms,
	}, nil
}

func (r *repo) EndSession(ctx context.Context, sessionID int64) error {
	_, err := r.Data.ExecContext(ctx, endSessionQuery, sessionID)
	return err
}

func (r *repo) EndUserSessionsTx(
	ctx context.Context, tx *sqlx.Tx, userID int, keep int64,
) (bool, error) {
	var exists bool
	if err := tx.GetContext(ctx, &exists, userExistsQuery, userID); err != nil || !exists {
		return false, err
	}
	_, err := tx.ExecContext(ctx, endUserSessionsQuery, userID, keep)
	return true, err
}
