package socketio

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// Packets of Engine.IO 4 and Socket.IO 5: https://socket.io/docs/v4/engine-io-protocol/ and https://socket.io/docs/v4/socket-io-protocol/
const (
	packetOpen         = "0"
	packetClose        = "1"
	packetPing         = "2"
	packetPong         = "3"
	packetConnect      = "40"
	packetDisconnect   = "41"
	packetEvent        = "42"
	packetConnectError = "44"

	invalidNamespace = "Invalid namespace"
	maxClientPacket  = 16 << 10
)

type connection struct {
	server  *Server
	socket  *websocket.Conn
	request *http.Request
	queue   chan []byte
	cancel  context.CancelCauseFunc
	rooms   []string // guarded by server.mu
}

type openPacket struct {
	SID          string   `json:"sid"`
	Upgrades     []string `json:"upgrades"`
	PingInterval int64    `json:"pingInterval"`
	PingTimeout  int64    `json:"pingTimeout"`
	MaxPayload   int      `json:"maxPayload"`
}

var errSlow = errors.New("the client is too slow")

// enqueue never blocks. The caller holds server.mu.
func (c *connection) enqueue(frame []byte) {
	select {
	case c.queue <- frame:
	default:
		c.cancel(errSlow)
	}
}

func (c *connection) serve(rooms []string, refusal *Refusal) {
	defer func() { _ = c.socket.CloseNow() }()
	c.socket.SetReadLimit(maxClientPacket)
	ctx, cancel := context.WithCancelCause(c.request.Context())
	defer cancel(nil)
	c.cancel = cancel

	opts := c.server.opts
	open := openPacket{SID: rand.Text(), Upgrades: []string{}, PingInterval: opts.PingInterval.Milliseconds(), PingTimeout: opts.PingTimeout.Milliseconds(), MaxPayload: maxClientPacket}
	if c.write(ctx, packet(packetOpen, open)) != nil || !c.awaitConnect(ctx) {
		return
	}
	if refusal != nil {
		_ = c.write(ctx, packet(packetConnectError, refusal))
		_ = c.socket.Close(websocket.StatusNormalClosure, "")
		return
	}
	// The connect packet is first in the queue, so no event is missing after the client gets "connect".
	c.queue <- packet(packetConnect, map[string]string{"sid": rand.Text()})
	if !c.server.join(c, withEveryone(rooms)) {
		return
	}
	defer c.server.leave(c)
	go func() { cancel(c.read(ctx)) }()
	checked := make(chan struct{})
	go func() { defer close(checked); c.keepChecking(ctx) }()
	defer func() { cancel(nil); <-checked }()
	c.send(ctx)
	if cause := context.Cause(ctx); errors.Is(cause, errSlow) {
		slog.Warn("live connection closed", "reason", cause)
	}
}

func (c *connection) awaitConnect(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, c.server.opts.PingTimeout)
	defer cancel()
	for {
		_, data, err := c.socket.Read(ctx)
		text := string(data)
		switch {
		case err != nil:
			return false
		case strings.HasPrefix(text, packetConnect+"/"):
			if c.write(ctx, wrongNamespace(text)) != nil {
				return false
			}
		case strings.HasPrefix(text, packetConnect):
			return true
		}
	}
}

// read ends when the client closes or does not answer a ping. Live events have no messages from the client.
func (c *connection) read(ctx context.Context) error {
	for {
		alive, cancel := context.WithTimeout(ctx, c.server.opts.PingInterval+c.server.opts.PingTimeout)
		_, data, err := c.socket.Read(alive)
		cancel()
		if err != nil {
			return err
		}
		switch text := string(data); {
		case text == packetClose || text == packetDisconnect:
			return context.Canceled
		case strings.HasPrefix(text, packetConnect+"/"):
			c.server.answer(c, wrongNamespace(text))
		}
	}
}

func wrongNamespace(request string) []byte {
	namespace, _, _ := strings.Cut(request[len(packetConnect):], ",")
	return append([]byte(packetConnectError+namespace+","), packet("", Refusal{Message: invalidNamespace})...)
}

func (c *connection) send(ctx context.Context) {
	ping := time.NewTicker(c.server.opts.PingInterval)
	defer ping.Stop()
	for {
		frame := []byte(packetPing)
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
		case frame = <-c.queue:
		}
		if c.write(ctx, frame) != nil {
			return
		}
		if string(frame) == packetDisconnect {
			_ = c.socket.Close(websocket.StatusNormalClosure, "")
			return
		}
	}
}

func (c *connection) write(ctx context.Context, frame []byte) error {
	ctx, cancel := context.WithTimeout(ctx, c.server.opts.WriteTimeout)
	defer cancel()
	return c.socket.Write(ctx, websocket.MessageText, frame)
}

// keepChecking does the sign-in again, because a session can expire and a user can lose a role.
func (c *connection) keepChecking(ctx context.Context) {
	ticker := time.NewTicker(c.server.opts.CheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		rooms, err := c.server.opts.SignIn(c.request)
		if _, refused := errors.AsType[*Refusal](err); refused {
			c.server.end(c)
			return
		}
		if err != nil {
			slog.Error("live sign-in check failed", "error", err)
			continue
		}
		c.server.join(c, withEveryone(rooms))
	}
}

func packet(kind string, v any) []byte {
	encoded, err := json.Marshal(v)
	if err != nil {
		slog.Error("live packet", "error", err)
		encoded = []byte("{}")
	}
	return append([]byte(kind), encoded...)
}
