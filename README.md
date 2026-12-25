<img src="docs/static/img/logo.svg" alt="" width="96">

# gusset

gusset is a Go framework for web servers that also do work in the background.

A web server needs more than routes. It must check its input, control access, run jobs, update open browsers, write logs and stop cleanly. In Go, you usually select a library for each of these, and then write the code that connects them. You write that code again for the next server.

gusset is all of this in one Go module, already connected. You write normal structs and methods. gusset creates them in the correct order, calls them for each request, job, event and schedule, and writes the OpenAPI document.

gusset does not select your database or your query library, and it has no user model. Those are different in each application, so they stay in your code.

## Example

This server saves a note, and counts its words after the response:

```go
type CreateNote struct {
	Text string `json:"text" minLength:"1" maxLength:"10000"`
}

func (s *NoteService) Create(ctx context.Context, in CreateNote) (Note, error) {
	note, err := s.notes.Create(ctx, in.Text)
	if err != nil {
		return note, err
	}
	return note, s.jobs.Enqueue(ctx, CountWords{NoteID: note.ID})
}

func (s *NoteService) RegisterHandlers(h *gusset.Handlers) { h.Job(s.countWords) }

func (c *NoteController) RegisterRoutes(r *web.Router) {
	r.Post("/notes", c.notes.Create, web.Route{Access: web.Public()})
}
```

`Create` has no HTTP code. gusset reads the JSON, and refuses a note without text before it calls the method:

```
$ curl localhost:8080/api/notes --json '{}'
{"status":422,"title":"Unprocessable Entity","code":"invalid","detail":"the input is not valid","requestId":"…","errors":[{"field":"text","message":"is required"}]}
```

To make the application, list the constructors. gusset connects them by the types of their parameters:

```go
func New(c Config) gusset.App {
	return gusset.App{
		Modules: []gusset.Module{
			web.Module(c.Web),
			{Name: "notes", Layers: gusset.Layers{
				"controller": {NewNoteController},
				"service":    {NewNoteService},
				"repository": {NewNoteRepository},
				"database":   {Open, NewTables},
			}},
		},
	}
}

func main() { gusset.Main(New) }
```

If a route has no `Access`, or a constructor needs a type that nothing supplies, the application does not start. The error tells you what to correct.

The complete code is in [`example/notes`](example/notes).

## What you get

- [Routes](docs/docs/guide/routes.md) with [input checks](docs/docs/guide/input.md), access rules and an [OpenAPI document](docs/docs/guide/api-document.md)
- [Sessions](docs/docs/guide/sessions.md), and a hook for your own [sign-in](docs/docs/guide/sign-in.md)
- [Jobs](docs/docs/guide/background-work.md) in memory, SQLite or Postgres, with new attempts after a failure
- [Events](docs/docs/guide/events.md) between services, and [schedules](docs/docs/guide/schedules.md)
- [Live events](docs/docs/guide/live-events.md) for browsers, through Socket.IO
- [Uploads](docs/docs/guide/uploads.md) that continue after a lost connection
- [Configuration](docs/docs/guide/configuration.md) from environment variables, and [commands](docs/docs/guide/commands.md)
- [Logs, Prometheus metrics and health checks](docs/docs/guide/observability.md)
- A [test kit](docs/docs/guide/testing.md) that starts the complete application and calls it as a user

## Start

You need Go 1.27 or later.

- For a new project, use the template [`bwees/stack`](docs/docs/project/template.md). It has a server, a Svelte web application, CI and a Docker image.
- To learn gusset, build the [notes server](docs/docs/guide/getting-started.md) from an empty folder.
- If you have a server, [move it](docs/docs/guide/move.md) one controller at a time.
- For a larger example, read [`example/todo`](example/todo). It has a sign-in, permissions, mails, live events and commands.

To add gusset to a module, run `go get github.com/bwees/gusset`. All guides and the reference are on the [documentation site](https://bwees.github.io/gusset/).

Before version 1, a new minor version can break your code. [Upgrade](docs/docs/project/upgrade.md) lists each such change.

## Work on gusset

Install [mise](https://mise.jdx.dev), then run:

```sh
mise run test
mise run lint
pnpm --dir docs install && mise run docs # http://localhost:3005/gusset/
```

To also test on Postgres, set `GUSSET_TEST_POSTGRES`:

```sh
GUSSET_TEST_POSTGRES='postgres://postgres@localhost/postgres?sslmode=disable' mise run test
```

The tests compare the code on the documentation pages with the examples. If you change one, change the other.
