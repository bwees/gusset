---
title: Live events
description: Send events to connected browsers and applications through Socket.IO.
---

# Live events

Ann shares a project with Bob, and Bob must see it at once, without a reload. A **live event** tells a connected browser that something changed. The service does not know about browsers. It publishes an [event](events.md) in the usual way:

```go title="services/notification.go"
return s.events.Publish(ctx, events.NotificationCreated{UserID: e.UserID, Text: text})
```

One controller has the list of everything that leaves:

```go title="controllers/live.go"
func (c *LiveController) RegisterRoutes(r *web.Router) {
	l := r.Live("/live", web.LiveRoute{Access: web.SignedIn()})
	l.Connect(func(user services.CurrentUser) []web.Room {
		return []web.Room{web.Room(user.ID.String()), web.Room(user.Session.ID.String())}
	})
	l.Send(func(e events.NotificationCreated) ([]web.Room, events.NotificationCreated) {
		return []web.Room{web.Room(e.UserID.String())}, e
	})
	l.Disconnect(func(e session.Ended[schema.Session]) []web.Room { return []web.Room{web.Room(e.Session.ID.String())} })
}
```

`r.Live` is a [route](routes.md) with the address `/api/live`. `Access` says who can connect, as for each route. It is required, and all functions of `l` are optional.

A **room** is a group of connections. `Connect` puts each new connection into rooms, here one for the user and one for the session. `Send` says which rooms get an event, and what the browser gets. If Bob has two open tabs, both are in his room, and both get the notification.

A live event leaves only after the commit. A rollback removes it.

## Receive the events in the browser

Use the official Socket.IO client, with the path of your endpoint:

```ts title="web/src/lib/api/live.ts"
import { io, type Socket } from "socket.io-client";
import type { components } from "./schema";

type LiveEvents = components["schemas"]["LiveEvents"];
type ServerEvents = { [Name in keyof LiveEvents]: (data: LiveEvents[Name]) => void };

export const socket: Socket<ServerEvents, Record<string, never>> = io({
  path: "/api/live",
});

socket.on("connect", () => loadAgain());
socket.on("NotificationCreated", (e) => show(e.text));
```

`loadAgain` and `show` are functions of your application. If the client also [sends events](#receive-events-from-the-client), `Record<string, never>` becomes the type of these events.

**Load your data in `connect`.** The client calls it after the first connection and after each reconnect. A browser does not get the events that it missed, so it must load its data again.

This is sufficient, because gusset makes one promise: from `connect` until `disconnect`, no event is missing. When the server cannot keep the promise, it closes the connection. The client connects again and loads its data. There is no other case for the client.

`socket.recovered` is never `true`, because gusset does not send old events again.

For a mobile application, load the visible list also when the application opens, and keep the last answer to show it without a network. Do not ask only for rows with `updatedAfter=<time>`. This misses removed rows, a changed access, and a change that commits late.

### Use the types

The [OpenAPI document](api-document.md) has the schema `LiveEvents`, with a property for each event that the server sends. `openapi-typescript` makes the types from it. A wrong event name or a wrong field is then a compiler error.

The clients for Swift, Kotlin and Dart have no typed events. Decode the data into the generated type.

## Select the data

`Send` can return a different struct. In this example, Ann does not see the IDs of the other users:

```go source="live_test.go"
l.Send(func(e TasksDone) ([]web.Room, LiveTasksDone) {
	return rooms(e.UserIDs), LiveTasksDone{TaskIDs: e.TaskIDs}
})
```

`rooms` is a function of your application that makes one room for each ID.

Send the ID of the thing that changed, not its content. The browser then loads it through a route with the usual access rule. With IDs, the order of two events is not important. gusset keeps the order in one transaction, but not between two transactions.

These functions only calculate. If you need a query, do it in an event handler, and publish an event with the result.

## Select the rooms

The server decides the rooms. `Connect` returns the ones that a connection always has. Two are sufficient for most applications: the user ID and the session ID.

For a project with ten members, send to ten user IDs. Do not make a room for the project, because its members change. A connection in two of the rooms gets the event one time. If there are no rooms, nobody gets it. `web.Everyone` is the room of all connections of the endpoint.

## Receive events from the client

Most data goes to the server through a route. Use `On` when the client selects what it wants to see, such as the project that is open:

```go source="live_test.go"
func (c *LiveController) openProject(ctx context.Context, conn *web.Connection, in OpenProject) (gusset.None, error) {
	if err := c.boards.Check(ctx, in.User.ID, in.ProjectID); err != nil {
		return gusset.None{}, err
	}
	if err := conn.SetRooms(ctx, projectRoom(in.ProjectID)); err != nil {
		return gusset.None{}, err
	}
	tasks, err := c.boards.Tasks(ctx, in.ProjectID)
	if err != nil {
		return gusset.None{}, err
	}
	return gusset.None{}, conn.Send(tasks)
}
```

Bind it with `l.On("openProject", c.openProject)`. The input has the same [tags](input.md) as the input of a route, and also the user.

- **`SetRooms`** replaces the rooms that this connection got from `SetRooms` before. The rooms from `Connect` stay. Without a room, it only leaves the old ones.
- **`Send`** gives events to this connection only. The name and the data come from the `l.Send` of the same type. gusset ignores the rooms there.

Other events for this connection wait until the function returns. So enter the room first, and then load the data: the client gets the first data before each newer event.

```ts
socket.on("connect", () =>
  socket.emit("openProject", { projectId }, (problem, result) => {
    /* ... */
  }),
);
```

`problem` is `null` after a success. Otherwise it is the same [JSON as from a route](errors.md). Send the event in `connect`, because a new connection has only the rooms from `Connect`.

The function has 10 seconds. The events of one client run one after the other.

## Know who is in a room

`OnJoinRoom` and `OnLeaveRoom` run for each connection that joins or leaves a room:

```go source="live_test.go"
	l.OnJoinRoom(c.changed)
	l.OnLeaveRoom(c.changed)
// ...
func (c *LiveController) changed(ctx context.Context, room web.Room) error {
	slog.InfoContext(ctx, "room", "name", room, "connections", c.rooms.Connections(string(room)))
	return nil
}
```

`web.UserOf[CurrentUser](ctx)` returns the user, if the endpoint has one. The hooks do not run for `web.Everyone`.

- `OnLeaveRoom` runs one time for each join, also after a lost connection, an expired sign-in and a shutdown. It cannot run after `kill -9`.
- In a change of the rooms, the connection first joins the new ones, and then leaves the old ones.
- While `OnJoinRoom` runs, the connection already counts, but it gets no events of the room. After an error, the connection is not in the room, and `OnLeaveRoom` does not run for it. `SetRooms` returns the error. For a room from `Connect`, the connection closes, and the client tries again.
- A hook has 10 seconds. A slow one delays only its own connection.

`*gusset.LiveRooms` is a component with the current numbers. A service can ask for it:

- `Connections(room)` is the number of connections in a room. A user with two open tabs has two.
- `Occupied()` has each room with a connection, and its number.

Both know **only this process**. For the numbers of [many processes](processes.md), let each process write its own to the database at an interval.

### Start work for a room

Some work is necessary only while a person looks at a room, such as the import of tasks from an outside calendar. Do not use `Connections(room) == 1` to find the first connection:

- If two connections join at the same moment, both can see 2. Then nobody starts the work.
- A different process has its own number, so each process has its own first connection.

Call the service for each join instead, and make a second call harmless. Here, the table `imports` has one row for each project that needs an import:

```go
func (c *LiveController) joined(ctx context.Context, room web.Room) error {
	return c.imports.Need(ctx, string(room))
}

// Need runs for each join. Only the first one adds a row.
func (r *ImportRepository) Need(ctx context.Context, room string) error {
	_, err := gusset.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO imports (room, needed_at) VALUES ($1, $2)
		ON CONFLICT (room) DO UPDATE SET needed_at = excluded.needed_at`, room, r.clock.Now())
	return err
}
```

`joined` is the function of `l.OnJoinRoom`. `c.imports` is a service that calls the repository.

To find the end, let each process call `Need` for its rooms in `Occupied()` at an interval, with [`h.Run` and `EachProcess`](schedules.md). A row with an old time then needs no more work. This also works after `kill -9`, when `OnLeaveRoom` cannot run.

## Sign a connection in

`Access` is `web.Public()`, `web.SignedIn()` or `web.Needs(permission)`. A public endpoint needs no sign-in, and `Connect` then cannot have the user.

For the other two, gusset finds the user with the same [sign-in function](sign-in.md) as for a route, so there is no second sign-in code. A browser sends its cookie. A mobile application sends the `Authorization` header. gusset ignores the `auth` option of the client.

If your web application is on a different origin, set [`WEB_ORIGINS`](web-application.md#use-a-different-origin). A page of an origin that is not in the list cannot connect. With `WEB_ORIGINS=*`, each page can connect.

If the server refuses or ends a connection, the client must sometimes [connect again itself](../reference/background-work.md#connection-errors-of-live-events).

### End a connection

`Disconnect` ends the connections of a room at once, in all processes. The example uses it for a [session that ended](sessions.md#end-a-session).

gusset also does the sign-in of each open connection again every 5 minutes, as OWASP recommends. This check finds an expired session and a removed user. It also replaces the rooms from `Connect`, so a user who is no longer an administrator leaves the room for administrators. If the check fails because the database is not available, the connection stays until the next check.

The check does not know who can stay in a room from `SetRooms`. If a user loses the right to a room, end the connection with `Disconnect`. The client connects again only after `socket.connect()`.

The check uses the session, so an open tab keeps the session active. A session can end in the same moment as a connect. The connection then lives until the next check, at most 5 minutes.

## Show progress

Progress is a normal event that you publish often, such as `ImportProgress{UserID: user, Percent: 50}`.

Publish it outside of `gusset.Tx`. In a transaction, it leaves only after the commit. Send it when the percentage changes, not for each block. With many processes, each call is one statement on Postgres.

## Change an event later

The browser sees the name of the Go type without its package, such as `NotificationCreated`. A mobile application can be older than the server. If you change the data, send a second version under a different name:

```go source="live_test.go"
l.Send(importReadyV2, web.LiveOptions{Name: "ImportReadyV2"})
```

## Select the transports

A client of Socket.IO starts with HTTP long-polling and then changes to WebSocket. Some networks and devices permit only HTTP. The client then stays on long-polling. The promise above is the same for both.

A client can limit itself with its option `transports`. The endpoint can limit all clients:

```go
r.Live("/live", web.LiveRoute{Access: web.Public(), Transports: []web.Transport{web.WebSocket}})
```

With only `web.WebSocket`, the JavaScript client needs `transports: ['websocket']`. With only `web.Polling`, there is no change to WebSocket.

## Use many processes

Browsers can connect to each process. Add the module [`broadcast.Postgres()`](processes.md#send-messages-between-processes), and each process sends an event to its own browsers:

```mermaid
sequenceDiagram
  participant S as Service
  participant P as Postgres
  participant A as Process 1
  participant B as Process 2
  S->>P: write rows, NOTIFY, commit
  P-->>A: message
  P-->>B: message
  A-->>A: send to its browsers in the rooms
  B-->>B: send to its browsers in the rooms
```

Postgres commits the rows and the message together, also when the process stops at that moment. With long-polling, all requests of one connection must reach the same process. Set this in your proxy, or permit only `web.WebSocket`. A process without a web server can also send live events.

If a process loses its connection to Postgres, it can miss messages. So it closes all its browser connections, and refuses new ones until the connection works again. Then the browsers connect and load their data.

## Next

- [Limits of live events](../reference/background-work.md#limits-of-live-events): size, number and times.
- [Test live events](testing-background-work.md#check-the-screen-of-a-user): open a connection in a test, and send events.
