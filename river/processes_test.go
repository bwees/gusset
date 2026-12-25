package river

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/broadcast"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/process"
)

const (
	envPath = "GUSSET_CHILD_PATH"
	envName = "GUSSET_CHILD_NAME"
	envOnly = "GUSSET_CHILD_ONLY"

	copies = 40
)

type (
	copyFile struct{ N int }
	count    struct{ N int }
	changed  struct{ N int }
)

// member is the service of each process in these tests. It writes to the database what it does.
type member struct {
	tables *tables
	name   string
}

func newMember(tables *tables) *member { return &member{tables, os.Getenv(envName)} }

func (m *member) RegisterHandlers(h *gusset.Handlers) {
	h.Job(m.copy, gusset.HandlerOptions{Timeout: 30 * time.Minute})
	h.Job(m.count, gusset.HandlerOptions{WritesOnce: true, Workers: 2})
	h.EventEverywhere(m.changed)
	h.Schedule("@every 1s", m.tick)
	h.Every(time.Hour, m.sweep)
	h.Run(m.watch)
	h.Run(m.each, gusset.RunOptions{EachProcess: true})
}

func (m *member) write(ctx context.Context, format string, args ...any) error {
	return m.tables.insert(ctx, fmt.Sprintf(format, args...))
}

func (m *member) copy(ctx context.Context, j copyFile) error {
	time.Sleep(200 * time.Millisecond)
	return m.write(ctx, "copy %d %s", j.N, m.name)
}

func (m *member) count(ctx context.Context, j count) error {
	err := m.write(ctx, "count %d %s", j.N, m.name)
	time.Sleep(100 * time.Millisecond)
	return err
}

func (m *member) changed(ctx context.Context, _ changed) error {
	return m.write(ctx, "heard %s", m.name)
}
func (m *member) tick(ctx context.Context) error  { return m.write(ctx, "tick %s", m.name) }
func (m *member) sweep(ctx context.Context) error { return m.write(ctx, "sweep") }

func (m *member) watch(ctx context.Context) error {
	if err := m.write(ctx, "watch %s", m.name); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (m *member) each(ctx context.Context) error {
	if err := m.write(ctx, "each %s", m.name); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func memberApp(at location, only gusset.Work) gusset.App {
	a := testApp(at, nil, newMember)
	a.Only = only
	if onPostgres() {
		a.Modules = append(a.Modules, broadcast.Postgres())
	}
	return a
}

// TestChildProcess is the program of the other tests in this file, not a test.
func TestChildProcess(t *testing.T) {
	path := os.Getenv(envPath)
	if path == "" {
		t.Skip("only a child process")
	}
	instance, err := app.New(memberApp(location(path), gusset.Work(os.Getenv(envOnly))).Spec(struct{}{}, &clock.Clock{}, process.Info{}))
	if err == nil {
		err = instance.Start(context.Background())
	}
	if err != nil {
		fmt.Println("failed:", err)
		return
	}
	fmt.Println("ready")
	select {}
}

type child struct {
	*exec.Cmd
	out   *bufio.Reader
	first string // "ready", or the startup error
}

func spawn(t *testing.T, path location, name string, only gusset.Work) *child {
	t.Helper()
	c := launch(t, path, name, only)
	c.first, _ = c.out.ReadString('\n')
	return c
}

func launch(t *testing.T, path location, name string, only gusset.Work) *child {
	t.Helper()
	c := &child{Cmd: exec.Command(os.Args[0], "-test.run=^TestChildProcess$")}
	c.Env = append(os.Environ(), envPath+"="+string(path), envName+"="+name, envOnly+"="+string(only))
	if testing.Verbose() {
		c.Stderr = os.Stderr
	}
	out, err := c.StdoutPipe()
	if err == nil {
		err = c.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.kill)
	c.out = bufio.NewReader(out)
	return c
}

func (c *child) kill() { _ = c.Process.Kill(); _ = c.Wait() }

// command is the application without Start, as for a command of a person.
func command(t *testing.T, path location) *running { return build(t, memberApp(path, "")) }

func (r *running) written(like string) int {
	return r.value("SELECT COUNT(*) FROM written WHERE text LIKE '" + like + "'")
}

func (r *running) distinct(like string) int {
	return r.value("SELECT COUNT(DISTINCT text) FROM written WHERE text LIKE '" + like + "'")
}

func enqueueCopies(t *testing.T, r *running) {
	t.Helper()
	for n := range copies {
		if err := r.jobs.Enqueue(t.Context(), copyFile{n}); err != nil {
			t.Fatal(err)
		}
		if err := r.jobs.Enqueue(t.Context(), count{n}); err != nil {
			t.Fatal(err)
		}
	}
}

func finished(r *running) bool {
	return r.value("SELECT COUNT(*) FROM river_job WHERE state = 'completed' AND kind IN ('river.copyFile', 'river.count')") == 2*copies
}

func TestAKilledProcessLosesNoWork(t *testing.T) {
	onlyPostgres(t)
	t.Parallel()
	path := empty(t)
	one := spawn(t, path, "one", "")
	two := spawn(t, path, "two", "")
	if one.first != "ready\n" || two.first != "ready\n" {
		t.Fatal(one.first, two.first)
	}
	r := command(t, path)
	eventually(t, "one process has the long task, and both have the other one", 5*time.Second, func() bool {
		return r.written("watch one") == 1 && r.written("each %") == 2
	})
	enqueueCopies(t, r)
	eventually(t, "both processes work", 5*time.Second, func() bool { return r.written("copy % one") > 0 && r.written("copy % two") > 0 })
	one.kill()
	killed := time.Now()
	lost := r.value("SELECT COUNT(*) FROM river_job WHERE state = 'running' AND kind = 'river.copyFile'")
	eventually(t, "the other process takes the long task", 5*time.Second, func() bool { return r.written("watch two") == 1 })
	t.Logf("long task after %s", time.Since(killed).Round(time.Millisecond))
	eventually(t, "all jobs completed", 30*time.Second, func() bool { return finished(r) })
	t.Logf("all jobs after %s, about %d ran in both processes at the kill", time.Since(killed).Round(time.Millisecond), lost)
	if n := r.written("count %"); n != copies {
		t.Errorf("%d rows of %d WritesOnce jobs", n, copies)
	}
}

func TestOneProcessStartsEachRun(t *testing.T) {
	onlyPostgres(t)
	t.Parallel()
	path := empty(t)
	for n := range 3 {
		launch(t, path, fmt.Sprint("p", n), "") // at the same time, so that the migrations also meet
	}
	r := command(t, path)
	eventually(t, "the tables exist", 10*time.Second, func() bool {
		return r.value("SELECT COUNT(*) FROM information_schema.tables WHERE table_name = 'written' AND table_schema = current_schema()") == 1
	})
	eventually(t, "each process started", 10*time.Second, func() bool { return r.written("each %") == 3 })
	before, began := r.written("tick %"), time.Now()
	time.Sleep(6 * time.Second)
	runs := r.written("tick %") - before
	if want := int(time.Since(began).Seconds()); runs < want-1 || runs > want+1 {
		t.Errorf("%d runs in %d s with 3 processes", runs, want)
	}
	if err := r.events.Publish(t.Context(), changed{1}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "each process heard the event", 5*time.Second, func() bool { return r.distinct("heard %") == 3 })
	if n := r.written("heard %"); n != 3 {
		t.Errorf("%d handlers heard the event, want 3", n)
	}
	sweeps := r.written("sweep")
	if sweeps < 1 || sweeps > 3 {
		t.Errorf("Every ran %d times at the start of 3 processes", sweeps)
	}
	spawn(t, path, "p3", "")
	eventually(t, "one run at the start of a later process", 5*time.Second, func() bool { return r.written("sweep") == sweeps+1 })
}

func TestALongTaskStartsAgainAfterALostConnection(t *testing.T) {
	onlyPostgres(t)
	t.Parallel()
	path := empty(t)
	if one := spawn(t, path, "one", ""); one.first != "ready\n" {
		t.Fatal(one.first)
	}
	r := command(t, path)
	eventually(t, "the long task runs", 5*time.Second, func() bool { return r.written("watch one") == 1 })
	if _, err := r.db.Exec(`SELECT pg_terminate_backend(l.pid) FROM pg_locks AS l WHERE l.pid <> pg_backend_pid() AND l.locktype = 'advisory'
		AND (l.classid::bigint << 32 | l.objid::bigint) = hashtextextended(current_schema() || ':gusset:tasks', 0)`); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the long task runs again", 5*time.Second, func() bool { return r.written("watch one") == 2 })
	enqueueCopies(t, r)
	eventually(t, "all jobs completed", 30*time.Second, func() bool { return finished(r) })
}

func TestAWebProcessRunsNoHandlers(t *testing.T) {
	onlyPostgres(t)
	t.Parallel()
	path := empty(t)
	spawn(t, path, "web", gusset.WorkWeb)
	r := command(t, path)
	enqueueCopies(t, r)
	if err := r.events.Publish(t.Context(), changed{1}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "web hears events for each process", 5*time.Second, func() bool { return r.written("heard web") == 1 })
	time.Sleep(1500 * time.Millisecond)
	if n := r.written("%"); n != 1 {
		t.Errorf("%d rows, want only the event", n)
	}
	spawn(t, path, "background", gusset.WorkBackground)
	eventually(t, "the background process did all", 30*time.Second, func() bool { return finished(r) })
	if n := r.written("% web"); n != 1 {
		t.Errorf("web wrote %d rows", n)
	}
}

func TestSQLiteHasOneServerAndManyCommands(t *testing.T) {
	if os.Getenv(envPostgres) != "" {
		t.Skip("needs SQLite")
	}
	t.Parallel()
	path := empty(t)
	server := spawn(t, path, "server", "")
	if server.first != "ready\n" {
		t.Fatal(server.first)
	}
	began := time.Now()
	second := spawn(t, path, "second", "")
	if !strings.Contains(second.first, "a different process runs the application with "+string(path)) {
		t.Errorf("second server: %s", second.first)
	}
	t.Logf("the second server stopped after %s", time.Since(began).Round(time.Millisecond))

	r := command(t, path)
	enqueueCopies(t, r)
	eventually(t, "the server works", 5*time.Second, func() bool { return r.written("copy % server") > 0 })
	server.kill()
	began = time.Now()
	again := spawn(t, path, "again", "")
	if again.first != "ready\n" {
		t.Fatal(again.first)
	}
	eventually(t, "all jobs completed after the kill", 30*time.Second, func() bool { return finished(r) })
	t.Logf("all jobs after %s", time.Since(began).Round(time.Millisecond))
	if n := r.written("count %"); n != copies {
		t.Errorf("%d rows of %d WritesOnce jobs", n, copies)
	}
	if n := r.distinct("copy %"); n < copies {
		t.Errorf("%d copies", n)
	}
}
