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
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return m.auth.Current(ctx, token)
	}
	if cookie, err := r.Cookie(SessionCookie); err == nil {
		return m.auth.Current(ctx, cookie.Value)
	}
	return services.CurrentUser{}, apperr.Unauthorized("sign in first")
}
```

This hook is all that gusset knows about users. Users, passwords, sessions and API keys are normal code of your application, because each application needs something different. The page [Example: passwords and sessions](passwords-and-sessions.md) has a complete one that you can copy.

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
	ID        schema.UserID
	Name      string
	Role      schema.Role
	SessionID schema.SessionID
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

Here, a guest can only read. The same method can check the permissions of an API key. If you do not use `web.Needs`, you do not need `Can`. gusset has no rule for administrators, because "administrator" is a permission of your application.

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

## Next

- [Example: passwords and sessions](passwords-and-sessions.md): copy a complete sign-in.
- [Routes](routes.md#say-who-can-use-a-route): use the access rules.
