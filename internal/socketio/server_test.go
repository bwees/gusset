package socketio_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwees/gusset/internal/socketio"

	"github.com/coder/websocket"
)

const (
	socketPath = "/?EIO=4&transport=websocket"
	wait       = 5 * time.Second
	disconnect = "41"
)

// signIn uses the header "User" as the room.
func signIn(r *http.Request) ([]string, error) {
	switch user := r.Header.Get("User"); user {
	case "":
		return nil, &socketio.Refusal{Message: "sign in first"}
	case "broken":
		return nil, errors.New("no database")
	default:
		return []string{user, "session-of-" + user}, nil
	}
}

func start(t *testing.T, opts socketio.Options) (*socketio.Server, string) {
	t.Helper()
	if opts.SignIn == nil {
		opts.SignIn = signIn
	}
	s := socketio.New(opts)
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s, server.URL
}

type client struct {
	t *testing.T
	*websocket.Conn
}

func dial(t *testing.T, url string, header http.Header) (client, *http.Response) {
	t.Helper()
	conn, res, err := websocket.Dial(t.Context(), url+socketPath, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		return client{t: t}, res
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	conn.SetReadLimit(-1)
	return client{t, conn}, res
}

// connect returns after the "connect" packet, as the official client does.
func connect(t *testing.T, url, user string) client {
	t.Helper()
	c, res := dial(t, url, http.Header{"User": {user}})
	if c.Conn == nil {
		t.Fatalf("status %d", res.StatusCode)
	}
	if open := c.next(); !strings.HasPrefix(open, `0{"sid":`) {
		t.Fatalf("open packet %q", open)
	}
	c.write("40")
	if connected := c.next(); !strings.HasPrefix(connected, `40{"sid":`) {
		t.Fatalf("connect packet %q", connected)
	}
	return c
}

func (c client) write(packet string) {
	c.t.Helper()
	if err := c.Write(c.t.Context(), websocket.MessageText, []byte(packet)); err != nil {
		c.t.Fatal(err)
	}
}

// next is the next packet, or "closed".
func (c client) next() string {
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

func (c client) expect(packets ...string) {
	c.t.Helper()
	for _, want := range packets {
		if got := c.next(); got != want {
			c.t.Fatalf("got %.200q, want %q", got, want)
		}
	}
}

func send(t *testing.T, s *socketio.Server, event string, rooms ...string) {
	t.Helper()
	if err := s.Send(t.Context(), rooms, event, map[string]int{"n": 1}); err != nil {
		t.Fatal(err)
	}
}

func TestAnEventGoesOneTimeToEachConnectionOfItsRooms(t *testing.T) {
	t.Parallel()
	s, url := start(t, socketio.Options{})
	ann, bob := connect(t, url, "ann"), connect(t, url, "bob")
	send(t, s, "Private", "ann", "session-of-ann")
	send(t, s, "Public", socketio.Everyone)
	ann.expect(`42["Private",{"n":1}]`, `42["Public",{"n":1}]`)
	bob.expect(`42["Public",{"n":1}]`)
}

func TestARefusedClientGetsTheReason(t *testing.T) {
	t.Parallel()
	_, url := start(t, socketio.Options{})
	c, _ := dial(t, url, nil)
	c.next()
	c.write("40")
	c.expect(`44{"message":"sign in first"}`, "closed")
}

func TestStatusOfAConnectionThatCannotStart(t *testing.T) {
	t.Parallel()
	_, url := start(t, socketio.Options{Origins: []string{"https://photos.example.com"}})
	for name, test := range map[string]struct {
		header http.Header
		status int
	}{
		"sign-in is broken":  {http.Header{"User": {"broken"}}, http.StatusServiceUnavailable},
		"a different origin": {http.Header{"User": {"ann"}, "Origin": {"https://evil.example"}}, http.StatusForbidden},
		"a different scheme": {http.Header{"User": {"ann"}, "Origin": {"http://photos.example.com"}}, http.StatusForbidden},
		"an allowed origin":  {http.Header{"User": {"ann"}, "Origin": {"https://photos.example.com"}}, http.StatusSwitchingProtocols},
	} {
		if _, res := dial(t, url, test.header); res.StatusCode != test.status {
			t.Errorf("%s: status %d, want %d", name, res.StatusCode, test.status)
		}
	}
	if res, err := http.Get(url + "/?EIO=4&transport=polling"); err != nil || res.StatusCode != http.StatusBadRequest {
		t.Errorf("polling: %v %v", res.StatusCode, err)
	}
}

func TestDisconnectSendsTheEarlierEventsFirst(t *testing.T) {
	t.Parallel()
	s, url := start(t, socketio.Options{})
	c := connect(t, url, "ann")
	send(t, s, "Last", "ann")
	if err := s.Disconnect(t.Context(), []string{"session-of-ann"}); err != nil {
		t.Fatal(err)
	}
	c.expect(`42["Last",{"n":1}]`, disconnect, "closed")
}

func TestTheSignInRunsAgainWhileAClientIsConnected(t *testing.T) {
	t.Parallel()
	var step atomic.Int32
	s, url := start(t, socketio.Options{CheckInterval: 20 * time.Millisecond, SignIn: func(*http.Request) ([]string, error) {
		switch step.Load() {
		case 0:
			return []string{"admins"}, nil
		case 1:
			return []string{"users"}, nil
		case 2:
			return nil, errors.New("no database")
		default:
			return nil, &socketio.Refusal{Message: "expired"}
		}
	}})
	c := connect(t, url, "ann")
	step.Store(1)
	time.Sleep(100 * time.Millisecond)
	send(t, s, "Secret", "admins")
	send(t, s, "News", "users")
	c.expect(`42["News",{"n":1}]`)
	step.Store(2)
	time.Sleep(100 * time.Millisecond)
	send(t, s, "StillHere", "users")
	c.expect(`42["StillHere",{"n":1}]`)
	step.Store(3)
	c.expect(disconnect, "closed")
}

func TestASlowClientDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()
	s, url := start(t, socketio.Options{Queue: 4, WriteTimeout: time.Minute})
	connect(t, url, "slow")
	fast := connect(t, url, "fast")
	large := strings.Repeat("x", socketio.MaxEvent/2)
	for sent := 0; s.Connections() == 2; sent++ {
		if sent > 200 {
			t.Fatal("the slow client is still connected")
		}
		if err := s.Send(t.Context(), []string{socketio.Everyone}, "Large", large); err != nil {
			t.Fatal(err)
		}
		fast.expect(`42["Large","` + large + `"]`)
	}
}

func TestAClientThatDoesNotAnswerAPingIsClosed(t *testing.T) {
	t.Parallel()
	_, url := start(t, socketio.Options{PingInterval: 50 * time.Millisecond, PingTimeout: 50 * time.Millisecond})
	c := connect(t, url, "ann")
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

func (b *between) Broadcast(_ context.Context, message []byte) error { b.message(message); return nil }
func (b *between) Listen(message func([]byte), ready, lost func()) (func(), error) {
	b.message, b.ready, b.lost = message, ready, lost
	return func() {}, nil
}

func TestALostBroadcasterEndsEachConnection(t *testing.T) {
	t.Parallel()
	b := &between{}
	s, url := start(t, socketio.Options{Broadcaster: b})
	if _, err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	status := func() int { _, res := dial(t, url, http.Header{"User": {"ann"}}); return res.StatusCode }
	got := []int{status()}
	b.ready()
	c := connect(t, url, "ann")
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
