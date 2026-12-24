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
func (c *LiveController) RegisterLive(l *web.Live) {
	l.Connect(func(user services.CurrentUser) []web.Room {
		return []web.Room{web.Room(user.ID.String()), web.Room(user.Session.ID.String())}
	})
	l.Send(func(e events.NotificationCreated) ([]web.Room, events.NotificationCreated) {
		return []web.Room{web.Room(e.UserID.String())}, e
	})
	l.Disconnect(func(e session.Ended[schema.Session]) []web.Room { return []web.Room{web.Room(e.Session.ID.String())} })
}
```

A **room** is a group of connections. `Connect` puts each new connection into rooms, here one for the user and one for the session. `Send` says which rooms get an event, and what the browser gets. If Bob has two open tabs, both are in his room, and both get the notification.

A live event leaves only after the commit. A rollback removes it.

## Receive the events in the browser

Use the official Socket.IO client. Set `transports`, because the server has no long-polling:

```ts title="web/src/lib/api/live.ts"
import { io, type Socket } from 'socket.io-client';
import type { components } from './schema';

type LiveEvents = components['schemas']['LiveEvents'];
type ServerEvents = { [Name in keyof LiveEvents]: (data: LiveEvents[Name]) => void };

export const socket: Socket<ServerEvents, Record<string, never>> = io({
  path: '/api/socket.io',
  transports: ['websocket'],
});

socket.on('connect', () => loadAgain());
socket.on('NotificationCreated', (e) => show(e.text));
```

`loadAgain` and `show` are functions of your application.

**Load your data in `connect`.** The client calls it after the first connection and after each reconnect. A browser does not get the events that it missed, so it must load its data again.

This is sufficient, because gusset makes one promise: from `connect` until `disconnect`, no event is missing. When the server cannot keep the promise, it closes the connection. The client connects again and loads its data. There is no other case for the client.

`socket.recovered` is never `true`, because gusset does not send old events again. For a mobile application that works offline, see the proposal for a [sync API](../project/sync.md).

### Use the types

The [OpenAPI document](api-document.md) has the schema `LiveEvents`, with a property for each event. `openapi-typescript` makes the types from it. A wrong event name or a wrong field is then a compiler error.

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

The server decides the rooms, from the signed-in user. A browser cannot ask for a room. Two rooms are sufficient for most applications: the user ID and the session ID.

For a project with ten members, send to ten user IDs. Do not make a room for the project, because its members change. A connection in two of the rooms gets the event one time. If there are no rooms, nobody gets it. `web.Everyone` is the room of all signed-in connections.

## Sign a connection in

`Connect` takes your user type. gusset finds the user with the same [sign-in function](sign-in.md) as for a route, so there is no second sign-in code. A browser sends its cookie. A mobile application sends the `Authorization` header. gusset ignores the `auth` option of the client.

If your web application is on a different origin, set [`WEB_ORIGINS`](web-application.md#use-a-different-origin). A page of an origin that is not in the list cannot connect.

If the server refuses or ends a connection, the client must sometimes [connect again itself](../reference/background-work.md#connection-errors-of-live-events).

### End a connection

`Disconnect` ends the connections of a room at once, in all processes. The example uses it for a [session that ended](sessions.md#end-a-session).

gusset also does the sign-in of each open connection again every 5 minutes, as OWASP recommends. This check finds an expired session and a removed user. It also replaces the rooms, so a user who is no longer an administrator leaves the room for administrators. If the check fails because the database is not available, the connection stays until the next check.

The check uses the session, so an open tab keeps the session active. A session can end in the same moment as a connect. The connection then lives until the next check, at most 5 minutes.

## Show progress

Progress is a normal event that you publish often, such as `ImportProgress{UserID: user, Percent: 50}`.

Publish it outside of `gusset.Tx`. In a transaction, it leaves only after the commit. Send it when the percentage changes, not for each block. With many processes, each call is one statement on Postgres.

## Change an event later

The browser sees the name of the Go type without its package, such as `NotificationCreated`. A mobile application can be older than the server. If you change the data, send a second version under a different name:

```go source="live_test.go"
l.Send(importReadyV2, web.LiveOptions{Name: "ImportReadyV2"})
```

## Send data to the server

Use a route. Live events go only from the server to the browser, and gusset ignores events from a client. A route has validation, an access rule and a response.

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

Postgres commits the rows and the message together, also when the process stops at that moment. Sticky sessions are not necessary, because there is only WebSocket. A process without a web server can also send live events.

If a process loses its connection to Postgres, it can miss messages. So it closes all its browser connections, and refuses new ones until the connection works again. Then the browsers connect and load their data.

## Next

- [Limits of live events](../reference/background-work.md#limits-of-live-events): size, number and times.
- [Test live events](testing-background-work.md#check-the-screen-of-a-user): open a connection in a test.
