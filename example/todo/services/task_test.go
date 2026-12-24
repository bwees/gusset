package services_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/example/todo/config"
	"github.com/bwees/gusset/example/todo/events"
	"github.com/bwees/gusset/example/todo/repositories"
	"github.com/bwees/gusset/example/todo/schema"
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/example/todo/todotest"
	"github.com/bwees/gusset/patch"
)

func assign(a *todotest.App) schema.User {
	ann := a.User(schema.User{})
	task := a.Task(schema.Task{ProjectID: a.Project(schema.Project{OwnerID: ann.ID}).ID, Title: "Water the roses"})
	a.As(ann).Post[gusset.None]("/tasks/{id}/assignee", services.AssignTask{ID: task.ID, AssigneeID: ann.ID})
	return ann
}

func TestTheAssigneeGetsAMailAfterTwoFailures(t *testing.T) {
	a := todotest.New(t)
	a.Mailer.FailNext(2, errors.New("the mail server does not answer"))
	ann := assign(a)
	a.Settle()

	want := []todotest.Mail{{To: ann.Email, Subject: "New task", Text: "You have a new task: Water the roses"}}
	if got := a.Mailer.All(); !slices.Equal(got, want) {
		t.Errorf("mails: %v, want %v", got, want)
	}
}

func TestAMailThatNeverLeavesGivesUp(t *testing.T) {
	a := todotest.New(t)
	a.Mailer.FailNext(5, errors.New("the mail server does not answer"))
	assign(a)

	got := a.GaveUp()
	if len(got) != 1 || got[0].Handler != "events.MailAssignee" || got[0].Attempts != 5 {
		t.Errorf("gave up: %v", got)
	}
}

func TestAMailForEachTaskOfToday(t *testing.T) {
	a := todotest.New(t)
	ann := a.User(schema.User{})
	task := func(title string, due time.Time) {
		a.Task(schema.Task{Title: title, AssigneeID: &ann.ID, DueAt: &due})
	}
	task("tomorrow", a.Now().Add(24*time.Hour))
	task("next week", a.Now().AddDate(0, 0, 7))

	a.Advance(18 * time.Hour) // from Monday 12:00 to Tuesday 06:00
	if got := a.Mailer.All(); len(got) != 0 {
		t.Fatalf("mails before 07:00: %v", got)
	}
	a.Advance(time.Hour)
	if got := a.Mailer.All(); len(got) != 1 || got[0].Text != "tomorrow" {
		t.Errorf("mails: %v", got)
	}
}

func TestOldTasksGoAway(t *testing.T) {
	a := todotest.New(t, func(c *config.Config) { c.KeepDays = 7 })
	done := a.Now()
	task := a.Task(schema.Task{DoneAt: &done})
	tasks := a.Get[*repositories.TaskRepository]()

	a.Advance(6 * 24 * time.Hour)
	if _, err := tasks.Get(t.Context(), task.ID); err != nil {
		t.Fatal("deleted too early:", err)
	}
	a.Advance(2 * 24 * time.Hour)
	if _, err := tasks.Get(t.Context(), task.ID); err == nil {
		t.Error("the task still exists after 8 days")
	}
}

func TestAPatchChangesOnlyTheSentFields(t *testing.T) {
	a := todotest.New(t)
	ann, due := a.User(schema.User{}), a.Now()
	task := a.Task(schema.Task{ProjectID: a.Project(schema.Project{OwnerID: ann.ID}).ID, Title: "Water the roses", DueAt: &due})
	client, title := a.As(ann), "Water all roses"

	if got := client.Patch[schema.Task]("/tasks/{id}", services.UpdateTask{ID: task.ID, Title: &title}); got.Title != title || got.DueAt == nil {
		t.Errorf("a new title: %+v", got)
	}
	client.Patch[schema.Task]("/tasks/{id}", services.UpdateTask{ID: task.ID, DueAt: patch.Null[time.Time]()})
	if got, _ := a.Get[*repositories.TaskRepository]().Get(t.Context(), task.ID); got.Title != title || got.DueAt != nil {
		t.Errorf("no due date: %+v", got)
	}
}

func TestAttachment(t *testing.T) {
	a := todotest.New(t)
	ann := a.User(schema.User{})
	task := a.Task(schema.Task{ProjectID: a.Project(schema.Project{OwnerID: ann.ID}).ID})
	client := a.As(ann)
	client.Fails("not_found", "GET", "/tasks/{id}/attachment", services.TaskByID{ID: task.ID})

	client.With("Content-Type", "image/png").Post[gusset.None]("/tasks/{id}/attachment", services.AttachFile{ID: task.ID, Content: strings.NewReader("a picture")})
	if file := client.Do("GET", "/tasks/{id}/attachment", services.TaskByID{ID: task.ID}); file.Body.String() != "a picture" {
		t.Errorf("%d %s", file.Code, file.Body)
	}
}

func TestAJobForADeletedTaskDoesNothing(t *testing.T) {
	a := todotest.New(t)
	task := a.Task(schema.Task{})
	a.Enqueue(events.MailAssignee{TaskID: task.ID})
	if got := a.Mailer.All(); len(got) != 0 {
		t.Errorf("mails: %v", got)
	}
}
