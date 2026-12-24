# gusset

A Go application framework. An application declares features, and gusset supplies everything that connects and runs them.

## Structure

**Module**:
A named list of components. An application has one or more, and gusset supplies others, such as the web server.
_Avoid_: package (that is the Go unit), plugin

**Feature**:
A capability of an application, such as albums. gusset does not know features. An application can use one module for each feature.
_Avoid_: context

**Layer**:
A group of components with a name that the application chooses, such as service.
_Avoid_: role, type

**Rule**:
What the components of one layer can use. The application sets it, and gusset checks it at startup.

**Component**:
One value that gusset builds at startup, such as a service.
_Avoid_: bean, dependency

**Controller**:
In the example application, the layer for transport logic: routes, live events and sockets.

**Middleware**:
In the example application, the layer for code that runs around each route, such as the check of the signed-in user.
_Avoid_: guard, interceptor

**Service**:
In the example application, the layer for business logic. It never uses a different service.

**Repository**:
In the example application, the layer for data access and outside systems.

**Provider**:
In the example application, the layer for logic that several services share. It never uses a service.
_Avoid_: helper, core

**Port**:
An interface that a component needs and that exactly one other component implements. Its usual purpose is a fake for an outside system.
_Avoid_: adapter (that is the implementation)

## Background work

**Handler**:
A method that gusset calls for an event, a job or a schedule.
_Avoid_: listener, worker, consumer

**Job**:
A request to do one piece of work later. Exactly one handler does it.
_Avoid_: task, queue

**Event**:
Something that happened. Zero or more handlers react to it at once, in the process that publishes it.
_Avoid_: message, notification

**Order key**:
The value, such as an entity ID, that keeps the jobs about one thing in the order of the commits.
_Avoid_: aggregate ID, partition

**Schedule**:
A rule that starts a handler at set times.
_Avoid_: cron job, periodic, ticker

**Long task**:
A method that runs while the application runs, such as a connection to an inbox.
_Avoid_: daemon, worker

**Give up**:
What happens when a handler used all its attempts. The work stays stored and does not run again by itself.
_Avoid_: dead letter, parked, discarded

**Live event**:
An event that also goes to connected browsers. A browser that is not connected does not get it later.
_Avoid_: push, notification

**Room**:
A group of live connections, such as all devices of one user.
_Avoid_: channel, topic

## Tests

**Medium test**:
A test of the real application with a real database, where only ports have a fake.
_Avoid_: integration test

**Fake**:
A test implementation of a port.
_Avoid_: mock, stub

**Clock**:
The source of the current time for an application. A test can move it.

**Settle**:
To wait in a test until all background work that is due is done.
