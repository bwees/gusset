// Package jobs runs work in the background: attempts, delays, order keys, schedules and long tasks. An Engine stores the
// work, and the one of this package keeps it in memory.
package jobs

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/bwees/gusset/internal/funcname"
	"github.com/bwees/gusset/internal/requestid"
	"github.com/bwees/gusset/internal/tap"
	"github.com/bwees/gusset/internal/tx"

	"github.com/robfig/cron/v3"
)

const (
	defaultAttempts         = 10
	defaultScheduleAttempts = 3
	defaultTimeout          = time.Minute

	// SharedWorkers is the number of handlers without their own limit that run at the same time in one process.
	SharedWorkers = 10
	// StopGrace is the time that a running handler gets to finish. Then its ctx ends, and it gets StopRest to return.
	StopGrace = 5 * time.Second
	StopRest  = 2 * time.Second
)

// Work is what a process does. The zero value is everything.
type Work string

const (
	Web        Work = "web"
	Background Work = "background"
)

// Options is gusset.HandlerOptions.
type Options struct {
	Name       string
	Attempts   int
	Timeout    time.Duration
	Workers    int
	WritesOnce bool
}

// Handler is one method of the application.
type Handler struct {
	Name    string
	Options Options
	Run     func(ctx context.Context, payload []byte) error
}

// Schedule is a handler with a time expression, which can change. An empty expression pauses it.
type Schedule struct {
	Handler
	Times func(ctx context.Context) (string, error)
	// AtStart also makes a run due when a process starts.
	AtStart bool
}

// Next is the first time of a cron expression after t.
func Next(times string, t time.Time) (time.Time, error) {
	s, err := cron.ParseStandard(times)
	if err != nil {
		return time.Time{}, fmt.Errorf("schedule %q: %w", times, err)
	}
	return s.Next(t), nil
}

// Message is one job for one handler.
type Message struct {
	Handler Handler
	Payload []byte
	Delay   time.Duration
	// Key makes the messages with an equal key run one after the other, in the order of the commits.
	Key string
	// Unique drops the message while a different one with its Key waits.
	Unique    bool
	RequestID string
}

// GaveUp is a job whose handler used all its attempts.
type GaveUp struct {
	ID       string
	Handler  string
	Payload  jsontext.Value
	Error    string
	Attempts int
	At       time.Time
}

// Waiting is the work of one handler that is due and that no worker has.
type Waiting struct {
	Handler string
	Number  int
	Oldest  time.Duration
}

// Engine stores and runs messages.
type Engine interface {
	// Open gets all handlers. It must not use the database, because a command needs only Insert.
	Open(on *Handlers) error
	// Lock keeps other processes away while the components migrate.
	Lock(ctx context.Context) (unlock func(), err error)
	Start(ctx context.Context) error
	Stop(ctx context.Context) error

	// Insert joins the transaction in ctx, if there is one.
	Insert(ctx context.Context, messages []Message) error

	GaveUp(ctx context.Context) ([]GaveUp, error)
	Retry(ctx context.Context, ids []string) error
	Forget(ctx context.Context, ids []string) error
	Waiting(ctx context.Context) ([]Waiting, error)

	// Unfinished has the name of the handler for each message that runs or that is due. A test waits until it is empty.
	Unfinished(ctx context.Context) ([]string, error)
	// StartDue starts each schedule and each message whose time has come. An engine with a stopped clock needs this call.
	StartDue(ctx context.Context) error
}

// InsertOptions is gusset.EnqueueOptions.
type InsertOptions struct {
	Delay  time.Duration
	Unique bool
}

// Queue sends work to the engine of the application.
type Queue struct {
	// Tap gets each job after its commit.
	Tap      tap.Tap
	Handlers *Handlers
	// Engine is not embedded, because the queue is not an engine.
	Engine Engine
}

func NewQueue(engine Engine) *Queue { return &Queue{Handlers: newHandlers(), Engine: engine} }

// Use replaces the engine.
func (q *Queue) Use(e Engine) { q.Engine = e }

// Check opens the engine if there is no mistake in the handlers.
func (q *Queue) Check() error {
	if err := q.Handlers.check(); err != nil {
		return err
	}
	return q.Engine.Open(q.Handlers)
}

// Send adds jobs of one type.
func (q *Queue) Send(ctx context.Context, t reflect.Type, jobs []any, o InsertOptions) error {
	h, ok := q.Handlers.byJob[t]
	if !ok {
		return fmt.Errorf("no handler for job %s. Bind one with h.Job", t)
	}
	messages := make([]Message, len(jobs))
	for i, job := range jobs {
		payload, err := json.Marshal(job, json.Deterministic(true))
		if err != nil {
			return err
		}
		messages[i] = Message{Handler: h, Payload: payload, Delay: o.Delay, Unique: o.Unique, RequestID: requestid.From(ctx)}
		if ordered, ok := job.(interface{ OrderKey() string }); ok {
			if o.Unique {
				return fmt.Errorf("job %s has an OrderKey, so it cannot be Unique", t)
			}
			messages[i].Key = "order=" + ordered.OrderKey()
		}
		if o.Unique {
			sum := sha256.Sum256(payload)
			messages[i].Key = h.Name + "=" + hex.EncodeToString(sum[:])
		}
	}
	if err := q.Engine.Insert(ctx, messages); err != nil {
		return err
	}
	tx.AfterCommit(ctx, func() {
		for _, job := range jobs {
			q.Tap.Tell(job)
		}
	})
	return nil
}

// RunSchedule starts a scheduled handler now.
func (q *Queue) RunSchedule(ctx context.Context, name string) error {
	for _, s := range q.Handlers.Schedules {
		if s.Name == name {
			return q.Engine.Insert(ctx, []Message{{Handler: s.Handler, RequestID: requestid.From(ctx)}})
		}
	}
	return fmt.Errorf("no schedule %q", name)
}

type giveUpError struct{ error }

func (e giveUpError) Unwrap() error { return e.error }

// GiveUp marks an error that a new attempt cannot correct.
func GiveUp(err error) error { return giveUpError{err} }

func givesUp(err error) bool { return errors.As(err, new(giveUpError)) }

// Handlers has the handlers, the schedules and the long tasks of the application.
type Handlers struct {
	Schedules []Schedule
	// Only is the work of this process.
	Only Work
	// ReportGaveUp gets each job that gave up, in the process where it ran.
	ReportGaveUp func(ctx context.Context, g GaveUp) error
	// Observe gets each attempt.
	Observe func(handler string, r Result, took time.Duration)

	byJob map[reflect.Type]Handler
	tasks []task
	errs  []error
}

func newHandlers() *Handlers {
	return &Handlers{byJob: map[reflect.Type]Handler{}, ReportGaveUp: func(context.Context, GaveUp) error { return nil }, Observe: func(string, Result, time.Duration) {}}
}

// AddJob binds the one handler of a job.
func (h *Handlers) AddJob(t reflect.Type, o Options, run func(ctx context.Context, payload []byte) error) {
	if _, exists := h.byJob[t]; exists {
		h.errs = append(h.errs, fmt.Errorf("job %s has two handlers", t))
	}
	h.byJob[t] = h.handler(t.String(), o, defaultAttempts, run)
}

// AddSchedule binds a method to an expression that never changes.
func (h *Handlers) AddSchedule(times string, fn func(context.Context) error, o Options) {
	if _, err := Next(times, time.Now()); err != nil {
		h.errs = append(h.errs, fmt.Errorf("%s: %w", funcname.Of(fn), err))
	}
	h.AddScheduleFunc(func(context.Context) (string, error) { return times, nil }, fn, o)
}

func (h *Handlers) AddScheduleFunc(times func(context.Context) (string, error), fn func(context.Context) error, o Options) {
	run := func(ctx context.Context, _ []byte) error { return fn(ctx) }
	h.Schedules = append(h.Schedules, Schedule{Handler: h.handler(funcname.Of(fn), o, defaultScheduleAttempts, run), Times: times})
}

// AddEvery binds a method that runs at the start, and then after each interval.
func (h *Handlers) AddEvery(interval time.Duration, fn func(context.Context) error, o Options) {
	if interval < time.Second || interval%time.Second != 0 {
		h.errs = append(h.errs, fmt.Errorf("%s: Every needs whole seconds, got %s", funcname.Of(fn), interval))
		return
	}
	h.AddSchedule("@every "+interval.String(), fn, o)
	h.Schedules[len(h.Schedules)-1].AtStart = true
}

// AddTask binds a method that runs while the application runs.
func (h *Handlers) AddTask(fn func(context.Context) error, eachProcess bool) {
	h.tasks = append(h.tasks, task{h.stable(funcname.Of(fn)), fn, eachProcess})
}

func (h *Handlers) handler(name string, o Options, attempts int, run func(context.Context, []byte) error) Handler {
	if o.Attempts < 0 || o.Timeout < 0 || o.Workers < 0 {
		h.errs = append(h.errs, fmt.Errorf("%s: Attempts, Timeout and Workers must not be negative", name))
	}
	o.Attempts, o.Timeout = cmp.Or(o.Attempts, attempts), cmp.Or(o.Timeout, defaultTimeout)
	return Handler{Name: h.stable(cmp.Or(o.Name, name)), Options: o, Run: run}
}

func (h *Handlers) stable(name string) string {
	if !funcname.Stable(name) {
		h.errs = append(h.errs, fmt.Errorf("%s has no stable name. Use a method, or set HandlerOptions.Name", name))
	}
	return name
}

func (h *Handlers) check() error {
	errs := h.errs
	seen := map[string]bool{}
	for _, handler := range h.All() {
		if seen[handler.Name] {
			errs = append(errs, fmt.Errorf("handler name %q is used two times", handler.Name))
		}
		seen[handler.Name] = true
	}
	return errors.Join(errs...)
}

// All returns the handlers of all jobs and schedules, by name.
func (h *Handlers) All() []Handler {
	var all []Handler
	for _, handler := range h.byJob {
		all = append(all, handler)
	}
	for _, s := range h.Schedules {
		all = append(all, s.Handler)
	}
	slices.SortFunc(all, func(a, b Handler) int { return cmp.Compare(a.Name, b.Name) })
	return all
}
