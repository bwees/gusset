package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/events"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/safe"
	"github.com/bwees/gusset/internal/socketio"
	"github.com/bwees/gusset/internal/tx"
)

const (
	// livePath ends with a slash, because the official clients add it.
	livePath  = apiPrefix + "/socket.io/"
	liveTopic = "live"
)

// Room is a group of connections, such as the open tabs of one user. The server decides who is in it.
type Room string

// Everyone is the room of all signed-in connections.
const Everyone Room = socketio.Everyone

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

// Live says who can connect, and which events go to browsers. A component gets it in RegisterLive.
type Live struct {
	inputs  *Inputs
	bus     *events.Bus
	between gusset.Broadcaster // nil means one process
	origins []string

	rooms  func(*http.Request) ([]Room, error)
	events map[string]reflect.Type
	used   bool
	errs   []error

	sockets *socketio.Server // after check
	leave   func()
}

func newLive(inputs *Inputs, bus *events.Bus) *Live {
	return &Live{inputs: inputs, bus: bus, events: map[string]reflect.Type{}, leave: func() {}}
}

func (l *Live) isUsed() bool { return l.rooms != nil }

func (l *Live) connections() int {
	if l.sockets == nil {
		return 0
	}
	return l.sockets.Connections()
}

// Connect signs a connection in and returns its rooms. U is a type from RegisterInputs, so the rule is that of a route.
func (l *Live) Connect[U any](rooms func(user U) []Room) {
	t := reflect.TypeFor[U]()
	resolve, ok := l.inputs.resolver(t)
	if !ok {
		l.errs = append(l.errs, fmt.Errorf("live Connect needs %s, and no RegisterInputs resolves it", t))
	}
	if l.rooms != nil {
		l.errs = append(l.errs, errors.New("two controllers call live Connect. Remove one"))
	}
	l.rooms = func(r *http.Request) ([]Room, error) {
		user, err := resolve(r.Context(), r)
		if err != nil {
			return nil, err
		}
		return rooms(user.(U)), nil
	}
}

// Send gives each published E to the rooms, as the JSON of D. No rooms means nobody. The name of the event is the name of E
// without its package.
func (l *Live) Send[E, D any](message func(E) ([]Room, D), options ...LiveOptions) {
	name := reflect.TypeFor[E]().Name()
	if len(options) > 0 {
		name = cmp.Or(options[0].Name, name)
	}
	if err := socketio.CheckName(name); err != nil {
		l.errs = append(l.errs, err)
	}
	if l.events[name] != nil {
		l.errs = append(l.errs, fmt.Errorf("two live events have the name %q. Give one a Name in web.LiveOptions", name))
	}
	l.events[name] = reflect.TypeFor[D]()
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

func texts(rooms []Room) []string {
	out := make([]string, len(rooms))
	for i, room := range rooms {
		out[i] = string(room)
	}
	return out
}

func (l *Live) check(c LiveConfig, only jobs.Work) error {
	if l.used && l.rooms == nil {
		l.errs = append(l.errs, errors.New("a controller sends live events, and no controller calls live Connect. Say who can connect"))
	}
	if l.used && only != "" && l.between == nil {
		l.errs = append(l.errs, fmt.Errorf("Only is %q, and live events must reach the browsers of all processes. Add broadcast.Postgres()", only))
	}
	options := socketio.Options{
		SignIn: l.signIn, Origins: l.origins, Queue: c.Queue, WriteTimeout: c.WriteTimeout,
		PingInterval: c.PingInterval, PingTimeout: c.PingTimeout, CheckInterval: c.CheckInterval,
	}
	if l.between != nil {
		options.Broadcaster = liveBroadcaster{l.between}
	}
	l.sockets = socketio.New(options)
	return errors.Join(l.errs...)
}

// signIn runs also in a goroutine of the connection, where a panic ends the process.
func (l *Live) signIn(r *http.Request) (rooms []string, err error) {
	err = safe.Call(func() error {
		found, err := l.rooms(r)
		rooms = texts(found)
		return err
	})
	if _, ok := errors.AsType[*apperr.Error](err); ok {
		p := ProblemOf(r.Context(), err)
		return nil, &socketio.Refusal{Message: p.Detail, Data: p}
	}
	return rooms, err
}

func (l *Live) start() (err error) {
	if !l.isUsed() {
		return nil
	}
	l.leave, err = l.sockets.Listen()
	return err
}

func (l *Live) stop(ctx context.Context) error {
	l.leave()
	return l.sockets.Close(ctx)
}

// liveBroadcaster gives the live events their own topic.
type liveBroadcaster struct{ gusset.Broadcaster }

func (b liveBroadcaster) Broadcast(ctx context.Context, message []byte) error {
	return b.Broadcaster.Broadcast(ctx, liveTopic, message)
}

func (b liveBroadcaster) Listen(message func([]byte), ready, lost func()) (func(), error) {
	return b.Broadcaster.Listen(liveTopic, message, ready, lost), nil
}
