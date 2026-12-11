package service

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"pharmacy/httperror"
	"pharmacy/model"
	"pharmacy/repository"
	"time"
)

type userService struct {
	repo   repository.PharmacyRepository
	limits LoginLimits
	now    func() time.Time
}

func NewUserService(repo repository.PharmacyRepository) *userService {
	return &userService{repo: repo, limits: DefaultLoginLimits, now: time.Now}
}

// AuthenticateUser checks a sign-in. clientAddr is the address the sign-in limits count, or ""
// when it isn't known. A locked username or address gets *LockedOutError before the password is
// looked at; so does the wrong password that reaches a limit.
func (s *userService) AuthenticateUser(
	ctx context.Context, user *model.User, clientAddr string,
) error {
	now := s.now()
	name := LoginUsername(user.UserName)
	attempt, err := s.startAttempt(ctx, name, clientAddr, now)
	if err != nil {
		log.Printf("sign-in: checking limits: %v", err)
		return httperror.ServerError("failed to sign in", err)
	}
	if !attempt.lockedUntil.IsZero() {
		return &LockedOutError{Until: attempt.lockedUntil, Now: now}
	}

	storedUser, err := s.repo.FetchUserWithPassword(ctx, user.UserName)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("sign-in: reading the user: %v", err)
		return httperror.ServerError("failed to sign in", err)
	}
	hash := storedUser.Password
	if !found {
		hash = unknownUserHash
	}
	correct, err := user.VerifyPassword(hash)
	if !found || err != nil || !correct {
		if err != nil {
			log.Printf("sign-in: checking the password of %q: %v", name, err)
		}
		if attempt.lockedUser {
			if auditErr := s.auditUserLock(ctx, name, attempt.newLockUntil); auditErr != nil {
				log.Printf("sign-in: auditing the lock of %q: %v", name, auditErr)
			}
		}
		if !attempt.newLockUntil.IsZero() {
			return &LockedOutError{Until: attempt.newLockUntil, Now: now}
		}
		return httperror.Unauthorized("invalid username or password", err)
	}
	s.clearFailures(ctx, name)

	user.ID = storedUser.ID
	user.RoleID = storedUser.RoleID
	user.RoleName = storedUser.RoleName
	user.Password = ""
	user.Permissions = storedUser.Permissions
	return nil
}
