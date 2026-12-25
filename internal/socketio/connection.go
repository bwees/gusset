package socketio

import (
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Packets of Engine.IO 4 and Socket.IO 5: https://socket.io/docs/v4/engine-io-protocol/ and https://socket.io/docs/v4/socket-io-protocol/
const (
	packetOpen         = "0"
	packetClose        = "1"
	packetPing         = "2"
	packetPong         = "3"
	packetUpgrade      = "5"
	packetNoop         = "6"
	packetConnect      = "40"
	packetDisconnect   = "41"
	packetEvent        = "42"
	packetAck          = "43"
	packetConnectError = "44"

	invalidNamespace = "Invalid namespace"
	digits           = "0123456789"
	maxClientPacket  = 16 << 10
	callTimeout      = 10 * time.Second
)

// Connection is one client. It lives longer than a request, because long-polling uses many. Its goroutine does all work, so
// the hooks and the messages of one client run one after the other.
type Connection struct {
	// Request is the one of the connect.
	Request *http.Request
	// User is the last result of SignIn.
	User any

	server  *Server
	id      string
	refusal *Refusal
	start   []string // the rooms from SignIn
	chosen  []string // the rooms from SetRooms
	rooms   []string // both
	packets chan string
	alive   *time.Timer
	ctx     context.Context // ends with the transport
	cancel  context.CancelFunc
	work    context.Context // ends before ctx when the client must still get the last packet
	stop    context.CancelFunc
	done    chan struct{}
	slow    sync.Once

	queue    chan []byte
	held     [][]byte      // events from outside; nil outside of hold; guarded by server.mu
	turn     sync.Mutex    // the right to take from the queue: a poll has it for a short time, and a WebSocket for good
	lastPoll string        // the query "t"; guarded by turn
	noop     chan struct{} // answers an open poll during an upgrade
	post     sync.Mutex
}

func (c *Connection) open(upgrades ...string) []byte {
	opts := c.server.opts
	return packet(packetOpen, map[string]any{"sid": c.id, "upgrades": upgrades, "pingInterval": opts.PingInterval.Milliseconds(), "pingTimeout": opts.PingTimeout.Milliseconds(), "maxPayload": maxClientPacket})
}

// tooSlow counts a connection one time, because its queue can be full while a write fails.
func (c *Connection) tooSlow() {
	c.slow.Do(func() {
		slog.WarnContext(c.ctx, "live connection closed", "reason", "the client is too slow")
		c.server.opts.OnSlow()
	})
	c.cancel()
}

// enqueue never blocks.
func (c *Connection) enqueue(frame []byte) {
	select {
	case c.queue <- frame:
	case <-c.ctx.Done(): // nobody reads the queue any more
	default:
		c.tooSlow()
	}
}

// deliver is enqueue for an event from outside. The caller holds server.mu.
func (c *Connection) deliver(frame []byte) {
	switch {
	case c.held == nil:
		c.enqueue(frame)
	case len(c.held) < cap(c.queue):
		c.held = append(c.held, frame)
	default:
		c.tooSlow()
	}
}

// finish sends the last packet, and no other work of the client begins.
func (c *Connection) finish(last []byte) {
	c.enqueue(last)
	c.stop()
}

// hold keeps the events from outside back until fn returns. So they are behind everything that fn sends.
func (c *Connection) hold(fn func()) {
	c.setHeld([][]byte{})
	defer c.setHeld(nil)
	fn()
}

func (c *Connection) setHeld(held [][]byte) {
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	for _, frame := range c.held {
		c.enqueue(frame)
	}
	c.held = held
}

// receive takes a packet from a transport.
func (c *Connection) receive(text string) {
	select {
	case c.packets <- text:
	case <-c.work.Done():
	}
}

func (c *Connection) run() {
	defer c.end()
	ping, check := time.NewTicker(c.server.opts.PingInterval), time.NewTicker(c.server.opts.CheckInterval)
	defer ping.Stop()
	defer check.Stop()
	for connected := false; c.work.Err() == nil; {
		select {
		case <-c.work.Done():
		case <-ping.C:
			c.enqueue([]byte(packetPing))
		case <-check.C:
			if connected {
				c.check()
			}
		case text := <-c.packets:
			switch {
			case text == packetClose || text == packetDisconnect:
				c.cancel()
			case strings.HasPrefix(text, packetConnect+"/"):
				c.enqueue(wrongNamespace(text))
			case strings.HasPrefix(text, packetConnect) && !connected:
				connected = true
				c.connect()
			case strings.HasPrefix(text, packetEvent) && connected:
				c.message(text[len(packetEvent):])
			}
			if connected { // before that, the client has a fixed time, because its sign-in gets old
				c.alive.Reset(c.server.patience)
			}
		}
	}
}

func (c *Connection) end() {
	c.leave(c.rooms)
	<-c.ctx.Done()
	c.alive.Stop()
	c.server.forget(c)
	close(c.done)
}

func (c *Connection) connect() {
	if c.refusal != nil {
		c.finish(packet(packetConnectError, c.refusal))
		return
	}
	// The client gets "connect" when it is in its rooms, and before the first event. So no event is missing after it.
	c.hold(func() {
		if c.setStart(c.start) {
			c.enqueue(packet(packetConnect, map[string]string{"sid": rand.Text()}))
		}
	})
}

// check does the sign-in again, because a session can expire and a user can lose a role.
func (c *Connection) check() {
	ctx, cancel := context.WithTimeout(c.work, callTimeout)
	defer cancel()
	user, rooms, err := c.server.opts.SignIn(c.Request.WithContext(ctx))
	if _, refused := errors.AsType[*Refusal](err); refused {
		c.finish([]byte(packetDisconnect))
	} else if err != nil {
		slog.ErrorContext(c.ctx, "live sign-in check failed", "error", err)
	} else {
		c.User = user
		c.setStart(rooms)
	}
}

// setStart closes the connection after an error, so that the client tries again.
func (c *Connection) setStart(rooms []string) bool {
	if err := c.enter(c.work, rooms, c.chosen); err != nil {
		if c.work.Err() == nil {
			slog.ErrorContext(c.ctx, "live connection cannot join its rooms", "error", err)
		}
		c.cancel()
		return false
	}
	return true
}

// SetRooms replaces the rooms from the last call, and keeps the ones from SignIn. After an error of the hook Join, the rooms
// are as before. Only Message can call it.
func (c *Connection) SetRooms(ctx context.Context, rooms []string) error {
	return c.enter(ctx, c.start, rooms)
}

func (c *Connection) enter(ctx context.Context, start, chosen []string) error {
	rooms := slices.Concat([]string{Everyone}, start, chosen)
	slices.Sort(rooms)
	rooms = slices.Compact(slices.DeleteFunc(rooms, func(room string) bool { return strings.TrimSpace(room) == "" }))
	joined := without(rooms, c.rooms)
	c.server.join(c, joined, false)
	for i, room := range joined {
		if err := call(ctx, c, c.server.opts.Join, room); err != nil {
			c.server.leave(c, joined[i:])
			c.leave(joined[:i])
			return err
		}
	}
	c.server.join(c, joined, true)
	left := without(c.rooms, rooms)
	c.start, c.chosen, c.rooms = start, chosen, rooms
	c.leave(left)
	return nil
}

// leave also runs the hook when the client is gone.
func (c *Connection) leave(rooms []string) {
	c.server.leave(c, rooms)
	for _, room := range rooms {
		if err := call(context.WithoutCancel(c.ctx), c, c.server.opts.Leave, room); err != nil {
			slog.ErrorContext(c.ctx, "live hook failed", "error", err)
		}
	}
}

func call(ctx context.Context, c *Connection, hook Hook, room string) error {
	if hook == nil || room == Everyone {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return hook(ctx, c, room)
}

func without(rooms, others []string) []string {
	return slices.DeleteFunc(slices.Clone(rooms), func(room string) bool { return slices.Contains(others, room) })
}

// message reads [name, data], with an ID in front if the client wants an answer.
func (c *Connection) message(text string) {
	array := strings.TrimLeft(text, digits)
	id := strings.TrimSuffix(text, array)
	var name string
	var parts []jsontext.Value
	if json.Unmarshal([]byte(array), &parts) != nil || len(parts) == 0 || json.Unmarshal(parts[0], &name) != nil {
		c.cancel()
		return
	}
	ctx, cancel := context.WithTimeout(c.work, callTimeout)
	defer cancel()
	c.hold(func() {
		answer := c.server.opts.Message(ctx, c, name, append(parts, nil)[1])
		if id != "" {
			c.enqueue(packet(packetAck+id, answer))
		}
	})
}

// Send gives an event to this client only.
func (c *Connection) Send(event string, data any) error {
	frame, err := encode(event, data)
	if err == nil {
		c.enqueue(append([]byte(packetEvent), frame...))
	}
	return err
}

func wrongNamespace(request string) []byte {
	namespace, _, _ := strings.Cut(request[len(packetConnect):], ",")
	return packet(packetConnectError+namespace+",", Refusal{Message: invalidNamespace})
}

func packet(kind string, v any) []byte {
	encoded, _ := json.Marshal(v) // the values of the application are JSON before this
	return append([]byte(kind), encoded...)
}
