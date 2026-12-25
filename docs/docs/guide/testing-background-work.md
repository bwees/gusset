---
title: Time, jobs and live events in tests
description: Wait for background work, test a failure, move the clock, and look at the screen of a user.
---

# Time, jobs and live events in tests

Background work runs after the request, so a test must wait for it. Call `a.Settle()`. It returns when all work that is due is done:

```go title="services/task_test.go"
func TestTheAssigneeGetsAMailAfterTwoFailures(t *testing.T) {
	a := todotest.New(t)
	a.Mailer.FailNext(2, errors.New("the mail server does not answer"))
	ann := assign(a)
	a.Settle()

	want := []todotest.Mail{{To: ann.Email, Subject: "New task", Text: "You have a new task: Water the roses"}}
	if got := a.Mailer.All(); !slices.Equal(got, want) {
		t.Errorf("mails: %v, want %v", got, want)
	}
}
```

`assign` is a function of this test file that gives a task to a user. The mail server fails two times, and the handler runs three times. The test does not wait between the attempts, but each attempt has its real number.

Never call `time.Sleep`. `Settle` waits for jobs, `EventEverywhere` handlers and live events. The `Event` handlers need no wait, because they run inside `Publish`.

The first `Settle` also waits for the run that [`Every`](schedules.md#repeat-after-an-interval) makes at the start. `Settle` does not wait for a [long task](schedules.md#run-a-loop). Put the work for one message in its own method, and test that method.

## Send a job or an event directly

`a.Enqueue(job)` and `a.Publish(event)` send it as a service does, and then settle:

```go title="services/task_test.go"
a.Enqueue(events.MailAssignee{TaskID: task.ID})
```

To look at what a service sent, use `a.Jobs[events.MailAssignee]()` or `a.Events[events.ProjectShared]()`. An event or a job is in the list only after the commit.

## Expect a failure

Work that gave up fails the test at the next `Settle`. gusset also settles at the end of each test, so a test cannot hide a broken handler. If your test expects the failure, call `GaveUp`:

```go title="services/task_test.go"
a.Mailer.FailNext(5, errors.New("the mail server does not answer"))
assign(a)

got := a.GaveUp()
if len(got) != 1 || got[0].Handler != "events.MailAssignee" || got[0].Attempts != 5 {
	t.Errorf("gave up: %v", got)
}
```

## Move the time

The clock of a test starts on Monday, 1 January 2035, at 12:00 UTC. It stands still until the test calls `a.Advance`. A result thus never depends on the day, the machine or its time zone.

This test proves that the mail for today's tasks leaves at 07:00:

```go title="services/task_test.go"
task("tomorrow", a.Now().Add(24*time.Hour))
task("next week", a.Now().AddDate(0, 0, 7))

a.Advance(18 * time.Hour) // from Monday 12:00 to Tuesday 06:00
if got := a.Mailer.All(); len(got) != 0 {
	t.Fatalf("mails before 07:00: %v", got)
}
a.Advance(time.Hour)
if got := a.Mailer.All(); len(got) != 1 || got[0].Text != "tomorrow" {
	t.Errorf("mails: %v", got)
}
```

`Advance` waits for all work and moves the clock. Then it starts each schedule and each delayed job that is due, and waits for them. A schedule runs at most one time in each `Advance`, as after a computer was off. For three daily runs, call `a.Advance(24 * time.Hour)` three times.

### Use the clock of gusset

This works only if your code asks gusset for the time. Ask for `*gusset.Clock` in the constructor:

```go title="services/task.go"
now := s.clock.Now()
```

:::warning
Do not call `time.Now()` in your application. In a test, it returns a year before 2035, so the result is wrong.
:::

gusset uses the clock for schedules and delays. Give it also to the code that sets `created_at`. Two rows can have an equal `created_at`. If their order is important, call `a.Advance(time.Second)` between them.

The time limits of requests and handlers use real time, and so do the checks of live connections. `testing/synctest` does not work here, because its time does not move while a server listens on the network.

## Check the screen of a user

`Live` opens a real Socket.IO connection with the session of the client:

```go title="services/project_test.go"
screen := a.As(bob).Live("/live")
// ...
a.Settle()
// ...
got := screen.Events[events.NotificationCreated]("NotificationCreated")
```

`Events` returns all events with this name that the client received. Call `a.Settle()` first. Then an empty list means that the client gets no event. A name that the application never sends fails the test, so a new name of an event cannot hide.

`Closed` says if the server ended the connection, for example after a new password:

```go title="services/auth_test.go"
if !screen.Closed() {
	t.Error("the live connection is still open")
}
```

`Emit` sends an event to a function of [`On`](live-events.md#receive-events-from-the-client) and returns its result. `Fails` expects an error, as for a route:

```go source="live_test.go"
ann.Emit[gusset.None]("openProject", OpenProject{ProjectID: "7"})
bob.Fails("not_found", "openProject", OpenProject{ProjectID: "7"})
```

`Close` loses the connection. After it, and after `Closed`, the hooks `OnLeaveRoom` are done. The test kit uses only WebSocket.

## Next

- [Test kit](../reference/test-kit.md): all methods, and the messages of a failed test.
- [Jobs](background-work.md): attempts and failures.
