// Package broadcast connects the processes of one application. Live events and EventEverywhere handlers use it.
package broadcast

import (
	"context"
	"database/sql"
	"strings"
	"sync"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/pgbroadcast"
	"github.com/bwees/gusset/internal/pgdirect"

	"github.com/jackc/pgx/v5"
)

// Postgres sends the messages with NOTIFY through the *sql.DB that a constructor of the application returns.
func Postgres() gusset.Module {
	return gusset.Module{Name: "broadcast", Layers: gusset.Layers{app.PartLayer: {func(db *sql.DB) *hub {
		h := &hub{db: db, topics: map[string]subscriber{}, stop: func() {}}
		h.postgres = sync.OnceValues(h.open)
		return h
	}}}}
}

// hub has one connection that listens, for all topics. Thus the messages of different topics keep their order.
type hub struct {
	db       *sql.DB
	postgres func() (*pgbroadcast.Broadcaster, error)
	stop     func()

	mu        sync.Mutex
	connected bool
	topics    map[string]subscriber
}

type subscriber struct {
	message     func([]byte)
	ready, lost func()
}

var _ gusset.Broadcaster = (*hub)(nil)

func (h *hub) open() (*pgbroadcast.Broadcaster, error) {
	var schema string
	if err := h.db.QueryRowContext(context.Background(), "SELECT current_schema()").Scan(&schema); err != nil {
		return nil, err
	}
	return pgbroadcast.New(pgbroadcast.Options{
		Channel: "gusset_" + schema,
		Connect: func(ctx context.Context) (*pgx.Conn, error) {
			config, err := pgdirect.Config(ctx, h.db)
			if err != nil {
				return nil, err
			}
			return pgx.ConnectConfig(ctx, config)
		},
		Exec: func(ctx context.Context, query string, args ...any) error {
			_, err := gusset.Conn(ctx, h.db).ExecContext(ctx, query, args...)
			return err
		},
	}), nil
}

func (h *hub) OnStart(context.Context) error {
	postgres, err := h.postgres()
	if err != nil {
		return err
	}
	h.stop, err = postgres.Listen(h.dispatch, func() { h.connect(true) }, func() { h.connect(false) })
	return err
}

func (h *hub) OnStop(context.Context) error { h.stop(); return nil }

// Broadcast also works in a command, which does not call OnStart.
func (h *hub) Broadcast(ctx context.Context, topic string, message []byte) error {
	postgres, err := h.postgres()
	if err != nil {
		return err
	}
	return postgres.Broadcast(ctx, []byte(topic+"\n"+string(message)))
}

func (h *hub) Listen(topic string, message func([]byte), ready, lost func()) (stop func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.topics[topic] = subscriber{message, ready, lost}
	if h.connected {
		ready()
	}
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.topics, topic)
	}
}

func (h *hub) dispatch(message []byte) {
	topic, text, _ := strings.Cut(string(message), "\n")
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.topics[topic]; ok {
		s.message([]byte(text))
	}
}

func (h *hub) connect(connected bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.connected = connected
	for _, s := range h.topics {
		if connected {
			s.ready()
		} else {
			s.lost()
		}
	}
}
