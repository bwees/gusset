package web_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/web"
)

const short = 200 * time.Millisecond

func dialServer(t *testing.T, h http.Handler, request string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(h.(interface{ URL() string }).URL(), "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestABodyThatNeverArrives(t *testing.T) {
	const limit = time.Second
	large := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, 1<<20)) }
	s := serve(t, web.Config{ReadTimeout: limit, Origins: []string{"*"}}, func(r *web.Router) {
		r.Post("/json", func(context.Context, struct {
			Name string `json:"name"`
		},
		) (struct{}, error) {
			return struct{}{}, nil
		}, web.Route{Access: web.Public(), ID: "json"})
		r.Handle("/large", http.HandlerFunc(large), web.Route{Access: web.Public()})
		r.Handle("/read", http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { _, _ = io.ReadAll(r.Body) }), web.Route{Access: web.Public()})
	})
	for _, start := range []string{
		"GET /livez", "GET /readyz", "GET /api/openapi.json", "GET /large", "POST /read", "GET /unknown", "POST /api/json",
		"OPTIONS /api/json HTTP/1.1\r\nOrigin: https://app.example.com\r\nAccess-Control-Request-Method: POST",
	} {
		t.Run(start[:min(len(start), 21)], func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(start, "HTTP/1.1") {
				start += " HTTP/1.1"
			}
			started := time.Now()
			conn := dialServer(t, s, start+"\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 9\r\n\r\n{")
			_, _ = io.Copy(io.Discard, conn)
			if took := time.Since(started); took >= 2*limit {
				t.Errorf("the connection closed after %s", took)
			}
		})
	}
}

// large has two routes that send more than the buffers of a connection, and ended gets the time that they needed.
func large(t *testing.T, limit time.Duration) (s http.Handler, size int64, ended chan time.Duration) {
	t.Helper()
	size, ended = 64<<20, make(chan time.Duration, 1)
	file := filepath.Join(t.TempDir(), "large")
	if err := errors.Join(os.WriteFile(file, nil, 0o600), os.Truncate(file, size)); err != nil {
		t.Fatal(err)
	}
	timed := func(send http.HandlerFunc) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			started := time.Now()
			send(w, r)
			ended <- time.Since(started)
		})
	}
	return serve(t, web.Config{WriteTimeout: limit}, func(r *web.Router) {
		r.Handle("/file", timed(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, file) }), web.Route{Access: web.Public()})
		r.Handle("/bytes", timed(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, size)) }), web.Route{Access: web.Public()})
	}), size, ended
}

func TestAClientThatStopsReading(t *testing.T) {
	s, _, ended := large(t, short)
	for _, path := range []string{"/file", "/bytes"} {
		dialServer(t, s, "GET "+path+" HTTP/1.1\r\nHost: x\r\n\r\n")
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the handler still writes", path)
		}
	}
}

func TestASlowClientGetsTheCompleteResponse(t *testing.T) {
	const limit = time.Second
	s, size, ended := large(t, limit)
	for _, path := range []string{"/file", "/bytes"} {
		conn := dialServer(t, s, "GET "+path+" HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
		got := int64(0)
		for started := time.Now(); time.Since(started) < limit*3/2; time.Sleep(limit / 20) {
			n, _ := io.CopyN(io.Discard, conn, 1<<20)
			got += n
		}
		rest, err := io.Copy(io.Discard, conn)
		if took := <-ended; err != nil || got+rest < size || took < limit {
			t.Errorf("%s: %d bytes in %s: %v", path, got+rest, took, err)
		}
	}
}

func TestAHandlerKeepsItsOwnLimit(t *testing.T) {
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(-time.Second))
			_, _ = io.WriteString(w, "late")
		}), web.Route{Access: web.Public()})
	})
	if got, _ := io.ReadAll(dialServer(t, s, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")); len(got) > 0 {
		t.Errorf("the limit of the server replaced the one of the handler: %s", got)
	}
}

// virtualFile looks like a regular file, but its data needs time.
type virtualFile struct{ io.Reader }

func (virtualFile) Stat() (fs.FileInfo, error) { return fs.Stat(fstest.MapFS{"file": {}}, "file") }

// The time that the server needs is not the time of the client.
func TestASlowHandlerKeepsItsConnection(t *testing.T) {
	const quiet = 3 * short
	s := serve(t, web.Config{ReadTimeout: short, WriteTimeout: short}, func(r *web.Router) {
		r.Handle("/wait", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "first ")
			_ = http.NewResponseController(w).Flush() // net/http reads the rest of the body here
			select {
			case <-time.After(quiet):
				_, _ = io.WriteString(w, "last")
			case <-r.Context().Done():
			}
		}), web.Route{Access: web.Public()})
		r.Handle("/copy", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			from, to := io.Pipe()
			go func() {
				_, _ = to.Write(make([]byte, 1<<10))
				time.Sleep(quiet)
				_, _ = io.WriteString(to, "last")
				_ = to.Close()
			}()
			w.Header().Set("Content-Length", "1028")
			_, _ = io.Copy(w, virtualFile{from})
		}), web.Route{Access: web.Public()})
		r.Handle("/hijack", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			conn, buffered, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			if line, err := buffered.ReadString('\n'); err == nil {
				_, _ = io.WriteString(conn, line)
			}
		}), web.Route{Access: web.Public()})
	})
	for _, start := range []string{"GET /wait HTTP/1.1", "POST /wait HTTP/1.1\r\nContent-Length: 1", "GET /copy HTTP/1.1", "GET /hijack HTTP/1.1"} {
		t.Run(strings.ReplaceAll(start, "\r\n", " "), func(t *testing.T) {
			t.Parallel()
			conn := dialServer(t, s, start+"\r\nHost: x\r\n\r\n")
			time.Sleep(short / 2)
			switch {
			case strings.HasPrefix(start, "POST"):
				_, _ = io.WriteString(conn, "x")
			case strings.Contains(start, "hijack"):
				time.Sleep(quiet)
				_, _ = io.WriteString(conn, "last\n")
			}
			got, part := "", make([]byte, 4<<10)
			for !strings.Contains(got, "last") {
				n, err := conn.Read(part)
				if err != nil {
					t.Fatalf("the response is not complete: %v", err)
				}
				got += string(part[:n])
			}
		})
	}
}

func TestANegativeTimeLimit(t *testing.T) {
	if _, err := newServer(web.Config{ReadTimeout: -1}, &clock.Clock{}); err == nil || !strings.Contains(err.Error(), "WEB_READ_TIMEOUT") {
		t.Errorf("got %v", err)
	}
}
