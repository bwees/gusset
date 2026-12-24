package socketio_test

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"uuid"

	"github.com/bwees/gusset/internal/pgbroadcast"
	"github.com/bwees/gusset/internal/socketio"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
)

const envPostgres = "GUSSET_TEST_POSTGRES"

func TestAnEventReachesTheClientsOfADifferentProcess(t *testing.T) {
	t.Parallel()
	dsn := os.Getenv(envPostgres)
	if dsn == "" {
		t.Skip("set " + envPostgres)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	channel := "gusset_test_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	process := func() (*socketio.Server, string) {
		s, url := start(t, socketio.Options{Broadcaster: pgbroadcast.New(pgbroadcast.Options{Connect: func(ctx context.Context) (*pgx.Conn, error) { return pgx.Connect(ctx, dsn) }, Channel: channel, Exec: func(ctx context.Context, query string, args ...any) error {
			_, err := db.ExecContext(ctx, query, args...)
			return err
		}})})
		stop, err := s.Listen()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(stop)
		return s, url
	}
	first, firstURL := process()
	_, secondURL := process()
	here, there := connect(t, firstURL, "ann"), connect(t, secondURL, "ann")
	large := strings.Repeat("ö", 20_000)
	if err := first.Send(t.Context(), []string{"ann"}, "Large", large); err != nil {
		t.Fatal(err)
	}
	if err := first.Disconnect(t.Context(), []string{"session-of-ann"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []client{here, there} {
		c.expect(`42["Large","`+large+`"]`, disconnect, "closed")
	}
}
