package river

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/tx"

	queue "github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

const (
	listLimit    = 1000
	cancelPrefix = "JobCancelError: "

	unfinished = "('available', 'pending', 'retryable', 'running', 'scheduled')"
	due        = "('available', 'pending')"
	notStarted = "('retryable', 'scheduled')"
	gaveUp     = "('cancelled', 'discarded')"
)

// sql writes the placeholders of the dialect.
func (e *engine) sql(query string) string {
	if e.sqlite() {
		return strings.ReplaceAll(query, "$", "?")
	}
	return query
}

func (e *engine) pg(query string) string {
	if e.sqlite() {
		return ""
	}
	return query
}

func (e *engine) GaveUp(ctx context.Context) ([]jobs.GaveUp, error) {
	found, err := e.client.JobList(ctx, queue.NewJobListParams().First(listLimit).
		States(rivertype.JobStateDiscarded, rivertype.JobStateCancelled).OrderBy(queue.JobListOrderByID, queue.SortOrderDesc))
	if err != nil {
		return nil, err
	}
	out := make([]jobs.GaveUp, 0, len(found.Jobs))
	for _, job := range found.Jobs {
		g := jobs.GaveUp{ID: strconv.FormatInt(job.ID, 10), Handler: job.Kind, Payload: job.EncodedArgs, Attempts: job.Attempt, At: *job.FinalizedAt}
		if n := len(job.Errors); n > 0 {
			g.Error = strings.TrimPrefix(job.Errors[n-1].Error, cancelPrefix)
		}
		out = append(out, g)
	}
	return out, nil
}

func (e *engine) Retry(ctx context.Context, ids []string) error {
	return e.changeGaveUp(ctx, ids, func(ctx context.Context, job *rivertype.JobRow) error {
		h, ok := e.handler(job.Kind)
		if !ok {
			return apperr.Conflict("this version of the application has no handler %q", job.Kind)
		}
		state, key := "available", keyOf(job)
		if key != "" {
			if err := e.lockKey(ctx, key); err != nil {
				return err
			}
			l, err := e.line(ctx, key)
			if err != nil {
				return err
			}
			if l.running || l.waiting {
				state = "pending"
			}
		}
		_, err := tx.Of(ctx, e.db).ExecContext(ctx, e.sql(`UPDATE river_job SET state = '`+state+`', finalized_at = NULL, max_attempts = attempt + $2 WHERE id = $1`), job.ID, h.Options.Attempts)
		return cmp.Or(err, e.wake(ctx, job.Queue))
	})
}

func (e *engine) Forget(ctx context.Context, ids []string) error {
	return e.changeGaveUp(ctx, ids, func(ctx context.Context, job *rivertype.JobRow) error {
		_, err := e.client.JobDeleteTx(ctx, tx.Of(ctx, e.db), job.ID)
		return err
	})
}

func (e *engine) changeGaveUp(ctx context.Context, ids []string, change func(context.Context, *rivertype.JobRow) error) error {
	return tx.Run(ctx, e.db, func(ctx context.Context) error {
		for _, id := range ids {
			n, _ := strconv.ParseInt(id, 10, 64)
			var found int
			err := tx.Of(ctx, e.db).QueryRowContext(ctx, e.sql("SELECT 1 FROM river_job WHERE id = $1 AND state IN "+gaveUp)+e.pg(" FOR UPDATE"), n).Scan(&found)
			if errors.Is(err, sql.ErrNoRows) {
				return apperr.NotFound("work %q that gave up not found", id)
			} else if err != nil {
				return err
			}
			job, err := e.client.JobGetTx(ctx, tx.Of(ctx, e.db), n)
			if err != nil {
				return err
			}
			if err := change(ctx, job); err != nil {
				return err
			}
		}
		return nil
	})
}

func (e *engine) handler(name string) (jobs.Handler, bool) {
	for _, h := range e.on.All() {
		if h.Name == name {
			return h, true
		}
	}
	return jobs.Handler{}, false
}

// warnAboutUnknown finds work for a handler that has a new name, or that only a newer version has.
func (e *engine) warnAboutUnknown(ctx context.Context) {
	kinds, err := list[string](ctx, e.db, "SELECT DISTINCT kind FROM river_job WHERE state IN "+unfinished)
	if err != nil {
		slog.Error("unknown handlers", "error", err)
	}
	for _, kind := range kinds {
		if _, ok := e.handler(kind); !ok {
			slog.Warn("work waits for a handler that does not exist. Set HandlerOptions.Name after a rename", "handler", kind)
		}
	}
}

// Waiting reads no time from the database, because the state says that a job is due.
func (e *engine) Waiting(ctx context.Context) ([]jobs.Waiting, error) {
	oldest := "MIN(scheduled_at)"
	if e.sqlite() {
		oldest = "scheduled_at" // the value of the row with MIN(id). A result of MIN has no type.
	}
	rows, err := e.db.QueryContext(ctx, "SELECT kind, COUNT(*), MIN(id), "+oldest+" FROM river_job WHERE state IN "+due+" GROUP BY kind ORDER BY kind")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []jobs.Waiting
	for rows.Next() {
		var w jobs.Waiting
		var id int64
		var since time.Time
		if err := rows.Scan(&w.Handler, &w.Number, &id, &since); err != nil {
			return nil, err
		}
		w.Oldest = max(0, e.clock.Now().Sub(since))
		out = append(out, w)
	}
	return out, rows.Err()
}

func (e *engine) Unfinished(ctx context.Context) ([]string, error) {
	due, _, err := e.jobs(ctx, unfinished)
	return due, err
}

// StartDue does at once what the schedules and River do when they look the next time.
func (e *engine) StartDue(ctx context.Context) error {
	if err := e.runSchedules(ctx); err != nil {
		return err
	}
	_, ids, err := e.jobs(ctx, notStarted)
	for _, id := range ids {
		_, failed := e.db.ExecContext(ctx, e.sql("UPDATE river_job SET state = 'available' WHERE id = $1 AND state IN "+notStarted), id)
		err = errors.Join(err, failed)
	}
	return errors.Join(err, e.releaseWaiting(ctx))
}

// jobs lists the jobs in the states whose time has come.
func (e *engine) jobs(ctx context.Context, states string) (kinds []string, ids []int64, err error) {
	rows, err := e.db.QueryContext(ctx, "SELECT id, kind, scheduled_at FROM river_job WHERE state IN "+states)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var kind string
		var at time.Time
		if err := rows.Scan(&id, &kind, &at); err != nil {
			return nil, nil, err
		}
		if !at.After(e.clock.Now()) {
			kinds, ids = append(kinds, kind), append(ids, id)
		}
	}
	return kinds, ids, rows.Err()
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func list[T any](ctx context.Context, from queryer, query string, args ...any) ([]T, error) {
	rows, err := from.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		var v T
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
