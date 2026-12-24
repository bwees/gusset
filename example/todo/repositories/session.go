package repositories

import (
	"context"
	"time"

	"github.com/bwees/gusset/example/todo/database"
	"github.com/bwees/gusset/example/todo/schema"

	"github.com/skudra-go/ant"
)

type SessionRepository struct{ db *database.DB }

func NewSessionRepository(db *database.DB) *SessionRepository { return &SessionRepository{db: db} }

func (r *SessionRepository) Create(ctx context.Context, session *schema.Session) error {
	return database.Problem(r.db.Tables(ctx).Sessions.InsertOnly(ctx, session))
}

// ByTokenHash returns the session with its user.
func (r *SessionRepository) ByTokenHash(ctx context.Context, hash string, since time.Time) (*schema.Session, error) {
	session, err := r.db.Tables(ctx).Sessions.
		Where(ant.Eq(&schema.Sessions.TokenHash, hash), ant.Gt(&schema.Sessions.CreatedAt, since)).
		IncludeOne(&schema.Sessions.User).
		First(ctx)
	return session, database.Problem(err)
}

// OfUser returns the IDs of all sessions of the user.
func (r *SessionRepository) OfUser(ctx context.Context, user schema.UserID) ([]schema.SessionID, error) {
	return ant.Pluck(ctx, r.db.Tables(ctx).Sessions.Where(ant.Eq(&schema.Sessions.UserID, user)), &schema.Sessions.ID)
}

func (r *SessionRepository) Delete(ctx context.Context, ids ...schema.SessionID) error {
	_, err := r.db.Tables(ctx).Sessions.Where(ant.In(&schema.Sessions.ID, ids...)).Delete(ctx)
	return err
}
