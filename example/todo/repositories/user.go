package repositories

import (
	"context"

	"github.com/bwees/gusset/example/todo/database"
	"github.com/bwees/gusset/example/todo/schema"

	"github.com/skudra-go/ant"
)

type UserRepository struct{ db *database.DB }

func NewUserRepository(db *database.DB) *UserRepository { return &UserRepository{db: db} }

func (r *UserRepository) Get(ctx context.Context, id schema.UserID) (*schema.User, error) {
	user, err := r.db.Tables(ctx).Users.Find(ctx, id)
	return user, database.Problem(err)
}

func (r *UserRepository) Create(ctx context.Context, user *schema.User) error {
	return database.Problem(r.db.Tables(ctx).Users.InsertOnly(ctx, user))
}

func (r *UserRepository) Exists(ctx context.Context) (bool, error) {
	return r.db.Tables(ctx).Users.Exists(ctx)
}

func (r *UserRepository) ByEmail(ctx context.Context, email string) (*schema.User, error) {
	user, err := r.db.Tables(ctx).Users.Where(ant.Eq(&schema.Users.Email, email)).First(ctx)
	return user, database.Problem(err)
}

func (r *UserRepository) SetPassword(ctx context.Context, id schema.UserID, hash string) error {
	_, err := r.db.Tables(ctx).Users.
		Where(ant.Eq(&schema.Users.ID, id)).
		Update(ctx, ant.Set(&schema.Users.PasswordHash, hash))
	return err
}

type NotificationRepository struct{ db *database.DB }

func NewNotificationRepository(db *database.DB) *NotificationRepository {
	return &NotificationRepository{db: db}
}

// After returns the notifications after the cursor, the newest first, and the cursor of the next page.
func (r *NotificationRepository) After(ctx context.Context, user schema.UserID, cursor string, limit int) ([]*schema.Notification, string, error) {
	page, err := r.db.Tables(ctx).Notifications.
		Where(ant.Eq(&schema.Notifications.UserID, user)).
		OrderByDesc(&schema.Notifications.ID).
		After(ctx, cursor, limit)
	if err != nil {
		return nil, "", database.Problem(err)
	}
	return page.Items, page.Next, nil
}

func (r *NotificationRepository) Create(ctx context.Context, notification *schema.Notification) error {
	return database.Problem(r.db.Tables(ctx).Notifications.InsertOnly(ctx, notification))
}
