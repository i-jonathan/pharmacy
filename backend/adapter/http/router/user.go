package router

import (
	"html/template"
	"net/http"
	"pharmacy/adapter/http/controller"
	"pharmacy/httperror"
	"pharmacy/service"
)

func InitUserRouter(
	svc service.UserService, sessions controller.Sessions, tmpl *template.Template,
) http.Handler {
	userController := controller.NewUserController(svc, sessions, tmpl)
	userMux := http.NewServeMux()

	userMux.HandleFunc(http.MethodGet+" /login", userController.GetLoginPage)
	userMux.HandleFunc(http.MethodPost+" /login", userController.HandleLogin)
	// Not behind middleware.Auth: sign-out copes with any cookie, and sending an ended session to
	// sign in would remember /user/logout as the page to return to.
	userMux.HandleFunc("/logout", userController.LogoutHandler)

	userMux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httperror.NotFound("User Page Not Found", nil).Render(w, r, tmpl)
	})

	return http.StripPrefix("/user", userMux)
}
