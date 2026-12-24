<img src="website/static/img/logo.svg" alt="" width="96">

# gusset

A Go framework for web servers with background work. An application is a list of constructors, and gusset does the rest: routes with validation and OpenAPI, events, jobs, schedules, live events, commands, logs, metrics and a test kit.

```go
func New(c Config) gusset.App {
	return gusset.App{Modules: []gusset.Module{web.Module(c.Web), {Name: "notes", Layers: gusset.Layers{
		"controller": {NewNoteController},
		"service":    {NewNoteService},
		"repository": {NewNoteRepository},
		"database":   {Open, NewTables},
	}}}}
}

func main() { gusset.Main(New) }
```

## Start

```sh
go get github.com/bwees/gusset
```

- [First application](website/docs/guide/getting-started.md)
- [Move an existing application](website/docs/guide/move.md)
- [Two examples](example): `notes` is the tutorial, and `todo` has a sign-in, jobs, events, live events and commands.
- [All documentation](https://bwees.github.io/gusset/)

## Work on gusset

```sh
mise run test
mise run lint
pnpm --dir website install && mise run docs # http://localhost:3005/gusset/
GUSSET_TEST_POSTGRES='postgres://postgres@localhost/postgres?sslmode=disable' mise run test
```

A page of the documentation is a promise, and each promise has a test. The tests also compare the code, the messages and the tutorial on the pages with the source.
