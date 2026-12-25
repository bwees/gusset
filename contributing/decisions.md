# Decisions

This page is for the owner of gusset. Here, "you" is the owner. The guides describe the result of each decision for a user.

You do not have to read this page. It is a record.

- A line with a mark, such as _You approved this_, is your decision.
- Each other line follows common practice, and needs no answer from you. If you do not agree with a line, comment on it in the pull request.

There is no open question.

## Components and layers

Page: [Components and layers](../docs/docs/guide/application.md).

- You choose the layers of your application and their names. gusset has no fixed ones. _Your idea._
- The rules between layers are optional. Without rules, each component can use each other one.
- Each component can have each `Register...` method. No method belongs to a layer.
- One struct for each interface. Two structs need a constructor that selects. _You approved this._
- `Migrate` and `OnStart` run in the order of the dependencies, and `OnStop` in the opposite order.
- A constructor only stores its parameters. Use `OnStart` for work.

## First application

Page: [First application](../docs/docs/guide/getting-started.md).

- This page starts with an empty folder, so that you see each part. For a real project, use the [template](../docs/docs/project/template.md).
- The example uses SQL and `database/sql`. gusset does not select a database library for you.
- The tutorial builds an application for notes. All other pages use the todo application. _You decided this._

## Template

Page: [Start from the template](../docs/docs/project/template.md).

- The template `bwees/stack` uses gusset. There is no second template.
- The example application is the application for notes that the template always had.
- The template selects the database, because gusset does not: SQLite, and `skudra-go/ant` for queries and migrations.
- A project does not get later changes of the template automatically.

The template does not have these parts yet:

- The todo application of this documentation.
- Jobs in the database, with `river.Module(river.SQLite)`.
- A backup of the database each night with a schedule. gusset has no backup, because it does not know your database.
- The web application in the Go binary. The Docker image then has one file.
- A client with `openapi-typescript` and `openapi-fetch`. _You approved this._

## Processes

Pages: [Processes](../docs/docs/guide/processes.md), [Deploy](../docs/docs/operate/deploy.md).

- Many processes need two modules: `river.Module(river.Postgres)` for jobs, and `broadcast.Postgres()` for messages between processes. _You approved this._
- With jobs in memory or on SQLite, use one process.
- SQLite: one process serves the application. A second one stops immediately with an error. _You approved this._
- Commands such as `reset-password` can run next to it. _You approved this._
- A component can stop the application with `*gusset.Process`. What `main` does after that, such as a restart, is code of the application.
- [Deploy](../docs/docs/operate/deploy.md) gets an example for Docker Compose, and a short one for Kubernetes. They come with the template, which does not have them yet.
- Postgres: many processes. Each does all work by default. `Only` makes a process for web or for background work.
- The work of a killed process starts again after about 6 seconds, also when the handler has a limit of hours.
- One process of the group runs the long tasks, not each process.
- Each process needs three connections of its own to Postgres. They do not work through PgBouncer in transaction mode.

## Routes

Pages: [Routes](../docs/docs/guide/routes.md), [Input](../docs/docs/guide/input.md), [Output](../docs/docs/guide/output.md), [Errors](../docs/docs/guide/errors.md), [OpenAPI and clients](../docs/docs/guide/api-document.md), [Web application](../docs/docs/guide/web-application.md), [Middleware](../docs/docs/guide/middleware.md), [Behind a proxy](../docs/docs/operate/proxy.md), [Web server](../docs/docs/reference/web.md).

- A route has three parameters: the path, the handler and the options. _You decided this._
- The access rule is an option that each route needs. Without it, the application does not start.
- gusset checks the user and the permission before it reads the body.
- An unknown JSON field is an error (422). A wrong name in a `PATCH` thus never looks like a success.
- `POST` answers 201, and a handler without output answers 204.
- The field that selects the type of the data is a union in the document. gusset does not check a union in an input, because an old server must accept a newer client.
- There is no function to register your own schema. `Values` and `Variants` are methods of the type, so the type and its schema cannot differ.
- gusset sends JSON lines after the last line is ready. An error is thus never in the middle of the content.
- A file upload is the raw body of the request, not a form. gusset gives it to the handler as a stream.
- A large file comes [in parts](../docs/docs/guide/uploads.md), with the protocol `tus` 1.0. It is stable since 2016, and has maintained clients. The new draft of the IETF still changes, and no maintained Go library has its last version. gusset can add it later on the same route. _You decided this._
- `tusd` receives the bytes. gusset keeps the locks in memory, calls `Save` before the last response, and removes old uploads.
- A normal `http.Handler` can be a route, with the same access rule. Real applications have protocols that do not fit an input and an output.
- A route with `Root` has no `/api` before its path, for a link that a person gets. All other parts are the same.
- Each typed route sends a content policy that permits nothing. A user can thus upload an HTML file, and no option is necessary.
- gusset does not know the public address of the application. A link in a mail uses a variable of the application, because an attacker can write each `Host`.
- Services return errors from the small package `apperr`. A service never imports `web`. _You approved the name._
- The API has no version in its path. Add fields and routes, and do not change old ones.
- Pages of other origins cannot use the API. `WEB_ORIGINS` lists the exceptions, and it is the only setting for CORS, changes and WebSockets. `*` permits all pages and refuses nothing, as the CORS packages of other frameworks do. _You decided that CORS is in the first version._
- `ReadTimeout` and `WriteTimeout` are in `web.Config`. _You decided this._ They are not the ones of `http.Server`, because those limit the complete request, and a long upload or download would fail.
- A route can have a rate limit for each client address, with the option `RateLimit`. _You decided this._ There is no limit for the complete server, because a proxy does this better.
- The limits are in memory. With three web processes, a client can thus send three times as many requests.
- Two libraries: `jub0bs/cors` for CORS and `golang.org/x/time/rate` for the limits. gzip and the static files use the standard library.

## Error codes

Page: [Error codes](../docs/docs/reference/errors.md).

- A code is a stable text, such as `not_found`. gusset does not use a URL as the `type` of an error.
- Codes have small letters with underscores.

## Sign-in

Pages: [Sign-in](../docs/docs/guide/sign-in.md), [Sessions](../docs/docs/guide/sessions.md), [Example: passwords and sessions](../docs/docs/guide/passwords-and-sessions.md).

- gusset has a hook: your function says who sends a request. Users and API keys are code of your application. _You decided this._
- The package `gusset/session` has the rules of a session, and a repository of your application is its store. The table stays yours, so it has your typed IDs and your own columns. _You decided this._
- The handler of the sign-in returns the cookie itself, so that the code shows it.
- An API key is a user in the hook, with the permissions of `Can`. gusset has no second system for keys.
- The package `gusset/secret` has the hash of a password, the hash of a token and a limit for wrong attempts. They are the same in each application, and an error in them is a security problem. _You decided this._
- After too many wrong attempts, the answer is a 429, and not a longer wait. 100 attempts at the same moment all wait the same time, so a wait stops only a polite attacker.
- gusset has three access rules: `web.Public`, `web.SignedIn` and `web.Needs`. There is no rule for administrators, because "administrator" is a permission of your application.
- The todo application shows one complete sign-in with passwords and sessions, in about 350 lines. Copy it, and change it as you like.

## Database

Page: [Database](../docs/docs/guide/database.md).

- gusset has no database, no queries and no migrations of its own. Your application selects them. _Your idea._
- A component can have `Migrate`. gusset calls it at the start, before all other work.
- `gusset.Tx` is the one way to begin a transaction. The transaction is in `ctx`.
- If an inner `gusset.Tx` fails, the outer one also fails.
- gusset closes each component that has `Close() error` and no `OnStop`.
- An error of the database is a 500, unless the repository returns an error of `apperr`.

## Events

Page: [Events](../docs/docs/guide/events.md).

- Events, [jobs](../docs/docs/guide/background-work.md) and [live events](../docs/docs/guide/live-events.md) are separate parts. _You approved this._
- `Publish` calls the handlers at once, in the same process. An error of a handler goes back to the publisher.
- An event is never stored and has no second attempt. For work that can fail, a handler adds a job.
- Event handlers have no priority numbers. A history uses `AnyEvent`, which gets each event before the `Event` handlers, in the order of the `Publish` calls. An application has one, because the first of two could publish an event before the second got the outer one.
- `EventEverywhere` is the exception for data in memory: this handler runs in each process.

## Jobs, schedules and long tasks

Pages: [Jobs](../docs/docs/guide/background-work.md), [Schedules and long tasks](../docs/docs/guide/schedules.md), [Background work](../docs/docs/reference/background-work.md).

- Jobs are in memory by default. `river.Module` keeps them in the database of your application.
- With the module, a handler runs **at least once**. The option `WritesOnce` makes its database writes occur only one time.
- Jobs are separate from [events](../docs/docs/guide/events.md). A service sends a job with `*gusset.Jobs`. _You approved this._
- `h.Every(10*time.Minute, s.refresh)` is for an interval, and `h.Schedule("0 3 * * *", s.clean)` is for set times. An interval usually means "now, and then again", so only `Every` runs at the start.
- After a stop of the application, a schedule runs one time for all runs that it missed.
- A handler has 10 attempts in about 4 hours. Each attempt has a limit of 1 minute.
- Work that gave up stays in the storage until a person or your code starts or deletes it.
- All handlers of a process share 10 workers. A slow handler needs its own `Workers`.
- No new library. The module uses [River](https://riverqueue.com). No type of River is in the public API.

## Live events

Page: [Live events](../docs/docs/guide/live-events.md).

- gusset has its own small Socket.IO server, with long-polling and WebSocket. _You approved this._ The Go library that we tested keeps unlimited data for a slow client, and it loses events when a proxy repeats a poll. WebTransport needs HTTP/3, and few proxies support it.
- An endpoint is a route, `r.Live`, with a path and an access rule. _You approved this._
- A client can send events. Its rooms change only in a function of the server. _You approved this._
- The hooks run for each connection that joins or leaves a room, and not for the first or the last one. The numbers are for one process. _You approved this._
- gusset does not send a poll to a different process. This is the work of the proxy. _You approved this._
- A browser does not get the events that it missed. It loads its data again after each connect. _You approved this._
- One controller lists each event that goes to browsers and who gets it.
- Many processes need the module `broadcast.Postgres()`, and no other server, such as Redis. It uses `LISTEN` and `NOTIFY`.
- Live events are a normal handler of an [event](../docs/docs/guide/events.md). They do not need jobs or `river.Module`. _You approved this._
- No new library. The server uses `coder/websocket`, and Postgres uses `pgx`.

## Tests

Pages: [Test your application](../docs/docs/guide/testing.md), [Time, jobs and live events in tests](../docs/docs/guide/testing-background-work.md), [Test kit](../docs/docs/reference/test-kit.md).

- A test starts the complete application with `app.New`, the same function as `main`. Only outside systems are fakes.
- gusset does not know your sign-in. Your test package has one small method, `As`, that makes a real session.
- The time of a test stands still. Only `a.Advance` moves it. For this, your code uses `gusset.Clock` and not `time.Now`.
- The test kit does not know your database. Your test package gives each test a new one through the configuration.
- Work that gave up fails the test, also when the test does not look at it.
- Each application has one small package of its own, such as `todotest`, with its fakes and its rows.
- No new library.

## Configuration and commands

Pages: [Configuration](../docs/docs/guide/configuration.md), [Commands](../docs/docs/guide/commands.md), [Variables and commands](../docs/docs/reference/variables-and-commands.md).

- The configuration is one Go struct. Its values come from environment variables. There is no configuration file.
- Each variable can also come from a file, with the suffix `_FILE`. This is for Docker secrets.
- A constructor asks for the part of the configuration that it needs, such as `config.Mail`.
- The application binary has commands. You can add your own, such as `reset-password`.
- New library: `caarlos0/env`. It reads the struct. It has no other dependencies.

## Logs, metrics and health

Page: [Logs, metrics and health](../docs/docs/guide/observability.md).

- The first version has logs, metrics and health checks. It has **no traces**. The library for traces adds 7.4 MB to the binary.
- Metrics are off until you set `METRICS_ADDRESS`. They have their own port.
- `/readyz` checks the state of the process, not the database. See [the reason](../docs/docs/guide/observability.md#check-the-health).
- Each request has an ID. All log lines and jobs that it starts have the same ID.
- New library: the Prometheus client. It adds 3.9 MB and 10 modules.

## Interfaces

Page: [Interfaces](../docs/docs/reference/interfaces.md).

- The page Interfaces is the complete list. If a method is not there, gusset does not call it.
- The guides explain the methods. The page has only the signatures.

## Packages and versions

Pages: [Go packages](../docs/docs/project/packages.md), [Versions and release](releases.md).

- gusset is one framework for web servers and background work. Its parts are not made for separate use. _Your idea._
- The rule for its contents: gusset has what almost each web application needs, and nothing that is different in each application.
- The database is not in gusset. The application selects its library for queries and migrations. _Your idea._
- `database/sql` is the one thing that gusset and your database library share.
- The users and the sign-in are not in gusset. The small parts of a sign-in that are the same everywhere are. _You decided this._
- One repository, one Go module, one version, MIT license. _You approved this._
- The repository stays private until the todo application works with the real packages.
- Versions start at `0.1.0`. Version `1.0.0` comes after two of your applications run with gusset for one month.

## Upgrade

Page: [Upgrade](../docs/docs/project/upgrade.md).

- Before version 1, a change that breaks applications increases the second number: `0.3.0` to `0.4.0`. Each other change increases the third number.
- gusset never changes the tables of your application. It changes only its own tables, for jobs and schedules.
- A downgrade is not supported after a change of these tables. Make a backup before an upgrade.

## Documentation and AI agents

Pages: [For AI agents](../docs/docs/guide/agents.md), [Agent guide](agent-guide.md).

- The pages of the site are the only source for a user and for an AI agent. There is no second text.
- The pages are files in the Go module. An agent thus always reads the version that the project uses.
- One page of the guide is for AI agents, and is sufficient for a normal feature. `AGENTS.md` in a project only points to it. _You approved this._
- The site has only pages for a user. The pages for the work on gusset are in the folder `contributing`. _You approved this._
- Each code example on the site is a part of a program that CI compiles.
- The pages have three forms: tutorial, guide and reference. All decisions are on this page. _You approved this._
- The pages and the code use known terms, such as rate limit, CORS and validation. _You decided this._

## Tests of gusset

Pages: [How gusset tests itself](quality.md), [Test list](test-list.md).

- There is no limit for coverage. Instead, each sentence about behavior on these pages has a test.
- Each test of background work runs in memory, on SQLite and on Postgres, unless the page says that one of them is different.
- Load tests compare a pull request with `main` on the same machine. A change that is more than 20% slower stops the merge.
- The failure tests run each night, not on each pull request. They need about 30 minutes (estimate).

## Agent test

Page: [Agent test](agent-test.md).

- A task is passed only if all its hidden tests pass. The style of the code does not count, but a person reads each failed run.
- The method works: 4 tasks, 4 runs, 4 passed. This is too small for a statement about gusset. See [the result](agent-test.md#result-of-the-first-runs).
- For the first release: 12 tasks with 5 runs each. 54 of 60 runs must pass, and each task must pass 3 times or more.
- A small script starts the runs. gusset needs no other tool for this.

## Sync API

Page: [Proposal: sync API](sync.md).

- The first version has no sync API. It comes with the first application whose client must work offline, such as a phone application. _You decided this._

Why later:

1. A browser does not need it. It loads its data again at each connect. See [Live events](../docs/docs/guide/live-events.md).
2. The difficult part is the client: a local database and its updates. gusset has no client library.
3. You can add it later without a change to existing routes, events or tables. It needs one more column in each synced table.
