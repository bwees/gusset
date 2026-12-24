package gussettest

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const (
	liveWait = 5 * time.Second

	ping, pong    = "2", "3"
	connect       = "40"
	disconnect    = "41"
	event         = "42"
	connectError  = "44"
	marker        = connect + "/test," // the server answers after the events that wait for this client
	markerAnswer  = connectError + "/test,"
	liveTransport = "/api/socket.io/?EIO=4&transport=websocket"
)

// Live is an open Socket.IO connection.
type Live struct {
	t      testing.TB
	socket *websocket.Conn

	mu     sync.Mutex
	events []liveEvent
	marked chan struct{}
	ended  chan struct{}
}

type liveEvent struct {
	name string
	data jsontext.Value
}

// Live connects as the browser of this client does. A refused connection fails the test.
func (c *Client) Live() *Live {
	c.t.Helper()
	l := &Live{t: c.t, marked: make(chan struct{}, 1), ended: make(chan struct{})}
	server := httptest.NewServer(c.handler)
	c.t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(c.t.Context(), liveWait)
	defer cancel()
	var err error
	l.socket, _, err = websocket.Dial(ctx, server.URL+liveTransport, &websocket.DialOptions{HTTPHeader: c.headers(liveTransport)})
	if err != nil {
		c.t.Fatalf("live connection: %v", err)
	}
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
	defer close(l.ended)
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
		case strings.HasPrefix(text, markerAnswer):
			l.marked <- struct{}{}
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
	_ = l.socket.Write(l.t.Context(), websocket.MessageText, []byte(marker))
	select {
	case <-l.marked:
		return true
	case <-l.ended:
		return false
	case <-time.After(liveWait):
		l.t.Fatal("the live connection does not answer")
		return false
	}
}

// Events are the events with this name that the client received, in order.
func (l *Live) Events[E any](name string) []E {
	l.t.Helper()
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
