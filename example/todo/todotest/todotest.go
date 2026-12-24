// Package todotest starts the todo application in a test. It has the fakes and the rows that many tests need.
package todotest

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/bwees/gusset/example/todo/app"
	"github.com/bwees/gusset/example/todo/config"
	"github.com/bwees/gusset/example/todo/database"
	"github.com/bwees/gusset/example/todo/schema"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/session"

	"github.com/skudra-go/ant"
)

type App struct {
	*gussettest.App
	T      *testing.T
	Mailer *Mailer
}

// New starts the application with an empty database. change is for a test that needs a different configuration.
func New(t *testing.T, change ...func(c *config.Config)) *App {
	t.Helper()
	t.Parallel()
	mailer := &Mailer{}
	return &App{T: t, Mailer: mailer, App: gussettest.New(t, app.New, gussettest.Options[config.Config]{
		Fakes: []any{mailer},
		Config: func(c *config.Config) {
			c.DataDir = t.TempDir()
			c.DB.File = filepath.Join(c.DataDir, "todo.db")
			for _, fn := range change {
				fn(c)
			}
		},
	})}
}

// Mailer keeps the messages and sends nothing.
type Mailer struct{ gussettest.Calls[Mail] }

type Mail struct{ To, Subject, Text string }

func (m *Mailer) Send(_ context.Context, to, subject, text string) error {
	return m.Record(Mail{To: to, Subject: subject, Text: text})
}

// Tables is for a test that reads or changes a row directly.
func (a *App) Tables() *schema.Tables { return a.Get[*database.DB]().Tables(a.T.Context()) }

func insert[T any](a *App, table *ant.Table[T], row T) T {
	a.T.Helper()
	if err := table.InsertOnly(a.T.Context(), &row); err != nil {
		a.T.Fatal(err)
	}
	return row
}

// User inserts u. It fills the fields that a test does not need.
func (a *App) User(u schema.User) schema.User {
	if u.Name == "" {
		u.Name = gussettest.Unique("user")
	}
	if u.Email == "" {
		u.Email = u.Name + "@example.com"
	}
	if u.Role == "" {
		u.Role = schema.RoleMember
	}
	return insert(a, &a.Tables().Users, u)
}

// As is a client with a new session of the user. The requests pass through the sign-in of the application.
func (a *App) As(user schema.User) *gussettest.Client {
	a.T.Helper()
	token, err := a.Get[*session.Sessions[schema.Session]]().Start(a.T.Context(), &schema.Session{UserID: user.ID})
	if err != nil {
		a.T.Fatal(err)
	}
	return a.Visitor().With("Authorization", "Bearer "+token.Reveal())
}

func (a *App) Project(p schema.Project) schema.Project {
	if p.OwnerID.IsZero() {
		p.OwnerID = a.User(schema.User{}).ID
	}
	if p.Name == "" {
		p.Name = gussettest.Unique("project")
	}
	return insert(a, &a.Tables().Projects, p)
}

func (a *App) Task(k schema.Task) schema.Task {
	if k.ProjectID.IsZero() {
		k.ProjectID = a.Project(schema.Project{}).ID
	}
	if k.Title == "" {
		k.Title = gussettest.Unique("task")
	}
	return insert(a, &a.Tables().Tasks, k)
}

// Member lets the user see the project.
func (a *App) Member(project schema.Project, user schema.User) {
	insert(a, &a.Tables().ProjectMembers, schema.ProjectMember{ProjectID: project.ID, UserID: user.ID})
}
