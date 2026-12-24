// Package river keeps the jobs and the schedules in the database of the application, with the library River.
package river

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/logs"
	"github.com/bwees/gusset/internal/pgdirect"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	queue "github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver"
	"github.com/riverqueue/river/riverdriver/riverdatabasesql"
	"github.com/riverqueue/river/riverdriver/riversqlite"
)

const (
	fetchPollInterval = time.Second
	fetchCooldown     = time.Millisecond
	testFetchInterval = 5 * time.Millisecond
	rescueMargin      = time.Minute
	upkeepInterval    = time.Second
)

// Database is the kind of the *sql.DB of the application.
type Database string

const (
	// SQLite permits one process, and commands next to it.
	SQLite Database = "SQLite"
	// Postgres permits many processes. It needs the driver github.com/jackc/pgx/v5/stdlib.
	Postgres Database = "Postgres"
)

// Module stores the jobs and the schedules in the *sql.DB that a constructor of the application returns.
func Module(kind Database) gusset.Module { return module(kind, nil) }

// module has a different delay between two attempts for a test.
func module(kind Database, delay func(attempt int) time.Duration) gusset.Module {
	return gusset.Module{Name: "river", Layers: gusset.Layers{app.PartLayer: {func(db *sql.DB, c *clock.Clock) *engine {
		return &engine{db: db, kind: kind, delay: delay, clock: c, unlock: func() {}, planned: map[string]string{}}
	}}}}
}

// engine is the jobs.Engine of River.
type engine struct {
	db       *sql.DB
	kind     Database
	delay    func(attempt int) time.Duration // nil means the exponential delay of River
	clock    *clock.Clock
	on       *jobs.Handlers
	client   *queue.Client[*sql.Tx]
	listener *pgxpool.Pool

	started  atomic.Bool
	stopping atomic.Bool
	unlock   func()
	cancel   context.CancelFunc
	upkeep   sync.WaitGroup
	planning sync.Mutex
	planned  map[string]string // the schedules that this process wrote
}

func (e *engine) sqlite() bool { return e.kind == SQLite }

func (e *engine) Open(on *jobs.Handlers) error {
	if e.sqlite() && on.Only != "" {
		return fmt.Errorf("Only is %q, but SQLite has one process that does all work. Remove Only, or use river.Postgres", on.Only)
	}
	e.on = on
	workers := queue.NewWorkers()
	queues := map[string]queue.QueueConfig{queue.QueueDefault: {MaxWorkers: jobs.SharedWorkers}}
	longest := time.Duration(0)
	for _, h := range on.All() {
		queue.AddWorkerArgs(workers, args{kind: h.Name}, &worker{engine: e, handler: h})
		if h.Options.Workers > 0 {
			queues[queueOf(h)] = queue.QueueConfig{MaxWorkers: h.Options.Workers}
		}
		longest = max(longest, h.Options.Timeout)
	}
	host, _ := os.Hostname()
	config := &queue.Config{
		ID:      host + "-" + uuid.New().String(),
		Workers: workers, Queues: queues, Logger: slog.New(logs.Above(slog.LevelWarn, slog.Default().Handler())), // each attempt has a line of gusset
		FetchPollInterval: fetchPollInterval, FetchCooldown: fetchCooldown, FetchOnlyKnownKinds: true,
		SoftStopTimeout: jobs.StopGrace, RescueStuckJobsAfter: max(longest, queue.JobTimeoutDefault) + rescueMargin,
		DiscardedJobRetentionPeriod: -1, CancelledJobRetentionPeriod: -1,
	}
	if e.clock.IsStopped() {
		config.Test.Time, config.TestOnly = stoppedTime{e.clock}, true
		config.RetryPolicy = atOnce{e.clock}
		config.Logger = quiet
		config.FetchPollInterval, config.FetchCooldown = testFetchInterval, testFetchInterval
	}
	if e.delay != nil {
		config.RetryPolicy = retryDelay(e.delay)
		config.Logger = quiet
		config.FetchPollInterval, config.FetchCooldown = testFetchInterval, testFetchInterval
	}
	driver, err := e.driver()
	if err != nil {
		return err
	}
	e.client, err = queue.NewClient(driver, config)
	return err
}

func (e *engine) driver() (riverdriver.Driver[*sql.Tx], error) {
	if e.sqlite() {
		return riversqlite.New(e.db), nil
	}
	config, err := pgxpool.ParseConfig("")
	if err != nil {
		return nil, err
	}
	config.MinConns, config.MaxConns = 0, 1
	config.BeforeConnect = func(ctx context.Context, c *pgx.ConnConfig) error {
		own, err := pgdirect.Config(ctx, e.db)
		if err == nil {
			*c = *own
		}
		return err
	}
	e.listener, err = pgxpool.NewWithConfig(context.Background(), config)
	return riverdatabasesql.NewWithPgxListener(e.db, e.listener), err
}

// quiet hides the log lines of River that a person cannot use.
var quiet = slog.New(slog.DiscardHandler)

func queueOf(h jobs.Handler) string {
	if h.Options.Workers == 0 {
		return queue.QueueDefault
	}
	return queue.QueueDefault + "-" + strings.ToLower(strings.ReplaceAll(h.Name, ".", "-"))
}

func (e *engine) Start(ctx context.Context) error {
	run, cancel := context.WithCancel(context.WithoutCancel(ctx))
	e.cancel = cancel
	e.started.Store(true)
	if e.on.Only == jobs.Web {
		e.upkeep.Go(func() {
			select {
			case <-run.Done():
			case <-time.After(groupCheck): // the processes of a group often start at the same time
				every(run, groupCheck, e.warnWithoutBackground)
			}
		})
		return nil
	}
	if err := e.joinGroup(run); err != nil {
		return err
	}
	e.warnAboutUnknown(ctx)
	e.upkeep.Go(func() { e.on.RunTasks(run, true) })
	e.upkeep.Go(func() { every(run, upkeepInterval, e.runSchedules) })
	e.upkeep.Go(func() { every(run, upkeepInterval, e.releaseWaiting) })
	return e.client.Start(context.WithoutCancel(ctx))
}

func (e *engine) Stop(ctx context.Context) error {
	if !e.started.Load() {
		return nil
	}
	e.stopping.Store(true)
	ctx, cancel := context.WithTimeout(ctx, jobs.StopGrace+jobs.StopRest)
	defer cancel()
	var err error
	if e.on.Only != jobs.Web {
		err = e.client.Stop(ctx)
	}
	e.cancel()
	done := make(chan struct{})
	go func() { e.upkeep.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	if ctx.Err() != nil {
		err = errors.New("a handler or a long task did not return after its ctx ended")
	}
	return err
}

// Close is for the end of the process, also when it did not start.
func (e *engine) Close() error {
	if e.listener != nil {
		e.listener.Close()
	}
	e.unlock()
	return nil
}

func every(ctx context.Context, interval time.Duration, fn func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := fn(ctx); err != nil && ctx.Err() == nil {
			slog.Error("background work", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

var _ jobs.Engine = (*engine)(nil)
