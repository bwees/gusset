package river

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/bwees/gusset/internal/tx"

	queue "github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver"
	"github.com/riverqueue/river/rivertype"
)

// joinGroup holds a lock on Postgres while the process lives. Other processes see when it is free.
func (e *engine) joinGroup(ctx context.Context) error {
	if e.sqlite() {
		e.upkeep.Go(func() { e.on.RunTasks(ctx, false) })
		// No other process can run, so all running jobs are from a process that was killed.
		return e.rescue(ctx, time.Now().Add(time.Minute), func(string) bool { return true })
	}
	conn, err := e.session(ctx)
	if err != nil {
		return err
	}
	e.upkeep.Go(func() {
		for ctx.Err() == nil {
			if conn != nil {
				err = e.member(ctx, conn)
				discard(conn)
			}
			if ctx.Err() == nil {
				slog.Error("lost the connection to the group", "error", err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(upkeepInterval):
				conn, err = e.session(ctx)
			}
		}
	})
	return nil
}

func (e *engine) session(ctx context.Context) (*sql.Conn, error) {
	conn, err := e.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock("+lockID+")", processLock+e.client.ID()); err != nil {
		discard(conn)
		return nil, err
	}
	return conn, nil
}

// member does the work of one process in the group until the connection ends.
func (e *engine) member(ctx context.Context, conn *sql.Conn) error {
	tasks, cancel := context.WithCancel(ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer cancel()
	hasTasks := false
	free := map[string]time.Time{}
	ticker := time.NewTicker(upkeepInterval)
	defer ticker.Stop()
	for {
		if err := e.memberTick(ctx, conn, free, &hasTasks, func() { running.Go(func() { e.on.RunTasks(tasks, false) }) }); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (e *engine) memberTick(ctx context.Context, conn *sql.Conn, free map[string]time.Time, hasTasks *bool, startTasks func()) error {
	ctx, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	try := func(name string) (ok bool, err error) {
		return ok, conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock("+lockID+")", name).Scan(&ok)
	}
	if !*hasTasks {
		ok, err := try(tasksLock)
		if err != nil {
			return err
		}
		if ok {
			*hasTasks = true
			startTasks()
		}
	}
	processes, err := list[string](ctx, conn, `SELECT DISTINCT attempted_by[array_upper(attempted_by, 1)] FROM river_job WHERE state = 'running'`)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, id := range processes {
		if id == e.client.ID() {
			continue
		}
		ok, err := try(processLock + id)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_unlock("+lockID+")", processLock+id); err != nil {
			return err
		}
		seen[id] = true
		if since, known := free[id]; !known {
			free[id] = time.Now()
		} else if time.Since(since) > deadAfter {
			// An attempt that began after "since" is from a process that lives.
			if err := e.rescue(ctx, since, func(by string) bool { return by == id }); err != nil {
				slog.Error("rescue", "process", id, "error", err)
			}
		}
	}
	for id := range free {
		if !seen[id] {
			delete(free, id)
		}
	}
	return nil
}

// warnWithoutBackground is for a web process. The process with the long tasks holds a lock, so a free lock means that no
// process does background work.
func (e *engine) warnWithoutBackground(ctx context.Context) error {
	conn, err := e.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer discard(conn) // this also ends the lock
	var free bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock("+lockID+")", tasksLock).Scan(&free); err != nil {
		return err
	}
	if free {
		slog.WarnContext(ctx, "no process of the group does background work, so the jobs wait. Start one without Only, or with Only: gusset.WorkBackground")
	}
	return nil
}

// rescue makes the jobs of a killed process available again. River waits until the timeout of the handler for that.
// The killed attempt counts, so a job that kills its process gives up at some time.
func (e *engine) rescue(ctx context.Context, startedBefore time.Time, dead func(process string) bool) error {
	running, err := e.client.JobList(ctx, queue.NewJobListParams().First(10*listLimit).States(rivertype.JobStateRunning))
	if err != nil {
		return err
	}
	const message = "the process stopped during this attempt"
	now := time.Now()
	params := &riverdriver.JobRescueManyParams{StuckHorizon: startedBefore}
	var lost []*rivertype.JobRow
	for _, job := range running.Jobs {
		if len(job.AttemptedBy) == 0 || !dead(job.AttemptedBy[len(job.AttemptedBy)-1]) {
			continue
		}
		state, finalized := rivertype.JobStateAvailable, (*time.Time)(nil)
		if job.Attempt >= job.MaxAttempts {
			state, finalized = rivertype.JobStateDiscarded, &now
			lost = append(lost, job)
		}
		attempt, err := json.Marshal(rivertype.AttemptError{At: now, Attempt: job.Attempt, Error: message})
		if err != nil {
			return err
		}
		params.ID = append(params.ID, job.ID)
		params.Error = append(params.Error, attempt)
		params.FinalizedAt = append(params.FinalizedAt, finalized)
		params.ScheduledAt = append(params.ScheduledAt, now)
		params.State = append(params.State, string(state))
	}
	if len(params.ID) == 0 {
		return nil
	}
	slog.Warn("jobs of a stopped process start again", "jobs", len(params.ID), "gave up", len(lost))
	if err := tx.Run(ctx, e.db, func(ctx context.Context) error {
		_, err := e.client.Driver().UnwrapExecutor(tx.Of(ctx, e.db)).JobRescueMany(ctx, params)
		return err
	}); err != nil {
		return err
	}
	for _, job := range lost {
		e.report(ctx, job, message)
	}
	return nil
}
