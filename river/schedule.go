package river

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/tx"
)

// The next run is in the database, so a restart does not lose a daily run. River keeps its own schedule only in
// memory. The time is in milliseconds, because SQLite compares times as text.
const scheduleTable = `CREATE TABLE IF NOT EXISTS gusset_schedule (name text PRIMARY KEY, spec text NOT NULL, next_run_at bigint NOT NULL)`

func (e *engine) runSchedules(ctx context.Context) error {
	e.planning.Lock()
	defer e.planning.Unlock()
	var errs []error
	for _, s := range e.on.Schedules {
		if err := e.runSchedule(ctx, s); err != nil {
			errs = append(errs, fmt.Errorf("schedule %s: %w", s.Name, err))
		}
	}
	return errors.Join(errs...)
}

func (e *engine) runSchedule(ctx context.Context, s jobs.Schedule) error {
	spec, err := s.Times(ctx)
	if err != nil {
		return err
	}
	now := e.clock.Now()
	// Only a change that this process sees writes the plan. Thus an old and a new version do not replace each other's plan.
	if planned, ok := e.planned[s.Name]; !ok || planned != spec {
		if err := e.plan(ctx, s, spec, now); err != nil {
			return err
		}
		e.planned[s.Name] = spec
	}
	var due int64
	err = e.db.QueryRowContext(ctx, e.sql("SELECT next_run_at FROM gusset_schedule WHERE name = $1"), s.Name).Scan(&due)
	if errors.Is(err, sql.ErrNoRows) || spec == "" || due > now.UnixMilli() {
		return nil
	} else if err != nil {
		return err
	}
	next, err := jobs.Next(spec, time.UnixMilli(due).In(now.Location()))
	if err == nil && !next.After(now) {
		next, err = jobs.Next(spec, now) // one run for all runs that were missed
	}
	if err != nil {
		return err
	}
	return tx.Run(ctx, e.db, func(ctx context.Context) error {
		current := tx.Of(ctx, e.db)
		result, err := current.ExecContext(ctx, e.sql("UPDATE gusset_schedule SET next_run_at = $1 WHERE name = $2 AND next_run_at = $3"), next.UnixMilli(), s.Name, due)
		if err != nil {
			return err
		}
		if taken, err := result.RowsAffected(); err != nil || taken == 0 {
			return err // a different process has this run
		}
		var active int
		if err := current.QueryRowContext(ctx, e.sql("SELECT COUNT(*) FROM river_job WHERE kind = $1 AND state IN "+unfinished), s.Name).Scan(&active); err != nil || active > 0 {
			return err
		}
		// Only the last failure of a schedule is of use.
		if _, err := current.ExecContext(ctx, e.sql("DELETE FROM river_job WHERE kind = $1 AND state IN "+gaveUp), s.Name); err != nil {
			return err
		}
		return e.Insert(ctx, []jobs.Message{{Handler: s.Handler}})
	})
}

func (e *engine) plan(ctx context.Context, s jobs.Schedule, spec string, now time.Time) error {
	if spec == "" {
		_, err := e.db.ExecContext(ctx, e.sql("DELETE FROM gusset_schedule WHERE name = $1"), s.Name)
		return err
	}
	next, onlyNew := now, ""
	if !s.AtStart {
		var err error
		if next, err = jobs.Next(spec, now); err != nil {
			return err
		}
		onlyNew = " WHERE gusset_schedule.spec <> excluded.spec"
	}
	_, err := e.db.ExecContext(ctx, e.sql(`INSERT INTO gusset_schedule (name, spec, next_run_at) VALUES ($1, $2, $3)
		ON CONFLICT (name) DO UPDATE SET spec = excluded.spec, next_run_at = excluded.next_run_at`+onlyNew), s.Name, spec, next.UnixMilli())
	return err
}
