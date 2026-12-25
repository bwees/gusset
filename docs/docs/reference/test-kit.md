---
title: Test kit
description: All methods of the test kit, and the messages of a failed test.
---

# Test kit

The guides [Test your application](../guide/testing.md) and [Time, jobs and live events in tests](../guide/testing-background-work.md) explain these parts. This page lists them.

```go title="services/project_test.go"
a := todotest.New(t)
ann, bob := a.User(schema.User{Name: "Ann"}), a.User(schema.User{})
```

`a` contains a `*gussettest.App`. `todotest` and its methods `User`, `Project`, `Tables` and `As` are code of the application.

## Application

`gussettest.New(t, build, options)` starts the application that `build` describes, and stops it after the test.

| Field of `gussettest.Options` | Meaning                              |
| ----------------------------- | ------------------------------------ |
| `Fakes []any`                 | Structs that replace outside systems |
| `Config func(c *C)`           | Changes the default configuration    |

The configuration comes from these steps:

1. Each field gets its `envDefault`. The test never reads the environment.
2. A `required` variable without a value is not an error. The field is empty.
3. Your function `Config` runs.
4. `Validate` runs, as in production.

The web server listens on a free port of `127.0.0.1`, also when your configuration has a different one. Tests can thus run at the same time.

| Method of `App`          | What it does                                                                                                          |
| ------------------------ | --------------------------------------------------------------------------------------------------------------------- |
| `Get[T]()`               | Returns a component, such as `*repositories.TaskRepository`                                                           |
| `Command(name, args...)` | Runs a command, and returns its output without the last line end, and its error                                       |
| `URL()`                  | Returns the address of the running server, for a protocol that a client does not have, such as a WebSocket            |
| `StopRequested()`        | Says if the application asked for a [stop](../operate/deploy.md#stop-from-your-code). In a test, it continues to run. |
| `Visitor()`              | Returns a new client that is not signed in, with its own address                                                      |

## Requests

| Method of a client                      | What it does                                                                                                                                                                                |
| --------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Get`, `Post`, `Put`, `Patch`, `Delete` | Sends the input, and returns the output in the type that you give. An error status fails the test.                                                                                          |
| `Fails(code, method, path, input)`      | Expects an error with this code, and returns it as `web.Problem`                                                                                                                            |
| `Do(method, path, input)`               | Returns the complete response, for example for a file or a header                                                                                                                           |
| `Send(request)`                         | Sends an `*http.Request` of your own with a complete path, for a [normal handler](../guide/routes.md#use-a-normal-http-handler) or an [upload in parts](../guide/uploads.md#test-an-upload) |
| `Root()`                                | The same client, with the same cookies, for complete paths. Use it for a route with [`Root`](../guide/routes.md#use-a-short-address): `browser.Root().Do("GET", "/s/abc/file", nil)`.       |
| `With(name, value)`                     | A new client that also sends this header. It has no cookies.                                                                                                                                |
| `Live(path)`                            | Opens a WebSocket connection to an endpoint for [live events](../guide/live-events.md)                                                                                                      |

| Method of a live connection | What it does                                                                                                                                     |
| --------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| `Events[T](name)`           | Returns all events with this name that the client received. `T` is the type of the data. A name that the application never sends fails the test. |
| `Emit[Out](name, input)`    | Sends an event, and returns the output in the type that you give. A problem fails the test.                                                      |
| `Fails(code, name, input)`  | Expects an error with this code, and returns it as `web.Problem`                                                                                 |
| `Closed()`                  | Says if the server ended the connection                                                                                                          |
| `Close()`                   | Loses the connection, and waits for the hooks                                                                                                    |

## Background work

| Method of `App`                  | What it does                                                              |
| -------------------------------- | ------------------------------------------------------------------------- |
| `Settle()`                       | Waits for all work, at most 10 seconds. Work that gave up fails the test. |
| `Publish(event)`, `Enqueue(job)` | Sends it as a service does, then settles                                  |
| `Events[E]()`                    | All events of this type that were published, in order                     |
| `Jobs[J]()`                      | All jobs of this type that were sent, in order                            |
| `GaveUp()`                       | Settles, and returns the work that gave up                                |
| `Now()`                          | The time of the application                                               |
| `Advance(duration)`              | Settles, moves the clock, starts the work that is due, and settles        |

These methods work in the same way with jobs in memory and with `river.Module`. With the module, each failed attempt of a handler takes about 0.25 s, because River stores failures in groups. In memory, there is no delay.

## Fakes

`gussettest.Calls[T]` stores the calls of a fake. It is safe when handlers run at the same time.

| Method                 | What it does                                                  |
| ---------------------- | ------------------------------------------------------------- |
| `Record(call) error`   | Stores the call, or returns the error that the test asked for |
| `All()`                | The calls that did not fail, in order                         |
| `FailNext(times, err)` | The next calls fail                                           |

`gussettest.Unique(prefix)` returns a name that no other call gets, such as `project-7`.

## Messages

The message says what occurred, and shows the hidden reason. The log lines of the application are in the output of the test that made them.

A route returns an error 500. The client sees only `internal`, but the test shows the log:

```
GET /broken answers 500 internal: something went wrong on the server
time=2026-12-23T04:46:46.966Z level=ERROR msg="request failed" method=GET route=/api/broken error="no such table: tasks"
```

`Fails` gets a different error:

```
POST /tasks/{id} answers 422 invalid: the input is not valid
  title: must have at least 3 characters
want the code "conflict"
```

A handler gave up:

```
work gave up. If the test expects this, call GaveUp:
  events.MailAssignee gave up after 5 attempts: the mail server does not answer
    payload: {"taskId":"0197a3b0-6f1e-7c55-a3c1-0242ac120002"}
```

| Mistake                                          | Message                                                                                                                                                         |
| ------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A handler does not end                           | `work is not done after 10s: events.MailAssignee`                                                                                                               |
| The input does not have the ID of the path       | `POST /tasks/{id}: struct {} has no field with the tag path:"id"`                                                                                               |
| A fake that nothing uses                         | `nothing uses the fake todotest.Mailer. Only an interface parameter of a constructor can get a fake. The application has these interfaces: repositories.Mailer` |
| A wrong configuration                            | `the configuration of the test is not correct: MIN_WORKERS must not be above MAX_WORKERS`                                                                       |
| A live event that the application does not have  | `the application has no live event "NotificationCreatd". It has: NotificationCreated`                                                                           |
| A fake for an interface without a real component | `services.TaskService needs repositories.Mailer, and no component has its methods. Add the constructor of one that has them`                                    |
| No such component                                | `the application has no component *repositories.TaskRepository`                                                                                                 |
