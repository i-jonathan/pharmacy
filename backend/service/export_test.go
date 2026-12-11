package service

import (
	"pharmacy/repository"
	"time"
)

// NewUserServiceAt is NewUserService with its own limits and clock, for tests.
func NewUserServiceAt(
	repo repository.PharmacyRepository, limits LoginLimits, now func() time.Time,
) UserService {
	return &userService{repo: repo, limits: limits, now: now}
}
