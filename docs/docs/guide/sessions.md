---
title: Sessions
description: Keep a user signed in with a token, two time limits and a table of your own.
---

# Sessions

A **session** is one device that is signed in. The device has a random token, and your database has the hash of the token. The table, its extra columns and the user belong to your application. The package `gusset/session` has the rules.

## Add the table and the module

Embed `session.Fields` in the struct of your table:

```go title="schema/schema.go"
type Session struct {
	Model[Session]
	UserID UserID
	User   *User
	session.Fields
}
```

gusset fills these three fields:

| Field                 | Meaning                                                                   |
| --------------------- | ------------------------------------------------------------------------- |
| `TokenHash string`    | The hash of the token. A backup of the database thus has no usable token. |
| `StartedAt time.Time` | The time of the sign-in                                                   |
| `UsedAt time.Time`    | The time of the last request, with a precision of 1 hour                  |

Each request looks for `TokenHash`, so make a unique index for it. `session.Fields` has no tags for an ORM. If your ORM makes the tables from your structs, run this statement after it:

```sql
CREATE UNIQUE INDEX IF NOT EXISTS sessions_token_hash ON sessions (token_hash);
```

Then add the module with this struct, and `session.Config` to your configuration:

```go title="app/app.go"
Modules: []gusset.Module{todo, web.Module(c.Web), river.Module(river.SQLite), session.Module[schema.Session](c.Session)},
```

```go title="config/config.go"
Session session.Config `envPrefix:"SESSION_"`
```

## Write the queries

One repository has the five methods of `session.Store`. gusset finds it itself:

```go title="repositories/session.go"
func (r *SessionRepository) Create(ctx context.Context, session *schema.Session) error {
	return database.Problem(r.db.Tables(ctx).Sessions.InsertOnly(ctx, session))
}

// ByTokenHash returns the session with its user.
func (r *SessionRepository) ByTokenHash(ctx context.Context, hash string) (*schema.Session, error) {
	session, err := r.db.Tables(ctx).Sessions.
		Where(ant.Eq(&schema.Sessions.TokenHash, hash)).
		IncludeOne(&schema.Sessions.User).
		First(ctx)
	return session, database.Problem(err)
}
```

| Method                              | What it must do                                                                                          |
| ----------------------------------- | -------------------------------------------------------------------------------------------------------- |
| `Create(ctx, session)`              | Insert the row                                                                                           |
| `ByTokenHash(ctx, hash)`            | Return the row, or `apperr.NotFound`. Read the user in the same query, so that a request needs only one. |
| `Touch(ctx, hash, usedAt)`          | Change `UsedAt`. It must not insert a row that is not there.                                             |
| `Delete(ctx, sessions...)`          | Delete these rows                                                                                        |
| `DeleteOld(ctx, usedAt, startedAt)` | Delete each row with an older `UsedAt`, and each row with an older `StartedAt`                           |

## Start a session

A service or a controller asks for `*session.Sessions[schema.Session]` in its constructor. Each way to sign in ends with `Start`: a password, a passkey, OAuth or a link in a mail:

```go title="services/auth.go"
return s.sessions.Start(ctx, &schema.Session{UserID: user.ID})
```

Fill your own columns before, such as the user or the name of the device. `Start` returns the token as a `gusset.Secret`. The controller puts it into a [cookie](output.md#set-a-cookie-or-a-header) for a browser, and into the body for other clients.

## Find the session of a request

The [hook for the sign-in](sign-in.md) gives the token to `Find`:

```go title="middleware/sign_in.go"
session, err := m.sessions.Find(ctx, web.Token(r, SessionCookie))
if err != nil {
	return services.CurrentUser{}, err
}
```

`web.Token` returns the value of the cookie. Without the cookie, it returns the text after `Authorization: Bearer`. So the cookie also works behind a proxy that adds a token of its own to each request.

Without a token, or with one that is unknown or too old, `Find` returns a 401. An error of the database is a 500, so a client does not sign the user out because of it.

## Know the time limits

| Rule                                                 | Default                                                | Variable          |
| ---------------------------------------------------- | ------------------------------------------------------ | ----------------- |
| A session ends if nobody uses it for this time       | 90 days                                                | `SESSION_IDLE`    |
| A session ends after this time, also if it is in use | 400 days. A browser keeps no cookie for a longer time. | `SESSION_LONGEST` |

The value is a duration in hours, such as `720h` for 30 days.

- gusset writes `UsedAt` at most one time each hour. If this write fails, the request continues, and the log has a `warn` line.
- Old rows go away at the start of the application, and then each day.

## End a session

`End` deletes the sessions, and publishes the event `session.Ended` for each one:

```go title="services/auth.go"
func (s *AuthService) Logout(ctx context.Context, user CurrentUser) error {
	return s.sessions.End(ctx, user.Session)
}
```

After a new password, end all sessions of the user. Read them with a query of your own, and call `End` in the transaction that changes the password. Then both occur, or none:

```go title="services/auth.go"
return gusset.Tx(ctx, s.db, func(ctx context.Context) error {
	if err := s.users.SetPassword(ctx, user, hash); err != nil || keep {
		return err
	}
	devices, err := s.devices.OfUser(ctx, user)
	if err != nil {
		return err
	}
	return s.sessions.End(ctx, devices...)
})
```

A [live connection](live-events.md) can be open for days. This line closes the connections of a session that ended:

```go title="controllers/live.go"
l.Disconnect(func(e session.Ended[schema.Session]) []web.Room { return []web.Room{web.Room(e.Session.ID.String())} })
```

A session that reaches a time limit has no event. Its live connections close at the next [check of the sign-in](live-events.md#end-a-connection), after at most 5 minutes.

## Use an existing table

You can keep the table of an older application. Rename the column with the hash, or map it in your ORM. The hash must be SHA-256 in small hexadecimal letters, as `secret.HashToken` makes it.

Add the two columns with a value for each existing row, so that the users stay signed in:

```sql
UPDATE sessions SET started_at = created_at, used_at = created_at;
```

If the old sessions live longer than `SESSION_IDLE` without use, set `used_at` to the time of the migration.

## Next

- [Example: passwords and sessions](passwords-and-sessions.md): see the complete sign-in.
- [Test the sign-in](testing.md#test-the-sign-in): `a.Advance(90 * 24 * time.Hour)` ends a session.
- [Test one service alone](testing.md#test-one-service-alone): a service with `*session.Sessions`, and no database.
