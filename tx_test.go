package gusset_test

import (
	"context"
	"errors"
	"testing"

	"github.com/bwees/gusset"
)

func TestAPanicRollsBack(t *testing.T) {
	db, err := openDatabase(t)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE users (name TEXT)"); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() { _ = recover() }()
		_ = gusset.Tx(t.Context(), db, func(ctx context.Context) error {
			gusset.AfterCommit(ctx, func() { t.Error("the work for the time after the commit ran") })
			if _, err := gusset.Conn(ctx, db).ExecContext(ctx, "INSERT INTO users (name) VALUES ('ann')"); err != nil {
				t.Error(err)
			}
			panic("broken")
		})
	}()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows, %v", n, err)
	}
}

func TestATransactionBelongsToOneDatabase(t *testing.T) {
	one, err1 := openDatabase(t)
	two, err2 := openDatabase(t)
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	defer two.Close()
	err := gusset.Tx(t.Context(), one, func(ctx context.Context) error {
		if gusset.Conn(ctx, two) != gusset.Querier(two) || gusset.Conn(ctx, one) == gusset.Querier(one) {
			t.Error("Conn returns the transaction of a different database")
		}
		return gusset.Tx(ctx, two, func(context.Context) error { return nil })
	})
	const want = "gusset.Tx is inside a transaction of a different database. Start it with a ctx from outside"
	if err == nil || err.Error() != want {
		t.Error(err)
	}
	if gusset.CurrentTx(t.Context()) != nil {
		t.Error("a transaction without gusset.Tx")
	}
}
