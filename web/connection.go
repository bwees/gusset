package web

import (
	"errors"
	"io"
	"io/fs"
	"math"
	"net"
	"os"
	"sync"
	"syscall"
	"time"
)

// maxPart is what a slow client must read in the WriteTimeout. Without a minimum, one byte at a time keeps the connection open.
const maxPart = 64 << 10

type listener struct {
	*net.TCPListener
	readTimeout, writeTimeout time.Duration
}

func (l *listener) Accept() (net.Conn, error) {
	c, err := l.AcceptTCP()
	if err != nil {
		return nil, err
	}
	return &connection{
		TCPConn: c,
		reading: idleLimit{timeout: l.readTimeout, set: c.SetReadDeadline},
		writing: idleLimit{timeout: l.writeTimeout, set: c.SetWriteDeadline},
	}, nil
}

// connection stops a client that hangs. The limits of http.Server are for a complete request, and thus stop a long download too.
type connection struct {
	*net.TCPConn
	reading, writing idleLimit
}

// idleLimit starts again with each part, but not while net/http or a handler has set its own deadline.
type idleLimit struct {
	timeout time.Duration
	set     func(time.Time) error
	mu      sync.Mutex
	own     bool
}

func (l *idleLimit) replace(deadline time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.own = !deadline.IsZero()
	return l.set(deadline)
}

func (l *idleLimit) restart() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.timeout > 0 && !l.own {
		_ = l.set(time.Now().Add(l.timeout))
	}
}

// keep prevents a second wait, because net/http tries to read the rest of a body again after an error.
func (l *idleLimit) keep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.own = true
}

func (c *connection) SetReadDeadline(t time.Time) error  { return c.reading.replace(t) }
func (c *connection) SetWriteDeadline(t time.Time) error { return c.writing.replace(t) }

func (c *connection) Read(p []byte) (int, error) {
	if len(p) > 1 { // with one byte, net/http only finds out if the client goes away while a handler works
		c.reading.restart()
	}
	n, err := c.TCPConn.Read(p)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		c.reading.keep()
	}
	return n, err
}

func (c *connection) Write(p []byte) (sent int, err error) {
	for first := true; first || sent < len(p) && err == nil; first = false {
		c.writing.restart()
		var n int
		n, err = c.TCPConn.Write(p[sent:min(len(p), sent+maxPart)])
		sent += n
	}
	return sent, err
}

// ReadFrom keeps the fast way to send a file. Another source can be slow, and that time is not the time of the client.
func (c *connection) ReadFrom(src io.Reader) (sent int64, err error) {
	all, ok := src.(*io.LimitedReader)
	if !ok {
		all = &io.LimitedReader{R: src, N: math.MaxInt64}
	}
	if !isFile(all.R) {
		return io.Copy(struct{ io.Writer }{c}, src)
	}
	for all.N > 0 && err == nil {
		c.writing.restart()
		part := &io.LimitedReader{R: all.R, N: min(all.N, maxPart)} // the fast way does not accept one in another one
		var n int64
		n, err = c.TCPConn.ReadFrom(part)
		sent, all.N = sent+n, all.N-n
		if part.N > 0 {
			break // src has no more
		}
	}
	return sent, err
}

func isFile(src io.Reader) bool {
	file, ok := src.(interface {
		syscall.Conn // only a file of the system, because its data does not need time
		Stat() (fs.FileInfo, error)
	})
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode().IsRegular()
}

// release is for a WebSocket, which can be quiet and has its own limits.
func (c *connection) release() { c.reading.timeout, c.writing.timeout = 0, 0 }
