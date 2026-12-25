---
title: For AI agents
description: The rules, one complete feature and a list of the pages, for an AI agent that writes an application with gusset.
---

# Write an application with gusset

This page is for an AI agent, and it is sufficient for a normal feature. You do not know gusset from your training, so do not guess a name. Find it on these pages or with `go doc`.

## Rules

1. **List each constructor in a layer** of `gusset.App`. gusset calls it, and finds each parameter by its type. Do not call a constructor yourself. It only stores its parameters.
2. **gusset finds a method by its name:** `RegisterRoutes`, `RegisterHandlers`, `RegisterInputs`, `RegisterCommands`, `Migrate`, `OnStart`, `OnStop` and others. You do not register the component.
3. **Keep the layers of the project.** A controller uses a service, and a service uses a repository. If a service needs a different service, publish an event. `Rules` checks this at startup.
4. **A handler of a route is `func(context.Context, In) (Out, error)`.** Use `gusset.None` for no input or no output. Each field of `In` needs a tag: `path`, `query`, `header`, `cookie` or `json`. The user has no tag.
5. **A `json` field is required.** Add `omitzero` or a `default` to make it optional. An unknown JSON field is an error.
6. **Each route needs `Access`:** `web.Public()`, `web.SignedIn()` or `web.Needs(permission)`. gusset adds `/api` before the path. `Access` does not know the row, so the service checks who can see it.
7. **Return an error of `apperr` if the client can react.** Each other error becomes a 500, or a 503 at the end of the time limit. Only the log has its text.
8. **Begin a transaction with `gusset.Tx`** in the service. Use only the inner `ctx` in it. In a repository, call `gusset.Conn(ctx, r.db)` for each query.
9. **An event calls its handlers at once,** in the transaction of the publisher. **A job runs after the commit,** and can run two times. Do slow work and calls to outside systems in a job, with one call in each job. Put IDs in the job, and read the row in its handler.
10. **Jobs are in memory by default,** and a stop of the process loses the ones that wait. For work that must occur, such as a mail, add `river.Module`, which keeps them in the database.
11. **Go 1.27 has methods with type parameters,** such as `client.Get[Task](path, in)`. This is correct code.
12. **A test starts the complete application** and calls its routes as a user. If the project has a test package, such as `todotest`, use it.
13. **Read the complete startup error.** It lists all mistakes that gusset found, and says how to correct them.

## One complete feature

Ann makes a task for Bob, and Bob gets a mail. The code is one package here. In a project, put each part in the package of its layer, and add the constructors to the list that exists.

```go source="feature/feature.go" title="feature.go"
package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/smtp"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/river"
	"github.com/bwees/gusset/web"

	_ "github.com/ncruces/go-sqlite3/driver"
)

type Config struct {
	Web        web.Config `envPrefix:"WEB_"`
	Database   string     `env:"DATABASE" envDefault:"todo.db"`
	MailServer string     `env:"MAIL_SERVER,required"`
}

// New lists all constructors. gusset gives each parameter to a constructor by its type.
func New(c Config) gusset.App {
	return gusset.App{
		Modules: []gusset.Module{web.Module(c.Web), river.Module(river.SQLite), {Name: "todo", Layers: gusset.Layers{
			"controller": {NewTaskController, NewSignIn},
			"service":    {NewTaskService, NewMailService},
			"repository": {NewTaskRepository, NewMailClient},
			"database":   {Open, NewTables},
		}}},
		Rules: gusset.Rules{ // which layers a layer can use
			"controller": {"service"},
			"service":    {"repository", "database"},
			"repository": {"database"},
		},
	}
}

func main() { gusset.Main(New) }

// Database

func Open(c Config) (*sql.DB, error) {
	return sql.Open("sqlite3", "file:"+c.Database+"?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
}

type Tables struct{ db *sql.DB }

func NewTables(db *sql.DB) *Tables { return &Tables{db} }

// Migrate runs at each start, before all other work.
func (t *Tables) Migrate(ctx context.Context) error {
	_, err := t.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tasks (
		id INTEGER PRIMARY KEY, title TEXT NOT NULL, owner TEXT NOT NULL, assignee TEXT NOT NULL, created_at DATETIME NOT NULL)`)
	return err
}

// Repositories

type Task struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Owner     string    `json:"owner"`
	Assignee  string    `json:"assignee"`
	CreatedAt time.Time `json:"createdAt"`
}

type TaskRepository struct{ db *sql.DB }

func NewTaskRepository(db *sql.DB) *TaskRepository { return &TaskRepository{db} }

func (r *TaskRepository) Create(ctx context.Context, t *Task) error {
	return gusset.Conn(ctx, r.db).QueryRowContext(ctx, "INSERT INTO tasks (title, owner, assignee, created_at) VALUES (?, ?, ?, ?) RETURNING id",
		t.Title, t.Owner, t.Assignee, t.CreatedAt).Scan(&t.ID)
}

func (r *TaskRepository) Get(ctx context.Context, id int64) (Task, error) {
	t := Task{ID: id}
	err := gusset.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT title, owner, assignee, created_at FROM tasks WHERE id = ?", id).
		Scan(&t.Title, &t.Owner, &t.Assignee, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = apperr.NotFound("task %d not found", id)
	}
	return t, err
}

// Mailer is an outside system. It is an interface, so that a test can replace it.
type Mailer interface {
	Send(ctx context.Context, to, text string) error
}

type MailClient struct{ server string }

func NewMailClient(c Config) *MailClient { return &MailClient{c.MailServer} }

func (m *MailClient) Send(_ context.Context, to, text string) error {
	return smtp.SendMail(m.server, nil, "todo@example.com", []string{to}, []byte("Subject: New task\r\n\r\n"+text+"\r\n"))
}

// Services

type (
	TaskAssigned struct{ TaskID int64 } // an event
	MailAssignee struct{ TaskID int64 } // a job
	CurrentUser  struct{ Email string }
)

type TaskService struct {
	db     *sql.DB
	events *gusset.Events
	clock  *gusset.Clock
	tasks  *TaskRepository
}

func NewTaskService(db *sql.DB, events *gusset.Events, clock *gusset.Clock, tasks *TaskRepository) *TaskService {
	return &TaskService{db, events, clock, tasks}
}

type CreateTask struct {
	Title    string `json:"title" minLength:"1" maxLength:"200"`
	Assignee string `json:"assignee" format:"email"`
	User     CurrentUser
}

// Create saves the task and calls the event handlers in one transaction.
func (s *TaskService) Create(ctx context.Context, in CreateTask) (Task, error) {
	task := Task{Title: in.Title, Owner: in.User.Email, Assignee: in.Assignee, CreatedAt: s.clock.Now()}
	err := gusset.Tx(ctx, s.db, func(ctx context.Context) error {
		if err := s.tasks.Create(ctx, &task); err != nil {
			return err
		}
		return s.events.Publish(ctx, TaskAssigned{TaskID: task.ID})
	})
	return task, err
}

type TaskByID struct {
	ID   int64 `path:"id"`
	User CurrentUser
}

func (s *TaskService) Get(ctx context.Context, in TaskByID) (Task, error) {
	task, err := s.tasks.Get(ctx, in.ID)
	if err == nil && in.User.Email != task.Owner && in.User.Email != task.Assignee {
		err = apperr.NotFound("task %d not found", in.ID)
	}
	return task, err
}

type MailService struct {
	jobs   *gusset.Jobs
	tasks  *TaskRepository
	mailer Mailer
}

func NewMailService(jobs *gusset.Jobs, tasks *TaskRepository, mailer Mailer) *MailService {
	return &MailService{jobs, tasks, mailer}
}

func (s *MailService) RegisterHandlers(h *gusset.Handlers) {
	h.Event(s.taskAssigned)
	h.Job(s.mailAssignee, gusset.HandlerOptions{Attempts: 5})
}

// taskAssigned runs in the transaction of the publisher. The job starts after the commit.
func (s *MailService) taskAssigned(ctx context.Context, e TaskAssigned) error {
	return s.jobs.Enqueue(ctx, MailAssignee{TaskID: e.TaskID})
}

func (s *MailService) mailAssignee(ctx context.Context, job MailAssignee) error {
	task, err := s.tasks.Get(ctx, job.TaskID)
	if err != nil {
		return err
	}
	return s.mailer.Send(ctx, task.Assignee, "You have a new task: "+task.Title)
}

// Controllers

type TaskController struct{ tasks *TaskService }

func NewTaskController(tasks *TaskService) *TaskController { return &TaskController{tasks} }

func (c *TaskController) RegisterRoutes(r *web.Router) {
	r.Post("/tasks", c.tasks.Create, web.Route{Access: web.SignedIn()})
	r.Get("/tasks/{id}", c.tasks.Get, web.Route{Access: web.SignedIn()})
}

// SignIn trusts a header. This is safe only behind a proxy that signs users in and always sets the header itself.
type SignIn struct{}

func NewSignIn() *SignIn { return &SignIn{} }

func (s *SignIn) RegisterInputs(in *web.Inputs) { in.SignIn(s.currentUser) }

func (s *SignIn) currentUser(_ context.Context, r *http.Request) (CurrentUser, error) {
	email := r.Header.Get("X-Remote-User")
	if email == "" {
		return CurrentUser{}, apperr.Unauthorized("sign in first")
	}
	return CurrentUser{Email: email}, nil
}
```

The test starts the complete application with a real database. Only the mail server is a fake:

```go source="feature/feature_test.go" title="feature_test.go"
package main

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bwees/gusset/gussettest"
)

type Mail struct{ To, Text string }

type FakeMailer struct{ gussettest.Calls[Mail] }

func (m *FakeMailer) Send(_ context.Context, to, text string) error { return m.Record(Mail{to, text}) }

func TestTheAssigneeGetsAMail(t *testing.T) {
	t.Parallel()
	mailer := &FakeMailer{}
	a := gussettest.New(t, New, gussettest.Options[Config]{
		Fakes:  []any{mailer},
		Config: func(c *Config) { c.Database = filepath.Join(t.TempDir(), "todo.db") },
	})
	as := func(email string) *gussettest.Client { return a.Visitor().With("X-Remote-User", email) }

	task := as("ann@example.com").Post[Task]("/tasks", CreateTask{Title: "Water the roses", Assignee: "bob@example.com"})
	a.Settle() // waits for the job

	if got := mailer.All(); !slices.Equal(got, []Mail{{"bob@example.com", "You have a new task: Water the roses"}}) {
		t.Errorf("mails: %v", got)
	}
	if got := as("bob@example.com").Get[Task]("/tasks/{id}", TaskByID{ID: task.ID}); got != task {
		t.Errorf("bob gets %v, want %v", got, task)
	}
	as("eve@example.com").Fails("not_found", "GET", "/tasks/{id}", TaskByID{ID: task.ID})
	as("ann@example.com").Fails("invalid", "POST", "/tasks", CreateTask{Assignee: "bob@example.com"})
	a.Visitor().Fails("unauthorized", "POST", "/tasks", CreateTask{Title: "Water the roses", Assignee: "bob@example.com"})
}
```

- **Postgres:** use `river.Module(river.Postgres)`, the driver `github.com/jackc/pgx/v5/stdlib`, and `$1` in a query.
- **A later change of a table:** call a migration tool in `Migrate`.
- **A sign-in with passwords:** copy the code of [guide/passwords-and-sessions.md](passwords-and-sessions.md).

## You know this, write that

| You know                                       | Write this                                                                                                                                                                                    |
| ---------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `validate:"required"`                          | `minLength:"1"` for a text, because a required `json` field can still be empty. A tag of a different library, such as `validate` or `min`, stops the startup.                                 |
| `min:"1"`, `max:"9"`                           | `minimum:"1"` for a number, `minLength:"1"` for a text, `minItems:"1"` for a list.                                                                                                            |
| `time.Now()`                                   | `s.clock.Now()`. The constructor asks for `*gusset.Clock`.                                                                                                                                    |
| `go func() { … }()`                            | `jobs.Enqueue` for one piece of work, `h.Every` or `h.Schedule` for work that repeats, `h.Run` for a loop without an end                                                                      |
| `db.QueryContext(ctx, …)`, `db.BeginTx`        | `gusset.Conn(ctx, r.db).QueryContext(ctx, …)`, and `gusset.Tx`. A query on `db` is not in the transaction. In a `gusset.Tx` on SQLite, such a write waits for the transaction and fails.      |
| `func(w http.ResponseWriter, r *http.Request)` | `func(ctx, In) (Out, error)`. For a file, a cookie or a header, return `web.File` or `web.Response` from a method of the controller. `r.Handle` is for a library with its own `http.Handler`. |
| `http.Error(w, "…", 404)`                      | `return apperr.NotFound("task %d not found", id)`                                                                                                                                             |
| `os.Exit(0)`, or a signal to the own process   | `s.process.Stop()`. The constructor asks for `*gusset.Process`.                                                                                                                               |
| `os.Getenv("MAIL_SERVER")`                     | A field of the configuration with the tag `env`. The constructor asks for the configuration.                                                                                                  |
| `time.Sleep` in a test                         | `a.Settle()` waits for the background work, and `a.Advance(time.Hour)` moves the time                                                                                                         |
| A mock of a repository                         | The real repository with a new database, as in the test above. Only an outside system gets a fake, through an interface.                                                                      |

## Commands

A command also needs the required variables, such as `MAIL_SERVER` above.

```sh
go get github.com/bwees/gusset           # needs Go 1.27
go run .                                 # starts the server on :8080
go run . config                          # shows each variable, its value and its default
go run . migrate                         # changes the tables and stops
go run . openapi                         # writes the OpenAPI document, without a database
go test ./...
go doc github.com/bwees/gusset/web.Route # the fields and methods of a type
```

## Pages

The pages are in the folder `docs/docs` of the module. This command shows the folder of the module:

```sh
go list -m -f '{{.Dir}}' github.com/bwees/gusset
```

`example/todo` in the same folder is a larger application with a sign-in, live events and commands. Read a page before you write that part:

- [reference/interfaces.md](../reference/interfaces.md): a method that gusset calls, its signature, or a startup error
- [reference/web.md](../reference/web.md): an option of a route, a tag of an input, a type of an output, or a startup error of a route
- [guide/input.md](input.md): a list, a `PATCH`, fixed values, a rule about two fields, or an upload
- [guide/output.md](output.md): a file, a cookie, a different status, a stream, or a long list with a cursor
- [guide/routes.md](routes.md): a rate limit, a path without `/api`, or a normal `http.Handler`
- [guide/errors.md](errors.md): an error code of your own
- [guide/middleware.md](middleware.md): code around each request, or your own type in each input
- [guide/sign-in.md](sign-in.md): the user, permissions, or API keys
- [guide/sessions.md](sessions.md): the store and the time limits of a session
- [guide/passwords-and-sessions.md](passwords-and-sessions.md): a complete sign-in to copy
- [guide/uploads.md](uploads.md): a large file in parts
- [guide/web-application.md](web-application.md): the files of a web application, or a different origin
- [guide/api-document.md](api-document.md): a client from the OpenAPI document
- [guide/database.md](database.md): an ORM, a driver, or work after the commit
- [guide/events.md](events.md): an event for each process, a history of all events, or a handler that refuses a change
- [guide/background-work.md](background-work.md): attempts, a delay, `Unique`, an order key, or a change of a job
- [guide/schedules.md](schedules.md): work at set times, after an interval, or in a loop
- [guide/live-events.md](live-events.md): an event for a browser, with Socket.IO
- [guide/application.md](application.md): layers, rules, providers, or two components for one interface
- [guide/processes.md](processes.md): more than one process
- [guide/configuration.md](configuration.md): a secret, or a check of a variable
- [guide/commands.md](commands.md): a command of your own
- [guide/observability.md](observability.md): a log line, a metric, or a health check
- [guide/testing.md](testing.md): the test package of a project: rows, users, fakes
- [guide/testing-background-work.md](testing-background-work.md): the time, a failed job, or a live event in a test
- [reference/test-kit.md](../reference/test-kit.md): a method or a message of the test kit
- [reference/libraries.md](../reference/libraries.md): a library for something that gusset does not have
- [operate/deploy.md](../operate/deploy.md): a deployment, or a stop from your code
- [project/upgrade.md](../project/upgrade.md): a new version of gusset

## Point to this page

Put these lines in the `AGENTS.md` of your project. If your database library also has a page for agents, add its path.

```markdown title="AGENTS.md"
## gusset

This project uses the Go framework gusset. You do not know it from your training.
Before you write code, read `docs/docs/guide/agents.md` in the folder that this command shows:

    go list -m -f '{{.Dir}}' github.com/bwees/gusset
```
