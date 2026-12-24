// Package testlog gives each test its own log lines. Tests run in parallel, and slog has one default logger.
package testlog

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"

	"github.com/bwees/gusset/internal/logs"
)

type key struct{}

// With sends each log line with ctx to w.
func With(ctx context.Context, w io.Writer) context.Context {
	install()
	return context.WithValue(ctx, key{}, w)
}

// A handler around the first default handler of slog blocks without end, because slog.SetDefault connects both.
var install = sync.OnceFunc(func() {
	slog.SetDefault(slog.New(logs.WithRequestID(router{Handler: slog.NewTextHandler(os.Stderr, nil)})))
})

type router struct {
	slog.Handler
	with []func(slog.Handler) slog.Handler
}

func (r router) Handle(ctx context.Context, record slog.Record) error {
	w, ok := ctx.Value(key{}).(io.Writer)
	if !ok {
		return r.Handler.Handle(ctx, record)
	}
	var h slog.Handler = slog.NewTextHandler(w, nil)
	for _, add := range r.with {
		h = add(h)
	}
	return h.Handle(ctx, record)
}

func (r router) WithAttrs(attrs []slog.Attr) slog.Handler {
	return r.add(func(h slog.Handler) slog.Handler { return h.WithAttrs(attrs) })
}

func (r router) WithGroup(name string) slog.Handler {
	return r.add(func(h slog.Handler) slog.Handler { return h.WithGroup(name) })
}

func (r router) add(fn func(slog.Handler) slog.Handler) slog.Handler {
	return router{fn(r.Handler), append(r.with[:len(r.with):len(r.with)], fn)}
}

// Output writes to the log of t until the test ends. Go panics on a later line.
func Output(t testing.TB) io.Writer {
	o := &output{t: t}
	t.Cleanup(func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.done = true
	})
	return o
}

type output struct {
	mu   sync.Mutex
	t    testing.TB
	done bool
}

func (o *output) Write(line []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return len(line), nil
	}
	return o.t.Output().Write(line)
}
