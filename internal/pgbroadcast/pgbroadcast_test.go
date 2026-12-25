package pgbroadcast_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/bwees/gusset/internal/pgbroadcast"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
)

const (
	envPostgres = "GUSSET_TEST_POSTGRES"
	wait        = 5 * time.Second
)

type txKey struct{}

type process struct {
	*pgbroadcast.Broadcaster
	got   chan string
	ready chan bool
}

func (p process) next(t *testing.T) string {
	t.Helper()
	select {
	case message := <-p.got:
		return message
	case <-time.After(wait):
		t.Fatal("no message")
		return ""
	}
}

// processes are two listeners on one database, as in two processes.
func processes(t *testing.T) (db *sql.DB, channel string, a, b process) {
	t.Helper()
	dsn := os.Getenv(envPostgres)
	if dsn == "" {
		t.Skip("set " + envPostgres)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	channel = "gusset_test_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	begin := func() process {
		p := process{
			got: make(chan string, 100), ready: make(chan bool, 10),
			Broadcaster: pgbroadcast.New(pgbroadcast.Options{Connect: func(ctx context.Context) (*pgx.Conn, error) { return pgx.Connect(ctx, dsn) }, Channel: channel, Exec: func(ctx context.Context, query string, args ...any) error {
				var err error
				if tx, ok := ctx.Value(txKey{}).(*sql.Tx); ok {
					_, err = tx.ExecContext(ctx, query, args...)
				} else {
					_, err = db.ExecContext(ctx, query, args...)
				}
				return err
			}}),
		}
		stop, err := p.Listen(func(m []byte) { p.got <- string(m) }, func() { p.ready <- true }, func() { p.ready <- false })
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(stop)
		<-p.ready
		return p
	}
	return db, channel, begin(), begin()
}

func broadcast(t *testing.T, ctx context.Context, p process, message string) {
	t.Helper()
	if err := p.Broadcast(ctx, []byte(message)); err != nil {
		t.Fatal(err)
	}
}

func TestEachProcessGetsTheMessagesOfACommitOnly(t *testing.T) {
	t.Parallel()
	db, _, a, b := processes(t)
	large := strings.Repeat("ä€", 1<<17) + strings.Repeat("same", 1<<14)
	in := func(end func(*sql.Tx) error, messages ...string) {
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range messages {
			broadcast(t, context.WithValue(t.Context(), txKey{}, tx), a, m)
		}
		if err := end(tx); err != nil {
			t.Fatal(err)
		}
	}
	in((*sql.Tx).Rollback, "rolled back")
	in((*sql.Tx).Commit, "one", "one", large)
	broadcast(t, t.Context(), b, "without a transaction")
	for _, p := range []process{a, b} {
		got := []string{p.next(t), p.next(t), p.next(t), p.next(t)}
		if !slices.Equal(got, []string{"one", "one", large, "without a transaction"}) {
			t.Errorf("got %.80q", got)
		}
	}
}

func TestAProcessReportsALostConnectionAndListensAgain(t *testing.T) {
	t.Parallel()
	db, channel, a, b := processes(t)
	if _, err := db.Exec(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE query LIKE 'LISTEN "` + channel + `"%'`); err != nil {
		t.Fatal(err)
	}
	for _, p := range []process{a, b} {
		if lost, ready := <-p.ready, <-p.ready; lost || !ready {
			t.Fatal(fmt.Sprint(lost, ready))
		}
	}
	broadcast(t, t.Context(), a, "again")
	if a.next(t) != "again" || b.next(t) != "again" {
		t.Error("no message after the new connection")
	}
}
