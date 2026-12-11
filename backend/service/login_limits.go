package service

import (
	"context"
	"fmt"
	"log"
	"math"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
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

// unknownUserHash is an Argon2id hash (same settings as model.HashPassword) of a random password
// nobody knows. An unknown username is checked against it, so it takes as long to refuse as a
// wrong password and the answer doesn't show which names exist.
const unknownUserHash = "$argon2id$v=19$m=65536,t=3,p=2$n3tDtG9sfT4HLSvZKOluuQ$" +
	"ReRcik8I4TeFvIH9TJPA/2XjJ+V0nqRorwZQKpJl0BM"

// keyedMutex hands out one mutex per key, dropped again once nobody holds or waits for it.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*keyedEntry
}

type keyedEntry struct {
	sync.Mutex
	users int
}

func (k *keyedMutex) lock(key string) func() {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = map[string]*keyedEntry{}
	}
	e := k.locks[key]
	if e == nil {
		e = &keyedEntry{}
		k.locks[key] = e
	}
	e.users++
	k.mu.Unlock()

	e.Lock()
	return func() {
		e.Unlock()
		k.mu.Lock()
		if e.users--; e.users == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

// signInTurns makes sign-ins for the same username, and from the same address, take turns: the
// lock check, the password check and the count happen as one step, so parallel guesses can't all
// pass the check before any is counted. In-process, as one server process is assumed
// (docs/deployment.md). A request takes its username's turn before its address's, so two
// requests never wait on each other in a circle.
var signInTurns struct{ users, addrs keyedMutex }

func takeSignInTurn(name, addr string) func() {
	releaseUser := signInTurns.users.lock(name)
	if addr == "" {
		return releaseUser
	}
	releaseAddr := signInTurns.addrs.lock(addr)
	return func() {
		releaseAddr()
		releaseUser()
	}
}

// lockedUntil is when a lock on the username or the address ends, or zero when neither is locked.
func (s *userService) lockedUntil(
	ctx context.Context, name, addr string, now time.Time,
) (time.Time, error) {
	keys := []string{usernameLockKey(name)}
	if addr != "" {
		keys = append(keys, addrLockKey(addr))
	}
	return s.repo.FetchLoginLockedUntil(ctx, keys, now)
}

// recordFailure counts a wrong password and locks the username or address that reached its
// limit, returning the lock's end (zero when nothing was locked). A username lock is audited
// with it.
func (s *userService) recordFailure(
	ctx context.Context, name, addr string, now time.Time,
) (time.Time, error) {
	var newLock time.Time
	err := runInTx(ctx, s.repo, "failed to record the sign-in", func(tx *sqlx.Tx) error {
		userFails, addrFails, err := s.repo.RecordLoginFailureTx(
			ctx, tx, name, addr, now, now.Add(-s.limits.Window), now.Add(-loginFailureKeep),
		)
		if err != nil {
			return err
		}
		until := now.Add(s.limits.LockFor)
		if userFails >= s.limits.UserFailures {
			if err := s.repo.LockLoginTx(
				ctx,
				tx,
				usernameLockKey(name),
				name,
				"",
				until,
			); err != nil {
				return err
			}
			if err := s.auditUserLockTx(ctx, tx, name, until); err != nil {
				return err
			}
			newLock = until
			log.Printf("sign-in: %q locked until %s", name, until.Format(time.RFC3339))
		}
		if addr != "" && addrFails >= s.limits.AddrFailures {
			if err := s.repo.LockLoginTx(ctx, tx, addrLockKey(addr), "", addr, until); err != nil {
				return err
			}
			newLock = until
			log.Printf("sign-in: address %s paused until %s after %d wrong passwords", addr,
				until.Format(time.RFC3339), addrFails)
		}
		return nil
	})
	return newLock, err
}

// auditUserLockTx records, against every user the username stands for in any case, that wrong
// passwords locked it. An unknown username has nobody to audit.
func (s *userService) auditUserLockTx(
	ctx context.Context, tx *sqlx.Tx, name string, until time.Time,
) error {
	userIDs, err := s.repo.FetchUserIDsByLoginNameTx(ctx, tx, name)
	if err != nil {
		return err
	}
	for _, userID := range userIDs {
		err = s.repo.InsertAuditLogTx(ctx, tx, types.AuditEntry{
			NoActor: true, EntityType: constant.AuditEntityUser, EntityID: userID,
			Action:  constant.AuditActionLockedOut,
			Details: fmt.Appendf(nil, `{"locked_until":%q}`, until.UTC().Format(time.RFC3339)),
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// clearFailures forgets a username's wrong passwords after it signs in.
func (s *userService) clearFailures(ctx context.Context, name string) {
	err := runInTx(ctx, s.repo, "failed to clear sign-in failures", func(tx *sqlx.Tx) error {
		_, err := s.repo.ClearUsernameLoginLimitTx(ctx, tx, usernameLockKey(name), name)
		return err
	})
	if err != nil {
		log.Printf("sign-in: clearing the failures of %q: %v", name, err)
	}
}
