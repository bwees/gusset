package web

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"
)

type routeKey struct{}

// observed is what the handler of a request tells observe.
type observed struct {
	route string // the pattern, such as /api/tasks/{id}
	live  bool   // it can be open for hours, so its time says nothing
}

func setRoute(r *http.Request, pattern string) {
	if o, ok := r.Context().Value(routeKey{}).(*observed); ok {
		o.route = pattern
	}
}

func setLive(r *http.Request) {
	if o, ok := r.Context().Value(routeKey{}).(*observed); ok {
		o.live = true
	}
}

// attrOf is the route for a log line, and nothing before the server knows it. The path itself can contain a secret, such as the
// token of a link, so it is never in the log.
func attrOf(route string) slog.Attr {
	if route == "" {
		return slog.Attr{}
	}
	return slog.String("route", route)
}

func routeAttr(r *http.Request) slog.Attr {
	if o, ok := r.Context().Value(routeKey{}).(*observed); ok {
		return attrOf(o.route)
	}
	return slog.Attr{}
}

// observe is the outermost handler, so that it also sees a panic and an error of a middleware.
func (s *server) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o, started, answer := &observed{}, time.Now(), &recorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if o.live || answer.status == http.StatusSwitchingProtocols {
				return
			}
			took := time.Since(started)
			s.metrics.Request(r.Method, o.route, answer.status, took)
			slog.DebugContext(r.Context(), "request", "method", r.Method, attrOf(o.route), "status", answer.status, "took", took)
		}()
		next.ServeHTTP(answer, r.WithContext(context.WithValue(r.Context(), routeKey{}, o)))
	})
}

// recorder keeps the status of an answer.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// ReadFrom keeps the fast way to send a file.
func (r *recorder) ReadFrom(src io.Reader) (int64, error) { return io.Copy(r.ResponseWriter, src) }

// Flush and Hijack are for a handler that does not use http.ResponseController.
func (r *recorder) Flush() { _ = r.FlushError() }

func (r *recorder) FlushError() error { return http.NewResponseController(r.ResponseWriter).Flush() }

func (r *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	r.status = http.StatusSwitchingProtocols
	conn, buffered, err := http.NewResponseController(r.ResponseWriter).Hijack()
	if c, ok := conn.(*connection); ok {
		c.release()
	}
	return conn, buffered, err
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
