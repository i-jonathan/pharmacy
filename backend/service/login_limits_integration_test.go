package service_test

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"pharmacy/httperror"
	"pharmacy/internal/testdb"
	"pharmacy/internal/types"
	"pharmacy/model"
	"pharmacy/repository"
	"pharmacy/service"

	"github.com/jmoiron/sqlx"
)

// loginClock is a clock the test moves by hand.
type loginClock struct{ t time.Time }

func (c *loginClock) now() time.Time          { return c.t }
func (c *loginClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newLoginClock() *loginClock { return &loginClock{t: time.Now().Truncate(time.Second)} }
func signIn(svc service.UserService, name, password, addr string) error {
	return svc.AuthenticateUser(context.Background(),
		&model.User{UserName: name, Password: password}, addr)
}

func addLoginUser(t *testing.T, db *sqlx.DB, name, password string) int {
	t.Helper()
	u := model.User{Password: password}
	if err := u.HashPassword(); err != nil {
		t.Fatal(err)
	}
	var id int
	err := db.Get(&id, `INSERT INTO users (username, password) VALUES ($1, $2) RETURNING id`,
		name, u.Password)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func wantUnauthorized(t *testing.T, err error, attempt string) {
	t.Helper()
	var httpErr *httperror.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Code != http.StatusUnauthorized {
		t.Fatalf("%s: want 401, got %v", attempt, err)
	}
}

func wantLocked(t *testing.T, err error, attempt string, seconds int) {
	t.Helper()
	var locked *service.LockedOutError
	if !errors.As(err, &locked) {
		t.Fatalf("%s: want locked out, got %v", attempt, err)
	}
	if seconds > 0 && locked.RetryAfterSeconds() != seconds {
		t.Fatalf("%s: want %d s to wait, got %d", attempt, seconds, locked.RetryAfterSeconds())
	}
}

func lockAudits(t *testing.T, db *sqlx.DB, userID int, action string) int {
	t.Helper()
	var n int
	err := db.Get(&n, `SELECT count(*) FROM audit_log WHERE entity_type = 'user' AND
		entity_id = $1 AND action = $2 AND actor_id IS NULL`, userID, action)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Five wrong passwords for one username in 15 minutes lock it for 15 minutes, even against the
// right password; the lock is audited; afterwards the right password works and clears the count.
func TestWrongPasswordsLockTheUsername(t *testing.T) {
	db := testdb.New(t, 0)
	clock := newLoginClock()
	svc := service.NewUserServiceAt(repository.NewStore(db), service.DefaultLoginLimits,
		clock.now)
	ada := addLoginUser(t, db, "ada", "calm river 47")

	for i := 1; i <= 4; i++ {
		wantUnauthorized(t, signIn(svc, "ada", "wrong", "192.0.2.1"), "wrong password")
		clock.advance(time.Minute)
	}
	// "Ada " is the same username to the limit.
	wantLocked(t, signIn(svc, "Ada ", "wrong", "192.0.2.2"), "fifth wrong password", 900)
	if lockAudits(t, db, ada, "locked_out") != 1 {
		t.Fatal("the lock should be audited once, with no actor")
	}

	clock.advance(14 * time.Minute)
	wantLocked(t, signIn(svc, "ada", "calm river 47", "192.0.2.3"), "right password, locked",
		60)

	clock.advance(time.Minute)
	if err := signIn(svc, "ada", "calm river 47", "192.0.2.3"); err != nil {
		t.Fatalf("the lock should have ended: %v", err)
	}
	// Signing in cleared the count: four more wrong passwords don't lock.
	for i := 1; i <= 4; i++ {
		wantUnauthorized(t, signIn(svc, "ada", "wrong", ""), "wrong after sign-in")
	}
}

// Failures older than the window don't count.
func TestOldFailuresDontCount(t *testing.T) {
	db := testdb.New(t, 0)
	clock := newLoginClock()
	svc := service.NewUserServiceAt(repository.NewStore(db), service.DefaultLoginLimits,
		clock.now)
	addLoginUser(t, db, "ada", "calm river 47")

	for i := 1; i <= 4; i++ {
		wantUnauthorized(t, signIn(svc, "ada", "wrong", ""), "wrong password")
	}
	clock.advance(16 * time.Minute)
	wantUnauthorized(t, signIn(svc, "ada", "wrong", ""), "wrong after the window")
}

// An unknown username locks the same way, so the answers don't show which names exist; there is
// no user to audit.
func TestUnknownUsernamesLockToo(t *testing.T) {
	db := testdb.New(t, 0)
	clock := newLoginClock()
	svc := service.NewUserServiceAt(repository.NewStore(db), service.DefaultLoginLimits,
		clock.now)
	for i := 1; i <= 4; i++ {
		wantUnauthorized(t, signIn(svc, "nobody", "guess", ""), "unknown user")
	}
	wantLocked(t, signIn(svc, "nobody", "guess", ""), "fifth try", 900)
	var n int
	if err := db.Get(&n, `SELECT count(*) FROM audit_log`); err != nil || n != 0 {
		t.Fatalf("an unknown username has nobody to audit, got %d rows (%v)", n, err)
	}
}

// Many wrong passwords from one address pause that address for every username, but not other
// addresses; an unknown address ("") is never paused.
func TestWrongPasswordsPauseTheAddress(t *testing.T) {
	db := testdb.New(t, 0)
	clock := newLoginClock()
	limits := service.DefaultLoginLimits
	limits.AddrFailures = 3
	svc := service.NewUserServiceAt(repository.NewStore(db), limits, clock.now)
	addLoginUser(t, db, "ada", "calm river 47")

	wantUnauthorized(t, signIn(svc, "bola", "x", "198.51.100.4"), "first")
	wantUnauthorized(t, signIn(svc, "chidi", "x", "198.51.100.4"), "second")
	wantLocked(t, signIn(svc, "dayo", "x", "198.51.100.4"), "third from the address", 900)
	wantLocked(t, signIn(svc, "ada", "calm river 47", "198.51.100.4"), "paused address", 900)
	if err := signIn(svc, "ada", "calm river 47", "198.51.100.5"); err != nil {
		t.Fatalf("another address should still sign in: %v", err)
	}

	// An admin sees the pause and can lift it.
	admin := service.NewAdminService(repository.NewStore(db), nil)
	pauses, err := admin.GetSignInPauses(context.Background())
	if err != nil || len(pauses) != 1 || pauses[0].Address != "198.51.100.4" {
		t.Fatalf("want the one paused address listed, got %+v (%v)", pauses, err)
	}
	if err := admin.ClearSignInPauses(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if err := signIn(svc, "ada", "calm river 47", "198.51.100.4"); err != nil {
		t.Fatalf("a lifted pause should let the address sign in: %v", err)
	}
	for i := 1; i <= 4; i++ {
		wantUnauthorized(t, signIn(svc, "user"+string(rune('a'+i)), "x", ""), "no address")
	}
}

// An admin can end a lock early; it is audited under the admin, and the user can sign in.
// Unlocking a user who isn't locked records nothing. The users list shows the lock.
func TestAdminUnlocksAUser(t *testing.T) {
	db := testdb.New(t, 0)
	store := repository.NewStore(db)
	clock := newLoginClock()
	svc := service.NewUserServiceAt(store, service.DefaultLoginLimits, clock.now)
	admin := service.NewAdminService(store, nil)
	ada := addLoginUser(t, db, "ada", "calm river 47")
	owner := addLoginUser(t, db, "owner", "owner pass 1")
	ctx := context.Background()

	var conflict *httperror.HTTPError
	if err := admin.UnlockUser(ctx, ada, owner); !errors.As(err, &conflict) ||
		conflict.Code != http.StatusConflict {
		t.Fatalf("unlocking a user who isn't locked should be 409, got %v", err)
	}
	var none int
	if err := db.Get(
		&none,
		`SELECT count(*) FROM audit_log WHERE action = 'unlocked'`,
	); err != nil ||
		none != 0 {
		t.Fatalf("unlocking an unlocked user should record nothing, got %d (%v)", none, err)
	}

	for i := 1; i <= 5; i++ {
		_ = signIn(svc, "ada", "wrong", "")
	}
	users, err := admin.GetUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if lockedUntil(users, "ada") == nil || lockedUntil(users, "owner") != nil {
		t.Fatalf("the users list should show ada's lock only, got %+v", users)
	}

	if err := admin.UnlockUser(ctx, ada, owner); err != nil {
		t.Fatal(err)
	}
	var n int
	err = db.Get(&n, `SELECT count(*) FROM audit_log WHERE entity_id = $1 AND
		action = 'unlocked' AND actor_id = $2`, ada, owner)
	if err != nil || n != 1 {
		t.Fatalf("the unlock should be audited under the admin, got %d (%v)", n, err)
	}
	if err := signIn(svc, "ada", "calm river 47", ""); err != nil {
		t.Fatalf("an unlocked user should sign in: %v", err)
	}

	var httpErr *httperror.HTTPError
	if err := admin.UnlockUser(ctx, 9999, owner); !errors.As(err, &httpErr) ||
		httpErr.Code != http.StatusNotFound {
		t.Fatalf("unlocking a missing user should be 404, got %v", err)
	}
}

func lockedUntil(users []types.UserListItem, name string) *time.Time {
	for _, u := range users {
		if u.Username == name {
			return u.LockedUntil
		}
	}
	return nil
}

// A burst of parallel guesses gets no more than the limit's worth of password checks: each
// attempt is counted before its password is looked at.
func TestParallelGuessesStopAtTheLimit(t *testing.T) {
	db := testdb.New(t, 0)
	svc := service.NewUserServiceAt(repository.NewStore(db), service.DefaultLoginLimits,
		time.Now)
	addLoginUser(t, db, "ada", "calm river 47")

	const tries = 20
	results := make(chan error, tries)
	var wg sync.WaitGroup
	for i := 0; i < tries; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- signIn(svc, "ada", "wrong", "")
		}()
	}
	wg.Wait()
	close(results)
	checked := 0
	for err := range results {
		var locked *service.LockedOutError
		var httpErr *httperror.HTTPError
		switch {
		case errors.As(err, &httpErr) && httpErr.Code == http.StatusUnauthorized:
			checked++
		case errors.As(err, &locked):
		default:
			t.Fatalf("want 401 or locked, got %v", err)
		}
	}
	if checked != service.DefaultLoginLimits.UserFailures-1 {
		t.Fatalf("want %d plain refusals before the lock, got %d",
			service.DefaultLoginLimits.UserFailures-1, checked)
	}
}
