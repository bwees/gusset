---
title: Deploy
description: Run one process on SQLite or many on Postgres, and replace a version without lost work.
---

# Deploy

An application is one binary with environment variables. How you replace it with a new version depends on the database.

- **SQLite:** stop the old process, and then start the new one.
- **Postgres:** run the old and the new version together for a short time.

gusset runs on Linux, and on macOS for development. Windows is not supported. The tests of gusset use Postgres 18.

## Run one process on SQLite

With `river.Module(river.SQLite)`, a SQLite file has one server process. A second server stops immediately:

```
error: a different process runs the application with /data/todo.db. SQLite permits one: stop the other process first
```

So stop the old process before you start the new one. Docker Compose does this. On Kubernetes, use a `Deployment` with `strategy: Recreate` and one replica.

The first process locks the file `todo.db.lock` before `Migrate`. The operating system removes the lock when the process ends, also after a kill. The file itself stays, and you do not need to delete it.

:::warning
Use a local disk. The lock does not work on a network drive, and SQLite itself can lose data there.
:::

[Commands](../guide/commands.md) such as `todo reset-password` can run next to the server.

## Run many processes on Postgres

Add the modules for [many processes](../guide/processes.md). All processes can then start at the same time. One of them takes a lock and calls `Migrate`. The others wait for the lock. Then they call `Migrate` too, and find nothing to do.

### Permit the old version

During a deployment, the old version still runs when the new one changes the tables. A migration must thus permit the old version. For example, add a new column first, and remove the old one in the next version. Jobs have the [same rule](../guide/background-work.md#change-a-job-later).

### Count the connections

Each process needs these connections to Postgres:

| Connections of one process                                                | Number                             |
| ------------------------------------------------------------------------- | ---------------------------------- |
| Your pool. One of its connections holds the locks of the process.         | Your `SetMaxOpenConns`, at least 4 |
| `LISTEN` for new jobs, with `river.Module`                                | 1                                  |
| `LISTEN` for `EventEverywhere` and live events, with `broadcast.Postgres` | 1                                  |

[Set the limit of the pool](../guide/database.md#select-a-driver). Without it, Go opens connections without a limit. Postgres permits 100 connections by default. This is sufficient for 4 processes with 20 connections in each pool. gusset takes the address for `LISTEN` from your `*sql.DB`.

:::warning
If PgBouncer is in transaction mode, locks and `LISTEN` do not work, and jobs can run two times. Use session mode, or connect directly to Postgres.
:::

### Share one database

Two applications can use one database if each has its own schema. Set it in the address: `postgres://.../db?search_path=todo`. They do not see the locks, jobs or events of each other.

## Check the health

Small Docker images have no `curl`, so use the command of the binary:

```dockerfile
HEALTHCHECK CMD ["/todo", "health"]
```

It returns 0 if the running application is ready. On Kubernetes, use the addresses [`/livez` and `/readyz`](../guide/observability.md#check-the-health).

## Shut down

`SIGTERM` starts these steps:

1. `/readyz` answers 503.
2. gusset waits for `STOP_DELAY`, which is 0 seconds by default.
3. The web server finishes its requests, and the live connections close.
4. The process takes no new background work and starts no schedule.
5. Handlers that run have 5 seconds to finish. Then their `ctx` ends, and they have 2 seconds to return.
6. `OnStop` runs, and then the database closes.

On Kubernetes, set `STOP_DELAY` to about 5 seconds, so that the proxy stops new requests first.

A shutdown does not count as an attempt. With `river.Module`, the work runs again in the next process or at the next startup. With jobs in memory, it is lost.

The clients of live events connect again after a random time of 0.5 to 1.5 seconds, so they do not come back in one moment.

### Stop from your code

A component can ask for `*gusset.Process` and call `Stop`, for example to restore a backup:

```go source="process_test.go"
func (s *BackupService) Restore(_ context.Context, in Restore) (gusset.None, error) {
	if err := os.WriteFile(s.next, in.Backup, 0o600); err != nil {
		return gusset.None{}, err
	}
	s.process.Stop()
	return gusset.None{}, nil
}
```

`Stop` starts the steps above and returns at once, so the handler can still send its response. A second call does nothing. After the last step, `gusset.Main` returns, and the database is closed. Your `main` can then replace the file and start the binary again with `syscall.Exec`. `gusset.Main` also returns after a signal, so look for the new file first.

In a test, the application continues to run, and `a.StopRequested()` returns `true`.

## Next

- [Behind a proxy](proxy.md): tell gusset the address of the proxy.
- [Upgrade](../project/upgrade.md): change the version of gusset.
