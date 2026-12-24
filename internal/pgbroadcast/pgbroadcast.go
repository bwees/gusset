// Package pgbroadcast carries messages between processes with LISTEN and NOTIFY of Postgres. It needs no table.
package pgbroadcast

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const (
	// partSize and the header stay below the 8,000 bytes of one notification.
	partSize    = 7900
	sendQuery   = "SELECT pg_notify($1, part) FROM unnest($2::text[]) WITH ORDINALITY AS parts(part, n) ORDER BY n"
	aliveEvery  = 30 * time.Second
	aliveWithin = 10 * time.Second
	maxRetry    = 10 * time.Second
	firstRetry  = 100 * time.Millisecond
)

type Options struct {
	// Connect makes a direct connection to Postgres. A pool in transaction mode, such as PgBouncer, loses LISTEN.
	Connect func(ctx context.Context) (*pgx.Conn, error)
	Channel string
	// Exec runs a statement in the transaction of ctx, or without one.
	Exec func(ctx context.Context, query string, args ...any) error
}

type Broadcaster struct{ opts Options }

func New(opts Options) *Broadcaster { return &Broadcaster{opts} }

// Broadcast sends when the transaction of ctx commits. Postgres delivers in the order of the commits.
func (b *Broadcaster) Broadcast(ctx context.Context, message []byte) error {
	return b.opts.Exec(ctx, sendQuery, b.opts.Channel, split(string(message)))
}

// split makes parts of "<id> <parts that follow> <text>". The ID also keeps two equal messages apart,
// because Postgres removes a duplicate in one transaction.
func split(message string) []string {
	var texts []string
	for len(message) > partSize {
		end := partSize
		for !utf8.RuneStart(message[end]) {
			end--
		}
		texts, message = append(texts, message[:end]), message[end:]
	}
	texts = append(texts, message)
	id := rand.Text()
	for i := range texts {
		texts[i] = fmt.Sprintf("%s %d %s", id, len(texts)-1-i, texts[i])
	}
	return texts
}

// Listen connects now, and again after each failure.
func (b *Broadcaster) Listen(message func([]byte), ready, lost func()) (stop func(), err error) {
	ctx, cancel := context.WithCancel(context.Background())
	conn, err := b.connect(ctx)
	if err != nil {
		cancel()
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			ready()
			err := receive(ctx, conn, message)
			lost()
			_ = conn.Close(context.WithoutCancel(ctx))
			if ctx.Err() != nil {
				return
			}
			slog.Error("live events lost the connection to Postgres", "error", err)
			conn = b.reconnect(ctx)
		}
	}()
	return func() { cancel(); <-done }, nil
}

func (b *Broadcaster) reconnect(ctx context.Context) *pgx.Conn {
	for delay := firstRetry; ; delay = min(delay*2, maxRetry) {
		conn, err := b.connect(ctx)
		if err == nil || ctx.Err() != nil {
			return conn
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
}

func (b *Broadcaster) connect(ctx context.Context) (*pgx.Conn, error) {
	conn, err := b.opts.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{b.opts.Channel}.Sanitize()); err != nil {
		_ = conn.Close(ctx)
		return nil, err
	}
	return conn, nil
}

// receive joins the parts. Postgres never mixes the parts of two transactions.
func receive(ctx context.Context, conn *pgx.Conn, message func([]byte)) error {
	var whole strings.Builder
	for {
		payload, err := next(ctx, conn)
		if err != nil {
			return err
		}
		_, rest, _ := strings.Cut(payload, " ")
		count, text, ok := strings.Cut(rest, " ")
		following, err := strconv.Atoi(count)
		if !ok || err != nil {
			slog.Error("unknown message on the channel")
			continue
		}
		whole.WriteString(text)
		if following == 0 {
			message([]byte(whole.String()))
			whole.Reset()
		}
	}
}

func next(ctx context.Context, conn *pgx.Conn) (string, error) {
	for {
		waiting, cancel := context.WithTimeout(ctx, aliveEvery)
		n, err := conn.WaitForNotification(waiting)
		cancel()
		if err == nil {
			return n.Payload, nil
		}
		if ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) || conn.IsClosed() {
			return "", err
		}
		alive, cancel := context.WithTimeout(ctx, aliveWithin)
		err = conn.Ping(alive)
		cancel()
		if err != nil {
			return "", err
		}
	}
}
