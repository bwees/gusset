package repositories

import (
	"context"
	"time"

	"github.com/bwees/gusset/example/todo/database"
	"github.com/bwees/gusset/example/todo/schema"

	"github.com/skudra-go/ant"
)

type TaskRepository struct{ db *database.DB }

func NewTaskRepository(db *database.DB) *TaskRepository { return &TaskRepository{db: db} }

func (r *TaskRepository) Get(ctx context.Context, id schema.TaskID) (*schema.Task, error) {
	task, err := r.db.Tables(ctx).Tasks.Find(ctx, id)
	return task, database.Problem(err)
}

func (r *TaskRepository) Create(ctx context.Context, task *schema.Task) error {
	return database.Problem(r.db.Tables(ctx).Tasks.InsertOnly(ctx, task))
}

// InProject returns the tasks in the order of their due date.
func (r *TaskRepository) InProject(ctx context.Context, project schema.ProjectID) ([]*schema.Task, error) {
	return r.db.Tables(ctx).Tasks.
		Where(ant.Eq(&schema.Tasks.ProjectID, project)).
		OrderBy(&schema.Tasks.DueAt).
		ThenBy(&schema.Tasks.Title).
		All(ctx)
}

// Update writes the fields that a user can change.
func (r *TaskRepository) Update(ctx context.Context, task *schema.Task) error {
	_, err := r.db.Tables(ctx).Tasks.
		Where(ant.Eq(&schema.Tasks.ID, task.ID)).
		Update(ctx, ant.Set(&schema.Tasks.Title, task.Title), ant.Set(&schema.Tasks.DueAt, task.DueAt))
	return err
}

func (r *TaskRepository) Assign(ctx context.Context, id schema.TaskID, user schema.UserID) error {
	_, err := r.db.Tables(ctx).Tasks.
		Where(ant.Eq(&schema.Tasks.ID, id)).
		Update(ctx, ant.Set(&schema.Tasks.AssigneeID, &user))
	return err
}

// DueBetween returns the open tasks with an assignee.
func (r *TaskRepository) DueBetween(ctx context.Context, from, to time.Time) ([]*schema.Task, error) {
	return r.db.Tables(ctx).Tasks.
		Where(
			ant.Gte(&schema.Tasks.DueAt, &from), ant.Lt(&schema.Tasks.DueAt, &to),
			ant.IsNull(&schema.Tasks.DoneAt), ant.IsNotNull(&schema.Tasks.AssigneeID),
		).
		IncludeOne(&schema.Tasks.Assignee).
		OrderBy(&schema.Tasks.DueAt).
		All(ctx)
}

func (r *TaskRepository) DeleteDoneBefore(ctx context.Context, at time.Time) error {
	_, err := r.db.Tables(ctx).Tasks.Where(ant.Lt(&schema.Tasks.DoneAt, &at)).Delete(ctx)
	return err
}
