---
title: Build plan
description: The milestones of the first versions, and the package design.
---

# Build plan

This page is for a person who builds gusset. It has the state of the first version, and the design of the packages.

| Milestone | Result                                                                                                                                                                                   | State                                                                                                               |
| --------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------- |
| 1         | The [first application](../guide/getting-started.md) works                                                                                                                               | Done                                                                                                                |
| 2         | The todo application: sign-in, events, schedules, files, live events, CORS, rate limits, commands                                                                                        | Done                                                                                                                |
| 3         | Jobs in the database, and many processes                                                                                                                                                 | Done                                                                                                                |
| 4         | Logs, metrics and health                                                                                                                                                                 | Done. The automatic load tests are not.                                                                             |
| 5         | Version `0.1.0`                                                                                                                                                                          | Done, without the [template](template.md) and the [agent test](agent-test.md). The template followed after `0.3.2`. |
| 6         | Version `0.2.0`: downloads at a short address, cookies, [uploads in parts](../guide/uploads.md), passwords, [sessions](../guide/sessions.md), `h.Every`, and checks in the configuration | Done                                                                                                                |

A trial with an existing application also ran. It showed that real applications need [a normal `http.Handler` as a route](../guide/routes.md#use-a-normal-http-handler).

## The idea

An application sees few packages. Behind them, each difficult problem has one internal package that hides it:

```
your application
   │ uses
   ▼
gusset      web      river      broadcast      uploads      session      secret      gussettest      apperr      patch
   │         │         │            │              │
   ▼         ▼         ▼            ▼              ▼
app   config   command   jobs   events   tx   input   schema   socketio   metrics   logs
```

An arrow goes only down. No internal package imports a public one, except `apperr`.

## The internal packages

| Package           | What it hides                                                                                                                                |
| ----------------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| `app`             | Order of the constructors, interfaces, rules, startup errors, start and stop. It does not know the other packages.                           |
| `config`          | Variables, `_FILE`, defaults, `Validate`, and the configuration of a test                                                                    |
| `command`         | The arguments and the help of a command                                                                                                      |
| `jobs`            | Attempts, delays, order keys, workers, schedules, long tasks, and the storage in memory                                                      |
| `events`          | The handlers of an event, in this process and in all processes                                                                               |
| `tx`              | The transaction in `ctx`, and the work after its commit                                                                                      |
| `input`           | The tags of an input struct, in both directions: a request to a struct, and a struct to a request                                            |
| `schema`          | JSON schemas, the check of a value, and the OpenAPI document. Only this package imports Huma.                                                |
| `socketio`        | The protocol of Socket.IO, the rooms and the slow clients                                                                                    |
| `rooms`           | The numbers of all endpoints, for `gusset.LiveRooms`                                                                                         |
| `pgbroadcast`     | `LISTEN` and `NOTIFY`, with large messages and a lost connection                                                                             |
| `metrics`, `logs` | Prometheus, and the form of a log line                                                                                                       |
| `uploads`         | The connection between `r.Uploads` in `web` and the module `gusset/uploads`. An application without the module thus does not contain `tusd`. |
| `limit`           | How many actions each key has in a time, for `web.RateLimit` and `secret.Attempts`                                                           |

The packages `clock`, `requestid`, `process`, `funcname`, `safe`, `tap`, `pgdirect` and `testlog` are very small.

## How a part connects

A **part** is something that gusset adds to your application, such as the web server or the jobs. `internal/app` does not know which parts exist. Each part says which methods it looks for:

```go
package app

type Part interface {
	Methods() []Method
	Check() error // all errors of the startup, not only the first one
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}
```

This is how the web server asks for `RegisterRoutes`:

```go
func (s *server) Methods() []app.Method {
	return []app.Method{
		app.Calls(func(c interface{ RegisterRoutes(r *Router) }) { c.RegisterRoutes(s.router) }),
	}
}
```

This one line gives the call, the check of the signature and the name in the error message.

A module, such as `web.Module`, is a normal `gusset.Module`. Its constructors are in the layer `app.PartLayer`, which each other layer can use.

## How jobs get a different storage

`internal/jobs` has the interface `Engine`, which stores and runs jobs. One engine keeps them in memory. `river.Module` brings the second one, and replaces the first. `jobs.Attempt` calls a handler for both of them, so the log lines and the metrics are equal.

## Dependency injection

gusset calls the constructors itself, without a library. It must find their order anyway, for the rules, the interfaces and the order of `Migrate`.

`App.Spec` is the one public method that an application does not call. The test kit needs it to replace the time and the outside systems.
