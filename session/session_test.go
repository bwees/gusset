package session_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/broadcast"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/river"
	"github.com/bwees/gusset/session"
	"github.com/bwees/gusset/web"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const (
	envPostgres = "GUSSET_TEST_POSTGRES"
	cookie      = "session"
)

type device struct {
	Name string
	session.Fields
}

// inMemory is a store that can fail.
type inMemory struct {
	mu      sync.Mutex
	rows    map[string]device
	touched int
	failed  error
}

func (m *inMemory) Create(_ context.Context, d *device) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[d.TokenHash] = *d
	return m.failed
}

func (m *inMemory) ByTokenHash(_ context.Context, hash string) (*device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.rows[hash]
	if !ok {
		return nil, apperr.NotFound("no session")
	}
	return &d, nil
}

func (m *inMemory) Touch(_ context.Context, hash string, usedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failed != nil {
		return m.failed
	}
	d := m.rows[hash]
	d.UsedAt = usedAt
	m.rows[hash] = d
	m.touched++
	return nil
}

func (m *inMemory) Delete(_ context.Context, devices ...*device) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range devices {
		delete(m.rows, d.TokenHash)
	}
	return nil
}

func (m *inMemory) DeleteOld(_ context.Context, usedAt, startedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for hash, d := range m.rows {
		if d.UsedAt.Before(usedAt) || d.StartedAt.Before(startedAt) {
			delete(m.rows, hash)
		}
	}
	return nil
}

func start(t *testing.T, c session.Config) (*gussettest.App, *session.Sessions[device], *inMemory) {
	store := &inMemory{rows: map[string]device{}}
	a := gussettest.New(t, func(struct{}) gusset.App {
		return gusset.App{Modules: []gusset.Module{session.Module[device](c), {Name: "test", Layers: gusset.Layers{"repository": {func() *inMemory { return store }}}}}}
	})
	return a, a.Get[*session.Sessions[device]](), store
}

func TestASession(t *testing.T) {
	a, sessions, store := start(t, session.Config{})
	ctx := t.Context()
	token, err := sessions.Start(ctx, &device{Name: "phone"})
	if err != nil {
		t.Fatal(err)
	}
	if _, stored := store.rows[token.Reveal()]; stored || len(token.Reveal()) < 26 {
		t.Error("the store has the token, or it is short")
	}
	for range 4 {
		a.Advance(30 * time.Minute)
		if d, err := sessions.Find(ctx, token.Reveal()); err != nil || d.Name != "phone" {
			t.Fatal(d, err)
		}
	}
	if store.touched != 2 {
		t.Errorf("%d writes in 2 hours, want 2", store.touched)
	}
	for _, wrong := range []string{"", "unknown"} {
		if _, err := sessions.Find(ctx, wrong); !errors.Is(err, apperr.ErrUnauthorized) {
			t.Errorf("%q: %v", wrong, err)
		}
	}
	d, _ := sessions.Find(ctx, token.Reveal())
	if err := sessions.End(ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Find(ctx, token.Reveal()); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Error(err)
	}
	if ended := a.Events[session.Ended[device]](); len(ended) != 1 || ended[0].Session.Name != "phone" {
		t.Errorf("%v", ended)
	}
}

func TestTheTimeLimitsOfASession(t *testing.T) {
	a, sessions, store := start(t, session.Config{Idle: 30 * time.Minute, Longest: 25 * time.Hour})
	ctx := t.Context()
	used, _ := sessions.Start(ctx, &device{})
	unused, _ := sessions.Start(ctx, &device{})
	for range 72 { // 24 hours
		a.Advance(20 * time.Minute)
		if _, err := sessions.Find(ctx, used.Reveal()); err != nil {
			t.Fatal("a session that is used ended: ", err)
		}
	}
	if _, err := sessions.Find(ctx, unused.Reveal()); !errors.Is(err, apperr.ErrUnauthorized) || len(store.rows) != 1 {
		t.Errorf("%v, %d rows", err, len(store.rows))
	}
	a.Advance(20 * time.Minute)
	_, _ = sessions.Find(ctx, used.Reveal())
	a.Advance(20 * time.Minute)
	_, _ = sessions.Find(ctx, used.Reveal())
	a.Advance(20 * time.Minute)
	if _, err := sessions.Find(ctx, used.Reveal()); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Error("a session lives longer than Longest")
	}
}

func TestAnErrorOfTheStore(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	a, sessions, store := start(t, session.Config{})
	ctx := t.Context()
	token, _ := sessions.Start(ctx, &device{Name: "phone"})
	store.failed = errors.New("the disk is full")
	if lost, err := sessions.Start(ctx, &device{}); !errors.Is(err, store.failed) || lost != "" {
		t.Errorf("%v", err)
	}
	a.Advance(2 * time.Hour)
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	if d, err := sessions.Find(ctx, token.Reveal()); err != nil || d.Name != "phone" {
		t.Error("the request does not continue without Touch: ", err)
	}
	if got := logs.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, "the disk is full") {
		t.Error(got)
	}
}

func TestAnApplicationWithoutAStore(t *testing.T) {
	a := gusset.App{Modules: []gusset.Module{session.Module[device](session.Config{})}}
	_, err := app.New(a.Spec(struct{}{}, &clock.Clock{}, process.Info{}))
	const want = "session.Sessions[session_test.device] needs session.Store[session_test.device], and no component has its methods. Add the constructor of one that has them"
	if err == nil || err.Error() != want {
		t.Errorf("got  %v\nwant %s", err, want)
	}
}

// inPostgres is the store of two processes.
type inPostgres struct{ db *sql.DB }

func (p *inPostgres) Migrate(ctx context.Context) error {
	_, err := p.db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS devices (name text, token_hash text UNIQUE, started_at timestamptz, used_at timestamptz)")
	return err
}

func (p *inPostgres) exec(ctx context.Context, query string, args ...any) error {
	_, err := gusset.Conn(ctx, p.db).ExecContext(ctx, query, args...)
	return err
}

func (p *inPostgres) Create(ctx context.Context, d *device) error {
	return p.exec(ctx, "INSERT INTO devices VALUES ($1, $2, $3, $4)", d.Name, d.TokenHash, d.StartedAt, d.UsedAt)
}

func (p *inPostgres) ByTokenHash(ctx context.Context, hash string) (*device, error) {
	d := device{}
	err := gusset.Conn(ctx, p.db).QueryRowContext(ctx, "SELECT * FROM devices WHERE token_hash = $1", hash).Scan(&d.Name, &d.TokenHash, &d.StartedAt, &d.UsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperr.NotFound("no session")
	}
	return &d, err
}

func (p *inPostgres) Touch(ctx context.Context, hash string, usedAt time.Time) error {
	return p.exec(ctx, "UPDATE devices SET used_at = $1 WHERE token_hash = $2", usedAt, hash)
}

func (p *inPostgres) Delete(ctx context.Context, devices ...*device) error {
	for _, d := range devices {
		if err := p.exec(ctx, "DELETE FROM devices WHERE token_hash = $1", d.TokenHash); err != nil {
			return err
		}
	}
	return nil
}

func (p *inPostgres) DeleteOld(ctx context.Context, usedAt, startedAt time.Time) error {
	return p.exec(ctx, "DELETE FROM devices WHERE used_at < $1 OR started_at < $2", usedAt, startedAt)
}

type signIn struct{ sessions *session.Sessions[device] }

func (s *signIn) RegisterInputs(in *web.Inputs) {
	in.SignIn(func(ctx context.Context, r *http.Request) (device, error) {
		d, err := s.sessions.Find(ctx, web.Token(r, cookie))
		if err != nil {
			return device{}, err
		}
		return *d, nil
	}, web.Cookie(cookie), web.Bearer)
}

func (s *signIn) RegisterRoutes(r *web.Router) {
	r.Get("/name", s.name, web.Route{Access: web.SignedIn()})
	l := r.Live("/live", web.LiveRoute{Access: web.SignedIn()})
	l.Connect(func(d device) []web.Room { return []web.Room{web.Room(d.Name)} })
	l.Disconnect(func(e session.Ended[device]) []web.Room { return []web.Room{web.Room(e.Session.Name)} })
}

func (s *signIn) name(_ context.Context, in struct{ User device }) (string, error) {
	return in.User.Name, nil
}

func TestTwoProcessesShareASession(t *testing.T) {
	dsn := os.Getenv(envPostgres)
	if dsn == "" {
		t.Skip("set " + envPostgres)
	}
	schema := "test_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	open := func() (*sql.DB, error) { return sql.Open("pgx", dsn+"&search_path="+schema) }
	admin, err := open()
	if err == nil {
		_, err = admin.Exec("CREATE SCHEMA " + schema)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	build := func(struct{}) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(web.Config{}), river.Module(river.Postgres), broadcast.Postgres(), session.Module[device](session.Config{}), {Name: "test", Layers: gusset.Layers{"all": {
			open, func(db *sql.DB) *inPostgres { return &inPostgres{db} },
			func(s *session.Sessions[device]) *signIn { return &signIn{s} },
		}}}}}
	}
	t.Run("processes", func(t *testing.T) { // the schema goes away after the stop of both
		one, other := gussettest.New(t, build), gussettest.New(t, build)
		sessions, ctx := one.Get[*session.Sessions[device]](), t.Context()
		token, err := sessions.Start(ctx, &device{Name: "phone"})
		if err != nil {
			t.Fatal(err)
		}
		phone := other.Visitor().With("Authorization", "bearer "+token.Reveal())
		screen := phone.Live("/live")
		if got := phone.Get[string]("/name", nil); got != "phone" {
			t.Error(got)
		}
		end := func(result error) error {
			return gusset.Tx(ctx, one.Get[*sql.DB](), func(ctx context.Context) error {
				d, err := sessions.Find(ctx, token.Reveal())
				return errors.Join(err, sessions.End(ctx, d), result)
			})
		}
		failed := errors.New("failed")
		if err := end(failed); !errors.Is(err, failed) {
			t.Fatal(err)
		}
		one.Settle()
		if phone.Get[string]("/name", nil); screen.Closed() {
			t.Error("a rollback ended the live connection")
		}
		if err := end(nil); err != nil {
			t.Fatal(err)
		}
		phone.Fails("unauthorized", "GET", "/name", nil)
		one.Settle()
		other.Settle()
		if !screen.Closed() {
			t.Error("the live connection of the other process is open")
		}
	})
}
