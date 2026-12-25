# Agent guide

An AI agent reads the same pages as a person. The page [For AI agents](../docs/docs/guide/agents.md) is its start.

## Three readers

| Reader                     | Reads                                                                             | Where                            |
| -------------------------- | --------------------------------------------------------------------------------- | -------------------------------- |
| A person who learns gusset | The guide                                                                         | The site                         |
| A person who writes code   | Names and types                                                                   | `go doc`, pkg.go.dev, the editor |
| An AI agent                | [For AI agents](../docs/docs/guide/agents.md), then a page for a part that is new | The module cache                 |

## The page for agents

Six models each built a small application from the documentation only. All of them completed it. But they read 11 to 20 pages before the first line of code, because no file said where to start.

So one page is sufficient for a normal feature. Keep it below 5,000 tokens. Put a new part in its own guide, and add one line to the list of the pages.

- The `AGENTS.md` of a project has only the lines that point to the page. A file that always loads must be short.
- The root of this repository has no `AGENTS.md` for users, because this name means rules for the work on gusset.
- The feature is one package, `example/pages/feature`, with plain SQL. An agent thus sees no library that it must also learn.
- Examples and signatures help an agent more than explanations.
- The page has no text about the internal parts of gusset. It does not help and costs tokens.

## What keeps the pages correct

| Part              | Check in CI                                                                                                        |
| ----------------- | ------------------------------------------------------------------------------------------------------------------ |
| Code examples     | A test compares each block that has a file name with this file, line by line. All other blocks must be correct Go. |
| Startup errors    | A test finds each message of the pages in the source                                                               |
| Error codes       | A test compares the page with all codes that gusset writes                                                         |
| The tutorial      | A test builds and calls it, from an empty folder                                                                   |
| Links and anchors | The build of the site stops at a wrong link. For the folder `contributing`, a test finds each file.                |
| Promises          | The [test list](test-list.md) says what is tested, and what is not                                                 |

The tables of fields are still written by hand.
