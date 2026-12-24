// Package logs writes the log lines of an application.
package logs

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/bwees/gusset/internal/requestid"
)

// Format is the form of a log line.
type Format string

const (
	Console Format = "console"
	JSON    Format = "json"
)

func (f *Format) UnmarshalText(text []byte) error {
	*f = Format(text)
	if *f != Console && *f != JSON {
		return fmt.Errorf("use %s or %s", Console, JSON)
	}
	return nil
}

// New makes a handler that adds the request ID in ctx to each line.
func New(w io.Writer, format Format, level slog.Leveler) slog.Handler {
	if format == JSON {
		return WithRequestID(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level}))
	}
	return WithRequestID(newConsole(w, level))
}

const requestIDName = "request_id"

// WithRequestID adds the request ID in ctx to each line of h.
func WithRequestID(h slog.Handler) slog.Handler { return requestIDs{h} }

type requestIDs struct{ slog.Handler }

func (h requestIDs) Handle(ctx context.Context, r slog.Record) error {
	if id := requestid.From(ctx); id != "" {
		r = r.Clone()
		r.AddAttrs(slog.String(requestIDName, id))
	}
	return h.Handler.Handle(ctx, r)
}

func (h requestIDs) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestIDs{h.Handler.WithAttrs(attrs)}
}

func (h requestIDs) WithGroup(name string) slog.Handler {
	return requestIDs{h.Handler.WithGroup(name)}
}

// Above hides the lines of h below the level. It is for a library that writes too much.
func Above(level slog.Level, h slog.Handler) slog.Handler { return above{h, level} }

type above struct {
	slog.Handler
	level slog.Level
}

func (h above) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= h.level && h.Handler.Enabled(ctx, level)
}

func (h above) WithAttrs(attrs []slog.Attr) slog.Handler {
	return above{h.Handler.WithAttrs(attrs), h.level}
}

func (h above) WithGroup(name string) slog.Handler { return above{h.Handler.WithGroup(name), h.level} }
