package controller

import (
	"encoding/json"
	"github.com/gorilla/csrf"
	"html/template"
	"net/http"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
)

type appController struct {
	template *template.Template
}

func NewAppController(tmpl *template.Template) *appController {
	return &appController{template: tmpl}
}

func (c *appController) ServeV2(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	perms := getPermissionsFromContext(r)
	userID := getUserIDFromContext(r)

	// Read fresh by the auth middleware, so a role change shows on the next page load.
	access, _ := r.Context().Value(constant.UserAccessKey).(types.UserAccess)

	data := map[string]any{
		"Title":       "",
		"ActivePage":  "",
		"Permissions": perms,
		"Store":       types.StoreSettingsFrom(r.Context()),
		"CSRFToken":   csrf.Token(r),
		"Nonce":       types.CSPNonce(r.Context()),
		"User": map[string]any{
			"id":       userID,
			"username": access.Username,
			"role":     access.RoleName,
		},
	}

	c.renderV2(w, r, data)
}

func (c *appController) renderV2(w http.ResponseWriter, r *http.Request, data map[string]any) {
	err := c.template.ExecuteTemplate(w, "next-dashboard.html", data)
	if err != nil {
		http.Error(w, "dashboard error", http.StatusInternalServerError)
	}
}

func getPermissionsFromContext(r *http.Request) map[string]bool {
	perms, ok := r.Context().Value(constant.PermissionsSessionKey).(map[string]bool)
	if !ok || perms == nil {
		return make(map[string]bool)
	}
	return perms
}

func getUserIDFromContext(r *http.Request) int {
	userID, ok := r.Context().Value(constant.UserIDKey).(int)
	if !ok {
		return 0
	}
	return userID
}

func GetPermissionsAsJSON(r *http.Request) string {
	perms := getPermissionsFromContext(r)
	b, err := json.Marshal(perms)
	if err != nil {
		return "{}"
	}
	return string(b)
}
