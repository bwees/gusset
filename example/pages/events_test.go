package pages_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/web"
)

type (
	UserDeleted     struct{ UserID int64 }
	SettingsChanged struct{}
	ProjectShared   struct{ ProjectID, UserID int64 }
	MailShare       struct{ ProjectID, UserID int64 }
)

type ProjectService struct {
	jobs   *gusset.Jobs
	log    *gussettest.Calls[string]
	shared []string // the shared projects of user 1
}

func (s *ProjectService) RegisterHandlers(h *gusset.Handlers) {
	h.Event(s.userDeleted)
	h.Event(s.projectShared)
	h.Job(s.mailShare)
	h.EventEverywhere(s.settingsChanged) // clears the cache of this process
}

// userDeleted refuses to delete a user who still owns a shared project.
func (s *ProjectService) userDeleted(_ context.Context, e UserDeleted) error {
	if e.UserID == 1 && len(s.shared) > 0 {
		return apperr.Conflict("give %q to a different member first", s.shared[0])
	}
	return nil
}

func (s *ProjectService) projectShared(ctx context.Context, e ProjectShared) error {
	return s.jobs.Enqueue(ctx, MailShare{ProjectID: e.ProjectID, UserID: e.UserID})
}

func (s *ProjectService) mailShare(context.Context, MailShare) error { return s.log.Record("mail") }

func (s *ProjectService) settingsChanged(context.Context, SettingsChanged) error {
	return s.log.Record("cache is empty")
}

type noConfig struct {
	Web web.Config `envPrefix:"WEB_"`
}

func TestEventsOfThePages(t *testing.T) {
	log := &gussettest.Calls[string]{}
	a := gussettest.New(t, func(c noConfig) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), {Name: "projects", Layers: gusset.Layers{
			"service": {func(jobs *gusset.Jobs) *ProjectService { return &ProjectService{jobs, log, []string{"Garden"}} }},
		}}}}
	})
	if err := a.Get[*gusset.Events]().Publish(t.Context(), UserDeleted{UserID: 1}); !errors.Is(err, apperr.ErrConflict) {
		t.Errorf("the publisher got %v", err)
	}
	a.Publish(ProjectShared{ProjectID: 1, UserID: 2})
	a.Publish(SettingsChanged{})
	if got := log.All(); !slices.Equal(got, []string{"mail", "cache is empty"}) {
		t.Errorf("got %q", got)
	}
}
