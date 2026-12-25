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
