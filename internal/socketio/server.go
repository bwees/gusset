// Package socketio sends events to Socket.IO 4 clients over WebSocket. It is an http.Handler, and it does not know the rest of gusset.
package socketio

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	defaultPingInterval  = 25 * time.Second
	defaultPingTimeout   = 20 * time.Second
	defaultWriteTimeout  = 10 * time.Second
	defaultCheckInterval = 5 * time.Minute
	defaultQueue         = 256

	// MaxEvent is the limit for the JSON of one event.
	MaxEvent = 1 << 20

	// Everyone is the room of each connection.
	Everyone = "*"

	engineVersion = "4"
	problemJSON   = "application/problem+json"
)

// reserved are the events that the official clients raise themselves.
var reserved = []string{"connect", "connect_error", "disconnect", "disconnecting", "newListener", "removeListener"}

// Options needs SignIn. The other fields have defaults.
type Options struct {
	// SignIn returns the rooms of a new connection. It runs again at each CheckInterval.
	// A *Refusal ends the connection for good. With a different error, the client tries again.
	SignIn func(r *http.Request) (rooms []string, err error)
	// Origins are other sites whose pages can connect, such as "https://app.example.com". The own host always can.
	Origins []string
	// Broadcaster carries events between processes. Nil means one process.
	Broadcaster Broadcaster

	PingInterval  time.Duration
	PingTimeout   time.Duration
	WriteTimeout  time.Duration
	CheckInterval time.Duration
	// Queue is the number of events that wait for one slow client before its connection closes.
	Queue int
}

// Refusal is the answer to a client that must not connect. The client gets it in connect_error and does not try again.
type Refusal struct {
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (r *Refusal) Error() string { return r.Message }

// Broadcaster carries messages to each process of an application, also to the one that sends.
type Broadcaster interface {
	// Broadcast joins the transaction in ctx, if there is one.
	Broadcast(ctx context.Context, message []byte) error
	// Listen calls message for each message, in order, until stop. ready says that each later message arrives.
	// lost says that messages can be missing until the next ready.
	Listen(message func([]byte), ready, lost func()) (stop func(), err error)
}

type message struct {
	Rooms []string `json:"rooms"`
	// Event is [name, data]. Without it, the connections end.
	Event jsontext.Value `json:"event,omitzero"`
}

type Server struct {
	opts Options

	mu    sync.Mutex
	open  bool
	rooms map[string]map[*connection]struct{}
	wg    sync.WaitGroup
}

func New(opts Options) *Server {
	opts.PingInterval = cmp.Or(opts.PingInterval, defaultPingInterval)
	opts.PingTimeout = cmp.Or(opts.PingTimeout, defaultPingTimeout)
	opts.WriteTimeout = cmp.Or(opts.WriteTimeout, defaultWriteTimeout)
	opts.CheckInterval = cmp.Or(opts.CheckInterval, defaultCheckInterval)
	opts.Queue = cmp.Or(opts.Queue, defaultQueue)
	return &Server{opts: opts, open: opts.Broadcaster == nil, rooms: map[string]map[*connection]struct{}{}}
}

// Listen receives the messages of all processes until stop. It is necessary only with a Broadcaster.
func (s *Server) Listen() (stop func(), err error) {
	if s.opts.Broadcaster == nil {
		return func() {}, nil
	}
	return s.opts.Broadcaster.Listen(s.receive, func() { s.setOpen(true) }, func() { s.setOpen(false) })
}

// CheckName reports a name that a client cannot receive.
func CheckName(event string) error {
	if event == "" || slices.Contains(reserved, event) {
		return fmt.Errorf("live event name %q is reserved by Socket.IO", event)
	}
	return nil
}

// Send gives an event to each connection that is in at least one of the rooms.
func (s *Server) Send(ctx context.Context, rooms []string, event string, data any) error {
	if len(rooms) == 0 {
		return nil
	}
	if err := CheckName(event); err != nil {
		return err
	}
	frame, err := json.Marshal([]any{event, data})
	if err != nil {
		return fmt.Errorf("live event %s: %w", event, err)
	}
	if len(frame) > MaxEvent {
		return fmt.Errorf("live event %s has %d bytes; the limit is %d. Send an ID and let the client load the data", event, len(frame), MaxEvent)
	}
	return s.broadcast(ctx, message{Rooms: rooms, Event: frame})
}

// Disconnect ends the connections in the rooms. The clients do not connect again by themselves.
func (s *Server) Disconnect(ctx context.Context, rooms []string) error {
	return s.broadcast(ctx, message{Rooms: rooms})
}

func (s *Server) broadcast(ctx context.Context, m message) error {
	if s.opts.Broadcaster == nil {
		s.deliver(m)
		return nil
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.opts.Broadcaster.Broadcast(ctx, encoded)
}

func (s *Server) receive(encoded []byte) {
	var m message
	if err := json.Unmarshal(encoded, &m); err != nil {
		slog.Error("live message from a different version", "error", err)
		return
	}
	s.deliver(m)
}

func (s *Server) deliver(m message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reached := map[*connection]struct{}{}
	for _, room := range m.Rooms {
		for c := range s.rooms[room] {
			reached[c] = struct{}{}
		}
	}
	frame := []byte(packetDisconnect)
	if len(m.Event) > 0 {
		frame = append([]byte(packetEvent), m.Event...)
	}
	for c := range reached {
		c.enqueue(frame)
	}
}

func (s *Server) setOpen(open bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open = open
	if !open {
		for c := range s.rooms[Everyone] {
			c.cancel(errRestart)
		}
	}
}

var errRestart = errors.New("the client must load its data again")

// Close ends all connections and waits for them. The clients connect again to the next process.
func (s *Server) Close(ctx context.Context) error {
	s.setOpen(false)
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// join puts c in exactly these rooms, unless the server closes.
func (s *Server) join(c *connection, rooms []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.remove(c)
	if !s.open {
		return false
	}
	c.rooms = rooms
	for _, room := range rooms {
		if s.rooms[room] == nil {
			s.rooms[room] = map[*connection]struct{}{}
		}
		s.rooms[room][c] = struct{}{}
	}
	return true
}

func (s *Server) leave(c *connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.remove(c)
}

func (s *Server) end(c *connection) { s.answer(c, []byte(packetDisconnect)) }

// answer sends a packet to one client after the events that wait for it.
func (s *Server) answer(c *connection, packet []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.enqueue(packet)
}

func (s *Server) remove(c *connection) {
	for _, room := range c.rooms {
		delete(s.rooms[room], c)
		if len(s.rooms[room]) == 0 {
			delete(s.rooms, room)
		}
	}
	c.rooms = nil
}

// Connections is the number of connected clients in this process.
func (s *Server) Connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.rooms[Everyone])
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if q := r.URL.Query(); q.Get("EIO") != engineVersion || q.Get("transport") != "websocket" {
		problem(w, http.StatusBadRequest, `connect with Socket.IO 4 and transports: ["websocket"]`)
		return
	}
	if !s.started() {
		problem(w, http.StatusServiceUnavailable, "live events are not ready")
		return
	}
	defer s.wg.Done()
	rooms, err := s.opts.SignIn(r)
	refusal, refused := errors.AsType[*Refusal](err)
	if err != nil && !refused {
		slog.ErrorContext(r.Context(), "live sign-in failed", "error", err)
		problem(w, http.StatusServiceUnavailable, "sign-in is not available")
		return
	}
	socket, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.opts.Origins})
	if err != nil {
		return // Accept wrote the answer
	}
	c := &connection{server: s, socket: socket, request: r, queue: make(chan []byte, s.opts.Queue)}
	c.serve(rooms, refusal)
}

func (s *Server) started() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open {
		s.wg.Add(1)
	}
	return s.open
}

func problem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", problemJSON)
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, map[string]any{"status": status, "title": http.StatusText(status), "detail": detail})
}

func withEveryone(rooms []string) []string {
	rooms = append(slices.Clone(rooms), Everyone)
	slices.Sort(rooms)
	return slices.Compact(slices.DeleteFunc(rooms, func(room string) bool { return strings.TrimSpace(room) == "" }))
}
