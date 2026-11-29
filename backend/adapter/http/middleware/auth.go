package middleware

import (
	"context"
	"log"
	"net/http"
	"pharmacy/config"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"strings"

	"github.com/gorilla/sessions"
)

// wantsPage reports whether the browser is loading a page rather than the app calling an API.
func wantsPage(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html")
}

// AccessSource answers what a signed-in user may do (service.AccessService).
type AccessSource interface {
	// Access returns found false when the session is ended, expired or not the user's, or the
	// user no longer exists; err is a failed read.
	Access(
		ctx context.Context, userID int, sessionID int64,
	) (access types.UserAccess, found bool, err error)
}

// Auth lets a request through only when its cookie's server-side session (user_session) is still
// open and belongs to a user who still exists. It reads the user's access fresh (through access's
// short cache) and puts the user id, permissions and names in the request context, so a change an
// admin makes applies on the user's next request rather than at their next sign-in.
func Auth(access AccessSource) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			session := config.LoadSession(r)

			val, ok := session.Values[constant.UserSessionKey]
			userID, castOk := val.(int)
			if !ok || !castOk {
				signedOut(w, r, session)
				return
			}

			// A cookie from before server-side sessions (T-023) has no id: signed out once.
			sessionID, ok := session.Values[constant.SessionIDKey].(int64)
			if !ok {
				signedOut(w, r, session)
				return
			}
			current, found, err := access.Access(r.Context(), userID, sessionID)
			if err != nil {
				// Not a sign-out: the user would lose their place for a passing database fault.
				log.Printf("auth: reading the access of user %d: %v", userID, err)
				unavailable(w, r)
				return
			}
			if !found {
				signedOut(w, r, session)
				return
			}

			ctx := context.WithValue(r.Context(), constant.UserIDKey, userID)
			ctx = context.WithValue(ctx, constant.SessionContextKey, sessionID)
			ctx = context.WithValue(ctx, constant.UserAccessKey, current)
			ctx = context.WithValue(ctx, constant.PermissionsSessionKey, current.Permissions)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// signedOut answers a request without a live session. A call from the app gets 401: a redirect
// would be followed to the 200 login page, which the caller would take for success. Only page
// loads are remembered and sent to sign in.
func signedOut(w http.ResponseWriter, r *http.Request, session *sessions.Session) {
	if !wantsPage(r) {
		httperror.Unauthorized("Your session has ended; sign in again.", nil).JSONRespond(w)
		return
	}
	// An ended session (signed out elsewhere, deleted user) still carries the user; it must not
	// survive being saved with the page to return to.
	for k := range session.Values {
		delete(session.Values, k)
	}
	config.StartSession(session)
	session.Values["next"] = r.URL.RequestURI()
	if err := session.Save(r, w); err != nil {
		log.Printf("auth: saving the page to return to after sign-in: %v", err)
	}
	http.Redirect(w, r, "/user/login", http.StatusSeeOther)
}

func unavailable(w http.ResponseWriter, r *http.Request) {
	const msg = "The server can't check your access right now. Try again in a moment."
	if wantsPage(r) {
		http.Error(w, msg, http.StatusServiceUnavailable)
		return
	}
	httperror.NewHttpError(http.StatusServiceUnavailable, msg, nil).JSONRespond(w)
}

// forbid refuses a request without the permission. The app shows the server's message, so an API
// call gets one in JSON; a page load keeps the plain refusal.
func forbid(w http.ResponseWriter, r *http.Request) {
	if wantsPage(r) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	httperror.Forbidden(
		"You don't have permission to do this. Ask an admin if you need it.", nil,
	).JSONRespond(w)
}

// RequirePermissions refuses a request whose user lacks the permissions. It must sit behind Auth,
// which puts the user's current permissions in the request context.
func RequirePermissions(
	mode constant.RequirePermissionMode, requiredPermissions ...string,
) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			userPermissions, _ := ctx.Value(constant.PermissionsSessionKey).(map[string]bool)

			switch mode {
			case constant.RequireAllPermissions:
				for _, p := range requiredPermissions {
					if !userPermissions[p] {
						forbid(w, r)
						return
					}
				}
			case constant.RequireAnyPermissions:
				allowed := false
				for _, p := range requiredPermissions {
					allowed = allowed || userPermissions[p]
				}
				// None of the permissions matched: refuse, don't fall through to the handler.
				if !allowed {
					forbid(w, r)
					return
				}
			default:
				http.Error(w, "Server Error", http.StatusInternalServerError)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
