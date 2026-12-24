package middleware

import (
	"context"
	"net/http"

	"github.com/bwees/gusset/example/todo/schema"
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/session"
	"github.com/bwees/gusset/web"
)

// SessionCookie is the name of the cookie with the token.
const SessionCookie = "session"

// SignIn finds the current user for routes and live events.
type SignIn struct {
	sessions *session.Sessions[schema.Session]
}

func NewSignIn(sessions *session.Sessions[schema.Session]) *SignIn {
	return &SignIn{sessions: sessions}
}

func (m *SignIn) RegisterInputs(in *web.Inputs) {
	in.SignIn(m.currentUser, web.Cookie(SessionCookie), web.Bearer)
}

func (m *SignIn) currentUser(ctx context.Context, r *http.Request) (services.CurrentUser, error) {
	session, err := m.sessions.Find(ctx, web.Token(r, SessionCookie))
	if err != nil {
		return services.CurrentUser{}, err
	}
	return services.CurrentUser{ID: session.UserID, Name: session.User.Name, Role: session.User.Role, Session: session}, nil
}
