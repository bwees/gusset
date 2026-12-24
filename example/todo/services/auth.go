package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/example/todo/events"
	"github.com/bwees/gusset/example/todo/permission"
	"github.com/bwees/gusset/example/todo/repositories"
	"github.com/bwees/gusset/example/todo/schema"

	"github.com/alexedwards/argon2id"
)

// SessionLifetime is the time after which a user must sign in again.
const SessionLifetime = 90 * 24 * time.Hour

var (
	ErrSetupDone        = apperr.New(apperr.KindConflict, "setup_done", "the first administrator exists already")
	ErrWrongCredentials = apperr.New(apperr.KindUnauthorized, "wrong_credentials", "the e-mail address or the password is wrong")

	hashing = &argon2id.Params{Memory: 19 * 1024, Iterations: 2, Parallelism: 1, SaltLength: 16, KeyLength: 32} // OWASP
	noUser  = must(argon2id.CreateHash(rand.Text(), hashing))
)

func must(hash string, err error) string {
	if err != nil {
		panic(err)
	}
	return hash
}

// CurrentUser is the signed-in user. A route gets it when its input has a field of this type.
type CurrentUser struct {
	ID        schema.UserID
	Name      string
	Role      schema.Role
	SessionID schema.SessionID
}

// Can is the rule behind web.Needs.
func (u CurrentUser) Can(p string) bool {
	switch u.Role {
	case schema.RoleAdmin:
		return true
	case schema.RoleMember:
		return p != string(permission.Admin)
	default:
		return strings.HasSuffix(p, ".read")
	}
}

type AuthService struct {
	db       *sql.DB
	events   *gusset.Events
	clock    *gusset.Clock
	users    *repositories.UserRepository
	sessions *repositories.SessionRepository
}

func NewAuthService(db *sql.DB, events *gusset.Events, clock *gusset.Clock, users *repositories.UserRepository, sessions *repositories.SessionRepository) *AuthService {
	return &AuthService{db: db, events: events, clock: clock, users: users, sessions: sessions}
}

type SignUp struct {
	Name     string `json:"name" minLength:"1" maxLength:"100"`
	Email    string `json:"email" format:"email"`
	Password string `json:"password" minLength:"8" maxLength:"1000"`
}

// SignUpAdmin makes the first user. After that, it refuses each call.
func (s *AuthService) SignUpAdmin(ctx context.Context, in SignUp) (*schema.User, error) {
	hash, err := argon2id.CreateHash(in.Password, hashing)
	if err != nil {
		return nil, err
	}
	admin := &schema.User{Name: in.Name, Email: in.Email, PasswordHash: hash, Role: schema.RoleAdmin}
	return admin, gusset.Tx(ctx, s.db, func(ctx context.Context) error {
		if exists, err := s.users.Exists(ctx); err != nil {
			return err
		} else if exists {
			return ErrSetupDone
		}
		return s.users.Create(ctx, admin)
	})
}

type Login struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// Login returns the token of a new session.
func (s *AuthService) Login(ctx context.Context, in Login) (gusset.Secret, error) {
	user, err := s.users.ByEmail(ctx, in.Email)
	if errors.Is(err, apperr.ErrNotFound) {
		user = &schema.User{PasswordHash: noUser} // an unknown account needs the same time as a wrong password
	} else if err != nil {
		return "", err
	}
	if match, err := argon2id.ComparePasswordAndHash(in.Password, user.PasswordHash); err != nil || !match {
		return "", errors.Join(err, ErrWrongCredentials)
	}
	return s.StartSession(ctx, user.ID)
}

// StartSession signs the user in. Each way to sign in ends here.
func (s *AuthService) StartSession(ctx context.Context, user schema.UserID) (gusset.Secret, error) {
	token := rand.Text()
	return gusset.Secret(token), s.sessions.Create(ctx, &schema.Session{UserID: user, TokenHash: hashToken(token)})
}

// The database has only the hash, so that a backup has no usable token.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Current finds the user of a token. It reads the user each time, so a change of the role has an effect immediately.
func (s *AuthService) Current(ctx context.Context, token string) (CurrentUser, error) {
	session, err := s.sessions.ByTokenHash(ctx, hashToken(token), s.clock.Now().Add(-SessionLifetime))
	if errors.Is(err, apperr.ErrNotFound) {
		err = apperr.Unauthorized("sign in first")
	}
	if err != nil {
		return CurrentUser{}, err
	}
	return CurrentUser{ID: session.UserID, Name: session.User.Name, Role: session.User.Role, SessionID: session.ID}, nil
}

type ChangePassword struct {
	Current string `json:"current"`
	New     string `json:"new" minLength:"8" maxLength:"1000"`
	User    CurrentUser
}

func (in ChangePassword) Validate() error {
	if in.New == in.Current {
		return apperr.InvalidField("new", "must be different from the current password")
	}
	return nil
}

// ChangePassword also ends all sessions of the user.
func (s *AuthService) ChangePassword(ctx context.Context, in ChangePassword) (gusset.None, error) {
	user, err := s.users.Get(ctx, in.User.ID)
	if err != nil {
		return gusset.None{}, err
	}
	if match, err := argon2id.ComparePasswordAndHash(in.Current, user.PasswordHash); err != nil || !match {
		return gusset.None{}, errors.Join(err, ErrWrongCredentials)
	}
	return gusset.None{}, s.setPassword(ctx, user.ID, in.New, false)
}

// setPassword ends all sessions of the user, unless keep is true.
func (s *AuthService) setPassword(ctx context.Context, user schema.UserID, password string, keep bool) error {
	hash, err := argon2id.CreateHash(password, hashing)
	if err != nil {
		return err
	}
	return gusset.Tx(ctx, s.db, func(ctx context.Context) error {
		if err := s.users.SetPassword(ctx, user, hash); err != nil || keep {
			return err
		}
		ids, err := s.sessions.OfUser(ctx, user)
		if err != nil {
			return err
		}
		return s.endSessions(ctx, ids...)
	})
}

func (s *AuthService) Logout(ctx context.Context, user CurrentUser) error {
	return s.endSessions(ctx, user.SessionID)
}

// endSessions publishes an event for each session, so that LiveController closes its connections.
func (s *AuthService) endSessions(ctx context.Context, ids ...schema.SessionID) error {
	return gusset.Tx(ctx, s.db, func(ctx context.Context) error {
		for _, id := range ids {
			if err := s.events.Publish(ctx, events.SessionEnded{SessionID: id}); err != nil {
				return err
			}
		}
		return s.sessions.Delete(ctx, ids...)
	})
}

type ResetPassword struct {
	Email string `arg:"email"`
	Keep  bool   `flag:"keep-sessions" help:"Do not sign out the other devices"`
}

// ResetPassword is a command for a user who cannot sign in.
func (s *AuthService) ResetPassword(ctx context.Context, in ResetPassword) (string, error) {
	user, err := s.users.ByEmail(ctx, in.Email)
	if err != nil {
		return "", err
	}
	password := strings.ToLower(rand.Text())
	return "The new password is " + password, s.setPassword(ctx, user.ID, password, in.Keep)
}
