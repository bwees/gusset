package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/events"
	"github.com/bwees/gusset/internal/input"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/rooms"
	"github.com/bwees/gusset/internal/safe"
	"github.com/bwees/gusset/internal/socketio"
	"github.com/bwees/gusset/internal/tx"
)

const liveTopic = "live "

// Room is a group of connections, such as the open tabs of one user. The server decides who is in it.
type Room string

// Everyone is the room of all connections of an endpoint. The hooks do not run for it.
const Everyone Room = socketio.Everyone

// Transport is a way to connect.
type Transport string

const (
	WebSocket Transport = socketio.WebSocket
	Polling   Transport = socketio.Polling
)

// LiveRoute has the options of an endpoint for live events. Only Access is necessary.
type LiveRoute struct {
	// Access says who can connect: Public, SignedIn or Needs.
	Access Access
	// Transports are the permitted ones. By default, a client can use each one, and change from Polling to WebSocket.
	Transports []Transport
}

// LiveOptions changes the defaults of one live event.
type LiveOptions struct {
	// Name replaces the type name, for example to send a second version to an old mobile application.
	Name string
}

// LiveConfig changes the limits of live events. A zero value is the default.
type LiveConfig struct {
	// Queue is the number of events that wait for one slow client before its connection closes. The default is 256.
	Queue int
	// WriteTimeout is the time to write one event: 10 s.
	WriteTimeout time.Duration
	// PingInterval and PingTimeout find a client that is gone: 25 s and 20 s.
	PingInterval, PingTimeout time.Duration
	// CheckInterval is the time between two checks of the sign-in: 5 minutes.
	CheckInterval time.Duration
}

// Live is an endpoint for live events. Router.Live makes it.
type Live struct {
	*endpoints
	router    *Router
	route     LiveRoute
	path      string
	needsUser bool

	rooms       func(*http.Request, any) ([]Room, error)
	join, leave socketio.Hook
	messages    map[string]func(ctx context.Context, conn *socketio.Connection, data []byte) (any, error)
	sends       map[reflect.Type][]func(event any) (name string, data any)
	names       []string // of sends
	used        bool

	sockets *socketio.Server // after check
}

// endpoints has all Live of the application.
type endpoints struct {
	bus     *events.Bus
	counts  *rooms.Rooms
	between gusset.Broadcaster // nil means one process

	all    []*Live
	events map[string]reflect.Type
	errs   []error
}

// Live serves live events for the clients of Socket.IO. The path has /api in front, as for a route.
func (r *Router) Live(path string, route LiveRoute) *Live {
	l := &Live{endpoints: r.live, router: r, route: route, path: apiPrefix + path, messages: map[string]func(context.Context, *socketio.Connection, []byte) (any, error){}, sends: map[reflect.Type][]func(any) (string, any){}}
	l.all = append(l.all, l)
	if err := r.inputs.checkAccess(route.Access); err != nil {
		l.fail("%w", err)
	}
	for _, t := range route.Transports {
		if t != WebSocket && t != Polling {
			l.fail("unknown transport %q. Use web.WebSocket or web.Polling", t)
		}
	}
	// Live does the sign-in itself, because a client of Socket.IO cannot read a refused request.
	for _, pattern := range []string{"GET " + l.path, "POST " + l.path} {
		r.Handle(pattern, l, Route{Access: Public()})
		r.Handle(pattern+"/{$}", l, Route{Access: Public()}) // the official clients add a slash
	}
	return l
}

func (l *Live) fail(format string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf("live %s: %w", l.path, fmt.Errorf(format, args...)))
}

func (l *Live) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setLive(r)
	l.sockets.ServeHTTP(w, r)
}

// Connect returns the first rooms of a connection. U is the user, or a type from Inputs.Resolve that can also refuse the client.
func (l *Live) Connect[U any](rooms func(user U) []Room) {
	t := reflect.TypeFor[U]()
	resolve, ok := l.router.inputs.resolver(t)
	switch {
	case !ok:
		l.fail("Connect needs %s, and no RegisterInputs resolves it", t)
	case t == l.router.inputs.user && l.route.Access.kind == public:
		l.fail("the endpoint is public, so Connect has no %s. Use web.SignedIn", t)
	case l.rooms != nil:
		l.fail("Connect is called two times. Remove one")
	}
	l.rooms = func(r *http.Request, user any) (_ []Room, err error) {
		if t != l.router.inputs.user {
			if user, err = resolve(r.Context(), r); err != nil {
				return nil, err
			}
		}
		return rooms(user.(U)), nil
	}
}

// On calls fn for each event with this name from a client. The input has the same tags as the one of a route. The client gets
// the problem or null, and then the result. Other events for this client wait until fn returns.
func (l *Live) On[In, Out any](name string, fn func(ctx context.Context, c *Connection, in In) (Out, error)) {
	err := socketio.CheckName(name)
	if _, exists := l.messages[name]; exists {
		err = errors.New("it has two functions")
	}
	shape, wrong := l.router.inspect(reflect.TypeFor[In](), name+"Request", "", l.route.Access, l.router.document)
	if wrong == nil && shape.IsUpload() {
		wrong = errors.New("an event cannot have an upload")
	}
	if err := errors.Join(err, wrong); err != nil {
		l.fail("On %q: %w", name, err)
		return
	}
	l.needsUser = l.needsUser || shape.HasUser
	l.messages[name] = func(ctx context.Context, conn *socketio.Connection, data []byte) (any, error) {
		// The input is that of a route, so the JSON becomes the body of the connect request.
		r := conn.Request.Clone(ctx)
		r.Header.Set("Content-Type", input.JSON)
		r.Body = io.NopCloser(bytes.NewReader(data))
		var in In
		if err := shape.Read(nil, r, conn.User, defaultMaxBody, 0, &in); err != nil {
			return nil, err
		}
		return fn(ctx, &Connection{l, conn}, in)
	}
}

// OnJoinRoom calls fn when a connection joins a room, before its first event. An error refuses the room. UserOf has the user.
func (l *Live) OnJoinRoom(fn func(ctx context.Context, room Room) error) { l.hook(&l.join, fn) }

// OnLeaveRoom calls fn after a connection leaves a room, also when the client is gone.
func (l *Live) OnLeaveRoom(fn func(ctx context.Context, room Room) error) { l.hook(&l.leave, fn) }

func (l *Live) hook(hook *socketio.Hook, fn func(context.Context, Room) error) {
	if *hook != nil {
		l.fail("OnJoinRoom or OnLeaveRoom is called two times. Remove one")
	}
	*hook = func(ctx context.Context, c *socketio.Connection, room string) error {
		return safe.Call(func() error { return fn(context.WithValue(ctx, userKey{}, c.User), Room(room)) })
	}
}

// Send gives each published E to the rooms, as the JSON of D. No rooms means nobody. The name of the event is the name of E
// without its package.
func (l *Live) Send[E, D any](message func(E) ([]Room, D), options ...LiveOptions) {
	t := reflect.TypeFor[E]()
	name := t.Name()
	if len(options) > 0 {
		name = cmp.Or(options[0].Name, name)
	}
	if err := socketio.CheckName(name); err != nil {
		l.fail("%w", err)
	}
	if l.events[name] != nil {
		l.fail("two live events have the name %q. Give one a Name in web.LiveOptions", name)
	}
	l.events[name] = reflect.TypeFor[D]()
	l.names = append(l.names, name)
	l.sends[t] = append(l.sends[t], func(event any) (string, any) { _, data := message(event.(E)); return name, data })
	l.handle(func(ctx context.Context, e E) error {
		rooms, data := message(e)
		return l.sockets.Send(ctx, texts(rooms), name, data)
	})
}

// Disconnect ends the connections in the rooms after each published E, such as the end of a session.
func (l *Live) Disconnect[E any](rooms func(E) []Room) {
	l.handle(func(ctx context.Context, e E) error { return l.sockets.Disconnect(ctx, texts(rooms(e))) })
}

// handle binds fn as a normal event handler. A Broadcaster waits for the commit itself. Without one, fn waits.
func (l *Live) handle[E any](fn func(context.Context, E) error) {
	l.used = true
	l.bus.Handle(reflect.TypeFor[E](), func(ctx context.Context, event any) error {
		if l.between != nil {
			return fn(ctx, event.(E))
		}
		tx.AfterCommit(ctx, func() {
			if err := safe.Call(func() error { return fn(tx.Detach(ctx), event.(E)) }); err != nil {
				slog.ErrorContext(ctx, "live event failed", "error", err)
			}
		})
		return nil
	})
}

// Connection is the client that sent an event. Use it only until the function of On returns.
type Connection struct {
	live *Live
	conn *socketio.Connection
}

// SetRooms replaces the rooms that this client got from SetRooms before. The rooms from Connect stay. After an error of
// OnJoinRoom, the rooms are as before.
func (c *Connection) SetRooms(ctx context.Context, rooms ...Room) error {
	return c.conn.SetRooms(ctx, texts(rooms))
}

// Send gives events to this client only, with the data and the names from Live.Send.
func (c *Connection) Send(events ...any) error {
	for _, event := range events {
		sends := c.live.sends[reflect.TypeOf(event)]
		if len(sends) == 0 {
			return fmt.Errorf("the endpoint %s does not call Send for %T", c.live.path, event)
		}
		for _, send := range sends {
			if err := c.conn.Send(send(event)); err != nil {
				return err
			}
		}
	}
	return nil
}

// receive calls the function of On.
func (l *Live) receive(ctx context.Context, conn *socketio.Connection, name string, data jsontext.Value) []any {
	ctx = context.WithValue(ctx, userKey{}, conn.User)
	var out jsontext.Value
	err := safe.Call(func() error {
		fn, ok := l.messages[name]
		if !ok {
			return errNoRoute.with("there is no live event %s", name)
		}
		result, err := fn(ctx, conn, data)
		if err != nil {
			return err
		}
		out, err = json.Marshal(result)
		return err
	})
	if err == nil {
		return []any{nil, out}
	}
	p := ProblemOf(ctx, err)
	p.log(ctx, "live event of a client failed", err, "event", name)
	return []any{p}
}

func texts[T ~string](list []T) []string {
	out := make([]string, len(list))
	for i, text := range list {
		out[i] = string(text)
	}
	return out
}

func (e *endpoints) check(c LiveConfig, only jobs.Work) error {
	for _, l := range e.all {
		if l.used && only != "" && e.between == nil {
			l.fail("Only is %q, and live events must reach the browsers of all processes. Add broadcast.Postgres()", only)
		}
		options := socketio.Options{
			SignIn: l.signIn, Join: l.join, Leave: l.leave, Message: l.receive, Transports: texts(l.route.Transports),
			Broadcaster: e.between, Topic: liveTopic + l.path,
			Queue: c.Queue, WriteTimeout: c.WriteTimeout, PingInterval: c.PingInterval, PingTimeout: c.PingTimeout, CheckInterval: c.CheckInterval,
		}
		l.sockets = socketio.New(options)
		e.counts.Sources = append(e.counts.Sources, l.sockets)
	}
	return errors.Join(e.errs...)
}

// signIn runs also in a goroutine of the connection, where a panic ends the process.
func (l *Live) signIn(r *http.Request) (user any, rooms []string, err error) {
	err = safe.Call(func() (err error) {
		if user, err = l.router.inputs.admit(r, l.route.Access, l.needsUser); err != nil || l.rooms == nil {
			return err
		}
		found, err := l.rooms(r, user)
		rooms = texts(found)
		return err
	})
	if _, ok := errors.AsType[*apperr.Error](err); ok {
		p := ProblemOf(r.Context(), err)
		p.log(r.Context(), "live sign-in failed", err, routeAttr(r))
		return nil, nil, &socketio.Refusal{Message: p.Detail, Data: p}
	}
	return user, rooms, err
}

func (e *endpoints) start() {
	for _, l := range e.all {
		l.sockets.Listen()
	}
}

func (e *endpoints) stop(ctx context.Context) error {
	var errs []error
	for _, l := range e.all {
		errs = append(errs, l.sockets.Close(ctx))
	}
	return errors.Join(errs...)
}
