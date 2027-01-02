package services_test

import (
	"errors"
	"testing"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/example/todo/events"
	"github.com/bwees/gusset/example/todo/repositories"
	"github.com/bwees/gusset/example/todo/schema"
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/example/todo/todotest"
)

func TestShareAProject(t *testing.T) {
	a := todotest.New(t)
	ann, bob := a.User(schema.User{Name: "Ann"}), a.User(schema.User{})
	garden := a.Project(schema.Project{OwnerID: ann.ID, Name: "Garden"})
	byID := services.ProjectByID{ID: garden.ID}
	a.As(bob).Fails("not_found", "GET", "/projects/{id}", byID)

	screen := a.As(bob).Live("/live")
	a.As(ann).Post[gusset.None]("/projects/{id}/members", services.ShareProject{ID: garden.ID, UserID: bob.ID})
	a.Settle()

	if got := a.As(bob).Get[schema.Project]("/projects/{id}", byID); got.Name != "Garden" {
		t.Errorf("bob sees the project %q", got.Name)
	}
	got := screen.Events[events.NotificationCreated]("NotificationCreated")
	if len(got) != 1 || got[0].Text != `Ann shared the project "Garden" with you` {
		t.Errorf("the screen of bob got %v", got)
	}
}

func TestOnlyTheOwnerSharesAProject(t *testing.T) {
	a := todotest.New(t)
	bob := a.User(schema.User{})
	share := services.ShareProject{ID: a.Project(schema.Project{}).ID, UserID: bob.ID}

	a.As(bob).Fails("forbidden", "POST", "/projects/{id}/members", share)
	a.Visitor().Fails("unauthorized", "POST", "/projects/{id}/members", share)
	a.As(a.User(schema.User{Role: schema.RoleGuest})).Fails("permission_missing", "POST", "/projects/{id}/members", share)

	if got := a.Events[events.ProjectShared](); len(got) != 0 {
		t.Errorf("events: %v", got)
	}
}

func TestAProjectNeedsAName(t *testing.T) {
	a := todotest.New(t)
	refused := a.As(a.User(schema.User{})).Fails("invalid", "POST", "/projects", services.CreateProject{})
	if len(refused.Errors) != 1 || refused.Errors[0].Field != "name" {
		t.Errorf("wrong fields: %v", refused.Errors)
	}
}

func TestErrorsOfTheDatabase(t *testing.T) {
	a := todotest.New(t)
	ann, bob := a.User(schema.User{}), a.User(schema.User{})
	garden := a.Project(schema.Project{OwnerID: ann.ID})
	share := services.ShareProject{ID: garden.ID, UserID: bob.ID}
	a.As(ann).Post[gusset.None]("/projects/{id}/members", share)
	a.As(ann).Fails("conflict", "POST", "/projects/{id}/members", share)
	noOwner := &schema.Project{OwnerID: schema.NewID[schema.User](), Name: "Cellar"}
	if err := a.Get[*repositories.ProjectRepository]().Create(t.Context(), noOwner); !errors.Is(err, apperr.ErrConflict) {
		t.Error(err)
	}

	unknown := services.ProjectByID{ID: schema.NewID[schema.Project]()}
	if missing := a.As(ann).Fails("not_found", "GET", "/projects/{id}", unknown); missing.Detail != "project not found" {
		t.Error(missing.Detail)
	}
	if _, err := a.Command("reset-password", "eve@example.com"); err == nil || err.Error() != "user not found" {
		t.Error(err)
	}
}

func TestAProjectHasALargestNumberOfMembers(t *testing.T) {
	a := todotest.New(t)
	ann := a.User(schema.User{})
	garden := a.Project(schema.Project{OwnerID: ann.ID})
	for range 50 {
		a.Member(garden, a.User(schema.User{}))
	}
	full := a.As(ann).Fails("project_full", "POST", "/projects/{id}/members", services.ShareProject{ID: garden.ID, UserID: a.User(schema.User{}).ID})
	if full.Detail != "the project already has 50 members" {
		t.Error(full.Detail)
	}
}

func TestPagesOfNotifications(t *testing.T) {
	a := todotest.New(t)
	bob := a.User(schema.User{})
	for _, name := range []string{"Garden", "Kitchen", "Cellar"} {
		a.Publish(events.ProjectShared{ProjectID: a.Project(schema.Project{Name: name}).ID, UserID: bob.ID, SharedBy: "Ann"})
	}
	client := a.As(bob)
	first := client.Get[services.Page[schema.Notification]]("/notifications", services.ListNotifications{Limit: 2})
	last := client.Get[services.Page[schema.Notification]]("/notifications", services.ListNotifications{Limit: 2, Cursor: first.Next})
	if len(first.Items) != 2 || first.Items[0].Text != `Ann shared the project "Cellar" with you` || len(last.Items) != 1 || last.Next != "" {
		t.Errorf("pages: %+v and %+v", first, last)
	}
	client.Fails("invalid", "GET", "/notifications", services.ListNotifications{Cursor: "x"})
}
