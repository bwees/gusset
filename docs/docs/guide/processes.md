---
title: Processes
description: One process on SQLite, many processes on Postgres, and what occurs when one is killed.
---

# Processes

One process is sufficient for many applications. If you need more power, or a server that can fail, run many processes of the same binary on one Postgres database. Your code stays the same. You only add two modules:

```go source="app_test.go"
Modules: []gusset.Module{todo, web.Module(c.Web), river.Module(river.Postgres), broadcast.Postgres()},
```

`river.Module` puts the [jobs](background-work.md) in the database, where all processes see them. `broadcast.Postgres` sends messages between the processes. All processes with the same Postgres database and the same schema are a **group**. You do not configure it.

:::warning
Without the two modules, two processes do not know each other. Then each one runs each schedule, and a browser gets only the live events of its own process. gusset cannot find this mistake.
:::

With jobs in memory or on SQLite, use one process.

## Know what runs where

|                              | One process  | Many processes on Postgres    |
| ---------------------------- | ------------ | ----------------------------- |
| Routes                       | This process | Each process                  |
| A job                        | This process | One process                   |
| An `Event` handler           | This process | The process that publishes    |
| An `EventEverywhere` handler | This process | Each process                  |
| A run of a schedule          | This process | One process                   |
| `h.Run`                      | This process | One process                   |
| `h.Run` with `EachProcess`   | This process | Each process                  |
| Live events                  | Its browsers | The browsers of all processes |
| `Migrate` at startup         | This process | One process at a time         |

Three rules make this possible:

- Do not keep data only in the memory of a process. A cache needs an [`EventEverywhere`](events.md#clear-a-cache-in-each-process) handler and a time limit.
- `Workers: 1` is a limit for one process, not for the group. For one job at a time in the group, use a job without fields and [`Unique`](background-work.md#delay-a-job-or-send-it-one-time).
- The clocks of the machines must be correct. The process with the earliest clock starts a schedule.

## Send messages between processes

Live events and `EventEverywhere` handlers need a message to each process. `broadcast.Postgres` sends it with `NOTIFY` of Postgres, through the `*sql.DB` of your application. It needs no table and no other server. In [`gusset.Tx`](database.md#use-a-transaction), a message leaves only after the commit.

The module does not need `river.Module`. An application with jobs in memory can use it for live events.

For a different system, such as Redis, write a component with the two methods of the interface `gusset.Broadcaster`.

## Separate web and background work

Background work can use all processors of a machine, so that requests become slow. On Postgres, some processes can do only web, and others only background work. Set `Only` from your configuration:

```go source="app_test.go"
type Config struct {
	// ...
	Only gusset.Work `env:"ONLY"` // "web", "background", or empty for both
	// ...
}
// ...
func New(c Config) gusset.App {
	return gusset.App{
		Only:    c.Only,
		Modules: []gusset.Module{todo, web.Module(c.Web), river.Module(river.Postgres), broadcast.Postgres()},
	}
}
```

By default, each process does all work. A `web` process sends jobs but runs none, and also runs no schedules and no long tasks. A `background` process has only the routes for health and metrics. The [reference](../reference/background-work.md#web-and-background-processes) has the complete table.

A group needs at least one process that does background work. If there is none, the work waits, and each web process writes a warning every 30 seconds.

## When a process is killed

`kill -9`, a crash or a power failure gives a process no time to stop. With `river.Module`, no work is lost.

On Postgres, a different process does the work of the killed one. Its jobs start again after about 6 seconds, also when their handler has a limit of hours. Its long tasks continue after about 1 second. All other jobs and schedules continue in the other processes. Jobs with a delay, and attempts with a wait of more than 5 seconds, can wait 15 seconds more.

On SQLite, there is no other process. The jobs that ran start again at the next startup, before new work. The long tasks, schedules and other jobs also continue then.

The attempt of the killed process counts. A job that kills its process thus gives up at some time, and does not stop the application without end.

A handler can finish its work immediately before the kill. It then runs again. Each handler must [permit this](background-work.md#permit-a-second-run).

### When a process loses the network

A process can live but lose its network. After about 6 seconds, the others think that it is dead, and they do its jobs. The first process can still run them, so a handler can run two times at the same time. [`WritesOnce`](background-work.md#write-to-the-database-exactly-one-time) stays correct, because only one attempt can commit.

A handler that ignores its `ctx` also blocks its job. The work starts again one minute after the longest `Timeout` of all handlers.

If a process loses its connection to Postgres, it stops its long tasks. It tries again each second, and then continues.

## Next

- [Deploy](../operate/deploy.md): start, replace and connect the processes.
- [Jobs](background-work.md): where jobs are stored.
