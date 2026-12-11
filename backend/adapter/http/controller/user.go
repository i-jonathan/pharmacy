package controller

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"pharmacy/config"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/model"
	"pharmacy/service"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/csrf"
)

// Sessions records sign-ins and sign-outs on the server (service.AccessService).
type Sessions interface {
	StartSession(ctx context.Context, userID int, expiresAt time.Time) (int64, error)
	EndSession(ctx context.Context, sessionID int64) error
}

type userController struct {
	service  service.UserService
	sessions Sessions
	template *template.Template
}

func NewUserController(
	svc service.UserService, sessions Sessions, tmpl *template.Template,
) *userController {
	return &userController{service: svc, sessions: sessions, template: tmpl}
}

func (c *userController) GetLoginPage(w http.ResponseWriter, r *http.Request) {
	session := config.LoadSession(r)
	// Only a cookie with a server-side session can still be signed in; one from before T-023
	// would only bounce back here through /app/.
	_, hasUser := session.Values[constant.UserSessionKey].(int)
	_, hasSession := session.Values[constant.SessionIDKey].(int64)
	if hasUser && hasSession {
		http.Redirect(w, r, "/app/", http.StatusSeeOther)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	err := c.template.ExecuteTemplate(w, "login-v2.html", map[string]any{
		"CSRFToken":  csrf.Token(r),
		"LoginError": r.URL.Query().Has("error"),
		"StoreName":  types.StoreSettingsFrom(r.Context()).Name,
	})
	if err != nil {
		http.Error(w, "render error", http.StatusInternalServerError)
	}
}

func (c *userController) HandleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var u model.User
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody)).Decode(&u)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		tooLargeError(err).JSONRespond(w)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid login request."})
		return
	}

	err = c.service.AuthenticateUser(r.Context(), &u, config.ClientAddr(r))
	var locked *service.LockedOutError
	var httpErr *httperror.HTTPError
	switch {
	case errors.As(err, &locked):
		w.Header().Set("Retry-After", strconv.Itoa(locked.RetryAfterSeconds()))
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": locked.Message(), "code": "locked_out",
			"retry_after_seconds": locked.RetryAfterSeconds(),
		})
		return
	case errors.As(err, &httpErr) && httpErr.Code >= http.StatusInternalServerError:
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "Unable to sign in right now. Try again in a moment.",
		})
		return
	case err != nil:
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid username or password."})
		return
	}

	session := config.LoadSession(r)
	// Start from an empty session, keeping only the page to return to: a cookie from before
	// T-023 still carries permissions, names and role, which nothing reads any more.
	nextURL, _ := session.Values["next"].(string)
	previous, hadSession := session.Values[constant.SessionIDKey].(int64)
	for k := range session.Values {
		delete(session.Values, k)
	}
	expiresAt := config.StartSession(session)
	if c.sessions == nil {
		log.Print("sign-in: no session store")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Unable to start your session."})
		return
	}
	sessionID, err := c.sessions.StartSession(r.Context(), u.ID, expiresAt)
	if err != nil {
		log.Printf("sign-in: recording the session of user %d: %v", u.ID, err)
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Unable to start your session."})
		return
	}

	// Only who signed in and which server-side session: permissions, role and names are read
	// fresh on every request (middleware.Auth), so the cookie never holds a stale copy.
	session.Values[constant.UserSessionKey] = u.ID
	session.Values[constant.SessionIDKey] = sessionID

	if nextURL == "" || !strings.HasPrefix(nextURL, "/") || strings.HasPrefix(nextURL, "//") {
		nextURL = "/app/"
	}
	if err := session.Save(r, w); err != nil {
		// No cookie points at the new session: end it, and leave the old one working.
		if endErr := c.sessions.EndSession(r.Context(), sessionID); endErr != nil {
			log.Printf("sign-in: ending unsaved session %d: %v", sessionID, endErr)
		}
		http.Error(w, `{"error":"Unable to start your session."}`, http.StatusInternalServerError)
		return
	}
	// Signing in over a session this browser still had (two sign-in pages, or another person on
	// a shared till) ends the old one on the server, once the new one is in place, so a copy of
	// the old cookie stops working.
	if hadSession {
		if err := c.sessions.EndSession(r.Context(), previous); err != nil {
			log.Printf("sign-in: ending the previous session %d: %v", previous, err)
		}
	}

	_ = json.NewEncoder(w).Encode(map[string]string{"redirect": nextURL})
}

func (c *userController) LogoutHandler(w http.ResponseWriter, r *http.Request) {
	// An unreadable or ended cookie loads as an empty session, so sign-out still clears it.
	session := config.LoadSession(r)
	// End this session on the server too, so a copy of the cookie stops working. Only this
	// device is signed out; the user's other sessions carry on. A failure still clears this
	// browser's cookie.
	if sessionID, ok := session.Values[constant.SessionIDKey].(int64); ok && c.sessions != nil {
		if err := c.sessions.EndSession(r.Context(), sessionID); err != nil {
			log.Printf("sign-out: ending session %d: %v", sessionID, err)
		}
	}
	for k := range session.Values {
		delete(session.Values, k)
	}

	// Expire session immediately
	session.Options.MaxAge = -1

	if err := session.Save(r, w); err != nil {
		http.Error(w, "Failed to log out", http.StatusInternalServerError)
		return
	}

	// The app's own sign-out (csrfFetch asks for JSON) learns the outcome from this response, not
	// from the sign-in page a redirect would load; anything else is sent to sign in.
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/user/login", http.StatusSeeOther)
}
