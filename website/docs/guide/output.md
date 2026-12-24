---
title: Output
description: Return JSON, a file, a cookie, a different status, or a long list.
---

# Output

A handler returns a normal Go value, and gusset writes it as JSON:

```go title="services/project.go"
func (s *ProjectService) List(ctx context.Context, in ListProjects) ([]*schema.Project, error) {
	return s.projects.Visible(ctx, in.User.ID)
}
```

The output can be a struct, a list, a text or a number. A `nil` list becomes `[]`, so the client never gets `null` for a list. `gusset.None` is the status 204 without a body.

A `POST` answers 201, and all other methods answer 200. To change this, set `Status` in the [route options](../reference/web.md#route-options).

The other outputs on this page use types of the package `web`. A service does not import `web`, so write these handlers as methods of the controller. The method calls the service, and then makes the output.

## Send a file

```go title="controllers/task.go"
func (c *TaskController) attachment(ctx context.Context, in services.TaskByID) (web.File, error) {
	file, err := c.tasks.Attachment(ctx, in)
	return web.File{Name: "attachment", Content: file, Download: true}, err
}
```

`Download: true` makes the browser save the file, and not show it. A client can ask for a part of the file with the header `Range`, for example to continue a download.

If you do not know the length, use `web.Stream`. Examples are an archive or an export:

```go source="http_test.go"
func (c *TaskController) export(ctx context.Context, in gusset.None) (web.Stream, error) {
	return web.Stream{Name: "tasks.csv", Write: func(w io.Writer) error {
		_, err := io.WriteString(w, "title\nWater the roses\n")
		return err
	}}, nil
}
```

If the function `Write` returns an error, gusset ends the connection. The client then knows that the content is not complete.

## Set a cookie or a header

`web.Response` adds headers, cookies or a status to a body:

```go title="controllers/auth.go"
func (c *AuthController) login(ctx context.Context, in login) (web.Response[LoginResponse], error) {
	token, err := c.auth.Login(ctx, in.Login)
	return web.Response[LoginResponse]{
		Body:    LoginResponse{Token: token.Reveal()},
		Cookies: []*http.Cookie{cookie(token.Reveal(), int(services.SessionLifetime.Seconds()), in.Client.Secure)},
	}, err
}
```

A header here also replaces a [header that gusset sets](../reference/web.md#response-headers).

## Select the status in the handler

An import can answer 201 if it adds tasks, and 200 if there was nothing to do. List each extra status in `Also`, and set `Status` in the `web.Response`:

```go source="http_test.go"
r.Post("/tasks/import", c.importTasks, web.Route{
	Access: web.Public(),
	Also:   []int{http.StatusOK},
})
// ...
if added == 0 {
	return web.Response[Imported]{Status: http.StatusOK}, nil
}
return web.Response[Imported]{Body: Imported{Added: added}}, nil
```

The OpenAPI document then has both statuses. A status that is not in the list becomes an error 500.

## Return a long list

A page number is slow for a long list, and it misses rows when the list changes. Use a **cursor**: a text that says where the next page starts.

```go title="services/notification.go"
type Page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next"`
}

type ListNotifications struct {
	Limit  int    `query:"limit" default:"100" minimum:"1" maximum:"1000"`
	Cursor string `query:"cursor"`
	User   CurrentUser
}

func (s *NotificationService) List(ctx context.Context, in ListNotifications) (Page[*schema.Notification], error) {
	items, next, err := s.notifications.After(ctx, in.User.ID, in.Cursor, in.Limit)
	return Page[*schema.Notification]{Items: items, Next: next}, err
}
```

`Page` is a struct of your application. The client gets `{"items": [...], "next": "..."}`. It sends `next` as `cursor`, until `next` is empty.

The repository makes the cursor from the last row, and the next query starts after this row. If you sort by a due date, the cursor needs the due date and the ID, because two rows can have the same date. A client must not read or change a cursor.

## Next

- [Errors](errors.md): what the client gets when the handler returns an error.
- [All output types and their fields](../reference/web.md#output-types).
