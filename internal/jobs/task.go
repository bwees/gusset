package jobs

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/bwees/gusset/internal/safe"
)

const (
	firstRestartDelay = time.Second
	maxRestartDelay   = time.Minute
)

type task struct {
	name        string
	run         func(context.Context) error
	eachProcess bool
}

// RunTasks runs the long tasks of one kind until ctx ends and all of them returned.
func (h *Handlers) RunTasks(ctx context.Context, eachProcess bool) {
	var running sync.WaitGroup
	for _, t := range h.tasks {
		if t.eachProcess == eachProcess {
			running.Go(func() { t.keepRunning(ctx) })
		}
	}
	running.Wait()
}

func (t task) keepRunning(ctx context.Context) {
	for delay := firstRestartDelay; ctx.Err() == nil; delay = min(delay*2, maxRestartDelay) {
		started := time.Now()
		err := safe.Call(func() error { return t.run(ctx) })
		if err == nil || ctx.Err() != nil {
			return
		}
		if time.Since(started) > maxRestartDelay {
			delay = firstRestartDelay
		}
		slog.Error("long task failed and starts again", "task", t.name, "error", err, "delay", delay)
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
}
