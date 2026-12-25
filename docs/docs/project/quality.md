---
title: How gusset tests itself
description: The tests, the load targets and the failures that gusset must survive.
---

# How gusset tests itself

**A page is a promise, and each promise has a test.** The [test list](test-list.md) has the tests of each page. The pull request that builds a page also builds its part of the list.

## Kinds of tests

| Kind                 | What it proves                                                                     | When                                               |
| -------------------- | ---------------------------------------------------------------------------------- | -------------------------------------------------- |
| Behavior             | One promise of a page, through the public API                                      | Each pull request                                  |
| Must not compile     | A wrong program gives the compiler error that the page shows                       | Each pull request                                  |
| Startup errors       | Each row of each table of startup errors, with the complete text                   | Each pull request                                  |
| Random inputs (fuzz) | The JSON input and the Socket.IO packets never panic.                              | 1 minute on each pull request, 1 hour each night   |
| Race detector        | No data race in all tests above                                                    | Each pull request                                  |
| Two processes        | Real processes on one Postgres, and a second process on one SQLite file            | Each pull request                                  |
| Failures             | The list below                                                                     | Each night                                         |
| Load                 | The numbers below                                                                  | Each pull request that changes Go code             |
| Clients              | The official Socket.IO client, `tus-js-client`, and the generated TypeScript types | Each pull request                                  |
| Agent test           | An AI agent writes correct code with gusset                                        | Before a release. See [Agent test](agent-test.md). |

### A test that must not compile

A folder has small programs, each with the expected error in a comment. The test runs `go vet` on each of them.

```go
h.Job(s.clean) // want "does not match func(context.Context, J) error"
```

### One set of tests for each engine

An engine is the storage of background work. The tests of transactions, jobs and time get the engine as a parameter: memory, SQLite or Postgres. A new engine must pass the same set. This makes River replaceable.

gusset does not test a library for queries. The two example applications show that plain SQL and an ORM work with `gusset.Tx`.

## Failures that gusset must survive

| Failure                                                      | What must be true after it                                                                      |
| ------------------------------------------------------------ | ----------------------------------------------------------------------------------------------- |
| `kill -9` at a random moment, 200 times, with load           | No lost job, no lost event. A handler with `WritesOnce` wrote one time.                         |
| Postgres stops for 30 s                                      | The process continues. Requests that need the database get 500. Jobs continue after the return. |
| The Postgres connection for `LISTEN` ends                    | Browsers connect again, and jobs start with a delay of at most the poll time                    |
| Disk full on SQLite                                          | A clear error for the request, no damaged database, and normal work after space is free         |
| Second process on one SQLite file                            | It stops with a clear message. The first one continues.                                         |
| Two versions of the application at the same time on Postgres | No job fails because its handler is unknown                                                     |
| `kill -9` during `Migrate`                                   | The lock is free. The next start calls `Migrate` again.                                         |
| Clock moves one hour back or forward                         | A schedule does not run two times for the same time                                             |
| Slow browser, 2,000 browsers                                 | Other browsers get each event                                                                   |

## Load targets

The numbers are from research on a virtual machine with 6 CPUs (AMD EPYC Milan). They are targets for the build, not measured results of gusset.

| Work                                                   | SQLite | Postgres        |
| ------------------------------------------------------ | ------ | --------------- |
| Small write transactions each second                   | 1,500  | 5,000           |
| Requests that read one row, each second                | 10,000 | 5,000           |
| Empty jobs each second, 10 workers                     | 1,500  | 5,000           |
| Delay from commit to start of a job, median            | 60 ms  | 10 ms           |
| Delay from commit to a browser, median                 | 10 ms  | 20 ms           |
| Start of the example application with a current schema | 200 ms | 500 ms          |
| Size of the todo binary                                | 40 MB  | the same binary |

- 1,000,000 finished jobs in the table must not change these numbers by more than 20%.
- The numbers in this table are limits for one named machine. A pull request uses only the comparison with `main`, because the machines of CI change.

## Versions in CI

| Part     | Versions                                                                    |
| -------- | --------------------------------------------------------------------------- |
| Go       | The oldest supported version and the newest one                             |
| Postgres | The oldest version with support by the Postgres project, and the newest one |
| SQLite   | The version in the driver `ncruces/go-sqlite3`                              |
| Systems  | Linux on amd64 and arm64. macOS for development. Windows is not supported.  |

## Tests of the test kit

The [test kit](../guide/testing.md) is also a promise. A second set of tests starts a failing test as a process and compares its output. A test kit with a defect can hide each other defect.
