package gusset

import (
	"context"
	"encoding/json/jsontext"
	"reflect"
	"time"

	"github.com/bwees/gusset/internal/events"
	"github.com/bwees/gusset/internal/jobs"
)

// Jobs sends work to the background. A component asks for it in its constructor.
type Jobs struct{ queue *jobs.Queue }

// EnqueueOptions changes when a job runs.
type EnqueueOptions struct {
	Delay time.Duration
	// Unique drops the job while an equal job waits. While an equal job runs, the new one waits for its end.
	Unique bool
}

// Enqueue adds a job for the one handler of J, if the transaction in ctx commits.
func (j *Jobs) Enqueue[J any](ctx context.Context, job J, options ...EnqueueOptions) error {
	return j.EnqueueAll(ctx, []J{job}, options...)
}

// EnqueueAll adds many jobs with one statement.
func (j *Jobs) EnqueueAll[J any](ctx context.Context, list []J, options ...EnqueueOptions) error {
	all := make([]any, len(list))
	for i, job := range list {
		all[i] = job
	}
	return j.queue.Send(ctx, reflect.TypeFor[J](), all, jobs.InsertOptions(first(options)))
}

// RunSchedule starts a scheduled handler now. Its name is the one of the method, such as "services.TaskService.clean".
func (j *Jobs) RunSchedule(ctx context.Context, name string) error {
	return j.queue.RunSchedule(ctx, name)
}

// GaveUp is a job whose handler used all its attempts. It is also an event: bind a handler with h.Event to react.
type GaveUp struct {
	ID       string         `json:"id"`
	Handler  string         `json:"handler"`
	Payload  jsontext.Value `json:"payload"`
	Error    string         `json:"error"`
	Attempts int            `json:"attempts"`
	At       time.Time      `json:"at"`
}

// GaveUp lists at most 1,000 jobs that gave up, the newest first.
func (j *Jobs) GaveUp(ctx context.Context) ([]GaveUp, error) {
	list, err := j.queue.Engine.GaveUp(ctx)
	out := make([]GaveUp, len(list))
	for i, g := range list {
		out[i] = GaveUp(g)
	}
	return out, err
}

// Retry runs work that gave up again, with all its attempts.
func (j *Jobs) Retry(ctx context.Context, ids ...string) error { return j.queue.Engine.Retry(ctx, ids) }

// Forget deletes work that gave up.
func (j *Jobs) Forget(ctx context.Context, ids ...string) error {
	return j.queue.Engine.Forget(ctx, ids)
}

// GiveUp marks an error that a new attempt cannot correct. The handler gives up at once.
func GiveUp(err error) error { return jobs.GiveUp(err) }

// Handlers connects methods of the application to events, jobs and times. A component gets it in RegisterHandlers.
type Handlers struct {
	bus   *events.Bus
	queue *jobs.Queue
}

// HandlerOptions changes how one handler runs. The zero value is a good default.
type HandlerOptions struct {
	// Name replaces the name in the database. Set it to the old name when you rename a method or a type.
	Name string
	// Attempts is 10 by default, and 3 for a schedule.
	Attempts int
	// Timeout ends the ctx of one attempt. It is one minute by default.
	Timeout time.Duration
	// Workers gives the handler its own limit in each process. By default, all handlers share 10 workers.
	Workers int
	// WritesOnce runs each attempt in one transaction that also finishes the job, so the database writes occur exactly one
	// time. The handler must not wait for a network. It needs river.Module.
	WritesOnce bool
}

// RunOptions changes where a long task runs.
type RunOptions struct {
	// EachProcess runs the task in each process. By default, one process of the group runs it.
	EachProcess bool
}

// Job runs fn in the background for each enqueued J. Exactly one handler can exist for a J. If J has the method
// OrderKey() string, the jobs with an equal key run one after the other, in the order of the commits.
func (h *Handlers) Job[J any](fn func(context.Context, J) error, options ...HandlerOptions) {
	h.queue.Handlers.AddJob(reflect.TypeFor[J](), jobs.Options(first(options)), decoded(fn))
}

// Schedule runs fn at the times of a cron expression, such as "0 3 * * *" or "@every 10m".
func (h *Handlers) Schedule(times string, fn func(context.Context) error, options ...HandlerOptions) {
	h.queue.Handlers.AddSchedule(times, fn, jobs.Options(first(options)))
}

// Every runs fn at the start of the application, and then after each interval of whole seconds.
func (h *Handlers) Every(interval time.Duration, fn func(context.Context) error, options ...HandlerOptions) {
	h.queue.Handlers.AddEvery(interval, fn, jobs.Options(first(options)))
}

// ScheduleFunc is Schedule with an expression that can change while the application runs. gusset calls times each second. An
// empty expression pauses the schedule.
func (h *Handlers) ScheduleFunc(times func(context.Context) (string, error), fn func(context.Context) error, options ...HandlerOptions) {
	h.queue.Handlers.AddScheduleFunc(times, fn, jobs.Options(first(options)))
}

// Run keeps fn running while the application runs, and starts it again when it returns an error.
func (h *Handlers) Run(fn func(context.Context) error, options ...RunOptions) {
	h.queue.Handlers.AddTask(fn, first(options).EachProcess)
}

func first[T any](options []T) (o T) {
	if len(options) > 0 {
		o = options[0]
	}
	return o
}
