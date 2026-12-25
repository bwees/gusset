---
title: Agent guide
description: What an AI agent reads, and what keeps the documentation correct.
---

# Agent guide

An AI agent reads the same pages as a person. `AGENTS.md` in the project tells it which page to read for which task.

## Three readers

| Reader                     | Reads                                   | Where                             |
| -------------------------- | --------------------------------------- | --------------------------------- |
| A person who learns gusset | The guide                               | This site                         |
| A person who writes code   | Names and types                         | `go doc`, pkg.go.dev, the editor  |
| An AI agent                | `AGENTS.md`, then one page for the task | The project, and the module cache |

## AGENTS.md

The [template](template.md) does not have this file yet. The parts, in this order:

1. **The rules.** The layers of the project, and what each of them can use.
2. **One complete feature:** a table, a repository, a service, routes, an event and a test. About 120 lines of code that compile.
3. **Commands:** test, check, new migration, new client.
4. **The rules for tests:** start the complete application, no fake for your own repositories, `a.Settle()` before you check background work, `gusset.Clock` and not `time.Now`.
5. **A list of pages,** one line for each: when to read it, and its path.

```markdown title="AGENTS.md (a part)"
Read a page before you write that kind of code:

    go list -m -f '{{.Dir}}' github.com/bwees/gusset

- All methods that gusset calls: docs/docs/reference/interfaces.md
- Repositories, transactions, changes of tables: docs/docs/guide/database.md
- Events: docs/docs/guide/events.md
- Jobs: docs/docs/guide/background-work.md
- Schedules, long tasks: docs/docs/guide/schedules.md
```

The rules for tests are short:

```markdown title="AGENTS.md (a part)"
## Tests

- Start each test with `a := todotest.New(t)`. It runs the real application and a real database.
- Do not write a mock. Do not add an interface to a repository for a test.
- Call the route: `a.As(user).Post[Out](path, input)`. Do not build a service by hand.
- Make rows with `a.User`, `a.Project` and `a.Task`. For a new table, add a method to `todotest`.
- After a change with background work, call `a.Settle()`. Never call `time.Sleep`.
- Use `a.Now()` and `a.Advance(d)`. In the application, use `gusset.Clock` and never `time.Now()`.
- Only an outside system gets a fake. Put it in `todotest`, with `gussettest.Calls`.
```

[Test your application](../guide/testing.md) gives the reasons.

gusset has no text about queries. If your database library has a guide for agents, `AGENTS.md` names its path.

Why this form:

- An index in a file that always loads works better than a separate file that the agent must open itself.
- Examples and signatures help an agent more than explanations.
- `AGENTS.md` has no text about the internal parts of gusset. It does not help and costs tokens.

## What keeps the pages correct

| Part              | Check in CI                                                                                                        |
| ----------------- | ------------------------------------------------------------------------------------------------------------------ |
| Code examples     | A test compares each block that has a file name with this file, line by line. All other blocks must be correct Go. |
| Startup errors    | A test finds each message of the pages in the source                                                               |
| Error codes       | A test compares the page with all codes that gusset writes                                                         |
| The tutorial      | A test builds and calls it, from an empty folder                                                                   |
| Links and anchors | The build of the site stops at a wrong link                                                                        |
| Promises          | The [test list](test-list.md) says what is tested, and what is not                                                 |

The tables of fields are still written by hand.

## Versions

The site shows the newest release. It has a list for older versions, and one version "next" for `main`.
