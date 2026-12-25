---
title: Events
description: Tell other services that something happened, without a connection between the services.
---

# Events

When Ann shares a project with Bob, Bob must get a notification. `ProjectService` shares the project, but it must not know who reacts to this. So it publishes an **event**:

```go title="services/project.go"
return s.events.Publish(ctx, events.ProjectShared{ProjectID: project.ID, UserID: in.UserID, SharedBy: in.User.Name})
```

`NotificationService` has a **handler** for this event, which is a method that gusset calls:

```go title="services/notification.go"
func (s *NotificationService) RegisterHandlers(h *gusset.Handlers) { h.Event(s.projectShared) }

func (s *NotificationService) projectShared(ctx context.Context, e events.ProjectShared) error {
	project, err := s.projects.Get(ctx, e.ProjectID)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("%s shared the project %q with you", e.SharedBy, project.Name)
	if err := s.notifications.Create(ctx, &schema.Notification{UserID: e.UserID, Text: text}); err != nil {
		return err
	}
	return s.events.Publish(ctx, events.NotificationCreated{UserID: e.UserID, Text: text})
}
```

gusset finds the event from the type of the parameter. An event can have zero, one or many handlers. A handler can also publish an event, as this one does.

## Define an event

An event is a normal struct. The publisher asks for `*gusset.Events` in its constructor. Put the struct in the package `events`. This package is below the services, because both sides need it:

```go title="events/events.go"
type ProjectShared struct {
	ProjectID schema.ProjectID `json:"projectId"`
	UserID    schema.UserID    `json:"userId"`
	SharedBy  string           `json:"sharedBy"`
}
```

## Handle an error

`Publish` works like a call of each handler. The handlers run one after the other, in the same process, and `Publish` returns after the last one. The first error stops the other handlers, and `Publish` returns this error without a change. An [`apperr` error](errors.md) thus reaches the user with its status.

If two steps have an order, put them in one handler. The `Event` handlers of one event have no fixed order. If one of them publishes a second event, a different handler can get the second event before the first one. For a history, use [`AnyEvent`](#record-each-event).

gusset never stores an event, and a handler has no second attempt.

## Write in one transaction

If the publisher uses [`gusset.Tx`](database.md#use-a-transaction), the handlers are in the same transaction:

```go title="services/project.go"
return gusset.None{}, gusset.Tx(ctx, s.db, func(ctx context.Context) error {
	// ...
	if err := s.members.Create(ctx, &schema.ProjectMember{ProjectID: project.ID, UserID: in.UserID}); err != nil {
		return err
	}
	return s.events.Publish(ctx, events.ProjectShared{ProjectID: project.ID, UserID: in.UserID, SharedBy: in.User.Name})
})
```

The database saves the member and the notification together, or neither of them. An error of `Publish` rolls back everything, also when the publisher ignores it. Without `gusset.Tx`, the writes before an error stay.

A handler can thus also refuse a change. This one refuses to delete a user who still owns a shared project:

```go source="events_test.go"
func (s *ProjectService) userDeleted(_ context.Context, e UserDeleted) error {
	if e.UserID == 1 && len(s.shared) > 0 {
		return apperr.Conflict("give %q to a different member first", s.shared[0])
	}
	return nil
}
```

## Record each event

A history or an audit log needs all events, in their order. `AnyEvent` is the one handler for all types:

```go source="events_test.go"
func (s *HistoryService) RegisterHandlers(h *gusset.Handlers) { h.AnyEvent(s.record) }

func (s *HistoryService) record(ctx context.Context, event any) error {
	var text string
	switch e := event.(type) {
	case ProjectShared:
		text = fmt.Sprintf("project %d is shared with user %d", e.ProjectID, e.UserID)
	// ...
	default:
		return nil // also for HistoryAdded, which this method publishes
	}
	if err := s.log.Record(text); err != nil {
		return err
	}
	return s.events.Publish(ctx, HistoryAdded{text})
}
```

- It runs inside `Publish`, before the `Event` handlers of the event. An error stops the publisher, as for `Event`.
- It gets the events in the order of the `Publish` calls, also when a handler publishes a second event. An application can have only one `AnyEvent` handler, because a second one breaks this order.
- It also gets the events that gusset publishes: `gusset.GaveUp` and `session.Ended`.
- It can publish an event, and then gets this event too. So save your row first, and return `nil` for your own event, or `Publish` returns the error of a [circle](#prevent-a-circle).

## Do slow work later

The user waits for the handlers. So do not call an outside system in a handler, such as a mail server. Add a [job](background-work.md). It starts after the commit, and runs again after a failure:

```go source="events_test.go"
func (s *ProjectService) projectShared(ctx context.Context, e ProjectShared) error {
	return s.jobs.Enqueue(ctx, MailShare{ProjectID: e.ProjectID, UserID: e.UserID})
}
```

## Clear a cache in each process

With [many processes](processes.md), an `Event` or `AnyEvent` handler runs only in the process that publishes. But each process has its own cache in memory. For this case, use `EventEverywhere`:

```go source="events_test.go"
h.EventEverywhere(s.settingsChanged) // clears the cache of this process
```

|            | `Event`                           | `EventEverywhere`                               |
| ---------- | --------------------------------- | ----------------------------------------------- |
| Where      | In the process that publishes     | In each process, also in the one that publishes |
| When       | At once, before `Publish` returns | After the commit                                |
| Error      | Goes to the publisher             | Writes a log line                               |
| Time limit | The one of the publisher          | 10 s                                            |

Many processes need the module [`broadcast.Postgres()`](processes.md#send-messages-between-processes). Without it, the handler runs only in the process that publishes. A process that has no connection at that moment misses the event, so a cache must also have a time limit.

:::warning
Do not write to the database or send a mail in this handler. With three processes, it occurs three times.
:::

## Prevent a circle

A handler can publish an event that leads back to an event that is not finished. `Publish` then returns an error with the path:

```
circle of events: events.UserDeleted -> events.ProjectDeleted -> events.UserDeleted. Use a job for one of them
```

gusset cannot find this at startup, because it does not know what a method publishes.

## Next

- [Jobs](background-work.md): work that can fail, or that takes time.
- [Live events](live-events.md): show an event in the browser.
