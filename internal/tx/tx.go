// Package tx keeps the transaction of a service in ctx, and the work for the time after its commit.
package tx

import (
	"context"
	"database/sql"
	"errors"
)

type key struct{}

type transaction struct {
	db          *sql.DB
	tx          *sql.Tx
	failed      error
	afterCommit []func()
}

func current(ctx context.Context) *transaction {
	t, _ := ctx.Value(key{}).(*transaction)
	return t
}

// Run commits if fn returns nil. Inside a different Run of the same database, it joins the outer transaction.
func Run(ctx context.Context, db *sql.DB, fn func(ctx context.Context) error) error {
	if outer := current(ctx); outer != nil {
		if outer.db != db {
			return errors.New("gusset.Tx is inside a transaction of a different database. Start it with a ctx from outside")
		}
		err := fn(ctx)
		Abort(ctx, err)
		return err
	}
	begun, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = begun.Rollback() }() // does nothing after the commit
	t := &transaction{db: db, tx: begun}
	if err := fn(context.WithValue(ctx, key{}, t)); err != nil {
		return err
	}
	if t.failed != nil {
		return t.failed
	}
	if err := begun.Commit(); err != nil {
		return err
	}
	for _, run := range t.afterCommit {
		run()
	}
	return nil
}

// Of returns the transaction of db in ctx, or nil. A nil db means each database.
func Of(ctx context.Context, db *sql.DB) *sql.Tx {
	if t := current(ctx); t != nil && (db == nil || t.db == db) {
		return t.tx
	}
	return nil
}

// AfterCommit runs fn when the transaction in ctx commits, or now without one.
func AfterCommit(ctx context.Context, fn func()) {
	if t := current(ctx); t != nil {
		t.afterCommit = append(t.afterCommit, fn)
		return
	}
	fn()
}

// Abort makes the transaction in ctx fail, also when the caller ignores err.
func Abort(ctx context.Context, err error) {
	if t := current(ctx); t != nil && t.failed == nil {
		t.failed = err
	}
}

// Detach returns a ctx without the transaction, for work that continues after the commit.
func Detach(ctx context.Context) context.Context {
	return context.WithValue(context.WithoutCancel(ctx), key{}, (*transaction)(nil))
}
