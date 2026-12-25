---
title: Versions and release
description: What belongs in gusset, how it gets a version, and what must occur before its first release.
---

# Versions and release

This page is for a person who builds gusset. [Go packages](packages.md) lists the packages for a user.

## What is in gusset

| In gusset                                                         | Not in gusset                                                                           |
| ----------------------------------------------------------------- | --------------------------------------------------------------------------------------- |
| Components, layers, start and stop                                | The names and the rules of your layers                                                  |
| Routes, OpenAPI, the static web application                       |                                                                                         |
| The hook for sign-in, and access rules                            | Users, API keys, roles                                                                  |
| The rules of a session: its token, its time limits, its end       | The table of the sessions                                                               |
| The hash of a password and of a token, a limit for wrong attempts |                                                                                         |
| Events, jobs, schedules, long tasks                               |                                                                                         |
| Uploads in parts, on a local disk                                 | Storage in S3                                                                           |
| Live events with Socket.IO                                        | A copy of the data for offline clients: see [Sync](sync.md)                             |
| The time for `Migrate`, and a transaction in `ctx`                | The connection, queries, migrations, IDs, backups: see [Database](../guide/database.md) |
| Storage of jobs in memory, SQLite or Postgres                     |                                                                                         |
| Configuration, commands                                           | Values that an administrator changes                                                    |
| Logs, metrics, health                                             | Traces                                                                                  |
| The test kit                                                      |                                                                                         |
|                                                                   | Mail, file storage, cache: see [Libraries](../reference/libraries.md)                   |

## Versions

- release-please makes the version and the release from the commit messages.
- Before `1.0.0`, a change that breaks applications increases the second number. See [Upgrade](upgrade.md).
- gusset supports the two newest Go versions. It starts with Go 1.27.

## New libraries

A new [library](packages.md#libraries-that-gusset-uses) needs a reason in its pull request, and a check of its size and its authors. The binary of the todo application must stay below 40 MB (a target). The public API must have no type of Huma or `tusd`.

## CI of gusset

| Step                                                                          | When                                         |
| ----------------------------------------------------------------------------- | -------------------------------------------- |
| Format, `go vet`, linter, tests on SQLite and Postgres with the race detector | Each pull request                            |
| The site builds, and all examples compile                                     | Each pull request                            |
| Failure tests and long random tests                                           | Each night                                   |
| Check for known security problems                                             | Each day                                     |
| Agent test                                                                    | Before each release with a new second number |
