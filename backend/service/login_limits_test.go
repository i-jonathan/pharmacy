package service

import (
	"pharmacy/model"
	"testing"
	"time"
)

// An unknown username is checked against a real Argon2id hash, so it costs the same work as a
// wrong password.
func TestUnknownUsersAreCheckedAgainstARealHash(t *testing.T) {
	ok, err := (&model.User{Password: "guess"}).VerifyPassword(unknownUserHash())
	if err != nil || ok {
		t.Fatalf("want a valid hash that matches nothing, got %v, %v", ok, err)
	}
}

func TestLockedOutMessageRoundsUpToMinutes(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		left time.Duration
		want string
	}{
		{15 * time.Minute, "Too many attempts. Try again in 15 minutes."},
		{14*time.Minute + time.Second, "Too many attempts. Try again in 15 minutes."},
		{30 * time.Second, "Too many attempts. Try again in 1 minute."},
		{-time.Second, "Too many attempts. Try again in 1 minute."},
	} {
		e := &LockedOutError{Until: now.Add(tc.left), Now: now}
		if got := e.Message(); got != tc.want {
			t.Errorf("%s left: want %q, got %q", tc.left, tc.want, got)
		}
	}
}
