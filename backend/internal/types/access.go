package types

// UserAccess is who a signed-in request's open session belongs to and what they may do, read
// fresh from the database (through a short cache) instead of from the session cookie, so a change
// an admin makes applies on the user's next request.
type UserAccess struct {
	UserID   int
	Username string
	RoleName string
	// Permissions holds lowercased resource:action keys (internal/constant/permissions.go).
	Permissions map[string]bool
}
