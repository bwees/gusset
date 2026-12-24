---
title: Routes
description: Connect a path to a Go method, say who can use it, and limit the requests.
---

# Routes

A **route** connects an HTTP method and a path to a Go method, the **handler**. A controller lists its routes in `RegisterRoutes`:

```go title="controllers/project.go"
func (c *ProjectController) RegisterRoutes(r *web.Router) {
	r.Get("/projects", c.projects.List, web.Route{Access: web.Needs(permission.ProjectRead)})
	r.Post("/projects", c.projects.Create, web.Route{Access: web.Needs(permission.ProjectWrite)})
	r.Get("/projects/{id}", c.projects.Get, web.Route{Access: web.Needs(permission.ProjectRead)})
	r.Post("/projects/{id}/members", c.projects.Share, web.Route{Access: web.Needs(permission.ProjectWrite)})
}
```

Each line has a path, a handler and options, in this order. The router has `Get`, `Post`, `Put`, `Patch` and `Delete`.

gusset adds `/api` before each path, so the first route is `GET /api/projects`. There are no groups with a shared prefix. Each line has the complete path, so a text search always finds the route.

## Write a handler

A handler gets one input struct and returns an output and an error. This handler is a method of the service:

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

gusset reads `Name` from the JSON body and checks its length. It gets `User` from your [sign-in](sign-in.md), and writes the project as JSON. The same struct also describes the route in the [OpenAPI document](api-document.md).

All handlers have this form: `func(context.Context, In) (Out, error)`. If a handler has no output, use `gusset.None` for `Out`. The client then gets the status 204.

Connect the service method directly to the route. Write a method on the controller only if the input or the output needs a type from the package `web`, such as a [file](output.md#send-a-file).

## Say who can use a route

`Access` is the only option that each route needs. If a route has no `Access`, the application does not start. So you cannot make a route public by mistake.

```go
web.Route{Access: web.Public()}                         // everybody
web.Route{Access: web.SignedIn()}                       // each signed-in user
web.Route{Access: web.Needs(permission.ProjectRead)}    // each user with this permission
```

The rule protects the route also if the input has no user field.

`web.Needs` calls the method `Can` of your user type. [Sign-in](sign-in.md#decide-what-a-user-can-do) shows this method.

The rule knows the user, but not the project. It cannot tell that Bob must not see the project of Ann. Check this in the service:

```go title="services/task.go"
func (s *TaskService) List(ctx context.Context, in ProjectByID) ([]*schema.Task, error) {
	if _, err := s.access.Visible(ctx, in.ID, in.User.ID); err != nil {
		return nil, err
	}
	return s.tasks.InProject(ctx, in.ID)
}
```

### Use the user on a public route

A public page can show more to a signed-in user. Use a pointer in the input: `User *CurrentUser`. The field is `nil` for a visitor.

## What happens before the handler

gusset does these checks in this order, and reads the body last:

```mermaid
flowchart LR
  proxy[Request ID, client address] --> site[Cross-origin check]
  site --> mw[Your middleware]
  mw --> limit[Rate limit]
  limit --> user[User]
  user --> permission[Permission]
  permission --> body[Input]
  body --> handler[Handler]
```

A client that is not signed in gets a 401 with the code `unauthorized`. A client without the permission gets a 403 with the code `permission_missing`. This is also true if the body is wrong, because gusset does not read it.

## Limit the requests

An attacker can try many passwords on a sign-in route. A **rate limit** stops this:

```go title="controllers/auth.go"
r.Post("/auth/login", c.login, web.Route{
	Access:    web.Public(),
	Status:    http.StatusOK,
	RateLimit: web.RateLimit{Requests: 5, Per: time.Minute},
})
```

The sixth request gets the status 429 and the code `too_many_requests`. The header `Retry-After` has the seconds until the next request is permitted.

One request becomes free after each part of the time. With 5 requests for each minute, this is every 12 seconds. Each accepted request counts, also a correct sign-in. A refused request does not count.

gusset counts each client address and each route separately. It counts before the sign-in, so a refused request needs no database.

:::warning
All people in one office can have the same address. If the limit is too small, they stop each other.
:::

The count is in the memory of the process. A restart removes it, and with three web processes a client can send three times as many requests. If the server is behind a proxy, set [`WEB_TRUSTED_PROXIES`](../operate/proxy.md). If you do not, all users share one address and one limit.

There is no limit for each account. Count the requests in your service, and return this error:

```go
return gusset.None{}, &apperr.Error{Kind: apperr.KindTooManyRequests, RetryAfter: time.Minute}
```

## Use a short address

A link that a person gets must be short. With `Root`, gusset does not add `/api`:

```go source="http_test.go"
r.Get("/s/{token}/file", c.shared, web.Route{Access: web.Public(), Root: true})
```

```go source="http_test.go"
func (c *TaskController) shared(ctx context.Context, in ByToken) (web.File, error) {
	file, content, err := c.shares.Open(ctx, in.Token)
	return web.File{Name: file.Name, Type: file.Type, Modified: file.CreatedAt, Content: content, Download: true}, err
}
```

All other parts of the route are the same: the access rule, the input, the errors and the OpenAPI document. Use `Root` also for a webhook, or for a path below `/.well-known/`. The path cannot begin with `/api`, `/livez` or `/readyz`.

The token in such a path is a secret. gusset never writes it to the [log](observability.md#know-the-lines-of-gusset).

## Use a normal HTTP handler

Some protocols do not fit an input struct and an output: a WebSocket for an agent, an upload in parts, or a library with its own `http.Handler`. Use `r.Handle` for them:

```go source="http_test.go"
r.Handle("GET /files/{name}", http.HandlerFunc(c.file), web.Route{Access: web.SignedIn()})
```

```go source="http_test.go"
func (c *TaskController) file(w http.ResponseWriter, r *http.Request) {
	user, _ := web.UserOf[Guest](r.Context())
	content, err := c.open(user, r.PathValue("name"))
	if err != nil {
		web.WriteError(w, r, err)
		return
	}
	http.ServeContent(w, r, r.PathValue("name"), time.Time{}, content)
}
```

- The first parameter is a pattern of `http.ServeMux` with the complete path. gusset does not add `/api`. A pattern without a method, such as `/api/uploads/`, gets all methods.
- `Access` and `RateLimit` work as for each other route. `MaxBody` and `Timeout` have no default here.
- `web.UserOf` returns the signed-in user, and `web.WriteError` writes an error in the usual form.
- The route is not in the OpenAPI document.

:::warning
Outside `/api`, gusset adds no content policy to such a route. If the handler shows a file of a user, the script in an HTML file runs with the rights of your page. Use a [typed route](output.md#send-a-file), or set the header `Content-Security-Policy: sandbox`.
:::

## Next

- [Input](input.md): read parameters, JSON, and changes of single fields.
- [Output](output.md): send files, cookies and long lists.
- [Errors](errors.md): return an error that the client can understand.
- [All route options](../reference/web.md#route-options): the body size, the time limit, the status and others.
