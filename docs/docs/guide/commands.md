---
title: Commands
description: Use the commands of the application binary, and add your own.
---

# Commands

The binary of an application can do more than run the server. This command sets a new password for a user who cannot sign in:

```
$ todo reset-password -keep-sessions ann@example.com
The new password is 4xk2m7qzr5t3hwjnv6pbyc2daf
```

gusset gives each binary some commands, such as `todo migrate` and `todo health`. The reference has [the list](../reference/variables-and-commands.md#commands). `todo help` shows all commands. Without a command, the binary runs the server.

## Add a command

A command is for the person who operates the application. In the todo application, a controller adds it:

```go title="controllers/admin.go"
func (c *AdminController) RegisterCommands(cmd *gusset.Commands) {
	cmd.Add("reset-password", "Set a new password for a user", c.auth.ResetPassword)
}
```

The handler is a service method with an input struct, as for a route. `arg` is a value by its position, and is required. `flag` has a name and is optional:

```go title="services/auth.go"
type ResetPassword struct {
	Email string `arg:"email"`
	Keep  bool   `flag:"keep-sessions" help:"Do not sign out the other devices"`
}

// ResetPassword is a command for a user who cannot sign in.
func (s *AuthService) ResetPassword(ctx context.Context, in ResetPassword) (string, error) {
	user, err := s.users.ByEmail(ctx, in.Email)
	// ...
	return "The new password is " + password, s.setPassword(ctx, user.ID, password, in.Keep)
}
```

gusset writes a `string` result as text, and each other result as JSON. An error goes to the error output, and the exit code is 1.

## Run a command next to the server

A command is a process of its own. It calls all constructors and `Register...` methods, but it does not call `Migrate` or `OnStart`, takes no lock, and runs no background work. So you can use it while the server runs.

It can read and write the database. If the server writes at that moment on SQLite, the command waits. With `busy_timeout(5000)` in the [settings of the database](database.md#select-a-driver), it waits for at most 5 seconds.

A command can also send [jobs](background-work.md) if the application has `river.Module`. The server does the work in less than 100 ms. With jobs in memory, `Enqueue` returns an error in a command, because the server is a different process.

The handlers of an [event](events.md) run in the command itself. With [`broadcast.Postgres()`](processes.md#send-messages-between-processes), live events and `EventEverywhere` events of a command also reach the servers. On SQLite, they do not. For this, send a job that publishes the event.

## Next

- [Test a command](testing.md#test-a-command).
- [Deploy](../operate/deploy.md): use `todo health` and `todo migrate`.
