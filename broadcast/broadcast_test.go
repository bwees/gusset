package broadcast_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"uuid"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/broadcast"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/river"
	"github.com/bwees/gusset/web"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const envPostgres = "GUSSET_TEST_POSTGRES"

type (
	user    struct{ Name string }
	changed struct {
		Text string `json:"text"`
	}
)

type controller struct{ heard atomic.Int32 }

func (c *controller) RegisterInputs(in *web.Inputs) {
	in.SignIn(func(context.Context, *http.Request) (user, error) { return user{"ann"}, nil })
}

func (c *controller) RegisterRoutes(r *web.Router) {
	l := r.Live("/live", web.LiveRoute{Access: web.SignedIn()})
	l.Connect(func(user) []web.Room { return []web.Room{"ann"} })
	l.Send(func(e changed) ([]web.Room, changed) { return []web.Room{"ann"}, e })
}

func (c *controller) RegisterHandlers(h *gusset.Handlers) { h.EventEverywhere(c.changed) }

func (c *controller) changed(context.Context, changed) error { c.heard.Add(1); return nil }

type config struct{ Web web.Config }

func application(open func() *sql.DB, only gusset.Work, modules ...gusset.Module) func(config) gusset.App {
	return func(c config) gusset.App {
		return gusset.App{Only: only, Modules: append(modules, web.Module(c.Web), gusset.Module{Name: "test", Layers: gusset.Layers{
			"all": {open, func() *controller { return &controller{} }},
		}})}
	}
}

func TestEventsReachAllProcessesAfterTheCommit(t *testing.T) {
	dsn := os.Getenv(envPostgres)
	if dsn == "" {
		t.Skip("set " + envPostgres)
	}
	schema := "test_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	open := func() *sql.DB {
		db, err := sql.Open("pgx", dsn+"&search_path="+schema)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	admin := open()
	defer admin.Close()
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")

	one := gussettest.New(t, application(open, "", broadcast.Postgres()))
	other := gussettest.New(t, application(open, "", broadcast.Postgres()))
	screen := other.Visitor().Live("/live")
	publish := func(text string, result error) error {
		return gusset.Tx(t.Context(), one.Get[*sql.DB](), func(ctx context.Context) error {
			return errors.Join(one.Get[*gusset.Events]().Publish(ctx, changed{text}), result)
		})
	}
	if err := publish("rolled back", errors.New("failed")); err == nil {
		t.Fatal("no error")
	}
	if err := publish("committed", nil); err != nil {
		t.Fatal(err)
	}
	one.Settle()
	other.Settle()
	if got := screen.Events[changed]("changed"); len(got) != 1 || got[0].Text != "committed" {
		t.Errorf("the browser of the other process got %v", got)
	}
	if here, there := one.Get[*controller]().heard.Load(), other.Get[*controller]().heard.Load(); here != 1 || there != 1 {
		t.Errorf("the handlers ran %d and %d times", here, there)
	}
}

func TestTwoKindsOfProcessesNeedTheModule(t *testing.T) {
	open := func() *sql.DB {
		db, err := sql.Open("pgx", "postgres://nobody@127.0.0.1:1/none")
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	a := application(open, gusset.WorkWeb, river.Module(river.Postgres))(config{})
	_, err := app.New(a.Spec(struct{}{}, &clock.Clock{}, process.Info{}))
	if err == nil || !strings.Contains(err.Error(), `Only is "web", and EventEverywhere handlers need all processes. Add broadcast.Postgres()`) {
		t.Error(err)
	}
}
