package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"time"

	"github.com/bwees/gusset/internal/requestid"
	"github.com/bwees/gusset/internal/safe"
)

const delayChange = 0.1

// Result is the end of one attempt.
type Result string

const (
	Done      Result = "done"
	Failed    Result = "failed"
	GivenUp   Result = "gave_up"
	Interrupt Result = "interrupted" // the process stops, so the attempt does not count
)

// Attempt is one call of a handler. Each engine uses it, so that all engines have the same log lines and metrics.
type Attempt struct {
	Handler   Handler
	Number    int
	Last      bool
	RequestID string
	// Stopping reports whether the process stops.
	Stopping func() bool
}

// Do runs fn, which calls the handler. The ctx must have the time limit of the handler already.
func (a Attempt) Do(ctx context.Context, h *Handlers, fn func(ctx context.Context) error) (Result, error) {
	ctx = requestid.With(ctx, a.RequestID)
	started := time.Now()
	err := safe.Call(func() error { return fn(ctx) })
	took := time.Since(started)
	r := a.result(ctx, err)
	if r == Interrupt {
		return r, err
	}
	if errors.Is(err, context.DeadlineExceeded) && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("the handler did not finish in %s, see HandlerOptions.Timeout: %w", a.Handler.Options.Timeout, err)
	}
	h.Observe(a.Handler.Name, r, took)
	switch r {
	case Done:
		slog.DebugContext(ctx, "handler done", "handler", a.Handler.Name, "took", took)
	case Failed:
		slog.WarnContext(ctx, "handler failed and runs again", "handler", a.Handler.Name, "attempt", a.Number, "error", err)
	default:
		slog.ErrorContext(ctx, "handler gave up", "handler", a.Handler.Name, "attempt", a.Number, "error", err)
	}
	return r, err
}

func (a Attempt) result(ctx context.Context, err error) Result {
	switch {
	case err == nil:
		return Done
	case ctx.Err() != nil && a.Stopping():
		return Interrupt
	case a.Last || givesUp(err):
		return GivenUp
	default:
		return Failed
	}
}

// RetryDelay is the wait after an attempt: 1 s, 16 s, 81 s, and so on, with a random change.
func RetryDelay(attempt int) time.Duration {
	change := 1 - delayChange + 2*delayChange*rand.Float64()
	return time.Duration(math.Pow(float64(attempt), 4) * change * float64(time.Second))
}

// Report publishes work that gave up. An error of the application stops here.
func (h *Handlers) Report(ctx context.Context, g GaveUp) {
	if err := safe.Call(func() error { return h.ReportGaveUp(ctx, g) }); err != nil {
		slog.ErrorContext(ctx, "a handler of GaveUp failed", "handler", g.Handler, "error", err)
	}
}
