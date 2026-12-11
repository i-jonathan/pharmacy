package service

import (
	"context"
	"fmt"
	"log"
	"math"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/model"
	"strings"
	"sync"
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

var (
	dummyHashOnce sync.Once
	dummyHash     string
)

// unknownUserHash is checked against when the username doesn't exist, so an unknown username
// takes as long to refuse as a wrong password and its answer doesn't show which names exist.
func unknownUserHash() string {
	dummyHashOnce.Do(func() {
		u := model.User{Password: "no user has this password"}
		if err := u.HashPassword(); err != nil {
			log.Printf("sign-in: making the unknown-user hash: %v", err)
		}
		dummyHash = u.Password
	})
	return dummyHash
}

// lockedUntil is when a lock on the username or the client address ends, or zero when neither
// is locked.
func (s *userService) lockedUntil(ctx context.Context, username, addr string) (time.Time, error) {
	keys := []string{usernameLockKey(username)}
	if addr != "" {
		keys = append(keys, addrLockKey(addr))
	}
	return s.repo.FetchLoginLockedUntil(ctx, keys, s.now())
}

// recordFailure counts a wrong password and locks the username or address that reached its
// limit, returning the lock's end (zero when nothing was locked). A username lock is audited
// against the user it stands for, whatever case it was typed in; an unknown username has nobody
// to audit.
func (s *userService) recordFailure(
	ctx context.Context, username, addr string,
) (time.Time, error) {
	now := s.now()
	name := LoginUsername(username)
	until := now.Add(s.limits.LockFor)
	locked := false
	err := runInTx(ctx, s.repo, "failed to record the sign-in", func(tx *sqlx.Tx) error {
		userFails, addrFails, err := s.repo.RecordLoginFailureTx(
			ctx, tx, name, addr, now, now.Add(-s.limits.Window), now.Add(-loginFailureKeep),
		)
		if err != nil {
			return err
		}
		if userFails >= s.limits.UserFailures {
			locked = true
			err := s.repo.LockLoginTx(ctx, tx, usernameLockKey(name), name, "", until)
			if err != nil {
				return err
			}
			userIDs, err := s.repo.FetchUserIDsByLoginNameTx(ctx, tx, name)
			if err != nil {
				return err
			}
			for _, userID := range userIDs {
				err = s.repo.InsertAuditLogTx(ctx, tx, types.AuditEntry{
					NoActor: true, EntityType: constant.AuditEntityUser, EntityID: userID,
					Action: constant.AuditActionLockedOut,
					Details: fmt.Appendf(nil, `{"failures":%d,"locked_until":%q}`,
						userFails, until.UTC().Format(time.RFC3339)),
				})
				if err != nil {
					return err
				}
			}
			log.Printf("sign-in: %q locked until %s after %d wrong passwords", name,
				until.Format(time.RFC3339), userFails)
		}
		if addr != "" && addrFails >= s.limits.AddrFailures {
			locked = true
			if err := s.repo.LockLoginTx(ctx, tx, addrLockKey(addr), "", addr, until); err != nil {
				return err
			}
			log.Printf("sign-in: address %s paused until %s after %d wrong passwords", addr,
				until.Format(time.RFC3339), addrFails)
		}
		return nil
	})
	if err != nil || !locked {
		return time.Time{}, err
	}
	return until, nil
}

// clearFailures forgets a username's wrong passwords after it signs in.
func (s *userService) clearFailures(ctx context.Context, username string) {
	err := runInTx(ctx, s.repo, "failed to clear sign-in failures", func(tx *sqlx.Tx) error {
		_, err := s.repo.ClearUsernameLoginLimitTx(
			ctx, tx, usernameLockKey(username), LoginUsername(username),
		)
		return err
	})
	if err != nil {
		log.Printf("sign-in: clearing the failures of %q: %v", LoginUsername(username), err)
	}
}
