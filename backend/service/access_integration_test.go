package service_test

import (
	"context"
	"testing"
	"time"

	"pharmacy/internal/constant"
	"pharmacy/internal/testdb"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"pharmacy/service"
)

func TestSessionsAgainstTheDatabase(t *testing.T) {
	db := testdb.New(t, 0)
	store := repository.NewStore(db)
	access := service.NewAccessService(store)
	admin := service.NewAdminService(store, access)
	ctx := context.Background()

	var cashier, manager int
	if err := db.Get(&cashier, `SELECT id FROM roles WHERE name = 'Cashier'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&manager, `SELECT id FROM roles WHERE name = 'Manager'`); err != nil {
		t.Fatal(err)
	}
	owner, err := admin.CreateUser(ctx, types.CreateUserRequest{
		Username: "owner", Password: "first admin pass", RoleID: manager,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	id, err := admin.CreateUser(ctx, types.CreateUserRequest{
		Username: "ada", Password: "calm river 47", RoleID: cashier,
	}, owner)
	if err != nil {
		t.Fatal(err)
	}
	signIn := func() int64 {
		t.Helper()
		sid, err := access.StartSession(ctx, id, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return sid
	}
	live := func(sid int64) bool {
		t.Helper()
		_, found, err := access.Access(ctx, id, sid)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}

	// The permission keys are lowercased resource:action, as sign-in always made them.
	till := signIn()
	got, found, err := access.Access(ctx, id, till)
	if err != nil || !found {
		t.Fatalf("ada's access: %v %v", found, err)
	}
	if got.Username != "ada" || got.RoleName != "Cashier" ||
		!got.Permissions[constant.FlagStockPermissionKey] ||
		got.Permissions[constant.OversellPermissionKey] {
		t.Fatalf("unexpected cashier access %+v", got)
	}
	if _, found, _ := access.Access(ctx, owner, till); found {
		t.Fatal("ada's session must not count for another user")
	}

	// A role change applies on the next request.
	if err := admin.UpdateUserRole(ctx, id, manager); err != nil {
		t.Fatal(err)
	}
	if got, _, _ = access.Access(ctx, id, till); got.RoleName != "Manager" ||
		!got.Permissions[constant.OversellPermissionKey] {
		t.Fatalf("after the role change, want manager access, got %+v", got)
	}

	// Sign-out ends that device only.
	phone := signIn()
	if err := access.EndSession(ctx, till); err != nil {
		t.Fatal(err)
	}
	if live(till) || !live(phone) {
		t.Fatal("sign-out must end the till's session and leave the phone's")
	}

	// A password reset ends them all.
	if err := admin.ResetUserPassword(ctx, id, "quiet harbour 12"); err != nil {
		t.Fatal(err)
	}
	if live(phone) {
		t.Fatal("a password reset must end every session")
	}

	// So does an admin's sign-out-everywhere, which is audited.
	a, b := signIn(), signIn()
	if err := admin.SignOutUser(ctx, id, owner); err != nil {
		t.Fatal(err)
	}
	if live(a) || live(b) {
		t.Fatal("signing out everywhere must end every session")
	}
	var actor int
	err = db.Get(&actor, `SELECT actor_id FROM audit_log
		WHERE entity_type = $1 AND entity_id = $2 AND action = $3`,
		constant.AuditEntityUser, id, constant.AuditActionSignedOutEverywhere)
	if err != nil || actor != owner {
		t.Fatalf("want the sign-out audited with actor %d, got %d %v", owner, actor, err)
	}
	// Ada resetting her own password keeps the session she is using and ends the others.
	mine, elsewhere := signIn(), signIn()
	self := context.WithValue(ctx, constant.UserIDKey, id)
	self = context.WithValue(self, constant.SessionContextKey, mine)
	if err := admin.ResetUserPassword(self, id, "calm river 48"); err != nil {
		t.Fatal(err)
	}
	if !live(mine) || live(elsewhere) {
		t.Fatal("a reset of your own password must keep your session and end the others")
	}
	if err := admin.SignOutUser(self, id, id); err != nil {
		t.Fatal(err)
	}
	if !live(mine) {
		t.Fatal("signing yourself out everywhere must keep the session you are using")
	}

	if err := admin.SignOutUser(ctx, 9999, owner); err == nil {
		t.Fatal("signing out a user who does not exist must fail")
	}

	// An expired session no longer works, and old ones are cleared at a later sign-in.
	expired, err := access.StartSession(ctx, id, time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if live(expired) {
		t.Fatal("an expired session must not work")
	}
	if _, err := db.Exec(`UPDATE user_session SET expires_at = now() - interval '8 days'
		WHERE id = $1`, expired); err != nil {
		t.Fatal(err)
	}
	signIn()
	var left int
	db.Get(&left, `SELECT count(*) FROM user_session WHERE id = $1`, expired)
	if left != 0 {
		t.Fatal("a session a week past its end should be deleted at the next sign-in")
	}
}
