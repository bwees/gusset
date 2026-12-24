---
title: "Example: passwords and sessions"
description: The complete sign-in of the todo application, with passwords, sessions and a command to reset a password.
---

# Example: passwords and sessions

gusset has only a [hook for the sign-in](sign-in.md). The rest is your code. The todo application has a complete sign-in in about 350 lines, and the template has the same code. It follows the rules of [OWASP](https://cheatsheetseries.owasp.org/). Copy it, and change what is different in your application.

## Follow a sign-in

A user has a password hash and a role. A **session** is one device that is signed in:

```go title="schema/schema.go"
type User struct {
	Model[User]
	Name         string `json:"name"`
	Email        string `ant:"unique" json:"email"`
	PasswordHash string `json:"-"`
	Role         Role   `json:"role"`
}
// ...
type Session struct {
	Model[Session]
	UserID    UserID
	User      *User
	TokenHash string `ant:"unique"`
}
```

`Model` adds an ID and the times. `Login` finds the user by the e-mail address, and compares the password:

```go title="services/auth.go"
func (s *AuthService) Login(ctx context.Context, in Login) (gusset.Secret, error) {
	user, err := s.users.ByEmail(ctx, in.Email)
	if errors.Is(err, apperr.ErrNotFound) {
		user = &schema.User{PasswordHash: noUser} // an unknown account needs the same time as a wrong password
	} else if err != nil {
		return "", err
	}
	if match, err := argon2id.ComparePasswordAndHash(in.Password, user.PasswordHash); err != nil || !match {
		return "", errors.Join(err, ErrWrongCredentials)
	}
	return s.StartSession(ctx, user.ID)
}
```

`StartSession` makes a random token, stores its hash, and returns the token. The controller puts the token into a [cookie](output.md#set-a-cookie-or-a-header) for browsers, and into the body for other clients.

With each later request, the client sends the token. The hook gives it to `Current`, which finds the session and its user:

```go title="services/auth.go"
func (s *AuthService) Current(ctx context.Context, token string) (CurrentUser, error) {
	session, err := s.sessions.ByTokenHash(ctx, hashToken(token), s.clock.Now().Add(-SessionLifetime))
	if errors.Is(err, apperr.ErrNotFound) {
		err = apperr.Unauthorized("sign in first")
	}
	if err != nil {
		return CurrentUser{}, err
	}
	return CurrentUser{ID: session.UserID, Name: session.User.Name, Role: session.User.Role, SessionID: session.ID}, nil
}
```

## Find each part

`AuthService` in `services/auth.go` has all rules:

| Method | Input | Who calls it |
|---|---|---|
| `SignUpAdmin` | `Name`, `Email`, `Password` | The route `POST /auth/admin-sign-up`. It works only for the first user. |
| `Login` | `Email`, `Password` | The route `POST /auth/login`. It returns the token. |
| `ChangePassword` | `Current`, `New`, the user | The route `POST /auth/password` |
| `Logout` | The user | The route `POST /auth/logout` |
| `StartSession` | The ID of the user | Each way to sign in. It returns the token. |
| `Current` | The token | The hook, for each request |
| `ResetPassword` | `Email`, `Keep` | The [command](commands.md) `reset-password` |

The queries are in `repositories/`:

- `UserRepository` has `Get`, `ByEmail`, `Exists`, `Create` and `SetPassword`.
- `SessionRepository` has `Create`, `ByTokenHash`, `OfUser` and `Delete`.

`ByEmail` and `ByTokenHash` return `not_found` for a missing row. The hook is in `middleware/sign_in.go`. The routes and the cookie are in `controllers/auth.go`.

## Check your own sign-in

These points are easy to forget when you write your own:

- **Store only a hash of the token.** A backup then has no usable token. For a random token, SHA-256 is sufficient.
- **Hash passwords with Argon2id.** A hash needs about 20 ms and 20 MB. Limit how many run at the same time.
- **Check a password also for an unknown account.** The response then needs the same time, and an attacker cannot find accounts.
- **Limit wrong passwords.** The example limits each address with a [rate limit](routes.md#limit-the-requests). It has no limit for each account.
- **Protect the cookie.** It has `HttpOnly` and `SameSite=Lax`, and `Secure` on HTTPS. [`web.NewCookie`](output.md#set-a-cookie-or-a-header) does this.
- **End the sessions** of a user after a new password.

## End the live connections of a session

A [live connection](live-events.md) can be open for days. When a session ends, the service publishes `SessionEnded`. The controller for live events then closes the connections of this session:

```go title="controllers/live.go"
l.Disconnect(func(e events.SessionEnded) []web.Room { return []web.Room{web.Room(e.SessionID.String())} })
```

The command `reset-password` ends sessions too. On SQLite, it cannot reach the server. The connections then close at the next [check of the sign-in](live-events.md#end-a-connection), after at most 5 minutes.

## Add a different way to sign in

OAuth, a passkey or a link in an e-mail only finds the user in a different way. Each way ends with the same line:

```go title="services/auth.go"
return s.StartSession(ctx, user.ID)
```

[Libraries](../reference/libraries.md) has packages for OpenID Connect and passkeys.

## Next

- [Test the sign-in](testing.md#test-the-sign-in): use a browser in a test.
- [Commands](commands.md): add a command such as `reset-password`.
