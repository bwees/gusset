package pages_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/web"
)

type (
	Guest struct{ ID string }

	TasksDone struct{ UserIDs, TaskIDs []string }
	// LiveTasksDone does not have the IDs of the other users.
	LiveTasksDone struct {
		TaskIDs []string `json:"taskIds"`
	}

	ImportReady   struct{ UserID, File string }
	ImportReadyV2 struct {
		Files []string `json:"files"`
	}
	ImportProgress struct {
		UserID  string `json:"userId"`
		Percent int    `json:"percent"`
	}
)

type LiveController struct{}

func (c *LiveController) RegisterInputs(in *web.Inputs) {
	in.SignIn(guest)
}

func guest(_ context.Context, r *http.Request) (Guest, error) {
	return Guest{r.Header.Get("X-User")}, nil
}

func (c *LiveController) RegisterLive(l *web.Live) {
	l.Connect(func(user Guest) []web.Room { return rooms([]string{user.ID}) })
	l.Send(func(e TasksDone) ([]web.Room, LiveTasksDone) {
		return rooms(e.UserIDs), LiveTasksDone{TaskIDs: e.TaskIDs}
	})
	l.Send(importReadyV2, web.LiveOptions{Name: "ImportReadyV2"})
	l.Send(func(e ImportProgress) ([]web.Room, ImportProgress) { return rooms([]string{e.UserID}), e })
}

func importReadyV2(e ImportReady) ([]web.Room, ImportReadyV2) {
	return rooms([]string{e.UserID}), ImportReadyV2{Files: []string{e.File}}
}

// rooms makes one room for each ID.
func rooms(ids []string) []web.Room {
	out := make([]web.Room, len(ids))
	for i, id := range ids {
		out[i] = web.Room(id)
	}
	return out
}

func TestLiveEventsOfThePages(t *testing.T) {
	a := gussettest.New(t, func(c noConfig) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), {Name: "live", Layers: gusset.Layers{
			"controller": {func() *LiveController { return &LiveController{} }},
		}}}}
	})
	ann, bob := a.Visitor().With("X-User", "ann").Live(), a.Visitor().With("X-User", "bob").Live()
	a.Publish(TasksDone{UserIDs: []string{"ann"}, TaskIDs: []string{"7"}})
	a.Publish(ImportReady{UserID: "ann", File: "tasks.csv"})
	a.Publish(ImportProgress{UserID: "ann", Percent: 50})

	if got := ann.Events[LiveTasksDone]("TasksDone"); len(got) != 1 || got[0].TaskIDs[0] != "7" {
		t.Errorf("tasks: %v", got)
	}
	if got := ann.Events[ImportReadyV2]("ImportReadyV2"); len(got) != 1 || got[0].Files[0] != "tasks.csv" {
		t.Errorf("import: %v", got)
	}
	if len(ann.Events[ImportProgress]("ImportProgress")) != 1 || len(bob.Events[LiveTasksDone]("TasksDone")) != 0 {
		t.Error("the progress did not arrive, or Bob got an event of Ann")
	}
}
