---
title: Errors
description: Return an error that the client can understand, and hide all others.
---

# Errors

`apperr` is the package for application errors. Return one of its errors, and the client gets the correct status and a clear message:

```go title="providers/project_access.go"
if err == nil && !member {
	err = apperr.NotFound("project %q not found", project)
}
```

```json
{
  "status": 404,
  "title": "Not Found",
  "code": "not_found",
  "detail": "project \"0197a3b0-6f1e-7c55-a3c1-0242ac120002\" not found",
  "requestId": "0197a3b0-6f1e-7c55-a3c1-0242ac120003"
}
```

This format is problem JSON, from [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457). A program compares the `code`, which never changes. A person reads the `detail`, which can change.

A service and a repository can both return such an error. The package `apperr` is separate from `web`, so a service never imports `web`.

## Select a function

| Function                  | Status | Use it when                                                    |
| ------------------------- | ------ | -------------------------------------------------------------- |
| `Invalid`, `InvalidField` | 422    | The input is wrong, and only the service can know it           |
| `Unauthorized`            | 401    | Nobody is signed in                                            |
| `Forbidden`               | 403    | The user can see the thing, but must not do this               |
| `NotFound`                | 404    | It does not exist, or the user must not know that it exists    |
| `Conflict`                | 409    | The current state does not permit it                           |
| `Gone`                    | 410    | It existed, and nobody can use it now, such as an expired link |
| `TooLarge`                | 413    | A quota or a size of your application does not permit it       |
| `Unavailable`             | 503    | An outside system does not answer                              |

gusset itself also returns such errors, for example `invalid` when a check of the [input](input.md) fails. [Error codes](../reference/errors.md) has the complete list.

## All other errors

An error that is not from `apperr` becomes a 500 with the code `internal`. The client does not see its text. The text goes to the log with the request ID, so that you can find it from the `requestId` of the client. A panic is also a 500, and the log has the stack.

You can thus return an error of the database without a change. Change it only if the client can do something, for example `NotFound` for a missing row. See [Database](database.md#return-an-error-that-the-client-understands).

:::warning
The client sees the text of an `apperr` error. Do not put internal text in it.
:::

If you wrap it with `fmt.Errorf`, the client sees only the `apperr` error. The complete text goes to the log, as a line with the level `info`. An error without more text gets no line.

A message about a wrong input never contains the value, because the value can be a password.

## Add your own code

If the client must react to one special error, give this error its own code:

```go title="services/project.go"
var ErrProjectFull = apperr.New(apperr.KindConflict, "project_full", "the project has the largest number of members")
```

Return the variable, or use `With` for a different message:

```go title="services/project.go"
return ErrProjectFull.With("the project already has %d members", n)
```

Keep the variable beside the service that returns it. Write the code in small letters with underscores.

`errors.Is(err, ErrProjectFull)` finds this error. `errors.Is(err, apperr.ErrConflict)` finds each conflict.

## Next

- [Error codes](../reference/errors.md): each code, and what a client can do.
- [Logs](observability.md#write-a-log-line): find the reason of an error 500.
