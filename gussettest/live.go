package gussettest

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwees/gusset/internal/input"
	"github.com/bwees/gusset/web"

	"github.com/coder/websocket"
)

const (
	liveWait = 5 * time.Second

	ping, pong    = "2", "3"
	connect       = "40"
	disconnect    = "41"
	event         = "42"
	eventWithAck  = event + "0" // the client sends one event at a time, so one ID is sufficient
	ack           = "430"
	connectError  = "44"
	marker        = connect + "/test," // the server answers after the events that wait for this client
	markerAnswer  = connectError + "/test,"
	liveTransport = "/?EIO=4&transport=websocket"
)

// Live is an open Socket.IO connection.
type Live struct {
	t       testing.TB
	path    string
	names   []string // of the events that the endpoint sends
	socket  *websocket.Conn
	answers chan string   // to the marker and to Emit
	ended   chan struct{} // after the last hook of the server

	mu     sync.Mutex
	events []liveEvent
}

type liveEvent struct {
	name string
	data jsontext.Value
}

// Live connects to the endpoint with this path, as the browser of this client does. A refused connection fails the test. It
// uses only WebSocket.
func (c *Client) Live(path string) *Live {
	c.t.Helper()
	l := &Live{t: c.t, answers: make(chan string, 1), ended: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(l.ended)
		c.server.ServeHTTP(w, r)
	}))
	c.t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(c.t.Context(), liveWait)
	defer cancel()
	var err error
	l.path = c.prefix + path
	path = l.path + liveTransport
	l.socket, _, err = websocket.Dial(ctx, server.URL+path, &websocket.DialOptions{HTTPHeader: c.headers(path)})
	if err != nil {
		c.t.Fatalf("live connection: %v", err)
	}
	l.names = c.server.LiveEvents(httptest.NewRequestWithContext(ctx, http.MethodGet, l.path, nil))
	l.socket.SetReadLimit(-1)
	c.t.Cleanup(func() { _ = l.socket.CloseNow() })
	_, _, _ = l.socket.Read(ctx) // the open packet
	_ = l.socket.Write(ctx, websocket.MessageText, []byte(connect))
	_, answer, err := l.socket.Read(ctx)
	if text, refused := strings.CutPrefix(string(answer), connectError); refused || err != nil {
		c.t.Fatalf("the server refuses the live connection: %s%v", text, orNothing(err))
	}
	go l.read()
	return l
}

func orNothing(err error) any {
	if err == nil {
		return ""
	}
	return err
}

func (l *Live) read() {
	defer func() { _ = l.socket.CloseNow() }()
	for {
		_, data, err := l.socket.Read(context.Background())
		if err != nil {
			return
		}
		switch text := string(data); {
		case text == ping:
			_ = l.socket.Write(context.Background(), websocket.MessageText, []byte(pong))
		case text == disconnect:
			return
		case strings.HasPrefix(text, markerAnswer), strings.HasPrefix(text, ack):
			l.answers <- strings.TrimPrefix(text, ack)
		case strings.HasPrefix(text, event):
			var parts []jsontext.Value
			var e liveEvent
			if json.Unmarshal(data[len(event):], &parts) == nil && len(parts) == 2 && json.Unmarshal(parts[0], &e.name) == nil {
				e.data = parts[1]
				l.mu.Lock()
				l.events = append(l.events, e)
				l.mu.Unlock()
			}
		}
	}
}

// catchUp waits until the client has each event that the server sent to it.
func (l *Live) catchUp() (open bool) {
	l.t.Helper()
	_, open = l.ask(marker)
	return open
}

func (l *Live) ask(packet string) (answer string, open bool) {
	l.t.Helper()
	_ = l.socket.Write(l.t.Context(), websocket.MessageText, []byte(packet))
	select {
	case answer = <-l.answers:
		return answer, true
	case <-l.ended:
		return "", false
	case <-time.After(liveWait):
		l.t.Fatal("the live connection does not answer")
		return "", false
	}
}

// Emit sends an event to the function of Live.On, and returns its result. A problem fails the test.
func (l *Live) Emit[Out any](name string, in any) (out Out) {
	l.t.Helper()
	if p := l.emit(name, in, &out); p != nil {
		l.t.Fatalf("live event %s answers %d %s: %s %v", name, p.Status, p.Code, p.Detail, p.Errors)
	}
	return out
}

// Fails sends an event that the server must refuse with this code. It returns the error.
func (l *Live) Fails(code, name string, in any) web.Problem {
	l.t.Helper()
	p := l.emit(name, in, new(any))
	if p == nil || p.Code != code {
		l.t.Fatalf("live event %s answers %+v\nwant the code %q", name, p, code)
	}
	return *p
}

func (l *Live) emit(name string, in, out any) (p *web.Problem) {
	l.t.Helper()
	if in == nil {
		in = struct{}{}
	}
	data := jsontext.Value("{}")
	r, err := input.NewRequest(l.t.Context(), http.MethodPost, "/", in)
	if err == nil && r.Body != nil {
		data, err = io.ReadAll(r.Body)
	}
	packet, wrong := json.Marshal([]any{name, data})
	if err := errors.Join(err, wrong); err != nil {
		l.t.Fatalf("live event %s: %v", name, err)
	}
	answer, open := l.ask(eventWithAck + string(packet))
	if !open {
		l.t.Fatalf("live event %s: the server ended the connection", name)
	}
	var parts []jsontext.Value
	if err := json.Unmarshal([]byte(answer), &parts); err != nil || len(parts) == 0 {
		l.t.Fatalf("live event %s answers %s", name, answer)
	}
	if len(parts) == 1 {
		p = &web.Problem{}
		err = json.Unmarshal(parts[0], p)
	} else {
		err = json.Unmarshal(parts[1], out)
	}
	if err != nil {
		l.t.Fatalf("live event %s: the answer is not a %T: %v", name, out, err)
	}
	return p
}

// Events are the events with this name that the client received, in order. A name that the endpoint never sends fails the test.
func (l *Live) Events[E any](name string) []E {
	l.t.Helper()
	if !slices.Contains(l.names, name) {
		l.t.Fatalf("the endpoint %s never sends the live event %q. It sends: %s", l.path, name, cmp.Or(strings.Join(l.names, ", "), "nothing"))
	}
	l.catchUp()
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []E{}
	for _, e := range l.events {
		if e.name != name {
			continue
		}
		var v E
		if err := json.Unmarshal(e.data, &v); err != nil {
			l.t.Fatalf("live event %s: %v", e.name, err)
		}
		out = append(out, v)
	}
	return out
}

// Closed reports whether the server ended the connection.
func (l *Live) Closed() bool { l.t.Helper(); return !l.catchUp() }

// Close loses the connection, and waits until the hooks of the server are done.
func (l *Live) Close() {
	l.t.Helper()
	_ = l.socket.CloseNow()
	if l.catchUp() {
		l.t.Fatal("the live connection is still open")
	}
}
