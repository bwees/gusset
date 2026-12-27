package socketio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const (
	probe       = "probe"
	separator   = "\x1e" // between the packets of one body
	maxPoll     = 1 << 20
	upgradeTick = 100 * time.Millisecond
)

// isLast is a packet after which the server closes.
func isLast(frame []byte) bool {
	return string(frame) == packetDisconnect || bytes.HasPrefix(frame, []byte(packetConnectError+"{"))
}

// serveWebSocket has the turn. It returns after the hooks of the last rooms.
func (c *Connection) serveWebSocket(socket *websocket.Conn) {
	defer func() { <-c.done }()
	defer c.cancel()
	defer func() { _ = socket.CloseNow() }()
	go func() {
		defer c.cancel()
		for {
			_, data, err := socket.Read(c.ctx)
			if err != nil {
				return
			}
			c.receive(string(data))
		}
	}()
	for {
		select {
		case <-c.ctx.Done():
			return
		case frame := <-c.queue:
			if c.write(c.ctx, socket, frame) != nil {
				return
			}
			if isLast(frame) {
				_ = socket.Close(websocket.StatusNormalClosure, "")
				return
			}
		}
	}
}

// upgrade returns true when the client has the answer of its last poll.
func (c *Connection) upgrade(socket *websocket.Conn) bool {
	// It continues after the end of c. The official client stops its polls during an upgrade, and does not start them again when
	// the WebSocket closes too early: https://github.com/socketio/socket.io/blob/main/packages/engine.io-client/lib/socket.ts
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), c.server.opts.WriteTimeout)
	defer cancel()
	if _, data, err := socket.Read(ctx); err != nil || string(data) != packetPing+probe || c.write(c.ctx, socket, []byte(packetPong+probe)) != nil {
		return false
	}
	go func() { // answers the open poll, and the ones that the client sends before it reads the answer to its probe
		for ctx.Err() == nil {
			select {
			case c.noop <- struct{}{}:
				time.Sleep(upgradeTick)
			case <-ctx.Done():
			}
		}
	}()
	_, data, err := socket.Read(ctx)
	return err == nil && string(data) == packetUpgrade && c.turn.TryLock()
}

func (c *Connection) write(ctx context.Context, socket *websocket.Conn, frame []byte) error {
	ctx, cancel := context.WithTimeout(ctx, c.server.opts.WriteTimeout)
	defer cancel()
	err := socket.Write(ctx, websocket.MessageText, frame)
	// The library closes the socket at the deadline, also when the write ends without an error: https://github.com/coder/websocket/blob/v1.8.17/conn.go#L177
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		c.tooSlow()
	}
	return err
}

// poll answers with all packets that wait, or with the first one that comes.
func (c *Connection) poll(w http.ResponseWriter, r *http.Request) {
	if !c.turn.TryLock() {
		c.cancel()
		problem(w, http.StatusBadRequest, "two polls at the same time")
		return
	}
	id := r.URL.Query().Get("t")
	if id != "" && id == c.lastPoll {
		c.cancel() // a browser or a proxy repeats the request, so the packets of the first answer are lost
	}
	c.lastPoll = id
	var frame []byte
	select {
	case frame = <-c.queue:
	case <-c.noop:
		frame = []byte(packetNoop)
	case <-r.Context().Done():
	case <-c.ctx.Done():
	}
	if r.Context().Err() != nil || c.ctx.Err() != nil {
		c.cancel()
		c.turn.Unlock()
		_ = writePayload(w, []byte(packetClose))
		return
	}
	frames := [][]byte{frame}
	for size := len(frame); len(c.queue) > 0 && size < maxPoll && !isLast(frame); size += len(frame) {
		frame = <-c.queue
		frames = append(frames, frame)
	}
	c.turn.Unlock() // the next poll can arrive before this function returns
	control := http.NewResponseController(w)
	_ = control.SetWriteDeadline(time.Now().Add(c.server.opts.WriteTimeout))
	err := errors.Join(writePayload(w, bytes.Join(frames, []byte(separator))), control.Flush())
	_ = control.SetWriteDeadline(time.Time{})
	if errors.Is(err, os.ErrDeadlineExceeded) {
		c.tooSlow()
	}
	if isLast(frame) || err != nil {
		c.cancel()
	}
}

// accept takes the packets that a client sends with long-polling.
func (c *Connection) accept(w http.ResponseWriter, r *http.Request) {
	if !c.post.TryLock() {
		c.cancel()
		problem(w, http.StatusBadRequest, "two requests with packets at the same time")
		return
	}
	defer c.post.Unlock()
	control := http.NewResponseController(w)
	_ = control.SetReadDeadline(time.Now().Add(c.server.opts.WriteTimeout))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxClientPacket))
	_ = control.SetReadDeadline(time.Time{}) // a later timeout looks like a client that went away
	if err != nil {
		c.cancel()
		problem(w, http.StatusBadRequest, "the packets did not arrive, or they are too large")
		return
	}
	for text := range strings.SplitSeq(string(body), separator) {
		c.receive(text)
	}
	_ = writePayload(w, []byte("ok"))
}

func writePayload(w http.ResponseWriter, payload []byte) error {
	w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
	_, err := w.Write(payload)
	return err
}
