package gusset

import (
	"context"
	"database/sql"

	"github.com/bwees/gusset/internal/tx"
)

// Tx runs fn in a transaction of db, and commits if fn returns nil. Conn, Publish and Enqueue use the transaction when they
// get the ctx of fn. A Tx inside a Tx joins the outer one: its error rolls back everything, also when the outer function
// ignores the error.
func Tx(ctx context.Context, db *sql.DB, fn func(ctx context.Context) error) error {
	return tx.Run(ctx, db, fn)
}

// Querier has the methods that *sql.DB and *sql.Tx both have.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// Conn is the transaction in ctx, or db. A repository calls it for each query.
func Conn(ctx context.Context, db *sql.DB) Querier {
	if t := tx.Of(ctx, db); t != nil {
		return t
	}
	return db
}

// CurrentTx is the transaction in ctx, or nil. It is for an ORM that needs a *sql.Tx.
func CurrentTx(ctx context.Context) *sql.Tx { return tx.Of(ctx, nil) }

// AfterCommit runs fn when the transaction in ctx commits, or now without one. A stop of the process can lose it.
func AfterCommit(ctx context.Context, fn func()) { tx.AfterCommit(ctx, fn) }
