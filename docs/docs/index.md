---
title: What gusset is
slug: /
description: A Go application framework for web servers with background work.
---

# gusset

gusset is a Go application framework for web servers. You write plain Go structs and methods. gusset connects them, and it runs the web server, the background work and the live events.

A route is one line. It connects a path to a method, and says who can use it:

```go title="controllers/project.go"
func (c *ProjectController) RegisterRoutes(r *web.Router) {
	r.Get("/projects", c.projects.List, web.Route{Access: web.Needs(permission.ProjectRead)})
	r.Post("/projects", c.projects.Create, web.Route{Access: web.Needs(permission.ProjectWrite)})
}
```

The method gets a struct. The tags say where each value comes from, and which values are valid:

```go title="services/project.go"
type CreateProject struct {
	Name string `json:"name" minLength:"1" maxLength:"200"`
	User CurrentUser
}

func (s *ProjectService) Create(ctx context.Context, in CreateProject) (*schema.Project, error) {
	project := &schema.Project{OwnerID: in.User.ID, Name: in.Name}
	err := s.projects.Create(ctx, project)
	return project, err
}
```

From these lines, gusset reads and checks the request, finds the user, and writes the JSON and the OpenAPI document. If you make a mistake, such as a route without `Access`, the application does not start and tells you why.

:::info Before version 1
gusset is new, and a change can break your application. [Upgrade](project/upgrade.md) says how you see this.
:::

## What is in it

- **HTTP:** [routes](guide/routes.md), validation, OpenAPI, and the files of a web application.
- **Users:** a hook for your [sign-in](guide/sign-in.md), and access rules for routes.
- **Background work:** [events](guide/events.md), [jobs](guide/background-work.md), [schedules and long tasks](guide/schedules.md).
- **Browsers:** [live events](guide/live-events.md) with Socket.IO.
- **Operation:** [configuration](guide/configuration.md), [commands](guide/commands.md), [logs, metrics and health checks](guide/observability.md).
- **Tests:** a [test kit](guide/testing.md) that starts the complete application.

## What is not in it

gusset has what almost each web application needs, and nothing that is different in each application. So you select the database, and the library for queries and migrations. Users and the sign-in are also your code. The [example](guide/passwords-and-sessions.md) shows one complete way.

For mail, file storage, caches and traces, see [Libraries](reference/libraries.md).

## The example application

Most pages use the same small todo application. A user makes a project and adds tasks to it. The owner shares the project with a different user, who then sees it and gets a notification. A user who gets a task also gets a mail, which leaves in the background.

## Next

- [First application](guide/getting-started.md): build a small server in five steps.
- [Move an existing application](guide/move.md): the steps, and what each part becomes.
- [Start from the template](project/template.md): make a real project.
- [For AI agents](guide/agents.md): the one page that an AI agent reads before it writes code.
- [Components and layers](guide/application.md): how gusset connects your structs.
