---
title: Input
description: Read and check the parameters and the body of a request.
---

# Input

The input of a handler is a struct. The tag of each field says where its value comes from:

```go title="services/task.go"
type CreateTask struct {
	ProjectID schema.ProjectID `path:"id"`
	Title     string           `json:"title" minLength:"1" maxLength:"200"`
	DueAt     *time.Time       `json:"dueAt,omitzero"`
	User      CurrentUser
}
```

`ProjectID` comes from the path, and `Title` and `DueAt` from the JSON body. `User` has no tag, because its type comes from your [sign-in](sign-in.md). A client cannot send this field.

If a value is missing or wrong, the handler does not run. The client gets one response with all wrong fields:

```json
{
  "status": 422,
  "title": "Unprocessable Entity",
  "code": "invalid",
  "detail": "the input is not valid",
  "requestId": "0197a3b0-6f1e-7c55-a3c1-0242ac120002",
  "errors": [{ "field": "title", "message": "is required" }]
}
```

For a value in a list or a nested struct, `field` has the path, such as `members[1].role`.

## Read a parameter

Use `path`, `query`, `header` or `cookie`:

```go title="services/notification.go"
type ListNotifications struct {
	Limit  int    `query:"limit" default:"100" minimum:"1" maximum:"1000"`
	Cursor string `query:"cursor"`
	User   CurrentUser
}
```

A path parameter is always required. The others are optional, unless you add `required:"true"`.

A parameter can have the type `string`, `bool`, or a number. It can also have each type with the method `UnmarshalText`, such as `time.Time`, `uuid.UUID`, `netip.Addr`, or an ID type of your own.

For a list, the client repeats the name: `?ids=1&ids=2`. The Go type is `[]int`.

gusset ignores an unknown query parameter, because links often have extra ones.

## Read a JSON body

A field with a `json` tag is required. To make it optional, add `omitzero` or a `default`.

An unknown JSON field is an error, and so is a name with different capital letters. If a client sends `titel` in a `PATCH`, it thus gets an error. Without this rule, the request looks like a success and changes nothing.

If many inputs share some fields, put these fields in a struct and embed it without a tag.

## Check a value

Add the rule as a tag:

```go
Name string `json:"name" minLength:"1" maxLength:"200"`
```

There are rules for text, numbers and lists. See [all input tags](../reference/web.md#input-tags). A tag for the rules of a different library, such as `validate`, stops the startup.

If a rule compares two fields, add the method `Validate`. gusset calls it after the checks of the tags:

```go title="services/auth.go"
type ChangePassword struct {
	Current string `json:"current"`
	New     string `json:"new" minLength:"8" maxLength:"1000"`
	User    CurrentUser
}

func (in ChangePassword) Validate() error {
	if in.New == in.Current {
		return apperr.InvalidField("new", "must be different from the current password")
	}
	return nil
}
```

If a check needs the database, do it in the service.

:::warning
gusset checks the tags only for a request. If your Go code calls the service directly, nothing checks the tags.
:::

## Permit only fixed values

Go has no enum type. Add the method `Values` to a string or an integer type:

```go title="schema/schema.go"
type Role string

const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
	RoleGuest  Role = "guest" // can only read
)

func (Role) Values() []Role { return []Role{RoleAdmin, RoleMember, RoleGuest} }
```

gusset now refuses each other value, and the OpenAPI document has a schema `Role` with the values. Without `Values`, each text is valid.

## Change only some fields

A `PATCH` must change only the fields that the client sends. With a plain `string`, you cannot see the difference between "not sent" and "empty". Use a pointer or a `patch.Field`:

```go title="services/task.go"
type UpdateTask struct {
	ID    schema.TaskID          `path:"id"`
	Title *string                `json:"title,omitzero" minLength:"1" maxLength:"200"`
	DueAt patch.Field[time.Time] `json:"dueAt,omitzero"`
	User  CurrentUser
}
```

A task must have a title, so a pointer is sufficient. `nil` means that the client did not send it. A client can also remove the due date, so `DueAt` has three states: not sent, `null`, or a time. `patch.Field` keeps all three:

```go title="services/task.go"
if in.Title != nil {
	task.Title = *in.Title
}
if in.DueAt.Set {
	task.DueAt = in.DueAt.Value
}
```

`patch.Field` can contain a single value or a list, but not a struct. The reference has a table for [missing and `null`](../reference/web.md#missing-and-null).

## Get an upload

A file is the raw body of the request, not a form. The handler gets it as a stream:

```go title="services/task.go"
type AttachFile struct {
	ID      schema.TaskID `path:"id"`
	Content io.Reader     `body:"application/pdf,image/*"`
	User    CurrentUser
}
```

```go title="controllers/task.go"
const maxAttachment = 5 << 30
// ...
r.Post("/tasks/{id}/attachment", c.tasks.Attach, web.Route{
	Access:  web.Needs(permission.TaskWrite),
	MaxBody: maxAttachment,
})
```

In the browser, send the file itself:

```ts
fetch(url, { method: "POST", body: file });
```

The request has no field for the file name. Send it as a query parameter or a header.

The handler starts before the upload is complete. gusset does not keep the file in memory and writes no temporary file. If the upload stops, `Read` returns an error. Your handler must then remove the part that it wrote.

`MaxBody` is required here. Without a limit, one user can fill the disk.

If a file is too large for one request, receive it [in parts](uploads.md).

## Next

- [Uploads in parts](uploads.md): receive a large file that continues after a lost connection.
- [Output](output.md): return a file, a cookie or a long list.
- [Middleware](middleware.md#add-an-input-type): make a type of your own available in each input.
- [Errors](errors.md): the complete error response.
