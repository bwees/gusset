package socketio_test

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bwees/gusset/internal/socketio"

	"github.com/coder/websocket"
)

const (
	socketURL  = "http://example.com/?EIO=4&transport=websocket"
	pollingURL = "http://example.com/?EIO=4&transport=polling"
	wait       = 5 * time.Second
	disconnect = "41"
)

// signIn uses the header "User" as the room.
func signIn(r *http.Request) (any, []string, error) {
	switch user := r.Header.Get("User"); user {
	case "":
		return nil, nil, &socketio.Refusal{Message: "sign in first"}
	case "broken":
		return nil, nil, errors.New("no database")
	default:
		return user, []string{user, "session-of-" + user}, nil
	}
}

func start(t *testing.T, opts socketio.Options) (*socketio.Server, *httptest.Server) {
	t.Helper()
	if opts.SignIn == nil {
		opts.SignIn = signIn
	}
	s := socketio.New(opts)
	server := httptest.NewTestServer(t, s)
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s, server
}

// wire is a transport of a client. next is the next packet, or "closed".
type wire interface {
	write(packet string)
	next() string
}

type client struct {
	t *testing.T
	wire
}

type webSocket struct {
	t *testing.T
	*websocket.Conn
}

func dial(t *testing.T, server *httptest.Server, url string, header http.Header) (webSocket, *http.Response) {
	t.Helper()
	conn, res, err := websocket.Dial(t.Context(), url, &websocket.DialOptions{HTTPClient: server.Client(), HTTPHeader: header})
	if err != nil {
		return webSocket{t: t}, res
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	conn.SetReadLimit(-1)
	return webSocket{t, conn}, res
}

func (c webSocket) write(packet string) {
	if err := c.Write(c.t.Context(), websocket.MessageText, []byte(packet)); err != nil {
		c.t.Fatal(err)
	}
}

func (c webSocket) next() string {
	ctx, cancel := context.WithTimeout(c.t.Context(), wait)
	defer cancel()
	_, data, err := c.Read(ctx)
	if ctx.Err() != nil {
		c.t.Fatal("no packet")
	}
	if err != nil {
		return "closed"
	}
	return string(data)
}

type polling struct {
	t       *testing.T
	server  *httptest.Server
	url     string // with the sid after the first packet
	header  http.Header
	packets []string
}

func (c *polling) call(method, body, query string) (int, string) {
	r, _ := http.NewRequestWithContext(c.t.Context(), method, c.url+query, strings.NewReader(body))
	r.Header = c.header
	res, err := c.server.Client().Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	text, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(text)
}

func (c *polling) write(packet string) {
	if status, text := c.call(http.MethodPost, packet, ""); status != http.StatusOK {
		c.t.Fatal(status, text)
	}
}

func (c *polling) next() string {
	if len(c.packets) == 0 {
		status, text := c.call(http.MethodGet, "", "")
		if status != http.StatusOK || text == "1" {
			return "closed"
		}
		c.packets = strings.Split(text, "\x1e")
	}
	packet := c.packets[0]
	c.packets = c.packets[1:]
	return packet
}

// open returns after the open packet.
func open(t *testing.T, server *httptest.Server, transport, user string) client {
	t.Helper()
	header := http.Header{}
	if user != "" {
		header.Set("User", user)
	}
	c := client{t: t}
	if transport == socketio.Polling {
		p := &polling{t: t, server: server, url: pollingURL, header: header}
		c.wire = p
		opened := c.next()
		_, sid, _ := strings.Cut(opened, `"sid":"`)
		sid, _, _ = strings.Cut(sid, `"`)
		p.url += "&sid=" + sid
		return c
	}
	socket, res := dial(t, server, socketURL, header)
	if socket.Conn == nil {
		t.Fatalf("status %d", res.StatusCode)
	}
	c.wire = socket
	c.next()
	return c
}

// connect returns after the "connect" packet, as the official client does.
func connect(t *testing.T, server *httptest.Server, transport, user string) client {
	t.Helper()
	c := open(t, server, transport, user)
	c.write("40")
	if connected := c.next(); !strings.HasPrefix(connected, `40{"sid":`) {
		t.Fatalf("connect packet %q", connected)
	}
	return c
}

func (c client) expect(packets ...string) {
	c.t.Helper()
	for _, want := range packets {
		if got := c.next(); got != want {
			c.t.Fatalf("got %.200q, want %q", got, want)
		}
	}
}

// onEach runs a test with each transport.
func onEach(t *testing.T, test func(t *testing.T, transport string)) {
	t.Parallel()
	for _, transport := range []string{socketio.WebSocket, socketio.Polling} {
		t.Run(transport, func(t *testing.T) { t.Parallel(); test(t, transport) })
	}
}

func send(t *testing.T, s *socketio.Server, event string, rooms ...string) {
	t.Helper()
	if err := s.Send(t.Context(), rooms, event, map[string]int{"n": 1}); err != nil {
		t.Fatal(err)
	}
}

func TestAnEventGoesOneTimeToEachConnectionOfItsRooms(t *testing.T) {
	onEach(t, func(t *testing.T, transport string) {
		s, server := start(t, socketio.Options{})
		ann, bob := connect(t, server, transport, "ann"), connect(t, server, transport, "bob")
		send(t, s, "Private", "ann", "session-of-ann")
		send(t, s, "Public", socketio.Everyone)
		ann.expect(`42["Private",{"n":1}]`, `42["Public",{"n":1}]`)
		bob.expect(`42["Public",{"n":1}]`)
	})
}

func TestARefusedClientGetsTheReason(t *testing.T) {
	onEach(t, func(t *testing.T, transport string) {
		_, server := start(t, socketio.Options{})
		c := open(t, server, transport, "")
		c.write("40")
		c.expect(`44{"message":"sign in first"}`, "closed")
	})
}

func TestStatusOfAConnectionThatCannotStart(t *testing.T) {
	t.Parallel()
	_, server := start(t, socketio.Options{Transports: []string{socketio.WebSocket}})
	for name, test := range map[string]struct {
		header http.Header
		status int
	}{
		"sign-in is broken": {http.Header{"User": {"broken"}}, http.StatusServiceUnavailable},
		"a page":            {http.Header{"User": {"ann"}, "Origin": {"https://photos.example.com"}}, http.StatusSwitchingProtocols},
	} {
		if _, res := dial(t, server, socketURL, test.header); res.StatusCode != test.status {
			t.Errorf("%s: status %d, want %d", name, res.StatusCode, test.status)
		}
	}
	_, onlyPolling := start(t, socketio.Options{Transports: []string{socketio.Polling}})
	for url, server := range map[string]*httptest.Server{pollingURL: server, socketURL: onlyPolling, pollingURL + "&sid=unknown": onlyPolling} {
		if res, err := server.Client().Get(url); err != nil || res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %v %v", url, res.StatusCode, err)
		}
	}
	c := connect(t, onlyPolling, socketio.Polling, "ann").wire.(*polling)
	if status, _ := c.call(http.MethodHead, "", ""); status != http.StatusBadRequest {
		t.Errorf("HEAD: %d", status)
	}
}

func TestDisconnectSendsTheEarlierEventsFirst(t *testing.T) {
	onEach(t, func(t *testing.T, transport string) {
		s, server := start(t, socketio.Options{})
		c := connect(t, server, transport, "ann")
		send(t, s, "Last", "ann")
		if err := s.Disconnect(t.Context(), []string{"session-of-ann"}); err != nil {
			t.Fatal(err)
		}
		c.expect(`42["Last",{"n":1}]`, disconnect, "closed")
	})
}

// hooks has a line for each call.
func hooks(opts socketio.Options) (socketio.Options, chan string) {
	lines := make(chan string, 100)
	line := func(name string) socketio.Hook {
		return func(ctx context.Context, c *socketio.Connection, room string) error {
			lines <- fmt.Sprint(name, " ", c.User, " ", room)
			if room == "locked" {
				return errors.New("locked")
			}
			return ctx.Err()
		}
	}
	opts.Join, opts.Leave = line("join"), line("leave")
	return opts, lines
}

func wantLines(t *testing.T, lines chan string, want ...string) {
	t.Helper()
	for _, line := range want {
		select {
		case got := <-lines:
			if got != line {
				t.Fatalf("got %q, want %q", got, line)
			}
		case <-time.After(wait):
			t.Fatalf("no line %q", line)
		}
	}
	if len(lines) > 0 {
		t.Fatalf("one more line %q", <-lines)
	}
}

func TestAFunctionCanDisconnectItsClient(t *testing.T) {
	onEach(t, func(t *testing.T, transport string) {
		var s *socketio.Server
		s, server := start(t, socketio.Options{Queue: 3, Message: func(ctx context.Context, _ *socketio.Connection, _ string, _ jsontext.Value) []any {
			err := errors.Join(s.Send(ctx, []string{"ann"}, "Last", 1), s.Disconnect(ctx, []string{"ann"}))
			for range 3 {
				err = errors.Join(err, s.Send(ctx, []string{"ann"}, "Late", 1))
			}
			return []any{err == nil}
		}})
		c := connect(t, server, transport, "ann")
		c.write(`421["End"]`)
		c.expect(`431[true]`, `42["Last",1]`, disconnect, "closed")
	})
}

func TestTheSignInRunsAgainWhileAClientIsConnected(t *testing.T) {
	t.Parallel()
	var step atomic.Int32
	opts, lines := hooks(socketio.Options{CheckInterval: 20 * time.Millisecond, SignIn: func(*http.Request) (any, []string, error) {
		switch step.Load() {
		case 0:
			return "ann", []string{"admins", "users"}, nil
		case 1:
			return "ann", []string{"users"}, nil
		case 2:
			return nil, nil, errors.New("no database")
		default:
			return nil, nil, &socketio.Refusal{Message: "expired"}
		}
	}})
	s, server := start(t, opts)
	c := connect(t, server, socketio.WebSocket, "ann")
	time.Sleep(100 * time.Millisecond)
	wantLines(t, lines, "join ann admins", "join ann users")
	step.Store(1)
	wantLines(t, lines, "leave ann admins")
	send(t, s, "Secret", "admins")
	send(t, s, "News", "users")
	c.expect(`42["News",{"n":1}]`)
	step.Store(2)
	time.Sleep(100 * time.Millisecond)
	send(t, s, "StillHere", "users")
	c.expect(`42["StillHere",{"n":1}]`)
	step.Store(3)
	c.expect(disconnect, "closed")
	wantLines(t, lines, "leave ann users")
}

// chooses lets a client select a room. The answer has the event that arrives while the function runs behind it.
func chooses(s **socketio.Server) func(context.Context, *socketio.Connection, string, jsontext.Value) []any {
	return func(ctx context.Context, c *socketio.Connection, _ string, data jsontext.Value) []any {
		room := strings.Trim(string(data), `"`)
		if err := c.SetRooms(ctx, []string{room}); err != nil {
			return []any{err.Error()}
		}
		return []any{nil, errors.Join((*s).Send(ctx, []string{room}, "New", 2), c.Send("First", 1)) == nil}
	}
}

func TestAClientChangesItsRoom(t *testing.T) {
	onEach(t, func(t *testing.T, transport string) {
		var s *socketio.Server
		opts, lines := hooks(socketio.Options{Message: chooses(&s)})
		s, server := start(t, opts)
		c := connect(t, server, transport, "ann")
		wantLines(t, lines, "join ann ann", "join ann session-of-ann")
		c.write(`421["Choose","one"]`)
		c.expect(`42["First",1]`, `431[null,true]`, `42["New",2]`)
		wantLines(t, lines, "join ann one")
		c.write(`42["Choose","two"]`)
		c.expect(`42["First",1]`, `42["New",2]`)
		wantLines(t, lines, "join ann two", "leave ann one")
		c.write(`422["Choose","locked"]`)
		c.expect(`432["locked"]`)
		wantLines(t, lines, "join ann locked")
		if got := s.Occupied(); !maps.Equal(got, map[string]int{"ann": 1, "session-of-ann": 1, "two": 1}) {
			t.Errorf("rooms %v", got)
		}
		c.write("41")
		wantLines(t, lines, "leave ann ann", "leave ann session-of-ann", "leave ann two")
		if got := s.Occupied(); len(got) != 0 {
			t.Errorf("rooms after the end %v", got)
		}
	})
}

func TestTheEventsOfARoomBeginAfterTheJoinHook(t *testing.T) {
	t.Parallel()
	var s *socketio.Server
	refuses := true
	s, server := start(t, socketio.Options{
		Join: func(ctx context.Context, _ *socketio.Connection, room string) error {
			if room != "locked" || !refuses {
				return nil
			}
			refuses = false
			return errors.Join(errors.New("locked"), s.Send(ctx, []string{"locked"}, "Secret", 1), s.Send(ctx, []string{"ann", "locked"}, "Own", 1))
		},
		Message: func(ctx context.Context, c *socketio.Connection, _ string, _ jsontext.Value) []any {
			refused, joined := c.SetRooms(ctx, []string{"locked"}), c.SetRooms(ctx, []string{"locked"})
			return []any{refused != nil, errors.Join(joined, s.Send(ctx, []string{"locked"}, "Early", 1), c.SetRooms(ctx, nil)) == nil}
		},
	})
	c := connect(t, server, socketio.WebSocket, "ann")
	c.write(`421["Choose"]`)
	c.expect(`431[true,true]`, `42["Own",1]`, `42["Early",1]`)
}

func TestNoEventOfAClientRunsAfterADisconnect(t *testing.T) {
	t.Parallel()
	opts, lines := hooks(socketio.Options{Message: func(context.Context, *socketio.Connection, string, jsontext.Value) []any {
		t.Error("the function runs")
		return nil
	}})
	s, server := start(t, opts)
	c := connect(t, server, socketio.Polling, "ann")
	if err := s.Disconnect(t.Context(), []string{"ann"}); err != nil {
		t.Fatal(err)
	}
	wantLines(t, lines, "join ann ann", "join ann session-of-ann", "leave ann ann", "leave ann session-of-ann")
	c.write(`42["Late",1]`)
	c.expect(disconnect, "closed")
}

func TestAClientMustConnectInTime(t *testing.T) {
	t.Parallel()
	_, server := start(t, socketio.Options{PingInterval: 50 * time.Millisecond, PingTimeout: 50 * time.Millisecond})
	c := open(t, server, socketio.WebSocket, "ann")
	for c.next() != "closed" {
		_ = c.wire.(webSocket).Write(t.Context(), websocket.MessageText, []byte("3"))
	}
}

func TestOneUpgradeForEachConnection(t *testing.T) {
	t.Parallel()
	s, server := start(t, socketio.Options{Queue: 1})
	c := connect(t, server, socketio.Polling, "ann")
	upgrade := func() client {
		socket, _ := dial(t, server, strings.Replace(c.wire.(*polling).url, "=polling", "=websocket", 1), nil)
		socket.write("2probe")
		client{t, socket}.expect("3probe")
		time.Sleep(150 * time.Millisecond) // the server repeats its packet for an open poll
		socket.write("5")
		return client{t, socket}
	}
	first, second := upgrade(), upgrade()
	second.expect("closed")
	send(t, s, "Still", "ann")
	first.expect(`42["Still",{"n":1}]`)
}

func TestAnErrorOfTheJoinHookClosesANewConnection(t *testing.T) {
	t.Parallel()
	opts, lines := hooks(socketio.Options{})
	_, server := start(t, opts)
	c := open(t, server, socketio.WebSocket, "locked")
	c.write("40")
	c.expect("closed")
	wantLines(t, lines, "join locked locked")
}

func TestTheServerCloses(t *testing.T) {
	onEach(t, func(t *testing.T, transport string) {
		opts, lines := hooks(socketio.Options{})
		s, server := start(t, opts)
		c := connect(t, server, transport, "ann")
		if err := s.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		wantLines(t, lines, "join ann ann", "join ann session-of-ann", "leave ann ann", "leave ann session-of-ann")
		c.expect("closed")
	})
}

func TestAWebSocketGetsTheOpenPacketWhenTheServerCloses(t *testing.T) {
	t.Parallel()
	s := socketio.New(socketio.Options{SignIn: signIn})
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.ServeHTTP(closing{w, s}, r) }))
	socket, _ := dial(t, server, socketURL, http.Header{"User": {"ann"}})
	if opened := socket.next(); !strings.HasPrefix(opened, "0{") {
		t.Fatalf("open packet %q", opened)
	}
	client{t, socket}.expect("closed")
}

// closing closes the server during the handshake of a WebSocket.
type closing struct {
	http.ResponseWriter
	server *socketio.Server
}

func (c closing) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	_ = c.server.Close(context.Background())
	return http.NewResponseController(c.ResponseWriter).Hijack()
}

func TestASlowClientDoesNotStopTheOthers(t *testing.T) {
	onEach(t, func(t *testing.T, transport string) {
		var slow atomic.Int32
		opts, lines := hooks(socketio.Options{Queue: 4, WriteTimeout: time.Minute, OnSlow: func() { slow.Add(1) }})
		s, server := start(t, opts)
		server.Start() // a real network, because the one in memory has no limit for its buffers
		connect(t, server, transport, "slow")
		wantLines(t, lines, "join slow session-of-slow", "join slow slow")
		fast := connect(t, server, transport, "fast")
		large := strings.Repeat("x", socketio.MaxEvent/2)
		for sent := 0; s.Connections(socketio.Everyone) == 2; sent++ {
			if sent > 200 {
				t.Fatal("the slow client is still connected")
			}
			if err := s.Send(t.Context(), []string{socketio.Everyone}, "Large", large); err != nil {
				t.Fatal(err)
			}
			fast.expect(`42["Large","` + large + `"]`)
		}
		wantLines(t, lines, "join fast fast", "join fast session-of-fast", "leave slow session-of-slow", "leave slow slow")
		if got := slow.Load(); got != 1 {
			t.Errorf("%d slow clients, want 1", got)
		}
	})
}

func TestAClientThatDoesNotReadInTimeIsSlow(t *testing.T) {
	onEach(t, func(t *testing.T, transport string) {
		slow := make(chan struct{}, 2)
		s, server := start(t, socketio.Options{WriteTimeout: 50 * time.Millisecond, OnSlow: func() { slow <- struct{}{} }})
		server.Start() // a real network, because the one in memory has no limit for its buffers
		c := connect(t, server, transport, "ann")
		for range 100 { // more than the buffers of the network, and less than the queue
			if err := s.Send(t.Context(), []string{"ann"}, "Large", strings.Repeat("x", socketio.MaxEvent/2)); err != nil {
				t.Fatal(err)
			}
		}
		if c, ok := c.wire.(*polling); ok {
			fill := func() {
				for range 300 { // more than the queue
					send(t, s, "Small", "ann")
				}
			}
			s.ServeHTTP(stuck{httptest.NewRecorder(), fill}, httptest.NewRequestWithContext(t.Context(), http.MethodGet, c.url, nil))
		}
		select {
		case <-slow:
		case <-time.After(wait):
			t.Error("the client is not slow")
		}
		if err := s.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(slow) != 0 {
			t.Error("one connection counts two times")
		}
	})
}

// stuck is the response to a client that does not read.
type stuck struct {
	*httptest.ResponseRecorder
	duringWrite func()
}

func (s stuck) Write([]byte) (int, error)      { s.duringWrite(); return 0, os.ErrDeadlineExceeded }
func (stuck) SetWriteDeadline(time.Time) error { return nil }

func TestAClientIsSlowWhenAWriteEndsAfterItsTime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var slow atomic.Int32
		s := socketio.New(socketio.Options{SignIn: signIn, WriteTimeout: writeDelay / 2, OnSlow: func() { slow.Add(1) }})
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.ServeHTTP(late{w}, r) }))
		dial(t, server, socketURL, http.Header{"User": {"ann"}})
		time.Sleep(2 * writeDelay)
		if err := s.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := slow.Load(); got != 1 {
			t.Errorf("%d slow clients, want 1", got)
		}
	})
}

const writeDelay = 2 * time.Second

// late takes the data of a WebSocket after writeDelay, without an error.
type late struct{ http.ResponseWriter }

func (l late) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buffer, err := http.NewResponseController(l.ResponseWriter).Hijack()
	return conn, bufio.NewReadWriter(buffer.Reader, bufio.NewWriter(lateWriter{})), err
}

type lateWriter struct{}

func (lateWriter) Write(data []byte) (int, error) { time.Sleep(writeDelay); return len(data), nil }

func TestAClientThatDoesNotAnswerAPingIsClosed(t *testing.T) {
	onEach(t, func(t *testing.T, transport string) {
		synctest.Test(t, func(t *testing.T) {
			_, server := start(t, socketio.Options{PingInterval: time.Second, PingTimeout: time.Second})
			c := connect(t, server, transport, "ann")
			for range 5 {
				c.expect("2")
				c.write("3")
			}
			c.expect("2")
			for packet := "2"; packet != "closed"; packet = c.next() {
				if packet != "2" {
					t.Fatal(packet)
				}
			}
		})
	})
}

func TestARepeatedPollEndsTheConnection(t *testing.T) {
	t.Parallel()
	s, server := start(t, socketio.Options{})
	c := connect(t, server, socketio.Polling, "ann").wire.(*polling)
	send(t, s, "Lost", "ann")
	c.call(http.MethodGet, "", "&t=1")
	send(t, s, "Later", "ann")
	if _, text := c.call(http.MethodGet, "", "&t=1"); text != "1" {
		t.Errorf("got %q, and one event is missing", text)
	}
}

func TestAnEventThatNoClientCanReceiveIsAnError(t *testing.T) {
	t.Parallel()
	s, _ := start(t, socketio.Options{})
	if err := s.Send(t.Context(), []string{"ann"}, "Large", strings.Repeat("x", socketio.MaxEvent)); err == nil {
		t.Error("no error for a large event")
	}
	if err := s.Send(t.Context(), []string{"ann"}, "disconnect", nil); err == nil {
		t.Error("no error for a reserved name")
	}
}

// between is a Broadcaster that a test controls.
type between struct {
	message     func([]byte)
	ready, lost func()
}

func (b *between) Broadcast(_ context.Context, _ string, message []byte) error {
	b.message(message)
	return nil
}

func (b *between) Listen(_ string, message func([]byte), ready, lost func()) func() {
	b.message, b.ready, b.lost = message, ready, lost
	return func() {}
}

func TestALostBroadcasterEndsEachConnection(t *testing.T) {
	t.Parallel()
	b := &between{}
	s, server := start(t, socketio.Options{Broadcaster: b})
	s.Listen()
	status := func() int { _, res := dial(t, server, socketURL, http.Header{"User": {"ann"}}); return res.StatusCode }
	got := []int{status()}
	b.ready()
	c := connect(t, server, socketio.WebSocket, "ann")
	send(t, s, "First", "ann")
	c.expect(`42["First",{"n":1}]`)
	b.lost()
	c.expect("closed")
	got = append(got, status())
	b.ready()
	if got = append(got, status()); !slices.Equal(got, []int{503, 503, 101}) {
		t.Errorf("status %v", got)
	}
}
