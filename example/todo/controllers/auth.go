package controllers

import (
	"context"
	"net/http"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/example/todo/middleware"
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/web"
)

type AuthController struct{ auth *services.AuthService }

func NewAuthController(auth *services.AuthService) *AuthController {
	return &AuthController{auth: auth}
}

func (c *AuthController) RegisterRoutes(r *web.Router) {
	r.Post("/auth/admin-sign-up", c.auth.SignUpAdmin, web.Route{Access: web.Public()})
	r.Post("/auth/login", c.login, web.Route{
		Access:    web.Public(),
		Status:    http.StatusOK,
		RateLimit: web.RateLimit{Requests: 5, Per: time.Minute},
	})
	r.Post("/auth/password", c.auth.ChangePassword, web.Route{Access: web.SignedIn()})
	r.Post("/auth/logout", c.logout, web.Route{Access: web.SignedIn()})
}

// LoginResponse has the token for a mobile application. A browser uses the cookie.
type LoginResponse struct {
	Token string `json:"token"`
}

func (c *AuthController) login(ctx context.Context, in services.Login) (web.Response[LoginResponse], error) {
	token, err := c.auth.Login(ctx, in)
	return web.Response[LoginResponse]{
		Body:    LoginResponse{Token: token.Reveal()},
		Cookies: []*http.Cookie{web.NewCookie(middleware.SessionCookie, token.Reveal(), services.SessionLifetime)},
	}, err
}

type logout struct{ User services.CurrentUser }

func (c *AuthController) logout(ctx context.Context, in logout) (web.Response[gusset.None], error) {
	return web.Response[gusset.None]{Cookies: []*http.Cookie{web.NewCookie(middleware.SessionCookie, "", -1)}}, c.auth.Logout(ctx, in.User)
}
