---
title: Components and layers
description: How gusset builds your application from constructors, and the rules that you set between them.
---

# Components and layers

A gusset application is a list of constructors. gusset looks at the parameters of each one, finds the correct order, and calls it one time at startup:

```go title="services/notification.go"
type NotificationService struct {
	events        *gusset.Events
	projects      *repositories.ProjectRepository
	notifications *repositories.NotificationRepository
}

func NewNotificationService(events *gusset.Events, projects *repositories.ProjectRepository, notifications *repositories.NotificationRepository) *NotificationService {
	return &NotificationService{events: events, projects: projects, notifications: notifications}
}
```

`NotificationService` is a **component**: one struct that gusset builds. It asks for two repositories, so gusset builds these first. You never call a constructor yourself. This is dependency injection.

## Group the components

You put each constructor in a **layer**, which is a group with a name that you choose:

```go title="app/app.go"
var todo = gusset.Module{
	Name: "todo",
	Layers: gusset.Layers{
		Controller: {
			controllers.NewProjectController,
			// ...
		},
		Middleware: {middleware.NewSignIn},
		Service: {
			services.NewProjectService,
			services.NewTaskService,
			// ...
		},
		Provider: {providers.NewProjectAccess},
		Repository: {
			repositories.NewProjectRepository,
			// ...
			repositories.NewMailClient,
		},
		Tables:   {database.New},
		Database: {database.Open},
	},
}
```

In this application, a **controller** connects routes, live events and commands to services. The **middleware** finds the signed-in user. A **service** has the rules of the application, and handles events and jobs. A **provider** has logic that more than one service needs. A **repository** reads and writes the database, or calls an outside system. The last two layers open the [database](database.md) and give its tables to the repositories.

Your application can use different layers, such as `domain`, `application` and `adapter`. A small program can have one layer for everything. No method belongs to a layer: a component in each layer can have routes or handlers.

## Say what a layer can use

A structure is easy to break: one controller that reads the database directly is sufficient. **Rules** prevent this. A rule says which layers a layer can use. "Use" means that a constructor asks for it as a parameter:

```go title="app/app.go"
Rules: gusset.Rules{
	Controller: {Service, Provider},
	Middleware: {Service, Provider},
	Service:    {Repository, Provider, Database},
	Provider:   {Repository, Provider},
	Repository: {Repository, Tables},
	Tables:     {Database},
},
```

If a constructor breaks a rule, the application does not start:

```
services.ProjectService (service) uses services.NotificationService (service). Your rules permit a service to use: repository, provider, database
```

A rule also applies through an interface, so a controller cannot get a repository behind an interface. The parts of gusset, such as `*gusset.Events` and `*gusset.Jobs`, are always permitted.

Only a repository can ask for the tables here. A service can ask for the database, because it needs it for [`gusset.Tx`](database.md#use-a-transaction).

Rules are optional. Without `Rules`, each component can use each other one. A layer without a line can also use everything, and the other lines still apply. If you want services that use services, write `Service: {Service, Repository}`. Start with the rules of the template. They keep one structure, also when many people or AI agents write the code.

## Use the logic of a different service

With the rules above, a service cannot use a service. But a user shares a project, and the other user must get a notification. There are four ways:

| You need                                                | Use                         | Example                                      |
| ------------------------------------------------------- | --------------------------- | -------------------------------------------- |
| Something else must happen now, in the same transaction | An [event](events.md)       | `ProjectShared` makes the notification       |
| One piece of work, later                                | A [job](background-work.md) | `MailAssignee`                               |
| The same calculation in two services                    | A function                  | `sortByDueDate(tasks)`                       |
| The same logic with a repository in two services        | A provider                  | `ProjectAccess` checks who can see a project |

## Ask for an interface

A test must not send real mail. So `TaskService` asks for an interface and not for the mail client:

```go title="repositories/mailer.go"
type Mailer interface {
	Send(ctx context.Context, to, subject, text string) error
}

type MailClient struct{ config config.Mail }

func NewMailClient(c config.Mail) *MailClient { return &MailClient{config: c} }
```

```go title="services/task.go"
type TaskService struct {
	// ...
	mailer      repositories.Mailer
}
```

`MailClient` is the only component with the methods of `Mailer`, so gusset uses it. You write nothing more. In a test, a [fake](testing.md#replace-an-outside-system) takes its place.

If two components have the methods, write a constructor that selects one and returns the interface:

```go source="app_test.go"
func NewStorage(c Config, disk *DiskStorage, s3 *S3Storage) Storage {
	if c.Bucket != "" {
		return s3
	}
	return disk
}
```

A component is never optional. When a part can be off, use a struct that does nothing, or one that returns a clear error.

## Write a constructor

A constructor is a normal Go function. It returns the struct, or the struct and an error. Its parameters are other components, interfaces, or parts of the [configuration](configuration.md).

A constructor only stores its parameters. It does not connect to a server and does not read a file. Do this work in `OnStart`:

```go title="repositories/attachment.go"
func NewAttachmentRepository(c config.Config) *AttachmentRepository {
	return &AttachmentRepository{folder: filepath.Join(c.DataDir, "attachments")}
}

func (r *AttachmentRepository) OnStart(context.Context) error { return os.MkdirAll(r.folder, 0o700) }
```

gusset finds `OnStart` by its name, as it finds `RegisterRoutes`, `Migrate` and others. You do not register the component. [Interfaces](../reference/interfaces.md) has the complete list of these methods. A wrong signature or a wrong name stops the startup, because no other method has a reason to take a `*web.Router`. Without this check, the method does nothing, and nobody sees it.

If you need the time, ask for `*gusset.Clock` and do not call `time.Now`. A [test](testing-background-work.md#move-the-time) can then move the time.

Many parameters are a sign that a component does too much. Divide it.

## Start and stop

1. gusset builds all components and does all checks. It shows all errors that it finds, not only the first one.
2. `Migrate` runs, first for the components that others use.
3. `OnStart` runs, in the same order.
4. The background work and the web server start.

`SIGINT`, `SIGTERM` or [your code](../operate/deploy.md#stop-from-your-code) stops the application in the opposite order. The web server stops first, so that no new request arrives. Then the background work stops, and `OnStop` runs. `Close` runs last, so the database is open until the end.

An error of `Migrate` or `OnStart` stops the startup. gusset then stops all components that already started, and closes the database. An error of `OnStop` does not prevent the `OnStop` of the other components.

## Divide a large application

A **module** is a named list of components. The todo application is one module. A large application can have one module for each feature. All modules share the rules of the application.

gusset has modules of its own, and you add only the ones that you need:

- `web.Module` is the web server.
- `river.Module` [keeps jobs in your database](background-work.md#keep-jobs-after-a-restart).
- `broadcast.Postgres` [connects many processes](processes.md#send-messages-between-processes).
- `session.Module` has the rules of a [session](sessions.md).
- `uploads.Module` receives large files [in parts](uploads.md).

gusset never looks at your folders. The todo application has one folder for each layer:

```
app/            the list of all components, and the rules
controllers/  middleware/
services/
providers/
repositories/
events/         types of events and jobs
database/       opens the database, and has the migrations
schema/         types of the rows
```

This structure has one advantage. Go does not compile two packages that import each other. Here, the imports go only down, so this problem cannot occur.

## Next

- [Routes](routes.md): connect a service to HTTP.
- [Interfaces](../reference/interfaces.md): all methods that gusset calls, and the startup errors.
