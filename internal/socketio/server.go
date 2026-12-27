// Package socketio is a server for Socket.IO 4 clients, with long-polling and WebSocket. It is an http.Handler, and it does not know the rest of gusset.
// The caller checks the origin of each request.
package socketio

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/bwees/gusset/internal/tx"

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

	// WebSocket and Polling are the transports.
	WebSocket = "websocket"
	Polling   = "polling"

	engineVersion = "4"
	problemJSON   = "application/problem+json"
)

// reserved are the events that the official clients raise themselves.
var reserved = []string{"connect", "connect_error", "disconnect", "disconnecting", "newListener", "removeListener"}

// Hook gets a connection that joins or leaves a room.
type Hook func(ctx context.Context, c *Connection, room string) error

// Options needs SignIn and Message. The other fields have defaults.
type Options struct {
	// SignIn returns the user and the first rooms of a new connection. It runs again at each CheckInterval.
	// A *Refusal ends the connection for good. With a different error, the client tries again.
	SignIn func(r *http.Request) (user any, rooms []string, err error)
	// Join runs when the connection counts for the room, and before it gets events. Leave runs after it is not in the room. They
	// do not run for Everyone. After an error of Join, the connection is not in the room, and Leave does not run.
	Join, Leave Hook
	// Message gets an event from a client, and returns the arguments of its answer. All other events wait until it returns.
	Message func(ctx context.Context, c *Connection, event string, data jsontext.Value) (answer []any)
	// Transports are the permitted ones. Empty is all.
	Transports []string
	// Broadcaster carries the messages of Topic between processes. Nil means one process.
	Broadcaster Broadcaster
	Topic       string

	PingInterval  time.Duration
	PingTimeout   time.Duration
	WriteTimeout  time.Duration
	CheckInterval time.Duration
	// Queue is the number of events that wait for one slow client before its connection closes.
	Queue int
	// OnSlow runs when a connection closes because its client is too slow.
	OnSlow func()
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
	Broadcast(ctx context.Context, topic string, message []byte) error
	// Listen calls message for each message of the topic, in order, until stop. ready says that each later message arrives.
	// lost says that messages can be missing until the next ready.
	Listen(topic string, message func([]byte), ready, lost func()) (stop func())
}

type message struct {
	Rooms []string `json:"rooms"`
	// Event is [name, data]. Without it, the connections end.
	Event jsontext.Value `json:"event,omitzero"`
}

type Server struct {
	opts     Options
	patience time.Duration // how long a client can be silent; it answers each ping
	unlisten func()
	wg       sync.WaitGroup

	mu          sync.Mutex
	open        bool
	connections map[string]*Connection          // by ID, also before "connect"
	rooms       map[string]map[*Connection]bool // false while the hook Join runs: the connection counts, and gets no events
}

func New(opts Options) *Server {
	opts.PingInterval = cmp.Or(opts.PingInterval, defaultPingInterval)
	opts.PingTimeout = cmp.Or(opts.PingTimeout, defaultPingTimeout)
	opts.WriteTimeout = cmp.Or(opts.WriteTimeout, defaultWriteTimeout)
	opts.CheckInterval = cmp.Or(opts.CheckInterval, defaultCheckInterval)
	opts.Queue = cmp.Or(opts.Queue, defaultQueue)
	if opts.OnSlow == nil {
		opts.OnSlow = func() {}
	}
	if len(opts.Transports) == 0 {
		opts.Transports = []string{Polling, WebSocket}
	}
	return &Server{opts: opts, patience: opts.PingInterval + opts.PingTimeout, unlisten: func() {}, open: opts.Broadcaster == nil, connections: map[string]*Connection{}, rooms: map[string]map[*Connection]bool{}}
}

// Listen receives the messages of all processes until Close.
func (s *Server) Listen() {
	if s.opts.Broadcaster != nil {
		s.unlisten = s.opts.Broadcaster.Listen(s.opts.Topic, s.receive, func() { s.setOpen(true) }, func() { s.setOpen(false) })
	}
}

// CheckName reports a name that a client cannot receive.
func CheckName(event string) error {
	if event == "" || slices.Contains(reserved, event) {
		return fmt.Errorf("live event name %q is reserved by Socket.IO", event)
	}
	return nil
}

// Send gives an event to each connection that is in at least one of the rooms, after the commit of the transaction in ctx.
func (s *Server) Send(ctx context.Context, rooms []string, event string, data any) error {
	if len(rooms) == 0 {
		return nil
	}
	frame, err := encode(event, data)
	if err != nil {
		return err
	}
	return s.broadcast(ctx, message{Rooms: rooms, Event: frame})
}

func encode(event string, data any) (jsontext.Value, error) {
	if err := CheckName(event); err != nil {
		return nil, err
	}
	frame, err := json.Marshal([]any{event, data})
	if err != nil {
		return nil, fmt.Errorf("live event %s: %w", event, err)
	}
	if len(frame) > MaxEvent {
		return nil, fmt.Errorf("live event %s has %d bytes; the limit is %d. Send an ID and let the client load the data", event, len(frame), MaxEvent)
	}
	return frame, nil
}

// Disconnect ends the connections in the rooms. The clients do not connect again by themselves.
func (s *Server) Disconnect(ctx context.Context, rooms []string) error {
	return s.broadcast(ctx, message{Rooms: rooms})
}

func (s *Server) broadcast(ctx context.Context, m message) error {
	if s.opts.Broadcaster == nil {
		tx.AfterCommit(ctx, func() { s.deliver(m) })
		return nil
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.opts.Broadcaster.Broadcast(ctx, s.opts.Topic, encoded)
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
	reached := map[*Connection]struct{}{}
	for _, room := range m.Rooms {
		for c, joined := range s.rooms[room] {
			if (joined || len(m.Event) == 0) && c.work.Err() == nil {
				reached[c] = struct{}{}
			}
		}
	}
	frame := append([]byte(packetEvent), m.Event...)
	for c := range reached {
		if len(m.Event) == 0 {
			c.deliver([]byte(packetDisconnect))
			c.stop()
		} else {
			c.deliver(frame)
		}
	}
}

func (s *Server) setOpen(open bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open = open
	if !open {
		for _, c := range s.connections {
			c.cancel()
		}
	}
}

// Close ends all connections and waits for them. The clients connect again to the next process.
func (s *Server) Close(ctx context.Context) error {
	s.unlisten()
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

func (s *Server) join(c *Connection, rooms []string, joined bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, room := range rooms {
		if s.rooms[room] == nil {
			s.rooms[room] = map[*Connection]bool{}
		}
		s.rooms[room][c] = joined
	}
}

func (s *Server) leave(c *Connection, rooms []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, room := range rooms {
		delete(s.rooms[room], c)
		if len(s.rooms[room]) == 0 {
			delete(s.rooms, room)
		}
	}
}

// Connections is the number of clients in the room, in this process.
func (s *Server) Connections(room string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.rooms[room])
}

// Occupied has the number of clients in each room that is not empty, without Everyone.
func (s *Server) Occupied() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for room, connections := range s.rooms {
		if room != Everyone {
			out[room] = len(connections)
		}
	}
	return out
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	transport := q.Get("transport")
	if q.Get("EIO") != engineVersion || !slices.Contains(s.opts.Transports, transport) || r.Method != http.MethodGet && (r.Method != http.MethodPost || !q.Has("sid")) {
		problem(w, http.StatusBadRequest, fmt.Sprintf("connect with Socket.IO 4 and transports: %q", s.opts.Transports))
		return
	}
	if !q.Has("sid") {
		s.connect(w, r, transport)
		return
	}
	s.mu.Lock()
	c := s.connections[q.Get("sid")]
	s.mu.Unlock()
	switch {
	case c == nil:
		problem(w, http.StatusBadRequest, "this process does not have the connection")
	case transport == WebSocket:
		if socket, err := s.accept(w, r); err == nil {
			if c.upgrade(socket) {
				c.serveWebSocket(socket)
			}
			_ = socket.CloseNow()
		}
	case r.Method == http.MethodPost:
		c.accept(w, r)
	default:
		c.poll(w, r)
	}
}

func (s *Server) accept(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	socket, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err == nil {
		socket.SetReadLimit(maxClientPacket)
	}
	return socket, err
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request, transport string) {
	user, rooms, err := s.opts.SignIn(r)
	refusal, refused := errors.AsType[*Refusal](err)
	if err != nil && !refused {
		slog.ErrorContext(r.Context(), "live sign-in failed", "error", err)
		problem(w, http.StatusServiceUnavailable, "sign-in is not available")
		return
	}
	r = r.WithContext(context.WithoutCancel(r.Context()))
	c := &Connection{
		Request: r, User: user, server: s, id: rand.Text(), refusal: refusal, start: rooms,
		packets: make(chan string), queue: make(chan []byte, s.opts.Queue), noop: make(chan struct{}), done: make(chan struct{}),
	}
	c.ctx, c.cancel = context.WithCancel(r.Context())
	c.work, c.stop = context.WithCancel(c.ctx)
	if !s.remember(c) {
		c.cancel()
		problem(w, http.StatusServiceUnavailable, "live events are not ready")
		return
	}
	c.alive = time.AfterFunc(s.patience, c.cancel)
	go c.run()
	switch transport {
	case Polling:
		_ = writePayload(w, c.open(slices.DeleteFunc(slices.Clone(s.opts.Transports), func(t string) bool { return t == Polling })...))
	case WebSocket:
		socket, err := s.accept(w, r)
		if err != nil {
			c.cancel()
			return // accept wrote the answer
		}
		c.turn.Lock()
		// The official client gets this packet also after the end of c. Without it, a close is not an event, and the client waits
		// 20 seconds: https://github.com/socketio/socket.io/blob/main/packages/socket.io-client/lib/manager.ts
		if c.write(context.WithoutCancel(c.ctx), socket, c.open()) != nil {
			c.cancel()
		}
		c.serveWebSocket(socket)
	}
}

func (s *Server) remember(c *Connection) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open {
		s.wg.Add(1)
		s.connections[c.id] = c
	}
	return s.open
}

func (s *Server) forget(c *Connection) {
	defer s.wg.Done()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.connections, c.id)
}

func problem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", problemJSON)
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, map[string]any{"status": status, "title": http.StatusText(status), "detail": detail})
}
