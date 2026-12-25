---
title: Interfaces
description: All methods and fields that gusset looks for in your code, with their signatures and startup errors.
---

# Interfaces

gusset looks for these methods in your types. Each one is optional, unless the table says "required". You do not name an interface or register the type. If a method is not on this page, gusset does not call it.

```go title="services/notification.go"
func (s *NotificationService) RegisterHandlers(h *gusset.Handlers) { h.Event(s.projectShared) }
```

## Component

A [component](../guide/application.md) is a struct in a layer. It has no required fields or methods.

| Method                                  | gusset calls it                                                                                                                                 |
| --------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| `RegisterRoutes(r *web.Router)`         | At startup, to collect the [routes](../guide/routes.md) and the [live events](../guide/live-events.md)                                          |
| `RegisterInputs(in *web.Inputs)`        | At startup, to get the [sign-in](../guide/sign-in.md) and other values of a request                                                             |
| `RegisterMiddleware(m *web.Middleware)` | At startup, to get the [functions around each request](../guide/middleware.md)                                                                  |
| `RegisterHandlers(h *gusset.Handlers)`  | At startup, to collect the handlers of [events](../guide/events.md), [jobs](../guide/background-work.md) and [schedules](../guide/schedules.md) |
| `RegisterCommands(c *gusset.Commands)`  | At startup, to collect the [commands](../guide/commands.md)                                                                                     |
| `Migrate(ctx context.Context) error`    | Before each `OnStart`, to [change the tables](../guide/database.md#create-and-change-the-tables)                                                |
| `OnStart(ctx context.Context) error`    | Before the first request and the first job                                                                                                      |
| `OnStop(ctx context.Context) error`     | At the shutdown, after the last request and job                                                                                                 |
| `Close() error`                         | After each `OnStop`, if the component has no `OnStop`                                                                                           |

A wrong signature stops the startup. So does a wrong name, if the method has only a `*web.Router`, a `*gusset.Handlers` or a different parameter of a `Register` method. A component that also has the correct method can have such a helper. `Close` is the exception: your component can have a different method with this name.

## What you call in a Register method

`In`, `Out`, `U`, `T`, `E`, `D` and `J` are types of your application. Go finds them from your function.

### `web.Router`

| Call                                                                                              | Your function                                                                                                                                                 |
| ------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `r.Get(path, fn, web.Route{})`, also `Post`, `Put`, `Patch`, `Delete`                             | `func(ctx context.Context, in In) (Out, error)`                                                                                                               |
| `r.Handle(pattern, handler, web.Route{})`                                                         | An [`http.Handler`](../guide/routes.md#use-a-normal-http-handler)                                                                                             |
| `r.Uploads(path, start, save, cancel, web.Route{})`, with [`uploads.Module`](../guide/uploads.md) | `func(ctx context.Context, in In) (T, error)`, `func(ctx context.Context, item T, path string) error`, and `func(ctx context.Context, item T) error` or `nil` |
| `r.WebApp(files)`                                                                                 | None. `files` is an `fs.FS`.                                                                                                                                  |
| `r.Live(path, web.LiveRoute{})`                                                                   | None. It returns a `*web.Live`.                                                                                                                               |

`Access` is required. [Web server](web.md#route-options) has all fields of `web.Route`.

### `web.Inputs`

| Call                                                 | Your function                                           |
| ---------------------------------------------------- | ------------------------------------------------------- |
| `in.SignIn(fn, schemes...)`, at most one time        | `func(ctx context.Context, r *http.Request) (U, error)` |
| `in.Resolve(fn, schemes...)`, one time for each type | `func(ctx context.Context, r *http.Request) (T, error)` |

### `web.Middleware`

| Call        | Your function                          |
| ----------- | -------------------------------------- |
| `m.Use(fn)` | `func(next http.Handler) http.Handler` |

### `web.Live`

All calls are optional.

| Call                                                              | Your function                                                         |
| ----------------------------------------------------------------- | --------------------------------------------------------------------- |
| `l.Connect(fn)`, at most one time                                 | `func(user U) []web.Room`                                             |
| `l.On(name, fn)`, one time for each name                          | `func(ctx context.Context, conn *web.Connection, in In) (Out, error)` |
| `l.OnJoinRoom(fn)` and `l.OnLeaveRoom(fn)`, each at most one time | `func(ctx context.Context, room web.Room) error`                      |
| `l.Send(fn, web.LiveOptions{})`                                   | `func(event E) ([]web.Room, D)`                                       |
| `l.Disconnect(fn)`                                                | `func(event E) []web.Room`                                            |

### `gusset.Handlers`

| Call                                                         | Your function                                                     |
| ------------------------------------------------------------ | ----------------------------------------------------------------- |
| `h.Job(fn, gusset.HandlerOptions{})`, one time for each type | `func(ctx context.Context, job J) error`                          |
| `h.Event(fn)`                                                | `func(ctx context.Context, event E) error`                        |
| `h.AnyEvent(fn)`, at most one time in the application        | `func(ctx context.Context, event any) error`                      |
| `h.EventEverywhere(fn)`                                      | `func(ctx context.Context, event E) error`                        |
| `h.Every(interval, fn, gusset.HandlerOptions{})`             | `func(ctx context.Context) error`                                 |
| `h.Schedule(times, fn, gusset.HandlerOptions{})`             | `func(ctx context.Context) error`                                 |
| `h.ScheduleFunc(times, fn, gusset.HandlerOptions{})`         | The same. `times` is `func(ctx context.Context) (string, error)`. |
| `h.Run(fn, gusset.RunOptions{})`                             | `func(ctx context.Context) error`                                 |

The options at the end of a call are optional. [Background work](background-work.md#handler-options) has their fields.

### `gusset.Commands`

| Call                    | Your function                                   |
| ----------------------- | ----------------------------------------------- |
| `c.Add(name, help, fn)` | `func(ctx context.Context, in In) (Out, error)` |

## Your types

| Type                                                       | Method or field                                                                       | When you need it                                                                             |
| ---------------------------------------------------------- | ------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| The user                                                   | `Can(permission string) bool`                                                         | Required for [`web.Needs`](../guide/sign-in.md#decide-what-a-user-can-do)                    |
| The input of a route                                       | A [tag](web.md#input-tags) on each field                                              | Required, except for the user, `web.Client` and types from `Resolve`                         |
| The input of a route                                       | `Validate() error`                                                                    | For a rule about more than one field                                                         |
| The input of a command                                     | The tag [`arg` or `flag`](variables-and-commands.md#input-of-a-command) on each field | Required to get the value                                                                    |
| The configuration                                          | The tag [`env`](variables-and-commands.md#tags-of-the-configuration) on each field    | Required to get the value                                                                    |
| The configuration, or a struct in it                       | `Validate() error`                                                                    | For a rule about more than one field                                                         |
| A string or integer type with fixed values, such as `Role` | `Values() []Role`                                                                     | gusset then refuses each other value, in an input and in the configuration                   |
| A struct with a field that selects the type of its data    | `Variants() map[ChangeType]any`                                                       | For a [union](../guide/output.md#select-the-type-of-the-data) in the OpenAPI document        |
| A type in a path, a query or a header                      | `UnmarshalText(text []byte) error`                                                    | If it is not text, a number or a bool                                                        |
| A repository                                               | The [five methods](../guide/sessions.md#write-the-queries) of `session.Store`         | Required for `session.Module`                                                                |
| The struct of the sessions                                 | The embedded `session.Fields`                                                         | Required for `session.Module`. Without it, the compiler refuses the struct.                  |
| A job                                                      | `OrderKey() string`                                                                   | If the jobs of one thing must run [in order](../guide/background-work.md#keep-jobs-in-order) |

Jobs, events and outputs are normal structs without required fields. The user type is each struct, also without fields.

## Not for applications

`App.Spec` is for the [test kit](test-kit.md). An application does not call it.

## Startup errors

| Mistake                                                                       | Message                                                                                                                                                                                     |
| ----------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A component breaks a [rule](../guide/application.md#say-what-a-layer-can-use) | `controllers.ProjectController (controller) uses repositories.ProjectRepository (repository). Your rules permit a controller to use: service, provider`                                     |
| A rule names an unknown layer                                                 | `Rules: no module has the layer "controler"`                                                                                                                                                |
| No component has the type                                                     | `services.ProjectService needs *repositories.ProjectRepository, and no module builds it. Add its constructor to a layer`                                                                    |
| No component has the methods of the interface                                 | `services.FileService needs repositories.Storage, and no component has its methods. Add the constructor of one that has them`                                                               |
| `session.Module` without its repository                                       | `session.Sessions[schema.Session] needs session.Store[schema.Session], and no component has its methods. Add the constructor of one that has them`                                          |
| Two components have the methods of the interface                              | `services.FileService needs repositories.Storage, and 2 components have its methods: repositories.DiskStorage, repositories.S3Storage. Add a constructor that returns repositories.Storage` |
| Two components need each other                                                | `services.A needs providers.B needs providers.C needs services.A. Remove one of these parameters`                                                                                           |
| Wrong method name                                                             | `gusset does not call services.ProjectService.RegisterHandler. Rename it to RegisterHandlers`                                                                                               |
| Wrong signature                                                               | `services.ProjectService.OnStart has the wrong signature. Change it to OnStart(context.Context) error`                                                                                      |
| A struct and not a pointer, with a method on the pointer                      | `services.ProjectService.RegisterRoutes needs a pointer. Return *services.ProjectService from the constructor`                                                                              |
| Two constructors for one type                                                 | `modules "todo" and "admin" both build *services.ProjectService. Remove one`                                                                                                                |
| A value in a layer, not a function                                            | `module "todo": a service needs a constructor function, got *services.ProjectService`                                                                                                       |
| A function that is not a constructor                                          | `module "todo": a constructor returns one component, or one component and an error, got func() error`                                                                                       |
| A constructor returns an error                                                | `the constructor of repositories.S3Storage failed: the bucket has no name`                                                                                                                  |
| A constructor returns `nil`                                                   | `the constructor of repositories.S3Storage returned nil`                                                                                                                                    |

If two components have the methods of an interface, add a [constructor that returns the interface](../guide/application.md#ask-for-an-interface).
