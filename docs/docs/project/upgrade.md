---
title: Upgrade
description: Change to a new version of gusset, and what you must do for it.
---

# Upgrade

Most changes that break an application are compiler errors, so an upgrade is short:

1. Read the entry of the version on this page. It lists each change that breaks code, with the text before and after.
2. Update gusset and run `mise run check`.
3. Run the tests. A change that the compiler does not see has a startup error, if this is possible.
4. Make a backup of the database.
5. Deploy. The startup calls [`Migrate`](../guide/database.md#create-and-change-the-tables) of gusset and of the application.

An entry has this form:

> **`h.Remind` is now `h.Job`.** _Compiler error._
> Before: `h.Remind(s.mailDueTask)`
> After: `h.Job(s.mailDueTask)`

Before version 1, a change that breaks applications increases the second number: `0.3.0` to `0.4.0`. Each other change increases the third number.

## To 0.4.0

> **The tags `validate`, `valid`, `binding`, `min` and `max` stop the startup.** _Startup error._ They had no effect in an input, an output or the configuration. Use the [input tags](../reference/web.md#input-tags) of gusset.

> **`web.Needs("")` stops the startup.** _Startup error._ It permitted each user who is signed in.
> Before: `web.Needs("")`
> After: `web.SignedIn()`

> **A fake does not replace a missing constructor.** _The test fails._ Add the real constructor to the application. In a small application for one service, add the fake as a constructor.

> **A test fails for a live event that the application never sends.** _The test fails._ Correct the name in `Events`.

> **The log has the text that you add to an `apperr` error.** _No message._ It is one line with the level `info`.

> **The log has the jobs in memory that a stop loses.** _No message._ It is one line with the level `warn`.

> **`Publish` returns an error for a live event that is too large.** _An error of `Publish`._ With one process, the event was lost, and only the log had a line.

> **Each error of `Publish` rolls back the transaction.** _The error of `gusset.Tx`._ Before, the transaction committed if your code ignored the error of a circle or of the JSON of the event.

> **`SIGTERM` during the startup skips the next `Migrate` and `OnStart`.** _No message._ `gusset.Main` now also returns an error of `Close` in this case.

## To 0.3.0

Stop the old version before you start the new one, or accept this effect: while both run, a live event reaches only the clients of its own version.

> **Live events are a route.** _Startup error._ The clients use the new path. With the path `/socket.io`, they do not change.
> Before: `func (c *LiveController) RegisterLive(l *web.Live) {`
> After: `func (c *LiveController) RegisterRoutes(r *web.Router) {` and `l := r.Live("/socket.io", web.LiveRoute{Access: web.SignedIn()})`

> **The test kit needs the path.** _Compiler error._
> Before: `a.As(bob).Live()`
> After: `a.As(bob).Live("/socket.io")`

> **The server accepts long-polling.** _No message._ With many processes, set sticky sessions in the proxy, or `Transports: []web.Transport{web.WebSocket}`. Clients with `transports: ['websocket']` do not change.

## To 0.2.0

The tables of gusset do not change. On Postgres, the old and the new version can run together.

> **A log line has the pattern of the route, and not the path.** _No message._
> Before: `path=/api/projects/0192f0c1-…`
> After: `route=/api/projects/{id}`

> **The texts of wrong fields are new.** _No message._ A program must compare the `code`, and not a text.
> Before: `expected length >= 8`
> After: `must have at least 8 characters`

> **gusset reads the files of `r.WebApp` at the start of the server.** _Startup error, as before._ A command no longer needs them.

> **`index.html` is also the response to a request without `Accept: text/html`,** such as a health check of `/`. _No message._

> **`PORT` belongs to gusset.** _Startup error._ The web server uses `WEB_ADDRESS`, then `PORT`, and then `:8080`. To keep a different default, set `c.Web.Port`.
> Before: a field with `env:"PORT"`, and code that makes the address from it
> After: nothing

> **The check tags and `Values` have an effect in the configuration.** _Startup error, only for a wrong value._

> **`web.File` and `web.Stream` have more fields.** _Compiler error, only for a literal without field names._
> Before: `web.Stream{"tasks.csv", write}`
> After: `web.Stream{Name: "tasks.csv", Write: write}`

> **gusset adds `Secure` to each cookie of a `web.Response` over HTTPS.** _No message._ A site with HTTP and HTTPS on one host name needs two cookies.

> **A `web.File` with `Modified` has an `ETag`.** _No message._ A header `ETag` in a `web.Response` replaces it.

## Know the tables of gusset

gusset never changes the tables of your application. Only an application with [`river.Module`](../guide/background-work.md#keep-jobs-after-a-restart) has tables of gusset: `river_…` for jobs, and `gusset_schedule` for schedules.

gusset changes them at startup, under the same lock as your own `Migrate`. The order of the two is not fixed. If your migration tool compares the whole database with your code, tell it to ignore these tables.

:::warning
After a change of these tables, a downgrade is not supported. An older binary stops with a clear message.
:::

## Run two versions at the same time

On Postgres, the old and the new version of an application run together during a deployment. gusset promises that this works for two versions with the same second number. For a larger step, stop the old version first. The entry of the version says so.

## Update Go

gusset supports the two newest Go versions, as the Go project does. It starts with Go 1.27. Go 1.28 makes the options shorter, because it permits literals without a type. Both lines then work, and no API changes:

- Go 1.27: `h.Job(s.mailAssignee, gusset.HandlerOptions{Attempts: 5})`
- Go 1.28: `h.Job(s.mailAssignee, {Attempts: 5})`

## Next

- [Deploy](../operate/deploy.md): replace a running version.
