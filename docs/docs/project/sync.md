---
title: "Proposal: sync API"
description: How a client could get the changes that it missed, and when gusset needs this.
---

# Proposal: a sync API

A mobile application that works offline needs its own copy of the data. This page is a proposal for this. Nothing on it is built or tested. The first version [does not have it](decisions.md#sync-api).

## What a sync API is

A phone has a local database with the projects of Ann. The phone was off for two days. It must now learn what changed.

- **A live event** says "something changed now". A client that is off does not get it.
- **A sync API** answers "what changed since my last visit?". The client can ask at any time.

The answer has new and changed rows, and the IDs of the rows that Ann must not have any more. The two work together: a live event tells the phone to start a sync.

## Three problems that the design must solve

| Problem            | Example                                                                                                                              |
| ------------------ | ------------------------------------------------------------------------------------------------------------------------------------ |
| **Removed rows**   | A task is gone from its table. How does the server know that the phone must remove it?                                               |
| **Changed access** | Bob shares an old project with Ann. No row of its tasks changed, but Ann needs all of them. When Bob removes her, they must go away. |
| **Late commits**   | Change 7 commits before change 6. A client that has seen 7 never asks for 6.                                                         |

## The proposal

For each session, the server remembers which rows the client has: a list of IDs and versions. For each sync, it does this:

1. It runs a normal query: "all tasks that Ann can see".
2. It compares the result with the list.
3. It sends each row with a new version, and the ID of each row that is not in the result any more.

One comparison solves all three problems. The reason why a row is gone is not important: deleted, or no access.

The cost: each sync reads the ID and the version of each visible row. The limit is about 100,000 visible rows for each user (an estimate). A list of all changes permits more rows. But it needs a trigger, a second table and special code for changed access for each type.

### What the application writes

One entry for each type: which rows a user can see, and what the client gets.

```go
func (c *SyncController) RegisterSync(s *web.Sync) {
	s.Type("ProjectV1", c.projects.Visible, toSyncProject)
	s.Type("TaskV1", c.tasks.Visible, toSyncTask)
}
```

`Visible` is the same access query that the routes use. The version in `ProjectV1` is for old mobile applications.

### What gusset does

- One table with the list of IDs and versions of each session. This needs `river.Module` or a second module for the database.
- It reads the version from each row. Your migration adds the column, and a database trigger increases it, so that each change counts.
- `POST /api/sync` with the wanted types. The answer is JSON lines:

```json
{"type":"ProjectV1","change":"set","data":{"id":"0199…","name":"Garden"}}
{"type":"TaskV1","change":"remove","id":"0199…"}
{"type":"SyncComplete","ack":"42"}
```

- The client sends the last `ack` with the next request. gusset then knows that the client has these rows.
- An unknown or old `ack` gives a `SyncReset` line. The client removes its data, and all rows follow.
- The types are in the OpenAPI document.

### What stays with the client

- The local database, its migrations, and the transaction that applies the lines.
- The time of a sync: at the start, at `connect`, and after a live event.
- **Changes that the user makes offline.** A phone sends them through the normal routes. The sync API is only for reads.

### Open points, if you select it

- Measure a comparison with 10,000 and 100,000 rows before the build.
- gusset does not know the sessions of your application. The [sign-in hook](../guide/sign-in.md) must also give a stable ID for each device.

## Without a sync API

These steps are sufficient for many clients, and the first version supports all of them:

- Load the visible list again at `connect` and when the application opens.
- For a large list, load only the pages on the screen.
- Keep the last answer on the phone, to show something while it has no network.

Do not build a sync with only `updatedAfter=<time>`. It misses removed rows, changed access and late commits.
