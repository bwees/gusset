package pages_test

import (
	"context"
	"log/slog"
	"net/http"
	"testing"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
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

type (
	OpenProject struct {
		User      Guest
		ProjectID string `json:"projectId"`
	}
	ProjectTasks struct {
		ProjectID string   `json:"-"`
		Titles    []string `json:"titles"`
	}
)

type LiveController struct {
	boards *Boards
	rooms  *gusset.LiveRooms
}

// Boards is a service with one project, and Ann is its only member.
type Boards struct{}

func (*Boards) Check(_ context.Context, userID, projectID string) error {
	if userID != "ann" {
		return apperr.NotFound("there is no project %s", projectID)
	}
	return nil
}

func (*Boards) Tasks(_ context.Context, projectID string) (ProjectTasks, error) {
	return ProjectTasks{ProjectID: projectID, Titles: []string{"Water the plants"}}, nil
}

func (c *LiveController) RegisterInputs(in *web.Inputs) {
	in.SignIn(guest)
}

func guest(_ context.Context, r *http.Request) (Guest, error) {
	return Guest{r.Header.Get("X-User")}, nil
}

func (c *LiveController) RegisterRoutes(r *web.Router) {
	l := r.Live("/live", web.LiveRoute{Access: web.SignedIn()})
	l.Connect(func(user Guest) []web.Room { return rooms([]string{user.ID}) })
	l.Send(func(e TasksDone) ([]web.Room, LiveTasksDone) {
		return rooms(e.UserIDs), LiveTasksDone{TaskIDs: e.TaskIDs}
	})
	l.Send(importReadyV2, web.LiveOptions{Name: "ImportReadyV2"})
	l.Send(func(e ImportProgress) ([]web.Room, ImportProgress) { return rooms([]string{e.UserID}), e })

	l.On("openProject", c.openProject)
	l.Send(func(e ProjectTasks) ([]web.Room, ProjectTasks) { return []web.Room{projectRoom(e.ProjectID)}, e })
	l.OnJoinRoom(c.changed)
	l.OnLeaveRoom(c.changed)
}

func projectRoom(id string) web.Room { return web.Room("project:" + id) }

func (c *LiveController) openProject(ctx context.Context, conn *web.Connection, in OpenProject) (gusset.None, error) {
	if err := c.boards.Check(ctx, in.User.ID, in.ProjectID); err != nil {
		return gusset.None{}, err
	}
	if err := conn.SetRooms(ctx, projectRoom(in.ProjectID)); err != nil {
		return gusset.None{}, err
	}
	tasks, err := c.boards.Tasks(ctx, in.ProjectID)
	if err != nil {
		return gusset.None{}, err
	}
	return gusset.None{}, conn.Send(tasks)
}

func (c *LiveController) changed(ctx context.Context, room web.Room) error {
	slog.InfoContext(ctx, "room", "name", room, "connections", c.rooms.Connections(string(room)))
	return nil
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
			"controller": {func(rooms *gusset.LiveRooms) *LiveController { return &LiveController{&Boards{}, rooms} }},
		}}}}
	})
	ann, bob := a.Visitor().With("X-User", "ann").Live("/live"), a.Visitor().With("X-User", "bob").Live("/live")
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

	counts := a.Get[*gusset.LiveRooms]()
	ann.Emit[gusset.None]("openProject", OpenProject{ProjectID: "7"})
	bob.Fails("not_found", "openProject", OpenProject{ProjectID: "7"})
	if got := counts.Connections("project:7"); got != 1 {
		t.Errorf("connections: %d", got)
	}
	if got := ann.Events[ProjectTasks]("ProjectTasks"); len(got) != 1 {
		t.Errorf("first data: %v", got)
	}
	ann.Close()
	if got := counts.Occupied(); len(got) != 1 || got["bob"] != 1 {
		t.Errorf("rooms: %v", got)
	}
}
