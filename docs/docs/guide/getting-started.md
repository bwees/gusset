---
title: First application
description: Build a small server for notes, with a database, a job and a test.
---

# First application

In this tutorial you build a server that saves notes. It checks each request, keeps the notes in SQLite, and counts the words in the background.

You start with an empty folder, so that you see each part. For a real project, there will be a [template](../project/template.md).

You need Go 1.27 or later.

## 1. Start an empty server

Make a module and get gusset:

```sh
mkdir notes && cd notes
go mod init example.com/notes
go get github.com/bwees/gusset
```

Write the application:

```go title="main.go"
package main

import (
	"github.com/bwees/gusset"
	"github.com/bwees/gusset/web"
)

type Config struct {
	Web web.Config `envPrefix:"WEB_"`
}

func New(c Config) gusset.App {
	return gusset.App{
		Modules: []gusset.Module{
			web.Module(c.Web),
		},
	}
}

func main() { gusset.Main(New) }
```

Start it with `go run .`, and send a request from a second terminal:

```
$ curl localhost:8080/api/notes
{"status":404,"title":"Not Found","code":"route_not_found","detail":"there is no route /api/notes","requestId":"…"}
```

The server runs. It has no routes yet, so it says that in JSON.

## 2. Make a table

This tutorial uses `database/sql` and SQLite. gusset works with any database library that uses `database/sql`.

```sh
go get github.com/ncruces/go-sqlite3
```

```go title="database.go"
package main

import (
	"context"
	"database/sql"

	_ "github.com/ncruces/go-sqlite3/driver"
)

// Open gives the database to the repositories. gusset closes it at the shutdown.
func Open(c Config) (*sql.DB, error) {
	return sql.Open("sqlite3", "file:"+c.Database+"?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
}

type Tables struct{ db *sql.DB }

func NewTables(db *sql.DB) *Tables { return &Tables{db} }

// Migrate runs at each start, before all other work.
func (t *Tables) Migrate(ctx context.Context) error {
	_, err := t.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS notes (
		id    INTEGER PRIMARY KEY,
		text  TEXT    NOT NULL,
		words INTEGER NOT NULL DEFAULT 0
	)`)
	return err
}
```

`NewTables` asks for a `*sql.DB`, and `Open` returns one. gusset connects them from these types. You never call a constructor yourself.

## 3. Save a note

A request passes through three small types. Each one asks for the next one in its constructor.

The **repository** is the only code that uses the table:

```go title="repository.go"
package main

import (
	"context"
	"database/sql"
	"errors"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
)

type Note struct {
	ID    int64  `json:"id"`
	Text  string `json:"text"`
	Words int    `json:"words"`
}

// NoteRepository reads and writes the table.
type NoteRepository struct{ db *sql.DB }

func NewNoteRepository(db *sql.DB) *NoteRepository { return &NoteRepository{db} }

func (r *NoteRepository) Create(ctx context.Context, text string) (Note, error) {
	note := Note{Text: text}
	err := gusset.Conn(ctx, r.db).QueryRowContext(ctx, "INSERT INTO notes (text) VALUES (?) RETURNING id", text).Scan(&note.ID)
	return note, err
}

func (r *NoteRepository) Get(ctx context.Context, id int64) (Note, error) {
	note := Note{ID: id}
	err := gusset.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT text, words FROM notes WHERE id = ?", id).Scan(&note.Text, &note.Words)
	if errors.Is(err, sql.ErrNoRows) {
		err = apperr.NotFound("note %d not found", id)
	}
	return note, err
}
```

`apperr.NotFound` is an error that the client can understand. gusset makes a 404 from it.

The **service** has the rules of the application. Each method has one input struct. The tags say where a value comes from, and which values are valid. Put this in `service.go`:

```go
package main

import "context"

type NoteService struct{ notes *NoteRepository }

func NewNoteService(notes *NoteRepository) *NoteService { return &NoteService{notes} }

type CreateNote struct {
	Text string `json:"text" minLength:"1" maxLength:"10000"`
}

func (s *NoteService) Create(ctx context.Context, in CreateNote) (Note, error) {
	return s.notes.Create(ctx, in.Text)
}

type NoteByID struct {
	ID int64 `path:"id"`
}

func (s *NoteService) Get(ctx context.Context, in NoteByID) (Note, error) {
	return s.notes.Get(ctx, in.ID)
}
```

The **controller** connects each path to a method of the service. Each route also says who can use it:

```go title="controller.go"
package main

import "github.com/bwees/gusset/web"

// NoteController connects routes to the service.
type NoteController struct{ notes *NoteService }

func NewNoteController(notes *NoteService) *NoteController { return &NoteController{notes} }

func (c *NoteController) RegisterRoutes(r *web.Router) {
	r.Post("/notes", c.notes.Create, web.Route{Access: web.Public()})
	r.Get("/notes/{id}", c.notes.Get, web.Route{Access: web.Public()})
}
```

Now list the constructors in `main.go`, and add the path of the database to the configuration:

```go title="main.go" {3,10-15,17-21}
type Config struct {
	Web      web.Config `envPrefix:"WEB_"`
	Database string     `env:"DATABASE" envDefault:"notes.db"`
}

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
		Rules: gusset.Rules{
			"controller": {"service"},
			"service":    {"repository"},
			"repository": {"database"},
		},
	}
}
```

You choose the names of the layers. `Rules` says which layer can use which. If a controller asks for the repository, the application does not start.

Run `go mod tidy` and start the server again. Then save a note and read it:

```
$ curl localhost:8080/api/notes --json '{"text":"Buy milk and bread"}'
{"id":1,"text":"Buy milk and bread","words":0}

$ curl localhost:8080/api/notes/1
{"id":1,"text":"Buy milk and bread","words":0}
```

Send a note without text:

```
$ curl localhost:8080/api/notes --json '{}'
{"status":422,"title":"Unprocessable Entity","code":"invalid","detail":"the input is not valid","requestId":"…","errors":[{"field":"text","message":"is required"}]}
```

You wrote no code for this check. It comes from the tags of `CreateNote`. The status 201 of the first request also comes from gusset.

## 4. Count the words in the background

`words` is still 0. A **job** can calculate it after the response, so that the client does not wait.

Add a method to the repository:

```go title="repository.go"
func (r *NoteRepository) SetWords(ctx context.Context, id int64, words int) error {
	_, err := gusset.Conn(ctx, r.db).ExecContext(ctx, "UPDATE notes SET words = ? WHERE id = ?", words, id)
	return err
}
```

Then change the first part of the service. It now asks for `*gusset.Jobs`, and `Create` sends a job:

```go title="service.go" {5,7,12,16-18,21-25}
package main

import (
	"context"
	"strings"

	"github.com/bwees/gusset"
)

// NoteService has the rules, and handles the jobs.
type NoteService struct {
	jobs  *gusset.Jobs
	notes *NoteRepository
}

func NewNoteService(jobs *gusset.Jobs, notes *NoteRepository) *NoteService {
	return &NoteService{jobs, notes}
}
// ...
func (s *NoteService) Create(ctx context.Context, in CreateNote) (Note, error) {
	note, err := s.notes.Create(ctx, in.Text)
	if err != nil {
		return note, err
	}
	return note, s.jobs.Enqueue(ctx, CountWords{NoteID: note.ID})
}
```

Add the job and its handler at the end of the same file:

```go title="service.go"
// CountWords is a job. It runs in the background, after the response.
type CountWords struct{ NoteID int64 }

func (s *NoteService) RegisterHandlers(h *gusset.Handlers) { h.Job(s.countWords) }

func (s *NoteService) countWords(ctx context.Context, job CountWords) error {
	note, err := s.notes.Get(ctx, job.NoteID)
	if err != nil {
		return err
	}
	return s.notes.SetWords(ctx, note.ID, len(strings.Fields(note.Text)))
}
```

gusset finds `RegisterHandlers` by its name, as it found `RegisterRoutes` and `Migrate`. Start the server again:

```
$ curl localhost:8080/api/notes --json '{"text":"Buy milk and bread"}'
{"id":2,"text":"Buy milk and bread","words":0}

$ curl localhost:8080/api/notes/2
{"id":2,"text":"Buy milk and bread","words":4}
```

The first response still has 0, because the job runs after it. The second one has 4.

These jobs are in memory. If you stop the server, it loses the jobs that wait. One more module [keeps them in the database](background-work.md#keep-jobs-after-a-restart).

## 5. Test it

This test starts the complete application with an empty database:

```go title="notes_test.go"
package main

import (
	"path/filepath"
	"testing"

	"github.com/bwees/gusset/gussettest"
)

func TestTheWordsOfANote(t *testing.T) {
	a := gussettest.New(t, New, gussettest.Options[Config]{Config: func(c *Config) {
		c.Database = filepath.Join(t.TempDir(), "notes.db")
	}})
	browser := a.Visitor()
	note := browser.Post[Note]("/notes", CreateNote{Text: "Buy milk and bread"})
	a.Settle() // waits for the job

	if got := browser.Get[Note]("/notes/{id}", NoteByID{note.ID}); got.Words != 4 {
		t.Errorf("%d words", got.Words)
	}
	browser.Fails("invalid", "POST", "/notes", CreateNote{})
	browser.Fails("not_found", "GET", "/notes/{id}", NoteByID{99})
}
```

```
$ go test .
ok  	example.com/notes	0.017s
```

`a.Settle()` replaces a wait in the test. It returns when all jobs are done.

## What you have

The server has a table, two routes, a job and a test. It also has an OpenAPI document, which you did not write:

```sh
go run . openapi
```

A tool can make a client for the browser from this document.

## Next

- [Routes](routes.md): read the user, files and lists from a request.
- [Database](database.md): use a transaction or an ORM.
- [Sign-in](sign-in.md): tell gusset who sends a request.
- [Jobs](background-work.md) and [schedules](schedules.md): keep jobs after a restart, or do work each night.
- [Events](events.md): tell other services that something happened.
- [Live events](live-events.md): show a change on the screen of a user immediately.
- [Components and layers](application.md) and [Configuration](configuration.md): more about rules and variables.
- [Test your application](testing.md): test users, mails, time and live events.
- [Logs, metrics and health](observability.md): see what the server does.
