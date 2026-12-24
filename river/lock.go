package river

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/riverqueue/river/rivermigrate"
)

const (
	// lockID is the number of an advisory lock. Applications in different schemas of one database stay apart.
	lockID = "hashtextextended(current_schema() || ':gusset:' || $1, 0)"

	tasksLock     = "tasks"
	processLock   = "process:"
	migrationLock = "migration"

	lockSuffix   = ".lock"
	lockPatience = 2 * time.Second
	busyText     = "locked" // each SQLite driver has a different type for this error

	deadAfter      = 5 * time.Second
	sessionTimeout = 5 * time.Second
	groupCheck     = 30 * time.Second

	activeIndex  = `CREATE INDEX IF NOT EXISTS gusset_job_active_idx ON river_job ((` + jobKey + `)) WHERE ` + isActive
	waitingIndex = `CREATE INDEX IF NOT EXISTS gusset_job_waiting_idx ON river_job ((` + jobKey + `), id) WHERE ` + isWaiting
)

// Lock is for the time of the migrations on Postgres, and for the life of the process on SQLite.
func (e *engine) Lock(ctx context.Context) (unlock func(), err error) {
	if e.sqlite() {
		e.unlock, err = e.lockFile(ctx)
		return func() {}, err
	}
	conn, err := e.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	waits := time.AfterFunc(lockPatience, func() { slog.InfoContext(ctx, "a different process applies the migrations. This process waits") })
	defer waits.Stop()
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock("+lockID+")", migrationLock); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return func() { discard(conn) }, nil
}

// lockFile locks a second SQLite file, because a lock on the database itself also stops the commands. The operating
// system ends the lock with the process.
func (e *engine) lockFile(ctx context.Context) (unlock func(), err error) {
	var path string
	if err := e.db.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path); err != nil {
		return func() {}, err
	}
	if path == "" {
		return func() {}, nil // a database in memory has no other process
	}
	lock := sql.OpenDB(connector{e.db.Driver(), path + lockSuffix})
	conn, err := lock.Conn(ctx)
	if err == nil {
		_, err = conn.ExecContext(ctx, "PRAGMA busy_timeout = 0; BEGIN EXCLUSIVE")
	}
	if err != nil {
		_ = lock.Close()
		if strings.Contains(err.Error(), busyText) {
			return func() {}, fmt.Errorf("a different process runs the application with %s. SQLite permits one: stop the other process first", path)
		}
		return func() {}, fmt.Errorf("lock %s: %w", path+lockSuffix, err)
	}
	return func() { _ = conn.Close(); _ = lock.Close() }, nil
}

// connector opens a file with the SQLite driver of the application.
type connector struct {
	driver driver.Driver
	path   string
}

func (c connector) Connect(context.Context) (driver.Conn, error) { return c.driver.Open(c.path) }
func (c connector) Driver() driver.Driver                        { return c.driver }

// Migrate makes the tables of River and gusset. gusset calls it after Lock.
func (e *engine) Migrate(ctx context.Context) error {
	migrator, err := rivermigrate.New(e.client.Driver(), &rivermigrate.Config{Logger: quiet})
	if err != nil {
		return err
	}
	if _, err := migrator.ExistingVersions(ctx); err != nil {
		return fmt.Errorf("a newer version of the program made the tables of the jobs: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return err
	}
	for _, statement := range []string{scheduleTable, activeIndex, waitingIndex} { // a River migration on SQLite removes the indexes
		if _, err := e.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// discard closes the connection itself. A connection in the pool would keep its locks.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}
