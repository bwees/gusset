package repositories

import (
	"context"
	"time"

	"github.com/bwees/gusset/example/todo/database"
	"github.com/bwees/gusset/example/todo/schema"

	"github.com/skudra-go/ant"
)

// SessionRepository is the session.Store of the application.
type SessionRepository struct{ db *database.DB }

func NewSessionRepository(db *database.DB) *SessionRepository { return &SessionRepository{db: db} }

func (r *SessionRepository) Create(ctx context.Context, session *schema.Session) error {
	return database.Problem(r.db.Tables(ctx).Sessions.InsertOnly(ctx, session))
}

// ByTokenHash returns the session with its user.
func (r *SessionRepository) ByTokenHash(ctx context.Context, hash string) (*schema.Session, error) {
	session, err := r.db.Tables(ctx).Sessions.
		Where(ant.Eq(&schema.Sessions.TokenHash, hash)).
		IncludeOne(&schema.Sessions.User).
		First(ctx)
	return session, database.Problem(err)
}

func (r *SessionRepository) Touch(ctx context.Context, hash string, usedAt time.Time) error {
	_, err := r.db.Tables(ctx).Sessions.Where(ant.Eq(&schema.Sessions.TokenHash, hash)).Update(ctx, ant.Set(&schema.Sessions.UsedAt, usedAt))
	return err
}

func (r *SessionRepository) Delete(ctx context.Context, sessions ...*schema.Session) error {
	ids := make([]schema.SessionID, len(sessions))
	for i, s := range sessions {
		ids[i] = s.ID
	}
	_, err := r.db.Tables(ctx).Sessions.Where(ant.In(&schema.Sessions.ID, ids...)).Delete(ctx)
	return err
}

func (r *SessionRepository) DeleteOld(ctx context.Context, usedAt, startedAt time.Time) error {
	old := ant.Or(ant.Lt(&schema.Sessions.UsedAt, usedAt), ant.Lt(&schema.Sessions.StartedAt, startedAt))
	_, err := r.db.Tables(ctx).Sessions.Where(old).Delete(ctx)
	return err
}

func (r *SessionRepository) OfUser(ctx context.Context, user schema.UserID) ([]*schema.Session, error) {
	return r.db.Tables(ctx).Sessions.Where(ant.Eq(&schema.Sessions.UserID, user)).All(ctx)
}
