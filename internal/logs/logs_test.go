package logs_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/bwees/gusset/internal/logs"
	"github.com/bwees/gusset/internal/requestid"
)

func TestConsole(t *testing.T) {
	var out bytes.Buffer
	h := logs.New(&out, logs.Console, slog.LevelInfo)
	at := time.Date(2026, 1, 2, 22, 41, 7, 0, time.UTC)
	line := func(ctx context.Context, h slog.Handler, message string, attrs ...slog.Attr) {
		t.Helper()
		r := slog.NewRecord(at, slog.LevelWarn, message, 0)
		r.AddAttrs(attrs...)
		if err := h.Handle(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	line(t.Context(), h, "no attributes")
	line(requestid.With(t.Context(), "id-1"), h.WithAttrs([]slog.Attr{slog.Int("a", 1)}), "project shared", slog.String("name", "two words"), slog.String("msg", "own"))
	line(t.Context(), h.WithGroup("g"), "group", slog.Int("time", 1))
	const want = "22:41:07 WARN  no attributes\n" +
		"22:41:07 WARN  project shared a=1 name=\"two words\" msg=own request_id=id-1\n" +
		"22:41:07 WARN  group g.time=1\n"
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
	if h.Enabled(t.Context(), slog.LevelDebug) {
		t.Error("debug is on")
	}
}

func TestJSON(t *testing.T) {
	var out bytes.Buffer
	slog.New(logs.New(&out, logs.JSON, slog.LevelInfo)).InfoContext(requestid.With(t.Context(), "id-1"), "hello")
	if got := out.String(); !strings.Contains(got, `"msg":"hello","request_id":"id-1"}`) {
		t.Errorf("got %s", got)
	}
}
