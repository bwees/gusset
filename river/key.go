package river

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/bwees/gusset/internal/tx"

	"github.com/riverqueue/river/riverdriver"
)

const (
	insertTopic = "river_insert"

	// A key has at most one active job. Its other jobs wait in the state pending. A query must contain the exact text of
	// these conditions, or no database uses the index for it.
	jobKey    = "metadata ->> 'gusset_key'"
	isActive  = "metadata ->> 'gusset_key' IS NOT NULL AND state IN ('available', 'retryable', 'running', 'scheduled')"
	isWaiting = "metadata ->> 'gusset_key' IS NOT NULL AND state = 'pending'"
)

// release starts the next message of a key, if no other one of the key is active.
func (e *engine) release(ctx context.Context, key string) error {
	if err := e.lockKey(ctx, key); err != nil {
		return err
	}
	var queue string
	err := tx.Of(ctx, e.db).QueryRowContext(ctx, e.sql(`UPDATE river_job SET state = 'available'
		WHERE id = (SELECT MIN(id) FROM river_job WHERE `+jobKey+` = $1 AND `+isWaiting+`)
		AND NOT EXISTS (SELECT 1 FROM river_job WHERE `+jobKey+` = $1 AND `+isActive+`) RETURNING queue`), key).Scan(&queue)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return cmp.Or(err, e.wake(ctx, queue))
}

// lockKey makes the publishers of one key wait for each other, so that the order of the IDs is the order of the commits.
func (e *engine) lockKey(ctx context.Context, key string) error {
	if e.sqlite() {
		return nil // one transaction writes at a time
	}
	_, err := tx.Of(ctx, e.db).ExecContext(ctx, "SELECT pg_advisory_xact_lock("+lockID+")", "key:"+key)
	return err
}

func (e *engine) wake(ctx context.Context, queue string) error {
	return e.client.Driver().UnwrapExecutor(tx.Of(ctx, e.db)).NotifyMany(ctx, &riverdriver.NotifyManyParams{
		Topic: insertTopic, Payload: []string{fmt.Sprintf(`{"queue": %q}`, queue)},
	})
}

type line struct{ running, waiting bool }

// line says what the unfinished jobs of a key do.
func (e *engine) line(ctx context.Context, key string) (line, error) {
	var l line
	err := tx.Of(ctx, e.db).QueryRowContext(ctx, e.sql(`SELECT
		EXISTS (SELECT 1 FROM river_job WHERE `+jobKey+` = $1 AND `+isActive+` AND state = 'running'),
		EXISTS (SELECT 1 FROM river_job WHERE `+jobKey+` = $1 AND `+isActive+` AND state <> 'running')
		OR EXISTS (SELECT 1 FROM river_job WHERE `+jobKey+` = $1 AND `+isWaiting+`)`), key).Scan(&l.running, &l.waiting)
	return l, err
}

// releaseWaiting starts the jobs whose earlier job gave up, or whose process was killed at the wrong time.
func (e *engine) releaseWaiting(ctx context.Context) error {
	keys, err := list[string](ctx, e.db, `SELECT DISTINCT `+jobKey+` FROM river_job WHERE `+isWaiting+`
		AND `+jobKey+` NOT IN (SELECT `+jobKey+` FROM river_job WHERE `+isActive+`)`)
	for _, key := range keys {
		err = errors.Join(err, tx.Run(ctx, e.db, func(ctx context.Context) error { return e.release(ctx, key) }))
	}
	return err
}
