---
title: Web server
description: All route options, input tags, output types, limits, headers and startup errors of the web server.
---

# Web server

The guides [Routes](../guide/routes.md), [Input](../guide/input.md), [Output](../guide/output.md) and [Sign-in](../guide/sign-in.md) explain these parts. This page lists them.

## Route options

`web.Route` is the third parameter of `Get`, `Post`, `Put`, `Patch` and `Delete`.

```go title="controllers/auth.go"
r.Post("/auth/login", c.login, web.Route{
	Access:    web.Public(),
	Status:    http.StatusOK,
	RateLimit: web.RateLimit{Requests: 5, Per: time.Minute},
})
```

| Field        | Type            | Default                                            | Meaning                                                                  |
| ------------ | --------------- | -------------------------------------------------- | ------------------------------------------------------------------------ |
| `Access`     | `web.Access`    | None, required                                     | `web.Public()`, `web.SignedIn()` or `web.Needs(permission)`              |
| `Status`     | `int`           | 201 for `POST`, 200 for others, 204 without output | The status of a success                                                  |
| `Also`       | `[]int`         | None                                               | Other statuses that a `web.Response` can set                             |
| `RateLimit`  | `web.RateLimit` | None                                               | `Requests` in the time `Per`, for each client address                    |
| `MaxBody`    | `int64`         | 10 MB                                              | The largest body in bytes. An upload must set it.                        |
| `Timeout`    | `time.Duration` | 60 s, and none for streams                         | The time until the `ctx` of the handler ends                             |
| `Root`       | `bool`          | `false`                                            | Serves the path [without `/api`](../guide/routes.md#use-a-short-address) |
| `ID`         | `string`        | Service and method, such as `projectCreate`        | The operation ID, and the function in a generated client                 |
| `Summary`    | `string`        | None                                               | The text in the OpenAPI document                                         |
| `Deprecated` | `bool`          | `false`                                            | The mark in the OpenAPI document                                         |

`web.LiveRoute` is the second parameter of [`r.Live`](../guide/live-events.md):

| Field        | Type              | Default        | Meaning                        |
| ------------ | ----------------- | -------------- | ------------------------------ |
| `Access`     | `web.Access`      | None, required | Who can connect                |
| `Transports` | `[]web.Transport` | Both           | `web.WebSocket`, `web.Polling` |

## Input tags

Each field of an input has one source.

| Tag                        | Source                                                                                                           | Required                                   |
| -------------------------- | ---------------------------------------------------------------------------------------------------------------- | ------------------------------------------ |
| `path:"id"`                | `{id}` in the path                                                                                               | Always                                     |
| `query:"limit"`            | `?limit=20`                                                                                                      | With `required:"true"`                     |
| `header:"Accept-Language"` | A header                                                                                                         | With `required:"true"`                     |
| `cookie:"theme"`           | A cookie                                                                                                         | With `required:"true"`                     |
| `json:"title"`             | The JSON body                                                                                                    | Yes, except with `omitzero` or a `default` |
| `body:"image/*"`           | The raw body, as a stream                                                                                        | Always                                     |
| None                       | A type from [`RegisterInputs`](../guide/middleware.md#add-an-input-type), such as `CurrentUser`, or `web.Client` |                                            |

- A field without a source stops the startup.
- A struct without a tag adds its fields to the input.
- A name can occur only one time in an input, also with different sources. An error can thus name the field without its source.

These tags check a value, also in the [configuration](../guide/configuration.md#check-the-values):

| Tag                                           | For                                                                    |
| --------------------------------------------- | ---------------------------------------------------------------------- |
| `minLength`, `maxLength`, `pattern`, `format` | Text. `format` can be `email`, `uri`, `uuid` and others.               |
| `minimum`, `maximum`, `multipleOf`            | Numbers                                                                |
| `minItems`, `maxItems`, `uniqueItems`         | Lists                                                                  |
| `default`                                     | A missing parameter, or a missing field at the first level of the body |

A message says what the value must be, such as `must have at least 8 characters`. It never has the value itself.

### Missing and null

| Go                                                     | Missing        | `null`                          |
| ------------------------------------------------------ | -------------- | ------------------------------- |
| `Title string` with `json:"title"`                     | Error          | Error                           |
| `Title string` with `json:"title,omitzero"`            | `""`           | Error                           |
| `Title *string` with `json:"title,omitzero"`           | `nil`          | Error                           |
| `Title *string` with `json:"title"`                    | Error          | `nil`                           |
| `Note patch.Field[string]` with `json:"note,omitzero"` | `Set` is false | `Set` is true, `Value` is `nil` |

In an input, `omitempty` has the same effect as `omitzero`.

## Output types

| The handler returns                | The client gets                                             |
| ---------------------------------- | ----------------------------------------------------------- |
| A struct, a list, text or a number | JSON                                                        |
| A `nil` list                       | `[]`                                                        |
| `gusset.None`                      | 204, no body                                                |
| `web.File`                         | The content, with support for `Range`                       |
| `web.Stream`                       | Content that a function writes                              |
| `web.Lines[T]`                     | JSON lines (`application/jsonl`), with one `T` in each line |
| `web.Response[T]`                  | `T`, with headers, cookies or a status                      |

| Type                           | Fields                                                                                           |
| ------------------------------ | ------------------------------------------------------------------------------------------------ |
| `web.File`                     | `Name string`, `Type string`, `Modified time.Time`, `Content io.ReadSeekCloser`, `Download bool` |
| `web.Stream`                   | `Name string`, `Size int64`, `Write func(w io.Writer) error`                                     |
| `web.Lines[T]`                 | `Write func(add func(line T) error) error`                                                       |
| `web.Response[T]`              | `Body T`, `Header http.Header`, `Cookies []*http.Cookie`, `Status int`                           |
| `web.Client`, only in an input | `Address string`, `UserAgent string`, `Secure bool`                                              |

- The `Name` of a file decides its content type, unless `Type` is set. `web.Bytes` makes a `Content` from a `string` or a `[]byte`.
- A browser always saves a `web.Stream`, and does not show it.
- `web.NewCookie(name, value, lifetime)` makes a cookie with `HttpOnly`, `SameSite=Lax` and `Path=/`. With a lifetime below zero, the browser removes the cookie. With 0, it keeps the cookie until it closes.
- gusset adds `Secure` to each cookie of a `web.Response` if the client uses HTTPS.
- A `HEAD` request runs the handler, but not the function `Write` of a `web.Stream`.
- The status is the one of the route. For a part of a file it is 206, and for an unchanged file 304.

## Sign-in

[`RegisterInputs`](../guide/sign-in.md) gets a `*web.Inputs` with these methods. A scheme is only for the OpenAPI document. It says how a client signs in.

| Call                         | For                                                                                         |
| ---------------------------- | ------------------------------------------------------------------------------------------- |
| `in.SignIn(fn, schemes...)`  | Sets the sign-in function. Only one component can call it.                                  |
| `in.Resolve(fn, schemes...)` | Adds an [input type](../guide/middleware.md#add-an-input-type). One function for each type. |
| `web.Bearer`                 | A scheme: the client sends `Authorization: Bearer <token>`                                  |
| `web.Cookie(name)`           | A scheme: the client sends this cookie                                                      |
| `web.Scheme{Name, Security}` | A different scheme, for example an API key in its own header                                |

The result of the sign-in function decides the response:

| It returns                                                | Route with `web.SignedIn` or `web.Needs` | Route with `web.Public` and `User *CurrentUser` |
| --------------------------------------------------------- | ---------------------------------------- | ----------------------------------------------- |
| A user and `nil`                                          | The handler gets the user                | The handler gets the user                       |
| `apperr.Unauthorized(...)`                                | 401                                      | The handler gets `nil`                          |
| A different error of `apperr`, such as `apperr.Forbidden` | The status of this error                 | The same                                        |
| A different error, such as from the database              | 500                                      | 500                                             |

## Limits

| Limit                                             | Default                                                               | Change              |
| ------------------------------------------------- | --------------------------------------------------------------------- | ------------------- |
| JSON body                                         | 10 MB                                                                 | `MaxBody`           |
| Time to read the headers                          | 10 s                                                                  | No                  |
| Time to read a JSON body                          | 30 s                                                                  | `WEB_READ_TIMEOUT`  |
| Time in which a client must read each 64 KB       | 30 s                                                                  | `WEB_WRITE_TIMEOUT` |
| Upload                                            | No limit, while a byte arrives each 60 s                              | No                  |
| Part of an [upload in parts](../guide/uploads.md) | The same. A new request waits at most 20 s for the end of an old one. | No                  |
| Time for the handler                              | 60 s, and none for streams                                            | `Timeout`           |

- After `WEB_READ_TIMEOUT` or `WEB_WRITE_TIMEOUT`, gusset closes the connection. A long download has no other limit.
- A [normal handler](../guide/routes.md#use-a-normal-http-handler) can set its own limits with `http.ResponseController`. gusset then does not change them.
- If the handler returns the error of its `ctx` after the time limit, the client gets the code `timeout`.
- For a rate limit, an IPv6 client is its network (`/64`), because one client has many addresses.

## Response headers

`web.Response` can replace each of these headers.

| Header                                                                              | Where                                                                                  |
| ----------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------- |
| `X-Request-Id`                                                                      | Each response                                                                          |
| `X-Content-Type-Options: nosniff`                                                   | Each response                                                                          |
| `X-Frame-Options: DENY`                                                             | Each response                                                                          |
| `Referrer-Policy: same-origin`                                                      | Each response                                                                          |
| `Cross-Origin-Resource-Policy: same-origin`                                         | Each response                                                                          |
| `Cache-Control: no-store`                                                           | Below `/api`, and a route with `Root`                                                  |
| `Content-Security-Policy` that permits nothing                                      | Below `/api`, and a route with `Root`. An uploaded HTML file thus cannot run a script. |
| `Cache-Control: private, no-cache`                                                  | `web.File` and `web.Stream`                                                            |
| `ETag`, from the time and the size                                                  | A `web.File` with `Modified`                                                           |
| `X-Accel-Buffering: no`, so that nginx does not first write the content to its disk | `web.Stream`                                                                           |

If the client accepts gzip, gusset compresses JSON and JSON lines of 1 KB or more.

## Environment variables

`web.Config` reads these variables. The prefix `WEB_` comes from your [configuration](../guide/configuration.md).

| Variable              | Default                                                                                             | Meaning                                                                                                                                                                                             |
| --------------------- | --------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `WEB_ADDRESS`         | The variable [`PORT`](variables-and-commands.md#variables), then the field `Port`, and then `:8080` | Where the server listens                                                                                                                                                                            |
| `WEB_TRUSTED_PROXIES` | None                                                                                                | [Your proxies](../operate/proxy.md), such as `172.18.0.0/16`                                                                                                                                        |
| `WEB_ORIGINS`         | None                                                                                                | [Other origins](../guide/web-application.md#use-a-different-origin) that can use the API, such as `https://app.example.com`. `*` is all origins. Capital letters and a default port have no effect. |
| `WEB_READ_TIMEOUT`    | `30s`                                                                                               | The time to read a JSON body, and how long another body can stop. An upload has its own [limit](#limits).                                                                                           |
| `WEB_WRITE_TIMEOUT`   | `30s`                                                                                               | The time in which a client must read each 64 KB of its response                                                                                                                                     |

Two fields have no variable. Set them in your code, before you call `web.Module(c.Web)`:

- `Port` is the default of `PORT`, for example `c.Web.Port = 3000`.
- `Live` has the [limits of live events](background-work.md#limits-of-live-events).

## OpenAPI document

| In the document                                                                    | Comes from                                                                |
| ---------------------------------------------------------------------------------- | ------------------------------------------------------------------------- |
| Title and version                                                                  | The name of the first module, and the version of the binary or its commit |
| `operationId`: `projectCreate`                                                     | The service and its method: `ProjectService.Create`                       |
| Tag: `project`                                                                     | The controller: `ProjectController`                                       |
| Names of schemas                                                                   | Names of Go types                                                         |
| `security`                                                                         | The ways to sign in. Empty for a public route.                            |
| `x-permission: project.read`                                                       | `web.Needs`                                                               |
| Description of a field                                                             | The tag `doc:"..."`                                                       |
| Summary, deprecated                                                                | `Summary` and `Deprecated` in `web.Route`                                 |
| A schema with `oneOf`, and the reference `x-union-type` to the type of its map key | The method [`Variants`](../guide/output.md#select-the-type-of-the-data)   |
| Schema `LiveEvents`, with the reference `x-live-events`                            | One property for each [live event](../guide/live-events.md#use-the-types) |

## Startup errors

Each message about a route starts with its method and path, such as `GET /projects: `.

| Mistake                                                                                    | Message                                                                                                                           |
| ------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------- |
| No `Access`                                                                                | `no access rule. Set Access in web.Route to web.Needs, web.SignedIn or web.Public`                                                |
| No sign-in exists                                                                          | `the route needs a user, and no component calls SignIn in RegisterInputs`                                                         |
| A permission that is not in `Values`                                                       | `"project.raed" is not in permission.Permission.Values`                                                                           |
| An empty permission                                                                        | `web.Needs has an empty permission. Use web.SignedIn if each user can use the route`                                              |
| A tag of a different library: `validate`, `valid`, `binding`, `min` or `max`               | `services.CreateTask.Title has the tag "validate", and gusset does not read it. Use minLength or maxLength`                       |
| A public route has a user field                                                            | `the route is public, so services.ListProjects.User can be empty. Use *services.CurrentUser`                                      |
| A field without a source                                                                   | `services.CreateProject.Color has no source: add a json, path, query, header or cookie tag, or register string in RegisterInputs` |
| `{id}` without a field                                                                     | `the path has {id}, and services.ListProjects has no field with path:"id"`                                                        |
| A field without `{id}`                                                                     | `services.ProjectByID has path:"id", and the path has no {id}`                                                                    |
| Two fields with one name                                                                   | `services.CreateTask has two fields with the name "id"`                                                                           |
| A route with `Root` and an address of gusset                                               | `a route with Root cannot begin with /api`                                                                                        |
| An option that a [normal handler](../guide/routes.md#use-a-normal-http-handler) cannot use | `a route with an http.Handler has only Access, RateLimit, MaxBody and Timeout`                                                    |
| An upload without a limit                                                                  | `a route with an upload needs MaxBody in web.Route`                                                                               |
| An option that a [route with uploads](../guide/uploads.md) cannot use                      | `a route with uploads has only Access, RateLimit, MaxBody, Timeout and Root`                                                      |
| A body in the input of a route with uploads                                                | `services.StartFile has a json or a body tag, and the start of an upload has no body. Send the values as query or header`         |
| `r.Uploads` without its module                                                             | `r.Uploads needs uploads.Module. Add it to the modules`                                                                           |
| Only a part of a rate limit                                                                | `web.RateLimit needs Requests and Per, both above zero`                                                                           |
| A wrong origin                                                                             | `the origin "app.example.com" must be a scheme and a host, such as https://app.example.com, or there is only *`                   |
| Two routes with one operation ID                                                           | `GET /projects has the same operation ID "projectList". Set ID in web.Route`                                                      |
| A function without a name                                                                  | `the handler has no name. Set ID in web.Route, or use a method`                                                                   |
| `Variants` without a field for the type or the data, or with two of them                   | `services.Change has the method Variants, so it needs exactly one field with a json tag and the type any or jsontext.Value`       |
| `Variants` without an entry                                                                | `services.Change.Variants is empty`                                                                                               |
| `Variants` on the input itself                                                             | `services.Change has the method Variants, so it must be a field of the input, and not the input`                                  |
| A key in `Variants` that cannot be a schema name                                           | `services.Change: the variant "a project" must have only letters, digits, dots, hyphens and underscores`                          |
| Two types with one schema name                                                             | `two types have the schema name Task: schema.Task and events.Task. Rename one`                                                    |
| `web.Needs` without `Can`                                                                  | `web.Needs asks services.CurrentUser, and it has no method Can(permission string) bool`                                           |
| Two sign-in functions                                                                      | `SignIn is called for services.CurrentUser and for services.Guest. Remove one`                                                    |
| Two `Resolve` functions for one type                                                       | `RegisterInputs has two functions for middleware.TimeZone. Remove one`                                                            |
| No built web application, only at the start of the server                                  | `the web application has no index.html. Build it before the server`                                                               |
