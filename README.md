<img src="docs/static/img/logo.svg" alt="" width="96">

# gusset

gusset is a batteries-included web framework for Go.

You connect HTTP routes to Go methods. gusset checks the input, writes the JSON response and generates the OpenAPI specification from your Go types.

It also includes dependency injection, sessions, access control, background jobs, live events, logs, metrics and a test kit.

## Example

The [notes server](example/notes) has two public routes.

```go
func (c *NoteController) RegisterRoutes(r *web.Router) {
	r.Post("/notes", c.notes.Create, web.Route{Access: web.Public()})
	r.Get("/notes/{id}", c.notes.Get, web.Route{Access: web.Public()})
}

type NoteByID struct {
	ID int64 `path:"id"`
}

func (s *NoteService) Get(ctx context.Context, in NoteByID) (Note, error) {
	return s.notes.Get(ctx, in.ID)
}
```

For `GET /api/notes/42`, gusset reads `42` from the path and calls `Get` with `NoteByID{ID: 42}`.

## Start

To add gusset to a Go module, use Go 1.27 or later.

```sh
go get github.com/bwees/gusset
```

- [Build the notes server](docs/docs/guide/getting-started.md).
- [Start a project with the bwees/stack template](docs/docs/project/template.md).
- [Move a Go server to gusset](docs/docs/guide/move.md).

See the [documentation](https://bwees.github.io/gusset/) and the [todo application](example/todo) for more examples.

## Work on gusset

```sh
mise run test
mise run lint
pnpm --dir docs install
mise run docs
```
