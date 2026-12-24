package river

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/process"
)

type sweeper struct {
	interval time.Duration
	runs     atomic.Int32
}

func (s *sweeper) RegisterHandlers(h *gusset.Handlers) { h.Every(s.interval, s.sweep) }
func (s *sweeper) sweep(context.Context) error         { s.runs.Add(1); return nil }

func sweeperApp(at *location) func(struct{}) gusset.App {
	return func(struct{}) gusset.App {
		service := func() *sweeper { return &sweeper{interval: time.Hour} }
		if at != nil {
			return testApp(*at, nil, service)
		}
		return gusset.App{Modules: []gusset.Module{{Name: "test", Layers: gusset.Layers{"service": {service}}}}}
	}
}

func TestEveryRunsAtTheStartAndThenAfterEachInterval(t *testing.T) {
	stored := empty(t)
	for name, at := range map[string]*location{"in memory": nil, "stored": &stored} {
		t.Run(name, func(t *testing.T) {
			for _, start := range []string{"first start", "restart"} {
				t.Run(start, func(t *testing.T) {
					a := gussettest.New(t, sweeperApp(at))
					for _, step := range []struct {
						after time.Duration
						runs  int32
					}{{0, 1}, {59 * time.Minute, 1}, {time.Minute, 2}, {time.Hour, 3}} {
						if step.after > 0 {
							a.Advance(step.after)
						}
						a.Settle()
						if got := a.Get[*sweeper]().runs.Load(); got != step.runs {
							t.Errorf("%d runs after %s more, want %d", got, step.after, step.runs)
						}
					}
				})
			}
		})
	}
}

func TestAStartAddsNoRunWhileOneWaits(t *testing.T) {
	at := empty(t)
	r := start(t, at, noDelay, func() *sweeper { return &sweeper{interval: time.Hour} })
	s, _ := app.Find[*sweeper](r.App)
	eventually(t, "the first run", 5*time.Second, func() bool { return s.runs.Load() == 1 })
	if _, err := r.db.Exec("INSERT INTO river_job (kind, state, args, max_attempts, scheduled_at) SELECT kind, 'scheduled', args, 3, '2099-01-01 00:00:00' FROM river_job"); err != nil {
		t.Fatal(err)
	}
	r.engine.planning.Lock()
	r.engine.planned = map[string]string{} // as a new process
	r.engine.planning.Unlock()
	if err := r.engine.runSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := r.value("SELECT COUNT(*) FROM river_job"); got != 2 {
		t.Errorf("%d runs, want the first one and the one that waits", got)
	}
}

func TestEveryNeedsWholeSeconds(t *testing.T) {
	for interval, want := range map[time.Duration]string{
		1500 * time.Millisecond: "river.sweeper.sweep: Every needs whole seconds, got 1.5s",
		0:                       "river.sweeper.sweep: Every needs whole seconds, got 0s",
	} {
		a := gusset.App{Modules: []gusset.Module{{Name: "test", Layers: gusset.Layers{"service": {func() *sweeper { return &sweeper{interval: interval} }}}}}}
		if _, err := app.New(a.Spec(struct{}{}, &clock.Clock{}, process.Info{})); err == nil || err.Error() != want {
			t.Errorf("got %v, want %s", err, want)
		}
	}
}
