package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/bwees/gusset/internal/app"
)

// journal has one line for each call. It returns an error for the line in fails.
type journal struct {
	lines []string
	fails string
	// cancel runs at the line cancelAt.
	cancel   func()
	cancelAt string
}

func (j *journal) add(line string) error {
	j.lines = append(j.lines, line)
	if line == j.cancelAt {
		j.cancel()
	}
	if line == j.fails {
		return errors.New("broken")
	}
	return nil
}

type (
	zPool   struct{ *journal }
	yTables struct{ *journal }
	bUsers  struct{ *journal }
	aCache  struct{ *journal }
)

func (p *zPool) Close() error                    { return p.add("close pool") }
func (y *yTables) Migrate(context.Context) error { return y.add("migrate tables") }
func (y *yTables) OnStart(context.Context) error { return y.add("start tables") }
func (u *bUsers) Migrate(context.Context) error  { return u.add("migrate users") }
func (u *bUsers) OnStart(context.Context) error  { return u.add("start users") }
func (u *bUsers) OnStop(ctx context.Context) error {
	return errors.Join(u.add("stop users"), ctx.Err())
}
func (u *bUsers) Close() error { return u.add("close users") }
func (c *aCache) Close() error { return c.add("close cache") }

func journaled(t *testing.T, fails string) (*app.App, *journal) {
	j := &journal{fails: fails}
	return build(t, modules(
		one(app.PartLayer, func() *server { return &server{journal: j} }),
		one("all",
			func(*bUsers) *aCache { return &aCache{j} },
			func(*yTables) *bUsers { return &bUsers{j} },
			func(*zPool) *yTables { return &yTables{j} },
			func() *zPool { return &zPool{j} },
		))), j
}

func TestTheOrderOfTheStartAndTheStop(t *testing.T) {
	a, j := journaled(t, "")
	wantError(t, a.Start(t.Context()), "")
	j.want(t, "migrate tables", "migrate users", "start tables", "start users", "start server")
	wantError(t, a.Stop(t.Context()), "")
	j.want(t, "stop server", "stop users", "close cache", "close pool")
	wantError(t, a.Stop(t.Context()), "")
	j.want(t)
}

func TestMigrateStartsNothing(t *testing.T) {
	a, j := journaled(t, "")
	wantError(t, errors.Join(a.Migrate(t.Context()), a.Stop(t.Context())), "")
	j.want(t, "migrate tables", "migrate users", "close cache", "close pool")
}

func TestAnErrorAtTheStartStopsWhatStarted(t *testing.T) {
	for fails, test := range map[string]struct {
		err   string
		lines []string
	}{
		"migrate tables": {"app_test.yTables.Migrate: broken", []string{"migrate tables", "close cache", "close pool"}},
		"start tables":   {"app_test.yTables.OnStart: broken", []string{"migrate tables", "migrate users", "start tables", "close cache", "close pool"}},
		"start users":    {"app_test.bUsers.OnStart: broken", []string{"migrate tables", "migrate users", "start tables", "start users", "close cache", "close pool"}},
		"start server":   {"broken", []string{"migrate tables", "migrate users", "start tables", "start users", "start server", "stop users", "close cache", "close pool"}},
	} {
		t.Run(fails, func(t *testing.T) {
			a, j := journaled(t, fails)
			wantError(t, a.Start(t.Context()), test.err)
			j.want(t, test.lines...)
		})
	}
}

func TestAnErrorAtTheStopDoesNotPreventTheRest(t *testing.T) {
	for fails, want := range map[string]string{
		"stop server": "broken",
		"stop users":  "app_test.bUsers.OnStop: broken",
		"close cache": "app_test.aCache.Close: broken",
	} {
		t.Run(fails, func(t *testing.T) {
			a, j := journaled(t, fails)
			wantError(t, a.Start(t.Context()), "")
			j.lines = nil
			wantError(t, a.Stop(t.Context()), want)
			j.want(t, "stop server", "stop users", "close cache", "close pool")
		})
	}
}

func TestAStopDuringTheStart(t *testing.T) {
	for at, want := range map[string][]string{
		"migrate tables": {"migrate tables", "close cache", "close pool"},
		"start users":    {"migrate tables", "migrate users", "start tables", "start users", "stop users", "close cache", "close pool"},
	} {
		t.Run(at, func(t *testing.T) {
			a, j := journaled(t, "close cache")
			ctx, cancel := context.WithCancel(t.Context())
			j.cancel, j.cancelAt = cancel, at
			wantError(t, a.Start(ctx), "app_test.aCache.Close: broken")
			j.want(t, want...)
		})
	}
}

func TestAFailedBuildClosesTheComponents(t *testing.T) {
	j := &journal{}
	_, err := app.New(modules(one("all", func() *zPool { return &zPool{j} }, func(*zPool) (*a, error) { return nil, errors.New("no a") })))
	wantError(t, err, "the constructor of app_test.a failed: no a")
	j.want(t, "close pool")
}

func (j *journal) want(t *testing.T, lines ...string) {
	t.Helper()
	if !slices.Equal(j.lines, lines) {
		t.Errorf("got  %q\nwant %q", j.lines, lines)
	}
	j.lines = nil
}

type guard struct{ *server }

func (g *guard) BeforeMigrate(context.Context) (func(), error) {
	return func() { _ = g.add("unlock") }, g.add("lock")
}

func TestAPartGuardsTheMigration(t *testing.T) {
	for fails, want := range map[string][]string{
		"":               {"lock", "migrate tables", "unlock"},
		"lock":           {"lock"},
		"migrate tables": {"lock", "migrate tables", "unlock"},
	} {
		t.Run(fails, func(t *testing.T) {
			j := &journal{fails: fails}
			a := build(t, modules(one(app.PartLayer, func() *guard { return &guard{&server{journal: j}} }), one("all", func() *yTables { return &yTables{j} })))
			if err := a.Migrate(t.Context()); (err != nil) != (fails != "") {
				t.Error(err)
			}
			j.want(t, want...)
		})
	}
}
