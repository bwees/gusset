---
title: Test your application
description: Start the complete application in a test, call it as a user, and replace only outside systems.
---

# Test your application

A gusset test starts the complete application and calls it as a user does. This test proves that Bob sees a project only after Ann shares it:

```go title="services/project_test.go"
func TestShareAProject(t *testing.T) {
	a := todotest.New(t)
	ann, bob := a.User(schema.User{Name: "Ann"}), a.User(schema.User{})
	garden := a.Project(schema.Project{OwnerID: ann.ID, Name: "Garden"})
	byID := services.ProjectByID{ID: garden.ID}
	a.As(bob).Fails("not_found", "GET", "/projects/{id}", byID)

	screen := a.As(bob).Live("/live")
	a.As(ann).Post[gusset.None]("/projects/{id}/members", services.ShareProject{ID: garden.ID, UserID: bob.ID})
	a.Settle()

	if got := a.As(bob).Get[schema.Project]("/projects/{id}", byID); got.Name != "Garden" {
		t.Errorf("bob sees the project %q", got.Name)
	}
	got := screen.Events[events.NotificationCreated]("NotificationCreated")
	if len(got) != 1 || got[0].Text != `Ann shared the project "Garden" with you` {
		t.Errorf("the screen of bob got %v", got)
	}
}
```

The test runs the routes, the middleware, the services, the queries, the background work and the live events. It needs 70 ms on SQLite (measured). Only outside systems, such as the mail server, are fakes.

## Decide what to call

Test a service through its route. The test has the same length, and it also checks the access rule and the input.

| You test                                                 | Call                                                                     |
| -------------------------------------------------------- | ------------------------------------------------------------------------ |
| A route, a service, middleware, a provider               | The route, as a user: `a.As(ann).Post`                                   |
| A handler of an event or a job                           | The route that sends it, then `a.Settle()`. Or `a.Publish`, `a.Enqueue`. |
| A schedule or a delay                                    | [`a.Advance`](testing-background-work.md#move-the-time)                  |
| A query of a repository                                  | `a.Get[*repositories.TaskRepository]()`, then the method                 |
| A command                                                | `a.Command`                                                              |
| A service with many rules, and no database               | [A small application](#test-one-service-alone) with this service         |
| A function that only calculates, such as `sortByDueDate` | The function. You need nothing from gusset.                              |

## Write the test package

`todotest` is a small package of your application. Write it one time:

```go title="todotest/todotest.go"
type App struct {
	*gussettest.App
	T      *testing.T
	Mailer *Mailer
}

// New starts the application with an empty database. change is for a test that needs a different configuration.
func New(t *testing.T, change ...func(c *config.Config)) *App {
	t.Helper()
	t.Parallel()
	mailer := &Mailer{}
	return &App{T: t, Mailer: mailer, App: gussettest.New(t, app.New, gussettest.Options[config.Config]{
		Fakes: []any{mailer},
		Config: func(c *config.Config) {
			c.DataDir = t.TempDir()
			c.DB.File = filepath.Join(c.DataDir, "todo.db")
			for _, fn := range change {
				fn(c)
			}
		},
	})}
}
```

`gussettest.New` calls `app.New`, the same function as `main`. It starts the application, and stops it after the test. It also calls `Migrate` of all components, so each test also tests your migrations.

### Give each test its own data

Tests run in parallel, so each test needs its own database and its own folder. For SQLite, set a path in `t.TempDir()`, as above. Go removes the folder after the test. For Postgres, make a database with a new name on a test server, set its URL, and remove it in `t.Cleanup`.

Use the database of production. A test on SQLite does not prove a query for Postgres. An application without a database needs nothing here. Do not make a fake for the disk. Put the folder in the configuration, as `DataDir`.

### Change the configuration

A test never reads the environment, so it gives the same result on each machine. Each field has its default, and a required variable can be empty. The web server gets a free port. Then your function `Config` runs, and then `Validate`, as in production.

To change a value for one test, give `todotest.New` a function:

```go title="services/task_test.go"
a := todotest.New(t, func(c *config.Config) { c.KeepDays = 7 })
```

Do not use `t.Setenv`. Go does not permit it together with `t.Parallel`.

## Insert rows

Write one method for each table. The test then gives only the fields that are important for it:

```go title="todotest/todotest.go"
func (a *App) Project(p schema.Project) schema.Project {
	if p.OwnerID.IsZero() {
		p.OwnerID = a.User(schema.User{}).ID
	}
	if p.Name == "" {
		p.Name = gussettest.Unique("project")
	}
	return insert(a, &a.Tables().Projects, p)
}
```

`a.Project(schema.Project{})` also makes an owner. `gussettest.Unique` returns a name that no other call gets, such as `project-7`. `insert` is a function of your test package. It writes the row with the library that you use, and fails the test after an error. The compiler finds a wrong field and a wrong type of ID.

These methods write directly to the database. No event leaves, and no rule of a service applies. For example, a user can see a project only as its owner, or after `a.Member(project, user)`.

To read or delete a row directly, use the tables: `a.Tables().Tasks.DeleteByID(ctx, task.ID)`.

## Send a request

`a.As(ann)` is a client with a new session of Ann. `Get`, `Post`, `Put`, `Patch` and `Delete` send the input struct of the route, and return the output in the type that you give. An error status fails the test. Use `nil` for a route without an input.

`Fails` expects an error with a code, and returns it:

```go title="services/project_test.go"
refused := a.As(a.User(schema.User{})).Fails("invalid", "POST", "/projects", services.CreateProject{})
if len(refused.Errors) != 1 || refused.Errors[0].Field != "name" {
	t.Errorf("wrong fields: %v", refused.Errors)
}
```

Write the code as text. Clients use this text, so the test must fail when somebody changes it.

The requests do not use a network, but they pass through all middleware. The reference has [all methods of a client](../reference/test-kit.md#requests).

### Write the method As

gusset does not know your [sign-in](sign-in.md), so `As` is code of your application. It makes a real [session](sessions.md):

```go title="todotest/todotest.go"
func (a *App) As(user schema.User) *gussettest.Client {
	a.T.Helper()
	token, err := a.Get[*session.Sessions[schema.Session]]().Start(a.T.Context(), &schema.Session{UserID: user.ID})
	if err != nil {
		a.T.Fatal(err)
	}
	return a.Visitor().With("Authorization", "Bearer "+token.Reveal())
}
```

Each request then passes through your real hook. If a proxy does the sign-in, `As` sets its header: `a.Visitor().With("X-Remote-User", user.Name)`.

### Test the sign-in

`a.Visitor()` is a new browser that is not signed in. It keeps cookies, as a browser does:

```go title="services/auth_test.go"
browser := a.Visitor()
browser.Post[schema.User]("/auth/admin-sign-up", services.SignUp{Name: "Ann", Email: "ann@example.com", Password: password})
browser.Fails("unauthorized", "GET", "/projects", nil)

browser.Post[controllers.LoginResponse]("/auth/login", services.Login{Email: "ann@example.com", Password: password})
browser.Get[[]schema.Project]("/projects", nil) // the browser has the cookie
```

Each visitor has its own address, so it also has its own [rate limits](routes.md#limit-the-requests).

## Replace an outside system

A **fake** is a struct for tests that replaces an outside system. It has the methods of the [interface](application.md#ask-for-an-interface):

```go title="todotest/todotest.go"
// Mailer keeps the messages and sends nothing.
type Mailer struct{ gussettest.Calls[Mail] }

type Mail struct{ To, Subject, Text string }

func (m *Mailer) Send(_ context.Context, to, subject, text string) error {
	return m.Record(Mail{To: to, Subject: subject, Text: text})
}
```

`gussettest.Calls` stores each call, and can make the next calls fail. For a new outside system, write its fake in `todotest/`. Add it as a field of `todotest.App`, and to `Fakes` in `todotest.New`.

Use a fake only when the real system is outside of your machine, costs money, or gives different results. Do not make a fake for a repository that uses the database, because a query with an error must fail the test.

Only an interface can get a fake. The compiler does not accept a different struct for `*repositories.TaskRepository`. gusset refuses a fake that nothing uses. So a test never sends a real mail because a method has a wrong signature. gusset still builds the real `MailClient`, but nothing uses it. A fake also replaces a constructor that returns the interface, such as `NewStorage`.

gusset checks the real constructors before it uses the fakes. So a test fails if the application has no real `Mailer`, because the server does not start without it.

## Test one service alone

Some components have no constructor that you can call, such as `*session.Sessions`, `*gusset.Events` and `*gusset.Clock`. To test a service that needs one of them, start a small application. It has only this service, and the modules that it needs:

```go source="sessions_test.go"
func TestAGuest(t *testing.T) {
	a := gussettest.New(t, func(struct{}) gusset.App {
		return gusset.App{Modules: []gusset.Module{
			session.Module[Session](session.Config{}),
			{Name: "test", Layers: gusset.Layers{"all": {NewSessionsInMemory, NewGuestService}}},
		}}
	})
	guests := a.Get[*GuestService]()
```

`NewSessionsInMemory` makes a [`session.Store`](sessions.md#write-the-queries) with a map. It is a normal constructor here, because `Fakes` only replaces what an application already has. For a fake that the test looks at, write `func() *Mailer { return mailer }`.

This test needs no database, no route and no configuration. It does not test your queries, so prefer the route for a service of a real application.

## Test a command

```go title="services/auth_test.go"
out, err := a.Command("reset-password", ann.Email)
```

`Command` returns the output and the error of the [command](commands.md).

## Next

- [Time, jobs and live events in tests](testing-background-work.md): wait for work, and move the clock.
- [Test kit](../reference/test-kit.md): all methods and messages.
