---
title: Database
description: Open a database, change its tables at startup, and use one transaction in all layers.
---

# Database

gusset has no database of its own. You select the database and the library for queries. The database is then a normal component: a constructor opens it, and each repository asks for it.

```go title="database/database.go"
func Open(c config.DB) (*sql.DB, error) { return sql.Open("sqlite3", "file:"+c.File+settings) }
```

`*sql.DB` is the one type that gusset and your library share. gusset closes it last, after all `OnStop` methods. It closes each component that has `Close() error` and no `OnStop`.

`sql.Open` does not connect. The first query does.

## Select a driver

**For SQLite,** the example uses the driver `github.com/ncruces/go-sqlite3/driver` and these settings:

```go title="database/database.go"
const settings = "?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)"
```

Do not remove `_txlock=immediate`. Without it, a transaction that reads first and then writes can fail.

**For Postgres,** use the driver `github.com/jackc/pgx/v5/stdlib`, and set the size of the pool:

```go source="app_test.go"
db, err := sql.Open("pgx", c.URL)
if err != nil {
	return nil, err
}
db.SetMaxOpenConns(20)
return db, nil
```

## Create and change the tables

If a component has the method `Migrate`, gusset calls it at each startup, before all other work. No request and no job ever sees old tables:

```go
func (t *Tables) Migrate(ctx context.Context) error {
	_, err := t.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tasks (id INTEGER PRIMARY KEY, title TEXT NOT NULL)`)
	return err
}
```

This is sufficient for the first version. When the tables change later, call a [migration tool](../reference/libraries.md) in this method. The todo application does this:

```go title="database/database.go"
func (d *DB) Migrate(ctx context.Context) error {
	return migrate.Up(ctx, d.tables, migrate.Config{FS: migrations, Dir: "migrations"})
}
```

An error stops the startup. Each component can have `Migrate`, and gusset starts with the components that others ask for. With [`river.Module`](background-work.md#keep-jobs-after-a-restart), only one process at a time runs this step. Without it, use the lock of your migration tool.

The command `todo migrate` only changes the tables, and then closes the database. Other [commands](commands.md) do not call `Migrate`.

## Use a transaction

A user gets a task, and must get a mail about it. If the process stops between these two steps, the mail never leaves. So the service saves the user and adds the job in one transaction:

```go title="services/task.go"
return gusset.None{}, gusset.Tx(ctx, s.db, func(ctx context.Context) error {
	if err := s.tasks.Assign(ctx, task.ID, in.AssigneeID); err != nil {
		return err
	}
	return s.jobs.Enqueue(ctx, events.MailAssignee{TaskID: task.ID})
})
```

`nil` commits. An error or a panic rolls back. The service begins the transaction, because it knows which changes belong together.

The transaction is in the inner `ctx`. Give this `ctx` to each call. A call with the outer `ctx` is not in the transaction.

[Jobs](background-work.md) and [live events](live-events.md) leave only after the commit. The handlers of [events](events.md) run inside the transaction. For work of your own after the commit, such as the removal of a file, call `gusset.AfterCommit(ctx, fn)`.

A `gusset.Tx` inside a different `gusset.Tx` joins the outer one. If the inner one fails, both roll back, also when the outer function ignores the error.

Do not wait for a network in a transaction. On SQLite, no other write can occur during this time.

## Write a query

In a repository, call `gusset.Conn` for each query. It returns the transaction in `ctx`, or the database if there is none:

```go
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
```

The result of `Conn` has the methods that `*sql.DB` and `*sql.Tx` both have, such as `QueryContext`.

:::warning
If a repository uses `r.db` directly, its query is not in the transaction. On SQLite, such a write waits for 5 seconds and then fails.
:::

## Use an ORM

An ORM works if it accepts an existing `*sql.DB` and an existing `*sql.Tx`. `gusset.CurrentTx(ctx)` returns the transaction, or `nil`. Put both in one component, and give this component to the repositories:

```go title="database/database.go"
// Tables uses the transaction in ctx, if there is one.
func (d *DB) Tables(ctx context.Context) *schema.Tables {
	tx := gusset.CurrentTx(ctx)
	if tx == nil {
		return d.tables
	}
	tables, err := ant.UseTx(d.tables, tx)
	// ...
	return tables
}
```

A repository then starts each query with `r.db.Tables(ctx)`.

Some ORMs open the database themselves, and return a type of their own. Add a second constructor, so that gusset also finds the `*sql.DB`. This is the code for [`gorm`](https://pkg.go.dev/gorm.io/gorm):

```go
func OpenSQL(db *gorm.DB) (*sql.DB, error) { return db.DB() }

// Tables uses the transaction in ctx, if there is one.
func (r *TaskRepository) Tables(ctx context.Context) *gorm.DB {
	db := r.db.WithContext(ctx)
	if tx := gusset.CurrentTx(ctx); tx != nil {
		db.Statement.ConnPool = tx
	}
	return db
}
```

`gorm.Open` connects in the constructor. So each [command](commands.md) also opens the database, and the folder of a SQLite file must exist before.

Do not begin a transaction with the ORM. gusset does not see it, so a job leaves before the commit.

## Return an error that the client understands

An error of the database becomes a 500 with the code `internal`, and its text goes only to the log. If the client can do something, the repository returns an [`apperr` error](errors.md):

```go
if errors.Is(err, sql.ErrNoRows) {
	return apperr.NotFound("task %d not found", id)
}
```

Return `apperr.Conflict` for a value that must be unique. The driver has the code of this error.

## Next

- [Events](events.md): let a different service write in the same transaction.
- [Jobs](background-work.md): do work after the commit.
