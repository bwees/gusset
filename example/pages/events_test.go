package pages_test

import (
	"context"
	"errors"
	"fmt"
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

// HistoryService records what occurs, in its order.
type HistoryService struct {
	events *gusset.Events
	log    *gussettest.Calls[string]
}

type HistoryAdded struct{ Text string }

func (s *HistoryService) RegisterHandlers(h *gusset.Handlers) { h.AnyEvent(s.record) }

func (s *HistoryService) record(ctx context.Context, event any) error {
	var text string
	switch e := event.(type) {
	case ProjectShared:
		text = fmt.Sprintf("project %d is shared with user %d", e.ProjectID, e.UserID)
	case UserDeleted:
		text = fmt.Sprintf("user %d is deleted", e.UserID)
	default:
		return nil // also for HistoryAdded, which this method publishes
	}
	if err := s.log.Record(text); err != nil {
		return err
	}
	return s.events.Publish(ctx, HistoryAdded{text})
}

type noConfig struct {
	Web web.Config `envPrefix:"WEB_"`
}

func TestEventsOfThePages(t *testing.T) {
	log, history := &gussettest.Calls[string]{}, &gussettest.Calls[string]{}
	a := gussettest.New(t, func(c noConfig) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), {Name: "projects", Layers: gusset.Layers{
			"service": {
				func(jobs *gusset.Jobs) *ProjectService { return &ProjectService{jobs, log, []string{"Garden"}} },
				func(events *gusset.Events) *HistoryService { return &HistoryService{events, history} },
			},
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
	if got := history.All(); !slices.Equal(got, []string{"user 1 is deleted", "project 1 is shared with user 2"}) {
		t.Errorf("history: %q", got)
	}
}
