package main

import (
	"context"
	"database/sql"

	_ "github.com/ncruces/go-sqlite3/driver"
)

// Open gives the database to the repositories. gusset closes it at the shutdown.
func Open(c Config) (*sql.DB, error) {
	return sql.Open("sqlite3", "file:"+c.Database+"?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
}

type Tables struct{ db *sql.DB }

func NewTables(db *sql.DB) *Tables { return &Tables{db} }

// Migrate runs at each start, before all other work.
func (t *Tables) Migrate(ctx context.Context) error {
	_, err := t.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS notes (
		id    INTEGER PRIMARY KEY,
		text  TEXT    NOT NULL,
		words INTEGER NOT NULL DEFAULT 0
	)`)
	return err
}
