package gusset_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/uploads"
)

type (
	taskDone    struct{ Refused bool }
	projectDone struct{}
	noticeSent  struct{}
)

// tasks publishes projectDone while its handler of taskDone runs.
type tasks struct {
	diary
	events *gusset.Events
}

func (s *tasks) RegisterHandlers(h *gusset.Handlers) {
	h.Event(s.taskDone)
	h.Job(s.work, gusset.HandlerOptions{Attempts: 1})
}

func (s *tasks) taskDone(ctx context.Context, _ taskDone) error {
	s.add("taskDone")
	return s.events.Publish(ctx, projectDone{})
}
func (s *tasks) work(context.Context, work) error { return errors.New("broken") }

type history struct {
	diary
	events *gusset.Events
}

func (s *history) RegisterHandlers(h *gusset.Handlers) { h.AnyEvent(s.record) }

func (s *history) record(ctx context.Context, event any) error {
	s.add(fmt.Sprintf("%T", event))
	switch e := event.(type) {
	case projectDone:
		return s.events.Publish(ctx, noticeSent{})
	case taskDone:
		if e.Refused {
			return errRefused
		}
	}
	return nil
}

var errRefused = errors.New("refused")

type page struct{}

func TestAnyEventGetsTheEventsInTheOrderOfTheirPublishCalls(t *testing.T) {
	t.Parallel()
	a := gussettest.New(t, func(struct{}) gusset.App {
		return gusset.App{Modules: []gusset.Module{uploads.Module(uploads.Config{Dir: t.TempDir()}), {Name: "test", Layers: gusset.Layers{
			"controller": {func(*tasks) *page { return &page{} }}, // gusset thus builds tasks before the history
			"service": {
				func(e *gusset.Events) *history { return &history{events: e} },
				func(e *gusset.Events) *tasks { return &tasks{events: e} },
			},
		}}}}
	})
	a.Publish(taskDone{})
	if err := a.Get[*gusset.Jobs]().Enqueue(t.Context(), work{}); err != nil {
		t.Fatal(err)
	}
	a.GaveUp()
	want := []string{"gusset_test.taskDone", "gusset_test.projectDone", "gusset_test.noticeSent", "gusset.GaveUp"}
	if got := a.Get[*history]().seen; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if err := a.Get[*gusset.Events]().Publish(t.Context(), taskDone{Refused: true}); err != errRefused {
		t.Errorf("the publisher got %v", err)
	}
	if got := a.Get[*tasks]().seen; len(got) != 1 {
		t.Errorf("an Event handler ran after the error: %q", got)
	}
}
