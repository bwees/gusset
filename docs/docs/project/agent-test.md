---
title: Agent test
description: Can an AI agent write correct code with gusset at the first attempt?
---

# Agent test

An AI agent does not know gusset, because no model learned it. The test shows if the guide, the compiler and the startup errors are sufficient.

## One run

1. The agent gets a copy of the todo application, `AGENTS.md`, and these pages.
2. It gets one task, for example "Add comments to tasks". The task gives all names that the hidden tests use: paths, JSON fields, texts.
3. It writes the code and its own tests, without a person.
4. The hidden tests run on the result. The agent never sees them.
5. The agent reports each error that it got, and what was not clear in the pages. This report improves the pages.

The hidden tests use the routes, the mails and the live events. They do not use the names of new functions.

## The tasks

| Task                               | What it needs                                                     | State   |
| ---------------------------------- | ----------------------------------------------------------------- | ------- |
| Comments of a task                 | Table, migration, routes, access, checks                          | Ready   |
| Complete a task                    | A change that has an effect only one time, an event, a live event | Ready   |
| Weekly summary by mail             | A schedule, and a failure that repeats no other mail              | Ready   |
| New projects in a chat             | An outside system, configuration, a job after the commit          | Ready   |
| Search with a cursor               | Query, long list                                                  | Planned |
| Totals for each project            | Query with groups                                                 | Planned |
| A new name for a field             | Migration that keeps the values                                   | Planned |
| Two users change one task          | Transaction                                                       | Planned |
| A file with a header               | Route with a file                                                 | Planned |
| A value that administrators change | Table, permission, a cache in memory                              | Planned |
| Events of one task in order        | Order key                                                         | Planned |
| A command that repairs data        | Command                                                           | Planned |

Each planned task needs hidden tests that fail on the empty application and pass with a reference solution.

Some tasks have a trap where the usual Go code is wrong. In "Weekly summary", a loop that sends all mails in one handler sends some mails two times after a failure.

## Result of the first runs

2026-12-23, with an older prototype that had its own database package, and one run for each task. The agents were Claude Sonnet subagents. The hidden tests now use the new example. **No agent has done the tasks with the new example.**

| Task            | Hidden tests | Time  | Tokens | Errors of the compiler or at startup | Read the source of gusset   |
| --------------- | ------------ | ----- | ------ | ------------------------------------ | --------------------------- |
| Comments        | Passed       | 110 s | 77,000 | 0                                    | Two files, for names        |
| Complete a task | Passed       | 85 s  | 65,000 | 0                                    | No                          |
| Weekly summary  | Passed       | 88 s  | 68,000 | 0                                    | One search, for a signature |
| Chat            | Passed       | 84 s  | 74,000 | 0                                    | No                          |

- All four agents used the layers correctly. No service used a service.
- Two agents each had one failed test of their own. In both cases, their expectation was wrong, and not the code.
- The agent for the summary added one job for each mail, and thus did not fall into the trap. Its weak point: it read all open tasks and counted them in Go.

**What this result does not show**

- Four runs are few. If the true rate is 50%, four passes still occur in 1 of 16 cases.
- The todo application is a good example to copy from. An empty project is more difficult.
- The agents also got the private instructions of the user, because they ran as subagents. A real test needs a clean environment.
- One model only.

**What changed after the runs**

- The page about background work has the section "One job for each call". The todo application had this defect itself: its daily reminder sent some mails two times after a failure. It is corrected.
- The pages name the code `permission_missing`, and say how to add a fake for a new outside system.
- `AGENTS.md` says where the rights of a guest are, and when a schedule in a test starts.

## When it runs

| When                                          | Runs                         |
| --------------------------------------------- | ---------------------------- |
| After a change of the guide                   | 4 tasks, 1 run each          |
| Before a decision between two forms of an API | 12 tasks, 5 runs, both forms |
| Before a release with a new second number     | 12 tasks, 5 runs             |

One run costs about $0.70 at list price (estimate). The 60 runs for a release thus cost about $40.
