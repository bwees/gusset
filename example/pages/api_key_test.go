package pages_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/secret"
	"github.com/bwees/gusset/web"
)

const keyPrefix = "todo_"

type Permission string

const (
	TaskRead  Permission = "task.read"
	TaskWrite Permission = "task.write"
	// Account is for the password and the keys of a user. No key can get it.
	Account Permission = "account"
)

func (Permission) Values() []Permission { return []Permission{TaskRead, TaskWrite, Account} }

// Key is a row of a table. It has only the hash of its text.
type Key struct {
	Hash        string
	Permissions []string
}

type Role string

func (r Role) Can(p string) bool { return r == "member" || p == string(TaskRead) }

type CurrentUser struct {
	Role Role
	Key  *Key
}

func (u CurrentUser) Can(p string) bool {
	return u.Role.Can(p) && (u.Key == nil || slices.Contains(u.Key.Permissions, p))
}

type (
	keyService  struct{ keys []Key }
	authService struct{}
)

func (s keyService) Current(_ context.Context, token string) (CurrentUser, error) {
	at := slices.IndexFunc(s.keys, func(k Key) bool { return k.Hash == secret.HashToken(token) })
	if at < 0 {
		return CurrentUser{}, apperr.Unauthorized("this key does not exist")
	}
	return CurrentUser{Role: "member", Key: &s.keys[at]}, nil
}

func (authService) Current(_ context.Context, token string) (CurrentUser, error) {
	if token != "session-of-ann" {
		return CurrentUser{}, apperr.Unauthorized("sign in first")
	}
	return CurrentUser{Role: "member"}, nil
}

type SignIn struct {
	keys keyService
	auth authService
}

func (m *SignIn) RegisterInputs(in *web.Inputs) {
	in.SignIn(m.currentUser, web.Cookie("session"), web.Bearer)
}

func (m *SignIn) currentUser(ctx context.Context, r *http.Request) (CurrentUser, error) {
	token := web.Token(r, "session")
	if strings.HasPrefix(token, keyPrefix) {
		return m.keys.Current(ctx, token)
	}
	return m.auth.Current(ctx, token)
}

type KeyController struct{}

func (c *KeyController) RegisterRoutes(r *web.Router) {
	r.Get("/tasks", c.ok, web.Route{Access: web.Needs(TaskRead), ID: "read"})
	r.Post("/tasks", c.ok, web.Route{Access: web.Needs(TaskWrite), ID: "write"})
	r.Get("/me", c.ok, web.Route{Access: web.SignedIn(), ID: "me"})
	r.Post("/keys", c.create, web.Route{Access: web.Needs(Account)})
}

func (c *KeyController) ok(context.Context, gusset.None) (gusset.None, error) {
	return gusset.None{}, nil
}

func (c *KeyController) create(context.Context, gusset.None) (gusset.None, error) {
	return gusset.None{}, nil
}

func TestAPIKeysOfThePages(t *testing.T) {
	key := Key{Hash: secret.HashToken(keyPrefix + "abc"), Permissions: []string{string(TaskRead)}}
	a := gussettest.New(t, func(c noConfig) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), {Name: "todo", Layers: gusset.Layers{"all": {
			func() *SignIn { return &SignIn{keys: keyService{[]Key{key}}} }, func() *KeyController { return &KeyController{} },
		}}}}}
	})
	for _, test := range []struct{ token, method, path, code string }{
		{"session-of-ann", "POST", "/keys", ""},
		{"todo_abc", "GET", "/tasks", ""},
		{"todo_abc", "POST", "/tasks", "permission_missing"},
		{"todo_abc", "POST", "/keys", "permission_missing"},
		{"todo_abc", "GET", "/me", ""}, // the trap of the page
		{"todo_other", "GET", "/tasks", "unauthorized"},
		{"", "GET", "/tasks", "unauthorized"},
	} {
		client := a.Visitor()
		if test.token != "" {
			client = client.With("Authorization", "Bearer "+test.token)
		}
		if test.code != "" {
			client.Fails(test.code, test.method, test.path, nil)
		} else if got := client.Do(test.method, test.path, nil); got.Code >= http.StatusBadRequest {
			t.Errorf("%s %s with %q: %d", test.method, test.path, test.token, got.Code)
		}
	}
}
