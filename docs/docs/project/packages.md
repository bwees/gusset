---
title: Go packages
description: The Go packages of gusset, what you use from each one, and the libraries behind them.
---

# Go packages

Almost each application imports `github.com/bwees/gusset` and `github.com/bwees/gusset/web`. The other packages are for one task each. They only give the types short names, such as `web.Router`. All packages have one version and are made to work together.

| Package             | What you use from it                                                                                                                                                                   |
| ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `gusset`            | `App`, `Module`, `Layers`, `Rules`, `Main`, `Tx`, `Conn`, `CurrentTx`, `AfterCommit`, `Events`, `Jobs`, `Handlers`, `Commands`, `Clock`, `RequestID`, `Secret`                         |
| `gusset/web`        | `Module`, `Config`, `Router`, `Route`, `RateLimit`, `Inputs`, `Middleware`, `Live`, `Client`, access rules, `UserOf`, `WriteError`, `File`, `Stream`, `Response`, `NewCookie`, `Token` |
| `gusset/river`      | `Module`, `SQLite`, `Postgres`. An application with jobs in memory does not import it.                                                                                                 |
| `gusset/broadcast`  | `Postgres`, for more than one process                                                                                                                                                  |
| `gusset/apperr`     | Errors with a stable code                                                                                                                                                              |
| `gusset/uploads`    | `Module`, `Config`, for a route with [uploads in parts](../guide/uploads.md)                                                                                                           |
| `gusset/session`    | `Module`, `Config`, `Fields`, `Sessions`, `Store`, `Ended`                                                                                                                             |
| `gusset/secret`     | `HashPassword`, `CheckPassword`, `IsOldPassword`, `HashToken`, `Attempts`                                                                                                              |
| `gusset/patch`      | `Field`, for a JSON field that a client can clear                                                                                                                                      |
| `gusset/gussettest` | The test kit, and `Client`, which calls your routes                                                                                                                                    |

All other packages are `internal`, so that a new version can change them.

- No type of River, Huma, `tusd` or a database driver is in the public API. gusset can thus replace such a library.
- The Prometheus client is the exception. You use its types directly.

## Libraries that gusset uses

| Library                                       | For                                                                  | In the public API? |
| --------------------------------------------- | -------------------------------------------------------------------- | ------------------ |
| `danielgtaylor/huma`                          | OpenAPI and validation                                               | No                 |
| `coder/websocket`                             | Live events                                                          | No                 |
| `jub0bs/cors`                                 | CORS                                                                 | No                 |
| `golang.org/x/time`                           | Rate limits                                                          | No                 |
| `tus/tusd`                                    | Uploads in parts, only in `gusset/uploads`                           | No                 |
| `golang.org/x/exp`                            | The type of the logger of `tusd`, only in `gusset/uploads`           | No                 |
| `alexedwards/argon2id`, `golang.org/x/crypto` | Hashes of passwords, only in `gusset/secret`                         | No                 |
| `riverqueue/river`                            | Storage of background work, only in `gusset/river`                   | No                 |
| `jackc/pgx`                                   | `LISTEN` and `NOTIFY`, only in `gusset/broadcast` and `gusset/river` | No                 |
| `robfig/cron`                                 | Times of schedules                                                   | No                 |
| `prometheus/client_golang`                    | Metrics                                                              | Yes                |
| `caarlos0/env`                                | Environment variables                                                | No                 |

River has the license MPL-2.0. When you give a binary with `gusset/river` to other people, name where they find the source of River. The template has the file `THIRD_PARTY`.

The tests of gusset use the driver `ncruces/go-sqlite3`. It is in `go.mod`, but not in your binary unless you import it.
