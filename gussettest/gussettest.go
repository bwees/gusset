// Package gussettest runs the complete application in a test: real services, real background work, and the database that the
// configuration names. Only an outside system gets a fake.
package gussettest

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/command"
	"github.com/bwees/gusset/internal/config"
	"github.com/bwees/gusset/internal/events"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/internal/testlog"
)

const (
	settleTime = 10 * time.Second
	settlePoll = time.Millisecond
	anyPort    = "127.0.0.1:0"
)

// start is a Monday. It is far from today, so that a test finds code with time.Now.
var start = time.Date(2035, time.January, 1, 12, 0, 0, 0, time.UTC)

// Options changes the application of one test. C is the configuration of the application.
type Options[C any] struct {
	// Fakes replace outside systems. Each one must implement an interface that a constructor asks for. The application must also
	// be complete without them. In a small application for one service, a fake is a normal constructor.
	Fakes []any
	// Config changes the default configuration. Give the application an empty database here.
	Config func(c *C)
}

// App is a running application.
type App struct {
	t     testing.TB
	app   *app.App
	bus   *events.Bus
	queue *jobs.Queue
	flush *flusher
	// patience is the longest time for the work of one Settle.
	patience      time.Duration
	stopRequested atomic.Bool

	mu     sync.Mutex
	now    time.Time
	events []any
	jobs   []any
	known  []string // IDs of work that gave up and that the test expects
}

// New starts the application that build describes, and stops it after the test.
func New[C any](t testing.TB, build func(C) gusset.App, options ...Options[C]) *App {
	t.Helper()
	var o Options[C]
	if len(options) > 0 {
		o = options[0]
	}
	var c C
	err := config.ForTest(&c, func() {
		if o.Config != nil {
			o.Config(&c)
		}
	})
	if err != nil {
		t.Fatalf("the configuration of the test is not correct: %v", err)
	}
	a := &App{t: t, now: start, flush: &flusher{seen: map[string]bool{}}, patience: settleTime}
	s := build(c).Spec(c, clock.Stopped(a.Now), process.Info{WebAddress: anyPort, Stop: func() { a.stopRequested.Store(true) }})
	s.Fakes = o.Fakes
	s.Modules = append(s.Modules, app.Module{Name: "gussettest", Layers: map[string][]any{app.PartLayer: {func() *flusher { return a.flush }}}})
	if a.app, err = app.New(s); err != nil {
		t.Fatal(err)
	}
	a.bus, _ = app.Find[*events.Bus](a.app)
	a.queue, _ = app.Find[*jobs.Queue](a.app)
	a.bus.Tap.Add(func(e any) { a.record(&a.events, e) })
	a.queue.Tap.Add(func(j any) { a.record(&a.jobs, j) })
	if err := a.app.Start(testlog.With(context.Background(), testlog.Output(t))); err != nil {
		t.Fatal(err)
	}
	a.startDue() // the work of h.Every, so that the first Settle waits for it
	t.Cleanup(func() {
		t.Helper()
		if !t.Failed() {
			a.Settle()
		}
		if err := a.app.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return a
}

func (a *App) record(into *[]any, v any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	*into = append(*into, v)
}

// Get returns a component, for example a repository, to look at a row.
func (a *App) Get[T any]() T {
	a.t.Helper()
	v, found := app.Find[T](a.app)
	if !found {
		a.t.Fatalf("the application has no component %s", reflect.TypeFor[T]())
	}
	return v
}

// Visitor is a client that is not signed in. Each call is a new device.
func (a *App) Visitor() *Client {
	a.t.Helper()
	return newClient(a.t, a.server())
}

// URL is the address of the running server, such as http://127.0.0.1:41234. It is for a protocol that Client does not have,
// such as a WebSocket.
func (a *App) URL() string {
	a.t.Helper()
	return a.server().URL()
}

type server interface {
	http.Handler
	URL() string
	LiveEvents() []string
}

func (a *App) server() server {
	a.t.Helper()
	s, found := app.Find[server](a.app)
	if !found {
		a.t.Fatal("the application has no web server. Add web.Module")
	}
	return s
}

// Command runs a command of the binary, and returns its output.
func (a *App) Command(name string, args ...string) (string, error) {
	var out bytes.Buffer
	err := a.Get[*command.Set]().Run(jobs.InCommand(a.t.Context()), name, args, &out)
	return strings.TrimSuffix(out.String(), "\n"), err
}

// StopRequested says if the application called Stop of gusset.Process. In a test, the application continues to run.
func (a *App) StopRequested() bool { return a.stopRequested.Load() }

// Now is the time of the application. It changes only with Advance.
func (a *App) Now() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.now
}

// Advance waits for the current work, moves the clock, and waits for the work that is due then. A schedule runs at most
// one time, as after a computer was off.
func (a *App) Advance(d time.Duration) {
	a.t.Helper()
	a.startDue()
	a.Settle()
	a.mu.Lock()
	a.now = a.now.Add(d)
	a.mu.Unlock()
	a.startDue()
	a.Settle()
}

func (a *App) startDue() {
	a.t.Helper()
	if err := a.queue.Engine.StartDue(a.t.Context()); err != nil {
		a.t.Fatal(err)
	}
}

// Settle waits until all jobs, EventEverywhere handlers and live events are done. Work that gave up fails the test.
func (a *App) Settle() {
	a.t.Helper()
	a.settle()
	var unknown []string
	for _, g := range a.listGaveUp() {
		if !slices.Contains(a.known, g.ID) {
			unknown = append(unknown, fmt.Sprintf("  %s gave up after %d attempts: %s\n    payload: %s", g.Handler, g.Attempts, firstLine(g.Error), g.Payload))
		}
	}
	if len(unknown) > 0 {
		a.t.Fatalf("work gave up. If the test expects this, call GaveUp:\n%s", strings.Join(unknown, "\n"))
	}
}

func firstLine(text string) string { line, _, _ := strings.Cut(text, "\n"); return line }

// GaveUp waits as Settle does, and returns the work that gave up. This work does not fail the test.
func (a *App) GaveUp() []gusset.GaveUp {
	a.t.Helper()
	a.settle()
	var list []gusset.GaveUp
	for _, g := range a.listGaveUp() {
		a.known = append(a.known, g.ID)
		list = append(list, gusset.GaveUp(g))
	}
	return list
}

func (a *App) listGaveUp() []jobs.GaveUp {
	a.t.Helper()
	list, err := a.queue.Engine.GaveUp(context.Background())
	if err != nil {
		a.t.Fatal(err)
	}
	return list
}

func (a *App) settle() {
	a.t.Helper()
	var names []string
	end := time.Now().Add(a.patience)
	for quiet := false; time.Now().Before(end); {
		var err error
		if names, err = a.queue.Engine.Unfinished(context.Background()); err != nil {
			a.t.Fatal(err)
		}
		switch {
		case len(names) > 0:
			quiet = false
			time.Sleep(settlePoll)
		case quiet:
			return
		default:
			quiet = true
			if err := a.flush.wait(a.bus, end); err != nil {
				a.t.Fatal(err)
			}
		}
	}
	a.t.Fatalf("work is not done after %s: %s", a.patience, strings.Join(names, ", "))
}

// flusher sends an event that arrives after all other ones. When it is back, each EventEverywhere handler ran and
// each live event is with its connections, also when they travel through Postgres.
type flusher struct {
	mu   sync.Mutex
	seen map[string]bool
}

type flushed struct{ ID string }

func (f *flusher) RegisterHandlers(h *gusset.Handlers) { h.EventEverywhere(f.arrive) }

func (f *flusher) arrive(_ context.Context, e flushed) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen[e.ID] = true
	return nil
}

func (f *flusher) arrived(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen[id]
}

func (f *flusher) wait(bus *events.Bus, end time.Time) error {
	id := rand.Text()
	if err := bus.PublishEverywhere(context.Background(), flushed{id}); err != nil {
		return err
	}
	for ; time.Now().Before(end); time.Sleep(settlePoll) {
		if f.arrived(id) {
			return nil
		}
	}
	return errors.New("events do not arrive")
}

// Publish sends an event as a service does, and waits for the work that its handlers add.
func (a *App) Publish[E any](e E) {
	a.t.Helper()
	a.settleAfter(a.Get[*gusset.Events]().Publish(a.t.Context(), e))
}

// Enqueue sends a job as a service does, and waits for its handler.
func (a *App) Enqueue[J any](job J) {
	a.t.Helper()
	a.settleAfter(a.Get[*gusset.Jobs]().Enqueue(a.t.Context(), job))
}

func (a *App) settleAfter(err error) {
	a.t.Helper()
	if err != nil {
		a.t.Fatal(err)
	}
	a.Settle()
}

// Events are the events of type E that were published, in order.
func (a *App) Events[E any]() []E { return only[E](a, &a.events) }

// Jobs are the jobs of type J that were sent, in order.
func (a *App) Jobs[J any]() []J { return only[J](a, &a.jobs) }

func only[T any](a *App, from *[]any) []T {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []T{}
	for _, v := range *from {
		if t, ok := v.(T); ok {
			out = append(out, t)
		}
	}
	return out
}

var unique atomic.Int64

// Unique is prefix with a number that no other call in this process gets.
func Unique(prefix string) string { return fmt.Sprintf("%s-%d", prefix, unique.Add(1)) }
