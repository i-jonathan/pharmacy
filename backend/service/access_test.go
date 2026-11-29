package service

import (
	"context"
	"database/sql"
	"errors"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

// fakeSessionRepo keeps sessions and users' access in maps and counts the reads.
type fakeSessionRepo struct {
	repository.PharmacyRepository

	users    map[int]types.UserAccess
	sessions map[int64]int // open session id -> user id
	nextID   int64
	expiries []time.Time
	reads    int
	readErr  error
	// during runs inside FetchSessionAccess, after the row is read: a change racing the read.
	during func()
}

func newSessionRepo() *fakeSessionRepo {
	return &fakeSessionRepo{
		users:    map[int]types.UserAccess{7: cashierAccess("sale:oversell"), 8: {UserID: 8}},
		sessions: map[int64]int{},
		nextID:   100,
	}
}

func (r *fakeSessionRepo) CreateSession(
	_ context.Context, userID int, at time.Time,
) (int64, error) {
	r.nextID++
	r.sessions[r.nextID] = userID
	r.expiries = append(r.expiries, at)
	return r.nextID, nil
}

func (r *fakeSessionRepo) FetchSessionAccess(
	_ context.Context, id int64,
) (types.UserAccess, error) {
	r.reads++
	if r.readErr != nil {
		return types.UserAccess{}, r.readErr
	}
	userID, ok := r.sessions[id]
	if !ok {
		return types.UserAccess{}, sql.ErrNoRows
	}
	a, ok := r.users[userID]
	if !ok {
		return types.UserAccess{}, sql.ErrNoRows
	}
	if r.during != nil {
		r.during()
	}
	return a, nil
}

func (r *fakeSessionRepo) EndSession(_ context.Context, id int64) error {
	delete(r.sessions, id)
	return nil
}

func (r *fakeSessionRepo) BeginTx(context.Context) (*sqlx.Tx, error) { return nil, nil }
func (r *fakeSessionRepo) RollbackTx(*sqlx.Tx)                       {}
func (r *fakeSessionRepo) CommitTx(*sqlx.Tx) error                   { return nil }

func cashierAccess(perms ...string) types.UserAccess {
	p := map[string]bool{}
	for _, k := range perms {
		p[k] = true
	}
	return types.UserAccess{UserID: 7, Username: "ada", RoleName: "Cashier", Permissions: p}
}

// newTestAccess returns an access service on repo whose clock the returned func moves on.
func newTestAccess(repo *fakeSessionRepo) (*accessService, func(time.Duration)) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	a := NewAccessService(repo).(*accessService)
	a.now = func() time.Time { return now }
	return a, func(d time.Duration) { now = now.Add(d) }
}

func signIn(t *testing.T, a *accessService, userID int) int64 {
	t.Helper()
	id, err := a.StartSession(context.Background(), userID, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAccessIsCachedForAMinute(t *testing.T) {
	repo := newSessionRepo()
	a, wait := newTestAccess(repo)
	ctx := context.Background()
	sid := signIn(t, a, 7)

	for range 3 {
		got, found, err := a.Access(ctx, 7, sid)
		if err != nil || !found || !got.Permissions["sale:oversell"] {
			t.Fatalf("expected the cashier's access, got %+v %v %v", got, found, err)
		}
	}
	if repo.reads != 1 {
		t.Fatalf("three requests within a minute should read once, read %d times", repo.reads)
	}

	// A change made where the server cannot see it (straight in the database) applies within
	// the minute.
	repo.users[7] = cashierAccess()
	wait(accessCacheTTL)
	got, _, _ := a.Access(ctx, 7, sid)
	if got.Permissions["sale:oversell"] || repo.reads != 2 {
		t.Fatalf("after a minute the access should be read again, got %+v (%d reads)",
			got, repo.reads)
	}
}

func TestForgetMakesTheNextRequestReadAgain(t *testing.T) {
	repo := newSessionRepo()
	a, _ := newTestAccess(repo)
	ctx := context.Background()
	till, phone, other := signIn(t, a, 7), signIn(t, a, 7), signIn(t, a, 8)
	a.Access(ctx, 7, till)
	a.Access(ctx, 7, phone)
	a.Access(ctx, 8, other)

	repo.users[7] = cashierAccess()
	a.Forget(7)
	for _, sid := range []int64{till, phone} {
		if got, _, _ := a.Access(ctx, 7, sid); got.Permissions["sale:oversell"] {
			t.Fatal("every session of a forgotten user must see the change")
		}
	}
	a.Access(ctx, 8, other)
	if repo.reads != 5 {
		t.Fatalf("Forget(7) must not drop user 8, read %d times", repo.reads)
	}

	a.ForgetAll()
	a.Access(ctx, 7, till)
	a.Access(ctx, 8, other)
	if repo.reads != 7 {
		t.Fatalf("ForgetAll must make every session read again, read %d times", repo.reads)
	}
}

// A read that started before an admin's change must not put the old access back in the cache.
func TestAReadRacingAChangeIsNotCached(t *testing.T) {
	repo := newSessionRepo()
	a, _ := newTestAccess(repo)
	ctx := context.Background()
	sid := signIn(t, a, 7)

	repo.during = func() {
		repo.during = nil
		a.Forget(7) // the admin's change commits while the old row is on its way back
	}
	a.Access(ctx, 7, sid)
	a.Access(ctx, 7, sid)
	if repo.reads != 2 {
		t.Fatalf("the read that raced the change must not be cached, read %d times", repo.reads)
	}
}

// Sign-out ends that one session: the cookie, and any copy of it, stops working at once, and the
// same user's other devices carry on.
func TestEndSessionEndsOnlyThatSession(t *testing.T) {
	repo := newSessionRepo()
	a, _ := newTestAccess(repo)
	ctx := context.Background()
	till, phone := signIn(t, a, 7), signIn(t, a, 7)
	a.Access(ctx, 7, till)
	a.Access(ctx, 7, phone)

	if err := a.EndSession(ctx, till); err != nil {
		t.Fatal(err)
	}
	if _, found, err := a.Access(ctx, 7, till); found || err != nil {
		t.Fatalf("an ended session is not found: %v %v", found, err)
	}
	if _, found, _ := a.Access(ctx, 7, phone); !found {
		t.Fatal("the user's other session must stay signed in")
	}
}

// A session id is only good for the user it was made for.
func TestSessionOfAnotherUserIsNotFound(t *testing.T) {
	a, _ := newTestAccess(newSessionRepo())
	sid := signIn(t, a, 8)
	if _, found, err := a.Access(context.Background(), 7, sid); found || err != nil {
		t.Fatalf("user 8's session must not sign in user 7: %v %v", found, err)
	}
}

func TestAccessOfAUserWhoIsGone(t *testing.T) {
	repo := newSessionRepo()
	a, _ := newTestAccess(repo)
	sid := signIn(t, a, 7)
	delete(repo.users, 7)
	if _, found, err := a.Access(context.Background(), 7, sid); err != nil || found {
		t.Fatalf("a user who no longer exists is not found, not an error: %v %v", found, err)
	}
}

func TestAccessReadFailureIsAnError(t *testing.T) {
	repo := newSessionRepo()
	a, _ := newTestAccess(repo)
	sid := signIn(t, a, 7)
	repo.readErr = errors.New("connection refused")
	if _, _, err := a.Access(context.Background(), 7, sid); err == nil {
		t.Fatal("a failed read must be an error, not a signed-out user")
	}
}

// Sessions that simply run out are dropped from memory, not kept for as long as the server runs.
func TestExpiredEntriesAreSweptFromMemory(t *testing.T) {
	repo := newSessionRepo()
	a, wait := newTestAccess(repo)
	ctx := context.Background()
	old := signIn(t, a, 7)
	a.Access(ctx, 7, old)

	wait(accessCacheTTL)
	a.Access(ctx, 8, signIn(t, a, 8))
	a.mu.Lock()
	_, kept := a.entries[old]
	n := len(a.entries)
	a.mu.Unlock()
	if kept || n != 1 {
		t.Fatalf("the stale entry should be swept, leaving 1 entry; kept %v, %d entries", kept, n)
	}
}
