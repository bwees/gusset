---
title: "Example: passwords and sessions"
description: The complete sign-in of the todo application, with passwords, sessions and a command to reset a password.
---

# Example: passwords and sessions

gusset has a [hook for the sign-in](sign-in.md), and the package `gusset/secret` for passwords and tokens. The rest is your code. The todo application has a complete sign-in in about 350 lines, and the template has the same code. It follows the rules of [OWASP](https://cheatsheetseries.owasp.org/). Copy it, and change what is different in your application.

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
	if err := s.attempts.Take(in.Email); err != nil {
		return "", err
	}
	user, err := s.users.ByEmail(ctx, in.Email)
	if errors.Is(err, apperr.ErrNotFound) {
		user = &schema.User{} // CheckPassword needs the same time without a hash
	} else if err != nil {
		return "", err
	}
	if !secret.CheckPassword(in.Password, user.PasswordHash) {
		return "", ErrWrongCredentials
	}
	s.attempts.Forget(in.Email)
	return s.StartSession(ctx, user.ID)
}
```

An error in one of these lines is a security problem, so they use the package `secret`. The next section explains it.

`StartSession` makes a random token, stores its hash, and returns the token. The controller puts the token into a [cookie](output.md#set-a-cookie-or-a-header) for browsers, and into the body for other clients.

With each later request, the client sends the token. The hook gives it to `Current`, which finds the session and its user:

```go title="services/auth.go"
func (s *AuthService) Current(ctx context.Context, token string) (CurrentUser, error) {
	session, err := s.sessions.ByTokenHash(ctx, secret.HashToken(token), s.clock.Now().Add(-SessionLifetime))
	if errors.Is(err, apperr.ErrNotFound) {
		err = apperr.Unauthorized("sign in first")
	}
	if err != nil {
		return CurrentUser{}, err
	}
	return CurrentUser{ID: session.UserID, Name: session.User.Name, Role: session.User.Role, SessionID: session.ID}, nil
}
```

## Check a password

`secret.HashPassword` uses Argon2id with the values of OWASP. A hash needs about 20 ms and 19 MB, so at most one for each CPU runs at the same time.

`secret.CheckPassword` compares a password with a hash. For an empty hash, it needs the same time and returns `false`. An attacker thus cannot find out who has an account. A damaged hash never matches, and writes an `error` line.

It also knows the hashes of bcrypt, so the users of an older application keep their passwords. After a correct password, replace an old hash:

```go
if secret.IsOldPassword(user.PasswordHash) {
	err = s.users.SetPassword(ctx, user.ID, secret.HashPassword(in.Password))
}
```

### Limit wrong passwords

A [rate limit](routes.md#limit-the-requests) stops one address. `secret.Attempts` also stops an attacker with many addresses, who tries the passwords of one account:

```go
attempts := secret.NewAttempts[string](clock, 20, 10*time.Minute)
```

- `Take` counts an attempt for the key, here the e-mail address. Call it before the check. If you call it later, 100 requests at the same moment get 100 attempts.
- `Forget` removes the count after a correct password.
- After 20 attempts, `Take` returns an error with the status 429 and the header `Retry-After`. One attempt becomes free every 30 seconds.
- The count is in the memory of the process, as for a rate limit.

:::warning
An attacker can use this limit to stop the sign-in of Ann. If this is a problem, use a struct with the e-mail address and the [address of the client](middleware.md#add-an-input-type) as the key.
:::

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

- **Make a token with `rand.Text()`** of the standard library. It has 130 random bits.
- **Store only a hash of the token.** A backup then has no usable token. For a random token, `secret.HashToken` is sufficient. It is SHA-256, and thus not for a password.
- **[Check a password](#check-a-password) also for an unknown account.**
- **[Limit wrong passwords](#limit-wrong-passwords)** for each address and for each account.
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
