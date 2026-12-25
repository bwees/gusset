---
title: Move an existing application
description: The order of the steps, and what each part of a Go web application becomes.
---

# Move an existing application

You can move a Go web server to gusset without a change of its services and repositories. A trial with an application of 4,700 lines changed almost only the controllers, the errors and the startup. It had 600 lines less after the move.

## What each part becomes

| You have                                                 | With gusset                                                                                                        |
| -------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------ |
| A list of constructors for dependency injection          | The same constructors, in [layers](application.md)                                                                 |
| `main`, flags, signals, a shutdown                       | [`gusset.Main`](configuration.md#use-the-values)                                                                   |
| Functions that read environment variables                | One [struct](configuration.md). You can do this last.                                                              |
| Middleware that finds the user                           | [`in.SignIn`](sign-in.md)                                                                                          |
| `requireUser` and `requireAdmin` in handlers             | [`Access`](sign-in.md#decide-what-a-user-can-do) in the route                                                      |
| A handler that reads the body, checks it and writes JSON | A method with an [input struct](input.md) and an output                                                            |
| Tags of a validation library                             | The [tags](../reference/web.md#input-tags) of gusset, such as `minLength`                                          |
| An error type with a status                              | [`apperr`](errors.md)                                                                                              |
| A handler for files, `Range` or a stream                 | [`web.File` or `web.Stream`](output.md), or the old handler with [`r.Handle`](routes.md#use-a-normal-http-handler) |
| An upload in parts                                       | [`r.Uploads`](uploads.md)                                                                                          |
| A library with its own `http.Handler`, a WebSocket       | [`r.Handle`](routes.md#use-a-normal-http-handler)                                                                  |
| A goroutine with a ticker                                | A [schedule](schedules.md)                                                                                         |
| `go func()` after a request                              | A [job](background-work.md)                                                                                        |
| The frontend in a folder or in the binary                | [`r.WebApp`](web-application.md)                                                                                   |
| Code for `os.Args`, such as a new password               | A [command](commands.md)                                                                                           |

## Do it in this order

1. **Start the application with gusset.** Put all constructors in one module, and call `gusset.Main`. Do not set `Rules` yet.
2. **Give gusset the database.** If the constructor returns a type of an ORM, add a second one that returns its `*sql.DB`. gusset closes it, and [`gusset.Tx`](database.md#use-a-transaction) needs it.
3. **Bind the old handlers with `r.Handle`.** The application works now, and you can release it.
4. **Change the errors to `apperr`.** Keep a variable for each error that your code compares.
5. **Move one controller at a time** to `r.Get`, `r.Post` and so on. Set `ID` in the route, so that the functions of your generated client keep their names.
6. **Move the background work**, and then the configuration.
7. **Add `Rules`**, and correct what they find.

## Look at these differences

- **Required fields:** a JSON field is required, unless it has `omitzero` or a `default`. An unknown field is an error. If your client sends more fields than the server knows, change the client first.
- **Wrong input is 422**, not 400.
- **The path of a typed route** starts with `/api`, unless the route has [`Root`](routes.md#use-a-short-address). A path with `r.Handle` is complete.
- **A slash at the end** is a part of the path. `/api/users/` is not `/api/users`.
- **One body limit for JSON:** 10 MB. An upload must set its own `MaxBody`.
- **`time.Now` continues to work**, but a test cannot move it. Change it to [`gusset.Clock`](testing-background-work.md#move-the-time) where a test needs it.

- **Constructors and `RegisterRoutes`** also run for each [command](commands.md), such as `todo openapi`. Work that needs the database or a file belongs in `OnStart`.

## Look at what your users can see

These differences do not break the build, so read the list before the first release:

- **Variables:** a wrong value stops the startup.
- **`null`** for a field is an error, except for a pointer without `omitzero` and for `patch.Field`.
- **A slash at the end:** an open browser tab with the old page still calls the old paths.
- **The header `Accept`:** an unknown path gives `index.html` only to [some clients](web-application.md#send-it-from-the-same-server).
- **Behind a proxy:** [add the proxy](../operate/proxy.md) before the first start. If you do not, cookies have no `Secure`, and all users share one address.
- **`Host`:** a proxy that changes it can stop [your own site](../operate/proxy.md#if-gusset-refuses-your-own-site).
- **New response headers:** a page of a different site cannot show your pages in a frame, or your files. See [the list](../reference/web.md#response-headers).
- **Commands:** an unknown command is an error. `todo help` shows the list.
- **The OpenAPI document** is at `/api/openapi.json`. The names of its schemas are the names of your Go structs. A struct that embeds a different one has its own name, so types of a generated client can get new names.

## Next

- [First application](getting-started.md): see all parts in a small program.
- [Test your application](testing.md): start the complete application in a test, before you change the controllers.
