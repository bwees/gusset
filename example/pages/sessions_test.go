package pages_test

import (
	"context"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/session"
)

type Session struct {
	User string
	session.Fields
}

// SessionsInMemory has the methods that the test needs.
type SessionsInMemory struct {
	session.Store[Session]
	rows map[string]*Session
}

func NewSessionsInMemory() *SessionsInMemory { return &SessionsInMemory{rows: map[string]*Session{}} }

func (s *SessionsInMemory) Create(_ context.Context, row *Session) error {
	s.rows[row.TokenHash] = row
	return nil
}

func (s *SessionsInMemory) ByTokenHash(_ context.Context, hash string) (*Session, error) {
	if row, found := s.rows[hash]; found {
		return row, nil
	}
	return nil, apperr.NotFound("no session")
}

func (s *SessionsInMemory) DeleteOld(context.Context, time.Time, time.Time) error { return nil }

type GuestService struct{ sessions *session.Sessions[Session] }

func NewGuestService(sessions *session.Sessions[Session]) *GuestService {
	return &GuestService{sessions}
}

func (s *GuestService) SignIn(ctx context.Context) (gusset.Secret, error) {
	return s.sessions.Start(ctx, &Session{User: "guest"})
}

func (s *GuestService) Name(ctx context.Context, token gusset.Secret) (string, error) {
	found, err := s.sessions.Find(ctx, token.Reveal())
	if err != nil {
		return "", err
	}
	return found.User, nil
}

func TestAGuest(t *testing.T) {
	a := gussettest.New(t, func(struct{}) gusset.App {
		return gusset.App{Modules: []gusset.Module{
			session.Module[Session](session.Config{}),
			{Name: "test", Layers: gusset.Layers{"all": {NewSessionsInMemory, NewGuestService}}},
		}}
	})
	guests := a.Get[*GuestService]()

	token, err := guests.SignIn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if name, err := guests.Name(t.Context(), token); err != nil || name != "guest" {
		t.Errorf("%q, %v", name, err)
	}
}
