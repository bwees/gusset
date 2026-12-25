<img src="docs/static/img/logo.svg" alt="" width="96">

# gusset

gusset is a batteries-included Go framework for web servers and APIs.

You organize your application into [modules and layers](docs/docs/guide/application.md). gusset injects dependencies through Go constructors and checks your rules for each layer at startup.
For example, you can let controllers use services and reserve database access for repositories.

## What gusset includes

| Area | Guides |
| --- | --- |
| HTTP APIs | [Routes](docs/docs/guide/routes.md), [input validation](docs/docs/guide/input.md), [errors](docs/docs/guide/errors.md), [OpenAPI](docs/docs/guide/api-document.md) |
| User access | [Sessions](docs/docs/guide/sessions.md), [sign-in and permissions](docs/docs/guide/sign-in.md) |
| Background work | [Jobs](docs/docs/guide/background-work.md), [events](docs/docs/guide/events.md), [schedules](docs/docs/guide/schedules.md) |
| Web applications | [Static files](docs/docs/guide/web-application.md), [live events](docs/docs/guide/live-events.md), [uploads](docs/docs/guide/uploads.md) |
| Operations | [Configuration](docs/docs/guide/configuration.md), [commands](docs/docs/guide/commands.md), [logs, metrics and health checks](docs/docs/guide/observability.md) |
| Tests | [Application test kit](docs/docs/guide/testing.md) |

## Quick start

Use Go 1.27 or later. In an empty directory, run these commands.

```sh
go mod init example.com/hello
go get github.com/bwees/gusset/web
```

Save this server as `main.go`.

```go
package main

import (
	"context"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/web"
)

type Hello struct{}

type Guest struct {
	Name string `path:"name"`
}

func (Hello) Greet(ctx context.Context, guest Guest) (string, error) {
	return "Hello, " + guest.Name, nil
}

func (h Hello) RegisterRoutes(r *web.Router) {
	r.Get("/hello/{name}", h.Greet, web.Route{Access: web.Public()})
}

func New(c web.Config) gusset.App {
	return gusset.App{Modules: []gusset.Module{
		web.Module(c),
		{Name: "hello", Layers: gusset.Layers{
			"controller": {func() Hello { return Hello{} }},
		}},
	}}
}

func main() { gusset.Main(New) }
```

Start the server with `go run .`. Send a request from another terminal.

```console
$ curl localhost:8080/api/hello/Ada
"Hello, Ada"
```

## Next steps

- [Build the notes server](docs/docs/guide/getting-started.md) with SQLite and a background job.
- [Start a new project with the bwees/stack template](docs/docs/project/template.md).
- [Move a Go server to gusset](docs/docs/guide/move.md) one controller at a time.
- [Give an AI agent one page to read](docs/docs/guide/agents.md) before it writes an application.
- [Read the documentation](https://bwees.github.io/gusset/).

## Work on gusset

```sh
mise run test
mise run lint
pnpm --dir docs install
mise run docs
```

The folder [contributing](contributing) has the decisions, the test list and the release rules.
