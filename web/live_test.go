package web_test

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/web"

	"github.com/coder/websocket"
	_ "github.com/ncruces/go-sqlite3/driver"
)

type (
	User struct{ ID, SessionID string }

	AssetsTrashed struct {
		AssetIDs []string
		UserIDs  []string
	}
	LiveAssetsTrashed struct {
		AssetIDs []string `json:"assetIds"`
	}
	SessionEnded   struct{ SessionID string }
	UploadProgress struct {
		UserID  string `json:"-"`
		Percent int    `json:"percent"`
	}
)

type signIn struct{}

func newSignIn() *signIn { return &signIn{} }

func (s *signIn) RegisterInputs(in *web.Inputs) { in.SignIn(s.user, web.Bearer) }

func (*signIn) user(_ context.Context, r *http.Request) (User, error) {
	name := r.Header.Get("Authorization")
	if name == "" {
		return User{}, fmt.Errorf("no header: %w", apperr.Unauthorized("sign in first"))
	}
	return User{ID: name, SessionID: name + "-session"}, nil
}

type live struct{ hooks chan string }

func newLive() *live { return &live{hooks: make(chan string, 20)} }

func (c *live) RegisterRoutes(r *web.Router) {
	c.registerPublic(r.Live("/routes", web.LiveRoute{Access: web.Public()}))
	l := r.Live("/live", web.LiveRoute{Access: web.SignedIn()})
	l.Connect(func(user User) []web.Room {
		return []web.Room{web.Room(user.ID), web.Room(user.SessionID)}
	})
	l.Send(func(e AssetsTrashed) ([]web.Room, LiveAssetsTrashed) {
		return rooms(e.UserIDs), LiveAssetsTrashed{AssetIDs: e.AssetIDs}
	})
	l.Send(func(e UploadProgress) ([]web.Room, UploadProgress) {
		return []web.Room{web.Room(e.UserID)}, e
	}, web.LiveOptions{Name: "UploadProgressV2"})
	l.Disconnect(func(e SessionEnded) []web.Room { return []web.Room{web.Room(e.SessionID)} })
}

type (
	Vehicles struct{ Route, Text string }

	watchRoute struct {
		User  *User
		Route string `json:"route" maxLength:"5"`
	}
)

// registerPublic has an endpoint without a sign-in, where a client selects a route of a bus.
func (c *live) registerPublic(l *web.Live) {
	l.On("watchRoute", func(ctx context.Context, conn *web.Connection, in watchRoute) (string, error) {
		if in.Route == "panic" {
			panic("in a handler")
		}
		if err := conn.SetRooms(ctx, web.Room(in.Route)); err != nil {
			return "", fmt.Errorf("join: %w", err)
		}
		name := "nobody"
		if in.User != nil {
			name = in.User.ID
		}
		return name, conn.Send(Vehicles{Text: "first data of " + in.Route})
	})
	l.On("notANumber", func(context.Context, *web.Connection, struct{}) (float64, error) { return math.NaN(), nil })
	l.Send(func(e Vehicles) ([]web.Room, string) { return []web.Room{web.Room(e.Route)}, e.Text })
	hook := func(name string) func(context.Context, web.Room) error {
		return func(ctx context.Context, room web.Room) error {
			user, _ := web.UserOf[User](ctx)
			c.hooks <- name + " " + string(room) + " " + user.ID
			if room == "shut" {
				return apperr.Forbidden("this route is shut")
			}
			return nil
		}
	}
	l.OnJoinRoom(hook("join"))
	l.OnLeaveRoom(hook("leave"))
}

func rooms(ids []string) []web.Room {
	out := make([]web.Room, 0, len(ids))
	for _, id := range ids {
		out = append(out, web.Room(id))
	}
	return out
}

func startLive(t *testing.T) *gussettest.App {
	t.Helper()
	type config struct{ Web web.Config }
	return gussettest.New(t, func(c config) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), {Name: "photos", Layers: gusset.Layers{"middleware": {newSignIn}, "controller": {newLive}}}}}
	})
}

func as(a *gussettest.App, user string) *gussettest.Client {
	return a.Visitor().With("Authorization", user)
}

func equal(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestALiveEventLeavesAfterTheCommitForItsRooms(t *testing.T) {
	t.Parallel()
	a := startLive(t)
	ann, bob := as(a, "ann").Live("/live"), as(a, "bob").Live("/live")
	failed := errors.New("failed")
	db, err := sql.Open("sqlite3", "file:"+t.TempDir()+"/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	trash := func(id string, result error) error {
		return gusset.Tx(t.Context(), db, func(ctx context.Context) error {
			if err := a.Get[*gusset.Events]().Publish(ctx, AssetsTrashed{AssetIDs: []string{id}, UserIDs: []string{"ann", "carl"}}); err != nil {
				return err
			}
			return result
		})
	}
	if err := trash("rolled-back", failed); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if err := trash("committed", nil); err != nil {
		t.Fatal(err)
	}
	a.Publish(UploadProgress{UserID: "bob", Percent: 50})
	equal(t, fmt.Sprint(ann.Events[LiveAssetsTrashed]("AssetsTrashed"), bob.Events[LiveAssetsTrashed]("AssetsTrashed")), "[{[committed]}] []")
	equal(t, fmt.Sprint(bob.Events[UploadProgress]("UploadProgressV2")), "[{ 50}]")
}

func TestALiveEventThatNoClientCanReceiveStopsTheTransaction(t *testing.T) {
	t.Parallel()
	a := startLive(t)
	db, err := sql.Open("sqlite3", "file:"+t.TempDir()+"/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = gusset.Tx(t.Context(), db, func(ctx context.Context) error {
		_ = a.Get[*gusset.Events]().Publish(ctx, AssetsTrashed{AssetIDs: []string{strings.Repeat("x", 1<<20)}, UserIDs: []string{"ann"}})
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "live event AssetsTrashed has ") {
		t.Errorf("got the error %v", err)
	}
}

func TestTheEndOfASessionEndsItsConnection(t *testing.T) {
	t.Parallel()
	a := startLive(t)
	ann := as(a, "ann").Live("/live")
	a.Publish(SessionEnded{SessionID: "ann-session"})
	if !ann.Closed() {
		t.Error("the connection is still open")
	}
}

func TestARefusedConnectionGetsTheProblemOfARoute(t *testing.T) {
	t.Parallel()
	a := startLive(t)
	conn, _, err := websocket.Dial(t.Context(), a.URL()+"/api/live?EIO=4&transport=websocket", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_ = conn.Write(t.Context(), websocket.MessageText, []byte("40"))
	_, _, _ = conn.Read(t.Context()) // the open packet
	_, packet, _ := conn.Read(t.Context())
	var answer struct {
		Message string `json:"message"`
		Data    web.Problem
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(packet), "44")), &answer, json.MatchCaseInsensitiveNames(true)); err != nil || answer.Data.Status != http.StatusUnauthorized || answer.Message != "sign in first" {
		t.Error(string(packet), err)
	}
}

func TestTheTextAroundAnErrorOfALiveConnectionIsInTheLog(t *testing.T) {
	a := startLive(t)
	ann := as(a, "ann").Live("/routes")
	logs := captureLogs(t, slog.LevelInfo)
	ann.Fails("forbidden", "watchRoute", watchRoute{Route: "shut"})
	refused := call(a.Get[http.Handler](), "GET", "/api/live?EIO=4&transport=polling", "")
	for _, want := range []string{
		`level=INFO msg="live event of a client failed" event=watchRoute error="join: this route is shut"`,
		`level=INFO msg="live sign-in failed" route=/api/live error="no header: sign in first"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("no line %s in\n%s%s", want, logs, refused.Body)
		}
	}
}

func TestAClientSelectsItsRoom(t *testing.T) {
	t.Parallel()
	a := startLive(t)
	hooks, counts := a.Get[*live]().hooks, a.Get[*gusset.LiveRooms]()
	guest, ann := a.Visitor().Live("/routes"), as(a, "ann").Live("/routes")
	equal(t, guest.Emit[string]("watchRoute", watchRoute{Route: "12"}), "nobody")
	equal(t, ann.Emit[string]("watchRoute", watchRoute{Route: "12"}), "ann")
	equal(t, fmt.Sprint(counts.Connections("12"), counts.Occupied()), "2 map[12:2]")
	guest.Emit[string]("watchRoute", watchRoute{Route: "12"})
	a.Publish(Vehicles{Route: "12", Text: "moved"})
	equal(t, fmt.Sprint(guest.Events[string]("Vehicles")), "[first data of 12 first data of 12 moved]")

	ann.Emit[string]("watchRoute", watchRoute{Route: "15"})
	equal(t, ann.Fails("forbidden", "watchRoute", watchRoute{Route: "shut"}).Detail, "this route is shut")
	equal(t, ann.Fails("invalid", "watchRoute", watchRoute{Route: "too long"}).Errors[0].Field, "route")
	ann.Fails("internal", "watchRoute", watchRoute{Route: "panic"})
	ann.Fails("internal", "notANumber", nil)
	ann.Fails("route_not_found", "unknown", nil)
	equal(t, fmt.Sprint(counts.Occupied()), "map[12:1 15:1]")

	guest.Close()
	equal(t, fmt.Sprint(counts.Occupied()), "map[15:1]")
	for _, want := range []string{"join 12 ", "join 12 ann", "join 15 ann", "leave 12 ann", "join shut ann", "leave 12 "} {
		equal(t, <-hooks, want)
	}
}

func TestLongPollingFromAPageOfADifferentOrigin(t *testing.T) {
	t.Parallel()
	const page = "https://app.example.com"
	s, err := newServer(web.Config{Origins: []string{page}}, &clock.Clock{}, newSignIn(), newLive())
	if err != nil {
		t.Fatal(err)
	}
	const address = "/api/routes/?EIO=4&transport=polling"
	open := call(s, "GET", address, "", "Origin", page, "Sec-Fetch-Site", "cross-site")
	_, sid, _ := strings.Cut(open.Body.String(), `"sid":"`)
	sid, _, _ = strings.Cut(sid, `"`)
	for origin, status := range map[string]int{page: http.StatusOK, "https://evil.example": http.StatusForbidden} {
		got := call(s, "POST", address+"&sid="+sid, "3", "Origin", origin, "Sec-Fetch-Site", "cross-site", "Content-Type", "text/plain;charset=UTF-8")
		if allowed := got.Header().Get("Access-Control-Allow-Origin") == origin; got.Code != status || allowed != (status == http.StatusOK) {
			t.Errorf("%s: %d %v", origin, got.Code, got.Header())
		}
	}
}

func TestLiveEventsAreInTheOpenAPIDocument(t *testing.T) {
	t.Parallel()
	a := startLive(t)
	text, err := a.Command("openapi")
	if err != nil {
		t.Fatal(err)
	}
	document := compact(t, []byte(text))
	for _, want := range []string{
		`"x-live-events":{"$ref":"#/components/schemas/LiveEvents"}`,
		`"AssetsTrashed":{"$ref":"#/components/schemas/LiveAssetsTrashed"}`,
		`"UploadProgressV2":{"$ref":"#/components/schemas/UploadProgress"}`,
	} {
		if !strings.Contains(document, want) {
			t.Errorf("no %s in %s", want, document)
		}
	}
}

type wrongLive struct{}

func (*wrongLive) RegisterRoutes(r *web.Router) {
	l := r.Live("/wrong", web.LiveRoute{Transports: []web.Transport{"udp"}})
	send := func(e UploadProgress) ([]web.Room, UploadProgress) { return nil, e }
	l.Send(send)
	l.Send(send)
	l.Send(send, web.LiveOptions{Name: "connect"})
	l.Connect(func(User) []web.Room { return nil })
	l.Connect(func(string) []web.Room { return nil })
	hook := func(context.Context, web.Room) error { return nil }
	l.OnJoinRoom(hook)
	l.OnJoinRoom(hook)
	on := func(context.Context, *web.Connection, watchRoute) (gusset.None, error) { return gusset.None{}, nil }
	l.On("watch", on)
	l.On("watch", on)

	public := r.Live("/public", web.LiveRoute{Access: web.Public()})
	public.Connect(func(User) []web.Room { return nil })
}

func TestStartupErrorsOfLive(t *testing.T) {
	t.Parallel()
	const want = `live /api/wrong: no access rule. Set Access in web.Route to web.Needs, web.SignedIn or web.Public
live /api/wrong: unknown transport "udp". Use web.WebSocket or web.Polling
live /api/wrong: two live events have the name "UploadProgress". Give one a Name in web.LiveOptions
live /api/wrong: live event name "connect" is reserved by Socket.IO
live /api/wrong: Connect needs string, and no RegisterInputs resolves it
live /api/wrong: OnJoinRoom or OnLeaveRoom is called two times. Remove one
live /api/wrong: On "watch": it has two functions
live /api/public: the endpoint is public, so Connect has no web_test.User. Use web.SignedIn`
	if _, err := newServer(web.Config{}, &clock.Clock{}, newSignIn(), &wrongLive{}); err == nil || err.Error() != want {
		t.Errorf("got\n%v\nwant\n%s", err, want)
	}
}
