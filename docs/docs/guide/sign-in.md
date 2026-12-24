---
title: Sign-in
description: The hook that tells gusset who sends a request, and the permissions of a user.
---

# Sign-in

gusset asks your application one question for each request: **who is this?** One component answers it. It gives gusset a function that finds the user:

```go title="middleware/sign_in.go"
func (m *SignIn) RegisterInputs(in *web.Inputs) {
	in.SignIn(m.currentUser, web.Cookie(SessionCookie), web.Bearer)
}

func (m *SignIn) currentUser(ctx context.Context, r *http.Request) (services.CurrentUser, error) {
	session, err := m.sessions.Find(ctx, web.Token(r, SessionCookie))
	if err != nil {
		return services.CurrentUser{}, err
	}
	return services.CurrentUser{ID: session.UserID, Name: session.User.Name, Role: session.User.Role, Session: session}, nil
}
```

The hook decides what a user is. The table of the users and the way to sign in are normal code of your application, because each application needs something different. gusset has the parts that are the same everywhere: [sessions](sessions.md), and the [hash of a password](passwords-and-sessions.md#check-a-password).

## Find the user

The function gets the complete request. It can read a cookie, a token, an API key, or a header from a proxy. `web.Cookie` and `web.Bearer` only describe the sign-in in the OpenAPI document.

gusset calls the function for each request that needs a user, before it reads the body. Read the user from the database each time. A change of the rights then has an effect immediately. [Live events](live-events.md) use the same function.

:::warning
Return `apperr.Unauthorized` only if nobody is signed in. If you also return it for an error of the database, the client signs the user out. Return such an error without a change, and it becomes a 500.
:::

The reference shows [the response for each result](../reference/web.md#sign-in).

If a proxy does the sign-in, the function reads the header of the proxy, and you need no sessions. Trust such a header only from your proxy.

## Use the user in a handler

The user type is yours. It has the fields that your services need, and you select its name:

```go title="services/auth.go"
type CurrentUser struct {
	ID      schema.UserID
	Name    string
	Role    schema.Role
	Session *schema.Session
}
```

A handler gets the user from a field of its input. The field has no tag, and a client cannot send it:

```go title="services/project.go"
type CreateProject struct {
	Name string `json:"name" minLength:"1" maxLength:"200"`
	User CurrentUser
}
```

## Decide what a user can do

A route with [`web.Needs`](routes.md#say-who-can-use-a-route) calls the method `Can` of your user type. You decide what a permission means:

```go title="services/auth.go"
func (u CurrentUser) Can(p string) bool {
	switch u.Role {
	case schema.RoleAdmin:
		return true
	case schema.RoleMember:
		return p != string(permission.Admin)
	default:
		return strings.HasSuffix(p, ".read")
	}
}
```

Here, a guest can only read. If you do not use `web.Needs`, you do not need `Can`. gusset has no rule for administrators, because "administrator" is a permission of your application.

A permission is a string type. Add the method `Values`, and a permission with a wrong name stops the startup:

```go title="permission/permission.go"
type Permission string

const (
	Admin Permission = "admin"

	ProjectRead  Permission = "project.read"
	ProjectWrite Permission = "project.write"
	TaskRead     Permission = "task.read"
	TaskWrite    Permission = "task.write"
)
// ...
func (Permission) Values() []Permission {
	return []Permission{Admin, ProjectRead, ProjectWrite, TaskRead, TaskWrite}
}
```

A permission does not know which project the user can see. [Check this in a service](routes.md#say-who-can-use-a-route), as `ProjectAccess` does.

## Add API keys

An API key belongs to a user, and acts for this user. So it goes through the same hook as a session, and all routes work with both. The start of the text tells them apart:

```go source="api_key_test.go"
func (m *SignIn) currentUser(ctx context.Context, r *http.Request) (CurrentUser, error) {
	token := web.Token(r, "session")
	if strings.HasPrefix(token, keyPrefix) {
		return m.keys.Current(ctx, token)
	}
	return m.auth.Current(ctx, token)
}
```

`Current` of the keys finds the row with `secret.HashToken(token)`, and returns the user of the key. The key has at most the rights of its user, and only the permissions in its own list:

```go source="api_key_test.go"
func (u CurrentUser) Can(p string) bool {
	return u.Role.Can(p) && (u.Key == nil || slices.Contains(u.Key.Permissions, p))
}
```

:::warning
`web.SignedIn()` also accepts a key, because a key is a user. A stolen key could then change the password or make new keys. Give such a route a permission that no key can get, such as `web.Needs(permission.Account)`:

```go source="api_key_test.go"
r.Post("/keys", c.create, web.Route{Access: web.Needs(Account)})
```

When a user makes a key, refuse this permission in the list.
:::

## Next

- [Sessions](sessions.md): keep a user signed in.
- [Example: passwords and sessions](passwords-and-sessions.md): copy a complete sign-in.
- [Routes](routes.md#say-who-can-use-a-route): use the access rules.
