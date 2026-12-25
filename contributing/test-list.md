# Test list

This page is for a person who builds or changes gusset. [How gusset tests itself](quality.md) has the rules for the list. Each section says what is tested, and what is not.

## Components and layers

Tested:

- No rules, rules for all layers, rules for one layer, a rule that permits its own layer, an empty layer, and a wrong name.
- A rule through an interface, also when a fake replaces it.
- A fake does not hide a missing real component.
- The todo application with its seven layers.
- The order of `Migrate`, `OnStart`, `OnStop` and `Close`, and what occurs when one of them returns an error, or when a stop arrives during the start.
- Each row of the [startup errors](../docs/docs/reference/interfaces.md#startup-errors), with the complete message. All errors are in one result.

## First application

A test follows the page from an empty folder: it builds the first step and the complete application, runs the test of the page, and sends each request with the same answer.

## Template

CI of the [template](../docs/docs/project/template.md) runs its tests and builds the server and the web application.

Not tested:

- The image, and the page in a browser.

## Processes

Tested with real processes:

- **Postgres, two processes, `kill -9` during 80 jobs:** all jobs completed. The handler had a limit of 30 minutes, and its lost jobs were done 7.3 s after the kill. Each `WritesOnce` job wrote one time. The long task moved after 0.8 s.
- **Postgres, three processes that start at the same time on an empty database:** no error in `Migrate`. A schedule of 1 second ran one time each second. Each process got an `EventEverywhere` event.
- **Postgres ends the connection that holds the locks:** the long task started again, and all jobs completed.
- **Postgres, a web process and later a background process:** the web process ran no handler.
- **SQLite, `kill -9` and a new start:** all jobs completed, and each `WritesOnce` job wrote one time.
- **SQLite, a second server:** it stopped after 3 ms, and the first one continued.
- **SQLite, a command next to the server:** the server did its jobs.

- **`Only: "background"`:** the process has only the addresses for health and metrics.

Not tested:

- A process that is paused for 10 seconds, and one that loses the network.
- A restart of Postgres while two processes work.
- Two versions of the application at the same time, with a new handler.
- Two applications in two schemas of one database.
- The lock file on macOS.

## Routes and errors

Tested:

- The user and the permission come before the body. An error of the database during the sign-in is a 500, not a 401.
- Each source of an input, lists, defaults, fixed values, embedded structs, and the difference between missing and null.
- All wrong fields are in one response, and the response does not contain the values.
- An upload reaches the handler while the client still sends it. The limit and a wrong content type give 413 and 415.
- Each kind of output, `Range`, gzip, and a status that is not in the list.
- A `PATCH` that changes only the sent fields, a list with a cursor, and a handler that selects its status.
- Your own codes, the text of an internal error, a panic, the timeout, and unknown routes and methods.
- Trusted and untrusted proxies.
- `WEB_ORIGINS`: a change, a preflight request and a refused request, from an origin in the list and from others. A wrong scheme and wrong values. A WebSocket from each of them. `*` with a token, with a cookie, and without a sign-in.
- A body that never arrives, for each kind of route and for the health checks. A client that stops reading a file or bytes, a slow client that gets all of it, a handler with its own limit, and a slow handler.
- The rate limit: each address, IPv6 networks, `Retry-After`, the time after which a request is free, and a sign-in with six wrong passwords.
- The files of the web application, the fallback for each kind of `Accept`, the compressed files and the cache headers. A command without the files.
- No path in the log: a route, a plain handler with a panic, a stream that fails, and an unknown path.
- The public host from a trusted proxy, and one warning for a proxy that is not in the list.
- `HEAD` for a stream, the status of a `web.File`, and `gzip;q=0`.
- The access rule in the OpenAPI document.
- A union in JSON lines: a known type, an unknown type, the document, and an error after the first line. Fixed values of an integer type.
- A normal `http.Handler`: the access rule, the rate limit, the body limit, a WebSocket and a flush.
- An error in the middle of a `web.Stream`, and a `Size` that is too small or too large.
- A route with `Root`: the content policy, the `ETag`, a continued download of a changed file, the errors and the document.
- A cookie over HTTP and over HTTPS, and a removed cookie.
- By hand, in Chromium 158: a script in an uploaded HTML file does not run, and the browser shows a PDF with the same policy.
- An input without a type name.
- Most startup errors. A test also finds the text of each documented message in the source.
- The status and the code of each row of [Error codes](../docs/docs/reference/errors.md), and that no code is missing on the page.

Not tested:

- The limits for the time to read, with a slow client on a real connection.
- A browser: an upload with `fetch`, and requests with a cookie from a different site.
- A rate limit with many clients at the same time, and its memory after many addresses.

## Uploads in parts

Tested:

- **`tus-js-client` 4.3.1, over a real connection:** 5 MB in 5 parts, with a lost connection in the middle of a part and a new server at the same moment. An empty file, an error of `Save` and a second try, a file that `Save` refuses, one that `Start` refuses, and a cancelled upload.
- A restart with a different `UPLOAD_DIR`, a wrong offset, too many bytes, a lost last response, and a file of 70 MB.
- The removal of old uploads while 200 others are in use, and no ID in the log.
- A request that hangs, over a real connection. The next one stops it at once.
- The end after 24 hours without a new byte, with `Cancel`, and `DELETE`.
- The access rule for each part, the ID of an upload at a different route, and no value of the application in a response.
- The headers for a page of a different origin, a proxy that refuses `PATCH`, and the startup errors.
- By hand: `tus-js-client` in Chromium 158, from a page of a different origin, and with a browser that is offline for 20 seconds.

Not tested:

- A real proxy, such as Cloudflare or nginx, and a network drive.
- Two processes that share one folder.
- A disk that loses a write.
- The clients for iOS and Android.

## Sign-in

Tested:

- The user and the permission come before the body. An error of the database is a 500, not a 401.
- A public route with and without a user.
- The todo application: the first administrator, and sign-in with a cookie.
- Sessions: the end after 90 days without use and after 400 days with use, a short time limit, the removal of old rows, one write each hour, an error of the store, and a rollback.
- On Postgres, two applications with one table: a session of the first one works in the second one, and its end closes the live connection there.
- An API key: its permissions, and a route that no key can use.
- A cookie together with the token of a proxy, and an empty cookie.
- A guest who cannot write, and a new password that ends sessions and live connections.
- A user who changes the password. The sessions end, and the new password works.
- The startup errors, except `web.Needs` without `Can`.
- Passwords: a hash of bcrypt, a weak hash, five damaged hashes and their log lines, and the time for an unknown user.
- Wrong attempts: 100 at the same moment, the time until the next one, a correct attempt, and 20 addresses that try one account.

## Database

Tested, with jobs in memory and with `river.Module`:

- Commit, rollback, and an inner transaction that fails.
- A panic in `gusset.Tx`, and a second database.
- The order of `Migrate`, `OnStart`, `OnStop` and `Close`, and the command `migrate`.
- An ORM and plain SQL, in the two example applications.

## Events

Tested, with jobs in memory and in SQLite:

- An error of a handler: the publisher gets it, and the transaction rolls back, also when the publisher ignores the error.
- The rows and the job of a handler: saved after a commit, and not after a rollback.
- An `EventEverywhere` handler runs one time, after the commit. On Postgres 18, it runs one time in each of three processes.
- A handler that refuses a change, and a handler that adds a job.
- `AnyEvent`: it gets nested events in the order of the `Publish` calls, also its own ones, and when gusset builds the publisher first. An error, `gusset.GaveUp`, and no internal event of gusset.
- The circle and the startup error.

Not tested: the time limit of `EventEverywhere`.

## Jobs, schedules and long tasks

Tested, on SQLite and on Postgres 18:

- `WritesOnce`: a failed attempt writes nothing, and an old attempt with a different or an equal number is refused.
- One summary for equal jobs with a delay, a schedule with a function, and a schedule that starts with `RunSchedule`.
- Order keys: a failed job holds only its key, a waiting job uses no attempt, and the next one starts after it gave up. On Postgres, the order is the order of the commits.
- `Unique`: an equal job waits while one runs, and a third one is dropped.
- A due job runs one time, also when the test kit and River look for it at the same moment.
- Give up: the event, the list, `Retry`, `Forget`, and `GiveUp` without a second attempt.
- The time limit and its message.
- Schedules: a run each second, a pause, a change, no run at the first start, and one run for three missed days.
- `Every`: a run at each start and after each interval, also in memory, no second run while one waits, and an interval that is not correct. On Postgres, with three processes that start together and one that starts later.
- A stop gives the attempt back, also when it was the last one.
- The first five [startup errors](../docs/docs/reference/background-work.md#startup-errors), and `WritesOnce` with jobs in memory.
- In memory: the order, `Unique`, `GaveUp`, delays, schedules, no job after a rollback, and the error in a command.

- In memory: `Workers`, a slow handler that does not stop the others, the wait between attempts, a schedule that changes, a long task that fails and starts again, a stop that waits for a handler, and the log line for the jobs that it loses.

Not tested:

- All rules of [Change a job later](../docs/docs/guide/background-work.md#change-a-job-later).
- A change of the clock, and the days when clocks change.
- The deletion after 24 hours.
- The order of two senders of one key that commit at the same moment, in memory. The order of the jobs can then be different from the order of the commits.

## Live events

Tested:

- **Official client 4.8.4,** with only WebSocket, with only long-polling, and with the change from one to the other: sign-in, refusal, event, answer, reconnect, end of a session. With 20 clients, 5,000 events and about 40 forced losses, no client missed an event after `connect`.
- A different struct for the browser, and a different name for an event.
- One event for a connection in two rooms, and none for a different user.
- Commit and rollback, with jobs in memory, and a rollback for an event that is too large.
- A slow client is closed and counted, and a fast client gets each event.
- A missing pong, a wrong origin, a transport that is not permitted, an event that is too large, a poll that arrives two times.
- Long-polling from a page of an origin in `WEB_ORIGINS`, and from a different one.
- An event from a client: its input, its answer, a problem, a panic, and an unknown name. The first data comes before a newer event.
- The hooks and the numbers: a new connection, a change of the room, an error, a lost connection, a slow client, the end of the server, and a repeated check without a change.
- The check of the sign-in: new rooms, a database error, and an expired session.
- **Postgres 18, two listeners:** commit, rollback, two equal messages, a message of 720 KB, and a killed `LISTEN` connection.
- Two complete applications on one Postgres: the end of a session in one closes the connection in the other.
- Two complete applications with the test kit on one Postgres: a browser of the second one gets an event that the first one publishes in `gusset.Tx`, and nothing after a rollback.
- The OpenAPI document, and the TypeScript types with a wrong name and a wrong field.
- The startup errors of live events, except the one for `Only`.

Not tested:

- A real browser with a cookie. A reverse proxy in the tests: one time, by hand, Envoy with three processes and sticky sessions worked for long-polling and the change to WebSocket.
- The Swift, Kotlin and Dart clients.
- The startup error for `Only` without `broadcast.Postgres()`.
- More than 2,000 connections. With 2,000, one event to all took 15 ms on one machine.

## Tests of an application

Tested, on SQLite and in memory:

- The examples of the pages. They are tests of the todo application.
- A user and a visitor. A real sign-in, and a session that ends after 90 days.
- A handler that fails three times and then works. Work that gave up, with and without `GaveUp`.
- Work that gave up fails a test that never calls `Settle`.
- A delayed job runs at its time and not before. A schedule runs one time after three days.
- `Settle` waits for a slow `EventEverywhere` handler. The same tests pass with jobs in memory.
- A live event for one user, and the end of a connection.
- A changed configuration, a command and its error, and a file on the disk.
- The text of each [message](../docs/docs/reference/test-kit.md#messages). The tests use different names for the types.
- A fake for an interface that a constructor returns.

Not tested:

- All parts of the test kit on Postgres.
- A log line of a handler goes to the correct test when tests run in parallel.
- `a.Publish` for an event whose handler returns an error.

## Configuration and commands

Tested:

- Each supported type, with a correct and a wrong value. The message names the variable, not the field. All errors are in one result.
- The check tags: numbers, durations, lists, a secret and fixed values. An optional variable without a value, a wrong default and a wrong tag.
- `PORT`, with and without `WEB_ADDRESS`, and with a default of the application.
- An empty variable, `_FILE`: the value, a missing file, and both variables.
- A field without a tag, a variable with two fields, a type with two fields, and a variable of gusset.
- `Secret` in the command `config`, also as a default, and a password in a URL.
- The real binary: `serve`, `help`, `config`, `migrate`, `health`, `openapi`, your own command, wrong use, and the exit codes.

## Logs, metrics and health

Tested:

- The real binary: `/livez` and `/readyz` before, during and after the shutdown, `STOP_DELAY`, a request that ends during the shutdown, and `SIGTERM`, `SIGINT` and `Process.Stop`.
- The metrics of a request, an unknown path, a job and the live connections.
- The ID of a request in the log lines of its job, and an untrusted `X-Request-Id`.
- A metric of the application, and both forms of a log line.

Not tested:

- A panic has status 500 in the metric.
- The waiting jobs in both databases.
- A check that no secret or cookie is in the log.

## Interfaces

- Tested: one component has each method of the page [Interfaces](../docs/docs/reference/interfaces.md) and makes each call. It compiles, and the application accepts it.
- Not tested: a method in the source that is not on the page.

## Code of the pages

Tested:

- Each Go block with a file name is in this file of the example application, line by line. All other Go blocks are correct Go.
- The feature of the page [For AI agents](../docs/docs/guide/agents.md) compiles, and its test runs.
- Each link of this folder and of the README leads to a file that exists.

Not tested: the anchor of such a link. The build of the site checks the links and the anchors of the pages for users.

## Measured numbers

Measured on one VM with 6 cores, before the module had its present form:

|                                                     | SQLite | Postgres |
| --------------------------------------------------- | ------ | -------- |
| Delay from the commit to the start of a job, median | 27 ms  | 2 ms     |
| Empty jobs each second, 10 shared workers           | 1,600  | 5,000    |
| 10,000 jobs with `EnqueueAll`                       | 0.4 s  | 0.2 s    |
| 10,000 jobs with `Enqueue` in one transaction       | 3.2 s  | 2.5 s    |

## How it works inside

### Processes and jobs

- **A process that lives** holds a Postgres advisory lock with its ID. Each background process looks each second for running jobs of other processes, and tries their locks. A lock that is free for 5 seconds means that the process is dead. Its jobs become available again.
- **Long tasks** have one advisory lock. The process that holds it runs all of them.
- **Schedules** are in the table `gusset_schedule`. A process takes a run with one `UPDATE` that also compares the old time, so only one process can change the row.
- **Order keys** use the state `pending` of River. Only the first job of a key is available. The transaction that finishes it releases the next one. Each second, a process looks for a key where this did not occur.
- **Senders of one key** take an advisory lock on the key until they commit.
- **The lock file on SQLite** is a second SQLite file with an exclusive transaction. gusset opens it with the driver of your application.
- **Two partial indexes** on `river_job` find the active job and the waiting jobs of a key. gusset makes them after each migration of River, because River can remove them on SQLite.
- **`WritesOnce`** locks the row of the job at the start of the handler and checks its attempt. An old attempt gets an error and writes nothing.

### Live events between processes

- The function in `Send` runs one time, in the process that publishes. The message has the rooms, the name and the JSON.
- `pg_notify` runs in the transaction of the service. Each process has one connection with `LISTEN`, and sends each message to its own browsers.
- `NOTIFY` has a limit of 8,000 bytes. gusset divides a larger message into parts in the same transaction. Postgres keeps the parts together, and the receiver joins them. No table is necessary.
- The process sends a ping on an idle `LISTEN` connection every 30 s. So it finds a silent network failure after at most 40 s.
- Without `LISTEN`, the process refuses new browsers with the status 503.
- `NOTIFY` makes the commits of these transactions wait for each other. This is a limit for thousands of events each second (an estimate, not measured).

### Test kit

- **The clock:** `gusset.StoppedClock` is in `gusset.App` before the start. The engine sees that the clock is stopped. It then gives the time to River and does not wait between attempts.
- **`Settle`** asks the engine for jobs that are due and not done. Then it publishes an event of its own to an `EventEverywhere` handler. When this event returns, all earlier live events are with their connections.
- **`screen.Events`** asks the server for a namespace that does not exist. The answer comes after all earlier events, so no wait is necessary.
- **The log:** `slog` has only one default logger. The test kit puts the output of the test in `ctx`, and one handler sends each line to the correct test. Lines without `ctx` go to the error output.
