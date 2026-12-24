package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/web"
)

// SessionCookie is the name of the cookie with the token.
const SessionCookie = "session"

// SignIn finds the current user for routes and live events.
type SignIn struct{ auth *services.AuthService }

func NewSignIn(auth *services.AuthService) *SignIn { return &SignIn{auth: auth} }

func (m *SignIn) RegisterInputs(in *web.Inputs) {
	in.SignIn(m.currentUser, web.Cookie(SessionCookie), web.Bearer)
}

func (m *SignIn) currentUser(ctx context.Context, r *http.Request) (services.CurrentUser, error) {
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return m.auth.Current(ctx, token)
	}
	if cookie, err := r.Cookie(SessionCookie); err == nil {
		return m.auth.Current(ctx, cookie.Value)
	}
	return services.CurrentUser{}, apperr.Unauthorized("sign in first")
}
