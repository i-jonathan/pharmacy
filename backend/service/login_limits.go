package service

import (
	"context"
	"fmt"
	"log"
	"math"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// LoginLimits are the sign-in limits (T-150): UserFailures wrong passwords for one username, or
// AddrFailures from one client address, within Window lock that username or address for LockFor.
type LoginLimits struct {
	UserFailures int
	AddrFailures int
	Window       time.Duration
	LockFor      time.Duration
}

// DefaultLoginLimits: 5 per username and 30 per address in 15 minutes, locked for 15 minutes.
var DefaultLoginLimits = LoginLimits{
	UserFailures: 5,
	AddrFailures: 30,
	Window:       15 * time.Minute,
	LockFor:      15 * time.Minute,
}

// loginFailureKeep is how long failures and ended locks are kept before they are removed.
const loginFailureKeep = 24 * time.Hour

// LockedOutError refuses a sign-in while its username or client address is locked.
type LockedOutError struct {
	Until time.Time
	Now   time.Time
}

func (e *LockedOutError) Error() string {
	return fmt.Sprintf("sign-in locked until %s", e.Until.Format(time.RFC3339))
}

// RetryAfterSeconds is the whole seconds left, at least 1.
func (e *LockedOutError) RetryAfterSeconds() int {
	return max(1, int(math.Ceil(e.Until.Sub(e.Now).Seconds())))
}

// Message tells the user how many minutes to wait, rounded up.
func (e *LockedOutError) Message() string {
	minutes := (e.RetryAfterSeconds() + 59) / 60
	if minutes == 1 {
		return "Too many attempts. Try again in 1 minute."
	}
	return fmt.Sprintf("Too many attempts. Try again in %d minutes.", minutes)
}

// LoginUsername is the form a username is counted and locked under: trimmed and lower-cased, so
// "Ada" and "ada " share one count.
func LoginUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

func usernameLockKey(username string) string { return "user:" + LoginUsername(username) }

func addrLockKey(addr string) string { return "addr:" + addr }

// unknownUserHash is an Argon2id hash (same settings as model.HashPassword) of a random password
// nobody knows. An unknown username is checked against it, so it takes as long to refuse as a
// wrong password and the answer doesn't show which names exist.
const unknownUserHash = "$argon2id$v=19$m=65536,t=3,p=2$n3tDtG9sfT4HLSvZKOluuQ$" +
	"ReRcik8I4TeFvIH9TJPA/2XjJ+V0nqRorwZQKpJl0BM"

// loginAttempt is what startAttempt decided for one sign-in.
type loginAttempt struct {
	// lockedUntil is set when a lock already running refuses the attempt.
	lockedUntil time.Time
	// newLockUntil is set when this attempt reached a limit and locked; lockedUser says the
	// username was locked (to be audited if the password turns out wrong).
	newLockUntil time.Time
	lockedUser   bool
}

// startAttempt counts a sign-in attempt before its password is checked, so parallel guesses
// can't all get through before any is counted: it waits for other attempts on the same username
// and address, refuses if either is locked, and otherwise records the attempt as a failure
// (removed again if the password is right) and locks whatever reaches its limit.
func (s *userService) startAttempt(
	ctx context.Context, name, addr string, now time.Time,
) (loginAttempt, error) {
	var a loginAttempt
	keys := []string{usernameLockKey(name)}
	if addr != "" {
		keys = append(keys, addrLockKey(addr))
	}
	err := runInTx(ctx, s.repo, "failed to check the sign-in", func(tx *sqlx.Tx) error {
		if err := s.repo.HoldLoginKeysTx(ctx, tx, keys); err != nil {
			return err
		}
		until, err := s.repo.FetchLoginLockedUntilTx(ctx, tx, keys, now)
		if err != nil {
			return err
		}
		if !until.IsZero() {
			a.lockedUntil = until
			return nil
		}
		userFails, addrFails, err := s.repo.RecordLoginFailureTx(
			ctx, tx, name, addr, now, now.Add(-s.limits.Window), now.Add(-loginFailureKeep),
		)
		if err != nil {
			return err
		}
		lockUntil := now.Add(s.limits.LockFor)
		if userFails >= s.limits.UserFailures {
			err := s.repo.LockLoginTx(ctx, tx, usernameLockKey(name), name, "", lockUntil)
			if err != nil {
				return err
			}
			a.newLockUntil, a.lockedUser = lockUntil, true
		}
		if addr != "" && addrFails >= s.limits.AddrFailures {
			if err := s.repo.LockLoginTx(
				ctx,
				tx,
				addrLockKey(addr),
				"",
				addr,
				lockUntil,
			); err != nil {
				return err
			}
			a.newLockUntil = lockUntil
			log.Printf("sign-in: address %s paused until %s after %d attempts", addr,
				lockUntil.Format(time.RFC3339), addrFails)
		}
		return nil
	})
	return a, err
}

// auditUserLock records, against every user the username stands for in any case, that wrong
// passwords locked it. An unknown username has nobody to audit.
func (s *userService) auditUserLock(ctx context.Context, name string, until time.Time) error {
	log.Printf("sign-in: %q locked until %s", name, until.Format(time.RFC3339))
	return runInTx(ctx, s.repo, "failed to record the lock", func(tx *sqlx.Tx) error {
		userIDs, err := s.repo.FetchUserIDsByLoginNameTx(ctx, tx, name)
		if err != nil {
			return err
		}
		for _, userID := range userIDs {
			err = s.repo.InsertAuditLogTx(ctx, tx, types.AuditEntry{
				NoActor: true, EntityType: constant.AuditEntityUser, EntityID: userID,
				Action: constant.AuditActionLockedOut,
				Details: fmt.Appendf(nil, `{"locked_until":%q}`,
					until.UTC().Format(time.RFC3339)),
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// clearFailures forgets a username's wrong passwords, and this attempt, after it signs in; a
// lock this attempt set on the username goes too.
func (s *userService) clearFailures(ctx context.Context, name string) {
	err := runInTx(ctx, s.repo, "failed to clear sign-in failures", func(tx *sqlx.Tx) error {
		_, err := s.repo.ClearUsernameLoginLimitTx(ctx, tx, usernameLockKey(name), name)
		return err
	})
	if err != nil {
		log.Printf("sign-in: clearing the failures of %q: %v", name, err)
	}
}
