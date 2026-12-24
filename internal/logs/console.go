package logs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"
)

// console writes lines for a person: "22:41:07 INFO  project shared project=7". The text handler of slog writes the
// attributes.
type console struct {
	out   *output
	attrs slog.Handler // writes to out.line
}

// output is shared by each handler that WithAttrs and WithGroup make.
type output struct {
	mu   sync.Mutex
	w    io.Writer
	line bytes.Buffer
}

func newConsole(w io.Writer, level slog.Leveler) console {
	out := &output{w: w}
	return console{out, slog.NewTextHandler(&out.line, &slog.HandlerOptions{Level: level})}
}

// emptyStart is what the text handler writes before the attributes of a line without a time and a message.
const emptyStart = `level=INFO msg=""`

func (c console) Enabled(ctx context.Context, level slog.Level) bool {
	return c.attrs.Enabled(ctx, level)
}

func (c console) Handle(ctx context.Context, r slog.Record) error {
	c.out.mu.Lock()
	defer c.out.mu.Unlock()
	c.out.line.Reset()
	attrs := slog.NewRecord(time.Time{}, slog.LevelInfo, "", r.PC)
	r.Attrs(func(a slog.Attr) bool { attrs.AddAttrs(a); return true })
	if err := c.attrs.Handle(ctx, attrs); err != nil {
		return err
	}
	_, err := fmt.Fprintf(c.out.w, "%s %-5s %s%s", r.Time.Format(time.TimeOnly), r.Level, r.Message, bytes.TrimPrefix(c.out.line.Bytes(), []byte(emptyStart)))
	return err
}

func (c console) WithAttrs(attrs []slog.Attr) slog.Handler {
	return console{c.out, c.attrs.WithAttrs(attrs)}
}

func (c console) WithGroup(name string) slog.Handler {
	return console{c.out, c.attrs.WithGroup(name)}
}
