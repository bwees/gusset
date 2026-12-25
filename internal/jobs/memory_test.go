package jobs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/jobs"
)

type (
	slow  struct{ N int }
	quick struct{ N int }
)

// record keeps what the handlers did.
type record struct {
	mu    sync.Mutex
	lines []string
}

func (r *record) add(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, fmt.Sprintf(format, args...))
}

func (r *record) count(line string) (n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range r.lines {
		if l == line {
			n++
		}
	}
	return n
}

// start runs a queue in memory with the real time.
func start(t *testing.T, bind func(h *jobs.Handlers)) *jobs.Queue {
	t.Helper()
	q := jobs.NewQueue(jobs.NewMemory(&clock.Clock{}))
	bind(q.Handlers)
	if err := q.Check(); err != nil {
		t.Fatal(err)
	}
	if err := q.Engine.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	return q
}

func stopAtEnd(t *testing.T, q *jobs.Queue) {
	t.Cleanup(func() {
		if err := q.Engine.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
}

func send(t *testing.T, q *jobs.Queue, list ...any) {
	t.Helper()
	for _, job := range list {
		if err := q.Send(t.Context(), reflect.TypeOf(job), []any{job}, jobs.InsertOptions{}); err != nil {
			t.Fatal(err)
		}
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("not in 5 s: %s", what)
}

func TestWorkersAreALimitForOneHandler(t *testing.T) {
	t.Parallel()
	r, hold := &record{}, make(chan struct{})
	q := start(t, func(h *jobs.Handlers) {
		h.AddJob(reflect.TypeFor[slow](), jobs.Options{Workers: 2}, func(context.Context, []byte) error { r.add("slow"); <-hold; return nil })
		h.AddJob(reflect.TypeFor[quick](), jobs.Options{}, func(context.Context, []byte) error { r.add("quick"); return nil })
	})
	stopAtEnd(t, q)
	for n := range 20 {
		send(t, q, slow{n})
	}
	send(t, q, quick{})
	eventually(t, "a different handler does not wait", func() bool { return r.count("quick") == 1 })
	time.Sleep(20 * time.Millisecond)
	if n := r.count("slow"); n != 2 {
		t.Errorf("%d slow handlers run at the same time, want 2", n)
	}
	waiting, _ := q.Engine.Waiting(t.Context())
	if len(waiting) != 1 || waiting[0].Handler != "jobs_test.slow" || waiting[0].Number != 18 || waiting[0].Oldest <= 0 {
		t.Errorf("waiting: %+v", waiting)
	}
	close(hold)
	eventually(t, "all slow handlers ran", func() bool { return r.count("slow") == 20 })
}

func TestTheWaitAfterAnAttempt(t *testing.T) {
	for attempt, want := range map[int]time.Duration{1: time.Second, 2: 16 * time.Second, 3: 81 * time.Second, 9: 6561 * time.Second} {
		for range 100 {
			if got := jobs.RetryDelay(attempt); got < want*9/10 || got > want*11/10 {
				t.Errorf("after attempt %d: %s, want %s with a change of 10%%", attempt, got, want)
			}
		}
	}
}

func TestWorkThatGaveUp(t *testing.T) {
	t.Parallel()
	r := &record{}
	var works atomic.Bool
	q := start(t, func(h *jobs.Handlers) {
		h.AddJob(reflect.TypeFor[quick](), jobs.Options{}, func(_ context.Context, payload []byte) error {
			r.add("%s", payload)
			if !works.Load() {
				return jobs.GiveUp(errors.New("no file"))
			}
			return nil
		})
		h.ReportGaveUp = func(_ context.Context, g jobs.GaveUp) error {
			r.add("gave up: %s", g.Error)
			panic("in the application")
		}
	})
	stopAtEnd(t, q)
	send(t, q, quick{1})
	eventually(t, "the first gave up", func() bool { return r.count("gave up: no file") == 1 })
	send(t, q, quick{2})
	eventually(t, "the second gave up", func() bool { return r.count("gave up: no file") == 2 })

	list, _ := q.Engine.GaveUp(t.Context())
	if len(list) != 2 || string(list[0].Payload) != `{"N":2}` || list[0].Attempts != 1 || list[0].Handler != "jobs_test.quick" {
		t.Fatalf("got %+v", list)
	}
	works.Store(true)
	if err := q.Engine.Retry(t.Context(), []string{list[0].ID, "none"}); !errors.Is(err, apperr.ErrNotFound) || r.count(`{"N":2}`) != 1 {
		t.Errorf("an unknown ID: %v", err)
	}
	if err := errors.Join(q.Engine.Retry(t.Context(), []string{list[0].ID}), q.Engine.Forget(t.Context(), []string{list[1].ID})); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the second ran again", func() bool { return r.count(`{"N":2}`) == 2 })
	if list, _ := q.Engine.GaveUp(t.Context()); len(list) != 0 {
		t.Errorf("left: %+v", list)
	}
}

func TestTheStopWaitsForAHandler(t *testing.T) {
	t.Parallel()
	r := &record{}
	q := start(t, func(h *jobs.Handlers) {
		h.AddJob(reflect.TypeFor[slow](), jobs.Options{}, func(ctx context.Context, _ []byte) error {
			r.add("start")
			time.Sleep(100 * time.Millisecond)
			r.add("end")
			return ctx.Err()
		})
		h.AddTask(r.task, false)
	})
	send(t, q, slow{})
	eventually(t, "it runs", func() bool { return r.count("start") == 1 && r.count("task") == 1 })
	if err := q.Engine.Stop(t.Context()); err != nil {
		t.Error(err)
	}
	if r.count("end") != 1 || r.count("task ends") != 1 {
		t.Errorf("after the stop: %v", r.lines)
	}
	send(t, q, slow{}) // nothing starts any more
}

func TestTheLogHasTheJobsThatAStopLoses(t *testing.T) {
	var logs bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(before)
	r := &record{}
	fail := func(context.Context, []byte) error { r.add("failed"); return errors.New("no") }
	q := start(t, func(h *jobs.Handlers) {
		h.AddJob(reflect.TypeFor[slow](), jobs.Options{}, fail)
		h.AddJob(reflect.TypeFor[quick](), jobs.Options{}, func(context.Context, []byte) error { r.add("done"); return nil })
		h.AddEvery(time.Hour, func(ctx context.Context) error { return fail(ctx, nil) }, jobs.Options{Name: "schedule"})
	})
	send(t, q, slow{}, quick{})
	if err := q.Send(t.Context(), reflect.TypeFor[slow](), []any{slow{}}, jobs.InsertOptions{Delay: time.Hour}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "each handler ran", func() bool { return r.count("failed") == 2 && r.count("done") == 1 })
	if err := q.Engine.Stop(t.Context()); err != nil {
		t.Error(err)
	}
	if want := `level=WARN msg="the stop lost jobs in memory. Add river.Module to keep them" jobs=map[jobs_test.slow:2]`; !strings.Contains(logs.String(), want) {
		t.Errorf("no line %s in\n%s", want, &logs)
	}
}

func (r *record) task(ctx context.Context) error {
	r.add("task")
	<-ctx.Done()
	r.add("task ends")
	return nil
}

func TestALongTaskThatFailsStartsAgain(t *testing.T) {
	t.Parallel()
	r := &record{}
	q := start(t, func(h *jobs.Handlers) { h.AddTask(r.failing, true) })
	stopAtEnd(t, q)
	began := time.Now()
	eventually(t, "it starts again", func() bool { return r.count("try") == 2 })
	if took := time.Since(began); took < 900*time.Millisecond {
		t.Errorf("it started again after %s, want 1 s", took)
	}
	time.Sleep(20 * time.Millisecond)
	if r.count("try") != 2 {
		t.Error("it started again after nil")
	}
}

func (r *record) failing(context.Context) error {
	r.add("try")
	if r.count("try") == 1 {
		panic("broken")
	}
	return nil
}

func TestAScheduleThatChanges(t *testing.T) {
	now := time.Date(2035, 1, 1, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	times, r := "0 13 * * *", &record{}
	q := jobs.NewQueue(jobs.NewMemory(clock.Stopped(func() time.Time { mu.Lock(); defer mu.Unlock(); return now })))
	q.Handlers.AddScheduleFunc(func(context.Context) (string, error) { mu.Lock(); defer mu.Unlock(); return times, nil }, r.run, jobs.Options{})
	if err := errors.Join(q.Check(), q.Engine.Start(t.Context())); err != nil {
		t.Fatal(err)
	}
	stopAtEnd(t, q)
	at := func(clock time.Duration, expression string, runs int) {
		t.Helper()
		mu.Lock()
		now, times = time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC).Add(clock), expression
		mu.Unlock()
		if err := q.Engine.StartDue(t.Context()); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the work is done", func() bool { left, _ := q.Engine.Unfinished(t.Context()); return len(left) == 0 })
		if got := r.count("run"); got != runs {
			t.Errorf("at %s with %q: %d runs, want %d", clock, expression, got, runs)
		}
	}
	at(12*time.Hour, "0 13 * * *", 0)
	at(13*time.Hour, "0 13 * * *", 1)
	at(14*time.Hour, "0 15 * * *", 1)
	at(15*time.Hour, "", 1)
	at(16*time.Hour, "0 15 * * *", 1)
	at(100*time.Hour, "0 15 * * *", 2) // one run for all that it missed
}

func (r *record) run(context.Context) error { r.add("run"); return nil }

func TestStableOrderOfTheHandlers(t *testing.T) {
	q := start(t, func(h *jobs.Handlers) {
		none := func(context.Context, []byte) error { return nil }
		h.AddJob(reflect.TypeFor[slow](), jobs.Options{Name: "b"}, none)
		h.AddJob(reflect.TypeFor[quick](), jobs.Options{Name: "a"}, none)
	})
	stopAtEnd(t, q)
	var names []string
	for _, h := range q.Handlers.All() {
		names = append(names, h.Name)
	}
	if !slices.Equal(names, []string{"a", "b"}) {
		t.Error(names)
	}
}
