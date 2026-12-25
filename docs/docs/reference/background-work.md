---
title: Background work
description: Options, storage, limits and startup errors of events, jobs, schedules and live events.
---

# Background work

The guides [Events](../guide/events.md), [Jobs](../guide/background-work.md), [Schedules and long tasks](../guide/schedules.md) and [Live events](../guide/live-events.md) explain these parts. This page lists them.

```go title="services/task.go"
func (s *TaskService) RegisterHandlers(h *gusset.Handlers) {
	h.Job(s.mailAssignee, gusset.HandlerOptions{Attempts: 5})
	h.Job(s.mailDueTask)
	h.Schedule("0 7 * * *", s.mailTasksOfToday)
	h.Schedule("0 3 * * *", s.clean)
}
```

## Handlers

| Method of `gusset.Handlers`        | When the method of your service runs                                                       |
| ---------------------------------- | ------------------------------------------------------------------------------------------ |
| `Job(fn, options)`                 | One time for each job                                                                      |
| `Event(fn)`                        | Inside `Publish`, in the process that publishes                                            |
| `AnyEvent(fn)`                     | Inside each `Publish`, [before the `Event` handlers](../guide/events.md#record-each-event) |
| `EventEverywhere(fn)`              | In each process, after the commit                                                          |
| `Every(interval, fn, options)`     | At the start of a process, and then after each interval                                    |
| `Schedule(times, fn, options)`     | At the times of the expression                                                             |
| `ScheduleFunc(times, fn, options)` | The same, but the expression can change while the application runs                         |
| `Run(fn, options)`                 | All the time                                                                               |

[Interfaces](interfaces.md#gussethandlers) has the signatures of these methods.

## Handler options

`gusset.HandlerOptions` is for jobs and schedules.

| Field                   | Default                                             | Meaning                                                                                                             |
| ----------------------- | --------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------- |
| `Name string`           | From the type of a job, or the method of a schedule | The [name in the database](../guide/background-work.md#change-a-job-later)                                          |
| `Attempts int`          | 10, for a schedule 3                                | Number of attempts                                                                                                  |
| `Timeout time.Duration` | 1 minute                                            | Time for one attempt. Then `ctx` ends.                                                                              |
| `Workers int`           | The shared 10                                       | Largest number of this handler at one time in one process                                                           |
| `WritesOnce bool`       | `false`                                             | Runs in the [transaction that finishes the job](../guide/background-work.md#write-to-the-database-exactly-one-time) |

`gusset.RunOptions` is for long tasks. It has one field: `EachProcess bool`.

The wait after attempt _n_ is *n*⁴ seconds, with a random change of 10%:

| After attempt | 1   | 2    | 3    | 4     | 5      | 6      | 7      | 8      | 9       |
| ------------- | --- | ---- | ---- | ----- | ------ | ------ | ------ | ------ | ------- |
| Wait          | 1 s | 16 s | 81 s | 4 min | 10 min | 22 min | 40 min | 68 min | 109 min |

A long task that fails starts again after 1 s, then 2 s, and at most 1 minute.

## Methods to send work

| Call                                  | What it does                                                                                                                  |
| ------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `events.Publish(ctx, event)`          | Calls the `AnyEvent` handler and the `Event` handlers, and sends the event to the `EventEverywhere` handlers after the commit |
| `jobs.Enqueue(ctx, job, options)`     | Adds a job, in the transaction of `ctx`                                                                                       |
| `jobs.EnqueueAll(ctx, jobs, options)` | Adds a list of jobs of one type with one statement                                                                            |
| `jobs.RunSchedule(ctx, name)`         | Starts a schedule now                                                                                                         |
| `jobs.GaveUp(ctx)`                    | Returns at most 1,000 jobs that gave up, the newest first                                                                     |
| `jobs.Retry(ctx, ids...)`             | Runs them again, with all their attempts                                                                                      |
| `jobs.Forget(ctx, ids...)`            | Deletes them                                                                                                                  |

`events` is a `*gusset.Events`, and `jobs` is a `*gusset.Jobs`. A constructor asks for them.

| Field of `gusset.EnqueueOptions` | Meaning                                |
| -------------------------------- | -------------------------------------- |
| `Delay time.Duration`            | Starts the job later                   |
| `Unique bool`                    | Drops the job while an equal job waits |

A `gusset.GaveUp` has the fields `ID`, `Handler`, `Payload`, `Error`, `Attempts` and `At`.

## Where jobs are stored

|                                                | In memory (default)                                       | `river.Module(river.SQLite)`            | `river.Module(river.Postgres)`          |
| ---------------------------------------------- | --------------------------------------------------------- | --------------------------------------- | --------------------------------------- |
| Work that waits when the process stops         | Is lost                                                   | Runs at the next startup                | Runs in a different process             |
| Work that runs when the process stops          | Has 5 seconds, then is lost                               | Runs again                              | Runs again                              |
| After a rollback of `gusset.Tx`                | Nothing is sent                                           | Nothing is sent                         | Nothing is sent                         |
| A failure at the moment of the commit          | Can lose the job                                          | The rows and the job are saved together | The rows and the job are saved together |
| A schedule whose time was missed               | The next time                                             | One run at startup                      | One run at startup                      |
| Many processes                                 | No. Each process has its own jobs and runs each schedule. | No                                      | [Yes](../guide/processes.md)            |
| [Commands](../guide/commands.md) can send work | No, this is an error                                      | Yes                                     | Yes                                     |
| `WritesOnce`                                   | Stops the startup                                         | Yes                                     | Yes                                     |
| `Only`                                         | Stops the startup                                         | Stops the startup                       | Yes                                     |

- Attempts, delays and order keys work in the same way in all three. In memory, they work only until the process stops.
- The module needs a constructor for `*sql.DB`. It adds the tables `river_…` and `gusset_schedule` with its own `Migrate`.
- `river.Postgres` needs the driver `github.com/jackc/pgx/v5/stdlib`. `river.SQLite` works with the driver `ncruces/go-sqlite3`, and other drivers are not tested.

## Web and background processes

[`Only`](../guide/processes.md#separate-web-and-background-work) selects the work of a process.

|                                                                         | `web` | `background`            |
| ----------------------------------------------------------------------- | ----- | ----------------------- |
| Routes and live connections                                             | Yes   | Only health and metrics |
| Send jobs and events                                                    | Yes   | Yes                     |
| `EventEverywhere` handlers                                              | Yes   | Yes                     |
| `Event` and `AnyEvent` handlers, for events that this process publishes | Yes   | Yes                     |
| Jobs, schedules, `h.Run`                                                | No    | Yes                     |
| `Migrate`, `OnStart`, `OnStop`                                          | Yes   | Yes                     |

## Limits of live events

| Limit                                     | Default                        | At the limit                                                  | Field of `web.Config.Live`    |
| ----------------------------------------- | ------------------------------ | ------------------------------------------------------------- | ----------------------------- |
| Events that wait for one slow client      | 256                            | The server closes that connection. Other clients do not wait. | `Queue`                       |
| Time to write one event                   | 10 s                           | The server closes the connection                              | `WriteTimeout`                |
| Ping interval and timeout                 | 25 s and 20 s, as in Socket.IO | The server closes the connection                              | `PingInterval`, `PingTimeout` |
| Time between two checks of the sign-in    | 5 minutes                      | The server does the sign-in again                             | `CheckInterval`               |
| JSON of one event                         | 1 MB                           | `Publish` returns an error, and the transaction rolls back    | None                          |
| Packet from a client                      | 16 KB                          | The server closes the connection                              | None                          |
| Time of a function of `On`, and of a hook | 10 s                           | Its `ctx` ends                                                | None                          |

## Connection errors of live events

| What the client sees                                               | Reason                                                                                  | Does it try again?                             |
| ------------------------------------------------------------------ | --------------------------------------------------------------------------------------- | ---------------------------------------------- |
| `connect_error` with `error.data`, an error with status 401 or 403 | The sign-in refused the user                                                            | No. Call `socket.connect()` after the sign-in. |
| `connect_error` "websocket error" or "xhr poll error"              | Wrong origin (403), wrong transport (400), or the server is not ready (503)             | Yes                                            |
| `disconnect` with "io server disconnect"                           | The session ended                                                                       | No                                             |
| `disconnect` with "transport close" or "transport error"           | Network failure, restart, slow client, or a poll that reached a different process (400) | Yes                                            |

A browser adds the cookie for a page of each site. So the server compares the `Origin` of the browser with the host of the request. The same host can always connect. A client without `Origin`, such as a mobile application, also can. A reverse proxy must keep the `Host` header, or send [`X-Forwarded-Host`](../operate/proxy.md#if-gusset-refuses-your-own-site).

## Startup errors

| Mistake                                                     | Message                                                                                                                       |
| ----------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| Two handlers for one job                                    | `job events.MailAssignee has two handlers`                                                                                    |
| One method two times                                        | `handler name "services.TaskService.clean" is used two times`                                                                 |
| A function without a name                                   | `services.TaskService.RegisterHandlers.func1 has no stable name. Use a method, or set HandlerOptions.Name`                    |
| Two `AnyEvent`                                              | `AnyEvent is called for services.HistoryService.record and for services.AuditService.record. Keep one`                        |
| Wrong expression                                            | `services.TaskService.clean: schedule "0 3 * *": expected exactly 5 fields, found 4: [0 3 * *]`                               |
| An interval with a part of a second                         | `services.TaskService.refresh: Every needs whole seconds, got 1.5s`                                                           |
| A negative option                                           | `events.MailAssignee: Attempts, Timeout and Workers must not be negative`                                                     |
| `WritesOnce` with jobs in memory                            | `events.CloseProject has WritesOnce, but the jobs are in memory. Add river.Module, or remove WritesOnce`                      |
| `river.Module` without a constructor for `*sql.DB`          | `river.engine needs *sql.DB, and no module builds it. Add its constructor to a layer`                                         |
| `Only` with jobs in memory                                  | `Only is "web", but the jobs are in memory, and no other process gets them. Remove Only, or add river.Module(river.Postgres)` |
| `Only` and an `EventEverywhere` handler, without the module | `Only is "web", and EventEverywhere handlers need all processes. Add broadcast.Postgres()`                                    |
| `Only` and live events, without the module                  | `live /api/live: Only is "web", and live events must reach the browsers of all processes. Add broadcast.Postgres()`           |
| Two `Connect`                                               | `live /api/live: Connect is called two times. Remove one`                                                                     |
| Two functions for one hook                                  | `live /api/live: OnJoinRoom or OnLeaveRoom is called two times. Remove one`                                                   |
| The type in `Connect` has no sign-in                        | `live /api/live: Connect needs services.CurrentUser, and no RegisterInputs resolves it`                                       |
| The user in `Connect` of a public endpoint                  | `live /api/live: the endpoint is public, so Connect has no services.CurrentUser. Use web.SignedIn`                            |
| Two functions for one event of the client                   | `live /api/live: On "openProject": it has two functions`                                                                      |
| An unknown transport                                        | `live /api/live: unknown transport "udp". Use web.WebSocket or web.Polling`                                                   |
| Two live events have one name                               | `live /api/live: two live events have the name "TasksDone". Give one a Name in web.LiveOptions`                               |
| A name that Socket.IO uses                                  | `live /api/live: live event name "connect" is reserved by Socket.IO`                                                          |

These errors come at the first call:

| Mistake                              | Message                                                                                                                   |
| ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------- |
| A job without a handler              | `no handler for job events.MailAssignee. Bind one with h.Job`                                                             |
| `Unique` for a job with an order key | `job events.SendToCalendar has an OrderKey, so it cannot be Unique`                                                       |
| A command sends a job in memory      | `a command has its own process, and jobs in memory do not leave it. Add river.Module to send work to events.MailAssignee` |
| A circle of events                   | `circle of events: events.UserDeleted -> events.ProjectDeleted -> events.UserDeleted. Use a job for one of them`          |
