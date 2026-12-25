package web_test

import (
	"context"
	"net/http"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/web"
)

type (
	event struct{}
	job   struct{}
	zone  struct{ Name string }
	input struct {
		Name string `json:"name"`
		User person
		Zone zone
	}
	arguments struct {
		Name string `arg:"name"`
		Keep bool   `flag:"keep"`
	}
)

func (job) OrderKey() string  { return "one" }
func (input) Validate() error { return nil }

// everyMethod has each method and each signature of the page reference/interfaces.md.
type everyMethod struct{ people }

func (everyMethod) RegisterRoutes(r *web.Router) {
	fn := func(ctx context.Context, in input) (string, error) { return in.Zone.Name, nil }
	r.Get("/get", func(ctx context.Context, in nothing) (string, error) { return "", nil }, web.Route{Access: web.Public(), ID: "get"})
	r.Post("/", fn, web.Route{Access: web.SignedIn(), ID: "post"})
	r.Put("/", fn, web.Route{Access: web.SignedIn(), ID: "put"})
	r.Patch("/", fn, web.Route{Access: web.SignedIn(), ID: "patch"})
	r.Delete("/", fn, web.Route{Access: web.Needs(Editor), ID: "delete"})
	registerLive(r)
	r.WebApp(fstest.MapFS{"index.html": {}})
}

func (c everyMethod) RegisterInputs(in *web.Inputs) {
	c.people.RegisterInputs(in)
	in.Resolve(func(ctx context.Context, r *http.Request) (zone, error) { return zone{}, nil }, web.Cookie("zone"))
}

func (everyMethod) RegisterMiddleware(m *web.Middleware) {
	m.Use(func(next http.Handler) http.Handler { return next })
}

func registerLive(r *web.Router) {
	l := r.Live("/live", web.LiveRoute{Access: web.SignedIn(), Transports: []web.Transport{web.Polling}})
	l.Connect(func(user person) []web.Room { return nil })
	l.On("name", func(ctx context.Context, c *web.Connection, in input) (string, error) { return "", nil })
	l.OnJoinRoom(func(ctx context.Context, room web.Room) error { return nil })
	l.OnLeaveRoom(func(ctx context.Context, room web.Room) error { return nil })
	l.Send(func(e event) ([]web.Room, string) { return nil, "" }, web.LiveOptions{Name: "Event"})
	l.Disconnect(func(e event) []web.Room { return nil })
}

func (c everyMethod) RegisterHandlers(h *gusset.Handlers) {
	options := gusset.HandlerOptions{Name: "name", Attempts: 1, Timeout: time.Minute, Workers: 1, WritesOnce: false}
	h.Job(c.onJob, options)
	h.Event(c.onEvent)
	h.AnyEvent(c.onAnyEvent)
	h.EventEverywhere(c.onEvent)
	h.Schedule("0 7 * * *", c.task)
	h.Every(time.Hour, c.sweep)
	h.ScheduleFunc(func(ctx context.Context) (string, error) { return "", nil }, c.otherTask)
	h.Run(c.task, gusset.RunOptions{EachProcess: true})
}

func (everyMethod) RegisterCommands(c *gusset.Commands) {
	c.Add("name", "help", func(ctx context.Context, in arguments) (string, error) { return "", nil })
}

func (everyMethod) onJob(ctx context.Context, j job) error          { return nil }
func (everyMethod) onEvent(ctx context.Context, e event) error      { return nil }
func (everyMethod) onAnyEvent(ctx context.Context, event any) error { return nil }
func (everyMethod) task(ctx context.Context) error                  { return nil }
func (everyMethod) otherTask(ctx context.Context) error             { return nil }
func (everyMethod) sweep(ctx context.Context) error                 { return nil }
func (everyMethod) Migrate(ctx context.Context) error               { return nil }
func (everyMethod) OnStart(ctx context.Context) error               { return nil }
func (everyMethod) OnStop(ctx context.Context) error                { return nil }
func (everyMethod) Close() error                                    { return nil }

func TestInterfacesOfThePage(t *testing.T) {
	a := gusset.App{Modules: []gusset.Module{web.Module(web.Config{}), {Name: "test", Layers: gusset.Layers{"all": {func() everyMethod { return everyMethod{} }}}}}}
	if _, err := app.New(a.Spec(nothing{}, &clock.Clock{}, process.Info{})); err != nil {
		t.Error(err)
	}
}

type twoOfEach struct{ people }

func (c twoOfEach) RegisterInputs(in *web.Inputs) {
	c.people.RegisterInputs(in)
	in.SignIn(func(context.Context, *http.Request) (User, error) { return User{}, nil })
	for range 2 {
		in.Resolve(func(context.Context, *http.Request) (zone, error) { return zone{}, nil })
	}
}

func TestTwoFunctionsForOneInput(t *testing.T) {
	const want = "SignIn is called for web_test.person and for web_test.User. Remove one\nRegisterInputs has two functions for web_test.zone. Remove one"
	if _, err := newServer(web.Config{}, &clock.Clock{}, twoOfEach{}); err == nil || err.Error() != want {
		t.Error(err)
	}
}
