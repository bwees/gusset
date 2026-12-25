---
title: Jobs
description: Do one piece of work after the request, with new attempts after a failure.
---

# Jobs

A user gets a new task, and must get a mail about it. The mail server can be slow or not available, and the user who clicks must not wait for it. A **job** is one piece of work that runs later, in the background:

```go title="services/task.go"
return s.jobs.Enqueue(ctx, events.MailAssignee{TaskID: task.ID})
```

One method handles this job. gusset finds it from the type of the parameter:

```go title="services/task.go"
func (s *TaskService) RegisterHandlers(h *gusset.Handlers) {
	h.Job(s.mailAssignee, gusset.HandlerOptions{Attempts: 5})
	// ...
}
// ...
func (s *TaskService) mailAssignee(ctx context.Context, job events.MailAssignee) error {
	task, err := s.tasks.Get(ctx, job.TaskID)
	if err != nil {
		return err
	}
	// ...
	return s.mailer.Send(ctx, user.Email, "New task", fmt.Sprintf("You have a new task: %s", task.Title))
}
```

If the method returns an error, gusset waits and calls it again. Each type of job has exactly one handler, in the same or in a different service. `Enqueue` returns an error if no handler exists.

A job is for work. To tell other services that something happened, use an [event](events.md). For work at set times, use a [schedule](schedules.md).

## Define and send a job

A job is a normal struct in the package `events`. This package is below the services, because the sender and the handler need it:

```go title="events/events.go"
// MailAssignee is a job: tell a user about a new task.
type MailAssignee struct {
	TaskID schema.TaskID `json:"taskId"`
}
```

Send it in the same transaction as your own writes. The service asks for `*gusset.Jobs` in its constructor:

```go title="services/task.go"
return gusset.None{}, gusset.Tx(ctx, s.db, func(ctx context.Context) error {
	if err := s.tasks.Assign(ctx, task.ID, in.AssigneeID); err != nil {
		return err
	}
	return s.jobs.Enqueue(ctx, events.MailAssignee{TaskID: task.ID})
})
```

The database saves the change and the job together, or neither of them. The job starts after the commit.

:::warning
Without [`gusset.Tx`](database.md#use-a-transaction), the two writes are separate. If the process stops between them, the user has the task, but the mail never leaves.
:::

`EnqueueAll` sends a list of jobs of one type with one statement. You cannot cancel a job. The handler reads the current state, and returns `nil` when there is nothing to do.

## Keep jobs after a restart

By default, jobs are in memory. A stop of the process loses the jobs that wait, and the log says which ones. After a crash, there is no such line. Add one module to keep them in your database:

```go title="app/app.go"
Modules: []gusset.Module{todo, web.Module(c.Web), river.Module(river.SQLite), session.Module[schema.Session](c.Session)},
```

Your code stays the same. Use memory for work that you can lose, or that the next run repeats, such as a cleanup. Use the module for work that must occur, such as a mail.

The module uses the library [River](https://riverqueue.com), and the `*sql.DB` that your [constructor](database.md) returns. It adds its own tables. `river.SQLite` needs one process, and `river.Postgres` permits [many](processes.md). The reference [compares the three ways](../reference/background-work.md#where-jobs-are-stored).

## Permit a second run

gusset stores a job first, and deletes it after its handler is done. If the process stops between these two steps, the handler runs again. So **each handler can run two times**, and must permit this:

| The handler                         | What to do                                                                                                   |
| ----------------------------------- | ------------------------------------------------------------------------------------------------------------ |
| Sets a value, such as `done = true` | Nothing. The second run writes the same value.                                                               |
| Only writes to the database         | Use [`WritesOnce`](#write-to-the-database-exactly-one-time)                                                  |
| Calls an outside system one time    | Send an ID with the call, so that the system finds the repetition. If it cannot, a person can get two mails. |
| Calls an outside system many times  | Use one job for each call                                                                                    |

### Use one job for each call

A handler that sends ten mails and fails at the seventh sends the first six again. So this handler sends no mail. It adds one job for each mail:

```go title="services/task.go"
func (s *TaskService) mailTasksOfToday(ctx context.Context) error {
	now := s.clock.Now()
	due, err := s.tasks.DueBetween(ctx, now, now.Add(24*time.Hour))
	if err != nil {
		return err
	}
	jobs := make([]events.MailDueTask, len(due))
	for i, task := range due {
		jobs[i] = events.MailDueTask{TaskID: task.ID}
	}
	return s.jobs.EnqueueAll(ctx, jobs)
}
```

Use the same way for a call in a request, such as a message to a chat server. Save the data and add a job in one `gusset.Tx`. The user does not wait, and gusset tries again.

### Write to the database exactly one time

If a handler only writes to the database, gusset can run it in the transaction that also finishes the job:

```go source="jobs_test.go"
h.Job(s.closeProject, gusset.HandlerOptions{WritesOnce: true})
```

The handler can start again after a failure, but the writes of the failed attempt do not stay. Thus its writes, and the events and jobs that it sends, occur exactly one time.

Such a handler must not wait for a network. The transaction stays open during that time, and on SQLite no other write can occur. The option needs `river.Module`.

## Control the attempts

An error, a panic or the end of the time limit is a failed attempt. By default, a handler has 10 attempts in about 4 hours, and 1 minute for each. The wait after each attempt becomes longer. Change this with [`gusset.HandlerOptions`](../reference/background-work.md#handler-options), as `Attempts: 5` above.

There is no handler without a time limit. For long work, set a long one, such as `Timeout: 2 * time.Hour`. At the end of the time, `ctx` ends. Go cannot stop a function from outside, so give `ctx` to each call. A handler that ignores `ctx` keeps its worker.

All handlers of a process share 10 workers. Ten slow jobs thus stop all other handlers. Give a slow handler its own `Workers`.

### Give up

A handler **gives up** after its last attempt. If a new attempt cannot help, give up at once:

```go source="jobs_test.go"
return gusset.GiveUp(fmt.Errorf("the project %d has no change", job.ProjectID))
```

gusset writes the error to the log, and publishes the [event](events.md) `gusset.GaveUp` in the process where the job ran. A service can handle it as each other event:

```go source="jobs_test.go"
h.Event(s.handlerGaveUp)
// ...
func (s *ReportService) handlerGaveUp(_ context.Context, e gusset.GaveUp) error {
	return s.log.Record(e.Handler + " gave up: " + e.Error)
}
```

If this handler adds a job, and this job also gives up, there is a new `gusset.GaveUp`. Check `e.Handler` to prevent a circle. If the process stops at that moment, the event is lost, but the job stays in the list.

With `river.Module`, the work stays in the database until somebody starts or deletes it. In memory, gusset keeps the newest 1,000 until the process stops. A person can start the work again in River UI, or your code can do it:

```go
list, err := s.jobs.GaveUp(ctx)      // at most 1,000, the newest first
err = s.jobs.Retry(ctx, list[0].ID)  // runs again, with all its attempts
err = s.jobs.Forget(ctx, list[1].ID) // deletes it
```

gusset deletes a job that is done after 24 hours.

## Delay a job, or send it one time

A user who changes ten tasks in five minutes must get one summary, not ten:

```go source="jobs_test.go"
return s.jobs.Enqueue(ctx, MailSummary{UserID: user}, gusset.EnqueueOptions{Delay: 5 * time.Minute, Unique: true})
```

`Delay` starts the job later. `Unique` permits at most one equal job that waits. "Equal" means the same type and the same values.

While an equal job waits, gusset drops the new one. This includes a wait for the delay or for the next attempt. While an equal job runs, the new one waits for its end and then runs. This is important, because the job that runs perhaps already read the old data. So put only IDs in a unique job, and read the data in the handler.

A delayed job can start some seconds late after a process was killed.

## Keep jobs in order

Jobs run at the same time, in any order. If the order is important, give the job an **order key**:

```go source="jobs_test.go"
// OrderKey keeps the changes of one project in the order of the commits.
func (j SendToCalendar) OrderKey() string { return fmt.Sprintf("project:%d", j.ProjectID) }
```

Jobs with an equal key run one after the other, also when they have different types. Jobs with different keys do not wait for each other.

If a job fails, the later jobs of this key wait until it is done or gave up. They use no attempts and no processor time. After it gave up, the next job starts in about 1 second. If you retry a job that gave up, it runs after the job of that key that runs now. It does not go back to its old place.

An order key has a price, because its jobs do not run in parallel. One key has about 20 jobs each second on SQLite and 400 on Postgres (measured on one VM). On Postgres, two senders of one key wait for each other until the first one commits. So keep a transaction short. If two transactions use two keys in the opposite order, Postgres stops one of them with an error. A job with an order key cannot be `Unique`.

## Change a job later

With `river.Module`, the database has the name of each handler and the JSON of each job. The new version of your application must be able to read the work of the old one.

- **Rename a type or a method:** set `Name` in `gusset.HandlerOptions` to the old name. If you do not, the old work waits without a limit. gusset writes a warning with the name at startup. The name of a job is its type, such as `events.MailAssignee`. The name of a schedule is its method, such as `services.TaskService.clean`.
- **Add a field:** old work has the zero value in it.
- **Remove a field:** gusset ignores it in old work.
- **Rename a field, or change its type:** use a new type, and keep the old handler until its work is done.

During a deployment, two versions can run at the same time. A process gets only the work of handlers that it knows.

## Next

- [Schedules and long tasks](schedules.md): start work without a request.
- [Test background work](testing-background-work.md): wait for a job, and test its failure.
- [Options, limits and startup errors](../reference/background-work.md) of background work.
