package service

import (
	"context"
	"net/http"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"testing"

	"github.com/jmoiron/sqlx"
)

// fakeAccessCache records what the admin service asks to be forgotten.
type fakeAccessCache struct {
	AccessService
	forgot    []int
	forgotAll int
}

func (f *fakeAccessCache) Forget(id int) { f.forgot = append(f.forgot, id) }
func (f *fakeAccessCache) ForgetAll()    { f.forgotAll++ }

// adminAccessRepo is the user repo plus the admin calls these tests make.
type adminAccessRepo struct {
	*fakeUserRepo
	ended []int
	kept  []int64
}

func (r *adminAccessRepo) UpdateUserRole(context.Context, int, int) error         { return nil }
func (r *adminAccessRepo) AssignPermissionToRole(context.Context, int, int) error { return nil }
func (r *adminAccessRepo) RemovePermissionFromRole(context.Context, int, int) error {
	return nil
}
func (r *adminAccessRepo) DeletePermission(context.Context, int) error { return nil }

func (r *adminAccessRepo) EndUserSessionsTx(
	_ context.Context, _ *sqlx.Tx, id int, keep int64,
) (bool, error) {
	if _, ok := r.usernames[id]; !ok {
		return false, nil
	}
	r.ended = append(r.ended, id)
	r.kept = append(r.kept, keep)
	return true, nil
}

func newAdminAccess() (*adminAccessRepo, *fakeAccessCache, AdminService) {
	repo := &adminAccessRepo{fakeUserRepo: newUserRepo()}
	cache := &fakeAccessCache{}
	return repo, cache, NewAdminService(repo, cache)
}

// A change to one user's access applies on that user's next request.
func TestUserChangesForgetThatUsersAccess(t *testing.T) {
	_, cache, svc := newAdminAccess()
	ctx := context.Background()

	if err := svc.UpdateUserRole(ctx, 5, cashierRoleID); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResetUserPassword(ctx, 5, "calm river 47"); err != nil {
		t.Fatal(err)
	}
	if len(cache.forgot) != 2 || cache.forgot[0] != 5 || cache.forgot[1] != 5 {
		t.Fatalf("a role change and a password reset should each forget user 5, got %v",
			cache.forgot)
	}
}

// A change to a role's permissions can touch any user, so every user's access is read again.
func TestPermissionChangesForgetEveryUsersAccess(t *testing.T) {
	_, cache, svc := newAdminAccess()
	ctx := context.Background()

	svc.AssignPermissionToRole(ctx, cashierRoleID, 4)
	svc.RemovePermissionFromRole(ctx, cashierRoleID, 4)
	svc.DeletePermission(ctx, 4)
	if cache.forgotAll != 3 {
		t.Fatalf("assign, remove and delete should each forget everyone, got %d", cache.forgotAll)
	}
}

func TestSignOutEverywhereEndsTheSessionsAndIsAudited(t *testing.T) {
	repo, cache, svc := newAdminAccess()

	if err := svc.SignOutUser(context.Background(), 5, 1); err != nil {
		t.Fatal(err)
	}
	if len(repo.ended) != 1 || repo.ended[0] != 5 || repo.commits != 1 {
		t.Fatalf("user 5's sessions should end in a committed change, got %v (%d)",
			repo.ended, repo.commits)
	}
	if len(cache.forgot) != 1 || cache.forgot[0] != 5 {
		t.Fatalf("user 5's cached access should be forgotten, got %v", cache.forgot)
	}
	want := types.AuditEntry{
		ActorID: 1, EntityType: constant.AuditEntityUser, EntityID: 5,
		Action: constant.AuditActionSignedOutEverywhere,
	}
	if len(repo.audit) != 1 || repo.audit[0].ActorID != want.ActorID ||
		repo.audit[0].EntityType != want.EntityType || repo.audit[0].EntityID != 5 ||
		repo.audit[0].Action != want.Action {
		t.Fatalf("want audit %+v, got %+v", want, repo.audit)
	}
}

func TestSignOutEverywhereOfAnUnknownUserIsNotFound(t *testing.T) {
	repo, _, svc := newAdminAccess()
	err := svc.SignOutUser(context.Background(), 99, 1)
	requireHTTPStatus(t, err, http.StatusNotFound)
	if len(repo.audit) != 0 || repo.commits != 0 {
		t.Fatal("nothing is written for a user who does not exist")
	}
}

// The create-admin command runs without a server, so there is no cache to clear.
func TestAdminServiceWorksWithoutACache(t *testing.T) {
	repo := &adminAccessRepo{fakeUserRepo: newUserRepo()}
	if err := NewAdminService(repo, nil).UpdateUserRole(context.Background(), 5, 1); err != nil {
		t.Fatal(err)
	}
}

// An admin acting on their own account keeps the session they are using: only their other
// sessions end. Acting on someone else keeps none.
func TestSignOutEverywhereKeepsTheAdminsOwnSession(t *testing.T) {
	repo, _, svc := newAdminAccess()
	own := context.WithValue(context.Background(), constant.UserIDKey, 5)
	own = context.WithValue(own, constant.SessionContextKey, int64(77))
	if err := svc.SignOutUser(own, 5, 5); err != nil {
		t.Fatal(err)
	}
	other := context.WithValue(context.Background(), constant.UserIDKey, 1)
	other = context.WithValue(other, constant.SessionContextKey, int64(78))
	if err := svc.SignOutUser(other, 5, 1); err != nil {
		t.Fatal(err)
	}
	if len(repo.kept) != 2 || repo.kept[0] != 77 || repo.kept[1] != 0 {
		t.Fatalf("want own session 77 kept, then none; got %v", repo.kept)
	}
}
