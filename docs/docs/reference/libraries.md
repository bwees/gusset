---
title: Libraries
description: One line for each need that gusset does not cover.
---

# Libraries

gusset does not cover these needs. Each library works with it without an adapter. Put a client for an outside system in a repository.

| You need                                         | Library                                                                                                                                                | Note                                                                                   |
| ------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------- |
| Queries with types, an ORM                       | [`sqlc`](https://sqlc.dev), [`uptrace/bun`](https://pkg.go.dev/github.com/uptrace/bun), [`skudra-go/ant`](https://pkg.go.dev/github.com/skudra-go/ant) | It must accept an existing `*sql.Tx`. See [Database](../guide/database.md#use-an-orm). |
| Files for migrations                             | [`pressly/goose`](https://pkg.go.dev/github.com/pressly/goose/v3)                                                                                      | Call it in [`Migrate`](../guide/database.md#create-and-change-the-tables)              |
| Backups of SQLite while the application runs     | [`litestream`](https://litestream.io)                                                                                                                  | A separate process                                                                     |
| Different calls at the same time                 | [`golang.org/x/sync/errgroup`](https://pkg.go.dev/golang.org/x/sync/errgroup)                                                                          | Always set a limit                                                                     |
| One call for many callers                        | [`golang.org/x/sync/singleflight`](https://pkg.go.dev/golang.org/x/sync/singleflight)                                                                  |                                                                                        |
| At most N calls each second to a server          | [`golang.org/x/time/rate`](https://pkg.go.dev/golang.org/x/time/rate)                                                                                  |                                                                                        |
| Try a call again while the caller waits          | [`sethvargo/go-retry`](https://pkg.go.dev/github.com/sethvargo/go-retry)                                                                               | If nobody waits, use a [job](../guide/background-work.md)                              |
| Sign-in with a different server (OpenID Connect) | [`coreos/go-oidc`](https://pkg.go.dev/github.com/coreos/go-oidc/v3/oidc) and [`golang.org/x/oauth2`](https://pkg.go.dev/golang.org/x/oauth2)           | See [Sign-in](../guide/sign-in.md)                                                     |
| Passkeys                                         | [`go-webauthn/webauthn`](https://pkg.go.dev/github.com/go-webauthn/webauthn)                                                                           |                                                                                        |
| Mail                                             | [`wneessen/go-mail`](https://pkg.go.dev/github.com/wneessen/go-mail)                                                                                   | Send it in a job                                                                       |
| Files in S3                                      | [`aws/aws-sdk-go-v2`](https://pkg.go.dev/github.com/aws/aws-sdk-go-v2/service/s3)                                                                      |                                                                                        |
| A cache in memory                                | [`maypok86/otter`](https://pkg.go.dev/github.com/maypok86/otter/v2)                                                                                    | Only after a measurement                                                               |
| Traces                                           | [`go.opentelemetry.io/otel`](https://pkg.go.dev/go.opentelemetry.io/otel)                                                                              |                                                                                        |

The list is short on purpose. A library is here only if it has current releases and a clear task.
