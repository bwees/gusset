---
title: Schedules and long tasks
description: Do work at set times, or run a loop as long as the application runs.
---

# Schedules and long tasks

A **schedule** starts a method at set times:

```go title="services/task.go"
h.Schedule("0 7 * * *", s.mailTasksOfToday)
h.Schedule("0 3 * * *", s.clean)
```

```go title="services/task.go"
func (s *TaskService) clean(ctx context.Context) error {
	return s.tasks.DeleteDoneBefore(ctx, s.clock.Now().AddDate(0, 0, -s.config.KeepDays))
}
```

The todo application sends its mails each day at 07:00, and removes old tasks at 03:00. Both lines are in the method [`RegisterHandlers`](background-work.md) of the service.

## Repeat after an interval

`Every` runs a method at the start of the application, and then after each interval:

```go source="jobs_test.go"
h.Every(10*time.Minute, s.refresh)
```

- The interval must have whole seconds. The shortest one is 1 second.
- Each process makes one run at its start. If a run waits or works at that moment, the process adds none.
- With `river.Module`, the start also moves the time of the next run. A restart at 10:59 thus does not cause a run at 10:59 and one more at 11:00.

## Write the time

The text of `Schedule` has the five fields of cron: minute, hour, day of the month, month, and day of the week.

For an interval without a run at the start, write `@every 10m`. gusset ignores parts of a second there.

The time zone is the one of the process, from the variable `TZ`. For a different one, write it before the fields: `CRON_TZ=Europe/Berlin 0 7 * * *`.

:::warning
When clocks change, a time between 02:00 and 03:00 is skipped on one day, and occurs two times on another day. Select a different time for daily work.
:::

## Let a person change the time

If an administrator can change the time, use a function that returns the text:

```go source="jobs_test.go"
h.ScheduleFunc(s.summaryTimes, s.mailSummaries)
```

```go source="jobs_test.go"
// summaryTimes is Monday at 13:00. An administrator can change it.
func (s *ReportService) summaryTimes(context.Context) (string, error) { return "0 13 * * 1", nil }
```

gusset calls this function each second in each process, so it must be fast. Keep the value in memory. An empty text pauses the schedule.

To start a run now, for example for a button, use the name of the method: `jobs.RunSchedule(ctx, "services.TaskService.clean")`.

## Know what occurs after a failure

A schedule has 3 attempts, because the next run comes anyway. The other [options of a job](background-work.md#control-the-attempts) also work here. gusset keeps only the last run that gave up.

If the previous run is not finished, or waits for its next attempt, gusset skips the new run.

With `river.Module`, the time of the next run is in the database. This has these effects:

- **The application was down:** one run starts immediately, also when it missed ten. A daily backup thus occurs on a computer that is off each night. With jobs in memory, the schedule waits for the next time.
- **Many processes:** exactly one process starts each run.
- **You change the time:** gusset no longer uses the old one.
- **You add a schedule:** the first run is at its next time, not at startup. Only [`Every`](#repeat-after-an-interval) runs at startup.

## Run a loop

Some work never ends, such as a connection to an inbox. This is a **long task**:

```go source="jobs_test.go"
h.Run(s.readInbox)
```

The method runs until its `ctx` ends, and must then return. If it returns an error or panics, gusset starts it again after 1 second, then 2 seconds, and at most 1 minute. If it returns `nil`, it does not start again.

With many processes, one process runs the task. If that process stops, a different one continues in some seconds. For a short time, two processes can run it. To run it in all processes, set `EachProcess`:

```go source="jobs_test.go"
h.Run(s.readSensors, gusset.RunOptions{EachProcess: true})
```

## Next

- [Move the time in a test](testing-background-work.md#move-the-time): test a schedule without a wait.
- [Processes](processes.md): what runs where.
