package web_test

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/web"

	"github.com/coder/websocket"
	_ "github.com/ncruces/go-sqlite3/driver"
)

const wait = 5 * time.Second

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

func (s *signIn) RegisterInputs(in *web.Inputs) { in.Resolve(s.user, web.Bearer) }

func (*signIn) user(_ context.Context, r *http.Request) (User, error) {
	name := r.Header.Get("Authorization")
	if name == "" {
		return User{}, apperr.Unauthorized("sign in first")
	}
	return User{ID: name, SessionID: name + "-session"}, nil
}

type live struct{}

func newLive() *live { return &live{} }

func (*live) RegisterLive(l *web.Live) {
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

func rooms(ids []string) []web.Room {
	out := make([]web.Room, 0, len(ids))
	for _, id := range ids {
		out = append(out, web.Room(id))
	}
	return out
}

func startLive(t *testing.T) (*gussettest.App, func(user string) func() string) {
	t.Helper()
	type config struct{ Web web.Config }
	a := gussettest.New(t, func(c config) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), {Name: "photos", Layers: gusset.Layers{"middleware": {newSignIn}, "controller": {newLive}}}}}
	})
	return a, func(user string) func() string {
		conn, _, err := websocket.Dial(t.Context(), a.URL()+"/api/socket.io/?EIO=4&transport=websocket", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {user}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		next := func() string {
			ctx, cancel := context.WithTimeout(t.Context(), wait)
			defer cancel()
			_, data, err := conn.Read(ctx)
			if ctx.Err() != nil {
				t.Fatal("no packet")
			}
			if err != nil {
				return "closed"
			}
			return string(data)
		}
		next()
		if err := conn.Write(t.Context(), websocket.MessageText, []byte("40")); err != nil {
			t.Fatal(err)
		}
		return next
	}
}

func equal(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestALiveEventLeavesAfterTheCommitForItsRooms(t *testing.T) {
	t.Parallel()
	a, connect := startLive(t)
	ann, bob := connect("ann"), connect("bob")
	ann()
	bob()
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
	equal(t, ann(), `42["AssetsTrashed",{"assetIds":["committed"]}]`)
	equal(t, bob(), `42["UploadProgressV2",{"percent":50}]`)
}

func TestTheEndOfASessionEndsItsConnection(t *testing.T) {
	t.Parallel()
	a, connect := startLive(t)
	ann := connect("ann")
	ann()
	a.Publish(SessionEnded{SessionID: "ann-session"})
	equal(t, ann(), "41")
	equal(t, ann(), "closed")
}

func TestARefusedConnectionGetsTheProblemOfARoute(t *testing.T) {
	t.Parallel()
	_, connect := startLive(t)
	var answer struct {
		Message string `json:"message"`
		Data    struct {
			Status int `json:"status"`
		} `json:"data"`
	}
	packet := connect("")()
	if err := json.Unmarshal([]byte(strings.TrimPrefix(packet, "44")), &answer); err != nil || answer.Data.Status != http.StatusUnauthorized || answer.Message != "sign in first" {
		t.Error(packet, err)
	}
}

func TestLiveEventsAreInTheOpenAPIDocument(t *testing.T) {
	t.Parallel()
	a, _ := startLive(t)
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

type noConnect struct{}

func (*noConnect) RegisterLive(l *web.Live) {
	send := func(e UploadProgress) ([]web.Room, UploadProgress) { return nil, e }
	l.Send(send)
	l.Send(send)
	l.Send(send, web.LiveOptions{Name: "connect"})
}

type twoConnects struct{}

func (*twoConnects) RegisterLive(l *web.Live) {
	l.Connect(func(User) []web.Room { return nil })
	l.Connect(func(string) []web.Room { return nil })
}

func TestStartupErrorsOfLive(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		controller any
		want       []string
	}{
		"no Connect": {&noConnect{}, []string{
			`two live events have the name "UploadProgress". Give one a Name in web.LiveOptions`,
			`live event name "connect" is reserved by Socket.IO`,
			`a controller sends live events, and no controller calls live Connect. Say who can connect`,
		}},
		"two Connects": {&twoConnects{}, []string{
			`live Connect needs string, and no RegisterInputs resolves it`,
			`two controllers call live Connect. Remove one`,
		}},
	} {
		_, err := newServer(web.Config{}, &clock.Clock{}, newSignIn(), test.controller)
		if want := strings.Join(test.want, "\n"); err == nil || err.Error() != want {
			t.Errorf("%s:\ngot  %v\nwant %s", name, err, want)
		}
	}
}
