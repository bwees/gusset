// Package database opens the database and changes its tables. Repositories get their queries from DB.
package database

import (
	"context"
	"database/sql"
	"embed"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/example/todo/config"
	"github.com/bwees/gusset/example/todo/schema"

	_ "github.com/ncruces/go-sqlite3/driver"
	"github.com/skudra-go/ant"
	"github.com/skudra-go/ant/dialect/sqlite"
	"github.com/skudra-go/ant/migrate"
)

const settings = "?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)"

// The files that go run ./tools/schema diff <name> writes.
//
//go:embed all:migrations
var migrations embed.FS

func Open(c config.DB) (*sql.DB, error) { return sql.Open("sqlite3", "file:"+c.File+settings) }

// DB gives a repository the tables.
type DB struct{ tables *schema.Tables }

func New(pool *sql.DB, clock *gusset.Clock) (*DB, error) {
	tables, err := ant.Wrap[schema.Tables](sqlite.Dialect, pool, ant.WithNow(clock.Now))
	return &DB{tables: tables}, err
}

// Migrate runs at the start, before OnStart and before background work.
func (d *DB) Migrate(ctx context.Context) error {
	return migrate.Up(ctx, d.tables, migrate.Config{FS: migrations, Dir: "migrations"})
}

// Tables uses the transaction in ctx, if there is one.
func (d *DB) Tables(ctx context.Context) *schema.Tables {
	tx := gusset.CurrentTx(ctx)
	if tx == nil {
		return d.tables
	}
	tables, err := ant.UseTx(d.tables, tx)
	if err != nil {
		panic(err) // only if schema.Tables has no ant.Context
	}
	return tables
}
