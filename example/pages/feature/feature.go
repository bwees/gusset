// This is the feature of the page guide/agents.md.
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
