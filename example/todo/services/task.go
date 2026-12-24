package services

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/example/todo/config"
	"github.com/bwees/gusset/example/todo/events"
	"github.com/bwees/gusset/example/todo/providers"
	"github.com/bwees/gusset/example/todo/repositories"
	"github.com/bwees/gusset/example/todo/schema"
	"github.com/bwees/gusset/patch"
)

type TaskService struct {
	db          *sql.DB
	jobs        *gusset.Jobs
	clock       *gusset.Clock
	config      config.Config
	tasks       *repositories.TaskRepository
	attachments *repositories.AttachmentRepository
	users       *repositories.UserRepository
	access      *providers.ProjectAccess
	mailer      repositories.Mailer
}

func NewTaskService(db *sql.DB, jobs *gusset.Jobs, clock *gusset.Clock, c config.Config, tasks *repositories.TaskRepository, attachments *repositories.AttachmentRepository, users *repositories.UserRepository, access *providers.ProjectAccess, mailer repositories.Mailer) *TaskService {
	return &TaskService{db: db, jobs: jobs, clock: clock, config: c, tasks: tasks, attachments: attachments, users: users, access: access, mailer: mailer}
}

func (s *TaskService) RegisterHandlers(h *gusset.Handlers) {
	h.Job(s.mailAssignee, gusset.HandlerOptions{Attempts: 5})
	h.Job(s.mailDueTask)
	h.Schedule("0 7 * * *", s.mailTasksOfToday)
	h.Schedule("0 3 * * *", s.clean)
}

type CreateTask struct {
	ProjectID schema.ProjectID `path:"id"`
	Title     string           `json:"title" minLength:"1" maxLength:"200"`
	DueAt     *time.Time       `json:"dueAt,omitzero"`
	User      CurrentUser
}

type AssignTask struct {
	ID         schema.TaskID `path:"id"`
	AssigneeID schema.UserID `json:"assigneeId"`
	User       CurrentUser
}

func (s *TaskService) List(ctx context.Context, in ProjectByID) ([]*schema.Task, error) {
	if _, err := s.access.Visible(ctx, in.ID, in.User.ID); err != nil {
		return nil, err
	}
	return s.tasks.InProject(ctx, in.ID)
}

func (s *TaskService) Create(ctx context.Context, in CreateTask) (*schema.Task, error) {
	if _, err := s.access.Visible(ctx, in.ProjectID, in.User.ID); err != nil {
		return nil, err
	}
	task := &schema.Task{ProjectID: in.ProjectID, Title: in.Title, Labels: []string{}, DueAt: in.DueAt}
	err := s.tasks.Create(ctx, task)
	return task, err
}

// Assign saves the user and adds the job in one transaction. The mail leaves later, in the background.
func (s *TaskService) Assign(ctx context.Context, in AssignTask) (gusset.None, error) {
	task, err := s.tasks.Get(ctx, in.ID)
	if err != nil {
		return gusset.None{}, err
	}
	for _, user := range []schema.UserID{in.User.ID, in.AssigneeID} {
		if _, err := s.access.Visible(ctx, task.ProjectID, user); err != nil {
			return gusset.None{}, err
		}
	}
	return gusset.None{}, gusset.Tx(ctx, s.db, func(ctx context.Context) error {
		if err := s.tasks.Assign(ctx, task.ID, in.AssigneeID); err != nil {
			return err
		}
		return s.jobs.Enqueue(ctx, events.MailAssignee{TaskID: task.ID})
	})
}

func (s *TaskService) mailAssignee(ctx context.Context, job events.MailAssignee) error {
	task, err := s.tasks.Get(ctx, job.TaskID)
	if err != nil {
		return err
	}
	if task.AssigneeID == nil {
		return nil
	}
	user, err := s.users.Get(ctx, *task.AssigneeID)
	if err != nil {
		return err
	}
	return s.mailer.Send(ctx, user.Email, "New task", fmt.Sprintf("You have a new task: %s", task.Title))
}

// mailTasksOfToday adds one job for each task that is due in the next 24 hours, so that a failed mail repeats no other mail.
func (s *TaskService) mailTasksOfToday(ctx context.Context) error {
	now := s.clock.Now()
	due, err := s.tasks.DueBetween(ctx, now, now.Add(24*time.Hour))
	if err != nil {
		return err
	}
	jobs := make([]events.MailDueTask, len(due))
	for i, task := range due {
		jobs[i] = events.MailDueTask{TaskID: task.ID}
	}
	return s.jobs.EnqueueAll(ctx, jobs)
}

func (s *TaskService) mailDueTask(ctx context.Context, job events.MailDueTask) error {
	task, err := s.tasks.Get(ctx, job.TaskID)
	if err != nil || task.AssigneeID == nil {
		return err
	}
	user, err := s.users.Get(ctx, *task.AssigneeID)
	if err != nil {
		return err
	}
	return s.mailer.Send(ctx, user.Email, "Due today", task.Title)
}

func (s *TaskService) clean(ctx context.Context) error {
	return s.tasks.DeleteDoneBefore(ctx, s.clock.Now().AddDate(0, 0, -s.config.KeepDays))
}

// UpdateTask changes only the fields that the client sends. A client can remove the due date with null.
type UpdateTask struct {
	ID    schema.TaskID          `path:"id"`
	Title *string                `json:"title,omitzero" minLength:"1" maxLength:"200"`
	DueAt patch.Field[time.Time] `json:"dueAt,omitzero"`
	User  CurrentUser
}

func (s *TaskService) Update(ctx context.Context, in UpdateTask) (*schema.Task, error) {
	task, err := s.visible(ctx, in.ID, in.User)
	if err != nil {
		return nil, err
	}
	if in.Title != nil {
		task.Title = *in.Title
	}
	if in.DueAt.Set {
		task.DueAt = in.DueAt.Value
	}
	return task, s.tasks.Update(ctx, task)
}

type TaskByID struct {
	ID   schema.TaskID `path:"id"`
	User CurrentUser
}

type AttachFile struct {
	ID      schema.TaskID `path:"id"`
	Content io.Reader     `body:"application/pdf,image/*"`
	User    CurrentUser
}

func (s *TaskService) visible(ctx context.Context, id schema.TaskID, user CurrentUser) (*schema.Task, error) {
	task, err := s.tasks.Get(ctx, id)
	if err == nil {
		_, err = s.access.Visible(ctx, task.ProjectID, user.ID)
	}
	return task, err
}

func (s *TaskService) Attach(ctx context.Context, in AttachFile) (gusset.None, error) {
	if _, err := s.visible(ctx, in.ID, in.User); err != nil {
		return gusset.None{}, err
	}
	return gusset.None{}, s.attachments.Save(in.ID, in.Content)
}

func (s *TaskService) Attachment(ctx context.Context, in TaskByID) (*os.File, error) {
	if _, err := s.visible(ctx, in.ID, in.User); err != nil {
		return nil, err
	}
	return s.attachments.Open(in.ID)
}
