package gusset_test

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
)

type TaskRepository struct{ db *sql.DB }

func (r *TaskRepository) Assign(ctx context.Context, task, user int64) error {
	result, err := gusset.Conn(ctx, r.db).ExecContext(ctx, "UPDATE tasks SET assignee_id = $1 WHERE id = $2", user, task)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return apperr.NotFound("task %d not found", task)
	}
	return nil
}

func ExampleTx() {
	ctx := context.Background()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		panic(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // each connection to :memory: is a new database
	if _, err := db.Exec("CREATE TABLE tasks (id INTEGER PRIMARY KEY, assignee_id INTEGER); INSERT INTO tasks (id) VALUES (1)"); err != nil {
		panic(err)
	}
	tasks := &TaskRepository{db: db}
	fmt.Println(gusset.Tx(ctx, db, func(ctx context.Context) error {
		gusset.AfterCommit(ctx, func() { fmt.Println("committed") })
		return tasks.Assign(ctx, 1, 7)
	}))
	fmt.Println(gusset.Tx(ctx, db, func(ctx context.Context) error {
		gusset.AfterCommit(ctx, func() { fmt.Println("never") })
		return tasks.Assign(ctx, 2, 7)
	}))
	// Output:
	// committed
	// <nil>
	// task 2 not found
}
