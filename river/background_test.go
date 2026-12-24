package river

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/process"

	_ "github.com/ncruces/go-sqlite3/driver"
	queue "github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

const envPostgres = "GUSSET_TEST_POSTGRES"

type running struct {
	*app.App
	t      *testing.T
	events *gusset.Events
	jobs   *gusset.Jobs
	db     *sql.DB
	engine *engine
}

func onPostgres() bool { return os.Getenv(envPostgres) != "" }

func onlyPostgres(t *testing.T) {
	if !onPostgres() {
		t.Skip("needs " + envPostgres)
	}
}

// empty is an empty database, which more than one application can open.
func empty(t *testing.T) location {
	dsn := os.Getenv(envPostgres)
	if dsn == "" {
		return location(filepath.Join(t.TempDir(), "test.db"))
	}
	schema := "test_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	exec := func(statement string) {
		admin, err := sql.Open("pgx", dsn)
		if err == nil {
			defer admin.Close()
			_, err = admin.Exec(statement)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE SCHEMA " + schema)
	t.Cleanup(func() { exec("DROP SCHEMA " + schema + " CASCADE") })
	return location(dsn + "&search_path=" + schema)
}

type (
	location string // of the database
	delay    func(attempt int) time.Duration
)

func noDelay(int) time.Duration { return 0 }

func open(at location) (*sql.DB, error) {
	if onPostgres() {
		return sql.Open("pgx", string(at))
	}
	return sql.Open("sqlite3", "file:"+string(at)+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
}

// tables has the table of the tests.
type tables struct{ db *sql.DB }

func (t *tables) Migrate(ctx context.Context) error {
	_, err := t.db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS written (text TEXT)")
	return err
}

func (t *tables) insert(ctx context.Context, text string) error {
	_, err := gusset.Conn(ctx, t.db).ExecContext(ctx, "INSERT INTO written (text) VALUES ($1)", text)
	return err
}

func testApp(at location, retry delay, service any) gusset.App {
	kind := SQLite
	if onPostgres() {
		kind = Postgres
	}
	return gusset.App{Modules: []gusset.Module{module(kind, retry), {Name: "test", Layers: gusset.Layers{
		"service":  {service},
		"database": {func() (*sql.DB, error) { return open(at) }, func(db *sql.DB) *tables { return &tables{db} }},
	}}}}
}

func start(t *testing.T, at location, retry delay, service any) *running {
	t.Helper()
	r := build(t, testApp(at, retry, service))
	if err := r.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.stop)
	return r
}

func build(t *testing.T, a gusset.App) *running {
	t.Helper()
	instance, err := app.New(a.Spec(struct{}{}, &clock.Clock{}, process.Info{}))
	if err != nil {
		t.Fatal(err)
	}
	r := &running{App: instance, t: t}
	r.events, _ = app.Find[*gusset.Events](instance)
	r.jobs, _ = app.Find[*gusset.Jobs](instance)
	r.db, _ = app.Find[*sql.DB](instance)
	r.engine, _ = app.Find[*engine](instance)
	return r
}

func (r *running) stop() {
	if err := r.Stop(context.Background()); err != nil {
		r.t.Error(err)
	}
}

func (r *running) value(query string) int {
	r.t.Helper()
	var n int
	if err := r.db.QueryRow(query).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

func eventually(t *testing.T, what string, within time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("not in %s: %s", within, what)
}

// notebook keeps what the handlers did.
type notebook struct {
	mu    sync.Mutex
	lines []string
}

func (n *notebook) add(format string, args ...any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lines = append(n.lines, fmt.Sprintf(format, args...))
}

func (n *notebook) all() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.lines)
}

func (n *notebook) count(line string) (count int) {
	for _, l := range n.all() {
		if l == line {
			count++
		}
	}
	return count
}

type renamed struct {
	Album string `json:"album"`
	N     int    `json:"n"`
}

func (e renamed) OrderKey() string { return e.Album }

type label struct {
	Asset string `json:"asset"`
}

type service struct {
	notebook
	db      *sql.DB
	tables  *tables
	release chan struct{}
	fail    func(e renamed) error
	label   func(ctx context.Context, j label) error
	options gusset.HandlerOptions
}

func newService(change func(*service)) func(*sql.DB, *tables) *service {
	return func(db *sql.DB, tables *tables) *service {
		s := &service{db: db, tables: tables, release: make(chan struct{})}
		change(s)
		return s
	}
}

func (s *service) RegisterHandlers(h *gusset.Handlers) {
	if s.fail != nil {
		h.Job(s.onRenamed, s.options)
		h.Event(s.onGaveUp)
	}
	if s.label != nil {
		h.Job(s.onLabel, s.options)
	}
}

func (s *service) onRenamed(_ context.Context, e renamed) error {
	s.add("%s%d", e.Album, e.N)
	return s.fail(e)
}

func (s *service) onGaveUp(_ context.Context, g gusset.GaveUp) error {
	var e renamed
	err := json.Unmarshal(g.Payload, &e)
	s.add("gave up %s%d %s", e.Album, e.N, g.Error)
	return err
}

func (s *service) onLabel(ctx context.Context, j label) error { return s.label(ctx, j) }

var errBroken = errors.New("broken")

func TestJobsOfOneKeyWaitForAFailedJobAndOthersDoNot(t *testing.T) {
	t.Parallel()
	var s *service
	a := start(t, empty(t), noDelay, newService(func(n *service) {
		s = n
		s.options.Attempts = 3
		s.fail = func(e renamed) error {
			if e.Album == "a" && e.N == 1 {
				<-s.release
				return errBroken
			}
			return nil
		}
	}))
	for _, e := range []renamed{{"a", 1}, {"a", 2}, {"b", 1}, {"a", 3}} {
		if err := a.jobs.Enqueue(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "b1 runs", 5*time.Second, func() bool { return s.count("b1") == 1 })
	if s.count("a2") != 0 {
		t.Fatal("a2 did not wait for a1")
	}
	close(s.release)
	eventually(t, "a3 runs", 5*time.Second, func() bool { return s.count("a3") == 1 })
	var a1 []string
	for _, line := range s.all() {
		if strings.HasPrefix(line, "a") {
			a1 = append(a1, line)
		}
	}
	if want := []string{"a1", "a1", "a1", "a2", "a3"}; !slices.Equal(a1, want) {
		t.Errorf("order %v, want %v", a1, want)
	}
	if n := a.value("SELECT SUM(attempt) FROM river_job WHERE kind = 'river.renamed'"); n != 6 {
		t.Errorf("%d attempts for 4 jobs, want 6: a waiting job must cost nothing", n)
	}
}

func TestWorkThatGaveUpStaysAndRunsAgainOnRequest(t *testing.T) {
	t.Parallel()
	var s *service
	broken := true
	a := start(t, empty(t), noDelay, newService(func(n *service) {
		s = n
		s.fail = func(e renamed) error {
			if broken {
				return gusset.GiveUp(errBroken)
			}
			return nil
		}
	}))
	publish := func(e renamed) {
		if err := a.jobs.Enqueue(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	publish(renamed{"a", 1})
	publish(renamed{"b", 1})
	eventually(t, "two events GaveUp", 5*time.Second, func() bool {
		return s.count("gave up a1 broken") == 1 && s.count("gave up b1 broken") == 1
	})
	if s.count("a1") != 1 {
		t.Errorf("GiveUp did not stop the attempts: %v", s.all())
	}
	var list []gusset.GaveUp
	eventually(t, "two in the list", 5*time.Second, func() bool { list, _ = a.jobs.GaveUp(t.Context()); return len(list) == 2 })
	if list[0].Error != "broken" || list[0].Handler != "river.renamed" {
		t.Errorf("list: %+v", list)
	}
	broken = false
	if err := errors.Join(a.jobs.Retry(t.Context(), list[0].ID), a.jobs.Forget(t.Context(), list[1].ID)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the job runs again", 5*time.Second, func() bool { return s.count("a1")+s.count("b1") == 3 })
	if list, _ = a.jobs.GaveUp(t.Context()); len(list) != 0 {
		t.Errorf("still in the list: %+v", list)
	}
	if err := a.jobs.Retry(t.Context(), "123456"); !errors.Is(err, apperr.ErrNotFound) {
		t.Errorf("unknown ID: %v", err)
	}
}

func TestAUniqueJobWaitsWhileAnEqualOneRuns(t *testing.T) {
	t.Parallel()
	var s *service
	a := start(t, empty(t), noDelay, newService(func(n *service) {
		s = n
		s.label = func(_ context.Context, j label) error {
			s.add("start")
			<-s.release
			s.add("end")
			return nil
		}
	}))
	enqueue := func() {
		if err := a.jobs.Enqueue(t.Context(), label{"1"}, gusset.EnqueueOptions{Unique: true}); err != nil {
			t.Fatal(err)
		}
	}
	enqueue()
	eventually(t, "the first runs", 5*time.Second, func() bool { return s.count("start") == 1 })
	enqueue()
	enqueue()
	close(s.release)
	eventually(t, "the second ran", 5*time.Second, func() bool { return s.count("end") == 2 })
	time.Sleep(100 * time.Millisecond)
	if got := s.all(); !slices.Equal(got, []string{"start", "end", "start", "end"}) {
		t.Errorf("%v", got)
	}
}

func TestAJobStopsAtItsTimeoutAndSaysHow(t *testing.T) {
	t.Parallel()
	a := start(t, empty(t), noDelay, newService(func(s *service) {
		s.options = gusset.HandlerOptions{Attempts: 1, Timeout: 50 * time.Millisecond}
		s.label = func(ctx context.Context, _ label) error { <-ctx.Done(); return ctx.Err() }
	}))
	if err := a.jobs.Enqueue(t.Context(), label{"1"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it gave up", 5*time.Second, func() bool {
		list, _ := a.jobs.GaveUp(t.Context())
		return len(list) == 1 && strings.HasPrefix(list[0].Error, "the handler did not finish in 50ms, see HandlerOptions.Timeout")
	})
}

func TestWritesOnceRollsBackAFailedAttemptAndRefusesAnOldOne(t *testing.T) {
	t.Parallel()
	var s *service
	attempt := 0
	a := start(t, empty(t), noDelay, newService(func(n *service) {
		s = n
		s.options.WritesOnce = true
		s.label = func(ctx context.Context, j label) error {
			attempt++
			if err := s.tables.insert(ctx, j.Asset); err != nil || attempt == 1 {
				return cmpError(err, errBroken)
			}
			return nil
		}
	}))
	if err := a.jobs.Enqueue(t.Context(), label{"1"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it completed", 5*time.Second, func() bool {
		return a.value("SELECT COUNT(*) FROM river_job WHERE state = 'completed'") == 1
	})
	if n := a.value("SELECT COUNT(*) FROM written"); n != 1 || attempt != 2 {
		t.Errorf("%d rows after %d attempts, want 1 after 2", n, attempt)
	}

	// A new attempt runs, and the process of the old one continues after a pause.
	now := time.Now().UTC().Truncate(time.Millisecond)
	stamp := now.Format("2006-01-02 15:04:05.000")
	if _, err := a.db.Exec("UPDATE river_job SET state = 'running', finalized_at = NULL, attempt = 4, attempted_at = '" + stamp + "'"); err != nil {
		t.Fatal(err)
	}
	h, _ := a.engine.handler("river.label")
	id := int64(a.value("SELECT id FROM river_job"))
	before := now.Add(-time.Minute)
	for name, old := range map[string]rivertype.JobRow{
		"old attempt": {ID: id, Attempt: 3, AttemptedAt: &before, State: rivertype.JobStateRunning},
		"same number": {ID: id, Attempt: 4, AttemptedAt: &before, State: rivertype.JobStateRunning},
	} {
		if err := a.engine.run(t.Context(), h, &queue.Job[args]{JobRow: &old, Args: args{payload: []byte("{}")}}); !errors.Is(err, errReplaced) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := a.value("SELECT COUNT(*) FROM written"); n != 1 {
		t.Errorf("%d rows after the old attempts", n)
	}
	if n := a.value("SELECT COUNT(*) FROM river_job WHERE state = 'running'"); n != 1 {
		t.Error("the old attempt changed the state of the new one")
	}
}

func cmpError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

type scheduled struct {
	notebook
	spec string
}

func (s *scheduled) RegisterHandlers(h *gusset.Handlers) {
	h.Schedule("@every 1s", s.tick)
	h.Schedule("0 3 * * *", s.backup)
	h.ScheduleFunc(func(context.Context) (string, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.spec, nil }, s.scan)
}
func (s *scheduled) tick(context.Context) error   { s.add("tick"); return nil }
func (s *scheduled) backup(context.Context) error { s.add("backup"); return nil }
func (s *scheduled) scan(context.Context) error   { s.add("scan"); return nil }

func TestSchedules(t *testing.T) {
	t.Parallel()
	path := empty(t)
	first := &scheduled{}
	a := start(t, path, noDelay, func() *scheduled { return first })
	eventually(t, "three runs of @every 1s", 6*time.Second, func() bool { return first.count("tick") >= 3 })
	if first.count("scan") > 0 {
		t.Error("an empty expression did not pause the schedule")
	}
	first.mu.Lock()
	first.spec = "@every 1s"
	first.mu.Unlock()
	eventually(t, "the changed schedule runs", 4*time.Second, func() bool { return first.count("scan") > 0 })
	if first.count("backup") > 0 {
		t.Error("the daily schedule ran at the first start")
	}
	a.stop()

	// The application is down for three days.
	down, err := open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	if _, err := down.Exec(a.engine.sql("UPDATE gusset_schedule SET next_run_at = $1 WHERE spec = '0 3 * * *'"), time.Now().AddDate(0, 0, -3).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	second := &scheduled{}
	b := start(t, path, noDelay, func() *scheduled { return second })
	eventually(t, "the missed run", 3*time.Second, func() bool { return second.count("backup") == 1 })
	time.Sleep(2 * time.Second)
	if n := second.count("backup"); n != 1 {
		t.Errorf("%d runs for three missed days, want 1", n)
	}
	if next := time.UnixMilli(int64(b.value("SELECT next_run_at FROM gusset_schedule WHERE spec = '0 3 * * *'"))); next.Hour() != 3 || time.Until(next) > 25*time.Hour {
		t.Errorf("next run at %s, want 03:00 local time", next)
	}
}

func TestAStopGivesTheAttemptBack(t *testing.T) {
	t.Parallel()
	path := empty(t)
	var s *service
	configure := func(n *service) {
		s = n
		s.options.Attempts = 1
		s.label = func(ctx context.Context, _ label) error {
			s.add("start")
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-s.release:
				return nil
			}
		}
	}
	a := build(t, testApp(path, noDelay, newService(configure)))
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.jobs.Enqueue(t.Context(), label{"1"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it runs", 5*time.Second, func() bool { return s.count("start") == 1 })
	began := time.Now()
	a.stop()
	if d := time.Since(began); d < jobs.StopGrace || d > jobs.StopGrace+jobs.StopRest {
		t.Errorf("the stop took %s", d)
	}
	b := start(t, path, noDelay, newService(func(n *service) { configure(n); close(n.release) }))
	eventually(t, "it ran again and completed", 5*time.Second, func() bool {
		return b.value("SELECT COUNT(*) FROM river_job WHERE state = 'completed'") == 1
	})
}

func TestTheSendersOfOneKeyWaitForTheCommit(t *testing.T) {
	onlyPostgres(t)
	t.Parallel()
	var s *service
	a := start(t, empty(t), noDelay, newService(func(n *service) { s = n; s.fail = func(renamed) error { return nil } }))
	published, commit, done := make(chan struct{}), make(chan struct{}), make(chan error, 2)
	go func() {
		done <- gusset.Tx(context.Background(), a.db, func(ctx context.Context) error {
			err := a.jobs.Enqueue(ctx, renamed{"a", 1})
			close(published)
			<-commit
			return err
		})
	}()
	<-published
	go func() { done <- a.jobs.Enqueue(context.Background(), renamed{"a", 2}) }()
	if err := a.jobs.Enqueue(t.Context(), renamed{"b", 1}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if got := s.all(); !slices.Equal(got, []string{"b1"}) {
		t.Errorf("before the commit: %v", got)
	}
	close(commit)
	if err := errors.Join(<-done, <-done); err != nil {
		t.Fatal(err)
	}
	eventually(t, "all ran", 5*time.Second, func() bool { return len(s.all()) == 3 })
	if got := s.all(); !slices.Equal(got, []string{"b1", "a1", "a2"}) {
		t.Errorf("%v", got)
	}
}
