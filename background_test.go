package gusset_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/river"

	_ "github.com/ncruces/go-sqlite3/driver"
)

type (
	userCreated  struct{ Name string }
	quotaChanged struct{ Name string }
)

type users struct {
	db     *sql.DB
	events *gusset.Events
}

func (s *users) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "CREATE TABLE users (name TEXT)")
	return err
}

func (s *users) insert(ctx context.Context, name string) error {
	_, err := gusset.Conn(ctx, s.db).ExecContext(ctx, "INSERT INTO users (name) VALUES ($1)", name)
	return err
}

func (s *users) create(ctx context.Context, name string, after func(error) error) error {
	return gusset.Tx(ctx, s.db, func(ctx context.Context) error {
		if err := s.insert(ctx, name); err != nil {
			return err
		}
		return after(s.events.Publish(ctx, userCreated{name}))
	})
}

func openDatabase(t *testing.T) (*sql.DB, error) {
	return sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "test.db")+"?_txlock=immediate")
}

type diary struct {
	mu   sync.Mutex
	seen []string
}

func (s *diary) add(line string) { s.mu.Lock(); defer s.mu.Unlock(); s.seen = append(s.seen, line) }

type quotas struct {
	diary
	events *gusset.Events
	jobs   *gusset.Jobs
	users  *users
}

func (s *quotas) RegisterHandlers(h *gusset.Handlers) {
	h.Event(s.addQuota)
	h.Event(s.checkUser)
	h.Event(s.checkQuota)
	h.EventEverywhere(s.clearCache)
	h.Job(s.welcome)
}

func (s *quotas) addQuota(ctx context.Context, e userCreated) error {
	return errors.Join(s.users.insert(ctx, "quota of "+e.Name), s.jobs.Enqueue(ctx, work{e.Name}))
}

func (s *quotas) checkUser(ctx context.Context, e userCreated) error {
	switch e.Name {
	case "bad":
		return apperr.Invalid("bad name")
	case "circle":
		return s.events.Publish(ctx, quotaChanged{e.Name})
	}
	s.add("check " + e.Name)
	return nil
}

func (s *quotas) checkQuota(ctx context.Context, e quotaChanged) error {
	_ = s.events.Publish(ctx, userCreated{e.Name}) // the transaction fails also when a handler ignores the circle
	return nil
}
func (s *quotas) welcome(_ context.Context, w work) error { s.add("welcome " + w.Name); return nil }
func (s *quotas) clearCache(_ context.Context, e userCreated) error {
	s.add("cache " + e.Name)
	return nil
}

func TestTransactions(t *testing.T) {
	t.Run("river", func(t *testing.T) { testTransactions(t, river.Module(river.SQLite)) })
	t.Run("memory", func(t *testing.T) { testTransactions(t) })
}

func testTransactions(t *testing.T, storage ...gusset.Module) {
	t.Parallel()
	db, err := openDatabase(t)
	if err != nil {
		t.Fatal(err)
	}
	a := gussettest.New(t, func(struct{}) gusset.App {
		return gusset.App{Modules: append(storage, gusset.Module{Name: "test", Layers: gusset.Layers{"service": {
			func() *sql.DB { return db },
			func(db *sql.DB, events *gusset.Events) *users { return &users{db, events} },
			func(events *gusset.Events, jobs *gusset.Jobs, users *users) *quotas {
				return &quotas{events: events, jobs: jobs, users: users}
			},
		}}})}
	})
	s, q := a.Get[*users](), a.Get[*quotas]()
	same := func(err error) error { return err }
	ignore := func(error) error { return nil }

	if err := s.create(t.Context(), "bad", same); err == nil || err.Error() != "bad name" {
		t.Errorf("the publisher got %v", err)
	}
	if err := s.create(t.Context(), "bad", ignore); err == nil {
		t.Error("the transaction committed although the publisher ignored the error")
	}
	if err := s.create(t.Context(), "circle", same); err == nil || !strings.HasPrefix(err.Error(), "circle of events: gusset_test.userCreated -> gusset_test.quotaChanged -> gusset_test.userCreated") {
		t.Errorf("circle: %v", err)
	}
	if err := s.create(t.Context(), "ann", func(err error) error {
		if !slices.Equal(q.seen, []string{"check ann"}) {
			t.Errorf("handlers before the commit: %v", q.seen)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	a.Settle()
	slices.Sort(q.seen)
	if !slices.Equal(q.seen, []string{"cache ann", "check ann", "welcome ann"}) {
		t.Errorf("handlers after the rollbacks and one commit: %v", q.seen)
	}
	if n := len(a.Events[userCreated]()); n != 1 {
		t.Errorf("%d events in the list of the test, want 1", n)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n); err != nil || n != 2 {
		t.Errorf("%d rows, want the user and the quota: %v", n, err)
	}
	inner := func(result error) error {
		return gusset.Tx(t.Context(), db, func(ctx context.Context) error {
			_ = gusset.Tx(ctx, db, func(context.Context) error { return result })
			return nil
		})
	}
	if errBroken := errors.New("broken"); inner(nil) != nil || inner(errBroken) != errBroken {
		t.Error("the outer transaction does not have the result of the inner one")
	}
}

type step struct{ N int }

func (step) OrderKey() string { return "one" }

type work struct{ Name string }

type memory struct {
	diary
	hold chan struct{}
}

func (s *memory) RegisterHandlers(h *gusset.Handlers) {
	h.Job(s.step, gusset.HandlerOptions{Attempts: 1})
	h.Event(s.gaveUp)
	h.Job(s.work)
	h.Run(s.task)
}

func (s *memory) step(_ context.Context, e step) error {
	s.add(fmt.Sprint("step ", e.N))
	if e.N == 0 {
		return errors.New("broken")
	}
	return nil
}
func (s *memory) gaveUp(_ context.Context, g gusset.GaveUp) error { s.add("gave up"); return nil }
func (s *memory) task(ctx context.Context) error                  { <-ctx.Done(); return nil }
func (s *memory) work(_ context.Context, w work) error {
	s.add(w.Name)
	<-s.hold
	return nil
}

func TestWithoutADatabase(t *testing.T) {
	t.Parallel()
	a := gussettest.New(t, func(struct{}) gusset.App {
		return gusset.App{Modules: []gusset.Module{{Name: "test", Layers: gusset.Layers{"service": {func() *memory { return &memory{hold: make(chan struct{})} }}}}}}
	})
	s, jobs := a.Get[*memory](), a.Get[*gusset.Jobs]()
	for n := range 3 {
		if err := jobs.Enqueue(t.Context(), step{n}); err != nil {
			t.Fatal(err)
		}
	}
	if gaveUp := a.GaveUp(); len(gaveUp) != 1 {
		t.Errorf("gave up: %v", gaveUp)
	}
	unique := gusset.EnqueueOptions{Unique: true}
	if err := jobs.Enqueue(t.Context(), step{4}, unique); err == nil || !strings.Contains(err.Error(), "has an OrderKey, so it cannot be Unique") {
		t.Error(err)
	}
	_ = jobs.Enqueue(t.Context(), work{"scan"}, unique)
	for range 200 {
		s.mu.Lock()
		started := slices.Contains(s.seen, "scan")
		s.mu.Unlock()
		if started {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = jobs.Enqueue(t.Context(), work{"scan"}, unique)
	_ = jobs.Enqueue(t.Context(), work{"scan"}, unique)
	close(s.hold)
	a.GaveUp()
	seen := slices.DeleteFunc(s.seen, func(line string) bool { return line == "gave up" })
	if want := []string{"step 0", "step 1", "step 2", "scan", "scan"}; !slices.Equal(seen, want) || len(seen) == len(s.seen) {
		t.Errorf("%v, want %v and one event GaveUp", s.seen, want)
	}
}

type wrong struct{}

func (s *wrong) RegisterHandlers(h *gusset.Handlers) {
	h.Schedule("0 3 * * *", func(context.Context) error { return nil })
	h.Schedule("0 3 * *", s.nightly)
	h.Schedule("0 3 * * *", s.nightly)
	h.Job(s.work, gusset.HandlerOptions{Timeout: -1})
	h.Job(s.work)
	h.AnyEvent(s.first)
	h.AnyEvent(s.second)
}
func (s *wrong) nightly(context.Context) error     { return nil }
func (s *wrong) work(context.Context, work) error  { return nil }
func (s *wrong) first(context.Context, any) error  { return nil }
func (s *wrong) second(context.Context, any) error { return nil }

type once struct{ wrong }

func (s *once) RegisterHandlers(h *gusset.Handlers) {
	h.Job(s.work, gusset.HandlerOptions{WritesOnce: true})
}

func TestStartupErrorsOfHandlers(t *testing.T) {
	_, err := build(gusset.App{Modules: []gusset.Module{{Name: "test", Layers: gusset.Layers{"service": {func() *wrong { return &wrong{} }}}}}})
	for _, want := range []string{
		"RegisterHandlers.func1 has no stable name. Use a method, or set HandlerOptions.Name",
		`handler name "gusset_test.wrong.nightly" is used two times`,
		`gusset_test.wrong.nightly: schedule "0 3 * *": expected exactly 5 fields`,
		"gusset_test.work: Attempts, Timeout and Workers must not be negative",
		"job gusset_test.work has two handlers",
		"AnyEvent is called for gusset_test.wrong.first and for gusset_test.wrong.second. Keep one",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in: %v", want, err)
		}
	}
	_, err = build(gusset.App{Modules: []gusset.Module{{Name: "test", Layers: gusset.Layers{"service": {func() *once { return &once{} }}}}}})
	if err == nil || !strings.Contains(err.Error(), "has WritesOnce, but the jobs are in memory. Add river.Module") {
		t.Error(err)
	}
	_, err = build(gusset.App{Only: gusset.WorkWeb})
	if err == nil || !strings.Contains(err.Error(), "but the jobs are in memory, and no other process gets them") {
		t.Error(err)
	}
	_, err = build(gusset.App{Modules: []gusset.Module{river.Module(river.SQLite)}})
	if err == nil || !strings.Contains(err.Error(), "river.engine needs *sql.DB, and no module builds it") {
		t.Error(err)
	}
	_, err = build(gusset.App{Only: gusset.WorkWeb, Modules: []gusset.Module{river.Module(river.SQLite), {Name: "test", Layers: gusset.Layers{"database": {func() (*sql.DB, error) { return openDatabase(t) }}}}}})
	if err == nil || !strings.Contains(err.Error(), "SQLite has one process that does all work") {
		t.Error(err)
	}
}

// build is the first step of Main.
func build(a gusset.App) (*app.App, error) {
	return app.New(a.Spec(struct{}{}, &clock.Clock{}, process.Info{}))
}
