// Package session keeps a user signed in. The application has the table, the user and the sign-in. This package has the rules: a
// random token, only its hash in the database, two time limits, and an event at the end.
package session

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"reflect"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/secret"
)

const (
	defaultIdle    = 90 * 24 * time.Hour
	defaultLongest = 400 * 24 * time.Hour // a browser keeps no cookie for a longer time

	touchInterval = time.Hour // UsedAt does not need a write for each request
	cleanInterval = 24 * time.Hour
)

// Config is a part of the configuration of the application, with the tag envPrefix:"SESSION_".
type Config struct {
	// Idle ends a session that nobody uses for this time. The default is 90 days.
	Idle time.Duration `env:"IDLE" envDefault:"2160h" minimum:"1m"`
	// Longest ends each session after this time. The default is 400 days.
	Longest time.Duration `env:"LONGEST" envDefault:"9600h" minimum:"1m"`
}

// Fields are the columns that Sessions fills. Embed them in the struct of your table.
type Fields struct {
	TokenHash string    `json:"-"`
	StartedAt time.Time `json:"startedAt"`
	UsedAt    time.Time `json:"usedAt"`
}

func (f *Fields) session() *Fields { return f }

// Row is a pointer to a struct with the embedded Fields.
type Row[S any] interface {
	*S
	session() *Fields
}

// Store has the queries. A repository of the application implements it.
type Store[S any] interface {
	Create(ctx context.Context, session *S) error
	// ByTokenHash returns apperr.NotFound for a missing row.
	ByTokenHash(ctx context.Context, hash string) (*S, error)
	// Touch changes UsedAt. It must not insert a row that is not there.
	Touch(ctx context.Context, hash string, usedAt time.Time) error
	Delete(ctx context.Context, sessions ...*S) error
	// DeleteOld removes each session with an older UsedAt, and each one with an older StartedAt.
	DeleteOld(ctx context.Context, usedAt, startedAt time.Time) error
}

// Ended is the event for the end of one session, for example to close its live connections.
type Ended[S any] struct {
	Session *S `json:"session"`
}

// Module adds *Sessions[S]. S is the struct of your table.
func Module[S any, R Row[S]](c Config) gusset.Module {
	return gusset.Module{Name: "session", Layers: gusset.Layers{app.PartLayer: {
		func(store Store[S], clock *gusset.Clock, events *gusset.Events) *Sessions[S] {
			return &Sessions[S]{
				idle: cmp.Or(c.Idle, defaultIdle), longest: cmp.Or(c.Longest, defaultLongest),
				store: store, clock: clock, events: events, fields: func(s *S) *Fields { return R(s).session() },
			}
		},
	}}}
}

// Sessions starts, finds and ends sessions. A component asks for it in its constructor.
type Sessions[S any] struct {
	idle, longest time.Duration
	store         Store[S]
	clock         *gusset.Clock
	events        *gusset.Events
	fields        func(*S) *Fields
}

// Longest is the lifetime of a session, for its cookie.
func (s *Sessions[S]) Longest() time.Duration { return s.longest }

// Start stores a new session and returns its token. Fill your own columns before, such as the user. Only the client has the
// token, because the database has its hash.
func (s *Sessions[S]) Start(ctx context.Context, session *S) (gusset.Secret, error) {
	token, now := rand.Text(), s.clock.Now()
	*s.fields(session) = Fields{TokenHash: secret.HashToken(token), StartedAt: now, UsedAt: now}
	if err := s.store.Create(ctx, session); err != nil {
		return "", err
	}
	return gusset.Secret(token), nil
}

var errSignIn = apperr.Unauthorized("sign in first")

// Find returns the session of a token. Without a token, or for one that is unknown or too old, the error is a 401.
func (s *Sessions[S]) Find(ctx context.Context, token string) (*S, error) {
	if token == "" {
		return nil, errSignIn
	}
	hash := secret.HashToken(token)
	session, err := s.store.ByTokenHash(ctx, hash)
	if errors.Is(err, apperr.ErrNotFound) {
		return nil, errSignIn
	} else if err != nil {
		return nil, err
	}
	f, now := s.fields(session), s.clock.Now()
	unused := now.Sub(f.UsedAt)
	if unused >= s.idle || now.Sub(f.StartedAt) >= s.longest {
		return nil, errSignIn
	}
	if unused >= min(touchInterval, s.idle/2) {
		if err := s.store.Touch(ctx, hash, now); err != nil {
			slog.WarnContext(ctx, "cannot save that a session is in use", "error", err)
		}
	}
	return session, nil
}

// End deletes the sessions, and publishes Ended for each one. In a gusset.Tx, both occur, or none.
func (s *Sessions[S]) End(ctx context.Context, sessions ...*S) error {
	if len(sessions) == 0 {
		return nil
	}
	if err := s.store.Delete(ctx, sessions...); err != nil {
		return err
	}
	for _, session := range sessions {
		if err := s.events.Publish(ctx, Ended[S]{session}); err != nil {
			return err
		}
	}
	return nil
}

// RegisterHandlers has one name for each table, because an application can have sessions for users and for devices.
func (s *Sessions[S]) RegisterHandlers(h *gusset.Handlers) {
	h.Every(cleanInterval, s.clean, gusset.HandlerOptions{Name: "session.clean." + reflect.TypeFor[S]().String()})
}

func (s *Sessions[S]) clean(ctx context.Context) error {
	now := s.clock.Now()
	return s.store.DeleteOld(ctx, now.Add(-s.idle), now.Add(-s.longest))
}
