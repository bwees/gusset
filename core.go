package gusset

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/command"
	"github.com/bwees/gusset/internal/events"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/metrics"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/internal/rooms"

	"github.com/prometheus/client_golang/prometheus"
)

// ownModule has the components that each application has.
var ownModule = app.Module{Name: "gusset", Layers: map[string][]any{app.PartLayer: {
	events.New,
	func(c *clock.Clock) *jobs.Queue { return jobs.NewQueue(jobs.NewMemory(c)) },
	metrics.New,
	newCommands,
	newCore,
	func(m *metrics.Metrics) *prometheus.Registry { return m.Registry },
	func(c *clock.Clock) *Clock { return &Clock{c} },
	func(i process.Info) *Process { return &Process{i.Stop} },
	func(b *events.Bus) *Events { return &Events{b} },
	func(q *jobs.Queue) *Jobs { return &Jobs{q} },
	func() *rooms.Rooms { return &rooms.Rooms{} },
	func(r *rooms.Rooms) *LiveRooms { return &LiveRooms{r} },
}}}

// core is the part for events, jobs, commands and metrics.
type core struct {
	info     process.Info
	bus      *events.Bus
	queue    *jobs.Queue
	commands *command.Set
	metrics  *metrics.Server
}

func newCore(info process.Info, bus *events.Bus, queue *jobs.Queue, commands *command.Set, m *metrics.Metrics) *core {
	queue.Handlers.Only = info.Only
	queue.Handlers.ReportGaveUp = func(ctx context.Context, g jobs.GaveUp) error { return bus.Publish(ctx, GaveUp(g)) }
	queue.Handlers.Observe = func(handler string, r jobs.Result, took time.Duration) { m.Job(handler, r, took) }
	m.WatchJobs(func() jobs.Engine { return queue.Engine })
	return &core{info, bus, queue, commands, m.NewServer(info.MetricsAddress)}
}

func (c *core) Methods() []app.Method {
	return []app.Method{
		app.Calls(func(v interface{ RegisterHandlers(h *Handlers) }) { v.RegisterHandlers(&Handlers{c.bus, c.queue}) }),
		app.Calls(func(v interface{ RegisterCommands(c *Commands) }) {
			v.RegisterCommands(&Commands{c.commands, strings.TrimPrefix(reflect.TypeOf(v).String(), "*")})
		}),
		app.Finds(func(e jobs.Engine) { c.queue.Use(e) }),
		app.Finds(func(b Broadcaster) { c.bus.Use(b) }),
	}
}

func (c *core) Check() error {
	errs := []error{c.info.Check(), c.commands.Check(), c.bus.Check()}
	if c.info.Only != "" && c.bus.NeedsAllProcesses() && c.bus.Between() == nil {
		errs = append(errs, fmt.Errorf("Only is %q, and EventEverywhere handlers need all processes. Add broadcast.Postgres()", c.info.Only))
	}
	return errors.Join(append(errs, c.queue.Check())...)
}

// BeforeMigrate keeps other processes away while the components migrate.
func (c *core) BeforeMigrate(ctx context.Context) (after func(), err error) {
	return c.queue.Engine.Lock(ctx)
}

func (c *core) Start(ctx context.Context) error {
	if err := c.metrics.Start(ctx); err != nil {
		return err
	}
	c.bus.Start()
	if err := c.queue.Engine.Start(ctx); err != nil {
		c.bus.Stop()
		return errors.Join(err, c.metrics.Stop(ctx))
	}
	return nil
}

func (c *core) Stop(ctx context.Context) error {
	err := c.queue.Engine.Stop(ctx)
	c.bus.Stop()
	return errors.Join(err, c.metrics.Stop(ctx))
}
