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
// looked at; so does the wrong password that reaches a limit. Only a wrong password counts: a
// right one, or a check that fails on the server's side, leaves the counts as they were.
func (s *userService) AuthenticateUser(
	ctx context.Context, user *model.User, clientAddr string,
) error {
	name := LoginUsername(user.UserName)
	defer takeSignInTurn(name, clientAddr)()
	now := s.now()
	until, err := s.lockedUntil(ctx, name, clientAddr, now)
	if err != nil {
		log.Printf("sign-in: reading locks: %v", err)
		return httperror.ServerError("failed to sign in", err)
	}
	if !until.IsZero() {
		return &LockedOutError{Until: until, Now: now}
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
		locked, recErr := s.recordFailure(ctx, name, clientAddr, now)
		if recErr != nil {
			log.Printf("sign-in: recording a failure: %v", recErr)
			return httperror.ServerError("failed to sign in", recErr)
		}
		if !locked.IsZero() {
			return &LockedOutError{Until: locked, Now: now}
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
